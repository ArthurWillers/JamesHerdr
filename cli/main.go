package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"james-herdr/internal/harness"
)

const globalKey = "__global__"

type Folder struct {
	Path  string `json:"path"`
	Label string `json:"label"`
	Role  string `json:"role"`
}

type Project struct {
	ID                     string   `json:"id"`
	Name                   string   `json:"name"`
	Machine                *string  `json:"machine,omitempty"`
	Instructions           string   `json:"instructions"`
	Folders                []Folder `json:"folders"`
	SpaceIDs               []string `json:"spaceIds"`
	AutoScanSubrepos       bool     `json:"autoScanSubrepos"`
	DefaultLeadCLI         string   `json:"defaultLeadCli,omitempty"`
	DefaultLeadModel       string   `json:"defaultLeadModel,omitempty"`
	DefaultWorkerModel     string   `json:"defaultWorkerModel,omitempty"`
	DefaultQualityGate     string   `json:"defaultQualityGate,omitempty"`
	WorktreeBase           string   `json:"worktreeBase,omitempty"`
	EnvPatterns            []string `json:"envPatterns,omitempty"`
	IntegrationBranch      string   `json:"integrationBranch,omitempty"`
	MaxConcurrentWorkers   int      `json:"maxConcurrentWorkers,omitempty"`
	StuckTimeoutMinutes    int      `json:"stuckTimeoutMinutes,omitempty"`
	WorkerTimeoutMinutes   int      `json:"workerTimeoutMinutes,omitempty"`
	RequireApprovalForMain *bool    `json:"requireApprovalForMain,omitempty"`
	AllowAgentGitHooks     bool     `json:"allowAgentGitHooks,omitempty"`
}

// currentProjectsVersion is the schema version this build writes for new or
// older docs. Newer docs are loaded (and preserved) rather than discarded:
// unknown fields are ignored by encoding/json, but the project list and the
// version number must survive a round-trip through an older binary.
const currentProjectsVersion = 2

type ProjectsDoc struct {
	Version  int       `json:"version"`
	Projects []Project `json:"projects"`
}

type SpaceInfo struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	Folder  string  `json:"folder"`
	Active  bool    `json:"active"`
	Machine *string `json:"machine"`
}

type AgentInfo struct {
	Address       string  `json:"address"`
	Space         string  `json:"space"`
	Name          string  `json:"name"`
	Status        string  `json:"status"`
	Cwd           string  `json:"cwd"`
	Kind          string  `json:"kind,omitempty"`
	Machine       *string `json:"machine,omitempty"`
	Role          string  `json:"role,omitempty"`
	ParentAddress string  `json:"parentAddress,omitempty"`
	WorkerKey     string  `json:"workerKey,omitempty"`
	Branch        string  `json:"branch,omitempty"`
	WorktreePath  string  `json:"worktreePath,omitempty"`
	WorkerStatus  string  `json:"workerStatus,omitempty"`
	RequestID     string  `json:"requestId,omitempty"`
}

type StateDoc struct {
	UpdatedAt   int64       `json:"updatedAt"`
	AutoPrompt  bool        `json:"autoPrompt"`
	UseAiMemory bool        `json:"useAiMemory,omitempty"`
	Spaces      []SpaceInfo `json:"spaces"`
	Agents      []AgentInfo `json:"agents,omitempty"`
}

type RoutineItem struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Enabled         bool     `json:"enabled"`
	Engine          string   `json:"engine"`
	Mode            string   `json:"mode"`
	Cmd             string   `json:"cmd"`
	Machine         *string  `json:"machine,omitempty"`
	ScheduleType    string   `json:"scheduleType,omitempty"`
	IntervalMinutes int      `json:"intervalMinutes,omitempty"`
	DailyTime       string   `json:"dailyTime,omitempty"`
	Weekdays        []int    `json:"weekdays,omitempty"`
	CronExpr        string   `json:"cronExpr,omitempty"`
	ProjectID       string   `json:"projectId,omitempty"`
	SpaceID         string   `json:"spaceId,omitempty"`
	Cwd             string   `json:"cwd,omitempty"`
	AgentKey        string   `json:"agentKey,omitempty"`
	AgentName       string   `json:"agentName,omitempty"`
	AgentRun        []string `json:"agentRun,omitempty"`
	AgentModel      string   `json:"agentModel,omitempty"`
	OSBackend       string   `json:"osBackend,omitempty"`
	OSSyncError     string   `json:"osSyncError,omitempty"`
	LastStatus      string   `json:"lastStatus,omitempty"`
	LastRunAt       int64    `json:"lastRunAt,omitempty"`
	LastOutput      string   `json:"lastOutput,omitempty"`
	RunCount        int      `json:"runCount,omitempty"`
	NextRunAt       *int64   `json:"nextRunAt,omitempty"`
}

var (
	agentMode  bool
	outputSink io.Writer
)

func emitAgentJSON(b []byte) {
	if outputSink != nil {
		_, _ = outputSink.Write(append(b, '\n'))
		return
	}
	fmt.Println(string(b))
}

func outOK(data any, human string) int {
	if agentMode {
		b, _ := json.Marshal(map[string]any{"ok": true, "data": data})
		emitAgentJSON(b)
		return 0
	}
	if human != "" {
		fmt.Print(human)
		if !strings.HasSuffix(human, "\n") {
			fmt.Println()
		}
	}
	return 0
}

func outErr(code, msg string) int {
	if agentMode {
		b, _ := json.Marshal(map[string]any{
			"ok":    false,
			"error": map[string]string{"code": code, "message": msg},
		})
		emitAgentJSON(b)
		return 1
	}
	fmt.Fprintln(os.Stderr, msg)
	return 1
}

func outErrRetryable(code, msg string, retryable bool) int {
	if agentMode {
		b, _ := json.Marshal(map[string]any{
			"ok": false,
			"error": map[string]any{
				"code":      code,
				"message":   msg,
				"retryable": retryable,
			},
		})
		emitAgentJSON(b)
		return 1
	}
	fmt.Fprintln(os.Stderr, msg)
	return 1
}

func outErrDetails(code, msg string, retryable bool, details map[string]any) int {
	if agentMode {
		errObj := map[string]any{
			"code":      code,
			"message":   msg,
			"retryable": retryable,
		}
		if len(details) > 0 {
			errObj["details"] = details
		}
		b, _ := json.Marshal(map[string]any{
			"ok":    false,
			"error": errObj,
		})
		emitAgentJSON(b)
		return 1
	}
	fmt.Fprintln(os.Stderr, msg)
	return 1
}

func isHelpFlag(a string) bool {
	return a == "-h" || a == "--help"
}

func hasHelpFlag(args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if isHelpFlag(a) {
			return true
		}
	}
	return false
}

func isFlagToken(a string) bool {
	return len(a) > 1 && strings.HasPrefix(a, "-")
}

func outUsageHelp(usage string) int {
	return outOK(map[string]any{"usage": usage}, usage)
}

func unknownFlagErr(cmd, flag string) int {
	return outErr("usage", fmt.Sprintf("Unknown flag for %s: %s", cmd, flag))
}

type TodoItem struct {
	ID       string `json:"id"`
	Text     string `json:"text"`
	Note     string `json:"note"`
	Priority string `json:"priority"`
	Order    *int   `json:"order,omitempty"`
	Done     bool   `json:"done"`
	Due      string `json:"due,omitempty"`
	DoneAt   *int64 `json:"doneAt,omitempty"`
}

func homeDir() string {
	h, _ := os.UserHomeDir()
	return h
}

func dataDir() string       { return filepath.Join(homeDir(), ".local", "share", "james-herdr") }
func projectsFile() string     { return filepath.Join(dataDir(), "projects.json") }
func projectPrefsFile() string { return filepath.Join(dataDir(), "project-prefs.json") }
func projectsMDDir() string { return filepath.Join(dataDir(), "projects") }
func configFile() string    { return filepath.Join(dataDir(), "config.json") }
func stateFile() string     { return filepath.Join(dataDir(), "state.json") }
func cmdQueueFile() string  { return filepath.Join(dataDir(), "cmd-queue.jsonl") }
func guideFile() string     { return filepath.Join(dataDir(), "HERDR_AGENT.md") }
func todosFile() string     { return filepath.Join(dataDir(), "todos.json") }
func notesFile() string     { return filepath.Join(dataDir(), "notes.json") }
func runbookFile() string   { return filepath.Join(dataDir(), "runbook.json") }
func routinesFile() string  { return filepath.Join(dataDir(), "routines.json") }

func ensureDirs() {
	_ = os.MkdirAll(projectsMDDir(), 0o755)
}

func expandHome(p string) string {
	p = strings.TrimSpace(p)
	if p == "~" {
		return homeDir()
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(homeDir(), p[2:])
	}
	return p
}

func normPath(p string) string {
	e := expandHome(p)
	if len(e) > 1 {
		e = strings.TrimRight(e, "/")
	}
	return e
}

func writeAtomicMode(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := f.Name()
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(tmpName)
	}
	if _, err := f.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := f.Chmod(perm); err != nil {
		cleanup()
		return err
	}
	if err := f.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

func writeAtomic(path string, data []byte) error {
	return writeAtomicMode(path, data, 0o644)
}

func randHex(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func enqueueCmd(payload map[string]any) {
	ensureDirs()
	payload["at"] = time.Now().UnixMilli()
	b, err := json.Marshal(payload)
	if err != nil {
		return
	}
	f, err := os.OpenFile(cmdQueueFile(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(b, '\n'))
}

type ProjectPrefs struct {
	Collapsed map[string]bool `json:"collapsed,omitempty"`
}

func loadProjectPrefs() ProjectPrefs {
	ensureDirs()
	var raw []byte
	var err error
	_ = withFileLock(projectPrefsFile()+".lock", func() error {
		raw, err = os.ReadFile(projectPrefsFile())
		return nil
	})
	if err != nil {
		return ProjectPrefs{Collapsed: map[string]bool{}}
	}
	var prefs ProjectPrefs
	if err := json.Unmarshal(raw, &prefs); err != nil {
		return ProjectPrefs{Collapsed: map[string]bool{}}
	}
	if prefs.Collapsed == nil {
		prefs.Collapsed = map[string]bool{}
	}
	return prefs
}

func saveProjectPrefs(prefs ProjectPrefs) error {
	ensureDirs()
	if prefs.Collapsed == nil {
		prefs.Collapsed = map[string]bool{}
	}
	b, err := json.MarshalIndent(prefs, "", "  ")
	if err != nil {
		return err
	}
	return withFileLock(projectPrefsFile()+".lock", func() error {
		return writeAtomic(projectPrefsFile(), append(b, '\n'))
	})
}

func loadProjects() ProjectsDoc {
	ensureDirs()
	var raw []byte
	var err error
	_ = withFileLock(projectsFile()+".lock", func() error {
		raw, err = os.ReadFile(projectsFile())
		return nil
	})
	if err != nil {
		return ProjectsDoc{Version: currentProjectsVersion, Projects: []Project{}}
	}
	var doc ProjectsDoc
	if err := json.Unmarshal(raw, &doc); err != nil || doc.Version < 0 {
		return ProjectsDoc{Version: currentProjectsVersion, Projects: []Project{}}
	}
	// Version 0 predates versioning; older versions migrate on save. Newer
	// versions load as-is so their projects are never silently dropped.
	if doc.Version == 0 {
		doc.Version = currentProjectsVersion
	}
	if doc.Projects == nil {
		doc.Projects = []Project{}
	}
	// Migrate legacy per-project collapsed flags out of projects.json on first read.
	var rawDoc struct {
		Projects []struct {
			ID        string `json:"id"`
			Collapsed *bool  `json:"collapsed"`
		} `json:"projects"`
	}
	if json.Unmarshal(raw, &rawDoc) == nil {
		migrated := map[string]bool{}
		for _, rp := range rawDoc.Projects {
			if rp.ID != "" && rp.Collapsed != nil {
				migrated[rp.ID] = *rp.Collapsed
			}
		}
		if len(migrated) > 0 {
			prefs := loadProjectPrefs()
			for id, val := range migrated {
				if _, exists := prefs.Collapsed[id]; !exists {
					prefs.Collapsed[id] = val
				}
			}
			if err := saveProjectPrefs(prefs); err == nil {
				saveProjects(doc, false)
			}
		}
	}
	return doc
}

func buildProjectMD(p Project) string {
	var b strings.Builder
	b.WriteString("# Project: " + p.Name + "\n\n## Linked Folders\n")
	if len(p.Folders) == 0 {
		b.WriteString("- (none)\n")
	} else {
		for _, f := range p.Folders {
			role := ""
			if strings.TrimSpace(f.Role) != "" {
				role = " — " + strings.TrimSpace(f.Role)
			}
			b.WriteString(fmt.Sprintf("- `%s`%s\n", f.Path, role))
		}
	}
	if strings.TrimSpace(p.Instructions) != "" {
		b.WriteString("\n## Project Instructions\n\n" + strings.TrimSpace(p.Instructions) + "\n")
	}
	return b.String()
}

func saveProjects(doc ProjectsDoc, notify bool) {
	ensureDirs()
	// Promote older docs to the current version; never downgrade a newer
	// doc's version number (that would mislabel its schema on disk).
	if doc.Version < currentProjectsVersion {
		doc.Version = currentProjectsVersion
	}
	b, _ := json.MarshalIndent(doc, "", "  ")
	_ = withFileLock(projectsFile()+".lock", func() error {
		return writeAtomic(projectsFile(), append(b, '\n'))
	})
	for _, p := range doc.Projects {
		if p.ID != "" {
			_ = os.WriteFile(filepath.Join(projectsMDDir(), p.ID+".md"), []byte(buildProjectMD(p)), 0o644)
		}
	}
	if notify {
		enqueueCmd(map[string]any{"action": "projects.reload"})
	}
}

func findProjectIdx(doc ProjectsDoc, needle string) int {
	q := strings.ToLower(strings.TrimSpace(needle))
	for i, p := range doc.Projects {
		if strings.ToLower(p.ID) == q || strings.ToLower(p.Name) == q {
			return i
		}
	}
	for i, p := range doc.Projects {
		if strings.Contains(strings.ToLower(p.Name), q) || strings.HasPrefix(strings.ToLower(p.ID), q) {
			return i
		}
	}
	return -1
}

func loadState() StateDoc {
	var raw []byte
	var err error
	_ = withFileLock(stateFile()+".lock", func() error {
		raw, err = os.ReadFile(stateFile())
		return nil
	})
	if err != nil {
		return StateDoc{}
	}
	var st StateDoc
	_ = json.Unmarshal(raw, &st)
	return st
}

func resolveSpaceID(needle string) string {
	st := loadState()
	q := strings.ToLower(strings.TrimSpace(needle))
	for _, s := range st.Spaces {
		if strings.ToLower(s.ID) == q || strings.ToLower(s.Name) == q {
			return s.ID
		}
	}
	for _, s := range st.Spaces {
		if strings.Contains(strings.ToLower(s.Name), q) || strings.HasPrefix(strings.ToLower(s.ID), q) {
			return s.ID
		}
	}
	return needle
}

func loadConfig() map[string]any {
	var raw []byte
	var err error
	_ = withFileLock(configFile()+".lock", func() error {
		raw, err = os.ReadFile(configFile())
		return nil
	})
	if err != nil {
		return map[string]any{"autoPrompt": true}
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return map[string]any{"autoPrompt": true}
	}
	return m
}

func saveConfig(m map[string]any) {
	b, _ := json.MarshalIndent(m, "", "  ")
	_ = withFileLock(configFile()+".lock", func() error {
		return writeAtomic(configFile(), append(b, '\n'))
	})
}

func syncAgentFiles(p Project) (int, error) {
	if len(p.Folders) == 0 {
		return 0, fmt.Errorf("project has no linked folders")
	}
	block := "<!-- james-project:start -->\n" + strings.TrimRight(buildProjectMD(p), "\n") + "\n<!-- james-project:end -->"
	re := regexp.MustCompile(`(?s)<!-- james-project:start -->.*?<!-- james-project:end -->\n?`)
	count := 0
	for _, f := range p.Folders {
		root := expandHome(f.Path)
		st, err := os.Stat(root)
		if err != nil || !st.IsDir() {
			continue
		}
		for i, name := range []string{"AGENTS.md", "CLAUDE.md", "GEMINI.md"} {
			target := filepath.Join(root, name)
			_, existsErr := os.Stat(target)
			if i > 0 && existsErr != nil {
				continue
			}
			cur := ""
			if b, err := os.ReadFile(target); err == nil {
				cur = string(b)
			}
			var nxt string
			if re.MatchString(cur) {
				nxt = re.ReplaceAllString(cur, block+"\n")
			} else {
				sep := ""
				if strings.TrimSpace(cur) != "" {
					sep = "\n\n"
				}
				nxt = strings.TrimRight(cur, "\n\r\t ") + sep + block + "\n"
			}
			if err := os.WriteFile(target, []byte(nxt), 0o644); err == nil {
				count++
			}
		}
	}
	return count, nil
}

// ── Parallel Git Scanner ────────────────────────────────────────────────────

type gitRepoInfo struct {
	Root   string
	Branch string
	Dirty  int
	Ahead  int
	Behind int
}

func inspectGitRepo(dir string) *gitRepoInfo {
	topOut, err := exec.Command("git", "-C", dir, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return nil
	}
	root := strings.TrimSpace(string(topOut))
	if root == "" {
		return nil
	}
	stOut, _ := exec.Command("git", "-C", root, "--no-optional-locks", "status", "--porcelain=v1", "-b").Output()
	lines := strings.Split(strings.TrimRight(string(stOut), "\n"), "\n")
	branch := "HEAD"
	ahead, behind, dirty := 0, 0, 0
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
		for _, l := range lines[1:] {
			if strings.TrimSpace(l) != "" {
				dirty++
			}
		}
	}
	return &gitRepoInfo{Root: root, Branch: branch, Dirty: dirty, Ahead: ahead, Behind: behind}
}

func scanGitRepos(dirs []string) []gitRepoInfo {
	seenIn := map[string]bool{}
	var uniq []string
	for _, d := range dirs {
		n := normPath(d)
		if n == "" || seenIn[n] {
			continue
		}
		if st, err := os.Stat(n); err == nil && st.IsDir() {
			seenIn[n] = true
			uniq = append(uniq, n)
		}
	}
	results := make([]*gitRepoInfo, len(uniq))
	var wg sync.WaitGroup
	for i, d := range uniq {
		wg.Add(1)
		go func(idx int, dir string) {
			defer wg.Done()
			results[idx] = inspectGitRepo(dir)
		}(i, d)
	}
	wg.Wait()
	seenRoot := map[string]bool{}
	var out []gitRepoInfo
	for _, r := range results {
		if r == nil || seenRoot[r.Root] {
			continue
		}
		seenRoot[r.Root] = true
		out = append(out, *r)
	}
	return out
}

func runGitScan(args []string) int {
	autoScan := false
	primary := ""
	var dirs []string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--auto-scan":
			autoScan = true
		case "--primary":
			if i+1 < len(args) {
				i++
				primary = expandHome(args[i])
			}
		default:
			dirs = append(dirs, expandHome(args[i]))
		}
	}
	if autoScan && primary != "" {
		if entries, err := os.ReadDir(primary); err == nil {
			for _, e := range entries {
				if !e.IsDir() {
					continue
				}
				sub := filepath.Join(primary, e.Name())
				if _, err := os.Stat(filepath.Join(sub, ".git")); err == nil {
					dirs = append(dirs, sub)
				}
			}
		}
	}
	// Dedupe input dirs preserving order
	seenIn := map[string]bool{}
	var uniq []string
	for _, d := range dirs {
		n := normPath(d)
		if n == "" || seenIn[n] {
			continue
		}
		if st, err := os.Stat(n); err == nil && st.IsDir() {
			seenIn[n] = true
			uniq = append(uniq, n)
		}
	}
	results := make([]*gitRepoInfo, len(uniq))
	var wg sync.WaitGroup
	for i, d := range uniq {
		wg.Add(1)
		go func(idx int, dir string) {
			defer wg.Done()
			results[idx] = inspectGitRepo(dir)
		}(i, d)
	}
	wg.Wait()

	seenRoot := map[string]bool{}
	for _, r := range results {
		if r == nil || seenRoot[r.Root] {
			continue
		}
		seenRoot[r.Root] = true
		fmt.Printf("%s\t%s\t%d\t%d\t%d\n", r.Root, r.Branch, r.Dirty, r.Ahead, r.Behind)
	}
	return 0
}

