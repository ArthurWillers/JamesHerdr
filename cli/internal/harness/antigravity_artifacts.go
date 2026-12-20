package harness

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type artifactMetadataJSON struct {
	Summary         string `json:"summary"`
	UserFacing      bool   `json:"userFacing"`
	RequestFeedback bool   `json:"requestFeedback"`
}

func classifyArtifact(relPath string, contentSample string) string {
	lower := strings.ToLower(relPath)
	base := strings.ToLower(filepath.Base(relPath))
	ext := strings.ToLower(filepath.Ext(relPath))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".svg":
		return "image"
	case ".mmd", ".mermaid":
		return "mermaid"
	case ".md", ".markdown":
		if strings.Contains(base, "plan") {
			return "plan"
		}
		if strings.Contains(base, "walkthrough") {
			return "walkthrough"
		}
		if strings.Contains(contentSample, "```mermaid") {
			return "mermaid"
		}
		return "markdown"
	}
	if strings.Contains(lower, "plan") {
		return "plan"
	}
	return "other"
}

func isBinaryExt(ext string) bool {
	switch strings.ToLower(ext) {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".pdf", ".mp4", ".webm", ".wav", ".mp3":
		return true
	}
	return false
}

func (a *AntigravityAdapter) ListArtifacts(convID string) ([]Artifact, error) {
	root := a.brainDir(convID)
	fi, err := os.Stat(root)
	if err != nil || !fi.IsDir() {
		return []Artifact{}, nil
	}

	var out []Artifact
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil || rel == "." {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if strings.HasPrefix(name, ".") || name == "scratch" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".metadata.json") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		var meta artifactMetadataJSON
		if raw, err := os.ReadFile(p + ".metadata.json"); err == nil {
			_ = json.Unmarshal(raw, &meta)
		}
		sample := ""
		if !isBinaryExt(filepath.Ext(name)) {
			if f, err := os.Open(p); err == nil {
				buf := make([]byte, 2048)
				n, _ := f.Read(buf)
				sample = string(buf[:n])
				_ = f.Close()
			}
		}
		out = append(out, Artifact{
			ID:              rel,
			ConversationID:  convID,
			Harness:         a.ID(),
			Name:            name,
			RelPath:         filepath.ToSlash(rel),
			AbsPath:         p,
			Kind:            classifyArtifact(rel, sample),
			Summary:         meta.Summary,
			UserFacing:      meta.UserFacing,
			RequestFeedback: meta.RequestFeedback,
			SizeBytes:       info.Size(),
			UpdatedAt:       info.ModTime().UTC().Format(time.RFC3339),
		})
		return nil
	})

	sort.SliceStable(out, func(i, j int) bool {
		return out[i].UpdatedAt > out[j].UpdatedAt
	})
	return out, nil
}

func (a *AntigravityAdapter) ReadArtifact(convID, relPath string) (*ArtifactContent, error) {
	root := filepath.Clean(a.brainDir(convID))
	cleanRel := filepath.Clean(filepath.FromSlash(relPath))
	if cleanRel == "." || strings.HasPrefix(cleanRel, "..") || filepath.IsAbs(cleanRel) {
		return nil, fmt.Errorf("invalid artifact path: %s", relPath)
	}
	abs := filepath.Join(root, cleanRel)
	if !strings.HasPrefix(abs, root+string(filepath.Separator)) {
		return nil, fmt.Errorf("artifact path escapes brain directory")
	}
	info, err := os.Stat(abs)
	if err != nil || info.IsDir() {
		return nil, fmt.Errorf("artifact not found: %s", relPath)
	}
	var meta artifactMetadataJSON
	if raw, err := os.ReadFile(abs + ".metadata.json"); err == nil {
		_ = json.Unmarshal(raw, &meta)
	}
	bin := isBinaryExt(filepath.Ext(abs))
	content := ""
	if !bin {
		b, err := os.ReadFile(abs)
		if err != nil {
			return nil, err
		}
		content = string(b)
	}
	return &ArtifactContent{
		Artifact: Artifact{
			ID:              filepath.ToSlash(cleanRel),
			ConversationID:  convID,
			Harness:         a.ID(),
			Name:            filepath.Base(abs),
			RelPath:         filepath.ToSlash(cleanRel),
			AbsPath:         abs,
			Kind:            classifyArtifact(cleanRel, content),
			Summary:         meta.Summary,
			UserFacing:      meta.UserFacing,
			RequestFeedback: meta.RequestFeedback,
			SizeBytes:       info.Size(),
			UpdatedAt:       info.ModTime().UTC().Format(time.RFC3339),
		},
		Content:  content,
		IsBinary: bin,
	}, nil
}

