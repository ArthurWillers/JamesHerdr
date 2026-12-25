package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkerDoneAndHarvestAndConflictDetection(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo := initTempGitRepoForOrca(t)

	run, err := createRunRecord("Harvest test", "proj_h", repo, "main", "lead", 0, []RunTask{
		{ID: "t1", Title: "Add feature A"},
		{ID: "t2", Title: "Conflicting README edit"},
	})
	if err != nil {
		t.Fatalf("createRunRecord: %v", err)
	}

	if code := runRunsDispatch([]string{run.ID}); code != 0 {
		t.Fatalf("dispatch failed: %d", code)
	}

	doc := loadRuns()
	wt1 := doc.Runs[0].Tasks[0].WorktreePath
	wt2 := doc.Runs[0].Tasks[1].WorktreePath

	// Worker 1 adds a new file and commits cleanly.
	if err := os.WriteFile(filepath.Join(wt1, "feature_a.txt"), []byte("hello from worker 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, _ = gitExec(wt1, "add", "feature_a.txt")
	_, _, _ = gitExec(wt1, "commit", "-m", "add feature A")

	if code := runWorkerDone([]string{"--run", run.ID, "--task", "t1", "--summary", "Added feature A", "--tests", "go test ./...", "--tests-passed"}); code != 0 {
		t.Fatalf("runWorkerDone t1 failed: %d", code)
	}

	// Verify auto-detected filesTouched.
	docAfterDone := loadRuns()
	if len(docAfterDone.Runs[0].Tasks[0].FilesTouched) != 1 || docAfterDone.Runs[0].Tasks[0].FilesTouched[0] != "feature_a.txt" {
		t.Fatalf("expected filesTouched=[feature_a.txt], got %+v", docAfterDone.Runs[0].Tasks[0].FilesTouched)
	}

	// Harvest t1 into main with --cleanup.
	h1, err := harvestRunTask(run.ID, "t1", "merge", true, false)
	if err != nil {
		t.Fatalf("harvestRunTask t1 failed: %v", err)
	}
	if h1.HarvestCommit == "" || !h1.CleanedUp {
		t.Fatalf("expected commit and cleanup, got %+v", h1)
	}
	if _, err := os.Stat(filepath.Join(repo, "feature_a.txt")); err != nil {
		t.Fatalf("expected feature_a.txt in base repo after harvest: %v", err)
	}

	// Create conflict on README.md between main and wt2.
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# main change\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, _ = gitExec(repo, "add", "README.md")
	_, _, _ = gitExec(repo, "commit", "-m", "main edit")

	if err := os.WriteFile(filepath.Join(wt2, "README.md"), []byte("# worker 2 change\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, _ = gitExec(wt2, "add", "README.md")
	_, _, _ = gitExec(wt2, "commit", "-m", "worker 2 edit")

	h2, err := harvestRunTask(run.ID, "t2", "merge", false, false)
	if err == nil || len(h2.ConflictedFiles) == 0 || !strings.Contains(err.Error(), "README.md") {
		t.Fatalf("expected clean conflict report for README.md, got err=%v res=%+v", err, h2)
	}

	// Base repo must be clean after conflict abort!
	stOut, _, _ := gitExec(repo, "status", "--porcelain")
	if strings.TrimSpace(stOut) != "" {
		t.Fatalf("expected clean base repo after conflict abort, got: %s", stOut)
	}
}
