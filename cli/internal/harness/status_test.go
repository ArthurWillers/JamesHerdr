package harness

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeTemp(t *testing.T, name, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestOpenCodeModelLabel(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{`"{\"id\":\"gemini-3.8-flash\",\"providerID\":\"google\",\"variant\":\"high\"}"`, "gemini-3.8-flash-high"},
		{`"{\"id\":\"gpt-5.6-sol\",\"providerID\":\"openai\",\"variant\":\"default\"}"`, "gpt-5.6-sol"},
		{`"{\"id\":\"claude-sonnet-4-5\",\"providerID\":\"anthropic\"}"`, "claude-sonnet-4-5"},
		{`""`, ""},
		{``, ""},
		{`"gpt-5"`, "gpt-5"},
	}
	for _, tc := range cases {
		if got := openCodeModelLabel([]byte(tc.raw)); got != tc.want {
			t.Errorf("openCodeModelLabel(%s) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestOpenCodeSessionStatus(t *testing.T) {
	now := time.Now().UnixMilli()
	cases := []struct {
		name string
		row  openCodeSessionRow
		want string
	}{
		{"finished", openCodeSessionRow{TimeBusy: now - 5000, TimeIdle: now - 1000, IdleOutcome: "succeeded"}, "idle"},
		{"busy", openCodeSessionRow{TimeBusy: now - 1000, TimeUpdated: now - 500}, "running"},
		{"stale-busy", openCodeSessionRow{TimeBusy: now - int64(2*time.Hour/time.Millisecond), TimeUpdated: now - int64(2*time.Hour/time.Millisecond)}, "idle"},
		{"failed", openCodeSessionRow{TimeBusy: now - 5000, TimeIdle: now - 1000, IdleOutcome: "failed"}, "error"},
		{"cancelled", openCodeSessionRow{TimeBusy: now - 5000, TimeIdle: now - 1000, IdleOutcome: "cancelled"}, "cancelling"},
		{"new", openCodeSessionRow{}, "idle"},
	}
	for _, tc := range cases {
		if got := tc.row.status(); got != tc.want {
			t.Errorf("%s: status = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestOpenCodeFolderMatch(t *testing.T) {
	folders := []string{"/home/u/Code/proj"}
	if !openCodeFolderMatch("/home/u/Code/proj", folders) {
		t.Error("exact match failed")
	}
	if !openCodeFolderMatch("/home/u/Code/proj/sub", folders) {
		t.Error("descendant match failed")
	}
	if openCodeFolderMatch("/home/u/Code/other", folders) {
		t.Error("unrelated folder matched")
	}
	if !openCodeFolderMatch("/anywhere", nil) {
		t.Error("empty folders should match everything")
	}
}

func TestCodexStatusFromRollout(t *testing.T) {
	ts := time.Now().UTC().Format(time.RFC3339)
	body := strings.Join([]string{
		`{"timestamp":"` + ts + `","type":"session_meta","payload":{"id":"01a25bc4-8b41-7011-a66c-b57301913f42","cwd":"/tmp/proj"}}`,
		`{"timestamp":"` + ts + `","type":"turn_context","payload":{"model":"gpt-6-luna","effort":"medium"}}`,
		`{"timestamp":"` + ts + `","type":"event_msg","payload":{"type":"task_started"}}`,
		`{"timestamp":"` + ts + `","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":296138,"cached_input_tokens":273920,"output_tokens":1411,"reasoning_output_tokens":28},"last_token_usage":{"input_tokens":75826,"cached_input_tokens":75283,"output_tokens":597},"model_context_window":258400}}}`,
		`{"timestamp":"` + ts + `","type":"event_msg","payload":{"type":"task_complete"}}`,
	}, "\n")
	path := writeTemp(t, "rollout-2026-12-09T14-05-37-01a25bc4-8b41-7011-a66c-b57301913f42.jsonl", body)

	st := codexStatusFromRollout("codex", path, nil)
	if st.Status != "idle" {
		t.Errorf("status = %q, want idle", st.Status)
	}
	if st.Model != "gpt-6-luna-medium" {
		t.Errorf("model = %q", st.Model)
	}
	if st.InputTokens != 296138 || st.OutputTokens != 1411 || st.CacheReadTokens != 273920 {
		t.Errorf("tokens = %d/%d/%d", st.InputTokens, st.OutputTokens, st.CacheReadTokens)
	}
	if st.ContextUsedTokens != 75826 || st.ContextWindowTokens != 258400 {
		t.Errorf("context = %d/%d, want 75826/258400", st.ContextUsedTokens, st.ContextWindowTokens)
	}
	if st.ContextPercent < 29.0 || st.ContextPercent > 30.0 {
		t.Errorf("contextPercent = %f, want ~29.3", st.ContextPercent)
	}
	if st.ConversationID != "01a25bc4-8b41-7011-a66c-b57301913f42" {
		t.Errorf("conversationId = %q", st.ConversationID)
	}
	if st.UpdatedAt == "" {
		t.Error("updatedAt is empty")
	}
}

func TestCodexStatusRunning(t *testing.T) {
	ts := time.Now().UTC().Format(time.RFC3339)
	body := `{"timestamp":"` + ts + `","type":"event_msg","payload":{"type":"task_started"}}`
	path := writeTemp(t, "rollout-x.jsonl", body)
	st := codexStatusFromRollout("codex", path, nil)
	if st.Status != "running" {
		t.Errorf("status = %q, want running", st.Status)
	}
}

func TestClaudeStatusFromTranscriptIdle(t *testing.T) {
	ts := time.Now().UTC().Format(time.RFC3339Nano)
	body := strings.Join([]string{
		`{"timestamp":"` + ts + `","type":"user","message":{"role":"user","content":[{"type":"text","text":"hi"}]}}`,
		`{"timestamp":"` + ts + `","type":"assistant","message":{"model":"claude-sonnet-4-5","stop_reason":"end_turn","usage":{"input_tokens":3,"cache_read_input_tokens":1000,"cache_creation_input_tokens":50,"output_tokens":20},"content":[{"type":"text","text":"hello"}]}}`,
	}, "\n")
	path := writeTemp(t, "abc.jsonl", body)
	st := claudeStatusFromTranscript("claude", path, nil)
	if st.Status != "idle" {
		t.Errorf("status = %q, want idle", st.Status)
	}
	if st.Model != "claude-sonnet-4-5" {
		t.Errorf("model = %q", st.Model)
	}
	if st.InputTokens != 1053 || st.OutputTokens != 20 || st.CacheReadTokens != 1000 {
		t.Errorf("tokens = %d/%d/%d", st.InputTokens, st.OutputTokens, st.CacheReadTokens)
	}
	if st.ContextUsedTokens != 1053 {
		t.Errorf("contextUsedTokens = %d, want 1053", st.ContextUsedTokens)
	}
	if !st.ContextWindowEstimated || st.ContextWindowTokens != 200_000 {
		t.Errorf("expected estimated 200k window, got %d (estimated=%v)", st.ContextWindowTokens, st.ContextWindowEstimated)
	}
}

func TestParseOpenCodeContextTokens(t *testing.T) {
	cases := []struct {
		raw  string
		want int64
	}{
		{`"{\"input\":8359,\"output\":69,\"reasoning\":0,\"cache\":{\"read\":1152,\"write\":0}}"`, 9511},
		{`{"input":1200,"cache":{"read":300,"write":50}}`, 1550},
		{`""`, 0},
		{`null`, 0},
	}
	for _, tc := range cases {
		if got := parseOpenCodeContextTokens([]byte(tc.raw)); got != tc.want {
			t.Errorf("parseOpenCodeContextTokens(%s) = %d, want %d", tc.raw, got, tc.want)
		}
	}
}

func TestFinalizeContextUsageClamp(t *testing.T) {
	st := &SessionStatus{ContextUsedTokens: 300, ContextWindowTokens: 200}
	finalizeContextUsage(st)
	if st.ContextPercent != 100 {
		t.Errorf("contextPercent = %f, want 100", st.ContextPercent)
	}
}

func TestFinalizeContextUsageFallback(t *testing.T) {
	st := &SessionStatus{Harness: "antigravity", Model: "gemini-helium-medium", ContextUsedTokens: 107400}
	finalizeContextUsage(st)
	if !st.ContextWindowEstimated || st.ContextWindowTokens != 500_000 {
		t.Errorf("agy window = %d (estimated=%v), want 500000/true", st.ContextWindowTokens, st.ContextWindowEstimated)
	}
	if st.ContextPercent < 21.0 || st.ContextPercent > 22.0 {
		t.Errorf("agy percent = %f, want ~21.48", st.ContextPercent)
	}

	oc := &SessionStatus{Harness: "opencode", Model: "deepseek-v4.1-flash-free", ContextUsedTokens: 9511}
	finalizeContextUsage(oc)
	if !oc.ContextWindowEstimated || oc.ContextWindowTokens != 128_000 {
		t.Errorf("opencode window = %d (estimated=%v), want 128000/true", oc.ContextWindowTokens, oc.ContextWindowEstimated)
	}
}

func TestClaudeStatusFromTranscriptRunning(t *testing.T) {
	ts := time.Now().UTC().Format(time.RFC3339Nano)
	body := strings.Join([]string{
		`{"timestamp":"` + ts + `","type":"user","message":{"role":"user","content":[{"type":"text","text":"list files"}]}}`,
		`{"timestamp":"` + ts + `","type":"assistant","message":{"model":"claude-sonnet-4-5","stop_reason":"tool_use","usage":{"input_tokens":3,"output_tokens":8},"content":[{"type":"tool_use","id":"toolu_1","name":"Bash"}]}}`,
	}, "\n")
	path := writeTemp(t, "def.jsonl", body)
	st := claudeStatusFromTranscript("claude", path, nil)
	if st.Status != "running" {
		t.Errorf("status = %q, want running", st.Status)
	}
}

func TestTailLinesDropsPartialLine(t *testing.T) {
	body := strings.Repeat("0123456789\n", 100) + "last-line\n"
	path := writeTemp(t, "tail.txt", body)
	lines, err := tailLines(path, 40)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) == 0 {
		t.Fatal("no lines")
	}
	if strings.HasPrefix(lines[0], "3456789") {
		t.Errorf("first line was not trimmed: %q", lines[0])
	}
	if lines[len(lines)-1] != "last-line" {
		t.Errorf("last line = %q", lines[len(lines)-1])
	}
}

func TestClaudeStatusNoneWhenNoTranscript(t *testing.T) {
	a := &ClaudeAdapter{ClaudeDir: filepath.Join(t.TempDir(), "missing")}
	st, err := a.GetStatus(StatusFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if st.Status != "none" {
		t.Errorf("status = %q, want none", st.Status)
	}
}

func TestOpenCodeGetStatusFallsBackWhenNoDB(t *testing.T) {
	a := &OpenCodeAdapter{DBPath: filepath.Join(t.TempDir(), "nope.db")}
	st, err := a.GetStatus(StatusFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if st.Status != "none" {
		t.Errorf("status = %q, want none", st.Status)
	}
}

func Example_codexSessionIDFromPath() {
	fmt.Println(codexSessionIDFromPath("/x/rollout-2026-12-09T14-05-37-01a25bc4-8b41-7011-a66c-b57301913f42.jsonl"))
	// Output: 01a25bc4-8b41-7011-a66c-b57301913f42
}
