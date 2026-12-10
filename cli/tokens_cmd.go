package main

import (
	"bufio"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var (
	ansiRe       = regexp.MustCompile(`\x1b\[[0-9;?]*[a-zA-Z]|\x1b\][^\x07]*\x07`)
	multiBlankRe = regexp.MustCompile(`\n{3,}`)

	jsSymRe  = regexp.MustCompile(`^\s*(?:export\s+(?:default\s+)?)?(?:(async\s+)?function\s+([A-Za-z_$][\w$]*)\s*\(([^)]{0,80})\)|class\s+([A-Za-z_$][\w$]*)|const\s+([A-Za-z_$][\w$]*)\s*=\s*(?:async\s*)?\(([^)]{0,60})\)\s*=>|([A-Za-z_$][\w$]*)\s*\(([^)]{0,60})\)\s*\{)`)
	pySymRe  = regexp.MustCompile(`^(\s*)(?:(async\s+)?def\s+([A-Za-z_][\w]*)\s*\(([^)]{0,80})\)|class\s+([A-Za-z_][\w]*)(?:\(([^)]{0,60})\))?:)`)
	phpSymRe = regexp.MustCompile(`^\s*(?:(?:public|protected|private|static|abstract|final)\s+)*(?:(class|interface|trait|enum)\s+([A-Za-z_][\w]*)|function\s+([A-Za-z_][\w]*)\s*\(([^)]{0,80})\))`)
	rsSymRe  = regexp.MustCompile(`^\s*(?:pub(?:\([^)]*\))?\s+)?(?:(async\s+)?fn\s+([A-Za-z_][\w]*)|(struct|enum|trait|impl)\s+([A-Za-z_][\w<>]*))`)
)

var rtkSupportedBins = map[string]bool{
	"git": true, "go": true, "cargo": true, "pytest": true, "npm": true,
	"pnpm": true, "yarn": true, "vitest": true, "jest": true, "eslint": true,
	"tsc": true, "docker": true, "gh": true, "ls": true, "find": true,
	"grep": true, "rg": true, "ruff": true, "mypy": true, "golangci-lint": true,
}

var mapSkipDirs = map[string]bool{
	".git": true, "node_modules": true, "vendor": true, "dist": true,
	"build": true, "target": true, ".venv": true, "venv": true,
	"__pycache__": true, ".next": true, ".nuxt": true, ".cache": true,
	"coverage": true, "storage": true,
}

func findBinPath(name string) string {
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	local := filepath.Join(homeDir(), ".local", "bin", name)
	if _, err := os.Stat(local); err == nil {
		return local
	}
	return ""
}

func detectTokenTools() map[string]any {
	cfg := loadConfig()
	useRtk := true
	if v, ok := cfg["useRtk"].(bool); ok {
		useRtk = v
	}
	tools := []string{"rtk", "markitdown", "rg", "fd", "jq", "tree-sitter", "defuddle", "repomix"}
	installed := map[string]string{}
	missing := []string{}
	for _, name := range tools {
		if p := findBinPath(name); p != "" {
			installed[name] = p
		} else {
			missing = append(missing, name)
		}
	}
	return map[string]any{
		"useRtk":    useRtk,
		"installed": installed,
		"missing":   missing,
	}
}

func runTokens(args []string) int {
	sub := "status"
	if len(args) > 0 {
		sub = args[0]
	}
	switch sub {
	case "status":
		info := detectTokenTools()
		if agentMode {
			return outOK(info, "")
		}
		installed, _ := info["installed"].(map[string]string)
		missing, _ := info["missing"].([]string)
		useRtk, _ := info["useRtk"].(bool)
		fmt.Printf("Token Optimization Tools (useRtk=%v):\n", useRtk)
		var keys []string
		for k := range installed {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Printf("  [ok] %-12s %s\n", k, installed[k])
		}
		for _, k := range missing {
			fmt.Printf("  [--] %-12s (not installed)\n", k)
		}
		return 0
	case "gain":
		res := collectRtkGain()
		if agentMode {
			return outOK(res, "")
		}
		if !res.Available {
			fmt.Println("RTK is not installed.")
			return 0
		}
		fmt.Printf("RTK Token Savings:\n")
		fmt.Printf("  Total commands: %d\n", res.TotalCommands)
		fmt.Printf("  Input tokens:   %d\n", res.InputTokens)
		fmt.Printf("  Output tokens:  %d\n", res.OutputTokens)
		fmt.Printf("  Tokens saved:   %d (%.1f%%)\n", res.SavedTokens, res.SavedPct)
		if len(res.TopCommands) > 0 {
			fmt.Println("\nTop Commands:")
			for i, c := range res.TopCommands {
				fmt.Printf("  %2d. %-28s %5d  %8s  %5.1f%%  %s\n", i+1, c.Command, c.Count, c.SavedDisplay, c.SavedPct, c.AvgTime)
			}
		}
		return 0
	default:
		return outErr("unknown_command", fmt.Sprintf("Unknown tokens command: %s (use: status, gain)", sub))
	}
}

type rtkTopCommand struct {
	Command      string  `json:"command"`
	Count        int64   `json:"count"`
	SavedTokens  int64   `json:"savedTokens"`
	SavedDisplay string  `json:"savedDisplay"`
	SavedPct     float64 `json:"savedPct"`
	AvgTime      string  `json:"avgTime,omitempty"`
}

type rtkGainResult struct {
	Available     bool            `json:"available"`
	TotalCommands int64           `json:"totalCommands"`
	InputTokens   int64           `json:"inputTokens"`
	OutputTokens  int64           `json:"outputTokens"`
	SavedTokens   int64           `json:"savedTokens"`
	SavedPct      float64         `json:"savedPct"`
	TotalTimeMs   int64           `json:"totalTimeMs,omitempty"`
	AvgTimeMs     int64           `json:"avgTimeMs,omitempty"`
	TopCommands   []rtkTopCommand `json:"topCommands"`
}

var rtkByCmdRowRe = regexp.MustCompile(`^\s*\d+\.\s+(.+?)\s+(\d+)\s+([0-9.,]+[KMBkmb]?)\s+([0-9.]+)%\s+(\S+)(?:\s+(\S+))?\s*$`)

func parseHumanTokenCount(s string) int64 {
	s = strings.TrimSpace(strings.ReplaceAll(s, ",", ""))
	if s == "" {
		return 0
	}
	mult := 1.0
	last := s[len(s)-1]
	switch last {
	case 'K', 'k':
		mult = 1000
		s = s[:len(s)-1]
	case 'M', 'm':
		mult = 1000000
		s = s[:len(s)-1]
	case 'B', 'b':
		mult = 1000000000
		s = s[:len(s)-1]
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0
	}
	return int64(v * mult)
}

func parseRtkGainText(text string, out *rtkGainResult) {
	clean := ansiRe.ReplaceAllString(text, "")
	inByCmd := false
	for _, rawLine := range strings.Split(clean, "\n") {
		line := strings.TrimRight(rawLine, "\r\t ")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "By Command") {
			inByCmd = true
			continue
		}
		if inByCmd {
			if m := rtkByCmdRowRe.FindStringSubmatch(line); len(m) >= 6 {
				cnt, _ := strconv.ParseInt(m[2], 10, 64)
				pct, _ := strconv.ParseFloat(m[4], 64)
				out.TopCommands = append(out.TopCommands, rtkTopCommand{
					Command:      strings.TrimSpace(m[1]),
					Count:        cnt,
					SavedTokens:  parseHumanTokenCount(m[3]),
					SavedDisplay: m[3],
					SavedPct:     pct,
					AvgTime:      m[5],
				})
			}
			continue
		}
		// Fallback summary parsing if --format json was unavailable
		if out.TotalCommands == 0 && strings.HasPrefix(trimmed, "Total commands:") {
			val := strings.TrimSpace(strings.TrimPrefix(trimmed, "Total commands:"))
			out.TotalCommands = parseHumanTokenCount(val)
		} else if out.InputTokens == 0 && strings.HasPrefix(trimmed, "Input tokens:") {
			val := strings.TrimSpace(strings.TrimPrefix(trimmed, "Input tokens:"))
			out.InputTokens = parseHumanTokenCount(val)
		} else if out.OutputTokens == 0 && strings.HasPrefix(trimmed, "Output tokens:") {
			val := strings.TrimSpace(strings.TrimPrefix(trimmed, "Output tokens:"))
			out.OutputTokens = parseHumanTokenCount(val)
		} else if out.SavedTokens == 0 && strings.HasPrefix(trimmed, "Tokens saved:") {
			val := strings.TrimSpace(strings.TrimPrefix(trimmed, "Tokens saved:"))
			fields := strings.Fields(val)
			if len(fields) > 0 {
				out.SavedTokens = parseHumanTokenCount(fields[0])
			}
			if len(fields) > 1 {
				pctStr := strings.Trim(fields[1], "()%")
				if p, err := strconv.ParseFloat(pctStr, 64); err == nil {
					out.SavedPct = p
				}
			}
		}
	}
}

