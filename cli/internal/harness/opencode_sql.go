package harness

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// OpenCode keeps its sessions in a local SQLite database. Reading it directly
// (like the Antigravity adapter does with its own DB) is far cheaper than
// spawning `opencode session list`, and it carries metadata the CLI does not
// print: model, token usage, cost, parent sessions and busy/idle timestamps.
// The CLI path stays as a fallback for older installs without the DB.

// openCodeSessionRow mirrors the `session_v2` columns we consume.
type openCodeSessionRow struct {
	ID              string          `json:"id"`
	Title           string          `json:"title"`
	Directory       string          `json:"directory"`
	ParentID        string          `json:"parentId"`
	Model           json.RawMessage `json:"model"`
	Agent           string          `json:"agent"`
	TokensInput     int64           `json:"tokensInput"`
	TokensOutput    int64           `json:"tokensOutput"`
	TokensReasoning int64           `json:"tokensReasoning"`
	TokensCacheRead int64           `json:"tokensCacheRead"`
	Cost            float64         `json:"cost"`
	TimeCreated     int64           `json:"timeCreated"`
	TimeUpdated     int64           `json:"timeUpdated"`
	TimeArchived    int64           `json:"timeArchived"`
	TimeBusy        int64           `json:"timeBusy"`
	TimeIdle        int64           `json:"timeIdle"`
	TimeCompacting  int64           `json:"timeCompacting"`
	IdleOutcome     string          `json:"idleOutcome"`
}

const openCodeSessionColumns = `id,
	COALESCE(title, '') AS title,
	directory,
	COALESCE(parent_id, '') AS parentId,
	COALESCE(model, '') AS model,
	COALESCE(agent, '') AS agent,
	COALESCE(tokens_input, 0) AS tokensInput,
	COALESCE(tokens_output, 0) AS tokensOutput,
	COALESCE(tokens_reasoning, 0) AS tokensReasoning,
	COALESCE(tokens_cache_read, 0) AS tokensCacheRead,
	COALESCE(cost, 0) AS cost,
	COALESCE(time_created, 0) AS timeCreated,
	COALESCE(time_updated, 0) AS timeUpdated,
	COALESCE(time_archived, 0) AS timeArchived,
	COALESCE(time_busy, 0) AS timeBusy,
	COALESCE(time_idle, 0) AS timeIdle,
	COALESCE(time_compacting, 0) AS timeCompacting,
	COALESCE(idle_outcome, '') AS idleOutcome`

// dbPath resolves the OpenCode SQLite database (XDG-aware).
func (a *OpenCodeAdapter) dbPath() string {
	if a.DBPath != "" {
		return a.DBPath
	}
	if x := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); x != "" {
		return filepath.Join(x, "opencode", "opencode.db")
	}
	return filepath.Join(homeDir(), ".local", "share", "opencode", "opencode.db")
}

// querySessionsSQL reads session rows, newest first. It returns an error when
// sqlite3 is missing or the database cannot be read, so callers can fall back
// to the CLI.
func (a *OpenCodeAdapter) querySessionsSQL(where string, limit int) ([]openCodeSessionRow, error) {
	db := a.dbPath()
	if _, err := os.Stat(db); err != nil {
		return nil, err
	}
	if _, err := exec.LookPath("sqlite3"); err != nil {
		return nil, err
	}
	q := "SELECT " + openCodeSessionColumns + " FROM session_v2"
	if where != "" {
		q += " WHERE " + where
	}
	q += " ORDER BY time_updated DESC"
	if limit > 0 {
		q += " LIMIT " + strconv.Itoa(limit)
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
		return []openCodeSessionRow{}, nil
	}
	var rows []openCodeSessionRow
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

// openCodeModelLabel renders the stored model JSON as `<id>-<variant>`, the
// shape the status bar already understands (it pretty-prints the trailing
// effort/variant token). The column is TEXT holding JSON, so sqlite3 -json
// returns it double-encoded: unwrap the string first.
func openCodeModelLabel(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if strings.TrimSpace(s) == "" {
			return ""
		}
		raw = json.RawMessage(strings.TrimSpace(s))
	}
	txt := strings.TrimSpace(string(raw))
	if !strings.HasPrefix(txt, "{") {
		return txt
	}
	var m struct {
		ID      string `json:"id"`
		Variant string `json:"variant"`
	}
	if json.Unmarshal(raw, &m) != nil || m.ID == "" {
		return ""
	}
	variant := strings.TrimSpace(m.Variant)
	if variant != "" && variant != "default" {
		return m.ID + "-" + variant
	}
	return m.ID
}

