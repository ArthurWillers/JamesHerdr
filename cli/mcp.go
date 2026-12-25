package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	mcpProtocolVersion     = "2024-11-05"
	mcpServerName          = "james-herdr"
	mcpServerVersion       = "1.0.0"
	mcpBatchMaxSteps       = 32
	mcpBatchStepTimeout    = 30 * time.Second
	mcpBatchTotalTimeout   = 60 * time.Second
	mcpBatchMaxOutputBytes = 512 * 1024
	mcpProgressInterval    = 2 * time.Second
)

// JSON-RPC 2.0 wire types (stdlib-only).
type jsonRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type jsonRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *jsonRPCError   `json:"error,omitempty"`
}

type jsonRPCNotification struct {
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type jsonRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type mcpToolAnnotations struct {
	ReadOnlyHint    bool `json:"readOnlyHint"`
	DestructiveHint bool `json:"destructiveHint"`
	IdempotentHint  bool `json:"idempotentHint"`
	OpenWorldHint   bool `json:"openWorldHint"`
}

type mcpToolDef struct {
	Name        string              `json:"name"`
	Description string              `json:"description"`
	InputSchema map[string]any      `json:"inputSchema"`
	Annotations *mcpToolAnnotations `json:"annotations,omitempty"`
}

type mcpContentItem struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type mcpCallToolResult struct {
	Content           []mcpContentItem `json:"content"`
	StructuredContent map[string]any   `json:"structuredContent,omitempty"`
	IsError           bool             `json:"isError,omitempty"`
}

type mcpCallToolParams struct {
	Name      string          `json:"name"`
	Arguments map[string]any  `json:"arguments,omitempty"`
	Meta      *mcpRequestMeta `json:"_meta,omitempty"`
}

type mcpRequestMeta struct {
	ProgressToken any `json:"progressToken,omitempty"`
}

// MCPServer implements a stdlib-only stdio JSON-RPC 2.0 MCP server sharing the CLI core.
type MCPServer struct {
	in  io.Reader
	out io.Writer

	writeMu    sync.Mutex
	inFlightMu sync.Mutex
	inFlight   map[string]context.CancelFunc
	inFlightWG sync.WaitGroup

	// Configurable limits (defaults match M11 spec; overridable in unit tests).
	BatchMaxSteps       int
	BatchStepTimeout    time.Duration
	BatchTotalTimeout   time.Duration
	BatchMaxOutputBytes int
	ProgressInterval    time.Duration

	// Optional hook for tests to simulate slow steps inside batch/wait.
	stepHook func(tool string, args map[string]any) (bool, map[string]any, int)
}

func NewMCPServer(in io.Reader, out io.Writer) *MCPServer {
	return &MCPServer{
		in:                  in,
		out:                 out,
		inFlight:            map[string]context.CancelFunc{},
		BatchMaxSteps:       mcpBatchMaxSteps,
		BatchStepTimeout:    mcpBatchStepTimeout,
		BatchTotalTimeout:   mcpBatchTotalTimeout,
		BatchMaxOutputBytes: mcpBatchMaxOutputBytes,
		ProgressInterval:    mcpProgressInterval,
	}
}

// coreCallSem serializes in-process CLI core invocations so outputSink and agentMode
// remain isolated from os.Stdout and safe across concurrent calls/timeouts without
// risking deadlocks when a caller's context is cancelled or times out.
var coreCallSem = make(chan struct{}, 1)

// invokeCLICore runs a CLI handler function with agentMode=true and captures its JSON
// output without writing to os.Stdout (keeping the MCP stdio stream clean).
func invokeCLICore(fn func() int) (int, map[string]any, []byte) {
	return invokeCLICoreCtx(context.Background(), fn)
}

// invokeCLICoreCtx acquires the CLI core lock respecting ctx cancellation, guarantees
// cleanup via defer (including panic recovery), and captures JSON output.
func invokeCLICoreCtx(ctx context.Context, fn func() int) (code int, parsed map[string]any, raw []byte) {
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case coreCallSem <- struct{}{}:
	case <-ctx.Done():
		env := mcpErrorEnvelope("cancelled", fmt.Sprintf("CLI core call aborted while waiting for lock: %v", ctx.Err()), true, nil)
		b, _ := json.Marshal(env)
		return 1, env, b
	}

	var buf bytes.Buffer
	prevSink := outputSink
	prevAgent := agentMode
	outputSink = &buf
	agentMode = true
	var panicVal any
	func() {
		defer func() {
			if r := recover(); r != nil {
				panicVal = r
			}
			outputSink = prevSink
			agentMode = prevAgent
			<-coreCallSem
		}()
		code = fn()
	}()

	if panicVal != nil {
		env := mcpErrorEnvelope("internal_error", fmt.Sprintf("CLI core panic: %v", panicVal), false, nil)
		b, _ := json.Marshal(env)
		return 1, env, b
	}

	raw = bytes.TrimSpace(buf.Bytes())
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &parsed)
	}
	if parsed == nil {
		if code == 0 {
			parsed = map[string]any{"ok": true, "data": map[string]any{}}
		} else {
			parsed = map[string]any{
				"ok": false,
				"error": map[string]any{
					"code":    "internal_error",
					"message": "CLI core returned non-JSON output",
				},
			}
		}
		raw, _ = json.Marshal(parsed)
	}
	return code, parsed, raw
}

