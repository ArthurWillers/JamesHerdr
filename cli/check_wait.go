package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const checkUsage = "Usage: james-herdr check [--wait] [--run <id>] [--timeout <sec>] [--consumer <id>] [--json]"

func findNextRelevantEvent(consumerID, runID string) (*OrchEvent, error) {
	cursor := getConsumerCursor(consumerID)
	events, err := readAllEvents()
	if err != nil {
		return nil, err
	}
	for i := range events {
		ev := events[i]
		if ev.Seq <= cursor {
			continue
		}
		if runID != "" && ev.RunID != runID {
			continue
		}
		if !isWaitRelevantEventType(ev.Type) {
			continue
		}
		if err := setConsumerCursor(consumerID, ev.Seq); err != nil {
			return nil, err
		}
		return &ev, nil
	}
	return nil, nil
}

// waitForRelevantEvent blocks via Linux inotify (zero polling, ~0% CPU) until a relevant event
// arrives after consumerID's cursor, or timeout expires.
func waitForRelevantEvent(consumerID, runID string, timeout time.Duration) (*OrchEvent, bool, error) {
	ensureDirs()
	if ev, err := findNextRelevantEvent(consumerID, runID); err != nil || ev != nil {
		return ev, false, err
	}

	// Ensure events.jsonl exists so inotify watches the file itself (not lockfiles in dataDir).
	if ef, err := os.OpenFile(eventsFile(), os.O_CREATE|os.O_RDONLY, 0o600); err == nil {
		_ = ef.Close()
	}

	fd, err := syscall.InotifyInit1(syscall.IN_NONBLOCK | syscall.IN_CLOEXEC)
	if err != nil {
		return nil, false, fmt.Errorf("inotify_init1: %w", err)
	}
	defer syscall.Close(fd)

	mask := uint32(syscall.IN_MODIFY | syscall.IN_CLOSE_WRITE | syscall.IN_MOVE_SELF)
	if _, err := syscall.InotifyAddWatch(fd, eventsFile(), mask); err != nil {
		return nil, false, fmt.Errorf("inotify_add_watch(%s): %w", eventsFile(), err)
	}

	// Re-check once after adding watch to close the race window before blocking.
	if ev, err := findNextRelevantEvent(consumerID, runID); err != nil || ev != nil {
		return ev, false, err
	}

	var deadline time.Time
	if timeout > 0 {
		deadline = time.Now().Add(timeout)
	}

	buf := make([]byte, 4096)
	for {
		var tvPtr *syscall.Timeval
		if !deadline.IsZero() {
			rem := time.Until(deadline)
			if rem <= 0 {
				if ev, err := findNextRelevantEvent(consumerID, runID); err != nil || ev != nil {
					return ev, false, err
				}
				return nil, true, nil
			}
			tv := syscall.NsecToTimeval(rem.Nanoseconds())
			tvPtr = &tv
		}

		var rfds syscall.FdSet
		rfds.Bits[fd/64] |= 1 << (uint(fd) % 64)
		n, selErr := syscall.Select(fd+1, &rfds, nil, nil, tvPtr)
		if selErr != nil {
			if errors.Is(selErr, syscall.EINTR) {
				continue
			}
			return nil, false, fmt.Errorf("select(inotify): %w", selErr)
		}
		if n == 0 {
			if ev, err := findNextRelevantEvent(consumerID, runID); err != nil || ev != nil {
				return ev, false, err
			}
			return nil, true, nil
		}
		// Drain inotify buffer (non-blocking) before checking events.jsonl.
		for {
			_, rerr := syscall.Read(fd, buf)
			if rerr != nil {
				break
			}
		}
		if ev, err := findNextRelevantEvent(consumerID, runID); err != nil || ev != nil {
			return ev, false, err
		}
	}
}

func formatEventHuman(ev OrchEvent) string {
	target := ev.RunID
	if ev.TaskID != "" {
		target += "/" + ev.TaskID
	}
	msg := ev.Summary
	if ev.Detail != "" && ev.Detail != ev.Summary {
		msg += " — " + ev.Detail
	}
	return fmt.Sprintf("[%s] %s (%s): %s\n", ev.Type, target, ev.ID, msg)
}

func runCheck(rest []string) int {
	var (
		waitFlag   bool
		jsonFlag   bool
		runID      string
		consumerID string
		timeoutSec int
	)
	for i := 0; i < len(rest); i++ {
		tok := rest[i]
		name := tok
		var inlineVal string
		hasInline := false
		if strings.HasPrefix(tok, "--") {
			if eq := strings.IndexByte(tok, '='); eq > 0 {
				name = tok[:eq]
				inlineVal = tok[eq+1:]
				hasInline = true
			}
		}
		next := func() (string, bool) {
			if hasInline {
				return inlineVal, true
			}
			if i+1 < len(rest) {
				i++
				return rest[i], true
			}
			return "", false
		}
		switch name {
		case "--wait", "-w":
			waitFlag = true
		case "--json":
			jsonFlag = true
		case "--run":
			v, ok := next()
			if !ok {
				return outErr("usage", "Missing value for --run")
			}
			runID = strings.TrimSpace(v)
		case "--consumer":
			v, ok := next()
			if !ok {
				return outErr("usage", "Missing value for --consumer")
			}
			consumerID = strings.TrimSpace(v)
		case "--timeout":
			v, ok := next()
			if !ok {
				return outErr("usage", "Missing value for --timeout")
			}
			n, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil || n < 0 {
				return outErr("usage", "Invalid --timeout seconds")
			}
			timeoutSec = n
		case "-h", "--help":
			return outOK(map[string]string{"usage": checkUsage}, checkUsage)
		default:
			if isFlagToken(tok) {
				return unknownFlagErr("check", tok)
			}
			return outErr("usage", checkUsage)
		}
	}

	cid := normalizeConsumerID(consumerID)
	asJSON := jsonFlag || agentMode

	var (
		ev       *OrchEvent
		timedOut bool
		err      error
	)
	if waitFlag {
		ev, timedOut, err = waitForRelevantEvent(cid, runID, time.Duration(timeoutSec)*time.Second)
	} else {
		ev, err = findNextRelevantEvent(cid, runID)
		if ev == nil && err == nil {
			timedOut = true
		}
	}
	if err != nil {
		if asJSON {
			b, _ := json.Marshal(map[string]any{"ok": false, "error": map[string]any{"code": "check_failed", "message": err.Error()}})
			fmt.Println(string(b))
		} else {
			fmt.Fprintln(os.Stderr, err.Error())
		}
		return 1
	}
	if timedOut || ev == nil {
		if asJSON {
			b, _ := json.Marshal(map[string]any{"ok": false, "timeout": true, "consumer": cid, "runId": runID})
			fmt.Println(string(b))
		} else {
			fmt.Fprintln(os.Stderr, "No new relevant event before timeout.")
		}
		return 2
	}
	if asJSON {
		b, _ := json.Marshal(map[string]any{"ok": true, "consumer": cid, "event": ev})
		fmt.Println(string(b))
		return 0
	}
	fmt.Print(formatEventHuman(*ev))
	return 0
}
