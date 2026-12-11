package harness

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestOpenCodeBuildLaunchPromptFlag(t *testing.T) {
	a := &OpenCodeAdapter{BinPath: "/usr/bin/opencode"}
	spec, err := a.BuildLaunch(LaunchRequest{Model: "openai/gpt-5", Prompt: "hello world", Cwd: "/tmp/proj"})
	if err != nil {
		t.Fatal(err)
	}
	// v2 TUI: no -m/--model at top level; prompt must use -p, never positional.
	want := []string{"/usr/bin/opencode", "-p", "hello world"}
	if !reflect.DeepEqual(spec.Argv, want) {
		t.Errorf("argv = %v, want %v", spec.Argv, want)
	}
	if spec.PromptArg != "" {
		t.Errorf("PromptArg = %q, want empty (prompt belongs in argv for opencode)", spec.PromptArg)
	}
	if spec.Harness != "opencode" || spec.Cwd != "/tmp/proj" {
		t.Errorf("spec = %+v", spec)
	}
}

func TestOpenCodeBuildResume(t *testing.T) {
	a := &OpenCodeAdapter{BinPath: "opencode"}
	spec, err := a.BuildResume("ses_abc123", LaunchRequest{Model: "openai/gpt-5", Prompt: "continue please", Cwd: "/tmp/proj"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"opencode", "-s", "ses_abc123", "-p", "continue please"}
	if !reflect.DeepEqual(spec.Argv, want) {
		t.Errorf("argv = %v, want %v", spec.Argv, want)
	}
	if _, err := a.BuildResume("", LaunchRequest{}); err == nil {
		t.Error("expected error for empty conversation ID")
	}
}

func TestParseOpenCodeModelsOutput(t *testing.T) {
	raw := "openai/gpt-5\n\nanthropic/claude-sonnet-4-5 #variant\nnot a model line\ngoogle/gemini-2.5-flash\n"
	models := parseOpenCodeModelsOutput(raw, "openai/gpt-5")
	if len(models) != 2 {
		t.Fatalf("expected 2 models, got %+v", models)
	}
	if models[0].ID != "openai/gpt-5" || !models[0].Default || models[0].Harness != "opencode" {
		t.Errorf("first model = %+v", models[0])
	}
	if models[1].ID != "google/gemini-2.5-flash" || models[1].Default {
		t.Errorf("second model = %+v", models[1])
	}
}

func TestParseOpenCodeSessionList(t *testing.T) {
	raw := "ses_abc\tMy Title\t12/10/2026, 1:23:20 PM\nses_def\tSecond\t12/9/2026, 9:00:00 AM\nnoise line\n"
	convs := parseOpenCodeSessionList(raw, "/tmp/proj")
	if len(convs) != 2 {
		t.Fatalf("expected 2 conversations, got %+v", convs)
	}
	if convs[0].ID != "ses_abc" || convs[0].Title != "My Title" || convs[0].Harness != "opencode" {
		t.Errorf("first = %+v", convs[0])
	}
	if !strings.HasPrefix(convs[0].UpdatedAt, "2026-12-10T") {
		t.Errorf("updatedAt = %q, want 2026-12-10T...", convs[0].UpdatedAt)
	}
	if len(convs[0].Workspaces) != 1 || convs[0].Workspaces[0] != "/tmp/proj" {
		t.Errorf("workspaces = %v", convs[0].Workspaces)
	}
}

func TestOpenCodeListMCPBothShapes(t *testing.T) {
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "config")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	global := `{
  "$schema": "https://opencode.ai/config.json",
  "model": "openai/gpt-5",
  "mcp": {
    "servers": {
      "remote-one": { "type": "remote", "url": "https://example.com/mcp", "enabled": true },
      "local-one": { "type": "local", "command": ["/usr/bin/foo", "--bar"], "enabled": false }
    }
  }
}`
	if err := os.WriteFile(filepath.Join(cfgDir, "opencode.json"), []byte(global), 0o644); err != nil {
		t.Fatal(err)
	}
	proj := filepath.Join(tmp, "proj")
	if err := os.MkdirAll(filepath.Join(proj, ".opencode"), 0o755); err != nil {
		t.Fatal(err)
	}
	legacy := `{
  // legacy v1 shape + JSONC comment + trailing comma
  "mcp": {
    "legacy-one": { "command": ["node", "server.js"] },
  }
}`
	if err := os.WriteFile(filepath.Join(proj, ".opencode", "opencode.json"), []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}

	a := &OpenCodeAdapter{ConfigDir: cfgDir, BinPath: "opencode"}
	servers, err := a.listMCPIn(proj)
	if err != nil {
		t.Fatal(err)
	}
	if len(servers) != 3 {
		t.Fatalf("expected 3 MCP servers, got %+v", servers)
	}
	byName := map[string]MCPServer{}
	for _, s := range servers {
		byName[s.Name] = s
	}
	if s := byName["remote-one"]; s.Type != "http" || s.URL == "" || !s.Enabled {
		t.Errorf("remote-one = %+v", s)
	}
	if s := byName["local-one"]; s.Type != "stdio" || s.Command != "/usr/bin/foo" || len(s.Args) != 1 || s.Args[0] != "--bar" || s.Enabled {
		t.Errorf("local-one = %+v", s)
	}
	if s := byName["legacy-one"]; s.Command != "node" || !s.Enabled {
		t.Errorf("legacy-one = %+v", s)
	}

	pol, err := a.GetPolicy()
	if err != nil {
		t.Fatal(err)
	}
	if pol.DefaultModel != "openai/gpt-5" {
		t.Errorf("default model = %q", pol.DefaultModel)
	}
}

func TestOpenCodeSetMCPEnabledAndPolicy(t *testing.T) {
	tmp := t.TempDir()
	path := filepath.Join(tmp, "opencode.json")
	initial := `{"$schema":"https://opencode.ai/config.json","mcp":{"cockpit-test":{"type":"local","command":["/bin/false"],"enabled":true}}}`
	if err := os.WriteFile(path, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}
	a := &OpenCodeAdapter{ConfigDir: tmp, BinPath: "opencode"}
	if err := a.SetMCPEnabled("cockpit-test", false); err != nil {
		t.Fatal(err)
	}
	servers, err := a.listMCPIn("")
	if err != nil {
		t.Fatal(err)
	}
	if len(servers) != 1 || servers[0].Enabled {
		t.Fatalf("expected disabled legacy server, got %+v", servers)
	}
	if _, err := a.SetPolicy("model", "anthropic/claude-sonnet-4-5"); err != nil {
		t.Fatal(err)
	}
	pol, err := a.GetPolicy()
	if err != nil {
		t.Fatal(err)
	}
	if pol.DefaultModel != "anthropic/claude-sonnet-4-5" {
		t.Errorf("default model after set = %q", pol.DefaultModel)
	}
	if _, err := a.SetPolicy("sandbox", "on"); err != ErrNotSupported {
		t.Errorf("unsupported policy key err = %v, want ErrNotSupported", err)
	}
}

func TestOpenCodeCapabilities(t *testing.T) {
	a := NewOpenCodeAdapter()
	info := a.Info()
	if info.ID != "opencode" || info.Name != "OpenCode" || info.Binary != "opencode" {
		t.Errorf("info = %+v", info)
	}
	c := info.Capabilities
	if !c.Conversations || !c.Models || !c.MCP || !c.Skills || !c.Rules || !c.Policies || !c.Subagents || !c.Usage {
		t.Errorf("expected core capabilities, got %+v", c)
	}
	if c.Artifacts || c.Plugins {
		t.Errorf("unsupported capabilities should be false, got %+v", c)
	}
}
