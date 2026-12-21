package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"

	"james-herdr/internal/harness"
)

type snapshotReq struct {
	Since    string
	Harness  string
	ConvID   string
	Terminal string
	Folder   string
	Folders  []string
	Limit    int
}

// hcGetTerminalJSON fetches `hc get <addr>` output (records map terminal ->
// live session ids/titles). Injectable for tests, like hcListLiveAddresses.
var hcGetTerminalJSON = defaultHCGetTerminalJSON

func defaultHCGetTerminalJSON(addr string) ([]byte, bool) {
	hcPath, err := exec.LookPath("hc")
	if err != nil || strings.TrimSpace(hcPath) == "" {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, hcPath, "get", addr).Output()
	if err != nil {
		return nil, false
	}
	return out, true
}

type hcTerminalRecord struct {
	App   string `json:"app"`
	Title string `json:"title"`
}

type hcTerminalDetail struct {
	Title   string `json:"title"`
	Status  *struct {
		App   string `json:"app"`
		Title string `json:"title"`
	} `json:"status"`
	Records map[string]hcTerminalRecord `json:"records"`
}

// convIDForTerminalDetail picks the session id Herdr core recorded for a
// terminal. Exact record ids beat title matching; falls back to "" so the
// caller keeps the folder-based selection.
func convIDForTerminalDetail(d *hcTerminalDetail) string {
	if d == nil || len(d.Records) == 0 {
		return ""
	}
	ids := make([]string, 0, len(d.Records))
	for id := range d.Records {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	statusTitle := ""
	if d.Status != nil {
		statusTitle = strings.TrimSpace(d.Status.Title)
	}
	// 1. Record whose title matches the terminal's reported session title.
	if statusTitle != "" {
		for _, id := range ids {
			if strings.EqualFold(strings.TrimSpace(d.Records[id].Title), statusTitle) {
				return id
			}
		}
	}
	// 2. The terminal's own title embeds the session title ("OC | <title>").
	if strings.TrimSpace(d.Title) != "" {
		for _, id := range ids {
			rt := strings.TrimSpace(d.Records[id].Title)
			if rt != "" && strings.Contains(d.Title, rt) {
				return id
			}
		}
	}
	// 3. Single recorded session: unambiguous.
	if len(ids) == 1 {
		return ids[0]
	}
	return ""
}

// resolveTerminalConvID maps a focused terminal address to the conversation
// its agent is running, via `hc get` records (exact) or title matching
// against the adapter's conversation list (fallback).
func resolveTerminalConvID(ad harness.Adapter, terminal, folder string) string {
	raw, ok := hcGetTerminalJSON(terminal)
	if !ok {
		return ""
	}
	var detail hcTerminalDetail
	if err := json.Unmarshal(raw, &detail); err != nil {
		return ""
	}
	if id := convIDForTerminalDetail(&detail); id != "" {
		return id
	}
	titles := []string{}
	if detail.Status != nil && strings.TrimSpace(detail.Status.Title) != "" {
		titles = append(titles, strings.TrimSpace(detail.Status.Title))
	}
	if strings.TrimSpace(detail.Title) != "" {
		titles = append(titles, strings.TrimSpace(detail.Title))
	}
	if len(titles) == 0 {
		return ""
	}
	convs, err := ad.ListConversations(harness.ConvFilter{Folder: folder, Limit: 50})
	if err != nil {
		return ""
	}
	for _, c := range convs {
		ct := strings.TrimSpace(c.Title)
		if ct == "" {
			continue
		}
		for _, t := range titles {
			if strings.EqualFold(ct, t) || strings.Contains(t, ct) {
				return c.ID
			}
		}
	}
	return ""
}

type snapshotSubagents struct {
	ConversationID string                `json:"conversationId"`
	Title          string                `json:"title"`
	Status         string                `json:"status"`
	Model          string                `json:"model"`
	Harness        string                `json:"harness"`
	Items          []harness.SubagentRun `json:"items"`
}

type snapshotArtifacts struct {
	ConversationID string             `json:"conversationId"`
	Harness        string             `json:"harness"`
	Artifacts      []harness.Artifact `json:"artifacts"`
}

type snapshotLead struct {
	ProjectID          string        `json:"projectId"`
	Status             string        `json:"status,omitempty"`
	CheckpointRequired bool          `json:"checkpointRequired,omitempty"`
	CheckpointReason   string        `json:"checkpointReason,omitempty"`
	Tasks              []LeadTask    `json:"tasks"`
	BreakersTripped    []BreakerTrip `json:"breakersTripped,omitempty"`
}

type snapshotPorts struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

type snapshotTokens struct {
	UseRtk    bool           `json:"useRtk"`
	Installed []string       `json:"installed"`
	Missing   []string       `json:"missing"`
	Rtk       *rtkGainResult `json:"rtk,omitempty"`
}

type snapshotAiMemory struct {
	Installed  bool   `json:"installed"`
	Running    bool   `json:"running"`
	Enabled    bool   `json:"enabled"`
	Configured bool   `json:"configured"`
	Path       string `json:"path,omitempty"`
	Version    string `json:"version,omitempty"`
	Summary    string `json:"summary,omitempty"`
}

type snapshotDelegation struct {
	ID              string   `json:"id"`
	Origin          string   `json:"origin"` // harness | jh | task
	Kind            string   `json:"kind"`
	Title           string   `json:"title"`
	Role            string   `json:"role,omitempty"`
	Task            string   `json:"task,omitempty"`
	Status          string   `json:"status"`
	Harness         string   `json:"harness,omitempty"`
	CLI             string   `json:"cli,omitempty"`
	Model           string   `json:"model,omitempty"`
	ConversationID  string   `json:"conversationId,omitempty"`
	ParentSessionID string   `json:"parentSessionId,omitempty"`
	ParentSpaceID   string   `json:"parentSpaceId,omitempty"`
	ParentAddress   string   `json:"parentAddress,omitempty"`
	WorkerKey       string   `json:"workerKey,omitempty"`
	ProjectID       string   `json:"projectId,omitempty"`
	SpaceID         string   `json:"spaceId,omitempty"`
	Branch          string   `json:"branch,omitempty"`
	WorktreePath    string   `json:"worktreePath,omitempty"`
	DependsOn       []string `json:"dependsOn,omitempty"`
	UpdatedAt       string   `json:"updatedAt,omitempty"`
}

type snapshotData struct {
	Harness       *harness.SessionStatus   `json:"harness"`
	Subagents     snapshotSubagents        `json:"subagents"`
	Artifacts     snapshotArtifacts        `json:"artifacts"`
	Conversations []harness.Conversation   `json:"conversations"`
	Workers       []WorkerRecord           `json:"workers"`
	Delegations   []snapshotDelegation     `json:"delegations"`
	Lead          *snapshotLead            `json:"lead,omitempty"`
	ProgressTails map[string][]string      `json:"progressTails,omitempty"`
	Ports         map[string]snapshotPorts `json:"ports,omitempty"`
	Tokens        *snapshotTokens          `json:"tokens,omitempty"`
	AiMemory      *snapshotAiMemory        `json:"aiMemory,omitempty"`
}

type snapshotResponse struct {
	Rev       string `json:"rev"`
	Unchanged bool   `json:"unchanged,omitempty"`
	*snapshotData
}

func computeSnapshotRev(d *snapshotData) string {
	b, _ := json.Marshal(d)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

func readProgressTail(path string, maxLines int) []string {
	if strings.TrimSpace(path) == "" || maxLines <= 0 {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	lines := strings.Split(string(raw), "\n")
	end := len(lines)
	for end > 0 && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	if end == 0 {
		return nil
	}
	start := end - maxLines
	if start < 0 {
		start = 0
	}
	out := make([]string, 0, end-start)
	for _, line := range lines[start:end] {
		s := strings.TrimSpace(line)
		if len(s) > 200 {
			s = s[:197] + "..."
		}
		if s != "" {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func buildLeadSnapshot(projectID string) *snapshotLead {
	pid := strings.TrimSpace(projectID)
	if pid == "" {
		return nil
	}
	ledger, hasLedger := loadLeadLedger(pid)
	tasksDoc, hasTasks := loadLeadTasks(pid)
	if !hasLedger && !hasTasks {
		return nil
	}
	sl := &snapshotLead{
		ProjectID: pid,
		Tasks:     []LeadTask{},
	}
	if hasLedger {
		sl.Status = ledger.Status
		sl.CheckpointRequired = ledger.CheckpointRequired
		sl.CheckpointReason = ledger.CheckpointReason
		if len(ledger.BreakersTripped) > 0 {
			sl.BreakersTripped = ledger.BreakersTripped
		}
	}
	if hasTasks && tasksDoc.Tasks != nil {
		sl.Tasks = tasksDoc.Tasks
	}
	return sl
}

func buildWorkerMeta(workers []WorkerRecord) (map[string][]string, map[string]snapshotPorts) {
	if len(workers) == 0 {
		return nil, nil
	}
	var portsDoc PortsDoc
	_ = withFileLock(portsFile()+".lock", func() error {
		portsDoc = loadPortsUnlocked()
		return nil
	})
	tails := map[string][]string{}
	ports := map[string]snapshotPorts{}
	for _, w := range workers {
		if w.WorkerKey == "" {
			continue
		}
		if tail := readProgressTail(w.ProgressPath, 4); len(tail) > 0 {
			tails[w.WorkerKey] = tail
		}
		if alloc, ok := portsDoc.Allocations[w.WorkerKey]; ok && alloc.Start > 0 && alloc.End > 0 {
			ports[w.WorkerKey] = snapshotPorts{Start: alloc.Start, End: alloc.End}
		} else if w.PortStart > 0 && w.PortEnd > 0 {
			ports[w.WorkerKey] = snapshotPorts{Start: w.PortStart, End: w.PortEnd}
		}
	}
	if len(tails) == 0 {
		tails = nil
	}
	if len(ports) == 0 {
		ports = nil
	}
	return tails, ports
}

func buildTokensSnapshot() *snapshotTokens {
	info := detectTokenTools()
	useRtk, _ := info["useRtk"].(bool)
	instMap, _ := info["installed"].(map[string]string)
	installed := make([]string, 0, len(instMap))
	for k := range instMap {
		installed = append(installed, k)
	}
	sort.Strings(installed)
	missing, _ := info["missing"].([]string)
	if missing == nil {
		missing = []string{}
	}
	rtk := collectRtkGain()
	return &snapshotTokens{
		UseRtk:    useRtk,
		Installed: installed,
		Missing:   missing,
		Rtk:       &rtk,
	}
}

func buildUnifiedDelegations(sub snapshotSubagents, workers []WorkerRecord, lead *snapshotLead) []snapshotDelegation {
	out := make([]snapshotDelegation, 0, len(sub.Items)+len(workers))
	for _, it := range sub.Items {
		origin := "harness"
		if it.Kind == "task" || it.Kind == "schedule" {
			origin = "task"
		}
		out = append(out, snapshotDelegation{
			ID:              it.ID,
			Origin:          origin,
			Kind:            it.Kind,
			Title:           it.Title,
			Role:            it.Role,
			Status:          it.Status,
			Harness:         firstNonEmptyStr(it.Harness, sub.Harness),
			Model:           it.Model,
			ConversationID:  it.ConversationID,
			ParentSessionID: sub.ConversationID,
			UpdatedAt:       it.UpdatedAt,
		})
	}
	depsByWorker := map[string][]string{}
	if lead != nil {
		for _, lt := range lead.Tasks {
			if lt.WorkerKey != "" && len(lt.DependsOn) > 0 {
				depsByWorker[lt.WorkerKey] = lt.DependsOn
			}
		}
	}
	leadProj := ""
	if lead != nil {
		leadProj = lead.ProjectID
	}
	for _, w := range workers {
		if leadProj != "" && w.ProjectID != "" && w.ProjectID != leadProj {
			continue
		}
		title := strings.TrimSpace(w.Role)
		if title == "" {
			title = w.WorkerKey
		}
		out = append(out, snapshotDelegation{
			ID:            "worker:" + w.WorkerKey,
			Origin:          "jh",
			Kind:            "worker",
			Title:           title,
			Role:            w.Role,
			Task:            w.Task,
			Status:          w.WorkerStatus,
			CLI:             w.CLI,
			Model:           w.Model,
			ParentAddress:   w.ParentAddress,
			ParentSessionID: w.ParentSessionID,
			ParentSpaceID:   w.ParentSpaceID,
			WorkerKey:       w.WorkerKey,
			ProjectID:       w.ProjectID,
			SpaceID:         w.SpaceID,
			Branch:          w.Branch,
			WorktreePath:    w.WorktreePath,
			DependsOn:       depsByWorker[w.WorkerKey],
		})
	}
	return out
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func buildSnapshotResponse(d *snapshotData, since string) snapshotResponse {
	if d.Subagents.Items == nil {
		d.Subagents.Items = []harness.SubagentRun{}
	}
	if d.Artifacts.Artifacts == nil {
		d.Artifacts.Artifacts = []harness.Artifact{}
	}
	if d.Conversations == nil {
		d.Conversations = []harness.Conversation{}
	}
	if d.Workers == nil {
		d.Workers = []WorkerRecord{}
	}
	if d.Delegations == nil {
		d.Delegations = []snapshotDelegation{}
	}
	rev := computeSnapshotRev(d)
	if since != "" && since == rev {
		return snapshotResponse{Rev: rev, Unchanged: true}
	}
	return snapshotResponse{Rev: rev, snapshotData: d}
}

func collectSnapshot(reg *harness.Registry, req snapshotReq, workers []WorkerRecord) (*snapshotData, error) {
	ad, err := reg.Get(req.Harness)
	if err != nil {
		return nil, err
	}
	// A focused terminal pins the exact session it runs, so two agents of the
	// same harness in the same folder don't collapse into one status.
	if req.ConvID == "" && strings.TrimSpace(req.Terminal) != "" {
		if id := resolveTerminalConvID(ad, strings.TrimSpace(req.Terminal), req.Folder); id != "" {
			req.ConvID = id
		}
	}
	var st *harness.SessionStatus
	var serr error
	if req.ConvID == "" && req.Folder != "" && len(req.Folders) > 0 {
		// Prefer the focused space's exact cwd before falling back to all project folders.
		st, serr = ad.GetStatus(harness.StatusFilter{Folder: req.Folder})
		if serr != nil || st == nil || st.ConversationID == "" {
			st, serr = ad.GetStatus(harness.StatusFilter{
				Folder:  req.Folder,
				Folders: req.Folders,
			})
		}
	} else {
		st, serr = ad.GetStatus(harness.StatusFilter{
			ConversationID: req.ConvID,
			Folder:         req.Folder,
			Folders:        req.Folders,
		})
	}
	if serr != nil {
		st = nil
	}
	convID := req.ConvID
	if convID == "" && st != nil {
		convID = st.ConversationID
	}
	sub := snapshotSubagents{
		ConversationID: convID,
		Harness:        ad.ID(),
		Status:         "none",
		Items:          []harness.SubagentRun{},
	}
	art := snapshotArtifacts{
		ConversationID: convID,
		Harness:        ad.ID(),
		Artifacts:      []harness.Artifact{},
	}
	if st != nil {
		sub.Title = st.Title
		sub.Status = st.Status
		sub.Model = st.Model
	}
	if convID != "" {
		if items, err := ad.ListSubagents(convID); err == nil && items != nil {
			sub.Items = items
		}
		if arts, err := ad.ListArtifacts(convID); err == nil && arts != nil {
			art.Artifacts = arts
		}
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 12
	}
	convs, _ := reg.ListAllConversations(harness.ConvFilter{
		Limit: limit,
	})
	if convs == nil {
		convs = []harness.Conversation{}
	}
	if workers == nil {
		workers = []WorkerRecord{}
	}
	return &snapshotData{
		Harness:       st,
		Subagents:     sub,
		Artifacts:     art,
		Conversations: convs,
		Workers:       workers,
	}, nil
}

func buildAiMemorySnapshot(projQuery string) *snapshotAiMemory {
	info := detectAiMemory()
	snap := &snapshotAiMemory{
		Installed:  info["installed"] == true,
		Running:    info["running"] == true,
		Enabled:    info["enabled"] == true,
		Configured: info["configured"] == true,
	}
	if p, ok := info["path"].(string); ok {
		snap.Path = p
	}
	if v, ok := info["version"].(string); ok {
		snap.Version = v
	}
	if snap.Installed && snap.Running && strings.TrimSpace(projQuery) != "" {
		snap.Summary = aiMemorySearchBrief(projQuery, 4)
	}
	return snap
}

func runSnapshot(args []string) int {
	var req snapshotReq
	var projArg string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--since":
			if i+1 < len(args) {
				i++
				req.Since = args[i]
			}
		case "--harness", "-H":
			if i+1 < len(args) {
				i++
				req.Harness = args[i]
			}
		case "--conv", "--conversation":
			if i+1 < len(args) {
				i++
				req.ConvID = args[i]
			}
		case "--terminal":
			if i+1 < len(args) {
				i++
				req.Terminal = args[i]
			}
		case "--folder", "--cwd":
			if i+1 < len(args) {
				i++
				req.Folder = args[i]
			}
		case "--project":
			if i+1 < len(args) {
				i++
				projArg = args[i]
			}
		case "--limit", "-n":
			if i+1 < len(args) {
				i++
				if n, err := strconv.Atoi(args[i]); err == nil && n > 0 {
					req.Limit = n
				}
			}
		}
	}
	req.Folders = projectFoldersByNeedle(projArg)
	reg := newHarnessRegistry()
	workers := loadWorkers().Workers
	data, err := collectSnapshot(reg, req, workers)
	if err != nil {
		return harnessErr(err)
	}
	if strings.TrimSpace(projArg) != "" || strings.TrimSpace(req.Folder) != "" {
		pid := ""
		if strings.TrimSpace(projArg) != "" {
			pid = resolveLeadProjectID(projArg)
		} else if strings.TrimSpace(req.Folder) != "" {
			doc := loadProjects()
			st := loadState()
			if p := resolveProject(doc, st, "", req.Folder); p != nil {
				pid = p.ID
			}
		}
		data.Lead = buildLeadSnapshot(pid)
	}
	data.ProgressTails, data.Ports = buildWorkerMeta(workers)
	data.Delegations = buildUnifiedDelegations(data.Subagents, workers, data.Lead)
	data.Tokens = buildTokensSnapshot()
	data.AiMemory = buildAiMemorySnapshot(projArg)
	resp := buildSnapshotResponse(data, req.Since)
	if agentMode {
		return outOK(resp, "")
	}
	if resp.Unchanged {
		fmt.Printf("rev=%s unchanged\n", resp.Rev)
		return 0
	}
	fmt.Printf("rev=%s subagents=%d artifacts=%d conversations=%d workers=%d\n",
		resp.Rev, len(resp.Subagents.Items), len(resp.Artifacts.Artifacts), len(resp.Conversations), len(resp.Workers))
	return 0
}
