package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func initReconcileTestRepo(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir repo: %v", err)
	}
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	run("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("hi\n"), 0o644); err != nil {
		t.Fatalf("write readme: %v", err)
	}
	run("add", "README.md")
	run("commit", "-m", "init")
}

func stubReconcileDeps(t *testing.T, liveAddrs map[string]bool, hcOK bool, alivePIDs map[int]bool) {
	t.Helper()
	origHC := hcListLiveAddresses
	origPID := isPIDAliveFunc
	hcListLiveAddresses = func() (map[string]bool, bool) {
		return liveAddrs, hcOK
	}
	isPIDAliveFunc = func(pid int) bool {
		return alivePIDs[pid]
	}
	t.Cleanup(func() {
		hcListLiveAddresses = origHC
		isPIDAliveFunc = origPID
	})
}

func TestReconcileOrphanWorkerDeadPortBlockedTask(t *testing.T) {
	tmp := setupTestEnv(t)
	repo := filepath.Join(tmp, "repo")
	initReconcileTestRepo(t, repo)

	wtPath := filepath.Join(tmp, "wt-orphan")
	cmd := exec.Command("git", "-C", repo, "worktree", "add", "-b", "jh/orphan", wtPath, "main")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git worktree add failed: %v\n%s", err, string(out))
	}
	cmd = exec.Command("git", "-C", repo, "worktree", "lock", "--reason", "jh:wk-orphan", wtPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git worktree lock failed: %v\n%s", err, string(out))
	}

	projDoc := ProjectsDoc{
		Version: currentProjectsVersion,
		Projects: []Project{{
			ID:      "proj-a",
			Name:    "Proj A",
			Folders: []Folder{{Path: repo, Label: "repo", Role: "main"}},
		}},
	}
	saveProjects(projDoc, false)

	if err := saveWorkers(WorkersDoc{
		Version: currentWorkersVersion,
		Workers: []WorkerRecord{
			{
				WorkerKey:    "wk-orphan",
				ProjectID:    "proj-a",
				Role:         "implementer",
				Address:      "t-gone",
				RepoRoot:     repo,
				Branch:       "jh/orphan",
				WorktreePath: wtPath,
				WorkerStatus: "working",
			},
			{
				WorkerKey:    "wk-live",
				ProjectID:    "proj-a",
				Role:         "implementer",
				Address:      "t-alive",
				RepoRoot:     repo,
				NoWorktree:   true,
				WorkerStatus: "working",
			},
		},
	}); err != nil {
		t.Fatalf("saveWorkers: %v", err)
	}

	if err := savePortsUnlocked(PortsDoc{
		Version: currentPortsVersion,
		Allocations: map[string]PortAllocation{
			"wk-orphan": {
				WorkerKey: "wk-orphan",
				ProjectID: "proj-a",
				PID:       999999,
				Start:     10000,
				End:       10009,
				Size:      10,
			},
			"wk-live": {
				WorkerKey: "wk-live",
				ProjectID: "proj-a",
				PID:       4242,
				Start:     10010,
				End:       10019,
				Size:      10,
			},
		},
	}); err != nil {
		t.Fatalf("savePorts: %v", err)
	}

	if err := saveLeadTasks(LeadTasksDoc{
		Version:   currentLeadTasksVersion,
		ProjectID: "proj-a",
		Tasks: []LeadTask{
			{
				ID:        "task-1",
				Title:     "Orphan task",
				Status:    "in_progress",
				WorkerKey: "wk-orphan",
				DependsOn: []string{},
			},
			{
				ID:        "task-2",
				Title:     "Live task",
				Status:    "in_progress",
				WorkerKey: "wk-live",
				DependsOn: []string{},
			},
		},
	}); err != nil {
		t.Fatalf("saveLeadTasks: %v", err)
	}

	stubReconcileDeps(t, map[string]bool{"t-alive": true}, true, map[int]bool{4242: true})

	summary, err := runReconcileLogic("proj-a", false)
	if err != nil {
		t.Fatalf("runReconcileLogic: %v", err)
	}
	if summary.DestructiveActions != 0 {
		t.Fatalf("expected 0 destructive actions, got %d", summary.DestructiveActions)
	}
	if len(summary.InterruptedWorkers) != 1 || summary.InterruptedWorkers[0].WorkerKey != "wk-orphan" {
		t.Fatalf("unexpected interruptedWorkers: %+v", summary.InterruptedWorkers)
	}
	if len(summary.ReleasedPorts) != 1 || summary.ReleasedPorts[0].WorkerKey != "wk-orphan" || summary.ReleasedPorts[0].Reason != "pid_dead" {
		t.Fatalf("unexpected releasedPorts: %+v", summary.ReleasedPorts)
	}
	if len(summary.BlockedTasks) != 1 || summary.BlockedTasks[0].TaskID != "task-1" {
		t.Fatalf("unexpected blockedTasks: %+v", summary.BlockedTasks)
	}

	// Worktree must still exist on disk (non-destructive).
	if _, err := os.Stat(wtPath); err != nil {
		t.Fatalf("expected orphan worktree to be preserved: %v", err)
	}

	// Verify persisted state.
	wRec, ok := findWorkerByKey("wk-orphan")
	if !ok || wRec.WorkerStatus != "interrupted" {
		t.Fatalf("expected wk-orphan status=interrupted, got %+v (ok=%v)", wRec, ok)
	}
	wLive, ok := findWorkerByKey("wk-live")
	if !ok || wLive.WorkerStatus != "working" {
		t.Fatalf("expected wk-live status=working, got %+v (ok=%v)", wLive, ok)
	}
	pdoc := loadPortsUnlocked()
	if _, exists := pdoc.Allocations["wk-orphan"]; exists {
		t.Fatalf("expected wk-orphan port to be released")
	}
	if _, exists := pdoc.Allocations["wk-live"]; !exists {
		t.Fatalf("expected wk-live port to remain allocated")
	}
	tdoc, exists := loadLeadTasks("proj-a")
	if !exists {
		t.Fatalf("expected tasks.json to exist")
	}
	if tdoc.Tasks[0].Status != "blocked" || tdoc.Tasks[0].BlockedReason != "worker_interrupted:wk-orphan" {
		t.Fatalf("unexpected task-1 after reconcile: %+v", tdoc.Tasks[0])
	}
	if tdoc.Tasks[1].Status != "in_progress" {
		t.Fatalf("expected task-2 unchanged, got %+v", tdoc.Tasks[1])
	}

	// Idempotency: running again makes zero changes.
	summary2, err := runReconcileLogic("proj-a", false)
	if err != nil {
		t.Fatalf("second runReconcileLogic: %v", err)
	}
	if summary2.ChangesCount != 0 {
		t.Fatalf("expected idempotent 0 changes, got %d (%+v)", summary2.ChangesCount, summary2)
	}
}

