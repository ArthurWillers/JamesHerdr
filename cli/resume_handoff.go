package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"james-herdr/internal/harness"
)

const (
	maxWorkerResumes   = 2
	agentResumeUsage   = `Usage: james-herdr agent resume <worker-key> [--cli C] [--model M] [--space S] [--conv ID] [--note TEXT] [--request-id ID] [--dry-run]`
	agentHandoffUsage  = `Usage: james-herdr agent handoff <worker-key> --to <harness> [--from H] [--conv ID] [--user-message TEXT] [--delivery TEXT] [--verdict TEXT] [--model M] [--space S] [--out PATH] [--request-id ID] [--dry-run]`
)

// WorkerArtifacts holds the structured artifact paths for a worker (M9).
type WorkerArtifacts struct {
	Dir      string `json:"dir"`
	Progress string `json:"progress"`
	Tarefa   string `json:"tarefa"`
	Entrega  string `json:"entrega"`
	Veredito string `json:"veredito"`
}

func workerArtifactDir(rec WorkerRecord) string {
	if strings.TrimSpace(rec.ProgressPath) != "" {
		return filepath.Dir(rec.ProgressPath)
	}
	return filepath.Join(dataDir(), "workers", rec.WorkerKey)
}

func workerArtifactPaths(rec WorkerRecord) WorkerArtifacts {
	dir := workerArtifactDir(rec)
	progress := rec.ProgressPath
	if strings.TrimSpace(progress) == "" {
		progress = filepath.Join(dir, "PROGRESS.md")
	}
	return WorkerArtifacts{
		Dir:      dir,
		Progress: progress,
		Tarefa:   filepath.Join(dir, "tarefa.md"),
		Entrega:  filepath.Join(dir, "entrega.md"),
		Veredito: filepath.Join(dir, "veredito.md"),
	}
}

func isStubHarnessAdapter(ad harness.Adapter) bool {
	if ad == nil {
		return true
	}
	caps := ad.Info().Capabilities
	return caps == (harness.Capabilities{})
}

func gitWorktreeSnapshot(worktreePath, baseSHA string) (headSHA, branch string, commits []string, diffStat string, dirtyFiles []string, err error) {
	if strings.TrimSpace(worktreePath) == "" {
		return "", "", nil, "", nil, fmt.Errorf("worker has no worktree path recorded")
	}
	st, statErr := os.Stat(worktreePath)
	if statErr != nil || !st.IsDir() {
		return "", "", nil, "", nil, fmt.Errorf("worktree directory does not exist: %s", worktreePath)
	}
	headOut, headErr, gErr := gitExec(worktreePath, "rev-parse", "HEAD")
	if gErr != nil {
		return "", "", nil, "", nil, fmt.Errorf("worktree is not a valid git checkout (%s): %s", worktreePath, strings.TrimSpace(headErr))
	}
	headSHA = strings.TrimSpace(headOut)

	brOut, _, _ := gitExec(worktreePath, "rev-parse", "--abbrev-ref", "HEAD")
	branch = strings.TrimSpace(brOut)

	logRange := "HEAD"
	if strings.TrimSpace(baseSHA) != "" {
		logRange = strings.TrimSpace(baseSHA) + "..HEAD"
	}
	logOut, _, logErr := gitExec(worktreePath, "log", "-n", "10", "--oneline", logRange)
	if logErr == nil {
		for _, line := range strings.Split(strings.TrimSpace(logOut), "\n") {
			if l := strings.TrimSpace(line); l != "" {
				commits = append(commits, l)
			}
		}
	}

	if strings.TrimSpace(baseSHA) != "" {
		dsOut, _, dsErr := gitExec(worktreePath, "diff", "--stat", strings.TrimSpace(baseSHA)+"..HEAD")
		if dsErr == nil {
			diffStat = strings.TrimSpace(dsOut)
		}
	}

	porcOut, _, porcErr := gitExec(worktreePath, "status", "--porcelain")
	if porcErr == nil {
		for _, line := range strings.Split(strings.TrimRight(porcOut, "\n"), "\n") {
			if strings.TrimSpace(line) != "" {
				dirtyFiles = append(dirtyFiles, line)
			}
		}
	}
	return headSHA, branch, commits, diffStat, dirtyFiles, nil
}

type harnessContextSnapshot struct {
	Harness      string   `json:"harness,omitempty"`
	ConvID       string   `json:"conversationId,omitempty"`
	Title        string   `json:"title,omitempty"`
	Status       string   `json:"status,omitempty"`
	Artifacts    []string `json:"artifacts,omitempty"`
	Excerpt      string   `json:"excerpt,omitempty"`
	NotSupported bool     `json:"notSupported,omitempty"`
	Note         string   `json:"note,omitempty"`
}

