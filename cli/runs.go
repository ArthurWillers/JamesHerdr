package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	currentRunsVersion = 1

	runStatusRunning    = "running"
	runStatusNeedsInput = "needs_input"
	runStatusDone       = "done"
	runStatusFailed     = "failed"
	runStatusCancelled  = "cancelled"

	taskStatusPending    = "pending"
	taskStatusReady      = "ready"
	taskStatusRunning    = "running"
	taskStatusNeedsInput = "needs_input"
	taskStatusDone       = "done"
	taskStatusFailed     = "failed"
	taskStatusBlocked    = "blocked"

	runsUsage = "Usage: james-herdr runs <create|list|show|task|cancel|reconcile|dispatch|harvest|scoreboard> [args...]"
)

type RunTask struct {
	ID               string   `json:"id"`
	Title            string   `json:"title"`
	Prompt           string   `json:"prompt,omitempty"`
	Role             string   `json:"role,omitempty"`
	DependsOn        []string `json:"dependsOn,omitempty"`
	Status           string   `json:"status"`
	BlockedReason    string   `json:"blockedReason,omitempty"`
	WorkerKey        string   `json:"workerKey,omitempty"`
	Address          string   `json:"address,omitempty"`
	SpaceID          string   `json:"spaceId,omitempty"`
	PID              int      `json:"pid,omitempty"`
	Branch           string   `json:"branch,omitempty"`
	WorktreePath     string   `json:"worktreePath,omitempty"`
	Summary          string   `json:"summary,omitempty"`
	FilesTouched     []string `json:"filesTouched,omitempty"`
	TestsRan         string   `json:"testsRan,omitempty"`
	TestsPassed      *bool    `json:"testsPassed,omitempty"`
	Harvested        bool     `json:"harvested,omitempty"`
	HarvestCommit    string   `json:"harvestCommit,omitempty"`
	HarvestStrategy  string   `json:"harvestStrategy,omitempty"`
	Question         string   `json:"question,omitempty"`
	QuestionContext  string   `json:"questionContext,omitempty"`
	Answer           string   `json:"answer,omitempty"`
	EscalationReason string   `json:"escalationReason,omitempty"`
	EscalationTried  string   `json:"escalationTried,omitempty"`
	TimeoutSec       int      `json:"timeoutSec,omitempty"`
	StartedAt        int64    `json:"startedAt,omitempty"`
	LastEventAt      int64    `json:"lastEventAt,omitempty"`
	UpdatedAt        int64    `json:"updatedAt,omitempty"`
	FinishedAt       int64    `json:"finishedAt,omitempty"`
}

type RunRecord struct {
	ID         string    `json:"id"`
	ProjectID  string    `json:"projectId,omitempty"`
	RepoRoot   string    `json:"repoRoot,omitempty"`
	BaseBranch string    `json:"baseBranch,omitempty"`
	Objective  string    `json:"objective"`
	Status     string    `json:"status"`
	CreatedBy  string    `json:"createdBy"` // arthur | lead
	TimeoutSec int       `json:"timeoutSec,omitempty"`
	Tasks      []RunTask `json:"tasks"`
	CreatedAt  int64     `json:"createdAt"`
	UpdatedAt  int64     `json:"updatedAt"`
	FinishedAt int64     `json:"finishedAt,omitempty"`
}

type RunsDoc struct {
	Version int         `json:"version"`
	Runs    []RunRecord `json:"runs"`
}

// RunTransition records a state transition emitted during recomputation.
type RunTransition struct {
	Kind    string // task_pronta | task_falhou | run_concluida
	RunID   string
	TaskID  string
	Summary string
	Detail  string
	Data    map[string]any
}

type ReconciledRunTask struct {
	RunID      string `json:"runId"`
	TaskID     string `json:"taskId"`
	WorkerKey  string `json:"workerKey,omitempty"`
	Address    string `json:"address,omitempty"`
	PrevStatus string `json:"prevStatus"`
	NewStatus  string `json:"newStatus"`
	Reason     string `json:"reason"`
}

// runTransitionHook is wired by events.go (Item 3) to emit append-only events.
var runTransitionHook func(run RunRecord, task *RunTask, eventType, summary, detail string, data map[string]any)

func emitRunHook(run RunRecord, task *RunTask, eventType, summary, detail string, data map[string]any) {
	if runTransitionHook != nil {
		runTransitionHook(run, task, eventType, summary, detail, data)
	}
}

func runsFile() string {
	return filepath.Join(dataDir(), "runs.json")
}

func newShortRunID() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("run_%x", time.Now().UnixNano()&0xffffffff)
	}
	return "run_" + hex.EncodeToString(b[:])
}

