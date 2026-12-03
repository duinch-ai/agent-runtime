package types

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

type AgentRuntimeID string

const (
	RuntimeClaudeCode  AgentRuntimeID = "claude-code-cli"
	RuntimeCodex       AgentRuntimeID = "codex-cli"
	RuntimeOpenCode    AgentRuntimeID = "opencode-cli"
	RuntimeAntigravity AgentRuntimeID = "antigravity-cli"
)

var BuiltInRuntimeIDs = []AgentRuntimeID{
	RuntimeClaudeCode,
	RuntimeCodex,
	RuntimeOpenCode,
	RuntimeAntigravity,
}

var pluginAgentIDRe = regexp.MustCompile(`^agent(?:\.[a-z0-9]+(?:-[a-z0-9]+)*){3}$`)

func IsBuiltInAgentRuntimeID(id AgentRuntimeID) bool {
	return slices.Contains(BuiltInRuntimeIDs, id)
}

func IsPluginAgentRuntimeID(id AgentRuntimeID) bool {
	return pluginAgentIDRe.MatchString(string(id))
}

func IsAgentRuntimeID(id AgentRuntimeID) bool {
	return IsBuiltInAgentRuntimeID(id) || IsPluginAgentRuntimeID(id)
}

type AgentPermissionMode string

var BuiltInPermissionModes = map[AgentRuntimeID][]AgentPermissionMode{
	RuntimeClaudeCode:  {"default", "acceptEdits", "auto", "bypassPermissions"},
	RuntimeCodex:       {":workspace", ":danger-full-access"},
	RuntimeOpenCode:    {"default", "allow"},
	RuntimeAntigravity: {"default", "accept-edits", "auto", "allow"},
}

var PluginPermissionModes = []AgentPermissionMode{"default", "allow"}

func AgentPermissionModes(runtime AgentRuntimeID) []AgentPermissionMode {
	if modes, ok := BuiltInPermissionModes[runtime]; ok {
		return modes
	}
	return PluginPermissionModes
}

var FullAccessPermissionModes = map[AgentRuntimeID]AgentPermissionMode{
	RuntimeClaudeCode:  "bypassPermissions",
	RuntimeCodex:       ":danger-full-access",
	RuntimeOpenCode:    "allow",
	RuntimeAntigravity: "allow",
}

func FullAccessPermissionMode(runtime AgentRuntimeID) AgentPermissionMode {
	if mode, ok := FullAccessPermissionModes[runtime]; ok {
		return mode
	}
	return "allow"
}

func IsAgentPermissionMode(runtime AgentRuntimeID, mode AgentPermissionMode) bool {
	return slices.Contains(AgentPermissionModes(runtime), mode)
}

type AgentUsageLimit struct {
	ID            string  `json:"id"`
	Label         string  `json:"label,omitempty"`
	UsedPercent   float64 `json:"usedPercent"`
	WindowMinutes int     `json:"windowMinutes,omitempty"`
	ResetsAt      int64   `json:"resetsAt,omitempty"`
}

type AgentModel struct {
	Provider              AgentRuntimeID `json:"provider"`
	ID                    string         `json:"id"`
	Name                  string         `json:"name"`
	ProviderName          string         `json:"providerName"`
	NativeReasoningLevels []string       `json:"nativeReasoningLevels"`
	FastMode              bool           `json:"fastMode,omitempty"`
	ContextWindow         int            `json:"contextWindow,omitempty"`
	Standalone            bool           `json:"standalone,omitempty"`
}

type AgentRuntimeBilling string

const (
	BillingSubscription AgentRuntimeBilling = "subscription"
	BillingAPIKey       AgentRuntimeBilling = "api-key"
	BillingProvider     AgentRuntimeBilling = "provider"
	BillingUnknown      AgentRuntimeBilling = "unknown"
)

type AgentRuntimeAuthStatus string

const (
	AuthSignedIn  AgentRuntimeAuthStatus = "signed-in"
	AuthSignedOut AgentRuntimeAuthStatus = "signed-out"
	AuthUnknown   AgentRuntimeAuthStatus = "unknown"
)

type AgentRuntimeBinarySource string

const (
	SourceManual          AgentRuntimeBinarySource = "manual"
	SourcePath            AgentRuntimeBinarySource = "path"
	SourceLoginShell      AgentRuntimeBinarySource = "login-shell"
	SourceCommonDirectory AgentRuntimeBinarySource = "common-directory"
	SourceCodexApp        AgentRuntimeBinarySource = "codex-app"
	SourceChatGPTApp      AgentRuntimeBinarySource = "chatgpt-app"
)

type AgentRuntimeDiagnosticCode string

