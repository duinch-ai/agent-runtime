package service

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/duinch-ai/agent-runtime/pkg/bridge"
	"github.com/duinch-ai/agent-runtime/pkg/discovery"
	"github.com/duinch-ai/agent-runtime/pkg/drivers"
	"github.com/duinch-ai/agent-runtime/pkg/process"
	"github.com/duinch-ai/agent-runtime/pkg/session"
	"github.com/duinch-ai/agent-runtime/pkg/types"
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

const modelsCacheTTL = 24 * time.Hour

type cachedLimits struct {
	limits  []types.AgentUsageLimit
	checked time.Time
}

type cachedModels struct {
	Models    []types.AgentModel `json:"models"`
	CheckedAt time.Time          `json:"checkedAt"`
}

// AgentRuntimeService is the main entry point for managing local coding-agent CLIs.
type AgentRuntimeService struct {
	Host              types.ResolvedHostConfig
	Settings          *discovery.AgentRuntimeSettingsStore
	Profiles          *discovery.AgentProfileStore
	root              string
	modelsCachePath   string
	externalBridgeURL func() string

	mu           sync.Mutex
	bridgeServer *bridge.LoopbackMcpBridgeServer
	bridges      map[string]registeredBridge
	modelsCache  map[types.AgentRuntimeID]cachedModels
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
		Profiles:          discovery.NewAgentProfileStore(resolved.DataDirectory),
		root:              filepath.Join(resolved.DataDirectory, "agent-runtimes"),
		modelsCachePath:   filepath.Join(resolved.DataDirectory, "models-cache.json"),
		externalBridgeURL: externalBridgeURL,
		bridges:           make(map[string]registeredBridge),
		modelsCache:       make(map[types.AgentRuntimeID]cachedModels),
		limitsCache:       make(map[types.AgentRuntimeID]cachedLimits),
		authCache:         make(map[types.AgentRuntimeID]types.AgentRuntimeAuthStatus),
	}
}