func TestReconcileDryRunDoesNotModifyDisk(t *testing.T) {
	tmp := setupTestEnv(t)
	_ = tmp

	if err := saveWorkers(WorkersDoc{
		Version: currentWorkersVersion,
		Workers: []WorkerRecord{{
			WorkerKey:    "wk-dry",
			ProjectID:    "proj-dry",
			Role:         "implementer",
			Address:      "t-missing",
			NoWorktree:   true,
			WorkerStatus: "working",
		}},
	}); err != nil {
		t.Fatalf("saveWorkers: %v", err)
	}
	if err := savePortsUnlocked(PortsDoc{
		Version: currentPortsVersion,
		Allocations: map[string]PortAllocation{
			"wk-dry": {
				WorkerKey: "wk-dry",
				ProjectID: "proj-dry",
				PID:       888888,
				Start:     10100,
				End:       10109,
				Size:      10,
			},
		},
	}); err != nil {
		t.Fatalf("savePorts: %v", err)
	}
	if err := saveLeadTasks(LeadTasksDoc{
		Version:   currentLeadTasksVersion,
		ProjectID: "proj-dry",
		Tasks: []LeadTask{{
			ID:        "task-dry",
			Title:     "Dry task",
			Status:    "in_progress",
			WorkerKey: "wk-dry",
			DependsOn: []string{},
		}},
	}); err != nil {
		t.Fatalf("saveLeadTasks: %v", err)
	}

	wBefore, err := os.ReadFile(workersFile())
	if err != nil {
		t.Fatalf("read workers before: %v", err)
	}
	pBefore, err := os.ReadFile(portsFile())
	if err != nil {
		t.Fatalf("read ports before: %v", err)
	}
	tBefore, err := os.ReadFile(leadTasksPath("proj-dry"))
	if err != nil {
		t.Fatalf("read tasks before: %v", err)
	}

	stubReconcileDeps(t, map[string]bool{}, true, map[int]bool{})

	summary, err := runReconcileLogic("proj-dry", true)
	if err != nil {
		t.Fatalf("runReconcileLogic dry-run: %v", err)
	}
	if !summary.DryRun || summary.ChangesCount != 3 {
		t.Fatalf("expected dry-run with 3 planned changes, got %+v", summary)
	}

	wAfter, _ := os.ReadFile(workersFile())
	pAfter, _ := os.ReadFile(portsFile())
	tAfter, _ := os.ReadFile(leadTasksPath("proj-dry"))
	if string(wBefore) != string(wAfter) {
		t.Fatalf("dry-run modified workers.json")
	}
	if string(pBefore) != string(pAfter) {
		t.Fatalf("dry-run modified ports.json")
	}
	if string(tBefore) != string(tAfter) {
		t.Fatalf("dry-run modified tasks.json")
	}
}

