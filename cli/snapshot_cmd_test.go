package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"james-herdr/internal/harness"
)

func baseSnapshotData() *snapshotData {
	return &snapshotData{
		Harness: &harness.SessionStatus{
			Harness:        "antigravity",
			ConversationID: "conv-1",
			Title:          "Test session",
			Status:         "idle",
			Model:          "gemini",
		},
		Subagents: snapshotSubagents{
			ConversationID: "conv-1",
			Harness:        "antigravity",
			Title:          "Test session",
			Status:         "idle",
			Model:          "gemini",
			Items:          []harness.SubagentRun{{ID: "sub-1", Kind: "subagent", Status: "running", Title: "Worker"}},
		},
		Artifacts: snapshotArtifacts{
			ConversationID: "conv-1",
			Harness:        "antigravity",
			Artifacts:      []harness.Artifact{{RelPath: "plan.md", Kind: "plan"}},
		},
		Conversations: []harness.Conversation{{ID: "conv-1", Harness: "antigravity", Title: "Test session"}},
		Workers:       []WorkerRecord{{WorkerKey: "w-1", Role: "builder"}},
	}
}

func TestSnapshotRevStableAndUnchanged(t *testing.T) {
	first := buildSnapshotResponse(baseSnapshotData(), "")
	if first.Rev == "" {
		t.Fatal("expected non-empty rev")
	}
	if first.Unchanged {
		t.Fatal("expected full snapshot when --since is empty")
	}
	if first.snapshotData == nil {
		t.Fatal("expected snapshotData to be populated")
	}

	second := buildSnapshotResponse(baseSnapshotData(), first.Rev)
	if !second.Unchanged {
		t.Fatal("expected unchanged=true when --since matches rev")
	}
	if second.Rev != first.Rev {
		t.Fatalf("expected same rev %s, got %s", first.Rev, second.Rev)
	}
	if second.snapshotData != nil {
		t.Fatal("expected snapshotData omitted when unchanged=true")
	}

	raw, err := json.Marshal(second)
	if err != nil {
		t.Fatalf("marshal unchanged: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal unchanged: %v", err)
	}
	if len(m) != 2 || m["rev"] != first.Rev || m["unchanged"] != true {
		t.Fatalf("unexpected unchanged JSON shape: %s", string(raw))
	}
}

func TestSnapshotRevChangesOnContentMutation(t *testing.T) {
	baseRev := buildSnapshotResponse(baseSnapshotData(), "").Rev

	d1 := baseSnapshotData()
	d1.Harness.Status = "working"
	if r := buildSnapshotResponse(d1, baseRev); r.Unchanged || r.Rev == baseRev {
		t.Fatal("expected rev to change when harness status changes")
	}

	d2 := baseSnapshotData()
	d2.Subagents.Items[0].Status = "done"
	if r := buildSnapshotResponse(d2, baseRev); r.Unchanged || r.Rev == baseRev {
		t.Fatal("expected rev to change when subagent changes")
	}

	d3 := baseSnapshotData()
	d3.Artifacts.Artifacts = append(d3.Artifacts.Artifacts, harness.Artifact{RelPath: "notes.md"})
	if r := buildSnapshotResponse(d3, baseRev); r.Unchanged || r.Rev == baseRev {
		t.Fatal("expected rev to change when artifacts change")
	}

	d4 := baseSnapshotData()
	d4.Workers[0].Role = "reviewer"
	if r := buildSnapshotResponse(d4, baseRev); r.Unchanged || r.Rev == baseRev {
		t.Fatal("expected rev to change when workers change")
	}
}

func TestSnapshotNormalizesNilSlices(t *testing.T) {
	resp := buildSnapshotResponse(&snapshotData{}, "")
	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if _, ok := m["conversations"].([]any); !ok {
		t.Fatalf("expected conversations to be JSON array, got %T", m["conversations"])
	}
	if _, ok := m["workers"].([]any); !ok {
		t.Fatalf("expected workers to be JSON array, got %T", m["workers"])
	}
	sub := m["subagents"].(map[string]any)
	if _, ok := sub["items"].([]any); !ok {
		t.Fatalf("expected subagents.items to be JSON array, got %T", sub["items"])
	}
	art := m["artifacts"].(map[string]any)
	if _, ok := art["artifacts"].([]any); !ok {
		t.Fatalf("expected artifacts.artifacts to be JSON array, got %T", art["artifacts"])
	}
}

func TestReadProgressTailAndLeadRev(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "PROGRESS.md")
	content := "line 1\nline 2\nline 3\nline 4\nline 5\n\n"
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	tail := readProgressTail(p, 4)
	if len(tail) != 4 || tail[0] != "line 2" || tail[3] != "line 5" {
		t.Fatalf("unexpected tail: %#v", tail)
	}
	if got := readProgressTail(filepath.Join(dir, "missing.md"), 4); got != nil {
		t.Fatalf("expected nil for missing file, got %#v", got)
	}

	d1 := baseSnapshotData()
	r1 := buildSnapshotResponse(d1, "").Rev
	d2 := baseSnapshotData()
	d2.Lead = &snapshotLead{ProjectID: "p1", Status: "active", Tasks: []LeadTask{{ID: "t1", Status: "blocked", BlockedReason: "err"}}}
	if r2 := buildSnapshotResponse(d2, r1); r2.Unchanged || r2.Rev == r1 {
		t.Fatal("expected rev to change when lead snapshot is added")
	}
	d3 := baseSnapshotData()
	d3.ProgressTails = map[string][]string{"w-1": tail}
	d3.Ports = map[string]snapshotPorts{"w-1": {Start: 10000, End: 10009}}
	if r3 := buildSnapshotResponse(d3, r1); r3.Unchanged || r3.Rev == r1 {
		t.Fatal("expected rev to change when workerMeta is added")
	}
}

