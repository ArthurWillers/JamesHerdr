package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func setupMCPTestEnv(t *testing.T) string {
	t.Helper()
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	t.Setenv("JAMES_AGENT_ROLE", "")
	t.Setenv("JAMES_PROJECT_ID", "")
	t.Setenv("JAMES_AGENT_ADDRESS", "")
	return tmpHome
}

func initMCPTempRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		_, stderr, err := gitExec(repo, args...)
		if err != nil {
			t.Fatalf("git %v failed: %v (%s)", args, err, stderr)
		}
	}
	runGit("init", "-b", "main")
	runGit("config", "user.email", "mcp@example.com")
	runGit("config", "user.name", "MCP Test")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# MCP Test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "README.md")
	runGit("commit", "-m", "init")
	return repo
}

func mcpErrCode(res mcpCallToolResult) string {
	if res.StructuredContent == nil {
		return ""
	}
	errObj, _ := res.StructuredContent["error"].(map[string]any)
	code, _ := errObj["code"].(string)
	return code
}

func TestMCPDispatchAndErrorContract(t *testing.T) {
	setupMCPTestEnv(t)
	repo := initMCPTempRepo(t)
	var out bytes.Buffer
	srv := NewMCPServer(strings.NewReader(""), &out)
	ctx := context.Background()

	// 1. herdr_context
	ctxRes := srv.CallTool(ctx, "herdr_context", map[string]any{}, nil)
	if ctxRes.IsError || ctxRes.StructuredContent["ok"] != true {
		t.Fatalf("herdr_context failed: %+v", ctxRes)
	}

	// 2. herdr_delegate missing gate -> exact CLI error contract "gate_required"
	noGateRes := srv.CallTool(ctx, "herdr_delegate", map[string]any{
		"task": "Write code without gate",
		"role": "implementer",
		"repo": repo,
	}, nil)
	if !noGateRes.IsError || mcpErrCode(noGateRes) != "gate_required" {
		t.Fatalf("expected gate_required error, got: %+v", noGateRes)
	}

	// 3. herdr_delegate valid -> creates worker via shared CLI core
	delRes := srv.CallTool(ctx, "herdr_delegate", map[string]any{
		"task": "Implement MCP handler",
		"role": "implementer",
		"gate": "true",
		"repo": repo,
		"cli":  "claude",
		"slug": "mcp-dispatch",
	}, nil)
	if delRes.IsError || delRes.StructuredContent["ok"] != true {
		t.Fatalf("herdr_delegate failed: %+v", delRes)
	}
	delData := delRes.StructuredContent["data"].(map[string]any)
	wk := delData["workerKey"].(string)
	if wk == "" {
		t.Fatalf("expected non-empty workerKey")
	}

	// 4. herdr_workers lists the created worker
	wkRes := srv.CallTool(ctx, "herdr_workers", map[string]any{"all": true}, nil)
	if wkRes.IsError || !strings.Contains(wkRes.Content[0].Text, wk) {
		t.Fatalf("herdr_workers did not include %s: %+v", wk, wkRes)
	}

	// 5. herdr_send queues message
	sendRes := srv.CallTool(ctx, "herdr_send", map[string]any{
		"target":  "space1:pane1",
		"message": "check status",
	}, nil)
	if sendRes.IsError || sendRes.StructuredContent["ok"] != true {
		t.Fatalf("herdr_send failed: %+v", sendRes)
	}

	// 6. herdr_resume resumes worker in same worktree
	resRes := srv.CallTool(ctx, "herdr_resume", map[string]any{
		"worker_key": wk,
		"note":       "resume via mcp",
	}, nil)
	if resRes.IsError || resRes.StructuredContent["ok"] != true {
		t.Fatalf("herdr_resume failed: %+v", resRes)
	}

	// 7. herdr_handoff to stub "pi" returns exact CLI error contract "handoff_manual_required"
	hoRes := srv.CallTool(ctx, "herdr_handoff", map[string]any{
		"worker_key":   wk,
		"to":           "pi",
		"user_message": "verbatim from mcp",
	}, nil)
	if !hoRes.IsError || mcpErrCode(hoRes) != "handoff_manual_required" {
		t.Fatalf("expected handoff_manual_required, got: %+v", hoRes)
	}

	// 8. herdr_merge on missing worker returns "not_found"
	mergeRes := srv.CallTool(ctx, "herdr_merge", map[string]any{
		"worker_key": "wk_does_not_exist",
	}, nil)
	if !mergeRes.IsError || mcpErrCode(mergeRes) != "not_found" {
		t.Fatalf("expected not_found on merge, got: %+v", mergeRes)
	}

	// 9. unknown tool
	unkRes := srv.CallTool(ctx, "herdr_unknown", map[string]any{}, nil)
	if !unkRes.IsError || mcpErrCode(unkRes) != "unknown_tool" {
		t.Fatalf("expected unknown_tool, got: %+v", unkRes)
	}
}

