package harness

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// OpenCodeAdapter implements Adapter for the OpenCode CLI (`opencode`, v2).
//
// Launch notes (verified against opencode v2.5.1):
//   - Interactive TUI: `opencode [-s session] [-p prompt] [directory]`.
//     There is NO top-level -m/--model flag in v2 (it errors with
//     "Unrecognized flag: -m"), and the first positional argument is a
//     directory/subcommand — never a prompt. Models therefore cannot be
//     passed to an interactive launch; the configured default model applies.
//   - Headless: `opencode run [-m provider/model] <message...>` accepts -m
//     after the `run` subcommand.
type OpenCodeAdapter struct {
	ConfigDir string // default: ~/.config/opencode
	CacheDir  string // default: ~/.cache/james-herdr (models cache)
	DBPath    string // default: ~/.local/share/opencode/opencode.db
	Meta      *MetaStore
	BinPath   string // optional override for tests
}

func NewOpenCodeAdapter() *OpenCodeAdapter {
	h := homeDir()
	return &OpenCodeAdapter{
		ConfigDir: filepath.Join(h, ".config", "opencode"),
		CacheDir:  jamesCacheDir(),
		Meta:      DefaultMetaStore(),
	}
}

func (a *OpenCodeAdapter) ID() string { return "opencode" }

func (a *OpenCodeAdapter) Detect() (bool, string, string) {
	if a.BinPath != "" {
		return true, a.BinPath, ""
	}
	ok, p := DetectRealBinary("opencode", "opencode")
	if !ok {
		return false, "", ""
	}
	return true, p, ""
}

func (a *OpenCodeAdapter) bin() string {
	if a.BinPath != "" {
		return a.BinPath
	}
	if ok, p, _ := a.Detect(); ok && p != "" {
		return p
	}
	return "opencode"
}

func (a *OpenCodeAdapter) Info() HarnessInfo {
	installed, binPath, ver := a.Detect()
	return HarnessInfo{
		ID:        a.ID(),
		Name:      "OpenCode",
		Binary:    "opencode",
		BinPath:   binPath,
		Installed: installed,
		Version:   ver,
		Capabilities: Capabilities{
			Conversations:      true,
			ConversationSearch: true,
			Subagents:          true,
			Skills:             true,
			Rules:              true,
			MCP:                true,
			Policies:           true,
			Models:             true,
			Usage:              true,
		},
	}
}

// --- Models ---

func (a *OpenCodeAdapter) ListModels(refresh bool) ([]ModelInfo, error) {
	cachePath := filepath.Join(a.CacheDir, "models-opencode.json")
	if !refresh {
		if raw, err := os.ReadFile(cachePath); err == nil {
			var doc modelCacheDoc
			if json.Unmarshal(raw, &doc) == nil && len(doc.Models) > 0 {
				if time.Since(time.UnixMilli(doc.UpdatedAt)) < 10*time.Minute {
					return doc.Models, nil
				}
			}
		}
	}

	out, err := runQuickCmd(20*time.Second, a.bin(), "models")
	if err != nil && strings.TrimSpace(out) == "" {
		return nil, fmt.Errorf("failed to list OpenCode models: %w", err)
	}

	defModel := ""
	if pol, err := a.GetPolicy(); err == nil && pol != nil {
		defModel = pol.DefaultModel
	}

	models := parseOpenCodeModelsOutput(out, defModel)
	if len(models) > 0 {
		doc := modelCacheDoc{UpdatedAt: time.Now().UnixMilli(), Models: models}
		if b, err := json.MarshalIndent(doc, "", "  "); err == nil {
			_ = writeAtomic(cachePath, append(b, '\n'))
		}
	}
	return models, nil
}

func parseOpenCodeModelsOutput(raw, defaultModel string) []ModelInfo {
	var models []ModelInfo
	seen := map[string]bool{}
	for _, line := range strings.Split(ansiRe.ReplaceAllString(raw, ""), "\n") {
		line = strings.TrimSpace(line)
		// `opencode models` prints one `provider/model[#variant]` per line.
		if line == "" || strings.Contains(line, " ") || !strings.Contains(line, "/") || seen[line] {
			continue
		}
		seen[line] = true
		models = append(models, ModelInfo{
			ID:      line,
			Label:   line,
			Harness: "opencode",
			Default: defaultModel != "" && strings.EqualFold(line, defaultModel),
		})
	}
	return models
}