func collectRtkGain() rtkGainResult {
	res := rtkGainResult{
		TopCommands: []rtkTopCommand{},
	}
	rtkBin := findBinPath("rtk")
	if rtkBin == "" {
		return res
	}
	res.Available = true

	// 1. Exact summary metrics via --format json
	if out, err := exec.Command(rtkBin, "gain", "--format", "json").Output(); err == nil {
		var payload struct {
			Summary struct {
				TotalCommands int64   `json:"total_commands"`
				TotalInput    int64   `json:"total_input"`
				TotalOutput   int64   `json:"total_output"`
				TotalSaved    int64   `json:"total_saved"`
				AvgSavingsPct float64 `json:"avg_savings_pct"`
				TotalTimeMs   int64   `json:"total_time_ms"`
				AvgTimeMs     int64   `json:"avg_time_ms"`
			} `json:"summary"`
		}
		if json.Unmarshal(out, &payload) == nil {
			res.TotalCommands = payload.Summary.TotalCommands
			res.InputTokens = payload.Summary.TotalInput
			res.OutputTokens = payload.Summary.TotalOutput
			res.SavedTokens = payload.Summary.TotalSaved
			res.SavedPct = payload.Summary.AvgSavingsPct
			res.TotalTimeMs = payload.Summary.TotalTimeMs
			res.AvgTimeMs = payload.Summary.AvgTimeMs
		}
	}

	// 2. Top commands breakdown via --text (static view, safe even if llm-proxy is running)
	if out, err := exec.Command(rtkBin, "gain", "--text").Output(); err == nil {
		parseRtkGainText(string(out), &res)
	}
	return res
}

