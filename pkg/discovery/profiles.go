package discovery

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/duinch-ai/agent-runtime/pkg/types"
)

const maxLoginHistoryEntries = 200

type profilesFile struct {
	Version        int                                  `json:"version"`
	ActiveProfiles map[types.AgentRuntimeID]string      `json:"activeProfiles,omitempty"`
	AutoSwitch     map[types.AgentRuntimeID]bool        `json:"autoSwitch,omitempty"`
	SmartSort      map[types.AgentRuntimeID]bool        `json:"smartSort,omitempty"`
	Profiles       []types.AgentLoginProfile            `json:"profiles,omitempty"`
	SystemAuth     map[types.AgentRuntimeID]systemState `json:"systemAuth,omitempty"`
	History        []types.AgentLoginHistoryEntry       `json:"history,omitempty"`
}

type systemState struct {
	Label           string                       `json:"label,omitempty"`
	AuthStatus      types.AgentRuntimeAuthStatus `json:"authStatus,omitempty"`
	Account         string                       `json:"account,omitempty"`
	Billing         types.AgentRuntimeBilling    `json:"billing,omitempty"`
	LastLoginAt     string                       `json:"lastLoginAt,omitempty"`
	LastUsedAt      string                       `json:"lastUsedAt,omitempty"`
	Limits          []types.AgentUsageLimit      `json:"limits,omitempty"`
	LimitsCheckedAt string                       `json:"limitsCheckedAt,omitempty"`
}

type pendingLoginState struct {
	count               int
	profileID           string
	preLoginActiveID    string
	preLoginOwnerID     string
	preLoginBackupDir   string
	preLoginFingerprint string
}

// AgentProfileStore manages saved multi-account login profiles and login history per runtime.
type AgentProfileStore struct {
	dataDir  string
	filePath string
	HomeDir  string // Optional override for testing host credential vault without touching real $HOME

	mu             sync.Mutex
	activeProfiles map[types.AgentRuntimeID]string
	autoSwitch     map[types.AgentRuntimeID]bool
	smartSort      map[types.AgentRuntimeID]bool
	profiles       []types.AgentLoginProfile
	systemAuth     map[types.AgentRuntimeID]systemState
	history        []types.AgentLoginHistoryEntry
	pendingLogins  map[types.AgentRuntimeID]*pendingLoginState
}

func NewAgentProfileStore(dataDirectory string) *AgentProfileStore {
	return &AgentProfileStore{
		dataDir:        dataDirectory,
		filePath:       filepath.Join(dataDirectory, "agent-profiles.json"),
		activeProfiles: make(map[types.AgentRuntimeID]string),
		autoSwitch:     make(map[types.AgentRuntimeID]bool),
		smartSort:      make(map[types.AgentRuntimeID]bool),
		systemAuth:     make(map[types.AgentRuntimeID]systemState),
		pendingLogins:  make(map[types.AgentRuntimeID]*pendingLoginState),
	}
}

func (s *AgentProfileStore) Load() error {
	raw, err := os.ReadFile(s.filePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	var parsed profilesFile
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.activeProfiles = make(map[types.AgentRuntimeID]string)
	s.autoSwitch = make(map[types.AgentRuntimeID]bool)
	s.smartSort = make(map[types.AgentRuntimeID]bool)
	s.systemAuth = make(map[types.AgentRuntimeID]systemState)
	s.profiles = nil
	s.history = nil

	validByRT := make(map[types.AgentRuntimeID]map[string]bool)
	for _, p := range parsed.Profiles {
		if !types.IsAgentRuntimeID(p.Runtime) || p.ID == "" || p.ID == types.SystemDefaultProfileID {
			continue
		}
		if p.ConfigDir == "" {
			p.ConfigDir = s.profileDir(p.Runtime, p.ID)
		}
		// Legacy data stored the login email as the label; keep email in Account and drop the duplicate label.
		if p.Account != "" && strings.EqualFold(strings.TrimSpace(p.Label), p.Account) {
			p.Label = ""
		}
		// Antigravity accounts only exist as independent accounts when they own a vault copy of the keychain
		// credentials. Without one, any stored limits were copied from whichever account was active at the time.
		if p.Runtime == types.RuntimeAntigravity && !p.HasSnapshot {
			p.Limits = nil
			p.LimitsCheckedAt = ""
			p.AuthStatus = types.AuthSignedOut
			p.Linked = false
		}
		// Drop orphaned empty profiles left behind by failed or cancelled add-account flows.
		if p.Account == "" && strings.TrimSpace(p.Label) == "" && !p.HasSnapshot && p.AuthStatus != types.AuthSignedIn {
			for _, dir := range []string{p.ConfigDir, p.SnapshotDir} {
				if dir != "" && isSubpath(s.dataDir, dir) {
					_ = os.RemoveAll(dir)
				}
			}
			continue
		}
		s.profiles = append(s.profiles, p)
		if validByRT[p.Runtime] == nil {
			validByRT[p.Runtime] = make(map[string]bool)
		}
		validByRT[p.Runtime][p.ID] = true
	}
	for rt, id := range parsed.ActiveProfiles {
		if validByRT[rt][id] {
			s.activeProfiles[rt] = id
		}
	}
	for rt, enabled := range parsed.AutoSwitch {
		if types.IsAgentRuntimeID(rt) && enabled {
			s.autoSwitch[rt] = true
		}
	}
	for rt, enabled := range parsed.SmartSort {
		if types.IsAgentRuntimeID(rt) && enabled {
			s.smartSort[rt] = true
		}
	}
	for rt, st := range parsed.SystemAuth {
		if types.IsAgentRuntimeID(rt) {
			s.systemAuth[rt] = st
		}
	}
	if len(parsed.History) > maxLoginHistoryEntries {
		parsed.History = parsed.History[:maxLoginHistoryEntries]
	}
	s.history = append(s.history, parsed.History...)
	return nil
}

func (s *AgentProfileStore) profileDir(rt types.AgentRuntimeID, id string) string {
	return filepath.Join(s.dataDir, "profiles", string(rt), id)
}

func (s *AgentProfileStore) ActiveProfileID(rt types.AgentRuntimeID) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.activeProfiles[rt]
}

// ActiveProfile returns the active custom profile for rt, or nil when System Default is active.
func (s *AgentProfileStore) ActiveProfile(rt types.AgentRuntimeID) *types.AgentLoginProfile {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := s.activeProfiles[rt]
	if id == "" {
		return nil
	}
	for i := range s.profiles {
		if s.profiles[i].Runtime == rt && s.profiles[i].ID == id {
			cp := cloneProfile(s.profiles[i])
			cp.Active = true
			return &cp
		}
	}
	return nil
}

func (s *AgentProfileStore) Get(rt types.AgentRuntimeID, profileID string) (types.AgentLoginProfile, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	activeID := s.activeProfiles[rt]
	for i := range s.profiles {
		if s.profiles[i].Runtime == rt && s.profiles[i].ID == profileID {
			cp := cloneProfile(s.profiles[i])
			cp.Active = activeID == cp.ID
			return cp, true
		}
	}
	return types.AgentLoginProfile{}, false
}

// List returns all custom profiles for rt (with Active and LoginCommand populated, and Env stripped for safety).
func (s *AgentProfileStore) List(rt types.AgentRuntimeID) []types.AgentLoginProfile {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.smartSort[rt] {
		s.sortProfilesOptimalLocked(rt)
	}
	activeID := s.activeProfiles[rt]
	out := make([]types.AgentLoginProfile, 0)
	for i := range s.profiles {
		if s.profiles[i].Runtime != rt {
			continue
		}
		cp := SanitizedProfile(s.profiles[i])
		cp.Active = activeID == cp.ID
		cp.LoginCommand = ProfileLoginCommand(rt, &s.profiles[i])
		out = append(out, cp)
	}
	return out
}

func (s *AgentProfileStore) Count(rt types.AgentRuntimeID) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for i := range s.profiles {
		if s.profiles[i].Runtime == rt {
			n++
		}
	}
	return n
}

