package harness

import (
	"io"
	"os"
	"strings"
)

// tailLines reads at most maxBytes from the end of a file and returns the
// complete lines it contains, oldest first. Transcripts grow large (tool
// output dominates), so status/usage reads only look at the tail instead of
// parsing the whole file on every poll.
func tailLines(path string, maxBytes int64) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	size := fi.Size()
	start := int64(0)
	if size > maxBytes {
		start = size - maxBytes
	}
	if start > 0 {
		if _, err := f.Seek(start, io.SeekStart); err != nil {
			return nil, err
		}
	}
	buf := make([]byte, size-start)
	if _, err := io.ReadFull(f, buf); err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return nil, err
	}

	raw := string(buf)
	if start > 0 {
		// Drop the first (likely partial) line.
		if i := strings.IndexByte(raw, '\n'); i >= 0 {
			raw = raw[i+1:]
		} else {
			raw = ""
		}
	}
	var lines []string
	for _, ln := range strings.Split(raw, "\n") {
		if strings.TrimSpace(ln) != "" {
			lines = append(lines, ln)
		}
	}
	return lines, nil
}

// pathInFolders reports whether a workspace path is one of the given folders
// or lives inside one of them.
func pathInFolders(workspace string, folders []string) bool {
	ws := normPath(workspace)
	if ws == "" {
		return false
	}
	for _, folder := range folders {
		f := normPath(folder)
		if f == "" {
			continue
		}
		if ws == f || strings.HasPrefix(ws, f+"/") {
			return true
		}
	}
	return false
}

// fallbackContextWindow returns an estimated context window size when a harness
// does not report model_context_window directly in its session files.
func fallbackContextWindow(harnessID, model string) int64 {
	m := strings.ToLower(strings.TrimSpace(model))
	switch {
	case strings.Contains(m, "gemini"):
		return 500_000
	case strings.Contains(m, "claude"):
		return 200_000
	case strings.Contains(m, "deepseek"):
		return 128_000
	case strings.Contains(m, "gpt-5"), strings.Contains(m, "gpt-6"), strings.Contains(m, "codex"):
		return 258_400
	case strings.Contains(m, "o1"), strings.Contains(m, "o3"), strings.Contains(m, "o4"):
		return 200_000
	case strings.Contains(m, "gpt-4"):
		return 128_000
	}
	switch strings.ToLower(strings.TrimSpace(harnessID)) {
	case "antigravity":
		return 500_000
	case "claude":
		return 200_000
	case "codex":
		return 258_400
	case "opencode":
		return 200_000
	}
	return 0
}

// finalizeContextUsage computes ContextPercent when context usage is known.
// If ContextWindowTokens is missing, it falls back to fallbackContextWindow
// and marks ContextWindowEstimated so the UI can disclose it in the tooltip.
func finalizeContextUsage(st *SessionStatus) {
	if st == nil || st.ContextUsedTokens <= 0 {
		return
	}
	if st.ContextWindowTokens <= 0 {
		if win := fallbackContextWindow(st.Harness, st.Model); win > 0 {
			st.ContextWindowTokens = win
			st.ContextWindowEstimated = true
		} else {
			return
		}
	}
	pct := float64(st.ContextUsedTokens) / float64(st.ContextWindowTokens) * 100
	if pct > 100 {
		pct = 100
	}
	st.ContextPercent = pct
}