func (s *AgentRuntimeService) Init() error {
	if err := s.Settings.Load(); err != nil {
		return err
	}
	if err := s.Profiles.Load(); err != nil {
		return err
	}
	s.loadModelsCache()
	if s.shouldAutoScanHost() {
		s.Profiles.AutoScanAll()
	}
	_ = s.Profiles.SortAllOptimal()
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
	prevActiveID := s.Profiles.ActiveProfileID(id)
	if s.shouldAutoScanHost() {
		s.Profiles.AutoScanAndLink(id)
	}
	activeProf := s.Profiles.ActiveProfile(id)
	activeProfID := ""
	activeProfLabel := ""
	if activeProf != nil {
		activeProfID = activeProf.ID
		activeProfLabel = activeProf.Label
	} else {
		activeProfLabel = s.Profiles.SystemLabel(id)
	}
	if activeProfID != prevActiveID {
		s.invalidateRuntimeCaches(id)
	}
	status := types.AgentRuntimeStatus{
		ID:                   id,
		Name:                 def.Name,
		Enabled:              settings.Enabled,
		PermissionMode:       settings.PermissionMode,
		ActiveProfileID:      activeProfID,
		ActiveProfileLabel:   activeProfLabel,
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
	var agyLimits []types.AgentUsageLimit
	var agyProbed bool
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		version, _ = discovery.ProbeVersion(probeCtx, bin.Path, id, env)
	}()
	go func() {
		defer wg.Done()
		if id == types.RuntimeAntigravity {
			s.mu.Lock()
			cachedAuth, hasAuth := s.authCache[id]
			cachedLim, hasLim := s.limitsCache[id]
			s.mu.Unlock()
			if !recheck && hasAuth && hasLim {
				billing := types.BillingUnknown
				if cachedAuth == types.AuthSignedIn {
					billing = types.BillingSubscription
				}
				auth = types.AgentRuntimeAuth{Status: cachedAuth, Billing: billing}
				agyLimits = cachedLim.limits
				agyProbed = true
				return
			}
			auth, agyLimits = discovery.ProbeAntigravityUsage(probeCtx, bin.Path, env)
			agyProbed = true
			s.mu.Lock()
			if auth.Status != types.AuthUnknown {
				s.authCache[id] = auth.Status
			}
			s.limitsCache[id] = cachedLimits{limits: agyLimits, checked: time.Now()}
			s.mu.Unlock()
			return
		}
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
	if id == types.RuntimeAntigravity && auth.Account == "" {
		if hc := discovery.HostCredentialInfo(id, s.Profiles.HomeDir); hc.Account != "" {
			auth.Account = hc.Account
		}
	}
	s.Profiles.SyncAuth(id, activeProfID, auth)
	if auth.Status == types.AuthSignedOut {
		loginCmd := discovery.ProfileLoginCommand(id, activeProf)
		if loginCmd == "" {
			loginCmd = def.LoginCommand
		}
		status.Diagnostics = append(status.Diagnostics, types.AgentRuntimeDiagnostic{
			Code:    types.DiagSignedOut,
			Message: def.Name + " is not signed in",
			Command: loginCmd,
		})
	}

	status.Installed = true
	status.BinaryPath = bin.Path
	status.BinarySource = bin.Source
	status.Version = version
	status.Auth = auth
	if agyProbed {
		status.Limits = agyLimits
	} else {
		status.Limits = s.getLimits(probeCtx, id, bin.Path, auth, env, recheck)
	}
	if len(status.Limits) > 0 {
		s.Profiles.SyncLimits(id, activeProfID, status.Limits)
	}
	status.CheckedAt = time.Now().UTC().Format(time.RFC3339)
	return status, nil
}

// ProbeAllProfileLimits refreshes usage limits for every signed-in profile of a runtime
// without mutating the host symlink or active selection. Intended for on-demand refresh.
func (s *AgentRuntimeService) ProbeAllProfileLimits(ctx context.Context, id types.AgentRuntimeID) {
	if id != types.RuntimeClaudeCode && id != types.RuntimeCodex && id != types.RuntimeAntigravity {
		return
	}
	settings := s.Settings.Get(id)
	bin, err := discovery.ResolveBinary(id, settings.BinaryPath, false)
	if err != nil || bin == nil {
		return
	}

	profiles := s.Profiles.List(id)
	probeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	// Antigravity reads credentials from the single active host keychain slot;
	// only probe the currently active profile so inactive profiles keep their own last-known limits.
	if id == types.RuntimeAntigravity {
		activeID := s.Profiles.ActiveProfileID(id)
		if activeID == "" {
			activeID = types.SystemDefaultProfileID
		}
		env := s.buildEnv(id, bin.Path)
		s.probeSingleProfileLimits(probeCtx, id, bin.Path, activeID, s.Profiles.ActiveProfile(id), env)

		// For any signed-in Antigravity profile that has a vault snapshot but no cached limits yet,
		// probe it once sequentially and immediately restore the active profile's keychain.
		activeProf := s.Profiles.ActiveProfile(id)
		var missing []types.AgentLoginProfile
		for _, p := range profiles {
			if p.ID != activeID && p.HasSnapshot && p.SnapshotDir != "" && len(p.Limits) == 0 {
				missing = append(missing, p)
			}
		}
		if len(missing) > 0 && activeProf != nil && activeProf.HasSnapshot && activeProf.SnapshotDir != "" {
			for _, p := range missing {
				if err := discovery.LinkProfileToHost(id, p.SnapshotDir, s.Profiles.HomeDir); err == nil {
					pEnv := s.buildEnv(id, bin.Path)
					mCtx, mCancel := context.WithTimeout(ctx, discovery.ProbeTimeout)
					s.probeSingleProfileLimits(mCtx, id, bin.Path, p.ID, &p, pEnv)
					mCancel()
				}
			}
			_ = discovery.LinkProfileToHost(id, activeProf.SnapshotDir, s.Profiles.HomeDir)
		}

		if s.Profiles.SmartSortEnabled(id) {
			_ = s.Profiles.SortOptimal(id)
		}
		return
	}

	var wg sync.WaitGroup

	// Probe System Default when it is not vault-symlinked (e.g. Antigravity) or when no custom profiles exist.
	if !discovery.SupportsHostVault(id) || len(profiles) == 0 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			env := s.buildEnvWithProfile(id, bin.Path, nil)
			s.probeSingleProfileLimits(probeCtx, id, bin.Path, types.SystemDefaultProfileID, nil, env)
		}()
	}

	for _, p := range profiles {
		prof := p
		if prof.AuthStatus == types.AuthSignedOut && !prof.HasSnapshot {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			env := s.buildEnvWithProfile(id, bin.Path, &prof)
			if discovery.SupportsHostVault(id) && prof.HasSnapshot && prof.SnapshotDir != "" {
				switch id {
				case types.RuntimeClaudeCode:
					env["CLAUDE_CONFIG_DIR"] = prof.SnapshotDir
				case types.RuntimeCodex:
					env["CODEX_HOME"] = prof.SnapshotDir
				}
			}
			s.probeSingleProfileLimits(probeCtx, id, bin.Path, prof.ID, &prof, env)
		}()
	}
	wg.Wait()
	if s.Profiles.SmartSortEnabled(id) {
		_ = s.Profiles.SortOptimal(id)
	}
}

