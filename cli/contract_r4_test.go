package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMCPPermissionCeilingAndAudit(t *testing.T) {
	setupTestEnv(t)

	// Worker ceiling: denied merge and delegate, attempt recorded in mcp-audit.jsonl.
	t.Setenv("JAMES_WORKER_KEY", "wk-limited")
	t.Setenv("JAMES_PERMISSION_LEVEL", "worker")
	if err := saveWorkers(WorkersDoc{
		Version: currentWorkersVersion,
		Workers: []WorkerRecord{{
			WorkerKey:       "wk-limited",
			Role:            "implementer",
			PermissionLevel: "worker",
			WorkerStatus:    "working",
		}},
	}); err != nil {
		t.Fatalf("saveWorkers: %v", err)
	}

	if env := checkMCPPermissionCeiling("herdr_merge_worker"); env == nil {
		t.Fatalf("expected worker to be denied herdr_merge_worker")
	} else if env["ok"] != false {
		t.Fatalf("expected structured error envelope, got %+v", env)
	}
	if env := checkMCPPermissionCeiling("herdr_delegate"); env == nil {
		t.Fatalf("expected worker to be denied herdr_delegate")
	}

	auditBytes, err := os.ReadFile(filepath.Join(dataDir(), "mcp-audit.jsonl"))
	if err != nil {
		t.Fatalf("expected mcp-audit.jsonl to be written: %v", err)
	}
	if !strings.Contains(string(auditBytes), `"permission_denied"`) || !strings.Contains(string(auditBytes), `"herdr_merge_worker"`) {
		t.Fatalf("unexpected audit log contents: %s", string(auditBytes))
	}

	// Delegate-level caller can delegate, cannot merge.
	t.Setenv("JAMES_WORKER_KEY", "wk-del")
	t.Setenv("JAMES_PERMISSION_LEVEL", "delegate")
	if env := checkMCPPermissionCeiling("herdr_delegate"); env != nil {
		t.Fatalf("expected delegate caller to allow herdr_delegate, got %+v", env)
	}
	if env := checkMCPPermissionCeiling("herdr_merge_worker"); env == nil {
		t.Fatalf("expected delegate caller to be denied herdr_merge_worker")
	}

	// User-created Lead (no worker env vars) has full access.
	t.Setenv("JAMES_WORKER_KEY", "")
	t.Setenv("JAMES_PERMISSION_LEVEL", "")
	if env := checkMCPPermissionCeiling("herdr_merge_worker"); env != nil {
		t.Fatalf("expected user Lead to allow herdr_merge_worker, got %+v", env)
	}
}

