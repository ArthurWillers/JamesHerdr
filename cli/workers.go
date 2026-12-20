package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const currentWorkersVersion = 1

type WorkerRecord struct {
	WorkerKey     string `json:"workerKey"`
	ProjectID     string `json:"projectId,omitempty"`
	Role          string `json:"role"`
	Task          string `json:"task,omitempty"`
	Mode            string `json:"mode,omitempty"`
	ParentAddress   string `json:"parentAddress,omitempty"`
	ParentSessionID string `json:"parentSessionId,omitempty"`
	ParentSpaceID   string `json:"parentSpaceId,omitempty"`
	Address         string `json:"address,omitempty"`
	SpaceID       string `json:"spaceId,omitempty"`
	CLI           string `json:"cli,omitempty"`
	Model         string `json:"model,omitempty"`
	RepoRoot      string `json:"repoRoot,omitempty"`
	BaseSHA       string `json:"baseSha,omitempty"`
	BaseBranch    string `json:"baseBranch,omitempty"`
	Branch        string `json:"branch,omitempty"`
	WorktreePath  string `json:"worktreePath,omitempty"`
	NoWorktree    bool   `json:"noWorktree,omitempty"`
	ProgressPath      string `json:"progressPath,omitempty"`
	Boundary          string `json:"boundary,omitempty"`
	Gate              string `json:"gate,omitempty"`
	PortStart         int    `json:"portStart,omitempty"`
	PortEnd           int    `json:"portEnd,omitempty"`
	PID               int    `json:"pid,omitempty"`
	PermissionLevel   string `json:"permissionLevel,omitempty"`
	SandboxMode       string `json:"sandboxMode,omitempty"`
	GateVerdict       string `json:"gateVerdict,omitempty"`
	GateExitCode      *int   `json:"gateExitCode,omitempty"`
	GateLogPath       string `json:"gateLogPath,omitempty"`
	GateHeadSHA       string `json:"gateHeadSha,omitempty"`
	GateRanAt         int64  `json:"gateRanAt,omitempty"`
	IntegrationBranch string `json:"integrationBranch,omitempty"`
	MergeCommitSHA    string `json:"mergeCommitSha,omitempty"`
	MergedAt          int64  `json:"mergedAt,omitempty"`
	ConversationID    string `json:"conversationId,omitempty"`
	ResumeCount       int    `json:"resumeCount,omitempty"`
	LastResumedAt     int64  `json:"lastResumedAt,omitempty"`
	HandoffCount      int    `json:"handoffCount,omitempty"`
	LastHandoffTo     string `json:"lastHandoffTo,omitempty"`
	LastHandoffAt     int64  `json:"lastHandoffAt,omitempty"`
	WorkerStatus      string `json:"workerStatus"`
	RequestID     string `json:"requestId,omitempty"`
	CreatedAt     int64  `json:"createdAt"`
	UpdatedAt     int64  `json:"updatedAt"`
}

type WorkersDoc struct {
	Version int            `json:"version"`
	Workers []WorkerRecord `json:"workers"`
}

func workersFile() string {
	return filepath.Join(dataDir(), "workers.json")
}

func withFileLock(lockPath string, fn func() error) error {
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }()
	return fn()
}

func loadWorkersUnlocked() WorkersDoc {
	ensureDirs()
	raw, err := os.ReadFile(workersFile())
	if err != nil {
		return WorkersDoc{Version: currentWorkersVersion, Workers: []WorkerRecord{}}
	}
	var doc WorkersDoc
	if err := json.Unmarshal(raw, &doc); err != nil || doc.Version < 0 {
		return WorkersDoc{Version: currentWorkersVersion, Workers: []WorkerRecord{}}
	}
	if doc.Version == 0 {
		doc.Version = currentWorkersVersion
	}
	if doc.Workers == nil {
		doc.Workers = []WorkerRecord{}
	}
	return doc
}

func loadWorkers() WorkersDoc {
	var doc WorkersDoc
	_ = withFileLock(workersFile()+".lock", func() error {
		doc = loadWorkersUnlocked()
		return nil
	})
	if doc.Workers == nil {
		doc.Workers = []WorkerRecord{}
	}
	return doc
}

