package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

type migrateChange struct {
	Kind   string `json:"kind"`   // "script" | "crontab" | "systemd"
	Target string `json:"target"` // file path or "crontab"
	ID     string `json:"id,omitempty"`
	Before string `json:"before"`
	After  string `json:"after"`
}

type migrateReport struct {
	Apply           bool            `json:"apply"`
	Changes         []migrateChange `json:"changes"`
	AlreadyMigrated int             `json:"alreadyMigrated"`
	Skipped         int             `json:"skipped"`
	CrontabChecked  bool            `json:"crontabChecked"`
	SystemdChecked  bool            `json:"systemdChecked"`
}

type migrateOptions struct {
	Apply         bool
	HomeDir       string
	ReadCrontab   func() (string, bool, error)
	WriteCrontab  func(content string) error
	ReloadSystemd func() error
}

var (
	cronMarkerRe     = regexp.MustCompile(`\s+#\s*james-routine:([a-zA-Z0-9_-]+)\s*$`)
	systemdServiceRe = regexp.MustCompile(`^james-routine-([a-zA-Z0-9_-]+)\.service$`)
	scriptNameRe     = regexp.MustCompile(`^([a-zA-Z0-9_-]+)\.sh$`)
	knownLegacyBins  = map[string]bool{
		"claude":          true,
		"codex":           true,
		"opencode":        true,
		"agy":             true,
		"antigravity":     true,
		"antigravity-cli": true,
		"pi":              true,
		"cursor-agent":    true,
		"kimi":            true,
		"qwen":            true,
	}
)

func isLaunchSpecExec(cmd string) bool {
	return strings.Contains(cmd, "launch-spec") && strings.Contains(cmd, "--exec")
}

// splitPOSIXTokens splits a single command line into POSIX shell tokens.
// Returns ok=false for unclosed quotes or shell control operators.
func splitPOSIXTokens(line string) ([]string, bool) {
	var tokens []string
	var buf strings.Builder
	inToken := false
	inSingle := false
	inDouble := false
	escaped := false

	flush := func() {
		if inToken {
			tokens = append(tokens, buf.String())
			buf.Reset()
			inToken = false
		}
	}

	for i := 0; i < len(line); i++ {
		c := line[i]
		if escaped {
			buf.WriteByte(c)
			inToken = true
			escaped = false
			continue
		}
		if inSingle {
			if c == '\'' {
				inSingle = false
			} else {
				buf.WriteByte(c)
			}
			continue
		}
		if inDouble {
			if c == '\\' && i+1 < len(line) {
				next := line[i+1]
				if next == '"' || next == '\\' || next == '$' || next == '`' {
					buf.WriteByte(next)
					i++
					continue
				}
			}
			if c == '"' {
				inDouble = false
			} else {
				buf.WriteByte(c)
			}
			continue
		}
		switch c {
		case '\\':
			escaped = true
			inToken = true
		case '\'':
			inSingle = true
			inToken = true
		case '"':
			inDouble = true
			inToken = true
		case ' ', '\t':
			flush()
		case ';', '|', '&', '>', '<':
			return nil, false
		default:
			buf.WriteByte(c)
			inToken = true
		}
	}
	if escaped || inSingle || inDouble {
		return nil, false
	}
	flush()
	return tokens, true
}

