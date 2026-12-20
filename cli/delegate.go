package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"james-herdr/internal/harness"
)

const agentDelegateUsage = `Usage: james-herdr agent delegate --task "<text>" [--role implementer|reviewer|tester|researcher] [--mode assign|handoff] [--no-worktree] [--gate "<cmd>"] [--project P] [--repo|--folder PATH] [--base REF] [--branch NAME] [--target-branch NAME] [--slug SLUG] [--cli C] [--model M] [--space S] [--boundary PATHS] [--env-allow PATTERNS] [--request-id ID] [--dry-run] [--wait] [--timeout SEC] [--gate-timeout SEC]`

const (
	currentPortsVersion = 1
	portRangeMin        = 10000
	portRangeMax        = 19999
	portBlockSize       = 10
	maxPortAllocTries   = 3
)

type PortAllocation struct {
	WorkerKey string `json:"workerKey"`
	ProjectID string `json:"projectId,omitempty"`
	PID       int    `json:"pid,omitempty"`
	Start     int    `json:"start"`
	End       int    `json:"end"`
	Size      int    `json:"size"`
	CreatedAt int64  `json:"createdAt"`
	UpdatedAt int64  `json:"updatedAt"`
}

type PortsDoc struct {
	Version     int                       `json:"version"`
	Allocations map[string]PortAllocation `json:"allocations"`
}

type SandboxMount struct {
	Mode   string `json:"mode"` // ro | rw | tmpfs
	Source string `json:"source,omitempty"`
	Target string `json:"target"`
}

type SandboxPlan struct {
	Mode        string            `json:"mode"` // bwrap | degraded
	BwrapPath   string            `json:"bwrapPath,omitempty"`
	Available   bool              `json:"available"`
	Degraded    bool              `json:"degraded"`
	Warning     string            `json:"warning,omitempty"`
	NoSecrets   bool              `json:"noSecrets"`
	StrippedEnv []string          `json:"strippedEnv,omitempty"`
	Mounts      []SandboxMount    `json:"mounts"`
	Command     []string          `json:"command"`
	Env         map[string]string `json:"env,omitempty"`
}

var (
	portAvailableProbe = defaultPortAvailableProbe
	sandboxLookPath    = exec.LookPath
)

func portsFile() string {
	return filepath.Join(dataDir(), "ports.json")
}

func defaultPortAvailableProbe(port int) bool {
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return false
	}
	_ = ln.Close()
	return true
}

func isPortBlockFree(start, end int) bool {
	for p := start; p <= end; p++ {
		if !portAvailableProbe(p) {
			return false
		}
	}
	return true
}

func loadPortsUnlocked() PortsDoc {
	ensureDirs()
	raw, err := os.ReadFile(portsFile())
	if err != nil {
		return PortsDoc{Version: currentPortsVersion, Allocations: map[string]PortAllocation{}}
	}
	var doc PortsDoc
	if err := json.Unmarshal(raw, &doc); err != nil || doc.Version < 0 {
		return PortsDoc{Version: currentPortsVersion, Allocations: map[string]PortAllocation{}}
	}
	if doc.Version == 0 {
		doc.Version = currentPortsVersion
	}
	if doc.Allocations == nil {
		doc.Allocations = map[string]PortAllocation{}
	}
	return doc
}

func savePortsUnlocked(doc PortsDoc) error {
	ensureDirs()
	if doc.Version < currentPortsVersion {
		doc.Version = currentPortsVersion
	}
	if doc.Allocations == nil {
		doc.Allocations = map[string]PortAllocation{}
	}
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomicMode(portsFile(), append(b, '\n'), 0o600)
}

func findFreePortBlock(doc PortsDoc) (int, int, bool) {
	for start := portRangeMin; start+portBlockSize-1 <= portRangeMax; start += portBlockSize {
		end := start + portBlockSize - 1
		overlap := false
		for _, alloc := range doc.Allocations {
			if !(end < alloc.Start || start > alloc.End) {
				overlap = true
				break
			}
		}
		if overlap {
			continue
		}
		if !isPortBlockFree(start, end) {
			continue
		}
		return start, end, true
	}
	return 0, 0, false
}

func allocateWorkerPorts(workerKey, projectID string, pidOpt ...int) (PortAllocation, error) {
	pid := 0
	if len(pidOpt) > 0 && pidOpt[0] > 0 {
		pid = pidOpt[0]
	}
	var lastErr error
	for attempt := 1; attempt <= maxPortAllocTries; attempt++ {
		var result PortAllocation
		err := withFileLock(portsFile()+".lock", func() error {
			doc := loadPortsUnlocked()
			if existing, ok := doc.Allocations[workerKey]; ok {
				if pid > 0 && existing.PID == 0 {
					existing.PID = pid
					existing.UpdatedAt = time.Now().UnixMilli()
					doc.Allocations[workerKey] = existing
					if err := savePortsUnlocked(doc); err != nil {
						return err
					}
				}
				result = existing
				return nil
			}
			start, end, ok := findFreePortBlock(doc)
			if !ok {
				return fmt.Errorf("no free port block available in %d-%d (block size %d)", portRangeMin, portRangeMax, portBlockSize)
			}
			now := time.Now().UnixMilli()
			alloc := PortAllocation{
				WorkerKey: workerKey,
				ProjectID: projectID,
				PID:       pid,
				Start:     start,
				End:       end,
				Size:      portBlockSize,
				CreatedAt: now,
				UpdatedAt: now,
			}
			doc.Allocations[workerKey] = alloc
			if err := savePortsUnlocked(doc); err != nil {
				return err
			}
			result = alloc
			return nil
		})
		if err == nil {
			return result, nil
		}
		lastErr = err
	}
	return PortAllocation{}, fmt.Errorf("port allocation failed after %d attempts: %w", maxPortAllocTries, lastErr)
}

func previewWorkerPorts(workerKey, projectID string) (PortAllocation, error) {
	var result PortAllocation
	err := withFileLock(portsFile()+".lock", func() error {
		doc := loadPortsUnlocked()
		start, end, ok := findFreePortBlock(doc)
		if !ok {
			return fmt.Errorf("no free port block available in %d-%d (block size %d)", portRangeMin, portRangeMax, portBlockSize)
		}
		result = PortAllocation{
			WorkerKey: workerKey,
			ProjectID: projectID,
			Start:     start,
			End:       end,
			Size:      portBlockSize,
		}
		return nil
	})
	return result, err
}

func releaseWorkerPorts(workerKey string) error {
	if strings.TrimSpace(workerKey) == "" {
		return nil
	}
	return withFileLock(portsFile()+".lock", func() error {
		doc := loadPortsUnlocked()
		if _, ok := doc.Allocations[workerKey]; !ok {
			return nil
		}
		delete(doc.Allocations, workerKey)
		return savePortsUnlocked(doc)
	})
}

func isSecretEnvKey(k string) bool {
	u := strings.ToUpper(strings.TrimSpace(k))
	if u == "" {
		return false
	}
	if strings.HasPrefix(u, "JAMES_") || u == "PORT" || u == "PATH" || u == "HOME" || u == "USER" || u == "SHELL" || u == "TERM" || u == "TMPDIR" || u == "LANG" || strings.HasPrefix(u, "LC_") || strings.HasPrefix(u, "XDG_") {
		return false
	}
	secretMarkers := []string{
		"SECRET", "TOKEN", "PASSWORD", "PASSWD", "API_KEY", "APIKEY",
		"PRIVATE_KEY", "ACCESS_KEY", "CREDENTIAL", "AUTH_", "_AUTH",
		"BEARER", "AWS_", "OPENAI_", "ANTHROPIC_", "GEMINI_", "STRIPE_",
		"DB_PASS", "DATABASE_URL", "GH_TOKEN", "GITHUB_TOKEN",
	}
	for _, m := range secretMarkers {
		if strings.Contains(u, m) {
			return true
		}
	}
	return false
}

