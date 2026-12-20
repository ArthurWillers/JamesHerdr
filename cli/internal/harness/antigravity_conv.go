package harness

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type agySummaryRow struct {
	ConversationID       string `json:"conversation_id"`
	Title                string `json:"title"`
	Preview              string `json:"preview"`
	StepCount            int    `json:"step_count"`
	LastModifiedTime     string `json:"last_modified_time"`
	WorkspaceURIs        string `json:"workspace_uris"`
	Status               string `json:"status"`
	ProjectID            string `json:"project_id"`
	ParentConversationID string `json:"parent_conversation_id"`
	NestingDepth         int    `json:"nesting_depth"`
	NotFullyIdle         any    `json:"not_fully_idle"`
	Killed               any    `json:"killed"`
	ChildCount           int    `json:"child_count"`
}

func (a *AntigravityAdapter) dbPath() string {
	return filepath.Join(a.CLIDir, "conversation_summaries.db")
}

func (a *AntigravityAdapter) brainDir(convID string) string {
	return filepath.Join(a.CLIDir, "brain", convID)
}

func (a *AntigravityAdapter) annotationsDir() string {
	return filepath.Join(a.CLIDir, "annotations")
}

func (a *AntigravityAdapter) presenceLockPath(convID string) string {
	return filepath.Join(a.CLIDir, "presence", convID+".lock")
}

