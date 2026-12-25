package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func sanitizePathToken(s string) string {
	s = strings.TrimSpace(strings.ToLower(s))
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	res := strings.Trim(b.String(), "-")
	if res == "" {
		return "task"
	}
	return res
}

func runTaskBranchName(runID, taskID string) string {
	return fmt.Sprintf("jh/%s/%s", sanitizePathToken(runID), sanitizePathToken(taskID))
}

func runTaskWorktreePath(repoRoot, runID, taskID string) string {
	repoBase := sanitizePathToken(filepath.Base(strings.TrimRight(repoRoot, "/")))
	if repoBase == "" {
		repoBase = "repo"
	}
	return filepath.Join(dataDir(), "worktrees", repoBase, fmt.Sprintf("%s-%s", sanitizePathToken(runID), sanitizePathToken(taskID)))
}

func createRunTaskWorktree(repoRoot, baseBranch, runID, taskID string) (worktreePath, branch, baseSHA string, err error) {
	if strings.TrimSpace(repoRoot) == "" {
		return "", "", "", fmt.Errorf("repoRoot is required to create isolated worktree")
	}
	root, err := resolveGitRoot(repoRoot)
	if err != nil {
		return "", "", "", err
	}
	baseRef := strings.TrimSpace(baseBranch)
	if baseRef == "" {
		baseRef = gitCurrentBranch(root)
		if baseRef == "" {
			baseRef = "HEAD"
		}
	}
	baseSHA, err = gitRevParse(root, baseRef)
	if err != nil {
		return "", "", "", err
	}

	branch = runTaskBranchName(runID, taskID)
	worktreePath = runTaskWorktreePath(root, runID, taskID)
	if err := os.MkdirAll(filepath.Dir(worktreePath), 0o755); err != nil {
		return "", "", "", err
	}

	if _, statErr := os.Stat(worktreePath); statErr == nil {
		return worktreePath, branch, baseSHA, nil
	}

	var stderr string
	if gitBranchExists(root, branch) {
		_, stderr, err = gitExec(root, "worktree", "add", worktreePath, branch)
	} else {
		_, stderr, err = gitExec(root, "worktree", "add", "-b", branch, worktreePath, baseSHA)
	}
	if err != nil {
		return "", "", "", fmt.Errorf("git worktree add (%s): %s", branch, strings.TrimSpace(stderr))
	}
	return worktreePath, branch, baseSHA, nil
}

// cleanupRunTaskWorktree removes a worktree only when it is clean and has no unharvested commits
// (unless harvested=true). Unharvested or dirty worktrees are NEVER silently deleted.
func cleanupRunTaskWorktree(repoRoot, worktreePath, branch, baseBranch string, harvested bool) error {
	if strings.TrimSpace(worktreePath) == "" {
		return nil
	}
	if _, err := os.Stat(worktreePath); os.IsNotExist(err) {
		return nil
	}
	statusOut, _, err := gitExec(worktreePath, "status", "--porcelain")
	if err != nil {
		return fmt.Errorf("check worktree status: %w", err)
	}
	if strings.TrimSpace(statusOut) != "" {
		return fmt.Errorf("refusing to remove dirty worktree %s: uncommitted changes present", worktreePath)
	}
	if !harvested && branch != "" && baseBranch != "" && repoRoot != "" {
		cntOut, _, err := gitExec(repoRoot, "rev-list", "--count", baseBranch+".."+branch)
		if err == nil {
			if n, _ := strconv.Atoi(strings.TrimSpace(cntOut)); n > 0 {
				return fmt.Errorf("refusing to remove worktree %s: %d unharvested commit(s) on %s", worktreePath, n, branch)
			}
		}
	}
	if repoRoot != "" {
		if _, stderr, err := gitExec(repoRoot, "worktree", "remove", worktreePath); err != nil {
			return fmt.Errorf("git worktree remove: %s", strings.TrimSpace(stderr))
		}
		if branch != "" && gitBranchExists(repoRoot, branch) {
			if harvested {
				_, _, _ = gitExec(repoRoot, "branch", "-D", branch)
			} else {
				_, _, _ = gitExec(repoRoot, "branch", "-d", branch)
			}
		}
	}
	return nil
}