func mcpErrorEnvelope(code, msg string, retryable bool, details map[string]any) map[string]any {
	errObj := map[string]any{
		"code":      code,
		"message":   msg,
		"retryable": retryable,
	}
	if len(details) > 0 {
		errObj["details"] = details
	}
	return map[string]any{
		"ok":    false,
		"error": errObj,
	}
}

func mcpOKEnvelope(data any) map[string]any {
	return map[string]any{
		"ok":   true,
		"data": data,
	}
}

func envelopeToToolResult(env map[string]any) mcpCallToolResult {
	b, _ := json.Marshal(env)
	ok, _ := env["ok"].(bool)
	return mcpCallToolResult{
		Content:           []mcpContentItem{{Type: "text", Text: string(b)}},
		StructuredContent: env,
		IsError:           !ok,
	}
}

func (s *MCPServer) sendJSON(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err = s.out.Write(append(b, '\n'))
	return err
}

func (s *MCPServer) sendProgress(token any, progress, total float64, message string) {
	if token == nil {
		return
	}
	params := map[string]any{
		"progressToken": token,
		"progress":      progress,
	}
	if total > 0 {
		params["total"] = total
	}
	if message != "" {
		params["message"] = message
	}
	_ = s.sendJSON(jsonRPCNotification{
		JSONRPC: "2.0",
		Method:  "notifications/progress",
		Params:  params,
	})
}

// Serve runs the JSON-RPC 2.0 read loop until EOF or context cancellation.
func (s *MCPServer) Serve(ctx context.Context) error {
	reader := bufio.NewReaderSize(s.in, 1024*1024)
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		line, err := reader.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			s.handleLine(ctx, bytes.TrimSpace(line))
		}
		if err != nil {
			s.inFlightWG.Wait()
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

func (s *MCPServer) handleLine(ctx context.Context, line []byte) {
	var req jsonRPCRequest
	if err := json.Unmarshal(line, &req); err != nil {
		_ = s.sendJSON(jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      json.RawMessage("null"),
			Error:   &jsonRPCError{Code: -32700, Message: "Parse error: " + err.Error()},
		})
		return
	}
	if req.Method == "" {
		if len(req.ID) > 0 {
			_ = s.sendJSON(jsonRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &jsonRPCError{Code: -32600, Message: "Invalid Request: missing method"},
			})
		}
		return
	}

	isNotification := len(req.ID) == 0 || string(bytes.TrimSpace(req.ID)) == "null"
	switch req.Method {
	case "notifications/initialized":
		return

	case "notifications/cancelled":
		var cancelParams struct {
			RequestID json.RawMessage `json:"requestId"`
		}
		if len(req.Params) > 0 && json.Unmarshal(req.Params, &cancelParams) == nil && len(cancelParams.RequestID) > 0 {
			key := strings.TrimSpace(string(cancelParams.RequestID))
			s.inFlightMu.Lock()
			cancelFn := s.inFlight[key]
			s.inFlightMu.Unlock()
			if cancelFn != nil {
				cancelFn()
			}
		}
		return

	case "initialize":
		proto := mcpProtocolVersion
		var initParams struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if len(req.Params) > 0 && json.Unmarshal(req.Params, &initParams) == nil && strings.TrimSpace(initParams.ProtocolVersion) != "" {
			proto = initParams.ProtocolVersion
		}
		if !isNotification {
			_ = s.sendJSON(jsonRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result: map[string]any{
					"protocolVersion": proto,
					"capabilities": map[string]any{
						"tools": map[string]any{"listChanged": false},
					},
					"serverInfo": map[string]any{
						"name":    mcpServerName,
						"version": mcpServerVersion,
					},
				},
			})
		}

	case "ping":
		if !isNotification {
			_ = s.sendJSON(jsonRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result:  map[string]any{},
			})
		}

	case "tools/list":
		if !isNotification {
			_ = s.sendJSON(jsonRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result: map[string]any{
					"tools": mcpToolDefinitions(),
				},
			})
		}

	case "tools/call":
		var params mcpCallToolParams
		if err := json.Unmarshal(req.Params, &params); err != nil {
			if !isNotification {
				_ = s.sendJSON(jsonRPCResponse{
					JSONRPC: "2.0",
					ID:      req.ID,
					Error:   &jsonRPCError{Code: -32602, Message: "Invalid params: " + err.Error()},
				})
			}
			return
		}
		var progToken any
		if params.Meta != nil {
			progToken = params.Meta.ProgressToken
		}
		reqKey := strings.TrimSpace(string(req.ID))
		callCtx, callCancel := context.WithCancel(ctx)
		if reqKey != "" && !isNotification {
			s.inFlightMu.Lock()
			s.inFlight[reqKey] = callCancel
			s.inFlightMu.Unlock()
		}
		isAsync := params.Name == "herdr_batch" || params.Name == "herdr_merge" || params.Name == "herdr_merge_worker" || (params.Name == "herdr_delegate" && (argBool(params.Arguments, "wait") || strings.EqualFold(argStr(params.Arguments, "mode"), "handoff")))
		runCall := func() {
			defer func() {
				callCancel()
				if reqKey != "" && !isNotification {
					s.inFlightMu.Lock()
					delete(s.inFlight, reqKey)
					s.inFlightMu.Unlock()
				}
			}()
			res := s.CallTool(callCtx, params.Name, params.Arguments, progToken)
			if !isNotification {
				_ = s.sendJSON(jsonRPCResponse{
					JSONRPC: "2.0",
					ID:      req.ID,
					Result:  res,
				})
			}
		}
		if isAsync {
			s.inFlightWG.Add(1)
			go func() {
				defer s.inFlightWG.Done()
				runCall()
			}()
		} else {
			runCall()
		}

	default:
		if !isNotification {
			_ = s.sendJSON(jsonRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &jsonRPCError{Code: -32601, Message: fmt.Sprintf("Method not found: %s", req.Method)},
			})
		}
	}
}