func cleanAndCompressOutput(raw string, exitCode int, maxLines int) (string, bool, int) {
	cleaned := ansiRe.ReplaceAllString(raw, "")
	cleaned = strings.ReplaceAll(cleaned, "\r\n", "\n")

	var lines []string
	for _, rawLine := range strings.Split(cleaned, "\n") {
		if idx := strings.LastIndex(rawLine, "\r"); idx >= 0 {
			rawLine = rawLine[idx+1:]
		}
		l := strings.TrimRight(rawLine, " \t")
		if strings.HasPrefix(l, "[rtk] /!\\ No hook installed") {
			continue
		}
		lines = append(lines, l)
	}

	// Collapse consecutive duplicate lines and trim empty runs
	var dedup []string
	prev := ""
	repeat := 0
	flushRepeat := func() {
		if repeat > 1 {
			dedup = append(dedup, fmt.Sprintf("  ... (repeated %d more times)", repeat-1))
		}
		repeat = 0
	}
	blankRun := 0
	for _, l := range lines {
		if l == "" {
			blankRun++
			if blankRun > 1 {
				continue
			}
			flushRepeat()
			prev = ""
			dedup = append(dedup, "")
			continue
		}
		blankRun = 0
		if l == prev {
			repeat++
			continue
		}
		flushRepeat()
		prev = l
		repeat = 1
		dedup = append(dedup, l)
	}
	flushRepeat()

	// Trim leading/trailing empty lines
	for len(dedup) > 0 && dedup[0] == "" {
		dedup = dedup[1:]
	}
	for len(dedup) > 0 && dedup[len(dedup)-1] == "" {
		dedup = dedup[:len(dedup)-1]
	}

	total := len(dedup)
	if maxLines <= 0 || total <= maxLines {
		return strings.Join(dedup, "\n"), false, total
	}

	// On failure, prioritize keeping the tail (errors/stack traces) plus a small head
	if exitCode != 0 {
		headN := maxLines / 4
		if headN < 10 {
			headN = 10
		}
		if headN > maxLines/2 {
			headN = maxLines / 2
		}
		tailN := maxLines - headN
		var out []string
		out = append(out, dedup[:headN]...)
		out = append(out, fmt.Sprintf("... (%d middle lines omitted) ...", total-headN-tailN))
		out = append(out, dedup[total-tailN:]...)
		return strings.Join(out, "\n"), true, total
	}

	// On success, keep head + tail summary
	headN := maxLines / 2
	tailN := maxLines - headN
	var out []string
	out = append(out, dedup[:headN]...)
	out = append(out, fmt.Sprintf("... (%d middle lines omitted) ...", total-headN-tailN))
	out = append(out, dedup[total-tailN:]...)
	return strings.Join(out, "\n"), true, total
}

