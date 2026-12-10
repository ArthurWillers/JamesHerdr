package harness

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// --- Claude ---

func TestClaudeLaunchResumeArgv(t *testing.T) {
	a := &ClaudeAdapter{BinPath: "/usr/bin/claude"}
	spec, err := a.BuildLaunch(LaunchRequest{Model: "sonnet", Prompt: "hi", Cwd: "/tmp/p"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"/usr/bin/claude", "--model", "sonnet"}; !reflect.DeepEqual(spec.Argv, want) {
		t.Errorf("argv=%v want %v", spec.Argv, want)
	}
	if spec.PromptArg != "hi" {
		t.Errorf("PromptArg=%q want hi", spec.PromptArg)
	}
	res, err := a.BuildResume("conv-1", LaunchRequest{Model: "opus", Cwd: "/tmp/p"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"/usr/bin/claude", "--resume", "conv-1", "--model", "opus"}; !reflect.DeepEqual(res.Argv, want) {
		t.Errorf("resume argv=%v want %v", res.Argv, want)
	}
}

func TestClaudeModelsAndTranscriptAndMCP(t *testing.T) {
	tmp := t.TempDir()
	a := &ClaudeAdapter{
		ClaudeDir:  filepath.Join(tmp, ".claude"),
		ClaudeJSON: filepath.Join(tmp, ".claude.json"),
		BinPath:    "claude",
	}
	writeTestFile(t, a.settingsPath(), `{"model":"claude-sonnet-4-5","permissions":{"defaultMode":"plan","allow":["Bash(ls:*)"],"deny":["Bash(rm:*)"]}}`)
	models, err := a.ListModels(false)
	if err != nil {
		t.Fatal(err)
	}
	if len(models) == 0 || models[0].ID != "claude-sonnet-4-5" || !models[0].Default {
		t.Errorf("models=%+v", models)
	}
	pol, err := a.GetPolicy()
	if err != nil {
		t.Fatal(err)
	}
	if pol.DefaultModel != "claude-sonnet-4-5" || pol.PermissionPreset != "AGENT_PERMISSION_PRESET_PLAN" || len(pol.AllowList) != 1 || len(pol.DenyList) != 1 {
		t.Errorf("policy=%+v", pol)
	}

	transcript := filepath.Join(tmp, "proj", "ses1.jsonl")
	writeTestFile(t, transcript, strings.Join([]string{
		`{"type":"user","sessionId":"ses1","cwd":"/tmp/proj","timestamp":"2026-12-10T10:00:00.000Z","message":{"role":"user","content":"hello claude"}}`,
		`{"type":"custom-title","customTitle":"My Claude Chat","sessionId":"ses1"}`,
		`{"type":"assistant","sessionId":"ses1","cwd":"/tmp/proj","timestamp":"2026-12-10T10:01:00.000Z","message":{"model":"claude-sonnet-4-5","content":[{"type":"text","text":"hi"}]}}`,
	}, "\n"))
	conv := parseClaudeTranscript(transcript)
	if conv == nil || conv.ID != "ses1" || conv.Title != "My Claude Chat" || conv.Preview != "hello claude" {
		t.Fatalf("conv=%+v", conv)
	}
	if len(conv.Workspaces) != 1 || conv.Workspaces[0] != "/tmp/proj" {
		t.Errorf("workspaces=%v", conv.Workspaces)
	}
	if !strings.HasPrefix(conv.UpdatedAt, "2026-12-10T") {
		t.Errorf("updatedAt=%q", conv.UpdatedAt)
	}

	writeTestFile(t, a.ClaudeJSON, `{"mcpServers":{"srv1":{"command":"/usr/bin/foo","args":["--x"],"disabled":true},"web":{"type":"http","url":"https://example.com/mcp"}}}`)
	servers, err := a.ListMCP()
	if err != nil {
		t.Fatal(err)
	}
	if len(servers) != 2 {
		t.Fatalf("servers=%+v", servers)
	}
	if err := a.SetMCPEnabled("srv1", true); err != nil {
		t.Fatal(err)
	}
	servers, _ = a.ListMCP()
	byName := map[string]MCPServer{}
	for _, s := range servers {
		byName[s.Name] = s
	}
	if !byName["srv1"].Enabled || byName["srv1"].Command != "/usr/bin/foo" || len(byName["srv1"].Args) != 1 {
		t.Errorf("srv1=%+v", byName["srv1"])
	}
	if byName["web"].Type != "http" || byName["web"].URL == "" {
		t.Errorf("web=%+v", byName["web"])
	}
}

// --- Codex ---

func TestCodexLaunchResumeArgv(t *testing.T) {
	a := &CodexAdapter{BinPath: "codex"}
	res, err := a.BuildResume("thread-1", LaunchRequest{Model: "gpt-x", Cwd: "/tmp/p"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"codex", "resume", "thread-1", "-m", "gpt-x"}; !reflect.DeepEqual(res.Argv, want) {
		t.Errorf("argv=%v want %v", res.Argv, want)
	}
}

func TestCodexModelsTranscriptMCPAndPolicy(t *testing.T) {
	tmp := t.TempDir()
	a := &CodexAdapter{CodexDir: filepath.Join(tmp, ".codex"), BinPath: "codex"}
	writeTestFile(t, a.configPath(), strings.Join([]string{
		`model = "gpt-main"`,
		`approval_policy = "on-request"`,
		`sandbox_mode = "workspace-write"`,
		``,
		`[mcp_servers.alpha]`,
		`command = "/usr/bin/alpha"`,
		`args = ["--serve"]`,
		``,
		`[mcp_servers.beta]`,
		`url = "https://example.com/mcp"`,
		`enabled = false`,
		``,
	}, "\n"))
	writeTestFile(t, filepath.Join(a.CodexDir, "models_cache.json"), `{"models":[{"slug":"gpt-main"},{"slug":"gpt-mini"}]}`)

	models, err := a.ListModels(false)
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 2 || models[0].ID != "gpt-main" || !models[0].Default || models[1].ID != "gpt-mini" {
		t.Errorf("models=%+v", models)
	}

	servers, err := a.ListMCP()
	if err != nil {
		t.Fatal(err)
	}
	if len(servers) != 2 {
		t.Fatalf("servers=%+v", servers)
	}
	byName := map[string]MCPServer{}
	for _, s := range servers {
		byName[s.Name] = s
	}
	if byName["alpha"].Command != "/usr/bin/alpha" || len(byName["alpha"].Args) != 1 || !byName["alpha"].Enabled {
		t.Errorf("alpha=%+v", byName["alpha"])
	}
	if byName["beta"].Type != "http" || byName["beta"].Enabled {
		t.Errorf("beta=%+v", byName["beta"])
	}
	if err := a.SetMCPEnabled("beta", true); err != nil {
		t.Fatal(err)
	}
	servers, _ = a.ListMCP()
	for _, s := range servers {
		if s.Name == "beta" && !s.Enabled {
			t.Errorf("beta should be enabled after SetMCPEnabled: %+v", s)
		}
	}

	rollout := filepath.Join(tmp, "sessions", "2026", "12", "10", "rollout-2026-12-10T10-00-00-thread-9.jsonl")
	writeTestFile(t, rollout, strings.Join([]string{
		`{"timestamp":"2026-12-10T10:00:00.000Z","type":"session_meta","payload":{"id":"thread-9","cwd":"/tmp/proj","timestamp":"2026-12-10T10:00:00.000Z"}}`,
		`{"timestamp":"2026-12-10T10:00:01.000Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"hello codex"}]}}`,
	}, "\n"))
	conv := parseCodexRollout(rollout)
	if conv == nil || conv.ID != "thread-9" || conv.Preview != "hello codex" || len(conv.Workspaces) != 1 {
		t.Fatalf("conv=%+v", conv)
	}

	pol, err := a.GetPolicy()
	if err != nil {
		t.Fatal(err)
	}
	if pol.DefaultModel != "gpt-main" || !pol.SandboxEnabled {
		t.Errorf("policy=%+v", pol)
	}
	if _, err := a.SetPolicy("permissionPreset", "AGENT_PERMISSION_PRESET_AUTO"); err != nil {
		t.Fatal(err)
	}
	if got := a.tomlTopValues()["approval_policy"]; got != "never" {
		t.Errorf("approval_policy=%q want never", got)
	}
}

// --- Stub harnesses (pi/cursor/kimi/qwen) ---

func TestStubHarnessLaunchAndResumeGuard(t *testing.T) {
	pi := NewPiStubAdapter()
	spec, err := pi.BuildLaunch(LaunchRequest{Model: "m1", Prompt: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"pi", "--model", "m1"}; !reflect.DeepEqual(spec.Argv, want) {
		t.Errorf("argv=%v want %v", spec.Argv, want)
	}
	if _, err := pi.BuildResume("x", LaunchRequest{}); err != ErrNotSupported {
		t.Errorf("resume err=%v want ErrNotSupported", err)
	}
	info := NewCursorStubAdapter().Info()
	if info.ID != "cursor" || info.Binary != "cursor-agent" {
		t.Errorf("cursor info=%+v", info)
	}
	if NewKimiStubAdapter().ID() != "kimi" || NewQwenStubAdapter().ID() != "qwen" {
		t.Error("kimi/qwen ids wrong")
	}
}
