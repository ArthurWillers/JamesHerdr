package harness

import (
	"fmt"
	"sort"
	"strings"
)

// Adapter is the normalized contract implemented by every supported CLI agent harness.
type Adapter interface {
	ID() string
	Info() HarnessInfo
	Detect() (installed bool, binPath string, version string)

	// Models & Launch
	ListModels(refresh bool) ([]ModelInfo, error)
	BuildLaunch(req LaunchRequest) (LaunchSpec, error)
	BuildResume(convID string, req LaunchRequest) (LaunchSpec, error)

	// Conversations
	ListConversations(filter ConvFilter) ([]Conversation, error)
	GetConversation(id string) (*Conversation, error)
	UpdateConversation(id string, patch ConvPatch) (*Conversation, error)
	DeleteConversation(id string) error

	// Artifacts, Subagents, Timeline & Status
	ListArtifacts(convID string) ([]Artifact, error)
	ReadArtifact(convID, relPath string) (*ArtifactContent, error)
	DeleteArtifact(convID, relPath string) error
	ListSubagents(convID string) ([]SubagentRun, error)
	ReadSubagentMessages(convID, targetID string) ([]SubagentMessage, error)
	ListFileTouches(convID string) ([]FileTouch, error)
	GetStatus(filter StatusFilter) (*SessionStatus, error)

	// Customizations & Policies
	ListPlugins() ([]Plugin, error)
	SetPluginEnabled(name string, enabled bool) error
	ListSkills(cwd string) ([]Skill, error)
	ListRules(cwd string) ([]Rule, error)
	ListMCP() ([]MCPServer, error)
	SetMCPEnabled(name string, enabled bool) error
	GetPolicy() (*PolicyConfig, error)
	SetPolicy(key, value string) (*PolicyConfig, error)
}

// Registry manages all registered harness adapters and resolves default/target harnesses.
type Registry struct {
	adapters       []Adapter
	byID           map[string]Adapter
	defaultHarness string
}

// NewDefaultRegistry creates a Registry preloaded with all supported harnesses.
func NewDefaultRegistry(defaultHarness string) *Registry {
	r := &Registry{
		byID:           map[string]Adapter{},
		defaultHarness: strings.ToLower(strings.TrimSpace(defaultHarness)),
	}
	r.Register(NewAntigravityAdapter())
	r.Register(NewClaudeAdapter())
	r.Register(NewCodexAdapter())
	r.Register(NewOpenCodeAdapter())
	r.Register(NewPiStubAdapter())
	r.Register(NewCursorStubAdapter())
	r.Register(NewKimiStubAdapter())
	r.Register(NewQwenStubAdapter())
	return r
}

// Register adds an adapter to the registry.
func (r *Registry) Register(a Adapter) {
	id := strings.ToLower(a.ID())
	r.adapters = append(r.adapters, a)
	r.byID[id] = a
}

// List returns HarnessInfo for all installed harnesses (or all known if includeUninstalled is true).
// Per AGENTS.md Rule #1, uninstalled harnesses are never returned by default.
func (r *Registry) List(includeUninstalled bool) []HarnessInfo {
	out := make([]HarnessInfo, 0, len(r.adapters))
	resolvedDefault := r.ResolveDefaultID()
	for _, a := range r.adapters {
		info := a.Info()
		if !includeUninstalled && !info.Installed {
			continue
		}
		info.IsDefault = (info.ID == resolvedDefault)
		out = append(out, info)
	}
	return out
}

// ResolveDefaultID returns the configured default harness if installed,
// otherwise the first installed harness.
func (r *Registry) ResolveDefaultID() string {
	if r.defaultHarness != "" {
		if a, ok := r.byID[r.defaultHarness]; ok {
			if installed, _, _ := a.Detect(); installed {
				return a.ID()
			}
		}
	}
	for _, a := range r.adapters {
		if installed, _, _ := a.Detect(); installed {
			return a.ID()
		}
	}
	return ""
}

// Get returns a specific adapter by ID or binary alias (e.g. "agy" -> "antigravity").
func (r *Registry) Get(name string) (Adapter, error) {
	q := strings.ToLower(strings.TrimSpace(name))
	if q == "" || q == "default" {
		def := r.ResolveDefaultID()
		if def == "" {
			return nil, fmt.Errorf("no installed agent harness found")
		}
		return r.byID[def], nil
	}
	if q == "agy" {
		q = "antigravity"
	}
	if a, ok := r.byID[q]; ok {
		return a, nil
	}
	return nil, fmt.Errorf("unknown harness: %s", name)
}

// InstalledAdapters returns all adapters whose binaries are genuinely installed.
func (r *Registry) InstalledAdapters() []Adapter {
	var out []Adapter
	for _, a := range r.adapters {
		if installed, _, _ := a.Detect(); installed {
			out = append(out, a)
		}
	}
	return out
}

// ListAllConversations aggregates conversations across all installed harnesses
// that support conversations, sorted by UpdatedAt descending (pinned first).
func (r *Registry) ListAllConversations(filter ConvFilter) ([]Conversation, error) {
	var all []Conversation
	for _, a := range r.InstalledAdapters() {
		if !a.Info().Capabilities.Conversations {
			continue
		}
		convs, err := a.ListConversations(filter)
		if err != nil {
			continue
		}
		all = append(all, convs...)
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].Pinned != all[j].Pinned {
			return all[i].Pinned
		}
		return all[i].UpdatedAt > all[j].UpdatedAt
	})
	if filter.Limit > 0 && len(all) > filter.Limit {
		all = all[:filter.Limit]
	}
	return all, nil
}