func collectSecretHostEnvKeys(environ []string) []string {
	var keys []string
	seen := map[string]bool{}
	for _, kv := range environ {
		eq := strings.IndexByte(kv, '=')
		if eq <= 0 {
			continue
		}
		k := kv[:eq]
		if !seen[k] && isSecretEnvKey(k) {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}

func isAgentSessionEnvKey(k string) bool {
	u := strings.ToUpper(strings.TrimSpace(k))
	if u == "" {
		return false
	}
	if u == "CLAUDECODE" ||
		strings.HasPrefix(u, "CLAUDE_CODE_") ||
		strings.HasPrefix(u, "CODEX_") ||
		strings.HasPrefix(u, "OPENCODE_") ||
		strings.HasPrefix(u, "AGY_") ||
		strings.HasPrefix(u, "ANTIGRAVITY_") ||
		strings.HasPrefix(u, "CURSOR_") {
		return true
	}
	return false
}

func permissionRank(level string) int {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "full":
		return 3
	case "delegate":
		return 2
	case "worker", "":
		return 1
	default:
		return 1
	}
}

func effectiveCallerPermissionLevel() string {
	callerKey := strings.TrimSpace(os.Getenv("JAMES_WORKER_KEY"))
	callerEnv := strings.TrimSpace(os.Getenv("JAMES_PERMISSION_LEVEL"))
	if callerKey == "" && callerEnv == "" {
		return "full"
	}
	if callerKey != "" {
		if rec, ok := findWorkerByKey(callerKey); ok && strings.TrimSpace(rec.PermissionLevel) != "" {
			return strings.ToLower(strings.TrimSpace(rec.PermissionLevel))
		}
	}
	if callerEnv != "" {
		return strings.ToLower(callerEnv)
	}
	return "worker"
}

func sanitizeWorkerEnv(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		if isSecretEnvKey(k) || isAgentSessionEnvKey(k) {
			continue
		}
		out[k] = v
	}
	return out
}

// mergeSanitizedHostEnv builds a worker environment by copying non-secret,
// non-session variables from environ and applying base overrides on top.
func mergeSanitizedHostEnv(base map[string]string, environ []string) map[string]string {
	out := make(map[string]string, len(environ)+len(base))
	for _, kv := range environ {
		eq := strings.IndexByte(kv, '=')
		if eq <= 0 {
			continue
		}
		k := kv[:eq]
		if isSecretEnvKey(k) || isAgentSessionEnvKey(k) {
			continue
		}
		out[k] = kv[eq+1:]
	}
	for k, v := range base {
		if isSecretEnvKey(k) || isAgentSessionEnvKey(k) {
			continue
		}
		out[k] = v
	}
	return out
}

func buildSandboxPlan(worktreePath, progressPath string, workerEnv map[string]string, cliArg string) SandboxPlan {
	mounts := []SandboxMount{}
	for _, roDir := range []string{"/usr", "/bin", "/lib", "/lib64", "/etc"} {
		if _, err := os.Stat(roDir); err == nil {
			mounts = append(mounts, SandboxMount{Mode: "ro", Source: roDir, Target: roDir})
		}
	}
	mounts = append(mounts, SandboxMount{Mode: "rw", Source: worktreePath, Target: worktreePath})
	progressDir := filepath.Dir(progressPath)
	if progressDir != "" && progressDir != "." {
		mounts = append(mounts, SandboxMount{Mode: "rw", Source: progressDir, Target: progressDir})
	}
	mounts = append(mounts, SandboxMount{Mode: "tmpfs", Target: "/tmp"})

	cliCmd := []string{"agent"}
	if strings.TrimSpace(cliArg) != "" {
		cliCmd = []string{strings.TrimSpace(cliArg)}
	}
	cleanEnv := sanitizeWorkerEnv(workerEnv)
	stripped := collectSecretHostEnvKeys(os.Environ())

	if bwrapPath, err := sandboxLookPath("bwrap"); err == nil && strings.TrimSpace(bwrapPath) != "" {
		cmd := []string{bwrapPath, "--die-with-parent", "--unshare-pid"}
		for _, m := range mounts {
			switch m.Mode {
			case "ro":
				cmd = append(cmd, "--ro-bind", m.Source, m.Target)
			case "rw":
				cmd = append(cmd, "--bind", m.Source, m.Target)
			case "tmpfs":
				cmd = append(cmd, "--tmpfs", m.Target)
			}
		}
		cmd = append(cmd, "--chdir", worktreePath, "--")
		cmd = append(cmd, cliCmd...)
		return SandboxPlan{
			Mode:        "bwrap",
			BwrapPath:   bwrapPath,
			Available:   true,
			Degraded:    false,
			NoSecrets:   true,
			StrippedEnv: stripped,
			Mounts:      mounts,
			Command:     cmd,
			Env:         cleanEnv,
		}
	}

	return SandboxPlan{
		Mode:        "degraded",
		Available:   false,
		Degraded:    true,
		Warning:     "bwrap not found in PATH; running in degraded sandbox mode without filesystem/namespace isolation and with secret env vars stripped.",
		NoSecrets:   true,
		StrippedEnv: stripped,
		Mounts:      mounts,
		Command:     cliCmd,
		Env:         cleanEnv,
	}
}

func formatDryRunHuman(branch, worktreePath string, ports PortAllocation, plan SandboxPlan) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("Dry-run delegate plan (no files, worktrees, or queues modified):\n"))
	b.WriteString(fmt.Sprintf("  Branch:   %s\n", branch))
	b.WriteString(fmt.Sprintf("  Worktree: %s\n", worktreePath))
	b.WriteString(fmt.Sprintf("  Ports:    %d-%d (size %d)\n", ports.Start, ports.End, ports.Size))
	b.WriteString(fmt.Sprintf("  Sandbox:  %s (degraded=%v, noSecrets=%v)\n", plan.Mode, plan.Degraded, plan.NoSecrets))
	if plan.Warning != "" {
		b.WriteString(fmt.Sprintf("  Warning:  %s\n", plan.Warning))
	}
	b.WriteString("  Mounts:\n")
	for _, m := range plan.Mounts {
		if m.Source != "" {
			b.WriteString(fmt.Sprintf("    - [%s] %s -> %s\n", m.Mode, m.Source, m.Target))
		} else {
			b.WriteString(fmt.Sprintf("    - [%s] %s\n", m.Mode, m.Target))
		}
	}
	b.WriteString(fmt.Sprintf("  Command:  %s\n", strings.Join(plan.Command, " ")))
	return b.String()
}

var defaultEnvAllowlist = []string{
	".env",
	".env.local",
	".env.development",
	".env.test",
	".env.example",
	".env.testing",
}

func isForbiddenEnvFile(rel string) (bool, string) {
	base := filepath.Base(rel)
	lower := strings.ToLower(base)
	if strings.HasSuffix(lower, ".production") || strings.Contains(base, "PROD") || strings.Contains(lower, ".prod.") {
		return true, "production env file"
	}
	if strings.HasSuffix(lower, ".pem") || strings.HasSuffix(lower, ".key") {
		return true, "private key file"
	}
	if lower == "credentials.json" || strings.HasSuffix(lower, ".credentials.json") {
		return true, "credentials file"
	}
	return false, ""
}

var nonSlugCharsRe = regexp.MustCompile(`[^a-z0-9]+`)

func isReadOnlyWorkerRole(role string) bool {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "researcher", "reviewer", "audit", "auditor", "readonly", "read-only":
		return true
	default:
		return false
	}
}

