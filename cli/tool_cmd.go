package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type ToolItem struct {
	Name        string `json:"name"`
	Lang        string `json:"lang"`
	Scope       string `json:"scope"` // "general" or project ID
	ProjectName string `json:"projectName,omitempty"`
	Desc        string `json:"desc,omitempty"`
	Entry       string `json:"entry"`
	Bin         string `json:"bin,omitempty"`
	CreatedAt   int64  `json:"createdAt"`
	UpdatedAt   int64  `json:"updatedAt"`
	LastRunAt   int64  `json:"lastRunAt,omitempty"`
	RunCount    int    `json:"runCount,omitempty"`
}

type ToolsDoc struct {
	Version int        `json:"version"`
	Tools   []ToolItem `json:"tools"`
}

var toolNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

func toolsDir() string         { return filepath.Join(dataDir(), "tools") }
func toolsCatalogFile() string { return filepath.Join(toolsDir(), "tools.json") }

func validToolName(name string) bool {
	if !toolNameRe.MatchString(name) || strings.Contains(name, "..") {
		return false
	}
	return true
}

func toolItemDir(scope, name string) string {
	if scope == "" || scope == "general" {
		return filepath.Join(toolsDir(), "general", name)
	}
	return filepath.Join(toolsDir(), "projects", scope, name)
}

func loadTools() ToolsDoc {
	raw, err := os.ReadFile(toolsCatalogFile())
	if err != nil {
		return ToolsDoc{Version: 1, Tools: []ToolItem{}}
	}
	var doc ToolsDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return ToolsDoc{Version: 1, Tools: []ToolItem{}}
	}
	if doc.Version == 0 {
		doc.Version = 1
	}
	if doc.Tools == nil {
		doc.Tools = []ToolItem{}
	}
	return doc
}

func saveTools(doc ToolsDoc) error {
	if err := os.MkdirAll(toolsDir(), 0o755); err != nil {
		return err
	}
	doc.Version = 1
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(toolsCatalogFile(), append(b, '\n'))
}

func normalizeToolLang(raw, filePath string) (string, error) {
	q := strings.ToLower(strings.TrimSpace(raw))
	if q == "" && filePath != "" {
		switch strings.ToLower(filepath.Ext(filePath)) {
		case ".py":
			return "python", nil
		case ".go":
			return "go", nil
		case ".sh":
			return "sh", nil
		case ".bash":
			return "bash", nil
		default:
			return "bin", nil
		}
	}
	switch q {
	case "", "py", "python", "python3":
		return "python", nil
	case "go", "golang":
		return "go", nil
	case "bash":
		return "bash", nil
	case "sh", "shell":
		return "sh", nil
	case "bin", "exec", "executable", "script":
		return "bin", nil
	default:
		return "", fmt.Errorf("unsupported tool language %q (supported: python, go, bash, sh, bin)", raw)
	}
}

func findGoBin() string {
	if p, err := exec.LookPath("go"); err == nil {
		return p
	}
	fallback := filepath.Join(homeDir(), ".local", "share", "mise", "installs", "go", "1.27.4", "bin", "go")
	if _, err := os.Stat(fallback); err == nil {
		return fallback
	}
	return ""
}

func findPythonBin() string {
	if p, err := exec.LookPath("python3"); err == nil {
		return p
	}
	if p, err := exec.LookPath("python"); err == nil {
		return p
	}
	return ""
}

func resolveToolScope(general bool, projArg string) (scope string, projName string, err error) {
	if general {
		return "general", "", nil
	}
	if projArg != "" {
		doc := loadProjects()
		idx := findProjectIdx(doc, projArg)
		if idx < 0 {
			return "", "", fmt.Errorf("project not found: %s", projArg)
		}
		return doc.Projects[idx].ID, doc.Projects[idx].Name, nil
	}
	if p := findProjectForContext("", ""); p != nil {
		return p.ID, p.Name, nil
	}
	return "general", "", nil
}

