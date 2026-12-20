package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const agentMergeWorkerUsage = `Usage: james-herdr agent merge-worker <worker-key> [--integration BRANCH | --target BRANCH] [--strategy merge|squash] [--cleanup] [--reviewer-cli CLI] [--reviewer-verdict approved|rejected] [--reviewer-cmd CMD] [--boundary PATHS] [--allow-missing-scanner] [--commit-msg MSG] [--gate-timeout SEC] [--request-id ID] [--dry-run]`

var secretScanLookPath = exec.LookPath

type MergeCheckItem struct {
	Name    string         `json:"name"`
	Status  string         `json:"status"` // pass | fail | unverified | warn | skipped
	Message string         `json:"message"`
	Details map[string]any `json:"details,omitempty"`
}

type CleanupGateReport struct {
	Passed   bool           `json:"passed"`
	Method   string         `json:"method,omitempty"`
	Message  string         `json:"message"`
	Details  map[string]any `json:"details,omitempty"`
}

type MergeCleanupReport struct {
	Requested     bool              `json:"requested"`
	Completed     bool              `json:"completed"`
	PortsReleased bool              `json:"portsReleased,omitempty"`
	Gate1Worktree CleanupGateReport `json:"gate1Worktree"`
	Gate2Branch   CleanupGateReport `json:"gate2Branch"`
}

func shortSHA(sha string) string {
	s := strings.TrimSpace(sha)
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

func mergeLockFile(repoRoot string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(repoRoot)))
	return filepath.Join(dataDir(), "locks", "merge-"+hex.EncodeToString(sum[:8])+".lock")
}

func defaultIntegrationBranch(baseBranch string) string {
	b := strings.TrimSpace(baseBranch)
	if b == "" {
		b = "main"
	}
	b = strings.TrimPrefix(b, "refs/heads/")
	if strings.HasPrefix(b, "jh/integration/") {
		return b
	}
	return "jh/integration/" + b
}

func gitExecHooks(dir string, allowHooks bool, args ...string) (string, string, error) {
	if allowHooks {
		return gitExec(dir, args...)
	}
	full := make([]string, 0, len(args)+2)
	full = append(full, "-c", "core.hooksPath=/dev/null")
	full = append(full, args...)
	return gitExec(dir, full...)
}

func projectAllowsAgentGitHooks(projectID string) bool {
	if strings.TrimSpace(projectID) == "" {
		return false
	}
	pdoc := loadProjects()
	if idx := findProjectIdx(pdoc, projectID); idx >= 0 {
		return pdoc.Projects[idx].AllowAgentGitHooks
	}
	return false
}

func gitBranchExists(repoRoot, branch string) bool {
	_, _, err := gitExec(repoRoot, "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	return err == nil
}

func gitCurrentBranch(dir string) string {
	out, _, err := gitExec(dir, "symbolic-ref", "--short", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func gitRevParse(dir, ref string) (string, error) {
	out, stderr, err := gitExec(dir, "rev-parse", ref)
	if err != nil {
		return "", fmt.Errorf("git rev-parse %s failed: %s", ref, strings.TrimSpace(stderr))
	}
	return strings.TrimSpace(out), nil
}

func gitExecTimeout(dir string, timeout time.Duration, args ...string) (string, string, int, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	timedOut := ctx.Err() == context.DeadlineExceeded
	code := 0
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			code = exitErr.ExitCode()
		} else {
			code = 1
		}
	}
	return stdout.String(), stderr.String(), code, timedOut
}

func parseBoundaryPatterns(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		p := strings.TrimSpace(filepath.ToSlash(part))
		p = strings.TrimPrefix(p, "./")
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func fileMatchesBoundary(filePath string, patterns []string) bool {
	f := strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(filePath)), "./")
	for _, pat := range patterns {
		if pat == "*" || pat == "**" {
			return true
		}
		if strings.HasSuffix(pat, "/") {
			if strings.HasPrefix(f, pat) {
				return true
			}
			continue
		}
		if f == pat || strings.HasPrefix(f, pat+"/") {
			return true
		}
		if ok, err := filepath.Match(pat, f); err == nil && ok {
			return true
		}
		if ok, err := filepath.Match(pat, filepath.Base(f)); err == nil && ok {
			return true
		}
	}
	return false
}

func checkBoundaryCompliance(repoRoot, baseSHA, headSHA, boundaryRaw string) MergeCheckItem {
	patterns := parseBoundaryPatterns(boundaryRaw)
	if len(patterns) == 0 {
		return MergeCheckItem{
			Name:    "boundary_check",
			Status:  "skipped",
			Message: "no boundary restrictions configured",
		}
	}
	out, stderr, err := gitExec(repoRoot, "diff", "--name-only", baseSHA+".."+headSHA)
	if err != nil {
		return MergeCheckItem{
			Name:    "boundary_check",
			Status:  "fail",
			Message: fmt.Sprintf("failed to inspect changed files: %s", strings.TrimSpace(stderr)),
		}
	}
	var changed, violations []string
	for _, line := range strings.Split(out, "\n") {
		f := strings.TrimSpace(line)
		if f == "" {
			continue
		}
		changed = append(changed, f)
		if !fileMatchesBoundary(f, patterns) {
			violations = append(violations, f)
		}
	}
	if len(violations) > 0 {
		return MergeCheckItem{
			Name:    "boundary_check",
			Status:  "fail",
			Message: fmt.Sprintf("%d file(s) outside allowed boundary", len(violations)),
			Details: map[string]any{
				"boundary":   patterns,
				"changed":    changed,
				"violations": violations,
			},
		}
	}
	return MergeCheckItem{
		Name:    "boundary_check",
		Status:  "pass",
		Message: fmt.Sprintf("all %d changed file(s) within allowed boundary", len(changed)),
		Details: map[string]any{
			"boundary": patterns,
			"changed":  changed,
		},
	}
}

func isHarnessLocalStatePath(p string) bool {
	norm := strings.ToLower(strings.TrimSpace(filepath.ToSlash(p)))
	if norm == "" {
		return false
	}
	if strings.HasSuffix(norm, "/settings.local.json") || norm == ".claude/settings.local.json" {
		return true
	}
	for _, prefix := range []string{".claude/", ".codex/", ".gemini/", ".opencode/"} {
		if strings.HasPrefix(norm, prefix) && (strings.Contains(norm, "local") || strings.HasSuffix(norm, ".db") || strings.HasSuffix(norm, ".jsonl") || strings.Contains(norm, "auth") || strings.Contains(norm, "session")) {
			return true
		}
	}
	return false
}

