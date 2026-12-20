package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

const (
	checkpointRefPrefix = "refs/james-checkpoints/"
	maxCheckpointDiff   = 16 * 1024
)

const checkpointUsage = `Usage:
  jh checkpoint capture --repo <path> --id <id>
  jh checkpoint list --repo <path>
  jh checkpoint diff --repo <path> --from <id> [--to <id|worktree>]`

func runCheckpoint(args []string) int {
	if len(args) == 0 || hasHelpFlag(args) {
		return outUsageHelp(checkpointUsage)
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "capture":
		return runCheckpointCapture(rest)
	case "list", "ls":
		return runCheckpointList(rest)
	case "diff":
		return runCheckpointDiff(rest)
	default:
		return outErr("usage", fmt.Sprintf("Unknown checkpoint subcommand: %s\n%s", sub, checkpointUsage))
	}
}

func runCheckpointCapture(args []string) int {
	var repo, id string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--repo":
			if i+1 >= len(args) {
				return outErr("usage", "--repo requires a path")
			}
			i++
			repo = args[i]
		case "--id":
			if i+1 >= len(args) {
				return outErr("usage", "--id requires a value")
			}
			i++
			id = args[i]
		default:
			if isFlagToken(args[i]) {
				return unknownFlagErr("checkpoint capture", args[i])
			}
			return outErr("usage", fmt.Sprintf("Unexpected argument: %s", args[i]))
		}
	}
	if repo == "" {
		repo = "."
	}
	if id == "" {
		return outErr("usage", "checkpoint capture requires --id <id>")
	}
	res, err := captureCheckpoint(repo, id)
	if err != nil {
		return outErr("checkpoint_failed", err.Error())
	}
	status := "captured"
	if res.Reused {
		status = "reused"
	}
	return outOK(res, fmt.Sprintf("%s %s (%s)", status, res.Ref, shortSHA(res.Commit)))
}

type checkpointCaptureResult struct {
	ID     string `json:"id"`
	Ref    string `json:"ref"`
	Commit string `json:"commit"`
	Tree   string `json:"tree"`
	Reused bool   `json:"reused"`
}

func runGitEnv(dir string, extraEnv []string, args ...string) (string, string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if len(extraEnv) > 0 {
		cmd.Env = append(os.Environ(), extraEnv...)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return strings.TrimSpace(stdout.String()), strings.TrimSpace(stderr.String()), err
}

func validateCheckpointID(repo, id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return fmt.Errorf("checkpoint id cannot be empty")
	}
	if strings.Contains(id, "..") || strings.ContainsAny(id, " \t\r\n\\~^:?*[") {
		return fmt.Errorf("invalid checkpoint id %q", id)
	}
	ref := checkpointRefPrefix + id
	if _, stderr, err := runGitEnv(repo, nil, "check-ref-format", ref); err != nil {
		if stderr != "" {
			return fmt.Errorf("invalid checkpoint id %q: %s", id, stderr)
		}
		return fmt.Errorf("invalid checkpoint id %q", id)
	}
	return nil
}

func resolveGitRepoRoot(repo string) (string, error) {
	abs, err := filepath.Abs(repo)
	if err != nil {
		return "", err
	}
	root, stderr, err := runGitEnv(abs, nil, "rev-parse", "--show-toplevel")
	if err != nil || root == "" {
		if stderr != "" {
			return "", fmt.Errorf("not a git repository: %s (%s)", abs, stderr)
		}
		return "", fmt.Errorf("not a git repository: %s", abs)
	}
	return root, nil
}

func checkRepoNoConflict(root string) error {
	unmerged, _, err := runGitEnv(root, nil, "ls-files", "-u")
	if err != nil {
		return fmt.Errorf("failed to inspect git index: %w", err)
	}
	if unmerged != "" {
		return fmt.Errorf("repository has unresolved merge conflicts")
	}
	gitDir, _, err := runGitEnv(root, nil, "rev-parse", "--git-dir")
	if err == nil && gitDir != "" {
		if !filepath.IsAbs(gitDir) {
			gitDir = filepath.Join(root, gitDir)
		}
		for _, marker := range []string{"MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "rebase-merge", "rebase-apply"} {
			if _, statErr := os.Stat(filepath.Join(gitDir, marker)); statErr == nil {
				return fmt.Errorf("repository has an in-progress git operation (%s)", marker)
			}
		}
	}
	return nil
}

func gitIdentFallbackEnv(root string) []string {
	var env []string
	name, _, _ := runGitEnv(root, nil, "config", "user.name")
	email, _, _ := runGitEnv(root, nil, "config", "user.email")
	if strings.TrimSpace(name) == "" {
		env = append(env, "GIT_AUTHOR_NAME=JamesHerdr", "GIT_COMMITTER_NAME=JamesHerdr")
	}
	if strings.TrimSpace(email) == "" {
		env = append(env, "GIT_AUTHOR_EMAIL=checkpoint@local", "GIT_COMMITTER_EMAIL=checkpoint@local")
	}
	return env
}