func sanitizeSlug(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = nonSlugCharsRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if len(s) > 36 {
		s = strings.TrimRight(s[:36], "-")
	}
	return s
}

func makeDelegateSlug(explicitSlug, task string) string {
	if s := sanitizeSlug(explicitSlug); s != "" {
		return s
	}
	base := sanitizeSlug(task)
	if base == "" {
		base = "worker"
	}
	if len(base) > 24 {
		base = strings.TrimRight(base[:24], "-")
	}
	return base + "-" + randHex(3)
}

func isPathWithin(child, parent string) bool {
	cAbs, err1 := filepath.Abs(expandHome(child))
	pAbs, err2 := filepath.Abs(expandHome(parent))
	if err1 != nil || err2 != nil {
		return false
	}
	if cReal, err := filepath.EvalSymlinks(cAbs); err == nil {
		cAbs = cReal
	}
	if pReal, err := filepath.EvalSymlinks(pAbs); err == nil {
		pAbs = pReal
	}
	rel, err := filepath.Rel(pAbs, cAbs)
	if err != nil {
		return false
	}
	return rel == "." || (!strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && rel != "..")
}

func copyEnvAllowlist(repoRoot, worktreePath string, patterns []string) ([]string, error) {
	if len(patterns) == 0 {
		return []string{}, nil
	}
	seen := map[string]bool{}
	var copied []string
	for _, rawPat := range patterns {
		pat := strings.TrimSpace(rawPat)
		if pat == "" || filepath.IsAbs(pat) || strings.Contains(pat, "..") {
			continue
		}
		matches, err := filepath.Glob(filepath.Join(repoRoot, pat))
		if err != nil {
			continue
		}
		sort.Strings(matches)
		for _, src := range matches {
			rel, err := filepath.Rel(repoRoot, src)
			if err != nil || strings.HasPrefix(rel, "..") {
				continue
			}
			if seen[rel] {
				continue
			}
			if forbidden, _ := isForbiddenEnvFile(rel); forbidden {
				continue
			}
			info, err := os.Lstat(src)
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
			data, err := os.ReadFile(src)
			if err != nil {
				return copied, fmt.Errorf("read env file %s: %w", rel, err)
			}
			if bytes.Contains(data, []byte("sk_live_")) {
				continue
			}
			dst := filepath.Join(worktreePath, rel)
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return copied, fmt.Errorf("mkdir for env file %s: %w", rel, err)
			}
			if err := os.WriteFile(dst, data, 0o600); err != nil {
				return copied, fmt.Errorf("write env file %s: %w", rel, err)
			}
			if err := os.Chmod(dst, 0o600); err != nil {
				return copied, fmt.Errorf("chmod env file %s: %w", rel, err)
			}
			seen[rel] = true
			copied = append(copied, rel)
		}
	}
	if copied == nil {
		return []string{}, nil
	}
	return copied, nil
}

func writeInitialProgressFile(progressPath string, rec WorkerRecord) error {
	if err := os.MkdirAll(filepath.Dir(progressPath), 0o700); err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	content := fmt.Sprintf(`# Worker Progress: %s

- Status: WORKING
- Role: %s
- Branch: %s
- Base SHA: %s
- Worktree: %s
- Quality Gate: %s
- Task: %s

## Log
- [%s] Worker spawned; awaiting implementation and gate verification.
`, rec.WorkerKey, rec.Role, rec.Branch, rec.BaseSHA, rec.WorktreePath, rec.Gate, rec.Task, now)
	return writeAtomicMode(progressPath, []byte(content), 0o600)
}

func buildWorkerSpawnPrompt(rec WorkerRecord, projectName, boundary string) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("You are an ephemeral %s worker (`%s`).\n", rec.Role, rec.WorkerKey))
	if projectName != "" {
		b.WriteString(fmt.Sprintf("Project: %s (%s)\n", projectName, rec.ProjectID))
	}
	b.WriteString(fmt.Sprintf("Task: %s\n", rec.Task))
	b.WriteString(fmt.Sprintf("Worktree: %s\n", rec.WorktreePath))
	b.WriteString(fmt.Sprintf("Branch: %s (base SHA: %s)\n", rec.Branch, rec.BaseSHA))
	if boundary != "" {
		b.WriteString(fmt.Sprintf("Boundary (allowed files/paths): %s\n", boundary))
	}
	if rec.Gate != "" {
		b.WriteString(fmt.Sprintf("Quality Gate (must pass before finishing): `%s`\n", rec.Gate))
	}
	b.WriteString(fmt.Sprintf("Progress file: %s\n", rec.ProgressPath))
	b.WriteString("\nRules:\n")
	if rec.NoWorktree {
		b.WriteString("- Read-only task (--no-worktree): do NOT modify repository files, branches, or commits.\n")
	} else {
		b.WriteString("- Verify you are starting at the exact base SHA above before making changes.\n")
		b.WriteString("- Edit files ONLY inside your worktree and commit ONLY on your assigned branch.\n")
		b.WriteString("- NEVER run `git stash`, `git commit --amend`, `git push`, `git add .`, `git add -A`, `git commit -a`, or `--no-verify`.\n")
		b.WriteString("- NEVER create symlinks, touch files outside your boundary/worktree, or commit `PROGRESS.md` or state files.\n")
	}
	b.WriteString("- NEVER message other agents or delegate sub-workers; report out-of-scope discoveries in your final summary.\n")
	if rec.Gate != "" {
		b.WriteString("- Run the Quality Gate command and ensure it exits 0 before reporting completion.\n")
	}
	b.WriteString("- Update the Progress file atomically with status `DONE` (plus final commit SHA and structured summary: STATUS, FILES, VERIFICATION, DECISIONS, RISKS, POINTERS) when complete, or `NEEDS_INPUT` / `BLOCKED` if blocked.\n")
	return b.String()
}

func workerTabName(role, slug string) string {
	name := role + ":" + slug
	if len(name) > 28 {
		return name[:28]
	}
	return name
}

func resolveDelegateRepoRoot(repoArg string, proj *Project) (string, error) {
	if strings.TrimSpace(repoArg) != "" {
		return resolveGitRoot(repoArg)
	}
	if proj != nil {
		for _, f := range proj.Folders {
			if strings.TrimSpace(f.Path) == "" {
				continue
			}
			if root, err := resolveGitRoot(f.Path); err == nil {
				return root, nil
			}
		}
	}
	return resolveGitRoot(".")
}

const (
	defaultWaitTimeoutSeconds = 1800
	defaultGateTimeoutSeconds = 600
	gateLogTailLines          = 200
	gateLogRetention          = 14 * 24 * time.Hour
)

var (
	delegateWaitPollInterval = 250 * time.Millisecond
	lookupHarnessStatus      = defaultLookupHarnessStatus
	progressStatusLineRe     = regexp.MustCompile(`(?i)^\s*(?:-\s*)?status\s*:\s*([a-z0-9_-]+)`)
	gateLogFailLineRe        = regexp.MustCompile(`(?m)^(?:FAIL(?:ED)?(?:\s|:|$)|--- FAIL:|\s*FAILURES!$|panic:|Tests:\s+\d+\s+failed|=+\s+\d+\s+failed)`)
)

type WaitOutcome struct {
	Completed      bool   `json:"completed"`
	TimedOut       bool   `json:"timedOut,omitempty"`
	TerminalStatus string `json:"terminalStatus,omitempty"`
	Classification string `json:"classification"`
	ProgressStatus string `json:"progressStatus,omitempty"`
	AgentStatus    string `json:"agentStatus,omitempty"`
	HarnessStatus  string `json:"harnessStatus,omitempty"`
	NeedsApproval  bool   `json:"needsApproval,omitempty"`
	ApprovalReason string `json:"approvalReason,omitempty"`
	ProgressTail   string `json:"progressTail,omitempty"`
	ElapsedMs      int64  `json:"elapsedMs"`
}

