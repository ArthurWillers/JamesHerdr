package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func installFakeAiMemory(t *testing.T, logPath string, withWrite bool) string {
	t.Helper()
	binDir := t.TempDir()
	helpBody := "Usage: ai-memory <command>\\nCommands:\\n  run\\n  search\\n  status\\n"
	if withWrite {
		helpBody += "  write-page\\n"
	}
	script := "#!/bin/sh\n" +
		"case \"$1\" in\n" +
		"  --version) echo 'ai-memory 0.1.0-fake' ;;\n" +
		"  --help) printf '" + helpBody + "' ;;\n" +
		"  search) echo 'mem: prior decision on auth'; echo 'mem: use atomic writes' ;;\n" +
		"  write-page|write) shift; printf '%s\\n' \"$*\" >> '" + logPath + "'; echo 'ok' ;;\n" +
		"  *) echo 'unknown' >&2; exit 1 ;;\n" +
		"esac\n"
	bin := filepath.Join(binDir, "ai-memory")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("JH_TEST_AI_MEMORY_RUNNING", "1")
	return bin
}

func TestMemoryBridgeWithFakeCLI(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "writes.log")
	installFakeAiMemory(t, logPath, true)

	brief := aiMemorySearchBrief("JamesHerdr auth", 6)
	if !strings.Contains(brief, "prior decision on auth") {
		t.Fatalf("expected search brief excerpt, got %q", brief)
	}

	rec := WorkerRecord{
		WorkerKey: "w-mem-1",
		ProjectID: "proj_1",
		Role:      "builder",
		Task:      "implement memory bridge",
		Branch:    "jh/builder/mem",
	}
	ok, note := recordWorkerOutcomeToMemory(rec, "merged", "merged cleanly", []string{"cli/memory_bridge.go"})
	if !ok {
		t.Fatalf("expected recordWorkerOutcomeToMemory ok, got note=%q", note)
	}
	logged, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read fake log: %v", err)
	}
	got := string(logged)
	for _, want := range []string{"w-mem-1", "builder", "merged", "cli/memory_bridge.go"} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected %q in written memory note, got %q", want, got)
		}
	}
}

func TestMemoryBridgeNoWriteSubcommandOrAbsent(t *testing.T) {
	// Absent binary -> clean non-blocking no-op.
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("JH_TEST_AI_MEMORY_RUNNING", "0")
	if got := aiMemorySearchBrief("anything", 4); got != "" {
		t.Fatalf("expected empty brief when absent, got %q", got)
	}
	if ok, _ := recordWorkerOutcomeToMemory(WorkerRecord{WorkerKey: "w-0"}, "merged", "ok", nil); ok {
		t.Fatal("expected ok=false when ai-memory is absent")
	}

	// Present binary without write/write-page subcommand -> clean skip.
	logPath := filepath.Join(t.TempDir(), "writes.log")
	installFakeAiMemory(t, logPath, false)
	ok, note := recordWorkerOutcomeToMemory(WorkerRecord{WorkerKey: "w-1"}, "merged", "ok", nil)
	if ok || !strings.Contains(note, "write") {
		t.Fatalf("expected clean unsupported-write note, got ok=%v note=%q", ok, note)
	}
}