func (a *AntigravityAdapter) DeleteArtifact(convID, relPath string) error {
	root := filepath.Clean(a.brainDir(convID))
	cleanRel := filepath.Clean(filepath.FromSlash(relPath))
	if cleanRel == "." || strings.HasPrefix(cleanRel, "..") || filepath.IsAbs(cleanRel) {
		return fmt.Errorf("invalid artifact path: %s", relPath)
	}
	abs := filepath.Join(root, cleanRel)
	if !strings.HasPrefix(abs, root+string(filepath.Separator)) {
		return fmt.Errorf("artifact path escapes brain directory")
	}
	info, err := os.Stat(abs)
	if err != nil || info.IsDir() {
		return fmt.Errorf("artifact not found: %s", relPath)
	}
	if err := os.Remove(abs); err != nil {
		return err
	}
	_ = os.Remove(abs + ".metadata.json")
	return nil
}

type transcriptEntry struct {
	StepIndex       int             `json:"step_index"`
	Source          string          `json:"source"`
	Type            string          `json:"type"`
	Status          string          `json:"status"`
	CreatedAt       string          `json:"created_at"`
	Model           string          `json:"model"`
	Content         string          `json:"content"`
	Thinking        string          `json:"thinking"`
	InputTokens     int64           `json:"input_tokens"`
	CacheReadTokens int64           `json:"cache_read_tokens"`
	OutputTokens    int64           `json:"output_tokens"`
	ToolName        string          `json:"tool_name"`
	Tool            string          `json:"tool"`
	Name            string          `json:"name"`
	Arguments       json.RawMessage `json:"arguments"`
	Args            json.RawMessage `json:"args"`
	ToolCalls       []struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
		Args      json.RawMessage `json:"args"`
	} `json:"tool_calls"`
}

func (a *AntigravityAdapter) transcriptPath(convID string) string {
	return filepath.Join(a.brainDir(convID), ".system_generated", "logs", "transcript.jsonl")
}

func parseTranscriptLines(path string, fn func(transcriptEntry)) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var entry transcriptEntry
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			continue
		}
		fn(entry)
	}
	return sc.Err()
}

func extractToolCalls(e transcriptEntry) []struct {
	Name string
	Args map[string]any
} {
	var out []struct {
		Name string
		Args map[string]any
	}
	decodeArgs := func(raw json.RawMessage) map[string]any {
		if len(raw) == 0 {
			return nil
		}
		var m map[string]any
		if json.Unmarshal(raw, &m) == nil {
			return m
		}
		// Sometimes arguments is a JSON-encoded string
		var s string
		if json.Unmarshal(raw, &s) == nil {
			_ = json.Unmarshal([]byte(s), &m)
		}
		return m
	}
	toolName := e.ToolName
	if toolName == "" {
		toolName = e.Tool
	}
	if toolName == "" {
		toolName = e.Name
	}
	if toolName != "" {
		args := decodeArgs(e.Arguments)
		if args == nil {
			args = decodeArgs(e.Args)
		}
		out = append(out, struct {
			Name string
			Args map[string]any
		}{Name: toolName, Args: args})
	}
	for _, tc := range e.ToolCalls {
		args := decodeArgs(tc.Arguments)
		if args == nil {
			args = decodeArgs(tc.Args)
		}
		out = append(out, struct {
			Name string
			Args map[string]any
		}{Name: tc.Name, Args: args})
	}
	return out
}

