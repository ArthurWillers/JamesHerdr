package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const globalKey = "__global__"

type Folder struct {
	Path  string `json:"path"`
	Label string `json:"label"`
	Role  string `json:"role"`
}

type Project struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Machine          *string  `json:"machine,omitempty"`
	Instructions     string   `json:"instructions"`
	Folders          []Folder `json:"folders"`
	SpaceIDs         []string `json:"spaceIds"`
	AutoScanSubrepos bool     `json:"autoScanSubrepos"`
	Collapsed        bool     `json:"collapsed"`
}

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

type StateDoc struct {
	UpdatedAt  int64       `json:"updatedAt"`
	AutoPrompt bool        `json:"autoPrompt"`
	Spaces     []SpaceInfo `json:"spaces"`
}

type TodoItem struct {
	ID       string `json:"id"`
	Text     string `json:"text"`
	Note     string `json:"note"`
	Priority string `json:"priority"`
	Done     bool   `json:"done"`
	Due      string `json:"due,omitempty"`
	DoneAt   *int64 `json:"doneAt,omitempty"`
}

func homeDir() string {
	h, _ := os.UserHomeDir()
	return h
}

func dataDir() string         { return filepath.Join(homeDir(), ".local", "share", "james-herdr") }
func projectsFile() string    { return filepath.Join(dataDir(), "projects.json") }
func projectsMDDir() string   { return filepath.Join(dataDir(), "projects") }
func configFile() string      { return filepath.Join(dataDir(), "config.json") }
func stateFile() string       { return filepath.Join(dataDir(), "state.json") }
func cmdQueueFile() string    { return filepath.Join(dataDir(), "cmd-queue.jsonl") }
func guideFile() string       { return filepath.Join(dataDir(), "HERDR_AGENT.md") }
func todosFile() string       { return filepath.Join(dataDir(), "todos.json") }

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

