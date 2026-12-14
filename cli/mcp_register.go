package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"james-herdr/internal/harness"
)

type mcpRegisterEntry struct {
	Harness    string         `json:"harness"`
	Installed  bool           `json:"installed"`
	Action     string         `json:"action"` // register | unregister
	Status     string         `json:"status"` // registered | updated | removed | not_found | dry_run | manual_only | skipped_not_installed | error
	ConfigPath string         `json:"configPath,omitempty"`
	TrustNote  string         `json:"trustNote,omitempty"`
	Snippet    map[string]any `json:"snippet,omitempty"`
	Error      string         `json:"error,omitempty"`
}

func defaultJHBinaryPath() string {
	home, _ := os.UserHomeDir()
	cand := filepath.Join(home, ".local", "bin", "james-herdr")
	if _, err := os.Stat(cand); err == nil {
		return cand
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		return exe
	}
	return "james-herdr"
}

func knownMCPRegisterHarnesses() []string {
	return []string{"antigravity", "claude", "codex", "opencode", "cursor", "qwen", "kimi", "pi"}
}

func registerMCPInHarness(reg *harness.Registry, harnessID, serverName, binPath string, dryRun bool) mcpRegisterEntry {
	home, _ := os.UserHomeDir()
	installed := false
	if ad, err := reg.Get(harnessID); err == nil {
		ok, _, _ := ad.Detect()
		installed = ok
	}

	stdioSnippet := map[string]any{
		"command": binPath,
		"args":    []string{"mcp"},
	}

	switch harnessID {
	case "antigravity":
		cfgPath := filepath.Join(home, ".gemini", "config", "mcp_config.json")
		return upsertJSONMCPServers(harnessID, installed, cfgPath, "mcpServers", serverName, stdioSnippet,
			"Antigravity loads stdio servers from mcp_config.json; tool approvals follow active harness policy (no auto-trust injected).", dryRun)

	case "claude":
		cfgPath := filepath.Join(home, ".claude.json")
		entry := map[string]any{
			"type":    "stdio",
			"command": binPath,
			"args":    []string{"mcp"},
		}
		return upsertJSONMCPServers(harnessID, installed, cfgPath, "mcpServers", serverName, entry,
			"Claude Code prompts for tool approval unless explicitly allowlisted by the user.", dryRun)

	case "codex":
		cfgPath := filepath.Join(home, ".codex", "config.toml")
		return upsertCodexMCPServer(harnessID, installed, cfgPath, serverName, binPath, dryRun)

	case "opencode":
		cfgDir := filepath.Join(home, ".config", "opencode")
		jsoncPath := filepath.Join(cfgDir, "opencode.jsonc")
		jsonPath := filepath.Join(cfgDir, "opencode.json")
		if _, err := os.Stat(jsonPath); os.IsNotExist(err) {
			if _, errC := os.Stat(jsoncPath); errC == nil {
				return mcpRegisterEntry{
					Harness:    harnessID,
					Installed:  installed,
					Action:     "register",
					Status:     "manual_only",
					ConfigPath: jsoncPath,
					TrustNote:  "opencode.jsonc may contain comments; refusing lossy rewrite. Add the snippet manually.",
					Snippet: map[string]any{
						"mcp": map[string]any{
							serverName: map[string]any{
								"type":    "local",
								"command": []string{binPath, "mcp"},
								"enabled": true,
							},
						},
					},
				}
			}
		}
		entry := map[string]any{
			"type":    "local",
			"command": []string{binPath, "mcp"},
			"enabled": true,
		}
		return upsertJSONMCPServers(harnessID, installed, jsonPath, "mcp", serverName, entry,
			"OpenCode exposes local stdio MCP tools under its configured permission rules.", dryRun)

	case "cursor":
		cfgPath := filepath.Join(home, ".cursor", "mcp.json")
		return upsertJSONMCPServers(harnessID, installed, cfgPath, "mcpServers", serverName, stdioSnippet,
			"Cursor requires user confirmation/trust in UI before enabling newly added MCP servers.", dryRun)

	case "qwen":
		cfgPath := filepath.Join(home, ".qwen", "settings.json")
		entry := map[string]any{
			"command": binPath,
			"args":    []string{"mcp"},
			"trust":   false,
		}
		return upsertJSONMCPServers(harnessID, installed, cfgPath, "mcpServers", serverName, entry,
			"Qwen Code entry written with trust=false so tool calls require explicit user approval.", dryRun)

	case "kimi":
		cfgPath := filepath.Join(home, ".kimi", "mcp.json")
		return upsertJSONMCPServers(harnessID, installed, cfgPath, "mcpServers", serverName, stdioSnippet,
			"Kimi Code loads stdio MCP servers from ~/.kimi/mcp.json without auto-approval.", dryRun)

	case "pi":
		return mcpRegisterEntry{
			Harness:   harnessID,
			Installed: installed,
			Action:    "register",
			Status:    "manual_only",
			TrustNote: "Pi (oh-my-pi) has no single standard MCP config file; configure via its MCP extension or use `jh --agent` CLI directly.",
			Snippet:   stdioSnippet,
		}

	default:
		return mcpRegisterEntry{
			Harness:   harnessID,
			Installed: installed,
			Action:    "register",
			Status:    "error",
			Error:     fmt.Sprintf("unsupported harness for MCP registration: %s", harnessID),
		}
	}
}