func TestAgentGitHooksDisabledByDefault(t *testing.T) {
	setupTestEnv(t)

	repo := t.TempDir()
	if _, _, err := gitExec(repo, "init"); err != nil {
		t.Fatalf("git init: %v", err)
	}
	if _, _, err := gitExec(repo, "config", "user.email", "t@example.com"); err != nil {
		t.Fatalf("git config email: %v", err)
	}
	if _, _, err := gitExec(repo, "config", "user.name", "Test"); err != nil {
		t.Fatalf("git config name: %v", err)
	}

	// Install a pre-commit hook that creates a marker file and fails.
	hookPath := filepath.Join(repo, ".git", "hooks", "pre-commit")
	marker := filepath.Join(repo, "hook-ran.txt")
	script := "#!/bin/sh\necho ran > " + marker + "\nexit 1\n"
	if err := os.WriteFile(hookPath, []byte(script), 0o755); err != nil {
		t.Fatalf("write hook: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatalf("write a.txt: %v", err)
	}
	if _, _, err := gitExec(repo, "add", "a.txt"); err != nil {
		t.Fatalf("git add: %v", err)
	}

	// Default (allowHooks=false): commit succeeds and hook does NOT run.
	if _, stderr, err := gitExecHooks(repo, false, "commit", "-m", "no hooks"); err != nil {
		t.Fatalf("expected commit without hooks to succeed, got %v: %s", err, stderr)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatalf("expected hook NOT to run when allowHooks=false")
	}

	// Opt-in (allowHooks=true): hook runs and blocks the commit.
	if err := os.WriteFile(filepath.Join(repo, "b.txt"), []byte("world\n"), 0o644); err != nil {
		t.Fatalf("write b.txt: %v", err)
	}
	if _, _, err := gitExec(repo, "add", "b.txt"); err != nil {
		t.Fatalf("git add b.txt: %v", err)
	}
	if _, _, err := gitExecHooks(repo, true, "commit", "-m", "with hooks"); err == nil {
		t.Fatalf("expected commit with allowHooks=true to fail due to pre-commit hook")
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("expected hook to run when allowHooks=true")
	}
}

func TestAgentSessionEnvHygiene(t *testing.T) {
	hostEnv := []string{
		"HOME=/home/test",
		"PATH=/usr/bin",
		"CLAUDECODE=1",
		"CLAUDE_CODE_SESSION_ID=abc",
		"CODEX_THREAD_ID=xyz",
		"OPENCODE_SERVER=http://127.0.0.1",
		"AGY_CONVERSATION_ID=123",
		"ANTIGRAVITY_TOKEN=secret",
		"OPENAI_API_KEY=sk-nope",
		"SAFE_VAR=keepme",
	}
	base := map[string]string{
		"JAMES_WORKER_KEY":       "wk-clean",
		"JAMES_PERMISSION_LEVEL": "worker",
	}
	out := mergeSanitizedHostEnv(base, hostEnv)

	for _, stripped := range []string{
		"CLAUDECODE",
		"CLAUDE_CODE_SESSION_ID",
		"CODEX_THREAD_ID",
		"OPENCODE_SERVER",
		"AGY_CONVERSATION_ID",
		"ANTIGRAVITY_TOKEN",
		"OPENAI_API_KEY",
	} {
		if _, exists := out[stripped]; exists {
			t.Fatalf("expected %s to be stripped from worker env", stripped)
		}
	}
	if out["SAFE_VAR"] != "keepme" || out["HOME"] != "/home/test" || out["JAMES_WORKER_KEY"] != "wk-clean" {
		t.Fatalf("expected safe and JAMES_* vars preserved, got %+v", out)
	}
}

func TestRemoteOnFlagContractAndFailure(t *testing.T) {
	machine, stripped, err := extractOnFlag([]string{"--on", "devbox", "snapshot", "--since", "abc"})
	if err != nil {
		t.Fatalf("extractOnFlag: %v", err)
	}
	if machine != "devbox" || strings.Join(stripped, " ") != "snapshot --since abc" {
		t.Fatalf("unexpected extractOnFlag result: machine=%q stripped=%v", machine, stripped)
	}

	if !isAllowedRemoteCommand([]string{"snapshot"}) ||
		!isAllowedRemoteCommand([]string{"harness", "status"}) ||
		!isAllowedRemoteCommand([]string{"harness", "installed"}) ||
		!isAllowedRemoteCommand([]string{"checkpoint", "diff"}) ||
		!isAllowedRemoteCommand([]string{"lead", "status"}) ||
		!isAllowedRemoteCommand([]string{"agent", "workers"}) {
		t.Fatalf("expected allowlisted remote commands to pass")
	}
	if isAllowedRemoteCommand([]string{"todo", "rm"}) {
		t.Fatalf("expected non-allowlisted command to be rejected")
	}

	quoted := buildRemoteCommandLine(true, []string{"checkpoint", "capture", "--id", "a'b"})
	if !strings.Contains(quoted, "jh --agent 'checkpoint' 'capture' '--id' 'a'\"'\"'b'") {
		t.Fatalf("unexpected remote command quoting: %s", quoted)
	}

	// Stubbed remote failure returns structured error cleanly.
	orig := execRemoteFunc
	t.Cleanup(func() { execRemoteFunc = orig })
	execRemoteFunc = func(ctx context.Context, machine string, useAgent bool, args []string) ([]byte, []byte, error) {
		return nil, []byte("ssh: Could not resolve hostname nope.invalid"), errors.New("exit status 255")
	}

	origAgentMode := agentMode
	agentMode = true
	t.Cleanup(func() { agentMode = origAgentMode })

	code, stdout := captureStdout(t, func() int {
		return runRemoteCommand("nope.invalid", true, []string{"snapshot"})
	})
	if code == 0 {
		t.Fatalf("expected non-zero exit code for unreachable machine")
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(stdout), &parsed); err != nil {
		t.Fatalf("expected valid JSON error, got %q: %v", stdout, err)
	}
	if parsed["ok"] != false {
		t.Fatalf("expected ok=false, got %+v", parsed)
	}
}
