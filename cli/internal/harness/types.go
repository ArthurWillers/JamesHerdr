package harness

import "errors"

// ErrNotSupported is returned when an adapter does not implement a capability.
var ErrNotSupported = errors.New("not supported by this harness")

// Capabilities advertises which normalized operations a harness supports.
// Herdr UI mods inspect this matrix so they stay 100% harness-agnostic.
type Capabilities struct {
	Conversations      bool `json:"conversations"`
	ConversationSearch bool `json:"conversationSearch"`
	Artifacts          bool `json:"artifacts"`
	Subagents          bool `json:"subagents"`
	Plugins            bool `json:"plugins"`
	Skills             bool `json:"skills"`
	Rules              bool `json:"rules"`
	MCP                bool `json:"mcp"`
	Policies           bool `json:"policies"`
	Models             bool `json:"models"`
	Usage              bool `json:"usage"`
	FileTimeline       bool `json:"fileTimeline"`
	Schedules          bool `json:"schedules"`
}

// HarnessInfo describes an agent harness known to JamesHerdr.
type HarnessInfo struct {
	ID           string       `json:"id"`
	Name         string       `json:"name"`
	Binary       string       `json:"binary"`
	BinPath      string       `json:"binPath,omitempty"`
	Installed    bool         `json:"installed"`
	Version      string       `json:"version,omitempty"`
	IsDefault    bool         `json:"isDefault"`
	Capabilities Capabilities `json:"capabilities"`
}

// ModelInfo represents an available model for a harness.
type ModelInfo struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Harness string `json:"harness"`
	Default bool   `json:"default,omitempty"`
}

// LaunchRequest captures harness-agnostic launch or resume parameters.
type LaunchRequest struct {
	Model          string   `json:"model,omitempty"`
	Mode           string   `json:"mode,omitempty"`   // auto, plan, accept-edits
	Effort         string   `json:"effort,omitempty"` // low, medium, high, xhigh, max
	Sandbox        bool     `json:"sandbox,omitempty"`
	SkipPerms      bool     `json:"skipPermissions,omitempty"`
	Prompt         string   `json:"prompt,omitempty"`
	Cwd            string   `json:"cwd,omitempty"`
	ExtraDirs      []string `json:"extraDirs,omitempty"`
	ConversationID string   `json:"conversationId,omitempty"`
}

// LaunchSpec is the concrete argv/cwd/env returned to Herdr mods to spawn a pane.
type LaunchSpec struct {
	Harness   string            `json:"harness"`
	Argv      []string          `json:"argv"`
	Cwd       string            `json:"cwd,omitempty"`
	Env       map[string]string `json:"env,omitempty"`
	PromptArg string            `json:"promptArg,omitempty"`
}

// Conversation is the normalized representation of a saved or active agent session.
type Conversation struct {
	ID            string   `json:"id"`
	Harness       string   `json:"harness"`
	Title         string   `json:"title"`
	Preview       string   `json:"preview,omitempty"`
	Status        string   `json:"status"` // running, idle, cancelling, error
	Open          bool     `json:"open"`
	Workspaces    []string `json:"workspaces"`
	ProjectID     string   `json:"projectId,omitempty"`
	ParentID      string   `json:"parentId,omitempty"`
	NestingDepth  int      `json:"nestingDepth,omitempty"`
	StepCount     int      `json:"stepCount,omitempty"`
	Model         string   `json:"model,omitempty"`
	UpdatedAt     string   `json:"updatedAt"`
	Pinned        bool     `json:"pinned"`
	Archived      bool     `json:"archived"`
	Starred       bool     `json:"starred"`
	Tags          []string `json:"tags,omitempty"`
	HasArtifacts  bool     `json:"hasArtifacts"`
	ArtifactCount int      `json:"artifactCount"`
	SubagentCount int      `json:"subagentCount"`
	DiskBytes     int64    `json:"diskBytes,omitempty"`
}

// ConvFilter filters conversation listings.
type ConvFilter struct {
	Folder          string
	Folders         []string // for multi-folder projects
	Query           string
	IncludeArchived bool
	IncludeChildren bool
	ParentID        string
	Limit           int
}