func strField(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if s, ok := v.(string); ok {
				s = strings.TrimSpace(s)
				if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
					var unq string
					if json.Unmarshal([]byte(s), &unq) == nil {
						s = strings.TrimSpace(unq)
					} else {
						s = strings.Trim(s, `"`)
					}
				}
				if s != "" {
					return s
				}
			}
		}
	}
	return ""
}

func boolField(m map[string]any, keys ...string) bool {
	for _, k := range keys {
		v, ok := m[k]
		if !ok || v == nil {
			continue
		}
		switch b := v.(type) {
		case bool:
			return b
		case string:
			s := strings.TrimSpace(strings.Trim(b, `"`))
			if strings.EqualFold(s, "true") || s == "1" {
				return true
			}
			if strings.EqualFold(s, "false") || s == "0" {
				return false
			}
		case float64:
			return b != 0
		}
	}
	return false
}

func intField(m map[string]any, keys ...string) int {
	for _, k := range keys {
		v, ok := m[k]
		if !ok || v == nil {
			continue
		}
		switch n := v.(type) {
		case float64:
			return int(n)
		case int:
			return n
		case string:
			s := strings.TrimSpace(strings.Trim(n, `"`))
			if parsed, err := strconv.Atoi(s); err == nil {
				return parsed
			}
		}
	}
	return 0
}

func normalizeRunStatus(raw string) string {
	s := strings.ToUpper(strings.TrimSpace(raw))
	switch {
	case strings.Contains(s, "RUNNING"), strings.Contains(s, "IN_PROGRESS"), strings.Contains(s, "PENDING"):
		return "running"
	case strings.Contains(s, "ERROR"), strings.Contains(s, "FAILED"):
		return "error"
	case strings.Contains(s, "CANCEL"), strings.Contains(s, "STOP"), strings.Contains(s, "KILL"):
		return "stopped"
	case strings.Contains(s, "IDLE"):
		return "idle"
	default:
		return "done"
	}
}

func parseCreatedSubagentID(content string) string {
	idx := strings.Index(content, `"conversationId"`)
	if idx < 0 {
		return ""
	}
	rest := content[idx+len(`"conversationId"`):]
	q1 := strings.IndexByte(rest, '"')
	if q1 < 0 {
		return ""
	}
	rest = rest[q1+1:]
	q2 := strings.IndexByte(rest, '"')
	if q2 < 0 {
		return ""
	}
	return strings.TrimSpace(rest[:q2])
}

func parseBackgroundTaskInfo(content string) (taskID string, logPath string) {
	if idx := strings.Index(content, "with task id:"); idx >= 0 {
		line := content[idx+len("with task id:"):]
		if nl := strings.IndexByte(line, '\n'); nl >= 0 {
			line = line[:nl]
		}
		taskID = strings.TrimSpace(line)
	}
	if idx := strings.Index(content, "Task logs are available at:"); idx >= 0 {
		line := content[idx+len("Task logs are available at:"):]
		if nl := strings.IndexByte(line, '\n'); nl >= 0 {
			line = line[:nl]
		}
		line = strings.TrimSpace(line)
		line = strings.TrimPrefix(line, "file://")
		logPath = line
	}
	return taskID, logPath
}

func parseSystemMsgEnvelope(raw string) (sender string, body string, ok bool) {
	idx := strings.Index(raw, "[Message]")
	if idx < 0 {
		return "", "", false
	}
	rest := raw[idx+len("[Message]"):]
	if end := strings.Index(rest, "</SYSTEM_MESSAGE>"); end >= 0 {
		rest = rest[:end]
	}
	if sIdx := strings.Index(rest, "sender="); sIdx >= 0 {
		sRest := rest[sIdx+len("sender="):]
		if sp := strings.IndexAny(sRest, " \t\r\n"); sp >= 0 {
			sender = strings.TrimSpace(sRest[:sp])
		} else {
			sender = strings.TrimSpace(sRest)
		}
	}
	if cIdx := strings.Index(rest, "content="); cIdx >= 0 {
		body = strings.TrimSpace(rest[cIdx+len("content="):])
	}
	return sender, body, sender != "" || body != ""
}

