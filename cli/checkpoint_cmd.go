package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const checkpointRefPrefix = "refs/james-checkpoints/"

const checkpointUsage = `Usage:
  jh checkpoint capture --repo <path> --id <id>`

func runCheckpoint(args []string) int {
	if len(args) == 0 || hasHelpFlag(args) {
		return outUsageHelp(checkpointUsage)
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "capture":
		return runCheckpointCapture(rest)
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
