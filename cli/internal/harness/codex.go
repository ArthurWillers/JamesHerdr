package harness

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// CodexAdapter implements Adapter for Muse (`codex`).
// Local stores: ~/.codex/config.toml (model/approval/sandbox/MCP),
// ~/.codex/models_cache.json, ~/.codex/sessions/<Y>/<M>/<D>/rollout-*.jsonl.
type CodexAdapter struct {
	CodexDir string // default: ~/.codex
	Meta     *MetaStore
	BinPath  string
}

func NewCodexAdapter() *CodexAdapter {
	h := homeDir()
	return &CodexAdapter{
		CodexDir: filepath.Join(h, ".codex"),
		Meta:     DefaultMetaStore(),
	}
}

func (a *CodexAdapter) ID() string { return "codex" }

func (a *CodexAdapter) Detect() (bool, string, string) {
	if a.BinPath != "" {
		return true, a.BinPath, ""
	}
	ok, p := DetectRealBinary("codex", "codex")
	if !ok {
		return false, "", ""
	}
	return true, p, ""
}

func (a *CodexAdapter) bin() string {
	if a.BinPath != "" {
		return a.BinPath
	}
	if ok, p, _ := a.Detect(); ok && p != "" {
		return p
	}
	return "codex"
}

func (a *CodexAdapter) Info() HarnessInfo {
	installed, binPath, ver := a.Detect()
	return HarnessInfo{
		ID: a.ID(), Name: "Codex", Binary: "codex", BinPath: binPath,
		Installed: installed, Version: ver,
		Capabilities: Capabilities{
			Conversations: true, ConversationSearch: true,
			Skills: true, Rules: true, MCP: true, Policies: true, Models: true, Usage: true,
		},
	}
}

func (a *CodexAdapter) configPath() string { return filepath.Join(a.CodexDir, "config.toml") }

// --- minimal TOML helpers (top-level keys + named sections) ---

var tomlKeyValueRe = regexp.MustCompile(`^\s*([A-Za-z0-9_-]+)\s*=\s*(.+?)\s*$`)

func tomlStringValue(raw string) string {
	raw = strings.TrimSpace(raw)
	if len(raw) >= 2 && raw[0] == '"' {
		if s, err := strconv.Unquote(raw); err == nil {
			return s
		}
	}
	if len(raw) >= 2 && raw[0] == '\'' {
		return raw[1 : len(raw)-1]
	}
	return raw
}

func (a *CodexAdapter) tomlTopValues() map[string]string {
	raw, err := os.ReadFile(a.configPath())
	if err != nil {
		return map[string]string{}
	}
	out := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") {
			break
		}
		if m := tomlKeyValueRe.FindStringSubmatch(line); m != nil {
			out[m[1]] = tomlStringValue(m[2])
		}
	}
	return out
}

func (a *CodexAdapter) tomlSetTop(key, value string) error {
	raw, _ := os.ReadFile(a.configPath())
	lines := strings.Split(string(raw), "\n")
	replaced := false
	for i, line := range lines {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "[") {
			break
		}
		if m := tomlKeyValueRe.FindStringSubmatch(line); m != nil && m[1] == key {
			lines[i] = fmt.Sprintf("%s = %q", key, value)
			replaced = true
			break
		}
	}
	if !replaced {
		// Insert before the first section header (or at EOF).
		idx := len(lines)
		for i, line := range lines {
			if strings.HasPrefix(strings.TrimSpace(line), "[") {
				idx = i
				break
			}
		}
		newLine := fmt.Sprintf("%s = %q", key, value)
		lines = append(lines[:idx], append([]string{newLine}, lines[idx:]...)...)
	}
	return writeAtomic(a.configPath(), []byte(strings.Join(lines, "\n")))
}

func (a *CodexAdapter) ListModels(bool) ([]ModelInfo, error) {
	top := a.tomlTopValues()
	def := top["model"]
	var models []ModelInfo
	seen := map[string]bool{}
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		models = append(models, ModelInfo{ID: id, Label: id, Harness: a.ID(), Default: def != "" && strings.EqualFold(id, def)})
	}
	add(def)
	if raw, err := os.ReadFile(filepath.Join(a.CodexDir, "models_cache.json")); err == nil {
		var cache struct {
			Models []struct {
				Slug string `json:"slug"`
			} `json:"models"`
		}
		if json.Unmarshal(raw, &cache) == nil {
			for _, m := range cache.Models {
				add(m.Slug)
			}
		}
	}
	if models == nil {
		models = []ModelInfo{}
	}
	return models, nil
}

