package main

import (
	"sync"
	"testing"
	"time"
)

func TestCheckWaitInotifyAndConcurrentConsumers(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	run, err := createRunRecord("Check wait test", "proj_cw", "", "master", "lead", 0, []RunTask{
		{ID: "t1", Title: "Task 1"},
	})
	if err != nil {
		t.Fatalf("createRunRecord: %v", err)
	}

	// Start two concurrent consumers blocking on inotify.
	var wg sync.WaitGroup
	results := make([]*OrchEvent, 2)
	errs := make([]error, 2)
	consumers := []string{"consumer-a", "consumer-b"}

	for idx, cid := range consumers {
		wg.Add(1)
		go func(i int, c string) {
			defer wg.Done()
			ev, timedOut, err := waitForRelevantEvent(c, run.ID, 3*time.Second)
			if timedOut {
				t.Errorf("consumer %s timed out unexpectedly", c)
			}
			results[i] = ev
			errs[i] = err
		}(idx, cid)
	}

	time.Sleep(60 * time.Millisecond)
	start := time.Now()
	emitted, err := appendOrchEvent(OrchEvent{
		Type:    eventWorkerDone,
		RunID:   run.ID,
		TaskID:  "t1",
		Summary: "Implemented feature",
	})
	if err != nil {
		t.Fatalf("appendOrchEvent: %v", err)
	}

	wg.Wait()
	elapsed := time.Since(start)
	if elapsed > 1*time.Second {
		t.Fatalf("expected fast inotify wakeup, took %v", elapsed)
	}
	for i, c := range consumers {
		if errs[i] != nil {
			t.Fatalf("consumer %s error: %v", c, errs[i])
		}
		if results[i] == nil || results[i].ID != emitted.ID {
			t.Fatalf("consumer %s expected event %s, got %+v", c, emitted.ID, results[i])
		}
	}

	// A third consumer arriving later must catch up on the missed event immediately.
	evLate, timedOut, err := waitForRelevantEvent("consumer-late", run.ID, 1*time.Second)
	if err != nil || timedOut || evLate == nil || evLate.ID != emitted.ID {
		t.Fatalf("late consumer expected %s, got ev=%+v timedOut=%v err=%v", emitted.ID, evLate, timedOut, err)
	}
}

func TestCheckWaitTimeoutExitCode(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ev, timedOut, err := waitForRelevantEvent("timeout-test", "", 120*time.Millisecond)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !timedOut || ev != nil {
		t.Fatalf("expected timeout=true and nil event, got timedOut=%v ev=%+v", timedOut, ev)
	}
}
