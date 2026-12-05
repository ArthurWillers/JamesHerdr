package harness

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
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

func (a *AntigravityAdapter) ListSubagents(convID string) ([]SubagentRun, error) {
	var out []SubagentRun
	seen := map[string]bool{}

	// 1. Child conversations recorded in conversation_summaries.db
	if children, err := a.ListConversations(ConvFilter{ParentID: convID, IncludeChildren: true, IncludeArchived: true}); err == nil {
		for _, ch := range children {
			seen[ch.ID] = true
			out = append(out, SubagentRun{
				ID:             ch.ID,
				ConversationID: ch.ID,
				ParentID:       convID,
				Harness:        a.ID(),
				Kind:           "subagent",
				Title:          ch.Title,
				Status:         ch.Status,
				Model:          ch.Model,
				UpdatedAt:      ch.UpdatedAt,
				Summary:        ch.Preview,
			})
		}
	}

	// 2. Transcript entries for invoke_subagent, run_workflow, and schedule
	_ = parseTranscriptLines(a.transcriptPath(convID), func(e transcriptEntry) {
		for idx, tc := range extractToolCalls(e) {
			switch tc.Name {
			case "invoke_subagent":
				id := fmt.Sprintf("step-%d-sub-%d", e.StepIndex, idx)
				if seen[id] {
					continue
				}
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
				status := strings.ToLower(e.Status)
				if status == "" {
					status = "done"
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
					Status:         status,
					Model:          strField(tc.Args, "Model", "model"),
					StartedAt:      e.CreatedAt,
					UpdatedAt:      e.CreatedAt,
					Summary:        truncateStr(prompt, 160),
				})
			case "run_workflow":
				id := fmt.Sprintf("step-%d-wf-%d", e.StepIndex, idx)
				desc := strField(tc.Args, "Description", "description", "ScriptPath")
				if desc == "" {
					desc = "Workflow"
				}
				status := strings.ToLower(e.Status)
				if status == "" {
					status = "done"
				}
				out = append(out, SubagentRun{
					ID:             id,
					ConversationID: convID,
					ParentID:       convID,
					Harness:        a.ID(),
					Kind:           "workflow",
					Title:          desc,
					Status:         status,
					StartedAt:      e.CreatedAt,
					UpdatedAt:      e.CreatedAt,
				})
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
					Title:          title,
					Status:         "scheduled",
					StartedAt:      e.CreatedAt,
					UpdatedAt:      e.CreatedAt,
					CronExpression: cronExpr,
				})
			}
		}
	})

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

	// Read latest model & token usage from transcript.jsonl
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
	})

	if subs, err := a.ListSubagents(conv.ID); err == nil {
		for _, s := range subs {
			if s.Kind == "schedule" {
				st.ActiveSchedules++
				continue
			}
			st.TotalSubagents++
			if s.Status == "running" {
				st.ActiveSubagents++
			}
		}
	}
	return st, nil
}
