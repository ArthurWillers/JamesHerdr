package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"james-herdr/internal/harness"
)

func makeExec(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestResolveRealBinarySkipsMiseShims(t *testing.T) {
	tmp := t.TempDir()
	shimDir := filepath.Join(tmp, "mise", "shims")
	wrapDir := filepath.Join(tmp, "mise", "command-wrappers", "bin")
	realDir := filepath.Join(tmp, "usr", "bin")

	makeExec(t, filepath.Join(shimDir, "fakecli"))
	makeExec(t, filepath.Join(wrapDir, "fakecli"))

	envPath := shimDir + string(os.PathListSeparator) + wrapDir
	if got, ok := resolveRealBinary("fakecli", "fakecli", envPath, tmp); ok || got != "" {
		t.Fatalf("expected shims/wrappers to be skipped, got (%q, %v)", got, ok)
	}

	// Non-mise PATH entry succeeds.
	realBin := filepath.Join(realDir, "fakecli")
	makeExec(t, realBin)
	envPath2 := shimDir + string(os.PathListSeparator) + realDir
	if got, ok := resolveRealBinary("fakecli", "fakecli", envPath2, tmp); !ok || got != realBin {
		t.Fatalf("expected real binary %q, got (%q, %v)", realBin, got, ok)
	}

	// mise installs/<tool>/latest takes precedence over PATH.
	miseLatest := filepath.Join(tmp, ".local", "share", "mise", "installs", "mytool", "latest", "fakecli")
	makeExec(t, miseLatest)
	if got, ok := resolveRealBinary("fakecli", "mytool", envPath2, tmp); !ok || got != miseLatest {
		t.Fatalf("expected mise latest %q, got (%q, %v)", miseLatest, got, ok)
	}
}

func TestBuildLaunchSpecByAgent(t *testing.T) {
	reg := newHarnessRegistry()
	tmp := t.TempDir()

	// Antigravity: --model, -i prompt, ai-memory wrapper, interactive mode not leaked.
	agySpec, err := buildLaunchSpec(reg, launchSpecRequest{
		Harness:  "agy",
		Model:    "gemini-pro",
		Mode:     "interactive",
		Prompt:   "hello",
		AIMemory: true,
	}, "", tmp)
	if err != nil {
		t.Fatalf("agy launch-spec: %v", err)
	}
	if agySpec.Harness != "antigravity" {
		t.Fatalf("expected harness antigravity, got %q", agySpec.Harness)
	}
	if agySpec.Argv[0] != "ai-memory" || agySpec.Argv[1] != "run" {
		t.Fatalf("expected ai-memory run prefix, got %v", agySpec.Argv)
	}
	harnessArg := agySpec.Argv[2]
	if harnessArg == "--executable" && len(agySpec.Argv) > 4 {
		harnessArg = agySpec.Argv[4]
	}
	if harnessArg != "antigravity" {
		t.Fatalf("expected canonical harness name 'antigravity' for ai-memory run, got %v", agySpec.Argv)
	}
	if !containsPair(agySpec.Argv, "--model", "gemini-pro") || !containsPair(agySpec.Argv, "-i", "hello") {
		t.Fatalf("expected --model and -i in agy argv, got %v", agySpec.Argv)
	}
	if containsPair(agySpec.Argv, "--mode", "interactive") {
		t.Fatalf("wrapper mode 'interactive' must not leak into agy argv: %v", agySpec.Argv)
	}

	// Codex: -m model, PromptArg preserved.
	codexSpec, err := buildLaunchSpec(reg, launchSpecRequest{
		Harness: "codex",
		Model:   "gpt-5",
		Mode:    "interactive",
		Prompt:  "fix bug",
	}, "", tmp)
	if err != nil {
		t.Fatalf("codex launch-spec: %v", err)
	}
	if !containsPair(codexSpec.Argv, "-m", "gpt-5") || codexSpec.PromptArg != "fix bug" {
		t.Fatalf("unexpected codex spec: %+v", codexSpec)
	}

	// Claude: --model model, extraArgs appended.
	claudeSpec, err := buildLaunchSpec(reg, launchSpecRequest{
		Harness:   "claude",
		Model:     "opus",
		Mode:      "interactive",
		Prompt:    "review",
		ExtraArgs: []string{"--permission-mode", "plan"},
	}, "", tmp)
	if err != nil {
		t.Fatalf("claude launch-spec: %v", err)
	}
	if !containsPair(claudeSpec.Argv, "--model", "opus") || !containsPair(claudeSpec.Argv, "--permission-mode", "plan") {
		t.Fatalf("unexpected claude argv: %v", claudeSpec.Argv)
	}
	if claudeSpec.PromptArg != "review" {
		t.Fatalf("expected claude promptArg 'review', got %q", claudeSpec.PromptArg)
	}

	// OpenCode: model omitted in interactive mode, prompt passed via -p.
	ocSpec, err := buildLaunchSpec(reg, launchSpecRequest{
		Harness: "opencode",
		Model:   "some-model",
		Mode:    "interactive",
		Prompt:  "build",
	}, "", tmp)
	if err != nil {
		t.Fatalf("opencode launch-spec: %v", err)
	}
	if ocSpec.Capabilities.ModelFlagInTUI {
		t.Fatal("expected opencode modelFlagInTUI=false")
	}
	if containsPair(ocSpec.Argv, "--model", "some-model") || containsPair(ocSpec.Argv, "-m", "some-model") {
		t.Fatalf("opencode interactive argv must omit model flag, got %v", ocSpec.Argv)
	}
	if !containsPair(ocSpec.Argv, "-p", "build") {
		t.Fatalf("expected -p build in opencode argv, got %v", ocSpec.Argv)
	}
	if ocSpec.PromptArg != "" {
		t.Fatalf("expected empty promptArg for opencode, got %q", ocSpec.PromptArg)
	}

	// Unknown fallback harness keeps baseBin and default capability shape.
	unkSpec, err := buildLaunchSpec(reg, launchSpecRequest{
		Harness: "custom-agent",
		BaseBin: "custom-bin",
		Model:   "m1",
		Prompt:  "go",
	}, "", tmp)
	if err != nil {
		t.Fatalf("unknown launch-spec: %v", err)
	}
	want := []string{"custom-bin", "--model", "m1"}
	if !reflect.DeepEqual(unkSpec.Argv, want) {
		t.Fatalf("expected %v, got %v", want, unkSpec.Argv)
	}
}

func TestBuildLaunchSpecHeadlessAndExec(t *testing.T) {
	reg := newHarnessRegistry()
	tmp := t.TempDir()

	// Claude headless: -p <prompt>
	claudeSpec, err := buildLaunchSpec(reg, launchSpecRequest{
		Harness: "claude",
		Model:   "opus",
		Mode:    "headless",
		Prompt:  "check status",
	}, "", tmp)
	if err != nil {
		t.Fatalf("claude headless: %v", err)
	}
	if !containsPair(claudeSpec.Argv, "--model", "opus") || !containsPair(claudeSpec.Argv, "-p", "check status") {
		t.Fatalf("unexpected claude headless argv: %v", claudeSpec.Argv)
	}
	if claudeSpec.PromptArg != "" {
		t.Fatalf("expected empty promptArg in headless mode, got %q", claudeSpec.PromptArg)
	}

	// Antigravity headless: -p <prompt> (not -i)
	agySpec, err := buildLaunchSpec(reg, launchSpecRequest{
		Harness: "agy",
		Model:   "gemini-pro",
		Mode:    "headless",
		Prompt:  "run check",
	}, "", tmp)
	if err != nil {
		t.Fatalf("agy headless: %v", err)
	}
	if !containsPair(agySpec.Argv, "--model", "gemini-pro") || !containsPair(agySpec.Argv, "-p", "run check") {
		t.Fatalf("unexpected agy headless argv: %v", agySpec.Argv)
	}
	if containsPair(agySpec.Argv, "-i", "run check") {
		t.Fatalf("headless agy must use -p, not -i: %v", agySpec.Argv)
	}

	// Codex headless: exec <prompt>
	codexSpec, err := buildLaunchSpec(reg, launchSpecRequest{
		Harness: "codex",
		Model:   "gpt-5",
		Mode:    "headless",
		Prompt:  "audit repo",
	}, "", tmp)
	if err != nil {
		t.Fatalf("codex headless: %v", err)
	}
	if !containsPair(codexSpec.Argv, "-m", "gpt-5") || !containsPair(codexSpec.Argv, "exec", "audit repo") {
		t.Fatalf("unexpected codex headless argv: %v", codexSpec.Argv)
	}

	// OpenCode headless: run -m <model> <prompt>
	ocSpec, err := buildLaunchSpec(reg, launchSpecRequest{
		Harness: "opencode",
		Model:   "openai/gpt-5",
		Mode:    "headless",
		Prompt:  "lint",
	}, "", tmp)
	if err != nil {
		t.Fatalf("opencode headless: %v", err)
	}
	if len(ocSpec.Argv) < 5 || ocSpec.Argv[1] != "run" || ocSpec.Argv[2] != "-m" || ocSpec.Argv[3] != "openai/gpt-5" || ocSpec.Argv[4] != "lint" {
		t.Fatalf("unexpected opencode headless argv: %v", ocSpec.Argv)
	}

	// execLaunchSpec propagates exit code.
	exitScript := filepath.Join(tmp, "exit7.sh")
	if err := os.WriteFile(exitScript, []byte("#!/bin/sh\nexit 7\n"), 0755); err != nil {
		t.Fatalf("write exit script: %v", err)
	}
	code := execLaunchSpec(launchSpecResponse{Argv: []string{exitScript}, BinResolved: exitScript}, false)
	if code != 7 {
		t.Fatalf("expected exit code 7, got %d", code)
	}

	// WrapOnly preserves exact resume argv and wraps with ai-memory run when requested.
	wrapSpec, err := buildLaunchSpec(reg, launchSpecRequest{
		Harness:   "codex",
		BaseBin:   "/usr/local/bin/codex",
		ExtraArgs: []string{"resume", "conv-123", "-m", "gpt-5"},
		WrapOnly:  true,
		AIMemory:  true,
	}, "", tmp)
	if err != nil {
		t.Fatalf("wrap-only launch-spec: %v", err)
	}
	wantWrap := []string{"ai-memory", "run", "--executable", "/usr/local/bin/codex", "codex", "resume", "conv-123", "-m", "gpt-5"}
	if !reflect.DeepEqual(wrapSpec.Argv, wantWrap) {
		t.Fatalf("wrap-only argv = %v, want %v", wrapSpec.Argv, wantWrap)
	}
}

func TestDetectInstalledAgentsSkipsMiseShims(t *testing.T) {
	tmp := t.TempDir()
	shimDir := filepath.Join(tmp, "mise", "shims")
	realDir := filepath.Join(tmp, "bin")

	makeExec(t, filepath.Join(shimDir, "codex"))
	makeExec(t, filepath.Join(realDir, "claude"))
	makeExec(t, filepath.Join(tmp, ".local", "share", "mise", "installs", "antigravity-cli", "latest", "agy"))

	items := detectInstalledAgents(shimDir+string(os.PathListSeparator)+realDir, tmp)
	got := map[string]bool{}
	for _, it := range items {
		got[it.Bin] = true
	}
	if got["codex"] {
		t.Fatalf("expected mise shim codex to be skipped, got %+v", items)
	}
	if !got["claude"] || !got["agy"] {
		t.Fatalf("expected claude and agy to be detected, got %+v", items)
	}
}

func containsPair(argv []string, flag, val string) bool {
	for i := 0; i+1 < len(argv); i++ {
		if argv[i] == flag && argv[i+1] == val {
			return true
		}
	}
	return false
}

func TestAiMemoryDefaultEnabled(t *testing.T) {
	if aiMemoryDefaultEnabled(map[string]any{}, false, false) {
		t.Fatal("must be false when not installed")
	}
	if aiMemoryDefaultEnabled(map[string]any{"useAiMemory": true}, false, false) {
		t.Fatal("must be false when not installed even if config true")
	}
	if aiMemoryDefaultEnabled(map[string]any{}, true, false) {
		t.Fatal("must be false when installed but not running and unconfigured")
	}
	if !aiMemoryDefaultEnabled(map[string]any{}, true, true) {
		t.Fatal("must be true by default when installed and running")
	}
	if aiMemoryDefaultEnabled(map[string]any{"useAiMemory": false}, true, true) {
		t.Fatal("explicit false in config must override default")
	}
}

func TestRunHarnessLaunchSpecDefaultAiMemoryWrapAndOverride(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "mem.log")
	installFakeAiMemory(t, logPath, true)
	reg := harness.NewDefaultRegistry("")

	runCapture := func(args []string) (int, string) {
		prevAgent := agentMode
		prevSink := outputSink
		var buf strings.Builder
		agentMode = true
		outputSink = &buf
		code := runHarnessLaunchSpec(reg, args)
		agentMode = prevAgent
		outputSink = prevSink
		return code, buf.String()
	}

	code, out := runCapture([]string{"--harness", "agy", "--mode", "headless", "--prompt", "nightly"})
	if code != 0 || !strings.Contains(out, `"ai-memory","run"`) {
		t.Fatalf("expected default ai-memory run wrap, code=%d out=%s", code, out)
	}

	code, out = runCapture([]string{"--harness", "agy", "--mode", "headless", "--prompt", "nightly", "--no-ai-memory"})
	if code != 0 || strings.Contains(out, `"ai-memory","run"`) {
		t.Fatalf("expected --no-ai-memory to disable wrap, code=%d out=%s", code, out)
	}
}
