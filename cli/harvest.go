package main

import (
	"fmt"
	"strings"
	"time"
)

func detectTouchedFiles(worktreePath, baseBranch string) []string {
	if strings.TrimSpace(worktreePath) == "" {
		return nil
	}
	base := strings.TrimSpace(baseBranch)
	if base == "" {
		base = "HEAD~1"
	}
	out, _, err := gitExec(worktreePath, "diff", "--name-only", base+"...HEAD")
	if err != nil {
		return nil
	}
	var files []string
	for _, line := range strings.Split(out, "\n") {
		if s := strings.TrimSpace(line); s != "" {
			files = append(files, s)
		}
	}
	return files
}

func runWorkerDone(args []string) int {
	runID, taskID, rem := parseRunTaskFlags(args)
	var summary, filesRaw, testsRan string
	var testsPassed *bool
	for i := 0; i < len(rem); i++ {
		switch rem[i] {
		case "--summary", "-s":
			if i+1 < len(rem) {
				i++
				summary = strings.TrimSpace(rem[i])
			}
		case "--files", "-f":
			if i+1 < len(rem) {
				i++
				filesRaw = strings.TrimSpace(rem[i])
			}
		case "--tests":
			if i+1 < len(rem) {
				i++
				testsRan = strings.TrimSpace(rem[i])
			}
		case "--tests-passed":
			v := true
			testsPassed = &v
		case "--tests-failed":
			v := false
			testsPassed = &v
		}
	}
	if runID == "" || taskID == "" || summary == "" {
		return outErr("usage", "Usage: james-herdr worker done --run <id> --task <tid> --summary \"<text>\" [--files \"a,b\"] [--tests \"<cmd>\"] [--tests-passed|--tests-failed]")
	}

	var files []string
	if filesRaw != "" {
		for _, f := range strings.Split(filesRaw, ",") {
			if s := strings.TrimSpace(f); s != "" {
				files = append(files, s)
			}
		}
	}

	var updatedRun RunRecord
	var updatedTask RunTask
	var transitions []RunTransition
	now := time.Now().UnixMilli()

	err := withFileLock(runsFile()+".lock", func() error {
		doc := loadRunsUnlocked()
		rIdx := findRunIdx(doc, runID)
		if rIdx < 0 {
			return fmt.Errorf("run %q not found", runID)
		}
		r := &doc.Runs[rIdx]
		tIdx := findTaskIdx(r, taskID)
		if tIdx < 0 {
			return fmt.Errorf("task %q not found in run %q", taskID, runID)
		}
		t := &r.Tasks[tIdx]
		if len(files) == 0 && t.WorktreePath != "" {
			files = detectTouchedFiles(t.WorktreePath, r.BaseBranch)
		}
		t.Status = taskStatusDone
		t.Summary = summary
		t.FilesTouched = files
		t.TestsRan = testsRan
		t.TestsPassed = testsPassed
		t.LastEventAt = now
		t.UpdatedAt = now
		t.FinishedAt = now
		transitions = recomputeRunState(r, now)
		updatedRun = *r
		updatedTask = *t
		return saveRunsUnlocked(doc)
	})
	if err != nil {
		return outErr("done_failed", err.Error())
	}

	data := map[string]any{
		"summary":      updatedTask.Summary,
		"filesTouched": updatedTask.FilesTouched,
		"testsRan":     updatedTask.TestsRan,
		"branch":       updatedTask.Branch,
		"worktreePath": updatedTask.WorktreePath,
	}
	if updatedTask.TestsPassed != nil {
		data["testsPassed"] = *updatedTask.TestsPassed
	}
	emitRunHook(updatedRun, &updatedTask, eventWorkerDone, updatedTask.Summary, updatedTask.TestsRan, data)
	emitTransitions(updatedRun, transitions)

	return outOK(map[string]any{"run": updatedRun, "task": updatedTask},
		fmt.Sprintf("Completed %s/%s (%d files, run=%s)\n", runID, taskID, len(updatedTask.FilesTouched), updatedRun.Status))
}