const (
	DiagNotInstalled        AgentRuntimeDiagnosticCode = "not-installed"
	DiagInvalidExecutable   AgentRuntimeDiagnosticCode = "invalid-executable"
	DiagRuntimeIncompatible AgentRuntimeDiagnosticCode = "runtime-incompatible"
	DiagSignedOut           AgentRuntimeDiagnosticCode = "signed-out"
	DiagProbeFailed         AgentRuntimeDiagnosticCode = "probe-failed"
	DiagModelsUnavailable   AgentRuntimeDiagnosticCode = "models-unavailable"
)

type AgentRuntimeDiagnostic struct {
	Code       AgentRuntimeDiagnosticCode `json:"code"`
	Message    string                     `json:"message"`
	Capability string                     `json:"capability,omitempty"`
	Command    string                     `json:"command,omitempty"`
}

type AgentRuntimeAuth struct {
	Status  AgentRuntimeAuthStatus `json:"status"`
	Account string                 `json:"account,omitempty"`
	Billing AgentRuntimeBilling    `json:"billing"`
}

type AgentRuntimeStatus struct {
	ID                   AgentRuntimeID           `json:"id"`
	Name                 string                   `json:"name"`
	Enabled              bool                     `json:"enabled"`
	Installed            bool                     `json:"installed"`
	BinaryPath           string                   `json:"binaryPath,omitempty"`
	ConfiguredBinaryPath string                   `json:"configuredBinaryPath,omitempty"`
	BinarySource         AgentRuntimeBinarySource `json:"binarySource,omitempty"`
	Version              string                   `json:"version,omitempty"`
	TestedVersion        string                   `json:"testedVersion,omitempty"`
	Auth                 AgentRuntimeAuth         `json:"auth"`
	PermissionMode       AgentPermissionMode      `json:"permissionMode"`
	Limits               []AgentUsageLimit        `json:"limits,omitempty"`
	Diagnostics          []AgentRuntimeDiagnostic `json:"diagnostics"`
	CheckedAt            string                   `json:"checkedAt,omitempty"`
}

type UpdateAgentRuntimeRequest struct {
	Enabled        *bool                `json:"enabled,omitempty"`
	PermissionMode *AgentPermissionMode `json:"permissionMode,omitempty"`
	BinaryPath     *string              `json:"binaryPath,omitempty"`
}

type ApprovalKind string

const (
	ApprovalCommand ApprovalKind = "command"
	ApprovalFile    ApprovalKind = "file"
	ApprovalTool    ApprovalKind = "tool"
	ApprovalOther   ApprovalKind = "other"
)

type ApprovalDecision string

const (
	DecisionAllow       ApprovalDecision = "allow"
	DecisionAllowAlways ApprovalDecision = "allow-always"
	DecisionDeny        ApprovalDecision = "deny"
)

type ApprovalPath struct {
	Path   string `json:"path"`
	Access string `json:"access"` // "read" | "write"
}

type ApprovalAlways struct {
	Scope string   `json:"scope"` // "session" | "saved"
	Rules []string `json:"rules"`
}

type ApprovalRequestDetails struct {
	Kind    ApprovalKind    `json:"kind"`
	Tool    string          `json:"tool"`
	Title   string          `json:"title,omitempty"`
	Command string          `json:"command,omitempty"`
	Path    string          `json:"path,omitempty"`
	Paths   []ApprovalPath  `json:"paths,omitempty"`
	Network bool            `json:"network,omitempty"`
	Reason  string          `json:"reason,omitempty"`
	Input   string          `json:"input,omitempty"`
	Always  *ApprovalAlways `json:"always,omitempty"`
}

// CompatibilityError signals an incompatible local CLI version or protocol.
type CompatibilityError struct {
	Detail     string
	Capability string
}

func (e *CompatibilityError) Error() string {
	if strings.HasPrefix(e.Detail, "Local CLI compatibility: ") {
		return e.Detail
	}
	return "Local CLI compatibility: " + e.Detail
}

// ProbeError signals a failed local CLI probe.
type ProbeError struct {
	Detail string
}

func (e *ProbeError) Error() string {
	return "Local CLI check failed: " + e.Detail
}

// NativeSessionExpiredError signals that a resumed native CLI session no longer exists.
type NativeSessionExpiredError struct {
	Message string
}

func (e *NativeSessionExpiredError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return "native session expired"
}

// IsNativeSessionExpired reports whether err is or wraps NativeSessionExpiredError.
func IsNativeSessionExpired(err error) bool {
	var target *NativeSessionExpiredError
	return errors.As(err, &target)
}

var compatRe = regexp.MustCompile(`(?i)unknown (?:argument|option|command)|unrecognized (?:argument|option|command)|unexpected argument|method not found|unsupported (?:method|control request)`)

// CLIProbeError classifies a CLI stderr/RPC error as a CompatibilityError when appropriate.
func CLIProbeError(name, detail string) error {
	if compatRe.MatchString(detail) {
		return &CompatibilityError{Detail: fmt.Sprintf("%s: %s", name, detail)}
	}
	return errors.New(detail)
}
