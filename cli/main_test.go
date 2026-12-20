package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func captureStdout(t *testing.T, fn func() int) (int, string) {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	code := fn()
	_ = w.Close()
	os.Stdout = old
	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	_ = r.Close()
	return code, buf.String()
}

func setupTestEnv(t *testing.T) string {
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	agentMode = false
	ensureDirs()
	return tmp
}

func TestToolLifecyclePythonAndGo(t *testing.T) {
	tmp := setupTestEnv(t)

	// Create a project in projects.json
	projDir := filepath.Join(tmp, "repo-alpha")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	saveProjects(ProjectsDoc{
		Version: 1,
		Projects: []Project{
			{
				ID:   "proj-alpha",
				Name: "Alpha",
				Folders: []Folder{
					{Path: projDir, Label: "alpha"},
				},
			},
		},
	}, false)

	// 1. Add a Python tool from --file (global)
	pySrc := filepath.Join(tmp, "greet.py")
	if err := os.WriteFile(pySrc, []byte("import json, sys\nprint(json.dumps({'hello': sys.argv[1:]}))\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	agentMode = true
	code, out := captureStdout(t, func() int {
		return runTool([]string{"add", "greet-py", "--lang", "python", "--general", "--desc", "Greets in JSON", "--file", pySrc})
	})
	if code != 0 {
		t.Fatalf("tool add python failed (%d): %s", code, out)
	}

	// Verify stored outside repo in ~/.local/share/james-herdr/tools/
	expectedEntry := filepath.Join(tmp, ".local", "share", "james-herdr", "tools", "general", "greet-py", "main.py")
	if _, err := os.Stat(expectedEntry); err != nil {
		t.Fatalf("expected python entry at %s: %v", expectedEntry, err)
	}

	// 2. Run Python tool with --agent and args
	code, out = captureStdout(t, func() int {
		return runTool([]string{"run", "greet-py", "--", "world", "--flag"})
	})
	if code != 0 {
		t.Fatalf("tool run python failed (%d): %s", code, out)
	}
	var runResp struct {
		OK   bool `json:"ok"`
		Data struct {
			ExitCode int            `json:"exitCode"`
			JSON     map[string]any `json:"json"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &runResp); err != nil {
		t.Fatalf("invalid json output: %v (%s)", err, out)
	}
	if !runResp.OK || runResp.Data.ExitCode != 0 {
		t.Fatalf("unexpected run response: %+v", runResp)
	}
	helloArgs, ok := runResp.Data.JSON["hello"].([]any)
	if !ok || len(helloArgs) != 2 || helloArgs[0] != "world" || helloArgs[1] != "--flag" {
		t.Fatalf("unexpected parsed json args: %+v", runResp.Data.JSON)
	}

	// 3. Add a Go tool scoped to project Alpha
	goSrc := filepath.Join(tmp, "sum.go")
	goCode := `package main
import (
	"encoding/json"
	"fmt"
	"os"
)
func main() {
	b, _ := json.Marshal(map[string]any{"count": len(os.Args) - 1})
	fmt.Println(string(b))
}
`
	if err := os.WriteFile(goSrc, []byte(goCode), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out = captureStdout(t, func() int {
		return runTool([]string{"add", "sum-go", "--lang", "go", "--project", "Alpha", "--desc", "Counts args", "--file", goSrc})
	})
	if code != 0 {
		t.Fatalf("tool add go failed (%d): %s", code, out)
	}

	code, out = captureStdout(t, func() int {
		return runTool([]string{"run", "sum-go", "--project", "Alpha", "--", "a", "b", "c"})
	})
	if code != 0 {
		t.Fatalf("tool run go failed (%d): %s", code, out)
	}
	if !strings.Contains(out, `"count":3`) {
		t.Fatalf("expected count:3 in go tool output, got: %s", out)
	}

	// 4. List tools (--general vs --project vs --all)
	code, out = captureStdout(t, func() int {
		return runTool([]string{"list", "--general"})
	})
	if code != 0 || !strings.Contains(out, "greet-py") || strings.Contains(out, "sum-go") {
		t.Fatalf("unexpected list --general output: %s", out)
	}

	code, out = captureStdout(t, func() int {
		return runTool([]string{"list", "--project", "Alpha"})
	})
	if code != 0 || !strings.Contains(out, "sum-go") || strings.Contains(out, "greet-py") {
		t.Fatalf("unexpected list --project output: %s", out)
	}

	// 5. Reject invalid tool name
	code, _ = captureStdout(t, func() int {
		return runTool([]string{"add", "../evil", "--lang", "python", "--general"})
	})
	if code == 0 {
		t.Fatalf("expected invalid tool name to fail")
	}

	// 6. Remove tool
	code, out = captureStdout(t, func() int {
		return runTool([]string{"rm", "greet-py", "--general"})
	})
	if code != 0 {
		t.Fatalf("tool rm failed (%d): %s", code, out)
	}
	if _, err := os.Stat(expectedEntry); !os.IsNotExist(err) {
		t.Fatalf("expected tool file to be removed")
	}
}

func TestSpaceCloseAndPrune(t *testing.T) {
	tmp := setupTestEnv(t)

	existingDir := filepath.Join(tmp, "existing-space")
	if err := os.MkdirAll(existingDir, 0o755); err != nil {
		t.Fatal(err)
	}
	missingDir := filepath.Join(tmp, "deleted-space")
	remote := "devbox"

	st := StateDoc{
		Spaces: []SpaceInfo{
			{ID: "sp-ok", Name: "Existing", Folder: existingDir, Active: true},
			{ID: "sp-gone", Name: "Orphan", Folder: missingDir, Active: false},
			{ID: "sp-remote", Name: "Remote", Folder: "/remote/missing", Machine: &remote},
		},
	}
	b, _ := json.MarshalIndent(st, "", "  ")
	if err := writeAtomic(stateFile(), b); err != nil {
		t.Fatal(err)
	}

	saveProjects(ProjectsDoc{
		Version: 1,
		Projects: []Project{
			{
				ID:       "p1",
				Name:     "Proj1",
				SpaceIDs: []string{"sp-ok", "sp-gone", "sp-already-closed"},
			},
		},
	}, false)

	// 1. Dry-run prune should find sp-gone, not sp-ok or sp-remote, and not write cmd-queue
	agentMode = true
	code, out := captureStdout(t, func() int {
		return runSpace([]string{"prune", "--dry-run"})
	})
	if code != 0 {
		t.Fatalf("space prune --dry-run failed: %s", out)
	}
	if !strings.Contains(out, `"count":1`) || !strings.Contains(out, "sp-gone") || strings.Contains(out, "sp-remote") {
		t.Fatalf("unexpected dry-run prune output: %s", out)
	}
	if _, err := os.Stat(cmdQueueFile()); !os.IsNotExist(err) {
		t.Fatalf("dry-run should not enqueue commands")
	}

	// 2. Actual prune should enqueue space.close for sp-gone and clean projects.json
	code, out = captureStdout(t, func() int {
		return runSpace([]string{"prune"})
	})
	if code != 0 {
		t.Fatalf("space prune failed: %s", out)
	}
	qBytes, err := os.ReadFile(cmdQueueFile())
	if err != nil {
		t.Fatalf("expected cmd-queue.jsonl: %v", err)
	}
	qStr := string(qBytes)
	if !strings.Contains(qStr, `"action":"space.close"`) || !strings.Contains(qStr, `"spaceId":"sp-gone"`) {
		t.Fatalf("expected space.close for sp-gone in queue, got: %s", qStr)
	}
	pdoc := loadProjects()
	if len(pdoc.Projects[0].SpaceIDs) != 1 || pdoc.Projects[0].SpaceIDs[0] != "sp-ok" {
		t.Fatalf("expected sp-gone and sp-already-closed removed from project SpaceIDs, got: %+v", pdoc.Projects[0].SpaceIDs)
	}

	// 3. Explicit space close by name
	code, out = captureStdout(t, func() int {
		return runSpace([]string{"close", "Existing"})
	})
	if code != 0 || !strings.Contains(out, `"spaceId":"sp-ok"`) {
		t.Fatalf("space close by name failed: %s", out)
	}

	// 4. Space close unknown should fail
	code, _ = captureStdout(t, func() int {
		return runSpace([]string{"close", "DoesNotExist"})
	})
	if code == 0 {
		t.Fatalf("expected space close for unknown space to fail")
	}
}

func TestAgentLaunchProjectResolution(t *testing.T) {
	tmp := setupTestEnv(t)

	proj1Dir := filepath.Join(tmp, "proj1")
	proj2Dir := filepath.Join(tmp, "proj2")
	_ = os.MkdirAll(proj1Dir, 0o755)
	_ = os.MkdirAll(proj2Dir, 0o755)

	st := StateDoc{
		UpdatedAt: 123456,
		Spaces: []SpaceInfo{
			{ID: "sp-open-1", Name: "Proj1", Folder: proj1Dir, Active: true},
		},
	}
	b, _ := json.MarshalIndent(st, "", "  ")
	if err := writeAtomic(stateFile(), b); err != nil {
		t.Fatal(err)
	}

	saveProjects(ProjectsDoc{
		Version: 1,
		Projects: []Project{
			{
				ID:       "p1",
				Name:     "ProjOne",
				Folders:  []Folder{{Path: proj1Dir, Label: "p1"}},
				SpaceIDs: []string{"sp-closed-old", "sp-open-1"},
			},
			{
				ID:       "p2",
				Name:     "ProjTwo",
				Folders:  []Folder{{Path: proj2Dir, Label: "p2"}},
				SpaceIDs: []string{"sp-closed-2"},
			},
		},
	}, false)

	agentMode = true

	// 1. --project ProjOne should pick sp-open-1
	code, out := captureStdout(t, func() int {
		return runAgent([]string{"launch", "--project", "ProjOne", "--prompt", "hi"})
	})
	if code != 0 || !strings.Contains(out, `"spaceId":"sp-open-1"`) {
		t.Fatalf("expected sp-open-1 for ProjOne, got (%d): %s", code, out)
	}

	// 2. --project ProjTwo (no open space) should set createSpace=true and folder
	code, out = captureStdout(t, func() int {
		return runAgent([]string{"launch", "--project", "ProjTwo", "--prompt", "hi"})
	})
	if code != 0 || !strings.Contains(out, `"createSpace":true`) || !strings.Contains(out, proj2Dir) || !strings.Contains(out, `"projectName":"ProjTwo"`) {
		t.Fatalf("expected createSpace=true, projectName, and folder for ProjTwo, got (%d): %s", code, out)
	}

	// 3. --space sp-closed-2 should fail with not_found
	code, out = captureStdout(t, func() int {
		return runAgent([]string{"launch", "--space", "sp-closed-2"})
	})
	if code == 0 || !strings.Contains(out, `"not_found"`) {
		t.Fatalf("expected not_found for closed space, got (%d): %s", code, out)
	}
}

func TestGitCompactCommands(t *testing.T) {
	tmp := setupTestEnv(t)
	repo := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	runG := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	runG("init")
	runG("config", "user.email", "test@example.com")
	runG("config", "user.name", "Test")
	_ = os.WriteFile(filepath.Join(repo, "app.go"), []byte("package main\nfunc main() {}\n"), 0o644)
	_ = os.WriteFile(filepath.Join(repo, "package-lock.json"), []byte("{\"v\":1}\n"), 0o644)
	runG("add", "-A")
	runG("commit", "-m", "chore: init")

	// Modify both app.go and package-lock.json, plus untracked note.txt
	_ = os.WriteFile(filepath.Join(repo, "app.go"), []byte("package main\nfunc main() { println(1) }\n"), 0o644)
	_ = os.WriteFile(filepath.Join(repo, "package-lock.json"), []byte("{\"v\":2}\n"), 0o644)
	_ = os.WriteFile(filepath.Join(repo, "note.txt"), []byte("hi\n"), 0o644)

	agentMode = true

	// 1. jh git status
	code, out := captureStdout(t, func() int {
		return runGit([]string{"status", repo})
	})
	if code != 0 || !strings.Contains(out, `"clean":false`) || !strings.Contains(out, "note.txt") {
		t.Fatalf("unexpected git status output (%d): %s", code, out)
	}

	// 2. jh git diff should exclude package-lock.json by default and strip index lines
	code, out = captureStdout(t, func() int {
		return runGit([]string{"diff", repo})
	})
	if code != 0 {
		t.Fatalf("git diff failed (%d): %s", code, out)
	}
	if !strings.Contains(out, "app.go") || strings.Contains(out, `"diff":"diff --git a/package-lock.json`) {
		t.Fatalf("unexpected git diff output: %s", out)
	}
	if !strings.Contains(out, `"skipped":[{"path":"package-lock.json"`) {
		t.Fatalf("expected package-lock.json in skipped, got: %s", out)
	}
	if strings.Contains(out, `\nindex `) {
		t.Fatalf("expected index headers stripped from compact diff, got: %s", out)
	}

	// 3. jh git commit --all
	code, out = captureStdout(t, func() int {
		return runGit([]string{"commit", "-C", repo, "--all", "-m", "feat: add print"})
	})
	if code != 0 || !strings.Contains(out, `"subject":"feat: add print"`) {
		t.Fatalf("git commit failed (%d): %s", code, out)
	}

	// 4. jh git log
	code, out = captureStdout(t, func() int {
		return runGit([]string{"log", repo, "-n", "2"})
	})
	if code != 0 || !strings.Contains(out, "feat: add print") || !strings.Contains(out, "chore: init") {
		t.Fatalf("unexpected git log output (%d): %s", code, out)
	}
}

func TestTokenSavingCommands(t *testing.T) {
	tmp := setupTestEnv(t)
	proj := filepath.Join(tmp, "sample")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(proj, "main.go"), []byte("package main\ntype Widget struct{}\nfunc BuildWidget() {}\n"), 0o644)
	_ = os.WriteFile(filepath.Join(proj, "helper.py"), []byte("class Runner:\n    def run_all(self):\n        pass\n"), 0o644)
	_ = os.WriteFile(filepath.Join(proj, "data.csv"), []byte("name,score\nalice,10\nbob,20\n"), 0o644)
	bigJSON := `{"meta":{"v":1},"items":[` + strings.Repeat(`{"id":1,"name":"x"},`, 120) + `{"id":2,"name":"y"}]}`
	_ = os.WriteFile(filepath.Join(proj, "big.json"), []byte(bigJSON), 0o644)

	agentMode = true

	// 1. jh map
	code, out := captureStdout(t, func() int {
		return runMap([]string{proj})
	})
	if code != 0 || !strings.Contains(out, "BuildWidget") || !strings.Contains(out, "Runner") || !strings.Contains(out, "run_all") {
		t.Fatalf("unexpected map output (%d): %s", code, out)
	}

	// 2. jh search
	code, out = captureStdout(t, func() int {
		return runSearch([]string{"BuildWidget", proj})
	})
	if code != 0 || !strings.Contains(out, `"totalMatches":1`) {
		t.Fatalf("unexpected search output (%d): %s", code, out)
	}

	// 3. jh to-md (CSV and large JSON schema)
	code, out = captureStdout(t, func() int {
		return runToMD([]string{filepath.Join(proj, "data.csv")})
	})
	if code != 0 || !strings.Contains(out, `"converter":"builtin-csv"`) || !strings.Contains(out, "| alice | 10 |") {
		t.Fatalf("unexpected to-md csv output (%d): %s", code, out)
	}
	code, out = captureStdout(t, func() int {
		return runToMD([]string{filepath.Join(proj, "big.json")})
	})
	if code != 0 || !strings.Contains(out, `"converter":"builtin-json-schema"`) || !strings.Contains(out, "Top-Level Keys") {
		t.Fatalf("unexpected to-md json output (%d): %s", code, out)
	}

	// 4. jh run (dedup + compression)
	code, out = captureStdout(t, func() int {
		return runCompressedCmd([]string{"--no-rtk", "--", "sh", "-c", "for i in 1 2 3 4 5; do echo 'PASS test'; done; echo 'DONE'"})
	})
	if code != 0 || !strings.Contains(out, "repeated 4 more times") || !strings.Contains(out, "DONE") {
		t.Fatalf("unexpected run output (%d): %s", code, out)
	}

	// 5. jh tokens status
	code, out = captureStdout(t, func() int {
		return runTokens([]string{"status"})
	})
	if code != 0 || !strings.Contains(out, `"useRtk":true`) {
		t.Fatalf("unexpected tokens status (%d): %s", code, out)
	}

	// 6. parseRtkGainText + jh tokens gain
	sampleGain := `RTK Token Savings (Global Scope)
Total commands:    120
Input tokens:      50.0K
Output tokens:     10.0K
Tokens saved:      40.0K (80.0%)

By Command (unfiltered)
───────────────────────────────────────────────────────────────────────
  #  Command                   Count  Saved  Total%    Time  Impact    
───────────────────────────────────────────────────────────────────────
 1.  rtk grep                     52  29.6M   99.9%    64ms  ██████████
 2.  rtk go test ./...            23  57.6K   99.6%   748ms  ░░░░░░░░░░
`
	var parsed rtkGainResult
	parsed.TopCommands = []rtkTopCommand{}
	parseRtkGainText(sampleGain, &parsed)
	if parsed.TotalCommands != 120 || parsed.InputTokens != 50000 || parsed.OutputTokens != 10000 || parsed.SavedTokens != 40000 || parsed.SavedPct != 80.0 {
		t.Fatalf("unexpected parsed summary: %+v", parsed)
	}
	if len(parsed.TopCommands) != 2 || parsed.TopCommands[0].Command != "rtk grep" || parsed.TopCommands[0].Count != 52 || parsed.TopCommands[0].SavedTokens != 29600000 {
		t.Fatalf("unexpected parsed topCommands: %+v", parsed.TopCommands)
	}
}

// A non-project space must resolve to the canonical space.folder bucket —
// the same bucket the UI (james-notes/james-todos activeSpaceInfo) uses.
// Previously a cwd inside a subdirectory (or a --space ID in the todo
// bucket) produced orphan folder buckets that never showed in the UI.
func TestNoteBucketNonProjectSpace(t *testing.T) {
	tmp := setupTestEnv(t)
	repo := filepath.Join(tmp, "repo")
	sub := filepath.Join(repo, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	st := StateDoc{Spaces: []SpaceInfo{{ID: "sp-orphan", Name: "Orphan", Folder: repo, Active: true}}}
	b, _ := json.Marshal(st)
	if err := os.WriteFile(stateFile(), b, 0o644); err != nil {
		t.Fatal(err)
	}

	if got := resolveNoteBucket(false, "sp-orphan", ""); got != normPath(repo) {
		t.Fatalf("--space bucket = %q, want space folder %q", got, normPath(repo))
	}
	if got := detectTodoBucket(false, "sp-orphan", ""); got != normPath(repo) {
		t.Fatalf("todo --space bucket = %q, want space folder %q", got, normPath(repo))
	}

	// No flags, agent running in a subdirectory of the active space.
	oldWd, _ := os.Getwd()
	if err := os.Chdir(sub); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(oldWd) }()
	if got := resolveNoteBucket(false, "", ""); got != normPath(repo) {
		t.Fatalf("cwd-subdir bucket = %q, want space folder %q", got, normPath(repo))
	}
}

func TestNotesMultiplePerBucketAndLegacyMigration(t *testing.T) {
	tmp := setupTestEnv(t)
	_ = tmp
	saveProjects(ProjectsDoc{
		Version:  1,
		Projects: []Project{{ID: "proj_x", Name: "X", Folders: []Folder{{Path: tmp, Label: "x"}}}},
	}, false)
	if err := os.MkdirAll(filepath.Dir(notesFile()), 0o755); err != nil {
		t.Fatal(err)
	}
	// Legacy shape: bucket -> plain string migrates to a single Main note.
	legacy := map[string]string{"proj_x": "# hello\nlegacy body", "__global__": "global legacy"}
	raw, _ := json.Marshal(legacy)
	if err := os.WriteFile(notesFile(), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	notes := loadNotes()
	b := notes["proj_x"]
	if b == nil || len(b.Notes) != 1 || b.Notes[0].ID != "main" || b.Notes[0].Content != "# hello\nlegacy body" {
		t.Fatalf("legacy migration wrong: %+v", b)
	}
	if notes["__global__"].activeContent() != "global legacy" {
		t.Fatalf("global legacy = %q", notes["__global__"].activeContent())
	}

	agentMode = true
	run := func(args ...string) (int, string) {
		return captureStdout(t, func() int { return runNote(args) })
	}
	if code, out := run("add", "Ideas", "--project", "proj_x"); code != 0 {
		t.Fatalf("note add failed (%d): %s", code, out)
	}
	if code, out := run("set", "--project", "proj_x", "--note", "Ideas", "# ideas body"); code != 0 {
		t.Fatalf("note set --note failed (%d): %s", code, out)
	}
	if code, out := run("append", "--project", "proj_x", "--note", "New Page", "created by append"); code != 0 {
		t.Fatalf("note append create failed (%d): %s", code, out)
	}
	if code, out := run("rename", "--project", "proj_x", "New Page", "Renamed Page"); code != 0 {
		t.Fatalf("note rename failed (%d): %s", code, out)
	}
	if code, out := run("activate", "--project", "proj_x", "main"); code != 0 {
		t.Fatalf("note activate failed (%d): %s", code, out)
	}
	if code, out := run("get", "--project", "proj_x"); code != 0 || !strings.Contains(out, "legacy body") {
		t.Fatalf("note get active = (%d) %s", code, out)
	}
	if code, out := run("get", "--project", "proj_x", "--note", "Renamed Page"); code != 0 || !strings.Contains(out, "created by append") {
		t.Fatalf("note get --note = (%d) %s", code, out)
	}
	if code, out := run("rm", "--project", "proj_x", "Ideas"); code != 0 {
		t.Fatalf("note rm failed (%d): %s", code, out)
	}
	if code, _ := run("rm", "--project", "proj_x", "main"); code != 0 {
		t.Fatalf("note rm main (2 notes left) should succeed")
	}
	if code, _ := run("rm", "--project", "proj_x", "Renamed Page"); code == 0 {
		t.Fatalf("note rm of last remaining note should fail")
	}
	// Persisted file must be the v2 bucket shape.
	reloaded := loadNotes()
	if got := reloaded["proj_x"]; got == nil || len(got.Notes) != 1 || got.Notes[0].Title != "Renamed Page" {
		t.Fatalf("persisted bucket wrong: %+v", got)
	}
	saved, _ := os.ReadFile(notesFile())
	if !strings.Contains(string(saved), `"notes"`) || !strings.Contains(string(saved), `"active"`) {
		t.Fatalf("notes.json not in v2 shape:\n%s", saved)
	}
}

// Regression (divergence D2): loadProjects used to discard the whole project
// list whenever Version != 2, so bumping the schema version silently zeroed
// every project. Older, current, missing (0) and newer versions must all
// load with their projects intact; saving promotes old docs to the current
// version and never downgrades a newer doc.
func TestLoadProjectsPreservesProjectsAcrossVersions(t *testing.T) {
	setupTestEnv(t)

	writeDoc := func(t *testing.T, raw string) {
		t.Helper()
		if err := writeAtomic(projectsFile(), []byte(raw)); err != nil {
			t.Fatal(err)
		}
	}
	oneProject := `"projects":[{"id":"proj_keep","name":"KeepMe","instructions":"","folders":[],"spaceIds":[],"autoScanSubrepos":true,"collapsed":false}]`

	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"v1", `{"version":1,` + oneProject + `}`},
		{"v2", `{"version":2,` + oneProject + `}`},
		{"v3-newer", `{"version":3,` + oneProject + `}`},
		{"v0-missing", `{` + oneProject + `}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeDoc(t, tc.raw)
			doc := loadProjects()
			if len(doc.Projects) != 1 || doc.Projects[0].ID != "proj_keep" {
				t.Fatalf("projects lost loading %s: %+v", tc.name, doc)
			}
		})
	}

	// Round-trip: v1 migrates up to the current version without losing the
	// project; a newer (v3) doc keeps its version number on save.
	writeDoc(t, `{"version":1,`+oneProject+`}`)
	doc := loadProjects()
	saveProjects(doc, false)
	if got := loadProjects(); len(got.Projects) != 1 || got.Version != currentProjectsVersion {
		t.Fatalf("v1 round-trip = %+v, want 1 project at version %d", got, currentProjectsVersion)
	}

	writeDoc(t, `{"version":3,`+oneProject+`}`)
	doc = loadProjects()
	saveProjects(doc, false)
	if got := loadProjects(); len(got.Projects) != 1 || got.Projects[0].ID != "proj_keep" || got.Version != 3 {
		t.Fatalf("v3 round-trip = %+v, want proj_keep preserved at version 3", got)
	}
}

func TestHelpAndUnknownFlagsHaveNoSideEffects(t *testing.T) {
	setupTestEnv(t)

	// 1. Human mode: --help / -h returns 0, prints Usage, and persists nothing.
	helpCases := []struct {
		name string
		fn   func() int
	}{
		{"project --help", func() int { return runProject([]string{"--help"}) }},
		{"project create --help", func() int { return runProject([]string{"create", "--help"}) }},
		{"project create -h", func() int { return runProject([]string{"create", "-h"}) }},
		{"todo add --help", func() int { return runTodo([]string{"add", "--help"}) }},
		{"todo add -h", func() int { return runTodo([]string{"add", "-h"}) }},
		{"note set --help", func() int { return runNote([]string{"set", "--help"}) }},
		{"runbook add --help", func() int { return runRunbook([]string{"add", "--help"}) }},
		{"agent launch --help", func() int { return runAgent([]string{"launch", "--help"}) }},
		{"space new --help", func() int { return runSpace([]string{"new", "--help"}) }},
		{"routine add --help", func() int { return runRoutine([]string{"add", "--help"}) }},
		{"config --help", func() int { return runConfig([]string{"--help"}) }},
	}
	for _, tc := range helpCases {
		t.Run(tc.name, func(t *testing.T) {
			agentMode = false
			code, out := captureStdout(t, tc.fn)
			if code != 0 {
				t.Fatalf("expected exit 0, got %d (out=%q)", code, out)
			}
			if !strings.Contains(out, "Usage:") {
				t.Fatalf("expected Usage text, got %q", out)
			}
		})
	}

	if got := loadProjects(); len(got.Projects) != 0 {
		t.Fatalf("projects should be empty after --help, got %+v", got.Projects)
	}
	if got := loadTodos(); len(got) != 0 {
		t.Fatalf("todos should be empty after --help, got %+v", got)
	}
	if got := loadNotes(); len(got) != 0 {
		t.Fatalf("notes should be empty after --help, got %+v", got)
	}
	if got := loadRunbooks(); len(got) != 0 {
		t.Fatalf("runbooks should be empty after --help, got %+v", got)
	}
	if got := loadRoutines(); len(got) != 0 {
		t.Fatalf("routines should be empty after --help, got %+v", got)
	}
	if _, err := os.Stat(cmdQueueFile()); err == nil {
		t.Fatalf("cmd queue file should not be created after --help")
	}

	// 2. Agent mode: unknown flags return structured JSON usage error and persist nothing.
	unknownCases := []struct {
		name string
		fn   func() int
	}{
		{"project create --bogus", func() int { return runProject([]string{"create", "--bogus"}) }},
		{"todo add --bogus", func() int { return runTodo([]string{"add", "--bogus"}) }},
		{"note add --bogus", func() int { return runNote([]string{"add", "--bogus"}) }},
		{"runbook add --bogus", func() int { return runRunbook([]string{"add", "--bogus"}) }},
		{"agent launch --bogus", func() int { return runAgent([]string{"launch", "--bogus"}) }},
		{"space new --bogus", func() int { return runSpace([]string{"new", "--bogus"}) }},
		{"routine add --bogus", func() int { return runRoutine([]string{"add", "--bogus"}) }},
	}
	for _, tc := range unknownCases {
		t.Run("agent/"+tc.name, func(t *testing.T) {
			agentMode = true
			code, out := captureStdout(t, tc.fn)
			if code == 0 {
				t.Fatalf("expected non-zero exit, got 0 (out=%q)", out)
			}
			var resp struct {
				OK    bool `json:"ok"`
				Error struct {
					Code    string `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal([]byte(out), &resp); err != nil {
				t.Fatalf("expected valid JSON error, got %q: %v", out, err)
			}
			if resp.OK || resp.Error.Code != "usage" {
				t.Fatalf("expected usage error, got %+v", resp)
			}
		})
	}

	if got := loadProjects(); len(got.Projects) != 0 {
		t.Fatalf("projects should be empty after unknown flags, got %+v", got.Projects)
	}
	if got := loadTodos(); len(got) != 0 {
		t.Fatalf("todos should be empty after unknown flags, got %+v", got)
	}

	// 3. Separator -- allows literal dash-prefixed names.
	agentMode = true
	code, out := captureStdout(t, func() int {
		return runProject([]string{"create", "--", "--literal-name"})
	})
	if code != 0 {
		t.Fatalf("expected project create after -- to succeed, got %d (%s)", code, out)
	}
	if got := loadProjects(); len(got.Projects) != 1 || got.Projects[0].Name != "--literal-name" {
		t.Fatalf("expected literal project name after --, got %+v", got.Projects)
	}
}