func loadRunsUnlocked() RunsDoc {
	ensureDirs()
	raw, err := os.ReadFile(runsFile())
	if err != nil {
		return RunsDoc{Version: currentRunsVersion, Runs: []RunRecord{}}
	}
	var doc RunsDoc
	if err := json.Unmarshal(raw, &doc); err != nil || doc.Version < 0 {
		return RunsDoc{Version: currentRunsVersion, Runs: []RunRecord{}}
	}
	if doc.Version == 0 {
		doc.Version = currentRunsVersion
	}
	if doc.Runs == nil {
		doc.Runs = []RunRecord{}
	}
	return doc
}

func loadRuns() RunsDoc {
	var doc RunsDoc
	_ = withFileLock(runsFile()+".lock", func() error {
		doc = loadRunsUnlocked()
		return nil
	})
	if doc.Runs == nil {
		doc.Runs = []RunRecord{}
	}
	return doc
}

func saveRunsUnlocked(doc RunsDoc) error {
	ensureDirs()
	if doc.Version < currentRunsVersion {
		doc.Version = currentRunsVersion
	}
	if doc.Runs == nil {
		doc.Runs = []RunRecord{}
	}
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomicMode(runsFile(), append(b, '\n'), 0o600)
}

func normalizeTaskStatus(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "pending", "pendente":
		return taskStatusPending
	case "ready", "pronta":
		return taskStatusReady
	case "running", "rodando", "in_progress", "working", "active":
		return taskStatusRunning
	case "needs_input", "esperando-input", "esperando_input", "waiting_input":
		return taskStatusNeedsInput
	case "done", "concluida", "concluída", "completed", "merged":
		return taskStatusDone
	case "failed", "falhou", "error":
		return taskStatusFailed
	case "blocked", "bloqueada":
		return taskStatusBlocked
	default:
		return ""
	}
}

func normalizeRunCreator(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "lead":
		return "lead"
	default:
		return "arthur"
	}
}

// ValidateRunTasksDAG validates 1+ tasks: unique non-empty IDs, valid dependsOn, no cycles.
func ValidateRunTasksDAG(tasks []RunTask) error {
	if len(tasks) == 0 {
		return &DAGValidationError{Code: "empty_tasks", Message: "A run must contain at least 1 task."}
	}
	byID := make(map[string]RunTask, len(tasks))
	order := make([]string, 0, len(tasks))
	for _, t := range tasks {
		id := strings.TrimSpace(t.ID)
		if id == "" {
			return &DAGValidationError{Code: "invalid_task_id", Message: "Every task must have a non-empty id."}
		}
		if _, dup := byID[id]; dup {
			return &DAGValidationError{Code: "duplicate_task_id", TaskID: id, Message: fmt.Sprintf("Duplicate task id %q.", id)}
		}
		byID[id] = t
		order = append(order, id)
	}
	for _, id := range order {
		for _, depRaw := range byID[id].DependsOn {
			dep := strings.TrimSpace(depRaw)
			if dep == "" {
				continue
			}
			if dep == id {
				return &DAGValidationError{
					Code:      "dag_cycle",
					TaskID:    id,
					CyclePath: []string{id, id},
					Message:   fmt.Sprintf("Self-dependency cycle on task %q.", id),
				}
			}
			if _, ok := byID[dep]; !ok {
				return &DAGValidationError{
					Code:    "unknown_dependency",
					TaskID:  id,
					Message: fmt.Sprintf("Task %q depends on unknown task %q.", id, dep),
				}
			}
		}
	}
	color := make(map[string]int, len(tasks))
	stack := make([]string, 0, len(tasks))
	stackIdx := make(map[string]int, len(tasks))
	var dfs func(u string) *DAGValidationError
	dfs = func(u string) *DAGValidationError {
		color[u] = 1
		stackIdx[u] = len(stack)
		stack = append(stack, u)
		for _, depRaw := range byID[u].DependsOn {
			v := strings.TrimSpace(depRaw)
			if v == "" {
				continue
			}
			if color[v] == 1 {
				cycle := append([]string{}, stack[stackIdx[v]:]...)
				cycle = append(cycle, v)
				return &DAGValidationError{
					Code:      "dag_cycle",
					TaskID:    u,
					CyclePath: cycle,
					Message:   fmt.Sprintf("Cycle in task dependencies: %s", strings.Join(cycle, " -> ")),
				}
			}
			if color[v] == 0 {
				if err := dfs(v); err != nil {
					return err
				}
			}
		}
		stack = stack[:len(stack)-1]
		delete(stackIdx, u)
		color[u] = 2
		return nil
	}
	for _, id := range order {
		if color[id] == 0 {
			if err := dfs(id); err != nil {
				return err
			}
		}
	}
	return nil
}