func mcpToolDefinitions() []mcpToolDef {
	return []mcpToolDef{
		{
			Name:        "herdr_project_context",
			Description: "Get workspace or project context snapshot (active space, project, git, worktrees, todos, notes, agents). Alias: herdr_context.",
			Annotations: &mcpToolAnnotations{ReadOnlyHint: true, DestructiveHint: false, IdempotentHint: true, OpenWorldHint: false},
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"project_id": map[string]any{"type": "string", "description": "Optional project ID or name"},
					"project":    map[string]any{"type": "string", "description": "Alias for project_id"},
					"space":      map[string]any{"type": "string", "description": "Optional space ID or name"},
					"fields":     map[string]any{"type": "string", "description": "Optional comma-separated fields (folders,git,worktrees,todos,notes,agents)"},
					"limit":      map[string]any{"type": "integer", "description": "Optional pagination limit (default 20, max 50)"},
					"cursor":     map[string]any{"type": "integer", "description": "Optional pagination offset cursor"},
				},
			},
		},
		{
			Name:        "herdr_delegate",
			Description: "Delegate a task to an isolated worker worktree/branch (assign or blocking handoff/wait mode).",
			Annotations: &mcpToolAnnotations{ReadOnlyHint: false, DestructiveHint: false, IdempotentHint: true, OpenWorldHint: false},
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"task"},
				"properties": map[string]any{
					"task":          map[string]any{"type": "string"},
					"role":          map[string]any{"type": "string", "enum": []string{"implementer", "reviewer", "tester", "researcher"}},
					"mode":          map[string]any{"type": "string", "enum": []string{"assign", "handoff"}},
					"engine":        map[string]any{"type": "string", "enum": []string{"jh", "harness"}},
					"no_worktree":   map[string]any{"type": "boolean"},
					"gate":          map[string]any{"type": "string"},
					"project":       map[string]any{"type": "string"},
					"repo":          map[string]any{"type": "string"},
					"folder":        map[string]any{"type": "string"},
					"base":          map[string]any{"type": "string"},
					"branch":        map[string]any{"type": "string"},
					"target_branch": map[string]any{"type": "string"},
					"slug":          map[string]any{"type": "string"},
					"cli":           map[string]any{"type": "string"},
					"model":         map[string]any{"type": "string"},
					"space":         map[string]any{"type": "string"},
					"boundary":      map[string]any{"type": "string"},
					"env_allow":     map[string]any{"type": "string"},
					"parent":        map[string]any{"type": "string"},
					"request_id":    map[string]any{"type": "string"},
					"dry_run":       map[string]any{"type": "boolean"},
					"wait":          map[string]any{"type": "boolean"},
					"timeout":       map[string]any{"type": "integer"},
					"gate_timeout":  map[string]any{"type": "integer"},
				},
			},
		},
		{
			Name:        "herdr_workers",
			Description: "List and reconcile workers against git worktrees without destructive actions.",
			Annotations: &mcpToolAnnotations{ReadOnlyHint: true, DestructiveHint: false, IdempotentHint: true, OpenWorldHint: false},
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"project_id": map[string]any{"type": "string"},
					"project":    map[string]any{"type": "string"},
					"repo":       map[string]any{"type": "string"},
					"all":        map[string]any{"type": "boolean"},
					"limit":      map[string]any{"type": "integer"},
					"cursor":     map[string]any{"type": "integer"},
				},
			},
		},
		{
			Name:        "herdr_merge_worker",
			Description: "Merge a worker branch into the FIFO integration branch with pre-merge checklist and optional 2-gate cleanup. Alias: herdr_merge.",
			Annotations: &mcpToolAnnotations{ReadOnlyHint: false, DestructiveHint: true, IdempotentHint: true, OpenWorldHint: false},
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"worker_key"},
				"properties": map[string]any{
					"worker_key":            map[string]any{"type": "string"},
					"worker_address":        map[string]any{"type": "string"},
					"integration":           map[string]any{"type": "string"},
					"target":                map[string]any{"type": "string"},
					"strategy":              map[string]any{"type": "string", "enum": []string{"merge", "squash"}},
					"cleanup":               map[string]any{"type": "boolean"},
					"reviewer_cli":          map[string]any{"type": "string"},
					"reviewer_verdict":      map[string]any{"type": "string", "enum": []string{"approved", "rejected"}},
					"reviewer_cmd":          map[string]any{"type": "string"},
					"boundary":              map[string]any{"type": "string"},
					"allow_missing_scanner": map[string]any{"type": "boolean"},
					"commit_msg":            map[string]any{"type": "string"},
					"gate_timeout":          map[string]any{"type": "integer"},
					"request_id":            map[string]any{"type": "string"},
					"dry_run":               map[string]any{"type": "boolean"},
				},
			},
		},
		{
			Name:        "herdr_send",
			Description: "Send a message to a running agent pane by address or space.",
			Annotations: &mcpToolAnnotations{ReadOnlyHint: false, DestructiveHint: false, IdempotentHint: true, OpenWorldHint: false},
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"target", "message"},
				"properties": map[string]any{
					"target":     map[string]any{"type": "string"},
					"address":    map[string]any{"type": "string"},
					"message":    map[string]any{"type": "string"},
					"request_id": map[string]any{"type": "string"},
				},
			},
		},
		{
			Name:        "herdr_resume",
			Description: "Resume a worker (max 2) in the same worktree and branch without losing commits.",
			Annotations: &mcpToolAnnotations{ReadOnlyHint: false, DestructiveHint: false, IdempotentHint: true, OpenWorldHint: false},
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"worker_key"},
				"properties": map[string]any{
					"worker_key":     map[string]any{"type": "string"},
					"worker_address": map[string]any{"type": "string"},
					"cli":            map[string]any{"type": "string"},
					"model":          map[string]any{"type": "string"},
					"space":          map[string]any{"type": "string"},
					"conv":           map[string]any{"type": "string"},
					"note":           map[string]any{"type": "string"},
					"request_id":     map[string]any{"type": "string"},
					"dry_run":        map[string]any{"type": "boolean"},
				},
			},
		},
		{
			Name:        "herdr_handoff",
			Description: "Create a structured handoff package (with verbatim user request and artifacts) and transfer to another harness or manual fallback on stubs.",
			Annotations: &mcpToolAnnotations{ReadOnlyHint: false, DestructiveHint: false, IdempotentHint: true, OpenWorldHint: false},
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"worker_key", "to"},
				"properties": map[string]any{
					"worker_key":   map[string]any{"type": "string"},
					"from_address": map[string]any{"type": "string"},
					"to":           map[string]any{"type": "string"},
					"to_cli":       map[string]any{"type": "string"},
					"from":         map[string]any{"type": "string"},
					"conv":         map[string]any{"type": "string"},
					"user_message": map[string]any{"type": "string"},
					"delivery":     map[string]any{"type": "string"},
					"verdict":      map[string]any{"type": "string"},
					"model":        map[string]any{"type": "string"},
					"space":        map[string]any{"type": "string"},
					"out":          map[string]any{"type": "string"},
					"request_id":   map[string]any{"type": "string"},
					"dry_run":      map[string]any{"type": "boolean"},
				},
			},
		},
		{
			Name:        "herdr_batch",
			Description: "Execute up to 32 independent short herdr_* calls in one round-trip (30s/step, 60s total, 512KB max output, no data passing; wait, merge, resume, and handoff forbidden).",
			Annotations: &mcpToolAnnotations{ReadOnlyHint: false, DestructiveHint: false, IdempotentHint: false, OpenWorldHint: false},
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"steps"},
				"properties": map[string]any{
					"stop_on_error": map[string]any{"type": "boolean"},
					"return":        map[string]any{"type": "string", "enum": []string{"summary", "full"}},
					"steps": map[string]any{
						"type": "array",
						"items": map[string]any{
							"type":     "object",
							"required": []string{"tool"},
							"properties": map[string]any{
								"tool":      map[string]any{"type": "string"},
								"arguments": map[string]any{"type": "object"},
								"args":      map[string]any{"type": "object"},
								"save_as":   map[string]any{"type": "string"},
							},
						},
					},
				},
			},
		},
	}
}

