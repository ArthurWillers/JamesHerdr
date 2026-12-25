package main

import (
	"testing"
	"time"
)

func TestWorkerAskAnswerEscalateAndTimeout(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	origDeliver := deliverAnswerToSession
	defer func() { deliverAnswerToSession = origDeliver }()
	var deliveredAddr, deliveredText string
	deliverAnswerToSession = func(addr, text string) bool {
		deliveredAddr = addr
		deliveredText = text
		return true
	}

	run, err := createRunRecord("Worker protocol test", "proj_wp", "", "main", "lead", 10, []RunTask{
		{ID: "t1", Title: "Ask and answer"},
		{ID: "t2", Title: "Escalate and fail"},
		{ID: "t3", Title: "Depends on t2", DependsOn: []string{"t2"}},
	})
	if err != nil {
		t.Fatalf("createRunRecord: %v", err)
	}

	// Mark t1 running with an address.
	_ = runRunsTaskUpdate([]string{run.ID, "t1", "--status", "running", "--address", "t77"})
	if code := runWorkerAsk([]string{"--run", run.ID, "--task", "t1", "--question", "Use v1 or v2?", "--context", "API contract"}); code != 0 {
		t.Fatalf("runWorkerAsk failed with code %d", code)
	}

	// Verify run & task are needs_input and inbox has the question.
	doc := loadRuns()
	if doc.Runs[0].Status != runStatusNeedsInput || doc.Runs[0].Tasks[0].Status != taskStatusNeedsInput {
		t.Fatalf("expected needs_input, got run=%s task=%s", doc.Runs[0].Status, doc.Runs[0].Tasks[0].Status)
	}
	all, _ := readAllEvents()
	if inbox := filterInboxEvents(all, run.ID); len(inbox) != 1 || inbox[0].Type != eventWorkerPergunta {
		t.Fatalf("expected 1 worker_pergunta in inbox, got %+v", inbox)
	}

	// Answer returns task to running, resolves inbox item, and delivers to session.
	if code := runWorkerAnswer([]string{"--run", run.ID, "--task", "t1", "--answer", "Use v2"}); code != 0 {
		t.Fatalf("runWorkerAnswer failed with code %d", code)
	}
	if deliveredAddr != "t77" || deliveredText != "Use v2" {
		t.Fatalf("expected delivery to t77/'Use v2', got %q/%q", deliveredAddr, deliveredText)
	}
	all2, _ := readAllEvents()
	if inbox2 := filterInboxEvents(all2, run.ID); len(inbox2) != 0 {
		t.Fatalf("expected empty inbox after answer, got %d", len(inbox2))
	}

	// Timeout auto-escalates t1 without killing anything.
	escalated, err := checkTaskTimeouts(run.ID, time.Now().Add(20*time.Second))
	if err != nil || len(escalated) != 1 || escalated[0].Type != eventWorkerEscala {
		t.Fatalf("expected 1 auto-timeout escalation, got %+v err=%v", escalated, err)
	}

	// Escalate t2 with --fail -> cascades t3 to blocked.
	if code := runWorkerEscalate([]string{"--run", run.ID, "--task", "t2", "--reason", "Missing credentials", "--tried", "Checked .env", "--fail"}); code != 0 {
		t.Fatalf("runWorkerEscalate failed with code %d", code)
	}
	doc2 := loadRuns()
	if doc2.Runs[0].Tasks[1].Status != taskStatusFailed || doc2.Runs[0].Tasks[2].Status != taskStatusBlocked {
		t.Fatalf("expected t2=failed t3=blocked, got t2=%s t3=%s", doc2.Runs[0].Tasks[1].Status, doc2.Runs[0].Tasks[2].Status)
	}
}