func parseTaskFinishDetails(body string) (finished bool, duration string, exitCode *int) {
	if !strings.Contains(body, "finished with result:") {
		return false, "", nil
	}
	finished = true
	for _, line := range strings.Split(body, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "Duration:") {
			duration = strings.TrimSpace(strings.TrimPrefix(t, "Duration:"))
		} else if strings.HasPrefix(t, "Command exited with code ") {
			codeStr := strings.TrimSpace(strings.TrimPrefix(t, "Command exited with code "))
			codeStr = strings.TrimSuffix(codeStr, ".")
			if c, err := strconv.Atoi(codeStr); err == nil {
				exitCode = &c
			}
		}
	}
	return finished, duration, exitCode
}

func stripToolBoilerplate(raw string) string {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	var kept []string
	for _, line := range lines {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "Created At:") || strings.HasPrefix(t, "Completed At:") {
			continue
		}
		kept = append(kept, line)
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}

func (a *AntigravityAdapter) childLatestModel(childID string) string {
	var model string
	_ = parseTranscriptLines(a.transcriptPath(childID), func(e transcriptEntry) {
		if e.Model != "" {
			model = e.Model
		}
	})
	return model
}

func (a *AntigravityAdapter) ListSubagents(convID string) ([]SubagentRun, error) {
	var out []SubagentRun

	// 1. Index child conversations from conversation_summaries.db without duplicating them yet.
	childrenByID := map[string]Conversation{}
	var childOrder []string
	if children, err := a.ListConversations(ConvFilter{ParentID: convID, IncludeChildren: true, IncludeArchived: true}); err == nil {
		for _, ch := range children {
			childrenByID[ch.ID] = ch
			childOrder = append(childOrder, ch.ID)
		}
	}

	mergedChildren := map[string]bool{}
	var pendingSubIdx []int
	var pendingBgIdx []int

	// 2. Walk transcript.jsonl and correlate tool calls with GENERIC results and SYSTEM_MESSAGE replies.
	_ = parseTranscriptLines(a.transcriptPath(convID), func(e transcriptEntry) {
		// Correlate GENERIC tool outputs with pending tool calls
		if e.Type == "GENERIC" && e.Content != "" {
			if strings.Contains(e.Content, "Created the following subagent:") {
				if childID := parseCreatedSubagentID(e.Content); childID != "" && len(pendingSubIdx) > 0 {
					idx := pendingSubIdx[0]
					pendingSubIdx = pendingSubIdx[1:]
					out[idx].ID = childID
					out[idx].ConversationID = childID
					out[idx].HasMessages = true
					mergedChildren[childID] = true
					if ch, ok := childrenByID[childID]; ok {
						out[idx].StepCount = ch.StepCount
						out[idx].Open = ch.Open
						if ch.UpdatedAt != "" {
							out[idx].UpdatedAt = ch.UpdatedAt
						}
						if ch.Status == "running" {
							out[idx].Status = "running"
						}
					}
					if m := a.childLatestModel(childID); m != "" {
						out[idx].Model = m
					}
				}
			} else if strings.Contains(e.Content, "Tool is running as a background task with task id:") {
				taskID, logPath := parseBackgroundTaskInfo(e.Content)
				if taskID != "" && len(pendingBgIdx) > 0 {
					idx := pendingBgIdx[0]
					pendingBgIdx = pendingBgIdx[1:]
					out[idx].TaskID = taskID
					out[idx].ID = taskID
					out[idx].LogPath = logPath
					out[idx].HasMessages = (logPath != "")
				}
			}
		}

		// Correlate SYSTEM_MESSAGE completion/reply events
		if e.Type == "SYSTEM_MESSAGE" && strings.Contains(e.Content, "[Message]") {
			if sender, body, ok := parseSystemMsgEnvelope(e.Content); ok && sender != "" {
				for i := range out {
					if out[i].TaskID == sender || out[i].ID == sender || out[i].ConversationID == sender {
						if out[i].Kind == "task" || out[i].Kind == "schedule" {
							if finished, dur, exitCode := parseTaskFinishDetails(body); finished {
								out[i].Duration = dur
								out[i].ExitCode = exitCode
								out[i].UpdatedAt = e.CreatedAt
								if exitCode != nil && *exitCode != 0 {
									out[i].Status = "error"
								} else {
									out[i].Status = "done"
								}
								out[i].Output = truncateStr(stripToolBoilerplate(body), 240)
							}
						} else if out[i].Kind == "subagent" {
							out[i].Output = truncateStr(body, 240)
							if e.CreatedAt != "" {
								out[i].UpdatedAt = e.CreatedAt
							}
							if out[i].Status == "running" {
								out[i].Status = "done"
							}
						}
					}
				}
			}
		}

		for idx, tc := range extractToolCalls(e) {
			switch tc.Name {
			case "invoke_subagent":
				id := fmt.Sprintf("step-%d-sub-%d", e.StepIndex, idx)
				role := strField(tc.Args, "Role", "role")
				typeName := strField(tc.Args, "TypeName", "typeName")
				prompt := strField(tc.Args, "Prompt", "prompt")
				title := role
				if title == "" {
					title = typeName
				}
				if title == "" {
					title = "Subagent"
				}
				out = append(out, SubagentRun{
					ID:             id,
					ConversationID: convID,
					ParentID:       convID,
					Harness:        a.ID(),
					Kind:           "subagent",
					Role:           role,
					TypeName:       typeName,
					Title:          title,
					Status:         normalizeRunStatus(e.Status),
					Model:          strField(tc.Args, "Model", "model"),
					StartedAt:      e.CreatedAt,
					UpdatedAt:      e.CreatedAt,
					Summary:        truncateStr(prompt, 180),
				})
				pendingSubIdx = append(pendingSubIdx, len(out)-1)
			case "run_workflow":
				id := fmt.Sprintf("step-%d-wf-%d", e.StepIndex, idx)
				desc := strField(tc.Args, "Description", "description", "ScriptPath", "scriptPath")
				if desc == "" {
					desc = "Workflow"
				}
				scriptInfo := strField(tc.Args, "ScriptPath", "scriptPath", "Script", "script")
				out = append(out, SubagentRun{
					ID:             id,
					ConversationID: convID,
					ParentID:       convID,
					Harness:        a.ID(),
					Kind:           "workflow",
					Role:           "Workflow",
					Title:          desc,
					Status:         normalizeRunStatus(e.Status),
					StartedAt:      e.CreatedAt,
					UpdatedAt:      e.CreatedAt,
					Summary:        truncateStr(scriptInfo, 180),
				})
			case "run_command":
				isDaemon := boolField(tc.Args, "IsDaemon", "isDaemon")
				waitMs := intField(tc.Args, "WaitMsBeforeAsync", "waitMsBeforeAsync")
				if !isDaemon && !(waitMs > 0 && waitMs <= 1000) {
					continue
				}
				id := fmt.Sprintf("step-%d-task-%d", e.StepIndex, idx)
				cmdLine := strField(tc.Args, "CommandLine", "commandLine")
				title := strField(tc.Args, "toolSummary", "ToolSummary")
				if title == "" {
					title = truncateStr(cmdLine, 72)
				}
				if title == "" {
					title = "Background Task"
				}
				role := "Background Task"
				status := normalizeRunStatus(e.Status)
				if isDaemon {
					role = "Daemon"
					status = "running"
				}
				out = append(out, SubagentRun{
					ID:             id,
					ConversationID: convID,
					ParentID:       convID,
					Harness:        a.ID(),
					Kind:           "task",
					Role:           role,
					Title:          title,
					Status:         status,
					StartedAt:      e.CreatedAt,
					UpdatedAt:      e.CreatedAt,
					Summary:        truncateStr(cmdLine, 180),
				})
				pendingBgIdx = append(pendingBgIdx, len(out)-1)
			case "schedule":
				id := fmt.Sprintf("step-%d-sched-%d", e.StepIndex, idx)
				cronExpr := strField(tc.Args, "CronExpression", "cronExpression")
				prompt := strField(tc.Args, "Prompt", "prompt")
				title := truncateStr(prompt, 80)
				if title == "" {
					title = "Scheduled Task"
				}
				out = append(out, SubagentRun{
					ID:             id,
					ConversationID: convID,
					ParentID:       convID,
					Harness:        a.ID(),
					Kind:           "schedule",
					Role:           "Schedule",
					Title:          title,
					Status:         "scheduled",
					StartedAt:      e.CreatedAt,
					UpdatedAt:      e.CreatedAt,
					Summary:        truncateStr(prompt, 180),
					CronExpression: cronExpr,
				})
				pendingBgIdx = append(pendingBgIdx, len(out)-1)
			case "manage_task":
				action := strings.ToLower(strField(tc.Args, "Action", "action"))
				if action != "kill" {
					continue
				}
				taskID := strField(tc.Args, "TaskId", "taskId")
				matched := false
				if taskID != "" {
					for i := range out {
						if out[i].TaskID == taskID || out[i].ID == taskID {
							out[i].Status = "stopped"
							out[i].UpdatedAt = e.CreatedAt
							matched = true
							break
						}
					}
				}
				if !matched {
					for i := len(out) - 1; i >= 0; i-- {
						if (out[i].Kind == "task" || out[i].Kind == "schedule") &&
							(out[i].Status == "running" || out[i].Status == "scheduled") {
							out[i].Status = "stopped"
							out[i].UpdatedAt = e.CreatedAt
							break
						}
					}
				}
			case "manage_subagents":
				action := strings.ToLower(strField(tc.Args, "Action", "action"))
				if action != "kill" && action != "kill_all" {
					continue
				}
				for i := range out {
					if out[i].Kind == "subagent" && out[i].Status == "running" {
						out[i].Status = "stopped"
						out[i].UpdatedAt = e.CreatedAt
					}
				}
			}
		}
	})

	// 3. Append any remaining child conversations that were not matched to a transcript invoke_subagent call.
	for _, cid := range childOrder {
		if mergedChildren[cid] {
			continue
		}
		ch := childrenByID[cid]
		out = append(out, SubagentRun{
			ID:             ch.ID,
			ConversationID: ch.ID,
			ParentID:       convID,
			Harness:        a.ID(),
			Kind:           "subagent",
			Title:          ch.Title,
			Status:         ch.Status,
			Model:          ch.Model,
			StepCount:      ch.StepCount,
			Open:           ch.Open,
			UpdatedAt:      ch.UpdatedAt,
			Summary:        ch.Preview,
			HasMessages:    true,
		})
	}

	sort.SliceStable(out, func(i, j int) bool {
		rank := func(s string) int {
			switch s {
			case "running":
				return 0
			case "scheduled":
				return 1
			default:
				return 2
			}
		}
		ri, rj := rank(out[i].Status), rank(out[j].Status)
		if ri != rj {
			return ri < rj
		}
		return out[i].UpdatedAt > out[j].UpdatedAt
	})

	return out, nil
}

