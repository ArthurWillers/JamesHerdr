package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func initTestGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	mustGit(t, dir, "init")
	mustGit(t, dir, "config", "user.name", "Test User")
	mustGit(t, dir, "config", "user.email", "test@example.com")
	writeFile(t, filepath.Join(dir, "a.txt"), "hello\n")
	writeFile(t, filepath.Join(dir, ".gitignore"), "ignored.log\n")
	mustGit(t, dir, "add", "a.txt", ".gitignore")
	mustGit(t, dir, "commit", "-m", "initial")
	return dir
}

func mustGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s failed: %v\n%s", strings.Join(args, " "), err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestCheckpointCaptureDoesNotTouchHeadIndexOrBranch(t *testing.T) {
	repo := initTestGitRepo(t)
	headBefore := mustGit(t, repo, "rev-parse", "HEAD")
	branchBefore := mustGit(t, repo, "rev-parse", "--abbrev-ref", "HEAD")

	// Stage one change and leave another untracked + one ignored.
	writeFile(t, filepath.Join(repo, "staged.txt"), "staged\n")
	mustGit(t, repo, "add", "staged.txt")
	cachedBefore := mustGit(t, repo, "diff", "--cached")
	writeFile(t, filepath.Join(repo, "untracked.txt"), "untracked\n")
	writeFile(t, filepath.Join(repo, "ignored.log"), "secret\n")

	res, err := captureCheckpoint(repo, "space-100")
	if err != nil {
		t.Fatalf("captureCheckpoint failed: %v", err)
	}
	if res.Reused {
		t.Fatalf("expected reused=false on first capture")
	}
	if res.Ref != checkpointRefPrefix+"space-100" {
		t.Fatalf("unexpected ref: %s", res.Ref)
	}

	if got := mustGit(t, repo, "rev-parse", "HEAD"); got != headBefore {
		t.Fatalf("HEAD moved: got %s want %s", got, headBefore)
	}
	if got := mustGit(t, repo, "rev-parse", "--abbrev-ref", "HEAD"); got != branchBefore {
		t.Fatalf("branch changed: got %s want %s", got, branchBefore)
	}
	if got := mustGit(t, repo, "diff", "--cached"); got != cachedBefore {
		t.Fatalf("staging area changed:\ngot:\n%s\nwant:\n%s", got, cachedBefore)
	}

	// Captured tree must include untracked.txt and staged.txt, and respect .gitignore.
	files := mustGit(t, repo, "ls-tree", "--name-only", res.Tree)
	if !strings.Contains(files, "untracked.txt") || !strings.Contains(files, "staged.txt") {
		t.Fatalf("expected untracked.txt and staged.txt in checkpoint tree, got:\n%s", files)
	}
	if strings.Contains(files, "ignored.log") {
		t.Fatalf("expected ignored.log to be excluded by .gitignore, got:\n%s", files)
	}
}

func TestCheckpointCaptureIdempotent(t *testing.T) {
	repo := initTestGitRepo(t)
	first, err := captureCheckpoint(repo, "space-same")
	if err != nil {
		t.Fatalf("first capture failed: %v", err)
	}
	second, err := captureCheckpoint(repo, "space-same")
	if err != nil {
		t.Fatalf("second capture failed: %v", err)
	}
	if !second.Reused {
		t.Fatalf("expected reused=true on identical second capture")
	}
	if second.Commit != first.Commit || second.Tree != first.Tree {
		t.Fatalf("expected same commit/tree on reuse: first=%+v second=%+v", first, second)
	}
}

func TestCheckpointDiffBetweenCheckpointsAndWorktree(t *testing.T) {
	repo := initTestGitRepo(t)
	if _, err := captureCheckpoint(repo, "cp-1"); err != nil {
		t.Fatalf("capture cp-1: %v", err)
	}
	writeFile(t, filepath.Join(repo, "b.txt"), "new file\n")
	if _, err := captureCheckpoint(repo, "cp-2"); err != nil {
		t.Fatalf("capture cp-2: %v", err)
	}

	d1, err := diffCheckpoints(repo, "cp-1", "cp-2")
	if err != nil {
		t.Fatalf("diff cp-1..cp-2: %v", err)
	}
	if len(d1.Files) != 1 || d1.Files[0] != "b.txt" {
		t.Fatalf("expected [b.txt] in cp-1..cp-2 diff, got %v", d1.Files)
	}
	if !strings.Contains(d1.Diff, "new file") {
		t.Fatalf("expected diff patch to mention new file, got:\n%s", d1.Diff)
	}

	// Modify another file only in worktree (not captured).
	writeFile(t, filepath.Join(repo, "c.txt"), "worktree change\n")
	d2, err := diffCheckpoints(repo, "cp-2", "worktree")
	if err != nil {
		t.Fatalf("diff cp-2..worktree: %v", err)
	}
	if len(d2.Files) != 1 || d2.Files[0] != "c.txt" {
		t.Fatalf("expected [c.txt] in cp-2..worktree diff, got %v", d2.Files)
	}
}

