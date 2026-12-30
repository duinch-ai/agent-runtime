package discovery

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/duinch-ai/agent-runtime/pkg/drivers"
	"github.com/duinch-ai/agent-runtime/pkg/process"
	"github.com/duinch-ai/agent-runtime/pkg/types"
)

const (
	ProbeTimeout    = 15 * time.Second
	AcpProbeTimeout = 45 * time.Second
)

type ResolvedBinary struct {
	Path      string
	RealPath  string
	Source    types.AgentRuntimeBinarySource
	Signature string
}

type binaryCandidate struct {
	path   string
	source types.AgentRuntimeBinarySource
}

type binaryCacheKey struct {
	id       types.AgentRuntimeID
	override string
}

type cachedBinary struct {
	bin       *ResolvedBinary
	checkedAt time.Time
}

var (
	binaryCacheMu sync.Mutex
	binaryCache   = make(map[binaryCacheKey]cachedBinary)
)

const (
	binaryCacheFoundTTL   = 60 * time.Second
	binaryCacheMissingTTL = 15 * time.Second
)

func ResolveBinary(id types.AgentRuntimeID, override string, recheck bool) (*ResolvedBinary, error) {
	key := binaryCacheKey{id: id, override: override}
	if !recheck {
		binaryCacheMu.Lock()
		entry, ok := binaryCache[key]
		binaryCacheMu.Unlock()
		if ok {
			ttl := binaryCacheFoundTTL
			if entry.bin == nil {
				ttl = binaryCacheMissingTTL
			}
			if time.Since(entry.checkedAt) < ttl {
				if entry.bin == nil {
					return nil, nil
				}
				if info, err := os.Stat(entry.bin.Path); err == nil && info.Mode().IsRegular() {
					sig := fmt.Sprintf("%s:%d:%d", entry.bin.Path, info.Size(), info.ModTime().UnixMilli())
					if sig == entry.bin.Signature {
						cp := *entry.bin
						return &cp, nil
					}
				}
			}
		}
	}

	if recheck {
		LoginShellPath(true)
	}
	def, err := MustAgentRuntimeDefinition(id)
	if err != nil {
		return nil, err
	}
	var candidates []binaryCandidate
	if override != "" {
		candidates = []binaryCandidate{{path: override, source: types.SourceManual}}
	} else {
		candidates = searchCandidates(def.Binaries)
		home, _ := os.UserHomeDir()
		for _, bp := range def.BundledPaths[runtime.GOOS] {
			p := bp.Path
			if strings.HasPrefix(p, "~/") {
				p = filepath.Join(home, p[2:])
			}
			candidates = append(candidates, binaryCandidate{path: p, source: bp.Source})
		}
	}

	var found []ResolvedBinary
	seen := make(map[string]bool)
	for _, cand := range candidates {
		info, err := os.Stat(cand.path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if runtime.GOOS != "windows" && info.Mode().Perm()&0o111 == 0 {
			continue
		}
		realP, err := filepath.EvalSymlinks(cand.path)
		if err != nil {
			realP = cand.path
		}
		if seen[realP] {
			continue
		}
		seen[realP] = true
		found = append(found, ResolvedBinary{
			Path:      cand.path,
			RealPath:  realP,
			Source:    cand.source,
			Signature: fmt.Sprintf("%s:%d:%d", cand.path, info.Size(), info.ModTime().UnixMilli()),
		})
	}
	var resolved *ResolvedBinary
	if len(found) == 1 {
		cp := found[0]
		resolved = &cp
	} else if len(found) > 1 {
		versions := make([]string, len(found))
		var wg sync.WaitGroup
		for i, bin := range found {
			wg.Add(1)
			go func(idx int, b ResolvedBinary) {
				defer wg.Done()
				ctx, cancel := context.WithTimeout(context.Background(), ProbeTimeout)
				defer cancel()
				v, _ := ProbeVersion(ctx, b.Path, id, AgentEnvironment(id, b.Path, nil, nil, "", ""))
				versions[idx] = v
			}(i, bin)
		}
		wg.Wait()

		best := 0
		for i := 1; i < len(found); i++ {
			if versions[i] != "" && (versions[best] == "" || CompareVersions(versions[i], versions[best]) > 0) {
				best = i
			}
		}
		cp := found[best]
		resolved = &cp
	}

	binaryCacheMu.Lock()
	if resolved != nil {
		cp := *resolved
		binaryCache[key] = cachedBinary{bin: &cp, checkedAt: time.Now()}
	} else {
		binaryCache[key] = cachedBinary{bin: nil, checkedAt: time.Now()}
	}
	binaryCacheMu.Unlock()
	return resolved, nil
}

func searchCandidates(names []string) []binaryCandidate {
	shell := LoginShellPath(false)
	sep := string(os.PathListSeparator)

	type dirEntry struct {
		dir    string
		source types.AgentRuntimeBinarySource
	}
	seen := make(map[string]bool)
	var dirs []dirEntry
	addDirs := func(list []string, src types.AgentRuntimeBinarySource) {
		for _, d := range list {
			if d != "" && !seen[d] {
				seen[d] = true
				dirs = append(dirs, dirEntry{dir: d, source: src})
			}
		}
	}
	addDirs(strings.Split(os.Getenv("PATH"), sep), types.SourcePath)
	addDirs(strings.Split(shell, sep), types.SourceLoginShell)
	addDirs(CommonBinaryDirectories(""), types.SourceCommonDirectory)

	exts := []string{""}
	if runtime.GOOS == "windows" {
		exts = []string{".exe", ".cmd"}
	}
	var out []binaryCandidate
	for _, d := range dirs {
		for _, name := range names {
			for _, ext := range exts {
				out = append(out, binaryCandidate{
					path:   filepath.Join(d.dir, name+ext),
					source: d.source,
				})
			}
		}
	}
	return out
}

func RunCLI(ctx context.Context, binaryPath string, args []string, env map[string]string, cwd string) (stdout, stderr string, code int) {
	cmd := exec.CommandContext(ctx, binaryPath, args...)
	if cwd != "" {
		cmd.Dir = cwd
	}
	envSlice := make([]string, 0, len(env))
	for k, v := range env {
		envSlice = append(envSlice, k+"="+v)
	}
	cmd.Env = envSlice
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			return outBuf.String(), errBuf.String(), exitErr.ExitCode()
		}
		return outBuf.String(), errBuf.String(), 1
	}
	return outBuf.String(), errBuf.String(), 0
}

