package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const (
	checkpointRefPrefix = "refs/james-checkpoints/"
	maxCheckpointDiff   = 16 * 1024
	defaultPruneKeep    = 5
)

const checkpointUsage = `Usage:
  jh checkpoint capture --repo <path> --id <id>
  jh checkpoint list --repo <path>
  jh checkpoint diff --repo <path> --from <id> [--to <id|worktree>]
  jh checkpoint prune --repo <path> [--keep <n>] [--prefix <p>]
  jh checkpoint remember <id> [--repo <path>] [--note TEXT]`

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
	case "prune":
		return runCheckpointPrune(rest)
	case "remember":
		return runCheckpointRemember(rest)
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

type checkpointPruneResult struct {
	Keep    int               `json:"keep"`
	Prefix  string            `json:"prefix,omitempty"`
	DryRun  bool              `json:"dryRun"`
	Kept    []checkpointEntry `json:"kept"`
	Deleted []checkpointEntry `json:"deleted"`
}

func runCheckpointPrune(args []string) int {
	repo := "."
	prefix := ""
	keep := defaultPruneKeep
	keepSet := false
	dryRun := false
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--repo":
			if i+1 >= len(args) {
				return outErr("usage", "--repo requires a path")
			}
			i++
			repo = args[i]
		case "--keep":
			if i+1 >= len(args) {
				return outErr("usage", "--keep requires a non-negative integer")
			}
			i++
			n, err := strconv.Atoi(args[i])
			if err != nil || n < 0 {
				return outErr("usage", fmt.Sprintf("invalid --keep value %q: must be >= 0", args[i]))
			}
			keep = n
			keepSet = true
		case "--prefix":
			if i+1 >= len(args) {
				return outErr("usage", "--prefix requires a value")
			}
			i++
			prefix = args[i]
		case "--dry-run":
			dryRun = true
		default:
			if isFlagToken(args[i]) {
				return unknownFlagErr("checkpoint prune", args[i])
			}
			return outErr("usage", fmt.Sprintf("Unexpected argument: %s", args[i]))
		}
	}
	if !keepSet {
		dryRun = true
	}
	res, err := pruneCheckpoints(repo, keep, prefix, dryRun)
	if err != nil {
		return outErr("checkpoint_failed", err.Error())
	}
	mode := "pruned"
	if res.DryRun {
		mode = "dry-run (pass --keep <n> to delete)"
	}
	return outOK(res, fmt.Sprintf("%s: keep %d, delete %d", mode, len(res.Kept), len(res.Deleted)))
}

// checkpointPrefix groups ids by the substring before the last '-', '_', or ':' (or the full id if none).
func checkpointPrefix(id string) string {
	idx := strings.LastIndexAny(id, "-_:")
	if idx <= 0 {
		return id
	}
	return id[:idx]
}

func pruneCheckpoints(repo string, keep int, prefix string, dryRun bool) (checkpointPruneResult, error) {
	root, err := resolveGitRepoRoot(repo)
	if err != nil {
		return checkpointPruneResult{}, err
	}
	items, err := listCheckpoints(root)
	if err != nil {
		return checkpointPruneResult{}, err
	}
	res := checkpointPruneResult{
		Keep:    keep,
		Prefix:  prefix,
		DryRun:  dryRun,
		Kept:    []checkpointEntry{},
		Deleted: []checkpointEntry{},
	}
	counts := map[string]int{}
	// listCheckpoints returns newest-first, so the first `keep` per group are retained.
	for _, it := range items {
		group := checkpointPrefix(it.ID)
		if prefix != "" {
			if !strings.HasPrefix(it.ID, prefix) {
				res.Kept = append(res.Kept, it)
				continue
			}
			group = prefix
		}
		if counts[group] < keep {
			counts[group]++
			res.Kept = append(res.Kept, it)
		} else {
			res.Deleted = append(res.Deleted, it)
		}
	}
	if !dryRun {
		for _, it := range res.Deleted {
			if _, stderr, err := runGitEnv(root, nil, "update-ref", "-d", it.Ref); err != nil {
				return res, fmt.Errorf("git update-ref -d %s failed: %s", it.Ref, stderr)
			}
		}
	}
	return res, nil
}

func runCheckpointRemember(args []string) int {
	var repo, id, note string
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
		case "--note":
			if i+1 >= len(args) {
				return outErr("usage", "--note requires text")
			}
			i++
			note = args[i]
		default:
			if isFlagToken(args[i]) {
				return unknownFlagErr("checkpoint remember", args[i])
			}
			if id == "" {
				id = args[i]
			} else {
				return outErr("usage", fmt.Sprintf("Unexpected argument: %s", args[i]))
			}
		}
	}
	if repo == "" {
		repo = "."
	}
	if strings.TrimSpace(id) == "" {
		return outErr("usage", "checkpoint remember requires <id>")
	}
	root, err := resolveGitRepoRoot(repo)
	if err != nil {
		return outErr("checkpoint_failed", err.Error())
	}
	ref := checkpointRefPrefix + id
	if _, stderr, err := runGitEnv(root, nil, "rev-parse", "--verify", ref); err != nil {
		return outErr("not_found", fmt.Sprintf("checkpoint %q not found: %s", id, stderr))
	}
	body := strings.TrimSpace(note)
	if body == "" {
		stat, _, _ := runGitEnv(root, nil, "diff", "--stat", ref, "HEAD")
		if stat == "" {
			stat, _, _ = runGitEnv(root, nil, "show", "--stat", "--oneline", ref)
		}
		body = fmt.Sprintf("repo: %s\ncheckpoint: %s\n%s", filepath.Base(root), id, strings.TrimSpace(stat))
	}
	recorded, memNote := recordMemoryNote("checkpoint "+id, body)
	res := map[string]any{
		"id":       id,
		"ref":      ref,
		"repo":     root,
		"recorded": recorded,
		"note":     memNote,
		"summary":  body,
	}
	return outOK(res, memNote)
}