func TestMCPBatchPartialAndLimits(t *testing.T) {
	setupMCPTestEnv(t)
	var out bytes.Buffer
	srv := NewMCPServer(strings.NewReader(""), &out)
	ctx := context.Background()

	// 1. Partial batch: 2 succeed + 1 fails -> partial=true, all 3 executed.
	partRes := srv.CallTool(ctx, "herdr_batch", map[string]any{
		"steps": []map[string]any{
			{"tool": "herdr_workers", "arguments": map[string]any{"all": true}},
			{"tool": "herdr_send", "arguments": map[string]any{"target": "", "message": ""}},
			{"tool": "herdr_project_context", "args": map[string]any{}, "save_as": "ctx"},
		},
	}, nil)
	if partRes.IsError || partRes.StructuredContent["ok"] != true {
		t.Fatalf("expected batch envelope ok=true for partial batch: %+v", partRes)
	}
	data := partRes.StructuredContent["data"].(map[string]any)
	if data["succeeded"] != 2 || data["failed"] != 1 || data["partial"] != true {
		t.Fatalf("unexpected partial batch summary: %+v", data)
	}

	// 2. Forbid herdr_merge inside batch.
	mergeBatch := srv.CallTool(ctx, "herdr_batch", map[string]any{
		"steps": []map[string]any{
			{"tool": "herdr_merge", "arguments": map[string]any{"worker_key": "wk_1"}},
		},
	}, nil)
	if !mergeBatch.IsError || mcpErrCode(mergeBatch) != "batch_tool_forbidden" {
		t.Fatalf("expected batch_tool_forbidden for herdr_merge, got: %+v", mergeBatch)
	}

	// 3. Forbid nested herdr_batch.
	nestedBatch := srv.CallTool(ctx, "herdr_batch", map[string]any{
		"steps": []map[string]any{
			{"tool": "herdr_batch", "arguments": map[string]any{"steps": []any{}}},
		},
	}, nil)
	if !nestedBatch.IsError || mcpErrCode(nestedBatch) != "batch_tool_forbidden" {
		t.Fatalf("expected batch_tool_forbidden for nested batch, got: %+v", nestedBatch)
	}

	// 4. Forbid blocking wait / handoff inside batch.
	waitBatch := srv.CallTool(ctx, "herdr_batch", map[string]any{
		"steps": []map[string]any{
			{"tool": "herdr_delegate", "arguments": map[string]any{"task": "x", "wait": true}},
		},
	}, nil)
	if !waitBatch.IsError || mcpErrCode(waitBatch) != "batch_wait_forbidden" {
		t.Fatalf("expected batch_wait_forbidden for wait:true, got: %+v", waitBatch)
	}
	handoffModeBatch := srv.CallTool(ctx, "herdr_batch", map[string]any{
		"steps": []map[string]any{
			{"tool": "herdr_delegate", "arguments": map[string]any{"task": "x", "mode": "handoff"}},
		},
	}, nil)
	if !handoffModeBatch.IsError || mcpErrCode(handoffModeBatch) != "batch_wait_forbidden" {
		t.Fatalf("expected batch_wait_forbidden for mode:handoff, got: %+v", handoffModeBatch)
	}

	// 5. Forbid data passing between steps.
	refBatch := srv.CallTool(ctx, "herdr_batch", map[string]any{
		"steps": []map[string]any{
			{"tool": "herdr_workers", "arguments": map[string]any{}},
			{"tool": "herdr_send", "arguments": map[string]any{"target": "s1", "message": "{{steps.0.data}}"}},
		},
	}, nil)
	if !refBatch.IsError || mcpErrCode(refBatch) != "batch_data_passing_forbidden" {
		t.Fatalf("expected batch_data_passing_forbidden, got: %+v", refBatch)
	}

	// 6. Enforce max 32 steps.
	tooMany := make([]map[string]any, 33)
	for i := range tooMany {
		tooMany[i] = map[string]any{"tool": "herdr_context"}
	}
	maxStepsRes := srv.CallTool(ctx, "herdr_batch", map[string]any{"steps": tooMany}, nil)
	if !maxStepsRes.IsError || mcpErrCode(maxStepsRes) != "batch_limit_exceeded" {
		t.Fatalf("expected batch_limit_exceeded for 33 steps, got: %+v", maxStepsRes)
	}

	// 7. Enforce per-step timeout and output byte limit.
	srvTimeout := NewMCPServer(strings.NewReader(""), &out)
	srvTimeout.BatchStepTimeout = 40 * time.Millisecond
	srvTimeout.BatchTotalTimeout = 2 * time.Second
	srvTimeout.stepHook = func(tool string, args map[string]any) (bool, map[string]any, int) {
		if tool == "herdr_context" && argStr(args, "project") == "slow" {
			time.Sleep(120 * time.Millisecond)
			return true, mcpOKEnvelope(map[string]any{"slow": true}), 0
		}
		return false, nil, 0
	}
	toRes := srvTimeout.CallTool(ctx, "herdr_batch", map[string]any{
		"steps": []map[string]any{
			{"tool": "herdr_context", "arguments": map[string]any{"project": "slow"}},
		},
	}, nil)
	if !strings.Contains(toRes.Content[0].Text, "batch_step_timeout") {
		t.Fatalf("expected batch_step_timeout in batch result, got: %s", toRes.Content[0].Text)
	}

	srvSize := NewMCPServer(strings.NewReader(""), &out)
	srvSize.BatchMaxOutputBytes = 128
	srvSize.stepHook = func(tool string, args map[string]any) (bool, map[string]any, int) {
		return true, mcpOKEnvelope(map[string]any{"blob": strings.Repeat("x", 256)}), 0
	}
	szRes := srvSize.CallTool(ctx, "herdr_batch", map[string]any{
		"steps": []map[string]any{
			{"tool": "herdr_context"},
		},
	}, nil)
	szData := szRes.StructuredContent["data"].(map[string]any)
	if szData["truncated"] != true || !strings.Contains(szRes.Content[0].Text, "batch_output_limit_exceeded") {
		t.Fatalf("expected truncated output limit error, got: %s", szRes.Content[0].Text)
	}
}

