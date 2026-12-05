package drivers

import "github.com/duinch-ai/agent-runtime/pkg/types"

var (
	AntigravityAcpArgs       = []string{"acp"}
	AntigravitySealedAcpArgs = []string{"acp", "--include-default-customizations=false"}
)

var antigravityWorkingModes = map[types.AgentPermissionMode]bool{
	"default":      true,
	"accept-edits": true,
	"auto":         true,
}

func AntigravityAcpAgent(permissionMode types.AgentPermissionMode, sealed *types.SealedOptions) AcpAgent {
	args := AntigravityAcpArgs
	if sealed != nil {
		args = AntigravitySealedAcpArgs
	}
	workingMode := ""
	if antigravityWorkingModes[permissionMode] {
		workingMode = string(permissionMode)
	}
	return AcpAgent{
		Name:         "Antigravity",
		Args:         args,
		LoginCommand: "agy acp --login",
		HttpMcp:      true,
		WorkingMode:  workingMode,
	}
}

func CreateAntigravityDriver(ctx types.DriverContext) types.NativeDriver {
	return NewAcpDriver(ctx, AntigravityAcpAgent(ctx.PermissionMode, ctx.Sealed))
}
