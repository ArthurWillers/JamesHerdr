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

// Lightweight detection/launch stubs for harnesses without a deep local-store
// adapter yet. Binaries and model-flag conventions mirror the JS detection
// scripts in the Herdr mods. Detection is mise-safe (see DetectRealBinary),
// so uninstalled harnesses never surface in `jh harness list`.
func NewPiStubAdapter() Adapter {
	return &stubAdapter{
		id:         "pi",
		name:       "Pi",
		binary:     "pi",
		miseDir:    "oh-my-pi",
		modelFlag:  "--model",
		resumeFlag: "",
	}
}

func NewCursorStubAdapter() Adapter {
	return &stubAdapter{
		id:         "cursor",
		name:       "Cursor Agent",
		binary:     "cursor-agent",
		miseDir:    "cursor-agent",
		modelFlag:  "--model",
		resumeFlag: "",
	}
}

func NewKimiStubAdapter() Adapter {
	return &stubAdapter{
		id:         "kimi",
		name:       "Kimi Code",
		binary:     "kimi",
		miseDir:    "kimi-code",
		modelFlag:  "--model",
		resumeFlag: "",
	}
}

func NewQwenStubAdapter() Adapter {
	return &stubAdapter{
		id:         "qwen",
		name:       "Qwen Code",
		binary:     "qwen",
		miseDir:    "qwen-code",
		modelFlag:  "--model",
		resumeFlag: "",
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
	if s.resumeFlag == "" {
		return LaunchSpec{}, ErrNotSupported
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

func (s *stubAdapter) ListModels(bool) ([]ModelInfo, error) { return nil, ErrNotSupported }
func (s *stubAdapter) ListConversations(ConvFilter) ([]Conversation, error) {
	return nil, ErrNotSupported
}
func (s *stubAdapter) GetConversation(string) (*Conversation, error) { return nil, ErrNotSupported }
func (s *stubAdapter) UpdateConversation(string, ConvPatch) (*Conversation, error) {
	return nil, ErrNotSupported
}
func (s *stubAdapter) DeleteConversation(string) error          { return ErrNotSupported }
func (s *stubAdapter) ListArtifacts(string) ([]Artifact, error) { return nil, ErrNotSupported }
func (s *stubAdapter) ReadArtifact(string, string) (*ArtifactContent, error) {
	return nil, ErrNotSupported
}
func (s *stubAdapter) DeleteArtifact(string, string) error         { return ErrNotSupported }
func (s *stubAdapter) ListSubagents(string) ([]SubagentRun, error) { return nil, ErrNotSupported }
func (s *stubAdapter) ReadSubagentMessages(string, string) ([]SubagentMessage, error) {
	return nil, ErrNotSupported
}
func (s *stubAdapter) ListFileTouches(string) ([]FileTouch, error)     { return nil, ErrNotSupported }
func (s *stubAdapter) GetStatus(StatusFilter) (*SessionStatus, error)  { return nil, ErrNotSupported }
func (s *stubAdapter) ListPlugins() ([]Plugin, error)                  { return nil, ErrNotSupported }
func (s *stubAdapter) SetPluginEnabled(string, bool) error             { return ErrNotSupported }
func (s *stubAdapter) ListSkills(string) ([]Skill, error)              { return nil, ErrNotSupported }
func (s *stubAdapter) ListRules(string) ([]Rule, error)                { return nil, ErrNotSupported }
func (s *stubAdapter) ListMCP() ([]MCPServer, error)                   { return nil, ErrNotSupported }
func (s *stubAdapter) SetMCPEnabled(string, bool) error                { return ErrNotSupported }
func (s *stubAdapter) GetPolicy() (*PolicyConfig, error)               { return nil, ErrNotSupported }
func (s *stubAdapter) SetPolicy(string, string) (*PolicyConfig, error) { return nil, ErrNotSupported }