func (s *AgentRuntimeService) probeSingleProfileLimits(
	ctx context.Context,
	id types.AgentRuntimeID,
	binaryPath string,
	profileID string,
	prof *types.AgentLoginProfile,
	env map[string]string,
) {
	if id == types.RuntimeAntigravity {
		auth, limits := discovery.ProbeAntigravityUsage(ctx, binaryPath, env)
		if auth.Status != types.AuthUnknown {
			s.Profiles.SyncAuth(id, profileID, auth)
		}
		if len(limits) > 0 {
			s.Profiles.SyncLimits(id, profileID, limits)
		}
		return
	}

	dir := os.TempDir()
	if folder, err := discovery.CreatePrivateFolder(filepath.Join(s.root, "probes"), string(id)+"-prof-limits"); err == nil {
		dir = folder.Path
		defer func() { _ = folder.Remove() }()
	}
	billing := types.BillingSubscription
	if prof != nil && prof.Billing != "" && prof.Billing != types.BillingUnknown {
		billing = prof.Billing
	}
	limits := discovery.ProbeLimits(ctx, binaryPath, id, types.AgentRuntimeAuth{
		Status:  types.AuthSignedIn,
		Billing: billing,
	}, env, dir, s.Host)
	if len(limits) > 0 {
		s.Profiles.SyncLimits(id, profileID, limits)
	}
}