type GateResult struct {
	Command       string `json:"command"`
	Passed        bool   `json:"passed"`
	Verdict       string `json:"verdict"` // pass | fail | timeout | skipped
	VerdictReason string `json:"verdictReason,omitempty"`
	ExitCode      int    `json:"exitCode"`
	TimedOut      bool   `json:"timedOut,omitempty"`
	DurationMs    int64  `json:"durationMs"`
	LogPath       string `json:"logPath,omitempty"`
	LogBytes      int    `json:"logBytes,omitempty"`
	TotalLines    int    `json:"totalLines,omitempty"`
	Tail          string `json:"tail,omitempty"`
}

func gateLogsDir() string {
	return filepath.Join(dataDir(), "gate-logs")
}

func pruneOldGateLogs(dir string, now time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := now.Add(-gateLogRetention)
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".log") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if info.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

func parseDurationSecondsFlag(raw string) (time.Duration, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, fmt.Errorf("empty timeout value")
	}
	if secs, err := strconv.Atoi(s); err == nil {
		if secs <= 0 {
			return 0, fmt.Errorf("timeout must be positive: %s", raw)
		}
		return time.Duration(secs) * time.Second, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("invalid timeout %q (use seconds or Go duration like 30s, 5m)", raw)
	}
	return d, nil
}

func normalizeProgressStatus(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "done", "completed", "finished":
		return "done"
	case "needs_input", "needs-input", "waiting_input", "approval":
		return "needs_input"
	case "blocked":
		return "blocked"
	case "failed", "error":
		return "failed"
	case "working", "in_progress", "in-progress", "running", "spawning":
		return "working"
	case "":
		return ""
	default:
		return strings.ToLower(strings.TrimSpace(raw))
	}
}

func parseProgressFile(progressPath string) (status string, tail string) {
	raw, err := os.ReadFile(progressPath)
	if err != nil {
		return "", ""
	}
	text := string(raw)
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	for _, line := range lines {
		if m := progressStatusLineRe.FindStringSubmatch(line); len(m) > 1 {
			status = normalizeProgressStatus(m[1])
		}
	}
	if len(lines) > 20 {
		tail = strings.Join(lines[len(lines)-20:], "\n")
	} else {
		tail = strings.Join(lines, "\n")
	}
	return status, tail
}

func tailLines(text string, maxLines int) (tail string, totalLines int) {
	trimmed := strings.TrimRight(text, "\n")
	if trimmed == "" {
		return "", 0
	}
	lines := strings.Split(trimmed, "\n")
	totalLines = len(lines)
	if maxLines > 0 && len(lines) > maxLines {
		return strings.Join(lines[len(lines)-maxLines:], "\n"), totalLines
	}
	return strings.Join(lines, "\n"), totalLines
}

func defaultLookupHarnessStatus(cliName, worktreePath string) (status string, needsApproval bool, approvalReason string) {
	if strings.TrimSpace(cliName) == "" {
		return "unsupported", false, ""
	}
	reg := newHarnessRegistry()
	ad, err := reg.Get(strings.TrimSpace(cliName))
	if err != nil || ad == nil {
		return "unsupported", false, ""
	}
	st, err := ad.GetStatus(harness.StatusFilter{Folder: worktreePath})
	if err != nil || st == nil {
		return "unsupported", false, ""
	}
	return strings.ToLower(strings.TrimSpace(st.Status)), st.NeedsApproval, st.ApprovalReason
}

func findMatchingAgentInState(st StateDoc, rec WorkerRecord) *AgentInfo {
	for i := range st.Agents {
		a := &st.Agents[i]
		if a.WorkerKey != "" && a.WorkerKey == rec.WorkerKey {
			return a
		}
	}
	if rec.Address != "" {
		for i := range st.Agents {
			if st.Agents[i].Address == rec.Address {
				return &st.Agents[i]
			}
		}
	}
	cleanWT := filepath.Clean(rec.WorktreePath)
	for i := range st.Agents {
		a := &st.Agents[i]
		if a.WorktreePath != "" && filepath.Clean(a.WorktreePath) == cleanWT {
			return a
		}
		if a.Cwd != "" && filepath.Clean(a.Cwd) == cleanWT {
			return a
		}
	}
	return nil
}

// classifyObservedWaitState classifies live signals without ever inventing "done"
// from idle or none states (D10).
func classifyObservedWaitState(progressStatus, agentStatus, agentWorkerStatus, harnessStatus string, needsApproval bool) (terminal string, classification string) {
	if progressStatus == "done" {
		return "done", "progress_done"
	}
	if progressStatus == "needs_input" || agentWorkerStatus == "needs_input" || needsApproval {
		return "needs_input", "needs_input"
	}
	if progressStatus == "blocked" || agentWorkerStatus == "blocked" {
		return "blocked", "blocked"
	}
	if progressStatus == "failed" || agentWorkerStatus == "failed" {
		return "failed", "failed"
	}
	if agentWorkerStatus == "done" {
		return "done", "state_done"
	}
	// Never upgrade idle or none into done.
	if agentStatus == "idle" || harnessStatus == "idle" {
		return "", "idle"
	}
	if (agentStatus == "" || agentStatus == "none") && (harnessStatus == "" || harnessStatus == "none" || harnessStatus == "unsupported") {
		return "", "none"
	}
	return "", "working"
}

func waitForWorker(rec WorkerRecord, timeout time.Duration) WaitOutcome {
	if timeout <= 0 {
		timeout = time.Duration(defaultWaitTimeoutSeconds) * time.Second
	}
	start := time.Now()
	deadline := start.Add(timeout)
	pollInterval := delegateWaitPollInterval
	if pollInterval <= 0 {
		pollInterval = 250 * time.Millisecond
	}

	checkOnce := func() WaitOutcome {
		progStatus, progTail := parseProgressFile(rec.ProgressPath)
		st := loadState()
		var agentStatus, agentWorkerStatus string
		if a := findMatchingAgentInState(st, rec); a != nil {
			agentStatus = strings.ToLower(strings.TrimSpace(a.Status))
			agentWorkerStatus = normalizeProgressStatus(a.WorkerStatus)
		}
		hStatus, needsApproval, approvalReason := lookupHarnessStatus(rec.CLI, rec.WorktreePath)
		terminal, classification := classifyObservedWaitState(progStatus, agentStatus, agentWorkerStatus, hStatus, needsApproval)
		return WaitOutcome{
			Completed:      terminal != "",
			TerminalStatus: terminal,
			Classification: classification,
			ProgressStatus: progStatus,
			AgentStatus:    agentStatus,
			HarnessStatus:  hStatus,
			NeedsApproval:  needsApproval,
			ApprovalReason: approvalReason,
			ProgressTail:   progTail,
			ElapsedMs:      time.Since(start).Milliseconds(),
		}
	}

	if out := checkOnce(); out.Completed {
		return out
	}

	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	for {
		now := time.Now()
		if !now.Before(deadline) {
			out := checkOnce()
			if out.Completed {
				return out
			}
			out.TimedOut = true
			out.ElapsedMs = time.Since(start).Milliseconds()
			return out
		}
		<-ticker.C
		if out := checkOnce(); out.Completed {
			return out
		}
	}
}

func evaluateGateVerdict(exitCode int, timedOut bool, logContent string) (passed bool, verdict string, reason string) {
	if timedOut {
		return false, "timeout", "quality gate timed out"
	}
	if exitCode != 0 {
		return false, "fail", fmt.Sprintf("quality gate exited with code %d", exitCode)
	}
	if gateLogFailLineRe.MatchString(logContent) {
		return false, "fail", "failure verdict detected in gate log content despite exit code 0"
	}
	return true, "pass", "quality gate exited 0 with clean log"
}

