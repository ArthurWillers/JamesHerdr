package main

import (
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
	currentLeadLedgerVersion = 1
	currentLeadTasksVersion  = 1

	minDAGSubtasks = 2
	maxDAGSubtasks = 7

	// Deterministic circuit breaker defaults (M10).
	defaultMaxSameErrorCount = 3
	defaultMaxWorkerRetries  = 2
	defaultMaxWorkerRuntime  = 60 * time.Minute
	defaultWorkerStuckAfter  = 15 * time.Minute
	defaultMaxLeadRuntime    = 90 * time.Minute
	defaultLeadStuckAfter    = 5 * time.Minute
	defaultMaxParallelActive = 4
	defaultCheckpointCtxPct  = 60
	defaultCheckpointCompact = 2

	leadUsage = "Usage: james-herdr lead <init|status|tasks|record-error|checkpoint|check> [args...] (DAG shortcut over unified delegation)"
)

type BreakerConfig struct {
	MaxSameErrorCount int           `json:"maxSameErrorCount"`
	MaxWorkerRetries  int           `json:"maxWorkerRetries"`
	MaxWorkerRuntime  time.Duration `json:"maxWorkerRuntime"`
	WorkerStuckAfter  time.Duration `json:"workerStuckAfter"`
	MaxLeadRuntime    time.Duration `json:"maxLeadRuntime"`
	LeadStuckAfter    time.Duration `json:"leadStuckAfter"`
	MaxParallelActive int           `json:"maxParallelActive"`
	CheckpointCtxPct  int           `json:"checkpointCtxPct"`
	CheckpointCompact int           `json:"checkpointCompact"`
}

func defaultBreakerConfig() BreakerConfig {
	return BreakerConfig{
		MaxSameErrorCount: defaultMaxSameErrorCount,
		MaxWorkerRetries:  defaultMaxWorkerRetries,
		MaxWorkerRuntime:  defaultMaxWorkerRuntime,
		WorkerStuckAfter:  defaultWorkerStuckAfter,
		MaxLeadRuntime:    defaultMaxLeadRuntime,
		LeadStuckAfter:    defaultLeadStuckAfter,
		MaxParallelActive: defaultMaxParallelActive,
		CheckpointCtxPct:  defaultCheckpointCtxPct,
		CheckpointCompact: defaultCheckpointCompact,
	}
}

func breakerConfigForProject(projectID string) BreakerConfig {
	cfg := defaultBreakerConfig()
	if strings.TrimSpace(projectID) == "" || projectID == globalKey {
		return cfg
	}
	doc := loadProjects()
	if idx := findProjectIdx(doc, projectID); idx >= 0 {
		p := doc.Projects[idx]
		if p.MaxConcurrentWorkers > 0 {
			cfg.MaxParallelActive = p.MaxConcurrentWorkers
		}
		if p.StuckTimeoutMinutes > 0 {
			cfg.WorkerStuckAfter = time.Duration(p.StuckTimeoutMinutes) * time.Minute
		}
		if p.WorkerTimeoutMinutes > 0 {
			cfg.MaxWorkerRuntime = time.Duration(p.WorkerTimeoutMinutes) * time.Minute
		}
	}
	return cfg
}

type BreakerTrip struct {
	Kind      string `json:"kind"` // same_error_limit | retry_limit | worker_timeout_60m | worker_stuck_15m | lead_timeout_90m | lead_stuck_5m | max_parallel_workers | checkpoint_context_60pct | checkpoint_compactions_2
	Target    string `json:"target,omitempty"`
	Detail    string `json:"detail"`
	TrippedAt int64  `json:"trippedAt"`
}

type LeadLedger struct {
	Version            int            `json:"version"`
	ProjectID          string         `json:"projectId"`
	LeadAddress        string         `json:"leadAddress,omitempty"`
	Status             string         `json:"status"` // active | paused | done | lead_stuck | tripped
	StartedAt          int64          `json:"startedAt"`
	LastActivityAt     int64          `json:"lastActivityAt"`
	Compactions        int            `json:"compactions"`
	ContextPct         int            `json:"contextPct"`
	CheckpointRequired bool           `json:"checkpointRequired"`
	CheckpointReason   string         `json:"checkpointReason,omitempty"`
	ErrorCounts        map[string]int `json:"errorCounts"`
	RetryCounts        map[string]int `json:"retryCounts"`
	BreakersTripped    []BreakerTrip  `json:"breakersTripped,omitempty"`
	UpdatedAt          int64          `json:"updatedAt"`
}

type LeadTask struct {
	ID             string   `json:"id"`
	Title          string   `json:"title"`
	Description    string   `json:"description,omitempty"`
	DependsOn      []string `json:"depends_on"`
	Status         string   `json:"status"` // pending | in_progress | done | merged | failed | blocked
	BlockedReason  string   `json:"blockedReason,omitempty"`
	WorkerKey      string   `json:"workerKey,omitempty"`
	Branch         string   `json:"branch,omitempty"`
	MergeCommitSHA string   `json:"mergeCommitSha,omitempty"`
	Retries        int      `json:"retries,omitempty"`
	CreatedAt      int64    `json:"createdAt,omitempty"`
	UpdatedAt      int64    `json:"updatedAt,omitempty"`
}

type LeadTasksDoc struct {
	Version   int        `json:"version"`
	ProjectID string     `json:"projectId"`
	Tasks     []LeadTask `json:"tasks"`
	UpdatedAt int64      `json:"updatedAt"`
}

type DAGValidationError struct {
	Code      string   `json:"code"`
	Message   string   `json:"message"`
	CyclePath []string `json:"cyclePath,omitempty"`
	TaskID    string   `json:"taskId,omitempty"`
}