func unregisterMCPInHarness(reg *harness.Registry, harnessID, serverName string, dryRun bool) mcpRegisterEntry {
	home, _ := os.UserHomeDir()
	installed := false
	if ad, err := reg.Get(harnessID); err == nil {
		ok, _, _ := ad.Detect()
		installed = ok
	}

	switch harnessID {
	case "antigravity":
		return removeJSONMCPServer(harnessID, installed, filepath.Join(home, ".gemini", "config", "mcp_config.json"), "mcpServers", serverName, dryRun)
	case "claude":
		return removeJSONMCPServer(harnessID, installed, filepath.Join(home, ".claude.json"), "mcpServers", serverName, dryRun)
	case "codex":
		return removeCodexMCPServer(harnessID, installed, filepath.Join(home, ".codex", "config.toml"), serverName, dryRun)
	case "opencode":
		return removeJSONMCPServer(harnessID, installed, filepath.Join(home, ".config", "opencode", "opencode.json"), "mcp", serverName, dryRun)
	case "cursor":
		return removeJSONMCPServer(harnessID, installed, filepath.Join(home, ".cursor", "mcp.json"), "mcpServers", serverName, dryRun)
	case "qwen":
		return removeJSONMCPServer(harnessID, installed, filepath.Join(home, ".qwen", "settings.json"), "mcpServers", serverName, dryRun)
	case "kimi":
		return removeJSONMCPServer(harnessID, installed, filepath.Join(home, ".kimi", "mcp.json"), "mcpServers", serverName, dryRun)
	case "pi":
		return mcpRegisterEntry{
			Harness:   harnessID,
			Installed: installed,
			Action:    "unregister",
			Status:    "manual_only",
			TrustNote: "Pi has no standard MCP config file to modify.",
		}
	default:
		return mcpRegisterEntry{
			Harness:   harnessID,
			Installed: installed,
			Action:    "unregister",
			Status:    "error",
			Error:     fmt.Sprintf("unsupported harness: %s", harnessID),
		}
	}
}

