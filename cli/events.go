package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	eventRunCriada      = "run_criada"
	eventTaskPronta     = "task_pronta"
	eventWorkerIniciado = "worker_iniciado"
	eventWorkerDone     = "worker_done"
	eventWorkerPergunta = "worker_pergunta"
	eventWorkerEscala   = "worker_escalacao"
	eventTaskFalhou     = "task_falhou"
	eventRunConcluida   = "run_concluida"
	eventResolvido      = "event_resolvido"

	eventsUsage = "Usage: james-herdr events <list|inbox|resolve|cursor> [--run <id>] [--consumer <id>] [--after <seq>]"
)

type OrchEvent struct {
	Seq       int64          `json:"seq"`
	ID        string         `json:"id"`
	Type      string         `json:"type"`
	TS        int64          `json:"ts"`
	At        string         `json:"at"`
	RunID     string         `json:"runId,omitempty"`
	TaskID    string         `json:"taskId,omitempty"`
	WorkerKey string         `json:"workerKey,omitempty"`
	ProjectID string         `json:"projectId,omitempty"`
	Address   string         `json:"address,omitempty"`
	SpaceID   string         `json:"spaceId,omitempty"`
	Summary   string         `json:"summary,omitempty"`
	Detail    string         `json:"detail,omitempty"`
	Data      map[string]any `json:"data,omitempty"`
}

type EventCursorsDoc struct {
	Version int              `json:"version"`
	Cursors map[string]int64 `json:"cursors"`
}

func init() {
	runTransitionHook = func(run RunRecord, task *RunTask, eventType, summary, detail string, data map[string]any) {
		ev := OrchEvent{
			Type:      eventType,
			RunID:     run.ID,
			ProjectID: run.ProjectID,
			Summary:   summary,
			Detail:    detail,
			Data:      data,
		}
		if task != nil {
			ev.TaskID = task.ID
			ev.WorkerKey = task.WorkerKey
			ev.Address = task.Address
			ev.SpaceID = task.SpaceID
		}
		if _, err := appendOrchEvent(ev); err != nil {
			fmt.Fprintf(os.Stderr, "james-herdr: failed to append orchestration event %s: %v\n", ev.Type, err)
		}
	}
}

func eventsFile() string {
	return filepath.Join(dataDir(), "events.jsonl")
}

func eventCursorsFile() string {
	return filepath.Join(dataDir(), "event-cursors.json")
}

func isInboxEventType(t string) bool {
	switch t {
	case eventWorkerPergunta, eventWorkerEscala, eventTaskFalhou, eventRunConcluida:
		return true
	default:
		return false
	}
}

func isWaitRelevantEventType(t string) bool {
	switch t {
	case eventWorkerDone, eventWorkerPergunta, eventWorkerEscala, eventTaskFalhou, eventRunConcluida:
		return true
	default:
		return false
	}
}

func lastEventSeqUnlocked() int64 {
	f, err := os.Open(eventsFile())
	if err != nil {
		return 0
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() == 0 {
		return 0
	}

	// Fast path O(1): read only the trailing chunk of the append-only JSONL file
	// and parse from the last non-empty line backwards.
	const tailChunkSize int64 = 64 * 1024
	size := info.Size()
	offset := size - tailChunkSize
	if offset < 0 {
		offset = 0
	}
	buf := make([]byte, size-offset)
	n, err := f.ReadAt(buf, offset)
	if err == nil || (err == io.EOF && n > 0) {
		chunk := buf[:n]
		// If we started mid-file, discard the potentially truncated first line.
		if offset > 0 {
			if idx := bytes.IndexByte(chunk, '\n'); idx >= 0 {
				chunk = chunk[idx+1:]
			} else {
				chunk = nil
			}
		}
		for len(chunk) > 0 {
			chunk = bytes.TrimRight(chunk, " \t\r\n")
			if len(chunk) == 0 {
				break
			}
			var line []byte
			if idx := bytes.LastIndexByte(chunk, '\n'); idx >= 0 {
				line = chunk[idx+1:]
				chunk = chunk[:idx]
			} else {
				line = chunk
				chunk = nil
			}
			line = bytes.TrimSpace(line)
			if len(line) == 0 {
				continue
			}
			var ev OrchEvent
			if err := json.Unmarshal(line, &ev); err == nil && ev.Seq > 0 {
				return ev.Seq
			}
		}
		if offset == 0 {
			return 0
		}
	}

	// Fallback: full scan if the trailing chunk contained no valid event line
	// (e.g. a single event line larger than 64 KiB).
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return 0
	}
	var maxSeq int64
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var ev OrchEvent
		if err := json.Unmarshal([]byte(line), &ev); err == nil && ev.Seq > maxSeq {
			maxSeq = ev.Seq
		}
	}
	return maxSeq
}