func (e *DAGValidationError) Error() string {
	return e.Message
}

// ValidateTaskDAG validates tasks.json:
// - 2..7 subtasks
// - unique non-empty task IDs
// - every depends_on exists
// - no self-dependencies (reported as cycle [id, id])
// - no cycles (reported with exact cycle path A -> B -> ... -> A)
func ValidateTaskDAG(tasks []LeadTask) error {
	if len(tasks) < minDAGSubtasks || len(tasks) > maxDAGSubtasks {
		return &DAGValidationError{
			Code:    "invalid_task_count",
			Message: fmt.Sprintf("tasks.json must contain between %d and %d subtasks (got %d).", minDAGSubtasks, maxDAGSubtasks, len(tasks)),
		}
	}

	byID := make(map[string]LeadTask, len(tasks))
	order := make([]string, 0, len(tasks))
	for _, t := range tasks {
		id := strings.TrimSpace(t.ID)
		if id == "" {
			return &DAGValidationError{
				Code:    "invalid_task_id",
				Message: "Every task in tasks.json must have a non-empty id.",
			}
		}
		if _, dup := byID[id]; dup {
			return &DAGValidationError{
				Code:    "duplicate_task_id",
				TaskID:  id,
				Message: fmt.Sprintf("Duplicate task id %q in tasks.json.", id),
			}
		}
		byID[id] = t
		order = append(order, id)
	}

	for _, id := range order {
		t := byID[id]
		for _, depRaw := range t.DependsOn {
			dep := strings.TrimSpace(depRaw)
			if dep == "" {
				continue
			}
			if dep == id {
				path := []string{id, id}
				return &DAGValidationError{
					Code:      "dag_cycle",
					TaskID:    id,
					CyclePath: path,
					Message:   fmt.Sprintf("Self-dependency cycle in depends_on: %s", strings.Join(path, " -> ")),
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

	// 3-color DFS cycle detection: 0=unvisited, 1=visiting, 2=visited.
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
			switch color[v] {
			case 1:
				start := stackIdx[v]
				cycle := append([]string{}, stack[start:]...)
				cycle = append(cycle, v)
				return &DAGValidationError{
					Code:      "dag_cycle",
					TaskID:    u,
					CyclePath: cycle,
					Message:   fmt.Sprintf("Cycle detected in depends_on: %s", strings.Join(cycle, " -> ")),
				}
			case 0:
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

// CanIntegrateTask returns true only if every dependency in depends_on is already "merged".
func CanIntegrateTask(doc LeadTasksDoc, taskID string) (bool, []string, error) {
	byID := make(map[string]LeadTask, len(doc.Tasks))
	for _, t := range doc.Tasks {
		byID[t.ID] = t
	}
	task, ok := byID[taskID]
	if !ok {
		return false, nil, fmt.Errorf("task not found: %s", taskID)
	}
	var unmerged []string
	for _, dep := range task.DependsOn {
		dep = strings.TrimSpace(dep)
		if dep == "" {
			continue
		}
		dt, exists := byID[dep]
		if !exists || strings.ToLower(strings.TrimSpace(dt.Status)) != "merged" {
			unmerged = append(unmerged, dep)
		}
	}
	return len(unmerged) == 0, unmerged, nil
}

func requireLeadWriterRole() error {
	role := strings.ToLower(strings.TrimSpace(os.Getenv("JAMES_AGENT_ROLE")))
	if role != "" && role != "lead" {
		return fmt.Errorf("only the Project Lead (JAMES_AGENT_ROLE=lead) may write Lead ledgers (current role: %q)", role)
	}
	return nil
}

func leadProjectDir(projectID string) string {
	key := sanitizeSlug(projectID)
	if key == "" {
		key = "default"
	}
	return filepath.Join(dataDir(), "leads", key)
}

func ensureLeadDir(projectID string) (string, error) {
	dir := leadProjectDir(projectID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	_ = os.Chmod(dir, 0o700)
	return dir, nil
}

func leadLedgerPath(projectID string) string {
	return filepath.Join(leadProjectDir(projectID), "ledger.json")
}

func leadTasksPath(projectID string) string {
	return filepath.Join(leadProjectDir(projectID), "tasks.json")
}

func loadLeadLedgerUnlocked(projectID string) (LeadLedger, bool) {
	raw, err := os.ReadFile(leadLedgerPath(projectID))
	if err != nil {
		return LeadLedger{
			Version:     currentLeadLedgerVersion,
			ProjectID:   projectID,
			Status:      "active",
			ErrorCounts: map[string]int{},
			RetryCounts: map[string]int{},
		}, false
	}
	var l LeadLedger
	if err := json.Unmarshal(raw, &l); err != nil {
		return LeadLedger{
			Version:     currentLeadLedgerVersion,
			ProjectID:   projectID,
			Status:      "active",
			ErrorCounts: map[string]int{},
			RetryCounts: map[string]int{},
		}, false
	}
	if l.Version == 0 {
		l.Version = currentLeadLedgerVersion
	}
	if l.ErrorCounts == nil {
		l.ErrorCounts = map[string]int{}
	}
	if l.RetryCounts == nil {
		l.RetryCounts = map[string]int{}
	}
	return l, true
}

func loadLeadLedger(projectID string) (LeadLedger, bool) {
	var l LeadLedger
	var exists bool
	_ = withFileLock(leadLedgerPath(projectID)+".lock", func() error {
		l, exists = loadLeadLedgerUnlocked(projectID)
		return nil
	})
	return l, exists
}

func saveLeadLedgerUnlocked(l LeadLedger) error {
	if _, err := ensureLeadDir(l.ProjectID); err != nil {
		return err
	}
	if l.Version < currentLeadLedgerVersion {
		l.Version = currentLeadLedgerVersion
	}
	if l.ErrorCounts == nil {
		l.ErrorCounts = map[string]int{}
	}
	if l.RetryCounts == nil {
		l.RetryCounts = map[string]int{}
	}
	l.UpdatedAt = time.Now().UnixMilli()
	b, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomicMode(leadLedgerPath(l.ProjectID), append(b, '\n'), 0o600)
}

func saveLeadLedger(l LeadLedger) error {
	return withFileLock(leadLedgerPath(l.ProjectID)+".lock", func() error {
		return saveLeadLedgerUnlocked(l)
	})
}

func loadLeadTasksUnlocked(projectID string) (LeadTasksDoc, bool) {
	raw, err := os.ReadFile(leadTasksPath(projectID))
	if err != nil {
		return LeadTasksDoc{Version: currentLeadTasksVersion, ProjectID: projectID, Tasks: []LeadTask{}}, false
	}
	var doc LeadTasksDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return LeadTasksDoc{Version: currentLeadTasksVersion, ProjectID: projectID, Tasks: []LeadTask{}}, false
	}
	if doc.Version == 0 {
		doc.Version = currentLeadTasksVersion
	}
	if doc.Tasks == nil {
		doc.Tasks = []LeadTask{}
	}
	return doc, true
}

func loadLeadTasks(projectID string) (LeadTasksDoc, bool) {
	var doc LeadTasksDoc
	var exists bool
	_ = withFileLock(leadTasksPath(projectID)+".lock", func() error {
		doc, exists = loadLeadTasksUnlocked(projectID)
		return nil
	})
	return doc, exists
}

func saveLeadTasksUnlocked(doc LeadTasksDoc) error {
	if _, err := ensureLeadDir(doc.ProjectID); err != nil {
		return err
	}
	if doc.Version < currentLeadTasksVersion {
		doc.Version = currentLeadTasksVersion
	}
	doc.UpdatedAt = time.Now().UnixMilli()
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomicMode(leadTasksPath(doc.ProjectID), append(b, '\n'), 0o600)
}

func saveLeadTasks(doc LeadTasksDoc) error {
	return withFileLock(leadTasksPath(doc.ProjectID)+".lock", func() error {
		return saveLeadTasksUnlocked(doc)
	})
}

// checkWorkerTaskDependenciesForMerge verifies that if a worker is linked to a task in tasks.json,
// all of that task's depends_on tasks are already in status "merged".
func checkWorkerTaskDependenciesForMerge(projectID, workerKey string) (taskID string, unmerged []string, ok bool) {
	if strings.TrimSpace(projectID) == "" || strings.TrimSpace(workerKey) == "" {
		return "", nil, true
	}
	doc, exists := loadLeadTasks(projectID)
	if !exists || len(doc.Tasks) == 0 {
		return "", nil, true
	}
	for _, t := range doc.Tasks {
		if t.WorkerKey == workerKey {
			can, missing, err := CanIntegrateTask(doc, t.ID)
			if err != nil {
				return t.ID, missing, false
			}
			return t.ID, missing, can
		}
	}
	return "", nil, true
}

// markWorkerTaskMerged updates a linked task in tasks.json to "merged" after merge-worker succeeds.
func markWorkerTaskMerged(projectID, workerKey, mergeSHA string) {
	if strings.TrimSpace(projectID) == "" || strings.TrimSpace(workerKey) == "" {
		return
	}
	_ = withFileLock(leadTasksPath(projectID)+".lock", func() error {
		doc, exists := loadLeadTasksUnlocked(projectID)
		if !exists {
			return nil
		}
		changed := false
		for i := range doc.Tasks {
			if doc.Tasks[i].WorkerKey == workerKey {
				doc.Tasks[i].Status = "merged"
				doc.Tasks[i].MergeCommitSHA = mergeSHA
				doc.Tasks[i].UpdatedAt = time.Now().UnixMilli()
				changed = true
			}
		}
		if changed {
			return saveLeadTasksUnlocked(doc)
		}
		return nil
	})
}

func isActiveWorkerStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "spawning", "working", "needs_input":
		return true
	default:
		return false
	}
}

func countActiveWorkersForProject(projectID string) int {
	workers := workersForProject(projectID)
	n := 0
	for _, w := range workers {
		if isActiveWorkerStatus(w.WorkerStatus) {
			n++
		}
	}
	return n
}

type WorkerStuckFinding struct {
	WorkerKey      string `json:"workerKey"`
	ProjectID      string `json:"projectId,omitempty"`
	PreviousStatus string `json:"previousStatus"`
	Status         string `json:"status"` // stuck | working
	Reason         string `json:"reason"` // worker_stuck_15m | worker_timeout_60m
	IdleSeconds    int64  `json:"idleSeconds"`
	RuntimeSeconds int64  `json:"runtimeSeconds"`
	LastProgressAt int64  `json:"lastProgressAt"`
	Applied        bool   `json:"applied"`
}

type LeadStuckFinding struct {
	ProjectID      string `json:"projectId"`
	LeadAddress    string `json:"leadAddress,omitempty"`
	PreviousStatus string `json:"previousStatus"`
	Status         string `json:"status"` // lead_stuck | active
	Reason         string `json:"reason"` // lead_stuck_5m | lead_timeout_90m
	IdleSeconds    int64  `json:"idleSeconds"`
	RuntimeSeconds int64  `json:"runtimeSeconds"`
	Applied        bool   `json:"applied"`
}

type StuckCheckReport struct {
	CheckedAt          int64                `json:"checkedAt"`
	ProjectID          string               `json:"projectId,omitempty"`
	ActiveWorkers      int                  `json:"activeWorkers"`
	MaxParallelActive  int                  `json:"maxParallelActive"`
	ParallelLimitHit   bool                 `json:"parallelLimitHit"`
	StuckWorkers       []WorkerStuckFinding `json:"stuckWorkers"`
	LeadStuck          *LeadStuckFinding    `json:"leadStuck,omitempty"`
	CheckpointRequired bool                 `json:"checkpointRequired"`
	CheckpointReason   string               `json:"checkpointReason,omitempty"`
	BreakersTripped    []BreakerTrip        `json:"breakersTripped,omitempty"`
}

// workerLastProgressTime deterministically computes the latest observed progress timestamp
// for a worker from workers.json UpdatedAt and PROGRESS.md mtime (without invoking any LLM).
func workerLastProgressTime(w WorkerRecord) time.Time {
	bestMs := w.UpdatedAt
	if bestMs == 0 {
		bestMs = w.CreatedAt
	}
	if strings.TrimSpace(w.ProgressPath) != "" {
		if info, err := os.Stat(w.ProgressPath); err == nil {
			ms := info.ModTime().UnixMilli()
			if ms > bestMs {
				bestMs = ms
			}
		}
	}
	if bestMs <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(bestMs)
}

// DetectStuckAndBreakers evaluates deterministic circuit breakers and stuck/lead_stuck states
// at the given reference time `now` (no external agent or LLM involved).
func DetectStuckAndBreakers(now time.Time, projectID string, cfg BreakerConfig, apply bool) StuckCheckReport {
	report := StuckCheckReport{
		CheckedAt:         now.UnixMilli(),
		ProjectID:         projectID,
		MaxParallelActive: cfg.MaxParallelActive,
		StuckWorkers:      []WorkerStuckFinding{},
	}

	workers := workersForProject(projectID)
	activeCount := 0
	hasUnfinishedWork := false
	hasPendingNeedsInput := false
	const startupGrace = 2 * time.Minute

	for _, w := range workers {
		if w.WorkerStatus == "needs_input" {
			hasPendingNeedsInput = true
		}
		if isActiveWorkerStatus(w.WorkerStatus) {
			activeCount++
			hasUnfinishedWork = true
		} else if w.WorkerStatus == "done" || w.WorkerStatus == "stuck" || w.WorkerStatus == "gate_failed" {
			hasUnfinishedWork = true
		}

		if !isActiveWorkerStatus(w.WorkerStatus) {
			continue
		}

		lastProg := workerLastProgressTime(w)
		createdAt := time.UnixMilli(w.CreatedAt)
		if w.CreatedAt == 0 {
			createdAt = lastProg
		}
		graceAnchor := createdAt
		if w.LastResumedAt > 0 {
			resumedAt := time.UnixMilli(w.LastResumedAt)
			if resumedAt.After(graceAnchor) {
				graceAnchor = resumedAt
			}
		}
		if !graceAnchor.IsZero() && now.After(graceAnchor) && now.Sub(graceAnchor) < startupGrace {
			continue
		}
		var idleDur, runtimeDur time.Duration
		if !lastProg.IsZero() && now.After(lastProg) {
			idleDur = now.Sub(lastProg)
		}
		if !createdAt.IsZero() && now.After(createdAt) {
			runtimeDur = now.Sub(createdAt)
		}

		var reason string
		if cfg.MaxWorkerRuntime > 0 && runtimeDur >= cfg.MaxWorkerRuntime {
			reason = "worker_timeout_60m"
		} else if cfg.WorkerStuckAfter > 0 && idleDur >= cfg.WorkerStuckAfter {
			reason = "worker_stuck_15m"
		}
		if reason != "" {
			finding := WorkerStuckFinding{
				WorkerKey:      w.WorkerKey,
				ProjectID:      w.ProjectID,
				PreviousStatus: w.WorkerStatus,
				Status:         "stuck",
				Reason:         reason,
				IdleSeconds:    int64(idleDur.Seconds()),
				RuntimeSeconds: int64(runtimeDur.Seconds()),
				LastProgressAt: lastProg.UnixMilli(),
			}
			if apply {
				if err := updateWorkerStatus(w.WorkerKey, "stuck"); err == nil {
					finding.Applied = true
				}
			}
			report.StuckWorkers = append(report.StuckWorkers, finding)
			report.BreakersTripped = append(report.BreakersTripped, BreakerTrip{
				Kind:      reason,
				Target:    w.WorkerKey,
				Detail:    fmt.Sprintf("worker %s idle=%ds runtime=%ds", w.WorkerKey, finding.IdleSeconds, finding.RuntimeSeconds),
				TrippedAt: now.UnixMilli(),
			})
		}
	}

	report.ActiveWorkers = activeCount
	if cfg.MaxParallelActive > 0 && activeCount >= cfg.MaxParallelActive {
		report.ParallelLimitHit = true
		report.BreakersTripped = append(report.BreakersTripped, BreakerTrip{
			Kind:      "max_parallel_workers",
			Target:    projectID,
			Detail:    fmt.Sprintf("active workers %d/%d", activeCount, cfg.MaxParallelActive),
			TrippedAt: now.UnixMilli(),
		})
	}

	// Check Lead ledger if present for projectID.
	if projectID != "" {
		if tasksDoc, hasTasks := loadLeadTasks(projectID); hasTasks {
			for _, t := range tasksDoc.Tasks {
				if t.Status != "merged" && t.Status != "done" {
					hasUnfinishedWork = true
					break
				}
			}
		}

		if ledger, exists := loadLeadLedger(projectID); exists {
			if ledger.ContextPct >= cfg.CheckpointCtxPct {
				report.CheckpointRequired = true
				report.CheckpointReason = fmt.Sprintf("context usage %d%% >= %d%%", ledger.ContextPct, cfg.CheckpointCtxPct)
				report.BreakersTripped = append(report.BreakersTripped, BreakerTrip{
					Kind:      "checkpoint_context_60pct",
					Target:    projectID,
					Detail:    report.CheckpointReason,
					TrippedAt: now.UnixMilli(),
				})
			} else if ledger.Compactions >= cfg.CheckpointCompact {
				report.CheckpointRequired = true
				report.CheckpointReason = fmt.Sprintf("compactions %d >= %d", ledger.Compactions, cfg.CheckpointCompact)
				report.BreakersTripped = append(report.BreakersTripped, BreakerTrip{
					Kind:      "checkpoint_compactions_2",
					Target:    projectID,
					Detail:    report.CheckpointReason,
					TrippedAt: now.UnixMilli(),
				})
			}

			if ledger.Status == "active" {
				started := time.UnixMilli(ledger.StartedAt)
				lastAct := time.UnixMilli(ledger.LastActivityAt)
				if ledger.LastActivityAt == 0 {
					lastAct = started
				}
				var leadIdle, leadRuntime time.Duration
				if ledger.LastActivityAt > 0 && now.After(lastAct) {
					leadIdle = now.Sub(lastAct)
				}
				if ledger.StartedAt > 0 && now.After(started) {
					leadRuntime = now.Sub(started)
				}

				var leadReason string
				inLeadGrace := ledger.StartedAt > 0 && now.After(started) && now.Sub(started) < startupGrace
				if cfg.MaxLeadRuntime > 0 && leadRuntime >= cfg.MaxLeadRuntime {
					leadReason = "lead_timeout_90m"
				} else if !inLeadGrace && !hasPendingNeedsInput && cfg.LeadStuckAfter > 0 && leadIdle >= cfg.LeadStuckAfter && (hasUnfinishedWork || len(report.StuckWorkers) > 0) {
					leadReason = "lead_stuck_5m"
				}

				if leadReason != "" {
					lf := &LeadStuckFinding{
						ProjectID:      projectID,
						LeadAddress:    ledger.LeadAddress,
						PreviousStatus: ledger.Status,
						Status:         "lead_stuck",
						Reason:         leadReason,
						IdleSeconds:    int64(leadIdle.Seconds()),
						RuntimeSeconds: int64(leadRuntime.Seconds()),
					}
					if apply {
						ledger.Status = "lead_stuck"
						ledger.BreakersTripped = append(ledger.BreakersTripped, BreakerTrip{
							Kind:      leadReason,
							Target:    projectID,
							Detail:    fmt.Sprintf("lead idle=%ds runtime=%ds", lf.IdleSeconds, lf.RuntimeSeconds),
							TrippedAt: now.UnixMilli(),
						})
						if err := saveLeadLedger(ledger); err == nil {
							lf.Applied = true
						}
					}
					report.LeadStuck = lf
					report.BreakersTripped = append(report.BreakersTripped, BreakerTrip{
						Kind:      leadReason,
						Target:    projectID,
						Detail:    fmt.Sprintf("lead idle=%ds runtime=%ds", lf.IdleSeconds, lf.RuntimeSeconds),
						TrippedAt: now.UnixMilli(),
					})
				}
			}
		}
	}

	sort.Slice(report.StuckWorkers, func(i, j int) bool {
		return report.StuckWorkers[i].WorkerKey < report.StuckWorkers[j].WorkerKey
	})
	return report
}

func resolveLeadProjectID(projArg string) string {
	if strings.TrimSpace(projArg) != "" {
		doc := loadProjects()
		if idx := findProjectIdx(doc, projArg); idx >= 0 {
			return doc.Projects[idx].ID
		}
		return strings.TrimSpace(projArg)
	}
	if envID := strings.TrimSpace(os.Getenv("JAMES_PROJECT_ID")); envID != "" {
		return envID
	}
	doc := loadProjects()
	st := loadState()
	if p := resolveProject(doc, st, "", ""); p != nil {
		return p.ID
	}
	return "default"
}

func runLead(args []string) int {
	if len(args) == 0 {
		return outErr("usage", leadUsage)
	}
	if isHelpFlag(args[0]) {
		return outUsageHelp(leadUsage)
	}
	sub := args[0]
	rest := args[1:]

	switch sub {
	case "init":
		return runLeadInit(rest)
	case "status":
		return runLeadStatus(rest)
	case "tasks":
		return runLeadTasks(rest)
	case "record-error":
		return runLeadRecordError(rest)
	case "checkpoint":
		return runLeadCheckpoint(rest)
	case "check":
		return runLeadCheck(rest)
	default:
		return outErr("unknown_command", fmt.Sprintf("Unknown lead subcommand: %s", sub))
	}
}

func ensureLeadMarkdownLedgers(projectID string) map[string]string {
	dir := leadProjectDir(projectID)
	_ = os.MkdirAll(dir, 0o700)
	templates := map[string]string{
		"task.md":       fmt.Sprintf("# Tasks (%s)\n\n<!-- Single writer: Project Lead. Workers read only. -->\n", projectID),
		"progress.md":   fmt.Sprintf("# Progress (%s)\n\n<!-- Single writer: Project Lead. Re-read after each merge. -->\n", projectID),
		"decisions.md":  fmt.Sprintf("# Decisions (%s)\n\n<!-- Record each decision, discarded alternative, and 1-line rationale. -->\n", projectID),
		"lead-state.md": fmt.Sprintf("# Lead State (%s)\n\n<!-- Compact checkpoint rewritten at >=60%% context usage. -->\n", projectID),
	}
	paths := make(map[string]string, len(templates))
	for name, content := range templates {
		p := filepath.Join(dir, name)
		paths[name] = p
		if _, err := os.Stat(p); os.IsNotExist(err) {
			_ = writeAtomicMode(p, []byte(content), 0o600)
		}
	}
	return paths
}

func runLeadInit(rest []string) int {
	if err := requireLeadWriterRole(); err != nil {
		return outErr("lead_only", err.Error())
	}
	var projArg, leadAddr string
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case "--project", "-p":
			if i+1 < len(rest) {
				i++
				projArg = rest[i]
			}
		case "--address":
			if i+1 < len(rest) {
				i++
				leadAddr = rest[i]
			}
		default:
			if isFlagToken(rest[i]) {
				return unknownFlagErr("lead init", rest[i])
			}
		}
	}
	if leadAddr == "" {
		leadAddr = strings.TrimSpace(os.Getenv("JAMES_AGENT_ADDRESS"))
	}
	projectID := resolveLeadProjectID(projArg)
	now := time.Now().UnixMilli()
	ledger := LeadLedger{
		Version:        currentLeadLedgerVersion,
		ProjectID:      projectID,
		LeadAddress:    leadAddr,
		Status:         "active",
		StartedAt:      now,
		LastActivityAt: now,
		ErrorCounts:    map[string]int{},
		RetryCounts:    map[string]int{},
		UpdatedAt:      now,
	}
	if err := saveLeadLedger(ledger); err != nil {
		return outErr("ledger_write_failed", err.Error())
	}
	mdFiles := ensureLeadMarkdownLedgers(projectID)
	return outOK(map[string]any{
		"projectId":  projectID,
		"dir":        leadProjectDir(projectID),
		"ledgerPath": leadLedgerPath(projectID),
		"ledgers":    mdFiles,
		"ledger":     ledger,
	}, fmt.Sprintf("Initialized Lead ledger for project %s", projectID))
}

func runLeadStatus(rest []string) int {
	var projArg string
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case "--project", "-p":
			if i+1 < len(rest) {
				i++
				projArg = rest[i]
			}
		}
	}
	projectID := resolveLeadProjectID(projArg)
	ledger, hasLedger := loadLeadLedger(projectID)
	tasksDoc, hasTasks := loadLeadTasks(projectID)
	report := DetectStuckAndBreakers(time.Now(), projectID, breakerConfigForProject(projectID), false)
	return outOK(map[string]any{
		"projectId": projectID,
		"hasLedger": hasLedger,
		"ledger":    ledger,
		"hasTasks":  hasTasks,
		"tasks":     tasksDoc.Tasks,
		"check":     report,
	}, fmt.Sprintf("Lead status (%s): %s, active workers %d/%d", projectID, ledger.Status, report.ActiveWorkers, report.MaxParallelActive))
}