// ── Project Commands ────────────────────────────────────────────────────────

const projectUsage = "Usage: james-herdr project <list|create|rename|rm|instructions|add-folder|rm-folder|attach-space|detach-space|context|status|sync-agents>"

func runProject(args []string) int {
	if len(args) == 0 {
		return outErr("usage", projectUsage)
	}
	if isHelpFlag(args[0]) {
		return outUsageHelp(projectUsage)
	}
	sub := args[0]
	rest := args[1:]
	if hasHelpFlag(rest) {
		switch sub {
		case "create":
			return outUsageHelp(`Usage: james-herdr project create "<name>" [--folder PATH] [--role R] [--instructions TEXT] [--machine M]`)
		case "rename":
			return outUsageHelp("Usage: james-herdr project rename <project> <new-name>")
		case "rm":
			return outUsageHelp("Usage: james-herdr project rm <project>")
		case "instructions":
			return outUsageHelp("Usage: james-herdr project instructions <project> [text] [--file PATH]")
		case "add-folder":
			return outUsageHelp("Usage: james-herdr project add-folder <project> <path> [--label L] [--role R]")
		case "rm-folder":
			return outUsageHelp("Usage: james-herdr project rm-folder <project> <path-or-label>")
		case "attach-space":
			return outUsageHelp("Usage: james-herdr project attach-space <project> <space>")
		case "detach-space":
			return outUsageHelp("Usage: james-herdr project detach-space <space>")
		case "context":
			return outUsageHelp("Usage: james-herdr project context [project] [--fields folders,git,worktrees,todos,notes,agents]")
		case "status":
			return outUsageHelp("Usage: james-herdr project status [project]")
		default:
			return outUsageHelp(projectUsage)
		}
	}
	doc := loadProjects()

	switch sub {
	case "list", "ls":
		if agentMode {
			return outOK(doc.Projects, "")
		}
		asJSON := len(rest) > 0 && rest[0] == "--json"
		if asJSON {
			b, _ := json.MarshalIndent(doc.Projects, "", "  ")
			fmt.Println(string(b))
			return 0
		}
		if len(doc.Projects) == 0 {
			fmt.Println(`No projects yet. Create one with: james-herdr project create "My Project"`)
			return 0
		}
		for _, p := range doc.Projects {
			fmt.Printf("%s  %s  (%d folders, %d spaces)\n", p.ID, p.Name, len(p.Folders), len(p.SpaceIDs))
			for _, f := range p.Folders {
				role := ""
				if f.Role != "" {
					role = " [" + f.Role + "]"
				}
				fmt.Printf("    - %s%s\n", f.Path, role)
			}
		}
		return 0

	case "create":
		var name, folder, role, instr, machine string
		afterDashDash := false
		for i := 0; i < len(rest); i++ {
			if afterDashDash {
				if name == "" {
					name = rest[i]
				} else {
					name += " " + rest[i]
				}
				continue
			}
			switch rest[i] {
			case "--":
				afterDashDash = true
			case "--folder":
				if i+1 < len(rest) {
					i++
					folder = rest[i]
				}
			case "--role":
				if i+1 < len(rest) {
					i++
					role = rest[i]
				}
			case "--instructions":
				if i+1 < len(rest) {
					i++
					instr = rest[i]
				}
			case "--machine":
				if i+1 < len(rest) {
					i++
					machine = strings.TrimSpace(rest[i])
				}
			default:
				if isFlagToken(rest[i]) {
					return unknownFlagErr("project create", rest[i])
				}
				if name == "" {
					name = rest[i]
				} else {
					name += " " + rest[i]
				}
			}
		}
		name = strings.TrimSpace(name)
		if name == "" {
			fmt.Fprintln(os.Stderr, "Error: project name required")
			return 1
		}
		pid := "proj_" + randHex(4)
		var folders []Folder
		if folder != "" {
			n := normPath(folder)
			folders = append(folders, Folder{Path: folder, Label: filepath.Base(n), Role: role})
		} else {
			folders = []Folder{}
		}
		var machPtr *string
		if machine != "" {
			m := machine
			machPtr = &m
		}
		p := Project{
			ID:               pid,
			Name:             name,
			Machine:          machPtr,
			Instructions:     strings.TrimSpace(instr),
			Folders:          folders,
			SpaceIDs:         []string{},
			AutoScanSubrepos: true,
		}
		doc.Projects = append(doc.Projects, p)
		saveProjects(doc, true)
		return outOK(p, fmt.Sprintf("Created project %s: %s", pid, name))

	case "detach-space":
		if len(rest) < 1 {
			return outErr("usage", "Usage: james-herdr project detach-space <space>")
		}
		sid := resolveSpaceID(rest[0])
		for i := range doc.Projects {
			var kept []string
			for _, x := range doc.Projects[i].SpaceIDs {
				if x != sid {
					kept = append(kept, x)
				}
			}
			doc.Projects[i].SpaceIDs = kept
		}
		saveProjects(doc, true)
		return outOK(map[string]any{"spaceId": sid, "detached": true}, fmt.Sprintf("Detached space %s (now standalone)", sid))
	}

	var idx int
	var contextFields []string
	var contextLimit int
	var contextCursor int
	if sub == "context" {
		var posArg string
		for i := 0; i < len(rest); i++ {
			a := rest[i]
			if a == "--fields" && i+1 < len(rest) {
				i++
				for _, f := range strings.Split(rest[i], ",") {
					f = strings.ToLower(strings.TrimSpace(f))
					if f != "" {
						contextFields = append(contextFields, f)
					}
				}
			} else if strings.HasPrefix(a, "--fields=") {
				for _, f := range strings.Split(strings.TrimPrefix(a, "--fields="), ",") {
					f = strings.ToLower(strings.TrimSpace(f))
					if f != "" {
						contextFields = append(contextFields, f)
					}
				}
			} else if a == "--limit" && i+1 < len(rest) {
				i++
				if n, err := strconv.Atoi(strings.TrimSpace(rest[i])); err == nil && n > 0 {
					contextLimit = n
				}
			} else if strings.HasPrefix(a, "--limit=") {
				if n, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(a, "--limit="))); err == nil && n > 0 {
					contextLimit = n
				}
			} else if a == "--cursor" && i+1 < len(rest) {
				i++
				if n, err := strconv.Atoi(strings.TrimSpace(rest[i])); err == nil && n >= 0 {
					contextCursor = n
				}
			} else if strings.HasPrefix(a, "--cursor=") {
				if n, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(a, "--cursor="))); err == nil && n >= 0 {
					contextCursor = n
				}
			} else if isFlagToken(a) {
				return unknownFlagErr("project context", a)
			} else if posArg == "" {
				posArg = a
			}
		}
		_ = contextLimit
		_ = contextCursor
		if posArg != "" {
			idx = findProjectIdx(doc, posArg)
			if idx < 0 {
				return outErr("not_found", fmt.Sprintf("Project not found: %s", posArg))
			}
		} else {
			st := loadState()
			if cp := resolveProject(doc, st, "", ""); cp != nil {
				idx = findProjectIdx(doc, cp.ID)
			} else {
				return outErr("not_found", "No current project detected; pass a project ID or name, or set JAMES_PROJECT_ID.")
			}
		}
	} else if sub == "status" && len(rest) == 0 {
		st := loadState()
		if cp := resolveProject(doc, st, "", ""); cp != nil {
			idx = findProjectIdx(doc, cp.ID)
		} else {
			return outErr("not_found", "No current project detected; pass a project ID or name.")
		}
	} else {
		if len(rest) < 1 {
			return outErr("usage", "Error: project ID or name required")
		}
		idx = findProjectIdx(doc, rest[0])
		if idx < 0 {
			return outErr("not_found", fmt.Sprintf("Project not found: %s", rest[0]))
		}
	}
	p := &doc.Projects[idx]

	switch sub {
	case "rename":
		var parts []string
		afterDashDash := false
		for i := 1; i < len(rest); i++ {
			if !afterDashDash && rest[i] == "--" {
				afterDashDash = true
				continue
			}
			if !afterDashDash && isFlagToken(rest[i]) {
				return unknownFlagErr("project rename", rest[i])
			}
			parts = append(parts, rest[i])
		}
		if len(parts) < 1 {
			return outErr("usage", "Usage: james-herdr project rename <project> <new-name>")
		}
		p.Name = strings.TrimSpace(strings.Join(parts, " "))
		saveProjects(doc, true)
		return outOK(p, fmt.Sprintf("Renamed %s to %s", p.ID, p.Name))

	case "rm":
		id, name := p.ID, p.Name
		doc.Projects = append(doc.Projects[:idx], doc.Projects[idx+1:]...)
		saveProjects(doc, true)
		_ = os.Remove(filepath.Join(projectsMDDir(), id+".md"))
		return outOK(map[string]any{"id": id, "name": name, "removed": true}, fmt.Sprintf("Removed project %s (%s)", id, name))

	case "instructions":
		var text, file string
		afterDashDash := false
		for i := 1; i < len(rest); i++ {
			if !afterDashDash && rest[i] == "--" {
				afterDashDash = true
				continue
			}
			if !afterDashDash && rest[i] == "--file" && i+1 < len(rest) {
				i++
				file = rest[i]
			} else if !afterDashDash && isFlagToken(rest[i]) {
				return unknownFlagErr("project instructions", rest[i])
			} else {
				if text != "" {
					text += " "
				}
				text += rest[i]
			}
		}
		if file != "" {
			b, err := os.ReadFile(expandHome(file))
			if err != nil {
				return outErr("read_failed", err.Error())
			}
			text = string(b)
		}
		p.Instructions = strings.TrimSpace(text)
		saveProjects(doc, true)
		return outOK(map[string]any{"id": p.ID, "name": p.Name, "instructions": p.Instructions}, fmt.Sprintf("Updated instructions for %s", p.Name))

	case "add-folder":
		if len(rest) < 2 {
			return outErr("usage", "Usage: james-herdr project add-folder <project> <path> [--label L] [--role R]")
		}
		pathArg := rest[1]
		var label, role string
		for i := 2; i < len(rest); i++ {
			if rest[i] == "--label" && i+1 < len(rest) {
				i++
				label = rest[i]
			} else if rest[i] == "--role" && i+1 < len(rest) {
				i++
				role = rest[i]
			} else if isFlagToken(rest[i]) {
				return unknownFlagErr("project add-folder", rest[i])
			}
		}
		n := normPath(pathArg)
		if label == "" {
			label = filepath.Base(n)
		}
		exists := false
		for _, f := range p.Folders {
			if normPath(f.Path) == n {
				exists = true
				break
			}
		}
		if !exists {
			p.Folders = append(p.Folders, Folder{Path: pathArg, Label: label, Role: role})
			saveProjects(doc, true)
		}
		return outOK(p, fmt.Sprintf("Added folder %s to %s", pathArg, p.Name))

	case "rm-folder":
		if len(rest) < 2 {
			return outErr("usage", "Usage: james-herdr project rm-folder <project> <path-or-label>")
		}
		q := strings.ToLower(strings.TrimSpace(rest[1]))
		before := len(p.Folders)
		var kept []Folder
		for _, f := range p.Folders {
			if strings.ToLower(f.Path) != q && strings.ToLower(f.Label) != q {
				kept = append(kept, f)
			}
		}
		p.Folders = kept
		saveProjects(doc, true)
		return outOK(map[string]any{"id": p.ID, "removed": before - len(kept)}, fmt.Sprintf("Removed %d folder(s) from %s", before-len(kept), p.Name))

	case "attach-space":
		if len(rest) < 2 {
			return outErr("usage", "Usage: james-herdr project attach-space <project> <space>")
		}
		sid := resolveSpaceID(rest[1])
		for i := range doc.Projects {
			var kept []string
			for _, x := range doc.Projects[i].SpaceIDs {
				if x != sid {
					kept = append(kept, x)
				}
			}
			doc.Projects[i].SpaceIDs = kept
		}
		doc.Projects[idx].SpaceIDs = append(doc.Projects[idx].SpaceIDs, sid)
		saveProjects(doc, true)
		return outOK(map[string]any{"projectId": doc.Projects[idx].ID, "spaceId": sid}, fmt.Sprintf("Attached space %s to project %s", sid, doc.Projects[idx].Name))

	case "context":
		saveProjects(doc, false)
		md := buildProjectMD(*p)
		res := map[string]any{
			"project":  p,
			"markdown": md,
			"path":     filepath.Join(projectsMDDir(), p.ID+".md"),
		}
		if len(contextFields) > 0 {
			want := map[string]bool{}
			for _, f := range contextFields {
				switch f {
				case "all":
					for _, k := range []string{"folders", "git", "worktrees", "todos", "notes", "agents"} {
						want[k] = true
					}
				case "folders", "git", "worktrees", "todos", "notes", "agents":
					want[f] = true
				default:
					return outErr("usage", fmt.Sprintf("Unknown field for project context: %s (allowed: folders, git, worktrees, todos, notes, agents, all)", f))
				}
			}
			var dirs []string
			for _, f := range p.Folders {
				dirs = append(dirs, expandHome(f.Path))
			}
			if want["folders"] {
				res["folders"] = p.Folders
			}
			var repos []gitRepoInfo
			if want["git"] || want["worktrees"] {
				repos = scanGitRepos(dirs)
			}
			if want["git"] {
				res["git"] = repos
			}
			if want["worktrees"] {
				res["worktrees"] = listProjectWorktrees(repos)
			}
			if want["todos"] {
				todos := loadTodos()
				pending := []TodoItem{}
				for _, it := range todos[p.ID] {
					if !it.Done {
						pending = append(pending, it)
					}
				}
				res["todos"] = map[string]any{
					"bucket":  p.ID,
					"pending": pending,
					"total":   len(todos[p.ID]),
				}
			}
			if want["notes"] {
				notes := loadNotes()
				nb := ensureNoteBucket(notes, p.ID)
				res["notes"] = map[string]any{
					"bucket":  p.ID,
					"active":  nb.Active,
					"local":   nb.activeContent(),
					"notes":   nb.Notes,
					"summary": noteSummary(nb),
				}
			}
			if want["agents"] {
				st := loadState()
				spaceSet := map[string]bool{}
				for _, sid := range p.SpaceIDs {
					spaceSet[sid] = true
				}
				projAgents := []AgentInfo{}
				for _, a := range st.Agents {
					if spaceSet[a.Space] {
						projAgents = append(projAgents, a)
						continue
					}
					if a.Cwd != "" {
						nc := normPath(a.Cwd)
						for _, f := range p.Folders {
							nf := normPath(f.Path)
							if nf != "" && (nc == nf || strings.HasPrefix(nc, nf+"/")) {
								projAgents = append(projAgents, a)
								break
							}
						}
					}
				}
				res["agents"] = projAgents
			}
		}
		if agentMode {
			return outOK(res, "")
		}
		fmt.Print(md)
		if len(contextFields) > 0 {
			b, _ := json.MarshalIndent(res, "", "  ")
			fmt.Println(string(b))
		}
		return 0

	case "status":
		var dirs []string
		for _, f := range p.Folders {
			dirs = append(dirs, expandHome(f.Path))
		}
		infos := scanGitRepos(dirs)
		if agentMode {
			return outOK(map[string]any{"project": p.Name, "id": p.ID, "repos": infos}, "")
		}
		fmt.Printf("Project: %s (%d repo(s))\n", p.Name, len(infos))
		for _, r := range infos {
			fmt.Printf("  %-35s  %s  dirty:%d  ahead:%d  behind:%d\n", r.Root, r.Branch, r.Dirty, r.Ahead, r.Behind)
		}
		return 0

	case "sync-agents":
		saveProjects(doc, false)
		n, err := syncAgentFiles(*p)
		if err != nil {
			return outErr("sync_failed", err.Error())
		}
		return outOK(map[string]any{"updated": n}, fmt.Sprintf("%d", n))
	}

	return outErr("unknown_command", fmt.Sprintf("Unknown project command: %s", sub))
}

