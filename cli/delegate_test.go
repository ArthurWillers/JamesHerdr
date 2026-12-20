package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func initDelegateTempGitRepo(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit := func(args ...string) {
		t.Helper()
		_, stderr, err := gitExec(dir, args...)
		if err != nil {
			t.Fatalf("git %v failed: %v (%s)", args, err, stderr)
		}
	}
	runGit("init", "-b", "main")
	runGit("config", "user.email", "test@jamesherdr.local")
	runGit("config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".env.example"), []byte("APP_ENV=test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".env.secret"), []byte("SECRET_KEY=supersecret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit("add", "README.md", ".env.example")
	runGit("commit", "-m", "initial")
}

func TestDelegateFlagParsingAndAgentJSONErrors(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	prevAgent := agentMode
	agentMode = true
	defer func() { agentMode = prevAgent }()

	// Usage strings must include "status" and "sync-agents".
	if !strings.Contains(projectUsage, "status") || !strings.Contains(projectUsage, "sync-agents") {
		t.Fatalf("projectUsage missing status/sync-agents: %q", projectUsage)
	}
	code, helpOut := captureStdout(t, func() int {
		printHelp()
		return 0
	})
	if code != 0 || !strings.Contains(helpOut, "project <") || !strings.Contains(helpOut, "status") || !strings.Contains(helpOut, "sync-agents") {
		t.Fatalf("printHelp missing project status/sync-agents: %s", helpOut)
	}
	for _, want := range []string{"delegate", "workers", "merge-worker", "resume", "handoff", "lead <", "mcp"} {
		if !strings.Contains(helpOut, want) {
			t.Fatalf("printHelp missing %q", want)
		}
	}

	// --help exits 0 without side effects.
	code, raw := captureStdout(t, func() int {
		return runAgent([]string{"delegate", "--help"})
	})
	if code != 0 || !strings.Contains(raw, "Usage: james-herdr agent delegate") {
		t.Fatalf("delegate --help unexpected: code=%d out=%s", code, raw)
	}

	// Missing --task returns structured JSON error.
	code, raw = captureStdout(t, func() int {
		return runAgent([]string{"delegate", "--gate", "true"})
	})
	if code == 0 {
		t.Fatalf("expected non-zero exit when --task is missing")
	}
	var env map[string]any
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		t.Fatalf("expected JSON envelope, got %q: %v", raw, err)
	}
	if ok, _ := env["ok"].(bool); ok {
		t.Fatalf("expected ok=false, got %v", env)
	}
	errObj, _ := env["error"].(map[string]any)
	if errObj == nil || errObj["code"] == "" {
		t.Fatalf("expected structured error object, got %v", env)
	}

	// Invalid --mode returns usage error.
	code, raw = captureStdout(t, func() int {
		return runAgent([]string{"delegate", "--task", "x", "--mode", "bogus", "--gate", "true"})
	})
	if code == 0 {
		t.Fatalf("expected non-zero exit on invalid --mode")
	}
	env = map[string]any{}
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		t.Fatalf("expected JSON envelope for invalid --mode: %v", err)
	}
	if errObj, _ := env["error"].(map[string]any); errObj == nil || errObj["code"] != "usage" {
		t.Fatalf("expected error.code=usage, got %v", env)
	}

	// Unknown flag returns usage error.
	code, raw = captureStdout(t, func() int {
		return runAgent([]string{"delegate", "--task", "x", "--not-a-real-flag"})
	})
	if code == 0 {
		t.Fatalf("expected non-zero exit on unknown flag")
	}
	env = map[string]any{}
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		t.Fatalf("expected JSON envelope for unknown flag: %v", err)
	}
	if errObj, _ := env["error"].(map[string]any); errObj == nil || errObj["code"] != "usage" {
		t.Fatalf("expected error.code=usage for unknown flag, got %v", env)
	}

	// Write role without --gate and without project DefaultQualityGate must fail.
	repo := filepath.Join(home, "repo-nogate")
	initDelegateTempGitRepo(t, repo)
	proj := Project{
		ID:      "proj_m14_nogate",
		Name:    "NoGate",
		Folders: []Folder{{Path: repo, Label: "main"}},
	}
	saveProjects(ProjectsDoc{Version: currentProjectsVersion, Projects: []Project{proj}}, true)
	code, raw = captureStdout(t, func() int {
		return runAgent([]string{"delegate", "--project", proj.ID, "--task", "Write code", "--request-id", "req-nogate"})
	})
	if code == 0 {
		t.Fatalf("expected non-zero exit when write role has no quality gate")
	}
	env = map[string]any{}
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		t.Fatalf("expected JSON envelope for missing gate: %v", err)
	}
	if ok, _ := env["ok"].(bool); ok {
		t.Fatalf("expected ok=false for missing gate, got %v", env)
	}
}