// CallTool dispatches an MCP tool call onto the shared CLI core and returns an MCP CallToolResult.
func (s *MCPServer) CallTool(ctx context.Context, name string, args map[string]any, progressToken any) mcpCallToolResult {
	if args == nil {
		args = map[string]any{}
	}
	if name == "herdr_batch" {
		env := s.runBatchTool(ctx, args, progressToken)
		return envelopeToToolResult(env)
	}

	// Emit periodic progress notifications on long-running waits/merges when progressToken is provided.
	isLongOp := name == "herdr_merge" || (name == "herdr_delegate" && (argBool(args, "wait") || strings.EqualFold(argStr(args, "mode"), "handoff")))
	var stopProg chan struct{}
	if isLongOp && progressToken != nil {
		s.sendProgress(progressToken, 0, 100, fmt.Sprintf("starting %s", name))
		stopProg = make(chan struct{})
		interval := s.ProgressInterval
		if interval <= 0 {
			interval = mcpProgressInterval
		}
		go func() {
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			step := 10.0
			for {
				select {
				case <-stopProg:
					return
				case <-ctx.Done():
					return
				case <-ticker.C:
					if step < 90 {
						step += 10
					}
					s.sendProgress(progressToken, step, 100, fmt.Sprintf("running %s", name))
				}
			}
		}()
	}

	env := s.dispatchSingleTool(ctx, name, args)

	if stopProg != nil {
		close(stopProg)
		s.sendProgress(progressToken, 100, 100, fmt.Sprintf("completed %s", name))
	}
	return envelopeToToolResult(env)
}

