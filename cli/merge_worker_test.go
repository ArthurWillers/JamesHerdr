package main

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func gitRunTest(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test User",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test User",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func configureTestGitIdentity(t *testing.T, repoDir string) {
	t.Helper()
	gitRunTest(t, repoDir, "config", "user.name", "Test User")
	gitRunTest(t, repoDir, "config", "user.email", "test@example.com")
}

func makeFakeGitleaks(t *testing.T, dir string, exitCode int, msg string) string {
	t.Helper()
	p := filepath.Join(dir, "fake-gitleaks")
	script := "#!/bin/sh\necho " + "'" + msg + "'\nexit " + string(rune('0'+exitCode)) + "\n"
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func delegateTestWorker(t *testing.T, repo, slug, task, cliName, gate, boundary string) (workerKey, wtPath, branch string) {
	t.Helper()
	args := []string{
		"delegate",
		"--repo", repo,
		"--task", task,
		"--slug", slug,
		"--cli", cliName,
		"--gate", gate,
	}
	if boundary != "" {
		args = append(args, "--boundary", boundary)
	}
	code, out := captureStdout(t, func() int {
		return runAgent(args)
	})
	if code != 0 {
		t.Fatalf("delegate %s failed (code=%d): %s", slug, code, out)
	}
	var resp struct {
		OK   bool `json:"ok"`
		Data struct {
			WorkerKey    string `json:"workerKey"`
			WorktreePath string `json:"worktreePath"`
			Branch       string `json:"branch"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &resp); err != nil || !resp.OK {
		t.Fatalf("invalid delegate response: %s", out)
	}
	return resp.Data.WorkerKey, resp.Data.WorktreePath, resp.Data.Branch
}

func TestMergeWorkerChecklistGatesAndGuards(t *testing.T) {
	tmp := setupTestEnv(t)
	agentMode = true
	defer func() { agentMode = false }()

	repo := filepath.Join(tmp, "repo-checklist")
	baseSHA := initTempGitRepo(t, repo)
	configureTestGitIdentity(t, repo)

	origLookPath := secretScanLookPath
	defer func() { secretScanLookPath = origLookPath }()

	// Delegate a worker restricted to cli/ boundary using claude harness.
	wk, wtPath, _ := delegateTestWorker(t, repo, "feat-check", "Add feature file", "claude", "true", "cli/")

	// Write a file outside boundary AND with trailing whitespace to trigger multiple checklist checks.
	if err := os.WriteFile(filepath.Join(wtPath, "outside.txt"), []byte("bad trailing space   \n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRunTest(t, wtPath, "add", "outside.txt")
	gitRunTest(t, wtPath, "commit", "-m", "outside boundary with trailing ws")

	// 1) Missing gitleaks + same harness reviewer + boundary violation + diff --check failure -> must block & leave base untouched.
	secretScanLookPath = func(file string) (string, error) {
		return "", errors.New("not found")
	}
	code, out := captureStdout(t, func() int {
		return runAgent([]string{
			"merge-worker", wk,
			"--reviewer-cli", "claude",
			"--reviewer-verdict", "approved",
		})
	})
	if code == 0 {
		t.Fatalf("expected checklist failure, got success: %s", out)
	}
	var failResp struct {
		OK    bool `json:"ok"`
		Error struct {
			Code    string `json:"code"`
			Details struct {
				AbortedCleanly bool             `json:"abortedCleanly"`
				FailedItems    []string         `json:"failedItems"`
				Checklist      []MergeCheckItem `json:"checklist"`
			} `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(out), &failResp); err != nil {
		t.Fatalf("failed to parse checklist failure json: %v\n%s", err, out)
	}
	if failResp.Error.Code != "merge_checklist_failed" || !failResp.Error.Details.AbortedCleanly {
		t.Fatalf("unexpected error payload: %+v", failResp.Error)
	}
	statuses := map[string]string{}
	for _, it := range failResp.Error.Details.Checklist {
		statuses[it.Name] = it.Status
	}
	if statuses["reviewer_different_harness_detached"] != "fail" {
		t.Fatalf("expected reviewer same-harness to fail, got %q", statuses["reviewer_different_harness_detached"])
	}
	if statuses["secret_scan"] != "unverified" {
		t.Fatalf("expected missing gitleaks to be unverified, got %q", statuses["secret_scan"])
	}
	if statuses["boundary_check"] != "fail" {
		t.Fatalf("expected boundary_check fail, got %q", statuses["boundary_check"])
	}
	if statuses["git_diff_check"] != "fail" {
		t.Fatalf("expected git_diff_check fail on trailing whitespace, got %q", statuses["git_diff_check"])
	}
	if gotBase := gitRunTest(t, repo, "rev-parse", "main"); gotBase != baseSHA {
		t.Fatalf("base branch main was touched on checklist failure: got %s want %s", gotBase, baseSHA)
	}
	if gitBranchExists(repo, "jh/integration/main") {
		t.Fatalf("newly created integration branch should be rolled back on failed merge")
	}

	// 2) Fix the worker branch: revert outside.txt and add a clean file inside cli/.
	gitRunTest(t, wtPath, "rm", "outside.txt")
	if err := os.MkdirAll(filepath.Join(wtPath, "cli"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtPath, "cli", "ok.txt"), []byte("clean content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRunTest(t, wtPath, "add", "cli/ok.txt")
	gitRunTest(t, wtPath, "commit", "-m", "fix boundary and trailing whitespace")
	workerHead := gitRunTest(t, wtPath, "rev-parse", "HEAD")

	// Install fake gitleaks returning 0 (clean).
	fakeBin := makeFakeGitleaks(t, tmp, 0, "no leaks found")
	secretScanLookPath = func(file string) (string, error) {
		if file == "gitleaks" {
			return fakeBin, nil
		}
		return "", errors.New("not found")
	}

	// Reviewer command verifies it runs in a detached worktree at workerHead with harness != worker.
	reviewMarker := filepath.Join(tmp, "review-verified.txt")
	reviewerCmd := `set -e
if git symbolic-ref -q HEAD >/dev/null 2>&1; then
  echo "NOT DETACHED" >&2
  exit 1
fi
[ "$(git rev-parse HEAD)" = "` + workerHead + `" ]
[ "$JAMES_REVIEWER_CLI" = "codex" ]
[ "$JAMES_WORKER_CLI" = "claude" ]
pwd > "` + reviewMarker + `"
`
	code, out = captureStdout(t, func() int {
		return runAgent([]string{
			"merge-worker", wk,
			"--reviewer-cli", "codex",
			"--reviewer-cmd", reviewerCmd,
		})
	})
	if code != 0 {
		t.Fatalf("expected merge-worker to succeed after fixes, got code=%d: %s", code, out)
	}
	if _, err := os.Stat(reviewMarker); err != nil {
		t.Fatalf("reviewer command did not execute in detached worktree: %v", err)
	}
	var okResp struct {
		OK   bool `json:"ok"`
		Data struct {
			IntegrationBranch string           `json:"integrationBranch"`
			MergeCommitSHA    string           `json:"mergeCommitSha"`
			RollbackCmd       string           `json:"rollbackCmd"`
			RollbackPolicy    string           `json:"rollbackPolicy"`
			Checklist         []MergeCheckItem `json:"checklist"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &okResp); err != nil || !okResp.OK {
		t.Fatalf("invalid merge-worker success response: %s", out)
	}
	if okResp.Data.IntegrationBranch != "jh/integration/main" {
		t.Fatalf("expected integration branch jh/integration/main, got %q", okResp.Data.IntegrationBranch)
	}
	if !strings.Contains(okResp.Data.RollbackCmd, "revert -m 1") || okResp.Data.RollbackPolicy != "git_revert_only" {
		t.Fatalf("unexpected rollback metadata: cmd=%q policy=%q", okResp.Data.RollbackCmd, okResp.Data.RollbackPolicy)
	}
	if gotBase := gitRunTest(t, repo, "rev-parse", "main"); gotBase != baseSHA {
		t.Fatalf("base branch main must remain untouched when merging to integration branch")
	}
}

func TestMergeWorkerConflictAbortsWithoutTouchingBase(t *testing.T) {
	tmp := setupTestEnv(t)
	agentMode = true
	defer func() { agentMode = false }()

	repo := filepath.Join(tmp, "repo-conflict")
	baseSHA := initTempGitRepo(t, repo)
	configureTestGitIdentity(t, repo)

	// Delegate two workers that modify the exact same line in README.md.
	wk1, wt1, _ := delegateTestWorker(t, repo, "conflict-a", "Edit README A", "claude", "true", "")
	wk2, wt2, _ := delegateTestWorker(t, repo, "conflict-b", "Edit README B", "claude", "true", "")

	if err := os.WriteFile(filepath.Join(wt1, "README.md"), []byte("# change from worker A\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRunTest(t, wt1, "add", "README.md")
	gitRunTest(t, wt1, "commit", "-m", "worker A edit")

	if err := os.WriteFile(filepath.Join(wt2, "README.md"), []byte("# change from worker B\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRunTest(t, wt2, "add", "README.md")
	gitRunTest(t, wt2, "commit", "-m", "worker B edit")

	// Merge worker 1 cleanly into integration branch.
	code, out := captureStdout(t, func() int {
		return runAgent([]string{
			"merge-worker", wk1,
			"--reviewer-cli", "codex",
			"--reviewer-verdict", "approved",
			"--allow-missing-scanner",
		})
	})
	if code != 0 {
		t.Fatalf("worker 1 merge failed: %s", out)
	}
	integBefore := gitRunTest(t, repo, "rev-parse", "jh/integration/main")

	// Merge worker 2 into the same integration branch -> must conflict and abort cleanly.
	code, out = captureStdout(t, func() int {
		return runAgent([]string{
			"merge-worker", wk2,
			"--reviewer-cli", "codex",
			"--reviewer-verdict", "approved",
			"--allow-missing-scanner",
		})
	})
	if code == 0 {
		t.Fatalf("expected merge conflict for worker 2, got success: %s", out)
	}
	var confResp struct {
		OK    bool `json:"ok"`
		Error struct {
			Code    string `json:"code"`
			Details struct {
				AbortedCleanly bool     `json:"abortedCleanly"`
				ConflictFiles  []string `json:"conflictFiles"`
				BaseBeforeSHA  string   `json:"baseBeforeSha"`
				BaseAfterSHA   string   `json:"baseAfterSha"`
			} `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(out), &confResp); err != nil {
		t.Fatalf("failed to parse conflict json: %v\n%s", err, out)
	}
	if confResp.Error.Code != "merge_conflict" || !confResp.Error.Details.AbortedCleanly {
		t.Fatalf("unexpected conflict payload: %+v", confResp.Error)
	}
	if len(confResp.Error.Details.ConflictFiles) == 0 || confResp.Error.Details.ConflictFiles[0] != "README.md" {
		t.Fatalf("expected README.md in conflictFiles, got %v", confResp.Error.Details.ConflictFiles)
	}
	// Verify base branch and integration branch are completely untouched.
	if gotBase := gitRunTest(t, repo, "rev-parse", "main"); gotBase != baseSHA {
		t.Fatalf("base branch main changed on conflict: got %s want %s", gotBase, baseSHA)
	}
	if gotInteg := gitRunTest(t, repo, "rev-parse", "jh/integration/main"); gotInteg != integBefore {
		t.Fatalf("integration branch changed on conflict: got %s want %s", gotInteg, integBefore)
	}
	if st := gitRunTest(t, repo, "status", "--porcelain"); st != "" {
		t.Fatalf("main repo working tree dirty after conflict abort: %q", st)
	}
}

func TestMergeWorkerIntegrationBranchFIFOAndTwoGateCleanup(t *testing.T) {
	tmp := setupTestEnv(t)
	agentMode = true
	defer func() { agentMode = false }()

	repo := filepath.Join(tmp, "repo-cleanup")
	baseSHA := initTempGitRepo(t, repo)
	configureTestGitIdentity(t, repo)

	// Worker 1: normal --no-ff merge into integration branch + 2-gate cleanup test (dirty -> clean).
	wk1, wt1, br1 := delegateTestWorker(t, repo, "clean-merge", "Add file A", "claude", "true", "")
	if err := os.WriteFile(filepath.Join(wt1, "a.txt"), []byte("hello A\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRunTest(t, wt1, "add", "a.txt")
	gitRunTest(t, wt1, "commit", "-m", "add a.txt")

	// Leave an untracked dirty file in wt1 so Gate 1 must refuse removal without --force.
	dirtyFile := filepath.Join(wt1, "scratch.tmp")
	if err := os.WriteFile(dirtyFile, []byte("untracked\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	code, out := captureStdout(t, func() int {
		return runAgent([]string{
			"merge-worker", wk1,
			"--cleanup",
			"--reviewer-cli", "codex",
			"--reviewer-verdict", "approved",
			"--allow-missing-scanner",
		})
	})
	if code == 0 {
		t.Fatalf("expected Gate 1 to block cleanup on dirty worktree, got success: %s", out)
	}
	var dirtyResp struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(out), &dirtyResp); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if dirtyResp.Error.Code != "cleanup_gate1_dirty_worktree" {
		t.Fatalf("expected cleanup_gate1_dirty_worktree, got %q (%s)", dirtyResp.Error.Code, out)
	}
	// Worktree and branch must still exist (never --force!).
	if _, err := os.Stat(wt1); err != nil {
		t.Fatalf("dirty worktree was removed despite Gate 1 block: %v", err)
	}
	if !gitBranchExists(repo, br1) {
		t.Fatalf("branch %s was deleted despite Gate 1 block", br1)
	}

	// Clean up the untracked file and re-run merge-worker --cleanup -> both gates pass.
	if err := os.Remove(dirtyFile); err != nil {
		t.Fatal(err)
	}
	code, out = captureStdout(t, func() int {
		return runAgent([]string{
			"merge-worker", wk1,
			"--cleanup",
		})
	})
	if code != 0 {
		t.Fatalf("expected 2-gate cleanup to succeed after cleaning worktree, got code=%d: %s", code, out)
	}
	if _, err := os.Stat(wt1); !os.IsNotExist(err) {
		t.Fatalf("expected worktree %s to be removed after Gate 1 pass", wt1)
	}
	if gitBranchExists(repo, br1) {
		t.Fatalf("expected branch %s to be deleted after Gate 2 pass", br1)
	}
	// Ports should be released.
	var portsDoc PortsDoc
	_ = withFileLock(portsFile()+".lock", func() error {
		portsDoc = loadPortsUnlocked()
		return nil
	})
	if _, stillAllocated := portsDoc.Allocations[wk1]; stillAllocated {
		t.Fatalf("expected ports for %s to be released after 2-gate cleanup", wk1)
	}

	// Worker 2: squash merge into the same integration branch (FIFO) + Gate 2 via git merge-tree.
	wk2, wt2, br2 := delegateTestWorker(t, repo, "clean-squash", "Add file B", "claude", "true", "")
	if err := os.WriteFile(filepath.Join(wt2, "b.txt"), []byte("hello B\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRunTest(t, wt2, "add", "b.txt")
	gitRunTest(t, wt2, "commit", "-m", "add b.txt")

	code, out = captureStdout(t, func() int {
		return runAgent([]string{
			"merge-worker", wk2,
			"--strategy", "squash",
			"--cleanup",
			"--reviewer-cli", "codex",
			"--reviewer-verdict", "approved",
			"--allow-missing-scanner",
		})
	})
	if code != 0 {
		t.Fatalf("expected squash merge + merge-tree Gate 2 cleanup to succeed, got code=%d: %s", code, out)
	}
	var sqResp struct {
		OK   bool `json:"ok"`
		Data struct {
			RollbackCmd string             `json:"rollbackCmd"`
			Cleanup     MergeCleanupReport `json:"cleanup"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &sqResp); err != nil || !sqResp.OK {
		t.Fatalf("invalid squash response: %s", out)
	}
	if sqResp.Data.Cleanup.Gate2Branch.Method != "merge-tree-squash" {
		t.Fatalf("expected Gate 2 method merge-tree-squash, got %q", sqResp.Data.Cleanup.Gate2Branch.Method)
	}
	if !strings.Contains(sqResp.Data.RollbackCmd, "revert ") {
		t.Fatalf("expected git revert rollback cmd for squash, got %q", sqResp.Data.RollbackCmd)
	}
	if gitBranchExists(repo, br2) {
		t.Fatalf("expected squash-integrated branch %s to be deleted", br2)
	}

	// Worker 3: Gate 2 must refuse to delete a branch that has an unintegrated commit after merge.
	wk3, wt3, br3 := delegateTestWorker(t, repo, "unintegrated-branch", "Add file C", "claude", "true", "")
	if err := os.WriteFile(filepath.Join(wt3, "c.txt"), []byte("hello C\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRunTest(t, wt3, "add", "c.txt")
	gitRunTest(t, wt3, "commit", "-m", "add c.txt")

	// Merge without --cleanup first.
	code, out = captureStdout(t, func() int {
		return runAgent([]string{
			"merge-worker", wk3,
			"--strategy", "squash",
			"--reviewer-cli", "codex",
			"--reviewer-verdict", "approved",
			"--allow-missing-scanner",
		})
	})
	if code != 0 {
		t.Fatalf("worker 3 squash merge failed: %s", out)
	}
	// Plant a new unintegrated commit on br3 after the merge!
	if err := os.WriteFile(filepath.Join(wt3, "extra-unmerged.txt"), []byte("not merged\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRunTest(t, wt3, "add", "extra-unmerged.txt")
	gitRunTest(t, wt3, "commit", "-m", "unmerged commit after squash")

	code, out = captureStdout(t, func() int {
		return runAgent([]string{
			"merge-worker", wk3,
			"--cleanup",
		})
	})
	if code == 0 {
		t.Fatalf("expected Gate 2 to block deletion of unintegrated branch %s, got success: %s", br3, out)
	}
	var g2Resp struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(out), &g2Resp); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if g2Resp.Error.Code != "cleanup_gate2_branch_not_integrated" {
		t.Fatalf("expected cleanup_gate2_branch_not_integrated, got %q (%s)", g2Resp.Error.Code, out)
	}
	if !gitBranchExists(repo, br3) {
		t.Fatalf("unintegrated branch %s was deleted despite Gate 2 block", br3)
	}

	// Base branch main must still be completely untouched at baseSHA, while integration branch has a.txt, b.txt, c.txt.
	if gotBase := gitRunTest(t, repo, "rev-parse", "main"); gotBase != baseSHA {
		t.Fatalf("base branch main changed: got %s want %s", gotBase, baseSHA)
	}
	filesInInteg := gitRunTest(t, repo, "ls-tree", "--name-only", "jh/integration/main")
	for _, want := range []string{"README.md", "a.txt", "b.txt", "c.txt"} {
		if !strings.Contains(filesInInteg, want) {
			t.Fatalf("expected %s in jh/integration/main, got:\n%s", want, filesInInteg)
		}
	}
}

func TestMergeWorkerGateInheritsSanitizedHostEnv(t *testing.T) {
	tmp := setupTestEnv(t)
	agentMode = true
	defer func() { agentMode = false }()

	repo := filepath.Join(tmp, "repo-gate-env")
	initTempGitRepo(t, repo)
	configureTestGitIdentity(t, repo)

	expectedHome := filepath.Join(tmp, "host-home")
	if err := os.MkdirAll(expectedHome, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", expectedHome)

	expectedPath := os.Getenv("PATH")
	if expectedPath == "" || !filepath.IsAbs(strings.Split(expectedPath, string(os.PathListSeparator))[0]) {
		expectedPath = "/usr/bin:/bin"
		t.Setenv("PATH", expectedPath)
	}

	const sentinelSecretVal = "do-not-leak-secret-123"
	const sentinelTokenVal = "ghp_sentinel_token_456"
	t.Setenv("SENTINEL_API_SECRET", sentinelSecretVal)
	t.Setenv("GITHUB_TOKEN", sentinelTokenVal)

	gateCmd := `set -e
echo "GATE_HOME=$HOME"
echo "GATE_PATH=$PATH"
echo "GATE_SECRET=$SENTINEL_API_SECRET"
echo "GATE_TOKEN=$GITHUB_TOKEN"
[ -n "$HOME" ] && [ "${HOME#/}" != "$HOME" ]
[ -n "$PATH" ] && [ "${PATH#/}" != "$PATH" ]
[ -z "$SENTINEL_API_SECRET" ]
[ -z "$GITHUB_TOKEN" ]`

	wk, wtPath, _ := delegateTestWorker(t, repo, "gate-env", "Verify gate host env", "claude", gateCmd, "")

	if err := os.WriteFile(filepath.Join(wtPath, "env-ok.txt"), []byte("ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRunTest(t, wtPath, "add", "env-ok.txt")
	gitRunTest(t, wtPath, "commit", "-m", "add env-ok.txt")

	origLookPath := secretScanLookPath
	defer func() { secretScanLookPath = origLookPath }()
	fakeBin := makeFakeGitleaks(t, tmp, 0, "no leaks found")
	secretScanLookPath = func(file string) (string, error) {
		if file == "gitleaks" {
			return fakeBin, nil
		}
		return "", errors.New("not found")
	}

	code, out := captureStdout(t, func() int {
		return runAgent([]string{
			"merge-worker", wk,
			"--reviewer-cli", "codex",
			"--reviewer-verdict", "approved",
		})
	})
	if code != 0 {
		t.Fatalf("expected merge-worker to pass gate with host HOME/PATH, got code=%d: %s", code, out)
	}

	var resp struct {
		OK   bool `json:"ok"`
		Data struct {
			Checklist []MergeCheckItem `json:"checklist"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &resp); err != nil || !resp.OK {
		t.Fatalf("invalid merge-worker response: %s", out)
	}

	var logPath string
	for _, it := range resp.Data.Checklist {
		if it.Name == "gate_green_on_head" {
			if it.Status != "pass" {
				t.Fatalf("expected gate_green_on_head=pass, got %q (%s)", it.Status, it.Message)
			}
			if lp, ok := it.Details["logPath"].(string); ok {
				logPath = lp
			}
		}
	}
	if logPath == "" {
		t.Fatalf("expected gate_green_on_head logPath in checklist: %+v", resp.Data.Checklist)
	}
	logBytes, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("failed to read gate log %s: %v", logPath, err)
	}
	logStr := string(logBytes)
	if !strings.Contains(logStr, "GATE_HOME="+expectedHome) {
		t.Fatalf("expected GATE_HOME=%s in gate log, got:\n%s", expectedHome, logStr)
	}
	if !strings.Contains(logStr, "GATE_PATH="+expectedPath) {
		t.Fatalf("expected GATE_PATH=%s in gate log, got:\n%s", expectedPath, logStr)
	}
	if strings.Contains(logStr, sentinelSecretVal) || strings.Contains(logStr, sentinelTokenVal) {
		t.Fatalf("sentinel secret leaked into merge gate env:\n%s", logStr)
	}
}
