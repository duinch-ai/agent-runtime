package types

import (
	"fmt"
	"regexp"
	"strings"
)

// ProcessEvent is emitted when a managed child process starts or stops.
type ProcessEvent struct {
	Action string // "started" | "stopped"
	PID    int
}

// AgentHostConfig configures host application identity and storage paths.
type AgentHostConfig struct {
	AppID                  string
	AppName                string
	AppVersion             string
	DataDirectory          string
	BridgeServerName       string
	ExternalMcpDisabledEnv string
	NativeInstructions     string
	OnProcessEvent         func(event ProcessEvent)
}

// ResolvedHostConfig is an AgentHostConfig with all defaults materialized.
type ResolvedHostConfig struct {
	AppID                  string
	AppName                string
	AppVersion             string
	DataDirectory          string
	BridgeServerName       string
	ExternalMcpDisabledEnv string
	NativeInstructions     string
	OnProcessEvent         func(event ProcessEvent)
}

var nonAlnumRe = regexp.MustCompile(`[^a-zA-Z0-9]+`)

// ResolveHostConfig resolves default values for an AgentHostConfig.
func ResolveHostConfig(cfg AgentHostConfig) ResolvedHostConfig {
	bridgeName := cfg.BridgeServerName
	if bridgeName == "" {
		bridgeName = cfg.AppID
	}
	appVersion := cfg.AppVersion
	if appVersion == "" {
		appVersion = "1"
	}
	envPrefix := strings.ToUpper(nonAlnumRe.ReplaceAllString(cfg.AppID, "_"))
	extMcpEnv := cfg.ExternalMcpDisabledEnv
	if extMcpEnv == "" {
		extMcpEnv = envPrefix + "_EXTERNAL_MCP_DISABLED"
	}
	instructions := cfg.NativeInstructions
	if instructions == "" {
		instructions = fmt.Sprintf(
			"%s's host tools come from its %s MCP tool server; your CLI may prefix them (such as mcp__%s__ or mcp_%s_). Prefer these tools over writing workarounds.",
			cfg.AppName, bridgeName, bridgeName, bridgeName,
		)
	}
	return ResolvedHostConfig{
		AppID:                  cfg.AppID,
		AppName:                cfg.AppName,
		AppVersion:             appVersion,
		DataDirectory:          cfg.DataDirectory,
		BridgeServerName:       bridgeName,
		ExternalMcpDisabledEnv: extMcpEnv,
		NativeInstructions:     instructions,
		OnProcessEvent:         cfg.OnProcessEvent,
	}
}