func TestMCPIdempotency(t *testing.T) {
	setupMCPTestEnv(t)
	repo := initMCPTempRepo(t)
	var out bytes.Buffer
	srv := NewMCPServer(strings.NewReader(""), &out)
	ctx := context.Background()

	reqArgs := map[string]any{
		"task":       "Idempotent MCP worker",
		"role":       "implementer",
		"gate":       "true",
		"repo":       repo,
		"slug":       "mcp-idem",
		"request_id": "mcp-req-001",
	}

	// First call creates worker.
	res1 := srv.CallTool(ctx, "herdr_delegate", reqArgs, nil)
	if res1.IsError || res1.StructuredContent["ok"] != true {
		t.Fatalf("first delegate failed: %+v", res1)
	}
	wk1 := res1.StructuredContent["data"].(map[string]any)["workerKey"].(string)

	// Replay with identical request_id + args -> duplicate:true, same workerKey, no 2nd worktree.
	res2 := srv.CallTool(ctx, "herdr_delegate", reqArgs, nil)
	if res2.IsError || res2.StructuredContent["ok"] != true {
		t.Fatalf("duplicate delegate failed: %+v", res2)
	}
	data2 := res2.StructuredContent["data"].(map[string]any)
	if data2["duplicate"] != true || data2["workerKey"].(string) != wk1 {
		t.Fatalf("expected duplicate:true with workerKey=%s, got %+v", wk1, data2)
	}

	// Same request_id with DIFFERENT args -> idempotency conflict error.
	diffArgs := map[string]any{
		"task":       "Different task with same key",
		"role":       "implementer",
		"gate":       "true",
		"repo":       repo,
		"slug":       "mcp-idem",
		"request_id": "mcp-req-001",
	}
	res3 := srv.CallTool(ctx, "herdr_delegate", diffArgs, nil)
	if !res3.IsError || mcpErrCode(res3) != "idempotency_conflict" {
		t.Fatalf("expected idempotency_conflict, got: %+v", res3)
	}
}