// --- Launch / resume (interactive TUI) ---

func (a *OpenCodeAdapter) BuildLaunch(req LaunchRequest) (LaunchSpec, error) {
	argv := []string{a.bin()}
	// NOTE: req.Model is intentionally not passed — the v2 TUI rejects
	// -m/--model at the top level. The initial prompt must go through -p,
	// never as a positional argument (positional = directory).
	if req.Prompt != "" {
		argv = append(argv, "-p", req.Prompt)
	}
	return LaunchSpec{
		Harness: a.ID(),
		Argv:    argv,
		Cwd:     normPath(req.Cwd),
	}, nil
}

func (a *OpenCodeAdapter) BuildResume(convID string, req LaunchRequest) (LaunchSpec, error) {
	if strings.TrimSpace(convID) == "" {
		return LaunchSpec{}, fmt.Errorf("conversation ID is required")
	}
	argv := []string{a.bin(), "-s", convID}
	if req.Prompt != "" {
		argv = append(argv, "-p", req.Prompt)
	}
	cwd := normPath(req.Cwd)
	if cwd == "" {
		if conv, err := a.GetConversation(convID); err == nil && conv != nil && len(conv.Workspaces) > 0 {
			cwd = conv.Workspaces[0]
		}
	}
	return LaunchSpec{
		Harness: a.ID(),
		Argv:    argv,
		Cwd:     cwd,
	}, nil
}

// --- Conversations (via `opencode session list/export/delete`) ---

func runCmdInDir(timeout time.Duration, dir, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Start(); err != nil {
		return "", err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return out.String(), err
	case <-time.After(timeout):
		_ = cmd.Process.Kill()
		return out.String(), exec.ErrNotFound
	}
}

var openCodeListDateLayouts = []string{
	"1/2/2006, 3:04:05 PM",
	"01/02/2006, 03:04:05 PM",
	time.RFC3339,
}

func parseOpenCodeListDate(raw string) string {
	raw = strings.TrimSpace(raw)
	for _, layout := range openCodeListDateLayouts {
		if t, err := time.ParseInLocation(layout, raw, time.Local); err == nil {
			return t.Format(time.RFC3339)
		}
	}
	return raw
}

func parseOpenCodeSessionList(raw string, folder string) []Conversation {
	var convs []Conversation
	for _, line := range strings.Split(raw, "\n") {
		parts := strings.Split(line, "\t")
		if len(parts) < 2 {
			continue
		}
		id := strings.TrimSpace(parts[0])
		if id == "" || !strings.HasPrefix(id, "ses_") {
			continue
		}
		title := strings.TrimSpace(parts[1])
		updated := ""
		if len(parts) >= 3 {
			updated = parseOpenCodeListDate(parts[2])
		}
		ws := []string{}
		if folder != "" {
			ws = []string{folder}
		}
		convs = append(convs, Conversation{
			ID:         id,
			Harness:    "opencode",
			Title:      title,
			Status:     "idle",
			Workspaces: ws,
			UpdatedAt:  updated,
		})
	}
	return convs
}

func (a *OpenCodeAdapter) ListConversations(filter ConvFilter) ([]Conversation, error) {
	// The SQLite store is much cheaper than spawning `opencode session list`
	// and carries model/token metadata. Fall back to the CLI when unavailable.
	if convs, err := a.listConversationsSQL(filter); err == nil {
		return convs, nil
	}
	return a.listConversationsCLI(filter)
}