func runLeadTasks(rest []string) int {
	if len(rest) == 0 || isHelpFlag(rest[0]) {
		return outUsageHelp("Usage: james-herdr lead tasks <set|list|update|can-integrate> [args...]")
	}
	sub := rest[0]
	args := rest[1:]

	switch sub {
	case "list", "ls":
		var projArg string
		for i := 0; i < len(args); i++ {
			if (args[i] == "--project" || args[i] == "-p") && i+1 < len(args) {
				i++
				projArg = args[i]
			}
		}
		projectID := resolveLeadProjectID(projArg)
		doc, _ := loadLeadTasks(projectID)
		return outOK(doc, fmt.Sprintf("%d tasks for project %s", len(doc.Tasks), projectID))

	case "set":
		if err := requireLeadWriterRole(); err != nil {
			return outErr("lead_only", err.Error())
		}
		var projArg, filePath, rawJSON string
		for i := 0; i < len(args); i++ {
			switch args[i] {
			case "--project", "-p":
				if i+1 < len(args) {
					i++
					projArg = args[i]
				}
			case "--file", "-f":
				if i+1 < len(args) {
					i++
					filePath = args[i]
				}
			case "--json":
				if i+1 < len(args) {
					i++
					rawJSON = args[i]
				}
			default:
				if isFlagToken(args[i]) {
					return unknownFlagErr("lead tasks set", args[i])
				}
			}
		}
		var payload []byte
		if filePath != "" {
			b, err := os.ReadFile(filePath)
			if err != nil {
				return outErr("read_failed", err.Error())
			}
			payload = b
		} else if rawJSON != "" {
			payload = []byte(rawJSON)
		} else {
			return outErr("usage", "Usage: james-herdr lead tasks set (--file PATH | --json JSON) [--project P]")
		}

		// Accept either {"tasks":[...]} or a bare [...] array.
		var tasks []LeadTask
		trimmed := strings.TrimSpace(string(payload))
		if strings.HasPrefix(trimmed, "[") {
			if err := json.Unmarshal(payload, &tasks); err != nil {
				return outErr("invalid_json", err.Error())
			}
		} else {
			var wrapper LeadTasksDoc
			if err := json.Unmarshal(payload, &wrapper); err != nil {
				return outErr("invalid_json", err.Error())
			}
			tasks = wrapper.Tasks
		}

		if err := ValidateTaskDAG(tasks); err != nil {
			if dagErr, ok := err.(*DAGValidationError); ok {
				details := map[string]any{"code": dagErr.Code}
				if len(dagErr.CyclePath) > 0 {
					details["cyclePath"] = dagErr.CyclePath
				}
				if dagErr.TaskID != "" {
					details["taskId"] = dagErr.TaskID
				}
				return outErrDetails(dagErr.Code, dagErr.Message, false, details)
			}
			return outErr("invalid_dag", err.Error())
		}

		now := time.Now().UnixMilli()
		for i := range tasks {
			if strings.TrimSpace(tasks[i].Status) == "" {
				tasks[i].Status = "pending"
			}
			if tasks[i].DependsOn == nil {
				tasks[i].DependsOn = []string{}
			}
			if tasks[i].CreatedAt == 0 {
				tasks[i].CreatedAt = now
			}
			tasks[i].UpdatedAt = now
		}

		projectID := resolveLeadProjectID(projArg)
		doc := LeadTasksDoc{
			Version:   currentLeadTasksVersion,
			ProjectID: projectID,
			Tasks:     tasks,
			UpdatedAt: now,
		}
		if err := saveLeadTasks(doc); err != nil {
			return outErr("tasks_write_failed", err.Error())
		}
		return outOK(map[string]any{
			"projectId": projectID,
			"tasksPath": leadTasksPath(projectID),
			"count":     len(tasks),
			"tasks":     tasks,
		}, fmt.Sprintf("Saved %d validated DAG tasks for project %s", len(tasks), projectID))

	case "update":
		if err := requireLeadWriterRole(); err != nil {
			return outErr("lead_only", err.Error())
		}
		var projArg, taskID, status, workerKey, mergeSHA string
		for i := 0; i < len(args); i++ {
			switch args[i] {
			case "--project", "-p":
				if i+1 < len(args) {
					i++
					projArg = args[i]
				}
			case "--status":
				if i+1 < len(args) {
					i++
					status = strings.ToLower(strings.TrimSpace(args[i]))
				}
			case "--worker":
				if i+1 < len(args) {
					i++
					workerKey = strings.TrimSpace(args[i])
				}
			case "--merge-sha":
				if i+1 < len(args) {
					i++
					mergeSHA = strings.TrimSpace(args[i])
				}
			default:
				if isFlagToken(args[i]) {
					return unknownFlagErr("lead tasks update", args[i])
				}
				if taskID == "" {
					taskID = strings.TrimSpace(args[i])
				}
			}
		}
		if taskID == "" {
			return outErr("usage", "Usage: james-herdr lead tasks update <task-id> [--status S] [--worker WK] [--merge-sha SHA] [--project P]")
		}
		projectID := resolveLeadProjectID(projArg)
		var updatedTask LeadTask
		found := false
		var depErr error
		err := withFileLock(leadTasksPath(projectID)+".lock", func() error {
			doc, _ := loadLeadTasksUnlocked(projectID)
			for i := range doc.Tasks {
				if doc.Tasks[i].ID == taskID {
					if status == "merged" {
						can, unmerged, _ := CanIntegrateTask(doc, taskID)
						if !can {
							depErr = fmt.Errorf("cannot mark task %q merged before dependencies are merged: %s", taskID, strings.Join(unmerged, ", "))
							return depErr
						}
					}
					if status != "" {
						doc.Tasks[i].Status = status
					}
					if workerKey != "" {
						doc.Tasks[i].WorkerKey = workerKey
					}
					if mergeSHA != "" {
						doc.Tasks[i].MergeCommitSHA = mergeSHA
					}
					doc.Tasks[i].UpdatedAt = time.Now().UnixMilli()
					updatedTask = doc.Tasks[i]
					found = true
					return saveLeadTasksUnlocked(doc)
				}
			}
			return nil
		})
		if depErr != nil {
			return outErr("dependency_not_merged", depErr.Error())
		}
		if err != nil {
			return outErr("tasks_write_failed", err.Error())
		}
		if !found {
			return outErr("not_found", fmt.Sprintf("Task not found: %s", taskID))
		}
		return outOK(updatedTask, fmt.Sprintf("Updated task %s -> %s", updatedTask.ID, updatedTask.Status))

	case "can-integrate":
		var projArg, taskID string
		for i := 0; i < len(args); i++ {
			switch args[i] {
			case "--project", "-p":
				if i+1 < len(args) {
					i++
					projArg = args[i]
				}
			default:
				if taskID == "" && !isFlagToken(args[i]) {
					taskID = strings.TrimSpace(args[i])
				}
			}
		}
		if taskID == "" {
			return outErr("usage", "Usage: james-herdr lead tasks can-integrate <task-id> [--project P]")
		}
		projectID := resolveLeadProjectID(projArg)
		doc, _ := loadLeadTasks(projectID)
		can, unmerged, err := CanIntegrateTask(doc, taskID)
		if err != nil {
			return outErr("not_found", err.Error())
		}
		return outOK(map[string]any{
			"taskId":       taskID,
			"canIntegrate": can,
			"unmergedDeps": unmerged,
		}, fmt.Sprintf("Task %s canIntegrate=%v", taskID, can))

	default:
		return outErr("unknown_command", fmt.Sprintf("Unknown lead tasks subcommand: %s", sub))
	}
}