func runQualityGate(rec WorkerRecord, workerEnv map[string]string, gateTimeout time.Duration) GateResult {
	if strings.TrimSpace(rec.Gate) == "" {
		return GateResult{
			Passed:        true,
			Verdict:       "skipped",
			VerdictReason: "no quality gate configured (read-only role)",
		}
	}
	if gateTimeout <= 0 {
		gateTimeout = time.Duration(defaultGateTimeoutSeconds) * time.Second
	}
	logsDir := gateLogsDir()
	_ = os.MkdirAll(logsDir, 0o700)
	pruneOldGateLogs(logsDir, time.Now())

	ctx, cancel := context.WithTimeout(context.Background(), gateTimeout)
	defer cancel()

	start := time.Now()
	cmd := exec.CommandContext(ctx, "sh", "-c", rec.Gate)
	cmd.Dir = rec.WorktreePath
	sanitized := sanitizeWorkerEnv(workerEnv)
	env := make([]string, 0, len(sanitized))
	for k, v := range sanitized {
		env = append(env, k+"="+v)
	}
	sort.Strings(env)
	cmd.Env = env

	outBytes, runErr := cmd.CombinedOutput()
	durationMs := time.Since(start).Milliseconds()

	timedOut := ctx.Err() == context.DeadlineExceeded
	exitCode := 0
	if runErr != nil {
		if exitErr, ok := runErr.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = 1
		}
	}

	logName := fmt.Sprintf("%s-%d.log", rec.WorkerKey, time.Now().UTC().UnixNano())
	logPath := filepath.Join(logsDir, logName)
	_ = writeAtomicMode(logPath, outBytes, 0o600)

	logText := string(outBytes)
	tail, totalLines := tailLines(logText, gateLogTailLines)
	passed, verdict, reason := evaluateGateVerdict(exitCode, timedOut, logText)

	headSHA, _, _ := gitExec(rec.WorktreePath, "rev-parse", "HEAD")
	headSHA = strings.TrimSpace(headSHA)

	// Persist gate metadata in workers.json.
	_ = withFileLock(workersFile()+".lock", func() error {
		doc := loadWorkersUnlocked()
		for i := range doc.Workers {
			if doc.Workers[i].WorkerKey == rec.WorkerKey {
				ec := exitCode
				doc.Workers[i].GateVerdict = verdict
				doc.Workers[i].GateExitCode = &ec
				doc.Workers[i].GateLogPath = logPath
				doc.Workers[i].GateHeadSHA = headSHA
				doc.Workers[i].GateRanAt = time.Now().UnixMilli()
				if passed {
					doc.Workers[i].WorkerStatus = "done"
				} else {
					doc.Workers[i].WorkerStatus = "gate_failed"
				}
				doc.Workers[i].UpdatedAt = time.Now().UnixMilli()
				return saveWorkersUnlocked(doc)
			}
		}
		return nil
	})

	return GateResult{
		Command:       rec.Gate,
		Passed:        passed,
		Verdict:       verdict,
		VerdictReason: reason,
		ExitCode:      exitCode,
		TimedOut:      timedOut,
		DurationMs:    durationMs,
		LogPath:       logPath,
		LogBytes:      len(outBytes),
		TotalLines:    totalLines,
		Tail:          tail,
	}
}

func parentSpaceIDFromState(st StateDoc, fallback string) string {
	for _, s := range st.Spaces {
		if s.Active && s.ID != "" {
			return s.ID
		}
	}
	return fallback
}