// status derives the normalized status from the busy/idle/outcome timestamps.
// A turn sets time_busy and clears time_idle; finishing sets time_idle. A
// session left busy for a long time is treated as idle (killed TUI).
func (r openCodeSessionRow) status() string {
	if r.TimeCompacting > 0 && r.TimeCompacting >= r.TimeBusy {
		return "running"
	}
	if r.TimeBusy > 0 && r.TimeBusy > r.TimeIdle {
		last := r.TimeBusy
		if r.TimeUpdated > last {
			last = r.TimeUpdated
		}
		if time.Since(time.UnixMilli(last)) < 30*time.Minute {
			return "running"
		}
		return "idle"
	}
	switch strings.ToLower(strings.TrimSpace(r.IdleOutcome)) {
	case "failed", "error":
		return "error"
	case "cancelled", "canceled", "interrupted":
		return "cancelling"
	}
	return "idle"
}

func openCodeTimeStr(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return time.UnixMilli(ms).Format(time.RFC3339)
}

func (r openCodeSessionRow) toConversation() Conversation {
	ws := []string{}
	if dir := normPath(r.Directory); dir != "" {
		ws = []string{dir}
	}
	title := strings.TrimSpace(r.Title)
	return Conversation{
		ID:         r.ID,
		Harness:    "opencode",
		Title:      title,
		Status:     r.status(),
		Workspaces: ws,
		ParentID:   r.ParentID,
		Model:      openCodeModelLabel(r.Model),
		UpdatedAt:  openCodeTimeStr(r.TimeUpdated),
		Archived:   r.TimeArchived > 0,
	}
}

// matchesFolders reports whether a session directory falls under one of the
// requested workspace folders (exact match or descendant).
func openCodeFolderMatch(dir string, folders []string) bool {
	dir = normPath(dir)
	if dir == "" || len(folders) == 0 {
		return true
	}
	for _, folder := range folders {
		f := normPath(folder)
		if f == "" {
			continue
		}
		if dir == f || strings.HasPrefix(dir, f+"/") {
			return true
		}
	}
	return false
}

// sortConversations orders pinned conversations first, then newest.
func sortConversations(convs []Conversation) {
	sort.SliceStable(convs, func(i, j int) bool {
		if convs[i].Pinned != convs[j].Pinned {
			return convs[i].Pinned
		}
		return convs[i].UpdatedAt > convs[j].UpdatedAt
	})
}

// listConversationsSQL is the fast path of ListConversations.
func (a *OpenCodeAdapter) listConversationsSQL(filter ConvFilter) ([]Conversation, error) {
	folders := filter.Folders
	if len(folders) == 0 && filter.Folder != "" {
		folders = []string{filter.Folder}
	}

	where := ""
	limit := 400
	if filter.ParentID != "" {
		where = "parent_id = " + sqlQuote(filter.ParentID)
		limit = 200
	} else if !filter.IncludeChildren {
		// Match the other adapters: the default conversation list contains
		// root sessions, while callers can opt into child sessions explicitly.
		where = "(parent_id IS NULL OR parent_id = '')"
	}
	if filter.Limit > 0 && filter.Limit*4 > limit {
		limit = filter.Limit * 4
	}
	rows, err := a.querySessionsSQL(where, limit)
	if err != nil {
		return nil, err
	}

	store := a.Meta
	if store == nil {
		store = DefaultMetaStore()
	}
	entries := store.All(a.ID())

	q := strings.ToLower(strings.TrimSpace(filter.Query))
	out := make([]Conversation, 0, len(rows))
	for _, row := range rows {
		c := row.toConversation()
		if filter.ParentID == "" && len(folders) > 0 && !openCodeFolderMatch(row.Directory, folders) {
			continue
		}
		if e, ok := entries[c.ID]; ok {
			applyLocalMeta(&c, e)
		}
		if !filter.IncludeArchived && c.Archived {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(c.Title), q) && !strings.Contains(strings.ToLower(c.Preview), q) {
			continue
		}
		out = append(out, c)
	}

	sortConversations(out)
	if filter.Limit > 0 && len(out) > filter.Limit {
		out = out[:filter.Limit]
	}
	return out, nil
}

