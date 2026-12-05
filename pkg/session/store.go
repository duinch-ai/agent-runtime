package session

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sync"

	"github.com/duinch-ai/agent-runtime/pkg/types"
)

type StoredMessage struct {
	ID   string `json:"id"`
	Role string `json:"role"` // "user" | "assistant"
	Text string `json:"text"`
	At   int64  `json:"at"`
}

type StoredNativeSession struct {
	Runtime   types.AgentRuntimeID `json:"runtime"`
	SessionID string               `json:"sessionId"`
	Model     string               `json:"model"`
	UpdatedAt int64                `json:"updatedAt"`
}

type SessionRecord struct {
	ID            string               `json:"id"`
	Messages      []StoredMessage      `json:"messages"`
	NativeSession *StoredNativeSession `json:"nativeSession,omitempty"`
}

type SessionStore interface {
	Load(sessionID string) (SessionRecord, error)
	AppendMessage(sessionID string, message StoredMessage) error
	SetNativeSession(sessionID string, native *StoredNativeSession) error
}

type MemorySessionStore struct {
	mu      sync.Mutex
	records map[string]SessionRecord
}

func NewMemorySessionStore() *MemorySessionStore {
	return &MemorySessionStore{records: make(map[string]SessionRecord)}
}

func (s *MemorySessionStore) Load(sessionID string) (SessionRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.records[sessionID]
	if !ok {
		rec = SessionRecord{ID: sessionID, Messages: []StoredMessage{}}
		s.records[sessionID] = rec
	}
	return cloneSessionRecord(rec), nil
}

func (s *MemorySessionStore) AppendMessage(sessionID string, msg StoredMessage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.records[sessionID]
	if !ok {
		rec = SessionRecord{ID: sessionID}
	}
	rec.Messages = append(rec.Messages, msg)
	s.records[sessionID] = rec
	return nil
}

func (s *MemorySessionStore) SetNativeSession(sessionID string, native *StoredNativeSession) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.records[sessionID]
	if !ok {
		rec = SessionRecord{ID: sessionID}
	}
	if native != nil {
		cp := *native
		rec.NativeSession = &cp
	} else {
		rec.NativeSession = nil
	}
	s.records[sessionID] = rec
	return nil
}

func cloneSessionRecord(rec SessionRecord) SessionRecord {
	msgs := make([]StoredMessage, len(rec.Messages))
	copy(msgs, rec.Messages)
	out := SessionRecord{ID: rec.ID, Messages: msgs}
	if rec.NativeSession != nil {
		cp := *rec.NativeSession
		out.NativeSession = &cp
	}
	return out
}

type JsonFileSessionStore struct {
	directory string
	mu        sync.Mutex
}

func NewJsonFileSessionStore(directory string) *JsonFileSessionStore {
	return &JsonFileSessionStore{directory: directory}
}

var unsafeIDRe = regexp.MustCompile(`[^a-zA-Z0-9._-]`)

func (s *JsonFileSessionStore) filePath(sessionID string) string {
	safe := unsafeIDRe.ReplaceAllString(sessionID, "_")
	return filepath.Join(s.directory, safe+".json")
}

func (s *JsonFileSessionStore) Load(sessionID string) (SessionRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readLocked(sessionID)
}

func (s *JsonFileSessionStore) readLocked(sessionID string) (SessionRecord, error) {
	raw, err := os.ReadFile(s.filePath(sessionID))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return SessionRecord{ID: sessionID, Messages: []StoredMessage{}}, nil
		}
		return SessionRecord{}, err
	}
	var rec SessionRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return SessionRecord{}, err
	}
	rec.ID = sessionID
	if rec.Messages == nil {
		rec.Messages = []StoredMessage{}
	}
	return rec, nil
}

func (s *JsonFileSessionStore) AppendMessage(sessionID string, msg StoredMessage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, err := s.readLocked(sessionID)
	if err != nil {
		return err
	}
	rec.Messages = append(rec.Messages, msg)
	return s.saveLocked(rec)
}

func (s *JsonFileSessionStore) SetNativeSession(sessionID string, native *StoredNativeSession) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, err := s.readLocked(sessionID)
	if err != nil {
		return err
	}
	if native != nil {
		cp := *native
		rec.NativeSession = &cp
	} else {
		rec.NativeSession = nil
	}
	return s.saveLocked(rec)
}

func (s *JsonFileSessionStore) saveLocked(rec SessionRecord) error {
	if err := os.MkdirAll(s.directory, 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	var b [8]byte
	_, _ = rand.Read(b[:])
	target := s.filePath(rec.ID)
	tmp := fmt.Sprintf("%s.%s.tmp", target, hex.EncodeToString(b[:]))
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
