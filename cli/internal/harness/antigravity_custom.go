package harness

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type agyPluginJSON struct {
	Name    string   `json:"name"`
	Enabled bool     `json:"enabled"`
	Version string   `json:"version"`
	Source  string   `json:"source"`
	Path    string   `json:"path"`
	Skills  []string `json:"skills"`
}

func (a *AntigravityAdapter) ListPlugins() ([]Plugin, error) {
	out, err := runQuickCmd(8*time.Second, a.bin(), "plugin", "list", "--json")
	if err == nil && strings.TrimSpace(out) != "" {
		var raw []agyPluginJSON
		if json.Unmarshal([]byte(strings.TrimSpace(out)), &raw) == nil {
			res := make([]Plugin, 0, len(raw))
			for _, p := range raw {
				res = append(res, Plugin{
					Name:    p.Name,
					Harness: a.ID(),
					Enabled: p.Enabled,
					Version: p.Version,
					Source:  p.Source,
					Path:    p.Path,
					Skills:  p.Skills,
				})
			}
			return res, nil
		}
	}

	// Fallback: inspect ~/.gemini/config/plugins/ + config.json
	cfg := a.readConfigJSON()
	pluginsMap, _ := cfg["plugins"].(map[string]any)
	entries, err := os.ReadDir(filepath.Join(a.ConfigDir, "plugins"))
	if err != nil {
		return []Plugin{}, nil
	}
	var res []Plugin
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		enabled := true
		if pm, ok := pluginsMap[name].(map[string]any); ok {
			if b, ok := pm["enabled"].(bool); ok {
				enabled = b
			}
		}
		res = append(res, Plugin{
			Name:    name,
			Harness: a.ID(),
			Enabled: enabled,
			Path:    filepath.Join(a.ConfigDir, "plugins", name),
		})
	}
	return res, nil
}

func (a *AntigravityAdapter) SetPluginEnabled(name string, enabled bool) error {
	action := "disable"
	if enabled {
		action = "enable"
	}
	out, err := runQuickCmd(8*time.Second, a.bin(), "plugin", action, name)
	if err != nil {
		return fmt.Errorf("agy plugin %s %s failed: %v (%s)", action, name, err, strings.TrimSpace(out))
	}
	return nil
}

func parseFrontmatter(path string) (name, desc, trigger string) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", "", ""
	}
	text := string(raw)
	if !strings.HasPrefix(text, "---") {
		return "", "", ""
	}
	rest := text[3:]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return "", "", ""
	}
	fm := rest[:end]
	lines := strings.Split(fm, "\n")
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		colon := strings.IndexByte(line, ':')
		if colon < 0 {
			continue
		}
		k := strings.TrimSpace(line[:colon])
		v := strings.TrimSpace(line[colon+1:])
		if v == ">-" || v == ">" || v == "|" || v == "|-" {
			var parts []string
			for i+1 < len(lines) && (strings.HasPrefix(lines[i+1], " ") || strings.HasPrefix(lines[i+1], "\t")) {
				i++
				parts = append(parts, strings.TrimSpace(lines[i]))
			}
			v = strings.Join(parts, " ")
		}
		v = strings.Trim(v, `"'`)
		switch k {
		case "name":
			name = v
		case "description":
			desc = v
		case "trigger":
			trigger = v
		}
	}
	return name, desc, trigger
}

// ancestorDirs walks from cwd up to the git root (or cwd itself if no .git found).
func ancestorDirs(cwd string) []string {
	cwd = normPath(cwd)
	if cwd == "" {
		return nil
	}
	var dirs []string
	cur := cwd
	for {
		dirs = append(dirs, cur)
		if _, err := os.Stat(filepath.Join(cur, ".git")); err == nil {
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur || parent == "" {
			break
		}
		cur = parent
		if len(dirs) > 12 {
			break
		}
	}
	return dirs
}

func (a *AntigravityAdapter) ListSkills(cwd string) ([]Skill, error) {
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
				Name:        name,
				Harness:     a.ID(),
				Description: desc,
				Scope:       scope,
				Source:      source,
				Path:        skillMD,
				Priority:    prio,
				Overridden:  overridden,
			})
		}
	}

	// 1. Workspace hierarchical skills (highest priority)
	for i, dir := range ancestorDirs(cwd) {
		for _, sub := range []string{".agents/skills", ".agent/skills"} {
			addDir(filepath.Join(dir, sub), "workspace", dir, 10+i)
		}
	}
	// 2. Global user skills (~/.gemini/config/skills & ~/.agents/skills)
	addDir(filepath.Join(a.ConfigDir, "skills"), "global", "global", 30)
	addDir(filepath.Join(homeDir(), ".agents", "skills"), "global", "shared-agents", 35)
	// 3. Plugin skills
	if plugins, err := os.ReadDir(filepath.Join(a.ConfigDir, "plugins")); err == nil {
		for _, p := range plugins {
			if !p.IsDir() {
				continue
			}
			addDir(filepath.Join(a.ConfigDir, "plugins", p.Name(), "skills"), "plugin", p.Name(), 40)
		}
	}
	// 4. Built-in skills
	addDir(filepath.Join(a.CLIDir, "builtin", "skills"), "builtin", "builtin", 50)

	sort.SliceStable(all, func(i, j int) bool {
		if all[i].Priority != all[j].Priority {
			return all[i].Priority < all[j].Priority
		}
		return all[i].Name < all[j].Name
	})
	return all, nil
}