// legacyAgentToLaunchSpec rewrites a legacy direct agent CLI invocation into
// `jh --agent harness launch-spec ... --exec`. Returns ok=false if the command
// is not a recognized legacy agent invocation or is already migrated.
func legacyAgentToLaunchSpec(raw string) (string, bool) {
	cmd := strings.TrimSpace(raw)
	if cmd == "" || isLaunchSpecExec(cmd) {
		return "", false
	}
	tokens, ok := splitPOSIXTokens(cmd)
	if !ok || len(tokens) == 0 {
		return "", false
	}

	aiMemory := false
	if filepath.Base(tokens[0]) == "ai-memory" && len(tokens) >= 3 && tokens[1] == "run" {
		aiMemory = true
		tokens = tokens[2:]
	}

	baseBin := tokens[0]
	bin := filepath.Base(baseBin)
	if !knownLegacyBins[bin] {
		return "", false
	}

	var model string
	var extraFlags []string
	var promptParts []string
	inPrompt := false

	for i := 1; i < len(tokens); i++ {
		tok := tokens[i]
		if inPrompt {
			promptParts = append(promptParts, tok)
			continue
		}
		switch bin {
		case "opencode":
			if tok == "run" && len(promptParts) == 0 {
				continue
			}
			if (tok == "-m" || tok == "--model") && i+1 < len(tokens) {
				i++
				model = tokens[i]
				continue
			}
			if strings.HasPrefix(tok, "--model=") {
				model = strings.TrimPrefix(tok, "--model=")
				continue
			}
			if strings.HasPrefix(tok, "-") {
				extraFlags = append(extraFlags, tok)
				continue
			}
			promptParts = append(promptParts, tok)

		case "codex":
			if tok == "exec" && len(promptParts) == 0 {
				inPrompt = true
				continue
			}
			if (tok == "-m" || tok == "--model") && i+1 < len(tokens) {
				i++
				model = tokens[i]
				continue
			}
			if strings.HasPrefix(tok, "--model=") {
				model = strings.TrimPrefix(tok, "--model=")
				continue
			}
			if strings.HasPrefix(tok, "-") {
				extraFlags = append(extraFlags, tok)
				continue
			}
			promptParts = append(promptParts, tok)

		case "claude", "agy", "antigravity", "antigravity-cli":
			if (tok == "-p" || tok == "--print") && i+1 < len(tokens) {
				inPrompt = true
				continue
			}
			if (tok == "-m" || tok == "--model") && i+1 < len(tokens) {
				i++
				model = tokens[i]
				continue
			}
			if strings.HasPrefix(tok, "--model=") {
				model = strings.TrimPrefix(tok, "--model=")
				continue
			}
			if strings.HasPrefix(tok, "-") {
				extraFlags = append(extraFlags, tok)
				continue
			}
			promptParts = append(promptParts, tok)

		default:
			if (tok == "-m" || tok == "--model") && i+1 < len(tokens) {
				i++
				model = tokens[i]
				continue
			}
			if strings.HasPrefix(tok, "--model=") {
				model = strings.TrimPrefix(tok, "--model=")
				continue
			}
			if strings.HasPrefix(tok, "-") {
				extraFlags = append(extraFlags, tok)
				continue
			}
			promptParts = append(promptParts, tok)
		}
	}

	prompt := strings.Join(promptParts, " ")
	args := []string{
		"jh", "--agent", "harness", "launch-spec",
		"--harness", shellQuotePOSIX(bin),
		"--base-bin", shellQuotePOSIX(baseBin),
	}
	if model != "" {
		args = append(args, "--model", shellQuotePOSIX(model))
	}
	args = append(args, "--mode", "headless")
	if aiMemory {
		args = append(args, "--ai-memory")
	}
	for _, f := range extraFlags {
		args = append(args, "--flag", shellQuotePOSIX(f))
	}
	if prompt != "" {
		args = append(args, "--prompt", shellQuotePOSIX(prompt))
	}
	args = append(args, "--exec")
	return strings.Join(args, " "), true
}

func isJamesWrapperScript(content, sid string) bool {
	return strings.Contains(content, `james-routines/`+sid+`.log`)
}

// migrateWrapperScript checks a JamesHerdr wrapper script and returns updated
// content plus the single-line change, if any.
func migrateWrapperScript(path, sid string, apply bool, rep *migrateReport) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	content := string(raw)
	if !isJamesWrapperScript(content, sid) {
		rep.Skipped++
		return nil
	}
	if isLaunchSpecExec(content) {
		rep.AlreadyMigrated++
		return nil
	}

	lines := strings.Split(content, "\n")
	changed := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "export ") ||
			strings.HasPrefix(trimmed, "mkdir ") || strings.HasPrefix(trimmed, "LOG=") ||
			strings.HasPrefix(trimmed, "echo ") || strings.HasPrefix(trimmed, "cd ") ||
			strings.HasPrefix(trimmed, "EC=") || strings.HasPrefix(trimmed, "exit ") ||
			trimmed == "{" || strings.HasPrefix(trimmed, "}") {
			continue
		}
		rewritten, ok := legacyAgentToLaunchSpec(trimmed)
		if !ok {
			continue
		}
		indentLen := len(line) - len(strings.TrimLeft(line, " \t"))
		lines[i] = line[:indentLen] + rewritten
		rep.Changes = append(rep.Changes, migrateChange{
			Kind:   "script",
			Target: path,
			ID:     sid,
			Before: trimmed,
			After:  rewritten,
		})
		changed = true
		break
	}

	if !changed {
		rep.Skipped++
		return nil
	}
	if apply {
		return writeAtomicMode(path, []byte(strings.Join(lines, "\n")), 0o755)
	}
	return nil
}

