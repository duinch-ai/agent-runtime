package service

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"agent-runtime-go/pkg/bridge"
	"agent-runtime-go/pkg/discovery"
	"agent-runtime-go/pkg/drivers"
	"agent-runtime-go/pkg/process"
	"agent-runtime-go/pkg/session"
	"agent-runtime-go/pkg/types"
)

type CreateSessionRequest struct {
	ID               string
	Runtime          types.AgentRuntimeID
	Model            string
	ReasoningLevel   string
	WorkspacePath    string
	Instructions     string
	Tools            []types.AgentToolDefinition
	ToolHooks        *types.ToolHooks
	SkillDirectories []string
	Store            session.SessionStore
	RequestApproval  func(ctx context.Context, details types.ApprovalRequestDetails, callID string) (types.ApprovalDecision, error)
	OnEvent          func(event session.AgentSessionEvent)
}

type RunOnceRequest struct {
	Runtime        types.AgentRuntimeID
	Model          string
	ReasoningLevel string
	Instructions   string
	Prompt         string
	Images         []types.PromptImage
	Tools          []types.AgentToolDefinition
	ToolHooks      *types.ToolHooks
	OnText         func(text string)
}

type RunOnceResult struct {
	Text       string             `json:"text"`
	Usage      *types.NativeUsage `json:"usage,omitempty"`
	StopReason string             `json:"stopReason"` // "stop" | "aborted"
}

type registeredBridge struct {
	bridge   *bridge.ToolBridge
	handlers types.HttpBridgeHandlers
}

type cachedLimits struct {
	limits  []types.AgentUsageLimit
	checked time.Time
}

// AgentRuntimeService is the main entry point for managing local coding-agent CLIs.
type AgentRuntimeService struct {
	Host              types.ResolvedHostConfig
	Settings          *discovery.AgentRuntimeSettingsStore
	root              string
	externalBridgeURL func() string

	mu           sync.Mutex
	bridgeServer *bridge.LoopbackMcpBridgeServer
	bridges      map[string]registeredBridge
	modelsCache  map[types.AgentRuntimeID][]types.AgentModel
	limitsCache  map[types.AgentRuntimeID]cachedLimits
	authCache    map[types.AgentRuntimeID]types.AgentRuntimeAuthStatus
}

func NewAgentRuntimeService(cfg types.AgentHostConfig, externalBridgeURL func() string) *AgentRuntimeService {
	resolved := types.ResolveHostConfig(cfg)
	if resolved.OnProcessEvent != nil {
		process.SetProcessLifecycleHook(resolved.OnProcessEvent)
	}
	return &AgentRuntimeService{
		Host:              resolved,
		Settings:          discovery.NewAgentRuntimeSettingsStore(resolved.DataDirectory),
		root:              filepath.Join(resolved.DataDirectory, "agent-runtimes"),
		externalBridgeURL: externalBridgeURL,
		bridges:           make(map[string]registeredBridge),
		modelsCache:       make(map[types.AgentRuntimeID][]types.AgentModel),
		limitsCache:       make(map[types.AgentRuntimeID]cachedLimits),
		authCache:         make(map[types.AgentRuntimeID]types.AgentRuntimeAuthStatus),
	}
}

func (s *AgentRuntimeService) Init() error {
	if err := s.Settings.Load(); err != nil {
		return err
	}
	process.RecoverAgentProcesses(filepath.Join(s.root, "processes"))
	process.RecoverAgentDirectories(filepath.Join(s.root, "sessions"))
	process.RecoverAgentDirectories(filepath.Join(s.root, "probes"))

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.externalBridgeURL == nil && s.bridgeServer == nil {
		srv, err := bridge.CreateLoopbackMcpBridge(s.HandleBridgeRequest, "/mcp")
		if err != nil {
			return err
		}
		s.bridgeServer = srv
	}
	return nil
}