func TestLoadProjectsMigratesCollapsedToPrefs(t *testing.T) {
	setupTestEnv(t)

	// Pre-seed an explicit preference that migration must NOT overwrite.
	if err := saveProjectPrefs(ProjectPrefs{Collapsed: map[string]bool{"proj_a": false}}); err != nil {
		t.Fatal(err)
	}
	legacy := `{
  "version": 2,
  "projects": [
    {"id": "proj_a", "name": "A", "instructions": "", "folders": [], "spaceIds": [], "autoScanSubrepos": true, "collapsed": true},
    {"id": "proj_b", "name": "B", "instructions": "", "folders": [], "spaceIds": [], "autoScanSubrepos": true, "collapsed": true},
    {"id": "proj_c", "name": "C", "instructions": "", "folders": [], "spaceIds": [], "autoScanSubrepos": true, "collapsed": false}
  ]
}`
	if err := writeAtomic(projectsFile(), []byte(legacy)); err != nil {
		t.Fatal(err)
	}

	doc := loadProjects()
	if len(doc.Projects) != 3 {
		t.Fatalf("expected 3 projects, got %d", len(doc.Projects))
	}

	// Prefs file should preserve existing proj_a=false and migrate proj_b=true, proj_c=false.
	prefs := loadProjectPrefs()
	if prefs.Collapsed["proj_a"] != false || prefs.Collapsed["proj_b"] != true || prefs.Collapsed["proj_c"] != false {
		t.Fatalf("unexpected migrated prefs: %+v", prefs.Collapsed)
	}

	// projects.json must no longer contain any "collapsed" key.
	raw, err := os.ReadFile(projectsFile())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"collapsed"`) {
		t.Fatalf("projects.json still contains collapsed field:\n%s", string(raw))
	}

	// Second read is idempotent and keeps migrated prefs intact.
	_ = loadProjects()
	prefs2 := loadProjectPrefs()
	if prefs2.Collapsed["proj_b"] != true || prefs2.Collapsed["proj_c"] != false {
		t.Fatalf("second load altered prefs: %+v", prefs2.Collapsed)
	}
}
