package main

import (
	"testing"
	"time"
)

func TestRunModelDependenciesAndBlocking(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	run, err := createRunRecord("Ship feature X", "proj_test", "", "master", "lead", 300, []RunTask{
		{ID: "t1", Title: "Setup schema", Prompt: "Create schema"},
		{ID: "t2", Title: "Build API", Prompt: "Build API", DependsOn: []string{"t1"}},
		{ID: "t3", Title: "Write docs", Prompt: "Write docs", DependsOn: []string{"t2"}},
	})
	if err != nil {
		t.Fatalf("createRunRecord failed: %v", err)
	}
	if run.Status != runStatusRunning {
		t.Fatalf("expected run running, got %s", run.Status)
	}
	if run.Tasks[0].Status != taskStatusReady {
		t.Fatalf("expected t1 ready, got %s", run.Tasks[0].Status)
	}
	if run.Tasks[1].Status != taskStatusPending || run.Tasks[2].Status != taskStatusPending {
		t.Fatalf("expected t2/t3 pending, got %s/%s", run.Tasks[1].Status, run.Tasks[2].Status)
	}

	// Fail t1 -> t2 and t3 must cascade to blocked with reason.
	now := time.Now().UnixMilli()
	run.Tasks[0].Status = taskStatusFailed
	recomputeRunState(&run, now)
	if run.Tasks[1].Status != taskStatusBlocked {
		t.Fatalf("expected t2 blocked, got %s", run.Tasks[1].Status)
	}
	if run.Tasks[2].Status != taskStatusBlocked {
		t.Fatalf("expected t3 transitively blocked, got %s", run.Tasks[2].Status)
	}
	if run.Status != runStatusFailed {
		t.Fatalf("expected run failed, got %s", run.Status)
	}
}

func TestRunModelCycleDetection(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	_, err := createRunRecord("Cycle test", "", "", "", "arthur", 0, []RunTask{
		{ID: "a", Title: "A", DependsOn: []string{"b"}},
		{ID: "b", Title: "B", DependsOn: []string{"a"}},
	})
	if err == nil {
		t.Fatalf("expected DAG cycle error")
	}
}

func TestRunReconcileDeadProcess(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	origHC := hcListLiveAddresses
	origPID := isPIDAliveFunc
	defer func() {
		hcListLiveAddresses = origHC
		isPIDAliveFunc = origPID
	}()
	hcListLiveAddresses = func() (map[string]bool, bool) { return map[string]bool{}, true }
	isPIDAliveFunc = func(pid int) bool { return false }

	run, err := createRunRecord("Reconcile test", "proj_1", "", "master", "lead", 0, []RunTask{
		{ID: "t1", Title: "Worker 1"},
		{ID: "t2", Title: "Worker 2", DependsOn: []string{"t1"}},
	})
	if err != nil {
		t.Fatalf("createRunRecord: %v", err)
	}

	// Simulate t1 running with a PID that dies when app restarts.
	err = withFileLock(runsFile()+".lock", func() error {
		doc := loadRunsUnlocked()
		doc.Runs[0].Tasks[0].Status = taskStatusRunning
		doc.Runs[0].Tasks[0].PID = 999999
		doc.Runs[0].Tasks[0].Address = "t99"
		return saveRunsUnlocked(doc)
	})
	if err != nil {
		t.Fatalf("update run: %v", err)
	}

	reconciled, err := reconcileRunsLogic("proj_1", run.ID, false)
	if err != nil {
		t.Fatalf("reconcileRunsLogic: %v", err)
	}
	if len(reconciled) != 1 {
		t.Fatalf("expected 1 reconciled task, got %d", len(reconciled))
	}

	doc := loadRuns()
	r := doc.Runs[0]
	if r.Tasks[0].Status != taskStatusFailed {
		t.Fatalf("expected t1 failed, got %s", r.Tasks[0].Status)
	}
	if r.Tasks[1].Status != taskStatusBlocked {
		t.Fatalf("expected t2 blocked after t1 failed, got %s", r.Tasks[1].Status)
	}
	if r.Status != runStatusFailed {
		t.Fatalf("expected run failed, got %s", r.Status)
	}
}

func TestRunCancelTransitionsTasksAndWorkers(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	run, err := createRunRecord("Cancel test", "proj_1", "", "master", "lead", 0, []RunTask{
		{ID: "t1", Title: "Running task"},
		{ID: "t2", Title: "Pending task", DependsOn: []string{"t1"}},
	})
	if err != nil {
		t.Fatalf("createRunRecord: %v", err)
	}

	wk := run.ID + "-t1"
	if err := withFileLock(runsFile()+".lock", func() error {
		doc := loadRunsUnlocked()
		doc.Runs[0].Tasks[0].Status = taskStatusRunning
		doc.Runs[0].Tasks[0].WorkerKey = wk
		return saveRunsUnlocked(doc)
	}); err != nil {
		t.Fatalf("update run: %v", err)
	}

	if err := upsertWorker(WorkerRecord{
		WorkerKey:    wk,
		ProjectID:    "proj_1",
		WorkerStatus: "working",
	}); err != nil {
		t.Fatalf("upsertWorker: %v", err)
	}

	if code := runRunsCancel([]string{run.ID}); code != 0 {
		t.Fatalf("runRunsCancel exited %d", code)
	}

	doc := loadRuns()
	r := doc.Runs[0]
	if r.Status != runStatusCancelled {
		t.Fatalf("expected run cancelled, got %s", r.Status)
	}
	if r.Tasks[0].Status != taskStatusFailed || r.Tasks[0].BlockedReason != "run_cancelled" {
		t.Fatalf("expected t1 failed/run_cancelled, got %s/%s", r.Tasks[0].Status, r.Tasks[0].BlockedReason)
	}
	if r.Tasks[1].Status != taskStatusFailed || r.Tasks[1].BlockedReason != "run_cancelled" {
		t.Fatalf("expected t2 failed/run_cancelled, got %s/%s", r.Tasks[1].Status, r.Tasks[1].BlockedReason)
	}

	wdoc := loadWorkers()
	if len(wdoc.Workers) != 1 || wdoc.Workers[0].WorkerStatus != "discarded" {
		t.Fatalf("expected worker discarded, got %+v", wdoc.Workers)
	}
}