func recordMCPPermissionDenial(tool, callerKey, callerLevel, required string) {
	entry := map[string]any{
		"ts":       time.Now().UTC().Format(time.RFC3339),
		"event":    "permission_denied",
		"tool":     tool,
		"worker":   callerKey,
		"level":    callerLevel,
		"required": required,
	}
	if b, err := json.Marshal(entry); err == nil {
		p := filepath.Join(dataDir(), "mcp-audit.jsonl")
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
			_, _ = f.Write(append(b, '\n'))
			_ = f.Close()
		}
	}
}

func checkMCPPermissionCeiling(name string) map[string]any {
	required := ""
	switch name {
	case "herdr_merge_worker", "herdr_merge":
		required = "full"
	case "herdr_delegate":
		required = "delegate"
	default:
		return nil
	}
	callerKey := strings.TrimSpace(os.Getenv("JAMES_WORKER_KEY"))
	callerLevel := effectiveCallerPermissionLevel()
	if permissionRank(callerLevel) >= permissionRank(required) {
		return nil
	}
	recordMCPPermissionDenial(name, callerKey, callerLevel, required)
	return mcpErrorEnvelope(
		"permission_denied",
		fmt.Sprintf("Tool %q requires permission level %q, caller has %q.", name, required, callerLevel),
		false,
		map[string]any{"tool": name, "required": required, "level": callerLevel, "workerKey": callerKey},
	)
}

func (s *MCPServer) dispatchSingleTool(ctx context.Context, name string, args map[string]any) map[string]any {
	if denied := checkMCPPermissionCeiling(name); denied != nil {
		return denied
	}
	if s.stepHook != nil {
		if handled, env, _ := s.stepHook(name, args); handled {
			return env
		}
	}

	switch name {
	case "herdr_project_context", "herdr_context":
		fields := argStr(args, "fields")
		proj := argStr(args, "project_id")
		if proj == "" {
			proj = argStr(args, "project")
		}
		space := argStr(args, "space")
		if fields != "" {
			cliArgs := []string{"context"}
			if proj != "" {
				cliArgs = append(cliArgs, proj)
			}
			cliArgs = append(cliArgs, "--fields", fields)
			if v := argIntStr(args, "limit"); v != "" {
				cliArgs = append(cliArgs, "--limit", v)
			}
			if v := argIntStr(args, "cursor"); v != "" {
				cliArgs = append(cliArgs, "--cursor", v)
			}
			_, env, _ := invokeCLICoreCtx(ctx, func() int { return runProject(cliArgs) })
			return env
		}
		var cliArgs []string
		if proj != "" {
			cliArgs = append(cliArgs, "--project", proj)
		}
		if space != "" {
			cliArgs = append(cliArgs, "--space", space)
		}
		_, env, _ := invokeCLICoreCtx(ctx, func() int { return runContext(cliArgs) })
		return env

	case "herdr_delegate":
		cliArgs := buildDelegateCLIArgs(args)
		_, env, _ := invokeCLICoreCtx(ctx, func() int { return runAgentDelegate(cliArgs) })
		return env

	case "herdr_workers":
		var cliArgs []string
		proj := argStr(args, "project_id")
		if proj == "" {
			proj = argStr(args, "project")
		}
		if proj != "" {
			cliArgs = append(cliArgs, "--project", proj)
		}
		if v := argStr(args, "repo"); v != "" {
			cliArgs = append(cliArgs, "--repo", v)
		}
		if argBool(args, "all") {
			cliArgs = append(cliArgs, "--all")
		}
		_, env, _ := invokeCLICoreCtx(ctx, func() int { return runAgentWorkers(cliArgs) })
		applyWorkersPagination(env, args)
		return env

	case "herdr_merge_worker", "herdr_merge":
		cliArgs := buildMergeCLIArgs(args)
		_, env, _ := invokeCLICoreCtx(ctx, func() int { return runAgentMergeWorker(cliArgs) })
		return env

	case "herdr_send":
		target := argStr(args, "target")
		if target == "" {
			target = argStr(args, "address")
		}
		msg := argStr(args, "message")
		if target == "" || msg == "" {
			return mcpErrorEnvelope("usage", "herdr_send requires 'target' and 'message'", false, nil)
		}
		cliArgs := []string{"send", target, msg}
		if reqID := argStr(args, "request_id"); reqID != "" {
			cliArgs = append(cliArgs, "--request-id", reqID)
		}
		_, env, _ := invokeCLICoreCtx(ctx, func() int { return runAgent(cliArgs) })
		return env

	case "herdr_resume":
		cliArgs := buildResumeCLIArgs(args)
		_, env, _ := invokeCLICoreCtx(ctx, func() int { return runAgentResume(cliArgs) })
		return env

	case "herdr_handoff":
		cliArgs := buildHandoffCLIArgs(args)
		_, env, _ := invokeCLICoreCtx(ctx, func() int { return runAgentHandoff(cliArgs) })
		return env

	default:
		return mcpErrorEnvelope("unknown_tool", fmt.Sprintf("Unknown MCP tool: %s", name), false, nil)
	}
}