func captureCheckpoint(repo, id string) (checkpointCaptureResult, error) {
	root, err := resolveGitRepoRoot(repo)
	if err != nil {
		return checkpointCaptureResult{}, err
	}
	id = strings.TrimSpace(id)
	if err := validateCheckpointID(root, id); err != nil {
		return checkpointCaptureResult{}, err
	}
	if err := checkRepoNoConflict(root); err != nil {
		return checkpointCaptureResult{}, err
	}

	tmpDir, err := os.MkdirTemp("", "jh-checkpoint-*")
	if err != nil {
		return checkpointCaptureResult{}, fmt.Errorf("failed to create temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	// Pass a non-existent path inside tmpDir so git initializes a fresh index
	// without complaining about a zero-byte file.
	indexEnv := []string{"GIT_INDEX_FILE=" + filepath.Join(tmpDir, "index")}
	if _, stderr, err := runGitEnv(root, indexEnv, "add", "-A"); err != nil {
		return checkpointCaptureResult{}, fmt.Errorf("git add failed: %s", stderr)
	}
	tree, stderr, err := runGitEnv(root, indexEnv, "write-tree")
	if err != nil || tree == "" {
		return checkpointCaptureResult{}, fmt.Errorf("git write-tree failed: %s", stderr)
	}

	ref := checkpointRefPrefix + id
	if existingCommit, _, revErr := runGitEnv(root, nil, "rev-parse", "--verify", ref+"^{commit}"); revErr == nil && existingCommit != "" {
		existingTree, _, tErr := runGitEnv(root, nil, "rev-parse", "--verify", ref+"^{tree}")
		if tErr == nil && existingTree == tree {
			return checkpointCaptureResult{
				ID:     id,
				Ref:    ref,
				Commit: existingCommit,
				Tree:   tree,
				Reused: true,
			}, nil
		}
	}

	commitArgs := []string{"commit-tree", tree, "-m", "checkpoint: " + id}
	if head, _, hErr := runGitEnv(root, nil, "rev-parse", "--verify", "HEAD^{commit}"); hErr == nil && head != "" {
		commitArgs = append(commitArgs, "-p", head)
	}
	commitEnv := gitIdentFallbackEnv(root)
	commit, stderr, err := runGitEnv(root, commitEnv, commitArgs...)
	if err != nil || commit == "" {
		return checkpointCaptureResult{}, fmt.Errorf("git commit-tree failed: %s", stderr)
	}
	if _, stderr, err := runGitEnv(root, nil, "update-ref", ref, commit); err != nil {
		return checkpointCaptureResult{}, fmt.Errorf("git update-ref failed: %s", stderr)
	}

	return checkpointCaptureResult{
		ID:     id,
		Ref:    ref,
		Commit: commit,
		Tree:   tree,
		Reused: false,
	}, nil
}

type checkpointEntry struct {
	ID     string `json:"id"`
	Ref    string `json:"ref"`
	Commit string `json:"commit"`
	Date   string `json:"date"`
}

type checkpointDiffResult struct {
	From      string   `json:"from"`
	To        string   `json:"to"`
	Files     []string `json:"files"`
	Stat      string   `json:"stat"`
	Diff      string   `json:"diff"`
	Truncated bool     `json:"truncated,omitempty"`
}

func runCheckpointList(args []string) int {
	repo := "."
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--repo":
			if i+1 >= len(args) {
				return outErr("usage", "--repo requires a path")
			}
			i++
			repo = args[i]
		default:
			if isFlagToken(args[i]) {
				return unknownFlagErr("checkpoint list", args[i])
			}
			return outErr("usage", fmt.Sprintf("Unexpected argument: %s", args[i]))
		}
	}
	items, err := listCheckpoints(repo)
	if err != nil {
		return outErr("checkpoint_failed", err.Error())
	}
	var sb strings.Builder
	if len(items) == 0 {
		sb.WriteString("No checkpoints found.")
	} else {
		for _, it := range items {
			fmt.Fprintf(&sb, "%s\t%s\t%s\n", it.ID, shortSHA(it.Commit), it.Date)
		}
	}
	return outOK(map[string]any{"checkpoints": items}, sb.String())
}

func listCheckpoints(repo string) ([]checkpointEntry, error) {
	root, err := resolveGitRepoRoot(repo)
	if err != nil {
		return nil, err
	}
	// Tab-separated fields: refname, objectname, committerdate ISO-strict.
	out, stderr, err := runGitEnv(
		root,
		nil,
		"for-each-ref",
		"--sort=-committerdate",
		"--format=%(refname)\t%(objectname)\t%(committerdate:iso-strict)",
		checkpointRefPrefix,
	)
	if err != nil {
		return nil, fmt.Errorf("git for-each-ref failed: %s", stderr)
	}
	items := []checkpointEntry{}
	if out == "" {
		return items, nil
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) < 3 {
			continue
		}
		ref := parts[0]
		id := strings.TrimPrefix(ref, checkpointRefPrefix)
		items = append(items, checkpointEntry{
			ID:     id,
			Ref:    ref,
			Commit: parts[1],
			Date:   parts[2],
		})
	}
	sort.SliceStable(items, func(i, j int) bool {
		return items[i].Date > items[j].Date
	})
	return items, nil
}