func runLeadRecordError(rest []string) int {
	if err := requireLeadWriterRole(); err != nil {
		return outErr("lead_only", err.Error())
	}
	var projArg, fingerprint string
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case "--project", "-p":
			if i+1 < len(rest) {
				i++
				projArg = rest[i]
			}
		case "--fingerprint", "--error":
			if i+1 < len(rest) {
				i++
				fingerprint = strings.TrimSpace(rest[i])
			}
		default:
			if !isFlagToken(rest[i]) && fingerprint == "" {
				fingerprint = strings.TrimSpace(rest[i])
			}
		}
	}
	if fingerprint == "" {
		return outErr("usage", "Usage: james-herdr lead record-error --fingerprint <key> [--project P]")
	}
	projectID := resolveLeadProjectID(projArg)
	cfg := defaultBreakerConfig()
	now := time.Now().UnixMilli()
	var count int
	var tripped bool
	err := withFileLock(leadLedgerPath(projectID)+".lock", func() error {
		l, exists := loadLeadLedgerUnlocked(projectID)
		if !exists {
			l.StartedAt = now
		}
		l.LastActivityAt = now
		l.ErrorCounts[fingerprint]++
		count = l.ErrorCounts[fingerprint]
		if count >= cfg.MaxSameErrorCount {
			tripped = true
			l.Status = "tripped"
			l.BreakersTripped = append(l.BreakersTripped, BreakerTrip{
				Kind:      "same_error_limit",
				Target:    fingerprint,
				Detail:    fmt.Sprintf("error %q occurred %d times (limit %d)", fingerprint, count, cfg.MaxSameErrorCount),
				TrippedAt: now,
			})
		}
		return saveLeadLedgerUnlocked(l)
	})
	if err != nil {
		return outErr("ledger_write_failed", err.Error())
	}
	if tripped {
		return outErrDetails("circuit_breaker_tripped", fmt.Sprintf("Circuit breaker tripped: error %q reached %d/%d occurrences.", fingerprint, count, cfg.MaxSameErrorCount), false, map[string]any{
			"kind":        "same_error_limit",
			"fingerprint": fingerprint,
			"count":       count,
			"limit":       cfg.MaxSameErrorCount,
		})
	}
	return outOK(map[string]any{
		"projectId":   projectID,
		"fingerprint": fingerprint,
		"count":       count,
		"limit":       cfg.MaxSameErrorCount,
		"tripped":     false,
	}, fmt.Sprintf("Recorded error %q (%d/%d)", fingerprint, count, cfg.MaxSameErrorCount))
}