func (s *AgentRuntimeService) ListRuntimes(ctx context.Context, recheck bool) ([]types.AgentRuntimeStatus, error) {
	ids := discovery.AgentRuntimeIDs()
	out := make([]types.AgentRuntimeStatus, len(ids))
	errs := make([]error, len(ids))
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(1)
		go func(idx int, rt types.AgentRuntimeID) {
			defer wg.Done()
			st, err := s.Status(ctx, rt, recheck)
			out[idx] = st
			errs[idx] = err
		}(i, id)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *AgentRuntimeService) Status(ctx context.Context, id types.AgentRuntimeID, recheck bool) (types.AgentRuntimeStatus, error) {
	def, err := discovery.MustAgentRuntimeDefinition(id)
	if err != nil {
		return types.AgentRuntimeStatus{}, err
	}
	settings := s.Settings.Get(id)
	bin, err := discovery.ResolveBinary(id, settings.BinaryPath, recheck)
	if err != nil {
		return types.AgentRuntimeStatus{}, err
	}
	status := types.AgentRuntimeStatus{
		ID:                   id,
		Name:                 def.Name,
		Enabled:              settings.Enabled,
		PermissionMode:       settings.PermissionMode,
		TestedVersion:        def.TestedVersion,
		ConfiguredBinaryPath: settings.BinaryPath,
		Auth:                 types.AgentRuntimeAuth{Status: types.AuthUnknown, Billing: types.BillingUnknown},
		Diagnostics:          []types.AgentRuntimeDiagnostic{},
	}
	if bin == nil {
		code := types.DiagNotInstalled
		msg := def.Name + " CLI was not found on PATH"
		if settings.BinaryPath != "" {
			code = types.DiagInvalidExecutable
			msg = "Configured executable not found: " + settings.BinaryPath
		}
		status.Diagnostics = append(status.Diagnostics, types.AgentRuntimeDiagnostic{Code: code, Message: msg})
		return status, nil
	}

	env := s.buildEnv(id, bin.Path)
	probeCtx, cancel := context.WithTimeout(ctx, discovery.ProbeTimeout)
	defer cancel()

	var version string
	var auth types.AgentRuntimeAuth
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		version, _ = discovery.ProbeVersion(probeCtx, bin.Path, id, env)
	}()
	go func() {
		defer wg.Done()
		auth = discovery.ProbeAuth(probeCtx, bin.Path, id, env)
	}()
	wg.Wait()

	if err := discovery.CheckRuntimeVersionRequirement(id, version); err != nil {
		code := types.DiagProbeFailed
		var compat *types.CompatibilityError
		if errors.As(err, &compat) {
			code = types.DiagRuntimeIncompatible
		}
		status.Diagnostics = append(status.Diagnostics, types.AgentRuntimeDiagnostic{Code: code, Message: err.Error()})
	}
	if auth.Status == types.AuthUnknown {
		s.mu.Lock()
		if cached, ok := s.authCache[id]; ok {
			auth.Status = cached
		}
		s.mu.Unlock()
	}
	if auth.Status == types.AuthSignedOut {
		status.Diagnostics = append(status.Diagnostics, types.AgentRuntimeDiagnostic{
			Code:    types.DiagSignedOut,
			Message: def.Name + " is not signed in",
			Command: def.LoginCommand,
		})
	}

	status.Installed = true
	status.BinaryPath = bin.Path
	status.BinarySource = bin.Source
	status.Version = version
	status.Auth = auth
	status.Limits = s.getLimits(probeCtx, id, bin.Path, auth, env, recheck)
	status.CheckedAt = time.Now().UTC().Format(time.RFC3339)
	return status, nil
}

func (s *AgentRuntimeService) getLimits(
	ctx context.Context,
	id types.AgentRuntimeID,
	binaryPath string,
	auth types.AgentRuntimeAuth,
	env map[string]string,
	recheck bool,
) []types.AgentUsageLimit {
	if id != types.RuntimeClaudeCode && id != types.RuntimeCodex {
		return nil
	}
	s.mu.Lock()
	if !recheck {
		if entry, ok := s.limitsCache[id]; ok && time.Since(entry.checked) < 60*time.Second {
			s.mu.Unlock()
			return entry.limits
		}
	}
	s.mu.Unlock()

	dir := os.TempDir()
	if folder, err := discovery.CreatePrivateFolder(filepath.Join(s.root, "probes"), string(id)+"-limits"); err == nil {
		dir = folder.Path
		defer func() { _ = folder.Remove() }()
	}
	limits := discovery.ProbeLimits(ctx, binaryPath, id, auth, env, dir, s.Host)
	s.mu.Lock()
	s.limitsCache[id] = cachedLimits{limits: limits, checked: time.Now()}
	s.mu.Unlock()
	return limits
}