func (a *AntigravityAdapter) ReadSubagentMessages(convID, targetID string) ([]SubagentMessage, error) {
	var out []SubagentMessage

	// Case A: Child subagent conversation (or targetID == "" meaning convID itself)
	transcriptID := targetID
	if transcriptID == "" {
		transcriptID = convID
	}
	if _, err := os.Stat(a.transcriptPath(transcriptID)); err == nil && transcriptID != convID || targetID == "" {
		lastToolIdx := -1
		_ = parseTranscriptLines(a.transcriptPath(transcriptID), func(e transcriptEntry) {
			switch e.Type {
			case "SYSTEM_MESSAGE":
				if _, body, ok := parseSystemMsgEnvelope(e.Content); ok && body != "" {
					out = append(out, SubagentMessage{
						StepIndex: e.StepIndex,
						Kind:      "prompt",
						Role:      "system",
						Text:      body,
						CreatedAt: e.CreatedAt,
					})
				}
			case "PLANNER_RESPONSE":
				if t := strings.TrimSpace(e.Thinking); t != "" {
					out = append(out, SubagentMessage{
						StepIndex: e.StepIndex,
						Kind:      "thinking",
						Role:      "assistant",
						Text:      truncateStr(t, 500),
						Model:     e.Model,
						CreatedAt: e.CreatedAt,
					})
				}
				for _, tc := range extractToolCalls(e) {
					if tc.Name == "send_message" {
						msg := strField(tc.Args, "Message", "message")
						if msg != "" {
							out = append(out, SubagentMessage{
								StepIndex:    e.StepIndex,
								Kind:         "message",
								Role:         "assistant",
								ToolName:     "send_message",
								Text:         msg,
								Model:        e.Model,
								CreatedAt:    e.CreatedAt,
								InputTokens:  e.InputTokens,
								OutputTokens: e.OutputTokens,
							})
						}
						lastToolIdx = -1
						continue
					}
					summary := strField(tc.Args, "toolSummary", "ToolSummary", "CommandLine", "Path", "Query", "Description")
					out = append(out, SubagentMessage{
						StepIndex:   e.StepIndex,
						Kind:        "tool",
						Role:        "tool",
						ToolName:    tc.Name,
						ToolSummary: summary,
						Status:      normalizeRunStatus(e.Status),
						Model:       e.Model,
						CreatedAt:   e.CreatedAt,
					})
					lastToolIdx = len(out) - 1
				}
				if c := strings.TrimSpace(e.Content); c != "" {
					out = append(out, SubagentMessage{
						StepIndex:    e.StepIndex,
						Kind:         "message",
						Role:         "assistant",
						Text:         c,
						Model:        e.Model,
						CreatedAt:    e.CreatedAt,
						InputTokens:  e.InputTokens,
						OutputTokens: e.OutputTokens,
					})
					lastToolIdx = -1
				}
			case "GENERIC":
				if lastToolIdx >= 0 && lastToolIdx < len(out) {
					cleaned := stripToolBoilerplate(e.Content)
					if cleaned != "" {
						out[lastToolIdx].Text = truncateStr(cleaned, 1200)
					}
					lastToolIdx = -1
				}
			}
		})
		return out, nil
	}

	// Case B: Background task, workflow, or schedule inside convID
	items, err := a.ListSubagents(convID)
	if err != nil {
		return nil, err
	}
	for _, it := range items {
		if it.ID == targetID || it.TaskID == targetID {
			if it.Summary != "" {
				out = append(out, SubagentMessage{
					StepIndex: 0,
					Kind:      "prompt",
					Role:      "system",
					Text:      it.Summary,
					CreatedAt: it.StartedAt,
				})
			}
			if it.LogPath != "" {
				if raw, err := os.ReadFile(it.LogPath); err == nil {
					if len(raw) > 8192 {
						raw = raw[len(raw)-8192:]
					}
					text := strings.TrimSpace(string(raw))
					if text != "" {
						out = append(out, SubagentMessage{
							StepIndex: 1,
							Kind:      "log",
							Role:      "tool",
							ToolName:  it.Role,
							Text:      text,
							Status:    it.Status,
							CreatedAt: it.UpdatedAt,
						})
					}
				}
			}
			if it.Output != "" {
				out = append(out, SubagentMessage{
					StepIndex: 2,
					Kind:      "message",
					Role:      "system",
					Text:      it.Output,
					Status:    it.Status,
					CreatedAt: it.UpdatedAt,
				})
			}
			return out, nil
		}
	}
	return out, nil
}