// listConversationsCLI is the fallback path: `opencode session list` only
// prints top-level sessions, so subagent (child) listings come back empty.
func (a *OpenCodeAdapter) listConversationsCLI(filter ConvFilter) ([]Conversation, error) {
	if filter.ParentID != "" {
		return []Conversation{}, nil
	}
	folders := filter.Folders
	if len(folders) == 0 && filter.Folder != "" {
		folders = []string{filter.Folder}
	}
	if len(folders) == 0 {
		cwd, _ := os.Getwd()
		folders = []string{cwd}
	}

	seen := map[string]bool{}
	var all []Conversation
	for _, folder := range folders {
		dir := normPath(folder)
		out, err := runCmdInDir(15*time.Second, dir, a.bin(), "session", "list")
		if err != nil && strings.TrimSpace(out) == "" {
			continue
		}
		for _, c := range parseOpenCodeSessionList(out, dir) {
			if seen[c.ID] {
				continue
			}
			seen[c.ID] = true
			all = append(all, c)
		}
	}

	store := a.Meta
	if store == nil {
		store = DefaultMetaStore()
	}
	entries := store.All(a.ID())

	var out []Conversation
	q := strings.ToLower(strings.TrimSpace(filter.Query))
	for i := range all {
		c := all[i]
		if e, ok := entries[c.ID]; ok {
			applyLocalMeta(&c, e)
			if !filter.IncludeArchived && e.Archived != nil && *e.Archived {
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
	return out, nil
}

type openCodeExport struct {
	Info struct {
		ID       string          `json:"id"`
		Title    string          `json:"title"`
		Model    json.RawMessage `json:"model"`
		Location json.RawMessage `json:"location"`
		Time     struct {
			Created int64 `json:"created"`
			Updated int64 `json:"updated"`
		} `json:"time"`
	} `json:"info"`
	Messages []struct {
		Type string          `json:"type"`
		Text string          `json:"text"`
		Time json.RawMessage `json:"time"`
	} `json:"messages"`
}

func openCodeModelString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) == nil {
		if id, ok := m["id"].(string); ok {
			return id
		}
		if mid, ok := m["modelID"].(string); ok {
			return mid
		}
	}
	return ""
}

func openCodeLocationString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) == nil {
		for _, k := range []string{"directory", "dir", "path", "cwd"} {
			if v, ok := m[k].(string); ok && v != "" {
				return v
			}
		}
	}
	return ""
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func (a *OpenCodeAdapter) GetConversation(id string) (*Conversation, error) {
	out, err := runQuickCmd(20*time.Second, a.bin(), "session", "export", id)
	if err != nil && strings.TrimSpace(out) == "" {
		return nil, fmt.Errorf("failed to export OpenCode session %s: %w", id, err)
	}
	var exp openCodeExport
	if jerr := json.Unmarshal([]byte(out), &exp); jerr != nil {
		return nil, fmt.Errorf("failed to parse OpenCode session %s: %w", id, jerr)
	}
	if exp.Info.ID == "" {
		return nil, fmt.Errorf("OpenCode session not found: %s", id)
	}
	conv := &Conversation{
		ID:        exp.Info.ID,
		Harness:   "opencode",
		Title:     exp.Info.Title,
		Status:    "idle",
		Model:     openCodeModelString(exp.Info.Model),
		StepCount: len(exp.Messages),
	}
	if exp.Info.Time.Updated > 0 {
		conv.UpdatedAt = time.UnixMilli(exp.Info.Time.Updated).Format(time.RFC3339)
	}
	if loc := openCodeLocationString(exp.Info.Location); loc != "" {
		conv.Workspaces = []string{normPath(loc)}
	}
	for _, m := range exp.Messages {
		if strings.EqualFold(m.Type, "user") && strings.TrimSpace(m.Text) != "" {
			conv.Preview = truncateRunes(strings.TrimSpace(m.Text), 200)
			break
		}
	}
	store := a.Meta
	if store == nil {
		store = DefaultMetaStore()
	}
	if e, ok := store.Get(conv.Harness, conv.ID); ok {
		applyLocalMeta(conv, e)
	}
	return conv, nil
}

func (a *OpenCodeAdapter) UpdateConversation(id string, patch ConvPatch) (*Conversation, error) {
	store := a.Meta
	if store == nil {
		store = DefaultMetaStore()
	}
	if err := store.Patch(a.ID(), id, patch); err != nil {
		return nil, err
	}
	return a.GetConversation(id)
}

func (a *OpenCodeAdapter) DeleteConversation(id string) error {
	if strings.TrimSpace(id) == "" {
		return fmt.Errorf("conversation ID is required")
	}
	out, err := runQuickCmd(20*time.Second, a.bin(), "session", "delete", id)
	if err != nil && strings.TrimSpace(out) == "" {
		return fmt.Errorf("failed to delete OpenCode session %s: %w", id, err)
	}
	store := a.Meta
	if store == nil {
		store = DefaultMetaStore()
	}
	return store.Delete(a.ID(), id)
}