func (s *AgentProfileStore) Create(rt types.AgentRuntimeID, req types.CreateLoginProfileRequest) (types.AgentLoginProfile, error) {
	if !types.IsAgentRuntimeID(rt) {
		return types.AgentLoginProfile{}, fmt.Errorf("invalid runtime id: %s", rt)
	}
	label := strings.TrimSpace(req.Label)
	idSeed := label
	if idSeed == "" {
		idSeed = "account"
	}
	id := makeProfileID(idSeed)
	dir := s.profileDir(rt, id)
	if err := ensureProfileDirs(rt, dir); err != nil {
		return types.AgentLoginProfile{}, err
	}

	now := time.Now().UTC().Format(time.RFC3339)
	p := types.AgentLoginProfile{
		ID:         id,
		Runtime:    rt,
		Label:      label,
		AuthStatus: types.AuthUnknown,
		Billing:    types.BillingUnknown,
		ConfigDir:  dir,
		Env:        cleanEnvMap(req.Env),
		CreatedAt:  now,
	}

	historyName := label
	if historyName == "" {
		historyName = "New account"
	}

	s.mu.Lock()
	if req.Activate {
		p.LastUsedAt = now
		s.activeProfiles[rt] = id
	}
	s.profiles = append([]types.AgentLoginProfile{p}, s.profiles...)
	s.appendHistoryLocked(types.AgentLoginHistoryEntry{
		ID:          randomHex(8),
		Runtime:     rt,
		ProfileID:   id,
		ProfileName: historyName,
		Event:       types.LoginEventProfileCreated,
		Timestamp:   now,
	})
	if req.Activate {
		s.appendHistoryLocked(types.AgentLoginHistoryEntry{
			ID:          randomHex(8),
			Runtime:     rt,
			ProfileID:   id,
			ProfileName: historyName,
			Event:       types.LoginEventProfileSwitched,
			Timestamp:   now,
		})
	}
	snapshot := s.snapshotLocked()
	s.mu.Unlock()

	if err := s.persist(snapshot); err != nil {
		return types.AgentLoginProfile{}, err
	}

	out := SanitizedProfile(p)
	out.Active = req.Activate
	out.LoginCommand = ProfileLoginCommand(rt, &p)
	return out, nil
}

func (s *AgentProfileStore) SystemLabel(rt types.AgentRuntimeID) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.systemAuth[rt].Label
}

func (s *AgentProfileStore) Update(rt types.AgentRuntimeID, profileID string, req types.UpdateLoginProfileRequest) (types.AgentLoginProfile, error) {
	if profileID == "" || profileID == types.SystemDefaultProfileID {
		s.mu.Lock()
		st := s.systemAuth[rt]
		if req.Label != nil {
			st.Label = strings.TrimSpace(*req.Label)
		}
		s.systemAuth[rt] = st
		active := s.activeProfiles[rt] == ""
		snapshot := s.snapshotLocked()
		s.mu.Unlock()
		if err := s.persist(snapshot); err != nil {
			return types.AgentLoginProfile{}, err
		}
		label := st.Label
		if label == "" {
			label = "System Default"
		}
		return types.AgentLoginProfile{
			ID:         types.SystemDefaultProfileID,
			Runtime:    rt,
			Label:      label,
			Account:    st.Account,
			Billing:    st.Billing,
			AuthStatus: st.AuthStatus,
			Active:     active,
		}, nil
	}

	s.mu.Lock()
	idx := -1
	for i := range s.profiles {
		if s.profiles[i].Runtime == rt && s.profiles[i].ID == profileID {
			idx = i
			break
		}
	}
	if idx < 0 {
		s.mu.Unlock()
		return types.AgentLoginProfile{}, fmt.Errorf("profile not found: %s", profileID)
	}
	if req.Label != nil {
		label := strings.TrimSpace(*req.Label)
		if label == "" && s.profiles[idx].Account == "" {
			s.mu.Unlock()
			return types.AgentLoginProfile{}, errors.New("profile label cannot be empty")
		}
		s.profiles[idx].Label = label
	}
	if req.Env != nil {
		s.profiles[idx].Env = cleanEnvMap(req.Env)
	}
	updated := cloneProfile(s.profiles[idx])
	active := s.activeProfiles[rt] == updated.ID
	snapshot := s.snapshotLocked()
	s.mu.Unlock()

	if err := s.persist(snapshot); err != nil {
		return types.AgentLoginProfile{}, err
	}
	out := SanitizedProfile(updated)
	out.Active = active
	out.LoginCommand = ProfileLoginCommand(rt, &updated)
	return out, nil
}

func (s *AgentProfileStore) snapshotDir(rt types.AgentRuntimeID, id string) string {
	return filepath.Join(s.dataDir, "profiles", string(rt), id, "snapshot")
}

// CaptureCurrent snapshots the host/main-app credentials for rt into a saved profile.
// If a profile with the same fingerprint or account email already exists, its snapshot is updated in place.
func (s *AgentProfileStore) CaptureCurrent(rt types.AgentRuntimeID, req types.CaptureLoginProfileRequest) (types.AgentLoginProfile, bool, error) {
	if !types.IsAgentRuntimeID(rt) {
		return types.AgentLoginProfile{}, false, fmt.Errorf("invalid runtime id: %s", rt)
	}
	if !SupportsHostVault(rt) {
		return types.AgentLoginProfile{}, false, fmt.Errorf("capturing host login is not supported for %s", rt)
	}

	info := HostCredentialInfo(rt, s.HomeDir)
	if !info.Captured {
		return types.AgentLoginProfile{}, false, fmt.Errorf("no active %s login found on this computer to save", rt)
	}

	now := time.Now().UTC().Format(time.RFC3339)

	s.mu.Lock()
	matchIdx := -1
	for i := range s.profiles {
		if s.profiles[i].Runtime != rt {
			continue
		}
		if (info.Fingerprint != "" && s.profiles[i].Fingerprint == info.Fingerprint) ||
			(info.Account != "" && (strings.EqualFold(s.profiles[i].Account, info.Account) || strings.EqualFold(s.profiles[i].Label, info.Account))) {
			matchIdx = i
			break
		}
	}

	var targetID, targetConfigDir, targetSnapDir string
	created := matchIdx < 0
	if !created {
		targetID = s.profiles[matchIdx].ID
		targetConfigDir = s.profiles[matchIdx].ConfigDir
		targetSnapDir = s.profiles[matchIdx].SnapshotDir
		if targetSnapDir == "" {
			targetSnapDir = s.snapshotDir(rt, targetID)
		}
	} else {
		label := strings.TrimSpace(req.Label)
		if label == "" {
			if info.Account != "" {
				label = info.Account
			} else {
				count := 0
				for i := range s.profiles {
					if s.profiles[i].Runtime == rt {
						count++
					}
				}
				label = fmt.Sprintf("Account %d", count+1)
			}
		}
		targetID = makeProfileID(label)
		targetConfigDir = s.profileDir(rt, targetID)
		targetSnapDir = s.snapshotDir(rt, targetID)
	}
	s.mu.Unlock()

	if err := ensureProfileDirs(rt, targetConfigDir); err != nil {
		return types.AgentLoginProfile{}, false, err
	}
	res, err := CaptureHostCredentials(rt, targetSnapDir, s.HomeDir)
	if err != nil {
		return types.AgentLoginProfile{}, false, err
	}
	linked := false
	if req.Activate {
		if err := LinkProfileToHost(rt, targetSnapDir, s.HomeDir); err == nil {
			linked = true
		}
	}

	s.mu.Lock()
	var saved types.AgentLoginProfile
	if !created && matchIdx < len(s.profiles) && s.profiles[matchIdx].ID == targetID {
		p := &s.profiles[matchIdx]
		if lbl := strings.TrimSpace(req.Label); lbl != "" {
			p.Label = lbl
		}
		if res.Account != "" {
			p.Account = res.Account
		}
		if res.Billing != "" && res.Billing != types.BillingUnknown {
			p.Billing = res.Billing
		}
		p.AuthStatus = types.AuthSignedIn
		p.SnapshotDir = targetSnapDir
		p.HasSnapshot = true
		p.Fingerprint = res.Fingerprint
		p.LastLoginAt = now
		if req.Activate {
			p.LastUsedAt = now
			p.Linked = linked
			s.activeProfiles[rt] = p.ID
			for i := range s.profiles {
				if s.profiles[i].Runtime == rt && s.profiles[i].ID != p.ID {
					s.profiles[i].Linked = false
				}
			}
		}
		saved = cloneProfile(*p)
	} else {
		// Label is the user's optional nickname; the login email lives in Account and is never used as a label.
		label := strings.TrimSpace(req.Label)
		if label == "" {
			if res.Account != "" {
				label = ""
			} else {
				count := 0
				for i := range s.profiles {
					if s.profiles[i].Runtime == rt {
						count++
					}
				}
				label = fmt.Sprintf("Account %d", count+1)
			}
		}
		p := types.AgentLoginProfile{
			ID:          targetID,
			Runtime:     rt,
			Label:       label,
			Account:     res.Account,
			Billing:     res.Billing,
			AuthStatus:  types.AuthSignedIn,
			ConfigDir:   targetConfigDir,
			SnapshotDir: targetSnapDir,
			HasSnapshot: true,
			Linked:      linked,
			Fingerprint: res.Fingerprint,
			CreatedAt:   now,
			LastLoginAt: now,
		}
		if req.Activate {
			p.LastUsedAt = now
			s.activeProfiles[rt] = p.ID
			for i := range s.profiles {
				if s.profiles[i].Runtime == rt {
					s.profiles[i].Linked = false
				}
			}
		}
		s.profiles = append(s.profiles, p)
		saved = cloneProfile(p)
		created = true
	}

	s.appendHistoryLocked(types.AgentLoginHistoryEntry{
		ID:          randomHex(8),
		Runtime:     rt,
		ProfileID:   saved.ID,
		ProfileName: ProfileDisplayName(saved),
		Event:       types.LoginEventProfileCaptured,
		AuthStatus:  types.AuthSignedIn,
		Account:     saved.Account,
		Billing:     saved.Billing,
		Timestamp:   now,
	})
	active := s.activeProfiles[rt] == saved.ID
	snapshot := s.snapshotLocked()
	s.mu.Unlock()

	if err := s.persist(snapshot); err != nil {
		return types.AgentLoginProfile{}, created, err
	}
	out := SanitizedProfile(saved)
	out.Active = active
	out.LoginCommand = ProfileLoginCommand(rt, &saved)
	return out, created, nil
}