func findToolIndex(doc ToolsDoc, name string, general bool, projArg string) (int, error) {
	q := strings.ToLower(strings.TrimSpace(name))
	if general {
		for i, t := range doc.Tools {
			if t.Scope == "general" && strings.ToLower(t.Name) == q {
				return i, nil
			}
		}
		return -1, nil
	}
	if projArg != "" {
		pdoc := loadProjects()
		idx := findProjectIdx(pdoc, projArg)
		if idx < 0 {
			return -1, fmt.Errorf("project not found: %s", projArg)
		}
		pid := pdoc.Projects[idx].ID
		for i, t := range doc.Tools {
			if t.Scope == pid && strings.ToLower(t.Name) == q {
				return i, nil
			}
		}
		return -1, nil
	}
	if p := findProjectForContext("", ""); p != nil {
		for i, t := range doc.Tools {
			if t.Scope == p.ID && strings.ToLower(t.Name) == q {
				return i, nil
			}
		}
	}
	for i, t := range doc.Tools {
		if t.Scope == "general" && strings.ToLower(t.Name) == q {
			return i, nil
		}
	}
	for i, t := range doc.Tools {
		if strings.ToLower(t.Name) == q {
			return i, nil
		}
	}
	return -1, nil
}

func defaultToolTemplate(name, lang, desc string) string {
	switch lang {
	case "go":
		return fmt.Sprintf(`package main

import (
	"encoding/json"
	"fmt"
	"os"
)

func main() {
	out := map[string]any{
		"tool": %q,
		"args": os.Args[1:],
	}
	b, _ := json.Marshal(out)
	fmt.Println(string(b))
}
`, name)
	case "bash":
		return fmt.Sprintf("#!/usr/bin/env bash\nset -euo pipefail\n# %s\necho \"running %s with args: $*\"\n", desc, name)
	case "sh":
		return fmt.Sprintf("#!/usr/bin/env sh\nset -eu\n# %s\necho \"running %s with args: $*\"\n", desc, name)
	case "bin":
		return fmt.Sprintf("#!/usr/bin/env sh\nset -eu\n# %s\necho \"running %s with args: $*\"\n", desc, name)
	default: // python
		return fmt.Sprintf(`#!/usr/bin/env python3
"""%s"""
import argparse
import json


def main() -> None:
    parser = argparse.ArgumentParser(description=%q)
    args, unknown = parser.parse_known_args()
    print(json.dumps({"tool": %q, "args": unknown}))


if __name__ == "__main__":
    main()
`, desc, desc, name)
	}
}

func buildGoTool(entry, bin string) error {
	goBin := findGoBin()
	if goBin == "" {
		return fmt.Errorf("go compiler not found in PATH")
	}
	cmd := exec.Command(goBin, "build", "-o", bin, entry)
	cmd.Dir = filepath.Dir(entry)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("go build failed: %s", msg)
	}
	return nil
}

