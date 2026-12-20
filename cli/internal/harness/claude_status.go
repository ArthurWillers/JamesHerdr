package harness

import (
	"encoding/json"
	"strings"
	"time"
)

// Claude transcripts log one JSON record per event. Usage lives on assistant
// messages, and the current turn state can be derived from the last record:
// a pending tool call or a tool result means Claude is still working, while an
// assistant message that stopped with end_turn means the turn is done.

type claudeUsage struct {
	InputTokens          int64 `json:"input_tokens"`
	CacheReadInputTokens int64 `json:"cache_read_input_tokens"`
	CacheCreationTokens  int64 `json:"cache_creation_input_tokens"`
	OutputTokens         int64 `json:"output_tokens"`
}

type claudeMessage struct {
	Model      string          `json:"model"`
	StopReason string          `json:"stop_reason"`
	Usage      *claudeUsage    `json:"usage"`
	Content    json.RawMessage `json:"content"`
}

type claudeToolBlock struct {
	Type      string `json:"type"`
	ID        string `json:"id"`
	ToolUseID string `json:"tool_use_id"`
}

func claudeBlocks(raw json.RawMessage) []claudeToolBlock {
	if len(raw) == 0 {
		return nil
	}
	var blocks []claudeToolBlock
	if json.Unmarshal(raw, &blocks) == nil {
		return blocks
	}
	// Some records wrap the blocks in a single object.
	var one claudeToolBlock
	if json.Unmarshal(raw, &one) == nil {
		return []claudeToolBlock{one}
	}
	return nil
}

func (a *ClaudeAdapter) statusTarget(filter StatusFilter) (string, *Conversation) {
	if filter.ConversationID != "" {
		path := a.findSessionFile(filter.ConversationID)
		if path == "" {
			return "", nil
		}
		return path, parseClaudeTranscript(path)
	}
	folders := filter.Folders
	if len(folders) == 0 && filter.Folder != "" {
		folders = []string{filter.Folder}
	}
	files := a.sessionFiles()
	if len(files) > 40 {
		files = files[:40]
	}
	for _, path := range files {
		conv := parseClaudeTranscript(path)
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

func (a *ClaudeAdapter) GetStatus(filter StatusFilter) (*SessionStatus, error) {
	path, conv := a.statusTarget(filter)
	if path == "" {
		return &SessionStatus{Harness: a.ID(), Status: "none"}, nil
	}
	return claudeStatusFromTranscript(a.ID(), path, conv), nil
}

func claudeStatusFromTranscript(harnessID, path string, conv *Conversation) *SessionStatus {
	st := &SessionStatus{Harness: harnessID, Status: "idle"}
	if conv != nil {
		st.ConversationID = conv.ID
		st.Title = conv.Title
		st.UpdatedAt = conv.UpdatedAt
	}

	lines, err := tailLines(path, 256*1024)
	if err != nil {
		return st
	}

	pendingTools := map[string]bool{}
	lastType := ""
	lastStop := ""
	var lastTimestamp time.Time

	for _, line := range lines {
		var rec struct {
			Type        string          `json:"type"`
			Timestamp   string          `json:"timestamp"`
			IsSidechain bool            `json:"isSidechain"`
			Message     json.RawMessage `json:"message"`
		}
		if json.Unmarshal([]byte(line), &rec) != nil {
			continue
		}
		if ts := strings.TrimSpace(rec.Timestamp); ts != "" {
			if t, perr := time.Parse(time.RFC3339Nano, ts); perr == nil && t.After(lastTimestamp) {
				lastTimestamp = t
				st.UpdatedAt = t.Format(time.RFC3339)
			}
		}
		// Sidechain records belong to Task-tool subagents, not the main turn.
		if rec.IsSidechain {
			continue
		}
		switch rec.Type {
		case "assistant":
			var msg claudeMessage
			if json.Unmarshal(rec.Message, &msg) != nil {
				continue
			}
			lastType = "assistant"
			lastStop = strings.TrimSpace(msg.StopReason)
			if msg.Model != "" {
				st.Model = msg.Model
			}
			if msg.Usage != nil && msg.Usage.OutputTokens > 0 {
				// Context size of the latest request + its output, mirroring how
				// the Antigravity adapter reports usage.
				st.InputTokens = msg.Usage.InputTokens + msg.Usage.CacheReadInputTokens + msg.Usage.CacheCreationTokens
				st.OutputTokens = msg.Usage.OutputTokens
				st.CacheReadTokens = msg.Usage.CacheReadInputTokens
				st.ContextUsedTokens = st.InputTokens
			}
			for _, block := range claudeBlocks(msg.Content) {
				if block.Type == "tool_use" && block.ID != "" {
					pendingTools[block.ID] = true
				}
			}
		case "user":
			lastType = "user"
			for _, block := range claudeBlocks(rec.Message) {
				if block.Type == "tool_result" && block.ToolUseID != "" {
					delete(pendingTools, block.ToolUseID)
				}
			}
		}
	}

	switch {
	case lastType == "assistant" && (lastStop == "end_turn" || lastStop == "stop_sequence" || lastStop == "max_tokens"):
		st.Status = "idle"
	case lastType == "":
		st.Status = "idle"
	case !lastTimestamp.IsZero() && time.Since(lastTimestamp) > 30*time.Minute:
		// Stale transcript (killed session): do not report a stuck turn.
		st.Status = "idle"
	default:
		st.Status = "running"
	}
	finalizeContextUsage(st)
	return st
}