// AutoScanAll scans host credentials for all vault-supported runtimes in parallel,
// copies them into the vault, replaces host auth files with symlinks, and reconciles host-side sign-outs.
func (s *AgentProfileStore) AutoScanAll() {
	var wg sync.WaitGroup
	for _, rt := range types.BuiltInRuntimeIDs {
		if SupportsHostVault(rt) {
			wg.Add(1)
			go func(id types.AgentRuntimeID) {
				defer wg.Done()
				s.AutoScanAndLink(id)
			}(rt)
		}
	}
	wg.Wait()
}

func (s *AgentProfileStore) isLoginInProgress(rt types.AgentRuntimeID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.pendingLogins[rt]
	return st != nil && st.count > 0
}

// AutoScanAndLink reconciles the host auth file for rt with the vault:
// - First-time scan: copies current host login into vault & replaces host file with a symlink.
// - Main-app sign-out: detects missing/cleared host credentials for a linked active profile and clears vault too (keeping history).
// - Main-app token refresh or new account login: captures updated/new credentials and re-links.
func (s *AgentProfileStore) AutoScanAndLink(rt types.AgentRuntimeID) {
	if !SupportsHostVault(rt) {
		return
	}
	if s.isLoginInProgress(rt) {
		return
	}
	hostInfo := HostCredentialInfo(rt, s.HomeDir)
	if hostInfo.ReadError {
		return
	}
	activeProf := s.ActiveProfile(rt)

	// Case 1: Active profile was linked/saved, but user signed out in the main app (host credentials genuinely gone).
	if !hostInfo.Captured {
		if s.isLoginInProgress(rt) {
			return
		}
		if activeProf != nil && (activeProf.HasSnapshot || activeProf.Linked) {
			_ = s.Logout(rt, activeProf.ID)
		}
		return
	}

	// Case 2: Host has valid credentials. Check if already cleanly linked to the active profile with matching fingerprint.
	if activeProf != nil && activeProf.HasSnapshot && activeProf.SnapshotDir != "" {
		// Keychain-backed runtime (Antigravity): no host file symlink; compare fingerprint / account directly.
		if rt == types.RuntimeAntigravity && s.HomeDir == "" && runtime.GOOS == "darwin" {
			if hostInfo.Fingerprint == activeProf.Fingerprint {
				return
			}
			if hostInfo.Account != "" && strings.EqualFold(hostInfo.Account, activeProf.Account) {
				_, _ = CaptureHostCredentials(rt, activeProf.SnapshotDir, s.HomeDir)
				s.mu.Lock()
				for i := range s.profiles {
					if s.profiles[i].Runtime == rt && s.profiles[i].ID == activeProf.ID {
						s.profiles[i].Fingerprint = hostInfo.Fingerprint
						s.profiles[i].AuthStatus = types.AuthSignedIn
						s.profiles[i].Linked = true
						break
					}
				}
				snapshot := s.snapshotLocked()
				s.mu.Unlock()
				_ = s.persist(snapshot)
				return
			}
			_, _, _ = s.CaptureCurrent(rt, types.CaptureLoginProfileRequest{Activate: true})
			return
		}
		hostPath, _ := HostAuthFilePath(rt, s.HomeDir)
		targetPath := ProfileAuthFilePath(rt, activeProf.SnapshotDir)
		isLinked := IsSymlinkTo(hostPath, targetPath)
		if isLinked && hostInfo.Fingerprint == activeProf.Fingerprint {
			return
		}
		// If symlinked to active profile and token refreshed in place (same account), update guard & fingerprint.
		if isLinked && (hostInfo.Account == "" || strings.EqualFold(hostInfo.Account, activeProf.Account)) {
			_, _ = CaptureHostCredentials(rt, activeProf.SnapshotDir, s.HomeDir)
			s.mu.Lock()
			for i := range s.profiles {
				if s.profiles[i].Runtime == rt && s.profiles[i].ID == activeProf.ID {
					s.profiles[i].Fingerprint = hostInfo.Fingerprint
					if hostInfo.Account != "" {
						s.profiles[i].Account = hostInfo.Account
					}
					s.profiles[i].AuthStatus = types.AuthSignedIn
					s.profiles[i].Linked = true
					break
				}
			}
			snapshot := s.snapshotLocked()
			s.mu.Unlock()
			_ = s.persist(snapshot)
			return
		}
		// If symlinked to active profile but main app wrote a DIFFERENT account in-place through the symlink:
		// capture the new account first, then restore the old active profile's vault file from its guard backup!
		if isLinked {
			prevSnapDir := activeProf.SnapshotDir
			_, _, _ = s.CaptureCurrent(rt, types.CaptureLoginProfileRequest{Activate: true})
			_ = RestoreProfileFromGuard(rt, prevSnapDir)
			return
		}
	}

	// Case 3: First-time scan OR main app replaced symlink with a regular file (token refresh or new account login).
	_, _, _ = s.CaptureCurrent(rt, types.CaptureLoginProfileRequest{
		Activate: true,
	})
}

// Logout signs out a profile, deleting credentials from BOTH the vault and (if active) the host/main app,
// while preserving the profile entry and full login history.
func (s *AgentProfileStore) Logout(rt types.AgentRuntimeID, profileID string) error {
	if !types.IsAgentRuntimeID(rt) {
		return fmt.Errorf("invalid runtime id: %s", rt)
	}
	now := time.Now().UTC().Format(time.RFC3339)

	s.mu.Lock()
	activeID := s.activeProfiles[rt]
	if profileID == "" || profileID == types.SystemDefaultProfileID {
		st := s.systemAuth[rt]
		prevAcc := st.Account
		st.AuthStatus = types.AuthSignedOut
		s.systemAuth[rt] = st
		s.appendHistoryLocked(types.AgentLoginHistoryEntry{
			ID:          randomHex(8),
			Runtime:     rt,
			ProfileID:   types.SystemDefaultProfileID,
			ProfileName: "System Default",
			Event:       types.LoginEventSignedOut,
			AuthStatus:  types.AuthSignedOut,
			Account:     prevAcc,
			Timestamp:   now,
		})
		snapshot := s.snapshotLocked()
		s.mu.Unlock()
		ClearHostAndProfileCredentials(rt, "", activeID == "", s.HomeDir)
		return s.persist(snapshot)
	}

	idx := -1
	for i := range s.profiles {
		if s.profiles[i].Runtime == rt && s.profiles[i].ID == profileID {
			idx = i
			break
		}
	}
	if idx < 0 {
		s.mu.Unlock()
		return fmt.Errorf("profile not found: %s", profileID)
	}

	p := &s.profiles[idx]
	snapDir := p.SnapshotDir
	prevAcc := p.Account
	label := ProfileDisplayName(*p)
	isActive := activeID == p.ID

	p.HasSnapshot = false
	p.Linked = false
	p.Fingerprint = ""
	p.AuthStatus = types.AuthSignedOut
	p.Limits = nil

	s.appendHistoryLocked(types.AgentLoginHistoryEntry{
		ID:          randomHex(8),
		Runtime:     rt,
		ProfileID:   p.ID,
		ProfileName: label,
		Event:       types.LoginEventSignedOut,
		AuthStatus:  types.AuthSignedOut,
		Account:     prevAcc,
		Timestamp:   now,
	})
	snapshot := s.snapshotLocked()
	s.mu.Unlock()

	ClearHostAndProfileCredentials(rt, snapDir, isActive, s.HomeDir)
	return s.persist(snapshot)
}