// --- Config parsing (opencode.json / .jsonc, global + project) ---

func stripJSONC(raw string) string {
	var b strings.Builder
	inStr := false
	esc := false
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if inStr {
			b.WriteByte(c)
			switch {
			case esc:
				esc = false
			case c == '\\':
				esc = true
			case c == '"':
				inStr = false
			}
			continue
		}
		switch {
		case c == '"':
			inStr = true
			b.WriteByte(c)
		case c == '/' && i+1 < len(raw) && raw[i+1] == '/':
			for i < len(raw) && raw[i] != '\n' {
				i++
			}
			if i < len(raw) {
				b.WriteByte('\n')
			}
		case c == '/' && i+1 < len(raw) && raw[i+1] == '*':
			i += 2
			for i+1 < len(raw) && !(raw[i] == '*' && raw[i+1] == '/') {
				i++
			}
			i++
		default:
			b.WriteByte(c)
		}
	}
	s := b.String()
	// Drop trailing commas before } or ] (outside strings; acceptable for configs).
	for {
		var out strings.Builder
		inStr, esc = false, false
		changed := false
		for i := 0; i < len(s); i++ {
			c := s[i]
			if inStr {
				out.WriteByte(c)
				switch {
				case esc:
					esc = false
				case c == '\\':
					esc = true
				case c == '"':
					inStr = false
				}
				continue
			}
			if c == '"' {
				inStr = true
				out.WriteByte(c)
				continue
			}
			if c == ',' {
				j := i + 1
				for j < len(s) && (s[j] == ' ' || s[j] == '\t' || s[j] == '\n' || s[j] == '\r') {
					j++
				}
				if j < len(s) && (s[j] == '}' || s[j] == ']') {
					changed = true
					continue
				}
			}
			out.WriteByte(c)
		}
		s = out.String()
		if !changed {
			return s
		}
	}
}

func (a *OpenCodeAdapter) configFiles(cwd string) []string {
	var files []string
	add := func(p string) {
		if _, err := os.Stat(p); err == nil {
			files = append(files, p)
		}
	}
	if cwd != "" {
		add(filepath.Join(cwd, "opencode.json"))
		add(filepath.Join(cwd, "opencode.jsonc"))
		add(filepath.Join(cwd, ".opencode", "opencode.json"))
		add(filepath.Join(cwd, ".opencode", "opencode.jsonc"))
	}
	add(filepath.Join(a.ConfigDir, "opencode.json"))
	add(filepath.Join(a.ConfigDir, "opencode.jsonc"))
	return files
}