type batchStepSpec struct {
	Tool      string         `json:"tool"`
	Arguments map[string]any `json:"arguments,omitempty"`
	Args      map[string]any `json:"args,omitempty"`
	SaveAs    string         `json:"save_as,omitempty"`
}

func (st batchStepSpec) effectiveArgs() map[string]any {
	if len(st.Arguments) > 0 {
		return st.Arguments
	}
	if len(st.Args) > 0 {
		return st.Args
	}
	return map[string]any{}
}

func applyWorkersPagination(env map[string]any, args map[string]any) {
	ok, _ := env["ok"].(bool)
	if !ok {
		return
	}
	data, _ := env["data"].(map[string]any)
	if data == nil {
		return
	}
	workers, _ := data["workers"].([]any)
	total := len(workers)
	limitStr := argIntStr(args, "limit")
	cursorStr := argIntStr(args, "cursor")
	if limitStr == "" && cursorStr == "" && total <= 50 {
		return
	}
	limit := 20
	if n, err := strconv.Atoi(limitStr); err == nil && n > 0 {
		limit = n
	}
	if limit > 50 {
		limit = 50
	}
	cursor := 0
	if n, err := strconv.Atoi(cursorStr); err == nil && n >= 0 {
		cursor = n
	}
	if cursor > total {
		cursor = total
	}
	end := cursor + limit
	if end > total {
		end = total
	}
	data["workers"] = workers[cursor:end]
	data["total_count"] = total
	data["has_more"] = end < total
	if end < total {
		data["next_cursor"] = end
	}
}