func ProbeVersion(ctx context.Context, binaryPath string, id types.AgentRuntimeID, env map[string]string) (string, error) {
	def, err := MustAgentRuntimeDefinition(id)
	if err != nil {
		return "", err
	}
	stdout, stderr, code := RunCLI(ctx, binaryPath, def.VersionArgs, env, "")
	if code != 0 {
		return "", nil
	}
	return ParseVersion(stdout + "\n" + stderr), nil
}

var (
	codexNotLoggedRe = regexp.MustCompile(`(?i)not logged in`)
	codexChatGPTRe   = regexp.MustCompile(`(?i)logged in using chatgpt`)
	codexAPIKeyRe    = regexp.MustCompile(`(?i)logged in using an api key`)
)

func ProbeAuth(ctx context.Context, binaryPath string, id types.AgentRuntimeID, env map[string]string) types.AgentRuntimeAuth {
	switch id {
	case types.RuntimeClaudeCode:
		stdout, _, _ := RunCLI(ctx, binaryPath, []string{"auth", "status"}, env, "")
		var parsed struct {
			LoggedIn    bool   `json:"loggedIn"`
			AuthMethod  string `json:"authMethod"`
			Email       string `json:"email"`
			APIProvider string `json:"apiProvider"`
		}
		if err := json.Unmarshal([]byte(stdout), &parsed); err != nil {
			return types.AgentRuntimeAuth{Status: types.AuthUnknown, Billing: types.BillingUnknown}
		}
		if !parsed.LoggedIn {
			return types.AgentRuntimeAuth{Status: types.AuthSignedOut, Billing: types.BillingUnknown}
		}
		billing := types.BillingAPIKey
		if parsed.APIProvider != "" && parsed.APIProvider != "firstParty" {
			billing = types.BillingProvider
		} else if parsed.AuthMethod == "claude.ai" || parsed.AuthMethod == "oauth_token" {
			billing = types.BillingSubscription
		}
		return types.AgentRuntimeAuth{Status: types.AuthSignedIn, Account: parsed.Email, Billing: billing}

	case types.RuntimeCodex:
		stdout, stderr, _ := RunCLI(ctx, binaryPath, []string{"login", "status"}, env, "")
		text := stdout + "\n" + stderr
		if codexNotLoggedRe.MatchString(text) {
			return types.AgentRuntimeAuth{Status: types.AuthSignedOut, Billing: types.BillingUnknown}
		}
		account := ExtractCodexAccountFromEnv(env)
		if codexChatGPTRe.MatchString(text) {
			return types.AgentRuntimeAuth{Status: types.AuthSignedIn, Account: account, Billing: types.BillingSubscription}
		}
		if codexAPIKeyRe.MatchString(text) {
			return types.AgentRuntimeAuth{Status: types.AuthSignedIn, Account: account, Billing: types.BillingAPIKey}
		}
		return types.AgentRuntimeAuth{Status: types.AuthUnknown, Account: account, Billing: types.BillingUnknown}

	case types.RuntimeAntigravity:
		return probeAntigravityAuth(ctx, binaryPath, env)

	default:
		def, ok := FindAgentRuntimeDefinition(id)
		if ok && def.ACP != nil {
			return types.AgentRuntimeAuth{Status: types.AuthUnknown, Billing: types.BillingUnknown}
		}
		return types.AgentRuntimeAuth{Status: types.AuthUnknown, Billing: types.BillingProvider}
	}
}