// ── Space / Agent / Config Commands ─────────────────────────────────────────

const spaceUsage = "Usage: james-herdr space <list|current|new|select|close|prune>"

func runSpace(args []string) int {
	if len(args) == 0 {
		return outErr("usage", spaceUsage)
	}
	if isHelpFlag(args[0]) {
		return outUsageHelp(spaceUsage)
	}
	sub := args[0]
	rest := args[1:]
	if hasHelpFlag(rest) {
		switch sub {
		case "new":
			return outUsageHelp("Usage: james-herdr space new [folder] [--name N] [--project P] [--machine M]")
		case "select":
			return outUsageHelp("Usage: james-herdr space select <space>")
		case "close":
			return outUsageHelp("Usage: james-herdr space close <id-or-name>")
		default:
			return outUsageHelp(spaceUsage)
		}
	}
	switch sub {
	case "list", "ls":
		st := loadState()
		if agentMode {
			return outOK(st.Spaces, "")
		}
		if len(rest) > 0 && rest[0] == "--json" {
			b, _ := json.MarshalIndent(st.Spaces, "", "  ")
			fmt.Println(string(b))
			return 0
		}
		doc := loadProjects()
		projBySpace := map[string]string{}
		for _, p := range doc.Projects {
			for _, sid := range p.SpaceIDs {
				projBySpace[sid] = p.Name
			}
		}
		for _, s := range st.Spaces {
			mark := " "
			if s.Active {
				mark = "*"
			}
			tag := "[standalone]"
			if pn, ok := projBySpace[s.ID]; ok {
				tag = "[" + pn + "]"
			}
			fmt.Printf("%s %s  %s %s  %s\n", mark, s.ID, s.Name, tag, s.Folder)
		}
		return 0

	case "current":
		st := loadState()
		var cur *SpaceInfo
		for i := range st.Spaces {
			if st.Spaces[i].Active {
				cur = &st.Spaces[i]
				break
			}
		}
		if cur == nil {
			return outErr("no_active_space", "No active space found.")
		}
		doc := loadProjects()
		var proj *Project
		for i := range doc.Projects {
			for _, sid := range doc.Projects[i].SpaceIDs {
				if sid == cur.ID {
					proj = &doc.Projects[i]
					break
				}
			}
		}
		var projSummary any
		pName := "[standalone]"
		if proj != nil {
			projSummary = map[string]any{"id": proj.ID, "name": proj.Name}
			pName = "[" + proj.Name + "]"
		}
		return outOK(map[string]any{"space": cur, "project": projSummary}, fmt.Sprintf("%s  %s %s  %s", cur.ID, cur.Name, pName, cur.Folder))

	case "new":
		payload := map[string]any{"action": "space.new"}
		for i := 0; i < len(rest); i++ {
			switch rest[i] {
			case "--name":
				if i+1 < len(rest) {
					i++
					payload["name"] = rest[i]
				}
			case "--project":
				if i+1 < len(rest) {
					i++
					doc := loadProjects()
					if idx := findProjectIdx(doc, rest[i]); idx >= 0 {
						payload["projectId"] = doc.Projects[idx].ID
					}
				}
			case "--machine":
				if i+1 < len(rest) {
					i++
					payload["machine"] = rest[i]
				}
			default:
				if isFlagToken(rest[i]) {
					return unknownFlagErr("space new", rest[i])
				}
				payload["folder"] = expandHome(rest[i])
			}
		}
		enqueueCmd(payload)
		return outOK(payload, "Queued new space creation in Herdr.")

	case "select":
		if len(rest) < 1 {
			return outErr("usage", "Usage: james-herdr space select <space>")
		}
		sid := resolveSpaceID(rest[0])
		enqueueCmd(map[string]any{"action": "space.select", "spaceId": sid})
		return outOK(map[string]any{"spaceId": sid, "queued": true}, fmt.Sprintf("Queued focus on space %s.", sid))

	case "close":
		if len(rest) < 1 {
			return outErr("usage", "Usage: james-herdr space close <id-or-name>")
		}
		st := loadState()
		sid := resolveSpaceID(rest[0])
		var target *SpaceInfo
		for i := range st.Spaces {
			if st.Spaces[i].ID == sid {
				target = &st.Spaces[i]
				break
			}
		}
		if target == nil {
			return outErr("not_found", fmt.Sprintf("Space not found: %s", rest[0]))
		}
		enqueueCmd(map[string]any{"action": "space.close", "spaceId": target.ID})
		return outOK(map[string]any{"spaceId": target.ID, "name": target.Name, "queued": true}, fmt.Sprintf("Queued close for space %s (%s).", target.Name, target.ID))

	case "prune":
		dryRun := false
		for _, a := range rest {
			if a == "--dry-run" || a == "-n" {
				dryRun = true
			}
		}
		st := loadState()
		var pruned []SpaceInfo
		prunedIDs := map[string]bool{}
		for _, s := range st.Spaces {
			if s.Machine != nil && strings.TrimSpace(*s.Machine) != "" {
				continue
			}
			if strings.TrimSpace(s.Folder) == "" {
				continue
			}
			fp := expandHome(s.Folder)
			if _, err := os.Stat(fp); os.IsNotExist(err) {
				pruned = append(pruned, s)
				prunedIDs[s.ID] = true
				if !dryRun {
					enqueueCmd(map[string]any{"action": "space.close", "spaceId": s.ID})
				}
			}
		}
		if pruned == nil {
			pruned = []SpaceInfo{}
		}
		activeSpaceIDs := map[string]bool{}
		for _, s := range st.Spaces {
			if !prunedIDs[s.ID] {
				activeSpaceIDs[s.ID] = true
			}
		}
		var staleProjectSpaceIDs []string
		hasState := st.UpdatedAt > 0 || len(st.Spaces) > 0
		if hasState {
			doc := loadProjects()
			projChanged := false
			for i := range doc.Projects {
				var kept []string
				for _, sid := range doc.Projects[i].SpaceIDs {
					if !activeSpaceIDs[sid] {
						staleProjectSpaceIDs = append(staleProjectSpaceIDs, sid)
						projChanged = true
						continue
					}
					kept = append(kept, sid)
				}
				if kept == nil {
					kept = []string{}
				}
				doc.Projects[i].SpaceIDs = kept
			}
			if !dryRun && projChanged {
				saveProjects(doc, true)
			}
		}
		if staleProjectSpaceIDs == nil {
			staleProjectSpaceIDs = []string{}
		}
		if agentMode {
			return outOK(map[string]any{
				"pruned":               pruned,
				"count":                len(pruned),
				"staleProjectSpaceIds": staleProjectSpaceIDs,
				"staleCount":           len(staleProjectSpaceIDs),
				"dryRun":               dryRun,
			}, "")
		}
		if len(pruned) == 0 && len(staleProjectSpaceIDs) == 0 {
			fmt.Println("No orphan spaces or stale project spaceIds found.")
			return 0
		}
		verb := "Pruned"
		if dryRun {
			verb = "Would prune"
		}
		for _, s := range pruned {
			fmt.Printf("%s %s  %s  %s\n", verb, s.ID, s.Name, s.Folder)
		}
		if len(pruned) > 0 {
			fmt.Printf("%s %d orphan space(s).\n", verb, len(pruned))
		}
		if len(staleProjectSpaceIDs) > 0 {
			fmt.Printf("%s %d stale project spaceId(s) from projects.json.\n", verb, len(staleProjectSpaceIDs))
		}
		return 0
	}
	return outErr("unknown_command", fmt.Sprintf("Unknown space command: %s", sub))
}

func resolveAgentAddr(needle string) string {
	st := loadState()
	q := strings.ToLower(strings.TrimSpace(needle))
	for _, a := range st.Agents {
		if strings.ToLower(a.Address) == q || strings.ToLower(a.Name) == q || strings.ToLower(a.Space) == q {
			return a.Address
		}
	}
	sid := resolveSpaceID(needle)
	for _, a := range st.Agents {
		if a.Space == sid {
			return a.Address
		}
	}
	for _, a := range st.Agents {
		if strings.Contains(strings.ToLower(a.Name), q) || strings.HasPrefix(strings.ToLower(a.Address), q) {
			return a.Address
		}
	}
	return needle
}

func findOpenSpaceForProject(proj Project, st StateDoc) *SpaceInfo {
	byID := map[string]SpaceInfo{}
	for _, s := range st.Spaces {
		byID[s.ID] = s
	}
	var fallback *SpaceInfo
	for _, sid := range proj.SpaceIDs {
		if s, ok := byID[sid]; ok {
			sc := s
			if sc.Active {
				return &sc
			}
			if fallback == nil {
				fallback = &sc
			}
		}
	}
	if fallback != nil {
		return fallback
	}
	for _, s := range st.Spaces {
		if s.Folder == "" {
			continue
		}
		nf := normPath(s.Folder)
		for _, f := range proj.Folders {
			fp := normPath(f.Path)
			if fp != "" && (nf == fp || strings.HasPrefix(nf, fp+"/")) {
				sc := s
				if sc.Active {
					return &sc
				}
				if fallback == nil {
					fallback = &sc
				}
			}
		}
	}
	return fallback
}

const agentUsage = "Usage: james-herdr agent <list|launch|delegate|workers|merge-worker|resume|handoff|send|focus>"

