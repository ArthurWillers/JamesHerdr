package harness

import "fmt"

// stubAdapter provides mise-safe detection and normalized LaunchSpec/BuildResume
// for harnesses whose deep local-store adapters will be added incrementally.
type stubAdapter struct {
	id         string
	name       string
	binary     string
	miseDir    string
	modelFlag  string
	resumeFlag string
}

func NewClaudeStubAdapter() Adapter {
	return &stubAdapter{
		id:         "claude",
		name:       "Claude Code",
		binary:     "claude",
		miseDir:    "claude",
		modelFlag:  "--model",
		resumeFlag: "--resume",
	}
}

func NewCodexStubAdapter() Adapter {
	return &stubAdapter{
		id:         "codex",
		name:       "Codex",
		binary:     "codex",
		miseDir:    "codex",
		modelFlag:  "-m",
		resumeFlag: "resume",
	}
}

func NewOpenCodeStubAdapter() Adapter {
	return &stubAdapter{
		id:         "opencode",
		name:       "OpenCode",
		binary:     "opencode",
		miseDir:    "opencode",
		modelFlag:  "-m",
		resumeFlag: "-s",
	}
}

func (s *stubAdapter) ID() string { return s.id }

func (s *stubAdapter) Detect() (bool, string, string) {
	ok, p := DetectRealBinary(s.binary, s.miseDir)
	return ok, p, ""
}

func (s *stubAdapter) Info() HarnessInfo {
	installed, binPath, ver := s.Detect()
	return HarnessInfo{
		ID:           s.id,
		Name:         s.name,
		Binary:       s.binary,
		BinPath:      binPath,
		Installed:    installed,
		Version:      ver,
		Capabilities: Capabilities{},
	}
}

func (s *stubAdapter) BuildLaunch(req LaunchRequest) (LaunchSpec, error) {
	bin := s.binary
	if ok, p, _ := s.Detect(); ok && p != "" {
		bin = p
	}
	argv := []string{bin}
	if req.Model != "" && s.modelFlag != "" {
		argv = append(argv, s.modelFlag, req.Model)
	}
	return LaunchSpec{
		Harness:   s.id,
		Argv:      argv,
		Cwd:       normPath(req.Cwd),
		PromptArg: req.Prompt,
	}, nil
}

func (s *stubAdapter) BuildResume(convID string, req LaunchRequest) (LaunchSpec, error) {
	if convID == "" {
		return LaunchSpec{}, fmt.Errorf("conversation ID is required")
	}
	bin := s.binary
	if ok, p, _ := s.Detect(); ok && p != "" {
		bin = p
	}
	argv := []string{bin, s.resumeFlag, convID}
	if req.Model != "" && s.modelFlag != "" {
		argv = append(argv, s.modelFlag, req.Model)
	}
	return LaunchSpec{
		Harness: s.id,
		Argv:    argv,
		Cwd:     normPath(req.Cwd),
	}, nil
}

func (s *stubAdapter) ListModels(bool) ([]ModelInfo, error)                { return nil, ErrNotSupported }
func (s *stubAdapter) ListConversations(ConvFilter) ([]Conversation, error) { return nil, ErrNotSupported }
func (s *stubAdapter) GetConversation(string) (*Conversation, error)        { return nil, ErrNotSupported }
func (s *stubAdapter) UpdateConversation(string, ConvPatch) (*Conversation, error) {
	return nil, ErrNotSupported
}
func (s *stubAdapter) DeleteConversation(string) error                   { return ErrNotSupported }
func (s *stubAdapter) ListArtifacts(string) ([]Artifact, error)          { return nil, ErrNotSupported }
func (s *stubAdapter) ReadArtifact(string, string) (*ArtifactContent, error) {
	return nil, ErrNotSupported
}
func (s *stubAdapter) DeleteArtifact(string, string) error               { return ErrNotSupported }
func (s *stubAdapter) ListSubagents(string) ([]SubagentRun, error) { return nil, ErrNotSupported }
func (s *stubAdapter) ReadSubagentMessages(string, string) ([]SubagentMessage, error) {
	return nil, ErrNotSupported
}
func (s *stubAdapter) ListFileTouches(string) ([]FileTouch, error) { return nil, ErrNotSupported }
func (s *stubAdapter) GetStatus(StatusFilter) (*SessionStatus, error)    { return nil, ErrNotSupported }
func (s *stubAdapter) ListPlugins() ([]Plugin, error)                    { return nil, ErrNotSupported }
func (s *stubAdapter) SetPluginEnabled(string, bool) error               { return ErrNotSupported }
func (s *stubAdapter) ListSkills(string) ([]Skill, error)                { return nil, ErrNotSupported }
func (s *stubAdapter) ListRules(string) ([]Rule, error)                  { return nil, ErrNotSupported }
func (s *stubAdapter) ListMCP() ([]MCPServer, error)                     { return nil, ErrNotSupported }
func (s *stubAdapter) SetMCPEnabled(string, bool) error                  { return ErrNotSupported }
func (s *stubAdapter) GetPolicy() (*PolicyConfig, error)                 { return nil, ErrNotSupported }
func (s *stubAdapter) SetPolicy(string, string) (*PolicyConfig, error)   { return nil, ErrNotSupported }