func runCheckpointDiff(args []string) int {
	repo := "."
	var fromID, toID string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--repo":
			if i+1 >= len(args) {
				return outErr("usage", "--repo requires a path")
			}
			i++
			repo = args[i]
		case "--from":
			if i+1 >= len(args) {
				return outErr("usage", "--from requires a checkpoint id")
			}
			i++
			fromID = args[i]
		case "--to":
			if i+1 >= len(args) {
				return outErr("usage", "--to requires a checkpoint id or 'worktree'")
			}
			i++
			toID = args[i]
		default:
			if isFlagToken(args[i]) {
				return unknownFlagErr("checkpoint diff", args[i])
			}
			return outErr("usage", fmt.Sprintf("Unexpected argument: %s", args[i]))
		}
	}
	if fromID == "" {
		return outErr("usage", "checkpoint diff requires --from <id>")
	}
	if toID == "" {
		toID = "worktree"
	}
	res, err := diffCheckpoints(repo, fromID, toID)
	if err != nil {
		return outErr("checkpoint_failed", err.Error())
	}
	var sb strings.Builder
	if res.Stat != "" {
		sb.WriteString(res.Stat)
		sb.WriteString("\n")
	}
	if res.Diff != "" {
		sb.WriteString(res.Diff)
	} else {
		sb.WriteString("No differences.")
	}
	if res.Truncated {
		sb.WriteString("\n... [diff truncated]")
	}
	return outOK(res, sb.String())
}

func resolveCheckpointTree(root, id string) (string, error) {
	if err := validateCheckpointID(root, id); err != nil {
		return "", err
	}
	ref := checkpointRefPrefix + strings.TrimSpace(id)
	tree, stderr, err := runGitEnv(root, nil, "rev-parse", "--verify", ref+"^{tree}")
	if err != nil || tree == "" {
		if stderr != "" {
			return "", fmt.Errorf("checkpoint %q not found: %s", id, stderr)
		}
		return "", fmt.Errorf("checkpoint %q not found", id)
	}
	return tree, nil
}

func writeWorktreeTempTree(root string) (string, error) {
	tmpDir, err := os.MkdirTemp("", "jh-checkpoint-diff-*")
	if err != nil {
		return "", fmt.Errorf("failed to create temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)
	indexEnv := []string{"GIT_INDEX_FILE=" + filepath.Join(tmpDir, "index")}
	if _, stderr, err := runGitEnv(root, indexEnv, "add", "-A"); err != nil {
		return "", fmt.Errorf("git add failed: %s", stderr)
	}
	tree, stderr, err := runGitEnv(root, indexEnv, "write-tree")
	if err != nil || tree == "" {
		return "", fmt.Errorf("git write-tree failed: %s", stderr)
	}
	return tree, nil
}

func diffCheckpoints(repo, fromID, toID string) (checkpointDiffResult, error) {
	root, err := resolveGitRepoRoot(repo)
	if err != nil {
		return checkpointDiffResult{}, err
	}
	fromTree, err := resolveCheckpointTree(root, fromID)
	if err != nil {
		return checkpointDiffResult{}, err
	}
	var toTree string
	if toID == "" || toID == "worktree" {
		toID = "worktree"
		toTree, err = writeWorktreeTempTree(root)
		if err != nil {
			return checkpointDiffResult{}, err
		}
	} else {
		toTree, err = resolveCheckpointTree(root, toID)
		if err != nil {
			return checkpointDiffResult{}, err
		}
	}

	filesOut, stderr, err := runGitEnv(root, nil, "diff", "--name-only", fromTree, toTree)
	if err != nil {
		return checkpointDiffResult{}, fmt.Errorf("git diff --name-only failed: %s", stderr)
	}
	files := []string{}
	if filesOut != "" {
		for _, f := range strings.Split(filesOut, "\n") {
			if f = strings.TrimSpace(f); f != "" {
				files = append(files, f)
			}
		}
	}
	statOut, _, _ := runGitEnv(root, nil, "diff", "--stat", fromTree, toTree)
	diffOut, _, _ := runGitEnv(root, nil, "diff", "--no-color", fromTree, toTree)

	truncated := false
	if len(diffOut) > maxCheckpointDiff {
		diffOut = diffOut[:maxCheckpointDiff]
		truncated = true
	}

	return checkpointDiffResult{
		From:      fromID,
		To:        toID,
		Files:     files,
		Stat:      statOut,
		Diff:      diffOut,
		Truncated: truncated,
	}, nil
}