func createDatedCheckpointRef(t *testing.T, repo, id, isoDate string) {
	t.Helper()
	tree := mustGit(t, repo, "rev-parse", "HEAD^{tree}")
	cmd := exec.Command("git", "commit-tree", tree, "-m", "checkpoint: "+id)
	cmd.Dir = repo
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_DATE="+isoDate,
		"GIT_COMMITTER_DATE="+isoDate,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("commit-tree %s failed: %v\n%s", id, err, string(out))
	}
	commit := strings.TrimSpace(string(out))
	mustGit(t, repo, "update-ref", checkpointRefPrefix+id, commit)
}

func TestCheckpointPruneDryRunAndKeepNewest(t *testing.T) {
	repo := initTestGitRepo(t)
	// Explicit ISO timestamps avoid any time.Sleep.
	createDatedCheckpointRef(t, repo, "app-1", "2026-01-01T10:00:00Z")
	createDatedCheckpointRef(t, repo, "app-2", "2026-01-01T11:00:00Z")
	createDatedCheckpointRef(t, repo, "app-3", "2026-01-01T12:00:00Z")
	createDatedCheckpointRef(t, repo, "app-4", "2026-01-01T13:00:00Z")
	createDatedCheckpointRef(t, repo, "other-1", "2026-01-01T09:00:00Z")

	// Omitting --keep via CLI defaults to dryRun=true and deletes nothing.
	prevAgent := agentMode
	prevSink := outputSink
	var buf bytes.Buffer
	agentMode = true
	outputSink = &buf
	code := runCheckpointPrune([]string{"--repo", repo})
	agentMode = prevAgent
	outputSink = prevSink
	if code != 0 {
		t.Fatalf("dry-run prune exited %d: %s", code, buf.String())
	}
	var payload struct {
		OK   bool                  `json:"ok"`
		Data checkpointPruneResult `json:"data"`
	}
	if err := json.Unmarshal(buf.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal dry-run prune output: %v (%s)", err, buf.String())
	}
	if !payload.OK || !payload.Data.DryRun {
		t.Fatalf("expected ok=true dryRun=true, got %+v", payload)
	}
	listed, err := listCheckpoints(repo)
	if err != nil {
		t.Fatalf("listCheckpoints after dry-run: %v", err)
	}
	if len(listed) != 5 {
		t.Fatalf("dry-run must not delete refs; got %d", len(listed))
	}

	// Keep 2 newest per prefix -> keeps app-4, app-3, and other-1; deletes app-2, app-1.
	pruned, err := pruneCheckpoints(repo, 2, "", false)
	if err != nil {
		t.Fatalf("pruneCheckpoints keep=2 failed: %v", err)
	}
	if len(pruned.Kept) != 3 || len(pruned.Deleted) != 2 {
		t.Fatalf("expected kept=3 deleted=2, got kept=%d deleted=%d", len(pruned.Kept), len(pruned.Deleted))
	}
	remaining, err := listCheckpoints(repo)
	if err != nil {
		t.Fatalf("listCheckpoints after prune: %v", err)
	}
	gotIDs := map[string]bool{}
	for _, it := range remaining {
		gotIDs[it.ID] = true
	}
	for _, want := range []string{"app-4", "app-3", "other-1"} {
		if !gotIDs[want] {
			t.Fatalf("expected %s to be kept, remaining=%v", want, gotIDs)
		}
	}
	for _, gone := range []string{"app-2", "app-1"} {
		if gotIDs[gone] {
			t.Fatalf("expected %s to be deleted, remaining=%v", gone, gotIDs)
		}
	}
}

func TestCheckpointCaptureOutsideGitRepoFailsCleanly(t *testing.T) {
	dir := t.TempDir()
	prevAgent := agentMode
	prevSink := outputSink
	var buf bytes.Buffer
	agentMode = true
	outputSink = &buf
	code := runCheckpointCapture([]string{"--repo", dir, "--id", "nope"})
	agentMode = prevAgent
	outputSink = prevSink
	if code == 0 {
		t.Fatalf("expected non-zero exit outside git repo, got 0 (%s)", buf.String())
	}
	if !strings.Contains(buf.String(), "not a git repository") {
		t.Fatalf("expected clear error message, got: %s", buf.String())
	}
}

func TestCheckpointRememberWithFakeAiMemory(t *testing.T) {
	repo := initTestGitRepo(t)
	if _, err := captureCheckpoint(repo, "cp-mem-1"); err != nil {
		t.Fatalf("captureCheckpoint failed: %v", err)
	}
	logPath := filepath.Join(t.TempDir(), "mem.log")
	prevPath := os.Getenv("PATH")
	bin := installFakeAiMemory(t, logPath, true)
	t.Setenv("PATH", filepath.Dir(bin)+string(os.PathListSeparator)+prevPath)

	prevAgent := agentMode
	prevSink := outputSink
	var buf bytes.Buffer
	agentMode = true
	outputSink = &buf
	code := runCheckpointRemember([]string{"cp-mem-1", "--repo", repo, "--note", "auth refactor checkpoint"})
	agentMode = prevAgent
	outputSink = prevSink
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (%s)", code, buf.String())
	}
	if !strings.Contains(buf.String(), `"recorded":true`) {
		t.Fatalf("expected recorded=true, got %s", buf.String())
	}
	logged, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read mem log: %v", err)
	}
	if !strings.Contains(string(logged), "auth refactor checkpoint") {
		t.Fatalf("expected note in mem log, got %q", string(logged))
	}
}
