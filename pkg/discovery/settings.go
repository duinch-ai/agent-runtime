package discovery

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/duinch-ai/agent-runtime/pkg/types"
)

type AgentRuntimeSettings struct {
	Enabled        bool                      `json:"enabled"`
	PermissionMode types.AgentPermissionMode `json:"permissionMode"`
	BinaryPath     string                    `json:"binaryPath,omitempty"`
}

func defaultSettings(id types.AgentRuntimeID) AgentRuntimeSettings {
	return AgentRuntimeSettings{
		Enabled:        false,
		PermissionMode: types.FullAccessPermissionMode(id),
	}
}

type settingsFile struct {
	Version  int                                           `json:"version"`
	Runtimes map[types.AgentRuntimeID]AgentRuntimeSettings `json:"runtimes"`
}

type AgentRuntimeSettingsStore struct {
	filePath string
	mu       sync.Mutex
	settings map[types.AgentRuntimeID]AgentRuntimeSettings
}

func NewAgentRuntimeSettingsStore(dataDirectory string) *AgentRuntimeSettingsStore {
	return &AgentRuntimeSettingsStore{
		filePath: filepath.Join(dataDirectory, "agent-runtimes.json"),
		settings: make(map[types.AgentRuntimeID]AgentRuntimeSettings),
	}
}

func (s *AgentRuntimeSettingsStore) Load() error {
	raw, err := os.ReadFile(s.filePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	var parsed settingsFile
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, entry := range parsed.Runtimes {
		if !types.IsAgentRuntimeID(id) {
			continue
		}
		perm := entry.PermissionMode
		if !types.IsAgentPermissionMode(id, perm) {
			perm = types.FullAccessPermissionMode(id)
		}
		bin := ""
		if entry.BinaryPath != "" && filepath.IsAbs(entry.BinaryPath) {
			bin = entry.BinaryPath
		}
		s.settings[id] = AgentRuntimeSettings{
			Enabled:        entry.Enabled,
			PermissionMode: perm,
			BinaryPath:     bin,
		}
	}
	return nil
}

func (s *AgentRuntimeSettingsStore) Get(id types.AgentRuntimeID) AgentRuntimeSettings {
	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, ok := s.settings[id]; ok {
		return existing
	}
	return defaultSettings(id)
}

func (s *AgentRuntimeSettingsStore) Update(id types.AgentRuntimeID, req types.UpdateAgentRuntimeRequest) (AgentRuntimeSettings, error) {
	if req.PermissionMode != nil && !types.IsAgentPermissionMode(id, *req.PermissionMode) {
		return AgentRuntimeSettings{}, fmt.Errorf("%s is not a permission mode of %s", *req.PermissionMode, id)
	}
	s.mu.Lock()
	cur := defaultSettings(id)
	if existing, ok := s.settings[id]; ok {
		cur = existing
	}
	if req.Enabled != nil {
		cur.Enabled = *req.Enabled
	}
	if req.PermissionMode != nil {
		cur.PermissionMode = *req.PermissionMode
	}
	if req.BinaryPath != nil {
		cur.BinaryPath = *req.BinaryPath
	}
	s.settings[id] = cur
	snapshot := make(map[types.AgentRuntimeID]AgentRuntimeSettings, len(s.settings))
	for k, v := range s.settings {
		snapshot[k] = v
	}
	s.mu.Unlock()

	if err := s.persist(snapshot); err != nil {
		return AgentRuntimeSettings{}, err
	}
	return cur, nil
}

func (s *AgentRuntimeSettingsStore) persist(snapshot map[types.AgentRuntimeID]AgentRuntimeSettings) error {
	if err := os.MkdirAll(filepath.Dir(s.filePath), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(settingsFile{Version: 1, Runtimes: snapshot}, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	var b [8]byte
	_, _ = rand.Read(b[:])
	tmp := fmt.Sprintf("%s.%s.tmp", s.filePath, hex.EncodeToString(b[:]))
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.filePath); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
