package discovery

import (
	"fmt"
	"math/big"
	"regexp"
	"strings"
	"sync"

	"github.com/duinch-ai/agent-runtime/pkg/types"
)

type BundledPath struct {
	Path   string
	Source types.AgentRuntimeBinarySource
}

type AcpSealedConfig struct {
	Args []string
	Env  map[string]string
}

type AcpRuntimeConfig struct {
	Args    []string
	HttpMcp bool
	Sealed  *AcpSealedConfig
}

type AgentRuntimeDefinition struct {
	ID             types.AgentRuntimeID
	Name           string
	Binaries       []string
	BundledPaths   map[string][]BundledPath
	VersionArgs    []string
	TestedVersion  string
	LoginCommand   string
	InstallURL     string
	InstallCommand []string
	UpdateCommand  []string
	ACP            *AcpRuntimeConfig
}

var BuiltInDefinitions = map[types.AgentRuntimeID]AgentRuntimeDefinition{
	types.RuntimeClaudeCode: {
		ID:             types.RuntimeClaudeCode,
		Name:           "Claude Code",
		Binaries:       []string{"claude"},
		VersionArgs:    []string{"--version"},
		TestedVersion:  "2.1.302",
		LoginCommand:   "claude auth login",
		InstallURL:     "https://docs.anthropic.com/en/docs/claude-code/setup",
		InstallCommand: []string{"npm", "install", "-g", "@anthropic-ai/claude-code@latest"},
		UpdateCommand:  []string{"npm", "install", "-g", "@anthropic-ai/claude-code@latest"},
	},
	types.RuntimeCodex: {
		ID:       types.RuntimeCodex,
		Name:     "Codex",
		Binaries: []string{"codex"},
		BundledPaths: map[string][]BundledPath{
			"darwin": {
				{Path: "/Applications/Codex.app/Contents/Resources/codex-cli/CodexCLI.app/Contents/MacOS/codex", Source: types.SourceCodexApp},
				{Path: "/Applications/ChatGPT.app/Contents/Resources/codex-cli/CodexCLI.app/Contents/MacOS/codex", Source: types.SourceChatGPTApp},
				{Path: "~/Applications/Codex.app/Contents/Resources/codex-cli/CodexCLI.app/Contents/MacOS/codex", Source: types.SourceCodexApp},
				{Path: "~/Applications/ChatGPT.app/Contents/Resources/codex-cli/CodexCLI.app/Contents/MacOS/codex", Source: types.SourceChatGPTApp},
			},
		},
		VersionArgs:    []string{"--version"},
		TestedVersion:  "0.163.0",
		LoginCommand:   "codex login",
		InstallURL:     "https://developers.openai.com/codex/cli",
		InstallCommand: []string{"npm", "install", "-g", "@openai/codex@latest"},
		UpdateCommand:  []string{"npm", "install", "-g", "@openai/codex@latest"},
	},
	types.RuntimeOpenCode: {
		ID:             types.RuntimeOpenCode,
		Name:           "OpenCode",
		Binaries:       []string{"opencode"},
		VersionArgs:    []string{"--version"},
		TestedVersion:  "2.1.0",
		LoginCommand:   "opencode auth login",
		InstallURL:     "https://opencode.ai/v2/docs/",
		InstallCommand: []string{"npm", "install", "-g", "@opencode/cli@latest"},
		UpdateCommand:  []string{"npm", "install", "-g", "@opencode/cli@latest"},
	},
	types.RuntimeAntigravity: {
		ID:            types.RuntimeAntigravity,
		Name:          "Antigravity",
		Binaries:      []string{"agy"},
		VersionArgs:   []string{"--version"},
		TestedVersion: "1.5.21",
		LoginCommand:  "agy acp --login",
	},
}

var (
	customAcpMu     sync.RWMutex
	customAcpAgents = make(map[types.AgentRuntimeID]AgentRuntimeDefinition)
	customAcpOrder  []types.AgentRuntimeID
)

func RegisterAcpAgent(def AgentRuntimeDefinition) {
	customAcpMu.Lock()
	defer customAcpMu.Unlock()
	if _, exists := customAcpAgents[def.ID]; !exists {
		customAcpOrder = append(customAcpOrder, def.ID)
	}
	customAcpAgents[def.ID] = def
}

