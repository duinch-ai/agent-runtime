package types

import (
	"context"
	"math"
	"sync"
)

const (
	ProposedPlanTool = "proposed_plan"
	PlanningDenial   = "This is a planning turn: do not change anything. Read files and run only commands that need no approval."
)

type PromptImage struct {
	Type     string `json:"type"`
	MimeType string `json:"mimeType"`
	Data     string `json:"data"`
}

type NativeContentBlock struct {
	Type     string `json:"type"` // "text" | "image"
	Text     string `json:"text,omitempty"`
	Data     string `json:"data,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
}

type NativeToolResult struct {
	Content           []NativeContentBlock `json:"content"`
	Details           any                  `json:"details,omitempty"`
	StructuredContent any                  `json:"structuredContent,omitempty"`
}

type AgentToolDefinition struct {
	Name         string
	Label        string
	Description  string
	Parameters   map[string]any
	OutputSchema map[string]any
	Execute      func(ctx context.Context, callID string, params map[string]any) (NativeToolResult, error)
}

type ToolHookCall struct {
	CallID string
	Tool   string
	Args   map[string]any
}

type ToolOutcome struct {
	Result  NativeToolResult
	IsError bool
}

type ToolHooks struct {
	Before func(ctx context.Context, call ToolHookCall) error
	After  func(ctx context.Context, call ToolHookCall, outcome ToolOutcome) error
}

type ProjectSkill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	File        string `json:"file"`
	UserOnly    bool   `json:"userOnly"`
}

type NativeTurnInput struct {
	Text          string
	Images        []PromptImage
	ReadOnly      bool
	Skills        []string
	ProjectSkills []ProjectSkill
}

type NativeTurnOutcome struct {
	Status        string `json:"status"` // "completed" | "aborted" | "failed"
	Error         string `json:"error,omitempty"`
	Resumable     bool   `json:"resumable,omitempty"`
	InputAccepted *bool  `json:"inputAccepted,omitempty"`
}

type NativeUsage struct {
	Input      int `json:"input"`
	Output     int `json:"output"`
	CacheRead  int `json:"cacheRead"`
	CacheWrite int `json:"cacheWrite"`
}

type NativeTurnSink interface {
	Text(key, delta string)
	TextDone(key string, text *string)
	Thinking(key, delta string)
	ThinkingDone(key string, text *string)
	ToolCall(callID, name string, args map[string]any)
	ToolStarted(callID string)
	ToolUpdate(callID string, result NativeToolResult)
	ToolResult(callID string, result NativeToolResult, isError bool)
	Usage(usage NativeUsage, contextWindow, contextTokens int)
	Spent(usage NativeUsage)
	NativeSession(sessionID string)
	RequestApproval(ctx context.Context, details ApprovalRequestDetails, callID string) (ApprovalDecision, error)
}

type NativeDriver interface {
	RunTurn(ctx context.Context, input NativeTurnInput, sink NativeTurnSink) (NativeTurnOutcome, error)
	Interrupt(ctx context.Context) error
	Dispose(ctx context.Context) error
}

type BridgeCallInfo struct {
	Name   string
	Args   any
	CallID string
}

type HttpBridgeHandlers struct {
	Ctx        context.Context
	ListAll    bool
	CallCtx    func() context.Context
	Active     func() bool
	OnStart    func(call BridgeCallInfo)
	Observe    func(call BridgeCallInfo, outcome ToolOutcome)
}

type RegisteredHttpBridge struct {
	URL    string
	Token  string
	Revoke func()
}

type SealedOptions struct {
	Ephemeral bool
}

// ToolBridgeAPI is the interface drivers use to interact with a ToolBridge.
type ToolBridgeAPI interface {
	ServerName() string
	Names() []string
	Handle(
		ctx context.Context,
		message any,
		observe func(call BridgeCallInfo, outcome ToolOutcome),
		scope string,
		onStart func(call BridgeCallInfo),
	) (map[string]any, error)
}

type DriverContext struct {
	Host             ResolvedHostConfig
	BinaryPath       string
	WorkspacePath    string
	Env              map[string]string
	PrivateDirectory string
	ProcessDirectory string
	Instructions     string
	Bridge           ToolBridgeAPI
	PermissionMode   AgentPermissionMode
	SkillDirectories []string
	HttpBridge       func(handlers HttpBridgeHandlers) (RegisteredHttpBridge, error)
	Model            string
	ReasoningLevel   string
	FastMode         bool
	ContextWindow    int
	Resume           string
	Sealed           *SealedOptions
}

// BridgeResults stores recent bridged tool outcomes keyed by callID.
type BridgeResults struct {
	mu      sync.Mutex
	order   []string
	results map[string]ToolOutcome
}

func NewBridgeResults() *BridgeResults {
	return &BridgeResults{results: make(map[string]ToolOutcome)}
}

func (b *BridgeResults) Record(callID string, outcome ToolOutcome) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, exists := b.results[callID]; !exists {
		b.order = append(b.order, callID)
	}
	b.results[callID] = outcome
	if len(b.results) > 200 && len(b.order) > 0 {
		oldest := b.order[0]
		b.order = b.order[1:]
		delete(b.results, oldest)
	}
}

func (b *BridgeResults) Take(callID string) (ToolOutcome, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	out, ok := b.results[callID]
	if ok {
		delete(b.results, callID)
	}
	return out, ok
}

// AsRecord safely casts a JSON-decoded value to map[string]any.
func AsRecord(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return nil
}

// AsString safely casts a JSON-decoded value to string.
func AsString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// AsInt safely extracts a finite integer from a JSON-decoded number.
func AsInt(v any) int {
	switch n := v.(type) {
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return 0
		}
		return int(n)
	case int:
		return n
	case int64:
		return int(n)
	default:
		return 0
	}
}
