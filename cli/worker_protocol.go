package main

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

const workerProtocolUsage = "Usage: james-herdr worker <ask|answer|escalate|done|check-timeouts> --run <id> --task <tid> [flags...]"

// deliverAnswerToSession sends an answer to the worker's terminal via `hc send` when available.
var deliverAnswerToSession = defaultDeliverAnswerToSession

func defaultDeliverAnswerToSession(address, text string) bool {
	address = strings.TrimSpace(address)
	if address == "" {
		return false
	}
	hcPath, err := exec.LookPath("hc")
	if err != nil || strings.TrimSpace(hcPath) == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := exec.CommandContext(ctx, hcPath, "send", address, text).Run(); err != nil {
		return false
	}
	return true
}

func runWorkerProtocol(rest []string) int {
	if len(rest) == 0 || rest[0] == "-h" || rest[0] == "--help" {
		return outOK(map[string]string{"usage": workerProtocolUsage}, workerProtocolUsage)
	}
	sub := rest[0]
	args := rest[1:]
	switch sub {
	case "ask":
		return runWorkerAsk(args)
	case "answer", "reply":
		return runWorkerAnswer(args)
	case "escalate":
		return runWorkerEscalate(args)
	case "done":
		return runWorkerDone(args)
	case "check-timeouts":
		return runWorkerCheckTimeouts(args)
	default:
		return outErr("usage", fmt.Sprintf("Unknown worker subcommand %q. %s", sub, workerProtocolUsage))
	}
}

func parseRunTaskFlags(args []string) (runID, taskID string, rest []string) {
	for i := 0; i < len(args); i++ {
		tok := args[i]
		if tok == "--run" && i+1 < len(args) {
			i++
			runID = strings.TrimSpace(args[i])
			continue
		}
		if strings.HasPrefix(tok, "--run=") {
			runID = strings.TrimSpace(strings.TrimPrefix(tok, "--run="))
			continue
		}
		if tok == "--task" && i+1 < len(args) {
			i++
			taskID = strings.TrimSpace(args[i])
			continue
		}
		if strings.HasPrefix(tok, "--task=") {
			taskID = strings.TrimSpace(strings.TrimPrefix(tok, "--task="))
			continue
		}
		rest = append(rest, tok)
	}
	return runID, taskID, rest
}

func runWorkerAsk(args []string) int {
	runID, taskID, rem := parseRunTaskFlags(args)
	var question, qCtx string
	for i := 0; i < len(rem); i++ {
		switch rem[i] {
		case "--question", "-q":
			if i+1 < len(rem) {
				i++
				question = strings.TrimSpace(rem[i])
			}
		case "--context", "-c":
			if i+1 < len(rem) {
				i++
				qCtx = strings.TrimSpace(rem[i])
			}
		}
	}
	if runID == "" || taskID == "" || question == "" {
		return outErr("usage", "Usage: james-herdr worker ask --run <id> --task <tid> --question \"<text>\" [--context \"<ctx>\"]")
	}

	var updatedRun RunRecord
	var updatedTask RunTask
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
		t.Status = taskStatusNeedsInput
		t.Question = question
		t.QuestionContext = qCtx
		t.LastEventAt = now
		t.UpdatedAt = now
		recomputeRunState(r, now)
		updatedRun = *r
		updatedTask = *t
		return saveRunsUnlocked(doc)
	})
	if err != nil {
		return outErr("ask_failed", err.Error())
	}

	emitRunHook(updatedRun, &updatedTask, eventWorkerPergunta, question, qCtx, map[string]any{
		"question": question,
		"context":  qCtx,
	})
	return outOK(map[string]any{"run": updatedRun, "task": updatedTask},
		fmt.Sprintf("Question emitted for %s/%s: %s\n", runID, taskID, question))
}

func runWorkerAnswer(args []string) int {
	runID, taskID, rem := parseRunTaskFlags(args)
	var answer string
	for i := 0; i < len(rem); i++ {
		if (rem[i] == "--answer" || rem[i] == "-a") && i+1 < len(rem) {
			i++
			answer = strings.TrimSpace(rem[i])
		}
	}
	if runID == "" || taskID == "" || answer == "" {
		return outErr("usage", "Usage: james-herdr worker answer --run <id> --task <tid> --answer \"<text>\"")
	}

	var updatedRun RunRecord
	var updatedTask RunTask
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
		t.Answer = answer
		if t.Status == taskStatusNeedsInput {
			t.Status = taskStatusRunning
		}
		t.LastEventAt = now
		t.UpdatedAt = now
		recomputeRunState(r, now)
		updatedRun = *r
		updatedTask = *t
		return saveRunsUnlocked(doc)
	})
	if err != nil {
		return outErr("answer_failed", err.Error())
	}

	// Resolve open worker_pergunta inbox events for this run/task.
	if all, rerr := readAllEvents(); rerr == nil {
		for _, ev := range filterInboxEvents(all, runID) {
			if ev.TaskID == taskID && ev.Type == eventWorkerPergunta {
				_, _ = resolveInboxEvent(ev.ID, "answered: "+answer)
			}
		}
	}

	delivered := deliverAnswerToSession(updatedTask.Address, answer)
	return outOK(map[string]any{"run": updatedRun, "task": updatedTask, "delivered": delivered},
		fmt.Sprintf("Answered %s/%s (delivered=%v)\n", runID, taskID, delivered))
}