func TestReconcileDivergentWorktreeQuarantinedWithoutDeletion(t *testing.T) {
	tmp := setupTestEnv(t)
	repo := filepath.Join(tmp, "repo")
	initReconcileTestRepo(t, repo)

	wtPath := filepath.Join(tmp, "wt-orphan-untracked")
	cmd := exec.Command("git", "-C", repo, "worktree", "add", "-b", "jh/untracked", wtPath, "main")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git worktree add failed: %v\n%s", err, string(out))
	}

	saveProjects(ProjectsDoc{
		Version: currentProjectsVersion,
		Projects: []Project{{
			ID:      "proj-q",
			Name:    "Proj Q",
			Folders: []Folder{{Path: repo, Label: "repo", Role: "main"}},
		}},
	}, false)

	stubReconcileDeps(t, map[string]bool{}, true, map[int]bool{})

	summary, err := runReconcileLogic("proj-q", false)
	if err != nil {
		t.Fatalf("runReconcileLogic: %v", err)
	}
	if summary.QuarantineCount == 0 {
		t.Fatalf("expected orphan worktree in quarantine, got %+v", summary)
	}
	if summary.DestructiveActions != 0 {
		t.Fatalf("expected 0 destructive actions, got %d", summary.DestructiveActions)
	}
	if _, err := os.Stat(wtPath); err != nil {
		t.Fatalf("expected quarantined worktree to remain on disk: %v", err)
	}
}

func TestReconcileConsistentNoChanges(t *testing.T) {
	setupTestEnv(t)
	if err := saveWorkers(WorkersDoc{
		Version: currentWorkersVersion,
		Workers: []WorkerRecord{{
			WorkerKey:    "wk-ok",
			ProjectID:    "proj-ok",
			Role:         "implementer",
			Address:      "t-ok",
			NoWorktree:   true,
			WorkerStatus: "working",
		}},
	}); err != nil {
		t.Fatalf("saveWorkers: %v", err)
	}
	if err := savePortsUnlocked(PortsDoc{
		Version: currentPortsVersion,
		Allocations: map[string]PortAllocation{
			"wk-ok": {
				WorkerKey: "wk-ok",
				ProjectID: "proj-ok",
				PID:       1234,
				Start:     10200,
				End:       10209,
				Size:      10,
			},
		},
	}); err != nil {
		t.Fatalf("savePorts: %v", err)
	}

	stubReconcileDeps(t, map[string]bool{"t-ok": true}, true, map[int]bool{1234: true})

	summary, err := runReconcileLogic("proj-ok", false)
	if err != nil {
		t.Fatalf("runReconcileLogic: %v", err)
	}
	if summary.ChangesCount != 0 || summary.QuarantineCount != 0 {
		t.Fatalf("expected clean reconcile with no changes/quarantine, got %+v", summary)
	}
}

func TestAllocateWorkerPortsRecordsPIDAndFallback(t *testing.T) {
	setupTestEnv(t)

	alloc, err := allocateWorkerPorts("wk-pid", "proj-pid", 4242)
	if err != nil {
		t.Fatalf("allocateWorkerPorts: %v", err)
	}
	if alloc.PID != 4242 {
		t.Fatalf("expected PID 4242 in allocation, got %d", alloc.PID)
	}

	// Legacy entry without PID in ports.json still works and falls back to worker.PID.
	if err := savePortsUnlocked(PortsDoc{
		Version: currentPortsVersion,
		Allocations: map[string]PortAllocation{
			"wk-legacy": {WorkerKey: "wk-legacy", ProjectID: "proj-pid", Start: 10300, End: 10309, Size: 10},
		},
	}); err != nil {
		t.Fatalf("savePortsUnlocked: %v", err)
	}
	if err := saveWorkers(WorkersDoc{
		Version: currentWorkersVersion,
		Workers: []WorkerRecord{
			{WorkerKey: "wk-legacy", ProjectID: "proj-pid", Role: "implementer", Address: "t-leg", NoWorktree: true, PID: 9876, WorkerStatus: "working"},
		},
	}); err != nil {
		t.Fatalf("saveWorkers: %v", err)
	}

	stubReconcileDeps(t, map[string]bool{"t-leg": true}, true, map[int]bool{9876: false})
	summary, err := runReconcileLogic("proj-pid", false)
	if err != nil {
		t.Fatalf("runReconcileLogic: %v", err)
	}
	if len(summary.ReleasedPorts) != 1 || summary.ReleasedPorts[0].Reason != "pid_dead" || summary.ReleasedPorts[0].PID != 9876 {
		t.Fatalf("expected legacy port released via worker PID fallback, got %+v", summary.ReleasedPorts)
	}
}