// ConvPatch holds partial user-editable updates to a conversation.
type ConvPatch struct {
	Title    *string  `json:"title,omitempty"`
	Pinned   *bool    `json:"pinned,omitempty"`
	Archived *bool    `json:"archived,omitempty"`
	Starred  *bool    `json:"starred,omitempty"`
	Tags     []string `json:"tags,omitempty"`
}

// Artifact represents a document, plan, walkthrough, diagram, or image generated in a conversation.
type Artifact struct {
	ID              string `json:"id"`
	ConversationID  string `json:"conversationId"`
	Harness         string `json:"harness"`
	Name            string `json:"name"`
	RelPath         string `json:"relPath"`
	AbsPath         string `json:"absPath"`
	Kind            string `json:"kind"` // plan, walkthrough, markdown, image, mermaid, other
	Summary         string `json:"summary,omitempty"`
	UserFacing      bool   `json:"userFacing"`
	RequestFeedback bool   `json:"requestFeedback"`
	SizeBytes       int64  `json:"sizeBytes"`
	UpdatedAt       string `json:"updatedAt"`
}

// ArtifactContent contains an artifact's metadata and text content (or path for binary images).
type ArtifactContent struct {
	Artifact
	Content  string `json:"content,omitempty"`
	IsBinary bool   `json:"isBinary,omitempty"`
}

// SubagentRun represents a child subagent, workflow, or scheduled task within a conversation.
type SubagentRun struct {
	ID             string `json:"id"`
	ConversationID string `json:"conversationId"`
	ParentID       string `json:"parentId,omitempty"`
	TaskID         string `json:"taskId,omitempty"`
	LogPath        string `json:"logPath,omitempty"`
	Harness        string `json:"harness"`
	Kind           string `json:"kind"` // subagent, workflow, task, schedule
	Role           string `json:"role,omitempty"`
	TypeName       string `json:"typeName,omitempty"`
	Title          string `json:"title"`
	Status         string `json:"status"` // running, done, idle, error, stopped, scheduled
	Model          string `json:"model,omitempty"`
	StepCount      int    `json:"stepCount,omitempty"`
	Open           bool   `json:"open,omitempty"`
	Duration       string `json:"duration,omitempty"`
	ExitCode       *int   `json:"exitCode,omitempty"`
	StartedAt      string `json:"startedAt,omitempty"`
	UpdatedAt      string `json:"updatedAt,omitempty"`
	Summary        string `json:"summary,omitempty"`
	Output         string `json:"output,omitempty"`
	HasMessages    bool   `json:"hasMessages,omitempty"`
	CronExpression string `json:"cronExpression,omitempty"`
}

// SubagentMessage represents a normalized message, tool call, or log block in a subagent/task thread.
type SubagentMessage struct {
	StepIndex    int    `json:"stepIndex"`
	Kind         string `json:"kind"` // prompt, thinking, tool, message, log
	Role         string `json:"role,omitempty"`
	ToolName     string `json:"toolName,omitempty"`
	ToolSummary  string `json:"toolSummary,omitempty"`
	Text         string `json:"text"`
	Status       string `json:"status,omitempty"`
	Model        string `json:"model,omitempty"`
	CreatedAt    string `json:"createdAt,omitempty"`
	InputTokens  int64  `json:"inputTokens,omitempty"`
	OutputTokens int64  `json:"outputTokens,omitempty"`
}

// FileTouch records a file creation or edit performed during a conversation.
type FileTouch struct {
	Path      string `json:"path"`
	Action    string `json:"action"` // create, edit, delete
	StepIndex int    `json:"stepIndex"`
	Timestamp string `json:"timestamp,omitempty"`
}

// StatusFilter selects which conversation/workspace to summarize.
type StatusFilter struct {
	ConversationID string
	Folder         string
	Folders        []string
}