func runAgent(args []string) int {
	if len(args) == 0 {
		return outErr("usage", agentUsage)
	}
	if isHelpFlag(args[0]) {
		return outUsageHelp(agentUsage)
	}
	sub := args[0]
	rest := args[1:]
	if hasHelpFlag(rest) {
		switch sub {
		case "launch":
			return outUsageHelp("Usage: james-herdr agent launch [--central] [--space S] [--project P] [--cli C] [--model M] [--prompt TEXT] [--memory|--no-memory]")
		case "delegate":
			return outUsageHelp(agentDelegateUsage)
		case "workers":
			return outUsageHelp(agentWorkersUsage)
		case "merge-worker":
			return outUsageHelp(agentMergeWorkerUsage)
		case "resume":
			return outUsageHelp(agentResumeUsage)
		case "handoff":
			return outUsageHelp(agentHandoffUsage)
		case "send":
			return outUsageHelp(`Usage: james-herdr agent send <address-or-space> "<message>" [--request-id ID]`)
		case "focus":
			return outUsageHelp("Usage: james-herdr agent focus <address-or-space>")
		default:
			return outUsageHelp(agentUsage)
		}
	}
	switch sub {
	case "list", "ls":
		st := loadState()
		if agentMode {
			return outOK(st.Agents, "")
		}
		if len(rest) > 0 && rest[0] == "--json" {
			b, _ := json.MarshalIndent(st.Agents, "", "  ")
			fmt.Println(string(b))
			return 0
		}
		if len(st.Agents) == 0 {
			fmt.Println("(no running agents)")
			return 0
		}
		for _, a := range st.Agents {
			fmt.Printf("%-14s  %-10s  %-22s  %s\n", a.Address, a.Status, a.Name, a.Cwd)
		}
		return 0

	case "launch":
		payload := map[string]any{"action": "agent.launch", "central": false}
		var spaceArg, projArg string
		for i := 0; i < len(rest); i++ {
			switch rest[i] {
			case "--central":
				payload["central"] = true
			case "--memory":
				payload["memory"] = true
			case "--no-memory":
				payload["memory"] = false
			case "--space":
				if i+1 < len(rest) {
					i++
					spaceArg = rest[i]
				}
			case "--project", "-p":
				if i+1 < len(rest) {
					i++
					projArg = rest[i]
				}
			case "--cli":
				if i+1 < len(rest) {
					i++
					payload["cli"] = rest[i]
				}
			case "--model":
				if i+1 < len(rest) {
					i++
					payload["model"] = rest[i]
				}
			case "--prompt":
				if i+1 < len(rest) {
					i++
					payload["prompt"] = rest[i]
				}
			default:
				if isFlagToken(rest[i]) {
					return unknownFlagErr("agent launch", rest[i])
				}
			}
		}
		central, _ := payload["central"].(bool)
		if !central {
			st := loadState()
			if spaceArg != "" {
				sid := resolveSpaceID(spaceArg)
				found := false
				for _, s := range st.Spaces {
					if s.ID == sid {
						found = true
						break
					}
				}
				if !found {
					return outErr("not_found", fmt.Sprintf("Space %q is not open (verify with `jh space list` or use `--project <name>`).", spaceArg))
				}
				payload["spaceId"] = sid
			} else if projArg != "" {
				doc := loadProjects()
				idx := findProjectIdx(doc, projArg)
				if idx < 0 {
					return outErr("not_found", fmt.Sprintf("Project not found: %s", projArg))
				}
				proj := doc.Projects[idx]
				payload["projectId"] = proj.ID
				payload["projectName"] = proj.Name
				if open := findOpenSpaceForProject(proj, st); open != nil {
					payload["spaceId"] = open.ID
				} else {
					folder := homeDir()
					if len(proj.Folders) > 0 && strings.TrimSpace(proj.Folders[0].Path) != "" {
						folder = expandHome(proj.Folders[0].Path)
					}
					payload["createSpace"] = true
					payload["folder"] = folder
					if proj.Machine != nil && *proj.Machine != "" {
						payload["machine"] = *proj.Machine
					}
				}
			}
		}
		enqueueCmd(payload)
		return outOK(payload, "Queued agent launch in Herdr.")

	case "delegate":
		return runAgentDelegate(rest)

	case "workers":
		return runAgentWorkers(rest)
	case "merge-worker":
		return runAgentMergeWorker(rest)
	case "discard-worker":
		return runAgentDiscardWorker(rest)
	case "resume":
		return runAgentResume(rest)
	case "handoff":
		return runAgentHandoff(rest)

	case "send":
		var reqID string
		var pos []string
		for i := 0; i < len(rest); i++ {
			if rest[i] == "--request-id" && i+1 < len(rest) {
				i++
				reqID = strings.TrimSpace(rest[i])
			} else if strings.HasPrefix(rest[i], "--request-id=") {
				reqID = strings.TrimSpace(strings.TrimPrefix(rest[i], "--request-id="))
			} else if isFlagToken(rest[i]) && len(pos) == 0 {
				return unknownFlagErr("agent send", rest[i])
			} else {
				pos = append(pos, rest[i])
			}
		}
		if len(pos) < 2 {
			return outErr("usage", "Usage: james-herdr agent send <address-or-space> \"<message>\" [--request-id ID]")
		}
		if strings.EqualFold(strings.TrimSpace(os.Getenv("JAMES_AGENT_ROLE")), "lead") && reqID == "" {
			return outErr("missing_request_id", "Project Lead must pass --request-id when calling `agent send` (idempotency requirement).")
		}
		addr := resolveAgentAddr(pos[0])
		msg := strings.Join(pos[1:], " ")
		if reqID != "" {
			claim, err := claimIdempotency(reqID, "agent.send", map[string]any{
				"address": addr,
				"message": msg,
			})
			if err != nil {
				return handleIdempotencyClaimErr(err)
			}
			if claim.Duplicate {
				return outOK(duplicateResultWithFlag(claim.Entry.Result), fmt.Sprintf("Duplicate request %s (already queued for %s).", reqID, addr))
			}
		}
		payload := map[string]any{"action": "agent.send", "address": addr, "message": msg}
		if reqID != "" {
			payload["requestId"] = reqID
		}
		enqueueCmd(payload)
		if reqID != "" {
			_ = completeIdempotency(reqID, payload)
		}
		return outOK(payload, fmt.Sprintf("Queued message to agent %s.", addr))

	case "focus":
		if len(rest) < 1 {
			return outErr("usage", "Usage: james-herdr agent focus <address-or-space>")
		}
		addr := resolveAgentAddr(rest[0])
		payload := map[string]any{"action": "agent.focus", "address": addr}
		enqueueCmd(payload)
		return outOK(payload, fmt.Sprintf("Queued focus on agent %s.", addr))
	}
	return outErr("unknown_command", fmt.Sprintf("Unknown agent command: %s", sub))
}

const configUsage = "Usage: james-herdr config <get [key] | set <key> <value>>"

func runConfig(args []string) int {
	if len(args) == 0 {
		return outErr("usage", configUsage)
	}
	if isHelpFlag(args[0]) || hasHelpFlag(args[1:]) {
		return outUsageHelp(configUsage)
	}
	cfg := loadConfig()
	switch args[0] {
	case "get":
		if agentMode {
			if len(args) > 1 {
				return outOK(map[string]any{"key": args[1], "value": cfg[args[1]]}, "")
			}
			return outOK(cfg, "")
		}
		if len(args) > 1 {
			b, _ := json.Marshal(cfg[args[1]])
			fmt.Println(string(b))
		} else {
			b, _ := json.MarshalIndent(cfg, "", "  ")
			fmt.Println(string(b))
		}
		return 0
	case "set":
		if len(args) < 3 {
			return outErr("usage", "Usage: james-herdr config set <key> <value>")
		}
		k, v := args[1], args[2]
		var parsed any = v
		switch strings.ToLower(v) {
		case "true", "1", "on", "yes":
			parsed = true
		case "false", "0", "off", "no":
			parsed = false
		}
		cfg[k] = parsed
		saveConfig(cfg)
		enqueueCmd(map[string]any{"action": "config.set", "key": k, "value": parsed})
		b, _ := json.Marshal(parsed)
		return outOK(map[string]any{"key": k, "value": parsed}, fmt.Sprintf("Set %s = %s", k, string(b)))
	}
	return outErr("unknown_command", fmt.Sprintf("Unknown config command: %s", args[0]))
}

// ── To-do CLI (100% compatible with james-todo) ─────────────────────────────

func loadTodos() map[string][]TodoItem {
	var raw []byte
	var err error
	_ = withFileLock(todosFile()+".lock", func() error {
		raw, err = os.ReadFile(todosFile())
		return nil
	})
	if err != nil {
		return map[string][]TodoItem{}
	}
	var m map[string][]TodoItem
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return map[string][]TodoItem{}
	}
	return m
}

func saveTodos(m map[string][]TodoItem) {
	b, _ := json.MarshalIndent(m, "", "  ")
	_ = withFileLock(todosFile()+".lock", func() error {
		return writeAtomic(todosFile(), append(b, '\n'))
	})
}

func findProjectForContext(projArg, spaceArg string) *Project {
	doc := loadProjects()
	st := loadState()
	if p := resolveProject(doc, st, projArg, spaceArg); p != nil {
		cp := *p
		return &cp
	}
	return nil
}

func detectTodoBucket(general bool, space, projArg string) string {
	if general {
		return globalKey
	}
	if p := findProjectForContext(projArg, space); p != nil {
		return p.ID
	}
	if space != "" {
		if f, ok := spaceFolderFor(space); ok {
			return f
		}
		abs, err := filepath.Abs(expandHome(space))
		if err == nil {
			return abs
		}
		return space
	}
	cwd, _ := os.Getwd()
	out, err := exec.Command("git", "-C", cwd, "rev-parse", "--show-toplevel").Output()
	if err == nil && strings.TrimSpace(string(out)) != "" {
		return strings.TrimSpace(string(out))
	}
	return cwd
}

func findTodoItem(items []TodoItem, query string) (int, string) {
	q := strings.TrimSpace(query)
	if q == "" {
		return -1, "Empty query"
	}
	for i, it := range items {
		if it.ID == q {
			return i, ""
		}
	}
	var pref []int
	for i, it := range items {
		if strings.HasPrefix(it.ID, q) {
			pref = append(pref, i)
		}
	}
	if len(pref) == 1 {
		return pref[0], ""
	}
	if len(pref) > 1 {
		return -1, fmt.Sprintf("Ambiguous id prefix '%s'", q)
	}
	low := strings.ToLower(q)
	var txt []int
	for i, it := range items {
		if strings.Contains(strings.ToLower(it.Text), low) {
			txt = append(txt, i)
		}
	}
	if len(txt) == 1 {
		return txt[0], ""
	}
	if len(txt) > 1 {
		return -1, fmt.Sprintf("Multiple to-dos match '%s'; pass an id prefix", q)
	}
	return -1, fmt.Sprintf("No to-do matching '%s'", q)
}

func formatTodoItem(it TodoItem) string {
	mark := " "
	if it.Done {
		mark = "x"
	}
	prio := it.Priority
	if prio == "" {
		prio = "medium"
	}
	sid := it.ID
	if len(sid) > 8 {
		sid = sid[:8]
	}
	line := fmt.Sprintf("[%s] %s (%s) %s", mark, sid, prio, it.Text)
	note := strings.TrimSpace(it.Note)
	if note != "" {
		first := strings.SplitN(note, "\n", 2)[0]
		if len(first) > 80 {
			first = first[:80]
		}
		line += "\n    note: " + first
	}
	return line
}

const todoUsage = "Usage: jh todo <list|add|done|reopen|note|rm|order> [options]"

func runTodo(args []string) int {
	if len(args) == 0 || isHelpFlag(args[0]) {
		return outUsageHelp(todoUsage)
	}
	cmd := args[0]
	rest := args[1:]
	if hasHelpFlag(rest) {
		switch cmd {
		case "add":
			return outUsageHelp(`Usage: jh todo add "<task>" [--prio high|medium|low] [--note "..."] [--general] [--project P] [--space S]`)
		case "order", "move":
			return outUsageHelp("Usage: jh todo order <id-or-text> <up|down|top|bottom|N>")
		default:
			return outUsageHelp(todoUsage)
		}
	}

	var general, all, pending, doneOnly, asJSON bool
	var space, projArg, prio, note string
	prio = "medium"
	var pos []string
	afterDashDash := false

	for i := 0; i < len(rest); i++ {
		if afterDashDash {
			pos = append(pos, rest[i])
			continue
		}
		switch rest[i] {
		case "--":
			afterDashDash = true
		case "-g", "--general":
			general = true
		case "-a", "--all":
			all = true
		case "--pending":
			pending = true
		case "--done":
			doneOnly = true
		case "--json":
			asJSON = true
		case "-p", "--project":
			if i+1 < len(rest) {
				i++
				projArg = rest[i]
			}
		case "-s", "--space":
			if i+1 < len(rest) {
				i++
				space = rest[i]
			}
		case "--prio":
			if i+1 < len(rest) {
				i++
				prio = rest[i]
			}
		case "--note":
			if i+1 < len(rest) {
				i++
				note = rest[i]
			}
		default:
			if isFlagToken(rest[i]) {
				return unknownFlagErr("todo "+cmd, rest[i])
			}
			pos = append(pos, rest[i])
		}
	}

	switch cmd {
	case "list", "ls":
		data := loadTodos()
		var buckets []string
		if all {
			for k := range data {
				buckets = append(buckets, k)
			}
			sort.Strings(buckets)
		} else {
			buckets = []string{detectTodoBucket(general, space, projArg)}
		}
		out := map[string][]TodoItem{}
		prioRank := func(p string) int {
			switch p {
			case "high":
				return 0
			case "low":
				return 2
			default:
				return 1
			}
		}
		for _, b := range buckets {
			var filtered []TodoItem
			for _, it := range data[b] {
				if pending && it.Done {
					continue
				}
				if doneOnly && !it.Done {
					continue
				}
				filtered = append(filtered, it)
			}
			sort.SliceStable(filtered, func(i, j int) bool {
				if filtered[i].Done != filtered[j].Done {
					return !filtered[i].Done
				}
				pi, pj := prioRank(filtered[i].Priority), prioRank(filtered[j].Priority)
				if pi != pj {
					return pi < pj
				}
				oi, oj := i, j
				if filtered[i].Order != nil {
					oi = *filtered[i].Order
				}
				if filtered[j].Order != nil {
					oj = *filtered[j].Order
				}
				return oi < oj
			})
			if filtered == nil {
				filtered = []TodoItem{}
			}
			out[b] = filtered
		}
		if agentMode {
			return outOK(out, "")
		}
		if asJSON {
			b, _ := json.MarshalIndent(out, "", "  ")
			fmt.Println(string(b))
			return 0
		}
		printed := false
		for _, b := range buckets {
			items := out[b]
			if len(items) == 0 && all {
				continue
			}
			lbl := b
			if b == globalKey {
				lbl = "General"
			}
			fmt.Printf("== %s (%d) ==\n", lbl, len(items))
			if len(items) == 0 {
				fmt.Println("  (empty)")
			}
			for _, it := range items {
				fmt.Println("  " + strings.ReplaceAll(formatTodoItem(it), "\n", "\n  "))
			}
			printed = true
		}
		if !printed {
			fmt.Println("(no to-dos)")
		}
		return 0

	case "add":
		text := strings.TrimSpace(strings.Join(pos, " "))
		if text == "" {
			return outErr("validation", "Error: to-do text cannot be empty")
		}
		if prio != "high" && prio != "medium" && prio != "low" {
			prio = "medium"
		}
		data := loadTodos()
		bucket := detectTodoBucket(general, space, projArg)
		item := TodoItem{
			ID:       randHex(4),
			Text:     text,
			Note:     strings.TrimSpace(note),
			Priority: prio,
			Done:     false,
		}
		data[bucket] = append([]TodoItem{item}, data[bucket]...)
		saveTodos(data)
		return outOK(map[string]any{"bucket": bucket, "item": item}, fmt.Sprintf("Added %s: %s", item.ID, text))

	case "order", "move":
		if len(pos) < 2 {
			return outErr("usage", "Usage: james-herdr todo order <id-or-text> <up|down|top|bottom|N>")
		}
		query, dir := pos[0], strings.ToLower(strings.TrimSpace(pos[1]))
		data := loadTodos()
		var search []string
		if general || space != "" || projArg != "" {
			search = []string{detectTodoBucket(general, space, projArg)}
		} else {
			b := detectTodoBucket(false, "", "")
			search = append(search, b)
			if b != globalKey {
				search = append(search, globalKey)
			}
			for k := range data {
				if k != b && k != globalKey {
					search = append(search, k)
				}
			}
		}
		for _, b := range search {
			items := data[b]
			idx, errMsg := findTodoItem(items, query)
			if idx >= 0 {
				it := items[idx]
				p := it.Priority
				if p == "" {
					p = "medium"
				}
				type entry struct {
					origIdx int
					ord     int
				}
				var grp []entry
				for i, x := range items {
					xp := x.Priority
					if xp == "" {
						xp = "medium"
					}
					if !x.Done && xp == p {
						o := i
						if x.Order != nil {
							o = *x.Order
						}
						grp = append(grp, entry{origIdx: i, ord: o})
					}
				}
				sort.SliceStable(grp, func(i, j int) bool { return grp[i].ord < grp[j].ord })
				gPos := -1
				for i, g := range grp {
					if g.origIdx == idx {
						gPos = i
						break
					}
				}
				if gPos < 0 {
					return outErr("invalid", "Cannot reorder a completed to-do")
				}
				targetPos := gPos
				switch dir {
				case "up":
					if gPos > 0 {
						targetPos = gPos - 1
					}
				case "down":
					if gPos < len(grp)-1 {
						targetPos = gPos + 1
					}
				case "top", "first":
					targetPos = 0
				case "bottom", "last":
					targetPos = len(grp) - 1
				default:
					if n, err := strconv.Atoi(dir); err == nil {
						if n < 1 {
							n = 1
						}
						if n > len(grp) {
							n = len(grp)
						}
						targetPos = n - 1
					} else {
						return outErr("usage", "Order target must be up|down|top|bottom|<number>")
					}
				}
				moved := grp[gPos]
				grp = append(grp[:gPos], grp[gPos+1:]...)
				grp = append(grp[:targetPos], append([]entry{moved}, grp[targetPos:]...)...)
				for newOrd, g := range grp {
					v := newOrd
					items[g.origIdx].Order = &v
				}
				data[b] = items
				saveTodos(data)
				return outOK(map[string]any{"bucket": b, "id": it.ID, "priority": p, "position": targetPos + 1}, fmt.Sprintf("Moved %s to #%d in %s priority.", it.ID, targetPos+1, p))
			}
			if strings.HasPrefix(errMsg, "Ambiguous") || strings.HasPrefix(errMsg, "Multiple") {
				return outErr("ambiguous", errMsg)
			}
		}
		return outErr("not_found", fmt.Sprintf("No to-do matching '%s'", query))

	case "done", "tick", "reopen", "undo", "note", "rm", "del", "delete":
		if len(pos) < 1 {
			return outErr("usage", fmt.Sprintf("Error: query required for %s", cmd))
		}
		query := pos[0]
		data := loadTodos()
		var search []string
		if general || space != "" || projArg != "" {
			search = []string{detectTodoBucket(general, space, projArg)}
		} else {
			b := detectTodoBucket(false, "", "")
			search = append(search, b)
			if b != globalKey {
				search = append(search, globalKey)
			}
			for k := range data {
				if k != b && k != globalKey {
					search = append(search, k)
				}
			}
		}
		for _, b := range search {
			items := data[b]
			idx, errMsg := findTodoItem(items, query)
			if idx >= 0 {
				it := items[idx]
				sid := it.ID
				if len(sid) > 8 {
					sid = sid[:8]
				}
				var msg string
				switch cmd {
				case "done", "tick":
					now := time.Now().UnixMilli()
					items[idx].Done = true
					items[idx].DoneAt = &now
					msg = fmt.Sprintf("Done %s: %s", sid, it.Text)
				case "reopen", "undo":
					items[idx].Done = false
					items[idx].DoneAt = nil
					msg = fmt.Sprintf("Reopened %s: %s", sid, it.Text)
				case "note":
					items[idx].Note = strings.TrimSpace(strings.Join(pos[1:], " "))
					msg = fmt.Sprintf("Updated note on %s", sid)
				case "rm", "del", "delete":
					items = append(items[:idx], items[idx+1:]...)
					msg = fmt.Sprintf("Removed %s: %s", sid, it.Text)
				}
				data[b] = items
				saveTodos(data)
				return outOK(map[string]any{"bucket": b, "id": it.ID, "action": cmd}, msg)
			}
			if strings.HasPrefix(errMsg, "Ambiguous") || strings.HasPrefix(errMsg, "Multiple") {
				return outErr("ambiguous", errMsg)
			}
		}
		return outErr("not_found", fmt.Sprintf("No to-do matching '%s'", query))
	}

	return outErr("unknown_command", fmt.Sprintf("Unknown todo command: %s", cmd))
}