func TestAgentWorkersSetPIDAndReconcileReleasesDeadPID(t *testing.T) {
	setupTestEnv(t)

	// Allocate port without PID (simulates delegate called before terminal exists).
	alloc, err := allocateWorkerPorts("wk-auto", "proj-auto")
	if err != nil {
		t.Fatalf("allocateWorkerPorts: %v", err)
	}
	if alloc.PID != 0 {
		t.Fatalf("expected initial PID 0, got %d", alloc.PID)
	}
	if err := saveWorkers(WorkersDoc{
		Version: currentWorkersVersion,
		Workers: []WorkerRecord{
			{WorkerKey: "wk-auto", ProjectID: "proj-auto", Role: "implementer", NoWorktree: true, WorkerStatus: "working"},
		},
	}); err != nil {
		t.Fatalf("saveWorkers: %v", err)
	}

	// Missing counterpart flag or unknown worker fails cleanly.
	if code := runAgentWorkers([]string{"--pid", "5555"}); code == 0 {
		t.Fatalf("expected error for --pid without --worker")
	}
	if code := runAgentWorkers([]string{"--worker", "wk-auto"}); code == 0 {
		t.Fatalf("expected error for --worker without --pid")
	}
	if code := runAgentWorkers([]string{"--worker", "wk-auto", "--pid", "0"}); code == 0 {
		t.Fatalf("expected error for non-positive --pid")
	}
	if code := runAgentWorkers([]string{"--worker", "wk-nope", "--pid", "5555"}); code == 0 {
		t.Fatalf("expected error for unknown worker")
	}

	// Record initial PID, then overwrite (simulates resume/handoff relaunch).
	if code := runAgentWorkers([]string{"--worker", "wk-auto", "--pid", "5555"}); code != 0 {
		t.Fatalf("expected runAgentWorkers --worker --pid to succeed")
	}
	if code := runAgentWorkers([]string{"--worker", "wk-auto", "--pid", "6666"}); code != 0 {
		t.Fatalf("expected runAgentWorkers overwrite PID to succeed")
	}

	rec, ok := findWorkerByKey("wk-auto")
	if !ok || rec.PID != 6666 {
		t.Fatalf("expected worker PID 6666, got %+v (ok=%v)", rec, ok)
	}
	pdoc := loadPortsUnlocked()
	if pdoc.Allocations["wk-auto"].PID != 6666 {
		t.Fatalf("expected port allocation PID 6666, got %+v", pdoc.Allocations["wk-auto"])
	}

	// Dead PID releases port even when workerStatus is still "working" and hc is unavailable.
	stubReconcileDeps(t, nil, false, map[int]bool{6666: false})
	summary, err := runReconcileLogic("proj-auto", false)
	if err != nil {
		t.Fatalf("runReconcileLogic: %v", err)
	}
	if len(summary.ReleasedPorts) != 1 || summary.ReleasedPorts[0].Reason != "pid_dead" || summary.ReleasedPorts[0].PID != 6666 {
		t.Fatalf("expected port released by dead PID regardless of status, got %+v", summary.ReleasedPorts)
	}
	pdoc = loadPortsUnlocked()
	if _, exists := pdoc.Allocations["wk-auto"]; exists {
		t.Fatalf("expected wk-auto port allocation removed after reconcile")
	}
}