func TestDelegateTempWorktreeEnvPermissionsAndProgress(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	prevAgent := agentMode
	agentMode = true
	defer func() { agentMode = prevAgent }()

	repo := filepath.Join(home, "repo-wt")
	wtBase := filepath.Join(home, "custom-worktrees")
	initDelegateTempGitRepo(t, repo)

	proj := Project{
		ID:                 "proj_m14_wt",
		Name:               "M14WT",
		Folders:            []Folder{{Path: repo, Label: "main"}},
		WorktreeBase:       wtBase,
		DefaultQualityGate: "true",
		EnvPatterns:        []string{".env.example"},
	}
	saveProjects(ProjectsDoc{Version: currentProjectsVersion, Projects: []Project{proj}}, true)

	code, raw := captureStdout(t, func() int {
		return runAgent([]string{
			"delegate",
			"--project", proj.ID,
			"--task", "Add health endpoint",
			"--request-id", "req-m14-wt-1",
		})
	})
	if code != 0 {
		t.Fatalf("delegate failed (code=%d): %s", code, raw)
	}

	var env struct {
		OK   bool `json:"ok"`
		Data struct {
			WorkerKey    string   `json:"workerKey"`
			Branch       string   `json:"branch"`
			WorktreePath string   `json:"worktreePath"`
			ProgressPath string   `json:"progressPath"`
			Status       string   `json:"status"`
			BaseSHA      string   `json:"baseSha"`
			EnvCopied    []string `json:"envCopied"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		t.Fatalf("unmarshal delegate JSON: %v (raw=%s)", err, raw)
	}
	if !env.OK || env.Data.WorkerKey == "" || !strings.HasPrefix(env.Data.Branch, "jh/") {
		t.Fatalf("unexpected delegate response: %+v", env)
	}
	if isPathWithin(env.Data.WorktreePath, repo) {
		t.Fatalf("worktree must be outside repo: wt=%s repo=%s", env.Data.WorktreePath, repo)
	}
	if !isPathWithin(env.Data.WorktreePath, wtBase) {
		t.Fatalf("worktree should live under configured WorktreeBase %s, got %s", wtBase, env.Data.WorktreePath)
	}

	// .env.example copied with mode 0600; .env.secret NOT copied.
	copiedEnv := filepath.Join(env.Data.WorktreePath, ".env.example")
	info, err := os.Stat(copiedEnv)
	if err != nil {
		t.Fatalf("expected .env.example copied to worktree: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions on copied env file, got %o", info.Mode().Perm())
	}
	if _, err := os.Stat(filepath.Join(env.Data.WorktreePath, ".env.secret")); !os.IsNotExist(err) {
		t.Fatalf(".env.secret must not be copied when outside allowlist")
	}

	// PROGRESS.md written with base SHA.
	progBytes, err := os.ReadFile(env.Data.ProgressPath)
	if err != nil {
		t.Fatalf("expected PROGRESS.md at %s: %v", env.Data.ProgressPath, err)
	}
	if env.Data.BaseSHA != "" && !strings.Contains(string(progBytes), env.Data.BaseSHA) {
		t.Fatalf("expected PROGRESS.md to contain baseSha %s, got:\n%s", env.Data.BaseSHA, string(progBytes))
	}

	// Worktree must be locked with jh:<workerKey>:<request-id>.
	wts, err := parseGitWorktreesPorcelainZ(repo)
	if err != nil {
		t.Fatalf("parseGitWorktreesPorcelainZ: %v", err)
	}
	foundLock := false
	for _, w := range wts {
		if normPath(w.Path) == normPath(env.Data.WorktreePath) {
			if !w.Locked || !strings.HasPrefix(w.LockMsg, "jh:"+env.Data.WorkerKey+":") {
				t.Fatalf("expected jh lock reason, got locked=%v reason=%q", w.Locked, w.LockMsg)
			}
			foundLock = true
		}
	}
	if !foundLock {
		t.Fatalf("created worktree %s not found in git worktree list", env.Data.WorktreePath)
	}
}

func TestDelegateWorkerStateTransitionsAndWorkersJSON(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	prevAgent := agentMode
	agentMode = true
	defer func() { agentMode = prevAgent }()

	saveProjects(ProjectsDoc{
		Version: currentProjectsVersion,
		Projects: []Project{{
			ID:   "proj_m14_trans",
			Name: "M14Trans",
		}},
	}, true)

	rec := WorkerRecord{
		WorkerKey:    "wk-m14-trans",
		ProjectID:    "proj_m14_trans",
		Role:         "worker",
		Branch:       "jh/m14-trans",
		WorktreePath: filepath.Join(home, "wt-trans"),
		WorkerStatus: "spawning",
	}
	if err := upsertWorker(rec); err != nil {
		t.Fatal(err)
	}

	transitions := []string{"working", "needs_input", "stuck", "done", "merged"}
	for _, st := range transitions {
		if err := updateWorkerStatus(rec.WorkerKey, st); err != nil {
			t.Fatalf("updateWorkerStatus(%s): %v", st, err)
		}
		got, ok := findWorkerByKey(rec.WorkerKey)
		if !ok || got.WorkerStatus != st {
			t.Fatalf("expected status %q, got ok=%v rec=%+v", st, ok, got)
		}
	}

	code, raw := captureStdout(t, func() int {
		return runAgent([]string{"workers", "--project", "proj_m14_trans"})
	})
	if code != 0 {
		t.Fatalf("agent workers failed (code=%d): %s", code, raw)
	}
	var env struct {
		OK   bool `json:"ok"`
		Data struct {
			Workers []WorkerRecord `json:"workers"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		t.Fatalf("unmarshal workers JSON: %v", err)
	}
	if !env.OK || len(env.Data.Workers) != 1 || env.Data.Workers[0].WorkerStatus != "merged" {
		t.Fatalf("unexpected workers JSON output: %+v", env)
	}
}

func TestMCPToolsListAndDelegateDryRun(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	repo := filepath.Join(home, "repo-mcp")
	initDelegateTempGitRepo(t, repo)
	proj := Project{
		ID:                 "proj_m14_mcp",
		Name:               "M14MCP",
		Folders:            []Folder{{Path: repo, Label: "main"}},
		DefaultQualityGate: "true",
	}
	saveProjects(ProjectsDoc{Version: currentProjectsVersion, Projects: []Project{proj}}, true)

	var inBuf bytes.Buffer
	var outBuf bytes.Buffer

	reqs := []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"herdr_delegate","arguments":{"project":"proj_m14_mcp","task":"Inspect dry run","dry_run":true}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"herdr_delegate","arguments":{"project":"proj_m14_mcp"}}}`,
	}
	for _, r := range reqs {
		inBuf.WriteString(r + "\n")
	}

	srv := NewMCPServer(&inBuf, &outBuf)
	if err := srv.Serve(context.Background()); err != nil {
		t.Fatalf("MCP Serve failed: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(outBuf.String()), "\n")
	if len(lines) < 4 {
		t.Fatalf("expected 4 JSON-RPC responses, got %d:\n%s", len(lines), outBuf.String())
	}

	// Response 2: tools/list must expose all 8 herdr_* tools with inputSchema.
	var listResp struct {
		Result struct {
			Tools []mcpToolDef `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &listResp); err != nil {
		t.Fatalf("unmarshal tools/list: %v", err)
	}
	gotTools := map[string]bool{}
	for _, td := range listResp.Result.Tools {
		if td.InputSchema == nil {
			t.Fatalf("tool %s missing inputSchema", td.Name)
		}
		if td.Annotations == nil {
			t.Fatalf("tool %s missing annotations", td.Name)
		}
		gotTools[td.Name] = true
	}
	for _, want := range []string{
		"herdr_project_context", "herdr_delegate", "herdr_workers", "herdr_merge_worker",
		"herdr_send", "herdr_resume", "herdr_handoff", "herdr_batch",
	} {
		if !gotTools[want] {
			t.Fatalf("tools/list missing %q", want)
		}
	}

	// Response 3: herdr_delegate dryRun succeeds without creating worktree.
	var dryResp struct {
		Result mcpCallToolResult `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[2]), &dryResp); err != nil {
		t.Fatalf("unmarshal dryRun response: %v", err)
	}
	if dryResp.Result.IsError {
		t.Fatalf("expected dryRun success, got error: %+v", dryResp.Result)
	}
	if len(workersForProject(proj.ID)) != 0 {
		t.Fatalf("dryRun must not register workers")
	}

	// Response 4: herdr_delegate missing task returns isError=true.
	var errResp struct {
		Result mcpCallToolResult `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[3]), &errResp); err != nil {
		t.Fatalf("unmarshal error response: %v", err)
	}
	if !errResp.Result.IsError {
		t.Fatalf("expected isError=true when task is missing, got %+v", errResp.Result)
	}
}