// PrepareLogin points the host auth symlink to profileID's vault file (after auto-backing up any current login)
// so running the CLI login command stores credentials into this profile while sharing the workspace.
func (s *AgentProfileStore) PrepareLogin(rt types.AgentRuntimeID, profileID string) error {
	if !SupportsHostVault(rt) || profileID == "" || profileID == types.SystemDefaultProfileID {
		return nil
	}
	prof, ok := s.Get(rt, profileID)
	if !ok {
		return fmt.Errorf("profile not found: %s", profileID)
	}
	snapDir := prof.SnapshotDir
	if snapDir == "" {
		snapDir = s.snapshotDir(rt, prof.ID)
	}
	preHost := HostCredentialInfo(rt, s.HomeDir)
	preActiveID := s.ActiveProfileID(rt)
	ownerID, ownerSnapDir := s.autoBackupHostBeforeSwitch(rt, prof.ID, prof.Fingerprint, snapDir)

	s.mu.Lock()
	if s.pendingLogins == nil {
		s.pendingLogins = make(map[types.AgentRuntimeID]*pendingLoginState)
	}
	if cur := s.pendingLogins[rt]; cur != nil && cur.count > 0 {
		cur.count++
		cur.profileID = prof.ID
	} else {
		s.pendingLogins[rt] = &pendingLoginState{
			count:               1,
			profileID:           prof.ID,
			preLoginActiveID:    preActiveID,
			preLoginOwnerID:     ownerID,
			preLoginBackupDir:   ownerSnapDir,
			preLoginFingerprint: preHost.Fingerprint,
		}
	}
	s.mu.Unlock()

	if err := PrepareProfileLoginOnHost(rt, snapDir, s.HomeDir); err != nil {
		s.releasePendingLogin(rt)
		return err
	}
	s.mu.Lock()
	for i := range s.profiles {
		if s.profiles[i].Runtime == rt && s.profiles[i].ID == prof.ID {
			if s.profiles[i].SnapshotDir == "" {
				s.profiles[i].SnapshotDir = snapDir
			}
			break
		}
	}
	snapshot := s.snapshotLocked()
	s.mu.Unlock()
	return s.persist(snapshot)
}

func (s *AgentProfileStore) releasePendingLogin(rt types.AgentRuntimeID) *pendingLoginState {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.pendingLogins[rt]
	if st == nil {
		return nil
	}
	cp := *st
	st.count--
	if st.count <= 0 {
		delete(s.pendingLogins, rt)
	}
	return &cp
}

// FinalizeLogin captures any newly written credentials after CLI login completes and restores the active profile on host.
func (s *AgentProfileStore) FinalizeLogin(rt types.AgentRuntimeID, profileID string, beforeRestore ...func()) {
	s.FinalizeLoginWithStatus(rt, profileID, true, beforeRestore...)
}

// FinalizeLoginWithStatus reconciles credentials after a CLI login attempt finishes (or is canceled/fails).
// When loginOK is false (or when Antigravity OAuth did not write new credentials), it never steals the
// previous host account into profileID, reverts an empty active profile back to the previous owner, and
// preserves/restores the live host credentials so desktop apps stay signed in.
func (s *AgentProfileStore) FinalizeLoginWithStatus(rt types.AgentRuntimeID, profileID string, loginOK bool, beforeRestore ...func()) {
	if !SupportsHostVault(rt) || profileID == "" || profileID == types.SystemDefaultProfileID {
		return
	}
	pending := s.releasePendingLogin(rt)
	prof, ok := s.Get(rt, profileID)
	if !ok {
		return
	}
	snapDir := prof.SnapshotDir
	if snapDir == "" {
		snapDir = s.snapshotDir(rt, prof.ID)
	}

	// Determine whether new credentials were actually written by the login command.
	shouldCapture := loginOK
	if shouldCapture && rt == types.RuntimeAntigravity {
		curHost := HostCredentialInfo(rt, s.HomeDir)
		if !curHost.Captured {
			shouldCapture = false
		} else if pending != nil && pending.preLoginFingerprint != "" && curHost.Fingerprint == pending.preLoginFingerprint && !prof.HasSnapshot {
			// CLI exited without changing the live Antigravity keychain; do not capture the previous account into a brand-new profile.
			shouldCapture = false
		}
	}

	var res VaultCaptureResult
	var err error
	if shouldCapture {
		res, err = CaptureHostCredentials(rt, snapDir, s.HomeDir)
	}
	now := time.Now().UTC().Format(time.RFC3339)

	s.mu.Lock()
	activeID := s.activeProfiles[rt]
	revertedActive := false
	if !shouldCapture || err != nil || !res.Captured {
		// If a brand-new profile was pre-activated before login and login did not complete, revert active pointer.
		if activeID == prof.ID && !prof.HasSnapshot && pending != nil {
			fallbackID := pending.preLoginOwnerID
			if fallbackID == "" && pending.preLoginActiveID != "" && pending.preLoginActiveID != prof.ID {
				fallbackID = pending.preLoginActiveID
			}
			if fallbackID != "" {
				for i := range s.profiles {
					if s.profiles[i].Runtime == rt && s.profiles[i].ID == fallbackID && s.profiles[i].HasSnapshot {
						s.activeProfiles[rt] = fallbackID
						activeID = fallbackID
						revertedActive = true
						break
					}
				}
			}
		}
	}

	var restoreSnapDir string
	if activeID != "" && activeID != prof.ID && activeID != types.SystemDefaultProfileID {
		for i := range s.profiles {
			if s.profiles[i].Runtime == rt && s.profiles[i].ID == activeID && s.profiles[i].HasSnapshot && s.profiles[i].SnapshotDir != "" {
				restoreSnapDir = s.profiles[i].SnapshotDir
				break
			}
		}
	}
	if restoreSnapDir == "" && pending != nil && pending.preLoginBackupDir != "" {
		restoreSnapDir = pending.preLoginBackupDir
	}

	if shouldCapture && err == nil && res.Captured {
		for i := range s.profiles {
			if s.profiles[i].Runtime == rt && s.profiles[i].ID == prof.ID {
				s.profiles[i].SnapshotDir = snapDir
				s.profiles[i].HasSnapshot = true
				s.profiles[i].Linked = activeID == prof.ID
				s.profiles[i].Fingerprint = res.Fingerprint
				s.profiles[i].AuthStatus = types.AuthSignedIn
				s.profiles[i].LastLoginAt = now
				if res.Account != "" {
					s.profiles[i].Account = res.Account
				}
				if res.Billing != "" && res.Billing != types.BillingUnknown {
					s.profiles[i].Billing = res.Billing
				}
				break
			}
		}
	}
	snapshot := s.snapshotLocked()
	s.mu.Unlock()

	if shouldCapture && err == nil && res.Captured {
		for _, fn := range beforeRestore {
			if fn != nil {
				fn()
			}
		}
	}

	if activeID == prof.ID {
		if shouldCapture && err == nil && res.Captured {
			_ = LinkProfileToHost(rt, snapDir, s.HomeDir)
		} else if restoreSnapDir != "" {
			curHost := HostCredentialInfo(rt, s.HomeDir)
			if !curHost.Captured {
				_ = LinkProfileToHost(rt, restoreSnapDir, s.HomeDir)
			}
		}
	} else if restoreSnapDir != "" {
		// Restore the previously active/host credentials (e.g. non-active login or System Default).
		// Only write back if host actually changed or is missing, avoiding unnecessary keychain churn.
		curHost := HostCredentialInfo(rt, s.HomeDir)
		if pending == nil || !curHost.Captured || curHost.Fingerprint != pending.preLoginFingerprint {
			_ = LinkProfileToHost(rt, restoreSnapDir, s.HomeDir)
		}
	}

	if (shouldCapture && err == nil && res.Captured) || revertedActive {
		_ = s.persist(snapshot)
	}
}

func limitsEqual(a, b []types.AgentUsageLimit) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID ||
			a[i].Label != b[i].Label ||
			a[i].UsedPercent != b[i].UsedPercent ||
			a[i].ResetsAt != b[i].ResetsAt ||
			a[i].WindowMinutes != b[i].WindowMinutes {
			return false
		}
	}
	return true
}

func isRecentTimestamp(iso string, window time.Duration) bool {
	if iso == "" {
		return false
	}
	ts, err := time.Parse(time.RFC3339, iso)
	if err != nil {
		return false
	}
	return time.Since(ts) < window
}

