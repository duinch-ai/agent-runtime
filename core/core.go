// Package core provides the embeddable Go SDK for managing local coding-agent runtimes,
// ACP drivers, sessions, multi-account vaults, and quota limits without any UI dependencies.
package core

import (
	"github.com/duinch-ai/agent-runtime/pkg/discovery"
	"github.com/duinch-ai/agent-runtime/pkg/drivers"
	"github.com/duinch-ai/agent-runtime/pkg/service"
	"github.com/duinch-ai/agent-runtime/pkg/session"
	"github.com/duinch-ai/agent-runtime/pkg/types"
)

// Core service, configuration, and runtime status types.
type (
	Service           = service.AgentRuntimeService
	HostConfig        = types.AgentHostConfig
	ResolvedConfig    = types.ResolvedHostConfig
	RuntimeID         = types.AgentRuntimeID
	PermissionMode    = types.AgentPermissionMode
	RuntimeStatus     = types.AgentRuntimeStatus
	RuntimeSettings   = discovery.AgentRuntimeSettings
	RuntimeDefinition = discovery.AgentRuntimeDefinition
	AcpRuntimeConfig  = discovery.AcpRuntimeConfig
	RuntimeAuth       = types.AgentRuntimeAuth
	AuthStatus        = types.AgentRuntimeAuthStatus
	Billing           = types.AgentRuntimeBilling
	UsageLimit        = types.AgentUsageLimit
	Model             = types.AgentModel
	LoginProfile      = types.AgentLoginProfile
	LoginHistoryEntry = types.AgentLoginHistoryEntry
	CreateProfileReq  = types.CreateLoginProfileRequest
	CaptureProfileReq = types.CaptureLoginProfileRequest
	UpdateProfileReq  = types.UpdateLoginProfileRequest

	// ACP, session, and driver types.
	DriverContext   = types.DriverContext
	NativeDriver    = types.NativeDriver
	NativeTurnInput = types.NativeTurnInput
	NativeTurnSink  = types.NativeTurnSink
	NativeUsage     = types.NativeUsage
	SessionStore    = session.SessionStore
	Session         = session.AgentSession
	SessionOptions  = session.AgentSessionOptions
	SendOptions     = session.SendOptions
	SendResult      = session.SendResult
	CreateSession   = service.CreateSessionRequest
	RunOnceRequest  = service.RunOnceRequest
	RunOnceResult   = service.RunOnceResult
	AcpAgent        = drivers.AcpAgent
	AcpClientInfo   = drivers.AcpClientInfo
	AcpConnection   = drivers.AcpConnection
	AcpDriver       = drivers.AcpDriver
)

// Built-in runtime identifiers.
const (
	RuntimeClaudeCode  = types.RuntimeClaudeCode
	RuntimeCodex       = types.RuntimeCodex
	RuntimeOpenCode    = types.RuntimeOpenCode
	RuntimeAntigravity = types.RuntimeAntigravity
)

// Auth status constants.
const (
	AuthUnknown   = types.AuthUnknown
	AuthSignedIn  = types.AuthSignedIn
	AuthSignedOut = types.AuthSignedOut
)

// New creates a new AgentRuntimeService. Call Init() before serving requests or running agents.
func New(cfg HostConfig, externalBridgeURL ...func() string) *Service {
	var bridgeFn func() string
	if len(externalBridgeURL) > 0 {
		bridgeFn = externalBridgeURL[0]
	}
	return service.NewAgentRuntimeService(cfg, bridgeFn)
}

// NewJSONSessionStore creates a file-backed JSON session store in dir.
func NewJSONSessionStore(dir string) *session.JsonFileSessionStore {
	return session.NewJsonFileSessionStore(dir)
}

// NewMemorySessionStore creates an in-memory session store.
func NewMemorySessionStore() *session.MemorySessionStore {
	return session.NewMemorySessionStore()
}

// NewACPDriver constructs an ACP protocol driver for a custom or plugin-defined agent.
func NewACPDriver(ctx DriverContext, agent AcpAgent) *AcpDriver {
	return drivers.NewAcpDriver(ctx, agent)
}

// RegisterACP registers a custom ACP runtime definition at runtime.
func RegisterACP(def RuntimeDefinition) {
	discovery.RegisterAcpAgent(def)
}

// UnregisterACP removes a previously registered custom ACP runtime definition.
func UnregisterACP(id RuntimeID) {
	discovery.UnregisterAcpAgent(id)
}

// FormatResetTime formats a Unix reset timestamp in local time, rounding up to
// the next minute when seconds > 0.
func FormatResetTime(resetsAt int64) string {
	return types.FormatResetTime(resetsAt)
}
