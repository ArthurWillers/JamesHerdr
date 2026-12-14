package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

type leadErrEnvelope struct {
	OK    bool `json:"ok"`
	Error struct {
		Code      string         `json:"code"`
		Message   string         `json:"message"`
		Retryable bool           `json:"retryable"`
		Details   map[string]any `json:"details"`
	} `json:"error"`
}

func initLeadTempRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	runGitOrFail := func(args ...string) {
		t.Helper()
		_, stderr, err := gitExec(repo, args...)
		if err != nil {
			t.Fatalf("git %v failed: %v (%s)", args, err, stderr)
		}
	}
	runGitOrFail("init", "-b", "main")
	runGitOrFail("config", "user.email", "test@example.com")
	runGitOrFail("config", "user.name", "Test User")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# Lead Test Repo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitOrFail("add", "README.md")
	runGitOrFail("commit", "-m", "initial commit")
	return repo
}

func setupLeadEnv(t *testing.T) string {
	t.Helper()
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	t.Setenv("JAMES_AGENT_ROLE", "")
	t.Setenv("JAMES_PROJECT_ID", "")
	t.Setenv("JAMES_AGENT_ADDRESS", "")
	prevAgent := agentMode
	agentMode = true
	t.Cleanup(func() { agentMode = prevAgent })
	return tmpHome
}

