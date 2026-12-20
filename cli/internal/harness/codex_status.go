package harness

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"time"
)

// Codex rollout transcripts carry everything the status bar needs: model and
// reasoning effort (turn_context), cumulative token usage (token_count) and
// the current turn state (task_started / task_complete).

type codexTokenUsage struct {
	InputTokens           int64 `json:"input_tokens"`
	CachedInputTokens     int64 `json:"cached_input_tokens"`
	OutputTokens          int64 `json:"output_tokens"`
	ReasoningOutputTokens int64 `json:"reasoning_output_tokens"`
}

func codexSessionIDFromPath(path string) string {
	base := strings.TrimSuffix(filepath.Base(path), ".jsonl")
	base = strings.TrimPrefix(base, "rollout-")
	if i := strings.Index(base, "T"); i >= 0 {
		parts := strings.SplitN(base[i+1:], "-", 4)
		if len(parts) == 4 {
			return parts[3]
		}
	}
	return base
}

func (a *CodexAdapter) statusTarget(filter StatusFilter) (string, *Conversation) {
	if filter.ConversationID != "" {
		path := a.findSessionFile(filter.ConversationID)
		if path == "" {
			return "", nil
		}
		return path, parseCodexRollout(path)
	}
	folders := filter.Folders
	if len(folders) == 0 && filter.Folder != "" {
		folders = []string{filter.Folder}
	}
	files := a.sessionFiles()
	// Only the newest window is worth probing when a workspace filter is set.
	if len(files) > 40 {
		files = files[:40]
	}
	for _, path := range files {
		conv := parseCodexRollout(path)
		if conv == nil {
			continue
		}
		if len(folders) == 0 {
			return path, conv
		}
		for _, ws := range conv.Workspaces {
			if pathInFolders(ws, folders) {
				return path, conv
			}
		}
	}
	return "", nil
}

func (a *CodexAdapter) GetStatus(filter StatusFilter) (*SessionStatus, error) {
	path, conv := a.statusTarget(filter)
	if path == "" {
		return &SessionStatus{Harness: a.ID(), Status: "none"}, nil
	}
	return codexStatusFromRollout(a.ID(), path, conv), nil
}

func codexStatusFromRollout(harnessID, path string, conv *Conversation) *SessionStatus {
	st := &SessionStatus{Harness: harnessID, Status: "idle"}
	if conv != nil {
		st.ConversationID = conv.ID
		st.Title = conv.Title
		st.UpdatedAt = conv.UpdatedAt
	}
	if st.ConversationID == "" {
		st.ConversationID = codexSessionIDFromPath(path)
	}

	lines, err := tailLines(path, 256*1024)
	if err != nil {
		return st
	}

	var lastTurn string
	var lastTimestamp time.Time
	haveTokens := false
	for i := len(lines) - 1; i >= 0; i-- {
		var rec struct {
			Type      string          `json:"type"`
			Timestamp string          `json:"timestamp"`
			Payload   json.RawMessage `json:"payload"`
		}
		if json.Unmarshal([]byte(lines[i]), &rec) != nil {
			continue
		}
		if ts := strings.TrimSpace(rec.Timestamp); ts != "" && lastTimestamp.IsZero() {
			if t, perr := time.Parse(time.RFC3339Nano, ts); perr == nil {
				lastTimestamp = t
				st.UpdatedAt = t.Format(time.RFC3339)
			}
		}
		switch rec.Type {
		case "turn_context":
			var p struct {
				Model  string `json:"model"`
				Effort string `json:"effort"`
			}
			if json.Unmarshal(rec.Payload, &p) == nil && st.Model == "" && p.Model != "" {
				model := strings.TrimSpace(p.Model)
				if effort := strings.TrimSpace(p.Effort); effort != "" {
					model += "-" + effort
				}
				st.Model = model
			}
		case "event_msg":
			var p struct {
				Type string `json:"type"`
				Info *struct {
					TotalTokenUsage    codexTokenUsage  `json:"total_token_usage"`
					LastTokenUsage     *codexTokenUsage `json:"last_token_usage"`
					ModelContextWindow int64            `json:"model_context_window"`
				} `json:"info"`
			}
			if json.Unmarshal(rec.Payload, &p) != nil {
				continue
			}
			switch p.Type {
			case "token_count":
				if !haveTokens && p.Info != nil {
					haveTokens = true
					st.InputTokens = p.Info.TotalTokenUsage.InputTokens
					st.OutputTokens = p.Info.TotalTokenUsage.OutputTokens
					st.CacheReadTokens = p.Info.TotalTokenUsage.CachedInputTokens
					if p.Info.LastTokenUsage != nil && p.Info.LastTokenUsage.InputTokens > 0 {
						st.ContextUsedTokens = p.Info.LastTokenUsage.InputTokens
					}
					if p.Info.ModelContextWindow > 0 {
						st.ContextWindowTokens = p.Info.ModelContextWindow
					}
				}
			case "task_started", "task_complete", "turn_aborted", "error":
				if lastTurn == "" {
					lastTurn = p.Type
				}
			}
		}
	}

	finalizeContextUsage(st)

	switch lastTurn {
	case "task_started", "error":
		// error turns stop producing events; treat as idle after a while.
		if lastTurn == "error" || (!lastTimestamp.IsZero() && time.Since(lastTimestamp) > 30*time.Minute) {
			st.Status = "idle"
		} else {
			st.Status = "running"
		}
	case "turn_aborted":
		st.Status = "cancelling"
	default:
		st.Status = "idle"
	}
	return st
}