func UnregisterAcpAgent(id types.AgentRuntimeID) {
	customAcpMu.Lock()
	defer customAcpMu.Unlock()
	delete(customAcpAgents, id)
	out := customAcpOrder[:0]
	for _, existing := range customAcpOrder {
		if existing != id {
			out = append(out, existing)
		}
	}
	customAcpOrder = out
}

func AgentRuntimeIDs() []types.AgentRuntimeID {
	customAcpMu.RLock()
	defer customAcpMu.RUnlock()
	ids := make([]types.AgentRuntimeID, 0, len(types.BuiltInRuntimeIDs)+len(customAcpOrder))
	ids = append(ids, types.BuiltInRuntimeIDs...)
	ids = append(ids, customAcpOrder...)
	return ids
}

func FindAgentRuntimeDefinition(id types.AgentRuntimeID) (AgentRuntimeDefinition, bool) {
	if def, ok := BuiltInDefinitions[id]; ok {
		return def, true
	}
	customAcpMu.RLock()
	defer customAcpMu.RUnlock()
	def, ok := customAcpAgents[id]
	return def, ok
}

func MustAgentRuntimeDefinition(id types.AgentRuntimeID) (AgentRuntimeDefinition, error) {
	def, ok := FindAgentRuntimeDefinition(id)
	if !ok {
		return AgentRuntimeDefinition{}, fmt.Errorf("unknown coding agent runtime: %s", id)
	}
	return def, nil
}

var semverRe = regexp.MustCompile(`\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?`)
var digitsRe = regexp.MustCompile(`^\d+$`)

func ParseVersion(output string) string {
	return semverRe.FindString(output)
}

func CompareVersions(a, b string) int {
	split := func(v string) ([]*big.Int, []string) {
		noBuild, _, _ := strings.Cut(v, "+")
		coreStr, preStr, hasPre := strings.Cut(noBuild, "-")
		coreParts := strings.Split(coreStr, ".")
		core := make([]*big.Int, 3)
		for i := 0; i < 3; i++ {
			n := new(big.Int)
			if i < len(coreParts) {
				n.SetString(coreParts[i], 10)
			}
			core[i] = n
		}
		var pre []string
		if hasPre && preStr != "" {
			pre = strings.Split(preStr, ".")
		}
		return core, pre
	}

	lc, lp := split(a)
	rc, rp := split(b)
	for i := 0; i < 3; i++ {
		if cmp := lc[i].Cmp(rc[i]); cmp != 0 {
			return cmp
		}
	}
	if len(lp) == 0 || len(rp) == 0 {
		if len(lp) > 0 {
			return -1
		}
		if len(rp) > 0 {
			return 1
		}
		return 0
	}
	maxLen := max(len(lp), len(rp))
	for i := 0; i < maxLen; i++ {
		if i >= len(lp) {
			return -1
		}
		if i >= len(rp) {
			return 1
		}
		x, y := lp[i], rp[i]
		if x == y {
			continue
		}
		nx, ny := digitsRe.MatchString(x), digitsRe.MatchString(y)
		if nx && ny {
			bx, _ := new(big.Int).SetString(x, 10)
			by, _ := new(big.Int).SetString(y, 10)
			return bx.Cmp(by)
		}
		if nx != ny {
			if nx {
				return -1
			}
			return 1
		}
		return strings.Compare(x, y)
	}
	return 0
}

func VersionAtLeast(version, minimum string) bool {
	return CompareVersions(version, minimum) >= 0
}

func CheckRuntimeVersionRequirement(id types.AgentRuntimeID, version string) error {
	if id != types.RuntimeOpenCode {
		return nil
	}
	if version == "" {
		return &types.ProbeError{Detail: "OpenCode did not report its v2 API version. Check the CLI and retry."}
	}
	if !VersionAtLeast(version, "2.1.0") || VersionAtLeast(version, "3.0.0-0") {
		return &types.CompatibilityError{
			Detail:     fmt.Sprintf("OpenCode %s is unsupported. Install OpenCode 2.1.0 or newer in the 2.x series.", version),
			Capability: "OpenCode HTTP API v2 (>=2.1.0 <3)",
		}
	}
	return nil
}