func (s *MCPServer) runBatchTool(ctx context.Context, args map[string]any, progressToken any) map[string]any {
	rawSteps, ok := args["steps"]
	if !ok || rawSteps == nil {
		return mcpErrorEnvelope("usage", "herdr_batch requires a 'steps' array.", false, nil)
	}
	b, err := json.Marshal(rawSteps)
	if err != nil {
		return mcpErrorEnvelope("usage", "Invalid 'steps' payload: "+err.Error(), false, nil)
	}
	var steps []batchStepSpec
	if err := json.Unmarshal(b, &steps); err != nil {
		return mcpErrorEnvelope("usage", "Invalid 'steps' array: "+err.Error(), false, nil)
	}
	if len(steps) == 0 {
		return mcpErrorEnvelope("usage", "herdr_batch requires at least 1 step.", false, nil)
	}
	maxSteps := s.BatchMaxSteps
	if maxSteps <= 0 {
		maxSteps = mcpBatchMaxSteps
	}
	if len(steps) > maxSteps {
		return mcpErrorEnvelope("batch_limit_exceeded", fmt.Sprintf("herdr_batch allows at most %d steps (got %d).", maxSteps, len(steps)), false, map[string]any{
			"maxSteps": maxSteps,
			"got":      len(steps),
		})
	}

	// Up-front validation: forbid nested batch, merge, resume, handoff, blocking waits, and inter-step data passing.
	for i, st := range steps {
		tool := strings.TrimSpace(st.Tool)
		stepArgs := st.effectiveArgs()
		if tool == "" {
			return mcpErrorEnvelope("usage", fmt.Sprintf("Batch step %d is missing 'tool'.", i), false, map[string]any{"stepIndex": i})
		}
		if tool == "herdr_batch" {
			return mcpErrorEnvelope("batch_tool_forbidden", fmt.Sprintf("Nested herdr_batch is forbidden (step %d).", i), false, map[string]any{"stepIndex": i, "tool": tool})
		}
		if tool == "herdr_merge" || tool == "herdr_merge_worker" || tool == "herdr_handoff" || tool == "herdr_resume" {
			return mcpErrorEnvelope("batch_tool_forbidden", fmt.Sprintf("%s is forbidden inside herdr_batch (step %d); call %s directly.", tool, i, tool), false, map[string]any{"stepIndex": i, "tool": tool})
		}
		if tool == "herdr_delegate" {
			if argBool(stepArgs, "wait") || strings.EqualFold(argStr(stepArgs, "mode"), "handoff") {
				return mcpErrorEnvelope("batch_wait_forbidden", fmt.Sprintf("Blocking wait/handoff is forbidden inside herdr_batch (step %d); call herdr_delegate directly.", i), false, map[string]any{"stepIndex": i, "tool": tool})
			}
		}
		if hasStepDataPassingRef(stepArgs) {
			return mcpErrorEnvelope("batch_data_passing_forbidden", fmt.Sprintf("Data passing between batch steps is forbidden (step %d).", i), false, map[string]any{"stepIndex": i, "tool": tool})
		}
	}

	stepTimeout := s.BatchStepTimeout
	if stepTimeout <= 0 {
		stepTimeout = mcpBatchStepTimeout
	}
	totalTimeout := s.BatchTotalTimeout
	if totalTimeout <= 0 {
		totalTimeout = mcpBatchTotalTimeout
	}
	maxBytes := s.BatchMaxOutputBytes
	if maxBytes <= 0 {
		maxBytes = mcpBatchMaxOutputBytes
	}
	stopOnErr := argBool(args, "stop_on_error")

	totalCtx, totalCancel := context.WithTimeout(ctx, totalTimeout)
	defer totalCancel()

	results := make([]map[string]any, 0, len(steps))
	succeeded := 0
	failed := 0
	usedBytes := 0
	truncated := false
	totalTimedOut := false

	for i, st := range steps {
		if totalCtx.Err() != nil {
			totalTimedOut = true
			failed++
			results = append(results, map[string]any{
				"index": i,
				"tool":  st.Tool,
				"ok":    false,
				"error": map[string]any{
					"code":      "batch_total_timeout",
					"message":   fmt.Sprintf("Batch exceeded total timeout (%s) before step %d.", totalTimeout, i),
					"retryable": true,
				},
			})
			break
		}

		if progressToken != nil {
			s.sendProgress(progressToken, float64(i), float64(len(steps)), fmt.Sprintf("batch step %d/%d: %s", i+1, len(steps), st.Tool))
		}

		stepCtx, stepCancel := context.WithTimeout(totalCtx, stepTimeout)
		resCh := make(chan map[string]any, 1)
		go func(tool string, a map[string]any) {
			resCh <- s.dispatchSingleTool(stepCtx, tool, a)
		}(st.Tool, st.effectiveArgs())

		var env map[string]any
		select {
		case env = <-resCh:
			stepCancel()
		case <-stepCtx.Done():
			stepCancel()
			if totalCtx.Err() != nil {
				totalTimedOut = true
				env = mcpErrorEnvelope("batch_total_timeout", fmt.Sprintf("Batch exceeded total timeout (%s) during step %d (%s).", totalTimeout, i, st.Tool), true, map[string]any{"stepIndex": i})
			} else {
				env = mcpErrorEnvelope("batch_step_timeout", fmt.Sprintf("Batch step %d (%s) exceeded step timeout (%s).", i, st.Tool, stepTimeout), true, map[string]any{"stepIndex": i})
			}
		}

		stepEntry := map[string]any{
			"index": i,
			"tool":  st.Tool,
			"ok":    env["ok"],
		}
		if strings.TrimSpace(st.SaveAs) != "" {
			stepEntry["save_as"] = strings.TrimSpace(st.SaveAs)
		}
		if data, hasData := env["data"]; hasData {
			stepEntry["data"] = data
		}
		if errObj, hasErr := env["error"]; hasErr {
			stepEntry["error"] = errObj
		}

		entryBytes, _ := json.Marshal(stepEntry)
		if usedBytes+len(entryBytes) > maxBytes {
			truncated = true
			failed++
			results = append(results, map[string]any{
				"index": i,
				"tool":  st.Tool,
				"ok":    false,
				"error": map[string]any{
					"code":      "batch_output_limit_exceeded",
					"message":   fmt.Sprintf("Batch output exceeded %d bytes limit at step %d.", maxBytes, i),
					"retryable": false,
				},
			})
			break
		}
		usedBytes += len(entryBytes)
		results = append(results, stepEntry)

		if okVal, _ := env["ok"].(bool); okVal {
			succeeded++
		} else {
			failed++
			if stopOnErr {
				break
			}
		}
		if totalTimedOut {
			break
		}
	}

	if progressToken != nil {
		s.sendProgress(progressToken, float64(len(steps)), float64(len(steps)), "batch complete")
	}

	return mcpOKEnvelope(map[string]any{
		"total":         len(steps),
		"executed":      len(results),
		"succeeded":     succeeded,
		"failed":        failed,
		"partial":       succeeded > 0 && failed > 0,
		"truncated":     truncated,
		"totalTimedOut": totalTimedOut,
		"outputBytes":   usedBytes,
		"results":       results,
	})
}

func hasStepDataPassingRef(v any) bool {
	switch x := v.(type) {
	case string:
		low := strings.ToLower(x)
		return strings.Contains(low, "{{steps.") || strings.Contains(low, "$steps.") || strings.Contains(low, "${steps.")
	case map[string]any:
		for _, val := range x {
			if hasStepDataPassingRef(val) {
				return true
			}
		}
	case []any:
		for _, val := range x {
			if hasStepDataPassingRef(val) {
				return true
			}
		}
	}
	return false
}

func argStr(args map[string]any, key string) string {
	v, ok := args[key]
	if !ok || v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case float64:
		return strconv.FormatInt(int64(x), 10)
	case int:
		return strconv.Itoa(x)
	default:
		return strings.TrimSpace(fmt.Sprint(x))
	}
}

func argBool(args map[string]any, key string) bool {
	v, ok := args[key]
	if !ok || v == nil {
		return false
	}
	b, ok := v.(bool)
	return ok && b
}

