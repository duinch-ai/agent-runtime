package session

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/duinch-ai/agent-runtime/pkg/types"
)

type AgentSessionEvent struct {
	Type          string                   `json:"type"`
	Key           string                   `json:"key,omitempty"`
	Delta         string                   `json:"delta,omitempty"`
	Text          string                   `json:"text,omitempty"`
	CallID        string                   `json:"callId,omitempty"`
	Name          string                   `json:"name,omitempty"`
	Args          map[string]any           `json:"args,omitempty"`
	Result        *types.NativeToolResult  `json:"result,omitempty"`
	IsError       bool                     `json:"isError,omitempty"`
	Usage         *types.NativeUsage       `json:"usage,omitempty"`
	ContextWindow int                      `json:"contextWindow,omitempty"`
	ContextTokens int                      `json:"contextTokens,omitempty"`
	SessionID     string                   `json:"sessionId,omitempty"`
	Outcome       *types.NativeTurnOutcome `json:"outcome,omitempty"`
}

type AgentSessionOptions struct {
	ID              string
	Runtime         types.AgentRuntimeID
	Model           string
	ReasoningLevel  string
	Store           SessionStore
	CreateDriver    func(resume string) types.NativeDriver
	RequestApproval func(ctx context.Context, details types.ApprovalRequestDetails, callID string) (types.ApprovalDecision, error)
	OnEvent         func(event AgentSessionEvent)
	Cleanup         func() error
}

type SendOptions struct {
	Images   []types.PromptImage
	ReadOnly bool
}

type SendResult struct {
	Outcome types.NativeTurnOutcome
	Text    string
}

type AgentSession struct {
	ID      string
	Runtime types.AgentRuntimeID
	Model   string
	opts    AgentSessionOptions
	store   SessionStore

	mu         sync.Mutex
	driver     types.NativeDriver
	running    bool
	turnCancel context.CancelFunc
}

func newID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func NewAgentSession(opts AgentSessionOptions) *AgentSession {
	id := opts.ID
	if id == "" {
		id = newID()
	}
	store := opts.Store
	if store == nil {
		store = NewMemorySessionStore()
	}
	return &AgentSession{
		ID:      id,
		Runtime: opts.Runtime,
		Model:   opts.Model,
		opts:    opts,
		store:   store,
	}
}

func (s *AgentSession) Send(ctx context.Context, prompt string, opts SendOptions) (SendResult, error) {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return SendResult{}, errors.New("a turn is already running in this session")
	}
	turnCtx, cancel := context.WithCancel(ctx)
	s.running = true
	s.turnCancel = cancel
	s.mu.Unlock()

	defer func() {
		cancel()
		s.mu.Lock()
		s.running = false
		s.turnCancel = nil
		s.mu.Unlock()
	}()

	rec, err := s.store.Load(s.ID)
	if err != nil {
		return SendResult{}, err
	}
	resume := ""
	if rec.NativeSession != nil && rec.NativeSession.Runtime == s.Runtime {
		resume = rec.NativeSession.SessionID
	}

	if err := s.store.AppendMessage(s.ID, StoredMessage{
		ID:   newID(),
		Role: "user",
		Text: prompt,
		At:   time.Now().UnixMilli(),
	}); err != nil {
		return SendResult{}, err
	}

	return s.runWithResume(turnCtx, prompt, rec.Messages, resume, opts)
}

func (s *AgentSession) Interrupt(ctx context.Context) error {
	s.mu.Lock()
	cancel := s.turnCancel
	drv := s.driver
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if drv != nil {
		return drv.Interrupt(ctx)
	}
	return nil
}

func (s *AgentSession) Dispose(ctx context.Context) error {
	s.mu.Lock()
	cancel := s.turnCancel
	drv := s.driver
	s.driver = nil
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if drv != nil {
		_ = drv.Dispose(ctx)
	}
	if s.opts.Cleanup != nil {
		return s.opts.Cleanup()
	}
	return nil
}

func (s *AgentSession) emit(ev AgentSessionEvent) {
	if s.opts.OnEvent != nil {
		s.opts.OnEvent(ev)
	}
}

func (s *AgentSession) runWithResume(
	ctx context.Context,
	prompt string,
	prior []StoredMessage,
	resume string,
	opts SendOptions,
) (SendResult, error) {
	execute := func(driverResume, turnText string) (SendResult, error) {
		s.mu.Lock()
		if s.driver == nil {
			s.driver = s.opts.CreateDriver(driverResume)
		}
		drv := s.driver
		s.mu.Unlock()

		sink := newSessionSink(s)
		outcome, err := drv.RunTurn(ctx, types.NativeTurnInput{
			Text:     turnText,
			Images:   opts.Images,
			ReadOnly: opts.ReadOnly,
		}, sink)
		if err != nil {
			return SendResult{}, err
		}
		text := sink.fullText()
		if text != "" {
			_ = s.store.AppendMessage(s.ID, StoredMessage{
				ID:   newID(),
				Role: "assistant",
				Text: text,
				At:   time.Now().UnixMilli(),
			})
		}
		s.emit(AgentSessionEvent{Type: "turn_end", Outcome: &outcome, Text: text})
		return SendResult{Outcome: outcome, Text: text}, nil
	}

	turnText := prompt
	if resume == "" && len(prior) > 0 {
		turnText = formatHandoff(prior) + "\n\n" + prompt
	}
	res, err := execute(resume, turnText)
	if err != nil && types.IsNativeSessionExpired(err) && resume != "" {
		s.mu.Lock()
		drv := s.driver
		s.driver = nil
		s.mu.Unlock()
		if drv != nil {
			_ = drv.Dispose(context.Background())
		}
		_ = s.store.SetNativeSession(s.ID, nil)
		handoff := prompt
		if len(prior) > 0 {
			handoff = formatHandoff(prior) + "\n\n" + prompt
		}
		return execute("", handoff)
	}
	return res, err
}