func checkSecretScanRange(repoRoot, baseSHA, headSHA string, allowMissing bool) MergeCheckItem {
	rangeSpec := baseSHA + ".." + headSHA
	// Always block harness local state files in the commit range (even if gitleaks is absent).
	if filesOut, _, err := gitExec(repoRoot, "diff", "--name-only", rangeSpec); err == nil {
		var blockedHarnessFiles []string
		for _, line := range strings.Split(strings.TrimSpace(filesOut), "\n") {
			f := strings.TrimSpace(line)
			if f != "" && isHarnessLocalStatePath(f) {
				blockedHarnessFiles = append(blockedHarnessFiles, f)
			}
		}
		if len(blockedHarnessFiles) > 0 {
			return MergeCheckItem{
				Name:    "secret_scan",
				Status:  "fail",
				Message: fmt.Sprintf("harness local state file(s) found in range %s: %s", rangeSpec, strings.Join(blockedHarnessFiles, ", ")),
				Details: map[string]any{
					"range":        rangeSpec,
					"blockedFiles": blockedHarnessFiles,
				},
			}
		}
	}

	gitleaksPath, err := secretScanLookPath("gitleaks")
	if err != nil || strings.TrimSpace(gitleaksPath) == "" {
		if allowMissing {
			return MergeCheckItem{
				Name:    "secret_scan",
				Status:  "warn",
				Message: "gitleaks not found in PATH; allowed via --allow-missing-scanner",
				Details: map[string]any{
					"range":   rangeSpec,
					"scanner": "gitleaks",
					"present": false,
				},
			}
		}
		return MergeCheckItem{
			Name:    "secret_scan",
			Status:  "unverified",
			Message: "gitleaks not found in PATH — secret scan unverified (merge blocked; install gitleaks or pass --allow-missing-scanner for disposable test repos)",
			Details: map[string]any{
				"range":   rangeSpec,
				"scanner": "gitleaks",
				"present": false,
			},
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, gitleaksPath, "detect", "--source", repoRoot, "--log-opts", rangeSpec, "--no-banner", "--redact", "--exit-code", "1")
	outBytes, runErr := cmd.CombinedOutput()
	if ctx.Err() == context.DeadlineExceeded {
		return MergeCheckItem{
			Name:    "secret_scan",
			Status:  "fail",
			Message: "gitleaks secret scan timed out",
			Details: map[string]any{
				"range":   rangeSpec,
				"scanner": gitleaksPath,
			},
		}
	}
	if runErr != nil {
		exitCode := 1
		if ee, ok := runErr.(*exec.ExitError); ok {
			exitCode = ee.ExitCode()
		}
		return MergeCheckItem{
			Name:    "secret_scan",
			Status:  "fail",
			Message: fmt.Sprintf("gitleaks detected potential secrets or failed (exit=%d)", exitCode),
			Details: map[string]any{
				"range":    rangeSpec,
				"scanner":  gitleaksPath,
				"exitCode": exitCode,
				"summary":  strings.TrimSpace(string(outBytes)),
			},
		}
	}
	return MergeCheckItem{
		Name:    "secret_scan",
		Status:  "pass",
		Message: fmt.Sprintf("gitleaks clean for range %s", rangeSpec),
		Details: map[string]any{
			"range":   rangeSpec,
			"scanner": gitleaksPath,
			"present": true,
		},
	}
}

func checkReviewerDetached(rec WorkerRecord, workerHeadSHA, reviewerCLI, reviewerVerdict, reviewerCmd string) MergeCheckItem {
	workerCLI := strings.ToLower(strings.TrimSpace(rec.CLI))
	revCLI := strings.ToLower(strings.TrimSpace(reviewerCLI))
	if revCLI == "" {
		if workerCLI != "" {
			if workerCLI != "codex" {
				revCLI = "codex"
			} else {
				revCLI = "claude"
			}
		} else {
			revCLI = "independent-reviewer"
		}
	}
	if workerCLI != "" && revCLI == workerCLI {
		return MergeCheckItem{
			Name:    "reviewer_different_harness_detached",
			Status:  "fail",
			Message: fmt.Sprintf("reviewer harness (%s) must differ from worker harness (%s)", revCLI, workerCLI),
			Details: map[string]any{
				"workerCli":   workerCLI,
				"reviewerCli": revCLI,
			},
		}
	}

	reviewWT, err := os.MkdirTemp("", "jh-review-"+rec.WorkerKey+"-*")
	if err != nil {
		return MergeCheckItem{
			Name:    "reviewer_different_harness_detached",
			Status:  "fail",
			Message: fmt.Sprintf("failed to create temp dir for detached reviewer worktree: %v", err),
		}
	}
	// Remove the empty dir so git worktree add can create it cleanly.
	_ = os.RemoveAll(reviewWT)

	if _, stderr, err := gitExec(rec.RepoRoot, "worktree", "add", "--detach", reviewWT, workerHeadSHA); err != nil {
		return MergeCheckItem{
			Name:    "reviewer_different_harness_detached",
			Status:  "fail",
			Message: fmt.Sprintf("failed to create detached reviewer worktree: %s", strings.TrimSpace(stderr)),
			Details: map[string]any{
				"workerCli":   workerCLI,
				"reviewerCli": revCLI,
				"headSha":     workerHeadSHA,
			},
		}
	}
	defer func() {
		_, _, _ = gitExec(rec.RepoRoot, "worktree", "remove", "--force", reviewWT)
		_ = os.RemoveAll(reviewWT)
	}()

	// Verify detached HEAD in reviewWT.
	_, _, symErr := gitExec(reviewWT, "symbolic-ref", "-q", "HEAD")
	isDetached := symErr != nil
	reviewHead, _ := gitRevParse(reviewWT, "HEAD")

	details := map[string]any{
		"workerCli":   workerCLI,
		"reviewerCli": revCLI,
		"detached":    isDetached,
		"headSha":     reviewHead,
		"reviewPath":  reviewWT,
	}

	if strings.TrimSpace(reviewerCmd) != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "sh", "-c", reviewerCmd)
		cmd.Dir = reviewWT
		cmd.Env = append(os.Environ(),
			"JAMES_WORKER_KEY="+rec.WorkerKey,
			"JAMES_WORKER_CLI="+workerCLI,
			"JAMES_REVIEWER_CLI="+revCLI,
			"JAMES_REVIEW_HEAD="+reviewHead,
			"JAMES_REVIEW_BASE="+rec.BaseSHA,
			"JAMES_REVIEW_WORKTREE="+reviewWT,
		)
		outBytes, runErr := cmd.CombinedOutput()
		details["command"] = reviewerCmd
		details["output"] = strings.TrimSpace(string(outBytes))
		if ctx.Err() == context.DeadlineExceeded {
			return MergeCheckItem{
				Name:    "reviewer_different_harness_detached",
				Status:  "fail",
				Message: "reviewer command timed out in detached worktree",
				Details: details,
			}
		}
		if runErr != nil {
			exitCode := 1
			if ee, ok := runErr.(*exec.ExitError); ok {
				exitCode = ee.ExitCode()
			}
			details["exitCode"] = exitCode
			return MergeCheckItem{
				Name:    "reviewer_different_harness_detached",
				Status:  "fail",
				Message: fmt.Sprintf("reviewer (%s) rejected changes in detached worktree (exit=%d)", revCLI, exitCode),
				Details: details,
			}
		}
		details["exitCode"] = 0
		return MergeCheckItem{
			Name:    "reviewer_different_harness_detached",
			Status:  "pass",
			Message: fmt.Sprintf("reviewer (%s != %s) approved in detached worktree at %s", revCLI, workerCLI, shortSHA(reviewHead)),
			Details: details,
		}
	}

	switch strings.ToLower(strings.TrimSpace(reviewerVerdict)) {
	case "approved", "approve", "pass":
		details["verdict"] = "approved"
		return MergeCheckItem{
			Name:    "reviewer_different_harness_detached",
			Status:  "pass",
			Message: fmt.Sprintf("reviewer (%s != %s) approved in detached worktree at %s", revCLI, workerCLI, shortSHA(reviewHead)),
			Details: details,
		}
	case "rejected", "reject", "fail":
		details["verdict"] = "rejected"
		return MergeCheckItem{
			Name:    "reviewer_different_harness_detached",
			Status:  "fail",
			Message: fmt.Sprintf("reviewer (%s) rejected changes", revCLI),
			Details: details,
		}
	default:
		return MergeCheckItem{
			Name:    "reviewer_different_harness_detached",
			Status:  "unverified",
			Message: "independent review required in detached worktree (pass --reviewer-cmd or --reviewer-verdict approved|rejected with --reviewer-cli != worker cli)",
			Details: details,
		}
	}
}