func (a *AntigravityAdapter) ListRules(cwd string) ([]Rule, error) {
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
			Name:     name,
			Harness:  a.ID(),
			Scope:    scope,
			Trigger:  trigger,
			Path:     p,
			Priority: prio,
		})
	}

	// 1. Workspace rules (walking up to git root)
	for i, dir := range ancestorDirs(cwd) {
		for _, fname := range []string{"AGENTS.md", "GEMINI.md"} {
			addRule(filepath.Join(dir, fname), fname, "workspace", 10+i)
		}
		rulesDir := filepath.Join(dir, ".agents", "rules")
		if entries, err := os.ReadDir(rulesDir); err == nil {
			for _, e := range entries {
				if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".md") {
					continue
				}
				addRule(filepath.Join(rulesDir, e.Name()), e.Name(), "workspace", 15+i)
			}
		}
	}
	// 2. Global rules (~/.gemini/GEMINI.md and ~/.gemini/config/rules/*.md)
	addRule(filepath.Join(a.GeminiDir, "GEMINI.md"), "GEMINI.md (global)", "global", 40)
	if entries, err := os.ReadDir(filepath.Join(a.ConfigDir, "rules")); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".md") {
				continue
			}
			addRule(filepath.Join(a.ConfigDir, "rules", e.Name()), e.Name(), "global", 45)
		}
	}

	return all, nil
}

type mcpConfigFile struct {
	MCPServers map[string]struct {
		Command  string   `json:"command"`
		Args     []string `json:"args"`
		URL      string   `json:"url"`
		Disabled bool     `json:"disabled"`
	} `json:"mcpServers"`
}

func (a *AntigravityAdapter) ListMCP() ([]MCPServer, error) {
	byName := map[string]*MCPServer{}

	// 1. Parse ~/.gemini/config/mcp_config.json
	mcpPath := filepath.Join(a.ConfigDir, "mcp_config.json")
	if raw, err := os.ReadFile(mcpPath); err == nil {
		var cfg mcpConfigFile
		if json.Unmarshal(raw, &cfg) == nil {
			for name, srv := range cfg.MCPServers {
				typ := "stdio"
				if srv.URL != "" {
					typ = "http"
				}
				byName[name] = &MCPServer{
					Name:    name,
					Harness: a.ID(),
					Type:    typ,
					Enabled: !srv.Disabled,
					Command: srv.Command,
					Args:    srv.Args,
					URL:     srv.URL,
					Source:  mcpPath,
				}
			}
		}
	}

	// 2. Enrich status from `agy mcp list` (authoritative enabled/disabled state)
	if out, err := runQuickCmd(8*time.Second, a.bin(), "mcp", "list"); err == nil {
		for _, line := range strings.Split(out, "\n") {
			fields := strings.Fields(line)
			if len(fields) < 3 || strings.EqualFold(fields[0], "NAME") {
				continue
			}
			name := fields[0]
			typ := strings.ToLower(fields[1])
			enabled := strings.EqualFold(fields[2], "enabled")
			if existing, ok := byName[name]; ok {
				existing.Type = typ
				existing.Enabled = enabled
			} else {
				cmdOrURL := ""
				if len(fields) > 3 {
					cmdOrURL = strings.Join(fields[3:], " ")
				}
				srv := &MCPServer{
					Name:    name,
					Harness: a.ID(),
					Type:    typ,
					Enabled: enabled,
				}
				if typ == "stdio" {
					srv.Command = cmdOrURL
				} else {
					srv.URL = cmdOrURL
				}
				byName[name] = srv
			}
		}
	}

	out := make([]MCPServer, 0, len(byName))
	for _, srv := range byName {
		out = append(out, *srv)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (a *AntigravityAdapter) SetMCPEnabled(name string, enabled bool) error {
	action := "disable"
	if enabled {
		action = "enable"
	}
	out, err := runQuickCmd(8*time.Second, a.bin(), "mcp", action, name)
	if err != nil {
		return fmt.Errorf("agy mcp %s %s failed: %v (%s)", action, name, err, strings.TrimSpace(out))
	}
	return nil
}
