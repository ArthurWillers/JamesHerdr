package main

import (
	"os"
	"path/filepath"
	"strings"

	"james-herdr/internal/harness"
)

type agentCapability struct {
	ModelFlagInTUI bool   `json:"modelFlagInTUI"`
	SupportsResume bool   `json:"supportsResume"`
	PromptMode     string `json:"promptMode"` // "i", "p", "positional", "none"
	MiseTool       string `json:"miseTool,omitempty"`
}

// Single source of truth for per-agent capabilities used by launch-spec and mods.
var agentCapabilities = map[string]agentCapability{
	"antigravity": {ModelFlagInTUI: true, SupportsResume: true, PromptMode: "i", MiseTool: "antigravity-cli"},
	"claude":      {ModelFlagInTUI: true, SupportsResume: true, PromptMode: "positional", MiseTool: "claude"},
	"codex":       {ModelFlagInTUI: true, SupportsResume: true, PromptMode: "positional", MiseTool: "codex"},
	"opencode":    {ModelFlagInTUI: false, SupportsResume: true, PromptMode: "p", MiseTool: "opencode"},
}

type launchSpecRequest struct {
	Harness   string
	Model     string
	Mode      string
	Cwd       string
	Prompt    string
	AIMemory  bool
	ExtraArgs []string
	BaseBin   string
}

type launchSpecResponse struct {
	Harness      string          `json:"harness"`
	Argv         []string        `json:"argv"`
	Cwd          string          `json:"cwd,omitempty"`
	PromptArg    string          `json:"promptArg,omitempty"`
	BinResolved  string          `json:"binResolved,omitempty"`
	Installed    bool            `json:"installed"`
	Capabilities agentCapability `json:"capabilities"`
}

func normalizeLaunchHarness(h string) string {
	switch strings.ToLower(strings.TrimSpace(h)) {
	case "agy", "antigravity", "antigravity-cli":
		return "antigravity"
	case "claude", "claude-code":
		return "claude"
	case "codex":
		return "codex"
	case "opencode", "opencode-ai":
		return "opencode"
	default:
		return strings.ToLower(strings.TrimSpace(h))
	}
}

func isMiseShimDir(dir string) bool {
	clean := filepath.ToSlash(dir)
	return strings.Contains(clean, "mise/shims") || strings.Contains(clean, "mise/command-wrappers")
}

// resolveRealBinary resolves an executable without mise shims/command-wrappers.
// Checks ~/.local/share/mise/installs/<tool>/latest first, then non-mise PATH entries.
func resolveRealBinary(binName, miseTool, envPath, homeDir string) (string, bool) {
	if binName == "" {
		return "", false
	}
	if filepath.IsAbs(binName) {
		if info, err := os.Stat(binName); err == nil && !info.IsDir() && info.Mode()&0111 != 0 {
			return binName, true
		}
		return "", false
	}
	if homeDir != "" {
		tools := []string{}
		if miseTool != "" {
			tools = append(tools, miseTool)
		}
		if miseTool != binName {
			tools = append(tools, binName)
		}
		for _, tool := range tools {
			for _, candidate := range []string{
				filepath.Join(homeDir, ".local/share/mise/installs", tool, "latest", binName),
				filepath.Join(homeDir, ".local/share/mise/installs", tool, "latest", "bin", binName),
			} {
				if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode()&0111 != 0 {
					return candidate, true
				}
			}
		}
	}
	for _, dir := range filepath.SplitList(envPath) {
		if dir == "" || isMiseShimDir(dir) {
			continue
		}
		candidate := filepath.Join(dir, binName)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode()&0111 != 0 {
			return candidate, true
		}
	}
	return "", false
}

func buildLaunchSpec(reg *harness.Registry, req launchSpecRequest, envPath, homeDir string) (launchSpecResponse, error) {
	hID := normalizeLaunchHarness(req.Harness)
	caps, hasCaps := agentCapabilities[hID]
	if !hasCaps {
		caps = agentCapability{ModelFlagInTUI: true, SupportsResume: false, PromptMode: "positional"}
	}
	adapterMode := req.Mode
	if adapterMode == "interactive" || adapterMode == "headless" {
		adapterMode = ""
	}
	hReq := harness.LaunchRequest{
		Model:  req.Model,
		Mode:   adapterMode,
		Cwd:    req.Cwd,
		Prompt: req.Prompt,
	}
	var spec harness.LaunchSpec
	var binName string
	ad, err := reg.Get(hID)
	if err == nil {
		// Do not pass model flag when adapter declares it unsupported in TUI (e.g. OpenCode v2).
		if !caps.ModelFlagInTUI && req.Mode != "headless" {
			hReq.Model = ""
		}
		spec, err = ad.BuildLaunch(hReq)
		if err != nil {
			return launchSpecResponse{}, err
		}
		if len(spec.Argv) > 0 {
			binName = filepath.Base(spec.Argv[0])
		}
	} else {
		binName = req.BaseBin
		if binName == "" {
			binName = hID
		}
		argv := []string{binName}
		if req.Model != "" && caps.ModelFlagInTUI {
			argv = append(argv, "--model", req.Model)
		}
		spec = harness.LaunchSpec{
			Harness:   hID,
			Argv:      argv,
			Cwd:       req.Cwd,
			PromptArg: req.Prompt,
		}
	}
	resolved, installed := resolveRealBinary(binName, caps.MiseTool, envPath, homeDir)
	if len(req.ExtraArgs) > 0 {
		spec.Argv = append(spec.Argv, req.ExtraArgs...)
	}
	if req.AIMemory {
		spec.Argv = append([]string{"ai-memory", "run"}, spec.Argv...)
	}
	return launchSpecResponse{
		Harness:      spec.Harness,
		Argv:         spec.Argv,
		Cwd:          spec.Cwd,
		PromptArg:    spec.PromptArg,
		BinResolved:  resolved,
		Installed:    installed,
		Capabilities: caps,
	}, nil
}

func runHarnessLaunchSpec(reg *harness.Registry, args []string) int {
	var req launchSpecRequest
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--harness", "-H", "--agent":
			if i+1 < len(args) {
				i++
				req.Harness = args[i]
			}
		case "--model":
			if i+1 < len(args) {
				i++
				req.Model = args[i]
			}
		case "--mode":
			if i+1 < len(args) {
				i++
				req.Mode = args[i]
			}
		case "--cwd", "--folder":
			if i+1 < len(args) {
				i++
				req.Cwd = args[i]
			}
		case "--prompt", "--task":
			if i+1 < len(args) {
				i++
				req.Prompt = args[i]
			}
		case "--base-bin":
			if i+1 < len(args) {
				i++
				req.BaseBin = args[i]
			}
		case "--ai-memory":
			req.AIMemory = true
		case "--flag":
			if i+1 < len(args) {
				i++
				req.ExtraArgs = append(req.ExtraArgs, args[i])
			}
		}
	}
	if req.Harness == "" && req.BaseBin == "" {
		return outErr("usage", "Usage: jh --agent harness launch-spec --harness <id> [--model M] [--mode interactive|headless] [--cwd DIR] [--prompt P] [--ai-memory] [--flag F]")
	}
	homeDir, _ := os.UserHomeDir()
	spec, err := buildLaunchSpec(reg, req, os.Getenv("PATH"), homeDir)
	if err != nil {
		return harnessErr(err)
	}
	return outOK(spec, strings.Join(spec.Argv, " "))
}