func checkGateGreenOnHead(rec WorkerRecord, workerHeadSHA string, gateTimeout time.Duration, dryRun bool) (MergeCheckItem, *GateResult) {
	if strings.TrimSpace(rec.Gate) == "" {
		if !isReadOnlyWorkerRole(rec.Role) {
			return MergeCheckItem{
				Name:    "gate_green_on_head",
				Status:  "fail",
				Message: fmt.Sprintf("write role %q has no quality gate configured", rec.Role),
			}, nil
		}
		return MergeCheckItem{
			Name:    "gate_green_on_head",
			Status:  "skipped",
			Message: "read-only role with no quality gate configured",
		}, nil
	}

	if rec.GateVerdict == "pass" && rec.GateHeadSHA != "" && rec.GateHeadSHA == workerHeadSHA {
		return MergeCheckItem{
			Name:    "gate_green_on_head",
			Status:  "pass",
			Message: fmt.Sprintf("quality gate already green on HEAD %s", shortSHA(workerHeadSHA)),
			Details: map[string]any{
				"headSha": workerHeadSHA,
				"logPath": rec.GateLogPath,
				"cached":  true,
			},
		}, nil
	}

	if dryRun {
		return MergeCheckItem{
			Name:    "gate_green_on_head",
			Status:  "unverified",
			Message: fmt.Sprintf("quality gate not yet verified on HEAD %s (would execute %q)", shortSHA(workerHeadSHA), rec.Gate),
			Details: map[string]any{
				"headSha":     workerHeadSHA,
				"gateHeadSha": rec.GateHeadSHA,
				"gate":        rec.Gate,
			},
		}, nil
	}

	if _, err := os.Stat(rec.WorktreePath); err != nil {
		return MergeCheckItem{
			Name:    "gate_green_on_head",
			Status:  "fail",
			Message: fmt.Sprintf("worker worktree missing; cannot run quality gate on HEAD %s", shortSHA(workerHeadSHA)),
		}, nil
	}

	// Ensure worktree HEAD matches workerHeadSHA before running the gate.
	wtHead, err := gitRevParse(rec.WorktreePath, "HEAD")
	if err != nil || wtHead != workerHeadSHA {
		return MergeCheckItem{
			Name:    "gate_green_on_head",
			Status:  "fail",
			Message: fmt.Sprintf("worker worktree HEAD (%s) does not match branch HEAD (%s)", shortSHA(wtHead), shortSHA(workerHeadSHA)),
		}, nil
	}

	workerOverrides := map[string]string{
		"JAMES_WORKER_KEY": rec.WorkerKey,
		"JAMES_PROJECT_ID": rec.ProjectID,
	}
	if rec.PortStart > 0 && rec.PortEnd >= rec.PortStart {
		workerOverrides["JAMES_PORT_BASE"] = fmt.Sprintf("%d", rec.PortStart)
		workerOverrides["JAMES_PORT_END"] = fmt.Sprintf("%d", rec.PortEnd)
		workerOverrides["JAMES_PORT_RANGE"] = fmt.Sprintf("%d-%d", rec.PortStart, rec.PortEnd)
		workerOverrides["PORT"] = fmt.Sprintf("%d", rec.PortStart)
	}
	workerEnv := mergeSanitizedHostEnv(workerOverrides, os.Environ())
	res := runQualityGate(rec, workerEnv, gateTimeout)
	if !res.Passed {
		return MergeCheckItem{
			Name:    "gate_green_on_head",
			Status:  "fail",
			Message: fmt.Sprintf("quality gate failed on HEAD %s (%s: %s)", shortSHA(workerHeadSHA), res.Verdict, res.VerdictReason),
			Details: map[string]any{
				"headSha":  workerHeadSHA,
				"verdict":  res.Verdict,
				"exitCode": res.ExitCode,
				"logPath":  res.LogPath,
			},
		}, &res
	}
	return MergeCheckItem{
		Name:    "gate_green_on_head",
		Status:  "pass",
		Message: fmt.Sprintf("quality gate passed on HEAD %s", shortSHA(workerHeadSHA)),
		Details: map[string]any{
			"headSha":  workerHeadSHA,
			"verdict":  res.Verdict,
			"exitCode": res.ExitCode,
			"logPath":  res.LogPath,
			"cached":   false,
		},
	}, &res
}