var agySignedOutRe = regexp.MustCompile(`(?i)not (?:logged|signed) in|unauthenticated|login required|authentication required|run .*--login`)

func probeAntigravityAuth(ctx context.Context, binaryPath string, env map[string]string) types.AgentRuntimeAuth {
	stdout, stderr, code := RunCLI(ctx, binaryPath, []string{"usage", "--json"}, env, "")
	if code == 0 && strings.TrimSpace(stdout) != "" {
		var parsed struct {
			Status string `json:"status"`
		}
		if err := json.Unmarshal([]byte(stdout), &parsed); err == nil && strings.EqualFold(parsed.Status, "SUCCESS") {
			return types.AgentRuntimeAuth{
				Status:  types.AuthSignedIn,
				Billing: types.BillingSubscription,
			}
		}
	}
	if agySignedOutRe.MatchString(stdout + "\n" + stderr) {
		return types.AgentRuntimeAuth{Status: types.AuthSignedOut, Billing: types.BillingUnknown}
	}
	return types.AgentRuntimeAuth{Status: types.AuthUnknown, Billing: types.BillingUnknown}
}

type ProbeModelsResult struct {
	Models    []types.AgentModel
	SignedOut bool
}

func ProbeModels(
	ctx context.Context,
	binaryPath string,
	id types.AgentRuntimeID,
	env map[string]string,
	privateDir string,
	host types.ResolvedHostConfig,
) (ProbeModelsResult, error) {
	def, err := MustAgentRuntimeDefinition(id)
	if err != nil {
		return ProbeModelsResult{}, err
	}
	makeModel := func(modelID, label string, levels []string) types.AgentModel {
		uniq := make([]string, 0, len(levels))
		for _, l := range levels {
			if !slices.Contains(uniq, l) {
				uniq = append(uniq, l)
			}
		}
		return types.AgentModel{
			Provider:              id,
			ID:                    modelID,
			Name:                  label,
			ProviderName:          def.Name,
			NativeReasoningLevels: uniq,
			Standalone:            true,
		}
	}

	if id == types.RuntimeAntigravity || def.ACP != nil {
		agent := drivers.AntigravityAcpAgent("", nil)
		if def.ACP != nil {
			agent = drivers.AcpAgent{Name: def.Name, Args: def.ACP.Args, HttpMcp: def.ACP.HttpMcp}
		}
		res, err := drivers.ProbeAcpModels(ctx, binaryPath, agent, env, privateDir, drivers.AcpClientInfo{
			Name:    host.AppID,
			Title:   host.AppName,
			Version: host.AppVersion,
		}, AcpProbeTimeout)
		if err != nil {
			return ProbeModelsResult{}, err
		}
		models := make([]types.AgentModel, 0, len(res.Models))
		for _, m := range res.Models {
			models = append(models, makeModel(m.ID, m.Name, m.Levels))
		}
		return ProbeModelsResult{Models: models, SignedOut: res.SignedOut}, nil
	}

	if id == types.RuntimeClaudeCode {
		listed, err := probeClaudeModels(ctx, binaryPath, env, privateDir, host.BridgeServerName)
		if err != nil {
			return ProbeModelsResult{}, err
		}
		models := make([]types.AgentModel, 0, len(listed))
		for _, m := range listed {
			var lvls []string
			if m.SupportsEffort {
				lvls = m.SupportedEffortLevels
			}
			models = append(models, makeModel(m.Value, m.DisplayName, lvls))
		}
		return ProbeModelsResult{Models: models}, nil
	}

	if id == types.RuntimeCodex {
		srv, err := drivers.StartCodexAppServer(binaryPath, privateDir, env, process.JsonRpcHandlers{})
		if err != nil {
			return ProbeModelsResult{}, err
		}
		defer func() { _ = srv.Stop() }()
		if _, err := srv.Initialize(ctx, host.AppID, host.AppVersion, ProbeTimeout); err != nil {
			return ProbeModelsResult{}, err
		}
		page, err := srv.Request(ctx, "model/list", map[string]any{"limit": 100}, ProbeTimeout)
		if err != nil {
			return ProbeModelsResult{}, err
		}
		var models []types.AgentModel
		if data, ok := page["data"].([]any); ok {
			for _, raw := range data {
				entry := types.AsRecord(raw)
				if entry == nil {
					continue
				}
				if hidden, _ := entry["hidden"].(bool); hidden {
					continue
				}
				mid := types.AsString(entry["id"])
				if mid == "" {
					continue
				}
				label := types.AsString(entry["displayName"])
				if label == "" {
					label = mid
				}
				var lvls []string
				if rawEfforts, ok := entry["supportedReasoningEfforts"].([]any); ok {
					for _, e := range rawEfforts {
						if em := types.AsRecord(e); em != nil {
							if s := types.AsString(em["reasoningEffort"]); s != "" {
								lvls = append(lvls, s)
							}
						}
					}
				}
				models = append(models, makeModel(mid, label, lvls))
			}
		}
		return ProbeModelsResult{Models: models}, nil
	}

	ocModels, err := drivers.DiscoverOpenCodeModels(ctx, binaryPath, env, privateDir)
	if err != nil {
		return ProbeModelsResult{}, err
	}
	models := make([]types.AgentModel, 0, len(ocModels))
	for _, m := range ocModels {
		am := makeModel(m.ID, m.Name, m.Variants)
		am.ContextWindow = m.ContextWindow
		models = append(models, am)
	}
	return ProbeModelsResult{Models: models}, nil
}

