package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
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
	if code != 0 || !strings.Contains(out, `"createSpace":true`) || !strings.Contains(out, proj2Dir) {
		t.Fatalf("expected createSpace=true and folder for ProjTwo, got (%d): %s", code, out)
	}

	// 3. --space sp-closed-2 should fail with not_found
	code, out = captureStdout(t, func() int {
		return runAgent([]string{"launch", "--space", "sp-closed-2"})
	})
	if code == 0 || !strings.Contains(out, `"not_found"`) {
		t.Fatalf("expected not_found for closed space, got (%d): %s", code, out)
	}
}