func runRunsDispatch(args []string) int {
	if len(args) == 0 {
		return outErr("usage", "Usage: james-herdr runs dispatch <run-id> [<task-id>] [--dry-run]")
	}
	runID := strings.TrimSpace(args[0])
	var taskFilter string
	var dryRun bool
	for i := 1; i < len(args); i++ {
		if args[i] == "--dry-run" {
			dryRun = true
		} else if !isFlagToken(args[i]) && taskFilter == "" {
			taskFilter = strings.TrimSpace(args[i])
		}
	}

	type dispatchedItem struct {
		TaskID       string `json:"taskId"`
		WorkerKey    string `json:"workerKey"`
		Branch       string `json:"branch"`
		WorktreePath string `json:"worktreePath"`
		BaseSHA      string `json:"baseSha,omitempty"`
	}
	var dispatched []dispatchedItem
	var updatedRun RunRecord
	var startedTasks []RunTask
	now := time.Now().UnixMilli()

	err := withFileLock(runsFile()+".lock", func() error {
		doc := loadRunsUnlocked()
		rIdx := findRunIdx(doc, runID)
		if rIdx < 0 {
			return fmt.Errorf("run %q not found", runID)
		}
		r := &doc.Runs[rIdx]
		for i := range r.Tasks {
			t := &r.Tasks[i]
			if taskFilter != "" && t.ID != taskFilter {
				continue
			}
			if t.Status != taskStatusReady {
				continue
			}
			wk := fmt.Sprintf("%s-%s", r.ID, t.ID)
			branch := runTaskBranchName(r.ID, t.ID)
			wtPath := ""
			baseSHA := ""
			if r.RepoRoot != "" {
				if dryRun {
					wtPath = runTaskWorktreePath(r.RepoRoot, r.ID, t.ID)
				} else {
					var werr error
					wtPath, branch, baseSHA, werr = createRunTaskWorktree(r.RepoRoot, r.BaseBranch, r.ID, t.ID)
					if werr != nil {
						return werr
					}
				}
			}
			dispatched = append(dispatched, dispatchedItem{
				TaskID:       t.ID,
				WorkerKey:    wk,
				Branch:       branch,
				WorktreePath: wtPath,
				BaseSHA:      baseSHA,
			})
			if !dryRun {
				t.Status = taskStatusRunning
				t.WorkerKey = wk
				t.Branch = branch
				t.WorktreePath = wtPath
				t.StartedAt = now
				t.LastEventAt = now
				t.UpdatedAt = now
				startedTasks = append(startedTasks, *t)
				_ = upsertWorker(WorkerRecord{
					WorkerKey:    wk,
					ProjectID:    r.ProjectID,
					Role:         t.Role,
					Task:         t.Title,
					RepoRoot:     r.RepoRoot,
					BaseSHA:      baseSHA,
					BaseBranch:   r.BaseBranch,
					Branch:       branch,
					WorktreePath: wtPath,
					WorkerStatus: "working",
				})
			}
		}
		if !dryRun && len(startedTasks) > 0 {
			recomputeRunState(r, now)
			updatedRun = *r
			return saveRunsUnlocked(doc)
		}
		updatedRun = *r
		return nil
	})
	if err != nil {
		return outErr("dispatch_failed", err.Error())
	}

	if !dryRun {
		for i := range startedTasks {
			t := startedTasks[i]
			emitRunHook(updatedRun, &t, eventWorkerIniciado,
				fmt.Sprintf("Worker %s started in %s", t.WorkerKey, t.Branch),
				t.WorktreePath,
				map[string]any{"branch": t.Branch, "worktreePath": t.WorktreePath})
		}
	}

	var b strings.Builder
	b.WriteString(fmt.Sprintf("Dispatched %d task(s) for %s (dryRun=%v)\n", len(dispatched), runID, dryRun))
	for _, d := range dispatched {
		b.WriteString(fmt.Sprintf("  - %s: branch=%s worktree=%s\n", d.TaskID, d.Branch, d.WorktreePath))
	}
	return outOK(map[string]any{"runId": runID, "dispatched": dispatched, "count": len(dispatched), "dryRun": dryRun}, b.String())
}