type claudeModel struct {
	Value                 string   `json:"value"`
	DisplayName           string   `json:"displayName"`
	SupportsEffort        bool     `json:"supportsEffort"`
	SupportedEffortLevels []string `json:"supportedEffortLevels"`
}

func probeClaudeModels(ctx context.Context, binaryPath string, env map[string]string, cwd, bridgeServerName string) ([]claudeModel, error) {
	var b [8]byte
	_, _ = rand.Read(b[:])
	id := "models-" + hex.EncodeToString(b[:])

	resCh := make(chan []claudeModel, 1)
	errCh := make(chan error, 1)
	var once sync.Once
	var cli *process.AgentProcess
	var err error

	cli, err = process.StartAgentProcess(process.AgentProcessOptions{
		BinaryPath: binaryPath,
		Args: []string{
			"-p", "--input-format", "stream-json", "--output-format", "stream-json",
			"--verbose", "--setting-sources", "", "--strict-mcp-config", "--permission-prompt-tool", "stdio",
		},
		Cwd: cwd,
		Env: env,
		OnLine: func(line string) {
			var msg struct {
				Type     string `json:"type"`
				Response *struct {
					RequestID string `json:"request_id"`
					Subtype   string `json:"subtype"`
					Error     string `json:"error"`
					Response  *struct {
						Models []claudeModel `json:"models"`
					} `json:"response"`
				} `json:"response"`
			}
			if err := json.Unmarshal([]byte(line), &msg); err != nil || msg.Type != "control_response" || msg.Response == nil {
				return
			}
			isInit := msg.Response.RequestID == "init-"+id
			if !isInit && msg.Response.RequestID != id {
				return
			}
			if msg.Response.Subtype == "error" {
				errMsg := msg.Response.Error
				if errMsg == "" {
					errMsg = "Failed to list models"
				}
				once.Do(func() { errCh <- types.CLIProbeError("Claude Code", errMsg) })
				return
			}
			var models []claudeModel
			if msg.Response.Response != nil {
				for _, m := range msg.Response.Response.Models {
					if m.Value != "" && m.DisplayName != "" {
						models = append(models, m)
					}
				}
			}
			if len(models) > 0 || !isInit {
				once.Do(func() { resCh <- models })
			} else {
				_ = cli.WriteJSON(map[string]any{
					"type":       "control_request",
					"request_id": id,
					"request":    map[string]any{"subtype": "list_models"},
				})
			}
		},
		OnExit: func(_ int, _ error, stderr string) {
			lines := strings.Split(strings.TrimSpace(stderr), "\n")
			detail := strings.TrimSpace(lines[len(lines)-1])
			if detail == "" {
				detail = "Claude Code exited before listing models"
			}
			once.Do(func() { errCh <- types.CLIProbeError("Claude Code", detail) })
		},
	})
	if err != nil {
		return nil, err
	}
	defer func() { _ = cli.Stop() }()

	_ = cli.WriteJSON(map[string]any{
		"type":       "control_request",
		"request_id": "init-" + id,
		"request":    map[string]any{"subtype": "initialize", "sdkMcpServers": []string{bridgeServerName}},
	})

	timer := time.NewTimer(ProbeTimeout)
	defer timer.Stop()
	select {
	case models := <-resCh:
		return models, nil
	case e := <-errCh:
		return nil, e
	case <-timer.C:
		return nil, errors.New("Claude Code did not list its models in time")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type PrivateDir struct {
	Path   string
	Remove func() error
}

func CreatePrivateFolder(root, name string) (*PrivateDir, error) {
	var b [8]byte
	_, _ = rand.Read(b[:])
	folder := filepath.Join(root, fmt.Sprintf("%s-%s", name, hex.EncodeToString(b[:])))
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return nil, err
	}
	lease := process.LeaseAgentDirectory(folder)
	return &PrivateDir{
		Path: folder,
		Remove: func() error {
			lease.Release()
			return os.RemoveAll(folder)
		},
	}, nil
}