func runWorkerEscalate(args []string) int {
	runID, taskID, rem := parseRunTaskFlags(args)
	var reason, tried string
	var failTask bool
	for i := 0; i < len(rem); i++ {
		switch rem[i] {
		case "--reason", "-r":
			if i+1 < len(rem) {
				i++
				reason = strings.TrimSpace(rem[i])
			}
		case "--tried", "-t":
			if i+1 < len(rem) {
				i++
				tried = strings.TrimSpace(rem[i])
			}
		case "--fail":
			failTask = true
		}
	}
	if runID == "" || taskID == "" || reason == "" {
		return outErr("usage", "Usage: james-herdr worker escalate --run <id> --task <tid> --reason \"<text>\" [--tried \"<text>\"] [--fail]")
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
		t.EscalationReason = reason
		t.EscalationTried = tried
		if failTask {
			t.Status = taskStatusFailed
			t.BlockedReason = "escalated: " + reason
			t.FinishedAt = now
		} else {
			t.Status = taskStatusNeedsInput
		}
		t.LastEventAt = now
		t.UpdatedAt = now
		transitions = recomputeRunState(r, now)
		updatedRun = *r
		updatedTask = *t
		return saveRunsUnlocked(doc)
	})
	if err != nil {
		return outErr("escalate_failed", err.Error())
	}

	emitRunHook(updatedRun, &updatedTask, eventWorkerEscala, reason, tried, map[string]any{
		"reason": reason,
		"tried":  tried,
		"failed": failTask,
	})
	if failTask {
		emitRunHook(updatedRun, &updatedTask, eventTaskFalhou, fmt.Sprintf("Task %s escalated and failed: %s", taskID, reason), tried, nil)
	}
	emitTransitions(updatedRun, transitions)
	return outOK(map[string]any{"run": updatedRun, "task": updatedTask},
		fmt.Sprintf("Escalated %s/%s (status=%s): %s\n", runID, taskID, updatedTask.Status, reason))
}

// checkTaskTimeouts scans running tasks that exceeded their configured timeout without events
// and emits worker_escalacao automatically WITHOUT killing any worker process.
func checkTaskTimeouts(runFilter string, now time.Time) ([]OrchEvent, error) {
	if now.IsZero() {
		now = time.Now()
	}
	nowMs := now.UnixMilli()
	type escalatedItem struct {
		run  RunRecord
		task RunTask
		sec  int
	}
	var escalated []escalatedItem

	err := withFileLock(runsFile()+".lock", func() error {
		doc := loadRunsUnlocked()
		dirty := false
		for i := range doc.Runs {
			r := &doc.Runs[i]
			if runFilter != "" && r.ID != runFilter {
				continue
			}
			if r.Status != runStatusRunning {
				continue
			}
			runDirty := false
			for j := range r.Tasks {
				t := &r.Tasks[j]
				if t.Status != taskStatusRunning {
					continue
				}
				limitSec := t.TimeoutSec
				if limitSec <= 0 {
					limitSec = r.TimeoutSec
				}
				if limitSec <= 0 {
					continue
				}
				ref := t.LastEventAt
				if ref == 0 {
					ref = t.StartedAt
				}
				if ref == 0 {
					continue
				}
				if nowMs-ref >= int64(limitSec)*1000 {
					t.Status = taskStatusNeedsInput
					t.EscalationReason = fmt.Sprintf("timeout after %ds without events", limitSec)
					t.LastEventAt = nowMs
					t.UpdatedAt = nowMs
					runDirty = true
					dirty = true
					escalated = append(escalated, escalatedItem{run: *r, task: *t, sec: limitSec})
				}
			}
			if runDirty {
				recomputeRunState(r, nowMs)
			}
		}
		if dirty {
			return saveRunsUnlocked(doc)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	emitted := make([]OrchEvent, 0, len(escalated))
	for _, item := range escalated {
		t := item.task
		ev, _ := appendOrchEvent(OrchEvent{
			Type:      eventWorkerEscala,
			RunID:     item.run.ID,
			TaskID:    t.ID,
			WorkerKey: t.WorkerKey,
			ProjectID: item.run.ProjectID,
			Address:   t.Address,
			SpaceID:   t.SpaceID,
			Summary:   t.EscalationReason,
			Detail:    "Auto-escalated on timeout; worker process left running for inspection.",
			Data:      map[string]any{"timeoutSec": item.sec, "autoTimeout": true},
		})
		emitted = append(emitted, ev)
	}
	return emitted, nil
}

func runWorkerCheckTimeouts(args []string) int {
	runID, _, _ := parseRunTaskFlags(args)
	emitted, err := checkTaskTimeouts(runID, time.Now())
	if err != nil {
		return outErr("timeout_check_failed", err.Error())
	}
	return outOK(map[string]any{"escalated": emitted, "count": len(emitted)},
		fmt.Sprintf("Auto-escalated %d timed-out task(s).\n", len(emitted)))
}

// runWorkerDone is implemented in harvest.go (Item 3); forward declaration kept clean via separate file.