func runTool(args []string) int {
	if len(args) == 0 {
		fmt.Println("Usage: james-herdr tool <list|add|run|rm> [args...]")
		return 1
	}
	sub := args[0]
	rest := args[1:]

	switch sub {
	case "list", "ls":
		var general, all bool
		var projArg string
		for i := 0; i < len(rest); i++ {
			switch rest[i] {
			case "--general", "-g":
				general = true
			case "--all", "-a":
				all = true
			case "--project", "-p":
				if i+1 < len(rest) {
					i++
					projArg = rest[i]
				}
			}
		}

		doc := loadTools()
		var filtered []ToolItem
		if all {
			filtered = doc.Tools
		} else if general {
			for _, t := range doc.Tools {
				if t.Scope == "general" {
					filtered = append(filtered, t)
				}
			}
		} else if projArg != "" {
			pdoc := loadProjects()
			idx := findProjectIdx(pdoc, projArg)
			if idx < 0 {
				return outErr("not_found", fmt.Sprintf("Project not found: %s", projArg))
			}
			pid := pdoc.Projects[idx].ID
			for _, t := range doc.Tools {
				if t.Scope == pid {
					filtered = append(filtered, t)
				}
			}
		} else if cur := findProjectForContext("", ""); cur != nil {
			for _, t := range doc.Tools {
				if t.Scope == cur.ID || t.Scope == "general" {
					filtered = append(filtered, t)
				}
			}
		} else {
			filtered = doc.Tools
		}
		if filtered == nil {
			filtered = []ToolItem{}
		}
		if agentMode {
			return outOK(filtered, "")
		}
		if len(filtered) == 0 {
			fmt.Println("No tools registered. Add one with: jh tool add <name> --lang python|go [--desc \"...\"] [--file <path>]")
			return 0
		}
		for _, t := range filtered {
			scopeTag := "[general]"
			if t.Scope != "general" {
				if t.ProjectName != "" {
					scopeTag = "[" + t.ProjectName + "]"
				} else {
					scopeTag = "[" + t.Scope + "]"
				}
			}
			desc := ""
			if t.Desc != "" {
				desc = " — " + t.Desc
			}
			fmt.Printf("%-20s %-7s %-16s %s%s\n", t.Name, t.Lang, scopeTag, t.Entry, desc)
		}
		return 0

	case "add", "create":
		var name, langRaw, projArg, desc, filePath string
		var general bool
		for i := 0; i < len(rest); i++ {
			switch rest[i] {
			case "--lang", "-l":
				if i+1 < len(rest) {
					i++
					langRaw = rest[i]
				}
			case "--project", "-p":
				if i+1 < len(rest) {
					i++
					projArg = rest[i]
				}
			case "--general", "-g":
				general = true
			case "--desc", "-d":
				if i+1 < len(rest) {
					i++
					desc = rest[i]
				}
			case "--file", "-f":
				if i+1 < len(rest) {
					i++
					filePath = expandHome(rest[i])
				}
			default:
				if !strings.HasPrefix(rest[i], "-") && name == "" {
					name = rest[i]
				}
			}
		}
		if name == "" {
			return outErr("usage", "Usage: james-herdr tool add <name> --lang python|go [--project <p>|--general] [--desc \"...\"] [--file <path>]")
		}
		if !validToolName(name) {
			return outErr("invalid_name", fmt.Sprintf("Invalid tool name %q (use letters, digits, ., _, -)", name))
		}
		lang, err := normalizeToolLang(langRaw, filePath)
		if err != nil {
			return outErr("unsupported_lang", err.Error())
		}
		scope, projName, err := resolveToolScope(general, projArg)
		if err != nil {
			return outErr("not_found", err.Error())
		}

		var content []byte
		if filePath != "" {
			content, err = os.ReadFile(filePath)
			if err != nil {
				return outErr("read_error", fmt.Sprintf("Failed to read file %s: %v", filePath, err))
			}
		} else {
			content = []byte(defaultToolTemplate(name, lang, desc))
		}

		tDir := toolItemDir(scope, name)
		if err := os.MkdirAll(tDir, 0o755); err != nil {
			return outErr("write_error", err.Error())
		}

		var entryName string
		switch lang {
		case "python":
			entryName = "main.py"
		case "go":
			entryName = "main.go"
		case "bash":
			entryName = "main.bash"
		case "sh":
			entryName = "main.sh"
		default:
			if filePath != "" {
				entryName = filepath.Base(filePath)
			} else {
				entryName = name
			}
		}
		entryPath := filepath.Join(tDir, entryName)
		if err := writeAtomic(entryPath, content); err != nil {
			return outErr("write_error", err.Error())
		}
		if lang != "go" {
			_ = os.Chmod(entryPath, 0o755)
		}

		var binPath string
		if lang == "go" {
			binPath = filepath.Join(tDir, name)
			if err := buildGoTool(entryPath, binPath); err != nil {
				return outErr("build_failed", err.Error())
			}
			_ = os.Chmod(binPath, 0o755)
		}

		now := time.Now().UnixMilli()
		doc := loadTools()
		item := ToolItem{
			Name:        name,
			Lang:        lang,
			Scope:       scope,
			ProjectName: projName,
			Desc:        desc,
			Entry:       entryPath,
			Bin:         binPath,
			CreatedAt:   now,
			UpdatedAt:   now,
		}
		replaced := false
		for i := range doc.Tools {
			if doc.Tools[i].Name == name && doc.Tools[i].Scope == scope {
				item.CreatedAt = doc.Tools[i].CreatedAt
				item.LastRunAt = doc.Tools[i].LastRunAt
				item.RunCount = doc.Tools[i].RunCount
				if desc == "" {
					item.Desc = doc.Tools[i].Desc
				}
				doc.Tools[i] = item
				replaced = true
				break
			}
		}
		if !replaced {
			doc.Tools = append(doc.Tools, item)
		}
		if err := saveTools(doc); err != nil {
			return outErr("write_error", err.Error())
		}
		scopeLabel := "general"
		if scope != "general" {
			scopeLabel = projName
			if scopeLabel == "" {
				scopeLabel = scope
			}
		}
		return outOK(item, fmt.Sprintf("Saved %s tool %s (%s) at %s", lang, name, scopeLabel, entryPath))

	case "run":
		var name, projArg string
		var general bool
		var toolArgs []string
		dashIdx := -1
		for i, a := range rest {
			if a == "--" {
				dashIdx = i
				break
			}
		}
		if dashIdx >= 0 {
			pre := rest[:dashIdx]
			toolArgs = append(toolArgs, rest[dashIdx+1:]...)
			for i := 0; i < len(pre); i++ {
				switch pre[i] {
				case "--project", "-p":
					if i+1 < len(pre) {
						i++
						projArg = pre[i]
					}
				case "--general", "-g":
					general = true
				default:
					if !strings.HasPrefix(pre[i], "-") && name == "" {
						name = pre[i]
					}
				}
			}
		} else {
			for i := 0; i < len(rest); i++ {
				a := rest[i]
				if name == "" {
					switch a {
					case "--project", "-p":
						if i+1 < len(rest) {
							i++
							projArg = rest[i]
						}
					case "--general", "-g":
						general = true
					default:
						if !strings.HasPrefix(a, "-") {
							name = a
						}
					}
				} else {
					toolArgs = append(toolArgs, a)
				}
			}
		}
		if name == "" {
			return outErr("usage", "Usage: james-herdr tool run <name> [--project <p>|--general] [-- args...]")
		}

		doc := loadTools()
		idx, err := findToolIndex(doc, name, general, projArg)
		if err != nil {
			return outErr("not_found", err.Error())
		}
		if idx < 0 {
			return outErr("not_found", fmt.Sprintf("Tool not found: %s", name))
		}
		t := doc.Tools[idx]

		var cmd *exec.Cmd
		switch t.Lang {
		case "python":
			py := findPythonBin()
			if py == "" {
				return outErr("runtime_missing", "python3/python not found in PATH")
			}
			cmdArgs := append([]string{t.Entry}, toolArgs...)
			cmd = exec.Command(py, cmdArgs...)
		case "go":
			bin := t.Bin
			if bin == "" {
				bin = filepath.Join(filepath.Dir(t.Entry), t.Name)
			}
			needBuild := false
			binStat, binErr := os.Stat(bin)
			entryStat, entryErr := os.Stat(t.Entry)
			if binErr != nil || (entryErr == nil && entryStat.ModTime().After(binStat.ModTime())) {
				needBuild = true
			}
			if needBuild {
				if err := buildGoTool(t.Entry, bin); err != nil {
					return outErr("build_failed", err.Error())
				}
			}
			cmd = exec.Command(bin, toolArgs...)
		case "bash":
			cmd = exec.Command("bash", append([]string{t.Entry}, toolArgs...)...)
		case "sh":
			cmd = exec.Command("sh", append([]string{t.Entry}, toolArgs...)...)
		default:
			cmd = exec.Command(t.Entry, toolArgs...)
		}

		start := time.Now()
		if !agentMode {
			cmd.Stdin = os.Stdin
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			runErr := cmd.Run()
			doc.Tools[idx].LastRunAt = time.Now().UnixMilli()
			doc.Tools[idx].RunCount++
			_ = saveTools(doc)
			if runErr != nil {
				if exitErr, ok := runErr.(*exec.ExitError); ok {
					return exitErr.ExitCode()
				}
				fmt.Fprintln(os.Stderr, runErr.Error())
				return 1
			}
			return 0
		}

		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		runErr := cmd.Run()
		durMs := time.Since(start).Milliseconds()

		exitCode := 0
		if runErr != nil {
			if exitErr, ok := runErr.(*exec.ExitError); ok {
				exitCode = exitErr.ExitCode()
			} else {
				exitCode = 1
			}
		}

		doc.Tools[idx].LastRunAt = time.Now().UnixMilli()
		doc.Tools[idx].RunCount++
		_ = saveTools(doc)

		outStr := stdout.String()
		errStr := stderr.String()
		payload := map[string]any{
			"name":       t.Name,
			"lang":       t.Lang,
			"scope":      t.Scope,
			"exitCode":   exitCode,
			"durationMs": durMs,
			"stdout":     outStr,
			"stderr":     errStr,
		}
		trimmed := strings.TrimSpace(outStr)
		if trimmed != "" && (strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[")) {
			var parsed any
			if json.Unmarshal([]byte(trimmed), &parsed) == nil {
				payload["json"] = parsed
			}
		}
		if exitCode != 0 {
			msg := strings.TrimSpace(errStr)
			if msg == "" && runErr != nil {
				msg = runErr.Error()
			}
			if msg == "" {
				msg = fmt.Sprintf("tool %s exited with code %d", t.Name, exitCode)
			}
			b, _ := json.Marshal(map[string]any{
				"ok":    false,
				"error": map[string]string{"code": "tool_failed", "message": msg},
				"data":  payload,
			})
			fmt.Println(string(b))
			return exitCode
		}
		return outOK(payload, "")

	case "rm", "remove", "delete":
		var name, projArg string
		var general bool
		for i := 0; i < len(rest); i++ {
			switch rest[i] {
			case "--project", "-p":
				if i+1 < len(rest) {
					i++
					projArg = rest[i]
				}
			case "--general", "-g":
				general = true
			default:
				if !strings.HasPrefix(rest[i], "-") && name == "" {
					name = rest[i]
				}
			}
		}
		if name == "" {
			return outErr("usage", "Usage: james-herdr tool rm <name> [--project <p>|--general]")
		}
		doc := loadTools()
		idx, err := findToolIndex(doc, name, general, projArg)
		if err != nil {
			return outErr("not_found", err.Error())
		}
		if idx < 0 {
			return outErr("not_found", fmt.Sprintf("Tool not found: %s", name))
		}
		removed := doc.Tools[idx]
		_ = os.RemoveAll(toolItemDir(removed.Scope, removed.Name))
		doc.Tools = append(doc.Tools[:idx], doc.Tools[idx+1:]...)
		if err := saveTools(doc); err != nil {
			return outErr("write_error", err.Error())
		}
		return outOK(map[string]any{"removed": removed.Name, "scope": removed.Scope}, fmt.Sprintf("Removed tool %s (%s).", removed.Name, removed.Scope))
	}

	return outErr("unknown_command", fmt.Sprintf("Unknown tool command: %s", sub))
}