func TestHarnessMCPRegisterAndTrust(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	prevAgent := agentMode
	agentMode = true
	defer func() { agentMode = prevAgent }()

	// Seed pre-existing servers in Antigravity and Codex to ensure non-destructive merge.
	agyCfg := filepath.Join(home, ".gemini", "config", "mcp_config.json")
	if err := os.MkdirAll(filepath.Dir(agyCfg), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agyCfg, []byte(`{"mcpServers":{"stitch":{"serverUrl":"https://stitch.googleapis.com/mcp"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	codexCfg := filepath.Join(home, ".codex", "config.toml")
	if err := os.MkdirAll(filepath.Dir(codexCfg), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(codexCfg, []byte("model = \"gpt-5\"\n\n[mcp_servers.existing]\ncommand = \"/bin/echo\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Dry-run on claude must not create ~/.claude.json.
	code, raw := captureStdout(t, func() int {
		return runHarness([]string{"mcp", "register", "--harness", "claude", "--dry-run", "--command", "/usr/local/bin/james-herdr"})
	})
	if code != 0 {
		t.Fatalf("dry-run register failed: %s", raw)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude.json")); !os.IsNotExist(err) {
		t.Fatalf("dry-run must not write ~/.claude.json")
	}

	// Register across all supported file-backed harnesses.
	for _, h := range []string{"antigravity", "claude", "codex", "opencode", "cursor", "qwen", "kimi"} {
		code, raw := captureStdout(t, func() int {
			return runHarness([]string{"mcp", "register", "--harness", h, "--command", "/usr/local/bin/james-herdr"})
		})
		if code != 0 {
			t.Fatalf("register %s failed (code=%d): %s", h, code, raw)
		}
		var env struct {
			OK   bool `json:"ok"`
			Data struct {
				Results []mcpRegisterEntry `json:"results"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(raw), &env); err != nil || !env.OK || len(env.Data.Results) != 1 {
			t.Fatalf("unexpected register JSON for %s: %s", h, raw)
		}
		if env.Data.Results[0].Status != "registered" {
			t.Fatalf("expected registered for %s, got %+v", h, env.Data.Results[0])
		}
	}

	// Antigravity preserved existing "stitch" server and added "james-herdr".
	agyBytes, err := os.ReadFile(agyCfg)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(agyBytes), `"stitch"`) || !strings.Contains(string(agyBytes), `"james-herdr"`) {
		t.Fatalf("antigravity config missing existing or new server: %s", string(agyBytes))
	}

	// Codex preserved existing [mcp_servers.existing] and added [mcp_servers.james-herdr].
	codexBytes, err := os.ReadFile(codexCfg)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(codexBytes), "[mcp_servers.existing]") || !strings.Contains(string(codexBytes), "[mcp_servers.james-herdr]") {
		t.Fatalf("codex config missing existing or new section: %s", string(codexBytes))
	}

	// Qwen must write trust: false (never auto-trust).
	qwenBytes, err := os.ReadFile(filepath.Join(home, ".qwen", "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(qwenBytes), `"trust": false`) {
		t.Fatalf("expected qwen MCP entry to enforce trust=false, got: %s", string(qwenBytes))
	}

	// Pi returns manual_only without inventing a config file.
	code, raw = captureStdout(t, func() int {
		return runHarness([]string{"mcp", "register", "--harness", "pi", "--command", "/usr/local/bin/james-herdr"})
	})
	if code != 0 || !strings.Contains(raw, `"manual_only"`) {
		t.Fatalf("expected manual_only for pi, got code=%d raw=%s", code, raw)
	}

	// Unregister removes james-herdr cleanly while keeping existing entries.
	for _, h := range []string{"antigravity", "codex"} {
		code, raw := captureStdout(t, func() int {
			return runHarness([]string{"mcp", "unregister", "--harness", h})
		})
		if code != 0 || !strings.Contains(raw, `"removed"`) {
			t.Fatalf("unregister %s failed: code=%d raw=%s", h, code, raw)
		}
	}
	agyAfter, _ := os.ReadFile(agyCfg)
	if strings.Contains(string(agyAfter), `"james-herdr"`) || !strings.Contains(string(agyAfter), `"stitch"`) {
		t.Fatalf("antigravity unregister corrupted config: %s", string(agyAfter))
	}
	codexAfter, _ := os.ReadFile(codexCfg)
	if strings.Contains(string(codexAfter), "[mcp_servers.james-herdr]") || !strings.Contains(string(codexAfter), "[mcp_servers.existing]") {
		t.Fatalf("codex unregister corrupted config: %s", string(codexAfter))
	}
}