func runLeadCheckpoint(rest []string) int {
	if err := requireLeadWriterRole(); err != nil {
		return outErr("lead_only", err.Error())
	}
	var projArg string
	ctxPct := -1
	compactions := -1
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case "--project", "-p":
			if i+1 < len(rest) {
				i++
				projArg = rest[i]
			}
		case "--context-pct":
			if i+1 < len(rest) {
				i++
				v, err := strconv.Atoi(rest[i])
				if err != nil {
					return outErr("usage", "Invalid --context-pct value")
				}
				ctxPct = v
			}
		case "--compactions":
			if i+1 < len(rest) {
				i++
				v, err := strconv.Atoi(rest[i])
				if err != nil {
					return outErr("usage", "Invalid --compactions value")
				}
				compactions = v
			}
		}
	}
	projectID := resolveLeadProjectID(projArg)
	cfg := defaultBreakerConfig()
	now := time.Now().UnixMilli()
	var outLedger LeadLedger
	err := withFileLock(leadLedgerPath(projectID)+".lock", func() error {
		l, exists := loadLeadLedgerUnlocked(projectID)
		if !exists {
			l.StartedAt = now
		}
		l.LastActivityAt = now
		if ctxPct >= 0 {
			l.ContextPct = ctxPct
		}
		if compactions >= 0 {
			l.Compactions = compactions
		}
		l.CheckpointRequired = false
		l.CheckpointReason = ""
		if l.ContextPct >= cfg.CheckpointCtxPct {
			l.CheckpointRequired = true
			l.CheckpointReason = fmt.Sprintf("context usage %d%% >= %d%%", l.ContextPct, cfg.CheckpointCtxPct)
		} else if l.Compactions >= cfg.CheckpointCompact {
			l.CheckpointRequired = true
			l.CheckpointReason = fmt.Sprintf("compactions %d >= %d", l.Compactions, cfg.CheckpointCompact)
		}
		outLedger = l
		return saveLeadLedgerUnlocked(l)
	})
	if err != nil {
		return outErr("ledger_write_failed", err.Error())
	}
	return outOK(map[string]any{
		"projectId":          projectID,
		"contextPct":         outLedger.ContextPct,
		"compactions":        outLedger.Compactions,
		"checkpointRequired": outLedger.CheckpointRequired,
		"checkpointReason":   outLedger.CheckpointReason,
	}, fmt.Sprintf("Checkpoint required=%v (%s)", outLedger.CheckpointRequired, outLedger.CheckpointReason))
}

func runLeadCheck(rest []string) int {
	var projArg string
	apply := false
	now := time.Now()
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case "--project", "-p":
			if i+1 < len(rest) {
				i++
				projArg = rest[i]
			}
		case "--apply":
			apply = true
		case "--now-ms":
			if i+1 < len(rest) {
				i++
				ms, err := strconv.ParseInt(rest[i], 10, 64)
				if err != nil {
					return outErr("usage", "Invalid --now-ms value")
				}
				now = time.UnixMilli(ms)
			}
		default:
			if isFlagToken(rest[i]) {
				return unknownFlagErr("lead check", rest[i])
			}
		}
	}
	projectID := resolveLeadProjectID(projArg)
	report := DetectStuckAndBreakers(now, projectID, breakerConfigForProject(projectID), apply)
	return outOK(report, fmt.Sprintf("Lead check (%s): %d stuck workers, lead_stuck=%v", projectID, len(report.StuckWorkers), report.LeadStuck != nil))
}