func appendOrchEvent(ev OrchEvent) (OrchEvent, error) {
	ensureDirs()
	var written OrchEvent
	err := withFileLock(eventsFile()+".lock", func() error {
		seq := lastEventSeqUnlocked() + 1
		now := time.Now().UTC()
		ev.Seq = seq
		ev.ID = fmt.Sprintf("ev_%d", seq)
		if ev.TS == 0 {
			ev.TS = now.UnixMilli()
		}
		if ev.At == "" {
			ev.At = now.Format(time.RFC3339Nano)
		}
		line, err := json.Marshal(ev)
		if err != nil {
			return err
		}
		f, err := os.OpenFile(eventsFile(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		defer f.Close()
		if _, err := f.Write(append(line, '\n')); err != nil {
			return err
		}
		if err := f.Sync(); err != nil {
			return err
		}
		written = ev
		return nil
	})
	return written, err
}

func readAllEvents() ([]OrchEvent, error) {
	f, err := os.Open(eventsFile())
	if err != nil {
		if os.IsNotExist(err) {
			return []OrchEvent{}, nil
		}
		return nil, err
	}
	defer f.Close()
	events := []OrchEvent{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var ev OrchEvent
		if err := json.Unmarshal([]byte(line), &ev); err == nil && ev.Seq > 0 {
			events = append(events, ev)
		}
	}
	if err := sc.Err(); err != nil {
		return events, err
	}
	return events, nil
}

func loadEventCursorsUnlocked() EventCursorsDoc {
	ensureDirs()
	raw, err := os.ReadFile(eventCursorsFile())
	if err != nil {
		return EventCursorsDoc{Version: 1, Cursors: map[string]int64{}}
	}
	var doc EventCursorsDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return EventCursorsDoc{Version: 1, Cursors: map[string]int64{}}
	}
	if doc.Cursors == nil {
		doc.Cursors = map[string]int64{}
	}
	return doc
}

func saveEventCursorsUnlocked(doc EventCursorsDoc) error {
	ensureDirs()
	doc.Version = 1
	if doc.Cursors == nil {
		doc.Cursors = map[string]int64{}
	}
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomicMode(eventCursorsFile(), append(b, '\n'), 0o600)
}

func getConsumerCursor(consumerID string) int64 {
	consumerID = normalizeConsumerID(consumerID)
	var seq int64
	_ = withFileLock(eventCursorsFile()+".lock", func() error {
		doc := loadEventCursorsUnlocked()
		seq = doc.Cursors[consumerID]
		return nil
	})
	return seq
}

func setConsumerCursor(consumerID string, seq int64) error {
	consumerID = normalizeConsumerID(consumerID)
	return withFileLock(eventCursorsFile()+".lock", func() error {
		doc := loadEventCursorsUnlocked()
		if seq > doc.Cursors[consumerID] {
			doc.Cursors[consumerID] = seq
			return saveEventCursorsUnlocked(doc)
		}
		return nil
	})
}

func normalizeConsumerID(id string) string {
	id = strings.TrimSpace(id)
	if id != "" {
		return id
	}
	for _, env := range []string{"JAMES_CONSUMER_ID", "JAMES_AGENT_ADDRESS", "HERDR_TERMINAL_ADDRESS"} {
		if v := strings.TrimSpace(os.Getenv(env)); v != "" {
			return v
		}
	}
	return "default"
}

// filterInboxEvents returns unresolved inbox events from the append-only log.
func filterInboxEvents(events []OrchEvent, runID string) []OrchEvent {
	resolved := map[string]bool{}
	for _, ev := range events {
		if ev.Type == eventResolvido && ev.Data != nil {
			if target, ok := ev.Data["targetEventId"].(string); ok && target != "" {
				resolved[target] = true
			}
		}
	}
	out := []OrchEvent{}
	for _, ev := range events {
		if !isInboxEventType(ev.Type) {
			continue
		}
		if resolved[ev.ID] {
			continue
		}
		if runID != "" && ev.RunID != runID {
			continue
		}
		out = append(out, ev)
	}
	return out
}

func resolveInboxEvent(eventID, reason string) (OrchEvent, error) {
	eventID = strings.TrimSpace(eventID)
	if eventID == "" {
		return OrchEvent{}, fmt.Errorf("event id is required")
	}
	events, err := readAllEvents()
	if err != nil {
		return OrchEvent{}, err
	}
	var target *OrchEvent
	for i := range events {
		if events[i].ID == eventID {
			target = &events[i]
			break
		}
	}
	if target == nil {
		return OrchEvent{}, fmt.Errorf("event %q not found", eventID)
	}
	return appendOrchEvent(OrchEvent{
		Type:      eventResolvido,
		RunID:     target.RunID,
		TaskID:    target.TaskID,
		WorkerKey: target.WorkerKey,
		ProjectID: target.ProjectID,
		Summary:   fmt.Sprintf("Resolved %s", target.ID),
		Detail:    reason,
		Data: map[string]any{
			"targetEventId": target.ID,
			"targetType":    target.Type,
			"reason":        reason,
		},
	})
}

func runEvents(rest []string) int {
	if len(rest) == 0 || rest[0] == "-h" || rest[0] == "--help" {
		return outOK(map[string]string{"usage": eventsUsage}, eventsUsage)
	}
	sub := rest[0]
	args := rest[1:]
	switch sub {
	case "list", "ls":
		var runID, consumerID string
		var afterSeq int64
		for i := 0; i < len(args); i++ {
			switch args[i] {
			case "--run":
				if i+1 < len(args) {
					i++
					runID = strings.TrimSpace(args[i])
				}
			case "--consumer":
				if i+1 < len(args) {
					i++
					consumerID = strings.TrimSpace(args[i])
				}
			case "--after":
				if i+1 < len(args) {
					i++
					afterSeq, _ = strconv.ParseInt(strings.TrimSpace(args[i]), 10, 64)
				}
			}
		}
		if consumerID != "" && afterSeq == 0 {
			afterSeq = getConsumerCursor(consumerID)
		}
		all, err := readAllEvents()
		if err != nil {
			return outErr("read_failed", err.Error())
		}
		filtered := make([]OrchEvent, 0, len(all))
		for _, ev := range all {
			if ev.Seq <= afterSeq {
				continue
			}
			if runID != "" && ev.RunID != runID {
				continue
			}
			filtered = append(filtered, ev)
		}
		var b strings.Builder
		for _, ev := range filtered {
			b.WriteString(fmt.Sprintf("#%d [%s] %s/%s %s\n", ev.Seq, ev.Type, ev.RunID, ev.TaskID, ev.Summary))
		}
		if len(filtered) == 0 {
			b.WriteString("No events.\n")
		}
		return outOK(map[string]any{"events": filtered, "count": len(filtered)}, b.String())

	case "inbox":
		var runID string
		for i := 0; i < len(args); i++ {
			if args[i] == "--run" && i+1 < len(args) {
				i++
				runID = strings.TrimSpace(args[i])
			}
		}
		all, err := readAllEvents()
		if err != nil {
			return outErr("read_failed", err.Error())
		}
		inbox := filterInboxEvents(all, runID)
		var b strings.Builder
		for _, ev := range inbox {
			b.WriteString(fmt.Sprintf("%s [%s] %s/%s %s\n", ev.ID, ev.Type, ev.RunID, ev.TaskID, ev.Summary))
		}
		if len(inbox) == 0 {
			b.WriteString("Inbox empty.\n")
		}
		return outOK(map[string]any{"items": inbox, "count": len(inbox)}, b.String())

	case "resolve", "dismiss":
		if len(args) == 0 {
			return outErr("usage", "Usage: james-herdr events resolve <event-id> [--reason <text>]")
		}
		evID := strings.TrimSpace(args[0])
		reason := "dismissed"
		for i := 1; i < len(args); i++ {
			if args[i] == "--reason" && i+1 < len(args) {
				i++
				reason = strings.TrimSpace(args[i])
			}
		}
		ev, err := resolveInboxEvent(evID, reason)
		if err != nil {
			return outErr("resolve_failed", err.Error())
		}
		return outOK(ev, fmt.Sprintf("Resolved %s (%s)\n", evID, ev.ID))

	case "cursor":
		var consumerID string
		for i := 0; i < len(args); i++ {
			if args[i] == "--consumer" && i+1 < len(args) {
				i++
				consumerID = strings.TrimSpace(args[i])
			}
		}
		cid := normalizeConsumerID(consumerID)
		seq := getConsumerCursor(cid)
		return outOK(map[string]any{"consumer": cid, "seq": seq}, fmt.Sprintf("%s: seq=%d\n", cid, seq))

	default:
		return outErr("usage", fmt.Sprintf("Unknown events subcommand %q. %s", sub, eventsUsage))
	}
}