// splitCronLine splits a crontab line (already stripped of trailing comment
// marker) into (schedulePrefix, commandPart, ok).
func splitCronLine(body string) (string, string, bool) {
	trimmed := strings.TrimLeft(body, " \t")
	lead := body[:len(body)-len(trimmed)]
	if trimmed == "" {
		return "", "", false
	}
	needed := 5
	if strings.HasPrefix(trimmed, "@") {
		needed = 1
	}
	pos := 0
	for n := 0; n < needed; n++ {
		for pos < len(trimmed) && (trimmed[pos] == ' ' || trimmed[pos] == '\t') {
			pos++
		}
		if pos >= len(trimmed) {
			return "", "", false
		}
		for pos < len(trimmed) && trimmed[pos] != ' ' && trimmed[pos] != '\t' {
			pos++
		}
	}
	wsStart := pos
	for pos < len(trimmed) && (trimmed[pos] == ' ' || trimmed[pos] == '\t') {
		pos++
	}
	if pos >= len(trimmed) || pos == wsStart {
		return "", "", false
	}
	return lead + trimmed[:pos], trimmed[pos:], true
}

func migrateCrontab(opts migrateOptions, rep *migrateReport) error {
	if opts.ReadCrontab == nil {
		return nil
	}
	content, available, err := opts.ReadCrontab()
	if err != nil {
		return err
	}
	if !available {
		return nil
	}
	rep.CrontabChecked = true

	lines := strings.Split(content, "\n")
	changed := false
	for i, line := range lines {
		m := cronMarkerRe.FindStringSubmatchIndex(line)
		if m == nil {
			continue // Not a JamesHerdr entry: never touch.
		}
		sid := line[m[2]:m[3]]
		body := line[:m[0]]
		marker := line[m[0]:]
		sched, cmd, ok := splitCronLine(body)
		if !ok {
			rep.Skipped++
			continue
		}
		if isLaunchSpecExec(cmd) {
			rep.AlreadyMigrated++
			continue
		}
		if strings.Contains(cmd, "james-routines/"+sid+".sh") {
			continue // Script migration handles the actual command.
		}
		rewritten, ok := legacyAgentToLaunchSpec(cmd)
		if !ok {
			rep.Skipped++
			continue
		}
		lines[i] = sched + rewritten + marker
		rep.Changes = append(rep.Changes, migrateChange{
			Kind:   "crontab",
			Target: "crontab",
			ID:     sid,
			Before: line,
			After:  lines[i],
		})
		changed = true
	}

	if changed && opts.Apply && opts.WriteCrontab != nil {
		return opts.WriteCrontab(strings.Join(lines, "\n"))
	}
	return nil
}

func migrateSystemdUnits(opts migrateOptions, rep *migrateReport) error {
	unitDir := filepath.Join(opts.HomeDir, ".config", "systemd", "user")
	entries, err := os.ReadDir(unitDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	rep.SystemdChecked = true
	reloadedNeeded := false

	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		m := systemdServiceRe.FindStringSubmatch(e.Name())
		if m == nil {
			continue // Not a JamesHerdr unit: never touch.
		}
		sid := m[1]
		unitPath := filepath.Join(unitDir, e.Name())
		raw, err := os.ReadFile(unitPath)
		if err != nil {
			return err
		}
		lines := strings.Split(string(raw), "\n")
		changed := false
		for i, line := range lines {
			if !strings.HasPrefix(line, "ExecStart=") {
				continue
			}
			cmd := strings.TrimSpace(strings.TrimPrefix(line, "ExecStart="))
			if isLaunchSpecExec(cmd) {
				rep.AlreadyMigrated++
				break
			}
			if strings.Contains(cmd, "james-routines/"+sid+".sh") {
				break // Script migration handles the actual command.
			}
			rewritten, ok := legacyAgentToLaunchSpec(cmd)
			if !ok {
				rep.Skipped++
				break
			}
			lines[i] = "ExecStart=" + rewritten
			rep.Changes = append(rep.Changes, migrateChange{
				Kind:   "systemd",
				Target: unitPath,
				ID:     sid,
				Before: line,
				After:  lines[i],
			})
			changed = true
			break
		}
		if changed && opts.Apply {
			if err := writeAtomicMode(unitPath, []byte(strings.Join(lines, "\n")), 0o644); err != nil {
				return err
			}
			reloadedNeeded = true
		}
	}

	if reloadedNeeded && opts.Apply && opts.ReloadSystemd != nil {
		return opts.ReloadSystemd()
	}
	return nil
}