// isConversationOpen tests whether a live Antigravity CLI process currently holds
// an OS flock on ~/.gemini/antigravity-cli/presence/<id>.lock.
func (a *AntigravityAdapter) isConversationOpen(convID string) bool {
	f, err := os.OpenFile(a.presenceLockPath(convID), os.O_RDONLY, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err != nil {
		return true
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return false
}

func normalizeAgyStatus(raw string, notFullyIdle any) string {
	s := strings.ToUpper(strings.TrimSpace(raw))
	switch {
	case strings.Contains(s, "RUNNING"):
		return "running"
	case strings.Contains(s, "CANCELLING"):
		return "cancelling"
	case strings.Contains(s, "ERROR"), strings.Contains(s, "FAILED"):
		return "error"
	case strings.Contains(s, "IDLE"):
		return "idle"
	}
	if b, ok := notFullyIdle.(float64); ok && b != 0 {
		return "running"
	}
	return "idle"
}

func parseAgyWorkspaces(raw string) []string {
	var uris []string
	if err := json.Unmarshal([]byte(raw), &uris); err != nil {
		return []string{}
	}
	out := make([]string, 0, len(uris))
	for _, u := range uris {
		p := normPath(u)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func parseAgyTimestamp(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999-07:00",
		"2006-01-02 15:04:05.999999999+00:00",
		"2006-01-02 15:04:05-07:00",
		"2006-01-02 15:04:05",
	}
	for _, l := range layouts {
		if t, err := time.Parse(l, raw); err == nil {
			return t.UTC().Format(time.RFC3339)
		}
	}
	return raw
}

type pbtxtAnnotation struct {
	Title    string
	Archived bool
	Pinned   bool
	Starred  bool
	Tags     []string
}

func (a *AntigravityAdapter) readAnnotationPbtxt(convID string) pbtxtAnnotation {
	raw, err := os.ReadFile(filepath.Join(a.annotationsDir(), convID+".pbtxt"))
	if err != nil {
		return pbtxtAnnotation{}
	}
	return parseAnnotationPbtxt(string(raw))
}

func parseAnnotationPbtxt(text string) pbtxtAnnotation {
	var ann pbtxtAnnotation
	i := 0
	n := len(text)
	for i < n {
		for i < n && (text[i] == ' ' || text[i] == '\t' || text[i] == '\n' || text[i] == '\r') {
			i++
		}
		if i >= n {
			break
		}
		kStart := i
		for i < n && (text[i] >= 'a' && text[i] <= 'z' || text[i] >= 'A' && text[i] <= 'Z' || text[i] >= '0' && text[i] <= '9' || text[i] == '_') {
			i++
		}
		key := text[kStart:i]
		for i < n && (text[i] == ' ' || text[i] == '\t') {
			i++
		}
		if i >= n || text[i] != ':' {
			// Skip unrecognized token.
			for i < n && text[i] != ' ' && text[i] != '\t' && text[i] != '\n' && text[i] != '\r' {
				i++
			}
			continue
		}
		i++ // skip ':'
		for i < n && (text[i] == ' ' || text[i] == '\t') {
			i++
		}
		if i >= n {
			break
		}
		var val string
		quoted := false
		if text[i] == '"' {
			quoted = true
			start := i
			i++
			for i < n {
				if text[i] == '\\' && i+1 < n {
					i += 2
					continue
				}
				if text[i] == '"' {
					i++
					break
				}
				i++
			}
			rawVal := text[start:i]
			if unq, err := strconv.Unquote(rawVal); err == nil {
				val = unq
			} else {
				val = strings.Trim(rawVal, `"`)
			}
		} else if text[i] == '{' {
			depth := 0
			for i < n {
				if text[i] == '{' {
					depth++
				} else if text[i] == '}' {
					depth--
					if depth == 0 {
						i++
						break
					}
				}
				i++
			}
			continue
		} else {
			start := i
			for i < n && text[i] != ' ' && text[i] != '\t' && text[i] != '\n' && text[i] != '\r' {
				i++
			}
			val = text[start:i]
		}
		switch key {
		case "title":
			ann.Title = val
		case "archived":
			ann.Archived = (val == "true" || val == "1")
		case "pinned":
			ann.Pinned = (val == "true" || val == "1")
		case "starred":
			ann.Starred = (val == "true" || val == "1")
		case "tags":
			if quoted || val != "" {
				ann.Tags = append(ann.Tags, val)
			}
		}
	}
	return ann
}

func sqlQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func (a *AntigravityAdapter) querySummariesSQL(whereClause string, limit int) ([]agySummaryRow, error) {
	db := a.dbPath()
	if _, err := os.Stat(db); err != nil {
		return nil, err
	}
	q := `SELECT
		cs.conversation_id,
		cs.title,
		cs.preview,
		cs.step_count,
		cs.last_modified_time,
		cs.workspace_uris,
		cs.status,
		cs.project_id,
		cs.parent_conversation_id,
		cs.nesting_depth,
		cs.not_fully_idle,
		cs.killed,
		(SELECT COUNT(*) FROM conversation_summaries c2 WHERE c2.parent_conversation_id = cs.conversation_id) AS child_count
	FROM conversation_summaries cs`
	if whereClause != "" {
		q += " WHERE " + whereClause
	}
	q += " ORDER BY cs.last_modified_time DESC"
	if limit > 0 {
		q += fmt.Sprintf(" LIMIT %d", limit)
	}
	q += ";"

	cmd := exec.Command("sqlite3", "-readonly", "-json", db, q)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("sqlite3 query failed: %v (%s)", err, strings.TrimSpace(stderr.String()))
	}
	raw := strings.TrimSpace(stdout.String())
	if raw == "" {
		return []agySummaryRow{}, nil
	}
	var rows []agySummaryRow
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

func (a *AntigravityAdapter) rowToConversation(r agySummaryRow, metaDoc LocalMetaDoc) Conversation {
	workspaces := parseAgyWorkspaces(r.WorkspaceURIs)
	ann := a.readAnnotationPbtxt(r.ConversationID)
	title := strings.TrimSpace(ann.Title)
	if title == "" {
		title = strings.TrimSpace(r.Title)
	}
	if title == "" {
		title = strings.TrimSpace(r.Preview)
	}
	if title == "" {
		title = "(untitled)"
	}

	c := Conversation{
		ID:            r.ConversationID,
		Harness:       a.ID(),
		Title:         title,
		Preview:       strings.TrimSpace(r.Preview),
		Status:        normalizeAgyStatus(r.Status, r.NotFullyIdle),
		Open:          a.isConversationOpen(r.ConversationID),
		Workspaces:    workspaces,
		ProjectID:     r.ProjectID,
		ParentID:      r.ParentConversationID,
		NestingDepth:  r.NestingDepth,
		StepCount:     r.StepCount,
		UpdatedAt:     parseAgyTimestamp(r.LastModifiedTime),
		Pinned:        ann.Pinned,
		Archived:      ann.Archived,
		Starred:       ann.Starred,
		Tags:          ann.Tags,
		SubagentCount: r.ChildCount,
	}

	if byConv, ok := metaDoc.Items[a.ID()]; ok {
		if entry, ok := byConv[c.ID]; ok {
			applyLocalMeta(&c, entry)
		}
	}

	// Quick artifact count check (top-level non-dot files in brain/<id>/)
	if entries, err := os.ReadDir(a.brainDir(c.ID)); err == nil {
		cnt := 0
		for _, e := range entries {
			name := e.Name()
			if e.IsDir() || strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".metadata.json") {
				continue
			}
			cnt++
		}
		c.ArtifactCount = cnt
		c.HasArtifacts = cnt > 0
	}

	return c
}

func (a *AntigravityAdapter) conversationsDir() string {
	return filepath.Join(a.CLIDir, "conversations")
}

// existingConversationDiskSize returns (exists, sizeBytes) for the real resumable
// conversation DB file in ~/.gemini/antigravity-cli/conversations/<id>.db.
func (a *AntigravityAdapter) existingConversationDiskSize(convID string) (bool, int64) {
	dir := a.conversationsDir()
	// If conversations/ directory doesn't exist at all (e.g. unit tests without DB files), don't drop rows.
	if _, err := os.Stat(dir); err != nil {
		return true, 0
	}
	for _, ext := range []string{".db", ".pb"} {
		if fi, err := os.Stat(filepath.Join(dir, convID+ext)); err == nil && !fi.IsDir() {
			return true, fi.Size()
		}
	}
	return false, 0
}

func matchesFolders(workspaces []string, folders []string) bool {
	if len(folders) == 0 {
		return true
	}
	if len(workspaces) == 0 {
		return false
	}
	h := normPath(homeDir())
	for _, f := range folders {
		nf := normPath(f)
		if nf == "" {
			continue
		}
		for _, ws := range workspaces {
			nws := normPath(ws)
			if nws == "" {
				continue
			}
			if nf == h {
				// Home space (~) matches only chats started directly in ~, never sub-projects under ~/Code/...
				if nws == nf {
					return true
				}
			} else if nws == nf || strings.HasPrefix(nws, nf+"/") {
				// Project/folder matches exact folder or subfolders inside it, never parent (~)
				return true
			}
		}
	}
	return false
}

func (a *AntigravityAdapter) ListConversations(filter ConvFilter) ([]Conversation, error) {
	var conds []string
	if filter.ParentID != "" {
		conds = append(conds, "cs.parent_conversation_id = "+sqlQuote(filter.ParentID))
	} else if !filter.IncludeChildren {
		conds = append(conds, "(cs.parent_conversation_id = '' OR cs.parent_conversation_id IS NULL)")
	}
	if q := strings.TrimSpace(filter.Query); q != "" {
		// Use FTS5 search if available, falling back to title/preview LIKE
		like := sqlQuote("%" + q + "%")
		ftsQ := sqlQuote(strings.ReplaceAll(q, `"`, `""`))
		conds = append(conds, fmt.Sprintf(
			"(cs.title LIKE %s OR cs.preview LIKE %s OR cs.conversation_id IN (SELECT conversation_id FROM conversations_fts WHERE conversations_fts MATCH %s))",
			like, like, ftsQ,
		))
	}

	// Fetch a slightly larger window from SQLite so post-filters (folder, archived) still hit Limit.
	sqlLimit := 200
	if filter.Limit > 0 && filter.Limit*4 > sqlLimit {
		sqlLimit = filter.Limit * 4
	}
	rows, err := a.querySummariesSQL(strings.Join(conds, " AND "), sqlLimit)
	if err != nil {
		// Graceful fallback if sqlite3 is missing or DB unreadable
		return a.listConversationsCLI(filter)
	}

	folders := append([]string{}, filter.Folders...)
	if filter.Folder != "" {
		folders = append(folders, filter.Folder)
	}

	metaDoc := a.Meta.Load()
	out := make([]Conversation, 0, len(rows))
	for _, r := range rows {
		// Skip stale/pruned summary rows whose actual conversation .db no longer exists on disk.
		exists, diskBytes := a.existingConversationDiskSize(r.ConversationID)
		if !exists {
			continue
		}
		// Skip empty/aborted 0-step untitled sessions.
		if r.StepCount == 0 && strings.TrimSpace(r.Title) == "" {
			continue
		}
		c := a.rowToConversation(r, metaDoc)
		c.DiskBytes = diskBytes
		if !filter.IncludeArchived && c.Archived {
			continue
		}
		if !matchesFolders(c.Workspaces, folders) {
			continue
		}
		out = append(out, c)
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Pinned != out[j].Pinned {
			return out[i].Pinned
		}
		return out[i].UpdatedAt > out[j].UpdatedAt
	})

	if filter.Limit > 0 && len(out) > filter.Limit {
		out = out[:filter.Limit]
	}
	return out, nil
}

// Fallback parser using `agy conversations list` if sqlite3 is unavailable.
func (a *AntigravityAdapter) listConversationsCLI(filter ConvFilter) ([]Conversation, error) {
	out, err := runQuickCmd(8*time.Second, a.bin(), "conversations", "list")
	if err != nil {
		return nil, err
	}
	metaDoc := a.Meta.Load()
	var convs []Conversation
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 6 || len(fields[0]) != 36 || strings.Count(fields[0], "-") != 4 {
			continue
		}
		id := fields[0]
		status := strings.ToLower(fields[5])
		if status == "active" {
			status = "running"
		}
		title := "(untitled)"
		if len(fields) > 6 {
			title = strings.Join(fields[6:], " ")
		}
		c := Conversation{
			ID:         id,
			Harness:    a.ID(),
			Title:      title,
			Status:     status,
			Workspaces: []string{},
			UpdatedAt:  fields[3] + " " + fields[4],
		}
		if byConv, ok := metaDoc.Items[a.ID()]; ok {
			if e, ok := byConv[id]; ok {
				applyLocalMeta(&c, e)
			}
		}
		if !filter.IncludeArchived && c.Archived {
			continue
		}
		convs = append(convs, c)
	}
	if filter.Limit > 0 && len(convs) > filter.Limit {
		convs = convs[:filter.Limit]
	}
	return convs, nil
}