// SyncLimits persists the latest probed usage limits (5-hour, weekly token quota) onto a profile or System Default.
func (s *AgentProfileStore) SyncLimits(rt types.AgentRuntimeID, profileID string, limits []types.AgentUsageLimit) {
	if len(limits) == 0 {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	cp := make([]types.AgentUsageLimit, len(limits))
	copy(cp, limits)

	s.mu.Lock()
	if profileID == "" || profileID == types.SystemDefaultProfileID {
		st := s.systemAuth[rt]
		if limitsEqual(st.Limits, cp) && isRecentTimestamp(st.LimitsCheckedAt, 5*time.Minute) {
			s.mu.Unlock()
			return
		}
		st.Limits = cp
		st.LimitsCheckedAt = now
		s.systemAuth[rt] = st
		snapshot := s.snapshotLocked()
		s.mu.Unlock()
		_ = s.persist(snapshot)
		return
	}
	updated := false
	unchanged := false
	for i := range s.profiles {
		if s.profiles[i].Runtime == rt && s.profiles[i].ID == profileID {
			if limitsEqual(s.profiles[i].Limits, cp) && isRecentTimestamp(s.profiles[i].LimitsCheckedAt, 5*time.Minute) {
				unchanged = true
				break
			}
			s.profiles[i].Limits = cp
			s.profiles[i].LimitsCheckedAt = now
			updated = true
			break
		}
	}
	if unchanged || !updated {
		s.mu.Unlock()
		return
	}
	if s.smartSort[rt] {
		s.sortProfilesOptimalLocked(rt)
	}
	snapshot := s.snapshotLocked()
	s.mu.Unlock()
	_ = s.persist(snapshot)
	s.MaybeAutoSwitch(rt)
}

func isQuotaExhausted(limits []types.AgentUsageLimit, nowUnix int64) bool {
	for _, lim := range limits {
		if lim.UsedPercent >= 99.5 {
			if lim.ResetsAt > 0 && nowUnix >= lim.ResetsAt {
				continue
			}
			return true
		}
	}
	return false
}

func (s *AgentProfileStore) AutoSwitchEnabled(rt types.AgentRuntimeID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.autoSwitch[rt]
}

func (s *AgentProfileStore) SetAutoSwitch(rt types.AgentRuntimeID, enabled bool) error {
	if !types.IsAgentRuntimeID(rt) {
		return fmt.Errorf("invalid runtime id: %s", rt)
	}
	s.mu.Lock()
	if s.autoSwitch == nil {
		s.autoSwitch = make(map[types.AgentRuntimeID]bool)
	}
	if enabled {
		s.autoSwitch[rt] = true
		if s.smartSort[rt] {
			s.sortProfilesOptimalLocked(rt)
		}
	} else {
		delete(s.autoSwitch, rt)
	}
	snapshot := s.snapshotLocked()
	s.mu.Unlock()
	return s.persist(snapshot)
}

func (s *AgentProfileStore) SmartSortEnabled(rt types.AgentRuntimeID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.smartSort[rt]
}

func (s *AgentProfileStore) SetSmartSort(rt types.AgentRuntimeID, enabled bool) error {
	if !types.IsAgentRuntimeID(rt) {
		return fmt.Errorf("invalid runtime id: %s", rt)
	}
	s.mu.Lock()
	if s.smartSort == nil {
		s.smartSort = make(map[types.AgentRuntimeID]bool)
	}
	if enabled {
		s.smartSort[rt] = true
		s.sortProfilesOptimalLocked(rt)
	} else {
		delete(s.smartSort, rt)
	}
	snapshot := s.snapshotLocked()
	s.mu.Unlock()
	return s.persist(snapshot)
}

func primaryLimits(limits []types.AgentUsageLimit) []types.AgentUsageLimit {
	if len(limits) > 2 {
		return limits[:2]
	}
	return limits
}

func isPrimaryQuotaExhausted(limits []types.AgentUsageLimit, nowUnix int64) bool {
	return isQuotaExhausted(primaryLimits(limits), nowUnix)
}

func limitWindowMinutes(lim types.AgentUsageLimit) int {
	if lim.WindowMinutes > 0 {
		return lim.WindowMinutes
	}
	lower := strings.ToLower(lim.Label + " " + lim.ID)
	switch {
	case strings.Contains(lower, "month") || strings.Contains(lower, "30d"):
		return 43200
	case strings.Contains(lower, "week") || strings.Contains(lower, "7d"):
		return 10080
	case strings.Contains(lower, "5h"):
		return 300
	default:
		return 0
	}
}

func scanLongWindowStats(limits []types.AgentUsageLimit, nowUnix int64) (resetsAt int64, usedPct float64) {
	bestWin := -1
	for _, lim := range limits {
		if lim.ResetsAt <= nowUnix {
			continue
		}
		win := limitWindowMinutes(lim)
		if win > bestWin || (win == bestWin && (resetsAt == 0 || lim.ResetsAt < resetsAt)) {
			bestWin = win
			resetsAt = lim.ResetsAt
			usedPct = lim.UsedPercent
		}
	}
	if resetsAt > 0 {
		return resetsAt, usedPct
	}
	bestWin = -1
	for _, lim := range limits {
		win := limitWindowMinutes(lim)
		if win > bestWin {
			bestWin = win
			usedPct = lim.UsedPercent
		}
	}
	return 0, usedPct
}

func longWindowStats(limits []types.AgentUsageLimit, nowUnix int64) (resetsAt int64, usedPct float64) {
	resetsAt, usedPct = scanLongWindowStats(primaryLimits(limits), nowUnix)
	if resetsAt == 0 && len(limits) > 2 {
		if fallbackReset, fallbackPct := scanLongWindowStats(limits, nowUnix); fallbackReset > 0 {
			return fallbackReset, fallbackPct
		}
	}
	return resetsAt, usedPct
}

func (s *AgentProfileStore) sortProfilesOptimalLocked(rt types.AgentRuntimeID) {
	var rtProfiles []types.AgentLoginProfile
	var others []types.AgentLoginProfile
	for _, p := range s.profiles {
		if p.Runtime == rt {
			rtProfiles = append(rtProfiles, p)
		} else {
			others = append(others, p)
		}
	}
	if len(rtProfiles) < 2 {
		return
	}
	nowUnix := time.Now().Unix()
	activeID := s.activeProfiles[rt]
	isUsable := func(p types.AgentLoginProfile) bool {
		if p.AuthStatus != types.AuthSignedIn {
			return false
		}
		if SupportsHostVault(rt) && !p.HasSnapshot {
			return false
		}
		return true
	}
	sort.SliceStable(rtProfiles, func(i, j int) bool {
		a, b := rtProfiles[i], rtProfiles[j]
		ua, ub := isUsable(a), isUsable(b)
		if ua != ub {
			return ua
		}
		ea, eb := isPrimaryQuotaExhausted(a.Limits, nowUnix), isPrimaryQuotaExhausted(b.Limits, nowUnix)
		if ea != eb {
			return !ea
		}
		if !ea {
			aa, ab := activeID != "" && a.ID == activeID, activeID != "" && b.ID == activeID
			if aa != ab {
				return aa
			}
		}
		ra, pa := longWindowStats(a.Limits, nowUnix)
		rb, pb := longWindowStats(b.Limits, nowUnix)
		if (ra > 0) != (rb > 0) {
			return ra > 0
		}
		if ra > 0 && rb > 0 && ra != rb {
			return ra < rb
		}
		if pa != pb {
			return pa < pb
		}
		return strings.ToLower(ProfileDisplayName(a)) < strings.ToLower(ProfileDisplayName(b))
	})
	s.profiles = append(others, rtProfiles...)
}

// SortOptimal sorts profiles for rt by usability and earliest weekly/long-window reset time.
func (s *AgentProfileStore) SortOptimal(rt types.AgentRuntimeID) error {
	if !types.IsAgentRuntimeID(rt) {
		return fmt.Errorf("invalid runtime id: %s", rt)
	}
	s.mu.Lock()
	s.sortProfilesOptimalLocked(rt)
	snapshot := s.snapshotLocked()
	s.mu.Unlock()
	return s.persist(snapshot)
}

// SortAllOptimal sorts profiles across every runtime that has Smart sort enabled.
func (s *AgentProfileStore) SortAllOptimal() error {
	s.mu.Lock()
	seen := make(map[types.AgentRuntimeID]bool)
	for _, p := range s.profiles {
		if s.smartSort[p.Runtime] && !seen[p.Runtime] {
			seen[p.Runtime] = true
			s.sortProfilesOptimalLocked(p.Runtime)
		}
	}
	snapshot := s.snapshotLocked()
	s.mu.Unlock()
	return s.persist(snapshot)
}

func (s *AgentProfileStore) Reorder(rt types.AgentRuntimeID, orderedIDs []string) error {
	if !types.IsAgentRuntimeID(rt) {
		return fmt.Errorf("invalid runtime id: %s", rt)
	}
	s.mu.Lock()
	var rtProfiles []types.AgentLoginProfile
	byID := make(map[string]types.AgentLoginProfile)
	var others []types.AgentLoginProfile
	for _, p := range s.profiles {
		if p.Runtime == rt {
			rtProfiles = append(rtProfiles, p)
			byID[p.ID] = p
		} else {
			others = append(others, p)
		}
	}
	seen := make(map[string]bool, len(orderedIDs))
	var reordered []types.AgentLoginProfile
	for _, id := range orderedIDs {
		if p, ok := byID[id]; ok && !seen[id] {
			reordered = append(reordered, p)
			seen[id] = true
		}
	}
	for _, p := range rtProfiles {
		if !seen[p.ID] {
			reordered = append(reordered, p)
		}
	}
	s.profiles = append(others, reordered...)
	snapshot := s.snapshotLocked()
	s.mu.Unlock()
	return s.persist(snapshot)
}

// MaybeAutoSwitch switches to the highest-priority non-exhausted profile if AutoSwitch is enabled
// and the active account has reached 100% on any quota window (e.g. 5h or 7d).
func (s *AgentProfileStore) MaybeAutoSwitch(rt types.AgentRuntimeID) (*types.AgentLoginProfile, bool) {
	nowUnix := time.Now().Unix()
	s.mu.Lock()
	if !s.autoSwitch[rt] {
		s.mu.Unlock()
		return nil, false
	}
	if s.smartSort[rt] {
		s.sortProfilesOptimalLocked(rt)
	}
	activeID := s.activeProfiles[rt]
	exhausted := false
	if activeID == "" || activeID == types.SystemDefaultProfileID {
		exhausted = isPrimaryQuotaExhausted(s.systemAuth[rt].Limits, nowUnix)
	} else {
		for _, p := range s.profiles {
			if p.Runtime == rt && p.ID == activeID {
				exhausted = isPrimaryQuotaExhausted(p.Limits, nowUnix)
				break
			}
		}
	}
	if !exhausted {
		s.mu.Unlock()
		return nil, false
	}

	var candidateID string
	for _, p := range s.profiles {
		if p.Runtime != rt || p.ID == activeID {
			continue
		}
		if p.AuthStatus != types.AuthSignedIn {
			continue
		}
		if SupportsHostVault(rt) && !p.HasSnapshot {
			continue
		}
		if isPrimaryQuotaExhausted(p.Limits, nowUnix) {
			continue
		}
		candidateID = p.ID
		break
	}
	s.mu.Unlock()

	if candidateID == "" {
		return nil, false
	}
	switched, err := s.Switch(rt, candidateID)
	if err != nil {
		return nil, false
	}
	return switched, true
}

// SystemLimits returns the last cached usage limits for the System Default account of rt.
func (s *AgentProfileStore) SystemLimits(rt types.AgentRuntimeID) []types.AgentUsageLimit {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.systemAuth[rt]
	if len(st.Limits) == 0 {
		return nil
	}
	cp := make([]types.AgentUsageLimit, len(st.Limits))
	copy(cp, st.Limits)
	return cp
}

func (s *AgentProfileStore) Switch(rt types.AgentRuntimeID, profileID string) (*types.AgentLoginProfile, error) {
	if !types.IsAgentRuntimeID(rt) {
		return nil, fmt.Errorf("invalid runtime id: %s", rt)
	}
	now := time.Now().UTC().Format(time.RFC3339)

	// Before switching to a vault-backed profile, auto-preserve any active host login and atomically repoint the symlink.
	linked := false
	if rt == types.RuntimeAntigravity && profileID != "" && profileID != types.SystemDefaultProfileID {
		// Switching without stored credentials would only relabel the active account while agy keeps
		// using the previous login, so refuse and ask for a sign-in instead.
		if targetProf, ok := s.Get(rt, profileID); ok && !targetProf.HasSnapshot {
			return nil, fmt.Errorf("%s has no saved credentials yet; use Re-sign in to link it", ProfileDisplayName(targetProf))
		}
	}
	if profileID != "" && profileID != types.SystemDefaultProfileID && SupportsHostVault(rt) {
		if targetProf, ok := s.Get(rt, profileID); ok && targetProf.HasSnapshot && targetProf.SnapshotDir != "" {
			s.autoBackupHostBeforeSwitch(rt, targetProf.ID, targetProf.Fingerprint, targetProf.SnapshotDir)
			if err := LinkProfileToHost(rt, targetProf.SnapshotDir, s.HomeDir); err != nil {
				return nil, fmt.Errorf("link credentials for %s: %w", ProfileDisplayName(targetProf), err)
			}
			linked = true
		}
	}

	s.mu.Lock()
	var target *types.AgentLoginProfile
	profileName := "System Default"
	var account string
	var authStatus types.AgentRuntimeAuthStatus
	var billing types.AgentRuntimeBilling

	if profileID == "" || profileID == types.SystemDefaultProfileID {
		delete(s.activeProfiles, rt)
		for i := range s.profiles {
			if s.profiles[i].Runtime == rt {
				s.profiles[i].Linked = false
			}
		}
		st := s.systemAuth[rt]
		st.LastUsedAt = now
		s.systemAuth[rt] = st
		account = st.Account
		authStatus = st.AuthStatus
		billing = st.Billing
		profileID = types.SystemDefaultProfileID
	} else {
		idx := -1
		for i := range s.profiles {
			if s.profiles[i].Runtime == rt && s.profiles[i].ID == profileID {
				idx = i
				break
			}
		}
		if idx < 0 {
			s.mu.Unlock()
			return nil, fmt.Errorf("profile not found: %s", profileID)
		}
		for i := range s.profiles {
			if s.profiles[i].Runtime == rt {
				s.profiles[i].Linked = (i == idx && linked)
			}
		}
		s.profiles[idx].LastUsedAt = now
		s.activeProfiles[rt] = profileID
		cp := cloneProfile(s.profiles[idx])
		cp.Active = true
		target = &cp
		profileName = ProfileDisplayName(cp)
		account = cp.Account
		authStatus = cp.AuthStatus
		billing = cp.Billing
	}
	if s.smartSort[rt] {
		s.sortProfilesOptimalLocked(rt)
	}

	s.appendHistoryLocked(types.AgentLoginHistoryEntry{
		ID:          randomHex(8),
		Runtime:     rt,
		ProfileID:   profileID,
		ProfileName: profileName,
		Event:       types.LoginEventProfileSwitched,
		AuthStatus:  authStatus,
		Account:     account,
		Billing:     billing,
		Timestamp:   now,
	})
	snapshot := s.snapshotLocked()
	s.mu.Unlock()

	if err := s.persist(snapshot); err != nil {
		return nil, err
	}
	return target, nil
}

func (s *AgentProfileStore) Delete(rt types.AgentRuntimeID, profileID string) error {
	if profileID == "" || profileID == types.SystemDefaultProfileID {
		return errors.New("cannot delete system default profile")
	}
	s.mu.Lock()
	idx := -1
	for i := range s.profiles {
		if s.profiles[i].Runtime == rt && s.profiles[i].ID == profileID {
			idx = i
			break
		}
	}
	if idx < 0 {
		s.mu.Unlock()
		return fmt.Errorf("profile not found: %s", profileID)
	}
	removed := s.profiles[idx]
	s.profiles = slices.Delete(s.profiles, idx, idx+1)
	if s.activeProfiles[rt] == profileID {
		delete(s.activeProfiles, rt)
	}
	s.appendHistoryLocked(types.AgentLoginHistoryEntry{
		ID:          randomHex(8),
		Runtime:     rt,
		ProfileID:   removed.ID,
		ProfileName: ProfileDisplayName(removed),
		Event:       types.LoginEventProfileDeleted,
		Account:     removed.Account,
		Timestamp:   time.Now().UTC().Format(time.RFC3339),
	})
	snapshot := s.snapshotLocked()
	s.mu.Unlock()

	if removed.ConfigDir != "" && isSubpath(s.dataDir, removed.ConfigDir) {
		_ = os.RemoveAll(removed.ConfigDir)
	}
	return s.persist(snapshot)
}

// SyncAuth updates cached auth info on the active (or specified) profile and logs a history entry on state transitions.
func (s *AgentProfileStore) SyncAuth(rt types.AgentRuntimeID, profileID string, auth types.AgentRuntimeAuth) {
	if auth.Status == types.AuthUnknown && auth.Account == "" {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)

	s.mu.Lock()
	changed := false
	var prevStatus types.AgentRuntimeAuthStatus
	var prevAccount string
	profileName := "System Default"
	histProfileID := types.SystemDefaultProfileID

	if profileID == "" || profileID == types.SystemDefaultProfileID {
		st := s.systemAuth[rt]
		prevStatus = st.AuthStatus
		prevAccount = st.Account
		if auth.Status != types.AuthUnknown && st.AuthStatus != auth.Status {
			st.AuthStatus = auth.Status
			changed = true
		}
		if auth.Account != "" && st.Account != auth.Account {
			st.Account = auth.Account
			changed = true
		}
		if auth.Billing != "" && auth.Billing != types.BillingUnknown && st.Billing != auth.Billing {
			st.Billing = auth.Billing
			changed = true
		}
		if auth.Status == types.AuthSignedIn && (prevStatus != types.AuthSignedIn || prevAccount != auth.Account) {
			st.LastLoginAt = now
		}
		s.systemAuth[rt] = st
	} else {
		idx := -1
		for i := range s.profiles {
			if s.profiles[i].Runtime == rt && s.profiles[i].ID == profileID {
				idx = i
				break
			}
		}
		if idx < 0 {
			s.mu.Unlock()
			return
		}
		p := &s.profiles[idx]
		histProfileID = p.ID
		profileName = ProfileDisplayName(*p)
		prevStatus = p.AuthStatus
		prevAccount = p.Account
		if auth.Status != types.AuthUnknown && p.AuthStatus != auth.Status {
			p.AuthStatus = auth.Status
			changed = true
		}
		if auth.Account != "" && p.Account != auth.Account {
			p.Account = auth.Account
			changed = true
		}
		if auth.Billing != "" && auth.Billing != types.BillingUnknown && p.Billing != auth.Billing {
			p.Billing = auth.Billing
			changed = true
		}
		if auth.Status == types.AuthSignedIn && (prevStatus != types.AuthSignedIn || prevAccount != auth.Account) {
			p.LastLoginAt = now
		}
	}

	if !changed {
		s.mu.Unlock()
		return
	}

	if auth.Status == types.AuthSignedIn && (prevStatus != types.AuthSignedIn || (auth.Account != "" && prevAccount != auth.Account)) {
		s.appendHistoryLocked(types.AgentLoginHistoryEntry{
			ID:          randomHex(8),
			Runtime:     rt,
			ProfileID:   histProfileID,
			ProfileName: profileName,
			Event:       types.LoginEventSignedIn,
			AuthStatus:  auth.Status,
			Account:     auth.Account,
			Billing:     auth.Billing,
			Timestamp:   now,
		})
	} else if auth.Status == types.AuthSignedOut && prevStatus == types.AuthSignedIn {
		s.appendHistoryLocked(types.AgentLoginHistoryEntry{
			ID:          randomHex(8),
			Runtime:     rt,
			ProfileID:   histProfileID,
			ProfileName: profileName,
			Event:       types.LoginEventSignedOut,
			AuthStatus:  auth.Status,
			Account:     prevAccount,
			Timestamp:   now,
		})
	}

	snapshot := s.snapshotLocked()
	s.mu.Unlock()
	_ = s.persist(snapshot)
}

func (s *AgentProfileStore) RecordEvent(entry types.AgentLoginHistoryEntry) error {
	if entry.ID == "" {
		entry.ID = randomHex(8)
	}
	if entry.Timestamp == "" {
		entry.Timestamp = time.Now().UTC().Format(time.RFC3339)
	}
	s.mu.Lock()
	s.appendHistoryLocked(entry)
	snapshot := s.snapshotLocked()
	s.mu.Unlock()
	return s.persist(snapshot)
}

// History returns login history entries (newest first). If rt is non-empty, filters by runtime.
func (s *AgentProfileStore) History(rt types.AgentRuntimeID, limit int) []types.AgentLoginHistoryEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	if limit <= 0 {
		limit = 50
	}
	out := make([]types.AgentLoginHistoryEntry, 0, min(limit, len(s.history)))
	for _, h := range s.history {
		if rt != "" && h.Runtime != rt {
			continue
		}
		out = append(out, h)
		if len(out) >= limit {
			break
		}
	}
	return out
}