// inspectHarnessContext calls GetConversation / ListArtifacts / ReadArtifact when the adapter supports them.
func inspectHarnessContext(reg *harness.Registry, harnessID, convID string) harnessContextSnapshot {
	snap := harnessContextSnapshot{Harness: harnessID, ConvID: convID}
	if reg == nil || strings.TrimSpace(harnessID) == "" || strings.TrimSpace(convID) == "" {
		return snap
	}
	ad, err := reg.Get(harnessID)
	if err != nil {
		snap.Note = err.Error()
		return snap
	}
	snap.Harness = ad.ID()
	conv, err := ad.GetConversation(convID)
	if err != nil {
		if errors.Is(err, harness.ErrNotSupported) {
			snap.NotSupported = true
			snap.Note = fmt.Sprintf("harness %s does not support conversation inspection", ad.ID())
		} else {
			snap.Note = err.Error()
		}
		return snap
	}
	if conv != nil {
		snap.Title = conv.Title
		snap.Status = conv.Status
	}
	arts, aErr := ad.ListArtifacts(convID)
	if aErr == nil && len(arts) > 0 {
		for _, a := range arts {
			snap.Artifacts = append(snap.Artifacts, a.RelPath)
		}
		if content, rErr := ad.ReadArtifact(convID, arts[0].RelPath); rErr == nil && content != nil {
			txt := strings.TrimSpace(content.Content)
			if len(txt) > 1200 {
				txt = txt[:1200] + "\n...[truncated]"
			}
			snap.Excerpt = txt
		}
	}
	return snap
}

func ensureWorkerArtifacts(rec WorkerRecord, userVerbatim, deliveryNote, verdictNote, headSHA string, commits []string, diffStat string, dirtyFiles []string) (WorkerArtifacts, error) {
	paths := workerArtifactPaths(rec)
	if err := os.MkdirAll(paths.Dir, 0o700); err != nil {
		return paths, fmt.Errorf("create worker artifact dir: %w", err)
	}
	_ = os.Chmod(paths.Dir, 0o700)

	verbatim := strings.TrimSpace(userVerbatim)
	if verbatim == "" {
		verbatim = strings.TrimSpace(rec.Task)
	}

	// 1. tarefa.md (preserve existing if no explicit verbatim override; otherwise refresh with verbatim section)
	tarefaNeedWrite := strings.TrimSpace(userVerbatim) != ""
	if _, err := os.Stat(paths.Tarefa); err != nil {
		tarefaNeedWrite = true
	}
	if tarefaNeedWrite {
		var tb strings.Builder
		tb.WriteString("# Tarefa\n\n")
		tb.WriteString(fmt.Sprintf("- Worker: `%s`\n", rec.WorkerKey))
		tb.WriteString(fmt.Sprintf("- Role: `%s`\n", rec.Role))
		tb.WriteString(fmt.Sprintf("- Branch: `%s`\n", rec.Branch))
		tb.WriteString(fmt.Sprintf("- Worktree: `%s`\n", rec.WorktreePath))
		tb.WriteString(fmt.Sprintf("- Base SHA: `%s`\n", rec.BaseSHA))
		if rec.Boundary != "" {
			tb.WriteString(fmt.Sprintf("- Boundary: `%s`\n", rec.Boundary))
		}
		if rec.Gate != "" {
			tb.WriteString(fmt.Sprintf("- Quality Gate: `%s`\n", rec.Gate))
		}
		tb.WriteString("\n## Verbatim User Request\n\n")
		tb.WriteString(verbatim)
		tb.WriteString("\n")
		if err := writeAtomicMode(paths.Tarefa, []byte(tb.String()), 0o600); err != nil {
			return paths, fmt.Errorf("write tarefa.md: %w", err)
		}
	}

	// 2. entrega.md
	progressRaw, _ := os.ReadFile(paths.Progress)
	progressText := strings.TrimSpace(string(progressRaw))
	var eb strings.Builder
	eb.WriteString("# Entrega\n\n")
	eb.WriteString(fmt.Sprintf("- Worker: `%s`\n", rec.WorkerKey))
	eb.WriteString(fmt.Sprintf("- Branch: `%s`\n", rec.Branch))
	eb.WriteString(fmt.Sprintf("- Base SHA: `%s`\n", rec.BaseSHA))
	eb.WriteString(fmt.Sprintf("- Head SHA: `%s`\n", headSHA))
	eb.WriteString(fmt.Sprintf("- Status: `%s`\n", rec.WorkerStatus))
	eb.WriteString("\n## Commits Since Base\n\n")
	if len(commits) == 0 {
		eb.WriteString("(no commits beyond base yet)\n")
	} else {
		for _, c := range commits {
			eb.WriteString("- " + c + "\n")
		}
	}
	if diffStat != "" {
		eb.WriteString("\n## Diff Stat\n\n```\n" + diffStat + "\n```\n")
	}
	if len(dirtyFiles) > 0 {
		eb.WriteString("\n## Uncommitted Changes\n\n```\n" + strings.Join(dirtyFiles, "\n") + "\n```\n")
	}
	if strings.TrimSpace(deliveryNote) != "" {
		eb.WriteString("\n## Delivery Notes\n\n" + strings.TrimSpace(deliveryNote) + "\n")
	}
	if progressText != "" {
		eb.WriteString("\n## PROGRESS.md\n\n" + progressText + "\n")
	}
	if err := writeAtomicMode(paths.Entrega, []byte(eb.String()), 0o600); err != nil {
		return paths, fmt.Errorf("write entrega.md: %w", err)
	}

	// 3. veredito.md
	var vb strings.Builder
	vb.WriteString("# Veredito\n\n")
	verdictStatus := rec.GateVerdict
	if strings.TrimSpace(verdictStatus) == "" {
		verdictStatus = "pending"
	}
	vb.WriteString(fmt.Sprintf("- Gate Verdict: `%s`\n", verdictStatus))
	if rec.GateExitCode != nil {
		vb.WriteString(fmt.Sprintf("- Gate Exit Code: `%d`\n", *rec.GateExitCode))
	}
	if rec.GateHeadSHA != "" {
		vb.WriteString(fmt.Sprintf("- Gate Head SHA: `%s`\n", rec.GateHeadSHA))
	}
	if rec.GateLogPath != "" {
		vb.WriteString(fmt.Sprintf("- Gate Log: `%s`\n", rec.GateLogPath))
	}
	if strings.TrimSpace(verdictNote) != "" {
		vb.WriteString("\n## Review Verdict\n\n" + strings.TrimSpace(verdictNote) + "\n")
	}
	if err := writeAtomicMode(paths.Veredito, []byte(vb.String()), 0o600); err != nil {
		return paths, fmt.Errorf("write veredito.md: %w", err)
	}

	return paths, nil
}

