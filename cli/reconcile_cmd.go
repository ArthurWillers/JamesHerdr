package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

const reconcileUsage = "Usage: james-herdr reconcile [--dry-run] [--project <id>]"

type hcListOutput struct {
	Terminals []hcTerminalEntry `json:"terminals"`
}

type hcTerminalEntry struct {
	Address string `json:"address"`
	State   string `json:"state"`
	Status  string `json:"status"`
}

type ReconciledInterruptedWorker struct {
	WorkerKey    string `json:"workerKey"`
	ProjectID    string `json:"projectId,omitempty"`
	Address      string `json:"address,omitempty"`
	PrevStatus   string `json:"prevStatus"`
	WorktreePath string `json:"worktreePath,omitempty"`
}

type ReconciledReleasedPort struct {
	WorkerKey string `json:"workerKey"`
	ProjectID string `json:"projectId,omitempty"`
	PID       int    `json:"pid,omitempty"`
	Start     int    `json:"start"`
	End       int    `json:"end"`
	Reason    string `json:"reason"`
}

type ReconciledBlockedTask struct {
	ProjectID     string `json:"projectId"`
	TaskID        string `json:"taskId"`
	WorkerKey     string `json:"workerKey"`
	PrevStatus    string `json:"prevStatus"`
	BlockedReason string `json:"blockedReason"`
}

type ReconcileSummary struct {
	DryRun             bool                          `json:"dryRun"`
	ProjectID          string                        `json:"projectId,omitempty"`
	HCAvailable        bool                          `json:"hcAvailable"`
	InterruptedWorkers []ReconciledInterruptedWorker `json:"interruptedWorkers"`
	ReleasedPorts      []ReconciledReleasedPort      `json:"releasedPorts"`
	BlockedTasks       []ReconciledBlockedTask       `json:"blockedTasks"`
	RunTasks           []ReconciledRunTask           `json:"runTasks,omitempty"`
	PrunedRuns         []string                      `json:"prunedRuns,omitempty"`
	PrunedWorkers      []string                      `json:"prunedWorkers,omitempty"`
	PrunedPrefs        []string                      `json:"prunedPrefs,omitempty"`
	Quarantine         []QuarantineEntry             `json:"quarantine"`
	QuarantineCount    int                           `json:"quarantineCount"`
	PruneDryRun        []PruneDryRunReport           `json:"pruneDryRun,omitempty"`
	ChangesCount       int                           `json:"changesCount"`
	DestructiveActions int                           `json:"destructiveActions"`
}

var (
	hcListLiveAddresses = defaultHCListLiveAddresses
	isPIDAliveFunc      = defaultIsPIDAlive
)

func defaultHCListLiveAddresses() (map[string]bool, bool) {
	hcPath, err := exec.LookPath("hc")
	if err != nil || strings.TrimSpace(hcPath) == "" {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, hcPath, "ls", "--json").Output()
	if err != nil {
		return nil, false
	}
	var parsed hcListOutput
	if err := json.Unmarshal(out, &parsed); err != nil {
		return nil, false
	}
	live := make(map[string]bool, len(parsed.Terminals))
	for _, t := range parsed.Terminals {
		addr := strings.TrimSpace(t.Address)
		if addr == "" {
			continue
		}
		state := strings.ToLower(strings.TrimSpace(t.State))
		if state == "finished" || state == "exited" || state == "dead" || state == "closed" {
			continue
		}
		live[addr] = true
	}
	return live, true
}

func defaultIsPIDAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	err = proc.Signal(syscall.Signal(0))
	return err == nil || errors.Is(err, syscall.EPERM)
}

func isReconcilableActiveWorker(status string) bool {
	if isActiveWorkerStatus(status) {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "interrupted", "merged", "discarded", "cleaned", "done", "failed", "exited", "completed", "stopped", "":
		return false
	default:
		return true
	}
}

func isReleasedPortWorkerStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "interrupted", "merged", "discarded", "cleaned", "done", "failed", "exited", "completed", "stopped":
		return true
	default:
		return false
	}
}

func isTerminalLeadTaskStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "merged", "done", "discarded", "cancelled":
		return true
	default:
		return false
	}
}

func collectLeadProjectIDs(filterProjectID string, workers []WorkerRecord) []string {
	if strings.TrimSpace(filterProjectID) != "" {
		return []string{strings.TrimSpace(filterProjectID)}
	}
	seen := map[string]bool{}
	var ids []string
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		ids = append(ids, id)
	}
	for _, w := range workers {
		add(w.ProjectID)
	}
	leadsDir := filepath.Join(dataDir(), "leads")
	if entries, err := os.ReadDir(leadsDir); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			tasksFile := filepath.Join(leadsDir, e.Name(), "tasks.json")
			raw, err := os.ReadFile(tasksFile)
			if err != nil {
				continue
			}
			var doc LeadTasksDoc
			if err := json.Unmarshal(raw, &doc); err == nil && strings.TrimSpace(doc.ProjectID) != "" {
				add(doc.ProjectID)
			} else {
				add(e.Name())
			}
		}
	}
	sort.Strings(ids)
	return ids
}

func runReconcileLogic(projectID string, dryRun bool) (ReconcileSummary, error) {
	summary := ReconcileSummary{
		DryRun:             dryRun,
		ProjectID:          projectID,
		InterruptedWorkers: []ReconciledInterruptedWorker{},
		ReleasedPorts:      []ReconciledReleasedPort{},
		BlockedTasks:       []ReconciledBlockedTask{},
		Quarantine:         []QuarantineEntry{},
		DestructiveActions: 0,
	}

	docProjects := loadProjects()
	var repoRoots []string
	projectSpaces := map[string]bool{}
	for _, p := range docProjects.Projects {
		if projectID != "" && p.ID != projectID {
			continue
		}
		for _, sid := range p.SpaceIDs {
			projectSpaces[sid] = true
		}
		for _, f := range p.Folders {
			if strings.TrimSpace(f.Path) == "" {
				continue
			}
			if root, err := resolveGitRoot(f.Path); err == nil {
				repoRoots = append(repoRoots, root)
			}
		}
	}

	// Reuse existing non-destructive git worktree + state reconciliation.
	wtReport := reconcileWorkers(projectID, repoRoots, projectSpaces)
	summary.Quarantine = wtReport.Quarantine
	if summary.Quarantine == nil {
		summary.Quarantine = []QuarantineEntry{}
	}
	summary.QuarantineCount = len(summary.Quarantine)
	summary.PruneDryRun = wtReport.PruneDryRun

	liveAddrs, hcOK := hcListLiveAddresses()
	summary.HCAvailable = hcOK

	now := time.Now().UnixMilli()
	workerStatusByKey := map[string]string{}
	workerPIDByKey := map[string]int{}
	interruptedKeys := map[string]bool{}
	var allWorkers []WorkerRecord

	err := withFileLock(workersFile()+".lock", func() error {
		wdoc := loadWorkersUnlocked()
		dirty := false
		for i := range wdoc.Workers {
			w := &wdoc.Workers[i]
			allWorkers = append(allWorkers, *w)
			inScope := projectID == "" || w.ProjectID == projectID
			if inScope && hcOK && isReconcilableActiveWorker(w.WorkerStatus) && strings.TrimSpace(w.Address) != "" && !liveAddrs[strings.TrimSpace(w.Address)] {
				summary.InterruptedWorkers = append(summary.InterruptedWorkers, ReconciledInterruptedWorker{
					WorkerKey:    w.WorkerKey,
					ProjectID:    w.ProjectID,
					Address:      w.Address,
					PrevStatus:   w.WorkerStatus,
					WorktreePath: w.WorktreePath,
				})
				w.WorkerStatus = "interrupted"
				w.UpdatedAt = now
				dirty = true
			}
			workerStatusByKey[w.WorkerKey] = w.WorkerStatus
			if w.PID > 0 {
				workerPIDByKey[w.WorkerKey] = w.PID
			}
			if strings.EqualFold(strings.TrimSpace(w.WorkerStatus), "interrupted") {
				interruptedKeys[w.WorkerKey] = true
			}
		}
		if dirty && !dryRun {
			return saveWorkersUnlocked(wdoc)
		}
		return nil
	})
	if err != nil {
		return summary, err
	}

	// Release ports held by dead PIDs or terminated/interrupted/missing workers.
	err = withFileLock(portsFile()+".lock", func() error {
		pdoc := loadPortsUnlocked()
		if len(pdoc.Allocations) == 0 {
			return nil
		}
		keys := make([]string, 0, len(pdoc.Allocations))
		for k := range pdoc.Allocations {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		dirty := false
		for _, k := range keys {
			alloc := pdoc.Allocations[k]
			if projectID != "" && alloc.ProjectID != projectID {
				continue
			}
			reason := ""
			pid := alloc.PID
			if pid == 0 {
				pid = workerPIDByKey[alloc.WorkerKey]
			}
			if pid > 0 && !isPIDAliveFunc(pid) {
				reason = "pid_dead"
			} else if st, ok := workerStatusByKey[alloc.WorkerKey]; ok {
				if isReleasedPortWorkerStatus(st) {
					reason = "worker_" + strings.ToLower(strings.TrimSpace(st))
				}
			} else if strings.TrimSpace(alloc.WorkerKey) != "" {
				reason = "worker_missing"
			}
			if reason == "" {
				continue
			}
			summary.ReleasedPorts = append(summary.ReleasedPorts, ReconciledReleasedPort{
				WorkerKey: alloc.WorkerKey,
				ProjectID: alloc.ProjectID,
				PID:       pid,
				Start:     alloc.Start,
				End:       alloc.End,
				Reason:    reason,
			})
			delete(pdoc.Allocations, k)
			dirty = true
		}
		if dirty && !dryRun {
			return savePortsUnlocked(pdoc)
		}
		return nil
	})
	if err != nil {
		return summary, err
	}

	// Mark Lead tasks dependent on interrupted workers as blocked with structured reason.
	if len(interruptedKeys) > 0 {
		for _, pid := range collectLeadProjectIDs(projectID, allWorkers) {
			err := withFileLock(leadTasksPath(pid)+".lock", func() error {
				tdoc, exists := loadLeadTasksUnlocked(pid)
				if !exists || len(tdoc.Tasks) == 0 {
					return nil
				}
				dirty := false
				for i := range tdoc.Tasks {
					t := &tdoc.Tasks[i]
					wk := strings.TrimSpace(t.WorkerKey)
					if wk == "" || !interruptedKeys[wk] {
						continue
					}
					if isTerminalLeadTaskStatus(t.Status) {
						continue
					}
					reason := "worker_interrupted:" + wk
					if strings.EqualFold(strings.TrimSpace(t.Status), "blocked") && t.BlockedReason == reason {
						continue
					}
					summary.BlockedTasks = append(summary.BlockedTasks, ReconciledBlockedTask{
						ProjectID:     tdoc.ProjectID,
						TaskID:        t.ID,
						WorkerKey:     wk,
						PrevStatus:    t.Status,
						BlockedReason: reason,
					})
					t.Status = "blocked"
					t.BlockedReason = reason
					t.UpdatedAt = now
					dirty = true
				}
				if dirty && !dryRun {
					return saveLeadTasksUnlocked(tdoc)
				}
				return nil
			})
			if err != nil {
				return summary, err
			}
		}
	}

	if runTasks, err := reconcileRunsLogic(projectID, "", dryRun); err == nil && len(runTasks) > 0 {
		summary.RunTasks = runTasks
	}

	// Prune cancelled runs, discarded workers (without live worktrees), and orphan wk:* entries in project-prefs.json.
	prunedRuns, err := pruneCancelledRuns(projectID, dryRun)
	if err != nil {
		return summary, err
	}
	summary.PrunedRuns = prunedRuns

	prunedWorkers, liveWorkerKeys, err := pruneDiscardedWorkers(projectID, dryRun)
	if err != nil {
		return summary, err
	}
	summary.PrunedWorkers = prunedWorkers

	prunedPrefs, err := pruneOrphanWorkerPrefs(liveWorkerKeys, dryRun)
	if err != nil {
		return summary, err
	}
	summary.PrunedPrefs = prunedPrefs

	summary.ChangesCount = len(summary.InterruptedWorkers) + len(summary.ReleasedPorts) + len(summary.BlockedTasks) + len(summary.RunTasks) + len(summary.PrunedRuns) + len(summary.PrunedWorkers) + len(summary.PrunedPrefs)
	return summary, nil
}

func pruneCancelledRuns(projectID string, dryRun bool) ([]string, error) {
	var pruned []string
	err := withFileLock(runsFile()+".lock", func() error {
		doc := loadRunsUnlocked()
		if len(doc.Runs) == 0 {
			return nil
		}
		kept := make([]RunRecord, 0, len(doc.Runs))
		dirty := false
		for _, r := range doc.Runs {
			inScope := projectID == "" || r.ProjectID == projectID
			if inScope && strings.EqualFold(strings.TrimSpace(r.Status), runStatusCancelled) {
				hasRunning := false
				for _, t := range r.Tasks {
					if t.Status == taskStatusRunning {
						hasRunning = true
						break
					}
				}
				if !hasRunning {
					pruned = append(pruned, r.ID)
					dirty = true
					continue
				}
			}
			kept = append(kept, r)
		}
		if dirty && !dryRun {
			doc.Runs = kept
			return saveRunsUnlocked(doc)
		}
		return nil
	})
	return pruned, err
}

func pruneDiscardedWorkers(projectID string, dryRun bool) ([]string, map[string]bool, error) {
	var pruned []string
	liveKeys := map[string]bool{}
	err := withFileLock(workersFile()+".lock", func() error {
		wdoc := loadWorkersUnlocked()
		if len(wdoc.Workers) == 0 {
			return nil
		}
		kept := make([]WorkerRecord, 0, len(wdoc.Workers))
		dirty := false
		for _, w := range wdoc.Workers {
			inScope := projectID == "" || w.ProjectID == projectID
			isDiscarded := strings.EqualFold(strings.TrimSpace(w.WorkerStatus), "discarded")
			wtExists := false
			if wt := strings.TrimSpace(w.WorktreePath); wt != "" {
				if _, statErr := os.Stat(wt); statErr == nil {
					wtExists = true
				}
			}
			if inScope && isDiscarded && !wtExists {
				pruned = append(pruned, w.WorkerKey)
				dirty = true
				continue
			}
			liveKeys[w.WorkerKey] = true
			kept = append(kept, w)
		}
		if dirty && !dryRun {
			wdoc.Workers = kept
			return saveWorkersUnlocked(wdoc)
		}
		return nil
	})
	return pruned, liveKeys, err
}

func pruneOrphanWorkerPrefs(liveWorkerKeys map[string]bool, dryRun bool) ([]string, error) {
	var pruned []string
	err := withFileLock(projectPrefsFile()+".lock", func() error {
		raw, err := os.ReadFile(projectPrefsFile())
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil || doc == nil {
			return nil
		}
		sessions, ok := doc["sessions"].(map[string]any)
		if !ok || sessions == nil {
			return nil
		}
		dirty := false
		seenPruned := map[string]bool{}
		recordPruned := func(key string) {
			if !seenPruned[key] {
				seenPruned[key] = true
				pruned = append(pruned, key)
			}
		}
		for _, field := range []string{"settled", "snoozed", "unread", "seenAt"} {
			m, ok := sessions[field].(map[string]any)
			if !ok || len(m) == 0 {
				continue
			}
			for k := range m {
				if !strings.HasPrefix(k, "wk:") {
					continue
				}
				wk := strings.TrimPrefix(k, "wk:")
				if !liveWorkerKeys[wk] {
					delete(m, k)
					recordPruned(k)
					dirty = true
				}
			}
		}
		if pinned, ok := sessions["pinned"].([]any); ok && len(pinned) > 0 {
			keptPinned := make([]any, 0, len(pinned))
			for _, item := range pinned {
				if s, ok := item.(string); ok && strings.HasPrefix(s, "wk:") {
					wk := strings.TrimPrefix(s, "wk:")
					if !liveWorkerKeys[wk] {
						recordPruned(s)
						dirty = true
						continue
					}
				}
				keptPinned = append(keptPinned, item)
			}
			if dirty {
				sessions["pinned"] = keptPinned
			}
		}
		sort.Strings(pruned)
		if dirty && !dryRun {
			b, err := json.MarshalIndent(doc, "", "  ")
			if err != nil {
				return err
			}
			return writeAtomic(projectPrefsFile(), append(b, '\n'))
		}
		return nil
	})
	return pruned, err
}

func runReconcile(rest []string) int {
	var (
		dryRun  bool
		projArg string
	)
	for i := 0; i < len(rest); i++ {
		tok := rest[i]
		name := tok
		var inlineVal string
		hasInline := false
		if strings.HasPrefix(tok, "--") {
			if eq := strings.IndexByte(tok, '='); eq > 0 {
				name = tok[:eq]
				inlineVal = tok[eq+1:]
				hasInline = true
			}
		}
		switch name {
		case "--dry-run":
			dryRun = true
		case "--project", "-p":
			if hasInline {
				projArg = strings.TrimSpace(inlineVal)
			} else if i+1 < len(rest) {
				i++
				projArg = strings.TrimSpace(rest[i])
			} else {
				return outErr("usage", "Missing value for --project")
			}
		case "-h", "--help":
			return outOK(map[string]string{"usage": reconcileUsage}, reconcileUsage)
		default:
			if isFlagToken(tok) {
				return unknownFlagErr("reconcile", tok)
			}
			return outErr("usage", reconcileUsage)
		}
	}

	summary, err := runReconcileLogic(projArg, dryRun)
	if err != nil {
		return outErr("reconcile_failed", err.Error())
	}

	if agentMode {
		return outOK(summary, "")
	}

	var b strings.Builder
	modeLabel := "Reconcile"
	if summary.DryRun {
		modeLabel = "Reconcile (dry-run)"
	}
	b.WriteString(fmt.Sprintf("%s: %d change(s), %d quarantine item(s) (hc=%v)\n",
		modeLabel, summary.ChangesCount, summary.QuarantineCount, summary.HCAvailable))
	for _, w := range summary.InterruptedWorkers {
		b.WriteString(fmt.Sprintf("  - worker %s: %s -> interrupted (addr=%s)\n", w.WorkerKey, w.PrevStatus, w.Address))
	}
	for _, p := range summary.ReleasedPorts {
		b.WriteString(fmt.Sprintf("  - port %d-%d (%s): released (%s)\n", p.Start, p.End, p.WorkerKey, p.Reason))
	}
	for _, t := range summary.BlockedTasks {
		b.WriteString(fmt.Sprintf("  - task %s/%s: %s -> blocked (%s)\n", t.ProjectID, t.TaskID, t.PrevStatus, t.BlockedReason))
	}
	for _, rid := range summary.PrunedRuns {
		b.WriteString(fmt.Sprintf("  - run %s: pruned (cancelled)\n", rid))
	}
	for _, wk := range summary.PrunedWorkers {
		b.WriteString(fmt.Sprintf("  - worker %s: pruned (discarded)\n", wk))
	}
	for _, pk := range summary.PrunedPrefs {
		b.WriteString(fmt.Sprintf("  - pref %s: pruned (orphan worker)\n", pk))
	}
	for _, q := range summary.Quarantine {
		b.WriteString(fmt.Sprintf("  - quarantine [%s]: %s\n", q.Kind, q.Message))
	}
	return outOK(summary, b.String())
}