func TestAuditFixesCoverage(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	prevAgent := agentMode
	agentMode = true
	defer func() { agentMode = prevAgent }()

	repoDir := filepath.Join(home, "repo-audit")
	initDelegateTempGitRepo(t, repoDir)
	wtBase := filepath.Join(home, "wt-audit")

	// 1. Forbidden env files (*.production, *PROD*, *.pem, sk_live_*) must NEVER be copied even with wildcard allowlist.
	_ = os.WriteFile(filepath.Join(repoDir, ".env.production"), []byte("APP_ENV=prod\n"), 0o600)
	_ = os.WriteFile(filepath.Join(repoDir, ".env.PROD.local"), []byte("APP_ENV=prod\n"), 0o600)
	_ = os.WriteFile(filepath.Join(repoDir, "cert.pem"), []byte("PRIVATE KEY\n"), 0o600)
	_ = os.WriteFile(filepath.Join(repoDir, ".env.local"), []byte("STRIPE=sk_live_123456\n"), 0o600)
	_ = os.WriteFile(filepath.Join(repoDir, ".env.test"), []byte("APP_ENV=test\n"), 0o644)

	dstDir := filepath.Join(home, "env-dst")
	_ = os.MkdirAll(dstDir, 0o755)
	copied, err := copyEnvAllowlist(repoDir, dstDir, []string{".env*", "*.pem"})
	if err != nil {
		t.Fatalf("copyEnvAllowlist error: %v", err)
	}
	for _, forbidden := range []string{".env.production", ".env.PROD.local", "cert.pem", ".env.local"} {
		if _, err := os.Stat(filepath.Join(dstDir, forbidden)); !os.IsNotExist(err) {
			t.Fatalf("forbidden env file %s must NOT be copied (copied=%v)", forbidden, copied)
		}
	}
	if _, err := os.Stat(filepath.Join(dstDir, ".env.test")); err != nil {
		t.Fatalf("safe .env.test should be copied: %v", err)
	}

	// 2. --no-worktree rejected for implementer, accepted for researcher, not quarantined by reconcile.
	proj := Project{
		ID:           "proj_audit",
		Name:         "AuditProj",
		Folders:      []Folder{{Path: repoDir}},
		WorktreeBase: wtBase,
	}
	saveProjects(ProjectsDoc{Version: currentProjectsVersion, Projects: []Project{proj}}, true)

	code, raw := captureStdout(t, func() int {
		return runAgentDelegate([]string{
			"--project", proj.ID,
			"--task", "write code",
			"--role", "implementer",
			"--gate", "true",
			"--no-worktree",
		})
	})
	if code == 0 || !strings.Contains(raw, `"invalid_flag"`) {
		t.Fatalf("expected --no-worktree rejected for implementer, got code=%d raw=%s", code, raw)
	}

	code, raw = captureStdout(t, func() int {
		return runAgentDelegate([]string{
			"--project", proj.ID,
			"--task", "research docs",
			"--role", "researcher",
			"--no-worktree",
			"--request-id", "req-audit-nowt",
		})
	})
	if code != 0 {
		t.Fatalf("expected --no-worktree researcher to succeed, got code=%d raw=%s", code, raw)
	}
	rep := reconcileWorkers(proj.ID, []string{repoDir}, nil)
	if len(rep.Quarantine) != 0 {
		t.Fatalf("expected --no-worktree worker not quarantined, got %+v", rep.Quarantine)
	}

	// 3. gateLogFailLineRe catches FAILED even with exit code 0, and runQualityGate sanitizes host secrets.
	t.Setenv("AWS_SECRET_ACCESS_KEY", "super-secret-host-key")
	gRes := runQualityGate(WorkerRecord{
		WorkerKey:    "wk_gate_audit",
		WorktreePath: repoDir,
		Gate:         `echo "FAILED test_foo.py::test_bar" && echo "SECRET=$AWS_SECRET_ACCESS_KEY"`,
	}, map[string]string{"JAMES_WORKER_KEY": "wk_gate_audit"}, 10*time.Second)
	if gRes.Passed {
		t.Fatalf("expected gate verdict fail on FAILED line even with exit 0: %+v", gRes)
	}
	if strings.Contains(gRes.Tail, "super-secret-host-key") {
		t.Fatalf("runQualityGate leaked host AWS_SECRET_ACCESS_KEY into gate env!")
	}

	// 4. agent send enforces --request-id when JAMES_AGENT_ROLE=lead.
	t.Setenv("JAMES_AGENT_ROLE", "lead")
	code, raw = captureStdout(t, func() int {
		return runAgent([]string{"send", "t1", "hello"})
	})
	if code == 0 || !strings.Contains(raw, `"missing_request_id"`) {
		t.Fatalf("expected lead agent send without --request-id to fail, got code=%d raw=%s", code, raw)
	}

	// 5. lead init creates task.md, progress.md, decisions.md, lead-state.md with 0600.
	code, raw = captureStdout(t, func() int {
		return runLead([]string{"init", "--project", proj.ID})
	})
	if code != 0 {
		t.Fatalf("lead init failed: code=%d raw=%s", code, raw)
	}
	for _, fn := range []string{"task.md", "progress.md", "decisions.md", "lead-state.md"} {
		p := filepath.Join(leadProjectDir(proj.ID), fn)
		info, err := os.Stat(p)
		if err != nil {
			t.Fatalf("expected lead markdown ledger %s: %v", fn, err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("expected 0600 on %s, got %o", fn, info.Mode().Perm())
		}
	}

	// 6. discard-worker requires --confirm, saves refs/wt-backup/<branch> without touching refs/stash, marks discarded.
	code, raw = captureStdout(t, func() int {
		return runAgentDelegate([]string{
			"--project", proj.ID,
			"--task", "temp discard test",
			"--role", "implementer",
			"--gate", "true",
			"--slug", "discard-me",
			"--request-id", "req-audit-discard",
		})
	})
	if code != 0 {
		t.Fatalf("delegate for discard test failed: code=%d raw=%s", code, raw)
	}
	var delResp struct {
		Data struct {
			WorkerKey    string `json:"workerKey"`
			Branch       string `json:"branch"`
			WorktreePath string `json:"worktreePath"`
		} `json:"data"`
	}
	_ = json.Unmarshal([]byte(raw), &delResp)
	_ = os.WriteFile(filepath.Join(delResp.Data.WorktreePath, "uncommitted.txt"), []byte("wip work\n"), 0o644)

	code, raw = captureStdout(t, func() int {
		return runAgentDiscardWorker([]string{delResp.Data.WorkerKey})
	})
	if code == 0 || !strings.Contains(raw, `"confirmation_required"`) {
		t.Fatalf("expected confirmation_required without --confirm, got code=%d raw=%s", code, raw)
	}

	code, raw = captureStdout(t, func() int {
		return runAgentDiscardWorker([]string{delResp.Data.WorkerKey, "--confirm"})
	})
	if code != 0 || !strings.Contains(raw, `"refs/wt-backup/`) {
		t.Fatalf("expected discard-worker with backupRef, got code=%d raw=%s", code, raw)
	}
	if _, err := os.Stat(delResp.Data.WorktreePath); !os.IsNotExist(err) {
		t.Fatalf("expected discarded worktree removed")
	}
	if rec, ok := findWorkerByKey(delResp.Data.WorkerKey); !ok || rec.WorkerStatus != "discarded" {
		t.Fatalf("expected worker status discarded, got ok=%v rec=%+v", ok, rec)
	}

	// 7. MCP batch forbids herdr_handoff and herdr_resume; herdr_workers supports pagination.
	var mcpOut bytes.Buffer
	srv := NewMCPServer(strings.NewReader(""), &mcpOut)
	for _, forbidden := range []string{"herdr_handoff", "herdr_resume", "herdr_merge_worker"} {
		res := srv.CallTool(context.Background(), "herdr_batch", map[string]any{
			"steps": []map[string]any{{"tool": forbidden, "args": map[string]any{"worker_key": "wk_1"}}},
		}, nil)
		if !res.IsError || !strings.Contains(res.Content[0].Text, "batch_tool_forbidden") {
			t.Fatalf("expected batch_tool_forbidden for %s, got %+v", forbidden, res)
		}
	}
	pageRes := srv.CallTool(context.Background(), "herdr_workers", map[string]any{
		"project_id": proj.ID,
		"limit":      1,
		"cursor":     0,
	}, nil)
	if pageRes.IsError {
		t.Fatalf("herdr_workers pagination failed: %+v", pageRes)
	}
	pData := pageRes.StructuredContent["data"].(map[string]any)
	if pData["total_count"] != 2 || pData["has_more"] != true || pData["next_cursor"] != 1 {
		t.Fatalf("unexpected pagination metadata: %+v", pData)
	}
}

func TestDelegateEngineHarnessValidation(t *testing.T) {
	runCapture := func(args []string) (int, string) {
		prevAgent := agentMode
		prevSink := outputSink
		var buf bytes.Buffer
		agentMode = true
		outputSink = &buf
		code := runAgentDelegate(args)
		agentMode = prevAgent
		outputSink = prevSink
		return code, buf.String()
	}

	// Unsupported engine value
	code, out := runCapture([]string{"--engine", "bogus", "do work"})
	if code == 0 || !strings.Contains(out, "Unsupported delegate engine") {
		t.Fatalf("expected invalid engine error, code=%d out=%s", code, out)
	}

	// Claude does not expose native subagents -> clear not_supported error
	code, out = runCapture([]string{"--engine", "harness", "--cli", "claude", "do work"})
	if code == 0 || !strings.Contains(out, "not_supported") {
		t.Fatalf("expected not_supported for claude --engine harness, code=%d out=%s", code, out)
	}

	// Antigravity supports native subagents -> returns structured ready payload
	code, out = runCapture([]string{"--engine", "harness", "--cli", "agy", "--role", "researcher", "map repo"})
	if code != 0 || !strings.Contains(out, `"engine":"harness"`) || !strings.Contains(out, `"memoryOnExitNote"`) {
		t.Fatalf("expected harness delegation ready payload for agy, code=%d out=%s", code, out)
	}
}

func TestParentSpaceIDFromState(t *testing.T) {
	st := StateDoc{
		Spaces: []SpaceInfo{
			{ID: "sp_inactive", Active: false},
			{ID: "sp_active", Active: true},
		},
	}
	if got := parentSpaceIDFromState(st, "sp_fallback"); got != "sp_active" {
		t.Fatalf("expected sp_active, got %q", got)
	}
	if got := parentSpaceIDFromState(StateDoc{}, "sp_fallback"); got != "sp_fallback" {
		t.Fatalf("expected sp_fallback, got %q", got)
	}
}