func saveWorkersUnlocked(doc WorkersDoc) error {
	ensureDirs()
	if doc.Version < currentWorkersVersion {
		doc.Version = currentWorkersVersion
	}
	if doc.Workers == nil {
		doc.Workers = []WorkerRecord{}
	}
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomicMode(workersFile(), append(b, '\n'), 0o600)
}

func saveWorkers(doc WorkersDoc) error {
	return withFileLock(workersFile()+".lock", func() error {
		return saveWorkersUnlocked(doc)
	})
}

func upsertWorker(rec WorkerRecord) error {
	now := time.Now().UnixMilli()
	if rec.CreatedAt == 0 {
		rec.CreatedAt = now
	}
	rec.UpdatedAt = now
	return withFileLock(workersFile()+".lock", func() error {
		doc := loadWorkersUnlocked()
		updated := false
		for i := range doc.Workers {
			if doc.Workers[i].WorkerKey == rec.WorkerKey {
				if doc.Workers[i].CreatedAt > 0 {
					rec.CreatedAt = doc.Workers[i].CreatedAt
				}
				doc.Workers[i] = rec
				updated = true
				break
			}
		}
		if !updated {
			doc.Workers = append(doc.Workers, rec)
		}
		return saveWorkersUnlocked(doc)
	})
}

func updateWorkerStatus(workerKey, status string) error {
	return withFileLock(workersFile()+".lock", func() error {
		doc := loadWorkersUnlocked()
		for i := range doc.Workers {
			if doc.Workers[i].WorkerKey == workerKey {
				doc.Workers[i].WorkerStatus = status
				doc.Workers[i].UpdatedAt = time.Now().UnixMilli()
				return saveWorkersUnlocked(doc)
			}
		}
		return nil
	})
}

func updateWorkerPID(workerKey string, pid int) (bool, error) {
	found := false
	err := withFileLock(workersFile()+".lock", func() error {
		doc := loadWorkersUnlocked()
		for i := range doc.Workers {
			if doc.Workers[i].WorkerKey == workerKey {
				doc.Workers[i].PID = pid
				doc.Workers[i].UpdatedAt = time.Now().UnixMilli()
				found = true
				return saveWorkersUnlocked(doc)
			}
		}
		return nil
	})
	if err != nil || !found {
		return found, err
	}
	// Release workers lock before acquiring ports lock to match reconcile lock ordering.
	err = withFileLock(portsFile()+".lock", func() error {
		pdoc := loadPortsUnlocked()
		alloc, ok := pdoc.Allocations[workerKey]
		if !ok {
			return nil
		}
		alloc.PID = pid
		pdoc.Allocations[workerKey] = alloc
		return savePortsUnlocked(pdoc)
	})
	return found, err
}

func findWorkerByKey(workerKey string) (*WorkerRecord, bool) {
	doc := loadWorkers()
	for i := range doc.Workers {
		if doc.Workers[i].WorkerKey == workerKey {
			cp := doc.Workers[i]
			return &cp, true
		}
	}
	return nil, false
}

func workersForProject(projectID string) []WorkerRecord {
	doc := loadWorkers()
	out := []WorkerRecord{}
	for _, w := range doc.Workers {
		if projectID == "" || w.ProjectID == projectID {
			out = append(out, w)
		}
	}
	return out
}

const agentWorkersUsage = "Usage: james-herdr agent workers [--project P] [--repo PATH] [--all]"

type ReconciledWorker struct {
	WorkerRecord
	AgentAddress string            `json:"agentAddress,omitempty"`
	AgentStatus  string            `json:"agentStatus,omitempty"`
	Worktree     *gitWorktreeEntry `json:"worktree,omitempty"`
	LockValid    bool              `json:"lockValid"`
	Quarantined  bool              `json:"quarantined"`
	Issues       []string          `json:"issues,omitempty"`
}

type QuarantineEntry struct {
	Kind         string `json:"kind"` // prunable_worktree | orphan_worktree | missing_worktree | lock_mismatch | state_divergence
	WorkerKey    string `json:"workerKey,omitempty"`
	AgentAddress string `json:"agentAddress,omitempty"`
	RepoRoot     string `json:"repoRoot,omitempty"`
	WorktreePath string `json:"worktreePath,omitempty"`
	Branch       string `json:"branch,omitempty"`
	LockReason   string `json:"lockReason,omitempty"`
	Message      string `json:"message"`
	SuggestedCmd string `json:"suggestedCmd,omitempty"`
}