// recomputeRunState updates task readiness/blocking from dependencies and derives run status.
func recomputeRunState(run *RunRecord, now int64) []RunTransition {
	var transitions []RunTransition
	if now <= 0 {
		now = time.Now().UnixMilli()
	}
	if run.Status == runStatusCancelled {
		return transitions
	}

	idxByID := make(map[string]int, len(run.Tasks))
	for i := range run.Tasks {
		idxByID[run.Tasks[i].ID] = i
	}

	// Fixed-point pass so blocked propagates transitively down the DAG.
	for {
		changed := false
		for i := range run.Tasks {
			t := &run.Tasks[i]
			if t.Status != taskStatusPending && t.Status != taskStatusReady {
				continue
			}
			allDone := true
			failedDep := ""
			failedDepStatus := ""
			for _, depID := range t.DependsOn {
				depIdx, ok := idxByID[depID]
				if !ok {
					continue
				}
				depStatus := run.Tasks[depIdx].Status
				if depStatus == taskStatusFailed || depStatus == taskStatusBlocked {
					failedDep = depID
					failedDepStatus = depStatus
					allDone = false
					break
				}
				if depStatus != taskStatusDone {
					allDone = false
				}
			}
			if failedDep != "" {
				t.Status = taskStatusBlocked
				t.BlockedReason = fmt.Sprintf("dependency %s %s", failedDep, failedDepStatus)
				t.UpdatedAt = now
				t.FinishedAt = now
				changed = true
				continue
			}
			if t.Status == taskStatusPending && allDone {
				t.Status = taskStatusReady
				t.UpdatedAt = now
				changed = true
				transitions = append(transitions, RunTransition{
					Kind:    "task_pronta",
					RunID:   run.ID,
					TaskID:  t.ID,
					Summary: fmt.Sprintf("Task %s is ready: %s", t.ID, t.Title),
				})
			}
		}
		if !changed {
			break
		}
	}

	prevRunStatus := run.Status
	hasNeedsInput := false
	hasActive := false
	allDone := len(run.Tasks) > 0
	for _, t := range run.Tasks {
		switch t.Status {
		case taskStatusNeedsInput:
			hasNeedsInput = true
			allDone = false
		case taskStatusRunning, taskStatusReady, taskStatusPending:
			hasActive = true
			allDone = false
		case taskStatusDone:
		default:
			allDone = false
		}
	}

	switch {
	case hasNeedsInput:
		run.Status = runStatusNeedsInput
	case hasActive:
		run.Status = runStatusRunning
	case allDone:
		run.Status = runStatusDone
		if run.FinishedAt == 0 {
			run.FinishedAt = now
		}
	default:
		run.Status = runStatusFailed
		if run.FinishedAt == 0 {
			run.FinishedAt = now
		}
	}
	run.UpdatedAt = now

	if (run.Status == runStatusDone || run.Status == runStatusFailed) &&
		prevRunStatus != runStatusDone && prevRunStatus != runStatusFailed {
		sb := computeRunScoreboard(*run)
		transitions = append(transitions, RunTransition{
			Kind:    "run_concluida",
			RunID:   run.ID,
			Summary: fmt.Sprintf("Run %s %s (%d done, %d failed, %d blocked)", run.ID, run.Status, sb.Done, sb.Failed, sb.Blocked),
			Data: map[string]any{
				"status":      run.Status,
				"done":        sb.Done,
				"failed":      sb.Failed,
				"blocked":     sb.Blocked,
				"harvested":   sb.Harvested,
				"unharvested": sb.Unharvested,
				"elapsedMs":   sb.ElapsedMs,
			},
		})
	}
	return transitions
}

type RunScoreboard struct {
	RunID       string   `json:"runId"`
	Objective   string   `json:"objective"`
	Status      string   `json:"status"`
	Total       int      `json:"total"`
	Done        int      `json:"done"`
	Failed      int      `json:"failed"`
	Blocked     int      `json:"blocked"`
	Running     int      `json:"running"`
	NeedsInput  int      `json:"needsInput"`
	Ready       int      `json:"ready"`
	Pending     int      `json:"pending"`
	Harvested   []string `json:"harvested"`
	Unharvested []string `json:"unharvested"`
	ElapsedMs   int64    `json:"elapsedMs"`
}