func (s *AgentRuntimeService) getLimits(
	ctx context.Context,
	id types.AgentRuntimeID,
	binaryPath string,
	auth types.AgentRuntimeAuth,
	env map[string]string,
	recheck bool,
) []types.AgentUsageLimit {
	if id != types.RuntimeClaudeCode && id != types.RuntimeCodex && id != types.RuntimeAntigravity {
		return nil
	}
	// On-demand usage polling only: return cached limits unless an explicit recheck/refresh is requested
	// or no limits have been fetched yet for this session.
	s.mu.Lock()
	if !recheck {
		if entry, ok := s.limitsCache[id]; ok {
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
		if !recheck && ok && len(cached.Models) > 0 && time.Since(cached.CheckedAt) < modelsCacheTTL {
			all = append(all, cached.Models...)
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
		s.modelsCache[id] = cachedModels{
			Models:    probed.Models,
			CheckedAt: time.Now().UTC(),
		}
		s.saveModelsCacheLocked()
		var inferredAuth types.AgentRuntimeAuthStatus
		if probed.SignedOut {
			s.authCache[id] = types.AuthSignedOut
			inferredAuth = types.AuthSignedOut
		} else if len(probed.Models) > 0 {
			s.authCache[id] = types.AuthSignedIn
			inferredAuth = types.AuthSignedIn
		}
		s.mu.Unlock()
		if inferredAuth != "" {
			s.Profiles.SyncAuth(id, s.Profiles.ActiveProfileID(id), types.AgentRuntimeAuth{Status: inferredAuth})
		}
		all = append(all, probed.Models...)
	}
	return all, nil
}

func (s *AgentRuntimeService) loadModelsCache() {
	if s.modelsCachePath == "" {
		return
	}
	raw, err := os.ReadFile(s.modelsCachePath)
	if err != nil {
		return
	}
	var disk map[types.AgentRuntimeID]cachedModels
	if err := json.Unmarshal(raw, &disk); err != nil {
		return
	}
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, entry := range disk {
		if len(entry.Models) > 0 && now.Sub(entry.CheckedAt) < modelsCacheTTL {
			s.modelsCache[id] = entry
		}
	}
}

func (s *AgentRuntimeService) saveModelsCacheLocked() {
	if s.modelsCachePath == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(s.modelsCachePath), 0o755)
	raw, err := json.MarshalIndent(s.modelsCache, "", "  ")
	if err != nil {
		return
	}
	tmp := s.modelsCachePath + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o600); err == nil {
		_ = os.Rename(tmp, s.modelsCachePath)
	}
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

func (s *AgentRuntimeService) ListProfiles(rt types.AgentRuntimeID) []types.AgentLoginProfile {
	return s.Profiles.List(rt)
}

func (s *AgentRuntimeService) CaptureProfile(ctx context.Context, rt types.AgentRuntimeID, req types.CaptureLoginProfileRequest) (types.AgentLoginProfile, bool, error) {
	prof, created, err := s.Profiles.CaptureCurrent(rt, req)
	if err != nil {
		return types.AgentLoginProfile{}, false, err
	}
	if req.Activate {
		s.invalidateRuntimeCaches(rt)
	}
	return prof, created, nil
}

func (s *AgentRuntimeService) CreateProfile(ctx context.Context, rt types.AgentRuntimeID, req types.CreateLoginProfileRequest) (types.AgentLoginProfile, error) {
	prof, err := s.Profiles.Create(rt, req)
	if err != nil {
		return types.AgentLoginProfile{}, err
	}
	if req.Activate {
		s.invalidateRuntimeCaches(rt)
	}
	return prof, nil
}

func (s *AgentRuntimeService) UpdateProfile(rt types.AgentRuntimeID, profileID string, req types.UpdateLoginProfileRequest) (types.AgentLoginProfile, error) {
	prof, err := s.Profiles.Update(rt, profileID, req)
	if err != nil {
		return types.AgentLoginProfile{}, err
	}
	if s.Profiles.ActiveProfileID(rt) == profileID {
		s.invalidateRuntimeCaches(rt)
	}
	return prof, nil
}

func (s *AgentRuntimeService) SwitchProfile(ctx context.Context, rt types.AgentRuntimeID, profileID string) (types.AgentRuntimeStatus, error) {
	if _, err := s.Profiles.Switch(rt, profileID); err != nil {
		return types.AgentRuntimeStatus{}, err
	}
	s.invalidateRuntimeCaches(rt)
	return s.Status(ctx, rt, true)
}

func (s *AgentRuntimeService) SetAutoSwitch(ctx context.Context, rt types.AgentRuntimeID, enabled bool) (*types.AgentLoginProfile, error) {
	if err := s.Profiles.SetAutoSwitch(rt, enabled); err != nil {
		return nil, err
	}
	if enabled {
		if switched, ok := s.Profiles.MaybeAutoSwitch(rt); ok {
			s.invalidateRuntimeCaches(rt)
			return switched, nil
		}
	}
	return nil, nil
}

func (s *AgentRuntimeService) SetSmartSort(ctx context.Context, rt types.AgentRuntimeID, enabled bool) (*types.AgentLoginProfile, error) {
	if err := s.Profiles.SetSmartSort(rt, enabled); err != nil {
		return nil, err
	}
	if enabled && s.Profiles.AutoSwitchEnabled(rt) {
		if switched, ok := s.Profiles.MaybeAutoSwitch(rt); ok {
			s.invalidateRuntimeCaches(rt)
			return switched, nil
		}
	}
	return nil, nil
}

func (s *AgentRuntimeService) ReorderProfiles(rt types.AgentRuntimeID, orderedIDs []string) error {
	if s.Profiles.SmartSortEnabled(rt) {
		return fmt.Errorf("disable Smart sort before reordering manually")
	}
	return s.Profiles.Reorder(rt, orderedIDs)
}

func (s *AgentRuntimeService) LogoutProfile(ctx context.Context, rt types.AgentRuntimeID, profileID string) (types.AgentRuntimeStatus, error) {
	if err := s.Profiles.Logout(rt, profileID); err != nil {
		return types.AgentRuntimeStatus{}, err
	}
	s.invalidateRuntimeCaches(rt)
	return s.Status(ctx, rt, true)
}

func (s *AgentRuntimeService) PrepareProfileLogin(rt types.AgentRuntimeID, profileID string) error {
	if err := s.Profiles.PrepareLogin(rt, profileID); err != nil {
		return err
	}
	s.invalidateRuntimeCaches(rt)
	return nil
}

func (s *AgentRuntimeService) FinalizeProfileLogin(rt types.AgentRuntimeID, profileID string) {
	s.Profiles.FinalizeLogin(rt, profileID, func() {
		if rt != types.RuntimeAntigravity && rt != types.RuntimeClaudeCode && rt != types.RuntimeCodex {
			return
		}
		settings := s.Settings.Get(rt)
		bin, err := discovery.ResolveBinary(rt, settings.BinaryPath, false)
		if err != nil || bin == nil {
			return
		}
		probeCtx, cancel := context.WithTimeout(context.Background(), discovery.ProbeTimeout)
		defer cancel()
		prof, ok := s.Profiles.Get(rt, profileID)
		var env map[string]string
		if ok {
			env = s.buildEnvWithProfile(rt, bin.Path, &prof)
			if discovery.SupportsHostVault(rt) && prof.HasSnapshot && prof.SnapshotDir != "" {
				switch rt {
				case types.RuntimeClaudeCode:
					env["CLAUDE_CONFIG_DIR"] = prof.SnapshotDir
				case types.RuntimeCodex:
					env["CODEX_HOME"] = prof.SnapshotDir
				}
			}
		} else {
			env = s.buildEnv(rt, bin.Path)
		}
		s.probeSingleProfileLimits(probeCtx, rt, bin.Path, profileID, &prof, env)
	})
	s.invalidateRuntimeCaches(rt)
}

func (s *AgentRuntimeService) shouldAutoScanHost() bool {
	if s.Profiles.HomeDir != "" {
		return true
	}
	tmpDir := filepath.Clean(os.TempDir())
	dataDir := filepath.Clean(s.Host.DataDirectory)
	if rel, err := filepath.Rel(tmpDir, dataDir); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	return true
}

func (s *AgentRuntimeService) DeleteProfile(ctx context.Context, rt types.AgentRuntimeID, profileID string) (types.AgentRuntimeStatus, error) {
	wasActive := s.Profiles.ActiveProfileID(rt) == profileID
	if err := s.Profiles.Delete(rt, profileID); err != nil {
		return types.AgentRuntimeStatus{}, err
	}
	if wasActive {
		s.invalidateRuntimeCaches(rt)
	}
	return s.Status(ctx, rt, wasActive)
}

func (s *AgentRuntimeService) LoginHistory(rt types.AgentRuntimeID, limit int) []types.AgentLoginHistoryEntry {
	return s.Profiles.History(rt, limit)
}

func (s *AgentRuntimeService) ClearLoginHistory(rt types.AgentRuntimeID) error {
	return s.Profiles.ClearHistory(rt)
}

func (s *AgentRuntimeService) ProfileLoginCommand(rt types.AgentRuntimeID, profileID string) string {
	if profileID == "" || profileID == types.SystemDefaultProfileID {
		return discovery.ProfileLoginCommand(rt, nil)
	}
	if prof, ok := s.Profiles.Get(rt, profileID); ok {
		return discovery.ProfileLoginCommand(rt, &prof)
	}
	return discovery.ProfileLoginCommand(rt, nil)
}

func (s *AgentRuntimeService) BuildProfileEnv(rt types.AgentRuntimeID, binaryPath, profileID string) (map[string]string, error) {
	var prof *types.AgentLoginProfile
	if profileID != "" && profileID != types.SystemDefaultProfileID {
		p, ok := s.Profiles.Get(rt, profileID)
		if !ok {
			return nil, fmt.Errorf("profile not found: %s", profileID)
		}
		prof = &p
	}
	return s.buildEnvWithProfile(rt, binaryPath, prof), nil
}

func (s *AgentRuntimeService) invalidateRuntimeCaches(rt types.AgentRuntimeID) {
	s.mu.Lock()
	delete(s.modelsCache, rt)
	s.saveModelsCacheLocked()
	delete(s.limitsCache, rt)
	delete(s.authCache, rt)
	s.mu.Unlock()
}

func (s *AgentRuntimeService) buildEnv(id types.AgentRuntimeID, binaryPath string) map[string]string {
	return s.buildEnvWithProfile(id, binaryPath, s.Profiles.ActiveProfile(id))
}

func (s *AgentRuntimeService) buildEnvWithProfile(id types.AgentRuntimeID, binaryPath string, profile *types.AgentLoginProfile) map[string]string {
	extra := map[string]string{}
	if id == types.RuntimeClaudeCode {
		extra["CLAUDE_CODE_ENTRYPOINT"] = s.Host.AppID
		extra["CLAUDE_CODE_DISABLE_ARTIFACT"] = "1"
	}
	for k, v := range discovery.ProfileEnv(id, profile) {
		extra[k] = v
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