func loadOpenCodeConfig(path string) (map[string]any, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cfg map[string]any
	if err := json.Unmarshal([]byte(stripJSONC(string(raw))), &cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

func openCodeMCPServers(cfg map[string]any) map[string]map[string]any {
	out := map[string]map[string]any{}
	mcp, ok := cfg["mcp"].(map[string]any)
	if !ok {
		return out
	}
	var rawServers map[string]any
	if servers, ok := mcp["servers"].(map[string]any); ok {
		rawServers = servers // V2: mcp.servers.<name>
	} else {
		rawServers = mcp // V1-compat: mcp.<name>
	}
	for name, v := range rawServers {
		if name == "servers" {
			continue
		}
		if srv, ok := v.(map[string]any); ok {
			out[name] = srv
		}
	}
	return out
}

func (a *OpenCodeAdapter) listMCPIn(cwd string) ([]MCPServer, error) {
	byName := map[string]*MCPServer{}
	// Later files override earlier ones: global first, then project files.
	for _, path := range a.configFiles(cwd) {
		cfg, err := loadOpenCodeConfig(path)
		if err != nil {
			continue
		}
		for name, srv := range openCodeMCPServers(cfg) {
			typ := "stdio"
			if t, ok := srv["type"].(string); ok {
				switch strings.ToLower(t) {
				case "remote", "http", "sse":
					typ = "http"
				case "local", "stdio":
					typ = "stdio"
				default:
					typ = t
				}
			}
			entry := &MCPServer{
				Name:    name,
				Harness: a.ID(),
				Type:    typ,
				Enabled: true,
				Source:  path,
			}
			if en, ok := srv["enabled"].(bool); ok {
				entry.Enabled = en
			}
			if dis, ok := srv["disabled"].(bool); ok && dis {
				entry.Enabled = false
			}
			if cmdRaw, ok := srv["command"].([]any); ok && len(cmdRaw) > 0 {
				if c0, ok := cmdRaw[0].(string); ok {
					entry.Command = c0
				}
				for _, aRaw := range cmdRaw[1:] {
					if s, ok := aRaw.(string); ok {
						entry.Args = append(entry.Args, s)
					}
				}
			} else if c0, ok := srv["command"].(string); ok {
				entry.Command = c0
			}
			if u, ok := srv["url"].(string); ok {
				entry.URL = u
				if entry.Command == "" {
					entry.Type = "http"
				}
			}
			byName[name] = entry
		}
	}
	out := make([]MCPServer, 0, len(byName))
	for _, s := range byName {
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (a *OpenCodeAdapter) ListMCP() ([]MCPServer, error) {
	cwd, _ := os.Getwd()
	return a.listMCPIn(cwd)
}

func (a *OpenCodeAdapter) globalConfigPath() string {
	jsonPath := filepath.Join(a.ConfigDir, "opencode.json")
	if _, err := os.Stat(jsonPath); err == nil {
		return jsonPath
	}
	jsoncPath := filepath.Join(a.ConfigDir, "opencode.jsonc")
	if _, err := os.Stat(jsoncPath); err == nil {
		return jsoncPath
	}
	return jsonPath
}

func (a *OpenCodeAdapter) SetMCPEnabled(name string, enabled bool) error {
	path := a.globalConfigPath()
	raw, err := os.ReadFile(path)
	if err != nil {
		return ErrNotSupported
	}
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		// JSONC-only file: refuse rather than dropping comments on rewrite.
		return ErrNotSupported
	}
	mcp, ok := cfg["mcp"].(map[string]any)
	if !ok {
		return fmt.Errorf("MCP server not found: %s", name)
	}
	var srv map[string]any
	if servers, ok := mcp["servers"].(map[string]any); ok {
		if s, ok := servers[name].(map[string]any); ok {
			srv = s
		}
	}
	if srv == nil {
		if s, ok := mcp[name].(map[string]any); ok {
			srv = s
		}
	}
	if srv == nil {
		return fmt.Errorf("MCP server not found: %s", name)
	}
	srv["enabled"] = enabled
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(path, append(b, '\n'))
}

// --- Skills / rules ---

func (a *OpenCodeAdapter) ListSkills(cwd string) ([]Skill, error) {
	var all []Skill
	seen := map[string]bool{}
	addDir := func(baseDir, scope, source string, prio int) {
		entries, err := os.ReadDir(baseDir)
		if err != nil {
			return
		}
		for _, e := range entries {
			if !e.IsDir() && e.Type()&os.ModeSymlink == 0 {
				continue
			}
			skillMD := filepath.Join(baseDir, e.Name(), "SKILL.md")
			if _, err := os.Stat(skillMD); err != nil {
				continue
			}
			name, desc, _ := parseFrontmatter(skillMD)
			if name == "" {
				name = e.Name()
			}
			overridden := seen[name]
			seen[name] = true
			all = append(all, Skill{
				Name: name, Harness: a.ID(), Description: desc,
				Scope: scope, Source: source, Path: skillMD,
				Priority: prio, Overridden: overridden,
			})
		}
	}
	for i, dir := range ancestorDirs(cwd) {
		addDir(filepath.Join(dir, ".opencode", "skills"), "workspace", dir, 10+i)
		addDir(filepath.Join(dir, ".agents", "skills"), "workspace", dir, 20+i)
	}
	addDir(filepath.Join(a.ConfigDir, "skills"), "global", "global", 30)
	addDir(filepath.Join(homeDir(), ".agents", "skills"), "global", "shared-agents", 35)
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].Priority != all[j].Priority {
			return all[i].Priority < all[j].Priority
		}
		return all[i].Name < all[j].Name
	})
	if all == nil {
		all = []Skill{}
	}
	return all, nil
}