func formatHandoff(messages []StoredMessage) string {
	recent := messages
	if len(recent) > 12 {
		recent = recent[len(recent)-12:]
	}
	parts := make([]string, 0, len(recent))
	for _, m := range recent {
		txt := m.Text
		if len(txt) > 1500 {
			txt = txt[:1500]
		}
		parts = append(parts, fmt.Sprintf("[%s]: %s", m.Role, txt))
	}
	return "<conversation-handoff>\nPrevious messages in this conversation (summary for continuity):\n\n" +
		strings.Join(parts, "\n\n") +
		"\n</conversation-handoff>"
}

type sessionSink struct {
	sess   *AgentSession
	mu     sync.Mutex
	blocks map[string]string
	order  []string
}

func newSessionSink(sess *AgentSession) *sessionSink {
	return &sessionSink{sess: sess, blocks: make(map[string]string)}
}

func (k *sessionSink) fullText() string {
	k.mu.Lock()
	defer k.mu.Unlock()
	parts := make([]string, 0, len(k.order))
	for _, key := range k.order {
		parts = append(parts, k.blocks[key])
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}

func (k *sessionSink) Text(key, delta string) {
	k.mu.Lock()
	if _, ok := k.blocks[key]; !ok {
		k.order = append(k.order, key)
	}
	k.blocks[key] += delta
	k.mu.Unlock()
	k.sess.emit(AgentSessionEvent{Type: "text_delta", Key: key, Delta: delta})
}

func (k *sessionSink) TextDone(key string, text *string) {
	ev := AgentSessionEvent{Type: "text_done", Key: key}
	if text != nil {
		k.mu.Lock()
		if _, ok := k.blocks[key]; !ok {
			k.order = append(k.order, key)
		}
		k.blocks[key] = *text
		k.mu.Unlock()
		ev.Text = *text
	}
	k.sess.emit(ev)
}

func (k *sessionSink) Thinking(key, delta string) {
	k.sess.emit(AgentSessionEvent{Type: "thinking_delta", Key: key, Delta: delta})
}

func (k *sessionSink) ThinkingDone(key string, text *string) {
	ev := AgentSessionEvent{Type: "thinking_done", Key: key}
	if text != nil {
		ev.Text = *text
	}
	k.sess.emit(ev)
}

func (k *sessionSink) ToolCall(callID, name string, args map[string]any) {
	k.sess.emit(AgentSessionEvent{Type: "tool_call", CallID: callID, Name: name, Args: args})
}

func (k *sessionSink) ToolStarted(callID string) {
	k.sess.emit(AgentSessionEvent{Type: "tool_started", CallID: callID})
}

func (k *sessionSink) ToolUpdate(callID string, result types.NativeToolResult) {
	k.sess.emit(AgentSessionEvent{Type: "tool_update", CallID: callID, Result: &result})
}

func (k *sessionSink) ToolResult(callID string, result types.NativeToolResult, isError bool) {
	k.sess.emit(AgentSessionEvent{Type: "tool_result", CallID: callID, Result: &result, IsError: isError})
}

func (k *sessionSink) Usage(usage types.NativeUsage, contextWindow, contextTokens int) {
	k.sess.emit(AgentSessionEvent{
		Type:          "usage",
		Usage:         &usage,
		ContextWindow: contextWindow,
		ContextTokens: contextTokens,
	})
}

func (k *sessionSink) Spent(usage types.NativeUsage) {
	k.sess.emit(AgentSessionEvent{Type: "usage", Usage: &usage})
}

func (k *sessionSink) NativeSession(sessionID string) {
	_ = k.sess.store.SetNativeSession(k.sess.ID, &StoredNativeSession{
		Runtime:   k.sess.Runtime,
		SessionID: sessionID,
		Model:     k.sess.Model,
		UpdatedAt: time.Now().UnixMilli(),
	})
	k.sess.emit(AgentSessionEvent{Type: "native_session", SessionID: sessionID})
}

func (k *sessionSink) RequestApproval(ctx context.Context, details types.ApprovalRequestDetails, callID string) (types.ApprovalDecision, error) {
	if k.sess.opts.RequestApproval != nil {
		return k.sess.opts.RequestApproval(ctx, details, callID)
	}
	return types.DecisionDeny, nil
}
