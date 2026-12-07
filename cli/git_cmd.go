package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

type gitFileChange struct {
	Path   string `json:"path"`
	Status string `json:"status"`
}

type gitDiffStatItem struct {
	Path    string `json:"path"`
	Add     int    `json:"add"`
	Del     int    `json:"del"`
	Binary  bool   `json:"binary,omitempty"`
	Skipped bool   `json:"skipped,omitempty"`
}

type gitLogEntry struct {
	Hash    string `json:"hash"`
	Subject string `json:"subject"`
	Author  string `json:"author,omitempty"`
	Age     string `json:"age,omitempty"`
}

var defaultGeneratedPatterns = []string{
	"package-lock.json",
	"pnpm-lock.yaml",
	"yarn.lock",
	"bun.lockb",
	"go.sum",
	"Cargo.lock",
	"composer.lock",
	"Gemfile.lock",
	"poetry.lock",
	"gpui-kit.d.ts",
}

func isGeneratedOrNoisyPath(p string) bool {
	base := filepath.Base(p)
	for _, g := range defaultGeneratedPatterns {
		if base == g {
			return true
		}
	}
	lower := strings.ToLower(p)
	for _, ext := range []string{".min.js", ".min.css", ".map", ".pb.go", ".lock"} {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	return false
}

func resolveGitRoot(dirArg string) (string, error) {
	dir := "."
	if strings.TrimSpace(dirArg) != "" {
		dir = expandHome(dirArg)
	}
	cmd := exec.Command("git", "-C", dir, "rev-parse", "--show-toplevel")
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("not a git repository: %s", dir)
	}
	root := strings.TrimSpace(string(out))
	if root == "" {
		return "", fmt.Errorf("not a git repository: %s", dir)
	}
	return root, nil
}

func gitExec(root string, args ...string) (string, string, error) {
	full := append([]string{"-C", root, "--no-optional-locks"}, args...)
	cmd := exec.Command("git", full...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

func parseGitStatusDetail(root string) map[string]any {
	out, _, _ := gitExec(root, "status", "--porcelain=v1", "-b", "--untracked-files=all")
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	branch := "HEAD"
	ahead, behind := 0, 0
	staged := []gitFileChange{}
	unstaged := []gitFileChange{}
	untracked := []string{}
	conflicts := []string{}

	if len(lines) > 0 && strings.HasPrefix(lines[0], "## ") {
		hdr := strings.TrimPrefix(lines[0], "## ")
		if idx := strings.Index(hdr, "..."); idx >= 0 {
			branch = hdr[:idx]
		} else if idx := strings.Index(hdr, " "); idx >= 0 {
			branch = hdr[:idx]
		} else if hdr != "" {
			branch = hdr
		}
		if m := regexp.MustCompile(`ahead (\d+)`).FindStringSubmatch(hdr); len(m) == 2 {
			ahead, _ = strconv.Atoi(m[1])
		}
		if m := regexp.MustCompile(`behind (\d+)`).FindStringSubmatch(hdr); len(m) == 2 {
			behind, _ = strconv.Atoi(m[1])
		}
		lines = lines[1:]
	}

	for _, l := range lines {
		if len(l) < 4 {
			continue
		}
		x := l[0]
		y := l[1]
		path := strings.TrimSpace(l[3:])
		if idx := strings.Index(path, " -> "); idx >= 0 {
			path = path[idx+4:]
		}
		if x == '?' && y == '?' {
			untracked = append(untracked, path)
			continue
		}
		if x == 'U' || y == 'U' || (x == 'A' && y == 'A') || (x == 'D' && y == 'D') {
			conflicts = append(conflicts, path)
			continue
		}
		if x != ' ' && x != '?' {
			staged = append(staged, gitFileChange{Path: path, Status: string(x)})
		}
		if y != ' ' && y != '?' {
			unstaged = append(unstaged, gitFileChange{Path: path, Status: string(y)})
		}
	}

	return map[string]any{
		"root":      root,
		"branch":    branch,
		"ahead":     ahead,
		"behind":    behind,
		"clean":     len(staged) == 0 && len(unstaged) == 0 && len(untracked) == 0 && len(conflicts) == 0,
		"staged":    staged,
		"unstaged":  unstaged,
		"untracked": untracked,
		"conflicts": conflicts,
	}
}

func parseNumstat(raw string, excludeGenerated bool) (items []gitDiffStatItem, skipped []gitDiffStatItem, totalAdd, totalDel int) {
	items = []gitDiffStatItem{}
	skipped = []gitDiffStatItem{}
	for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) < 3 {
			continue
		}
		path := parts[2]
		var add, del int
		bin := parts[0] == "-" || parts[1] == "-"
		if !bin {
			add, _ = strconv.Atoi(parts[0])
			del, _ = strconv.Atoi(parts[1])
		}
		item := gitDiffStatItem{Path: path, Add: add, Del: del, Binary: bin}
		if excludeGenerated && isGeneratedOrNoisyPath(path) {
			item.Skipped = true
			skipped = append(skipped, item)
			continue
		}
		totalAdd += add
		totalDel += del
		items = append(items, item)
	}
	return items, skipped, totalAdd, totalDel
}

