package harness

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// AntigravityAdapter implements Adapter for Google Antigravity CLI (`agy`).
type AntigravityAdapter struct {
	CLIDir    string // default: ~/.gemini/antigravity-cli
	ConfigDir string // default: ~/.gemini/config
	GeminiDir string // default: ~/.gemini
	CacheDir  string // default: ~/.cache/james-herdr
	Meta      *MetaStore
	BinPath   string // optional override for tests
}

func NewAntigravityAdapter() *AntigravityAdapter {
	h := homeDir()
	return &AntigravityAdapter{
		CLIDir:    filepath.Join(h, ".gemini", "antigravity-cli"),
		ConfigDir: filepath.Join(h, ".gemini", "config"),
		GeminiDir: filepath.Join(h, ".gemini"),
		CacheDir:  jamesCacheDir(),
		Meta:      DefaultMetaStore(),
	}
}

func (a *AntigravityAdapter) ID() string { return "antigravity" }

func (a *AntigravityAdapter) Detect() (bool, string, string) {
	if a.BinPath != "" {
		return true, a.BinPath, ""
	}
	ok, p := DetectRealBinary("agy", "antigravity-cli")
	if !ok {
		return false, "", ""
	}
	return true, p, ""
}

func (a *AntigravityAdapter) bin() string {
	if a.BinPath != "" {
		return a.BinPath
	}
	if ok, p, _ := a.Detect(); ok && p != "" {
		return p
	}
	return "agy"
}

func (a *AntigravityAdapter) Info() HarnessInfo {
	installed, binPath, ver := a.Detect()
	return HarnessInfo{
		ID:        a.ID(),
		Name:      "Antigravity",
		Binary:    "agy",
		BinPath:   binPath,
		Installed: installed,
		Version:   ver,
		Capabilities: Capabilities{
			Conversations:      true,
			ConversationSearch: true,
			Artifacts:          true,
			Subagents:          true,
			Plugins:            true,
			Skills:             true,
			Rules:              true,
			MCP:                true,
			Policies:           true,
			Models:             true,
			Usage:              true,
			FileTimeline:       true,
			Schedules:          true,
		},
	}
}

type modelCacheDoc struct {
	UpdatedAt int64       `json:"updatedAt"`
	Models    []ModelInfo `json:"models"`
}

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;]*[a-zA-Z]`)

func (a *AntigravityAdapter) ListModels(refresh bool) ([]ModelInfo, error) {
	cachePath := filepath.Join(a.CacheDir, "models-antigravity.json")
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

	out, err := runQuickCmd(12*time.Second, a.bin(), "models")
	if err != nil && strings.TrimSpace(out) == "" {
		return nil, fmt.Errorf("failed to list Antigravity models: %w", err)
	}

	defModel := ""
	if pol, err := a.GetPolicy(); err == nil && pol != nil {
		defModel = pol.DefaultModel
	}

	models := parseAgyModelsOutput(out, defModel)
	if len(models) > 0 {
		doc := modelCacheDoc{UpdatedAt: time.Now().UnixMilli(), Models: models}
		if b, err := json.MarshalIndent(doc, "", "  "); err == nil {
			_ = writeAtomic(cachePath, append(b, '\n'))
		}
	}
	return models, nil
}

func parseAgyModelsOutput(raw, defaultModel string) []ModelInfo {
	cleaned := ansiRe.ReplaceAllString(raw, "")
	var models []ModelInfo
	seen := map[string]bool{}
	for _, line := range strings.Split(cleaned, "\n") {
		// Handle carriage returns left by spinner frames
		if idx := strings.LastIndex(line, "\r"); idx >= 0 {
			line = line[idx+1:]
		}
		line = strings.TrimSpace(line)
		if line == "" || strings.Contains(line, "Fetching available models") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		id := fields[0]
		if !strings.Contains(id, "-") || seen[id] {
			continue
		}
		seen[id] = true
		label := strings.TrimSpace(strings.TrimPrefix(line, id))
		isDef := defaultModel != "" && (strings.EqualFold(id, defaultModel) || strings.EqualFold(label, defaultModel))
		models = append(models, ModelInfo{
			ID:      id,
			Label:   label,
			Harness: "antigravity",
			Default: isDef,
		})
	}
	return models
}

func (a *AntigravityAdapter) BuildLaunch(req LaunchRequest) (LaunchSpec, error) {
	argv := []string{a.bin()}
	if req.Model != "" {
		argv = append(argv, "--model", req.Model)
	}
	if req.Mode != "" {
		argv = append(argv, "--mode", req.Mode)
	}
	if req.Effort != "" {
		argv = append(argv, "--effort", req.Effort)
	}
	if req.Sandbox {
		argv = append(argv, "--sandbox")
	}
	if req.SkipPerms {
		argv = append(argv, "--dangerously-skip-permissions")
	}
	for _, dir := range req.ExtraDirs {
		if d := normPath(dir); d != "" {
			argv = append(argv, "--add-dir", d)
		}
	}
	if req.Prompt != "" {
		argv = append(argv, "-i", req.Prompt)
	}
	return LaunchSpec{
		Harness: a.ID(),
		Argv:    argv,
		Cwd:     normPath(req.Cwd),
	}, nil
}

func (a *AntigravityAdapter) BuildResume(convID string, req LaunchRequest) (LaunchSpec, error) {
	if strings.TrimSpace(convID) == "" {
		return LaunchSpec{}, fmt.Errorf("conversation ID is required")
	}
	argv := []string{a.bin(), "--resume", convID}
	if req.Model != "" {
		argv = append(argv, "--model", req.Model)
	}
	if req.Mode != "" {
		argv = append(argv, "--mode", req.Mode)
	}
	if req.Effort != "" {
		argv = append(argv, "--effort", req.Effort)
	}
	if req.Sandbox {
		argv = append(argv, "--sandbox")
	}
	if req.SkipPerms {
		argv = append(argv, "--dangerously-skip-permissions")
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
