package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLegacyAgentToLaunchSpec(t *testing.T) {
	tests := []struct {
		name   string
		in     string
		wantOK bool
		wantIn []string
	}{
		{
			name:   "claude headless",
			in:     `claude --model sonnet -p 'check git status'`,
			wantOK: true,
			wantIn: []string{"jh --agent harness launch-spec", "--harness 'claude'", "--base-bin 'claude'", "--model 'sonnet'", "--mode headless", "--prompt 'check git status'", "--exec"},
		},
		{
			name:   "codex exec",
			in:     `codex -m gpt-5 exec 'summarize changes'`,
			wantOK: true,
			wantIn: []string{"--harness 'codex'", "--model 'gpt-5'", "--mode headless", "--prompt 'summarize changes'", "--exec"},
		},
		{
			name:   "opencode run with model",
			in:     `opencode run -m openai/gpt-5 'audit tests'`,
			wantOK: true,
			wantIn: []string{"--harness 'opencode'", "--model 'openai/gpt-5'", "--mode headless", "--prompt 'audit tests'", "--exec"},
		},
		{
			name:   "agy with ai-memory wrapper",
			in:     `ai-memory run agy -p 'nightly check'`,
			wantOK: true,
			wantIn: []string{"--harness 'agy'", "--ai-memory", "--prompt 'nightly check'", "--exec"},
		},
		{
			name:   "already migrated",
			in:     `jh --agent harness launch-spec --harness 'claude' --mode headless --prompt 'hi' --exec`,
			wantOK: false,
		},
		{
			name:   "non-agent shell command",
			in:     `echo hello world`,
			wantOK: false,
		},
		{
			name:   "compound shell command rejected",
			in:     `claude -p 'hi' && echo done`,
			wantOK: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := legacyAgentToLaunchSpec(tc.in)
			if ok != tc.wantOK {
				t.Fatalf("ok=%v, want %v (got=%q)", ok, tc.wantOK, got)
			}
			for _, sub := range tc.wantIn {
				if !strings.Contains(got, sub) {
					t.Errorf("got %q missing %q", got, sub)
				}
			}
		})
	}
}