func runSetupRules() int {
	ensureDirs()
	binPath := filepath.Join(homeDir(), ".local", "bin", "jh")
	guide := fmt.Sprintf(`# Herdr To-dos — Agent CLI Guide (`+"`jh todo`"+`)

Manage the user's Herdr To-do list from any directory using `+"`%s todo`"+` (or `+"`jh todo`"+`):

## Commands
- `+"`jh [--agent] todo list [--pending|--done|--all|--general|--json]`"+` — list to-dos (auto-detects current git repo / folder; `+"`--general`"+` for global to-dos; `+"`--all`"+` for every space; `+"`--agent`"+` for compact JSON)
- `+"`jh [--agent] todo add \"<task>\" [--prio high|medium|low] [--note \"...\"] [--general]`"+` — create a new to-do
- `+"`jh [--agent] todo done <id-or-text>`"+` — mark a to-do completed (searches current repo, General, and all other spaces)
- `+"`jh [--agent] todo reopen <id-or-text>`"+` — reopen a completed to-do
- `+"`jh [--agent] todo note <id-or-text> \"<note>\"`"+` — set or update a to-do's note
- `+"`jh [--agent] todo rm <id-or-text>`"+` — delete a to-do

## Workflow
- Always run `+"`jh todo done <id>`"+` once you finish a task assigned from Herdr To-dos.
- If a task reveals follow-up work, add it with `+"`jh todo add \"<follow-up>\"`"+`.
- For full workspace context (project, git status, to-dos, notes, running agents, `+"`ai-memory`"+`), run `+"`jh --agent context`"+`.
`, binPath)
	_ = os.WriteFile(filepath.Join(dataDir(), "AGENT_GUIDE.md"), []byte(guide), 0o644)

	startMark := "<!-- james-todo:start -->"
	endMark := "<!-- james-todo:end -->"
	block := fmt.Sprintf(`%s
## JamesHerdr Workspace & To-dos (`+"`jh`"+`)
You can inspect and manage the user's JamesHerdr workspace from any directory using `+"`%s`"+` (`+"`jh`"+` / `+"`james-herdr`"+`). Pass `+"`--agent`"+` (or `+"`JAMES_AGENT=1`"+`) for compact JSON output:
- `+"`jh --agent context`"+` — 1-call snapshot (active space, project, git status, pending to-dos, notes, running agents, optional `+"`ai-memory`"+`)
- `+"`jh --agent project status [proj]`"+` / `+"`jh --agent agent list`"+` / `+"`jh --agent note get`"+` / `+"`jh --agent memory status`"+`
- `+"`jh todo list [--pending|--done|--all|--general]`"+` — list to-dos (auto-detects current repo/folder; `+"`--general`"+` for global to-dos)
- `+"`jh todo add \"<task>\" [--prio high|medium|low] [--note \"...\"] [--general]`"+` — create a to-do
- `+"`jh todo done <id-or-text>`"+` — mark a to-do completed
- `+"`jh todo reopen <id-or-text>`"+` — reopen a completed to-do
- `+"`jh todo note <id-or-text> \"<note>\"`"+` — update a to-do's note
- `+"`jh todo rm <id-or-text>`"+` — delete a to-do
Full workspace CLI guide: `+"`~/.local/share/james-herdr/HERDR_AGENT.md`"+`. When finishing a task assigned from Herdr To-dos, mark it done with `+"`jh todo done <id>`"+`.
%s`, startMark, binPath, endMark)

	re := regexp.MustCompile(`(?s)<!-- james-todo:start -->.*?<!-- james-todo:end -->\n?`)
	// Remove legacy block from ~/.agents/AGENTS.md so it isn't duplicated alongside ~/.gemini/GEMINI.md
	sharedAgentsMD := filepath.Join(homeDir(), ".agents", "AGENTS.md")
	if raw, err := os.ReadFile(sharedAgentsMD); err == nil {
		cleaned := strings.TrimSpace(re.ReplaceAllString(string(raw), ""))
		if cleaned == "" {
			_ = os.Remove(sharedAgentsMD)
		} else {
			_ = writeAtomic(sharedAgentsMD, []byte(cleaned+"\n"))
		}
	}
	targets := []string{
		filepath.Join(homeDir(), ".claude", "CLAUDE.md"),
		filepath.Join(homeDir(), ".gemini", "GEMINI.md"),
		filepath.Join(homeDir(), ".codex", "AGENTS.md"),
	}
	for _, target := range targets {
		if st, err := os.Stat(filepath.Dir(target)); err != nil || !st.IsDir() {
			continue
		}
		cur := ""
		if b, err := os.ReadFile(target); err == nil {
			cur = string(b)
		}
		var nxt string
		if re.MatchString(cur) {
			nxt = re.ReplaceAllString(cur, block+"\n")
		} else {
			sep := ""
			if strings.TrimSpace(cur) != "" {
				sep = "\n\n"
			}
			nxt = strings.TrimRight(cur, "\n\r\t ") + sep + block + "\n"
		}
		_ = os.WriteFile(target, []byte(nxt), 0o644)
	}
	fmt.Printf("Updated AGENT_GUIDE.md and agent rule files for %s.\n", binPath)
	return 0
}

// ── Notes, Routines, Context & Optional ai-memory ───────────────────────────

// NoteEntry is a single titled page inside a note bucket (project, space
// folder, or __global__). NoteBucket keeps the legacy single-note behaviour
// as its first/main entry so old data migrates without content loss.
type NoteEntry struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Content string `json:"content"`
}

type NoteBucket struct {
	Notes  []NoteEntry `json:"notes"`
	Active string      `json:"active,omitempty"`
}

const mainNoteID = "main"
const mainNoteTitle = "Main"

func newNoteBucket() *NoteBucket {
	return &NoteBucket{
		Notes:  []NoteEntry{{ID: mainNoteID, Title: mainNoteTitle, Content: ""}},
		Active: mainNoteID,
	}
}

// normalizeNoteBucket guarantees a bucket always has at least the main note
// and a valid active pointer, filling in missing ids/titles defensively.
func normalizeNoteBucket(b *NoteBucket) *NoteBucket {
	if b == nil {
		return newNoteBucket()
	}
	if len(b.Notes) == 0 {
		b.Notes = []NoteEntry{{ID: mainNoteID, Title: mainNoteTitle, Content: ""}}
	}
	seen := map[string]bool{}
	for i := range b.Notes {
		if strings.TrimSpace(b.Notes[i].ID) == "" {
			b.Notes[i].ID = fmt.Sprintf("n%d-%d", i, time.Now().UnixNano())
		}
		if strings.TrimSpace(b.Notes[i].Title) == "" {
			if b.Notes[i].ID == mainNoteID {
				b.Notes[i].Title = mainNoteTitle
			} else {
				b.Notes[i].Title = "Untitled"
			}
		}
		if seen[b.Notes[i].ID] {
			b.Notes[i].ID = fmt.Sprintf("%s-%d", b.Notes[i].ID, i)
		}
		seen[b.Notes[i].ID] = true
	}
	if b.findByID(b.Active) == nil {
		b.Active = b.Notes[0].ID
	}
	return b
}

func (b *NoteBucket) findByID(id string) *NoteEntry {
	if b == nil {
		return nil
	}
	for i := range b.Notes {
		if b.Notes[i].ID == id {
			return &b.Notes[i]
		}
	}
	return nil
}

// findNote resolves a selector by exact id first, then case-insensitive
// exact title. Returns nil when nothing matches.
func (b *NoteBucket) findNote(selector string) *NoteEntry {
	if b == nil {
		return nil
	}
	selector = strings.TrimSpace(selector)
	if selector == "" {
		return nil
	}
	if n := b.findByID(selector); n != nil {
		return n
	}
	for i := range b.Notes {
		if strings.EqualFold(b.Notes[i].Title, selector) {
			return &b.Notes[i]
		}
	}
	return nil
}

func (b *NoteBucket) activeEntry() *NoteEntry {
	normalizeNoteBucket(b)
	return b.findByID(b.Active)
}

func (b *NoteBucket) activeContent() string {
	if n := b.activeEntry(); n != nil {
		return n.Content
	}
	return ""
}

func newNoteID() string {
	return fmt.Sprintf("n%x", time.Now().UnixNano())
}

// loadNotes reads notes.json, migrating the legacy shape
// (bucket -> plain string) into a bucket holding a single "Main" note.
func loadNotes() map[string]*NoteBucket {
	var raw []byte
	var err error
	_ = withFileLock(notesFile()+".lock", func() error {
		raw, err = os.ReadFile(notesFile())
		return nil
	})
	if err != nil {
		return map[string]*NoteBucket{}
	}
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(raw, &rawMap); err != nil || rawMap == nil {
		return map[string]*NoteBucket{}
	}
	out := make(map[string]*NoteBucket, len(rawMap))
	for k, v := range rawMap {
		trimmed := strings.TrimSpace(string(v))
		if strings.HasPrefix(trimmed, "\"") {
			var s string
			if err := json.Unmarshal(v, &s); err != nil {
				continue
			}
			b := newNoteBucket()
			b.Notes[0].Content = s
			out[k] = b
			continue
		}
		var b NoteBucket
		if err := json.Unmarshal(v, &b); err != nil {
			continue
		}
		out[k] = normalizeNoteBucket(&b)
	}
	return out
}

func saveNotes(m map[string]*NoteBucket) {
	for k := range m {
		m[k] = normalizeNoteBucket(m[k])
	}
	b, _ := json.MarshalIndent(m, "", "  ")
	_ = withFileLock(notesFile()+".lock", func() error {
		return writeAtomic(notesFile(), append(b, '\n'))
	})
}

func ensureNoteBucket(notes map[string]*NoteBucket, bucket string) *NoteBucket {
	b := normalizeNoteBucket(notes[bucket])
	notes[bucket] = b
	return b
}

func loadRoutines() []RoutineItem {
	var raw []byte
	var err error
	_ = withFileLock(routinesFile()+".lock", func() error {
		raw, err = os.ReadFile(routinesFile())
		return nil
	})
	if err != nil {
		return []RoutineItem{}
	}
	var list []RoutineItem
	if err := json.Unmarshal(raw, &list); err != nil || list == nil {
		return []RoutineItem{}
	}
	return list
}

func saveRoutines(list []RoutineItem) {
	b, _ := json.MarshalIndent(list, "", "  ")
	_ = withFileLock(routinesFile()+".lock", func() error {
		return writeAtomic(routinesFile(), append(b, '\n'))
	})
}

func findAiMemoryBin() string {
	if p, err := exec.LookPath("ai-memory"); err == nil && p != "" {
		return p
	}
	local := filepath.Join(homeDir(), ".local", "bin", "ai-memory")
	if st, err := os.Stat(local); err == nil && !st.IsDir() {
		return local
	}
	return ""
}

func isAiMemoryRunning() bool {
	if strings.TrimSpace(os.Getenv("JH_TEST_AI_MEMORY_RUNNING")) == "1" {
		return true
	}
	if out, err := exec.Command("systemctl", "--user", "is-active", "ai-memory").Output(); err == nil {
		return strings.TrimSpace(string(out)) == "active"
	}
	return false
}

// aiMemoryDefaultEnabled turns ai-memory wrapping ON by default whenever it is
// installed and running, unless config.json explicitly sets useAiMemory.
func aiMemoryDefaultEnabled(cfg map[string]any, installed, running bool) bool {
	if !installed {
		return false
	}
	if v, ok := cfg["useAiMemory"].(bool); ok {
		return v
	}
	return running
}

func detectAiMemory() map[string]any {
	bin := findAiMemoryBin()
	cfg := loadConfig()
	installed := bin != ""
	running := installed && isAiMemoryRunning()
	_, configured := cfg["useAiMemory"].(bool)
	enabled := aiMemoryDefaultEnabled(cfg, installed, running)
	info := map[string]any{
		"installed":  installed,
		"path":       bin,
		"enabled":    enabled,
		"configured": configured,
		"running":    running,
	}
	if installed {
		if v, err := exec.Command(bin, "--version").Output(); err == nil {
			info["version"] = strings.TrimSpace(string(v))
		}
	}
	return info
}

// spaceFolderFor returns the canonical (space.folder) bucket for a space
// reference (id or name), matching the UI's activeSpaceInfo scopeId.
func spaceFolderFor(spaceArg string) (string, bool) {
	st := loadState()
	sid := resolveSpaceID(spaceArg)
	for _, s := range st.Spaces {
		if s.ID == sid && s.Folder != "" {
			return normPath(s.Folder), true
		}
	}
	return "", false
}

func resolveNoteBucket(general bool, spaceArg, projArg string) string {
	if general {
		return globalKey
	}
	if p := findProjectForContext(projArg, spaceArg); p != nil {
		return p.ID
	}
	if spaceArg != "" {
		if f, ok := spaceFolderFor(spaceArg); ok {
			return f
		}
		st := loadState()
		sid := resolveSpaceID(spaceArg)
		for _, s := range st.Spaces {
			if s.ID == sid {
				return s.ID
			}
		}
		return normPath(spaceArg)
	}
	if cwd, err := os.Getwd(); err == nil && cwd != "" {
		nc := normPath(cwd)
		// Inside the active space: use its canonical folder bucket, not the
		// pane subdirectory, otherwise the note never shows in the UI.
		st := loadState()
		for _, s := range st.Spaces {
			if s.Active && s.Folder != "" {
				nf := normPath(s.Folder)
				if nc == nf || strings.HasPrefix(nc, nf+"/") {
					return nf
				}
			}
		}
		return nc
	}
	return globalKey
}

const noteUsage = "Usage: james-herdr note <list|get|set|append|add|rename|rm|activate> [--general] [--project P] [--space S] [--note <id-or-title>] [text]"