func buildWorkerEnvForRecord(rec WorkerRecord, resumeCount int) map[string]string {
	env := map[string]string{
		"JAMES_AGENT_ROLE":    rec.Role,
		"JAMES_WORKER_KEY":    rec.WorkerKey,
		"JAMES_WORKTREE_PATH": rec.WorktreePath,
		"JAMES_BRANCH":        rec.Branch,
		"JAMES_BASE_SHA":      rec.BaseSHA,
		"JAMES_PROGRESS_FILE": rec.ProgressPath,
		"JAMES_RESUME_COUNT":  strconv.Itoa(resumeCount),
	}
	if rec.PortStart > 0 && rec.PortEnd > 0 {
		env["JAMES_PORT_BASE"] = strconv.Itoa(rec.PortStart)
		env["JAMES_PORT_END"] = strconv.Itoa(rec.PortEnd)
		env["JAMES_PORT_RANGE"] = fmt.Sprintf("%d-%d", rec.PortStart, rec.PortEnd)
		env["PORT"] = strconv.Itoa(rec.PortStart)
	}
	if rec.ProjectID != "" {
		env["JAMES_PROJECT_ID"] = rec.ProjectID
	}
	if rec.ParentAddress != "" {
		env["JAMES_PARENT_ADDRESS"] = rec.ParentAddress
	}
	if rec.Gate != "" {
		env["JAMES_QUALITY_GATE"] = rec.Gate
	}
	return env
}