type HarvestResult struct {
	RunID           string   `json:"runId"`
	TaskID          string   `json:"taskId"`
	Strategy        string   `json:"strategy"`
	BaseBranch      string   `json:"baseBranch"`
	WorkerBranch    string   `json:"workerBranch"`
	DryRun          bool     `json:"dryRun"`
	DiffStat        string   `json:"diffStat"`
	HarvestCommit   string   `json:"harvestCommit,omitempty"`
	CleanedUp       bool     `json:"cleanedUp,omitempty"`
	ConflictedFiles []string `json:"conflictedFiles,omitempty"`
}

func harvestRunTask(runID, taskID, strategy string, cleanup, dryRun bool) (HarvestResult, error) {
	if strategy == "" {
		strategy = "merge"
	}
	if strategy != "merge" && strategy != "squash" && strategy != "cherry-pick" {
		return HarvestResult{}, fmt.Errorf("invalid strategy %q (use merge, squash, or cherry-pick)", strategy)
	}

	doc := loadRuns()
	rIdx := findRunIdx(doc, runID)
	if rIdx < 0 {
		return HarvestResult{}, fmt.Errorf("run %q not found", runID)
	}
	r := doc.Runs[rIdx]
	tIdx := findTaskIdx(&r, taskID)
	if tIdx < 0 {
		return HarvestResult{}, fmt.Errorf("task %q not found in run %q", taskID, runID)
	}
	t := r.Tasks[tIdx]
	if r.RepoRoot == "" || t.Branch == "" {
		return HarvestResult{}, fmt.Errorf("task %s/%s has no git repo/branch to harvest", runID, taskID)
	}
	baseBranch := r.BaseBranch
	if baseBranch == "" {
		baseBranch = gitCurrentBranch(r.RepoRoot)
	}
	diffStat, _, err := gitExec(r.RepoRoot, "diff", "--stat", baseBranch+".."+t.Branch)
	if err != nil {
		return HarvestResult{}, fmt.Errorf("diff stat %s..%s: %w", baseBranch, t.Branch, err)
	}

	res := HarvestResult{
		RunID:        runID,
		TaskID:       taskID,
		Strategy:     strategy,
		BaseBranch:   baseBranch,
		WorkerBranch: t.Branch,
		DryRun:       dryRun,
		DiffStat:     strings.TrimSpace(diffStat),
	}
	if dryRun {
		return res, nil
	}

	// Guard: base repo must be clean before merging/cherry-picking.
	statusOut, _, err := gitExec(r.RepoRoot, "status", "--porcelain")
	if err != nil {
		return res, fmt.Errorf("check base repo status: %w", err)
	}
	if strings.TrimSpace(statusOut) != "" {
		return res, fmt.Errorf("base repository %s has uncommitted changes; commit or clean before harvesting", r.RepoRoot)
	}

	curBranch := gitCurrentBranch(r.RepoRoot)
	if curBranch != baseBranch {
		if _, stderr, err := gitExec(r.RepoRoot, "checkout", baseBranch); err != nil {
			return res, fmt.Errorf("checkout %s: %s", baseBranch, strings.TrimSpace(stderr))
		}
	}

	commitMsg := fmt.Sprintf("harvest(%s/%s): %s", runID, taskID, t.Title)
	var opErr error
	var opStderr string
	switch strategy {
	case "merge":
		_, opStderr, opErr = gitExecHooks(r.RepoRoot, false, "merge", "--no-ff", "-m", commitMsg, t.Branch)
	case "squash":
		_, opStderr, opErr = gitExecHooks(r.RepoRoot, false, "merge", "--squash", t.Branch)
		if opErr == nil {
			_, opStderr, opErr = gitExecHooks(r.RepoRoot, false, "commit", "-m", commitMsg)
		}
	case "cherry-pick":
		_, opStderr, opErr = gitExecHooks(r.RepoRoot, false, "cherry-pick", baseBranch+".."+t.Branch)
	}

	if opErr != nil {
		// Detect conflicted files and abort cleanly without auto-resolving.
		confOut, _, _ := gitExec(r.RepoRoot, "diff", "--name-only", "--diff-filter=U")
		var conflicts []string
		for _, line := range strings.Split(confOut, "\n") {
			if s := strings.TrimSpace(line); s != "" {
				conflicts = append(conflicts, s)
			}
		}
		res.ConflictedFiles = conflicts
		if strategy == "cherry-pick" {
			_, _, _ = gitExec(r.RepoRoot, "cherry-pick", "--abort")
		} else {
			_, _, _ = gitExec(r.RepoRoot, "merge", "--abort")
			if strategy == "squash" {
				_, _, _ = gitExec(r.RepoRoot, "reset", "--hard", "HEAD")
			}
		}
		if len(conflicts) > 0 {
			return res, fmt.Errorf("harvest conflict in %s (aborted cleanly; resolve manually): %s", strings.Join(conflicts, ", "), strings.TrimSpace(opStderr))
		}
		return res, fmt.Errorf("harvest %s failed: %s", strategy, strings.TrimSpace(opStderr))
	}

	headSHA, _ := gitRevParse(r.RepoRoot, "HEAD")
	res.HarvestCommit = shortSHA(headSHA)

	now := time.Now().UnixMilli()
	_ = withFileLock(runsFile()+".lock", func() error {
		d := loadRunsUnlocked()
		ri := findRunIdx(d, runID)
		if ri < 0 {
			return nil
		}
		ti := findTaskIdx(&d.Runs[ri], taskID)
		if ti < 0 {
			return nil
		}
		d.Runs[ri].Tasks[ti].Harvested = true
		d.Runs[ri].Tasks[ti].HarvestCommit = res.HarvestCommit
		d.Runs[ri].Tasks[ti].HarvestStrategy = strategy
		d.Runs[ri].Tasks[ti].UpdatedAt = now
		d.Runs[ri].UpdatedAt = now
		return saveRunsUnlocked(d)
	})

	if cleanup && t.WorktreePath != "" {
		if cerr := cleanupRunTaskWorktree(r.RepoRoot, t.WorktreePath, t.Branch, baseBranch, true); cerr == nil {
			res.CleanedUp = true
		}
	}
	return res, nil
}