func (a *OpenCodeAdapter) ListRules(cwd string) ([]Rule, error) {
	var all []Rule
	seenPath := map[string]bool{}
	addRule := func(p, name, scope string, prio int) {
		realPath, err := filepath.EvalSymlinks(p)
		if err != nil {
			realPath = p
		}
		if seenPath[realPath] {
			return
		}
		if fi, err := os.Stat(p); err != nil || fi.IsDir() {
			return
		}
		seenPath[realPath] = true
		_, _, trigger := parseFrontmatter(p)
		if trigger == "" {
			trigger = "always_on"
		}
		all = append(all, Rule{
			Name: name, Harness: a.ID(), Scope: scope,
			Trigger: trigger, Path: p, Priority: prio,
		})
	}
	for i, dir := range ancestorDirs(cwd) {
		addRule(filepath.Join(dir, "AGENTS.md"), "AGENTS.md", "workspace", 10+i)
	}
	addRule(filepath.Join(a.ConfigDir, "AGENTS.md"), "AGENTS.md (global)", "global", 40)
	addRule(filepath.Join(homeDir(), ".agents", "AGENTS.md"), "AGENTS.md (shared)", "global", 45)
	if all == nil {
		all = []Rule{}
	}
	return all, nil
}

// --- Policy ---

func (a *OpenCodeAdapter) GetPolicy() (*PolicyConfig, error) {
	pol := &PolicyConfig{Harness: a.ID()}
	cwd, _ := os.Getwd()
	// Global first, project config overrides.
	for _, path := range a.configFiles(cwd) {
		cfg, err := loadOpenCodeConfig(path)
		if err != nil {
			continue
		}
		if m, ok := cfg["model"].(string); ok && m != "" {
			pol.DefaultModel = m
		}
		if pol.Raw == nil {
			pol.Raw = map[string]any{}
		}
		if v, ok := cfg["default_agent"]; ok {
			pol.Raw["default_agent"] = v
		}
		if v, ok := cfg["model"]; ok {
			pol.Raw["model"] = v
		}
	}
	return pol, nil
}

func (a *OpenCodeAdapter) SetPolicy(key, value string) (*PolicyConfig, error) {
	if key != "model" && key != "defaultModel" && key != "default_model" {
		return nil, ErrNotSupported
	}
	path := a.globalConfigPath()
	cfg := map[string]any{}
	if raw, err := os.ReadFile(path); err == nil {
		var existing map[string]any
		if err := json.Unmarshal(raw, &existing); err != nil {
			return nil, ErrNotSupported // JSONC: don't rewrite/drop comments
		}
		cfg = existing
	}
	cfg["model"] = value
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := writeAtomic(path, append(b, '\n')); err != nil {
		return nil, err
	}
	return a.GetPolicy()
}

// --- Unsupported normalized capabilities ---

func (a *OpenCodeAdapter) ListArtifacts(string) ([]Artifact, error) { return nil, ErrNotSupported }
func (a *OpenCodeAdapter) ReadArtifact(string, string) (*ArtifactContent, error) {
	return nil, ErrNotSupported
}
func (a *OpenCodeAdapter) DeleteArtifact(string, string) error         { return ErrNotSupported }
func (a *OpenCodeAdapter) ListSubagents(convID string) ([]SubagentRun, error) {
	items, err := a.listSubagentsSQL(convID)
	if err == nil {
		return items, nil
	}
	return nil, ErrNotSupported
}
func (a *OpenCodeAdapter) ReadSubagentMessages(string, string) ([]SubagentMessage, error) {
	return nil, ErrNotSupported
}
func (a *OpenCodeAdapter) ListFileTouches(string) ([]FileTouch, error) { return nil, ErrNotSupported }
func (a *OpenCodeAdapter) GetStatus(filter StatusFilter) (*SessionStatus, error) {
	if st, err := a.getStatusSQL(filter); err == nil {
		return st, nil
	}
	return &SessionStatus{Harness: a.ID(), Status: "none"}, nil
}
func (a *OpenCodeAdapter) ListPlugins() ([]Plugin, error)      { return nil, ErrNotSupported }
func (a *OpenCodeAdapter) SetPluginEnabled(string, bool) error { return ErrNotSupported }