func TestResumeMaxTwoSameWorktreePreservesCommit(t *testing.T) {
	setupLeadEnv(t)
	repo := initLeadTempRepo(t)

	// 1. Delegate a worker.
	code, out := captureStdout(t, func() int {
		return runAgentDelegate([]string{
			"--task", "Add health endpoint",
			"--role", "implementer",
			"--gate", "true",
			"--repo", repo,
			"--cli", "claude",
			"--slug", "health-ep",
		})
	})
	if code != 0 {
		t.Fatalf("delegate failed (%d): %s", code, out)
	}
	var delResp struct {
		OK   bool           `json:"ok"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &delResp); err != nil || !delResp.OK {
		t.Fatalf("unexpected delegate output: %s", out)
	}
	wk := delResp.Data["workerKey"].(string)
	wtPath := delResp.Data["worktreePath"].(string)
	branch := delResp.Data["branch"].(string)

	// 2. Simulate worker making a commit in its worktree, then pane dying.
	if err := os.WriteFile(filepath.Join(wtPath, "health.txt"), []byte("ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, stderr, err := gitExec(wtPath, "add", "health.txt"); err != nil {
		t.Fatalf("git add failed: %v (%s)", err, stderr)
	}
	if _, stderr, err := gitExec(wtPath, "commit", "-m", "feat: add health file"); err != nil {
		t.Fatalf("git commit failed: %v (%s)", err, stderr)
	}
	expectedHead, _, err := gitExec(wtPath, "rev-parse", "HEAD")
	if err != nil {
		t.Fatalf("rev-parse failed: %v", err)
	}
	expectedHead = strings.TrimSpace(expectedHead)
	_ = updateWorkerStatus(wk, "stuck")

	// 3. First resume (with idempotency key).
	code, out = captureStdout(t, func() int {
		return runAgentResume([]string{wk, "--note", "pane crashed, continue", "--request-id", "res-1"})
	})
	if code != 0 {
		t.Fatalf("resume #1 failed (%d): %s", code, out)
	}
	var res1 struct {
		OK   bool           `json:"ok"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &res1); err != nil || !res1.OK {
		t.Fatalf("unexpected resume #1 output: %s", out)
	}
	if int(res1.Data["resumeCount"].(float64)) != 1 {
		t.Fatalf("expected resumeCount=1, got %v", res1.Data["resumeCount"])
	}
	if res1.Data["worktreePath"].(string) != wtPath {
		t.Fatalf("resume changed worktreePath: got %s want %s", res1.Data["worktreePath"], wtPath)
	}
	if res1.Data["branch"].(string) != branch {
		t.Fatalf("resume changed branch: got %s want %s", res1.Data["branch"], branch)
	}
	if res1.Data["headSha"].(string) != expectedHead {
		t.Fatalf("resume lost commit: got %s want %s", res1.Data["headSha"], expectedHead)
	}

	// Verify artifacts created (tarefa.md, entrega.md, veredito.md).
	artDir := filepath.Dir(delResp.Data["progressPath"].(string))
	for _, name := range []string{"tarefa.md", "entrega.md", "veredito.md", "PROGRESS.md"} {
		if _, err := os.Stat(filepath.Join(artDir, name)); err != nil {
			t.Fatalf("expected artifact %s to exist: %v", name, err)
		}
	}

	// Idempotent replay of res-1 must return duplicate:true and NOT increment resumeCount.
	code, out = captureStdout(t, func() int {
		return runAgentResume([]string{wk, "--note", "pane crashed, continue", "--request-id", "res-1"})
	})
	if code != 0 {
		t.Fatalf("resume #1 replay failed (%d): %s", code, out)
	}
	var dupResp struct {
		OK   bool           `json:"ok"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &dupResp); err != nil || dupResp.Data["duplicate"] != true {
		t.Fatalf("expected duplicate:true on replay, got: %s", out)
	}

	// 4. Second resume (2/2) succeeds.
	code, out = captureStdout(t, func() int {
		return runAgentResume([]string{wk, "--note", "second recovery"})
	})
	if code != 0 {
		t.Fatalf("resume #2 failed (%d): %s", code, out)
	}
	var res2 struct {
		OK   bool           `json:"ok"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &res2); err != nil || int(res2.Data["resumeCount"].(float64)) != 2 {
		t.Fatalf("expected resumeCount=2, got: %s", out)
	}

	// 5. Third resume must be rejected with resume_limit_reached.
	code, out = captureStdout(t, func() int {
		return runAgentResume([]string{wk})
	})
	if code == 0 {
		t.Fatalf("expected resume #3 to fail with resume_limit_reached, got ok: %s", out)
	}
	var errResp leadErrEnvelope
	if err := json.Unmarshal([]byte(out), &errResp); err != nil || errResp.Error.Code != "resume_limit_reached" {
		t.Fatalf("expected error=resume_limit_reached, got: %s", out)
	}

	// Confirm the commit is still intact in the same worktree.
	afterHead, _, _ := gitExec(wtPath, "rev-parse", "HEAD")
	if strings.TrimSpace(afterHead) != expectedHead {
		t.Fatalf("commit changed after resumes: got %s want %s", strings.TrimSpace(afterHead), expectedHead)
	}
}