type PruneDryRunReport struct {
	RepoRoot string `json:"repoRoot"`
	Command  string `json:"command"`
	Output   string `json:"output"`
}

type WorkersReconcileReport struct {
	ProjectID          string              `json:"projectId,omitempty"`
	Workers            []ReconciledWorker  `json:"workers"`
	Quarantine         []QuarantineEntry   `json:"quarantine"`
	QuarantineCount    int                 `json:"quarantineCount"`
	PruneDryRun        []PruneDryRunReport `json:"pruneDryRun,omitempty"`
	DestructiveActions int                 `json:"destructiveActions"`
}

func expectedJHLockReason(rec WorkerRecord) string {
	reason := "jh:" + rec.WorkerKey
	if strings.TrimSpace(rec.RequestID) != "" {
		reason += ":" + strings.TrimSpace(rec.RequestID)
	}
	return reason
}

func parseJHLockReason(reason string) (workerKey string, reqID string, ok bool) {
	r := strings.TrimSpace(reason)
	if !strings.HasPrefix(r, "jh:") {
		return "", "", false
	}
	rest := strings.TrimPrefix(r, "jh:")
	if rest == "" {
		return "", "", false
	}
	parts := strings.SplitN(rest, ":", 2)
	workerKey = strings.TrimSpace(parts[0])
	if workerKey == "" {
		return "", "", false
	}
	if len(parts) == 2 {
		reqID = strings.TrimSpace(parts[1])
	}
	return workerKey, reqID, true
}

func parseGitWorktreesPorcelainZ(repoRoot string) ([]gitWorktreeEntry, error) {
	out, stderr, err := gitExec(repoRoot, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, fmt.Errorf("git worktree list --porcelain -z failed: %s", strings.TrimSpace(stderr))
	}
	var entries []gitWorktreeEntry
	var cur *gitWorktreeEntry
	flush := func() {
		if cur != nil && cur.Path != "" {
			entries = append(entries, *cur)
		}
		cur = nil
	}
	for _, tok := range strings.Split(out, "\x00") {
		if tok == "" {
			flush()
			continue
		}
		switch {
		case strings.HasPrefix(tok, "worktree "):
			flush()
			cur = &gitWorktreeEntry{
				RepoRoot: repoRoot,
				Path:     strings.TrimPrefix(tok, "worktree "),
			}
		case cur == nil:
			continue
		case strings.HasPrefix(tok, "HEAD "):
			cur.Head = strings.TrimPrefix(tok, "HEAD ")
		case strings.HasPrefix(tok, "branch "):
			b := strings.TrimPrefix(tok, "branch ")
			cur.Branch = strings.TrimPrefix(b, "refs/heads/")
		case tok == "bare":
			cur.Bare = true
		case tok == "detached":
			cur.Detached = true
		case tok == "locked":
			cur.Locked = true
		case strings.HasPrefix(tok, "locked "):
			cur.Locked = true
			cur.LockMsg = strings.TrimPrefix(tok, "locked ")
		case tok == "prunable":
			cur.Prunable = true
		case strings.HasPrefix(tok, "prunable "):
			cur.Prunable = true
			cur.PrunableMsg = strings.TrimPrefix(tok, "prunable ")
		}
	}
	flush()
	return entries, nil
}

func isTerminalCleanedWorkerStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "merged", "discarded", "cleaned":
		return true
	default:
		return false
	}
}