func runCompressedCmd(args []string) int {
	var cwd string
	var noRtk, rawMode bool
	maxLines := 120
	if !agentMode {
		maxLines = 0
	}
	var cmdArgs []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			cmdArgs = append(cmdArgs, args[i+1:]...)
			break
		}
		if len(cmdArgs) == 0 {
			switch a {
			case "--no-rtk":
				noRtk = true
				continue
			case "--raw":
				rawMode = true
				noRtk = true
				maxLines = 0
				continue
			case "--cwd", "-C":
				if i+1 < len(args) {
					i++
					cwd = expandHome(args[i])
					continue
				}
			case "--max-lines":
				if i+1 < len(args) {
					i++
					if n, err := strconv.Atoi(args[i]); err == nil && n >= 0 {
						maxLines = n
					}
					continue
				}
			}
		}
		cmdArgs = append(cmdArgs, a)
	}
	if len(cmdArgs) == 0 {
		return outErr("usage", "Usage: james-herdr run [--cwd DIR] [--max-lines N] [--no-rtk] [--] <command...>")
	}

	cfg := loadConfig()
	useRtk := !noRtk
	if v, ok := cfg["useRtk"].(bool); ok && !v {
		useRtk = false
	}
	rtkBin := ""
	if useRtk {
		rtkBin = findBinPath("rtk")
	}

	baseBin := filepath.Base(cmdArgs[0])
	usedRtk := false
	var cmd *exec.Cmd
	if rtkBin != "" && rtkSupportedBins[baseBin] {
		cmd = exec.Command(rtkBin, cmdArgs...)
		usedRtk = true
	} else {
		cmd = exec.Command(cmdArgs[0], cmdArgs[1:]...)
	}
	if cwd != "" {
		cmd.Dir = cwd
	}

	var combined bytes.Buffer
	cmd.Stdout = &combined
	cmd.Stderr = &combined

	start := time.Now()
	runErr := cmd.Run()
	durMs := time.Since(start).Milliseconds()

	exitCode := 0
	if runErr != nil {
		if exitErr, ok := runErr.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = 1
			if combined.Len() == 0 {
				combined.WriteString(runErr.Error())
			}
		}
	}

	rawOut := combined.String()
	outStr := rawOut
	truncated := false
	totalLines := 0
	if !rawMode {
		outStr, truncated, totalLines = cleanAndCompressOutput(rawOut, exitCode, maxLines)
	}

	fullLog := ""
	if truncated {
		logPath := filepath.Join(os.TempDir(), fmt.Sprintf("jh-run-%d.log", time.Now().UnixMilli()))
		if os.WriteFile(logPath, []byte(rawOut), 0o600) == nil {
			fullLog = logPath
		}
	}

	rawBytes := len(rawOut)
	outBytes := len(outStr)
	savedPct := 0
	if rawBytes > 0 && outBytes < rawBytes {
		savedPct = int(float64(rawBytes-outBytes) / float64(rawBytes) * 100.0)
	}

	if !agentMode {
		if outStr != "" {
			fmt.Println(outStr)
		}
		if fullLog != "" {
			fmt.Fprintf(os.Stderr, "(full output saved to %s)\n", fullLog)
		}
		return exitCode
	}

	payload := map[string]any{
		"command":    strings.Join(cmdArgs, " "),
		"exitCode":   exitCode,
		"durationMs": durMs,
		"usedRtk":    usedRtk,
		"rawBytes":   rawBytes,
		"outBytes":   outBytes,
		"savedPct":   savedPct,
		"totalLines": totalLines,
		"truncated":  truncated,
		"output":     outStr,
	}
	if fullLog != "" {
		payload["fullLog"] = fullLog
	}
	if exitCode != 0 {
		b, _ := json.Marshal(map[string]any{
			"ok":    false,
			"error": map[string]string{"code": "command_failed", "message": fmt.Sprintf("command exited with code %d", exitCode)},
			"data":  payload,
		})
		fmt.Println(string(b))
		return exitCode
	}
	return outOK(payload, "")
}

type mapFileEntry struct {
	Path    string   `json:"path"`
	Lines   int      `json:"lines"`
	Symbols []string `json:"symbols,omitempty"`
}

func extractGoSymbols(path string) ([]string, int) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, 0
	}
	lineCount := bytes.Count(raw, []byte("\n")) + 1
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, raw, 0)
	if err != nil {
		return nil, lineCount
	}
	var syms []string
	for _, decl := range f.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			pos := fset.Position(d.Pos()).Line
			recv := ""
			if d.Recv != nil && len(d.Recv.List) > 0 {
				var buf bytes.Buffer
				if se, ok := d.Recv.List[0].Type.(*ast.StarExpr); ok {
					if id, ok := se.X.(*ast.Ident); ok {
						buf.WriteString("(*" + id.Name + ") ")
					}
				} else if id, ok := d.Recv.List[0].Type.(*ast.Ident); ok {
					buf.WriteString("(" + id.Name + ") ")
				}
				recv = buf.String()
			}
			syms = append(syms, fmt.Sprintf("L%d func %s%s", pos, recv, d.Name.Name))
		case *ast.GenDecl:
			if d.Tok == token.TYPE {
				for _, sp := range d.Specs {
					if ts, ok := sp.(*ast.TypeSpec); ok {
						pos := fset.Position(ts.Pos()).Line
						kind := "type"
						switch ts.Type.(type) {
						case *ast.StructType:
							kind = "struct"
						case *ast.InterfaceType:
							kind = "interface"
						}
						syms = append(syms, fmt.Sprintf("L%d %s %s", pos, kind, ts.Name.Name))
					}
				}
			}
		}
	}
	return syms, lineCount
}