func (a *CodexAdapter) BuildLaunch(req LaunchRequest) (LaunchSpec, error) {
	argv := []string{a.bin()}
	if req.Model != "" {
		argv = append(argv, "-m", req.Model)
	}
	return LaunchSpec{Harness: a.ID(), Argv: argv, Cwd: normPath(req.Cwd), PromptArg: req.Prompt}, nil
}

func (a *CodexAdapter) BuildResume(convID string, req LaunchRequest) (LaunchSpec, error) {
	if strings.TrimSpace(convID) == "" {
		return LaunchSpec{}, fmt.Errorf("conversation ID is required")
	}
	argv := []string{a.bin(), "resume", convID}
	if req.Model != "" {
		argv = append(argv, "-m", req.Model)
	}
	cwd := normPath(req.Cwd)
	if cwd == "" {
		if conv, err := a.GetConversation(convID); err == nil && conv != nil && len(conv.Workspaces) > 0 {
			cwd = conv.Workspaces[0]
		}
	}
	return LaunchSpec{Harness: a.ID(), Argv: argv, Cwd: cwd, PromptArg: req.Prompt}, nil
}

// --- Conversations: ~/.codex/sessions/<Y>/<M>/<D>/rollout-*.jsonl ---

func (a *CodexAdapter) sessionsDir() string { return filepath.Join(a.CodexDir, "sessions") }

func (a *CodexAdapter) sessionFiles() []string {
	type sessionFile struct {
		path string
		mod  time.Time
	}
	var found []sessionFile
	_ = filepath.WalkDir(a.sessionsDir(), func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasPrefix(d.Name(), "rollout-") || !strings.HasSuffix(d.Name(), ".jsonl") {
			return nil
		}
		var mod time.Time
		if info, ierr := d.Info(); ierr == nil {
			mod = info.ModTime()
		}
		found = append(found, sessionFile{path: path, mod: mod})
		return nil
	})
	// One stat per file (from the directory entry) instead of one per sort comparison.
	sort.Slice(found, func(i, j int) bool {
		if found[i].mod.Equal(found[j].mod) {
			return found[i].path < found[j].path
		}
		return found[i].mod.After(found[j].mod)
	})
	if len(found) > 300 {
		found = found[:300]
	}
	files := make([]string, len(found))
	for i, f := range found {
		files[i] = f.path
	}
	return files
}