func runTwoGateCleanup(rec WorkerRecord, targetBranch string) MergeCleanupReport {
	rep := MergeCleanupReport{
		Requested: true,
	}

	// Gate 1: clean worktree removal WITHOUT --force.
	if strings.TrimSpace(rec.WorktreePath) == "" {
		rep.Gate1Worktree = CleanupGateReport{
			Passed:  true,
			Method:  "none",
			Message: "no worktree path recorded",
		}
	} else if _, err := os.Stat(rec.WorktreePath); os.IsNotExist(err) {
		rep.Gate1Worktree = CleanupGateReport{
			Passed:  true,
			Method:  "already_removed",
			Message: fmt.Sprintf("worktree already absent: %s", rec.WorktreePath),
		}
	} else {
		statusOut, statusErr, err := gitExec(rec.WorktreePath, "status", "--porcelain")
		if err != nil {
			rep.Gate1Worktree = CleanupGateReport{
				Passed:  false,
				Message: fmt.Sprintf("failed to check worktree cleanliness: %s", strings.TrimSpace(statusErr)),
			}
			return rep
		}
		if strings.TrimSpace(statusOut) != "" {
			var dirtyLines []string
			for _, l := range strings.Split(strings.TrimRight(statusOut, "\n"), "\n") {
				trimmed := strings.TrimSpace(l)
				if trimmed == "" {
					continue
				}
				// Ignore untracked PROGRESS.md at worktree root per spec.
				if strings.HasPrefix(l, "?? ") && strings.TrimSpace(strings.TrimPrefix(l, "?? ")) == "PROGRESS.md" {
					continue
				}
				dirtyLines = append(dirtyLines, l)
			}
			if len(dirtyLines) > 0 {
				rep.Gate1Worktree = CleanupGateReport{
					Passed:  false,
					Message: "Gate 1 blocked: worktree has uncommitted or untracked changes (refusing --force)",
					Details: map[string]any{
						"worktreePath": rec.WorktreePath,
						"dirtyFiles":   dirtyLines,
					},
				}
				return rep
			}
			// Remove untracked PROGRESS.md before clean git worktree remove.
			_ = os.Remove(filepath.Join(rec.WorktreePath, "PROGRESS.md"))
		}

		// Unlock ONLY if locked by JamesHerdr with matching workerKey/request-id reason, then remove WITHOUT --force.
		entries, _ := parseGitWorktreesPorcelainZ(rec.RepoRoot)
		cleanWT := filepath.Clean(rec.WorktreePath)
		expectedLockPrefix := "jh:" + rec.WorkerKey
		expectedLockExact := expectedLockPrefix
		if strings.TrimSpace(rec.RequestID) != "" {
			expectedLockExact += ":" + strings.TrimSpace(rec.RequestID)
		}
		for _, e := range entries {
			if filepath.Clean(e.Path) == cleanWT && e.Locked {
				reason := strings.TrimSpace(e.LockMsg)
				matchesOwnLock := reason == expectedLockExact || reason == expectedLockPrefix || (strings.TrimSpace(rec.RequestID) == "" && strings.HasPrefix(reason, expectedLockPrefix+":"))
				if !matchesOwnLock {
					rep.Gate1Worktree = CleanupGateReport{
						Passed:  false,
						Message: fmt.Sprintf("Gate 1 blocked: worktree lock reason %q does not match expected %q (foreign or manual lock)", reason, expectedLockExact),
						Details: map[string]any{
							"worktreePath": rec.WorktreePath,
							"lockReason":   reason,
							"expectedLock": expectedLockExact,
						},
					}
					return rep
				}
				if _, uErr, err := gitExec(rec.RepoRoot, "worktree", "unlock", rec.WorktreePath); err != nil {
					rep.Gate1Worktree = CleanupGateReport{
						Passed:  false,
						Message: fmt.Sprintf("Gate 1 failed to unlock worktree: %s", strings.TrimSpace(uErr)),
					}
					return rep
				}
				break
			}
		}

		if _, rmErr, err := gitExec(rec.RepoRoot, "worktree", "remove", rec.WorktreePath); err != nil {
			rep.Gate1Worktree = CleanupGateReport{
				Passed:  false,
				Message: fmt.Sprintf("Gate 1 failed to remove worktree without --force: %s", strings.TrimSpace(rmErr)),
			}
			return rep
		}
		rep.Gate1Worktree = CleanupGateReport{
			Passed:  true,
			Method:  "worktree_remove_clean",
			Message: fmt.Sprintf("clean worktree removed without --force: %s", rec.WorktreePath),
		}
	}

	// Gate 2: branch integrated into targetBranch (ancestor OR merge-tree for squash).
	if strings.TrimSpace(rec.Branch) == "" || !gitBranchExists(rec.RepoRoot, rec.Branch) {
		rep.Gate2Branch = CleanupGateReport{
			Passed:  true,
			Method:  "already_removed",
			Message: fmt.Sprintf("branch already absent: %s", rec.Branch),
		}
	} else {
		// 2a: check direct ancestor (normal --no-ff merge or fast-forward).
		_, _, ancErr := gitExec(rec.RepoRoot, "merge-base", "--is-ancestor", rec.Branch, targetBranch)
		if ancErr == nil {
			delFlag := "-d"
			if gitCurrentBranch(rec.RepoRoot) != targetBranch {
				// git branch -d checks ancestry against HEAD (e.g. main), not integration branch;
				// we already verified ancestry against targetBranch via merge-base --is-ancestor.
				delFlag = "-D"
			}
			if _, brErr, err := gitExec(rec.RepoRoot, "branch", delFlag, rec.Branch); err != nil {
				rep.Gate2Branch = CleanupGateReport{
					Passed:  false,
					Method:  "ancestor",
					Message: fmt.Sprintf("Gate 2 failed to delete integrated branch with %s: %s", delFlag, strings.TrimSpace(brErr)),
				}
				return rep
			}
			rep.Gate2Branch = CleanupGateReport{
				Passed:  true,
				Method:  "ancestor",
				Message: fmt.Sprintf("branch %s verified as ancestor of %s and deleted", rec.Branch, targetBranch),
			}
		} else {
			// 2b: check squash integration via git merge-tree --write-tree.
			targetTree, tErr := gitRevParse(rec.RepoRoot, targetBranch+"^{tree}")
			mtOut, mtStderr, mtCode, mtTimedOut := gitExecTimeout(rec.RepoRoot, 30*time.Second, "merge-tree", "--write-tree", targetBranch, rec.Branch)
			mtTree := ""
			if lines := strings.Split(strings.TrimSpace(mtOut), "\n"); len(lines) > 0 {
				mtTree = strings.TrimSpace(lines[0])
			}
			if tErr == nil && !mtTimedOut && mtCode == 0 && mtTree != "" && mtTree == targetTree {
				if _, brErr, err := gitExec(rec.RepoRoot, "branch", "-D", rec.Branch); err != nil {
					rep.Gate2Branch = CleanupGateReport{
						Passed:  false,
						Method:  "merge-tree-squash",
						Message: fmt.Sprintf("Gate 2 verified squash integration via merge-tree but failed to delete branch: %s", strings.TrimSpace(brErr)),
					}
					return rep
				}
				rep.Gate2Branch = CleanupGateReport{
					Passed:  true,
					Method:  "merge-tree-squash",
					Message: fmt.Sprintf("branch %s verified as squash-integrated into %s via git merge-tree (tree %s) and deleted", rec.Branch, targetBranch, shortSHA(targetTree)),
					Details: map[string]any{
						"targetTree": targetTree,
						"mergeTree":  mtTree,
					},
				}
			} else {
				rep.Gate2Branch = CleanupGateReport{
					Passed:  false,
					Method:  "not_integrated",
					Message: fmt.Sprintf("Gate 2 blocked: branch %s is not integrated into %s (neither ancestor nor identical merge-tree)", rec.Branch, targetBranch),
					Details: map[string]any{
						"branch":          rec.Branch,
						"targetBranch":    targetBranch,
						"targetTree":      targetTree,
						"mergeTree":       mtTree,
						"mergeTreeExit":   mtCode,
						"mergeTreeStderr": strings.TrimSpace(mtStderr),
					},
				}
				return rep
			}
		}
	}

	// Both gates passed: release worker ports and mark worker cleaned.
	_ = releaseWorkerPorts(rec.WorkerKey)
	rep.PortsReleased = true
	rep.Completed = true
	_ = updateWorkerStatus(rec.WorkerKey, "cleaned")
	return rep
}