func upsertJSONMCPServers(harnessID string, installed bool, cfgPath, topKey, serverName string, entry map[string]any, trustNote string, dryRun bool) mcpRegisterEntry {
	res := mcpRegisterEntry{
		Harness:    harnessID,
		Installed:  installed,
		Action:     "register",
		ConfigPath: cfgPath,
		TrustNote:  trustNote,
		Snippet:    map[string]any{topKey: map[string]any{serverName: entry}},
	}
	if dryRun {
		res.Status = "dry_run"
		return res
	}

	root := map[string]any{}
	if raw, err := os.ReadFile(cfgPath); err == nil && len(strings.TrimSpace(string(raw))) > 0 {
		if err := json.Unmarshal(raw, &root); err != nil {
			res.Status = "error"
			res.Error = fmt.Sprintf("invalid JSON in %s: %v", cfgPath, err)
			return res
		}
	}
	servers, ok := root[topKey].(map[string]any)
	if !ok || servers == nil {
		servers = map[string]any{}
	}
	_, existed := servers[serverName]
	servers[serverName] = entry
	root[topKey] = servers

	b, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		res.Status = "error"
		res.Error = err.Error()
		return res
	}
	b = append(b, '\n')
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		res.Status = "error"
		res.Error = err.Error()
		return res
	}
	if err := writeAtomicMode(cfgPath, b, 0o600); err != nil {
		res.Status = "error"
		res.Error = err.Error()
		return res
	}
	if existed {
		res.Status = "updated"
	} else {
		res.Status = "registered"
	}
	return res
}

func removeJSONMCPServer(harnessID string, installed bool, cfgPath, topKey, serverName string, dryRun bool) mcpRegisterEntry {
	res := mcpRegisterEntry{
		Harness:    harnessID,
		Installed:  installed,
		Action:     "unregister",
		ConfigPath: cfgPath,
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		res.Status = "not_found"
		return res
	}
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		res.Status = "error"
		res.Error = fmt.Sprintf("invalid JSON in %s: %v", cfgPath, err)
		return res
	}
	servers, ok := root[topKey].(map[string]any)
	if !ok || servers == nil {
		res.Status = "not_found"
		return res
	}
	if _, exists := servers[serverName]; !exists {
		res.Status = "not_found"
		return res
	}
	if dryRun {
		res.Status = "dry_run"
		return res
	}
	delete(servers, serverName)
	root[topKey] = servers
	b, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		res.Status = "error"
		res.Error = err.Error()
		return res
	}
	b = append(b, '\n')
	if err := writeAtomicMode(cfgPath, b, 0o600); err != nil {
		res.Status = "error"
		res.Error = err.Error()
		return res
	}
	res.Status = "removed"
	return res
}

func codexSectionHeader(serverName string) string {
	return fmt.Sprintf("[mcp_servers.%s]", serverName)
}

func upsertCodexMCPServer(harnessID string, installed bool, cfgPath, serverName, binPath string, dryRun bool) mcpRegisterEntry {
	header := codexSectionHeader(serverName)
	block := fmt.Sprintf("%s\ncommand = %q\nargs = [\"mcp\"]\nenabled = true\n", header, binPath)
	res := mcpRegisterEntry{
		Harness:    harnessID,
		Installed:  installed,
		Action:     "register",
		ConfigPath: cfgPath,
		TrustNote:  "Codex loads [mcp_servers.<name>] from ~/.codex/config.toml; execution follows Codex approval policy.",
		Snippet:    map[string]any{"toml": block},
	}
	if dryRun {
		res.Status = "dry_run"
		return res
	}

	existing := ""
	if raw, err := os.ReadFile(cfgPath); err == nil {
		existing = string(raw)
	}
	updated, replaced := replaceOrAppendTomlSection(existing, header, block)
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		res.Status = "error"
		res.Error = err.Error()
		return res
	}
	if err := writeAtomicMode(cfgPath, []byte(updated), 0o600); err != nil {
		res.Status = "error"
		res.Error = err.Error()
		return res
	}
	if replaced {
		res.Status = "updated"
	} else {
		res.Status = "registered"
	}
	return res
}

func removeCodexMCPServer(harnessID string, installed bool, cfgPath, serverName string, dryRun bool) mcpRegisterEntry {
	res := mcpRegisterEntry{
		Harness:    harnessID,
		Installed:  installed,
		Action:     "unregister",
		ConfigPath: cfgPath,
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		res.Status = "not_found"
		return res
	}
	header := codexSectionHeader(serverName)
	cleaned, found := removeTomlSection(string(raw), header)
	if !found {
		res.Status = "not_found"
		return res
	}
	if dryRun {
		res.Status = "dry_run"
		return res
	}
	if err := writeAtomicMode(cfgPath, []byte(cleaned), 0o600); err != nil {
		res.Status = "error"
		res.Error = err.Error()
		return res
	}
	res.Status = "removed"
	return res
}

