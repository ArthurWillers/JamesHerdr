package main

import (
	"encoding/json"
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
