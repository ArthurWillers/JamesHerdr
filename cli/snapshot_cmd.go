package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"

	"james-herdr/internal/harness"
)

type snapshotReq struct {
	Since   string
	Harness string
	ConvID  string
	Folder  string
	Folders []string
	Limit   int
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

type snapshotData struct {
	Harness       *harness.SessionStatus   `json:"harness"`
	Subagents     snapshotSubagents        `json:"subagents"`
	Artifacts     snapshotArtifacts        `json:"artifacts"`
	Conversations []harness.Conversation   `json:"conversations"`
	Workers       []WorkerRecord           `json:"workers"`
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