func (s *AgentRuntimeService) UpdateRuntime(ctx context.Context, id types.AgentRuntimeID, req types.UpdateAgentRuntimeRequest) (types.AgentRuntimeStatus, error) {
	if req.BinaryPath != nil && *req.BinaryPath != "" && !filepath.IsAbs(*req.BinaryPath) {
		return types.AgentRuntimeStatus{}, errors.New("executable path must be absolute")
	}
	if _, err := s.Settings.Update(id, req); err != nil {
		return types.AgentRuntimeStatus{}, err
	}
	s.mu.Lock()
	delete(s.modelsCache, id)
	if req.BinaryPath != nil {
		delete(s.authCache, id)
	}
	s.mu.Unlock()
	return s.Status(ctx, id, req.BinaryPath != nil)
}

func (s *AgentRuntimeService) GetModels(ctx context.Context, runtimeID types.AgentRuntimeID, recheck bool) ([]types.AgentModel, error) {
	var ids []types.AgentRuntimeID
	if runtimeID != "" {
		ids = []types.AgentRuntimeID{runtimeID}
	} else {
		for _, id := range discovery.AgentRuntimeIDs() {
			if s.Settings.Get(id).Enabled {
				ids = append(ids, id)
			}
		}
	}

	var all []types.AgentModel
	for _, id := range ids {
		s.mu.Lock()
		cached, ok := s.modelsCache[id]
		s.mu.Unlock()
		if !recheck && ok {
			all = append(all, cached...)
			continue
		}
		bin, err := discovery.ResolveBinary(id, s.Settings.Get(id).BinaryPath, false)
		if err != nil || bin == nil {
			continue
		}
		env := s.buildEnv(id, bin.Path)
		folder, err := discovery.CreatePrivateFolder(filepath.Join(s.root, "probes"), string(id))
		if err != nil {
			return nil, err
		}
		probed, err := discovery.ProbeModels(ctx, bin.Path, id, env, folder.Path, s.Host)
		_ = folder.Remove()
		if err != nil {
			return nil, err
		}
		s.mu.Lock()
		s.modelsCache[id] = probed.Models
		if probed.SignedOut {
			s.authCache[id] = types.AuthSignedOut
		} else if len(probed.Models) > 0 {
			s.authCache[id] = types.AuthSignedIn
		}
		s.mu.Unlock()
		all = append(all, probed.Models...)
	}
	return all, nil
}

func (s *AgentRuntimeService) CreateSession(req CreateSessionRequest) (*session.AgentSession, error) {
	settings := s.Settings.Get(req.Runtime)
	bin, err := discovery.ResolveBinary(req.Runtime, settings.BinaryPath, false)
	if err != nil {
		return nil, err
	}
	if bin == nil {
		def, _ := discovery.MustAgentRuntimeDefinition(req.Runtime)
		return nil, fmt.Errorf("%s CLI is not installed", def.Name)
	}
	sessionsRoot := filepath.Join(s.root, "sessions")
	if err := os.MkdirAll(sessionsRoot, 0o700); err != nil {
		return nil, err
	}
	folder, err := discovery.CreatePrivateFolder(sessionsRoot, string(req.Runtime))
	if err != nil {
		return nil, err
	}
	tb := bridge.NewToolBridge(req.Tools, bridge.ToolBridgeOptions{
		ServerName:   s.Host.BridgeServerName,
		Instructions: s.Host.NativeInstructions,
		Hooks:        req.ToolHooks,
	})
	env := s.buildEnv(req.Runtime, bin.Path)

	var revokersMu sync.Mutex
	revokers := make(map[*func()]struct{})

	instructions := s.Host.NativeInstructions
	if req.Instructions != "" {
		if instructions != "" {
			instructions = req.Instructions + "\n\n" + instructions
		} else {
			instructions = req.Instructions
		}
	}

	return session.NewAgentSession(session.AgentSessionOptions{
		ID:              req.ID,
		Runtime:         req.Runtime,
		Model:           req.Model,
		ReasoningLevel:  req.ReasoningLevel,
		Store:           req.Store,
		RequestApproval: req.RequestApproval,
		OnEvent:         req.OnEvent,
		CreateDriver: func(resume string) types.NativeDriver {
			return driverFor(req.Runtime, types.DriverContext{
				Host:             s.Host,
				BinaryPath:       bin.Path,
				WorkspacePath:    req.WorkspacePath,
				Env:              env,
				PrivateDirectory: folder.Path,
				ProcessDirectory: filepath.Join(s.root, "processes"),
				Instructions:     instructions,
				Bridge:           tb,
				PermissionMode:   settings.PermissionMode,
				SkillDirectories: req.SkillDirectories,
				HttpBridge: func(handlers types.HttpBridgeHandlers) (types.RegisteredHttpBridge, error) {
					reg, err := s.registerBridge(tb, handlers)
					if err != nil {
						return types.RegisteredHttpBridge{}, err
					}
					origRevoke := reg.Revoke
					var stopFn func()
					stopFn = func() {
						origRevoke()
						revokersMu.Lock()
						delete(revokers, &stopFn)
						revokersMu.Unlock()
					}
					revokersMu.Lock()
					revokers[&stopFn] = struct{}{}
					revokersMu.Unlock()
					reg.Revoke = stopFn
					return reg, nil
				},
				Model:          req.Model,
				ReasoningLevel: req.ReasoningLevel,
				Resume:         resume,
			})
		},
		Cleanup: func() error {
			revokersMu.Lock()
			list := make([]func(), 0, len(revokers))
			for fn := range revokers {
				list = append(list, *fn)
			}
			revokersMu.Unlock()
			for _, fn := range list {
				fn()
			}
			return folder.Remove()
		},
	}), nil
}