func runRunsHarvest(args []string) int {
	if len(args) < 2 {
		return outErr("usage", "Usage: james-herdr runs harvest <run-id> <task-id> [--strategy merge|squash|cherry-pick] [--cleanup] [--dry-run]")
	}
	runID := strings.TrimSpace(args[0])
	taskID := strings.TrimSpace(args[1])
	strategy := "merge"
	var cleanup, dryRun bool
	for i := 2; i < len(args); i++ {
		switch args[i] {
		case "--strategy":
			if i+1 < len(args) {
				i++
				strategy = strings.ToLower(strings.TrimSpace(args[i]))
			}
		case "--cleanup":
			cleanup = true
		case "--dry-run":
			dryRun = true
		}
	}
	res, err := harvestRunTask(runID, taskID, strategy, cleanup, dryRun)
	if err != nil {
		if len(res.ConflictedFiles) > 0 {
			return outErrDetails("harvest_conflict", err.Error(), false, map[string]any{"conflictedFiles": res.ConflictedFiles})
		}
		return outErr("harvest_failed", err.Error())
	}
	human := fmt.Sprintf("Harvested %s/%s via %s -> %s (cleanup=%v, dryRun=%v)\n%s\n",
		res.RunID, res.TaskID, res.Strategy, res.HarvestCommit, res.CleanedUp, res.DryRun, res.DiffStat)
	return outOK(res, human)
}