func runAgentMergeWorker(rest []string) int {
	var (
		workerKey           string
		integrationBranch   string
		targetBranch        string
		strategy            = "merge"
		cleanupFlag         bool
		reviewerCLI         string
		reviewerVerdict     string
		reviewerCmd         string
		boundaryArg         string
		allowMissingScanner bool
		commitMsg           string
		gateTimeout         = time.Duration(defaultGateTimeoutSeconds) * time.Second
		reqID               string
		dryRun              bool
		approveMain         bool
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
		needVal := func(flag string) (string, bool) {
			if hasInline {
				return inlineVal, true
			}
			if i+1 < len(rest) {
				i++
				return rest[i], true
			}
			return "", false
		}
		switch name {
		case "--worker":
			v, ok := needVal(name)
			if !ok {
				return outErr("usage", "Missing value for --worker")
			}
			workerKey = strings.TrimSpace(v)
		case "--integration":
			v, ok := needVal(name)
			if !ok {
				return outErr("usage", "Missing value for --integration")
			}
			integrationBranch = strings.TrimSpace(v)
		case "--target":
			v, ok := needVal(name)
			if !ok {
				return outErr("usage", "Missing value for --target")
			}
			targetBranch = strings.TrimSpace(v)
		case "--strategy":
			v, ok := needVal(name)
			if !ok {
				return outErr("usage", "Missing value for --strategy")
			}
			strategy = strings.ToLower(strings.TrimSpace(v))
		case "--cleanup":
			cleanupFlag = true
		case "--reviewer-cli":
			v, ok := needVal(name)
			if !ok {
				return outErr("usage", "Missing value for --reviewer-cli")
			}
			reviewerCLI = strings.TrimSpace(v)
		case "--reviewer-verdict":
			v, ok := needVal(name)
			if !ok {
				return outErr("usage", "Missing value for --reviewer-verdict")
			}
			reviewerVerdict = strings.TrimSpace(v)
		case "--reviewer-cmd":
			v, ok := needVal(name)
			if !ok {
				return outErr("usage", "Missing value for --reviewer-cmd")
			}
			reviewerCmd = v
		case "--boundary":
			v, ok := needVal(name)
			if !ok {
				return outErr("usage", "Missing value for --boundary")
			}
			boundaryArg = strings.TrimSpace(v)
		case "--allow-missing-scanner":
			allowMissingScanner = true
		case "--commit-msg":
			v, ok := needVal(name)
			if !ok {
				return outErr("usage", "Missing value for --commit-msg")
			}
			commitMsg = v
		case "--gate-timeout":
			v, ok := needVal(name)
			if !ok {
				return outErr("usage", "Missing value for --gate-timeout")
			}
			d, err := parseDurationSecondsFlag(v)
			if err != nil {
				return outErr("usage", fmt.Sprintf("Invalid --gate-timeout: %v", err))
			}
			gateTimeout = d
		case "--request-id":
			v, ok := needVal(name)
			if !ok {
				return outErr("usage", "Missing value for --request-id")
			}
			reqID = strings.TrimSpace(v)
		case "--dry-run":
			dryRun = true
		case "--approve-main":
			approveMain = true
		default:
			if isFlagToken(tok) {
				return unknownFlagErr("agent merge-worker", tok)
			}
			if workerKey == "" {
				workerKey = strings.TrimSpace(tok)
			} else {
				return outErr("usage", fmt.Sprintf("Unexpected argument: %s", tok))
			}
		}
	}

	if workerKey == "" {
		return outErr("usage", agentMergeWorkerUsage)
	}
	if strategy != "merge" && strategy != "squash" {
		return outErr("usage", fmt.Sprintf("Invalid --strategy %q (expected merge or squash)", strategy))
	}

	recPtr, found := findWorkerByKey(workerKey)
	if !found {
		return outErr("not_found", fmt.Sprintf("Worker not found: %s", workerKey))
	}
	rec := *recPtr
	if strings.TrimSpace(rec.RepoRoot) == "" || strings.TrimSpace(rec.Branch) == "" {
		return outErr("invalid_worker", fmt.Sprintf("Worker %s is missing repoRoot or branch metadata", workerKey))
	}
	if taskID, unmergedDeps, depOK := checkWorkerTaskDependenciesForMerge(rec.ProjectID, rec.WorkerKey); !depOK {
		return outErrDetails("dependency_not_merged", fmt.Sprintf("Task %q (worker %s) cannot be integrated before depends_on tasks are merged: %s", taskID, rec.WorkerKey, strings.Join(unmergedDeps, ", ")), false, map[string]any{
			"taskId":       taskID,
			"workerKey":    rec.WorkerKey,
			"unmergedDeps": unmergedDeps,
		})
	}

	var mergeProj *Project
	if rec.ProjectID != "" {
		pdoc := loadProjects()
		if idx := findProjectIdx(pdoc, rec.ProjectID); idx >= 0 {
			mergeProj = &pdoc.Projects[idx]
		}
	}

	effectiveTarget := targetBranch
	if effectiveTarget == "" && integrationBranch != "" {
		effectiveTarget = integrationBranch
	}
	if effectiveTarget == "" {
		if rec.IntegrationBranch != "" {
			effectiveTarget = rec.IntegrationBranch
		} else if mergeProj != nil && strings.TrimSpace(mergeProj.IntegrationBranch) != "" {
			effectiveTarget = strings.TrimSpace(mergeProj.IntegrationBranch)
		} else {
			effectiveTarget = defaultIntegrationBranch(rec.BaseBranch)
		}
	}
	if mergeProj != nil && mergeProj.RequireApprovalForMain != nil && *mergeProj.RequireApprovalForMain {
		if (effectiveTarget == "main" || effectiveTarget == "master") && !approveMain {
			return outErrDetails("main_approval_required", fmt.Sprintf("Project %q requires human approval before merging directly into %q (pass --approve-main after human confirmation).", mergeProj.Name, effectiveTarget), false, map[string]any{
				"projectId":    mergeProj.ID,
				"targetBranch": effectiveTarget,
			})
		}
	}

	effectiveBoundary := boundaryArg
	if effectiveBoundary == "" {
		effectiveBoundary = rec.Boundary
	}

	// Idempotency claim before side effects (when --request-id is set and not --dry-run).
	if reqID != "" && !dryRun {
		idemArgs := map[string]any{
			"workerKey":           workerKey,
			"targetBranch":        effectiveTarget,
			"strategy":            strategy,
			"cleanup":             cleanupFlag,
			"reviewerCli":         strings.ToLower(strings.TrimSpace(reviewerCLI)),
			"reviewerVerdict":     strings.ToLower(strings.TrimSpace(reviewerVerdict)),
			"reviewerCmd":         reviewerCmd,
			"boundary":            effectiveBoundary,
			"allowMissingScanner": allowMissingScanner,
			"commitMsg":           commitMsg,
		}
		claim, err := claimIdempotency(reqID, "agent.merge-worker", idemArgs)
		if err != nil {
			return handleIdempotencyClaimErr(err)
		}
		if claim.Duplicate {
			return outOK(duplicateResultWithFlag(claim.Entry.Result), fmt.Sprintf("Duplicate merge-worker request %s (returning existing result).", reqID))
		}
	}

	// Serialize merges FIFO per repository via flock.
	var exitCode int
	lockErr := withFileLock(mergeLockFile(rec.RepoRoot), func() error {
		// Reload worker record inside the FIFO lock to see latest state.
		if fresh, ok := findWorkerByKey(workerKey); ok {
			rec = *fresh
		}

		// If already merged and --cleanup was requested, run 2-gate cleanup directly.
		if (rec.WorkerStatus == "merged" || rec.WorkerStatus == "cleaned") && cleanupFlag && !dryRun {
			cleanTarget := effectiveTarget
			if rec.IntegrationBranch != "" && targetBranch == "" && integrationBranch == "" {
				cleanTarget = rec.IntegrationBranch
			}
			cleanupRep := runTwoGateCleanup(rec, cleanTarget)
			res := map[string]any{
				"workerKey":         rec.WorkerKey,
				"alreadyMerged":     true,
				"integrationBranch": cleanTarget,
				"mergeCommitSha":    rec.MergeCommitSHA,
				"cleanup":           cleanupRep,
				"status":            rec.WorkerStatus,
			}
			if cleanupRep.Completed {
				res["status"] = "cleaned"
				if reqID != "" {
					_ = completeIdempotency(reqID, res)
				}
				exitCode = outOK(res, fmt.Sprintf("Cleaned up merged worker %s (gate1=%s, gate2=%s)", rec.WorkerKey, cleanupRep.Gate1Worktree.Method, cleanupRep.Gate2Branch.Method))
				return nil
			}
			if reqID != "" {
				_ = releaseIdempotency(reqID)
			}
			code := "cleanup_gate_failed"
			if !cleanupRep.Gate1Worktree.Passed {
				code = "cleanup_gate1_dirty_worktree"
			} else if !cleanupRep.Gate2Branch.Passed {
				code = "cleanup_gate2_branch_not_integrated"
			}
			exitCode = outErrDetails(code, "2-gate cleanup blocked", false, res)
			return nil
		}

		if !gitBranchExists(rec.RepoRoot, rec.Branch) {
			if reqID != "" && !dryRun {
				_ = releaseIdempotency(reqID)
			}
			exitCode = outErr("branch_not_found", fmt.Sprintf("Worker branch does not exist: %s", rec.Branch))
			return nil
		}

		workerHeadSHA, err := gitRevParse(rec.RepoRoot, rec.Branch)
		if err != nil {
			if reqID != "" && !dryRun {
				_ = releaseIdempotency(reqID)
			}
			exitCode = outErr("git_error", err.Error())
			return nil
		}

		baseSHA := strings.TrimSpace(rec.BaseSHA)
		if baseSHA == "" {
			if rec.BaseBranch != "" && gitBranchExists(rec.RepoRoot, rec.BaseBranch) {
				if mb, _, mbErr := gitExec(rec.RepoRoot, "merge-base", rec.BaseBranch, rec.Branch); mbErr == nil {
					baseSHA = strings.TrimSpace(mb)
				}
			}
		}
		if baseSHA == "" {
			baseSHA = workerHeadSHA
		}

		// Record base branch SHA before merge to guarantee we never touch base on conflict/abort.
		baseBranchBefore := ""
		if rec.BaseBranch != "" && gitBranchExists(rec.RepoRoot, rec.BaseBranch) {
			baseBranchBefore, _ = gitRevParse(rec.RepoRoot, rec.BaseBranch)
		}

		checklist := make([]MergeCheckItem, 0, 6)

		// 1. Quality gate green on worker HEAD.
		gateItem, gateRes := checkGateGreenOnHead(rec, workerHeadSHA, gateTimeout, dryRun)
		checklist = append(checklist, gateItem)

		// 2. Independent reviewer (harness != worker) in detached worktree.
		revItem := checkReviewerDetached(rec, workerHeadSHA, reviewerCLI, reviewerVerdict, reviewerCmd)
		checklist = append(checklist, revItem)

		// 3. Prepare target/integration branch in an isolated merge worktree (never touching base branch on conflict).
		createdTargetBranch := false
		targetStartPoint := rec.BaseBranch
		if targetStartPoint == "" || !gitBranchExists(rec.RepoRoot, targetStartPoint) {
			targetStartPoint = baseSHA
		}

		mergeWT := ""
		usingTempWT := false
		if !gitBranchExists(rec.RepoRoot, effectiveTarget) {
			if _, stderr, err := gitExec(rec.RepoRoot, "branch", effectiveTarget, targetStartPoint); err != nil {
				if reqID != "" && !dryRun {
					_ = releaseIdempotency(reqID)
				}
				exitCode = outErr("integration_branch_failed", fmt.Sprintf("Failed to create target branch %s from %s: %s", effectiveTarget, targetStartPoint, strings.TrimSpace(stderr)))
				return nil
			}
			createdTargetBranch = true
		}

		targetBeforeSHA, _ := gitRevParse(rec.RepoRoot, effectiveTarget)

		// Find if effectiveTarget is already checked out in any worktree.
		checkedOutPath := ""
		if wts, wErr := parseGitWorktreesPorcelainZ(rec.RepoRoot); wErr == nil {
			for _, wt := range wts {
				if wt.Branch == effectiveTarget {
					checkedOutPath = wt.Path
					break
				}
			}
		}

		if checkedOutPath != "" {
			stOut, stErr, err := gitExec(checkedOutPath, "status", "--porcelain")
			if err != nil {
				if reqID != "" && !dryRun {
					_ = releaseIdempotency(reqID)
				}
				exitCode = outErr("git_error", fmt.Sprintf("Failed to inspect target worktree %s: %s", checkedOutPath, strings.TrimSpace(stErr)))
				return nil
			}
			if strings.TrimSpace(stOut) != "" {
				if reqID != "" && !dryRun {
					_ = releaseIdempotency(reqID)
				}
				exitCode = outErr("target_dirty", fmt.Sprintf("Target branch %s is checked out with uncommitted changes in %s; refusing merge", effectiveTarget, checkedOutPath))
				return nil
			}
			mergeWT = checkedOutPath
		} else {
			tmpWT, err := os.MkdirTemp("", "jh-merge-"+rec.WorkerKey+"-*")
			if err != nil {
				if createdTargetBranch {
					_, _, _ = gitExec(rec.RepoRoot, "branch", "-D", effectiveTarget)
				}
				if reqID != "" && !dryRun {
					_ = releaseIdempotency(reqID)
				}
				exitCode = outErr("merge_worktree_failed", err.Error())
				return nil
			}
			_ = os.RemoveAll(tmpWT)
			if _, stderr, err := gitExec(rec.RepoRoot, "worktree", "add", tmpWT, effectiveTarget); err != nil {
				if createdTargetBranch {
					_, _, _ = gitExec(rec.RepoRoot, "branch", "-D", effectiveTarget)
				}
				if reqID != "" && !dryRun {
					_ = releaseIdempotency(reqID)
				}
				exitCode = outErr("merge_worktree_failed", fmt.Sprintf("Failed to add merge worktree for %s: %s", effectiveTarget, strings.TrimSpace(stderr)))
				return nil
			}
			mergeWT = tmpWT
			usingTempWT = true
		}

		mergeAborted := false
		abortAndCleanupMergeWT := func(deleteNewTarget bool) {
			if !mergeAborted && mergeWT != "" {
				if strategy == "squash" {
					_, _, _ = gitExec(mergeWT, "reset", "--merge")
				} else {
					_, _, _ = gitExec(mergeWT, "merge", "--abort")
				}
				mergeAborted = true
			}
			if usingTempWT && mergeWT != "" {
				_, _, _ = gitExec(rec.RepoRoot, "worktree", "remove", "--force", mergeWT)
				_ = os.RemoveAll(mergeWT)
				usingTempWT = false
			}
			if deleteNewTarget && createdTargetBranch {
				_, _, _ = gitExec(rec.RepoRoot, "branch", "-D", effectiveTarget)
				createdTargetBranch = false
			}
		}

		// 3. Execute merge --no-commit --no-ff (or --squash) in mergeWT.
		var mergeArgs []string
		if strategy == "squash" {
			mergeArgs = []string{"merge", "--squash", rec.Branch}
		} else {
			mergeArgs = []string{"merge", "--no-commit", "--no-ff", rec.Branch}
		}
		allowHooks := projectAllowsAgentGitHooks(rec.ProjectID)
		mOut, mStderr, mErr := gitExecHooks(mergeWT, allowHooks, mergeArgs...)
		conflictOut, _, _ := gitExec(mergeWT, "diff", "--name-only", "--diff-filter=U")
		var conflictFiles []string
		for _, l := range strings.Split(conflictOut, "\n") {
			if f := strings.TrimSpace(l); f != "" {
				conflictFiles = append(conflictFiles, f)
			}
		}

		if mErr != nil || len(conflictFiles) > 0 {
			abortAndCleanupMergeWT(true)
			checklist = append(checklist, MergeCheckItem{
				Name:    "merge_no_commit_no_ff",
				Status:  "fail",
				Message: fmt.Sprintf("merge conflict or error merging %s into %s; aborted cleanly without modifying base", rec.Branch, effectiveTarget),
				Details: map[string]any{
					"strategy":      strategy,
					"conflictFiles": conflictFiles,
					"stdout":        strings.TrimSpace(mOut),
					"stderr":        strings.TrimSpace(mStderr),
				},
			})
			if reqID != "" && !dryRun {
				_ = releaseIdempotency(reqID)
			}
			baseBranchAfter := ""
			if rec.BaseBranch != "" && gitBranchExists(rec.RepoRoot, rec.BaseBranch) {
				baseBranchAfter, _ = gitRevParse(rec.RepoRoot, rec.BaseBranch)
			}
			exitCode = outErrDetails("merge_conflict", fmt.Sprintf("Merge conflict merging %s into %s; aborted cleanly without touching base branch.", rec.Branch, effectiveTarget), false, map[string]any{
				"workerKey":        rec.WorkerKey,
				"branch":           rec.Branch,
				"targetBranch":     effectiveTarget,
				"baseBranch":       rec.BaseBranch,
				"baseBeforeSha":    baseBranchBefore,
				"baseAfterSha":     baseBranchAfter,
				"targetBeforeSha":  targetBeforeSHA,
				"conflictFiles":    conflictFiles,
				"checklist":        checklist,
				"abortedCleanly":   true,
			})
			return nil
		}

		checklist = append(checklist, MergeCheckItem{
			Name:    "merge_no_commit_no_ff",
			Status:  "pass",
			Message: fmt.Sprintf("clean %s prepared into %s without conflicts", strings.Join(mergeArgs, " "), effectiveTarget),
			Details: map[string]any{
				"strategy":     strategy,
				"targetBranch": effectiveTarget,
			},
		})

		// 4. Secret scan over base..HEAD.
		secItem := checkSecretScanRange(rec.RepoRoot, baseSHA, workerHeadSHA, allowMissingScanner)
		checklist = append(checklist, secItem)

		// 5. Boundary check over base..HEAD.
		boundItem := checkBoundaryCompliance(rec.RepoRoot, baseSHA, workerHeadSHA, effectiveBoundary)
		checklist = append(checklist, boundItem)

		// 6. git diff --check (both staged merge result and base..HEAD range).
		diffCheckOut1, diffCheckErr1, dcErr1 := gitExec(mergeWT, "diff", "--cached", "--check")
		diffCheckOut2, diffCheckErr2, dcErr2 := gitExec(rec.RepoRoot, "diff", "--check", baseSHA+".."+workerHeadSHA)
		if dcErr1 != nil || dcErr2 != nil {
			combined := strings.TrimSpace(strings.TrimSpace(diffCheckOut1+"\n"+diffCheckErr1) + "\n" + strings.TrimSpace(diffCheckOut2+"\n"+diffCheckErr2))
			checklist = append(checklist, MergeCheckItem{
				Name:    "git_diff_check",
				Status:  "fail",
				Message: "git diff --check found whitespace or conflict marker issues",
				Details: map[string]any{
					"output": combined,
				},
			})
		} else {
			checklist = append(checklist, MergeCheckItem{
				Name:    "git_diff_check",
				Status:  "pass",
				Message: "git diff --check clean",
			})
		}

		// Evaluate checklist: any "fail" or "unverified" blocks the merge.
		var failedItems []string
		for _, item := range checklist {
			if item.Status == "fail" || item.Status == "unverified" {
				failedItems = append(failedItems, fmt.Sprintf("%s(%s)", item.Name, item.Status))
			}
		}

		if len(failedItems) > 0 {
			abortAndCleanupMergeWT(true)
			if reqID != "" && !dryRun {
				_ = releaseIdempotency(reqID)
			}
			details := map[string]any{
				"workerKey":       rec.WorkerKey,
				"branch":          rec.Branch,
				"targetBranch":    effectiveTarget,
				"baseBranch":      rec.BaseBranch,
				"baseBeforeSha":   baseBranchBefore,
				"targetBeforeSha": targetBeforeSHA,
				"checklist":       checklist,
				"failedItems":     failedItems,
				"abortedCleanly":  true,
			}
			if gateRes != nil {
				details["gateResult"] = gateRes
			}
			exitCode = outErrDetails("merge_checklist_failed", fmt.Sprintf("Pre-merge checklist failed for %s: %s", rec.WorkerKey, strings.Join(failedItems, ", ")), false, details)
			return nil
		}

		// Dry-run stops here cleanly without committing or modifying branches.
		if dryRun {
			abortAndCleanupMergeWT(true)
			res := map[string]any{
				"dryRun":            true,
				"workerKey":         rec.WorkerKey,
				"branch":            rec.Branch,
				"workerHeadSha":     workerHeadSHA,
				"baseBranch":        rec.BaseBranch,
				"integrationBranch": effectiveTarget,
				"strategy":          strategy,
				"checklist":         checklist,
				"cleanupRequested":  cleanupFlag,
			}
			exitCode = outOK(res, fmt.Sprintf("Dry-run merge-worker %s into %s passed checklist (zero side effects)", rec.WorkerKey, effectiveTarget))
			return nil
		}

		// Commit the staged merge in mergeWT.
		msg := strings.TrimSpace(commitMsg)
		if msg == "" {
			if strategy == "squash" {
				msg = fmt.Sprintf("squash(%s): %s into %s", rec.WorkerKey, rec.Branch, effectiveTarget)
			} else {
				msg = fmt.Sprintf("merge(%s): %s into %s", rec.WorkerKey, rec.Branch, effectiveTarget)
			}
		}
		if _, cStderr, err := gitExecHooks(mergeWT, allowHooks, "commit", "-m", msg); err != nil {
			abortAndCleanupMergeWT(true)
			if reqID != "" {
				_ = releaseIdempotency(reqID)
			}
			exitCode = outErr("merge_commit_failed", fmt.Sprintf("git commit failed in merge worktree: %s", strings.TrimSpace(cStderr)))
			return nil
		}

		mergeSHA, err := gitRevParse(mergeWT, "HEAD")
		if err != nil {
			mergeSHA = ""
		}

		// Remove temporary merge worktree now that the commit is safely recorded on effectiveTarget.
		if usingTempWT && mergeWT != "" {
			_, _, _ = gitExec(rec.RepoRoot, "worktree", "remove", "--force", mergeWT)
			_ = os.RemoveAll(mergeWT)
			usingTempWT = false
		}

		// Rollback policy: strictly git revert (never git reset --hard).
		rollbackCmd := fmt.Sprintf("git -C %s revert -m 1 %s", rec.RepoRoot, mergeSHA)
		if strategy == "squash" {
			rollbackCmd = fmt.Sprintf("git -C %s revert %s", rec.RepoRoot, mergeSHA)
		}

		// Persist merged state in workers.json.
		now := time.Now().UnixMilli()
		_ = withFileLock(workersFile()+".lock", func() error {
			doc := loadWorkersUnlocked()
			for i := range doc.Workers {
				if doc.Workers[i].WorkerKey == rec.WorkerKey {
					doc.Workers[i].WorkerStatus = "merged"
					doc.Workers[i].IntegrationBranch = effectiveTarget
					doc.Workers[i].MergeCommitSHA = mergeSHA
					doc.Workers[i].MergedAt = now
					doc.Workers[i].UpdatedAt = now
					return saveWorkersUnlocked(doc)
				}
			}
			return nil
		})
		rec.WorkerStatus = "merged"
		rec.IntegrationBranch = effectiveTarget
		rec.MergeCommitSHA = mergeSHA
		rec.MergedAt = now
		markWorkerTaskMerged(rec.ProjectID, rec.WorkerKey, mergeSHA)

		var touchedFiles []string
		if rec.RepoRoot != "" && rec.BaseSHA != "" && workerHeadSHA != "" {
			if out, _, gErr := gitExec(rec.RepoRoot, "diff", "--name-only", rec.BaseSHA, workerHeadSHA); gErr == nil {
				for _, f := range strings.Split(strings.TrimSpace(out), "\n") {
					if f = strings.TrimSpace(f); f != "" {
						touchedFiles = append(touchedFiles, f)
					}
				}
			}
		}
		memSummary := fmt.Sprintf("Merged into %s (%s, %s)", effectiveTarget, strategy, shortSHA(mergeSHA))
		memRecorded, memNote := recordWorkerOutcomeToMemory(rec, "merged", memSummary, touchedFiles)

		result := map[string]any{
			"workerKey":         rec.WorkerKey,
			"branch":            rec.Branch,
			"workerHeadSha":     workerHeadSHA,
			"baseBranch":        rec.BaseBranch,
			"integrationBranch": effectiveTarget,
			"strategy":          strategy,
			"mergeCommitSha":    mergeSHA,
			"rollbackCmd":       rollbackCmd,
			"rollbackPolicy":    "git_revert_only",
			"checklist":         checklist,
			"status":            "merged",
			"memoryRecorded":    memRecorded,
			"memoryNote":        memNote,
		}
		if gateRes != nil {
			result["gateResult"] = gateRes
		}

		// Optional 2-gate cleanup.
		if cleanupFlag {
			cleanupRep := runTwoGateCleanup(rec, effectiveTarget)
			result["cleanup"] = cleanupRep
			if cleanupRep.Completed {
				result["status"] = "cleaned"
			} else {
				if reqID != "" {
					_ = completeIdempotency(reqID, result)
				}
				code := "cleanup_gate_failed"
				if !cleanupRep.Gate1Worktree.Passed {
					code = "cleanup_gate1_dirty_worktree"
				} else if !cleanupRep.Gate2Branch.Passed {
					code = "cleanup_gate2_branch_not_integrated"
				}
				exitCode = outErrDetails(code, fmt.Sprintf("Merged %s into %s (%s), but 2-gate cleanup was blocked.", rec.WorkerKey, effectiveTarget, shortSHA(mergeSHA)), false, result)
				return nil
			}
		}

		if reqID != "" {
			result["requestId"] = reqID
			_ = completeIdempotency(reqID, result)
		}

		human := fmt.Sprintf("Merged worker %s (%s) into %s at %s (rollback: %s)", rec.WorkerKey, rec.Branch, effectiveTarget, shortSHA(mergeSHA), rollbackCmd)
		if cleanupFlag {
			human += " + 2-gate cleanup complete"
		}
		exitCode = outOK(result, human)
		return nil
	})

	if lockErr != nil {
		if reqID != "" && !dryRun {
			_ = releaseIdempotency(reqID)
		}
		return outErr("merge_lock_failed", lockErr.Error())
	}
	return exitCode
}