func noteSummary(b *NoteBucket) []map[string]any {
	out := []map[string]any{}
	if b == nil {
		return out
	}
	for _, n := range b.Notes {
		content := strings.TrimSpace(n.Content)
		preview := ""
		if content != "" {
			preview = strings.SplitN(content, "\n", 2)[0]
			if len(preview) > 80 {
				preview = preview[:79] + "…"
			}
		}
		out = append(out, map[string]any{
			"id": n.ID, "title": n.Title, "bytes": len(n.Content),
			"preview": preview, "active": n.ID == b.Active,
		})
	}
	return out
}

func runNote(args []string) int {
	if len(args) == 0 {
		return outErr("usage", noteUsage)
	}
	if isHelpFlag(args[0]) {
		return outUsageHelp(noteUsage)
	}
	sub := args[0]
	rest := args[1:]
	if hasHelpFlag(rest) {
		return outUsageHelp(noteUsage)
	}
	general := false
	scopeSpecified := false
	spaceArg := ""
	projArg := ""
	noteArg := ""
	var pos []string
	afterDashDash := false
	for i := 0; i < len(rest); i++ {
		arg := rest[i]
		if afterDashDash {
			pos = append(pos, arg)
			continue
		}
		switch {
		case arg == "--":
			afterDashDash = true
		case arg == "--general" || arg == "-g":
			general = true
			scopeSpecified = true
		case arg == "--project" || arg == "-p":
			scopeSpecified = true
			if i+1 < len(rest) {
				i++
				projArg = rest[i]
			}
		case arg == "--space" || arg == "-s":
			scopeSpecified = true
			if i+1 < len(rest) {
				i++
				spaceArg = rest[i]
			}
		case arg == "--note" || arg == "-n":
			if i+1 < len(rest) {
				i++
				noteArg = rest[i]
			}
		case strings.HasPrefix(arg, "--note="):
			noteArg = strings.TrimPrefix(arg, "--note=")
		case strings.HasPrefix(arg, "--project="):
			scopeSpecified = true
			projArg = strings.TrimPrefix(arg, "--project=")
		case strings.HasPrefix(arg, "--space="):
			scopeSpecified = true
			spaceArg = strings.TrimPrefix(arg, "--space=")
		default:
			if isFlagToken(arg) {
				return unknownFlagErr("note "+sub, arg)
			}
			pos = append(pos, arg)
		}
	}
	notes := loadNotes()
	// resolveTarget picks the entry addressed by --note (finding or, for
	// set/append, creating it) or the bucket's active note otherwise.
	resolveTarget := func(bucket string, create bool) (*NoteEntry, *NoteBucket) {
		b := ensureNoteBucket(notes, bucket)
		if noteArg == "" {
			return b.activeEntry(), b
		}
		if n := b.findNote(noteArg); n != nil {
			return n, b
		}
		if !create {
			return nil, b
		}
		entry := NoteEntry{ID: newNoteID(), Title: noteArg, Content: ""}
		b.Notes = append(b.Notes, entry)
		b.Active = entry.ID
		return &b.Notes[len(b.Notes)-1], b
	}
	switch sub {
	case "list", "ls":
		if scopeSpecified {
			bucket := resolveNoteBucket(general, spaceArg, projArg)
			b := ensureNoteBucket(notes, bucket)
			if agentMode {
				return outOK(map[string]any{"bucket": bucket, "active": b.Active, "notes": noteSummary(b)}, "")
			}
			fmt.Printf("%s:\n", bucket)
			for _, s := range noteSummary(b) {
				marker := "  "
				if s["active"] == true {
					marker = "* "
				}
				fmt.Printf("%s%s (%s): %s\n", marker, s["title"], s["id"], s["preview"])
			}
			return 0
		}
		if agentMode {
			out := map[string]any{}
			for k, b := range notes {
				out[k] = map[string]any{"active": b.Active, "notes": noteSummary(b)}
			}
			return outOK(out, "")
		}
		if len(notes) == 0 {
			fmt.Println("(no notes)")
			return 0
		}
		keys := make([]string, 0, len(notes))
		for k := range notes {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			for _, s := range noteSummary(notes[k]) {
				if strings.TrimSpace(fmt.Sprint(s["preview"])) == "" && s["preview"] == "" {
					continue
				}
				marker := "  "
				if s["active"] == true {
					marker = "* "
				}
				fmt.Printf("%s [%s] %s (%s): %s\n", marker, k, s["title"], s["id"], s["preview"])
			}
		}
		return 0

	case "get":
		bucket := resolveNoteBucket(general, spaceArg, projArg)
		selector := noteArg
		if selector == "" && len(pos) > 0 {
			selector = pos[0]
		}
		saved := noteArg
		noteArg = selector
		entry, b := resolveTarget(bucket, false)
		noteArg = saved
		if entry == nil {
			return outErr("note_not_found", fmt.Sprintf("No note %q in %s. Notes: %v", selector, bucket, noteSummary(b)))
		}
		return outOK(map[string]any{"bucket": bucket, "id": entry.ID, "title": entry.Title, "active": entry.ID == b.Active, "content": entry.Content}, entry.Content)

	case "set":
		bucket := resolveNoteBucket(general, spaceArg, projArg)
		text := strings.Join(pos, " ")
		entry, _ := resolveTarget(bucket, true)
		entry.Content = text
		saveNotes(notes)
		return outOK(map[string]any{"bucket": bucket, "id": entry.ID, "title": entry.Title, "bytes": len(text)}, fmt.Sprintf("Saved note %q for %s (%d bytes).", entry.Title, bucket, len(text)))

	case "append":
		if len(pos) == 0 {
			return outErr("usage", "Usage: james-herdr note append [--general] [--project P] [--space S] [--note <id-or-title>] \"<text>\"")
		}
		bucket := resolveNoteBucket(general, spaceArg, projArg)
		entry, _ := resolveTarget(bucket, true)
		cur := strings.TrimRight(entry.Content, "\n")
		add := strings.Join(pos, " ")
		if cur != "" {
			entry.Content = cur + "\n" + add + "\n"
		} else {
			entry.Content = add + "\n"
		}
		saveNotes(notes)
		return outOK(map[string]any{"bucket": bucket, "id": entry.ID, "title": entry.Title, "bytes": len(entry.Content)}, fmt.Sprintf("Appended to note %q for %s.", entry.Title, bucket))

	case "add", "create", "new":
		bucket := resolveNoteBucket(general, spaceArg, projArg)
		b := ensureNoteBucket(notes, bucket)
		title := strings.TrimSpace(strings.Join(pos, " "))
		if title == "" {
			title = "Untitled"
		}
		if b.findNote(title) != nil {
			return outErr("duplicate_title", fmt.Sprintf("Note %q already exists in %s.", title, bucket))
		}
		entry := NoteEntry{ID: newNoteID(), Title: title, Content: ""}
		b.Notes = append(b.Notes, entry)
		b.Active = entry.ID
		saveNotes(notes)
		return outOK(map[string]any{"bucket": bucket, "id": entry.ID, "title": entry.Title, "active": entry.ID}, fmt.Sprintf("Created note %q for %s.", entry.Title, bucket))

	case "rename":
		bucket := resolveNoteBucket(general, spaceArg, projArg)
		b := ensureNoteBucket(notes, bucket)
		selector := noteArg
		restPos := pos
		if selector == "" {
			if len(pos) < 2 {
				return outErr("usage", "Usage: james-herdr note rename <id-or-title> \"<new title>\" [--general|--project P|--space S]")
			}
			selector = pos[0]
			restPos = pos[1:]
		}
		newTitle := strings.TrimSpace(strings.Join(restPos, " "))
		if newTitle == "" {
			return outErr("usage", "Usage: james-herdr note rename <id-or-title> \"<new title>\"")
		}
		entry := b.findNote(selector)
		if entry == nil {
			return outErr("note_not_found", fmt.Sprintf("No note %q in %s.", selector, bucket))
		}
		if other := b.findNote(newTitle); other != nil && other.ID != entry.ID {
			return outErr("duplicate_title", fmt.Sprintf("Note %q already exists in %s.", newTitle, bucket))
		}
		entry.Title = newTitle
		saveNotes(notes)
		return outOK(map[string]any{"bucket": bucket, "id": entry.ID, "title": entry.Title}, fmt.Sprintf("Renamed note to %q.", entry.Title))

	case "rm", "delete", "del":
		bucket := resolveNoteBucket(general, spaceArg, projArg)
		b := ensureNoteBucket(notes, bucket)
		selector := noteArg
		if selector == "" && len(pos) > 0 {
			selector = pos[0]
		}
		if selector == "" {
			return outErr("usage", "Usage: james-herdr note rm <id-or-title> [--general|--project P|--space S]")
		}
		entry := b.findNote(selector)
		if entry == nil {
			return outErr("note_not_found", fmt.Sprintf("No note %q in %s.", selector, bucket))
		}
		if len(b.Notes) <= 1 {
			return outErr("last_note", "Cannot delete the only note in a bucket; rename it instead.")
		}
		title := entry.Title
		kept := b.Notes[:0]
		for _, n := range b.Notes {
			if n.ID != entry.ID {
				kept = append(kept, n)
			}
		}
		b.Notes = kept
		if b.findByID(b.Active) == nil {
			b.Active = b.Notes[0].ID
		}
		saveNotes(notes)
		return outOK(map[string]any{"bucket": bucket, "id": entry.ID, "title": title, "active": b.Active}, fmt.Sprintf("Deleted note %q from %s.", title, bucket))

	case "activate", "use", "switch", "select":
		bucket := resolveNoteBucket(general, spaceArg, projArg)
		b := ensureNoteBucket(notes, bucket)
		selector := noteArg
		if selector == "" && len(pos) > 0 {
			selector = strings.Join(pos, " ")
		}
		entry := b.findNote(selector)
		if entry == nil {
			return outErr("note_not_found", fmt.Sprintf("No note %q in %s. Notes: %v", selector, bucket, noteSummary(b)))
		}
		b.Active = entry.ID
		saveNotes(notes)
		return outOK(map[string]any{"bucket": bucket, "id": entry.ID, "title": entry.Title}, fmt.Sprintf("Active note is now %q.", entry.Title))
	}
	return outErr("unknown_command", fmt.Sprintf("Unknown note command: %s", sub))
}

func parseDurationMinutes(raw string) (int, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return 0, false
	}
	if strings.HasSuffix(s, "m") {
		n, err := strconv.Atoi(strings.TrimSuffix(s, "m"))
		return n, err == nil && n > 0
	}
	if strings.HasSuffix(s, "h") {
		n, err := strconv.Atoi(strings.TrimSuffix(s, "h"))
		return n * 60, err == nil && n > 0
	}
	if strings.HasSuffix(s, "d") {
		n, err := strconv.Atoi(strings.TrimSuffix(s, "d"))
		return n * 1440, err == nil && n > 0
	}
	n, err := strconv.Atoi(s)
	return n, err == nil && n > 0
}

func parseWeekdays(raw string) []int {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" || s == "all" || s == "everyday" {
		return nil
	}
	if s == "mon-fri" || s == "weekdays" {
		return []int{1, 2, 3, 4, 5}
	}
	nameMap := map[string]int{
		"sun": 0, "0": 0, "7": 0,
		"mon": 1, "1": 1,
		"tue": 2, "2": 2,
		"wed": 3, "3": 3,
		"thu": 4, "4": 4,
		"fri": 5, "5": 5,
		"sat": 6, "6": 6,
	}
	seen := map[int]bool{}
	var out []int
	for _, part := range strings.Split(s, ",") {
		p := strings.TrimSpace(part)
		if d, ok := nameMap[p]; ok && !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	return out
}

func findRoutineIndex(list []RoutineItem, query string) int {
	q := strings.ToLower(strings.TrimSpace(query))
	for i := range list {
		if strings.ToLower(list[i].ID) == q || strings.ToLower(list[i].Name) == q {
			return i
		}
	}
	for i := range list {
		if strings.Contains(strings.ToLower(list[i].Name), q) {
			return i
		}
	}
	return -1
}

const routineUsage = "Usage: james-herdr routine <list|add|run|toggle|rm|logs|migrate> [args...]"