func replaceOrAppendTomlSection(content, header, block string) (string, bool) {
	lines := strings.Split(content, "\n")
	start, end := findTomlSectionBounds(lines, header)
	if start >= 0 {
		var out []string
		out = append(out, lines[:start]...)
		out = append(out, strings.Split(strings.TrimRight(block, "\n"), "\n")...)
		out = append(out, lines[end:]...)
		joined := strings.Join(out, "\n")
		if !strings.HasSuffix(joined, "\n") {
			joined += "\n"
		}
		return joined, true
	}
	trimmed := strings.TrimRight(content, "\n")
	if trimmed == "" {
		return block, false
	}
	return trimmed + "\n\n" + block, false
}

func removeTomlSection(content, header string) (string, bool) {
	lines := strings.Split(content, "\n")
	start, end := findTomlSectionBounds(lines, header)
	if start < 0 {
		return content, false
	}
	var out []string
	out = append(out, lines[:start]...)
	out = append(out, lines[end:]...)
	joined := strings.TrimSpace(strings.Join(out, "\n"))
	if joined != "" {
		joined += "\n"
	}
	return joined, true
}

func findTomlSectionBounds(lines []string, header string) (int, int) {
	start := -1
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if start < 0 {
			if t == header {
				start = i
			}
			continue
		}
		if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
			return start, i
		}
	}
	if start >= 0 {
		return start, len(lines)
	}
	return -1, -1
}

func runHarnessMCPRegister(reg *harness.Registry, action string, args []string) int {
	var hName string
	var all bool
	var dryRun bool
	serverName := mcpServerName
	binPath := defaultJHBinaryPath()

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--harness", "-H":
			if i+1 < len(args) {
				i++
				hName = args[i]
			}
		case "--all":
			all = true
		case "--dry-run":
			dryRun = true
		case "--name":
			if i+1 < len(args) {
				i++
				serverName = strings.TrimSpace(args[i])
			}
		case "--command":
			if i+1 < len(args) {
				i++
				binPath = strings.TrimSpace(args[i])
			}
		case "--help", "-h":
			return outUsageHelp("Usage: jh [--agent] harness mcp <register|unregister> [--harness H | --all] [--name james-herdr] [--command PATH] [--dry-run]")
		default:
			if strings.HasPrefix(args[i], "-") {
				return outErr("usage", fmt.Sprintf("Unknown flag: %s", args[i]))
			}
			if hName == "" {
				hName = args[i]
			}
		}
	}
	if serverName == "" {
		return outErr("usage", "Server name cannot be empty")
	}

	var targets []string
	if all {
		targets = knownMCPRegisterHarnesses()
	} else if hName != "" {
		targets = []string{strings.ToLower(strings.TrimSpace(hName))}
	} else {
		ad, err := reg.Get("")
		if err != nil {
			return harnessErr(err)
		}
		targets = []string{ad.ID()}
	}

	results := make([]mcpRegisterEntry, 0, len(targets))
	for _, id := range targets {
		if all {
			if ad, err := reg.Get(id); err == nil {
				if ok, _, _ := ad.Detect(); !ok {
					results = append(results, mcpRegisterEntry{
						Harness:   id,
						Installed: false,
						Action:    action,
						Status:    "skipped_not_installed",
					})
					continue
				}
			}
		}
		if action == "unregister" {
			results = append(results, unregisterMCPInHarness(reg, id, serverName, dryRun))
		} else {
			results = append(results, registerMCPInHarness(reg, id, serverName, binPath, dryRun))
		}
	}

	if agentMode {
		return outOK(map[string]any{
			"action":  action,
			"name":    serverName,
			"command": binPath,
			"dryRun":  dryRun,
			"results": results,
		}, "")
	}
	for _, r := range results {
		extra := r.ConfigPath
		if r.Error != "" {
			extra = r.Error
		}
		fmt.Printf("%-12s  %-22s  %s\n", r.Harness, r.Status, extra)
	}
	return 0
}