func computeRunScoreboard(run RunRecord) RunScoreboard {
	sb := RunScoreboard{
		RunID:       run.ID,
		Objective:   run.Objective,
		Status:      run.Status,
		Total:       len(run.Tasks),
		Harvested:   []string{},
		Unharvested: []string{},
	}
	end := run.FinishedAt
	if end == 0 {
		end = time.Now().UnixMilli()
	}
	if run.CreatedAt > 0 && end >= run.CreatedAt {
		sb.ElapsedMs = end - run.CreatedAt
	}
	for _, t := range run.Tasks {
		switch t.Status {
		case taskStatusDone:
			sb.Done++
			if t.Harvested {
				sb.Harvested = append(sb.Harvested, t.ID)
			} else if t.WorktreePath != "" || t.Branch != "" {
				sb.Unharvested = append(sb.Unharvested, t.ID)
			}
		case taskStatusFailed:
			sb.Failed++
		case taskStatusBlocked:
			sb.Blocked++
		case taskStatusRunning:
			sb.Running++
		case taskStatusNeedsInput:
			sb.NeedsInput++
		case taskStatusReady:
			sb.Ready++
		case taskStatusPending:
			sb.Pending++
		}
	}
	return sb
}

func findRunIdx(doc RunsDoc, id string) int {
	id = strings.TrimSpace(id)
	for i := range doc.Runs {
		if doc.Runs[i].ID == id {
			return i
		}
	}
	return -1
}

func findTaskIdx(run *RunRecord, taskID string) int {
	taskID = strings.TrimSpace(taskID)
	for i := range run.Tasks {
		if run.Tasks[i].ID == taskID {
			return i
		}
	}
	return -1
}

func emitTransitions(run RunRecord, transitions []RunTransition) {
	for _, tr := range transitions {
		var taskPtr *RunTask
		if tr.TaskID != "" {
			if idx := findTaskIdx(&run, tr.TaskID); idx >= 0 {
				t := run.Tasks[idx]
				taskPtr = &t
			}
		}
		emitRunHook(run, taskPtr, tr.Kind, tr.Summary, tr.Detail, tr.Data)
	}
}

func createRunRecord(objective, projectID, repoRoot, baseBranch, createdBy string, timeoutSec int, tasks []RunTask) (RunRecord, error) {
	objective = strings.TrimSpace(objective)
	if objective == "" {
		return RunRecord{}, fmt.Errorf("objective is required")
	}
	now := time.Now().UnixMilli()
	cleanTasks := make([]RunTask, 0, len(tasks))
	for i, t := range tasks {
		id := strings.TrimSpace(t.ID)
		if id == "" {
			id = fmt.Sprintf("t%d", i+1)
		}
		title := strings.TrimSpace(t.Title)
		if title == "" {
			title = id
		}
		role := strings.TrimSpace(t.Role)
		if role == "" {
			role = "implementer"
		}
		deps := make([]string, 0, len(t.DependsOn))
		for _, d := range t.DependsOn {
			if s := strings.TrimSpace(d); s != "" {
				deps = append(deps, s)
			}
		}
		cleanTasks = append(cleanTasks, RunTask{
			ID:         id,
			Title:      title,
			Prompt:     strings.TrimSpace(t.Prompt),
			Role:       role,
			DependsOn:  deps,
			Status:     taskStatusPending,
			TimeoutSec: t.TimeoutSec,
			UpdatedAt:  now,
		})
	}
	if err := ValidateRunTasksDAG(cleanTasks); err != nil {
		return RunRecord{}, err
	}

	if strings.TrimSpace(baseBranch) == "" && strings.TrimSpace(repoRoot) != "" {
		if b := gitCurrentBranch(repoRoot); b != "" {
			baseBranch = b
		}
	}

	run := RunRecord{
		ID:         newShortRunID(),
		ProjectID:  strings.TrimSpace(projectID),
		RepoRoot:   strings.TrimSpace(repoRoot),
		BaseBranch: strings.TrimSpace(baseBranch),
		Objective:  objective,
		Status:     runStatusRunning,
		CreatedBy:  normalizeRunCreator(createdBy),
		TimeoutSec: timeoutSec,
		Tasks:      cleanTasks,
		CreatedAt:  now,
		UpdatedAt:  now,
	}

	var transitions []RunTransition
	err := withFileLock(runsFile()+".lock", func() error {
		doc := loadRunsUnlocked()
		transitions = recomputeRunState(&run, now)
		doc.Runs = append(doc.Runs, run)
		return saveRunsUnlocked(doc)
	})
	if err != nil {
		return RunRecord{}, err
	}

	emitRunHook(run, nil, "run_criada", fmt.Sprintf("Run %s created: %s", run.ID, run.Objective), "", map[string]any{
		"createdBy": run.CreatedBy,
		"taskCount": len(run.Tasks),
	})
	emitTransitions(run, transitions)
	return run, nil
}