// runAgentDiscardWorker safely discards a worker worktree after explicit confirmation:
// saves uncommitted tracked/untracked changes to refs/wt-backup/<branch> (never touches refs/stash),
// lists ignored files that will be removed, unlocks only matching jh:<workerKey> locks,
// removes the worktree, releases ports, and marks the worker "discarded" in workers.json.
func runAgentDiscardWorker(rest []string) int {
	var (
		target  string
		confirm bool
		reqID   string
	)
	for i := 0; i < len(rest); i++ {
		tok := rest[i]
		switch {
		case tok == "--confirm":
			confirm = true
		case tok == "--request-id" && i+1 < len(rest):
			i++
			reqID = strings.TrimSpace(rest[i])
		case strings.HasPrefix(tok, "--request-id="):
			reqID = strings.TrimSpace(strings.TrimPrefix(tok, "--request-id="))
		case isFlagToken(tok):
			return unknownFlagErr("agent discard-worker", tok)
		default:
			if target == "" {
				target = strings.TrimSpace(tok)
			}
		}
	}
	if target == "" {
		return outErr("usage", "Usage: james-herdr agent discard-worker <worker-key-or-address> --confirm [--request-id ID]")
	}
	if !confirm {
		return outErr("confirmation_required", "Discarding a worker worktree requires explicit human confirmation (--confirm).")
	}

	recPtr, ok := findWorkerByKey(target)
	if !ok {
		doc := loadWorkers()
		for i := range doc.Workers {
			if doc.Workers[i].Address == target || doc.Workers[i].Branch == target {
				c := doc.Workers[i]
				recPtr = &c
				ok = true
				break
			}
		}
	}
	if !ok || recPtr == nil {
		return outErr("not_found", fmt.Sprintf("Worker not found: %s", target))
	}
	rec := *recPtr

	if reqID != "" {
		claim, err := claimIdempotency(reqID, "agent.discard-worker", map[string]any{
			"workerKey": rec.WorkerKey,
		})
		if err != nil {
			return handleIdempotencyClaimErr(err)
		}
		if claim.Duplicate {
			return outOK(duplicateResultWithFlag(claim.Entry.Result), fmt.Sprintf("Duplicate discard request %s.", reqID))
		}
	}

	var (
		backupRef    string
		backupSHA    string
		recoverCmd   string
		ignoredFiles []string
	)

	if strings.TrimSpace(rec.WorktreePath) != "" && !rec.NoWorktree {
		if _, statErr := os.Stat(rec.WorktreePath); statErr == nil {
			// List ignored files (e.g. .env, caches) that are outside git backup and will disappear.
			if ignOut, _, err := gitExec(rec.WorktreePath, "status", "--ignored", "--porcelain"); err == nil {
				for _, l := range strings.Split(strings.TrimRight(ignOut, "\n"), "\n") {
					if strings.HasPrefix(l, "!! ") {
						ignoredFiles = append(ignoredFiles, strings.TrimSpace(strings.TrimPrefix(l, "!! ")))
					}
				}
			}

			// If there are uncommitted changes, snapshot them into refs/wt-backup/<branch> without touching refs/stash.
			if stOut, _, err := gitExec(rec.WorktreePath, "status", "--porcelain"); err == nil && strings.TrimSpace(stOut) != "" {
				// Use a temporary index file so we don't mutate the worktree index or shared refs/stash.
				tmpIdx := filepath.Join(os.TempDir(), fmt.Sprintf("jh-wt-backup-%s-%d.idx", rec.WorkerKey, time.Now().UnixNano()))
				defer os.Remove(tmpIdx)
				parentSHA, _, _ := gitExec(rec.WorktreePath, "rev-parse", "HEAD")
				parentSHA = strings.TrimSpace(parentSHA)

				runWithTmpIdx := func(args ...string) (string, string, error) {
					cmd := exec.Command("git", append([]string{"-C", rec.WorktreePath}, args...)...)
					cmd.Env = append(os.Environ(), "GIT_INDEX_FILE="+tmpIdx)
					var stdout, stderr bytes.Buffer
					cmd.Stdout = &stdout
					cmd.Stderr = &stderr
					err := cmd.Run()
					return stdout.String(), stderr.String(), err
				}
				if parentSHA != "" {
					_, _, _ = runWithTmpIdx("read-tree", parentSHA)
				}
				if _, _, err := runWithTmpIdx("add", "-A"); err == nil {
					if treeOut, _, err := runWithTmpIdx("write-tree"); err == nil {
						treeSHA := strings.TrimSpace(treeOut)
						ctArgs := []string{"commit-tree", treeSHA, "-m", "JamesHerdr worktree discard backup for " + rec.WorkerKey}
						if parentSHA != "" {
							ctArgs = append(ctArgs, "-p", parentSHA)
						}
						if cOut, _, err := gitExec(rec.RepoRoot, ctArgs...); err == nil {
							backupSHA = strings.TrimSpace(cOut)
							safeBranch := strings.TrimPrefix(strings.TrimSpace(rec.Branch), "refs/heads/")
							if safeBranch == "" {
								safeBranch = rec.WorkerKey
							}
							backupRef = "refs/wt-backup/" + safeBranch
							if _, _, err := gitExec(rec.RepoRoot, "update-ref", backupRef, backupSHA); err == nil {
								recoverCmd = fmt.Sprintf("git -C %s checkout -b recover-%s %s", rec.RepoRoot, rec.WorkerKey, backupRef)
							}
						}
					}
				}
			}

			// Verify lock ownership before unlocking.
			entries, _ := parseGitWorktreesPorcelainZ(rec.RepoRoot)
			cleanWT := filepath.Clean(rec.WorktreePath)
			expectedLockPrefix := "jh:" + rec.WorkerKey
			for _, e := range entries {
				if filepath.Clean(e.Path) == cleanWT && e.Locked {
					reason := strings.TrimSpace(e.LockMsg)
					if reason != expectedLockPrefix && !strings.HasPrefix(reason, expectedLockPrefix+":") {
						if reqID != "" {
							_ = releaseIdempotency(reqID)
						}
						return outErr("foreign_lock", fmt.Sprintf("Refusing to unlock worktree with foreign lock reason %q.", reason))
					}
					_, _, _ = gitExec(rec.RepoRoot, "worktree", "unlock", rec.WorktreePath)
					break
				}
			}

			if _, rmErr, err := gitExec(rec.RepoRoot, "worktree", "remove", "--force", rec.WorktreePath); err != nil {
				if reqID != "" {
					_ = releaseIdempotency(reqID)
				}
				return outErr("discard_failed", fmt.Sprintf("git worktree remove failed: %s", strings.TrimSpace(rmErr)))
			}
		}
	}

	_ = releaseWorkerPorts(rec.WorkerKey)
	_ = updateWorkerStatus(rec.WorkerKey, "discarded")

	res := map[string]any{
		"workerKey":    rec.WorkerKey,
		"branch":       rec.Branch,
		"worktreePath": rec.WorktreePath,
		"status":       "discarded",
		"backupRef":    backupRef,
		"backupSha":    backupSHA,
		"recoverCmd":   recoverCmd,
		"ignoredFiles": ignoredFiles,
	}
	if reqID != "" {
		res["requestId"] = reqID
		_ = completeIdempotency(reqID, res)
	}
	msg := fmt.Sprintf("Discarded worktree for worker %s", rec.WorkerKey)
	if backupRef != "" {
		msg += fmt.Sprintf(" (backup saved at %s)", backupRef)
	}
	return outOK(res, msg)
}