func (a *AntigravityAdapter) GetConversation(id string) (*Conversation, error) {
	rows, err := a.querySummariesSQL("cs.conversation_id = "+sqlQuote(id), 1)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("conversation not found: %s", id)
	}
	c := a.rowToConversation(rows[0], a.Meta.Load())
	return &c, nil
}

func (a *AntigravityAdapter) callConversationService(method string, payload map[string]any) error {
	addr := strings.TrimSpace(os.Getenv("ANTIGRAVITY_LS_ADDRESS"))
	csrf := strings.TrimSpace(os.Getenv("ANTIGRAVITY_CSRF_TOKEN"))
	if addr == "" || csrf == "" {
		return fmt.Errorf("no live language server env")
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	url := fmt.Sprintf("http://%s/product.v1.ConversationService/%s", addr, method)
	req, err := http.NewRequest("POST", url, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Connect-Protocol-Version", "1")
	req.Header.Set("x-antigravity-csrf-token", csrf)
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("ConversationService %s returned HTTP %d", method, resp.StatusCode)
	}
	return nil
}

func (a *AntigravityAdapter) UpdateConversation(id string, patch ConvPatch) (*Conversation, error) {
	if strings.TrimSpace(id) == "" {
		return nil, fmt.Errorf("conversation ID is required")
	}
	// Best-effort live sync to ConversationService if running inside an agy subshell
	ann := map[string]any{}
	if patch.Title != nil {
		ann["title"] = *patch.Title
	}
	if patch.Pinned != nil {
		ann["pinned"] = *patch.Pinned
	}
	if patch.Archived != nil {
		ann["archived"] = *patch.Archived
	}
	if patch.Starred != nil {
		ann["starred"] = *patch.Starred
	}
	if len(patch.Tags) > 0 {
		ann["tags"] = patch.Tags
	}
	if len(ann) > 0 {
		_ = a.callConversationService("UpdateConversation", map[string]any{
			"conversationId": id,
			"annotations":    ann,
		})
	}
	// Always persist to local overlay so Herdr mods see updates immediately
	if err := a.Meta.Patch(a.ID(), id, patch); err != nil {
		return nil, err
	}
	conv, err := a.GetConversation(id)
	if err != nil {
		// Return synthetic updated conversation if DB wasn't present
		c := &Conversation{ID: id, Harness: a.ID()}
		if e, ok := a.Meta.Get(a.ID(), id); ok {
			applyLocalMeta(c, e)
		}
		return c, nil
	}
	return conv, nil
}

func (a *AntigravityAdapter) DeleteConversation(id string) error {
	if strings.TrimSpace(id) == "" {
		return fmt.Errorf("conversation ID is required")
	}
	if a.isConversationOpen(id) {
		return fmt.Errorf("conversation is currently open — close its tab first before deleting")
	}
	if err := a.callConversationService("DeleteConversation", map[string]any{"conversationId": id}); err == nil {
		_ = a.Meta.Delete(a.ID(), id)
		return nil
	}
	// Sanctioned CLI fallback outside LS environment
	out, err := runQuickCmd(15*time.Second, a.bin(), "conversations", "clean", "-y", id)
	if err != nil {
		return fmt.Errorf("failed to delete conversation %s: %v (%s)", id, err, strings.TrimSpace(out))
	}
	// Verify the conversation file was actually removed (agy skips active/open conversations)
	if stillExists, _ := a.existingConversationDiskSize(id); stillExists {
		msg := strings.TrimSpace(out)
		if strings.Contains(strings.ToLower(msg), "active") || msg == "" {
			return fmt.Errorf("conversation is currently active — close its tab first before deleting")
		}
		return fmt.Errorf("could not delete conversation: %s", msg)
	}
	_ = a.Meta.Delete(a.ID(), id)
	return nil
}