// reconcileRunsLogic verifies running tasks against live hc terminals, PIDs, and workers.json.
// Never resurrects dead tasks; marks them failed and cascades blocked to dependents.
func reconcileRunsLogic(projectID, runID string, dryRun bool) ([]ReconciledRunTask, error) {
	liveAddrs, hcOK := hcListLiveAddresses()
	wdoc := loadWorkers()
	workerStatus := make(map[string]string, len(wdoc.Workers))
	for _, w := range wdoc.Workers {
		workerStatus[w.WorkerKey] = strings.ToLower(strings.TrimSpace(w.WorkerStatus))
	}

	var reconciled []ReconciledRunTask
	type postEmit struct {
		run         RunRecord
		task        RunTask
		reason      string
		transitions []RunTransition
	}
	var emits []postEmit
	now := time.Now().UnixMilli()

	err := withFileLock(runsFile()+".lock", func() error {
		doc := loadRunsUnlocked()
		dirty := false
		for i := range doc.Runs {
			r := &doc.Runs[i]
			if projectID != "" && r.ProjectID != projectID {
				continue
			}
			if runID != "" && r.ID != runID {
				continue
			}
			if r.Status == runStatusDone || r.Status == runStatusFailed || r.Status == runStatusCancelled {
				continue
			}
			runDirty := false
			for j := range r.Tasks {
				t := &r.Tasks[j]
				if t.Status != taskStatusRunning {
					continue
				}
				reason := ""
				if t.PID > 0 && !isPIDAliveFunc(t.PID) {
					reason = fmt.Sprintf("worker_pid_dead:%d", t.PID)
				} else if hcOK && strings.TrimSpace(t.Address) != "" && !liveAddrs[strings.TrimSpace(t.Address)] {
					reason = "worker_terminal_gone:" + t.Address
				} else if t.WorkerKey != "" {
					if ws, ok := workerStatus[t.WorkerKey]; ok && (ws == "interrupted" || ws == "failed") {
						reason = "worker_" + ws + ":" + t.WorkerKey
					}
				}
				if reason == "" {
					continue
				}
				reconciled = append(reconciled, ReconciledRunTask{
					RunID:      r.ID,
					TaskID:     t.ID,
					WorkerKey:  t.WorkerKey,
					Address:    t.Address,
					PrevStatus: t.Status,
					NewStatus:  taskStatusFailed,
					Reason:     reason,
				})
				t.Status = taskStatusFailed
				t.BlockedReason = reason
				t.UpdatedAt = now
				t.FinishedAt = now
				runDirty = true
				dirty = true
				if !dryRun {
					emits = append(emits, postEmit{run: *r, task: *t, reason: reason})
				}
			}
			if runDirty {
				trs := recomputeRunState(r, now)
				if !dryRun && len(emits) > 0 {
					emits[len(emits)-1].run = *r
					emits[len(emits)-1].transitions = trs
				}
			}
		}
		if dirty && !dryRun {
			return saveRunsUnlocked(doc)
		}
		return nil
	})
	if err != nil {
		return reconciled, err
	}

	if !dryRun {
		for _, em := range emits {
			t := em.task
			emitRunHook(em.run, &t, "task_falhou", fmt.Sprintf("Task %s failed after reconcile (%s)", t.ID, em.reason), em.reason, nil)
			emitTransitions(em.run, em.transitions)
		}
	}
	return reconciled, nil
}

func parseTasksInput(raw string) ([]RunTask, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, fmt.Errorf("--tasks is required (JSON array or path to JSON file)")
	}
	var data []byte
	if strings.HasPrefix(raw, "[") || strings.HasPrefix(raw, "{") {
		data = []byte(raw)
	} else {
		b, err := os.ReadFile(raw)
		if err != nil {
			return nil, fmt.Errorf("read tasks file %s: %w", raw, err)
		}
		data = b
	}
	var tasks []RunTask
	if err := json.Unmarshal(data, &tasks); err == nil {
		return tasks, nil
	}
	var wrapper struct {
		Tasks []RunTask `json:"tasks"`
	}
	if err := json.Unmarshal(data, &wrapper); err == nil && len(wrapper.Tasks) > 0 {
		return wrapper.Tasks, nil
	}
	return nil, fmt.Errorf("invalid --tasks JSON: expected array of tasks or {\"tasks\":[...]}")
}