func TestHandoffManualFallbackOnStubAndSupportedHarness(t *testing.T) {
	setupLeadEnv(t)
	repo := initLeadTempRepo(t)

	code, out := captureStdout(t, func() int {
		return runAgentDelegate([]string{
			"--task", "Refactor parser",
			"--role", "implementer",
			"--gate", "true",
			"--repo", repo,
			"--cli", "claude",
			"--slug", "refactor-parser",
		})
	})
	if code != 0 {
		t.Fatalf("delegate failed (%d): %s", code, out)
	}
	var delResp struct {
		Data map[string]any `json:"data"`
	}
	_ = json.Unmarshal([]byte(out), &delResp)
	wk := delResp.Data["workerKey"].(string)

	verbatimReq := "Please keep every single API field backwards-compatible verbatim."

	// 1. Handoff to a stub adapter ("pi") must fail with clear error AND generate manual package.
	code, out = captureStdout(t, func() int {
		return runAgentHandoff([]string{
			wk,
			"--to", "pi",
			"--user-message", verbatimReq,
			"--delivery", "Parser AST split complete",
			"--verdict", "Pending final review",
		})
	})
	if code == 0 {
		t.Fatalf("expected handoff to stub 'pi' to return non-zero error, got: %s", out)
	}
	var stubResp leadErrEnvelope
	if err := json.Unmarshal([]byte(out), &stubResp); err != nil {
		t.Fatalf("invalid JSON from stub handoff: %s", out)
	}
	if stubResp.Error.Code != "handoff_manual_required" {
		t.Fatalf("expected error=handoff_manual_required, got %q (%s)", stubResp.Error.Code, out)
	}
	if stubResp.Error.Details["manualFallback"] != true || stubResp.Error.Details["targetIsStub"] != true {
		t.Fatalf("expected manualFallback=true & targetIsStub=true, got %+v", stubResp.Error.Details)
	}
	pkgPath, _ := stubResp.Error.Details["packagePath"].(string)
	if pkgPath == "" {
		t.Fatalf("expected non-empty packagePath in stub fallback details")
	}
	pkgBytes, err := os.ReadFile(pkgPath)
	if err != nil {
		t.Fatalf("expected manual handoff package file at %s: %v", pkgPath, err)
	}
	if !strings.Contains(string(pkgBytes), verbatimReq) {
		t.Fatalf("manual handoff package missing verbatim user request")
	}
	if info, err := os.Stat(pkgPath); err == nil && info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions on handoff package, got %o", info.Mode().Perm())
	}

	// Verify tarefa.md, entrega.md, veredito.md exist and contain expected sections.
	arts := stubResp.Error.Details["artifacts"].(map[string]any)
	tarefaBytes, err := os.ReadFile(arts["tarefa"].(string))
	if err != nil || !strings.Contains(string(tarefaBytes), verbatimReq) {
		t.Fatalf("tarefa.md missing verbatim user request: %v", err)
	}
	entregaBytes, err := os.ReadFile(arts["entrega"].(string))
	if err != nil || !strings.Contains(string(entregaBytes), "Parser AST split complete") {
		t.Fatalf("entrega.md missing delivery note: %v", err)
	}
	vereditoBytes, err := os.ReadFile(arts["veredito"].(string))
	if err != nil || !strings.Contains(string(vereditoBytes), "Pending final review") {
		t.Fatalf("veredito.md missing verdict note: %v", err)
	}

	// 2. Handoff to a supported harness ("codex") must succeed and enqueue launch.
	code, out = captureStdout(t, func() int {
		return runAgentHandoff([]string{
			wk,
			"--to", "codex",
			"--user-message", verbatimReq,
			"--request-id", "ho-codex-1",
		})
	})
	if code != 0 {
		t.Fatalf("handoff to codex failed (%d): %s", code, out)
	}
	var okResp struct {
		OK   bool           `json:"ok"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &okResp); err != nil || !okResp.OK {
		t.Fatalf("unexpected codex handoff output: %s", out)
	}
	if okResp.Data["manualFallback"] != false || okResp.Data["enqueued"] != true {
		t.Fatalf("expected manualFallback=false & enqueued=true, got %+v", okResp.Data)
	}
	rec, found := findWorkerByKey(wk)
	if !found || rec.CLI != "codex" || rec.HandoffCount != 1 {
		t.Fatalf("expected worker updated to cli=codex handoffCount=1, got %+v", rec)
	}
}

func TestTasksDAGValidationCyclePathAndDependencyGate(t *testing.T) {
	setupLeadEnv(t)
	projID := "proj_dag_test"

	// 1. Non-lead role cannot write Lead ledgers.
	t.Setenv("JAMES_AGENT_ROLE", "implementer")
	code, out := captureStdout(t, func() int {
		return runLead([]string{"init", "--project", projID})
	})
	if code == 0 || !strings.Contains(out, `"lead_only"`) {
		t.Fatalf("expected lead_only rejection for implementer role, got (%d): %s", code, out)
	}

	// Switch to Lead role.
	t.Setenv("JAMES_AGENT_ROLE", "lead")
	code, out = captureStdout(t, func() int {
		return runLead([]string{"init", "--project", projID, "--address", "space1:lead"})
	})
	if code != 0 {
		t.Fatalf("lead init failed (%d): %s", code, out)
	}
	// Verify 0700 dir and 0600 ledger file permissions.
	if info, err := os.Stat(leadProjectDir(projID)); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("expected 0700 lead dir, got err=%v perm=%v", err, info.Mode().Perm())
	}
	if info, err := os.Stat(leadLedgerPath(projID)); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 ledger.json, got err=%v perm=%v", err, info.Mode().Perm())
	}

	// 2. Reject < 2 subtasks.
	code, out = captureStdout(t, func() int {
		return runLead([]string{"tasks", "set", "--project", projID, "--json", `[{"id":"t1","title":"Only one","depends_on":[]}]`})
	})
	if code == 0 || !strings.Contains(out, `"invalid_task_count"`) {
		t.Fatalf("expected invalid_task_count for 1 task, got (%d): %s", code, out)
	}

	// 3. Reject self-dependency with cycle path.
	code, out = captureStdout(t, func() int {
		return runLead([]string{"tasks", "set", "--project", projID, "--json", `[
			{"id":"t1","title":"Self","depends_on":["t1"]},
			{"id":"t2","title":"Other","depends_on":[]}
		]`})
	})
	var selfResp leadErrEnvelope
	if code == 0 || json.Unmarshal([]byte(out), &selfResp) != nil || selfResp.Error.Code != "dag_cycle" || !strings.Contains(selfResp.Error.Message, "t1 -> t1") {
		t.Fatalf("expected dag_cycle with t1 -> t1, got (%d): %s", code, out)
	}

	// 4. Reject multi-node cycle in depends_on WITH exact cycle path.
	code, out = captureStdout(t, func() int {
		return runLead([]string{"tasks", "set", "--project", projID, "--json", `[
			{"id":"t1","title":"Step 1","depends_on":["t2"]},
			{"id":"t2","title":"Step 2","depends_on":["t3"]},
			{"id":"t3","title":"Step 3","depends_on":["t1"]}
		]`})
	})
	if code == 0 {
		t.Fatalf("expected cycle to be rejected, got ok: %s", out)
	}
	var cycResp leadErrEnvelope
	if err := json.Unmarshal([]byte(out), &cycResp); err != nil {
		t.Fatalf("invalid cycle error JSON: %s", out)
	}
	if cycResp.Error.Code != "dag_cycle" {
		t.Fatalf("expected error=dag_cycle, got %q", cycResp.Error.Code)
	}
	if !strings.Contains(cycResp.Error.Message, "t1 -> t2 -> t3 -> t1") {
		t.Fatalf("expected cycle path t1 -> t2 -> t3 -> t1 in message, got %q", cycResp.Error.Message)
	}
	rawPath, _ := cycResp.Error.Details["cyclePath"].([]any)
	if len(rawPath) != 4 || rawPath[0] != "t1" || rawPath[3] != "t1" {
		t.Fatalf("unexpected cyclePath details: %+v", rawPath)
	}

	// 5. Accept valid DAG and verify dependency integration gate.
	code, out = captureStdout(t, func() int {
		return runLead([]string{"tasks", "set", "--project", projID, "--json", `[
			{"id":"t1","title":"Schema","depends_on":[]},
			{"id":"t2","title":"API","depends_on":["t1"]},
			{"id":"t3","title":"Tests","depends_on":["t2"]}
		]`})
	})
	if code != 0 {
		t.Fatalf("valid DAG rejected (%d): %s", code, out)
	}

	// t2 cannot integrate before t1 is merged.
	code, out = captureStdout(t, func() int {
		return runLead([]string{"tasks", "can-integrate", "t2", "--project", projID})
	})
	if code != 0 || !strings.Contains(out, `"canIntegrate":false`) {
		t.Fatalf("expected canIntegrate=false before t1 merged, got (%d): %s", code, out)
	}

	// Attempting to mark t2 merged before t1 is merged must be rejected.
	code, out = captureStdout(t, func() int {
		return runLead([]string{"tasks", "update", "t2", "--status", "merged", "--project", projID})
	})
	if code == 0 || !strings.Contains(out, `"dependency_not_merged"`) {
		t.Fatalf("expected dependency_not_merged for t2, got (%d): %s", code, out)
	}

	// Mark t1 merged -> now t2 can integrate.
	code, out = captureStdout(t, func() int {
		return runLead([]string{"tasks", "update", "t1", "--status", "merged", "--merge-sha", "abc1234", "--project", projID})
	})
	if code != 0 {
		t.Fatalf("failed to mark t1 merged (%d): %s", code, out)
	}
	code, out = captureStdout(t, func() int {
		return runLead([]string{"tasks", "can-integrate", "t2", "--project", projID})
	})
	if code != 0 || !strings.Contains(out, `"canIntegrate":true`) {
		t.Fatalf("expected canIntegrate=true after t1 merged, got (%d): %s", code, out)
	}
}

func TestStuckAndLeadStuckDetectorAndCircuitBreakers(t *testing.T) {
	setupLeadEnv(t)
	t.Setenv("JAMES_AGENT_ROLE", "lead")
	projID := "proj_stuck_test"

	baseTime := time.Date(2026, 12, 13, 20, 0, 0, 0, time.UTC)

	// 1. Seed a Lead ledger active at baseTime.
	if err := saveLeadLedger(LeadLedger{
		Version:        currentLeadLedgerVersion,
		ProjectID:      projID,
		LeadAddress:    "sp1:lead",
		Status:         "active",
		StartedAt:      baseTime.UnixMilli(),
		LastActivityAt: baseTime.UnixMilli(),
		ErrorCounts:    map[string]int{},
		RetryCounts:    map[string]int{},
	}); err != nil {
		t.Fatal(err)
	}

	// 2. Seed a worker active at baseTime with PROGRESS.md mtime pinned to baseTime.
	progPath := filepath.Join(dataDir(), "workers", "wk_stuck_1", "PROGRESS.md")
	if err := os.MkdirAll(filepath.Dir(progPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeAtomicMode(progPath, []byte("# PROGRESS\nStatus: WORKING\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(progPath, baseTime, baseTime); err != nil {
		t.Fatal(err)
	}
	if err := saveWorkers(WorkersDoc{
		Version: currentWorkersVersion,
		Workers: []WorkerRecord{
			{
				WorkerKey:    "wk_stuck_1",
				ProjectID:    projID,
				Role:         "implementer",
				ProgressPath: progPath,
				WorkerStatus: "working",
				CreatedAt:    baseTime.UnixMilli(),
				UpdatedAt:    baseTime.UnixMilli(),
			},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// 3. At +4min: neither worker nor Lead should be stuck.
	rep4m := DetectStuckAndBreakers(baseTime.Add(4*time.Minute), projID, defaultBreakerConfig(), false)
	if len(rep4m.StuckWorkers) != 0 || rep4m.LeadStuck != nil {
		t.Fatalf("expected no stuck states at +4m, got %+v", rep4m)
	}

	// 4. At +6min: Lead idle >= 5min with active worker -> lead_stuck (worker still not stuck).
	rep6m := DetectStuckAndBreakers(baseTime.Add(6*time.Minute), projID, defaultBreakerConfig(), false)
	if len(rep6m.StuckWorkers) != 0 {
		t.Fatalf("expected worker not stuck at +6m, got %+v", rep6m.StuckWorkers)
	}
	if rep6m.LeadStuck == nil || rep6m.LeadStuck.Status != "lead_stuck" || rep6m.LeadStuck.Reason != "lead_stuck_5m" {
		t.Fatalf("expected lead_stuck (lead_stuck_5m) at +6m, got %+v", rep6m.LeadStuck)
	}

	// 5. At +16min via CLI `jh lead check --apply --now-ms`: worker becomes stuck (worker_stuck_15m) & Lead becomes lead_stuck.
	sim16m := baseTime.Add(16 * time.Minute).UnixMilli()
	code, out := captureStdout(t, func() int {
		return runLead([]string{"check", "--project", projID, "--apply", "--now-ms", itoa64(sim16m)})
	})
	if code != 0 {
		t.Fatalf("lead check failed (%d): %s", code, out)
	}
	if !strings.Contains(out, `"worker_stuck_15m"`) || !strings.Contains(out, `"lead_stuck_5m"`) {
		t.Fatalf("expected worker_stuck_15m and lead_stuck_5m in report: %s", out)
	}
	wAfter, ok := findWorkerByKey("wk_stuck_1")
	if !ok || wAfter.WorkerStatus != "stuck" {
		t.Fatalf("expected wk_stuck_1 persisted as stuck, got %+v", wAfter)
	}
	lAfter, ok := loadLeadLedger(projID)
	if !ok || lAfter.Status != "lead_stuck" {
		t.Fatalf("expected Lead ledger persisted as lead_stuck, got %+v", lAfter)
	}

	// 6. Circuit breaker: 3x same error trips on 3rd occurrence.
	for i := 1; i <= 2; i++ {
		code, out = captureStdout(t, func() int {
			return runLead([]string{"record-error", "--project", projID, "--fingerprint", "go-test-panic"})
		})
		if code != 0 {
			t.Fatalf("record-error #%d should not trip yet: %s", i, out)
		}
	}
	code, out = captureStdout(t, func() int {
		return runLead([]string{"record-error", "--project", projID, "--fingerprint", "go-test-panic"})
	})
	if code == 0 || !strings.Contains(out, `"circuit_breaker_tripped"`) {
		t.Fatalf("expected circuit_breaker_tripped on 3rd error, got (%d): %s", code, out)
	}

	// 7. Checkpoint triggers at >= 60% context or >= 2 compactions.
	code, out = captureStdout(t, func() int {
		return runLead([]string{"checkpoint", "--project", projID, "--context-pct", "62", "--compactions", "1"})
	})
	if code != 0 || !strings.Contains(out, `"checkpointRequired":true`) {
		t.Fatalf("expected checkpointRequired=true at 62%% context, got (%d): %s", code, out)
	}

	// 8. Max 4 parallel active workers enforced in delegate.
	repo := initLeadTempRepo(t)
	_ = saveWorkers(WorkersDoc{
		Version: currentWorkersVersion,
		Workers: []WorkerRecord{
			{WorkerKey: "wk_p1", ProjectID: projID, WorkerStatus: "working"},
			{WorkerKey: "wk_p2", ProjectID: projID, WorkerStatus: "working"},
			{WorkerKey: "wk_p3", ProjectID: projID, WorkerStatus: "spawning"},
			{WorkerKey: "wk_p4", ProjectID: projID, WorkerStatus: "needs_input"},
		},
	})
	// Save a project so --project resolves to projID.
	saveProjects(ProjectsDoc{
		Version: currentProjectsVersion,
		Projects: []Project{
			{ID: projID, Name: "Stuck Test", Folders: []Folder{{Path: repo, Role: "primary"}}},
		},
	}, false)
	code, out = captureStdout(t, func() int {
		return runAgentDelegate([]string{
			"--task", "Fifth parallel worker",
			"--gate", "true",
			"--project", projID,
			"--repo", repo,
		})
	})
	if code == 0 || !strings.Contains(out, `"max_parallel_workers"`) {
		t.Fatalf("expected max_parallel_workers rejection for 5th active worker, got (%d): %s", code, out)
	}
}

func itoa64(v int64) string {
	return strconv.FormatInt(v, 10)
}