func writeAtomic(path string, data []byte) error {
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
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

func loadProjects() ProjectsDoc {
	ensureDirs()
	raw, err := os.ReadFile(projectsFile())
	if err != nil {
		return ProjectsDoc{Version: 2, Projects: []Project{}}
	}
	var doc ProjectsDoc
	if err := json.Unmarshal(raw, &doc); err != nil || doc.Version != 2 {
		return ProjectsDoc{Version: 2, Projects: []Project{}}
	}
	if doc.Projects == nil {
		doc.Projects = []Project{}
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
	doc.Version = 2
	b, _ := json.MarshalIndent(doc, "", "  ")
	_ = writeAtomic(projectsFile(), append(b, '\n'))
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
	raw, err := os.ReadFile(stateFile())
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
	raw, err := os.ReadFile(configFile())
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
	_ = writeAtomic(configFile(), append(b, '\n'))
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

func runProject(args []string) int {
	if len(args) == 0 {
		fmt.Println("Usage: james-herdr project <list|create|rename|rm|instructions|add-folder|rm-folder|attach-space|detach-space|context|sync-agents>")
		return 1
	}
	doc := loadProjects()
	sub := args[0]
	rest := args[1:]

	switch sub {
	case "list", "ls":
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
		for i := 0; i < len(rest); i++ {
			switch rest[i] {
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
		fmt.Printf("Created project %s: %s\n", pid, name)
		return 0

	case "detach-space":
		if len(rest) < 1 {
			fmt.Fprintln(os.Stderr, "Usage: james-herdr project detach-space <space>")
			return 1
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
		fmt.Printf("Detached space %s (now standalone)\n", sid)
		return 0
	}

	if len(rest) < 1 {
		fmt.Fprintln(os.Stderr, "Error: project ID or name required")
		return 1
	}
	idx := findProjectIdx(doc, rest[0])
	if idx < 0 {
		fmt.Fprintf(os.Stderr, "Project not found: %s\n", rest[0])
		return 1
	}
	p := &doc.Projects[idx]

	switch sub {
	case "rename":
		if len(rest) < 2 {
			fmt.Fprintln(os.Stderr, "Usage: james-herdr project rename <project> <new-name>")
			return 1
		}
		p.Name = strings.TrimSpace(strings.Join(rest[1:], " "))
		saveProjects(doc, true)
		fmt.Printf("Renamed %s to %s\n", p.ID, p.Name)
		return 0

	case "rm":
		id, name := p.ID, p.Name
		doc.Projects = append(doc.Projects[:idx], doc.Projects[idx+1:]...)
		saveProjects(doc, true)
		_ = os.Remove(filepath.Join(projectsMDDir(), id+".md"))
		fmt.Printf("Removed project %s (%s)\n", id, name)
		return 0

	case "instructions":
		var text, file string
		for i := 1; i < len(rest); i++ {
			if rest[i] == "--file" && i+1 < len(rest) {
				i++
				file = rest[i]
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
				fmt.Fprintln(os.Stderr, err)
				return 1
			}
			text = string(b)
		}
		p.Instructions = strings.TrimSpace(text)
		saveProjects(doc, true)
		fmt.Printf("Updated instructions for %s\n", p.Name)
		return 0

	case "add-folder":
		if len(rest) < 2 {
			fmt.Fprintln(os.Stderr, "Usage: james-herdr project add-folder <project> <path> [--label L] [--role R]")
			return 1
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
		fmt.Printf("Added folder %s to %s\n", pathArg, p.Name)
		return 0

	case "rm-folder":
		if len(rest) < 2 {
			fmt.Fprintln(os.Stderr, "Usage: james-herdr project rm-folder <project> <path-or-label>")
			return 1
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
		fmt.Printf("Removed %d folder(s) from %s\n", before-len(kept), p.Name)
		return 0

	case "attach-space":
		if len(rest) < 2 {
			fmt.Fprintln(os.Stderr, "Usage: james-herdr project attach-space <project> <space>")
			return 1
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
		fmt.Printf("Attached space %s to project %s\n", sid, doc.Projects[idx].Name)
		return 0

	case "context":
		saveProjects(doc, false)
		fmt.Print(buildProjectMD(*p))
		return 0

	case "sync-agents":
		saveProjects(doc, false)
		n, err := syncAgentFiles(*p)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		fmt.Printf("%d\n", n)
		return 0
	}

	fmt.Fprintf(os.Stderr, "Unknown project command: %s\n", sub)
	return 1
}

// ── Space / Agent / Config Commands ─────────────────────────────────────────

func runSpace(args []string) int {
	if len(args) == 0 {
		fmt.Println("Usage: james-herdr space <list|new|select>")
		return 1
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "list", "ls":
		st := loadState()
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
				payload["folder"] = expandHome(rest[i])
			}
		}
		enqueueCmd(payload)
		fmt.Println("Queued new space creation in Herdr.")
		return 0

	case "select":
		if len(rest) < 1 {
			fmt.Fprintln(os.Stderr, "Usage: james-herdr space select <space>")
			return 1
		}
		sid := resolveSpaceID(rest[0])
		enqueueCmd(map[string]any{"action": "space.select", "spaceId": sid})
		fmt.Printf("Queued focus on space %s.\n", sid)
		return 0
	}
	return 1
}

func runAgent(args []string) int {
	if len(args) == 0 || args[0] != "launch" {
		fmt.Println("Usage: james-herdr agent launch [--space S] [--prompt P] [--central]")
		return 1
	}
	payload := map[string]any{"action": "agent.launch", "central": false}
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "--central":
			payload["central"] = true
		case "--space":
			if i+1 < len(args) {
				i++
				payload["spaceId"] = resolveSpaceID(args[i])
			}
		case "--prompt":
			if i+1 < len(args) {
				i++
				payload["prompt"] = args[i]
			}
		}
	}
	enqueueCmd(payload)
	fmt.Println("Queued agent launch in Herdr.")
	return 0
}

func runConfig(args []string) int {
	if len(args) == 0 {
		fmt.Println("Usage: james-herdr config <get [key] | set <key> <value>>")
		return 1
	}
	cfg := loadConfig()
	switch args[0] {
	case "get":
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
			fmt.Fprintln(os.Stderr, "Usage: james-herdr config set <key> <value>")
			return 1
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
		fmt.Printf("Set %s = %s\n", k, string(b))
		return 0
	}
	return 1
}

// ── To-do CLI (100% compatible with james-todo) ─────────────────────────────

func loadTodos() map[string][]TodoItem {
	raw, err := os.ReadFile(todosFile())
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
	_ = writeAtomic(todosFile(), append(b, '\n'))
}

func detectTodoBucket(general bool, space string) string {
	if general {
		return globalKey
	}
	if space != "" {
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

func runTodo(args []string) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Println("Usage: james-todo <list|add|done|reopen|note|rm> [options]")
		return 0
	}
	cmd := args[0]
	rest := args[1:]

	var general, all, pending, doneOnly, asJSON bool
	var space, prio, note string
	prio = "medium"
	var pos []string

	for i := 0; i < len(rest); i++ {
		switch rest[i] {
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
			buckets = []string{detectTodoBucket(general, space)}
		}
		out := map[string][]TodoItem{}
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
			if filtered == nil {
				filtered = []TodoItem{}
			}
			out[b] = filtered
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
			fmt.Fprintln(os.Stderr, "Error: to-do text cannot be empty")
			return 1
		}
		if prio != "high" && prio != "medium" && prio != "low" {
			prio = "medium"
		}
		data := loadTodos()
		bucket := detectTodoBucket(general, space)
		item := TodoItem{
			ID:       randHex(4),
			Text:     text,
			Note:     strings.TrimSpace(note),
			Priority: prio,
			Done:     false,
		}
		data[bucket] = append([]TodoItem{item}, data[bucket]...)
		saveTodos(data)
		fmt.Printf("Added %s: %s\n", item.ID, text)
		return 0

	case "done", "tick", "reopen", "undo", "note", "rm", "del", "delete":
		if len(pos) < 1 {
			fmt.Fprintf(os.Stderr, "Error: query required for %s\n", cmd)
			return 1
		}
		query := pos[0]
		data := loadTodos()
		var search []string
		if general || space != "" {
			search = []string{detectTodoBucket(general, space)}
		} else {
			b := detectTodoBucket(false, "")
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
				fmt.Println(msg)
				return 0
			}
			if strings.HasPrefix(errMsg, "Ambiguous") || strings.HasPrefix(errMsg, "Multiple") {
				fmt.Fprintf(os.Stderr, "Error: %s\n", errMsg)
				return 1
			}
		}
		fmt.Fprintf(os.Stderr, "Error: No to-do matching '%s'\n", query)
		return 1
	}

	fmt.Fprintf(os.Stderr, "Unknown todo command: %s\n", cmd)
	return 1
}

func runSetupRules() int {
	ensureDirs()
	binPath := filepath.Join(homeDir(), ".local", "bin", "james-todo")
	guide := fmt.Sprintf(`# Herdr To-dos — Agent CLI Guide (`+"`james-todo`"+`)

Manage the user's Herdr To-do list from any directory using `+"`%s`"+` (or `+"`james-todo`"+`):

## Commands
- `+"`james-todo list [--pending|--done|--all|--general|--json]`"+` — list to-dos (auto-detects current git repo / folder; `+"`--general`"+` for global to-dos; `+"`--all`"+` for every space)
- `+"`james-todo add \"<task>\" [--prio high|medium|low] [--note \"...\"] [--general]`"+` — create a new to-do
- `+"`james-todo done <id-or-text>`"+` — mark a to-do completed (searches current repo, General, and all other spaces)
- `+"`james-todo reopen <id-or-text>`"+` — reopen a completed to-do
- `+"`james-todo note <id-or-text> \"<note>\"`"+` — set or update a to-do's note
- `+"`james-todo rm <id-or-text>`"+` — delete a to-do

## Workflow
- Always run `+"`james-todo done <id>`"+` once you finish a task assigned from Herdr To-dos.
- If a task reveals follow-up work, add it with `+"`james-todo add \"<follow-up>\"`"+`.
`, binPath)
	_ = os.WriteFile(filepath.Join(dataDir(), "AGENT_GUIDE.md"), []byte(guide), 0o644)

	startMark := "<!-- james-todo:start -->"
	endMark := "<!-- james-todo:end -->"
	block := fmt.Sprintf(`%s
## Herdr To-dos (`+"`james-todo`"+`)
You can read and manage the user's Herdr To-do list from any directory using `+"`%s`"+` (or `+"`james-todo`"+`):
- `+"`james-todo list [--pending|--done|--all|--general]`"+` — list to-dos (auto-detects current repo/folder; `+"`--general`"+` for global to-dos)
- `+"`james-todo add \"<task>\" [--prio high|medium|low] [--note \"...\"] [--general]`"+` — create a to-do
- `+"`james-todo done <id-or-text>`"+` — mark a to-do completed
- `+"`james-todo reopen <id-or-text>`"+` — reopen a completed to-do
- `+"`james-todo note <id-or-text> \"<note>\"`"+` — update a to-do's note
- `+"`james-todo rm <id-or-text>`"+` — delete a to-do
When finishing a task assigned from Herdr To-dos, mark it done with `+"`james-todo done <id>`"+`.
%s`, startMark, binPath, endMark)

	re := regexp.MustCompile(`(?s)<!-- james-todo:start -->.*?<!-- james-todo:end -->\n?`)
	_ = os.MkdirAll(filepath.Join(homeDir(), ".agents"), 0o755)
	targets := []string{
		filepath.Join(homeDir(), ".agents", "AGENTS.md"),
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

func printHelp() {
	fmt.Println(`james-herdr (jh) — Fast Go CLI for JamesHerdr workspace

Usage:
  james-herdr project <list|create|rename|rm|instructions|add-folder|rm-folder|attach-space|detach-space|context|sync-agents>
  james-herdr space <list|new|select>
  james-herdr agent launch [--space S] [--prompt P] [--central]
  james-herdr config <get [key] | set <key> <value>>
  james-herdr todo <list|add|done|reopen|note|rm>
  james-herdr git-scan [--auto-scan] [--primary DIR] [DIRS...]
  james-herdr guide`)
}

func main() {
	prog := filepath.Base(os.Args[0])
	if prog == "james-todo" {
		os.Exit(runTodo(os.Args[1:]))
	}
	if len(os.Args) < 2 || os.Args[1] == "-h" || os.Args[1] == "--help" {
		printHelp()
		os.Exit(0)
	}
	cmd := os.Args[1]
	rest := os.Args[2:]
	switch cmd {
	case "project":
		os.Exit(runProject(rest))
	case "space":
		os.Exit(runSpace(rest))
	case "agent":
		os.Exit(runAgent(rest))
	case "config":
		os.Exit(runConfig(rest))
	case "todo":
		os.Exit(runTodo(rest))
	case "git-scan":
		os.Exit(runGitScan(rest))
	case "setup-rules":
		os.Exit(runSetupRules())
	case "guide":
		b, err := os.ReadFile(guideFile())
		if err != nil {
			fmt.Fprintf(os.Stderr, "Guide not found at %s\n", guideFile())
			os.Exit(1)
		}
		fmt.Print(string(b))
		os.Exit(0)
	default:
		printHelp()
		os.Exit(1)
	}
}