func runRuns(rest []string) int {
	if len(rest) == 0 || rest[0] == "-h" || rest[0] == "--help" {
		return outOK(map[string]string{"usage": runsUsage}, runsUsage)
	}
	sub := rest[0]
	args := rest[1:]
	switch sub {
	case "create":
		return runRunsCreate(args)
	case "list", "ls":
		return runRunsList(args)
	case "show", "get":
		return runRunsShow(args)
	case "task", "update":
		return runRunsTaskUpdate(args)
	case "cancel":
		return runRunsCancel(args)
	case "reconcile":
		return runRunsReconcile(args)
	case "dispatch":
		return runRunsDispatch(args)
	case "harvest":
		return runRunsHarvest(args)
	case "scoreboard":
		return runRunsScoreboard(args)
	default:
		return outErr("usage", fmt.Sprintf("Unknown runs subcommand %q. %s", sub, runsUsage))
	}
}

func runRunsCreate(args []string) int {
	var objective, projectID, repoRoot, baseBranch, createdBy, tasksRaw string
	var timeoutSec int
	for i := 0; i < len(args); i++ {
		tok := args[i]
		val := func() (string, bool) {
			if eq := strings.IndexByte(tok, '='); eq > 0 {
				return tok[eq+1:], true
			}
			if i+1 < len(args) {
				i++
				return args[i], true
			}
			return "", false
		}
		name := tok
		if eq := strings.IndexByte(tok, '='); eq > 0 {
			name = tok[:eq]
		}
		switch name {
		case "--objective", "-o":
			v, ok := val()
			if !ok {
				return outErr("usage", "Missing value for --objective")
			}
			objective = v
		case "--project", "-p":
			v, ok := val()
			if !ok {
				return outErr("usage", "Missing value for --project")
			}
			projectID = v
		case "--repo", "--folder":
			v, ok := val()
			if !ok {
				return outErr("usage", "Missing value for --repo")
			}
			repoRoot = v
		case "--base":
			v, ok := val()
			if !ok {
				return outErr("usage", "Missing value for --base")
			}
			baseBranch = v
		case "--by", "--created-by":
			v, ok := val()
			if !ok {
				return outErr("usage", "Missing value for --by")
			}
			createdBy = v
		case "--tasks", "-t":
			v, ok := val()
			if !ok {
				return outErr("usage", "Missing value for --tasks")
			}
			tasksRaw = v
		case "--timeout":
			v, ok := val()
			if !ok {
				return outErr("usage", "Missing value for --timeout")
			}
			n, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil || n < 0 {
				return outErr("usage", "Invalid --timeout seconds")
			}
			timeoutSec = n
		default:
			if isFlagToken(tok) {
				return unknownFlagErr("runs create", tok)
			}
			if objective == "" {
				objective = tok
			}
		}
	}

	tasks, err := parseTasksInput(tasksRaw)
	if err != nil {
		return outErr("usage", err.Error())
	}
	if repoRoot != "" {
		if root, err := resolveGitRoot(repoRoot); err == nil {
			repoRoot = root
		}
	}
	run, err := createRunRecord(objective, projectID, repoRoot, baseBranch, createdBy, timeoutSec, tasks)
	if err != nil {
		return outErr("invalid_run", err.Error())
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("Run %s [%s] (%s)\n", run.ID, run.Status, run.Objective))
	for _, t := range run.Tasks {
		deps := ""
		if len(t.DependsOn) > 0 {
			deps = " <- " + strings.Join(t.DependsOn, ",")
		}
		b.WriteString(fmt.Sprintf("  - %s [%s]: %s%s\n", t.ID, t.Status, t.Title, deps))
	}
	return outOK(run, b.String())
}