// getStatusSQL builds the status bar snapshot from the database.
func (a *OpenCodeAdapter) getStatusSQL(filter StatusFilter) (*SessionStatus, error) {
	var row openCodeSessionRow
	found := false

	if filter.ConversationID != "" {
		rows, err := a.querySessionsSQL("id = "+sqlQuote(filter.ConversationID), 1)
		if err != nil {
			return nil, err
		}
		if len(rows) > 0 {
			row, found = rows[0], true
		}
	} else {
		folders := filter.Folders
		if len(folders) == 0 && filter.Folder != "" {
			folders = []string{filter.Folder}
		}
		rows, err := a.querySessionsSQL("time_archived IS NULL", 200)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			if len(folders) == 0 || openCodeFolderMatch(r.Directory, folders) {
				row, found = r, true
				break
			}
		}
	}
	if !found {
		return &SessionStatus{Harness: a.ID(), Status: "none"}, nil
	}

	st := &SessionStatus{
		Harness:           a.ID(),
		ConversationID:    row.ID,
		Title:             row.Title,
		Model:             openCodeModelLabel(row.Model),
		Status:            row.status(),
		InputTokens:       row.TokensInput,
		OutputTokens:      row.TokensOutput,
		CacheReadTokens:   row.TokensCacheRead,
		ContextUsedTokens: a.latestAssistantContextSQL(row.ID),
		UpdatedAt:         openCodeTimeStr(row.TimeUpdated),
	}
	finalizeContextUsage(st)

	// Child sessions are OpenCode subagent runs (task tool).
	if kids, err := a.querySessionsSQL("parent_id = "+sqlQuote(row.ID), 100); err == nil {
		st.TotalSubagents = len(kids)
		for _, k := range kids {
			if k.status() == "running" {
				st.ActiveSubagents++
			}
		}
	}
	return st, nil
}

// latestAssistantContextSQL reads the prompt context size (input + cache read +
// cache write) from the most recent assistant message with token metadata.
func (a *OpenCodeAdapter) latestAssistantContextSQL(sessionID string) int64 {
	if strings.TrimSpace(sessionID) == "" {
		return 0
	}
	db := a.dbPath()
	if _, err := os.Stat(db); err != nil {
		return 0
	}
	if _, err := exec.LookPath("sqlite3"); err != nil {
		return 0
	}
	q := "SELECT json_extract(data, '$.tokens') AS tokens FROM session_message " +
		"WHERE session_id = " + sqlQuote(sessionID) + " " +
		"AND type = 'assistant' " +
		"AND json_extract(data, '$.tokens') IS NOT NULL " +
		"ORDER BY seq DESC LIMIT 1;"
	cmd := exec.Command("sqlite3", "-readonly", "-json", db, q)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		return 0
	}
	raw := strings.TrimSpace(stdout.String())
	if raw == "" {
		return 0
	}
	var rows []struct {
		Tokens json.RawMessage `json:"tokens"`
	}
	if json.Unmarshal([]byte(raw), &rows) != nil || len(rows) == 0 {
		return 0
	}
	return parseOpenCodeContextTokens(rows[0].Tokens)
}

func parseOpenCodeContextTokens(raw json.RawMessage) int64 {
	if len(raw) == 0 {
		return 0
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		s = strings.TrimSpace(s)
		if s == "" {
			return 0
		}
		raw = json.RawMessage(s)
	}
	var tok struct {
		Input int64 `json:"input"`
		Cache struct {
			Read  int64 `json:"read"`
			Write int64 `json:"write"`
		} `json:"cache"`
	}
	if json.Unmarshal(raw, &tok) != nil {
		return 0
	}
	total := tok.Input + tok.Cache.Read + tok.Cache.Write
	if total < 0 {
		return 0
	}
	return total
}

// listSubagentsSQL maps child sessions to normalized subagent runs.
func (a *OpenCodeAdapter) listSubagentsSQL(convID string) ([]SubagentRun, error) {
	rows, err := a.querySessionsSQL("parent_id = "+sqlQuote(convID), 100)
	if err != nil {
		return nil, err
	}
	out := make([]SubagentRun, 0, len(rows))
	for _, r := range rows {
		status := r.status()
		switch status {
		case "running":
			status = "running"
		case "error":
			status = "error"
		default:
			status = "done"
		}
		started := openCodeTimeStr(r.TimeCreated)
		updated := openCodeTimeStr(r.TimeUpdated)
		duration := ""
		if r.TimeCreated > 0 && r.TimeUpdated > r.TimeCreated {
			duration = (time.Duration(r.TimeUpdated-r.TimeCreated) * time.Millisecond).String()
		}
		out = append(out, SubagentRun{
			ID:             r.ID,
			ConversationID: convID,
			ParentID:       r.ParentID,
			Harness:        a.ID(),
			Kind:           "subagent",
			Title:          strings.TrimSpace(r.Title),
			Status:         status,
			Model:          openCodeModelLabel(r.Model),
			StartedAt:      started,
			UpdatedAt:      updated,
			Duration:       duration,
		})
	}
	return out, nil
}