func codexContentText(v any) string {
	switch c := v.(type) {
	case string:
		return c
	case []any:
		var parts []string
		for _, item := range c {
			if m, ok := item.(map[string]any); ok {
				if t, ok := m["text"].(string); ok && t != "" {
					parts = append(parts, t)
				}
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

func parseCodexRollout(path string) *Conversation {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	conv := &Conversation{Harness: "codex", Status: "idle"}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	lines := 0
	for sc.Scan() {
		lines++
		// Bound the scan: a session that begins with long tool output should not
		// make listing read the whole file.
		if lines > 1500 {
			break
		}
		if lines > 120 && conv.ID != "" && conv.Preview != "" {
			break
		}
		var rec map[string]any
		if json.Unmarshal(sc.Bytes(), &rec) != nil {
			continue
		}
		payload, _ := rec["payload"].(map[string]any)
		if payload == nil {
			continue
		}
		switch rec["type"] {
		case "session_meta":
			if id, ok := payload["id"].(string); ok {
				conv.ID = id
			}
			if cwd, ok := payload["cwd"].(string); ok && cwd != "" {
				conv.Workspaces = []string{cwd}
			}
			if ts, ok := payload["timestamp"].(string); ok {
				conv.UpdatedAt = ts
			}
		case "response_item":
			if payload["type"] == "message" && payload["role"] == "user" && conv.Preview == "" {
				txt := strings.TrimSpace(codexContentText(payload["content"]))
				// Skip injected environment/context preambles.
				if txt != "" && !strings.HasPrefix(txt, "<") && !strings.HasPrefix(txt, "# AGENTS") {
					conv.Preview = truncateRunes(txt, 200)
				}
			}
		}
	}
	// The file mtime tracks the last turn; the session_meta timestamp only marks
	// creation, which would sort long-running sessions below newer short ones.
	if fi, err := os.Stat(path); err == nil {
		conv.UpdatedAt = fi.ModTime().Format(time.RFC3339)
	} else if conv.UpdatedAt != "" {
		if t, err := time.Parse(time.RFC3339Nano, conv.UpdatedAt); err == nil {
			conv.UpdatedAt = t.Format(time.RFC3339)
		}
	}
	conv.Title = truncateRunes(conv.Preview, 60)
	return conv
}

func (a *CodexAdapter) metaStore() *MetaStore {
	if a.Meta != nil {
		return a.Meta
	}
	return DefaultMetaStore()
}

// filterCodexConvs mirrors Claude's filter logic with codex meta store.
func (a *CodexAdapter) filterConvs(convs []Conversation, filter ConvFilter) []Conversation {
	store := a.metaStore()
	entries := store.All(a.ID())
	q := strings.ToLower(strings.TrimSpace(filter.Query))
	var out []Conversation
	for i := range convs {
		c := convs[i]
		if e, ok := entries[c.ID]; ok {
			applyLocalMeta(&c, e)
			if !filter.IncludeArchived && e.Archived != nil && *e.Archived {
				continue
			}
		}
		if filter.Folder != "" && len(c.Workspaces) > 0 {
			f := normPath(filter.Folder)
			if c.Workspaces[0] != f && !strings.HasPrefix(c.Workspaces[0], f+"/") {
				continue
			}
		}
		if len(filter.Folders) > 0 && len(c.Workspaces) > 0 {
			match := false
			for _, folder := range filter.Folders {
				f := normPath(folder)
				if c.Workspaces[0] == f || strings.HasPrefix(c.Workspaces[0], f+"/") {
					match = true
					break
				}
			}
			if !match {
				continue
			}
		}
		if q != "" && !strings.Contains(strings.ToLower(c.Title), q) && !strings.Contains(strings.ToLower(c.Preview), q) {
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
	if out == nil {
		out = []Conversation{}
	}
	return out
}

func (a *CodexAdapter) ListConversations(filter ConvFilter) ([]Conversation, error) {
	if filter.ParentID != "" {
		return []Conversation{}, nil
	}
	var convs []Conversation
	files := a.sessionFiles()
	// A plain list only needs the newest window; parsing every rollout on each
	// sidebar poll is wasteful. Pinned sessions can live outside that window, so
	// fall back to a full scan when any exist or a query needs all titles.
	maxParse := len(files)
	if filter.Limit > 0 && strings.TrimSpace(filter.Query) == "" && !a.metaStore().HasPinned(a.ID()) {
		if n := filter.Limit*3 + 20; n < maxParse {
			maxParse = n
		}
	}
	for _, path := range files[:maxParse] {
		if c := parseCodexRollout(path); c != nil && c.ID != "" {
			convs = append(convs, *c)
		}
	}
	return a.filterConvs(convs, filter), nil
}

func (a *CodexAdapter) findSessionFile(id string) string {
	for _, path := range a.sessionFiles() {
		if strings.Contains(filepath.Base(path), id) {
			return path
		}
	}
	return ""
}

func (a *CodexAdapter) GetConversation(id string) (*Conversation, error) {
	path := a.findSessionFile(id)
	if path == "" {
		return nil, fmt.Errorf("Codex session not found: %s", id)
	}
	conv := parseCodexRollout(path)
	if conv == nil || conv.ID == "" {
		return nil, fmt.Errorf("Codex session not found: %s", id)
	}
	if e, ok := a.metaStore().Get(a.ID(), conv.ID); ok {
		applyLocalMeta(conv, e)
	}
	return conv, nil
}

func (a *CodexAdapter) UpdateConversation(id string, patch ConvPatch) (*Conversation, error) {
	if err := a.metaStore().Patch(a.ID(), id, patch); err != nil {
		return nil, err
	}
	return a.GetConversation(id)
}

func (a *CodexAdapter) DeleteConversation(id string) error {
	path := a.findSessionFile(id)
	if path == "" {
		return fmt.Errorf("Codex session not found: %s", id)
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	return a.metaStore().Delete(a.ID(), id)
}

// --- MCP: [mcp_servers.<name>] sections in config.toml ---

var tomlSectionRe = regexp.MustCompile(`^\s*\[\s*([^\]]+)\]\s*$`)

func parseCodexMCPServers(raw string) []MCPServer {
	var out []MCPServer
	var cur *MCPServer
	flush := func() {
		if cur != nil {
			out = append(out, *cur)
			cur = nil
		}
	}
	for _, line := range strings.Split(raw, "\n") {
		if m := tomlSectionRe.FindStringSubmatch(line); m != nil {
			flush()
			parts := strings.Split(strings.TrimSpace(m[1]), ".")
			if len(parts) == 2 && parts[0] == "mcp_servers" {
				name := strings.Trim(parts[1], `"'`)
				cur = &MCPServer{Name: name, Harness: "codex", Type: "stdio", Enabled: true}
			}
			continue
		}
		if cur == nil {
			continue
		}
		kv := tomlKeyValueRe.FindStringSubmatch(line)
		if kv == nil {
			continue
		}
		key, val := kv[1], strings.TrimSpace(kv[2])
		switch key {
		case "command":
			cur.Command = tomlStringValue(val)
		case "url":
			cur.URL = tomlStringValue(val)
			cur.Type = "http"
		case "enabled":
			if val == "false" {
				cur.Enabled = false
			}
		case "args":
			// ["a", "b"] — extract quoted strings.
			for _, q := range regexp.MustCompile(`"([^"]*)"`).FindAllStringSubmatch(val, -1) {
				cur.Args = append(cur.Args, q[1])
			}
		}
	}
	flush()
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (a *CodexAdapter) ListMCP() ([]MCPServer, error) {
	raw, err := os.ReadFile(a.configPath())
	if err != nil {
		return []MCPServer{}, nil
	}
	out := parseCodexMCPServers(string(raw))
	for i := range out {
		out[i].Source = a.configPath()
	}
	if out == nil {
		out = []MCPServer{}
	}
	return out, nil
}

func (a *CodexAdapter) SetMCPEnabled(name string, enabled bool) error {
	raw, err := os.ReadFile(a.configPath())
	if err != nil {
		return err
	}
	lines := strings.Split(string(raw), "\n")
	section := fmt.Sprintf("mcp_servers.%s", name)
	inSection := false
	found := false
	for i, line := range lines {
		if m := tomlSectionRe.FindStringSubmatch(line); m != nil {
			inSection = strings.TrimSpace(m[1]) == section
			continue
		}
		if inSection {
			if kv := tomlKeyValueRe.FindStringSubmatch(line); kv != nil && kv[1] == "enabled" {
				lines[i] = fmt.Sprintf("enabled = %v", enabled)
				found = true
				break
			}
		}
	}
	if !found {
		// Insert enabled right after the section header.
		for i, line := range lines {
			if m := tomlSectionRe.FindStringSubmatch(line); m != nil && strings.TrimSpace(m[1]) == section {
				lines = append(lines[:i+1], append([]string{fmt.Sprintf("enabled = %v", enabled)}, lines[i+1:]...)...)
				found = true
				break
			}
		}
	}
	if !found {
		return fmt.Errorf("MCP server not found: %s", name)
	}
	return writeAtomic(a.configPath(), []byte(strings.Join(lines, "\n")))
}

// --- Skills / rules ---

func (a *CodexAdapter) ListSkills(cwd string) ([]Skill, error) {
	var dirs []skillDirSpec
	for i, dir := range ancestorDirs(cwd) {
		dirs = append(dirs, skillDirSpec{filepath.Join(dir, ".agents", "skills"), "workspace", dir, 10 + i})
	}
	dirs = append(dirs,
		skillDirSpec{filepath.Join(a.CodexDir, "skills"), "global", "global", 30},
		skillDirSpec{filepath.Join(homeDir(), ".agents", "skills"), "global", "shared-agents", 35},
	)
	return scanSkillDirs(a.ID(), dirs), nil
}

func (a *CodexAdapter) ListRules(cwd string) ([]Rule, error) {
	var files []ruleFileSpec
	for i, dir := range ancestorDirs(cwd) {
		files = append(files, ruleFileSpec{filepath.Join(dir, "AGENTS.md"), "AGENTS.md", "workspace", 10 + i})
	}
	files = append(files,
		ruleFileSpec{filepath.Join(a.CodexDir, "AGENTS.md"), "AGENTS.md (global)", "global", 40},
		ruleFileSpec{filepath.Join(homeDir(), ".agents", "AGENTS.md"), "AGENTS.md (shared)", "global", 45},
	)
	return scanRuleFiles(a.ID(), files), nil
}

// --- Policy: approval_policy + sandbox_mode + model ---

func (a *CodexAdapter) GetPolicy() (*PolicyConfig, error) {
	top := a.tomlTopValues()
	pol := &PolicyConfig{
		Harness:      a.ID(),
		DefaultModel: top["model"],
		Raw: map[string]any{
			"approval_policy": top["approval_policy"],
			"sandbox_mode":    top["sandbox_mode"],
		},
	}
	switch top["approval_policy"] {
	case "never":
		pol.ToolPermission = "always-proceed"
		pol.PermissionPreset = "AGENT_PERMISSION_PRESET_AUTO"
	case "on-request", "on-failure", "untrusted":
		pol.ToolPermission = "ask"
	}
	if top["sandbox_mode"] == "read-only" {
		pol.PermissionPreset = "AGENT_PERMISSION_PRESET_PLAN"
		pol.ToolPermission = "plan"
	}
	if sm := top["sandbox_mode"]; sm != "" && sm != "danger-full-access" {
		pol.SandboxEnabled = true
	}
	return pol, nil
}

func (a *CodexAdapter) SetPolicy(key, value string) (*PolicyConfig, error) {
	k := strings.TrimSpace(key)
	v := strings.TrimSpace(value)
	switch k {
	case "defaultModel", "model":
		if err := a.tomlSetTop("model", v); err != nil {
			return nil, err
		}
	case "permissionPreset", "toolPermission":
		switch strings.ToUpper(v) {
		case "AGENT_PERMISSION_PRESET_AUTO", "ALWAYS-PROCEED", "AUTO", "NEVER":
			if err := a.tomlSetTop("approval_policy", "never"); err != nil {
				return nil, err
			}
		case "AGENT_PERMISSION_PRESET_PLAN", "PLAN", "PLAN ONLY", "READ-ONLY":
			if err := a.tomlSetTop("sandbox_mode", "read-only"); err != nil {
				return nil, err
			}
			if err := a.tomlSetTop("approval_policy", "on-request"); err != nil {
				return nil, err
			}
		case "AGENT_PERMISSION_PRESET_ASK", "ASK", "ON-REQUEST", "ON-FAILURE", "UNTRUSTED":
			ap := strings.ToLower(v)
			if strings.HasPrefix(ap, "agent_") || ap == "ask" {
				ap = "on-request"
			}
			if err := a.tomlSetTop("approval_policy", ap); err != nil {
				return nil, err
			}
		default:
			return nil, fmt.Errorf("unknown %s value: %s", k, v)
		}
	case "sandboxEnabled":
		mode := "danger-full-access"
		if v == "true" {
			mode = "workspace-write"
		}
		if err := a.tomlSetTop("sandbox_mode", mode); err != nil {
			return nil, err
		}
	default:
		return nil, ErrNotSupported
	}
	return a.GetPolicy()
}

func (a *CodexAdapter) ListArtifacts(string) ([]Artifact, error) { return nil, ErrNotSupported }
func (a *CodexAdapter) ReadArtifact(string, string) (*ArtifactContent, error) {
	return nil, ErrNotSupported
}
func (a *CodexAdapter) DeleteArtifact(string, string) error         { return ErrNotSupported }
func (a *CodexAdapter) ListSubagents(string) ([]SubagentRun, error) { return nil, ErrNotSupported }
func (a *CodexAdapter) ReadSubagentMessages(string, string) ([]SubagentMessage, error) {
	return nil, ErrNotSupported
}
func (a *CodexAdapter) ListFileTouches(string) ([]FileTouch, error)    { return nil, ErrNotSupported }
func (a *CodexAdapter) ListPlugins() ([]Plugin, error)                 { return nil, ErrNotSupported }
func (a *CodexAdapter) SetPluginEnabled(string, bool) error            { return ErrNotSupported }