func runRunsList(args []string) int {
	var projectID, statusFilter string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--project", "-p":
			if i+1 < len(args) {
				i++
				projectID = strings.TrimSpace(args[i])
			}
		case "--status", "-s":
			if i+1 < len(args) {
				i++
				statusFilter = strings.ToLower(strings.TrimSpace(args[i]))
			}
		}
	}
	doc := loadRuns()
	out := make([]RunRecord, 0, len(doc.Runs))
	for _, r := range doc.Runs {
		if projectID != "" && r.ProjectID != projectID {
			continue
		}
		if statusFilter != "" && r.Status != statusFilter {
			continue
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	var b strings.Builder
	for _, r := range out {
		sb := computeRunScoreboard(r)
		b.WriteString(fmt.Sprintf("%s  %-11s  %d/%d done  %s\n", r.ID, r.Status, sb.Done, sb.Total, r.Objective))
	}
	if len(out) == 0 {
		b.WriteString("No runs.\n")
	}
	return outOK(map[string]any{"runs": out, "count": len(out)}, b.String())
}

func runRunsShow(args []string) int {
	if len(args) == 0 {
		return outErr("usage", "Usage: james-herdr runs show <run-id>")
	}
	doc := loadRuns()
	idx := findRunIdx(doc, args[0])
	if idx < 0 {
		return outErr("not_found", fmt.Sprintf("Run %q not found.", args[0]))
	}
	r := doc.Runs[idx]
	sb := computeRunScoreboard(r)
	var b strings.Builder
	b.WriteString(fmt.Sprintf("Run %s [%s] by %s — %s\n", r.ID, r.Status, r.CreatedBy, r.Objective))
	for _, t := range r.Tasks {
		extra := ""
		if t.WorkerKey != "" {
			extra += " worker=" + t.WorkerKey
		}
		if t.BlockedReason != "" {
			extra += " reason=" + t.BlockedReason
		}
		if t.Summary != "" {
			extra += " summary=" + t.Summary
		}
		b.WriteString(fmt.Sprintf("  - %s [%s] %s%s\n", t.ID, t.Status, t.Title, extra))
	}
	return outOK(map[string]any{"run": r, "scoreboard": sb}, b.String())
}

func runRunsTaskUpdate(args []string) int {
	if len(args) < 2 {
		return outErr("usage", "Usage: james-herdr runs task <run-id> <task-id> --status <status> [--worker K] [--address A] [--pid N] [--branch B] [--worktree P] [--summary S] [--reason R]")
	}
	runID := strings.TrimSpace(args[0])
	taskID := strings.TrimSpace(args[1])
	var statusRaw, workerKey, address, branch, worktree, summary, reason string
	var pid int
	for i := 2; i < len(args); i++ {
		tok := args[i]
		next := func() (string, bool) {
			if eq := strings.IndexByte(tok, '='); eq > 0 {
				return tok[eq+1:], true
			}
			if i+1 < len(args) {
				i++
				return args[i], true
			}
			return "", false
		}
		name := tok
		if eq := strings.IndexByte(tok, '='); eq > 0 {
			name = tok[:eq]
		}
		switch name {
		case "--status":
			v, _ := next()
			statusRaw = v
		case "--worker":
			v, _ := next()
			workerKey = v
		case "--address":
			v, _ := next()
			address = v
		case "--pid":
			v, _ := next()
			pid, _ = strconv.Atoi(strings.TrimSpace(v))
		case "--branch":
			v, _ := next()
			branch = v
		case "--worktree":
			v, _ := next()
			worktree = v
		case "--summary":
			v, _ := next()
			summary = v
		case "--reason":
			v, _ := next()
			reason = v
		default:
			if isFlagToken(tok) {
				return unknownFlagErr("runs task", tok)
			}
		}
	}

	var updatedRun RunRecord
	var updatedTask RunTask
	var transitions []RunTransition
	var explicitEvent string
	now := time.Now().UnixMilli()

	err := withFileLock(runsFile()+".lock", func() error {
		doc := loadRunsUnlocked()
		rIdx := findRunIdx(doc, runID)
		if rIdx < 0 {
			return fmt.Errorf("run %q not found", runID)
		}
		r := &doc.Runs[rIdx]
		tIdx := findTaskIdx(r, taskID)
		if tIdx < 0 {
			return fmt.Errorf("task %q not found in run %q", taskID, runID)
		}
		t := &r.Tasks[tIdx]
		if statusRaw != "" {
			st := normalizeTaskStatus(statusRaw)
			if st == "" {
				return fmt.Errorf("invalid task status %q", statusRaw)
			}
			t.Status = st
			if st == taskStatusRunning && t.StartedAt == 0 {
				t.StartedAt = now
				explicitEvent = "worker_iniciado"
			} else if st == taskStatusDone {
				t.FinishedAt = now
				explicitEvent = "worker_done"
			} else if st == taskStatusFailed {
				t.FinishedAt = now
				explicitEvent = "task_falhou"
			}
		}
		if workerKey != "" {
			t.WorkerKey = workerKey
		}
		if address != "" {
			t.Address = address
		}
		if pid > 0 {
			t.PID = pid
		}
		if branch != "" {
			t.Branch = branch
		}
		if worktree != "" {
			t.WorktreePath = worktree
		}
		if summary != "" {
			t.Summary = summary
		}
		if reason != "" {
			t.BlockedReason = reason
		}
		t.LastEventAt = now
		t.UpdatedAt = now
		transitions = recomputeRunState(r, now)
		updatedRun = *r
		updatedTask = *t
		return saveRunsUnlocked(doc)
	})
	if err != nil {
		return outErr("update_failed", err.Error())
	}

	if explicitEvent != "" {
		msg := summary
		if msg == "" {
			msg = fmt.Sprintf("Task %s -> %s", updatedTask.ID, updatedTask.Status)
		}
		emitRunHook(updatedRun, &updatedTask, explicitEvent, msg, reason, nil)
	}
	emitTransitions(updatedRun, transitions)
	return outOK(map[string]any{"run": updatedRun, "task": updatedTask},
		fmt.Sprintf("%s/%s -> %s (run=%s)\n", updatedRun.ID, updatedTask.ID, updatedTask.Status, updatedRun.Status))
}

func runRunsCancel(args []string) int {
	if len(args) == 0 {
		return outErr("usage", "Usage: james-herdr runs cancel <run-id>")
	}
	runID := strings.TrimSpace(args[0])
	now := time.Now().UnixMilli()
	var updated RunRecord
	var workerKeys []string
	err := withFileLock(runsFile()+".lock", func() error {
		doc := loadRunsUnlocked()
		idx := findRunIdx(doc, runID)
		if idx < 0 {
			return fmt.Errorf("run %q not found", runID)
		}
		doc.Runs[idx].Status = runStatusCancelled
		doc.Runs[idx].UpdatedAt = now
		doc.Runs[idx].FinishedAt = now
		for j := range doc.Runs[idx].Tasks {
			t := &doc.Runs[idx].Tasks[j]
			switch t.Status {
			case taskStatusPending, taskStatusReady, taskStatusRunning, taskStatusNeedsInput:
				t.Status = taskStatusFailed
				if strings.TrimSpace(t.BlockedReason) == "" {
					t.BlockedReason = "run_cancelled"
				}
				t.LastEventAt = now
				t.UpdatedAt = now
			}
			if wk := strings.TrimSpace(t.WorkerKey); wk != "" {
				workerKeys = append(workerKeys, wk)
			}
		}
		updated = doc.Runs[idx]
		return saveRunsUnlocked(doc)
	})
	if err != nil {
		return outErr("cancel_failed", err.Error())
	}
	if len(workerKeys) > 0 {
		_ = withFileLock(workersFile()+".lock", func() error {
			wdoc := loadWorkersUnlocked()
			dirty := false
			wkSet := make(map[string]bool, len(workerKeys))
			for _, wk := range workerKeys {
				wkSet[wk] = true
			}
			for i := range wdoc.Workers {
				if wkSet[wdoc.Workers[i].WorkerKey] && isActiveWorkerStatus(wdoc.Workers[i].WorkerStatus) {
					wdoc.Workers[i].WorkerStatus = "discarded"
					wdoc.Workers[i].UpdatedAt = now
					dirty = true
				}
			}
			if !dirty {
				return nil
			}
			return saveWorkersUnlocked(wdoc)
		})
	}
	emitRunHook(updated, nil, "run_concluida", fmt.Sprintf("Run %s cancelled", updated.ID), "", map[string]any{"status": runStatusCancelled})
	return outOK(updated, fmt.Sprintf("Run %s cancelled.\n", updated.ID))
}

func runRunsReconcile(args []string) int {
	var runID, projectID string
	var dryRun bool
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--run":
			if i+1 < len(args) {
				i++
				runID = strings.TrimSpace(args[i])
			}
		case "--project", "-p":
			if i+1 < len(args) {
				i++
				projectID = strings.TrimSpace(args[i])
			}
		case "--dry-run":
			dryRun = true
		}
	}
	reconciled, err := reconcileRunsLogic(projectID, runID, dryRun)
	if err != nil {
		return outErr("reconcile_failed", err.Error())
	}
	return outOK(map[string]any{"reconciled": reconciled, "count": len(reconciled), "dryRun": dryRun},
		fmt.Sprintf("Reconciled %d run task(s) (dryRun=%v).\n", len(reconciled), dryRun))
}

func runRunsScoreboard(args []string) int {
	if len(args) == 0 {
		return outErr("usage", "Usage: james-herdr runs scoreboard <run-id>")
	}
	doc := loadRuns()
	idx := findRunIdx(doc, args[0])
	if idx < 0 {
		return outErr("not_found", fmt.Sprintf("Run %q not found.", args[0]))
	}
	sb := computeRunScoreboard(doc.Runs[idx])
	human := fmt.Sprintf("Run %s [%s] — ok:%d fail:%d blocked:%d running:%d needs_input:%d | elapsed:%ds | harvested:%d unharvested:%d\n",
		sb.RunID, sb.Status, sb.Done, sb.Failed, sb.Blocked, sb.Running, sb.NeedsInput, sb.ElapsedMs/1000, len(sb.Harvested), len(sb.Unharvested))
	return outOK(sb, human)
}
