package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSetupRulesDoesNotWriteThroughSymlinksToSharedAgentsMD(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	shared := filepath.Join(home, ".agents", "AGENTS.md")
	if err := os.MkdirAll(filepath.Dir(shared), 0o755); err != nil {
		t.Fatal(err)
	}
	seed := "# Shared rules\n\n<!-- james-todo:start -->\nold block\n<!-- james-todo:end -->\n"
	if err := os.WriteFile(shared, []byte(seed), 0o644); err != nil {
		t.Fatal(err)
	}
	// CLAUDE.md / CODEX AGENTS.md as symlinks to the shared file (Omarchy layout).
	for _, link := range []string{
		filepath.Join(home, ".claude", "CLAUDE.md"),
		filepath.Join(home, ".codex", "AGENTS.md"),
	} {
		if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(shared, link); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(home, ".gemini"), 0o755); err != nil {
		t.Fatal(err)
	}

	// A GEMINI.md carrying only the block must be removed, not rewritten.
	geminiPath := filepath.Join(home, ".gemini", "GEMINI.md")
	if err := os.WriteFile(geminiPath, []byte("<!-- james-todo:start -->\nold block\n<!-- james-todo:end -->\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if code := runSetupRules(); code != 0 {
		t.Fatalf("runSetupRules exit %d", code)
	}
	// Idempotent: a second run must not resurrect the block anywhere.
	if code := runSetupRules(); code != 0 {
		t.Fatalf("runSetupRules second exit %d", code)
	}

	raw, err := os.ReadFile(shared)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "james-todo:start") {
		t.Fatalf("shared AGENTS.md must not contain the james-todo block:\n%s", raw)
	}
	if !strings.Contains(string(raw), "# Shared rules") {
		t.Fatalf("shared AGENTS.md content was damaged:\n%s", raw)
	}
	if _, err := os.Stat(geminiPath); !os.IsNotExist(err) {
		t.Fatalf("block-only GEMINI.md should be removed, stat err=%v", err)
	}
}
