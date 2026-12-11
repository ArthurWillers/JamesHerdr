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

// ClaudeAdapter implements Adapter for Claude Code (`claude`).
// Local stores used: ~/.claude/settings.json (model/permissions),
// ~/.claude.json (MCP servers), ~/.claude/projects/*/*.jsonl (transcripts).
type ClaudeAdapter struct {
	ClaudeDir  string // default: ~/.claude
	ClaudeJSON string // default: ~/.claude.json
	CacheDir   string
	Meta       *MetaStore
	BinPath    string
}

func NewClaudeAdapter() *ClaudeAdapter {
	h := homeDir()
	return &ClaudeAdapter{
		ClaudeDir:  filepath.Join(h, ".claude"),
		ClaudeJSON: filepath.Join(h, ".claude.json"),
		CacheDir:   jamesCacheDir(),
		Meta:       DefaultMetaStore(),
	}
}

func (a *ClaudeAdapter) ID() string { return "claude" }

func (a *ClaudeAdapter) Detect() (bool, string, string) {
	if a.BinPath != "" {
		return true, a.BinPath, ""
	}
	ok, p := DetectRealBinary("claude", "claude")
	if !ok {
		return false, "", ""
	}
	return true, p, ""
}

func (a *ClaudeAdapter) bin() string {
	if a.BinPath != "" {
		return a.BinPath
	}
	if ok, p, _ := a.Detect(); ok && p != "" {
		return p
	}
	return "claude"
}

func (a *ClaudeAdapter) Info() HarnessInfo {
	installed, binPath, ver := a.Detect()
	return HarnessInfo{
		ID: a.ID(), Name: "Claude Code", Binary: "claude", BinPath: binPath,
		Installed: installed, Version: ver,
		Capabilities: Capabilities{
			Conversations: true, ConversationSearch: true,
			Skills: true, Rules: true, MCP: true, Policies: true, Models: true, Usage: true,
		},
	}
}

func (a *ClaudeAdapter) settingsPath() string { return filepath.Join(a.ClaudeDir, "settings.json") }

func readJSONMapFile(path string) map[string]any {
	raw, err := os.ReadFile(path)
	if err != nil {
		return map[string]any{}
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return map[string]any{}
	}
	return m
}

func writeJSONMapFile(path string, m map[string]any) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(path, append(b, '\n'))
}

func (a *ClaudeAdapter) ListModels(bool) ([]ModelInfo, error) {
	settings := readJSONMapFile(a.settingsPath())
	def := strField(settings, "model")
	var models []ModelInfo
	seen := map[string]bool{}
	for _, id := range append([]string{def}, "sonnet", "haiku", "opus") {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		models = append(models, ModelInfo{
			ID: id, Label: id, Harness: a.ID(),
			Default: def != "" && strings.EqualFold(id, def),
		})
	}
	return models, nil
}

func (a *ClaudeAdapter) BuildLaunch(req LaunchRequest) (LaunchSpec, error) {
	argv := []string{a.bin()}
	if req.Model != "" {
		argv = append(argv, "--model", req.Model)
	}
	// PromptArg follows the stub convention: Herdr appends it as the
	// initial prompt task for claude (positional prompt is valid there).
	return LaunchSpec{Harness: a.ID(), Argv: argv, Cwd: normPath(req.Cwd), PromptArg: req.Prompt}, nil
}

func (a *ClaudeAdapter) BuildResume(convID string, req LaunchRequest) (LaunchSpec, error) {
	if strings.TrimSpace(convID) == "" {
		return LaunchSpec{}, fmt.Errorf("conversation ID is required")
	}
	argv := []string{a.bin(), "--resume", convID}
	if req.Model != "" {
		argv = append(argv, "--model", req.Model)
	}
	cwd := normPath(req.Cwd)
	if cwd == "" {
		if conv, err := a.GetConversation(convID); err == nil && conv != nil && len(conv.Workspaces) > 0 {
			cwd = conv.Workspaces[0]
		}
	}
	return LaunchSpec{Harness: a.ID(), Argv: argv, Cwd: cwd, PromptArg: req.Prompt}, nil
}

// --- Conversations: ~/.claude/projects/<slug>/<sessionId>.jsonl ---