func extractRegexSymbols(path, ext string) ([]string, int) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0
	}
	defer f.Close()

	var syms []string
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := scanner.Text()
		if len(line) > 300 {
			continue
		}
		switch ext {
		case ".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs":
			if m := jsSymRe.FindStringSubmatch(line); m != nil {
				if m[2] != "" {
					syms = append(syms, fmt.Sprintf("L%d fn %s", lineNo, m[2]))
				} else if m[4] != "" {
					syms = append(syms, fmt.Sprintf("L%d class %s", lineNo, m[4]))
				} else if m[5] != "" {
					syms = append(syms, fmt.Sprintf("L%d const %s", lineNo, m[5]))
				} else if m[7] != "" && m[7] != "if" && m[7] != "for" && m[7] != "while" && m[7] != "switch" && m[7] != "catch" && m[7] != "return" {
					syms = append(syms, fmt.Sprintf("L%d %s()", lineNo, m[7]))
				}
			}
		case ".py":
			if m := pySymRe.FindStringSubmatch(line); m != nil {
				if len(m[1]) <= 4 { // top-level or class method
					if m[3] != "" {
						syms = append(syms, fmt.Sprintf("L%d def %s", lineNo, m[3]))
					} else if m[5] != "" {
						syms = append(syms, fmt.Sprintf("L%d class %s", lineNo, m[5]))
					}
				}
			}
		case ".php":
			if m := phpSymRe.FindStringSubmatch(line); m != nil {
				if m[2] != "" {
					syms = append(syms, fmt.Sprintf("L%d %s %s", lineNo, m[1], m[2]))
				} else if m[3] != "" {
					syms = append(syms, fmt.Sprintf("L%d fn %s", lineNo, m[3]))
				}
			}
		case ".rs":
			if m := rsSymRe.FindStringSubmatch(line); m != nil {
				if m[2] != "" {
					syms = append(syms, fmt.Sprintf("L%d fn %s", lineNo, m[2]))
				} else if m[4] != "" {
					syms = append(syms, fmt.Sprintf("L%d %s %s", lineNo, m[3], m[4]))
				}
			}
		}
		if len(syms) >= 80 {
			break
		}
	}
	return syms, lineNo
}

func runMap(args []string) int {
	dir := "."
	maxFiles := 120
	maxDepth := 6
	extFilter := map[string]bool{}
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--max-files":
			if i+1 < len(args) {
				i++
				if n, err := strconv.Atoi(args[i]); err == nil && n > 0 {
					maxFiles = n
				}
			}
		case "--depth":
			if i+1 < len(args) {
				i++
				if n, err := strconv.Atoi(args[i]); err == nil && n > 0 {
					maxDepth = n
				}
			}
		case "--ext":
			if i+1 < len(args) {
				i++
				for _, e := range strings.Split(args[i], ",") {
					e = strings.TrimSpace(strings.ToLower(e))
					if e != "" && !strings.HasPrefix(e, ".") {
						e = "." + e
					}
					if e != "" {
						extFilter[e] = true
					}
				}
			}
		default:
			if !strings.HasPrefix(args[i], "-") && dir == "." {
				dir = expandHome(args[i])
			}
		}
	}

	absRoot, err := filepath.Abs(dir)
	if err != nil {
		return outErr("invalid_path", err.Error())
	}
	st, err := os.Stat(absRoot)
	if err != nil {
		return outErr("not_found", err.Error())
	}

	supportedExts := map[string]bool{
		".go": true, ".js": true, ".jsx": true, ".ts": true, ".tsx": true,
		".mjs": true, ".cjs": true, ".py": true, ".php": true, ".rs": true,
	}

	var entries []mapFileEntry
	truncated := false
	processFile := func(fullPath, rel string) {
		if isGeneratedOrNoisyPath(rel) {
			return
		}
		ext := strings.ToLower(filepath.Ext(fullPath))
		if len(extFilter) > 0 {
			if !extFilter[ext] {
				return
			}
		} else if !supportedExts[ext] {
			return
		}
		var syms []string
		var lines int
		if ext == ".go" {
			syms, lines = extractGoSymbols(fullPath)
		} else {
			syms, lines = extractRegexSymbols(fullPath, ext)
		}
		entries = append(entries, mapFileEntry{Path: rel, Lines: lines, Symbols: syms})
	}

	if !st.IsDir() {
		processFile(absRoot, filepath.Base(absRoot))
	} else {
		_ = filepath.WalkDir(absRoot, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return nil
			}
			rel, err := filepath.Rel(absRoot, p)
			if err != nil || rel == "." {
				return nil
			}
			depth := strings.Count(rel, string(filepath.Separator)) + 1
			if d.IsDir() {
				if mapSkipDirs[d.Name()] || strings.HasPrefix(d.Name(), ".") || depth > maxDepth {
					return filepath.SkipDir
				}
				return nil
			}
			if len(entries) >= maxFiles {
				truncated = true
				return fs.SkipAll
			}
			processFile(p, filepath.ToSlash(rel))
			return nil
		})
	}

	if entries == nil {
		entries = []mapFileEntry{}
	}
	if agentMode {
		return outOK(map[string]any{
			"root":      absRoot,
			"fileCount": len(entries),
			"truncated": truncated,
			"files":     entries,
		}, "")
	}
	for _, e := range entries {
		fmt.Printf("%s (%dL)\n", e.Path, e.Lines)
		for _, s := range e.Symbols {
			fmt.Printf("  %s\n", s)
		}
	}
	if truncated {
		fmt.Printf("... (truncated at %d files; pass --max-files N to expand)\n", maxFiles)
	}
	return 0
}