func TestMigrateRoutinesDryRunAndApply(t *testing.T) {
	home := t.TempDir()
	scriptsDir := filepath.Join(home, ".local", "share", "james-routines")
	unitDir := filepath.Join(home, ".config", "systemd", "user")
	if err := os.MkdirAll(scriptsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(unitDir, 0o755); err != nil {
		t.Fatal(err)
	}

	legacyScript := filepath.Join(scriptsDir, "abc1.sh")
	legacyScriptBody := strings.Join([]string{
		"#!/usr/bin/env sh",
		`export PATH="$HOME/.local/bin:$PATH"`,
		`mkdir -p "$HOME/.local/share/james-routines"`,
		`LOG="$HOME/.local/share/james-routines/abc1.log"`,
		"{",
		`  echo "=== $(date -Iseconds) ==="`,
		`  cd '/tmp/proj' || exit 1`,
		`  claude --model sonnet -p 'daily summary'`,
		"  EC=$?",
		`  echo "EXIT:$EC"`,
		"  exit $EC",
		`} > "$LOG" 2>&1`,
	}, "\n")
	if err := os.WriteFile(legacyScript, []byte(legacyScriptBody), 0o755); err != nil {
		t.Fatal(err)
	}

	migratedScript := filepath.Join(scriptsDir, "mig1.sh")
	migratedScriptBody := strings.Join([]string{
		"#!/usr/bin/env sh",
		`LOG="$HOME/.local/share/james-routines/mig1.log"`,
		`  jh --agent harness launch-spec --harness 'claude' --mode headless --prompt 'ok' --exec`,
	}, "\n")
	if err := os.WriteFile(migratedScript, []byte(migratedScriptBody), 0o755); err != nil {
		t.Fatal(err)
	}

	shellScript := filepath.Join(scriptsDir, "sh1.sh")
	shellScriptBody := strings.Join([]string{
		"#!/usr/bin/env sh",
		`LOG="$HOME/.local/share/james-routines/sh1.log"`,
		`  echo 'plain backup'`,
	}, "\n")
	if err := os.WriteFile(shellScript, []byte(shellScriptBody), 0o755); err != nil {
		t.Fatal(err)
	}

	foreignScript := filepath.Join(scriptsDir, "custom.sh")
	foreignScriptBody := "#!/usr/bin/env sh\nclaude -p 'not james'\n"
	if err := os.WriteFile(foreignScript, []byte(foreignScriptBody), 0o755); err != nil {
		t.Fatal(err)
	}

	legacyUnit := filepath.Join(unitDir, "james-routine-sys1.service")
	legacyUnitBody := "[Unit]\nDescription=Test\n\n[Service]\nType=oneshot\nExecStart=codex exec 'check drift'\n"
	if err := os.WriteFile(legacyUnit, []byte(legacyUnitBody), 0o644); err != nil {
		t.Fatal(err)
	}

	foreignUnit := filepath.Join(unitDir, "my-backup.service")
	foreignUnitBody := "[Service]\nExecStart=claude -p 'leave alone'\n"
	if err := os.WriteFile(foreignUnit, []byte(foreignUnitBody), 0o644); err != nil {
		t.Fatal(err)
	}

	crontabIn := strings.Join([]string{
		"0 3 * * * /usr/local/bin/my-backup.sh",
		"*/15 * * * * " + legacyScript + " # james-routine:abc1",
		"0 9 * * * claude -p 'inline cron' # james-routine:crn1",
		"0 10 * * * echo 'shell cron' # james-routine:crn2",
	}, "\n")

	var crontabWritten string
	writeCalled := 0
	reloadCalled := 0

	// 1. Dry-run: reports changes, writes nothing.
	rep, err := migrateRoutines(migrateOptions{
		Apply:   false,
		HomeDir: home,
		ReadCrontab: func() (string, bool, error) {
			return crontabIn, true, nil
		},
		WriteCrontab: func(content string) error {
			writeCalled++
			crontabWritten = content
			return nil
		},
		ReloadSystemd: func() error {
			reloadCalled++
			return nil
		},
	})
	if err != nil {
		t.Fatalf("dry-run failed: %v", err)
	}
	if len(rep.Changes) != 3 {
		t.Fatalf("expected 3 changes (script, crontab, systemd), got %d: %+v", len(rep.Changes), rep.Changes)
	}
	if rep.AlreadyMigrated != 1 {
		t.Errorf("expected AlreadyMigrated=1, got %d", rep.AlreadyMigrated)
	}
	if writeCalled != 0 || reloadCalled != 0 {
		t.Fatalf("dry-run must not write crontab or reload systemd (write=%d reload=%d)", writeCalled, reloadCalled)
	}
	if got, _ := os.ReadFile(legacyScript); string(got) != legacyScriptBody {
		t.Fatalf("dry-run modified legacy script")
	}

	// 2. Apply: rewrites only recognized legacy entries, leaves unknown untouched.
	repApply, err := migrateRoutines(migrateOptions{
		Apply:   true,
		HomeDir: home,
		ReadCrontab: func() (string, bool, error) {
			return crontabIn, true, nil
		},
		WriteCrontab: func(content string) error {
			writeCalled++
			crontabWritten = content
			return nil
		},
		ReloadSystemd: func() error {
			reloadCalled++
			return nil
		},
	})
	if err != nil {
		t.Fatalf("apply failed: %v", err)
	}
	if len(repApply.Changes) != 3 {
		t.Fatalf("expected 3 changes on apply, got %d", len(repApply.Changes))
	}
	if writeCalled != 1 || reloadCalled != 1 {
		t.Fatalf("expected write=1 reload=1, got write=%d reload=%d", writeCalled, reloadCalled)
	}

	gotScript, _ := os.ReadFile(legacyScript)
	if !strings.Contains(string(gotScript), "jh --agent harness launch-spec --harness 'claude' --base-bin 'claude' --model 'sonnet' --mode headless --prompt 'daily summary' --exec") {
		t.Errorf("legacy script not rewritten properly:\n%s", string(gotScript))
	}
	if !strings.Contains(string(gotScript), `cd '/tmp/proj' || exit 1`) || !strings.Contains(string(gotScript), "EC=$?") {
		t.Errorf("legacy script lost surrounding wrapper lines:\n%s", string(gotScript))
	}
	if info, err := os.Stat(legacyScript); err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("expected script perm 0755, got err=%v perm=%o", err, info.Mode().Perm())
	}

	if got, _ := os.ReadFile(shellScript); string(got) != shellScriptBody {
		t.Errorf("non-agent script should not be touched")
	}
	if got, _ := os.ReadFile(foreignScript); string(got) != foreignScriptBody {
		t.Errorf("foreign script should not be touched")
	}

	gotUnit, _ := os.ReadFile(legacyUnit)
	if !strings.Contains(string(gotUnit), "ExecStart=jh --agent harness launch-spec --harness 'codex' --base-bin 'codex' --mode headless --prompt 'check drift' --exec") {
		t.Errorf("legacy systemd unit not rewritten properly:\n%s", string(gotUnit))
	}
	if got, _ := os.ReadFile(foreignUnit); string(got) != foreignUnitBody {
		t.Errorf("foreign systemd unit should not be touched")
	}

	if !strings.Contains(crontabWritten, "0 3 * * * /usr/local/bin/my-backup.sh") {
		t.Errorf("unknown crontab line was altered:\n%s", crontabWritten)
	}
	if !strings.Contains(crontabWritten, "*/15 * * * * "+legacyScript+" # james-routine:abc1") {
		t.Errorf("wrapper crontab line was altered:\n%s", crontabWritten)
	}
	if !strings.Contains(crontabWritten, "0 10 * * * echo 'shell cron' # james-routine:crn2") {
		t.Errorf("non-agent crontab line was altered:\n%s", crontabWritten)
	}
	if !strings.Contains(crontabWritten, "0 9 * * * jh --agent harness launch-spec --harness 'claude' --base-bin 'claude' --mode headless --prompt 'inline cron' --exec # james-routine:crn1") {
		t.Errorf("inline legacy crontab line not rewritten:\n%s", crontabWritten)
	}

	// 3. Re-running after apply is idempotent (0 changes).
	repAgain, err := migrateRoutines(migrateOptions{
		Apply:   true,
		HomeDir: home,
		ReadCrontab: func() (string, bool, error) {
			return crontabWritten, true, nil
		},
		WriteCrontab: func(content string) error {
			t.Fatalf("idempotent rerun should not write crontab")
			return nil
		},
		ReloadSystemd: func() error {
			t.Fatalf("idempotent rerun should not reload systemd")
			return nil
		},
	})
	if err != nil {
		t.Fatalf("rerun failed: %v", err)
	}
	if len(repAgain.Changes) != 0 {
		t.Fatalf("expected 0 changes on rerun, got %d: %+v", len(repAgain.Changes), repAgain.Changes)
	}
}