// SessionStatus is a lightweight live status snapshot for status bar / badges / notifications.
type SessionStatus struct {
	Harness         string `json:"harness"`
	ConversationID  string `json:"conversationId,omitempty"`
	Title           string `json:"title,omitempty"`
	Model           string `json:"model,omitempty"`
	Status          string `json:"status"` // running, idle, cancelling, error, none
	NeedsApproval   bool   `json:"needsApproval,omitempty"`
	ApprovalReason  string `json:"approvalReason,omitempty"`
	ActiveSubagents int    `json:"activeSubagents"`
	TotalSubagents  int    `json:"totalSubagents"`
	ActiveWorkflows int    `json:"activeWorkflows,omitempty"`
	TotalWorkflows  int    `json:"totalWorkflows,omitempty"`
	ActiveTasks     int    `json:"activeTasks,omitempty"`
	TotalTasks      int    `json:"totalTasks,omitempty"`
	ActiveSchedules int    `json:"activeSchedules"`
	InputTokens         int64   `json:"inputTokens,omitempty"`
	OutputTokens        int64   `json:"outputTokens,omitempty"`
	CacheReadTokens     int64   `json:"cacheReadTokens,omitempty"`
	ContextUsedTokens      int64   `json:"contextUsedTokens,omitempty"`
	ContextWindowTokens    int64   `json:"contextWindowTokens,omitempty"`
	ContextPercent         float64 `json:"contextPercent,omitempty"`
	ContextWindowEstimated bool    `json:"contextWindowEstimated,omitempty"`
	UpdatedAt              string  `json:"updatedAt,omitempty"`
}

// Plugin represents an installed harness plugin.
type Plugin struct {
	Name    string   `json:"name"`
	Harness string   `json:"harness"`
	Enabled bool     `json:"enabled"`
	Version string   `json:"version,omitempty"`
	Source  string   `json:"source,omitempty"`
	Path    string   `json:"path,omitempty"`
	Skills  []string `json:"skills,omitempty"`
}

// Skill represents a discovered skill with scope and precedence metadata.
type Skill struct {
	Name        string `json:"name"`
	Harness     string `json:"harness"`
	Description string `json:"description,omitempty"`
	Scope       string `json:"scope"` // workspace, global, plugin, builtin
	Source      string `json:"source,omitempty"`
	Path        string `json:"path"`
	Priority    int    `json:"priority"`
	Overridden  bool   `json:"overridden,omitempty"`
}

// Rule represents a discovered rule file with scope and hierarchy.
type Rule struct {
	Name     string `json:"name"`
	Harness  string `json:"harness"`
	Scope    string `json:"scope"` // workspace, global
	Trigger  string `json:"trigger,omitempty"`
	Path     string `json:"path"`
	Priority int    `json:"priority"`
}

// MCPServer represents a configured MCP server.
type MCPServer struct {
	Name    string   `json:"name"`
	Harness string   `json:"harness"`
	Type    string   `json:"type"` // stdio, http, sse
	Enabled bool     `json:"enabled"`
	Command string   `json:"command,omitempty"`
	Args    []string `json:"args,omitempty"`
	URL     string   `json:"url,omitempty"`
	Source  string   `json:"source,omitempty"`
}

// CustomizationsSnapshot bundles plugins, skills, rules, and MCP servers for a single UI call.
type CustomizationsSnapshot struct {
	Harness string      `json:"harness"`
	Cwd     string      `json:"cwd,omitempty"`
	Plugins []Plugin    `json:"plugins"`
	Skills  []Skill     `json:"skills"`
	Rules   []Rule      `json:"rules"`
	MCP     []MCPServer `json:"mcp"`
}

// PolicyConfig exposes normalized harness security, permission, and model policies.
type PolicyConfig struct {
	Harness                string         `json:"harness"`
	DefaultModel           string         `json:"defaultModel,omitempty"`
	ToolPermission         string         `json:"toolPermission,omitempty"`
	AutoExecutionPolicy    string         `json:"autoExecutionPolicy,omitempty"`
	SandboxEnabled         bool           `json:"sandboxEnabled"`
	NonWorkspaceFileAccess string         `json:"nonWorkspaceFileAccess,omitempty"`
	BrowserJSPolicy        string         `json:"browserJsPolicy,omitempty"`
	PermissionPreset       string         `json:"permissionPreset,omitempty"`
	AllowList              []string       `json:"allowList,omitempty"`
	DenyList               []string       `json:"denyList,omitempty"`
	TrustedWorkspaces      []string       `json:"trustedWorkspaces,omitempty"`
	Raw                    map[string]any `json:"raw,omitempty"`
}