type searchMatch struct {
	Line int    `json:"line"`
	Text string `json:"text"`
}

type searchFileResult struct {
	Path    string        `json:"path"`
	Matches []searchMatch `json:"matches"`
}

func runSearch(args []string) int {
	var query, dir, glob string
	var fixed, ignoreCase bool
	maxPerFile := 8
	maxTotal := 60
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--glob", "-g":
			if i+1 < len(args) {
				i++
				glob = args[i]
			}
		case "--fixed", "-F":
			fixed = true
		case "-i", "--ignore-case":
			ignoreCase = true
		case "--max-per-file":
			if i+1 < len(args) {
				i++
				if n, err := strconv.Atoi(args[i]); err == nil && n > 0 {
					maxPerFile = n
				}
			}
		case "--max-total":
			if i+1 < len(args) {
				i++
				if n, err := strconv.Atoi(args[i]); err == nil && n > 0 {
					maxTotal = n
				}
			}
		default:
			if !strings.HasPrefix(args[i], "-") {
				if query == "" {
					query = args[i]
				} else if dir == "" {
					dir = expandHome(args[i])
				}
			}
		}
	}
	if query == "" {
		return outErr("usage", "Usage: james-herdr search <pattern> [dir] [--glob G] [--fixed] [-i] [--max-per-file N] [--max-total N]")
	}
	if dir == "" {
		dir = "."
	}
	rgBin := findBinPath("rg")
	if rgBin == "" {
		return outErr("runtime_missing", "ripgrep (rg) not found in PATH")
	}

	rgArgs := []string{"--json", "--max-count", strconv.Itoa(maxPerFile)}
	if fixed {
		rgArgs = append(rgArgs, "-F")
	}
	if ignoreCase {
		rgArgs = append(rgArgs, "-i")
	}
	if glob != "" {
		rgArgs = append(rgArgs, "--glob", glob)
	}
	for _, g := range defaultGeneratedPatterns {
		rgArgs = append(rgArgs, "--glob", "!"+g)
	}
	rgArgs = append(rgArgs, "--glob", "!*.min.js", "--glob", "!*.min.css", "--glob", "!*.map", "--glob", "!*.lock")
	rgArgs = append(rgArgs, "--", query, dir)

	cmd := exec.Command(rgBin, rgArgs...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	_ = cmd.Run()

	byFile := map[string]*searchFileResult{}
	var order []string
	total := 0
	truncated := false

	scanner := bufio.NewScanner(&stdout)
	scanner.Buffer(make([]byte, 64*1024), 2*1024*1024)
	for scanner.Scan() {
		var ev struct {
			Type string `json:"type"`
			Data struct {
				Path       struct{ Text string } `json:"path"`
				Lines      struct{ Text string } `json:"lines"`
				LineNumber int                   `json:"line_number"`
			} `json:"data"`
		}
		if json.Unmarshal(scanner.Bytes(), &ev) != nil || ev.Type != "match" {
			continue
		}
		if total >= maxTotal {
			truncated = true
			break
		}
		p := ev.Data.Path.Text
		txt := strings.TrimSpace(strings.TrimRight(ev.Data.Lines.Text, "\r\n"))
		if len(txt) > 200 {
			txt = txt[:200] + "…"
		}
		fr, ok := byFile[p]
		if !ok {
			fr = &searchFileResult{Path: p}
			byFile[p] = fr
			order = append(order, p)
		}
		fr.Matches = append(fr.Matches, searchMatch{Line: ev.Data.LineNumber, Text: txt})
		total++
	}

	results := make([]searchFileResult, 0, len(order))
	for _, p := range order {
		results = append(results, *byFile[p])
	}
	if agentMode {
		return outOK(map[string]any{
			"query":        query,
			"dir":          dir,
			"totalMatches": total,
			"fileCount":    len(results),
			"truncated":    truncated,
			"files":        results,
		}, "")
	}
	if len(results) == 0 {
		fmt.Println("No matches.")
		return 0
	}
	for _, fr := range results {
		fmt.Println(fr.Path)
		for _, m := range fr.Matches {
			fmt.Printf("  L%d: %s\n", m.Line, m.Text)
		}
	}
	if truncated {
		fmt.Printf("... (truncated at %d matches)\n", maxTotal)
	}
	return 0
}