func (s *AgentProfileStore) ClearHistory(rt types.AgentRuntimeID) error {
	s.mu.Lock()
	if rt == "" {
		s.history = nil
	} else {
		kept := make([]types.AgentLoginHistoryEntry, 0, len(s.history))
		for _, h := range s.history {
			if h.Runtime != rt {
				kept = append(kept, h)
			}
		}
		s.history = kept
	}
	snapshot := s.snapshotLocked()
	s.mu.Unlock()
	return s.persist(snapshot)
}

func (s *AgentProfileStore) appendHistoryLocked(entry types.AgentLoginHistoryEntry) {
	s.history = append([]types.AgentLoginHistoryEntry{entry}, s.history...)
	if len(s.history) > maxLoginHistoryEntries {
		s.history = s.history[:maxLoginHistoryEntries]
	}
}

func (s *AgentProfileStore) snapshotLocked() profilesFile {
	s.enforceUniqueAccountsLocked()
	active := make(map[types.AgentRuntimeID]string, len(s.activeProfiles))
	for k, v := range s.activeProfiles {
		active[k] = v
	}
	autoSw := make(map[types.AgentRuntimeID]bool, len(s.autoSwitch))
	for k, v := range s.autoSwitch {
		if v {
			autoSw[k] = true
		}
	}
	smart := make(map[types.AgentRuntimeID]bool, len(s.smartSort))
	for k, v := range s.smartSort {
		if v {
			smart[k] = true
		}
	}
	sysAuth := make(map[types.AgentRuntimeID]systemState, len(s.systemAuth))
	for k, v := range s.systemAuth {
		sysAuth[k] = v
	}
	profs := make([]types.AgentLoginProfile, len(s.profiles))
	for i := range s.profiles {
		profs[i] = cloneProfile(s.profiles[i])
	}
	hist := make([]types.AgentLoginHistoryEntry, len(s.history))
	copy(hist, s.history)
	return profilesFile{
		Version:        1,
		ActiveProfiles: active,
		AutoSwitch:     autoSw,
		SmartSort:      smart,
		Profiles:       profs,
		SystemAuth:     sysAuth,
		History:        hist,
	}
}

