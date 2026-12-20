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