func summarizeJSONToMarkdown(raw []byte) (string, error) {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return "", err
	}
	var sb strings.Builder
	var describe func(val any, depth int) string
	describe = func(val any, depth int) string {
		switch x := val.(type) {
		case nil:
			return "null"
		case bool:
			return "bool"
		case float64:
			return "number"
		case string:
			return "string"
		case []any:
			if len(x) == 0 {
				return "[]"
			}
			return fmt.Sprintf("array[%d] of %s", len(x), describe(x[0], depth+1))
		case map[string]any:
			if depth >= 2 {
				return fmt.Sprintf("object{%d keys}", len(x))
			}
			keys := make([]string, 0, len(x))
			for k := range x {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			if len(keys) > 12 {
				keys = append(keys[:12], fmt.Sprintf("...+%d", len(keys)-12))
			}
			return "{" + strings.Join(keys, ", ") + "}"
		default:
			return fmt.Sprintf("%T", val)
		}
	}

	sb.WriteString("# JSON Summary\n\n")
	sb.WriteString(fmt.Sprintf("- **Size**: %d bytes\n", len(raw)))
	sb.WriteString(fmt.Sprintf("- **Root**: `%s`\n\n", describe(v, 0)))

	switch root := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(root))
		for k := range root {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		sb.WriteString("## Top-Level Keys\n\n")
		for _, k := range keys {
			sb.WriteString(fmt.Sprintf("- `%s`: %s\n", k, describe(root[k], 1)))
		}
	case []any:
		sb.WriteString(fmt.Sprintf("## Sample (first %d of %d items)\n\n```json\n", min(3, len(root)), len(root)))
		sample := root
		if len(sample) > 3 {
			sample = sample[:3]
		}
		b, _ := json.MarshalIndent(sample, "", "  ")
		sb.Write(b)
		sb.WriteString("\n```\n")
	}
	return sb.String(), nil
}

func summarizeCSVToMarkdown(raw []byte, maxRows int) (string, error) {
	r := csv.NewReader(bytes.NewReader(raw))
	r.FieldsPerRecord = -1
	records, err := r.ReadAll()
	if err != nil {
		return "", err
	}
	if len(records) == 0 {
		return "(empty CSV)\n", nil
	}
	var sb strings.Builder
	header := records[0]
	sb.WriteString("| " + strings.Join(header, " | ") + " |\n")
	seps := make([]string, len(header))
	for i := range seps {
		seps[i] = "---"
	}
	sb.WriteString("| " + strings.Join(seps, " | ") + " |\n")
	limit := len(records) - 1
	if maxRows > 0 && limit > maxRows {
		limit = maxRows
	}
	for i := 1; i <= limit; i++ {
		row := records[i]
		for len(row) < len(header) {
			row = append(row, "")
		}
		sb.WriteString("| " + strings.Join(row[:len(header)], " | ") + " |\n")
	}
	if len(records)-1 > limit {
		sb.WriteString(fmt.Sprintf("\n*(showing %d of %d rows)*\n", limit, len(records)-1))
	}
	return sb.String(), nil
}

