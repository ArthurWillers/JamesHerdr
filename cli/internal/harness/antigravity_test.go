package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newTestAntigravity(t *testing.T) (*AntigravityAdapter, string) {
	t.Helper()
	tmp := t.TempDir()
	ad := &AntigravityAdapter{
		CLIDir:    filepath.Join(tmp, "antigravity-cli"),
		ConfigDir: filepath.Join(tmp, "config"),
		GeminiDir: filepath.Join(tmp, "gemini"),
		CacheDir:  filepath.Join(tmp, "cache"),
		Meta:      &MetaStore{Path: filepath.Join(tmp, "harness-meta.json")},
		BinPath:   "/usr/local/bin/agy",
	}
	return ad, tmp
}

func TestAntigravityLaunchAndResumeSpec(t *testing.T) {
	ad, _ := newTestAntigravity(t)

	spec, err := ad.BuildLaunch(LaunchRequest{
		Model:   "gemini-4-neon-medium",
		Mode:    "plan",
		Effort:  "high",
		Sandbox: true,
		Prompt:  "Inspect architecture",
		Cwd:     "/tmp/demo/",
	})
	if err != nil {
		t.Fatalf("BuildLaunch failed: %v", err)
	}
	got := strings.Join(spec.Argv, " ")
	for _, want := range []string{"/usr/local/bin/agy", "--model gemini-4-neon-medium", "--mode plan", "--effort high", "--sandbox", "-i Inspect architecture"} {
		if !strings.Contains(got, want) {
			t.Errorf("expected argv %q to contain %q", got, want)
		}
	}
	if spec.Cwd != "/tmp/demo" {
		t.Errorf("expected normalized cwd /tmp/demo, got %q", spec.Cwd)
	}

	res, err := ad.BuildResume("conv-123", LaunchRequest{Model: "gemini-4-neon-low"})
	if err != nil {
		t.Fatalf("BuildResume failed: %v", err)
	}
	gotRes := strings.Join(res.Argv, " ")
	if !strings.Contains(gotRes, "--resume conv-123") || !strings.Contains(gotRes, "--model gemini-4-neon-low") {
		t.Errorf("unexpected resume argv: %q", gotRes)
	}
}

func TestParseAgyModelsOutput(t *testing.T) {
	raw := "\r⠋ Fetching available models...\r\x1b[0mgemini-4-neon-medium           Gemini 4 Neon (Medium)\nclaude-opus-5-5-high           Claude Opus 5.5 (High)\n"
	models := parseAgyModelsOutput(raw, "Gemini 4 Neon (Medium)")
	if len(models) != 2 {
		t.Fatalf("expected 2 models, got %d: %+v", len(models), models)
	}
	if !models[0].Default || models[0].ID != "gemini-4-neon-medium" {
		t.Errorf("expected first model to be default gemini-4-neon-medium, got %+v", models[0])
	}
	if models[1].ID != "claude-opus-5-5-high" || models[1].Label != "Claude Opus 5.5 (High)" {
		t.Errorf("unexpected second model: %+v", models[1])
	}
}

