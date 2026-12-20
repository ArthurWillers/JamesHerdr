package main

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

const (
	aiMemorySearchTimeout = 3 * time.Second
	aiMemoryHelpTimeout   = 2 * time.Second
	aiMemoryWriteTimeout  = 3 * time.Second
	maxMemoryBriefChars   = 600
	maxMemoryFiles        = 12
)

func aiMemoryAvailableAndRunning() (string, bool) {
	bin := findAiMemoryBin()
	if bin == "" || !isAiMemoryRunning() {
		return "", false
	}
	return bin, true
}

// aiMemorySearchBrief queries ai-memory for a compact excerpt. Never errors callers.
func aiMemorySearchBrief(query string, maxLines int) string {
	bin, ok := aiMemoryAvailableAndRunning()
	if !ok {
		return ""
	}
	q := strings.TrimSpace(query)
	if q == "" {
		return ""
	}
	if maxLines <= 0 {
		maxLines = 6
	}
	ctx, cancel := context.WithTimeout(context.Background(), aiMemorySearchTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "search", q).Output()
	if err != nil {
		return ""
	}
	raw := strings.TrimSpace(string(out))
	if raw == "" {
		return ""
	}
	lines := strings.Split(raw, "\n")
	if len(lines) > maxLines {
		lines = lines[:maxLines]
	}
	res := strings.Join(lines, "\n")
	if len(res) > maxMemoryBriefChars {
		res = res[:maxMemoryBriefChars] + "..."
	}
	return res
}

// detectAiMemoryWriteCmd probes `ai-memory --help` to avoid invoking non-existent subcommands.
func detectAiMemoryWriteCmd(bin string) []string {
	ctx, cancel := context.WithTimeout(context.Background(), aiMemoryHelpTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "--help").CombinedOutput()
	if err != nil && len(out) == 0 {
		return nil
	}
	help := string(out)
	for _, candidate := range []string{"write-page", "write"} {
		if containsWord(help, candidate) {
			return []string{candidate}
		}
	}
	return nil
}

func containsWord(text, word string) bool {
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		for _, f := range fields {
			if strings.Trim(f, ",:;[]()<>") == word {
				return true
			}
		}
	}
	return false
}

// recordMemoryNote writes a short structured note to ai-memory when available and supported.
func recordMemoryNote(title, body string) (bool, string) {
	bin, ok := aiMemoryAvailableAndRunning()
	if !ok {
		return false, "ai-memory not installed or not running"
	}
	writeCmd := detectAiMemoryWriteCmd(bin)
	if len(writeCmd) == 0 {
		return false, "ai-memory CLI does not advertise write/write-page subcommand"
	}
	content := strings.TrimSpace(body)
	if strings.TrimSpace(title) != "" {
		content = fmt.Sprintf("# %s\n\n%s", strings.TrimSpace(title), content)
	}
	args := append(append([]string{}, writeCmd...), content)
	ctx, cancel := context.WithTimeout(context.Background(), aiMemoryWriteTimeout)
	defer cancel()
	if out, err := exec.CommandContext(ctx, bin, args...).CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return false, fmt.Sprintf("ai-memory %s failed: %s", strings.Join(writeCmd, " "), msg)
	}
	return true, fmt.Sprintf("recorded via ai-memory %s", strings.Join(writeCmd, " "))
}

// recordWorkerOutcomeToMemory is the single centralized hook for worker exit/merge/handoff memory writes.
func recordWorkerOutcomeToMemory(rec WorkerRecord, event, summary string, files []string) (bool, string) {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("worker: %s\n", rec.WorkerKey))
	if rec.ProjectID != "" {
		b.WriteString(fmt.Sprintf("project: %s\n", rec.ProjectID))
	}
	if rec.Role != "" {
		b.WriteString(fmt.Sprintf("role: %s\n", rec.Role))
	}
	if rec.Task != "" {
		task := strings.TrimSpace(rec.Task)
		if len(task) > 200 {
			task = task[:200] + "..."
		}
		b.WriteString(fmt.Sprintf("task: %s\n", task))
	}
	if rec.Branch != "" {
		b.WriteString(fmt.Sprintf("branch: %s\n", rec.Branch))
	}
	b.WriteString(fmt.Sprintf("event: %s\n", strings.TrimSpace(event)))
	if s := strings.TrimSpace(summary); s != "" {
		if len(s) > 300 {
			s = s[:300] + "..."
		}
		b.WriteString(fmt.Sprintf("summary: %s\n", s))
	}
	if len(files) > 0 {
		limit := len(files)
		if limit > maxMemoryFiles {
			limit = maxMemoryFiles
		}
		b.WriteString(fmt.Sprintf("files (%d): %s\n", len(files), strings.Join(files[:limit], ", ")))
	}
	title := fmt.Sprintf("worker %s (%s)", rec.WorkerKey, strings.TrimSpace(event))
	return recordMemoryNote(title, b.String())
}