func TestReconcilePrunesCancelledRunsDiscardedWorkersAndOrphanPrefs(t *testing.T) {
	setupTestEnv(t)

	if err := saveRunsUnlocked(RunsDoc{
		Version: currentRunsVersion,
		Runs: []RunRecord{
			{
				ID:        "run_cancelled_1",
				ProjectID: "proj-prune",
				Status:    runStatusCancelled,
				Tasks:     []RunTask{{ID: "t1", Status: taskStatusFailed, WorkerKey: "run_cancelled_1-t1"}},
			},
			{
				ID:        "run_done_1",
				ProjectID: "proj-prune",
				Status:    runStatusDone,
			},
		},
	}); err != nil {
		t.Fatalf("saveRunsUnlocked: %v", err)
	}

	if err := saveWorkers(WorkersDoc{
		Version: currentWorkersVersion,
		Workers: []WorkerRecord{
			{
				WorkerKey:    "run_cancelled_1-t1",
				ProjectID:    "proj-prune",
				Role:         "auditor",
				WorkerStatus: "discarded",
			},
			{
				WorkerKey:    "wk-keep",
				ProjectID:    "proj-prune",
				Role:         "implementer",
				NoWorktree:   true,
				WorkerStatus: "working",
			},
		},
	}); err != nil {
		t.Fatalf("saveWorkers: %v", err)
	}

	prefsRaw := `{
  "collapsed": {},
  "sessions": {
    "pinned": ["wk:run_cancelled_1-t1", "wk:wk-keep"],
    "settled": {
      "wk:run_cancelled_1-t1": {"at": 100, "reason": "worker_closed"},
      "wk:wk-keep": {"at": 200, "reason": "done"}
    },
    "seenAt": {"t1": 100}
  }
}`
	if err := writeAtomic(projectPrefsFile(), []byte(prefsRaw)); err != nil {
		t.Fatalf("write project-prefs: %v", err)
	}

	stubReconcileDeps(t, nil, false, map[int]bool{})

	// Dry-run reports candidates without mutating files.
	drySummary, err := runReconcileLogic("proj-prune", true)
	if err != nil {
		t.Fatalf("dry-run reconcile: %v", err)
	}
	if len(drySummary.PrunedRuns) != 1 || len(drySummary.PrunedWorkers) != 1 || len(drySummary.PrunedPrefs) != 1 {
		t.Fatalf("unexpected dry-run prune counts: %+v", drySummary)
	}
	if len(loadRunsUnlocked().Runs) != 2 || len(loadWorkers().Workers) != 2 {
		t.Fatalf("dry-run must not mutate runs.json or workers.json")
	}

	// Real reconcile prunes cancelled run, discarded worker, and orphan wk:* prefs.
	summary, err := runReconcileLogic("proj-prune", false)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if len(summary.PrunedRuns) != 1 || summary.PrunedRuns[0] != "run_cancelled_1" {
		t.Fatalf("expected run_cancelled_1 pruned, got %+v", summary.PrunedRuns)
	}
	if len(summary.PrunedWorkers) != 1 || summary.PrunedWorkers[0] != "run_cancelled_1-t1" {
		t.Fatalf("expected run_cancelled_1-t1 pruned, got %+v", summary.PrunedWorkers)
	}
	if len(summary.PrunedPrefs) != 1 || summary.PrunedPrefs[0] != "wk:run_cancelled_1-t1" {
		t.Fatalf("expected wk:run_cancelled_1-t1 pref pruned, got %+v", summary.PrunedPrefs)
	}
	if rdoc := loadRunsUnlocked(); len(rdoc.Runs) != 1 || rdoc.Runs[0].ID != "run_done_1" {
		t.Fatalf("unexpected remaining runs: %+v", rdoc.Runs)
	}
	if wdoc := loadWorkers(); len(wdoc.Workers) != 1 || wdoc.Workers[0].WorkerKey != "wk-keep" {
		t.Fatalf("unexpected remaining workers: %+v", wdoc.Workers)
	}
	updatedPrefs, err := os.ReadFile(projectPrefsFile())
	if err != nil {
		t.Fatalf("read project-prefs: %v", err)
	}
	if string(updatedPrefs) == "" || len(updatedPrefs) == 0 {
		t.Fatalf("empty project-prefs after prune")
	}
	if bytesContains := filepath.Base(projectPrefsFile()); bytesContains == "" {
		t.Fatalf("impossible")
	}
	if stringContains := string(updatedPrefs); containsStr(stringContains, "run_cancelled_1-t1") {
		t.Fatalf("expected orphan pref removed, still found in:\n%s", stringContains)
	}
	if !containsStr(string(updatedPrefs), "wk:wk-keep") {
		t.Fatalf("expected live worker pref preserved, got:\n%s", string(updatedPrefs))
	}
}

func containsStr(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