func runRoutine(args []string) int {
	if len(args) == 0 {
		return outErr("usage", routineUsage)
	}
	if isHelpFlag(args[0]) {
		return outUsageHelp(routineUsage)
	}
	sub := args[0]
	rest := args[1:]
	if hasHelpFlag(rest) {
		switch sub {
		case "add":
			return outUsageHelp(`Usage: james-herdr routine add --cmd "..." [--name N] [--every 30m | --daily 09:00 | --cron "0 9 * * 1-5"] [--weekdays mon-fri] [--engine os|app] [--mode background|terminal|agent] [--agent claude] [--model M] [--project P] [--cwd DIR]`)
		case "migrate":
			return outUsageHelp(`Usage: james-herdr routine migrate [--dry-run|--apply]`)
		default:
			return outUsageHelp(routineUsage)
		}
	}
	list := loadRoutines()
	switch sub {
	case "list", "ls":
		if agentMode {
			return outOK(list, "")
		}
		if len(list) == 0 {
			fmt.Println("(no routines)")
			return 0
		}
		for _, r := range list {
			st := "off"
			if r.Enabled {
				st = "on"
			}
			sched := fmt.Sprintf("%dm", r.IntervalMinutes)
			if r.ScheduleType == "daily" {
				sched = "daily@" + r.DailyTime
			} else if r.ScheduleType == "cron" {
				sched = r.CronExpr
			}
			fmt.Printf("%-18s  %-3s  %-4s  %-10s  %-14s  %s\n", r.ID, st, r.Engine, r.Mode, sched, r.Name)
		}
		return 0

	case "add":
		var name, cmd, every, daily, weekdaysRaw, cronExpr, engine, mode, agentCLI, model, projRef, spaceRef, cwd, machine string
		disabled := false
		for i := 0; i < len(rest); i++ {
			switch rest[i] {
			case "--name":
				if i+1 < len(rest) {
					name = rest[i+1]
					i++
				}
			case "--cmd":
				if i+1 < len(rest) {
					cmd = rest[i+1]
					i++
				}
			case "--every":
				if i+1 < len(rest) {
					every = rest[i+1]
					i++
				}
			case "--daily":
				if i+1 < len(rest) {
					daily = rest[i+1]
					i++
				}
			case "--weekdays":
				if i+1 < len(rest) {
					weekdaysRaw = rest[i+1]
					i++
				}
			case "--cron":
				if i+1 < len(rest) {
					cronExpr = rest[i+1]
					i++
				}
			case "--engine":
				if i+1 < len(rest) {
					engine = strings.ToLower(strings.TrimSpace(rest[i+1]))
					i++
				}
			case "--mode":
				if i+1 < len(rest) {
					mode = strings.ToLower(strings.TrimSpace(rest[i+1]))
					i++
				}
			case "--agent":
				if i+1 < len(rest) {
					agentCLI = strings.TrimSpace(rest[i+1])
					i++
				}
			case "--model":
				if i+1 < len(rest) {
					model = strings.TrimSpace(rest[i+1])
					i++
				}
			case "--project":
				if i+1 < len(rest) {
					projRef = rest[i+1]
					i++
				}
			case "--space":
				if i+1 < len(rest) {
					spaceRef = rest[i+1]
					i++
				}
			case "--cwd":
				if i+1 < len(rest) {
					cwd = rest[i+1]
					i++
				}
			case "--machine":
				if i+1 < len(rest) {
					machine = rest[i+1]
					i++
				}
			case "--disabled":
				disabled = true
			default:
				if isFlagToken(rest[i]) {
					return unknownFlagErr("routine add", rest[i])
				}
				if cmd == "" {
					cmd = rest[i]
				}
			}
		}
		if strings.TrimSpace(cmd) == "" {
			return outErr("usage", "Usage: james-herdr routine add --cmd \"...\" [--name N] [--every 30m | --daily 09:00 | --cron \"0 9 * * 1-5\"] [--weekdays mon-fri] [--engine os|app] [--mode background|terminal|agent] [--agent claude] [--model M] [--project P] [--cwd DIR]")
		}
		if engine == "" {
			engine = "os"
		}
		if mode == "" {
			if agentCLI != "" {
				mode = "agent"
			} else {
				mode = "background"
			}
		}
		if engine == "os" && mode == "terminal" {
			mode = "background"
		}
		if strings.TrimSpace(name) == "" {
			fields := strings.Fields(cmd)
			if len(fields) > 0 {
				name = fields[0]
			} else {
				name = "Routine"
			}
		}

		scheduleType := "interval"
		intervalMinutes := 30
		dailyTime := "09:00"
		var weekdays []int
		if strings.TrimSpace(cronExpr) != "" {
			scheduleType = "cron"
			engine = "os"
		} else if strings.TrimSpace(daily) != "" {
			scheduleType = "daily"
			dailyTime = strings.TrimSpace(daily)
			weekdays = parseWeekdays(weekdaysRaw)
		} else if strings.TrimSpace(every) != "" {
			if mins, ok := parseDurationMinutes(every); ok {
				intervalMinutes = mins
			} else {
				return outErr("invalid_interval", fmt.Sprintf("Invalid --every duration: %s", every))
			}
		}

		var projectID, spaceID string
		if projRef != "" {
			pf := loadProjects()
			if idx := findProjectIdx(pf, projRef); idx >= 0 {
				p := pf.Projects[idx]
				projectID = p.ID
				if cwd == "" && len(p.Folders) > 0 {
					cwd = p.Folders[0].Path
				}
			} else {
				return outErr("not_found", fmt.Sprintf("Project not found: %s", projRef))
			}
		}
		if spaceRef != "" {
			sid := resolveSpaceID(spaceRef)
			if sid == "" {
				return outErr("not_found", fmt.Sprintf("Space not found: %s", spaceRef))
			}
			spaceID = sid
			if cwd == "" {
				st := loadState()
				for _, sp := range st.Spaces {
					if sp.ID == sid && sp.Folder != "" {
						cwd = sp.Folder
						break
					}
				}
			}
		}
		if cwd != "" {
			cwd = expandHome(cwd)
		}

		var machinePtr *string
		if machine != "" {
			machinePtr = &machine
		}
		var agentRun []string
		var agentKey, agentName string
		if mode == "agent" {
			if agentCLI != "" {
				agentRun = []string{agentCLI}
				agentKey = agentCLI
				agentName = agentCLI
			} else {
				agentKey = "__default__"
			}
		}

		nowMs := time.Now().UnixMilli()
		id := fmt.Sprintf("%d-%s", nowMs, strings.ReplaceAll(fmt.Sprintf("%x", nowMs&0xffff), "0", "a"))
		var nextPtr *int64
		if !disabled && scheduleType != "cron" {
			n := nowMs + int64(intervalMinutes)*60*1000
			nextPtr = &n
		}
		item := RoutineItem{
			ID:              id,
			Name:            name,
			Enabled:         !disabled,
			Engine:          engine,
			Mode:            mode,
			Cmd:             cmd,
			Machine:         machinePtr,
			ScheduleType:    scheduleType,
			IntervalMinutes: intervalMinutes,
			DailyTime:       dailyTime,
			Weekdays:        weekdays,
			CronExpr:        strings.TrimSpace(cronExpr),
			ProjectID:       projectID,
			SpaceID:         spaceID,
			Cwd:             cwd,
			AgentKey:        agentKey,
			AgentName:       agentName,
			AgentRun:        agentRun,
			AgentModel:      model,
			NextRunAt:       nextPtr,
		}
		list = append([]RoutineItem{item}, list...)
		saveRoutines(list)
		if engine == "os" {
			enqueueCmd(map[string]any{"action": "routine.sync", "id": item.ID})
		}
		return outOK(item, fmt.Sprintf("Created routine %s (%s).", item.Name, item.ID))

	case "run":
		if len(rest) < 1 {
			return outErr("usage", "Usage: james-herdr routine run <id-or-name>")
		}
		idx := findRoutineIndex(list, rest[0])
		if idx < 0 {
			return outErr("not_found", fmt.Sprintf("Routine not found: %s", rest[0]))
		}
		found := list[idx]
		enqueueCmd(map[string]any{"action": "routine.run", "id": found.ID})
		return outOK(map[string]any{"id": found.ID, "name": found.Name, "queued": true}, fmt.Sprintf("Queued routine %s (%s).", found.Name, found.ID))

	case "toggle":
		if len(rest) < 1 {
			return outErr("usage", "Usage: james-herdr routine toggle <id-or-name>")
		}
		idx := findRoutineIndex(list, rest[0])
		if idx < 0 {
			return outErr("not_found", fmt.Sprintf("Routine not found: %s", rest[0]))
		}
		list[idx].Enabled = !list[idx].Enabled
		if list[idx].Enabled && list[idx].ScheduleType != "cron" {
			mins := list[idx].IntervalMinutes
			if mins <= 0 {
				mins = 30
			}
			n := time.Now().UnixMilli() + int64(mins)*60*1000
			list[idx].NextRunAt = &n
		} else {
			list[idx].NextRunAt = nil
		}
		saveRoutines(list)
		if list[idx].Engine == "os" {
			enqueueCmd(map[string]any{"action": "routine.sync", "id": list[idx].ID})
		}
		return outOK(map[string]any{"id": list[idx].ID, "name": list[idx].Name, "enabled": list[idx].Enabled}, fmt.Sprintf("Routine %s enabled=%v", list[idx].Name, list[idx].Enabled))

	case "rm", "remove", "delete":
		if len(rest) < 1 {
			return outErr("usage", "Usage: james-herdr routine rm <id-or-name>")
		}
		idx := findRoutineIndex(list, rest[0])
		if idx < 0 {
			return outErr("not_found", fmt.Sprintf("Routine not found: %s", rest[0]))
		}
		removed := list[idx]
		next := append([]RoutineItem{}, list[:idx]...)
		next = append(next, list[idx+1:]...)
		saveRoutines(next)
		if removed.Engine == "os" {
			payload := map[string]any{"action": "routine.remove", "id": removed.ID, "engine": removed.Engine}
			if removed.Machine != nil {
				payload["machine"] = *removed.Machine
			}
			enqueueCmd(payload)
		}
		return outOK(map[string]any{"id": removed.ID, "name": removed.Name, "removed": true}, fmt.Sprintf("Removed routine %s (%s).", removed.Name, removed.ID))

	case "logs", "log":
		if len(rest) < 1 {
			return outErr("usage", "Usage: james-herdr routine logs <id-or-name>")
		}
		idx := findRoutineIndex(list, rest[0])
		if idx < 0 {
			return outErr("not_found", fmt.Sprintf("Routine not found: %s", rest[0]))
		}
		r := list[idx]
		sid := ""
		for _, ch := range r.ID {
			if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == '-' {
				sid += string(ch)
			}
		}
		homeDir, _ := os.UserHomeDir()
		logPath := filepath.Join(homeDir, ".local", "share", "james-routines", sid+".log")
		out := r.LastOutput
		if raw, err := os.ReadFile(logPath); err == nil && len(raw) > 0 {
			out = strings.TrimSpace(string(raw))
		}
		if out == "" {
			out = "(no log output yet)"
		}
		return outOK(map[string]any{"id": r.ID, "name": r.Name, "logPath": logPath, "output": out}, out)

	case "migrate":
		return runRoutineMigrate(rest)
	}
	return outErr("unknown_command", fmt.Sprintf("Unknown routine command: %s", sub))
}

func runMemory(args []string) int {
	if len(args) == 0 || args[0] == "status" {
		info := detectAiMemory()
		if agentMode {
			return outOK(info, "")
		}
		if info["installed"].(bool) {
			fmt.Printf("ai-memory: installed (%s)\n", info["path"])
			if v, ok := info["version"].(string); ok && v != "" {
				fmt.Printf("  version: %s\n", v)
			}
			fmt.Printf("  service active: %v\n", info["running"])
			fmt.Printf("  useAiMemory config: %v\n", info["enabled"])
		} else {
			fmt.Println("ai-memory: not installed (optional)")
			fmt.Println("  Install guide: https://aimemory.sh/install/")
		}
		return 0
	}
	bin := findAiMemoryBin()
	if bin == "" {
		return outErr("not_installed", "ai-memory is not installed. See https://aimemory.sh/install/")
	}
	cmd := exec.Command(bin, args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			return exitErr.ExitCode()
		}
		return outErr("exec_failed", err.Error())
	}
	return 0
}

type gitWorktreeEntry struct {
	RepoRoot string `json:"repoRoot"`
	Path     string `json:"path"`
	Head     string `json:"head,omitempty"`
	Branch   string `json:"branch,omitempty"`
	Bare     bool   `json:"bare,omitempty"`
	Detached bool   `json:"detached,omitempty"`
	Locked      bool   `json:"locked,omitempty"`
	LockMsg     string `json:"lockReason,omitempty"`
	Prunable    bool   `json:"prunable,omitempty"`
	PrunableMsg string `json:"prunableReason,omitempty"`
}

func parseGitWorktrees(repoRoot string) []gitWorktreeEntry {
	out, _, err := gitExec(repoRoot, "worktree", "list", "--porcelain")
	if err != nil {
		return nil
	}
	var entries []gitWorktreeEntry
	var cur *gitWorktreeEntry
	flush := func() {
		if cur != nil && cur.Path != "" {
			entries = append(entries, *cur)
		}
		cur = nil
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			flush()
			continue
		}
		switch {
		case strings.HasPrefix(line, "worktree "):
			flush()
			cur = &gitWorktreeEntry{
				RepoRoot: repoRoot,
				Path:     strings.TrimPrefix(line, "worktree "),
			}
		case cur == nil:
			continue
		case strings.HasPrefix(line, "HEAD "):
			cur.Head = strings.TrimPrefix(line, "HEAD ")
		case strings.HasPrefix(line, "branch "):
			b := strings.TrimPrefix(line, "branch ")
			cur.Branch = strings.TrimPrefix(b, "refs/heads/")
		case line == "bare":
			cur.Bare = true
		case line == "detached":
			cur.Detached = true
		case line == "locked":
			cur.Locked = true
		case strings.HasPrefix(line, "locked "):
			cur.Locked = true
			cur.LockMsg = strings.TrimPrefix(line, "locked ")
		case line == "prunable" || strings.HasPrefix(line, "prunable "):
			cur.Prunable = true
		}
	}
	flush()
	return entries
}

func listProjectWorktrees(repos []gitRepoInfo) []gitWorktreeEntry {
	seen := map[string]bool{}
	var all []gitWorktreeEntry
	for _, r := range repos {
		if r.Root == "" || seen[r.Root] {
			continue
		}
		seen[r.Root] = true
		all = append(all, parseGitWorktrees(r.Root)...)
	}
	if all == nil {
		return []gitWorktreeEntry{}
	}
	return all
}

// resolveProject is the single source of truth for resolving a project across
// CLI commands. Priority order:
//  1. explicit projArg (ID or name); if given and not found, returns nil
//  2. explicit spaceArg (by Project.SpaceIDs or space.Folder)
//  3. $JAMES_PROJECT_ID environment variable (honored in Lead/Worker panes)
//  4. active space in StateDoc (by Project.SpaceIDs or space.Folder)
//  5. current working directory matching any Project.Folders
func resolveProject(doc ProjectsDoc, st StateDoc, projArg, spaceArg string) *Project {
	if strings.TrimSpace(projArg) != "" {
		if idx := findProjectIdx(doc, projArg); idx >= 0 {
			return &doc.Projects[idx]
		}
		return nil
	}

	matchSpace := func(sp *SpaceInfo) *Project {
		if sp == nil {
			return nil
		}
		for i := range doc.Projects {
			for _, sid := range doc.Projects[i].SpaceIDs {
				if sid == sp.ID {
					return &doc.Projects[i]
				}
			}
		}
		if sp.Folder != "" {
			nf := normPath(sp.Folder)
			for i := range doc.Projects {
				for _, f := range doc.Projects[i].Folders {
					fp := normPath(f.Path)
					if fp != "" && (nf == fp || strings.HasPrefix(nf, fp+"/")) {
						return &doc.Projects[i]
					}
				}
			}
		}
		return nil
	}

	if strings.TrimSpace(spaceArg) != "" {
		sid := resolveSpaceID(spaceArg)
		for i := range st.Spaces {
			if st.Spaces[i].ID == sid {
				return matchSpace(&st.Spaces[i])
			}
		}
		return nil
	}

	if envProj := strings.TrimSpace(os.Getenv("JAMES_PROJECT_ID")); envProj != "" {
		if idx := findProjectIdx(doc, envProj); idx >= 0 {
			return &doc.Projects[idx]
		}
	}

	for i := range st.Spaces {
		if st.Spaces[i].Active {
			if p := matchSpace(&st.Spaces[i]); p != nil {
				return p
			}
			break
		}
	}

	if cwd, err := os.Getwd(); err == nil && cwd != "" {
		nc := normPath(cwd)
		for i := range doc.Projects {
			for _, f := range doc.Projects[i].Folders {
				fp := normPath(f.Path)
				if fp != "" && (nc == fp || strings.HasPrefix(nc, fp+"/")) {
					return &doc.Projects[i]
				}
			}
		}
	}
	return nil
}

func detectCurrentProject(doc ProjectsDoc, st StateDoc, spaceArg string) *Project {
	return resolveProject(doc, st, "", spaceArg)
}

func runPrompt(args []string) int {
	var projArg, spaceArg string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--project":
			if i+1 < len(args) {
				i++
				projArg = args[i]
			}
		case "--space":
			if i+1 < len(args) {
				i++
				spaceArg = args[i]
			}
		}
	}
	st := loadState()
	doc := loadProjects()
	var proj *Project
	if projArg != "" {
		if idx := findProjectIdx(doc, projArg); idx >= 0 {
			proj = &doc.Projects[idx]
		}
	} else {
		proj = detectCurrentProject(doc, st, spaceArg)
	}
	dir := dataDir()
	lines := []string{
		fmt.Sprintf("Live workspace context (git, to-dos, notes, agents): run `jh --agent context`"),
		fmt.Sprintf("Workspace CLI guide (`jh`): %s/HERDR_AGENT.md", dir),
	}
	if proj != nil {
		lines = append(lines, fmt.Sprintf("You are working on project \"%s\".", proj.Name))
		lines = append(lines, fmt.Sprintf("Project context & instructions: %s/projects/%s.md", dir, proj.ID))
		if len(proj.Folders) > 0 {
			lines = append(lines, "Project folders:")
			for _, f := range proj.Folders {
				role := ""
				if strings.TrimSpace(f.Role) != "" {
					role = " (" + strings.TrimSpace(f.Role) + ")"
				}
				lines = append(lines, fmt.Sprintf("- %s%s", f.Path, role))
			}
		}
		if strings.TrimSpace(proj.Instructions) != "" {
			lines = append(lines, "", "Instructions:", strings.TrimSpace(proj.Instructions))
		}
	}
	text := strings.Join(lines, "\n")
	if agentMode {
		var pid, pname string
		if proj != nil {
			pid, pname = proj.ID, proj.Name
		}
		return outOK(map[string]any{"projectId": pid, "projectName": pname, "prompt": text}, "")
	}
	fmt.Println(text)
	return 0
}