func reconcileWorkers(projectID string, extraRepoRoots []string, projectSpaces map[string]bool) WorkersReconcileReport {
	records := workersForProject(projectID)
	st := loadState()

	repoSet := map[string]bool{}
	var repoList []string
	addRepo := func(r string) {
		r = strings.TrimSpace(r)
		if r == "" {
			return
		}
		c := filepath.Clean(expandHome(r))
		if !repoSet[c] {
			repoSet[c] = true
			repoList = append(repoList, c)
		}
	}
	for _, r := range extraRepoRoots {
		addRepo(r)
	}
	for _, w := range records {
		addRepo(w.RepoRoot)
	}
	sort.Strings(repoList)

	wtByPath := map[string]gitWorktreeEntry{}
	var allWorktrees []gitWorktreeEntry
	var pruneReports []PruneDryRunReport

	for _, repo := range repoList {
		entries, err := parseGitWorktreesPorcelainZ(repo)
		if err != nil {
			continue
		}
		hasPrunable := false
		for _, e := range entries {
			wtByPath[filepath.Clean(e.Path)] = e
			allWorktrees = append(allWorktrees, e)
			if e.Prunable {
				hasPrunable = true
			}
		}
		if hasPrunable {
			dryOut, dryErr, _ := gitExec(repo, "worktree", "prune", "--dry-run", "--verbose")
			combined := strings.TrimSpace(dryOut)
			if combined == "" {
				combined = strings.TrimSpace(dryErr)
			}
			pruneReports = append(pruneReports, PruneDryRunReport{
				RepoRoot: repo,
				Command:  fmt.Sprintf("git -C %s worktree prune --dry-run --verbose", repo),
				Output:   combined,
			})
		}
	}

	matchedWorktrees := map[string]bool{}
	matchedAgents := map[string]bool{}
	reconciled := make([]ReconciledWorker, 0, len(records))
	quarantine := []QuarantineEntry{}

	for _, w := range records {
		rw := ReconciledWorker{WorkerRecord: w}
		if a := findMatchingAgentInState(st, w); a != nil {
			rw.AgentAddress = a.Address
			rw.AgentStatus = a.Status
			matchedAgents[a.Address] = true
			if (a.Branch != "" && w.Branch != "" && a.Branch != w.Branch) ||
				(a.WorktreePath != "" && w.WorktreePath != "" && filepath.Clean(a.WorktreePath) != filepath.Clean(w.WorktreePath)) {
				rw.Issues = append(rw.Issues, "state_divergence")
				rw.Quarantined = true
				quarantine = append(quarantine, QuarantineEntry{
					Kind:         "state_divergence",
					WorkerKey:    w.WorkerKey,
					AgentAddress: a.Address,
					RepoRoot:     w.RepoRoot,
					WorktreePath: w.WorktreePath,
					Branch:       w.Branch,
					Message:      fmt.Sprintf("state.json agent %s disagrees with workers.json on branch/worktree (state branch=%q wt=%q vs worker branch=%q wt=%q)", a.Address, a.Branch, a.WorktreePath, w.Branch, w.WorktreePath),
				})
			}
		}

		cleanWT := ""
		if w.WorktreePath != "" {
			cleanWT = filepath.Clean(w.WorktreePath)
		}
		wt, hasWT := wtByPath[cleanWT]
		if hasWT {
			matchedWorktrees[cleanWT] = true
			wtCopy := wt
			rw.Worktree = &wtCopy
		}

		if !isTerminalCleanedWorkerStatus(w.WorkerStatus) && !w.NoWorktree {
			_, statErr := os.Stat(w.WorktreePath)
			if !hasWT || statErr != nil {
				rw.Issues = append(rw.Issues, "missing_worktree")
				rw.Quarantined = true
				quarantine = append(quarantine, QuarantineEntry{
					Kind:         "missing_worktree",
					WorkerKey:    w.WorkerKey,
					RepoRoot:     w.RepoRoot,
					WorktreePath: w.WorktreePath,
					Branch:       w.Branch,
					Message:      fmt.Sprintf("Active worker %s worktree is missing from git or disk: %s", w.WorkerKey, w.WorktreePath),
				})
			} else if wt.Prunable {
				rw.Issues = append(rw.Issues, "prunable_worktree")
				rw.Quarantined = true
				quarantine = append(quarantine, QuarantineEntry{
					Kind:         "prunable_worktree",
					WorkerKey:    w.WorkerKey,
					RepoRoot:     wt.RepoRoot,
					WorktreePath: wt.Path,
					Branch:       wt.Branch,
					LockReason:   wt.LockMsg,
					Message:      fmt.Sprintf("Worker %s worktree is marked prunable by git (%s)", w.WorkerKey, wt.PrunableMsg),
					SuggestedCmd: fmt.Sprintf("git -C %s worktree prune --dry-run --verbose", wt.RepoRoot),
				})
			} else {
				expected := expectedJHLockReason(w)
				parsedKey, _, parsedOK := parseJHLockReason(wt.LockMsg)
				lockMatches := wt.Locked && (wt.LockMsg == expected || (w.RequestID == "" && parsedOK && parsedKey == w.WorkerKey))
				rw.LockValid = lockMatches
				if !lockMatches {
					rw.Issues = append(rw.Issues, "lock_mismatch")
					rw.Quarantined = true
					quarantine = append(quarantine, QuarantineEntry{
						Kind:         "lock_mismatch",
						WorkerKey:    w.WorkerKey,
						RepoRoot:     wt.RepoRoot,
						WorktreePath: wt.Path,
						Branch:       wt.Branch,
						LockReason:   wt.LockMsg,
						Message:      fmt.Sprintf("Worker %s worktree lock mismatch (locked=%v reason=%q, expected=%q)", w.WorkerKey, wt.Locked, wt.LockMsg, expected),
					})
				}
			}
		}
		reconciled = append(reconciled, rw)
	}

	// Detect untracked prunable or orphan jh/* worktrees (non-destructive).
	for _, wt := range allWorktrees {
		cleanWT := filepath.Clean(wt.Path)
		if matchedWorktrees[cleanWT] {
			continue
		}
		if cleanWT == filepath.Clean(wt.RepoRoot) {
			continue
		}
		parsedKey, _, isJHLock := parseJHLockReason(wt.LockMsg)
		if wt.Prunable {
			quarantine = append(quarantine, QuarantineEntry{
				Kind:         "prunable_worktree",
				WorkerKey:    parsedKey,
				RepoRoot:     wt.RepoRoot,
				WorktreePath: wt.Path,
				Branch:       wt.Branch,
				LockReason:   wt.LockMsg,
				Message:      fmt.Sprintf("Untracked worktree %s is marked prunable by git (%s)", wt.Path, wt.PrunableMsg),
				SuggestedCmd: fmt.Sprintf("git -C %s worktree prune --dry-run --verbose", wt.RepoRoot),
			})
		} else if isJHLock || strings.HasPrefix(wt.Branch, "jh/") {
			quarantine = append(quarantine, QuarantineEntry{
				Kind:         "orphan_worktree",
				WorkerKey:    parsedKey,
				RepoRoot:     wt.RepoRoot,
				WorktreePath: wt.Path,
				Branch:       wt.Branch,
				LockReason:   wt.LockMsg,
				Message:      fmt.Sprintf("Orphan JamesHerdr worktree %s (branch %s, lock %q) has no record in workers.json", wt.Path, wt.Branch, wt.LockMsg),
			})
		}
	}

	// Detect state.json worker agents with no matching record in workers.json.
	for _, a := range st.Agents {
		if matchedAgents[a.Address] {
			continue
		}
		if a.WorkerKey == "" && !(a.WorktreePath != "" && strings.HasPrefix(a.Branch, "jh/")) {
			continue
		}
		if projectID != "" && len(projectSpaces) > 0 && a.Space != "" && !projectSpaces[a.Space] {
			continue
		}
		quarantine = append(quarantine, QuarantineEntry{
			Kind:         "state_divergence",
			WorkerKey:    a.WorkerKey,
			AgentAddress: a.Address,
			WorktreePath: a.WorktreePath,
			Branch:       a.Branch,
			Message:      fmt.Sprintf("state.json references worker agent %s (workerKey=%q) with no entry in workers.json", a.Address, a.WorkerKey),
		})
	}

	return WorkersReconcileReport{
		ProjectID:          projectID,
		Workers:            reconciled,
		Quarantine:         quarantine,
		QuarantineCount:    len(quarantine),
		PruneDryRun:        pruneReports,
		DestructiveActions: 0,
	}
}