func truncateStr(s string, max int) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\n", " "))
	if len(s) <= max {
		return s
	}
	return s[:max-1] + "…"
}

func (a *AntigravityAdapter) ListFileTouches(convID string) ([]FileTouch, error) {
	var out []FileTouch
	_ = parseTranscriptLines(a.transcriptPath(convID), func(e transcriptEntry) {
		for _, tc := range extractToolCalls(e) {
			action := ""
			switch tc.Name {
			case "write_file", "write_to_file":
				action = "create"
			case "edit_file", "replace_file_content", "multi_replace_file_content":
				action = "edit"
			}
			if action == "" {
				continue
			}
			p := strField(tc.Args, "Path", "path", "TargetFile", "target_file")
			if p == "" {
				continue
			}
			out = append(out, FileTouch{
				Path:      p,
				Action:    action,
				StepIndex: e.StepIndex,
				Timestamp: e.CreatedAt,
			})
		}
	})
	return out, nil
}

func (a *AntigravityAdapter) GetStatus(filter StatusFilter) (*SessionStatus, error) {
	var conv *Conversation
	var err error
	if filter.ConversationID != "" {
		conv, err = a.GetConversation(filter.ConversationID)
	} else {
		list, lerr := a.ListConversations(ConvFilter{
			Folder:  filter.Folder,
			Folders: filter.Folders,
			Limit:   1,
		})
		if lerr == nil && len(list) > 0 {
			conv = &list[0]
		} else {
			err = lerr
		}
	}
	if err != nil || conv == nil {
		return &SessionStatus{
			Harness: a.ID(),
			Status:  "none",
		}, nil
	}

	st := &SessionStatus{
		Harness:        a.ID(),
		ConversationID: conv.ID,
		Title:          conv.Title,
		Status:         conv.Status,
		UpdatedAt:      conv.UpdatedAt,
	}

	// Read latest model, token usage, and approval/question wait state from transcript.jsonl
	awaitingApproval := false
	approvalReason := ""
	_ = parseTranscriptLines(a.transcriptPath(conv.ID), func(e transcriptEntry) {
		if e.Model != "" {
			st.Model = e.Model
		}
		if e.InputTokens > 0 {
			st.InputTokens = e.InputTokens
		}
		if e.OutputTokens > 0 {
			st.OutputTokens += e.OutputTokens
		}
		if e.CacheReadTokens > 0 {
			st.CacheReadTokens = e.CacheReadTokens
		}
		if e.InputTokens > 0 || e.CacheReadTokens > 0 {
			st.ContextUsedTokens = e.InputTokens + e.CacheReadTokens
		}

		eType := strings.ToUpper(strings.TrimSpace(e.Type))
		eStatus := strings.ToUpper(strings.TrimSpace(e.Status))
		if eType == "USER_INPUT" || strings.EqualFold(e.Source, "user") {
			awaitingApproval = false
			approvalReason = ""
		}
		if strings.Contains(eStatus, "WAITING") || strings.Contains(eStatus, "PENDING_APPROVAL") || strings.Contains(eStatus, "BLOCKED") {
			awaitingApproval = true
			if approvalReason == "" {
				approvalReason = "Awaiting approval"
			}
		} else if eStatus == "DONE" && (eType == "GENERIC" || eType == "TOOL_RESULT") && awaitingApproval {
			// A tool result arrived after an interactive prompt/approval step.
			awaitingApproval = false
			approvalReason = ""
		}
		for _, tc := range extractToolCalls(e) {
			if tc.Name == "ask_question" {
				awaitingApproval = true
				approvalReason = "Waiting for your answer"
			} else if tc.Name == "write_file" || tc.Name == "edit_file" {
				if rawMeta, ok := tc.Args["ArtifactMetadata"]; ok {
					if mm, ok := rawMeta.(map[string]any); ok {
						if rf, _ := mm["RequestFeedback"].(bool); rf {
							awaitingApproval = true
							approvalReason = "Artifact awaiting feedback"
						}
					}
				}
			}
		}
	})
	if awaitingApproval {
		st.NeedsApproval = true
		st.ApprovalReason = approvalReason
	}
	finalizeContextUsage(st)

	if subs, err := a.ListSubagents(conv.ID); err == nil {
		for _, s := range subs {
			switch s.Kind {
			case "schedule":
				st.ActiveSchedules++
			case "task":
				st.TotalTasks++
				if s.Status == "running" {
					st.ActiveTasks++
				}
			case "workflow":
				st.TotalWorkflows++
				if s.Status == "running" {
					st.ActiveWorkflows++
				}
			default:
				st.TotalSubagents++
				if s.Status == "running" {
					st.ActiveSubagents++
				}
			}
		}
	}
	return st, nil
}