func runToMD(args []string) int {
	var target, outPath string
	maxChars := 24000
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--max-chars":
			if i+1 < len(args) {
				i++
				if n, err := strconv.Atoi(args[i]); err == nil && n >= 0 {
					maxChars = n
				}
			}
		case "--out", "-o":
			if i+1 < len(args) {
				i++
				outPath = expandHome(args[i])
			}
		default:
			if !strings.HasPrefix(args[i], "-") && target == "" {
				target = args[i]
			}
		}
	}
	if target == "" {
		return outErr("usage", "Usage: james-herdr to-md <file-or-url> [--max-chars N] [--out <file>]")
	}

	isURL := strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://")
	if !isURL {
		target = expandHome(target)
	}

	rawBytes := 0
	converter := ""
	var md string

	if !isURL {
		st, err := os.Stat(target)
		if err != nil {
			return outErr("not_found", err.Error())
		}
		rawBytes = int(st.Size())
		ext := strings.ToLower(filepath.Ext(target))
		switch ext {
		case ".json":
			raw, err := os.ReadFile(target)
			if err != nil {
				return outErr("read_error", err.Error())
			}
			if len(raw) <= 2000 {
				md = "```json\n" + strings.TrimSpace(string(raw)) + "\n```\n"
				converter = "builtin-json-inline"
			} else {
				summary, err := summarizeJSONToMarkdown(raw)
				if err != nil {
					return outErr("parse_error", err.Error())
				}
				md = summary
				converter = "builtin-json-schema"
			}
		case ".csv":
			raw, err := os.ReadFile(target)
			if err != nil {
				return outErr("read_error", err.Error())
			}
			table, err := summarizeCSVToMarkdown(raw, 40)
			if err != nil {
				return outErr("parse_error", err.Error())
			}
			md = table
			converter = "builtin-csv"
		case ".md", ".txt":
			raw, err := os.ReadFile(target)
			if err != nil {
				return outErr("read_error", err.Error())
			}
			md = string(raw)
			converter = "passthrough"
		default:
			mdBin := findBinPath("markitdown")
			if mdBin == "" {
				return outErr("runtime_missing", "markitdown not found in PATH (install with: uv tool install 'markitdown[pdf,docx,xlsx,pptx]')")
			}
			cmd := exec.Command(mdBin, target)
			var stdout, stderr bytes.Buffer
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			if err := cmd.Run(); err != nil {
				msg := strings.TrimSpace(stderr.String())
				if msg == "" {
					msg = err.Error()
				}
				return outErr("convert_failed", msg)
			}
			md = stdout.String()
			converter = "markitdown"
		}
	} else {
		if defBin := findBinPath("defuddle"); defBin != "" {
			cmd := exec.Command(defBin, "parse", target, "--md")
			var stdout, stderr bytes.Buffer
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			if err := cmd.Run(); err == nil && strings.TrimSpace(stdout.String()) != "" {
				md = stdout.String()
				converter = "defuddle"
			}
		}
		if md == "" {
			mdBin := findBinPath("markitdown")
			if mdBin == "" {
				return outErr("runtime_missing", "Neither defuddle nor markitdown found in PATH")
			}
			cmd := exec.Command(mdBin, target)
			var stdout, stderr bytes.Buffer
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			if err := cmd.Run(); err != nil {
				msg := strings.TrimSpace(stderr.String())
				if msg == "" {
					msg = err.Error()
				}
				return outErr("convert_failed", msg)
			}
			md = stdout.String()
			converter = "markitdown"
		}
	}

	md = strings.TrimSpace(multiBlankRe.ReplaceAllString(strings.ReplaceAll(md, "\r\n", "\n"), "\n\n"))
	fullMD := md
	truncated := false
	fullPath := ""
	if maxChars > 0 && len(md) > maxChars {
		cut := strings.LastIndex(md[:maxChars], "\n")
		if cut <= 0 {
			cut = maxChars
		}
		md = md[:cut] + "\n\n... (truncated)"
		truncated = true
		p := filepath.Join(os.TempDir(), fmt.Sprintf("jh-md-%d.md", time.Now().UnixMilli()))
		if os.WriteFile(p, []byte(fullMD), 0o600) == nil {
			fullPath = p
		}
	}

	if outPath != "" {
		if err := writeAtomic(outPath, []byte(fullMD+"\n")); err != nil {
			return outErr("write_error", err.Error())
		}
	}

	mdBytes := len(md)
	savedPct := 0
	if rawBytes > 0 && mdBytes < rawBytes {
		savedPct = int(float64(rawBytes-mdBytes) / float64(rawBytes) * 100.0)
	}

	if agentMode {
		payload := map[string]any{
			"source":    target,
			"converter": converter,
			"rawBytes":  rawBytes,
			"mdBytes":   mdBytes,
			"savedPct":  savedPct,
			"truncated": truncated,
			"markdown":  md,
		}
		if fullPath != "" {
			payload["fullPath"] = fullPath
		}
		if outPath != "" {
			payload["outPath"] = outPath
		}
		return outOK(payload, "")
	}
	if outPath != "" {
		fmt.Printf("Wrote %d bytes to %s (converter: %s)\n", len(fullMD), outPath, converter)
		return 0
	}
	fmt.Println(md)
	return 0
}