func runAgentResume(rest []string) int {
	var (
		workerKey string
		cliArg    string
		modelArg  string
		spaceArg  string
		convID    string
		note      string
		reqID     string
		dryRun    bool
	)

	parseFlagVal := func(i *int, inlineVal string, hasInline bool) (string, bool) {
		if hasInline {
			return inlineVal, true
		}
		if *i+1 < len(rest) {
			*i++
			return rest[*i], true
		}
		return "", false
	}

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
		case "--worker":
			v, ok := parseFlagVal(&i, inlineVal, hasInline)
			if !ok {
				return outErr("usage", "Missing value for --worker")
			}
			workerKey = strings.TrimSpace(v)
		case "--cli":
			v, ok := parseFlagVal(&i, inlineVal, hasInline)
			if !ok {
				return outErr("usage", "Missing value for --cli")
			}
			cliArg = strings.TrimSpace(v)
		case "--model":
			v, ok := parseFlagVal(&i, inlineVal, hasInline)
			if !ok {
				return outErr("usage", "Missing value for --model")
			}
			modelArg = strings.TrimSpace(v)
		case "--space":
			v, ok := parseFlagVal(&i, inlineVal, hasInline)
			if !ok {
				return outErr("usage", "Missing value for --space")
			}
			spaceArg = strings.TrimSpace(v)
		case "--conv", "--conversation":
			v, ok := parseFlagVal(&i, inlineVal, hasInline)
			if !ok {
				return outErr("usage", "Missing value for --conv")
			}
			convID = strings.TrimSpace(v)
		case "--note":
			v, ok := parseFlagVal(&i, inlineVal, hasInline)
			if !ok {
				return outErr("usage", "Missing value for --note")
			}
			note = strings.TrimSpace(v)
		case "--request-id":
			v, ok := parseFlagVal(&i, inlineVal, hasInline)
			if !ok {
				return outErr("usage", "Missing value for --request-id")
			}
			reqID = strings.TrimSpace(v)
		case "--dry-run":
			dryRun = true
		default:
			if isFlagToken(tok) {
				return unknownFlagErr("agent resume", tok)
			}
			if workerKey == "" {
				workerKey = strings.TrimSpace(tok)
			}
		}
	}

	if workerKey == "" {
		return outErr("usage", agentResumeUsage)
	}

	recPtr, ok := findWorkerByKey(workerKey)
	if !ok {
		return outErr("not_found", fmt.Sprintf("Worker not found: %s", workerKey))
	}
	rec := *recPtr

	if isTerminalCleanedWorkerStatus(rec.WorkerStatus) {
		return outErr("worker_terminal", fmt.Sprintf("Worker %s is in terminal state %q and cannot be resumed.", rec.WorkerKey, rec.WorkerStatus))
	}

	if rec.ResumeCount >= maxWorkerResumes {
		return outErrDetails("resume_limit_reached", fmt.Sprintf("Worker %s reached max resumes (%d/%d). Escalate to Lead or run handoff instead.", rec.WorkerKey, rec.ResumeCount, maxWorkerResumes), false, map[string]any{
			"workerKey":   rec.WorkerKey,
			"resumeCount": rec.ResumeCount,
			"maxResumes":  maxWorkerResumes,
		})
	}

	// Verify worktree and branch are intact; never recreate or reset commits.
	headSHA, currentBranch, commits, diffStat, dirtyFiles, err := gitWorktreeSnapshot(rec.WorktreePath, rec.BaseSHA)
	if err != nil {
		return outErr("worktree_unavailable", err.Error())
	}
	if rec.Branch != "" && currentBranch != "" && currentBranch != rec.Branch {
		return outErr("branch_mismatch", fmt.Sprintf("Worktree %s is on branch %q, expected %q.", rec.WorktreePath, currentBranch, rec.Branch))
	}

	targetCLI := cliArg
	if targetCLI == "" {
		targetCLI = rec.CLI
	}
	targetModel := modelArg
	if targetModel == "" {
		targetModel = rec.Model
	}
	targetSpace := spaceArg
	if targetSpace == "" {
		targetSpace = rec.SpaceID
	}
	effectiveConv := convID
	if effectiveConv == "" {
		effectiveConv = rec.ConversationID
	}

	reg := newHarnessRegistry()
	harnessCtx := inspectHarnessContext(reg, targetCLI, effectiveConv)

	var resumeSpec *harness.LaunchSpec
	if targetCLI != "" && effectiveConv != "" {
		if ad, gErr := reg.Get(targetCLI); gErr == nil {
			if spec, rErr := ad.BuildResume(effectiveConv, harness.LaunchRequest{
				Model: targetModel,
				Cwd:   rec.WorktreePath,
			}); rErr == nil {
				resumeSpec = &spec
			}
		}
	}

	nextCount := rec.ResumeCount + 1
	artifacts := workerArtifactPaths(rec)

	var promptBuf strings.Builder
	promptBuf.WriteString(fmt.Sprintf("RESUMING WORKER %s (attempt %d/%d) in the SAME worktree and branch.\n", rec.WorkerKey, nextCount, maxWorkerResumes))
	promptBuf.WriteString(fmt.Sprintf("Worktree: %s | Branch: %s | Base SHA: %s | Last Commit HEAD: %s\n", rec.WorktreePath, rec.Branch, shortSHA(rec.BaseSHA), shortSHA(headSHA)))
	promptBuf.WriteString("Do NOT recreate the worktree or discard existing commits.\n")
	if len(commits) > 0 {
		promptBuf.WriteString("Existing commits on branch:\n")
		for _, c := range commits {
			promptBuf.WriteString("  - " + c + "\n")
		}
	}
	if len(dirtyFiles) > 0 {
		promptBuf.WriteString(fmt.Sprintf("Uncommitted files present: %d (inspect git status before editing).\n", len(dirtyFiles)))
	}
	promptBuf.WriteString(fmt.Sprintf("Artifacts: PROGRESS=%s | tarefa=%s | entrega=%s | veredito=%s\n", artifacts.Progress, artifacts.Tarefa, artifacts.Entrega, artifacts.Veredito))
	if rec.Gate != "" {
		promptBuf.WriteString(fmt.Sprintf("Quality Gate: %s\n", rec.Gate))
	}
	if note != "" {
		promptBuf.WriteString(fmt.Sprintf("Resume Note: %s\n", note))
	}
	promptBuf.WriteString(fmt.Sprintf("Original Task: %s\n", rec.Task))
	resumePrompt := promptBuf.String()

	workerEnv := buildWorkerEnvForRecord(rec, nextCount)
	sandboxPlan := buildSandboxPlan(rec.WorktreePath, rec.ProgressPath, workerEnv, targetCLI)
	workerEnv = sandboxPlan.Env

	if dryRun {
		return outOK(map[string]any{
			"dryRun":           true,
			"workerKey":        rec.WorkerKey,
			"resumeCount":      rec.ResumeCount,
			"nextResumeCount":  nextCount,
			"maxResumes":       maxWorkerResumes,
			"remainingResumes": maxWorkerResumes - nextCount,
			"worktreePath":     rec.WorktreePath,
			"branch":           rec.Branch,
			"headSha":          headSHA,
			"commits":          commits,
			"dirtyFiles":       dirtyFiles,
			"artifacts":        artifacts,
			"harnessContext":   harnessCtx,
			"resumeSpec":       resumeSpec,
			"prompt":           resumePrompt,
			"env":              workerEnv,
		}, fmt.Sprintf("[dry-run] Would resume worker %s (%d/%d) in %s at %s", rec.WorkerKey, nextCount, maxWorkerResumes, rec.WorktreePath, shortSHA(headSHA)))
	}

	if reqID != "" {
		claim, cErr := claimIdempotency(reqID, "agent.resume", map[string]any{
			"workerKey": rec.WorkerKey,
			"cli":       targetCLI,
			"model":     targetModel,
			"space":     targetSpace,
			"conv":      effectiveConv,
			"note":      note,
		})
		if cErr != nil {
			return handleIdempotencyClaimErr(cErr)
		}
		if claim.Duplicate {
			return outOK(duplicateResultWithFlag(claim.Entry.Result), fmt.Sprintf("Duplicate resume request %s (returning existing result).", reqID))
		}
	}

	artifacts, err = ensureWorkerArtifacts(rec, "", "", "", headSHA, commits, diffStat, dirtyFiles)
	if err != nil {
		_ = releaseIdempotency(reqID)
		return outErr("artifact_write_failed", err.Error())
	}

	// Append resume marker to PROGRESS.md without clobbering prior history.
	if f, oErr := os.OpenFile(artifacts.Progress, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); oErr == nil {
		_, _ = fmt.Fprintf(f, "\n## Resume %d/%d (%s)\n- Head SHA: `%s`\n- Status: WORKING\n", nextCount, maxWorkerResumes, time.Now().UTC().Format(time.RFC3339), headSHA)
		if note != "" {
			_, _ = fmt.Fprintf(f, "- Note: %s\n", note)
		}
		_ = f.Close()
	}

	launchPayload := map[string]any{
		"action":      "agent.launch",
		"central":     false,
		"resume":      true,
		"resumeCount": nextCount,
		"workerKey":   rec.WorkerKey,
		"role":        rec.Role,
		"branch":      rec.Branch,
		"folder":      rec.WorktreePath,
		"tabName":     fmt.Sprintf("%s (resume %d)", workerTabName(rec.Role, strings.TrimPrefix(rec.Branch, "jh/")), nextCount),
		"prompt":      resumePrompt,
		"env":         workerEnv,
		"sandbox":     sandboxPlan,
	}
	if targetCLI != "" {
		launchPayload["cli"] = targetCLI
	}
	if targetModel != "" {
		launchPayload["model"] = targetModel
	}
	if targetSpace != "" {
		launchPayload["spaceId"] = targetSpace
	}
	if rec.ProjectID != "" {
		launchPayload["projectId"] = rec.ProjectID
	}
	if resumeSpec != nil {
		launchPayload["resumeSpec"] = resumeSpec
	}
	if reqID != "" {
		launchPayload["requestId"] = reqID
	}

	enqueueCmd(launchPayload)

	now := time.Now().UnixMilli()
	rec.ResumeCount = nextCount
	rec.LastResumedAt = now
	rec.WorkerStatus = "working"
	rec.CLI = targetCLI
	rec.Model = targetModel
	if effectiveConv != "" {
		rec.ConversationID = effectiveConv
	}
	rec.UpdatedAt = now
	if err := upsertWorker(rec); err != nil {
		_ = releaseIdempotency(reqID)
		return outErr("worker_update_failed", err.Error())
	}

	res := map[string]any{
		"workerKey":        rec.WorkerKey,
		"status":           rec.WorkerStatus,
		"resumeCount":      rec.ResumeCount,
		"maxResumes":       maxWorkerResumes,
		"remainingResumes": maxWorkerResumes - rec.ResumeCount,
		"worktreePath":     rec.WorktreePath,
		"branch":           rec.Branch,
		"headSha":          headSHA,
		"commits":          commits,
		"dirtyFiles":       dirtyFiles,
		"artifacts":        artifacts,
		"harnessContext":   harnessCtx,
		"resumeSpec":       resumeSpec,
		"prompt":           resumePrompt,
		"enqueued":         true,
	}
	if reqID != "" {
		res["requestId"] = reqID
		_ = completeIdempotency(reqID, res)
	}
	return outOK(res, fmt.Sprintf("Resumed worker %s (%d/%d) on branch %s at %s", rec.WorkerKey, rec.ResumeCount, maxWorkerResumes, rec.Branch, shortSHA(headSHA)))
}