func compactDiffText(raw string, maxLines int) (string, bool, int) {
	if strings.TrimSpace(raw) == "" {
		return "", false, 0
	}
	var cleaned []string
	for _, line := range strings.Split(raw, "\n") {
		if strings.HasPrefix(line, "index ") ||
			strings.HasPrefix(line, "similarity index ") ||
			strings.HasPrefix(line, "old mode ") ||
			strings.HasPrefix(line, "new mode ") {
			continue
		}
		cleaned = append(cleaned, line)
	}
	totalLines := len(cleaned)
	truncated := false
	if maxLines > 0 && totalLines > maxLines {
		cleaned = cleaned[:maxLines]
		truncated = true
	}
	return strings.TrimRight(strings.Join(cleaned, "\n"), "\n"), truncated, totalLines
}

func runGit(args []string) int {
	if len(args) == 0 {
		fmt.Println("Usage: james-herdr git <status|diff|log|commit> [args...]")
		return 1
	}
	sub := args[0]
	rest := args[1:]

	switch sub {
	case "status", "st":
		var dirArg string
		for _, a := range rest {
			if !strings.HasPrefix(a, "-") && dirArg == "" {
				dirArg = a
			}
		}
		root, err := resolveGitRoot(dirArg)
		if err != nil {
			return outErr("not_git", err.Error())
		}
		st := parseGitStatusDetail(root)
		if agentMode {
			return outOK(st, "")
		}
		b, _ := json.MarshalIndent(st, "", "  ")
		fmt.Println(string(b))
		return 0

	case "diff":
		var dirArg string
		var staged, statOnly, includeGen bool
		contextLines := 1
		maxLines := 400
		if !agentMode {
			maxLines = 0
		}
		var pathArgs []string
		afterDash := false
		for i := 0; i < len(rest); i++ {
			a := rest[i]
			if a == "--" {
				afterDash = true
				continue
			}
			if afterDash {
				pathArgs = append(pathArgs, a)
				continue
			}
			switch a {
			case "--staged", "--cached":
				staged = true
			case "--stat":
				statOnly = true
			case "--include-generated":
				includeGen = true
			case "--dir", "-C":
				if i+1 < len(rest) {
					i++
					dirArg = rest[i]
				}
			case "--max-lines":
				if i+1 < len(rest) {
					i++
					if n, err := strconv.Atoi(rest[i]); err == nil && n >= 0 {
						maxLines = n
					}
				}
			case "--context", "-U":
				if i+1 < len(rest) {
					i++
					if n, err := strconv.Atoi(rest[i]); err == nil && n >= 0 {
						contextLines = n
					}
				}
			default:
				if !strings.HasPrefix(a, "-") {
					if dirArg == "" && len(pathArgs) == 0 {
						if _, err := resolveGitRoot(a); err == nil {
							dirArg = a
							continue
						}
					}
					pathArgs = append(pathArgs, a)
				}
			}
		}

		root, err := resolveGitRoot(dirArg)
		if err != nil {
			return outErr("not_git", err.Error())
		}

		baseArgs := []string{"diff", "--no-color", "--no-ext-diff"}
		if staged {
			baseArgs = append(baseArgs, "--cached")
		} else {
			baseArgs = append(baseArgs, "HEAD")
		}

		numArgs := append(append([]string{}, baseArgs...), "--numstat")
		if len(pathArgs) > 0 {
			numArgs = append(numArgs, "--")
			numArgs = append(numArgs, pathArgs...)
		}
		numOut, _, numErr := gitExec(root, numArgs...)
		if numErr != nil && !staged {
			// Fallback for repos with no HEAD commit yet
			numArgs = []string{"diff", "--no-color", "--no-ext-diff", "--numstat"}
			if len(pathArgs) > 0 {
				numArgs = append(numArgs, "--")
				numArgs = append(numArgs, pathArgs...)
			}
			numOut, _, _ = gitExec(root, numArgs...)
		}

		files, skipped, totalAdd, totalDel := parseNumstat(numOut, !includeGen)
		if statOnly {
			payload := map[string]any{
				"root":     root,
				"staged":   staged,
				"files":    files,
				"skipped":  skipped,
				"totalAdd": totalAdd,
				"totalDel": totalDel,
			}
			return outOK(payload, fmt.Sprintf("%d file(s), +%d -%d (%d skipped)", len(files), totalAdd, totalDel, len(skipped)))
		}

		diffArgs := append(append([]string{}, baseArgs...), fmt.Sprintf("-U%d", contextLines))
		var pathspec []string
		if len(pathArgs) > 0 {
			pathspec = append(pathspec, pathArgs...)
		} else {
			pathspec = append(pathspec, ".")
		}
		if !includeGen {
			for _, g := range defaultGeneratedPatterns {
				pathspec = append(pathspec, ":(glob,exclude)**/"+g)
			}
			for _, ext := range []string{"*.min.js", "*.min.css", "*.map", "*.pb.go", "*.lock"} {
				pathspec = append(pathspec, ":(glob,exclude)"+ext)
			}
		}
		diffArgs = append(diffArgs, "--")
		diffArgs = append(diffArgs, pathspec...)

		rawDiff, _, diffErr := gitExec(root, diffArgs...)
		if diffErr != nil && !staged {
			fallbackArgs := []string{"diff", "--no-color", "--no-ext-diff", fmt.Sprintf("-U%d", contextLines), "--"}
			fallbackArgs = append(fallbackArgs, pathspec...)
			rawDiff, _, _ = gitExec(root, fallbackArgs...)
		}

		compacted, truncated, totalLines := compactDiffText(rawDiff, maxLines)
		payload := map[string]any{
			"root":       root,
			"staged":     staged,
			"files":      files,
			"skipped":    skipped,
			"totalAdd":   totalAdd,
			"totalDel":   totalDel,
			"totalLines": totalLines,
			"truncated":  truncated,
			"diff":       compacted,
		}
		if agentMode {
			return outOK(payload, "")
		}
		if compacted == "" {
			fmt.Println("(no diff)")
			return 0
		}
		fmt.Println(compacted)
		if truncated {
			fmt.Printf("\n... (truncated at %d of %d lines)\n", maxLines, totalLines)
		}
		return 0

	case "log":
		var dirArg string
		limit := 10
		for i := 0; i < len(rest); i++ {
			a := rest[i]
			switch {
			case a == "-n" || a == "--limit":
				if i+1 < len(rest) {
					i++
					if n, err := strconv.Atoi(rest[i]); err == nil && n > 0 {
						limit = n
					}
				}
			case strings.HasPrefix(a, "-n") && len(a) > 2:
				if n, err := strconv.Atoi(a[2:]); err == nil && n > 0 {
					limit = n
				}
			case !strings.HasPrefix(a, "-") && dirArg == "":
				dirArg = a
			}
		}
		root, err := resolveGitRoot(dirArg)
		if err != nil {
			return outErr("not_git", err.Error())
		}
		out, _, err := gitExec(root, "log", fmt.Sprintf("-n%d", limit), "--format=%h%x09%s%x09%an%x09%cr")
		entries := []gitLogEntry{}
		if err == nil {
			for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
				if line == "" {
					continue
				}
				parts := strings.SplitN(line, "\t", 4)
				if len(parts) < 2 {
					continue
				}
				entry := gitLogEntry{Hash: parts[0], Subject: parts[1]}
				if len(parts) > 2 {
					entry.Author = parts[2]
				}
				if len(parts) > 3 {
					entry.Age = parts[3]
				}
				entries = append(entries, entry)
			}
		}
		if agentMode {
			return outOK(entries, "")
		}
		for _, e := range entries {
			fmt.Printf("%s  %s (%s, %s)\n", e.Hash, e.Subject, e.Author, e.Age)
		}
		return 0

	case "commit":
		var dirArg, msg string
		var stageAll bool
		var files []string
		for i := 0; i < len(rest); i++ {
			switch rest[i] {
			case "-m", "--message":
				if i+1 < len(rest) {
					i++
					msg = rest[i]
				}
			case "--all", "-a":
				stageAll = true
			case "--dir", "-C":
				if i+1 < len(rest) {
					i++
					dirArg = rest[i]
				}
			case "--files", "-f":
				if i+1 < len(rest) {
					i++
					for _, f := range strings.Split(rest[i], ",") {
						if tf := strings.TrimSpace(f); tf != "" {
							files = append(files, tf)
						}
					}
				}
			default:
				if !strings.HasPrefix(rest[i], "-") {
					files = append(files, rest[i])
				}
			}
		}
		if strings.TrimSpace(msg) == "" {
			return outErr("usage", "Usage: james-herdr git commit -m \"<message>\" [--all | --files f1,f2]")
		}
		root, err := resolveGitRoot(dirArg)
		if err != nil {
			return outErr("not_git", err.Error())
		}
		if stageAll {
			if _, stderr, err := gitExec(root, "add", "-A"); err != nil {
				return outErr("git_add_failed", strings.TrimSpace(stderr))
			}
		} else if len(files) > 0 {
			addArgs := append([]string{"add", "--"}, files...)
			if _, stderr, err := gitExec(root, addArgs...); err != nil {
				return outErr("git_add_failed", strings.TrimSpace(stderr))
			}
		}
		if _, stderr, err := gitExec(root, "commit", "-m", msg); err != nil {
			return outErr("git_commit_failed", strings.TrimSpace(stderr))
		}
		hashOut, _, _ := gitExec(root, "rev-parse", "--short", "HEAD")
		subjOut, _, _ := gitExec(root, "log", "-1", "--format=%s")
		numOut, _, _ := gitExec(root, "show", "--numstat", "--format=", "HEAD")
		committedFiles, _, ins, del := parseNumstat(numOut, false)
		return outOK(map[string]any{
			"root":         root,
			"hash":         strings.TrimSpace(hashOut),
			"subject":      strings.TrimSpace(subjOut),
			"filesChanged": len(committedFiles),
			"insertions":   ins,
			"deletions":    del,
		}, fmt.Sprintf("Committed %s: %s (%d files, +%d -%d)", strings.TrimSpace(hashOut), strings.TrimSpace(subjOut), len(committedFiles), ins, del))
	}

	return outErr("unknown_command", fmt.Sprintf("Unknown git command: %s", sub))
}