func runAgentDelegate(rest []string) int {
	var (
		task           string
		role           = "implementer"
		mode           = "assign"
		engine         = "jh"
		projArg        string
		repoArg        string
		gate           string
		baseRef        = "HEAD"
		slugArg        string
		cliArg         string
		modelArg       string
		spaceArg       string
		boundary       string
		envAllow       string
		reqID          string
		workerPID      int
		dryRun         bool
		waitFlag       bool
		noWorktree     bool
		branchArg      string
		targetBranch   string
		waitTimeout    = time.Duration(defaultWaitTimeoutSeconds) * time.Second
		gateTimeout    = time.Duration(defaultGateTimeoutSeconds) * time.Second
		parentAddr     = strings.TrimSpace(os.Getenv("JAMES_AGENT_ADDRESS"))
	)

	parseFlagVal := func(i *int, flag, inlineVal string, hasInline bool) (string, bool) {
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
		case "--task":
			v, ok := parseFlagVal(&i, name, inlineVal, hasInline)
			if !ok {
				return outErr("usage", "Missing value for --task")
			}
			task = strings.TrimSpace(v)
		case "--role":
			v, ok := parseFlagVal(&i, name, inlineVal, hasInline)
			if !ok {
				return outErr("usage", "Missing value for --role")
			}
			role = strings.ToLower(strings.TrimSpace(v))
		case "--mode":
			v, ok := parseFlagVal(&i, name, inlineVal, hasInline)
			if !ok {
				return outErr("usage", "Missing value for --mode")
			}
			mode = strings.ToLower(strings.TrimSpace(v))
		case "--engine":
			v, ok := parseFlagVal(&i, name, inlineVal, hasInline)
			if !ok {
				return outErr("usage", "Missing value for --engine")
			}
			engine = strings.ToLower(strings.TrimSpace(v))
		case "--project", "-p":
			v, ok := parseFlagVal(&i, name, inlineVal, hasInline)
			if !ok {
				return outErr("usage", "Missing value for --project")
			}
			projArg = strings.TrimSpace(v)
		case "--repo", "--folder":
			v, ok := parseFlagVal(&i, name, inlineVal, hasInline)
			if !ok {
				return outErr("usage", "Missing value for "+name)
			}
			repoArg = strings.TrimSpace(v)
		case "--branch":
			v, ok := parseFlagVal(&i, name, inlineVal, hasInline)
			if !ok {
				return outErr("usage", "Missing value for --branch")
			}
			branchArg = strings.TrimSpace(v)
		case "--target-branch":
			v, ok := parseFlagVal(&i, name, inlineVal, hasInline)
			if !ok {
				return outErr("usage", "Missing value for --target-branch")
			}
			targetBranch = strings.TrimSpace(v)
		case "--no-worktree":
			noWorktree = true
		case "--pid":
			v, ok := parseFlagVal(&i, name, inlineVal, hasInline)
			if !ok {
				return outErr("usage", "Missing value for --pid")
			}
			p, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil || p <= 0 {
				return outErr("usage", fmt.Sprintf("Invalid --pid value %q (must be positive integer)", v))
			}
			workerPID = p
		case "--gate":
			v, ok := parseFlagVal(&i, name, inlineVal, hasInline)
			if !ok {
				return outErr("usage", "Missing value for --gate")
			}
			gate = strings.TrimSpace(v)
		case "--base":
			v, ok := parseFlagVal(&i, name, inlineVal, hasInline)
			if !ok {
				return outErr("usage", "Missing value for --base")
			}
			baseRef = strings.TrimSpace(v)
		case "--slug":
			v, ok := parseFlagVal(&i, name, inlineVal, hasInline)
			if !ok {
				return outErr("usage", "Missing value for --slug")
			}
			slugArg = strings.TrimSpace(v)
		case "--cli":
			v, ok := parseFlagVal(&i, name, inlineVal, hasInline)
			if !ok {
				return outErr("usage", "Missing value for --cli")
			}
			cliArg = strings.TrimSpace(v)
		case "--model":
			v, ok := parseFlagVal(&i, name, inlineVal, hasInline)
			if !ok {
				return outErr("usage", "Missing value for --model")
			}
			modelArg = strings.TrimSpace(v)
		case "--space":
			v, ok := parseFlagVal(&i, name, inlineVal, hasInline)
			if !ok {
				return outErr("usage", "Missing value for --space")
			}
			spaceArg = strings.TrimSpace(v)
		case "--boundary":
			v, ok := parseFlagVal(&i, name, inlineVal, hasInline)
			if !ok {
				return outErr("usage", "Missing value for --boundary")
			}
			boundary = strings.TrimSpace(v)
		case "--env-allow":
			v, ok := parseFlagVal(&i, name, inlineVal, hasInline)
			if !ok {
				return outErr("usage", "Missing value for --env-allow")
			}
			envAllow = strings.TrimSpace(v)
		case "--request-id":
			v, ok := parseFlagVal(&i, name, inlineVal, hasInline)
			if !ok {
				return outErr("usage", "Missing value for --request-id")
			}
			reqID = strings.TrimSpace(v)
		case "--parent":
			v, ok := parseFlagVal(&i, name, inlineVal, hasInline)
			if !ok {
				return outErr("usage", "Missing value for --parent")
			}
			parentAddr = strings.TrimSpace(v)
		case "--dry-run":
			dryRun = true
		case "--wait":
			waitFlag = true
		case "--timeout":
			v, ok := parseFlagVal(&i, name, inlineVal, hasInline)
			if !ok {
				return outErr("usage", "Missing value for --timeout")
			}
			d, err := parseDurationSecondsFlag(v)
			if err != nil {
				return outErr("usage", err.Error())
			}
			waitTimeout = d
		case "--gate-timeout":
			v, ok := parseFlagVal(&i, name, inlineVal, hasInline)
			if !ok {
				return outErr("usage", "Missing value for --gate-timeout")
			}
			d, err := parseDurationSecondsFlag(v)
			if err != nil {
				return outErr("usage", err.Error())
			}
			gateTimeout = d
		default:
			if isFlagToken(tok) {
				return unknownFlagErr("agent delegate", tok)
			}
			if task == "" {
				task = strings.TrimSpace(tok)
			}
		}
	}

	if task == "" {
		return outErr("usage", agentDelegateUsage)
	}
	if role == "" {
		role = "implementer"
	}
	if mode != "assign" && mode != "handoff" {
		return outErr("usage", fmt.Sprintf("Unsupported delegate mode %q (supported: assign, handoff).", mode))
	}
	if engine == "" {
		engine = "jh"
	}
	if engine != "jh" && engine != "harness" {
		return outErr("usage", fmt.Sprintf("Unsupported delegate engine %q (supported: jh, harness).", engine))
	}
	if engine == "harness" {
		reg := newHarnessRegistry()
		ad, err := reg.Get(cliArg)
		if err != nil {
			return outErr("unknown_harness", err.Error())
		}
		if !ad.Info().Capabilities.Subagents {
			return outErr("not_supported", fmt.Sprintf("Harness %q does not expose native subagents; use --engine jh instead.", ad.ID()))
		}
		memBrief := aiMemorySearchBrief(strings.TrimSpace(role+" "+task), 6)
		prompt := task
		if memBrief != "" {
			prompt = "Project memory context:\n" + memBrief + "\n\n" + task
		}
		return outOK(map[string]any{
			"engine":            "harness",
			"harness":           ad.ID(),
			"role":              role,
			"task":              task,
			"prompt":            prompt,
			"memoryOnEntry":     memBrief != "",
			"memoryOnExitNote":  "Native harness subagents do not expose an external CLI completion hook for automatic exit memory writes.",
			"status":            "ready",
		}, fmt.Sprintf("Prepared native subagent delegation for %s", ad.ID()))
	}
	if mode == "handoff" {
		waitFlag = true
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
	} else {
		proj = resolveProject(doc, st, "", spaceArg)
	}

	// Enforce mandatory quality gate for write roles.
	if gate == "" && proj != nil {
		gate = strings.TrimSpace(proj.DefaultQualityGate)
	}
	if modelArg == "" && proj != nil {
		modelArg = strings.TrimSpace(proj.DefaultWorkerModel)
	}
	projIntegrationBranch := ""
	if proj != nil {
		projIntegrationBranch = strings.TrimSpace(proj.IntegrationBranch)
	}
	maxParallel := defaultMaxParallelActive
	if proj != nil && proj.MaxConcurrentWorkers > 0 {
		maxParallel = proj.MaxConcurrentWorkers
	}
	if !isReadOnlyWorkerRole(role) && gate == "" {
		return outErr("gate_required", "Quality gate is required for write roles: pass --gate \"<cmd>\" or configure defaultQualityGate on the project.")
	}

	if noWorktree && !isReadOnlyWorkerRole(role) {
		return outErr("invalid_flag", fmt.Sprintf("--no-worktree is only allowed for read-only roles (researcher, reviewer), not %q.", role))
	}

	if targetBranch != "" {
		projIntegrationBranch = targetBranch
	}

	repoRoot, err := resolveDelegateRepoRoot(repoArg, proj)
	if err != nil {
		return outErr("not_git_repo", err.Error())
	}

	baseSHAOut, baseSHAErr, err := gitExec(repoRoot, "rev-parse", "--verify", baseRef)
	if err != nil {
		return outErr("invalid_base", fmt.Sprintf("Cannot resolve base ref %q: %s", baseRef, strings.TrimSpace(baseSHAErr)))
	}
	baseSHA := strings.TrimSpace(baseSHAOut)
	baseBranchOut, _, _ := gitExec(repoRoot, "rev-parse", "--abbrev-ref", "HEAD")
	baseBranch := strings.TrimSpace(baseBranchOut)

	var projID, projName string
	if proj != nil {
		projID = proj.ID
		projName = proj.Name
	}

	// Determine worktree base directory (MUST be outside the git repository).
	projectKey := projID
	if projectKey == "" {
		projectKey = sanitizeSlug(filepath.Base(repoRoot))
		if projectKey == "" {
			projectKey = "repo"
		}
	}
	wtBase := filepath.Join(dataDir(), "worktrees", projectKey)
	if proj != nil && strings.TrimSpace(proj.WorktreeBase) != "" {
		wtBase = expandHome(proj.WorktreeBase)
	}
	if isPathWithin(wtBase, repoRoot) {
		return outErr("invalid_worktree_base", fmt.Sprintf("Worktree base %q must be outside git repository %q.", wtBase, repoRoot))
	}

	// Determine .env allowlist patterns.
	var allowPatterns []string
	if envAllow != "" {
		for _, p := range strings.Split(envAllow, ",") {
			if p = strings.TrimSpace(p); p != "" {
				allowPatterns = append(allowPatterns, p)
			}
		}
	} else if proj != nil && len(proj.EnvPatterns) > 0 {
		allowPatterns = append(allowPatterns, proj.EnvPatterns...)
	} else {
		allowPatterns = append(allowPatterns, defaultEnvAllowlist...)
	}

	// Validate explicit space if provided.
	var targetSpaceID string
	if spaceArg != "" {
		sid := resolveSpaceID(spaceArg)
		found := false
		for _, s := range st.Spaces {
			if s.ID == sid {
				found = true
				break
			}
		}
		if !found {
			return outErr("not_found", fmt.Sprintf("Space %q is not open (verify with `jh space list`).", spaceArg))
		}
		targetSpaceID = sid
	} else if proj != nil {
		if open := findOpenSpaceForProject(*proj, st); open != nil {
			targetSpaceID = open.ID
		}
	}

	// Handle --dry-run BEFORE claiming idempotency or creating any side effects.
	if dryRun {
		slug := makeDelegateSlug(slugArg, task)
		branch := "jh/" + slug
		workerKey := "wk_dryrun_" + randHex(4)
		worktreePath := filepath.Join(wtBase, slug)
		if isPathWithin(worktreePath, repoRoot) {
			return outErr("invalid_worktree_base", fmt.Sprintf("Worktree path %q must be outside git repository %q.", worktreePath, repoRoot))
		}
		progressPath := filepath.Join(dataDir(), "workers", workerKey, "PROGRESS.md")
		portPreview, err := previewWorkerPorts(workerKey, projID)
		if err != nil {
			return outErr("port_allocation_failed", err.Error())
		}
		workerEnv := map[string]string{
			"JAMES_AGENT_ROLE":    role,
			"JAMES_WORKER_KEY":    workerKey,
			"JAMES_WORKTREE_PATH": worktreePath,
			"JAMES_BRANCH":        branch,
			"JAMES_BASE_SHA":      baseSHA,
			"JAMES_PROGRESS_FILE": progressPath,
			"JAMES_PORT_BASE":     strconv.Itoa(portPreview.Start),
			"JAMES_PORT_END":      strconv.Itoa(portPreview.End),
			"JAMES_PORT_RANGE":    fmt.Sprintf("%d-%d", portPreview.Start, portPreview.End),
			"PORT":                strconv.Itoa(portPreview.Start),
		}
		if projID != "" {
			workerEnv["JAMES_PROJECT_ID"] = projID
		}
		if parentAddr != "" {
			workerEnv["JAMES_PARENT_ADDRESS"] = parentAddr
		}
		if gate != "" {
			workerEnv["JAMES_QUALITY_GATE"] = gate
		}
		sandboxPlan := buildSandboxPlan(worktreePath, progressPath, workerEnv, cliArg)
		dryResult := map[string]any{
			"dryRun":            true,
			"workerKey":         workerKey,
			"role":              role,
			"mode":              mode,
			"projectId":         projID,
			"repoRoot":          repoRoot,
			"baseSha":           baseSHA,
			"baseBranch":        baseBranch,
			"branch":            branch,
			"integrationBranch": projIntegrationBranch,
			"model":             modelArg,
			"worktreePath":      worktreePath,
			"progressPath":      progressPath,
			"gate":              gate,
			"envAllow":          allowPatterns,
			"maxParallelActive": maxParallel,
			"ports": map[string]any{
				"start": portPreview.Start,
				"end":   portPreview.End,
				"size":  portPreview.Size,
			},
			"sandbox": sandboxPlan,
			"env":     sandboxPlan.Env,
		}
		return outOK(dryResult, formatDryRunHuman(branch, worktreePath, portPreview, sandboxPlan))
	}

	// Deterministic circuit breaker (M10/M13): enforce max parallel active workers per project.
	if active := countActiveWorkersForProject(projID); active >= maxParallel {
		return outErrDetails("max_parallel_workers", fmt.Sprintf("Project %q already has %d active workers (limit %d). Wait for or clean up an existing worker before delegating another.", nonEmptyStr(projID, "default"), active, maxParallel), true, map[string]any{
			"projectId":         projID,
			"activeWorkers":     active,
			"maxParallelActive": maxParallel,
		})
	}

	// Claim idempotency key BEFORE any side effects (worktree, branch, files, queue).
	if reqID != "" {
		claim, err := claimIdempotency(reqID, "agent.delegate", map[string]any{
			"task":       task,
			"role":       role,
			"mode":       mode,
			"projectId":  projID,
			"repoRoot":   repoRoot,
			"base":       baseRef,
			"slug":       slugArg,
			"cli":        cliArg,
			"model":      modelArg,
			"gate":       gate,
			"boundary":   boundary,
			"envAllow":   allowPatterns,
			"space":      spaceArg,
			"parentAddr": parentAddr,
		})
		if err != nil {
			return handleIdempotencyClaimErr(err)
		}
		if claim.Duplicate {
			return outOK(duplicateResultWithFlag(claim.Entry.Result), fmt.Sprintf("Duplicate delegate request %s (returning existing worker).", reqID))
		}
	}

	slug := makeDelegateSlug(slugArg, task)
	branch := "jh/" + slug
	if branchArg != "" {
		branch = branchArg
	}
	workerKey := "wk_" + randHex(6)
	worktreePath := filepath.Join(wtBase, slug)
	if noWorktree {
		branch = ""
		worktreePath = repoRoot
	} else if isPathWithin(worktreePath, repoRoot) {
		_ = releaseIdempotency(reqID)
		return outErr("invalid_worktree_base", fmt.Sprintf("Worktree path %q must be outside git repository %q.", worktreePath, repoRoot))
	}

	portAlloc, err := allocateWorkerPorts(workerKey, projID, workerPID)
	if err != nil {
		_ = releaseIdempotency(reqID)
		return outErr("port_allocation_failed", err.Error())
	}

	lockReason := "jh:" + workerKey
	if reqID != "" {
		lockReason += ":" + reqID
	}

	rollbackSpawn := func() {
		if !noWorktree {
			_, _, _ = gitExec(repoRoot, "worktree", "unlock", worktreePath)
			_, _, _ = gitExec(repoRoot, "worktree", "remove", "--force", worktreePath)
			_, _, _ = gitExec(repoRoot, "branch", "-D", branch)
		}
		_ = releaseWorkerPorts(workerKey)
		_ = releaseIdempotency(reqID)
	}

	copiedEnv := []string{}
	if !noWorktree {
		if err := os.MkdirAll(wtBase, 0o755); err != nil {
			_ = releaseWorkerPorts(workerKey)
			_ = releaseIdempotency(reqID)
			return outErr("worktree_failed", fmt.Sprintf("Failed to create worktree base %s: %v", wtBase, err))
		}

		// Create git worktree + branch atomically locked with reason jh:<workerKey>:<request-id>.
		if _, stderr, err := gitExec(repoRoot, "worktree", "add", "--lock", "--reason", lockReason, "-b", branch, worktreePath, baseSHA); err != nil {
			_ = releaseWorkerPorts(workerKey)
			_ = releaseIdempotency(reqID)
			return outErr("worktree_failed", fmt.Sprintf("git worktree add failed: %s", strings.TrimSpace(stderr)))
		}

		// Copy allowlisted .env files with mode 0600.
		copiedEnv, err = copyEnvAllowlist(repoRoot, worktreePath, allowPatterns)
		if err != nil {
			rollbackSpawn()
			return outErr("env_copy_failed", err.Error())
		}
	}

	callerLevel := effectiveCallerPermissionLevel()
	workerPermissionLevel := "worker"
	if permissionRank(workerPermissionLevel) > permissionRank(callerLevel) {
		workerPermissionLevel = callerLevel
	}

	progressPath := filepath.Join(dataDir(), "workers", workerKey, "PROGRESS.md")
	workerEnv := map[string]string{
		"JAMES_AGENT_ROLE":       role,
		"JAMES_WORKER_KEY":       workerKey,
		"JAMES_PERMISSION_LEVEL": workerPermissionLevel,
		"JAMES_WORKTREE_PATH":    worktreePath,
		"JAMES_BRANCH":        branch,
		"JAMES_BASE_SHA":      baseSHA,
		"JAMES_PROGRESS_FILE": progressPath,
		"JAMES_PORT_BASE":     strconv.Itoa(portAlloc.Start),
		"JAMES_PORT_END":      strconv.Itoa(portAlloc.End),
		"JAMES_PORT_RANGE":    fmt.Sprintf("%d-%d", portAlloc.Start, portAlloc.End),
		"PORT":                strconv.Itoa(portAlloc.Start),
	}
	if projID != "" {
		workerEnv["JAMES_PROJECT_ID"] = projID
	}
	if parentAddr != "" {
		workerEnv["JAMES_PARENT_ADDRESS"] = parentAddr
	}
	if gate != "" {
		workerEnv["JAMES_QUALITY_GATE"] = gate
	}
	if reqID != "" {
		workerEnv["JAMES_REQUEST_ID"] = reqID
	}

	sandboxPlan := buildSandboxPlan(worktreePath, progressPath, workerEnv, cliArg)
	workerEnv = sandboxPlan.Env

	now := time.Now().UnixMilli()
	rec := WorkerRecord{
		WorkerKey:         workerKey,
		ProjectID:         projID,
		Role:              role,
		Task:              task,
		Mode:              mode,
		ParentAddress:     parentAddr,
		ParentSessionID:   strings.TrimSpace(os.Getenv("JAMES_CONVERSATION_ID")),
		ParentSpaceID:     parentSpaceIDFromState(st, targetSpaceID),
		SpaceID:           targetSpaceID,
		CLI:               cliArg,
		Model:             modelArg,
		RepoRoot:          repoRoot,
		BaseSHA:           baseSHA,
		BaseBranch:        baseBranch,
		Branch:            branch,
		IntegrationBranch: projIntegrationBranch,
		WorktreePath:      worktreePath,
		NoWorktree:        noWorktree,
		ProgressPath:      progressPath,
		Boundary:          boundary,
		Gate:              gate,
		PortStart:         portAlloc.Start,
		PortEnd:           portAlloc.End,
		PID:               workerPID,
		PermissionLevel:   workerPermissionLevel,
		SandboxMode:       sandboxPlan.Mode,
		WorkerStatus:      "spawning",
		RequestID:         reqID,
		CreatedAt:         now,
		UpdatedAt:         now,
	}

	if err := writeInitialProgressFile(progressPath, rec); err != nil {
		rollbackSpawn()
		return outErr("progress_write_failed", err.Error())
	}

	// Register worker as "spawning" in lateral workers.json.
	if err := upsertWorker(rec); err != nil {
		rollbackSpawn()
		return outErr("worker_register_failed", err.Error())
	}

	spawnPrompt := buildWorkerSpawnPrompt(rec, projName, boundary)
	memInstalled := findAiMemoryBin() != ""
	memRunning := memInstalled && isAiMemoryRunning()
	memEnabled := aiMemoryDefaultEnabled(loadConfig(), memInstalled, memRunning)
	if memBrief := aiMemorySearchBrief(strings.TrimSpace(projName+" "+role), 6); memBrief != "" {
		spawnPrompt = "Project memory context:\n" + memBrief + "\n\n" + spawnPrompt
	}

	launchPayload := map[string]any{
		"action":    "agent.launch",
		"central":   false,
		"memory":    memEnabled,
		"workerKey": workerKey,
		"role":      role,
		"branch":    branch,
		"folder":    worktreePath,
		"tabName":   workerTabName(role, slug),
		"prompt":    spawnPrompt,
		"env":       workerEnv,
		"ports": map[string]any{
			"start": portAlloc.Start,
			"end":   portAlloc.End,
			"size":  portAlloc.Size,
		},
		"sandbox": sandboxPlan,
	}
	if cliArg != "" {
		launchPayload["cli"] = cliArg
	}
	if modelArg != "" {
		launchPayload["model"] = modelArg
	}
	if projID != "" {
		launchPayload["projectId"] = projID
		launchPayload["projectName"] = projName
	}
	if rec.ParentSpaceID != "" {
		launchPayload["parentSpaceId"] = rec.ParentSpaceID
	}
	if rec.ParentSessionID != "" {
		launchPayload["parentSessionId"] = rec.ParentSessionID
	}
	if targetSpaceID != "" {
		launchPayload["spaceId"] = targetSpaceID
	} else {
		launchPayload["createSpace"] = true
		if proj != nil && proj.Machine != nil && *proj.Machine != "" {
			launchPayload["machine"] = *proj.Machine
		}
	}
	if reqID != "" {
		launchPayload["requestId"] = reqID
	}

	enqueueCmd(launchPayload)

	// Transition worker status: spawning -> working.
	rec.WorkerStatus = "working"
	rec.UpdatedAt = time.Now().UnixMilli()
	_ = updateWorkerStatus(workerKey, "working")

	result := map[string]any{
		"workerKey":    workerKey,
		"role":         role,
		"mode":         mode,
		"status":       rec.WorkerStatus,
		"projectId":    projID,
		"repoRoot":     repoRoot,
		"baseSha":      baseSHA,
		"baseBranch":   baseBranch,
		"branch":       branch,
		"worktreePath": worktreePath,
		"progressPath": progressPath,
		"gate":         gate,
		"copiedEnv":    copiedEnv,
		"ports": map[string]any{
			"start": portAlloc.Start,
			"end":   portAlloc.End,
			"size":  portAlloc.Size,
		},
		"sandbox": sandboxPlan,
		"env":     workerEnv,
		"prompt":  spawnPrompt,
	}
	if reqID != "" {
		result["requestId"] = reqID
		_ = completeIdempotency(reqID, result)
	}

	if !waitFlag {
		return outOK(result, fmt.Sprintf("Delegated worker %s (%s) on branch %s in %s (ports %d-%d, sandbox=%s)", workerKey, role, branch, worktreePath, portAlloc.Start, portAlloc.End, sandboxPlan.Mode))
	}

	// Blocking server-side wait loop (M6).
	waitOut := waitForWorker(rec, waitTimeout)
	result["wait"] = waitOut
	if waitOut.TimedOut {
		result["status"] = "wait_timeout"
		if reqID != "" {
			_ = completeIdempotency(reqID, result)
		}
		return outErrDetails("wait_timeout", fmt.Sprintf("Worker %s timed out after %s (observed classification=%s, progress=%q, agent=%q, harness=%q).", workerKey, waitTimeout, waitOut.Classification, waitOut.ProgressStatus, waitOut.AgentStatus, waitOut.HarnessStatus), true, map[string]any{
			"workerKey":      workerKey,
			"branch":         branch,
			"worktreePath":   worktreePath,
			"progressPath":   progressPath,
			"timeoutSeconds": int(waitTimeout.Seconds()),
			"wait":           waitOut,
		})
	}

	if waitOut.TerminalStatus != "done" {
		_ = updateWorkerStatus(workerKey, waitOut.TerminalStatus)
		result["status"] = waitOut.TerminalStatus
		if reqID != "" {
			_ = completeIdempotency(reqID, result)
		}
		return outOK(result, fmt.Sprintf("Worker %s stopped in state %s (classification=%s)", workerKey, waitOut.TerminalStatus, waitOut.Classification))
	}

	// Worker claimed DONE: run quality gate and verify verdict by log content.
	gateRes := runQualityGate(rec, workerEnv, gateTimeout)
	result["gateResult"] = gateRes
	if gateRes.Passed {
		result["status"] = "done"
		_ = updateWorkerStatus(workerKey, "done")
		if reqID != "" {
			_ = completeIdempotency(reqID, result)
		}
		return outOK(result, fmt.Sprintf("Worker %s completed and passed quality gate (%s)", workerKey, gateRes.Verdict))
	}

	result["status"] = "gate_failed"
	if reqID != "" {
		_ = completeIdempotency(reqID, result)
	}
	errCode := "gate_failed"
	if gateRes.TimedOut {
		errCode = "gate_timeout"
	}
	return outErrDetails(errCode, fmt.Sprintf("Worker %s failed quality gate (%s: %s).", workerKey, gateRes.Verdict, gateRes.VerdictReason), false, map[string]any{
		"workerKey":    workerKey,
		"branch":       branch,
		"worktreePath": worktreePath,
		"wait":         waitOut,
		"gateResult":   gateRes,
	})
}
