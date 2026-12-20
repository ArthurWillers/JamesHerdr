package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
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
	WrapOnly  bool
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

func wrapWithAiMemory(harnessID string, argv []string) []string {
	if len(argv) == 0 {
		return argv
	}
	exe := argv[0]
	nativeArgs := argv[1:]
	out := make([]string, 0, len(nativeArgs)+5)
	out = append(out, "ai-memory", "run")
	if filepath.IsAbs(exe) {
		out = append(out, "--executable", exe)
	}
	targetHarness := normalizeLaunchHarness(harnessID)
	if targetHarness == "" {
		targetHarness = normalizeLaunchHarness(filepath.Base(exe))
	}
	out = append(out, targetHarness)
	out = append(out, nativeArgs...)
	return out
}

func buildLaunchSpec(reg *harness.Registry, req launchSpecRequest, envPath, homeDir string) (launchSpecResponse, error) {
	hID := normalizeLaunchHarness(req.Harness)
	caps, hasCaps := agentCapabilities[hID]
	if !hasCaps {
		caps = agentCapability{ModelFlagInTUI: true, SupportsResume: false, PromptMode: "positional"}
	}
	if req.WrapOnly {
		bin := req.BaseBin
		if bin == "" {
			bin = hID
		}
		binName := filepath.Base(bin)
		resolved, installed := resolveRealBinary(binName, caps.MiseTool, envPath, homeDir)
		argv := make([]string, 0, 1+len(req.ExtraArgs)+2)
		if bin != "" {
			argv = append(argv, bin)
		}
		argv = append(argv, req.ExtraArgs...)
		if req.AIMemory {
			argv = wrapWithAiMemory(hID, argv)
		}
		return launchSpecResponse{
			Harness:      hID,
			Argv:         argv,
			Cwd:          req.Cwd,
			BinResolved:  resolved,
			Installed:    installed,
			Capabilities: caps,
		}, nil
	}
	adapterMode := req.Mode
	if adapterMode == "interactive" || adapterMode == "headless" {
		adapterMode = ""
	}
	isHeadless := req.Mode == "headless"
	hReq := harness.LaunchRequest{
		Model:  req.Model,
		Mode:   adapterMode,
		Cwd:    req.Cwd,
		Prompt: req.Prompt,
	}
	if isHeadless {
		// Headless prompt/model flags are assembled below so adapters keep
		// their interactive conventions untouched.
		hReq.Prompt = ""
		if hID == "opencode" {
			hReq.Model = ""
		}
	}
	var spec harness.LaunchSpec
	var binName string
	ad, err := reg.Get(hID)
	if err == nil {
		// Do not pass model flag when adapter declares it unsupported in TUI (e.g. OpenCode v2).
		if !caps.ModelFlagInTUI && !isHeadless {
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
	if isHeadless {
		spec.PromptArg = ""
		switch hID {
		case "claude", "antigravity":
			if req.Prompt != "" {
				spec.Argv = append(spec.Argv, "-p", req.Prompt)
			}
		case "codex":
			spec.Argv = append(spec.Argv, "exec")
			if req.Prompt != "" {
				spec.Argv = append(spec.Argv, req.Prompt)
			}
		case "opencode":
			// Headless: `opencode run [-m provider/model] <prompt>` (-m only valid after `run`).
			spec.Argv = append(spec.Argv, "run")
			if m := strings.TrimSpace(req.Model); m != "" {
				spec.Argv = append(spec.Argv, "-m", m)
			}
			if req.Prompt != "" {
				spec.Argv = append(spec.Argv, req.Prompt)
			}
		default:
			if req.Prompt != "" {
				spec.Argv = append(spec.Argv, req.Prompt)
			}
		}
	}
	if req.AIMemory {
		spec.Argv = wrapWithAiMemory(hID, spec.Argv)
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

type knownAgentBin struct {
	Bin      string
	Harness  string
	MiseTool string
}

var knownAgentBins = []knownAgentBin{
	{Bin: "agy", Harness: "antigravity", MiseTool: "antigravity-cli"},
	{Bin: "claude", Harness: "claude", MiseTool: "claude"},
	{Bin: "codex", Harness: "codex", MiseTool: "codex"},
	{Bin: "opencode", Harness: "opencode", MiseTool: "opencode"},
	{Bin: "pi", Harness: "pi", MiseTool: "pi"},
	{Bin: "cursor-agent", Harness: "cursor-agent", MiseTool: "cursor-agent"},
	{Bin: "kimi", Harness: "kimi", MiseTool: "kimi-code"},
	{Bin: "qwen", Harness: "qwen", MiseTool: "qwen-code"},
}

type installedAgent struct {
	Bin      string `json:"bin"`
	Harness  string `json:"harness"`
	MiseTool string `json:"miseTool,omitempty"`
	Path     string `json:"path"`
}

func detectInstalledAgents(envPath, homeDir string) []installedAgent {
	out := make([]installedAgent, 0, len(knownAgentBins))
	for _, entry := range knownAgentBins {
		if path, ok := resolveRealBinary(entry.Bin, entry.MiseTool, envPath, homeDir); ok {
			out = append(out, installedAgent{
				Bin:      entry.Bin,
				Harness:  entry.Harness,
				MiseTool: entry.MiseTool,
				Path:     path,
			})
		}
	}
	return out
}

func runHarnessInstalled() int {
	homeDir, _ := os.UserHomeDir()
	searchPath := os.Getenv("PATH")
	extras := []string{"/usr/local/bin", "/usr/bin", "/usr/sbin", "/sbin"}
	if homeDir != "" {
		extras = append([]string{filepath.Join(homeDir, ".local", "bin")}, extras...)
	}
	if searchPath != "" {
		searchPath += string(os.PathListSeparator)
	}
	searchPath += strings.Join(extras, string(os.PathListSeparator))
	items := detectInstalledAgents(searchPath, homeDir)
	bins := make([]string, 0, len(items))
	for _, it := range items {
		bins = append(bins, it.Bin)
	}
	if agentMode {
		return outOK(map[string]any{
			"installed": items,
			"bins":      bins,
		}, strings.Join(bins, "\n"))
	}
	for _, b := range bins {
		fmt.Println(b)
	}
	return 0
}

func runHarnessLaunchSpec(reg *harness.Registry, args []string) int {
	var req launchSpecRequest
	aiMemorySet := false
	execNow := false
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
			aiMemorySet = true
		case "--no-ai-memory":
			req.AIMemory = false
			aiMemorySet = true
		case "--wrap-only":
			req.WrapOnly = true
		case "--exec":
			execNow = true
		case "--flag":
			if i+1 < len(args) {
				i++
				req.ExtraArgs = append(req.ExtraArgs, args[i])
			}
		}
	}
	if !aiMemorySet {
		installed := findAiMemoryBin() != ""
		req.AIMemory = aiMemoryDefaultEnabled(loadConfig(), installed, installed && isAiMemoryRunning())
	}
	if req.Harness == "" && req.BaseBin == "" {
		return outErr("usage", "Usage: jh --agent harness launch-spec --harness <id> [--model M] [--mode interactive|headless] [--cwd DIR] [--prompt P] [--ai-memory|--no-ai-memory] [--wrap-only] [--flag F] [--exec]")
	}
	homeDir, _ := os.UserHomeDir()
	spec, err := buildLaunchSpec(reg, req, os.Getenv("PATH"), homeDir)
	if err != nil {
		return harnessErr(err)
	}
	if execNow {
		return execLaunchSpec(spec, req.AIMemory)
	}
	return outOK(spec, strings.Join(spec.Argv, " "))
}

func execLaunchSpec(spec launchSpecResponse, aiMemory bool) int {
	if len(spec.Argv) == 0 {
		return outErr("launch_error", "empty launch argv")
	}
	exe := spec.Argv[0]
	if !aiMemory && spec.BinResolved != "" {
		exe = spec.BinResolved
	}
	cmd := exec.Command(exe, spec.Argv[1:]...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if spec.Cwd != "" {
		cmd.Dir = spec.Cwd
	}
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return exitErr.ExitCode()
		}
		fmt.Fprintln(os.Stderr, err.Error())
		return 1
	}
	return 0
}