// RunOnce runs one sealed turn outside a conversation with only the caller's tools.
func (s *AgentRuntimeService) RunOnce(ctx context.Context, req RunOnceRequest) (RunOnceResult, error) {
	settings := s.Settings.Get(req.Runtime)
	bin, err := discovery.ResolveBinary(req.Runtime, settings.BinaryPath, false)
	if err != nil {
		return RunOnceResult{}, err
	}
	if bin == nil {
		def, _ := discovery.MustAgentRuntimeDefinition(req.Runtime)
		return RunOnceResult{}, fmt.Errorf("%s CLI is not installed", def.Name)
	}
	workspace := filepath.Join(s.root, "sealed", string(req.Runtime))
	if err := os.MkdirAll(workspace, 0o700); err != nil {
		return RunOnceResult{}, err
	}
	sessionsRoot := filepath.Join(s.root, "sessions")
	if err := os.MkdirAll(sessionsRoot, 0o700); err != nil {
		return RunOnceResult{}, err
	}
	folder, err := discovery.CreatePrivateFolder(sessionsRoot, string(req.Runtime))
	if err != nil {
		return RunOnceResult{}, err
	}
	defer func() { _ = folder.Remove() }()

	var revokersMu sync.Mutex
	var revokers []func()
	defer func() {
		revokersMu.Lock()
		defer revokersMu.Unlock()
		for _, r := range revokers {
			r()
		}
	}()

	tb := bridge.NewToolBridge(req.Tools, bridge.ToolBridgeOptions{
		ServerName: s.Host.BridgeServerName,
		Hooks:      req.ToolHooks,
		Sealed:     true,
	})
	env := s.buildEnv(req.Runtime, bin.Path)
	drv := driverFor(req.Runtime, types.DriverContext{
		Host:             s.Host,
		BinaryPath:       bin.Path,
		WorkspacePath:    workspace,
		Env:              env,
		PrivateDirectory: folder.Path,
		ProcessDirectory: filepath.Join(s.root, "processes"),
		Instructions:     req.Instructions,
		Bridge:           tb,
		PermissionMode:   "default",
		HttpBridge: func(handlers types.HttpBridgeHandlers) (types.RegisteredHttpBridge, error) {
			reg, err := s.registerBridge(tb, handlers)
			if err != nil {
				return types.RegisteredHttpBridge{}, err
			}
			revokersMu.Lock()
			revokers = append(revokers, reg.Revoke)
			revokersMu.Unlock()
			return reg, nil
		},
		Model:          req.Model,
		ReasoningLevel: req.ReasoningLevel,
		Sealed:         &types.SealedOptions{Ephemeral: true},
	})
	defer func() { _ = drv.Dispose(context.Background()) }()

	sink := &runOnceSink{blocks: make(map[string]string), onText: req.OnText}
	outcome, err := drv.RunTurn(ctx, types.NativeTurnInput{
		Text:     req.Prompt,
		Images:   req.Images,
		ReadOnly: false,
	}, sink)
	if err != nil {
		return RunOnceResult{}, err
	}
	if outcome.Status == "failed" {
		return RunOnceResult{}, errors.New(outcome.Error)
	}
	stopReason := "stop"
	if outcome.Status == "aborted" {
		stopReason = "aborted"
	}
	return RunOnceResult{
		Text:       sink.lastText(),
		Usage:      sink.usage,
		StopReason: stopReason,
	}, nil
}