func runAgentWorkers(rest []string) int {
	var (
		projArg      string
		repoArg      string
		workerKeyArg string
		pidArg       int
		hasPIDFlag   bool
		showAll      bool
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
		case "--project", "-p":
			if hasInline {
				projArg = strings.TrimSpace(inlineVal)
			} else if i+1 < len(rest) {
				i++
				projArg = strings.TrimSpace(rest[i])
			} else {
				return outErr("usage", "Missing value for --project")
			}
		case "--repo":
			if hasInline {
				repoArg = strings.TrimSpace(inlineVal)
			} else if i+1 < len(rest) {
				i++
				repoArg = strings.TrimSpace(rest[i])
			} else {
				return outErr("usage", "Missing value for --repo")
			}
		case "--worker":
			if hasInline {
				workerKeyArg = strings.TrimSpace(inlineVal)
			} else if i+1 < len(rest) {
				i++
				workerKeyArg = strings.TrimSpace(rest[i])
			} else {
				return outErr("usage", "Missing value for --worker")
			}
		case "--pid":
			rawPID := ""
			if hasInline {
				rawPID = strings.TrimSpace(inlineVal)
			} else if i+1 < len(rest) {
				i++
				rawPID = strings.TrimSpace(rest[i])
			} else {
				return outErr("usage", "Missing value for --pid")
			}
			p, err := strconv.Atoi(rawPID)
			if err != nil || p <= 0 {
				return outErr("usage", fmt.Sprintf("Invalid --pid value %q (must be positive integer)", rawPID))
			}
			pidArg = p
			hasPIDFlag = true
		case "--all":
			showAll = true
		default:
			if isFlagToken(tok) {
				return unknownFlagErr("agent workers", tok)
			}
		}
	}

	if hasPIDFlag || workerKeyArg != "" {
		if workerKeyArg == "" || !hasPIDFlag {
			return outErr("usage", "Both --worker <key> and --pid <pid> are required to record a worker PID.")
		}
		found, err := updateWorkerPID(workerKeyArg, pidArg)
		if err != nil {
			return outErr("worker_pid_failed", err.Error())
		}
		if !found {
			return outErr("not_found", fmt.Sprintf("Worker not found: %s", workerKeyArg))
		}
		return outOK(map[string]any{"workerKey": workerKeyArg, "pid": pidArg}, fmt.Sprintf("Recorded PID %d for worker %s", pidArg, workerKeyArg))
	}

	doc := loadProjects()
	st := loadState()
	var proj *Project
	if projArg != "" {
		idx := findProjectIdx(doc, projArg)
		if idx < 0 {
			return outErr("not_found", fmt.Sprintf("Project not found: %s", projArg))
		}
		proj = &doc.Projects[idx]
	} else if !showAll {
		proj = resolveProject(doc, st, "", "")
	}

	var projID string
	var repoRoots []string
	projectSpaces := map[string]bool{}
	if proj != nil {
		projID = proj.ID
		for _, sid := range proj.SpaceIDs {
			projectSpaces[sid] = true
		}
		for _, f := range proj.Folders {
			if strings.TrimSpace(f.Path) == "" {
				continue
			}
			if root, err := resolveGitRoot(f.Path); err == nil {
				repoRoots = append(repoRoots, root)
			}
		}
	} else if showAll {
		for _, p := range doc.Projects {
			for _, f := range p.Folders {
				if strings.TrimSpace(f.Path) == "" {
					continue
				}
				if root, err := resolveGitRoot(f.Path); err == nil {
					repoRoots = append(repoRoots, root)
				}
			}
		}
	}
	if repoArg != "" {
		root, err := resolveGitRoot(repoArg)
		if err != nil {
			return outErr("not_git_repo", err.Error())
		}
		repoRoots = append(repoRoots, root)
	}

	report := reconcileWorkers(projID, repoRoots, projectSpaces)

	if agentMode {
		return outOK(report, "")
	}

	var b strings.Builder
	if len(report.Workers) == 0 {
		b.WriteString("(no workers registered)\n")
	} else {
		for _, w := range report.Workers {
			qFlag := ""
			if w.Quarantined {
				qFlag = " [QUARANTINE: " + strings.Join(w.Issues, ",") + "]"
			}
			b.WriteString(fmt.Sprintf("%-16s  %-11s  %-12s  %-24s  %s%s\n", w.WorkerKey, w.WorkerStatus, w.Role, w.Branch, w.WorktreePath, qFlag))
		}
	}
	if len(report.Quarantine) > 0 {
		b.WriteString(fmt.Sprintf("\nQuarantine (%d divergences, non-destructive):\n", len(report.Quarantine)))
		for _, q := range report.Quarantine {
			b.WriteString(fmt.Sprintf("  - [%s] %s\n", q.Kind, q.Message))
			if q.SuggestedCmd != "" {
				b.WriteString(fmt.Sprintf("    dry-run: %s\n", q.SuggestedCmd))
			}
		}
	}
	return outOK(report, b.String())
}
