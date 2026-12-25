package harness

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func homeDir() string {
	h, _ := os.UserHomeDir()
	return h
}

func jamesDataDir() string {
	return filepath.Join(homeDir(), ".local", "share", "james-herdr")
}

func jamesCacheDir() string {
	if xdg := os.Getenv("XDG_CACHE_HOME"); xdg != "" {
		return filepath.Join(xdg, "james-herdr")
	}
	return filepath.Join(homeDir(), ".cache", "james-herdr")
}

func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := f.Name()
	closed := false
	committed := false
	defer func() {
		if !closed {
			_ = f.Close()
		}
		if !committed {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := f.Chmod(0o644); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	closed = true
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	committed = true
	return nil
}

func normPath(p string) string {
	p = strings.TrimSpace(p)
	p = strings.TrimPrefix(p, "file://")
	if p == "~" {
		return homeDir()
	}
	if strings.HasPrefix(p, "~/") {
		p = filepath.Join(homeDir(), p[2:])
	}
	if len(p) > 1 {
		p = strings.TrimRight(p, "/")
	}
	return p
}

// DetectRealBinary implements AGENTS.md Rule #1:
// Strips mise/shims and mise/command-wrappers from PATH and verifies either
// ~/.local/share/mise/installs/<miseDir>/latest/<bin> or a real non-mise binary.
func DetectRealBinary(binName, miseDir string) (bool, string) {
	home := homeDir()
	if miseDir != "" {
		latestDir := filepath.Join(home, ".local", "share", "mise", "installs", miseDir, "latest")
		if _, err := os.Stat(latestDir); err == nil {
			candidates := []string{
				filepath.Join(latestDir, binName),
				filepath.Join(latestDir, "bin", binName),
			}
			for _, c := range candidates {
				if fi, err := os.Stat(c); err == nil && !fi.IsDir() {
					return true, c
				}
			}
			// latest dir exists even if binary is in PATH via mise
			return true, binName
		}
	}

	rawPath := os.Getenv("PATH")
	var cleanDirs []string
	for _, dir := range strings.Split(rawPath, string(os.PathListSeparator)) {
		if dir == "" {
			continue
		}
		if strings.Contains(dir, "mise/shims") || strings.Contains(dir, "mise/command-wrappers") {
			continue
		}
		cleanDirs = append(cleanDirs, dir)
	}
	cleanDirs = append(cleanDirs,
		filepath.Join(home, ".local", "bin"),
		"/usr/local/bin",
		"/usr/bin",
		"/usr/sbin",
		"/sbin",
	)

	seen := map[string]bool{}
	for _, dir := range cleanDirs {
		if seen[dir] {
			continue
		}
		seen[dir] = true
		candidate := filepath.Join(dir, binName)
		fi, err := os.Stat(candidate)
		if err != nil || fi.IsDir() || fi.Mode()&0o111 == 0 {
			continue
		}
		if isMiseWrapperScript(candidate) {
			continue
		}
		return true, candidate
	}
	return false, ""
}

func isMiseWrapperScript(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 256)
	n, _ := f.Read(buf)
	head := buf[:n]
	return bytes.HasPrefix(head, []byte("#!")) && bytes.Contains(head, []byte("mise"))
}

// LocalMetaEntry stores cross-harness user annotations in ~/.local/share/james-herdr/harness-meta.json.
type LocalMetaEntry struct {
	Title     *string  `json:"title,omitempty"`
	Pinned    *bool    `json:"pinned,omitempty"`
	Archived  *bool    `json:"archived,omitempty"`
	Starred   *bool    `json:"starred,omitempty"`
	Tags      []string `json:"tags,omitempty"`
	UpdatedAt int64    `json:"updatedAt,omitempty"`
}

// LocalMetaDoc is the on-disk schema for harness-meta.json.
type LocalMetaDoc struct {
	Version int                                  `json:"version"`
	Items   map[string]map[string]LocalMetaEntry `json:"items"` // harnessID -> convID -> entry
}

// MetaStore provides atomic read/write access to harness-meta.json.
type MetaStore struct {
	Path string
}

func DefaultMetaStore() *MetaStore {
	return &MetaStore{Path: filepath.Join(jamesDataDir(), "harness-meta.json")}
}

func (m *MetaStore) Load() LocalMetaDoc {
	raw, err := os.ReadFile(m.Path)
	if err != nil {
		return LocalMetaDoc{Version: 1, Items: map[string]map[string]LocalMetaEntry{}}
	}
	var doc LocalMetaDoc
	if err := json.Unmarshal(raw, &doc); err != nil || doc.Items == nil {
		return LocalMetaDoc{Version: 1, Items: map[string]map[string]LocalMetaEntry{}}
	}
	return doc
}

func (m *MetaStore) Get(harnessID, convID string) (LocalMetaEntry, bool) {
	doc := m.Load()
	if byConv, ok := doc.Items[harnessID]; ok {
		if e, ok := byConv[convID]; ok {
			return e, true
		}
	}
	return LocalMetaEntry{}, false
}

// All returns every local overlay entry for a harness. Listings should call
// this once instead of Get per conversation, which re-reads and re-parses the
// whole file every time.
func (m *MetaStore) All(harnessID string) map[string]LocalMetaEntry {
	return m.Load().Items[harnessID]
}

// HasPinned reports whether any conversation of the harness is pinned.
func (m *MetaStore) HasPinned(harnessID string) bool {
	for _, e := range m.All(harnessID) {
		if e.Pinned != nil && *e.Pinned {
			return true
		}
	}
	return false
}

func (m *MetaStore) Patch(harnessID, convID string, patch ConvPatch) error {
	doc := m.Load()
	if doc.Items[harnessID] == nil {
		doc.Items[harnessID] = map[string]LocalMetaEntry{}
	}
	e := doc.Items[harnessID][convID]
	if patch.Title != nil {
		v := strings.TrimSpace(*patch.Title)
		e.Title = &v
	}
	if patch.Pinned != nil {
		v := *patch.Pinned
		e.Pinned = &v
	}
	if patch.Archived != nil {
		v := *patch.Archived
		e.Archived = &v
	}
	if patch.Starred != nil {
		v := *patch.Starred
		e.Starred = &v
	}
	if patch.Tags != nil {
		e.Tags = patch.Tags
	}
	e.UpdatedAt = time.Now().UnixMilli()
	doc.Items[harnessID][convID] = e
	doc.Version = 1
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(m.Path, append(b, '\n'))
}

func (m *MetaStore) Delete(harnessID, convID string) error {
	doc := m.Load()
	if doc.Items[harnessID] == nil {
		return nil
	}
	delete(doc.Items[harnessID], convID)
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(m.Path, append(b, '\n'))
}

func applyLocalMeta(c *Conversation, e LocalMetaEntry) {
	if e.Title != nil && *e.Title != "" {
		c.Title = *e.Title
	}
	if e.Pinned != nil {
		c.Pinned = *e.Pinned
	}
	if e.Archived != nil {
		c.Archived = *e.Archived
	}
	if e.Starred != nil {
		c.Starred = *e.Starred
	}
	if len(e.Tags) > 0 {
		c.Tags = e.Tags
	}
}

func runQuickCmd(timeout time.Duration, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Start(); err != nil {
		return "", err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return out.String(), err
	case <-time.After(timeout):
		_ = cmd.Process.Kill()
		return out.String(), exec.ErrNotFound
	}
}
