package main

import (
	"os"
	"path/filepath"
	"testing"
)

func initTempGitRepoForOrca(t *testing.T) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "sample-repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit := func(args ...string) {
		t.Helper()
		if _, stderr, err := gitExec(repo, args...); err != nil {
			t.Fatalf("git %v failed: %v (%s)", args, err, stderr)
		}
	}
	runGit("init", "-b", "main")
	runGit("config", "user.email", "test@example.com")
	runGit("config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# sample\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "README.md")
	runGit("commit", "-m", "initial")
	return repo
}

func TestRunWorktreeIsolationAndCleanupGuard(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo := initTempGitRepoForOrca(t)

	wt1, br1, _, err := createRunTaskWorktree(repo, "main", "run_iso", "t1")
	if err != nil {
		t.Fatalf("createRunTaskWorktree t1: %v", err)
	}
	wt2, br2, _, err := createRunTaskWorktree(repo, "main", "run_iso", "t2")
	if err != nil {
		t.Fatalf("createRunTaskWorktree t2: %v", err)
	}
	if wt1 == wt2 || br1 == br2 {
		t.Fatalf("workers must have distinct worktrees and branches: %s/%s vs %s/%s", wt1, br1, wt2, br2)
	}

	// Clean worktree with no commits can be removed.
	if err := cleanupRunTaskWorktree(repo, wt2, br2, "main", false); err != nil {
		t.Fatalf("expected clean worktree removal to succeed, got: %v", err)
	}

	// Dirty worktree MUST NOT be silently deleted.
	if err := os.WriteFile(filepath.Join(wt1, "uncommitted.txt"), []byte("wip\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cleanupRunTaskWorktree(repo, wt1, br1, "main", false); err == nil {
		t.Fatalf("expected cleanup guard to refuse deleting dirty worktree")
	}

	// Committed but unharvested worktree MUST NOT be silently deleted either.
	_, _, _ = gitExec(wt1, "add", "uncommitted.txt")
	_, _, _ = gitExec(wt1, "commit", "-m", "wip commit")
	if err := cleanupRunTaskWorktree(repo, wt1, br1, "main", false); err == nil {
		t.Fatalf("expected cleanup guard to refuse deleting unharvested commit worktree")
	}

	// Once marked harvested, cleanup succeeds.
	if err := cleanupRunTaskWorktree(repo, wt1, br1, "main", true); err != nil {
		t.Fatalf("expected harvested worktree cleanup to succeed, got: %v", err)
	}
}