func runContext(args []string) int {
	var projArg, spaceArg string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--project":
			if i+1 < len(args) {
				i++
				projArg = args[i]
			}
		case "--space":
			if i+1 < len(args) {
				i++
				spaceArg = args[i]
			}
		}
	}
	st := loadState()
	doc := loadProjects()

	var curSpace *SpaceInfo
	if spaceArg != "" {
		sid := resolveSpaceID(spaceArg)
		for i := range st.Spaces {
			if st.Spaces[i].ID == sid {
				curSpace = &st.Spaces[i]
				break
			}
		}
	} else {
		for i := range st.Spaces {
			if st.Spaces[i].Active {
				curSpace = &st.Spaces[i]
				break
			}
		}
	}

	curProj := resolveProject(doc, st, projArg, spaceArg)

	var dirs []string
	if curProj != nil {
		for _, f := range curProj.Folders {
			dirs = append(dirs, expandHome(f.Path))
		}
	} else if curSpace != nil && curSpace.Folder != "" {
		dirs = append(dirs, expandHome(curSpace.Folder))
	}
	repos := scanGitRepos(dirs)

	todos := loadTodos()
	todoBucket := detectTodoBucket(false, spaceArg, projArg)
	var pendingLocal, pendingGlobal []TodoItem
	for _, it := range todos[todoBucket] {
		if !it.Done {
			pendingLocal = append(pendingLocal, it)
		}
	}
	if todoBucket != globalKey {
		for _, it := range todos[globalKey] {
			if !it.Done {
				pendingGlobal = append(pendingGlobal, it)
			}
		}
	}

	notes := loadNotes()
	noteBucket := resolveNoteBucket(false, spaceArg, projArg)
	mem := detectAiMemory()

	reg := newHarnessRegistry()
	var harnessSnap map[string]any
	if defID := reg.ResolveDefaultID(); defID != "" {
		harnessSnap = map[string]any{"default": defID}
		if ad, err := reg.Get(defID); err == nil {
			if st, err := ad.GetStatus(harness.StatusFilter{Folders: dirs}); err == nil && st != nil && st.ConversationID != "" {
				harnessSnap["activeSession"] = st
			}
		}
	}

	if mem["installed"] == true && mem["running"] == true {
		q := ""
		if curProj != nil {
			q = curProj.Name
		} else if curSpace != nil {
			q = curSpace.Name
		}
		if summary := aiMemorySearchBrief(q, 6); summary != "" {
			mem["summary"] = summary
		}
	}
	payload := map[string]any{
		"space":   curSpace,
		"project": curProj,
		"repos":   repos,
		"todos": map[string]any{
			"bucket": todoBucket,
			"local":  pendingLocal,
			"global": pendingGlobal,
		},
		"notes": map[string]any{
			"bucket":      noteBucket,
			"active":      ensureNoteBucket(notes, noteBucket).Active,
			"local":       ensureNoteBucket(notes, noteBucket).activeContent(),
			"global":      ensureNoteBucket(notes, globalKey).activeContent(),
			"notes":       ensureNoteBucket(notes, noteBucket).Notes,
			"globalNotes": ensureNoteBucket(notes, globalKey).Notes,
			"summary":     noteSummary(ensureNoteBucket(notes, noteBucket)),
		},
		"agents":   st.Agents,
		"aiMemory": mem,
		"harness":  harnessSnap,
	}
	if agentMode {
		return outOK(payload, "")
	}
	var b strings.Builder
	if curSpace != nil {
		b.WriteString(fmt.Sprintf("## Active Space\n- %s (%s) — %s\n\n", curSpace.Name, curSpace.ID, curSpace.Folder))
	}
	if curProj != nil {
		b.WriteString(fmt.Sprintf("## Project: %s (%s)\n", curProj.Name, curProj.ID))
		if strings.TrimSpace(curProj.Instructions) != "" {
			b.WriteString(strings.TrimSpace(curProj.Instructions) + "\n")
		}
		b.WriteString("\n")
	}
	if len(repos) > 0 {
		b.WriteString("## Git Repositories\n")
		for _, r := range repos {
			b.WriteString(fmt.Sprintf("- %s [%s] dirty:%d ahead:%d behind:%d\n", r.Root, r.Branch, r.Dirty, r.Ahead, r.Behind))
		}
		b.WriteString("\n")
	}
	b.WriteString(fmt.Sprintf("## Pending To-dos (%d local, %d global)\n", len(pendingLocal), len(pendingGlobal)))
	for _, it := range pendingLocal {
		b.WriteString(fmt.Sprintf("- [%s] %s (%s)\n", it.Priority, it.Text, it.ID[:min(8, len(it.ID))]))
	}
	for _, it := range pendingGlobal {
		b.WriteString(fmt.Sprintf("- [global/%s] %s (%s)\n", it.Priority, it.Text, it.ID[:min(8, len(it.ID))]))
	}
	if nb := ensureNoteBucket(notes, noteBucket); nb != nil {
		wroteHeading := false
		for _, n := range nb.Notes {
			content := strings.TrimSpace(n.Content)
			if content == "" {
				continue
			}
			if !wroteHeading {
				b.WriteString("\n## Space Notes\n")
				wroteHeading = true
			}
			if len(nb.Notes) > 1 {
				b.WriteString("\n### " + n.Title + "\n" + content + "\n")
			} else {
				b.WriteString(content + "\n")
			}
		}
	}
	b.WriteString(fmt.Sprintf("\n## Running Agents (%d)\n", len(st.Agents)))
	for _, a := range st.Agents {
		b.WriteString(fmt.Sprintf("- %s [%s] %s (%s)\n", a.Address, a.Status, a.Name, a.Cwd))
	}
	b.WriteString(fmt.Sprintf("\n## ai-memory\n- installed: %v, running: %v, enabled: %v\n", mem["installed"], mem["running"], mem["enabled"]))
	if s, ok := mem["summary"].(string); ok && s != "" {
		b.WriteString(s + "\n")
	}
	fmt.Print(b.String())
	return 0
}

type RunbookItem struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Cmd      string   `json:"cmd"`
	Cmds     []string `json:"cmds,omitempty"`
	Cwd      string   `json:"cwd,omitempty"`
	Kind     string   `json:"kind,omitempty"`
	SplitDir string   `json:"splitDir,omitempty"`
	AgentKey *string  `json:"agentKey,omitempty"`
}

func loadRunbooks() map[string][]RunbookItem {
	var raw []byte
	var err error
	_ = withFileLock(runbookFile()+".lock", func() error {
		raw, err = os.ReadFile(runbookFile())
		return nil
	})
	if err != nil {
		return map[string][]RunbookItem{}
	}
	var m map[string][]RunbookItem
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return map[string][]RunbookItem{}
	}
	return m
}

func saveRunbooks(m map[string][]RunbookItem) {
	b, _ := json.MarshalIndent(m, "", "  ")
	_ = withFileLock(runbookFile()+".lock", func() error {
		return writeAtomic(runbookFile(), append(b, '\n'))
	})
}

const runbookUsage = "Usage: james-herdr runbook <list|add|rm> [--general] [--project P] [--space S] [--all]"

func runRunbook(args []string) int {
	if len(args) == 0 {
		return outErr("usage", runbookUsage)
	}
	if isHelpFlag(args[0]) {
		return outUsageHelp(runbookUsage)
	}
	sub := args[0]
	rest := args[1:]
	if hasHelpFlag(rest) {
		switch sub {
		case "add":
			return outUsageHelp(`Usage: james-herdr runbook add "<cmd>" [--name N] [--cwd DIR] [--kind shell|agent] [--general] [--project P] [--space S]`)
		case "rm":
			return outUsageHelp("Usage: james-herdr runbook rm <id-or-name>")
		default:
			return outUsageHelp(runbookUsage)
		}
	}
	var general, all bool
	var projArg, spaceArg, nameArg, cwdArg, kindArg string
	kindArg = "shell"
	var pos []string
	afterDashDash := false
	for i := 0; i < len(rest); i++ {
		if afterDashDash {
			pos = append(pos, rest[i])
			continue
		}
		switch rest[i] {
		case "--":
			afterDashDash = true
		case "-g", "--general":
			general = true
		case "-a", "--all":
			all = true
		case "-p", "--project":
			if i+1 < len(rest) {
				i++
				projArg = rest[i]
			}
		case "-s", "--space":
			if i+1 < len(rest) {
				i++
				spaceArg = rest[i]
			}
		case "--name":
			if i+1 < len(rest) {
				i++
				nameArg = rest[i]
			}
		case "--cwd":
			if i+1 < len(rest) {
				i++
				cwdArg = expandHome(rest[i])
			}
		case "--kind":
			if i+1 < len(rest) {
				i++
				kindArg = rest[i]
			}
		default:
			if isFlagToken(rest[i]) {
				return unknownFlagErr("runbook "+sub, rest[i])
			}
			pos = append(pos, rest[i])
		}
	}
	data := loadRunbooks()
	bucket := resolveNoteBucket(general, spaceArg, projArg)
	switch sub {
	case "list", "ls":
		if all {
			if agentMode {
				return outOK(data, "")
			}
			keys := make([]string, 0, len(data))
			for k := range data {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				items := data[k]
				if len(items) == 0 {
					continue
				}
				fmt.Printf("== %s (%d) ==\n", k, len(items))
				for _, it := range items {
					fmt.Printf("  %-14s  %-6s  %s  ->  %s\n", it.ID, it.Kind, it.Name, it.Cmd)
				}
			}
			return 0
		}
		items := data[bucket]
		if items == nil {
			items = []RunbookItem{}
		}
		if agentMode {
			return outOK(map[string]any{"bucket": bucket, "items": items}, "")
		}
		if len(items) == 0 {
			fmt.Println("(no custom runbook commands)")
			return 0
		}
		for _, it := range items {
			k := it.Kind
			if k == "" {
				k = "shell"
			}
			fmt.Printf("%-14s  %-6s  %s  ->  %s\n", it.ID, k, it.Name, it.Cmd)
		}
		return 0

	case "add":
		cmdText := strings.TrimSpace(strings.Join(pos, " "))
		if cmdText == "" {
			return outErr("validation", "Error: runbook command cannot be empty")
		}
		if kindArg != "agent" && kindArg != "shell" {
			kindArg = "shell"
		}
		name := strings.TrimSpace(nameArg)
		if name == "" {
			fields := strings.Fields(cmdText)
			if len(fields) > 0 {
				name = fields[0]
			}
		}
		item := RunbookItem{
			ID:   fmt.Sprintf("%d-%s", time.Now().UnixMilli(), randHex(2)),
			Name: name,
			Cmd:  cmdText,
			Cwd:  cwdArg,
			Kind: kindArg,
		}
		data[bucket] = append(data[bucket], item)
		saveRunbooks(data)
		return outOK(map[string]any{"bucket": bucket, "item": item}, fmt.Sprintf("Added runbook command %s (%s) to %s.", item.Name, item.ID, bucket))

	case "rm", "del", "delete":
		if len(pos) < 1 {
			return outErr("usage", "Usage: james-herdr runbook rm <id-or-name>")
		}
		q := strings.ToLower(strings.TrimSpace(pos[0]))
		items := data[bucket]
		idx := -1
		for i, it := range items {
			if strings.ToLower(it.ID) == q || strings.ToLower(it.Name) == q || strings.Contains(strings.ToLower(it.Name), q) {
				idx = i
				break
			}
		}
		if idx < 0 {
			return outErr("not_found", fmt.Sprintf("Runbook command not found in %s: %s", bucket, pos[0]))
		}
		removed := items[idx]
		data[bucket] = append(items[:idx], items[idx+1:]...)
		saveRunbooks(data)
		return outOK(map[string]any{"bucket": bucket, "removed": removed.ID}, fmt.Sprintf("Removed runbook command %s (%s).", removed.Name, removed.ID))
	}
	return outErr("unknown_command", fmt.Sprintf("Unknown runbook command: %s", sub))
}

func printHelp() {
	fmt.Println(`james-herdr (jh) — Fast Go CLI for JamesHerdr workspace

Global flags:
  --agent        Agent-friendly compact JSON output {"ok":true,"data":...} (also JAMES_AGENT=1)

Usage:
  james-herdr [--agent] context [--project P] [--space S]
  james-herdr [--agent] prompt [--project P] [--space S]
  james-herdr [--agent] project <list|create|rename|rm|instructions|add-folder|rm-folder|attach-space|detach-space|context|status|sync-agents>
  james-herdr [--agent] space <list|current|new|select|close|prune>
  james-herdr [--agent] agent <list|launch|delegate|workers|merge-worker|discard-worker|resume|handoff|send|focus>
  james-herdr [--agent] lead <init|status|tasks|record-error|checkpoint|check> [args...]  (DAG shortcut over unified delegation)
  james-herdr [--agent] reconcile [--dry-run] [--project <id>]
  james-herdr mcp                  (run Herdr's own stdio JSON-RPC 2.0 MCP server; distinct from 'harness mcp')
  james-herdr [--agent] tool <list|add|run|rm> [args...]
  james-herdr [--agent] note <list|get|set|append|add|rename|rm|activate> [--general] [--project P] [--space S] [--note <id-or-title>] [text]
  james-herdr [--agent] runbook <list|add|rm> [--general] [--project P] [--space S]
  james-herdr [--agent] routine <list|add|run|toggle|rm|logs> [args...]
  james-herdr [--agent] memory <status|run|search|...>   (optional akitaonrails/ai-memory integration)
  james-herdr [--agent] config <get [key] | set <key> <value>>
  james-herdr [--agent] todo <list|add|done|reopen|note|rm>
  james-herdr [--agent] git <status|diff|log|commit> [args...]
  james-herdr [--agent] run [--cwd DIR] [--max-lines N] [--no-rtk] [--] <cmd...>
  james-herdr [--agent] map [dir] [--depth N] [--max-files N] [--ext go,js,py]
  james-herdr [--agent] search <pattern> [dir] [--glob G] [--fixed] [-i]
  james-herdr [--agent] to-md <file-or-url> [--max-chars N] [--out <file>]
  james-herdr [--agent] tokens [status|gain]
  james-herdr [--agent] harness <list|models|launch-cmd|conversations|artifacts|subagents|files|status|customizations|plugins|skills|rules|mcp|policy>
                                   (note: 'harness mcp' manages external harness MCP configs; use 'james-herdr mcp' to run the Herdr MCP server)
  james-herdr git-scan [--auto-scan] [--primary DIR] [DIRS...]
  james-herdr guide`)
}

func main() {
	if os.Getenv("JAMES_AGENT") == "1" || strings.EqualFold(os.Getenv("JAMES_AGENT"), "true") {
		agentMode = true
	}
	prog := filepath.Base(os.Args[0])
	rawArgs := os.Args[1:]
	var args []string
	for _, a := range rawArgs {
		if a == "--agent" {
			agentMode = true
			continue
		}
		args = append(args, a)
	}
	onMachine, args, onErr := extractOnFlag(args)
	if onErr != nil {
		os.Exit(outErr("usage", onErr.Error()))
	}
	if onMachine != "" {
		os.Exit(runRemoteCommand(onMachine, agentMode, args))
	}
	if prog == "james-todo" {
		os.Exit(runTodo(args))
	}
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		printHelp()
		os.Exit(0)
	}
	cmd := args[0]
	rest := args[1:]
	switch cmd {
	case "context":
		os.Exit(runContext(rest))
	case "prompt":
		os.Exit(runPrompt(rest))
	case "project":
		os.Exit(runProject(rest))
	case "space":
		os.Exit(runSpace(rest))
	case "agent":
		os.Exit(runAgent(rest))
	case "lead":
		os.Exit(runLead(rest))
	case "reconcile":
		os.Exit(runReconcile(rest))
	case "mcp":
		os.Exit(runMCP(rest))
	case "note", "notes":
		os.Exit(runNote(rest))
	case "runbook", "runbooks":
		os.Exit(runRunbook(rest))
	case "routine", "routines":
		os.Exit(runRoutine(rest))
	case "memory", "mem":
		os.Exit(runMemory(rest))
	case "config":
		os.Exit(runConfig(rest))
	case "todo":
		os.Exit(runTodo(rest))
	case "tool", "tools":
		os.Exit(runTool(rest))
	case "git":
		os.Exit(runGit(rest))
	case "run":
		os.Exit(runCompressedCmd(rest))
	case "map":
		os.Exit(runMap(rest))
	case "search":
		os.Exit(runSearch(rest))
	case "to-md", "tomd", "md":
		os.Exit(runToMD(rest))
	case "tokens":
		os.Exit(runTokens(rest))
	case "harness":
		os.Exit(runHarness(rest))
	case "snapshot":
		os.Exit(runSnapshot(rest))
	case "checkpoint":
		os.Exit(runCheckpoint(rest))
	case "git-scan":
		os.Exit(runGitScan(rest))
	case "setup-rules":
		os.Exit(runSetupRules())
	case "guide":
		b, err := os.ReadFile(guideFile())
		if err != nil {
			os.Exit(outErr("not_found", fmt.Sprintf("Guide not found at %s", guideFile())))
		}
		fmt.Print(string(b))
		os.Exit(0)
	default:
		printHelp()
		os.Exit(1)
	}
}