func argIntStr(args map[string]any, key string) string {
	v, ok := args[key]
	if !ok || v == nil {
		return ""
	}
	switch x := v.(type) {
	case float64:
		return strconv.FormatInt(int64(x), 10)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case string:
		return strings.TrimSpace(x)
	default:
		return ""
	}
}

func buildDelegateCLIArgs(args map[string]any) []string {
	var out []string
	pairs := [][2]string{
		{"task", "--task"},
		{"role", "--role"},
		{"mode", "--mode"},
		{"engine", "--engine"},
		{"gate", "--gate"},
		{"project", "--project"},
		{"repo", "--repo"},
		{"folder", "--folder"},
		{"base", "--base"},
		{"branch", "--branch"},
		{"target_branch", "--target-branch"},
		{"slug", "--slug"},
		{"cli", "--cli"},
		{"model", "--model"},
		{"space", "--space"},
		{"boundary", "--boundary"},
		{"env_allow", "--env-allow"},
		{"parent", "--parent"},
		{"request_id", "--request-id"},
	}
	for _, p := range pairs {
		if v := argStr(args, p[0]); v != "" {
			out = append(out, p[1], v)
		}
	}
	if v := argIntStr(args, "timeout"); v != "" {
		out = append(out, "--timeout", v)
	}
	if v := argIntStr(args, "gate_timeout"); v != "" {
		out = append(out, "--gate-timeout", v)
	}
	if argBool(args, "no_worktree") {
		out = append(out, "--no-worktree")
	}
	if argBool(args, "dry_run") {
		out = append(out, "--dry-run")
	}
	if argBool(args, "wait") {
		out = append(out, "--wait")
	}
	return out
}

func buildMergeCLIArgs(args map[string]any) []string {
	var out []string
	wk := argStr(args, "worker_key")
	if wk == "" {
		wk = argStr(args, "worker_address")
	}
	if wk != "" {
		out = append(out, wk)
	}
	pairs := [][2]string{
		{"integration", "--integration"},
		{"target", "--target"},
		{"strategy", "--strategy"},
		{"reviewer_cli", "--reviewer-cli"},
		{"reviewer_verdict", "--reviewer-verdict"},
		{"reviewer_cmd", "--reviewer-cmd"},
		{"boundary", "--boundary"},
		{"commit_msg", "--commit-msg"},
		{"request_id", "--request-id"},
	}
	for _, p := range pairs {
		if v := argStr(args, p[0]); v != "" {
			out = append(out, p[1], v)
		}
	}
	if v := argIntStr(args, "gate_timeout"); v != "" {
		out = append(out, "--gate-timeout", v)
	}
	if argBool(args, "cleanup") {
		out = append(out, "--cleanup")
	}
	if argBool(args, "allow_missing_scanner") {
		out = append(out, "--allow-missing-scanner")
	}
	if argBool(args, "dry_run") {
		out = append(out, "--dry-run")
	}
	return out
}

func buildResumeCLIArgs(args map[string]any) []string {
	var out []string
	wk := argStr(args, "worker_key")
	if wk == "" {
		wk = argStr(args, "worker_address")
	}
	if wk != "" {
		out = append(out, wk)
	}
	pairs := [][2]string{
		{"cli", "--cli"},
		{"model", "--model"},
		{"space", "--space"},
		{"conv", "--conv"},
		{"note", "--note"},
		{"request_id", "--request-id"},
	}
	for _, p := range pairs {
		if v := argStr(args, p[0]); v != "" {
			out = append(out, p[1], v)
		}
	}
	if argBool(args, "dry_run") {
		out = append(out, "--dry-run")
	}
	return out
}

func buildHandoffCLIArgs(args map[string]any) []string {
	var out []string
	wk := argStr(args, "worker_key")
	if wk == "" {
		wk = argStr(args, "from_address")
	}
	if wk != "" {
		out = append(out, wk)
	}
	if to := argStr(args, "to"); to != "" {
		out = append(out, "--to", to)
	} else if toCli := argStr(args, "to_cli"); toCli != "" {
		out = append(out, "--to", toCli)
	}
	pairs := [][2]string{
		{"from", "--from"},
		{"conv", "--conv"},
		{"user_message", "--user-message"},
		{"delivery", "--delivery"},
		{"verdict", "--verdict"},
		{"model", "--model"},
		{"space", "--space"},
		{"out", "--out"},
		{"request_id", "--request-id"},
	}
	for _, p := range pairs {
		if v := argStr(args, p[0]); v != "" {
			out = append(out, p[1], v)
		}
	}
	if argBool(args, "dry_run") {
		out = append(out, "--dry-run")
	}
	return out
}

func runMCP(rest []string) int {
	if len(rest) > 0 && isHelpFlag(rest[0]) {
		fmt.Println("Usage: james-herdr mcp\n\nStarts the stdio JSON-RPC 2.0 MCP server exposing herdr_* tools (context, delegate, workers, merge, send, resume, handoff, batch).")
		return 0
	}
	srv := NewMCPServer(os.Stdin, os.Stdout)
	if err := srv.Serve(context.Background()); err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		return 1
	}
	return 0
}