func (s *AgentRuntimeService) HandleBridgeRequest(ctx context.Context, authorization string, body any) (bridge.BridgeResponse, error) {
	token := ""
	if len(authorization) > 7 && strings.EqualFold(authorization[:7], "Bearer ") {
		token = strings.TrimSpace(authorization[7:])
	}
	entry, ok := s.bridgeFor(token)
	if !ok {
		return bridge.BridgeResponse{Status: 401, Body: map[string]string{"error": "Unknown or revoked bridge token"}}, nil
	}

	isBatch := false
	var messages []any
	if arr, ok := body.([]any); ok {
		isBatch = true
		messages = arr
	} else {
		messages = []any{body}
	}

	var answers []any
	for _, msg := range messages {
		rec := types.AsRecord(msg)
		method := types.AsString(rec["method"])
		if method == "tools/call" && (!entry.handlers.Active() || entry.handlers.Ctx.Err() != nil) {
			answers = append(answers, map[string]any{
				"jsonrpc": "2.0",
				"id":      rec["id"],
				"error":   map[string]any{"code": -32001, "message": "No turn is currently running"},
			})
			continue
		}
		callCtx := entry.handlers.Ctx
		if entry.handlers.CallCtx != nil {
			if c := entry.handlers.CallCtx(); c != nil {
				callCtx = c
			}
		}
		scope := "active"
		if entry.handlers.ListAll {
			scope = "all"
		}
		ans, _ := entry.bridge.Handle(
			callCtx,
			msg,
			func(call types.BridgeCallInfo, outcome types.ToolOutcome) {
				if entry.handlers.Ctx.Err() == nil && entry.handlers.Active() && entry.handlers.Observe != nil {
					entry.handlers.Observe(call, outcome)
				}
			},
			scope,
			func(call types.BridgeCallInfo) {
				if entry.handlers.Ctx.Err() == nil && entry.handlers.Active() && entry.handlers.OnStart != nil {
					entry.handlers.OnStart(call)
				}
			},
		)
		if ans != nil {
			answers = append(answers, ans)
		}
	}

	if len(answers) == 0 {
		return bridge.BridgeResponse{Status: 202}, nil
	}
	if isBatch {
		return bridge.BridgeResponse{Status: 200, Body: answers}, nil
	}
	return bridge.BridgeResponse{Status: 200, Body: answers[0]}, nil
}

func (s *AgentRuntimeService) Close(ctx context.Context) error {
	s.mu.Lock()
	clear(s.bridges)
	srv := s.bridgeServer
	s.bridgeServer = nil
	s.mu.Unlock()

	process.StopAllAgentProcesses()
	if srv != nil {
		return srv.Close(ctx)
	}
	return nil
}

func (s *AgentRuntimeService) buildEnv(id types.AgentRuntimeID, binaryPath string) map[string]string {
	extra := map[string]string{}
	if id == types.RuntimeClaudeCode {
		extra["CLAUDE_CODE_ENTRYPOINT"] = s.Host.AppID
		extra["CLAUDE_CODE_DISABLE_ARTIFACT"] = "1"
	}
	return discovery.AgentEnvironment(
		id,
		binaryPath,
		extra,
		nil,
		discovery.LoginShellPath(false),
		s.Host.ExternalMcpDisabledEnv,
	)
}

func (s *AgentRuntimeService) registerBridge(tb *bridge.ToolBridge, handlers types.HttpBridgeHandlers) (types.RegisteredHttpBridge, error) {
	s.mu.Lock()
	var url string
	if s.externalBridgeURL != nil {
		url = s.externalBridgeURL()
	} else if s.bridgeServer != nil {
		url = s.bridgeServer.EndpointURL
	}
	if url == "" {
		s.mu.Unlock()
		return types.RegisteredHttpBridge{}, errors.New("HTTP MCP bridge is not started. Call service.Init() first")
	}
	var raw [32]byte
	_, _ = rand.Read(raw[:])
	token := base64.RawURLEncoding.EncodeToString(raw[:])
	s.bridges[token] = registeredBridge{bridge: tb, handlers: handlers}
	s.mu.Unlock()

	revoke := func() {
		s.mu.Lock()
		delete(s.bridges, token)
		s.mu.Unlock()
	}
	if handlers.Ctx != nil {
		go func() {
			<-handlers.Ctx.Done()
			revoke()
		}()
	}
	return types.RegisteredHttpBridge{URL: url, Token: token, Revoke: revoke}, nil
}