func TestAntigravityArtifactsAndTranscriptParsing(t *testing.T) {
	ad, _ := newTestAntigravity(t)
	convID := "conv-abc"
	brain := ad.brainDir(convID)
	if err := os.MkdirAll(filepath.Join(brain, ".system_generated", "logs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(brain, "scratch"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Write a plan artifact + sidecar metadata + scratch file (should be ignored)
	planPath := filepath.Join(brain, "implementation_plan.md")
	_ = os.WriteFile(planPath, []byte("# Plan\n```mermaid\nflowchart LR\nA-->B\n```\n"), 0o644)
	_ = os.WriteFile(planPath+".metadata.json", []byte(`{"summary":"Test plan","userFacing":true,"requestFeedback":true}`), 0o644)
	_ = os.WriteFile(filepath.Join(brain, "scratch", "tmp.txt"), []byte("ignored"), 0o644)

	arts, err := ad.ListArtifacts(convID)
	if err != nil {
		t.Fatalf("ListArtifacts failed: %v", err)
	}
	if len(arts) != 1 {
		t.Fatalf("expected 1 artifact, got %d: %+v", len(arts), arts)
	}
	if arts[0].Kind != "plan" || !arts[0].RequestFeedback || arts[0].Summary != "Test plan" {
		t.Errorf("unexpected artifact metadata: %+v", arts[0])
	}

	content, err := ad.ReadArtifact(convID, "implementation_plan.md")
	if err != nil || !strings.Contains(content.Content, "# Plan") {
		t.Fatalf("ReadArtifact failed: %v, %+v", err, content)
	}
	if _, err := ad.ReadArtifact(convID, "../escape.txt"); err == nil {
		t.Errorf("expected path traversal rejection")
	}

	// Write transcript with model, tokens, subagent, workflow, schedule, write_file, edit_file
	transcript := strings.Join([]string{
		`{"step_index":1,"type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-04T17:28:13Z","model":"gemini-4-neon-medium","input_tokens":1000,"output_tokens":200,"cache_read_tokens":50}`,
		`{"step_index":2,"status":"DONE","created_at":"2026-12-04T17:28:20Z","tool_calls":[{"name":"invoke_subagent","arguments":{"Role":"Code Reviewer","TypeName":"research","Prompt":"Review cli/"}}]}`,
		`{"step_index":3,"status":"DONE","created_at":"2026-12-04T17:28:25Z","tool_calls":[{"name":"run_workflow","arguments":{"Description":"Fan out tests"}}]}`,
		`{"step_index":4,"status":"DONE","created_at":"2026-12-04T17:28:30Z","tool_calls":[{"name":"schedule","arguments":{"CronExpression":"*/5 * * * *","Prompt":"Check CI"}}]}`,
		`{"step_index":5,"status":"DONE","created_at":"2026-12-04T17:28:35Z","tool_calls":[{"name":"write_file","arguments":{"Path":"/tmp/a.go"}},{"name":"edit_file","arguments":{"Path":"/tmp/b.go"}}]}`,
	}, "\n") + "\n"
	_ = os.WriteFile(ad.transcriptPath(convID), []byte(transcript), 0o644)

	subs, err := ad.ListSubagents(convID)
	if err != nil {
		t.Fatalf("ListSubagents failed: %v", err)
	}
	if len(subs) != 3 {
		t.Fatalf("expected 3 subagent/workflow/schedule items, got %d: %+v", len(subs), subs)
	}
	if subs[0].Kind != "subagent" || subs[0].Role != "Code Reviewer" {
		t.Errorf("unexpected subagent item: %+v", subs[0])
	}
	if subs[1].Kind != "workflow" || subs[2].Kind != "schedule" || subs[2].CronExpression != "*/5 * * * *" {
		t.Errorf("unexpected workflow/schedule items: %+v %+v", subs[1], subs[2])
	}

	files, err := ad.ListFileTouches(convID)
	if err != nil {
		t.Fatalf("ListFileTouches failed: %v", err)
	}
	if len(files) != 2 || files[0].Action != "create" || files[1].Action != "edit" {
		t.Errorf("unexpected file touches: %+v", files)
	}
}

func TestAntigravitySkillsAndRulesPrecedence(t *testing.T) {
	ad, tmp := newTestAntigravity(t)
	ws := filepath.Join(tmp, "repo")
	_ = os.MkdirAll(filepath.Join(ws, ".git"), 0o755)
	_ = os.MkdirAll(filepath.Join(ws, ".agents", "skills", "shared-skill"), 0o755)
	_ = os.MkdirAll(filepath.Join(ad.ConfigDir, "skills", "shared-skill"), 0o755)
	_ = os.MkdirAll(filepath.Join(ad.CLIDir, "builtin", "skills", "builtin-one"), 0o755)

	_ = os.WriteFile(filepath.Join(ws, ".agents", "skills", "shared-skill", "SKILL.md"), []byte("---\nname: shared-skill\ndescription: workspace override\n---\n"), 0o644)
	_ = os.WriteFile(filepath.Join(ad.ConfigDir, "skills", "shared-skill", "SKILL.md"), []byte("---\nname: shared-skill\ndescription: global version\n---\n"), 0o644)
	_ = os.WriteFile(filepath.Join(ad.CLIDir, "builtin", "skills", "builtin-one", "SKILL.md"), []byte("---\nname: builtin-one\ndescription: builtin skill\n---\n"), 0o644)

	skills, err := ad.ListSkills(ws)
	if err != nil {
		t.Fatalf("ListSkills failed: %v", err)
	}
	var foundWS, foundGlobalOverridden bool
	for _, s := range skills {
		if s.Name == "shared-skill" && s.Scope == "workspace" && !s.Overridden {
			foundWS = true
		}
		if s.Name == "shared-skill" && s.Scope == "global" && s.Overridden {
			foundGlobalOverridden = true
		}
	}
	if !foundWS || !foundGlobalOverridden {
		t.Errorf("expected workspace skill to override global skill, got: %+v", skills)
	}

	_ = os.MkdirAll(ad.GeminiDir, 0o755)
	_ = os.WriteFile(filepath.Join(ws, "AGENTS.md"), []byte("# Workspace rules\n"), 0o644)
	_ = os.WriteFile(filepath.Join(ad.GeminiDir, "GEMINI.md"), []byte("# Global rules\n"), 0o644)
	rules, err := ad.ListRules(ws)
	if err != nil {
		t.Fatalf("ListRules failed: %v", err)
	}
	if len(rules) < 2 || rules[0].Scope != "workspace" {
		t.Errorf("unexpected rules hierarchy: %+v", rules)
	}
}

func TestAntigravityPolicyReadWrite(t *testing.T) {
	ad, _ := newTestAntigravity(t)
	_ = os.MkdirAll(ad.CLIDir, 0o755)
	_ = os.MkdirAll(ad.ConfigDir, 0o755)
	_ = os.WriteFile(ad.settingsJSONPath(), []byte(`{"model":"Gemini 4 Hydrogen (Medium)","toolPermission":"always-proceed"}`), 0o644)
	_ = os.WriteFile(ad.configJSONPath(), []byte(`{"userSettings":{"enableTerminalSandbox":true,"permissionPreset":"AGENT_PERMISSION_PRESET_AUTO"}}`), 0o644)

	pol, err := ad.GetPolicy()
	if err != nil {
		t.Fatalf("GetPolicy failed: %v", err)
	}
	if pol.DefaultModel != "Gemini 4 Hydrogen (Medium)" || !pol.SandboxEnabled {
		t.Errorf("unexpected initial policy: %+v", pol)
	}

	updated, err := ad.SetPolicy("sandboxEnabled", "false")
	if err != nil {
		t.Fatalf("SetPolicy failed: %v", err)
	}
	if updated.SandboxEnabled {
		t.Errorf("expected sandboxEnabled=false after update")
	}
}

func TestLocalMetaOverlay(t *testing.T) {
	ad, _ := newTestAntigravity(t)
	title := "Custom Title"
	pinned := true
	if err := ad.Meta.Patch("antigravity", "c1", ConvPatch{Title: &title, Pinned: &pinned}); err != nil {
		t.Fatalf("Meta.Patch failed: %v", err)
	}
	c := Conversation{ID: "c1", Title: "Original"}
	e, ok := ad.Meta.Get("antigravity", "c1")
	if !ok {
		t.Fatalf("expected meta entry to exist")
	}
	applyLocalMeta(&c, e)
	if c.Title != "Custom Title" || !c.Pinned {
		t.Errorf("unexpected merged conversation: %+v", c)
	}
}

func TestMatchesFoldersStrictScoping(t *testing.T) {
	h := normPath(homeDir())
	proj := filepath.Join(h, "Code", "JamesHerdr")
	sub := filepath.Join(proj, "cli")
	other := filepath.Join(h, "Code", "james-suite")

	// Chat in ~ must NOT match project under ~/Code/JamesHerdr
	if matchesFolders([]string{h}, []string{proj}) {
		t.Errorf("chat in home dir should not match sub-project %s", proj)
	}
	// Chat in ~/Code/JamesHerdr must NOT match ~ space
	if matchesFolders([]string{proj}, []string{h}) {
		t.Errorf("chat in project %s should not match home space %s", proj, h)
	}
	// Chat in ~ DOES match ~ space
	if !matchesFolders([]string{h}, []string{h}) {
		t.Errorf("chat in home dir should match home space")
	}
	// Chat in project subfolder DOES match project
	if !matchesFolders([]string{sub}, []string{proj}) {
		t.Errorf("chat in subfolder %s should match project %s", sub, proj)
	}
	// Chat in another project must NOT match
	if matchesFolders([]string{other}, []string{proj}) {
		t.Errorf("chat in %s should not match %s", other, proj)
	}
	// Empty workspace must NOT match a project filter
	if matchesFolders([]string{}, []string{proj}) {
		t.Errorf("chat with empty workspaces should not match project filter")
	}
}
