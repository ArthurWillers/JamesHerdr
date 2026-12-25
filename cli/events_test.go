package main

import (
	"testing"
)

func TestEventsAppendAndCursorsAndInbox(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	run, err := createRunRecord("Event lifecycle test", "proj_ev", "", "master", "arthur", 0, []RunTask{
		{ID: "t1", Title: "First task"},
		{ID: "t2", Title: "Second task", DependsOn: []string{"t1"}},
	})
	if err != nil {
		t.Fatalf("createRunRecord: %v", err)
	}

	evs, err := readAllEvents()
	if err != nil {
		t.Fatalf("readAllEvents: %v", err)
	}
	if len(evs) < 2 {
		t.Fatalf("expected at least 2 events (run_criada + task_pronta), got %d", len(evs))
	}
	if evs[0].Type != eventRunCriada || evs[1].Type != eventTaskPronta {
		t.Fatalf("unexpected event sequence: %s, %s", evs[0].Type, evs[1].Type)
	}

	// Independent consumer cursors.
	if err := setConsumerCursor("lead-a", evs[0].Seq); err != nil {
		t.Fatalf("setConsumerCursor: %v", err)
	}
	if got := getConsumerCursor("lead-a"); got != evs[0].Seq {
		t.Fatalf("expected cursor %d, got %d", evs[0].Seq, got)
	}
	if got := getConsumerCursor("lead-b"); got != 0 {
		t.Fatalf("expected independent cursor 0 for lead-b, got %d", got)
	}

	// Inbox event + append-only resolution.
	qEv, err := appendOrchEvent(OrchEvent{
		Type:    eventWorkerPergunta,
		RunID:   run.ID,
		TaskID:  "t1",
		Summary: "Should I migrate existing rows?",
	})
	if err != nil {
		t.Fatalf("appendOrchEvent: %v", err)
	}
	all, _ := readAllEvents()
	inbox := filterInboxEvents(all, run.ID)
	if len(inbox) != 1 || inbox[0].ID != qEv.ID {
		t.Fatalf("expected 1 inbox item %s, got %d", qEv.ID, len(inbox))
	}

	if _, err := resolveInboxEvent(qEv.ID, "answered"); err != nil {
		t.Fatalf("resolveInboxEvent: %v", err)
	}
	all2, _ := readAllEvents()
	if len(all2) != len(all)+1 {
		t.Fatalf("expected append-only log to grow by 1")
	}
	if inbox2 := filterInboxEvents(all2, run.ID); len(inbox2) != 0 {
		t.Fatalf("expected empty inbox after resolution, got %d", len(inbox2))
	}
}