type fakeSnapshotAdapter struct {
	harness.Adapter
	id        string
	byFolder  map[string]*harness.SessionStatus
	byFolders *harness.SessionStatus
	calls     []harness.StatusFilter
}

func (f *fakeSnapshotAdapter) ID() string { return f.id }
func (f *fakeSnapshotAdapter) Info() harness.HarnessInfo {
	return harness.HarnessInfo{ID: f.id, Name: "Fake", Installed: true}
}
func (f *fakeSnapshotAdapter) Detect() (bool, string, string) {
	return true, "/bin/fake", "1.0"
}
func (f *fakeSnapshotAdapter) GetStatus(filter harness.StatusFilter) (*harness.SessionStatus, error) {
	f.calls = append(f.calls, filter)
	if len(filter.Folders) == 0 && filter.Folder != "" {
		if st, ok := f.byFolder[filter.Folder]; ok {
			return st, nil
		}
		return &harness.SessionStatus{Harness: f.id, Status: "none"}, nil
	}
	if f.byFolders != nil {
		return f.byFolders, nil
	}
	return &harness.SessionStatus{Harness: f.id, Status: "none"}, nil
}
func (f *fakeSnapshotAdapter) ListSubagents(convID string) ([]harness.SubagentRun, error) {
	return []harness.SubagentRun{{ID: "sub-" + convID, Kind: "subagent", Status: "running"}}, nil
}
func (f *fakeSnapshotAdapter) ListArtifacts(convID string) ([]harness.Artifact, error) {
	return nil, nil
}
func (f *fakeSnapshotAdapter) ListConversations(filter harness.ConvFilter) ([]harness.Conversation, error) {
	return nil, nil
}

func TestCollectSnapshotAnchorsToFocusedFolder(t *testing.T) {
	fake := &fakeSnapshotAdapter{
		id: "fake",
		byFolder: map[string]*harness.SessionStatus{
			"/proj/folderB": {Harness: "fake", ConversationID: "conv-b", Title: "B", Status: "running"},
		},
		byFolders: &harness.SessionStatus{Harness: "fake", ConversationID: "conv-a", Title: "A", Status: "idle"},
	}
	reg := harness.NewDefaultRegistry("")
	reg.Register(fake)

	// Exact focused folder matches conv-b even when project Folders includes folderA first.
	d, err := collectSnapshot(reg, snapshotReq{
		Harness: "fake",
		Folder:  "/proj/folderB",
		Folders: []string{"/proj/folderA", "/proj/folderB"},
	}, nil)
	if err != nil {
		t.Fatalf("collectSnapshot: %v", err)
	}
	if d.Harness == nil || d.Harness.ConversationID != "conv-b" {
		t.Fatalf("expected conv-b, got %+v", d.Harness)
	}
	if d.Subagents.ConversationID != "conv-b" {
		t.Fatalf("expected subagents anchored to conv-b, got %s", d.Subagents.ConversationID)
	}

	// Unknown focused folder falls back to project Folders -> conv-a.
	d2, err := collectSnapshot(reg, snapshotReq{
		Harness: "fake",
		Folder:  "/proj/unknown",
		Folders: []string{"/proj/folderA", "/proj/folderB"},
	}, nil)
	if err != nil {
		t.Fatalf("collectSnapshot fallback: %v", err)
	}
	if d2.Harness == nil || d2.Harness.ConversationID != "conv-a" {
		t.Fatalf("expected fallback conv-a, got %+v", d2.Harness)
	}
}

func TestBuildUnifiedDelegations(t *testing.T) {
	sub := snapshotSubagents{
		ConversationID: "conv-parent",
		Harness:        "antigravity",
		Items: []harness.SubagentRun{
			{ID: "sub-1", Kind: "subagent", Status: "running", Title: "Explorer"},
			{ID: "task-1", Kind: "task", Status: "done", Title: "go test"},
		},
	}
	workers := []WorkerRecord{
		{WorkerKey: "w-1", ProjectID: "proj_a", Role: "builder", WorkerStatus: "working", Branch: "jh/b/1"},
		{WorkerKey: "w-other", ProjectID: "proj_b", Role: "other", WorkerStatus: "working"},
	}
	lead := &snapshotLead{
		ProjectID: "proj_a",
		Tasks:     []LeadTask{{ID: "t2", WorkerKey: "w-1", DependsOn: []string{"t1"}}},
	}
	out := buildUnifiedDelegations(sub, workers, lead)
	if len(out) != 3 {
		t.Fatalf("expected 3 unified delegations (sub-1, task-1, w-1), got %d: %+v", len(out), out)
	}
	if out[0].Origin != "harness" || out[0].ParentSessionID != "conv-parent" {
		t.Fatalf("unexpected harness item: %+v", out[0])
	}
	if out[1].Origin != "task" {
		t.Fatalf("unexpected task item: %+v", out[1])
	}
	if out[2].Origin != "jh" || out[2].WorkerKey != "w-1" || len(out[2].DependsOn) != 1 || out[2].DependsOn[0] != "t1" {
		t.Fatalf("unexpected jh worker item: %+v", out[2])
	}
}