func migrateRoutines(opts migrateOptions) (migrateReport, error) {
	rep := migrateReport{
		Apply:   opts.Apply,
		Changes: []migrateChange{},
	}

	scriptsDir := filepath.Join(opts.HomeDir, ".local", "share", "james-routines")
	if entries, err := os.ReadDir(scriptsDir); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			m := scriptNameRe.FindStringSubmatch(e.Name())
			if m == nil {
				continue
			}
			if err := migrateWrapperScript(filepath.Join(scriptsDir, e.Name()), m[1], opts.Apply, &rep); err != nil {
				return rep, err
			}
		}
	}

	if err := migrateCrontab(opts, &rep); err != nil {
		return rep, err
	}
	if err := migrateSystemdUnits(opts, &rep); err != nil {
		return rep, err
	}
	return rep, nil
}

func defaultReadCrontab() (string, bool, error) {
	if _, err := exec.LookPath("crontab"); err != nil {
		return "", false, nil
	}
	cmd := exec.Command("crontab", "-l")
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		if strings.Contains(strings.ToLower(errBuf.String()), "no crontab") {
			return "", true, nil
		}
		return "", true, fmt.Errorf("crontab -l failed: %s", strings.TrimSpace(errBuf.String()))
	}
	return out.String(), true, nil
}

func defaultWriteCrontab(content string) error {
	cmd := exec.Command("crontab", "-")
	cmd.Stdin = strings.NewReader(content)
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("crontab - failed: %s", strings.TrimSpace(errBuf.String()))
	}
	return nil
}

func defaultReloadSystemd() error {
	if _, err := exec.LookPath("systemctl"); err != nil {
		return nil
	}
	return exec.Command("systemctl", "--user", "daemon-reload").Run()
}

func runRoutineMigrate(args []string) int {
	apply := false
	for _, a := range args {
		switch a {
		case "--apply", "--yes", "-y":
			apply = true
		case "--dry-run":
			apply = false
		default:
			if isFlagToken(a) {
				return unknownFlagErr("routine migrate", a)
			}
		}
	}
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return outErr("migrate_error", err.Error())
	}
	rep, err := migrateRoutines(migrateOptions{
		Apply:         apply,
		HomeDir:       homeDir,
		ReadCrontab:   defaultReadCrontab,
		WriteCrontab:  defaultWriteCrontab,
		ReloadSystemd: defaultReloadSystemd,
	})
	if err != nil {
		return outErr("migrate_error", err.Error())
	}
	var b strings.Builder
	mode := "dry-run"
	if apply {
		mode = "applied"
	}
	if len(rep.Changes) == 0 {
		fmt.Fprintf(&b, "No legacy JamesHerdr routines need migration (%s; already=%d, skipped=%d).", mode, rep.AlreadyMigrated, rep.Skipped)
	} else {
		fmt.Fprintf(&b, "%d change(s) (%s; already=%d, skipped=%d):\n", len(rep.Changes), mode, rep.AlreadyMigrated, rep.Skipped)
		for _, ch := range rep.Changes {
			fmt.Fprintf(&b, "- [%s] %s\n  - %s\n  + %s\n", ch.Kind, ch.Target, ch.Before, ch.After)
		}
		if !apply {
			b.WriteString("Re-run with --apply to write these changes.")
		}
	}
	return outOK(rep, strings.TrimRight(b.String(), "\n"))
}