func claudeContentText(v any) string {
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

func (a *ClaudeAdapter) projectsDir() string { return filepath.Join(a.ClaudeDir, "projects") }

func (a *ClaudeAdapter) sessionFiles() []string {
	type sessionFile struct {
		path string
		mod  time.Time
	}
	var found []sessionFile
	entries, err := os.ReadDir(a.projectsDir())
	if err != nil {
		return nil
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		sub, err := os.ReadDir(filepath.Join(a.projectsDir(), e.Name()))
		if err != nil {
			continue
		}
		for _, f := range sub {
			if f.IsDir() || !strings.HasSuffix(f.Name(), ".jsonl") {
				continue
			}
			var mod time.Time
			if info, ierr := f.Info(); ierr == nil {
				mod = info.ModTime()
			}
			found = append(found, sessionFile{
				path: filepath.Join(a.projectsDir(), e.Name(), f.Name()),
				mod:  mod,
			})
		}
	}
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

func parseClaudeTranscript(path string) *Conversation {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	conv := &Conversation{
		Harness: "claude", Status: "idle",
		ID: strings.TrimSuffix(filepath.Base(path), ".jsonl"),
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	var updatedMs int64
	lines := 0
	for sc.Scan() {
		lines++
		if lines > 1500 {
			break
		}
		if lines > 400 && conv.Preview != "" {
			break
		}
		var rec map[string]any
		if json.Unmarshal(sc.Bytes(), &rec) != nil {
			continue
		}
		if sid, ok := rec["sessionId"].(string); ok && sid != "" {
			conv.ID = sid
		}
		if cwd, ok := rec["cwd"].(string); ok && cwd != "" && len(conv.Workspaces) == 0 {
			conv.Workspaces = []string{cwd}
		}
		if ts, ok := rec["timestamp"].(string); ok {
			if t, err := time.Parse(time.RFC3339Nano, ts); err == nil && t.UnixMilli() > updatedMs {
				updatedMs = t.UnixMilli()
			}
		}
		switch rec["type"] {
		case "custom-title":
			if t, ok := rec["customTitle"].(string); ok && t != "" {
				conv.Title = t
			}
		case "ai-title":
			if conv.Title == "" {
				if t, ok := rec["aiTitle"].(string); ok {
					conv.Title = t
				}
			}
		case "user":
			if conv.Preview == "" {
				if msg, ok := rec["message"].(map[string]any); ok {
					if txt := strings.TrimSpace(claudeContentText(msg["content"])); txt != "" && !strings.HasPrefix(txt, "<") {
						conv.Preview = truncateRunes(txt, 200)
					}
				}
			}
		}
		if m, ok := rec["message"].(map[string]any); ok {
			if model, ok := m["model"].(string); ok && model != "" && conv.Model == "" {
				conv.Model = model
			}
		}
	}
	if updatedMs > 0 {
		conv.UpdatedAt = time.UnixMilli(updatedMs).Format(time.RFC3339)
	} else if fi, err := os.Stat(path); err == nil {
		conv.UpdatedAt = fi.ModTime().Format(time.RFC3339)
	}
	if conv.Title == "" {
		conv.Title = truncateRunes(conv.Preview, 60)
	}
	return conv
}

func (a *ClaudeAdapter) metaStore() *MetaStore {
	if a.Meta != nil {
		return a.Meta
	}
	return DefaultMetaStore()
}

func (a *ClaudeAdapter) filterConvs(convs []Conversation, filter ConvFilter) []Conversation {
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
			ws := c.Workspaces[0]
			if ws != f && !strings.HasPrefix(ws, f+"/") {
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

func (a *ClaudeAdapter) ListConversations(filter ConvFilter) ([]Conversation, error) {
	if filter.ParentID != "" {
		return []Conversation{}, nil
	}
	var convs []Conversation
	files := a.sessionFiles()
	// See CodexAdapter.ListConversations: a plain list only needs the newest
	// window, but pinned sessions (and search) require the full scan.
	maxParse := len(files)
	if filter.Limit > 0 && strings.TrimSpace(filter.Query) == "" && !a.metaStore().HasPinned(a.ID()) {
		if n := filter.Limit*3 + 20; n < maxParse {
			maxParse = n
		}
	}
	for _, path := range files[:maxParse] {
		if c := parseClaudeTranscript(path); c != nil && c.ID != "" {
			convs = append(convs, *c)
		}
	}
	return a.filterConvs(convs, filter), nil
}

func (a *ClaudeAdapter) findSessionFile(id string) string {
	for _, path := range a.sessionFiles() {
		if strings.TrimSuffix(filepath.Base(path), ".jsonl") == id {
			return path
		}
	}
	return ""
}

func (a *ClaudeAdapter) GetConversation(id string) (*Conversation, error) {
	path := a.findSessionFile(id)
	if path == "" {
		return nil, fmt.Errorf("Claude session not found: %s", id)
	}
	conv := parseClaudeTranscript(path)
	if conv == nil {
		return nil, fmt.Errorf("Claude session not found: %s", id)
	}
	if e, ok := a.metaStore().Get(a.ID(), conv.ID); ok {
		applyLocalMeta(conv, e)
	}
	return conv, nil
}

func (a *ClaudeAdapter) UpdateConversation(id string, patch ConvPatch) (*Conversation, error) {
	if err := a.metaStore().Patch(a.ID(), id, patch); err != nil {
		return nil, err
	}
	return a.GetConversation(id)
}

func (a *ClaudeAdapter) DeleteConversation(id string) error {
	path := a.findSessionFile(id)
	if path == "" {
		return fmt.Errorf("Claude session not found: %s", id)
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	return a.metaStore().Delete(a.ID(), id)
}

// --- MCP: ~/.claude.json mcpServers (+ per-project) ---

func claudeMCPEntry(harness, name, source string, v any) (MCPServer, bool) {
	srv, ok := v.(map[string]any)
	if !ok {
		return MCPServer{}, false
	}
	entry := MCPServer{Name: name, Harness: harness, Type: "stdio", Enabled: true, Source: source}
	if dis, ok := srv["disabled"].(bool); ok && dis {
		entry.Enabled = false
	}
	if u, ok := srv["url"].(string); ok && u != "" {
		entry.URL = u
		entry.Type = "http"
	}
	if t, ok := srv["type"].(string); ok && (strings.EqualFold(t, "http") || strings.EqualFold(t, "sse")) {
		entry.Type = "http"
	}
	if c, ok := srv["command"].(string); ok {
		entry.Command = c
	}
	entry.Args = toStringSlice(srv["args"])
	return entry, true
}

func (a *ClaudeAdapter) ListMCP() ([]MCPServer, error) {
	cfg := readJSONMapFile(a.ClaudeJSON)
	byName := map[string]*MCPServer{}
	add := func(servers any, source string) {
		m, ok := servers.(map[string]any)
		if !ok {
			return
		}
		for name, v := range m {
			if entry, ok := claudeMCPEntry(a.ID(), name, source, v); ok {
				e := entry
				byName[name] = &e
			}
		}
	}
	add(cfg["mcpServers"], a.ClaudeJSON)
	if projects, ok := cfg["projects"].(map[string]any); ok {
		for _, v := range projects {
			if pm, ok := v.(map[string]any); ok {
				add(pm["mcpServers"], a.ClaudeJSON+" (project)")
			}
		}
	}
	out := make([]MCPServer, 0, len(byName))
	for _, s := range byName {
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	if out == nil {
		out = []MCPServer{}
	}
	return out, nil
}

func (a *ClaudeAdapter) SetMCPEnabled(name string, enabled bool) error {
	cfg := readJSONMapFile(a.ClaudeJSON)
	servers, ok := cfg["mcpServers"].(map[string]any)
	if !ok {
		return fmt.Errorf("MCP server not found: %s", name)
	}
	srv, ok := servers[name].(map[string]any)
	if !ok {
		return fmt.Errorf("MCP server not found: %s", name)
	}
	srv["disabled"] = !enabled
	return writeJSONMapFile(a.ClaudeJSON, cfg)
}

// --- Skills / rules ---

func scanSkillDirs(harnessID string, dirs []skillDirSpec) []Skill {
	var all []Skill
	seen := map[string]bool{}
	for _, d := range dirs {
		entries, err := os.ReadDir(d.Path)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() && e.Type()&os.ModeSymlink == 0 {
				continue
			}
			skillMD := filepath.Join(d.Path, e.Name(), "SKILL.md")
			if _, err := os.Stat(skillMD); err != nil {
				continue
			}
			name, desc, _ := parseFrontmatter(skillMD)
			if name == "" {
				name = e.Name()
			}
			overridden := seen[name]
			seen[name] = true
			all = append(all, Skill{Name: name, Harness: harnessID, Description: desc, Scope: d.Scope, Source: d.Source, Path: skillMD, Priority: d.Prio, Overridden: overridden})
		}
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].Priority != all[j].Priority {
			return all[i].Priority < all[j].Priority
		}
		return all[i].Name < all[j].Name
	})
	if all == nil {
		all = []Skill{}
	}
	return all
}

type skillDirSpec struct {
	Path, Scope, Source string
	Prio                int
}

func scanRuleFiles(harnessID string, files []ruleFileSpec) []Rule {
	var all []Rule
	seenPath := map[string]bool{}
	for _, f := range files {
		realPath, err := filepath.EvalSymlinks(f.Path)
		if err != nil {
			realPath = f.Path
		}
		if seenPath[realPath] {
			continue
		}
		if fi, err := os.Stat(f.Path); err != nil || fi.IsDir() {
			continue
		}
		seenPath[realPath] = true
		_, _, trigger := parseFrontmatter(f.Path)
		if trigger == "" {
			trigger = "always_on"
		}
		all = append(all, Rule{Name: f.Name, Harness: harnessID, Scope: f.Scope, Trigger: trigger, Path: f.Path, Priority: f.Prio})
	}
	if all == nil {
		all = []Rule{}
	}
	return all
}

type ruleFileSpec struct {
	Path, Name, Scope string
	Prio              int
}

func (a *ClaudeAdapter) ListSkills(cwd string) ([]Skill, error) {
	var dirs []skillDirSpec
	for i, dir := range ancestorDirs(cwd) {
		dirs = append(dirs,
			skillDirSpec{filepath.Join(dir, ".claude", "skills"), "workspace", dir, 10 + i},
			skillDirSpec{filepath.Join(dir, ".agents", "skills"), "workspace", dir, 20 + i},
		)
	}
	dirs = append(dirs,
		skillDirSpec{filepath.Join(a.ClaudeDir, "skills"), "global", "global", 30},
		skillDirSpec{filepath.Join(homeDir(), ".agents", "skills"), "global", "shared-agents", 35},
	)
	return scanSkillDirs(a.ID(), dirs), nil
}

func (a *ClaudeAdapter) ListRules(cwd string) ([]Rule, error) {
	var files []ruleFileSpec
	for i, dir := range ancestorDirs(cwd) {
		files = append(files,
			ruleFileSpec{filepath.Join(dir, "CLAUDE.md"), "CLAUDE.md", "workspace", 10 + i},
			ruleFileSpec{filepath.Join(dir, "AGENTS.md"), "AGENTS.md", "workspace", 10 + i},
		)
	}
	files = append(files,
		ruleFileSpec{filepath.Join(a.ClaudeDir, "CLAUDE.md"), "CLAUDE.md (global)", "global", 40},
		ruleFileSpec{filepath.Join(homeDir(), ".agents", "AGENTS.md"), "AGENTS.md (shared)", "global", 45},
	)
	return scanRuleFiles(a.ID(), files), nil
}

// --- Policy: settings.json model + permissions{defaultMode,allow,deny} ---

func claudeDefaultModeToPreset(mode string) string {
	switch strings.ToLower(mode) {
	case "auto", "bypasspermissions":
		return "AGENT_PERMISSION_PRESET_AUTO"
	case "plan":
		return "AGENT_PERMISSION_PRESET_PLAN"
	case "default", "acceptEdits":
		return "AGENT_PERMISSION_PRESET_ASK"
	}
	return mode
}

func presetToClaudeDefaultMode(v string) string {
	switch strings.ToUpper(v) {
	case "AGENT_PERMISSION_PRESET_AUTO", "ALWAYS-PROCEED", "AUTO":
		return "auto"
	case "AGENT_PERMISSION_PRESET_PLAN", "PLAN", "PLAN ONLY":
		return "plan"
	case "AGENT_PERMISSION_PRESET_ASK", "ASK":
		return "default"
	}
	return ""
}

func (a *ClaudeAdapter) GetPolicy() (*PolicyConfig, error) {
	settings := readJSONMapFile(a.settingsPath())
	perms, _ := settings["permissions"].(map[string]any)
	pol := &PolicyConfig{
		Harness:      a.ID(),
		DefaultModel: strField(settings, "model"),
		Raw:          map[string]any{"settings": settings},
	}
	if perms != nil {
		mode := strField(perms, "defaultMode")
		pol.PermissionPreset = claudeDefaultModeToPreset(mode)
		switch claudeDefaultModeToPreset(mode) {
		case "AGENT_PERMISSION_PRESET_AUTO":
			pol.ToolPermission = "always-proceed"
		case "AGENT_PERMISSION_PRESET_PLAN":
			pol.ToolPermission = "plan"
		default:
			if mode != "" {
				pol.ToolPermission = "ask"
			}
		}
		pol.AllowList = toStringSlice(perms["allow"])
		pol.DenyList = toStringSlice(perms["deny"])
	}
	return pol, nil
}

func (a *ClaudeAdapter) SetPolicy(key, value string) (*PolicyConfig, error) {
	k := strings.TrimSpace(key)
	v := strings.TrimSpace(value)
	settings := readJSONMapFile(a.settingsPath())
	switch k {
	case "defaultModel", "model":
		settings["model"] = v
	case "permissionPreset", "toolPermission":
		mode := presetToClaudeDefaultMode(v)
		if mode == "" {
			// Pass through raw claude defaultMode values.
			switch v {
			case "default", "acceptEdits", "plan", "auto", "bypassPermissions":
				mode = v
			default:
				return nil, fmt.Errorf("unknown %s value: %s", k, v)
			}
		}
		perms, _ := settings["permissions"].(map[string]any)
		if perms == nil {
			perms = map[string]any{}
		}
		perms["defaultMode"] = mode
		settings["permissions"] = perms
	case "allowAdd", "allowRemove", "denyAdd", "denyRemove":
		if v == "" {
			return nil, fmt.Errorf("empty rule value for %s", k)
		}
		perms, _ := settings["permissions"].(map[string]any)
		if perms == nil {
			perms = map[string]any{}
			settings["permissions"] = perms
		}
		listKey := "allow"
		if strings.HasPrefix(k, "deny") {
			listKey = "deny"
		}
		var next []string
		for _, item := range toStringSlice(perms[listKey]) {
			if strings.HasSuffix(k, "Remove") && item == v {
				continue
			}
			next = append(next, item)
		}
		if strings.HasSuffix(k, "Add") {
			exists := false
			for _, item := range next {
				if item == v {
					exists = true
				}
			}
			if !exists {
				next = append(next, v)
			}
		}
		if next == nil {
			next = []string{}
		}
		perms[listKey] = next
	default:
		return nil, ErrNotSupported
	}
	if err := writeJSONMapFile(a.settingsPath(), settings); err != nil {
		return nil, err
	}
	return a.GetPolicy()
}

func (a *ClaudeAdapter) ListArtifacts(string) ([]Artifact, error) { return nil, ErrNotSupported }
func (a *ClaudeAdapter) ReadArtifact(string, string) (*ArtifactContent, error) {
	return nil, ErrNotSupported
}
func (a *ClaudeAdapter) DeleteArtifact(string, string) error         { return ErrNotSupported }
func (a *ClaudeAdapter) ListSubagents(string) ([]SubagentRun, error) { return nil, ErrNotSupported }
func (a *ClaudeAdapter) ReadSubagentMessages(string, string) ([]SubagentMessage, error) {
	return nil, ErrNotSupported
}
func (a *ClaudeAdapter) ListFileTouches(string) ([]FileTouch, error)    { return nil, ErrNotSupported }
func (a *ClaudeAdapter) ListPlugins() ([]Plugin, error)                 { return nil, ErrNotSupported }
func (a *ClaudeAdapter) SetPluginEnabled(string, bool) error            { return ErrNotSupported }