func (s *AgentRuntimeService) bridgeFor(token string) (registeredBridge, bool) {
	if token == "" {
		return registeredBridge{}, false
	}
	presented := []byte(token)
	s.mu.Lock()
	defer s.mu.Unlock()
	for candidate, entry := range s.bridges {
		expected := []byte(candidate)
		if len(expected) == len(presented) && subtle.ConstantTimeCompare(expected, presented) == 1 {
			return entry, true
		}
	}
	return registeredBridge{}, false
}

func driverFor(rt types.AgentRuntimeID, ctx types.DriverContext) types.NativeDriver {
	switch rt {
	case types.RuntimeClaudeCode:
		return drivers.NewClaudeCodeDriver(ctx)
	case types.RuntimeCodex:
		return drivers.NewCodexDriver(ctx)
	case types.RuntimeOpenCode:
		return drivers.NewOpenCodeDriver(ctx)
	case types.RuntimeAntigravity:
		return drivers.CreateAntigravityDriver(ctx)
	default:
		def, ok := discovery.FindAgentRuntimeDefinition(rt)
		if !ok || def.ACP == nil {
			panic(fmt.Sprintf("%s has no protocol driver", rt))
		}
		args := def.ACP.Args
		if ctx.Sealed != nil && ctx.Sealed.Ephemeral && def.ACP.Sealed != nil {
			args = def.ACP.Sealed.Args
		}
		return drivers.NewAcpDriver(ctx, drivers.AcpAgent{
			Name:         def.Name,
			Args:         args,
			HttpMcp:      def.ACP.HttpMcp,
			LoginCommand: def.LoginCommand,
		})
	}
}

type runOnceSink struct {
	mu      sync.Mutex
	blocks  map[string]string
	lastKey string
	usage   *types.NativeUsage
	onText  func(string)
}

func (k *runOnceSink) lastText() string {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.lastKey == "" {
		return ""
	}
	return k.blocks[k.lastKey]
}

func (k *runOnceSink) Text(key, delta string) {
	k.mu.Lock()
	next := k.blocks[key] + delta
	k.blocks[key] = next
	if next != "" {
		k.lastKey = key
	}
	cb := k.onText
	k.mu.Unlock()
	if next != "" && cb != nil {
		cb(next)
	}
}

func (k *runOnceSink) TextDone(key string, text *string) {
	if text == nil {
		return
	}
	k.mu.Lock()
	k.blocks[key] = *text
	k.lastKey = key
	cb := k.onText
	k.mu.Unlock()
	if cb != nil {
		cb(*text)
	}
}

func (k *runOnceSink) Thinking(_, _ string)                                    {}
func (k *runOnceSink) ThinkingDone(_ string, _ *string)                        {}
func (k *runOnceSink) ToolCall(_, _ string, _ map[string]any)                  {}
func (k *runOnceSink) ToolStarted(_ string)                                    {}
func (k *runOnceSink) ToolUpdate(_ string, _ types.NativeToolResult)           {}
func (k *runOnceSink) ToolResult(_ string, _ types.NativeToolResult, _ bool)   {}
func (k *runOnceSink) Usage(_ types.NativeUsage, _, _ int)                     {}
func (k *runOnceSink) NativeSession(_ string)                                  {}
func (k *runOnceSink) Spent(u types.NativeUsage) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.usage == nil {
		k.usage = &types.NativeUsage{}
	}
	k.usage.Input += u.Input
	k.usage.Output += u.Output
	k.usage.CacheRead += u.CacheRead
	k.usage.CacheWrite += u.CacheWrite
}
func (k *runOnceSink) RequestApproval(_ context.Context, _ types.ApprovalRequestDetails, _ string) (types.ApprovalDecision, error) {
	return types.DecisionDeny, nil
}