func (s *AgentProfileStore) persist(snapshot profilesFile) error {
	if err := os.MkdirAll(filepath.Dir(s.filePath), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp := fmt.Sprintf("%s.%s.tmp", s.filePath, randomHex(8))
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.filePath); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// ProfileEnv returns environment variables for a custom profile.
// For vault/symlink-managed runtimes (Claude Code, Codex, OpenCode), the host workspace is shared
// and only the auth file is symlinked, so directory overrides are skipped unless isolated.
func ProfileEnv(rt types.AgentRuntimeID, profile *types.AgentLoginProfile) map[string]string {
	if profile == nil {
		return nil
	}
	var env map[string]string
	if SupportsHostVault(rt) && (profile.HasSnapshot || profile.Linked) {
		env = make(map[string]string)
	} else {
		env = profileDirEnv(rt, profile.ConfigDir)
	}
	for k, v := range profile.Env {
		if strings.TrimSpace(k) != "" {
			env[k] = v
		}
	}
	if len(env) == 0 {
		return nil
	}
	return env
}

func profileDirEnv(rt types.AgentRuntimeID, configDir string) map[string]string {
	env := make(map[string]string)
	if configDir == "" {
		return env
	}
	switch rt {
	case types.RuntimeClaudeCode:
		env["CLAUDE_CONFIG_DIR"] = configDir
	case types.RuntimeCodex:
		env["CODEX_HOME"] = configDir
	case types.RuntimeOpenCode:
		env["XDG_CONFIG_HOME"] = filepath.Join(configDir, "config")
		env["XDG_DATA_HOME"] = filepath.Join(configDir, "data")
		env["XDG_STATE_HOME"] = filepath.Join(configDir, "state")
		env["XDG_CACHE_HOME"] = filepath.Join(configDir, "cache")
		env["OPENCODE_CONFIG_DIR"] = filepath.Join(configDir, "config", "opencode")
	default:
		// Antigravity and custom ACP CLIs
		env["XDG_CONFIG_HOME"] = filepath.Join(configDir, "config")
		env["XDG_DATA_HOME"] = filepath.Join(configDir, "data")
		env["XDG_STATE_HOME"] = filepath.Join(configDir, "state")
		env["XDG_CACHE_HOME"] = filepath.Join(configDir, "cache")
	}
	return env
}

// ProfileLoginCommand returns a ready-to-run shell command for logging into a profile.
func ProfileLoginCommand(rt types.AgentRuntimeID, profile *types.AgentLoginProfile) string {
	def, ok := FindAgentRuntimeDefinition(rt)
	if !ok || def.LoginCommand == "" {
		return ""
	}
	if profile == nil || profile.ConfigDir == "" || (SupportsHostVault(rt) && (profile.HasSnapshot || profile.Linked)) {
		return def.LoginCommand
	}
	dirEnv := profileDirEnv(rt, profile.ConfigDir)
	if len(dirEnv) == 0 {
		return def.LoginCommand
	}
	keys := make([]string, 0, len(dirEnv))
	for k := range dirEnv {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys)+1)
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%q", k, dirEnv[k]))
	}
	parts = append(parts, def.LoginCommand)
	return strings.Join(parts, " ")
}