func runAgentHandoff(rest []string) int {
	var (
		workerKey    string
		toHarness    string
		fromHarness  string
		convID       string
		userMessage  string
		deliveryNote string
		verdictNote  string
		modelArg     string
		spaceArg     string
		outPath      string
		reqID        string
		dryRun       bool
	)

	parseFlagVal := func(i *int, inlineVal string, hasInline bool) (string, bool) {
		if hasInline {
			return inlineVal, true
		}
		if *i+1 < len(rest) {
			*i++
			return rest[*i], true
		}
		return "", false
	}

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
		case "--worker":
			v, ok := parseFlagVal(&i, inlineVal, hasInline)
			if !ok {
				return outErr("usage", "Missing value for --worker")
			}
			workerKey = strings.TrimSpace(v)
		case "--to":
			v, ok := parseFlagVal(&i, inlineVal, hasInline)
			if !ok {
				return outErr("usage", "Missing value for --to")
			}
			toHarness = strings.TrimSpace(v)
		case "--from":
			v, ok := parseFlagVal(&i, inlineVal, hasInline)
			if !ok {
				return outErr("usage", "Missing value for --from")
			}
			fromHarness = strings.TrimSpace(v)
		case "--conv", "--conversation":
			v, ok := parseFlagVal(&i, inlineVal, hasInline)
			if !ok {
				return outErr("usage", "Missing value for --conv")
			}
			convID = strings.TrimSpace(v)
		case "--user-message", "--verbatim":
			v, ok := parseFlagVal(&i, inlineVal, hasInline)
			if !ok {
				return outErr("usage", "Missing value for --user-message")
			}
			userMessage = v
		case "--delivery":
			v, ok := parseFlagVal(&i, inlineVal, hasInline)
			if !ok {
				return outErr("usage", "Missing value for --delivery")
			}
			deliveryNote = v
		case "--verdict":
			v, ok := parseFlagVal(&i, inlineVal, hasInline)
			if !ok {
				return outErr("usage", "Missing value for --verdict")
			}
			verdictNote = v
		case "--model":
			v, ok := parseFlagVal(&i, inlineVal, hasInline)
			if !ok {
				return outErr("usage", "Missing value for --model")
			}
			modelArg = strings.TrimSpace(v)
		case "--space":
			v, ok := parseFlagVal(&i, inlineVal, hasInline)
			if !ok {
				return outErr("usage", "Missing value for --space")
			}
			spaceArg = strings.TrimSpace(v)
		case "--out":
			v, ok := parseFlagVal(&i, inlineVal, hasInline)
			if !ok {
				return outErr("usage", "Missing value for --out")
			}
			outPath = strings.TrimSpace(v)
		case "--request-id":
			v, ok := parseFlagVal(&i, inlineVal, hasInline)
			if !ok {
				return outErr("usage", "Missing value for --request-id")
			}
			reqID = strings.TrimSpace(v)
		case "--dry-run":
			dryRun = true
		default:
			if isFlagToken(tok) {
				return unknownFlagErr("agent handoff", tok)
			}
			if workerKey == "" {
				workerKey = strings.TrimSpace(tok)
			}
		}
	}

	if workerKey == "" || toHarness == "" {
		return outErr("usage", agentHandoffUsage)
	}

	recPtr, ok := findWorkerByKey(workerKey)
	if !ok {
		return outErr("not_found", fmt.Sprintf("Worker not found: %s", workerKey))
	}
	rec := *recPtr

	reg := newHarnessRegistry()
	targetAdapter, err := reg.Get(toHarness)
	if err != nil {
		return outErr("unknown_harness", err.Error())
	}
	targetID := targetAdapter.ID()

	sourceID := fromHarness
	if sourceID == "" {
		sourceID = rec.CLI
	}
	effectiveConv := convID
	if effectiveConv == "" {
		effectiveConv = rec.ConversationID
	}

	headSHA, _, commits, diffStat, dirtyFiles, err := gitWorktreeSnapshot(rec.WorktreePath, rec.BaseSHA)
	if err != nil {
		return outErr("worktree_unavailable", err.Error())
	}

	verbatim := userMessage
	if strings.TrimSpace(verbatim) == "" {
		verbatim = rec.Task
	}

	sourceCtx := inspectHarnessContext(reg, sourceID, effectiveConv)
	targetIsStub := isStubHarnessAdapter(targetAdapter)

	launchSpec, _ := targetAdapter.BuildLaunch(harness.LaunchRequest{
		Model: modelArg,
		Cwd:   rec.WorktreePath,
	})
	manualCmd := strings.Join(launchSpec.Argv, " ")
	if manualCmd == "" {
		manualCmd = targetID
	}

	paths := workerArtifactPaths(rec)
	packagePath := outPath
	if packagePath == "" {
		packagePath = filepath.Join(paths.Dir, fmt.Sprintf("handoff-%s.md", sanitizeSlug(targetID)))
	}

	var pkgBuf strings.Builder
	pkgBuf.WriteString(fmt.Sprintf("# Handoff Package — %s (%s -> %s)\n\n", rec.WorkerKey, nonEmptyStr(sourceID, "unknown"), targetID))
	pkgBuf.WriteString(fmt.Sprintf("- Generated: %s\n", time.Now().UTC().Format(time.RFC3339)))
	pkgBuf.WriteString(fmt.Sprintf("- Worker: `%s` (role `%s`)\n", rec.WorkerKey, rec.Role))
	pkgBuf.WriteString(fmt.Sprintf("- Worktree: `%s`\n", rec.WorktreePath))
	pkgBuf.WriteString(fmt.Sprintf("- Branch: `%s`\n", rec.Branch))
	pkgBuf.WriteString(fmt.Sprintf("- Base SHA: `%s`\n", rec.BaseSHA))
	pkgBuf.WriteString(fmt.Sprintf("- Current HEAD: `%s`\n", headSHA))
	if rec.Gate != "" {
		pkgBuf.WriteString(fmt.Sprintf("- Quality Gate: `%s`\n", rec.Gate))
	}
	if rec.Boundary != "" {
		pkgBuf.WriteString(fmt.Sprintf("- Boundary: `%s`\n", rec.Boundary))
	}
	pkgBuf.WriteString("\n## Verbatim User Request\n\n")
	pkgBuf.WriteString(verbatim)
	pkgBuf.WriteString("\n\n## Artifacts\n\n")
	pkgBuf.WriteString(fmt.Sprintf("- `tarefa.md`: `%s`\n", paths.Tarefa))
	pkgBuf.WriteString(fmt.Sprintf("- `entrega.md`: `%s`\n", paths.Entrega))
	pkgBuf.WriteString(fmt.Sprintf("- `veredito.md`: `%s`\n", paths.Veredito))
	pkgBuf.WriteString(fmt.Sprintf("- `PROGRESS.md`: `%s`\n", paths.Progress))

	if len(commits) > 0 {
		pkgBuf.WriteString("\n## Commits Since Base\n\n")
		for _, c := range commits {
			pkgBuf.WriteString("- " + c + "\n")
		}
	}
	if diffStat != "" {
		pkgBuf.WriteString("\n## Diff Stat\n\n```\n" + diffStat + "\n```\n")
	}
	if len(dirtyFiles) > 0 {
		pkgBuf.WriteString("\n## Uncommitted Changes\n\n```\n" + strings.Join(dirtyFiles, "\n") + "\n```\n")
	}
	if sourceCtx.Title != "" || len(sourceCtx.Artifacts) > 0 || sourceCtx.Excerpt != "" {
		pkgBuf.WriteString("\n## Source Harness Context\n\n")
		if sourceCtx.Title != "" {
			pkgBuf.WriteString(fmt.Sprintf("- Conversation: `%s` (%s)\n", sourceCtx.ConvID, sourceCtx.Title))
		}
		if len(sourceCtx.Artifacts) > 0 {
			pkgBuf.WriteString("- Source Artifacts: " + strings.Join(sourceCtx.Artifacts, ", ") + "\n")
		}
		if sourceCtx.Excerpt != "" {
			pkgBuf.WriteString("\n```\n" + sourceCtx.Excerpt + "\n```\n")
		}
	}
	pkgBuf.WriteString("\n## Continuation Instructions\n\n")
	pkgBuf.WriteString(fmt.Sprintf("1. Open worktree `%s` on branch `%s` (HEAD `%s`).\n", rec.WorktreePath, rec.Branch, shortSHA(headSHA)))
	pkgBuf.WriteString(fmt.Sprintf("2. Read `%s`, `%s`, and `%s`.\n", paths.Tarefa, paths.Entrega, paths.Veredito))
	pkgBuf.WriteString(fmt.Sprintf("3. Manual launch command: `cd %s && %s`\n", rec.WorktreePath, manualCmd))
	packageContent := pkgBuf.String()

	if dryRun {
		return outOK(map[string]any{
			"dryRun":              true,
			"workerKey":           rec.WorkerKey,
			"sourceHarness":       sourceID,
			"targetHarness":       targetID,
			"targetIsStub":        targetIsStub,
			"manualFallback":      targetIsStub,
			"packagePath":         packagePath,
			"artifacts":           paths,
			"manualCommand":       manualCmd,
			"verbatimUserRequest": verbatim,
			"headSha":             headSHA,
			"commits":             commits,
			"sourceContext":       sourceCtx,
		}, fmt.Sprintf("[dry-run] Handoff %s -> %s (stub=%v, package=%s)", nonEmptyStr(sourceID, "unknown"), targetID, targetIsStub, packagePath))
	}

	if reqID != "" {
		claim, cErr := claimIdempotency(reqID, "agent.handoff", map[string]any{
			"workerKey":   rec.WorkerKey,
			"to":          targetID,
			"from":        sourceID,
			"conv":        effectiveConv,
			"userMessage": verbatim,
			"model":       modelArg,
			"out":         packagePath,
		})
		if cErr != nil {
			return handleIdempotencyClaimErr(cErr)
		}
		if claim.Duplicate {
			return outOK(duplicateResultWithFlag(claim.Entry.Result), fmt.Sprintf("Duplicate handoff request %s (returning existing result).", reqID))
		}
	}

	// Write tarefa.md, entrega.md, veredito.md and handoff package (0600).
	paths, err = ensureWorkerArtifacts(rec, verbatim, deliveryNote, verdictNote, headSHA, commits, diffStat, dirtyFiles)
	if err != nil {
		_ = releaseIdempotency(reqID)
		return outErr("artifact_write_failed", err.Error())
	}
	if err := os.MkdirAll(filepath.Dir(packagePath), 0o700); err != nil {
		_ = releaseIdempotency(reqID)
		return outErr("handoff_write_failed", err.Error())
	}
	if err := writeAtomicMode(packagePath, []byte(packageContent), 0o600); err != nil {
		_ = releaseIdempotency(reqID)
		return outErr("handoff_write_failed", err.Error())
	}

	// Stub target harnesses cannot perform automated session transfer:
	// fail with a clear structured error AND provide the generated manual handoff package.
	if targetIsStub {
		_ = releaseIdempotency(reqID)
		return outErrDetails(
			"handoff_manual_required",
			fmt.Sprintf("Target harness %q is a stub adapter without native handoff/session transfer; generated manual handoff package at %s.", targetID, packagePath),
			false,
			map[string]any{
				"workerKey":           rec.WorkerKey,
				"sourceHarness":       sourceID,
				"targetHarness":       targetID,
				"targetIsStub":        true,
				"manualFallback":      true,
				"packagePath":         packagePath,
				"artifacts":           paths,
				"manualCommand":       manualCmd,
				"worktreePath":        rec.WorktreePath,
				"branch":              rec.Branch,
				"headSha":             headSHA,
				"verbatimUserRequest": verbatim,
				"sourceContext":       sourceCtx,
			},
		)
	}

	// Supported harness: enqueue launch in the same worktree/branch with the handoff prompt.
	targetSpace := spaceArg
	if targetSpace == "" {
		targetSpace = rec.SpaceID
	}
	workerEnv := buildWorkerEnvForRecord(rec, rec.ResumeCount)
	workerEnv["JAMES_HANDOFF_PACKAGE"] = packagePath
	workerEnv["JAMES_HANDOFF_FROM"] = sourceID
	sandboxPlan := buildSandboxPlan(rec.WorktreePath, rec.ProgressPath, workerEnv, targetID)
	workerEnv = sandboxPlan.Env

	memSummary := fmt.Sprintf("Handoff from %s to %s at %s", nonEmptyStr(sourceID, "unknown"), targetID, shortSHA(headSHA))
	memRecorded, memNote := recordWorkerOutcomeToMemory(rec, "handoff", memSummary, dirtyFiles)
	memBrief := aiMemorySearchBrief(strings.TrimSpace(rec.WorkerKey+" "+rec.Role), 6)

	handoffPrompt := fmt.Sprintf(
		"HANDOFF for worker %s from %s -> %s.\nRead the handoff package at %s (and artifacts: tarefa=%s, entrega=%s, veredito=%s).\nWorktree: %s | Branch: %s | HEAD: %s\n\nVerbatim User Request:\n%s\n",
		rec.WorkerKey, nonEmptyStr(sourceID, "unknown"), targetID,
		packagePath, paths.Tarefa, paths.Entrega, paths.Veredito,
		rec.WorktreePath, rec.Branch, shortSHA(headSHA), verbatim,
	)
	if memBrief != "" {
		handoffPrompt = "Project memory context:\n" + memBrief + "\n\n" + handoffPrompt
	}

	memInstalled := findAiMemoryBin() != ""
	memRunning := memInstalled && isAiMemoryRunning()
	launchPayload := map[string]any{
		"action":         "agent.launch",
		"central":        false,
		"memory":         aiMemoryDefaultEnabled(loadConfig(), memInstalled, memRunning),
		"handoff":        true,
		"handoffFrom":    sourceID,
		"handoffPackage": packagePath,
		"workerKey":      rec.WorkerKey,
		"role":           rec.Role,
		"branch":         rec.Branch,
		"folder":         rec.WorktreePath,
		"cli":            targetID,
		"tabName":        fmt.Sprintf("%s (%s)", workerTabName(rec.Role, strings.TrimPrefix(rec.Branch, "jh/")), targetID),
		"prompt":         handoffPrompt,
		"env":            workerEnv,
		"sandbox":        sandboxPlan,
	}
	if modelArg != "" {
		launchPayload["model"] = modelArg
	}
	if targetSpace != "" {
		launchPayload["spaceId"] = targetSpace
	}
	if rec.ProjectID != "" {
		launchPayload["projectId"] = rec.ProjectID
	}
	if reqID != "" {
		launchPayload["requestId"] = reqID
	}

	enqueueCmd(launchPayload)

	now := time.Now().UnixMilli()
	rec.CLI = targetID
	if modelArg != "" {
		rec.Model = modelArg
	}
	rec.HandoffCount++
	rec.LastHandoffTo = targetID
	rec.LastHandoffAt = now
	rec.WorkerStatus = "working"
	rec.UpdatedAt = now
	if err := upsertWorker(rec); err != nil {
		_ = releaseIdempotency(reqID)
		return outErr("worker_update_failed", err.Error())
	}

	res := map[string]any{
		"workerKey":           rec.WorkerKey,
		"memoryRecorded":      memRecorded,
		"memoryNote":          memNote,
		"sourceHarness":       sourceID,
		"targetHarness":       targetID,
		"targetIsStub":        false,
		"manualFallback":      false,
		"packagePath":         packagePath,
		"artifacts":           paths,
		"worktreePath":        rec.WorktreePath,
		"branch":              rec.Branch,
		"headSha":             headSHA,
		"commits":             commits,
		"verbatimUserRequest": verbatim,
		"sourceContext":       sourceCtx,
		"enqueued":            true,
	}
	if reqID != "" {
		res["requestId"] = reqID
		_ = completeIdempotency(reqID, res)
	}
	return outOK(res, fmt.Sprintf("Handed off worker %s (%s -> %s), package at %s", rec.WorkerKey, nonEmptyStr(sourceID, "unknown"), targetID, packagePath))
}

func nonEmptyStr(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}