func TestMCPSmokeStdioAndProgress(t *testing.T) {
	setupMCPTestEnv(t)

	requests := []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","clientInfo":{"name":"test","version":"0.1"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"herdr_batch","arguments":{"steps":[{"tool":"herdr_context"},{"tool":"herdr_workers"}]},"_meta":{"progressToken":"tok-42"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"nonexistent/method"}`,
		`{not-valid-json`,
	}

	in := strings.NewReader(strings.Join(requests, "\n") + "\n")
	var out bytes.Buffer
	srv := NewMCPServer(in, &out)
	if err := srv.Serve(context.Background()); err != nil {
		t.Fatalf("Serve failed: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) < 6 {
		t.Fatalf("expected at least 6 output messages (responses + progress notifications), got %d:\n%s", len(lines), out.String())
	}

	gotInit := false
	gotPing := false
	gotToolsList := false
	gotBatchResp := false
	gotMethodNotFound := false
	gotParseErr := false
	progressCount := 0

	for _, line := range lines {
		var msg map[string]any
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			t.Fatalf("invalid JSON line from stdio server: %q (%v)", line, err)
		}
		if method, _ := msg["method"].(string); method == "notifications/progress" {
			params, _ := msg["params"].(map[string]any)
			if params["progressToken"] == "tok-42" {
				progressCount++
			}
			continue
		}
		id, hasID := msg["id"].(float64)
		if !hasID {
			// Parse error uses id: null
			if errObj, ok := msg["error"].(map[string]any); ok && errObj["code"] == float64(-32700) {
				gotParseErr = true
			}
			continue
		}
		switch int(id) {
		case 1:
			res := msg["result"].(map[string]any)
			if res["protocolVersion"] == "2024-11-05" {
				gotInit = true
			}
		case 2:
			if msg["result"] != nil {
				gotPing = true
			}
		case 3:
			res := msg["result"].(map[string]any)
			tools := res["tools"].([]any)
			if len(tools) == 8 {
				gotToolsList = true
			}
		case 4:
			res := msg["result"].(map[string]any)
			if res["isError"] == nil || res["isError"] == false {
				gotBatchResp = true
			}
		case 5:
			errObj := msg["error"].(map[string]any)
			if errObj["code"] == float64(-32601) {
				gotMethodNotFound = true
			}
		}
	}

	if !gotInit || !gotPing || !gotToolsList || !gotBatchResp || !gotMethodNotFound || !gotParseErr {
		t.Fatalf("smoke stdio checks failed: init=%v ping=%v tools=%v batch=%v methodNotFound=%v parseErr=%v\noutput:\n%s",
			gotInit, gotPing, gotToolsList, gotBatchResp, gotMethodNotFound, gotParseErr, out.String())
	}
	if progressCount < 2 {
		t.Fatalf("expected >= 2 notifications/progress messages for tok-42, got %d", progressCount)
	}
}

func TestBuildDelegateCLIArgsIncludesEngine(t *testing.T) {
	got := buildDelegateCLIArgs(map[string]any{
		"task":   "audit code",
		"engine": "harness",
		"cli":    "agy",
	})
	joined := strings.Join(got, " ")
	if !strings.Contains(joined, "--engine harness") {
		t.Fatalf("expected --engine harness in args, got %v", got)
	}
}

func TestInvokeCLICoreCtxPanicAndCancelNoDeadlock(t *testing.T) {
	// 1. Panic inside fn must release lock and restore globals.
	code, parsed, _ := invokeCLICoreCtx(context.Background(), func() int {
		panic("boom")
	})
	if code == 0 || parsed["ok"] != false {
		t.Fatalf("expected error envelope on panic, got code=%d parsed=%+v", code, parsed)
	}
	// Subsequent call must succeed without deadlocking.
	code2, parsed2, _ := invokeCLICoreCtx(context.Background(), func() int {
		return outOK(map[string]any{"alive": true}, "")
	})
	if code2 != 0 || parsed2["ok"] != true {
		t.Fatalf("expected clean recovery after panic, got code=%d parsed=%+v", code2, parsed2)
	}

	// 2. Waiting on a busy lock must abort when ctx is cancelled.
	coreCallSem <- struct{}{}
	defer func() { <-coreCallSem }()
	cancelCtx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	code3, parsed3, _ := invokeCLICoreCtx(cancelCtx, func() int {
		return outOK(map[string]any{"never": true}, "")
	})
	if code3 == 0 || parsed3["ok"] != false {
		t.Fatalf("expected cancelled error while lock busy, got code=%d parsed=%+v", code3, parsed3)
	}
	errObj, _ := parsed3["error"].(map[string]any)
	if errObj["code"] != "cancelled" {
		t.Fatalf("expected error code cancelled, got %+v", errObj)
	}
}