// autoBackupHostBeforeSwitch ensures any active host login is saved into its owning profile
// (or a newly auto-saved profile) before linking another account onto the host.
// It returns the owning profile ID and its snapshot directory (when available).
// If an in-place write overwrote targetSnapDir through a symlink, targetSnapDir is restored from its guard copy.
func (s *AgentProfileStore) autoBackupHostBeforeSwitch(rt types.AgentRuntimeID, targetID, targetFingerprint, targetSnapDir string) (string, string) {
	hostInfo := HostCredentialInfo(rt, s.HomeDir)
	if !hostInfo.Captured || hostInfo.Fingerprint == "" || hostInfo.Fingerprint == targetFingerprint {
		return "", ""
	}

	hostPath, _ := HostAuthFilePath(rt, s.HomeDir)
	overwroteTargetInPlace := targetSnapDir != "" && IsSymlinkTo(hostPath, ProfileAuthFilePath(rt, targetSnapDir))

	s.mu.Lock()
	ownerIdx := -1
	activeID := s.activeProfiles[rt]
	for i := range s.profiles {
		if s.profiles[i].Runtime != rt || s.profiles[i].ID == targetID {
			continue
		}
		if s.profiles[i].Fingerprint == hostInfo.Fingerprint ||
			(hostInfo.Account != "" && strings.EqualFold(s.profiles[i].Account, hostInfo.Account)) {
			ownerIdx = i
			break
		}
	}
	if ownerIdx < 0 && activeID != "" && activeID != targetID {
		for i := range s.profiles {
			if s.profiles[i].Runtime == rt && s.profiles[i].ID == activeID && s.profiles[i].HasSnapshot {
				ownerIdx = i
				break
			}
		}
	}
	var ownerID, ownerSnapDir string
	if ownerIdx >= 0 {
		ownerID = s.profiles[ownerIdx].ID
		ownerSnapDir = s.profiles[ownerIdx].SnapshotDir
		if ownerSnapDir == "" {
			ownerSnapDir = s.snapshotDir(rt, ownerID)
		}
	}
	s.mu.Unlock()

	if ownerIdx >= 0 {
		if res, err := CaptureHostCredentials(rt, ownerSnapDir, s.HomeDir); err == nil {
			s.mu.Lock()
			if ownerIdx < len(s.profiles) {
				s.profiles[ownerIdx].SnapshotDir = ownerSnapDir
				s.profiles[ownerIdx].HasSnapshot = true
				s.profiles[ownerIdx].Fingerprint = res.Fingerprint
				if res.Account != "" {
					s.profiles[ownerIdx].Account = res.Account
				}
			}
			snapshot := s.snapshotLocked()
			s.mu.Unlock()
			_ = s.persist(snapshot)
		}
	} else {
		// Host has an unsaved account! Auto-capture it so it is never overwritten/lost.
		label := ""
		if hostInfo.Account == "" {
			label = "Previous Account"
		}
		if captured, _, err := s.CaptureCurrent(rt, types.CaptureLoginProfileRequest{
			Label:    label,
			Activate: false,
		}); err == nil {
			ownerID = captured.ID
			s.mu.Lock()
			for i := range s.profiles {
				if s.profiles[i].Runtime == rt && s.profiles[i].ID == ownerID {
					ownerSnapDir = s.profiles[i].SnapshotDir
					break
				}
			}
			s.mu.Unlock()
		}
	}

	if overwroteTargetInPlace {
		_ = RestoreProfileFromGuard(rt, targetSnapDir)
	}
	return ownerID, ownerSnapDir
}

// SanitizedProfile returns a copy of p with secret Env values removed and EnvKeys populated.
func SanitizedProfile(p types.AgentLoginProfile) types.AgentLoginProfile {
	cp := cloneProfile(p)
	cp.SnapshotDir = ""
	cp.Fingerprint = ""
	if len(cp.Env) > 0 {
		keys := make([]string, 0, len(cp.Env))
		for k := range cp.Env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		cp.EnvKeys = keys
		cp.Env = nil
	}
	return cp
}

func ensureProfileDirs(rt types.AgentRuntimeID, dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if rt != types.RuntimeClaudeCode && rt != types.RuntimeCodex {
		for _, sub := range []string{"config", "data", "state", "cache"} {
			if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
				return err
			}
		}
		if rt == types.RuntimeOpenCode {
			if err := os.MkdirAll(filepath.Join(dir, "config", "opencode"), 0o700); err != nil {
				return err
			}
		}
	}
	return nil
}

func cloneProfile(p types.AgentLoginProfile) types.AgentLoginProfile {
	cp := p
	if len(p.Env) > 0 {
		cp.Env = make(map[string]string, len(p.Env))
		for k, v := range p.Env {
			cp.Env[k] = v
		}
	}
	if len(p.EnvKeys) > 0 {
		cp.EnvKeys = append([]string(nil), p.EnvKeys...)
	}
	if len(p.Limits) > 0 {
		cp.Limits = append([]types.AgentUsageLimit(nil), p.Limits...)
	}
	return cp
}

func cleanEnvMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		k = strings.TrimSpace(k)
		if k != "" {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

var slugNonAlnumRe = regexp.MustCompile(`[^a-z0-9]+`)

func makeProfileID(label string) string {
	slug := strings.ToLower(strings.TrimSpace(label))
	slug = slugNonAlnumRe.ReplaceAllString(slug, "-")
	slug = strings.Trim(slug, "-")
	if len(slug) > 24 {
		slug = strings.TrimRight(slug[:24], "-")
	}
	if slug == "" || slug == types.SystemDefaultProfileID {
		slug = "profile"
	}
	return slug + "-" + randomHex(3)
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func isSubpath(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return false
	}
	return rel != "." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && rel != ".."
}

// ProfileDisplayName returns the login email when known, falling back to the user label.
func ProfileDisplayName(p types.AgentLoginProfile) string {
	if p.Account != "" {
		return p.Account
	}
	return p.Label
}

// enforceUniqueAccountsLocked guarantees at most one profile per (runtime, login email).
// When duplicates exist the most recently logged-in profile overwrites the older ones: it takes the
// earliest slot in the list, inherits the older label when it has none, and takes over the active
// pointer. Superseded profiles and their vault directories are removed. Caller must hold s.mu.
func (s *AgentProfileStore) enforceUniqueAccountsLocked() {
	type key struct {
		rt  types.AgentRuntimeID
		acc string
	}
	groups := map[key][]int{}
	for i, p := range s.profiles {
		if p.Account == "" {
			continue
		}
		k := key{p.Runtime, strings.ToLower(p.Account)}
		groups[k] = append(groups[k], i)
	}
	drop := map[int]bool{}
	for k, idxs := range groups {
		if len(idxs) < 2 {
			continue
		}
		keep := idxs[0]
		for _, i := range idxs[1:] {
			if s.profiles[i].LastLoginAt >= s.profiles[keep].LastLoginAt {
				keep = i
			}
		}
		first := idxs[0]
		for _, i := range idxs {
			if i == keep {
				continue
			}
			old := s.profiles[i]
			if s.profiles[keep].Label == "" {
				s.profiles[keep].Label = old.Label
			}
			if s.activeProfiles[k.rt] == old.ID {
				s.activeProfiles[k.rt] = s.profiles[keep].ID
			}
			for _, dir := range []string{old.ConfigDir, old.SnapshotDir} {
				if dir != "" && dir != s.profiles[keep].ConfigDir && dir != s.profiles[keep].SnapshotDir && isSubpath(s.dataDir, dir) {
					_ = os.RemoveAll(dir)
				}
			}
			drop[i] = true
		}
		if keep != first {
			s.profiles[first], s.profiles[keep] = s.profiles[keep], s.profiles[first]
			drop[keep], drop[first] = drop[first], drop[keep]
		}
	}
	if len(drop) == 0 {
		return
	}
	out := s.profiles[:0:0]
	for i, p := range s.profiles {
		if !drop[i] {
			out = append(out, p)
		}
	}
	s.profiles = out
}
