package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPortsDisjointAndSandboxDryRun(t *testing.T) {
	tmp := setupTestEnv(t)
	repoDir := filepath.Join(tmp, "m5-repo")
	initTempGitRepo(t, repoDir)

	saveProjects(ProjectsDoc{
		Version: currentProjectsVersion,
		Projects: []Project{
			{
				ID:       "proj-m5",
				Name:     "M5Proj",
				Folders:  []Folder{{Path: repoDir, Label: "repo"}},
				SpaceIDs: []string{"sp-m5"},
			},
		},
	}, false)
	sb, _ := json.Marshal(StateDoc{
		Spaces: []SpaceInfo{{ID: "sp-m5", Name: "M5", Folder: repoDir, Active: true}},
	})
	if err := writeAtomic(stateFile(), sb); err != nil {
		t.Fatal(err)
	}

	// Stub port probe so tests are fast and deterministic.
	origProbe := portAvailableProbe
	origLookPath := sandboxLookPath
	t.Cleanup(func() {
		portAvailableProbe = origProbe
		sandboxLookPath = origLookPath
	})
	portAvailableProbe = func(port int) bool { return true }

	// 1. Two concurrent workers must receive disjoint port blocks of size 10 in 10000-19999.
	var (
		wg    sync.WaitGroup
		alloc = make([]PortAllocation, 2)
		errs  = make([]error, 2)
	)
	for i, wk := range []string{"wk_concurrent_1", "wk_concurrent_2"} {
		wg.Add(1)
		go func(idx int, key string) {
			defer wg.Done()
			alloc[idx], errs[idx] = allocateWorkerPorts(key, "proj-m5")
		}(i, wk)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent port alloc %d failed: %v", i, err)
		}
	}
	a, b := alloc[0], alloc[1]
	if a.Start < portRangeMin || a.End > portRangeMax || a.End-a.Start+1 != portBlockSize {
		t.Fatalf("invalid port block a: %+v", a)
	}
	if b.Start < portRangeMin || b.End > portRangeMax || b.End-b.Start+1 != portBlockSize {
		t.Fatalf("invalid port block b: %+v", b)
	}
	if !(a.End < b.Start || b.End < a.Start) {
		t.Fatalf("expected disjoint port blocks, got %+v and %+v", a, b)
	}

	// Release ports and verify exhaustion fails after max 3 attempts.
	_ = releaseWorkerPorts("wk_concurrent_1")
	_ = releaseWorkerPorts("wk_concurrent_2")
	portAvailableProbe = func(port int) bool { return false }
	if _, err := allocateWorkerPorts("wk_exhaust", "proj-m5"); err == nil || !strings.Contains(err.Error(), "after 3 attempts") {
		t.Fatalf("expected exhaustion error after 3 attempts, got: %v", err)
	}
	portAvailableProbe = func(port int) bool { return true }

	// 2. --dry-run in degraded mode (no bwrap) prints mounts/command, warns, strips secrets, and makes NO side effects.
	sandboxLookPath = func(file string) (string, error) { return "", exec.ErrNotFound }
	t.Setenv("JAMES_PROJECT_ID", "proj-m5")
	t.Setenv("OPENAI_API_KEY", "sk-super-secret-do-not-leak")
	agentMode = true

	code, out := captureStdout(t, func() int {
		return runAgent([]string{
			"delegate",
			"--task", "dry run check",
			"--gate", "go test ./...",
			"--slug", "dry-degraded",
			"--cli", "codex",
			"--dry-run",
		})
	})
	if code != 0 {
		t.Fatalf("delegate --dry-run (degraded) failed (%d): %s", code, out)
	}
	if strings.Contains(out, "sk-super-secret-do-not-leak") {
		t.Fatalf("secret env value leaked into dry-run output: %s", out)
	}
	var dryResp struct {
		OK   bool `json:"ok"`
		Data struct {
			DryRun  bool        `json:"dryRun"`
			Sandbox SandboxPlan `json:"sandbox"`
			Ports   struct {
				Start int `json:"start"`
				End   int `json:"end"`
				Size  int `json:"size"`
			} `json:"ports"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &dryResp); err != nil || !dryResp.OK || !dryResp.Data.DryRun {
		t.Fatalf("invalid dry-run response: %v (%s)", err, out)
	}
	if dryResp.Data.Sandbox.Mode != "degraded" || !dryResp.Data.Sandbox.Degraded || dryResp.Data.Sandbox.Warning == "" || !dryResp.Data.Sandbox.NoSecrets {
		t.Fatalf("expected degraded sandbox plan with warning & noSecrets, got: %+v", dryResp.Data.Sandbox)
	}
	if len(dryResp.Data.Sandbox.Mounts) == 0 || len(dryResp.Data.Sandbox.Command) == 0 {
		t.Fatalf("expected non-empty mounts and command in dry-run: %+v", dryResp.Data.Sandbox)
	}
	foundStripped := false
	for _, k := range dryResp.Data.Sandbox.StrippedEnv {
		if k == "OPENAI_API_KEY" {
			foundStripped = true
			break
		}
	}
	if !foundStripped {
		t.Fatalf("expected OPENAI_API_KEY in strippedEnv, got: %v", dryResp.Data.Sandbox.StrippedEnv)
	}
	// Verify zero side effects from --dry-run.
	if wts := parseGitWorktrees(repoDir); len(wts) != 1 {
		t.Fatalf("expected dry-run to create no worktrees, got %d", len(wts))
	}
	if _, err := os.Stat(cmdQueueFile()); !os.IsNotExist(err) {
		t.Fatalf("expected dry-run not to create cmd-queue.jsonl")
	}

	// 3. --dry-run with bwrap available plans bwrap command with bind mounts.
	sandboxLookPath = func(file string) (string, error) { return "/usr/bin/bwrap", nil }
	code, out = captureStdout(t, func() int {
		return runAgent([]string{
			"delegate",
			"--task", "dry run bwrap",
			"--gate", "go test ./...",
			"--slug", "dry-bwrap",
			"--cli", "codex",
			"--dry-run",
		})
	})
	if code != 0 {
		t.Fatalf("delegate --dry-run (bwrap) failed (%d): %s", code, out)
	}
	if err := json.Unmarshal([]byte(out), &dryResp); err != nil || !dryResp.OK {
		t.Fatalf("invalid bwrap dry-run response: %v", err)
	}
	if dryResp.Data.Sandbox.Mode != "bwrap" || !dryResp.Data.Sandbox.Available || dryResp.Data.Sandbox.Degraded {
		t.Fatalf("expected bwrap sandbox plan, got: %+v", dryResp.Data.Sandbox)
	}
	if len(dryResp.Data.Sandbox.Command) < 4 || dryResp.Data.Sandbox.Command[0] != "/usr/bin/bwrap" {
		t.Fatalf("expected bwrap command, got: %v", dryResp.Data.Sandbox.Command)
	}
}

func TestDelegateWaitAndQualityGate(t *testing.T) {
	tmp := setupTestEnv(t)
	repoDir := filepath.Join(tmp, "m6-repo")
	initTempGitRepo(t, repoDir)

	saveProjects(ProjectsDoc{
		Version: currentProjectsVersion,
		Projects: []Project{
			{
				ID:       "proj-m6",
				Name:     "M6Proj",
				Folders:  []Folder{{Path: repoDir, Label: "repo"}},
				SpaceIDs: []string{"sp-m6"},
			},
		},
	}, false)
	sb, _ := json.Marshal(StateDoc{
		Spaces: []SpaceInfo{{ID: "sp-m6", Name: "M6", Folder: repoDir, Active: true}},
	})
	if err := writeAtomic(stateFile(), sb); err != nil {
		t.Fatal(err)
	}

	origPoll := delegateWaitPollInterval
	origHarness := lookupHarnessStatus
	origProbe := portAvailableProbe
	t.Cleanup(func() {
		delegateWaitPollInterval = origPoll
		lookupHarnessStatus = origHarness
		portAvailableProbe = origProbe
	})
	delegateWaitPollInterval = 15 * time.Millisecond
	portAvailableProbe = func(port int) bool { return true }
	lookupHarnessStatus = func(cliName, worktreePath string) (string, bool, string) {
		return "running", false, ""
	}

	t.Setenv("JAMES_PROJECT_ID", "proj-m6")
	agentMode = true

	// Plant an expired gate log (>14 days old) to verify retention pruning.
	if err := os.MkdirAll(gateLogsDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	oldLog := filepath.Join(gateLogsDir(), "wk_expired-1.log")
	if err := os.WriteFile(oldLog, []byte("old log\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-20 * 24 * time.Hour)
	_ = os.Chtimes(oldLog, oldTime, oldTime)

	// 1. Fake worker writes PROGRESS.md DONE -> unblocks --wait and runs gate (250 lines -> tail 200).
	go func() {
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			for _, w := range loadWorkers().Workers {
				if w.Branch == "jh/wait-pass" && w.ProgressPath != "" {
					_ = os.WriteFile(w.ProgressPath, []byte("# Progress\n\n- Status: DONE\n"), 0o600)
					return
				}
			}
			time.Sleep(15 * time.Millisecond)
		}
	}()

	code, out := captureStdout(t, func() int {
		return runAgent([]string{
			"delegate",
			"--task", "test wait pass",
			"--gate", "i=1; while [ $i -le 250 ]; do echo \"line $i\"; i=$((i+1)); done",
			"--slug", "wait-pass",
			"--wait",
			"--timeout", "5",
		})
	})
	if code != 0 {
		t.Fatalf("delegate --wait failed (%d): %s", code, out)
	}
	var passResp struct {
		OK   bool `json:"ok"`
		Data struct {
			WorkerKey  string      `json:"workerKey"`
			Status     string      `json:"status"`
			Wait       WaitOutcome `json:"wait"`
			GateResult GateResult  `json:"gateResult"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &passResp); err != nil || !passResp.OK {
		t.Fatalf("invalid wait pass response: %v (%s)", err, out)
	}
	if !passResp.Data.Wait.Completed || passResp.Data.Wait.TerminalStatus != "done" || passResp.Data.Status != "done" {
		t.Fatalf("unexpected wait outcome: %+v", passResp.Data)
	}
	gr := passResp.Data.GateResult
	if !gr.Passed || gr.Verdict != "pass" || gr.TotalLines != 250 {
		t.Fatalf("unexpected gateResult: %+v", gr)
	}
	if gotTailLines := len(strings.Split(gr.Tail, "\n")); gotTailLines != 200 {
		t.Fatalf("expected tail of 200 lines, got %d", gotTailLines)
	}
	if _, err := os.Stat(gr.LogPath); err != nil {
		t.Fatalf("expected full gate log at %s: %v", gr.LogPath, err)
	}
	if _, err := os.Stat(oldLog); !os.IsNotExist(err) {
		t.Fatalf("expected >14d old gate log to be pruned")
	}

	// 2. Idle without PROGRESS DONE must NOT invent "done" -> returns structured wait_timeout.
	lookupHarnessStatus = func(cliName, worktreePath string) (string, bool, string) {
		return "idle", false, ""
	}
	code, out = captureStdout(t, func() int {
		return runAgent([]string{
			"delegate",
			"--task", "test idle timeout",
			"--mode", "handoff",
			"--gate", "true",
			"--slug", "wait-idle-timeout",
			"--timeout", "120ms",
		})
	})
	if code == 0 {
		t.Fatalf("expected wait_timeout, got ok: %s", out)
	}
	var errResp struct {
		OK    bool `json:"ok"`
		Error struct {
			Code      string         `json:"code"`
			Retryable bool           `json:"retryable"`
			Details   map[string]any `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(out), &errResp); err != nil {
		t.Fatalf("invalid error json: %v (%s)", err, out)
	}
	if errResp.Error.Code != "wait_timeout" || !errResp.Error.Retryable {
		t.Fatalf("expected retryable wait_timeout, got: %+v", errResp.Error)
	}
	waitMap, _ := errResp.Error.Details["wait"].(map[string]any)
	if waitMap["classification"] != "idle" {
		t.Fatalf("expected classification=idle (never inventing done), got: %+v", waitMap)
	}

	// 3. Verdict by log content: exit 0 with "--- FAIL:" in log must fail the gate.
	lookupHarnessStatus = func(cliName, worktreePath string) (string, bool, string) {
		return "running", false, ""
	}
	go func() {
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			for _, w := range loadWorkers().Workers {
				if w.Branch == "jh/wait-logfail" && w.ProgressPath != "" {
					_ = os.WriteFile(w.ProgressPath, []byte("# Progress\n\n- Status: DONE\n"), 0o600)
					return
				}
			}
			time.Sleep(15 * time.Millisecond)
		}
	}()
	code, out = captureStdout(t, func() int {
		return runAgent([]string{
			"delegate",
			"--task", "test log verdict",
			"--gate", "printf '--- FAIL: TestHiddenFailure\\n' && exit 0",
			"--slug", "wait-logfail",
			"--wait",
			"--timeout", "5",
		})
	})
	if code == 0 || !strings.Contains(out, `"gate_failed"`) {
		t.Fatalf("expected gate_failed based on log content, got code=%d out=%s", code, out)
	}
}

func TestAgentWorkersReconcileQuarantine(t *testing.T) {
	tmp := setupTestEnv(t)
	repoDir := filepath.Join(tmp, "m7-repo")
	initTempGitRepo(t, repoDir)

	saveProjects(ProjectsDoc{
		Version: currentProjectsVersion,
		Projects: []Project{
			{
				ID:       "proj-m7",
				Name:     "M7Proj",
				Folders:  []Folder{{Path: repoDir, Label: "repo"}},
				SpaceIDs: []string{"sp-m7"},
			},
		},
	}, false)
	sb, _ := json.Marshal(StateDoc{
		Spaces: []SpaceInfo{{ID: "sp-m7", Name: "M7", Folder: repoDir, Active: true}},
		Agents: []AgentInfo{
			// Planted state.json divergence: worker not in workers.json.
			{
				Address:      "t_ghost",
				Space:        "sp-m7",
				Name:         "ghost",
				Status:       "idle",
				WorkerKey:    "wk_ghost",
				Branch:       "jh/ghost",
				WorktreePath: filepath.Join(tmp, "ghost-wt"),
			},
		},
	})
	if err := writeAtomic(stateFile(), sb); err != nil {
		t.Fatal(err)
	}

	origProbe := portAvailableProbe
	t.Cleanup(func() { portAvailableProbe = origProbe })
	portAvailableProbe = func(port int) bool { return true }

	t.Setenv("JAMES_PROJECT_ID", "proj-m7")
	agentMode = true

	// 1. Spawn a tracked worker with request-id.
	code, out := captureStdout(t, func() int {
		return runAgent([]string{
			"delegate",
			"--task", "tracked worker",
			"--gate", "true",
			"--slug", "tracked-w1",
			"--request-id", "req-m7-1",
		})
	})
	if code != 0 {
		t.Fatalf("delegate failed (%d): %s", code, out)
	}
	var delResp struct {
		Data struct {
			WorkerKey    string `json:"workerKey"`
			WorktreePath string `json:"worktreePath"`
		} `json:"data"`
	}
	_ = json.Unmarshal([]byte(out), &delResp)

	// 2. Plant divergences:
	// (a) Unlock tracked worker's worktree -> lock_mismatch.
	if _, stderr, err := gitExec(repoDir, "worktree", "unlock", delResp.Data.WorktreePath); err != nil {
		t.Fatalf("git worktree unlock failed: %v (%s)", err, stderr)
	}

	// (b) Create an orphan jh/* worktree with jh lock reason not in workers.json -> orphan_worktree.
	orphanPath := filepath.Join(dataDir(), "worktrees", "proj-m7", "orphan-wt")
	if _, stderr, err := gitExec(repoDir, "worktree", "add", "-b", "jh/orphan-wt", orphanPath, "HEAD"); err != nil {
		t.Fatalf("orphan worktree add failed: %v (%s)", err, stderr)
	}
	_, _, _ = gitExec(repoDir, "worktree", "lock", "--reason", "jh:wk_orphan:req-orphan", orphanPath)

	// (c) Create a prunable worktree by removing its directory on disk -> prunable_worktree.
	prunablePath := filepath.Join(dataDir(), "worktrees", "proj-m7", "prunable-wt")
	if _, stderr, err := gitExec(repoDir, "worktree", "add", "-b", "jh/prunable-wt", prunablePath, "HEAD"); err != nil {
		t.Fatalf("prunable worktree add failed: %v (%s)", err, stderr)
	}
	if err := os.RemoveAll(prunablePath); err != nil {
		t.Fatal(err)
	}

	// 3. Run `jh agent workers --project proj-m7`.
	code, out = captureStdout(t, func() int {
		return runAgent([]string{"workers", "--project", "proj-m7"})
	})
	if code != 0 {
		t.Fatalf("agent workers failed (%d): %s", code, out)
	}
	var repResp struct {
		OK   bool                   `json:"ok"`
		Data WorkersReconcileReport `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &repResp); err != nil || !repResp.OK {
		t.Fatalf("invalid workers report json: %v (%s)", err, out)
	}
	rep := repResp.Data
	if rep.DestructiveActions != 0 {
		t.Fatalf("expected 0 destructive actions, got %d", rep.DestructiveActions)
	}
	if len(rep.Workers) != 1 || !rep.Workers[0].Quarantined {
		t.Fatalf("expected 1 quarantined tracked worker, got: %+v", rep.Workers)
	}

	kinds := map[string]bool{}
	for _, q := range rep.Quarantine {
		kinds[q.Kind] = true
	}
	for _, expectedKind := range []string{"lock_mismatch", "orphan_worktree", "prunable_worktree", "state_divergence"} {
		if !kinds[expectedKind] {
			t.Fatalf("expected quarantine kind %q, got kinds=%v (full=%+v)", expectedKind, kinds, rep.Quarantine)
		}
	}
	if len(rep.PruneDryRun) == 0 || !strings.Contains(rep.PruneDryRun[0].Command, "--dry-run") {
		t.Fatalf("expected prune dry-run report, got: %+v", rep.PruneDryRun)
	}

	// 4. Verify NOTHING was deleted (strictly non-destructive!).
	if _, err := os.Stat(orphanPath); err != nil {
		t.Fatalf("orphan worktree must NOT be deleted by reconciliation: %v", err)
	}
	wtsAfter, err := parseGitWorktreesPorcelainZ(repoDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(wtsAfter) != 4 { // main + tracked + orphan + prunable
		t.Fatalf("expected all 4 worktree entries preserved (non-destructive), got %d", len(wtsAfter))
	}
}

func TestProjectOrchestrationConfigRoundTripAndDelegate(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("JAMES_PROJECT_ID", "")
	t.Setenv("JAMES_AGENT_ROLE", "")

	repo := filepath.Join(home, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	mustGit := func(dir string, args ...string) {
		t.Helper()
		if _, stderr, err := gitExec(dir, args...); err != nil {
			t.Fatalf("git %v failed: %v (%s)", args, err, stderr)
		}
	}
	mustGit(repo, "init", "-b", "main")
	mustGit(repo, "config", "user.email", "test@example.com")
	mustGit(repo, "config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(repo, "add", ".")
	mustGit(repo, "commit", "-m", "init")

	wtBase := filepath.Join(home, "custom-wt")
	reqApproval := true
	doc := ProjectsDoc{
		Version: currentProjectsVersion,
		Projects: []Project{
			{
				ID:                     "proj_m13",
				Name:                   "M13 Project",
				Folders:                []Folder{{Path: repo, Label: "repo", Role: "main"}},
				DefaultLeadCLI:         "claude",
				DefaultLeadModel:       "opus",
				DefaultWorkerModel:     "sonnet",
				WorktreeBase:           wtBase,
				EnvPatterns:            []string{".env.example", ".env.custom"},
				DefaultQualityGate:     "true",
				IntegrationBranch:      "jh/integration/custom",
				MaxConcurrentWorkers:   2,
				StuckTimeoutMinutes:    20,
				WorkerTimeoutMinutes:   45,
				RequireApprovalForMain: &reqApproval,
			},
		},
	}
	saveProjects(doc, true)

	reloaded := loadProjects()
	if len(reloaded.Projects) != 1 {
		t.Fatalf("expected 1 project after reload, got %d", len(reloaded.Projects))
	}
	p := reloaded.Projects[0]
	if p.DefaultLeadCLI != "claude" || p.DefaultLeadModel != "opus" || p.DefaultWorkerModel != "sonnet" {
		t.Fatalf("unexpected lead/worker CLI/model fields: %+v", p)
	}
	if p.IntegrationBranch != "jh/integration/custom" || p.MaxConcurrentWorkers != 2 || p.StuckTimeoutMinutes != 20 || p.WorkerTimeoutMinutes != 45 {
		t.Fatalf("unexpected orchestration limits: %+v", p)
	}
	if p.RequireApprovalForMain == nil || !*p.RequireApprovalForMain {
		t.Fatalf("expected requireApprovalForMain=true")
	}

	// Verify breakerConfigForProject honors project limits.
	cfg := breakerConfigForProject("proj_m13")
	if cfg.MaxParallelActive != 2 || cfg.WorkerStuckAfter != 20*time.Minute || cfg.MaxWorkerRuntime != 45*time.Minute {
		t.Fatalf("breakerConfigForProject mismatch: %+v", cfg)
	}

	// Verify delegate --dry-run uses project defaults (gate, worktreeBase, envPatterns, model, integrationBranch, maxParallel).
	prevAgent := agentMode
	agentMode = true
	defer func() { agentMode = prevAgent }()

	code, raw := captureStdout(t, func() int {
		return runAgentDelegate([]string{
			"--project", "proj_m13",
			"--task", "test m13 defaults",
			"--dry-run",
		})
	})
	if code != 0 {
		t.Fatalf("delegate --dry-run failed (code=%d): %s", code, raw)
	}
	var env struct {
		OK   bool `json:"ok"`
		Data struct {
			Gate              string   `json:"gate"`
			Model             string   `json:"model"`
			IntegrationBranch string   `json:"integrationBranch"`
			WorktreePath      string   `json:"worktreePath"`
			EnvAllow          []string `json:"envAllow"`
			MaxParallelActive int      `json:"maxParallelActive"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(raw), &env); err != nil || !env.OK {
		t.Fatalf("unexpected dry-run json: %s", raw)
	}
	if env.Data.Gate != "true" {
		t.Fatalf("expected gate from project, got %q", env.Data.Gate)
	}
	if env.Data.Model != "sonnet" {
		t.Fatalf("expected model sonnet from project, got %q", env.Data.Model)
	}
	if env.Data.IntegrationBranch != "jh/integration/custom" {
		t.Fatalf("expected integrationBranch from project, got %q", env.Data.IntegrationBranch)
	}
	if env.Data.MaxParallelActive != 2 {
		t.Fatalf("expected maxParallelActive=2, got %d", env.Data.MaxParallelActive)
	}
	if filepath.Dir(env.Data.WorktreePath) != wtBase {
		t.Fatalf("expected worktree under %q, got %q", wtBase, env.Data.WorktreePath)
	}
	if len(env.Data.EnvAllow) != 2 || env.Data.EnvAllow[1] != ".env.custom" {
		t.Fatalf("expected envAllow from project, got %v", env.Data.EnvAllow)
	}

	// Verify merge-worker requires --approve-main when merging directly into main on a project with requireApprovalForMain=true.
	wk := WorkerRecord{
		WorkerKey:    "wk_m13_test",
		ProjectID:    "proj_m13",
		Role:         "implementer",
		RepoRoot:     repo,
		BaseBranch:   "main",
		Branch:       "jh/test-m13",
		WorktreePath: filepath.Join(wtBase, "test-m13"),
		WorkerStatus: "done",
	}
	if err := upsertWorker(wk); err != nil {
		t.Fatal(err)
	}
	mergeCode, rawMerge := captureStdout(t, func() int {
		return runAgentMergeWorker([]string{"--worker", "wk_m13_test", "--target", "main", "--dry-run"})
	})
	if mergeCode == 0 {
		t.Fatalf("expected main_approval_required error, got success: %s", rawMerge)
	}
	var errEnv leadErrEnvelope
	if err := json.Unmarshal([]byte(rawMerge), &errEnv); err != nil {
		t.Fatalf("failed to parse error envelope: %v (%s)", err, rawMerge)
	}
	if errEnv.Error.Code != "main_approval_required" {
		t.Fatalf("expected main_approval_required, got %q (%s)", errEnv.Error.Code, rawMerge)
	}
}

func TestLegacyWorkerLoadsLosslesslyIntoUnifiedDelegations(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ensureDirs()
	legacy := `{
  "version": 1,
  "workers": [
    {
      "workerKey": "wk_legacy_1",
      "projectId": "proj_legacy",
      "role": "builder",
      "task": "old task",
      "branch": "jh/builder/legacy",
      "worktreePath": "/tmp/wt-legacy",
      "workerStatus": "working",
      "createdAt": 1700000000000,
      "updatedAt": 1700000001000
    }
  ]
}`
	if err := os.WriteFile(workersFile(), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	doc := loadWorkers()
	if len(doc.Workers) != 1 {
		t.Fatalf("expected 1 legacy worker, got %d", len(doc.Workers))
	}
	w := doc.Workers[0]
	if w.WorkerKey != "wk_legacy_1" || w.ProjectID != "proj_legacy" || w.Branch != "jh/builder/legacy" {
		t.Fatalf("legacy worker fields lost: %+v", w)
	}
	if w.ParentSessionID != "" || w.ParentSpaceID != "" {
		t.Fatalf("must not invent fake parent for legacy worker: %+v", w)
	}

	del := buildUnifiedDelegations(snapshotSubagents{}, doc.Workers, &snapshotLead{ProjectID: "proj_legacy"})
	if len(del) != 1 || del[0].Origin != "jh" || del[0].WorkerKey != "wk_legacy_1" {
		t.Fatalf("expected legacy worker in unified delegations, got %+v", del)
	}
	if del[0].ParentSessionID != "" || del[0].ParentSpaceID != "" {
		t.Fatalf("must not invent fake parent in delegation: %+v", del[0])
	}
}
