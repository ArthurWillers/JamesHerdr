package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func initTempGitRepo(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit := func(args ...string) string {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test User",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test User",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	runGit("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# test repo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "README.md")
	runGit("commit", "-m", "initial commit")
	return runGit("rev-parse", "HEAD")
}

func TestProjectContextEnvAndFields(t *testing.T) {
	tmp := setupTestEnv(t)
	repoEnv := filepath.Join(tmp, "repo-env")
	initTempGitRepo(t, repoEnv)
	repoActive := filepath.Join(tmp, "repo-active")
	if err := os.MkdirAll(repoActive, 0o755); err != nil {
		t.Fatal(err)
	}

	saveProjects(ProjectsDoc{
		Version: currentProjectsVersion,
		Projects: []Project{
			{
				ID:       "proj-env",
				Name:     "EnvProj",
				Folders:  []Folder{{Path: repoEnv, Label: "env-repo"}},
				SpaceIDs: []string{"sp-env"},
			},
			{
				ID:       "proj-active",
				Name:     "ActiveProj",
				Folders:  []Folder{{Path: repoActive, Label: "active-repo"}},
				SpaceIDs: []string{"sp-active"},
			},
		},
	}, false)

	st := StateDoc{
		Spaces: []SpaceInfo{
			{ID: "sp-active", Name: "Active", Folder: repoActive, Active: true},
			{ID: "sp-env", Name: "EnvSpace", Folder: repoEnv, Active: false},
		},
		Agents: []AgentInfo{
			{Address: "t1", Space: "sp-env", Name: "lead", Status: "working", Cwd: repoEnv},
			{Address: "t2", Space: "sp-active", Name: "other", Status: "idle", Cwd: repoActive},
		},
	}
	b, _ := json.Marshal(st)
	if err := writeAtomic(stateFile(), b); err != nil {
		t.Fatal(err)
	}

	saveTodos(map[string][]TodoItem{
		"proj-env": {
			{ID: "td1", Text: "Pending task", Done: false},
			{ID: "td2", Text: "Done task", Done: true},
		},
	})
	notes := loadNotes()
	nb := ensureNoteBucket(notes, "proj-env")
	nb.Notes[0].Content = "hello env note"
	saveNotes(notes)

	// 1. $JAMES_PROJECT_ID takes precedence over active space when no positional arg is given.
	t.Setenv("JAMES_PROJECT_ID", "proj-env")
	agentMode = true
	code, out := captureStdout(t, func() int {
		return runProject([]string{"context"})
	})
	if code != 0 {
		t.Fatalf("project context (env) failed (%d): %s", code, out)
	}
	var resp struct {
		OK   bool           `json:"ok"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &resp); err != nil || !resp.OK {
		t.Fatalf("invalid json response: %v (%s)", err, out)
	}
	projObj, _ := resp.Data["project"].(map[string]any)
	if projObj["id"] != "proj-env" {
		t.Fatalf("expected proj-env from JAMES_PROJECT_ID, got %v", projObj["id"])
	}
	if _, hasGit := resp.Data["git"]; hasGit {
		t.Fatalf("expected no git field without --fields, got: %s", out)
	}

	// 2. Explicit positional arg still resolves that project identically to before.
	code, out = captureStdout(t, func() int {
		return runProject([]string{"context", "ActiveProj"})
	})
	if code != 0 {
		t.Fatalf("project context ActiveProj failed (%d): %s", code, out)
	}
	if err := json.Unmarshal([]byte(out), &resp); err != nil || !resp.OK {
		t.Fatalf("invalid json response: %v", err)
	}
	projObj, _ = resp.Data["project"].(map[string]any)
	if projObj["id"] != "proj-active" {
		t.Fatalf("expected proj-active with explicit arg, got %v", projObj["id"])
	}

	// 3. --fields aggregates folders, git, worktrees, todos, notes, agents.
	code, out = captureStdout(t, func() int {
		return runProject([]string{"context", "--fields", "folders,git,worktrees,todos,notes,agents"})
	})
	if code != 0 {
		t.Fatalf("project context --fields failed (%d): %s", code, out)
	}
	if err := json.Unmarshal([]byte(out), &resp); err != nil || !resp.OK {
		t.Fatalf("invalid json response: %v", err)
	}
	for _, k := range []string{"folders", "git", "worktrees", "todos", "notes", "agents"} {
		if _, ok := resp.Data[k]; !ok {
			t.Fatalf("missing expected field %q in %s", k, out)
		}
	}
	gitList, _ := resp.Data["git"].([]any)
	if len(gitList) != 1 {
		t.Fatalf("expected 1 git repo in fields=git, got %d (%s)", len(gitList), out)
	}
	wtList, _ := resp.Data["worktrees"].([]any)
	if len(wtList) != 1 {
		t.Fatalf("expected 1 worktree, got %d", len(wtList))
	}
	agentsList, _ := resp.Data["agents"].([]any)
	if len(agentsList) != 1 {
		t.Fatalf("expected 1 agent for proj-env, got %d", len(agentsList))
	}

	// 4. Unknown --fields entry returns usage error.
	code, _ = captureStdout(t, func() int {
		return runProject([]string{"context", "--fields", "bogus"})
	})
	if code == 0 {
		t.Fatalf("expected unknown field to fail")
	}

	// 5. Explicit spaceArg overrides JAMES_PROJECT_ID in unified resolveProject.
	if p := findProjectForContext("", "sp-active"); p == nil || p.ID != "proj-active" {
		t.Fatalf("expected explicit space to override JAMES_PROJECT_ID, got %+v", p)
	}
}

func TestWorkersSchemaAndStateCompat(t *testing.T) {
	setupTestEnv(t)

	// 1. Old state.json without new AgentInfo fields loads cleanly.
	oldState := `{"updatedAt":123,"autoPrompt":true,"spaces":[],"agents":[{"address":"t1","space":"sp1","name":"codex","status":"working","cwd":"/tmp"}]}`
	if err := writeAtomic(stateFile(), []byte(oldState)); err != nil {
		t.Fatal(err)
	}
	st := loadState()
	if len(st.Agents) != 1 || st.Agents[0].Address != "t1" || st.Agents[0].WorkerKey != "" {
		t.Fatalf("unexpected old state load: %+v", st.Agents)
	}

	// 2. New AgentInfo fields round-trip cleanly.
	st.Agents[0].Role = "implementer"
	st.Agents[0].ParentAddress = "t0"
	st.Agents[0].WorkerKey = "wk_abc123"
	st.Agents[0].Branch = "jh/test"
	st.Agents[0].WorktreePath = "/tmp/wt"
	st.Agents[0].WorkerStatus = "working"
	st.Agents[0].RequestID = "req-1"
	raw, _ := json.Marshal(st)
	if err := writeAtomic(stateFile(), raw); err != nil {
		t.Fatal(err)
	}
	st2 := loadState()
	if st2.Agents[0].WorkerKey != "wk_abc123" || st2.Agents[0].Branch != "jh/test" || st2.Agents[0].RequestID != "req-1" {
		t.Fatalf("round-trip lost AgentInfo fields: %+v", st2.Agents[0])
	}

	// 3. Lateral workers.json: upsert, update status, and future version preservation.
	if err := upsertWorker(WorkerRecord{
		WorkerKey:    "wk_1",
		ProjectID:    "proj-1",
		Role:         "implementer",
		Branch:       "jh/feat",
		WorkerStatus: "spawning",
		RequestID:    "r1",
	}); err != nil {
		t.Fatalf("upsertWorker failed: %v", err)
	}
	if err := updateWorkerStatus("wk_1", "working"); err != nil {
		t.Fatalf("updateWorkerStatus failed: %v", err)
	}
	got, ok := findWorkerByKey("wk_1")
	if !ok || got.WorkerStatus != "working" || got.ProjectID != "proj-1" {
		t.Fatalf("unexpected worker record: %+v (ok=%v)", got, ok)
	}

	// Future version must not be dropped or downgraded.
	futureJSON := `{"version":99,"workers":[{"workerKey":"wk_future","projectId":"proj-1","role":"reviewer","workerStatus":"done","createdAt":1,"updatedAt":2}]}`
	if err := writeAtomicMode(workersFile(), []byte(futureJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := upsertWorker(WorkerRecord{WorkerKey: "wk_2", ProjectID: "proj-1", Role: "implementer", WorkerStatus: "working"}); err != nil {
		t.Fatal(err)
	}
	wdoc := loadWorkers()
	if wdoc.Version != 99 || len(wdoc.Workers) != 2 {
		t.Fatalf("expected version 99 and 2 workers, got v=%d len=%d", wdoc.Version, len(wdoc.Workers))
	}
}

func TestIdempotencyLedgerAndAgentSend(t *testing.T) {
	setupTestEnv(t)
	agentMode = true

	// First send with --request-id succeeds and writes 1 cmd-queue line.
	code, out := captureStdout(t, func() int {
		return runAgent([]string{"send", "t1", "hello", "world", "--request-id", "send-1"})
	})
	if code != 0 {
		t.Fatalf("first send failed (%d): %s", code, out)
	}

	// Repeating exact same request-id + args returns duplicate:true without enqueueing again.
	code, out = captureStdout(t, func() int {
		return runAgent([]string{"send", "t1", "hello", "world", "--request-id", "send-1"})
	})
	if code != 0 {
		t.Fatalf("duplicate send failed (%d): %s", code, out)
	}
	var dupResp struct {
		OK   bool           `json:"ok"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &dupResp); err != nil || !dupResp.OK || dupResp.Data["duplicate"] != true {
		t.Fatalf("expected duplicate:true, got: %s", out)
	}

	qRaw, err := os.ReadFile(cmdQueueFile())
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(qRaw)), "\n")
	if len(lines) != 1 {
		t.Fatalf("expected exactly 1 cmd-queue line, got %d", len(lines))
	}

	// Same request-id with DIFFERENT args returns non-retryable idempotency_conflict.
	code, out = captureStdout(t, func() int {
		return runAgent([]string{"send", "t1", "different message", "--request-id", "send-1"})
	})
	if code == 0 {
		t.Fatalf("expected conflict error, got ok: %s", out)
	}
	var errResp struct {
		OK    bool `json:"ok"`
		Error struct {
			Code      string `json:"code"`
			Retryable bool   `json:"retryable"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(out), &errResp); err != nil {
		t.Fatalf("invalid error json: %v (%s)", err, out)
	}
	if errResp.Error.Code != "idempotency_conflict" || errResp.Error.Retryable {
		t.Fatalf("expected non-retryable idempotency_conflict, got: %+v", errResp.Error)
	}
}

func TestAgentDelegateAssignFlow(t *testing.T) {
	tmp := setupTestEnv(t)
	repoDir := filepath.Join(tmp, "orch-test-repo")
	baseSHA := initTempGitRepo(t, repoDir)

	// Add allowlisted and non-allowlisted .env files to repo root.
	if err := os.WriteFile(filepath.Join(repoDir, ".env.example"), []byte("APP_ENV=example\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, ".env.testing"), []byte("APP_ENV=testing\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, ".env.production"), []byte("SECRET=do-not-copy\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	saveProjects(ProjectsDoc{
		Version: currentProjectsVersion,
		Projects: []Project{
			{
				ID:       "proj-test",
				Name:     "OrchTest",
				Folders:  []Folder{{Path: repoDir, Label: "repo"}},
				SpaceIDs: []string{"sp-test"},
			},
		},
	}, false)
	st := StateDoc{
		Spaces: []SpaceInfo{
			{ID: "sp-test", Name: "OrchTest", Folder: repoDir, Active: true},
		},
	}
	sb, _ := json.Marshal(st)
	if err := writeAtomic(stateFile(), sb); err != nil {
		t.Fatal(err)
	}

	t.Setenv("JAMES_PROJECT_ID", "proj-test")
	t.Setenv("JAMES_AGENT_ADDRESS", "t_lead")
	agentMode = true

	// 1. Write role without --gate and without defaultQualityGate must be refused.
	code, out := captureStdout(t, func() int {
		return runAgent([]string{"delegate", "--task", "add soma helper", "--role", "implementer"})
	})
	if code == 0 || !strings.Contains(out, `"gate_required"`) {
		t.Fatalf("expected gate_required error, got code=%d out=%s", code, out)
	}

	// 2. Delegate with --gate and --request-id succeeds.
	code, out = captureStdout(t, func() int {
		return runAgent([]string{
			"delegate",
			"--task", "implementar soma(a,b) com teste",
			"--role", "implementer",
			"--gate", "go test ./...",
			"--slug", "soma-helper",
			"--cli", "codex",
			"--request-id", "t1",
		})
	})
	if code != 0 {
		t.Fatalf("delegate failed (%d): %s", code, out)
	}

	var delResp struct {
		OK   bool `json:"ok"`
		Data struct {
			WorkerKey    string            `json:"workerKey"`
			Role         string            `json:"role"`
			Status       string            `json:"status"`
			BaseSHA      string            `json:"baseSha"`
			Branch       string            `json:"branch"`
			WorktreePath string            `json:"worktreePath"`
			ProgressPath string            `json:"progressPath"`
			Gate         string            `json:"gate"`
			CopiedEnv    []string          `json:"copiedEnv"`
			Env          map[string]string `json:"env"`
			Prompt       string            `json:"prompt"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &delResp); err != nil || !delResp.OK {
		t.Fatalf("invalid delegate response: %v (%s)", err, out)
	}
	d := delResp.Data
	if d.Status != "working" || d.Branch != "jh/soma-helper" || d.BaseSHA != baseSHA {
		t.Fatalf("unexpected delegate fields: %+v", d)
	}
	if isPathWithin(d.WorktreePath, repoDir) {
		t.Fatalf("worktree %q must be outside repo %q", d.WorktreePath, repoDir)
	}
	if !strings.Contains(d.Prompt, baseSHA) || !strings.Contains(d.Prompt, "go test ./...") {
		t.Fatalf("spawn prompt missing baseSHA or gate: %s", d.Prompt)
	}

	// Verify .env allowlist copy & 0600 permissions, and .env.production excluded.
	for _, fn := range []string{".env.example", ".env.testing"} {
		fi, err := os.Stat(filepath.Join(d.WorktreePath, fn))
		if err != nil {
			t.Fatalf("expected copied %s in worktree: %v", fn, err)
		}
		if fi.Mode().Perm() != 0o600 {
			t.Fatalf("expected 0600 perms on %s, got %o", fn, fi.Mode().Perm())
		}
	}
	if _, err := os.Stat(filepath.Join(d.WorktreePath, ".env.production")); !os.IsNotExist(err) {
		t.Fatalf(".env.production must not be copied")
	}

	// Verify PROGRESS.md exists in data dir (outside repo) and contains base SHA.
	progBytes, err := os.ReadFile(d.ProgressPath)
	if err != nil {
		t.Fatalf("expected PROGRESS.md at %s: %v", d.ProgressPath, err)
	}
	if !strings.Contains(string(progBytes), baseSHA) {
		t.Fatalf("PROGRESS.md missing baseSHA: %s", string(progBytes))
	}

	// Verify worker registered in workers.json as working.
	wrec, ok := findWorkerByKey(d.WorkerKey)
	if !ok || wrec.WorkerStatus != "working" || wrec.Branch != "jh/soma-helper" || wrec.ParentAddress != "t_lead" {
		t.Fatalf("unexpected workers.json record: %+v (ok=%v)", wrec, ok)
	}

	// Verify cmd-queue.jsonl received agent.launch with JAMES_* env and folder=worktreePath.
	qRaw, err := os.ReadFile(cmdQueueFile())
	if err != nil {
		t.Fatal(err)
	}
	qLines := strings.Split(strings.TrimSpace(string(qRaw)), "\n")
	if len(qLines) != 1 {
		t.Fatalf("expected 1 cmd-queue line, got %d", len(qLines))
	}
	var queued map[string]any
	if err := json.Unmarshal([]byte(qLines[0]), &queued); err != nil {
		t.Fatal(err)
	}
	if queued["action"] != "agent.launch" || queued["folder"] != d.WorktreePath {
		t.Fatalf("unexpected cmd-queue payload: %+v", queued)
	}
	qEnv, _ := queued["env"].(map[string]any)
	if qEnv["JAMES_PROJECT_ID"] != "proj-test" || qEnv["JAMES_AGENT_ROLE"] != "implementer" || qEnv["JAMES_BASE_SHA"] != baseSHA {
		t.Fatalf("unexpected JAMES_* env in cmd-queue: %+v", qEnv)
	}

	// 3. Repeating delegate with same --request-id t1 returns duplicate:true and does NOT create a 2nd worktree.
	code, out = captureStdout(t, func() int {
		return runAgent([]string{
			"delegate",
			"--task", "implementar soma(a,b) com teste",
			"--role", "implementer",
			"--gate", "go test ./...",
			"--slug", "soma-helper",
			"--cli", "codex",
			"--request-id", "t1",
		})
	})
	if code != 0 || !strings.Contains(out, `"duplicate":true`) {
		t.Fatalf("expected duplicate:true on retry, got code=%d out=%s", code, out)
	}
	wts := parseGitWorktrees(repoDir)
	if len(wts) != 2 { // main + 1 worker worktree
		t.Fatalf("expected exactly 2 git worktrees (main + 1 worker), got %d", len(wts))
	}

	// 4. Repeating --request-id t1 with different args returns non-retryable conflict.
	code, out = captureStdout(t, func() int {
		return runAgent([]string{
			"delegate",
			"--task", "another task",
			"--role", "implementer",
			"--gate", "go test ./...",
			"--request-id", "t1",
		})
	})
	if code == 0 || !strings.Contains(out, `"idempotency_conflict"`) || !strings.Contains(out, `"retryable":false`) {
		t.Fatalf("expected non-retryable idempotency_conflict, got code=%d out=%s", code, out)
	}

	// 5. Read-only role (researcher) does not require --gate.
	code, out = captureStdout(t, func() int {
		return runAgent([]string{
			"delegate",
			"--task", "inspect codebase",
			"--role", "researcher",
			"--slug", "inspect-only",
		})
	})
	if code != 0 {
		t.Fatalf("expected researcher delegate without --gate to succeed, got code=%d out=%s", code, out)
	}

	// 6. Reject worktreeBase inside repo.
	doc := loadProjects()
	doc.Projects[0].WorktreeBase = filepath.Join(repoDir, ".herdr-worktrees")
	doc.Projects[0].DefaultQualityGate = "go test ./..."
	saveProjects(doc, false)
	code, out = captureStdout(t, func() int {
		return runAgent([]string{"delegate", "--task", "should fail", "--slug", "inside-repo"})
	})
	if code == 0 || !strings.Contains(out, `"invalid_worktree_base"`) {
		t.Fatalf("expected invalid_worktree_base error, got code=%d out=%s", code, out)
	}
}
