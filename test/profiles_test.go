package test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/duinch-ai/agent-runtime/pkg/discovery"
	"github.com/duinch-ai/agent-runtime/pkg/service"
	"github.com/duinch-ai/agent-runtime/pkg/types"
	"github.com/duinch-ai/agent-runtime/pkg/webui"
)

func TestProfileStoreIsolationAndPersistence(t *testing.T) {
	dir := t.TempDir()
	store := discovery.NewAgentProfileStore(dir)
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}

	// Create Work profile for Claude Code (active immediately)
	work, err := store.Create(types.RuntimeClaudeCode, types.CreateLoginProfileRequest{
		Label:    "Work",
		Env:      map[string]string{"CLAUDE_CODE_OAUTH_TOKEN": "secret-tok-1"},
		Activate: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !work.Active || work.Label != "Work" || work.ConfigDir == "" {
		t.Fatalf("unexpected work profile: %+v", work)
	}
	// Secret Env values must be stripped on returned view, while EnvKeys lists the key
	if work.Env != nil || len(work.EnvKeys) != 1 || work.EnvKeys[0] != "CLAUDE_CODE_OAUTH_TOKEN" {
		t.Fatalf("expected sanitized env keys, got env=%v envKeys=%v", work.Env, work.EnvKeys)
	}
	if !strings.Contains(work.LoginCommand, "CLAUDE_CONFIG_DIR=") || !strings.Contains(work.LoginCommand, "claude auth login") {
		t.Fatalf("unexpected login command: %q", work.LoginCommand)
	}

	// Verify directory isolation env for Claude, Codex, and OpenCode
	rawWork, ok := store.Get(types.RuntimeClaudeCode, work.ID)
	if !ok {
		t.Fatal("expected to get raw work profile")
	}
	claudeEnv := discovery.ProfileEnv(types.RuntimeClaudeCode, &rawWork)
	if claudeEnv["CLAUDE_CONFIG_DIR"] != rawWork.ConfigDir || claudeEnv["CLAUDE_CODE_OAUTH_TOKEN"] != "secret-tok-1" {
		t.Fatalf("unexpected claude profile env: %+v", claudeEnv)
	}

	codexProf, err := store.Create(types.RuntimeCodex, types.CreateLoginProfileRequest{Label: "Personal"})
	if err != nil {
		t.Fatal(err)
	}
	rawCodex, _ := store.Get(types.RuntimeCodex, codexProf.ID)
	codexEnv := discovery.ProfileEnv(types.RuntimeCodex, &rawCodex)
	if codexEnv["CODEX_HOME"] != rawCodex.ConfigDir {
		t.Fatalf("expected CODEX_HOME=%q, got %+v", rawCodex.ConfigDir, codexEnv)
	}

	ocProf, err := store.Create(types.RuntimeOpenCode, types.CreateLoginProfileRequest{Label: "Client"})
	if err != nil {
		t.Fatal(err)
	}
	rawOC, _ := store.Get(types.RuntimeOpenCode, ocProf.ID)
	ocEnv := discovery.ProfileEnv(types.RuntimeOpenCode, &rawOC)
	if ocEnv["XDG_DATA_HOME"] == "" || ocEnv["OPENCODE_CONFIG_DIR"] == "" {
		t.Fatalf("expected XDG_DATA_HOME and OPENCODE_CONFIG_DIR for opencode, got %+v", ocEnv)
	}

	// Sync auth transitions and verify login history records signed-in and signed-out
	store.SyncAuth(types.RuntimeClaudeCode, work.ID, types.AgentRuntimeAuth{
		Status:  types.AuthSignedIn,
		Account: "work@acme.com",
		Billing: types.BillingSubscription,
	})
	store.SyncAuth(types.RuntimeClaudeCode, work.ID, types.AgentRuntimeAuth{
		Status:  types.AuthSignedIn,
		Account: "work@acme.com",
		Billing: types.BillingSubscription,
	}) // duplicate should not add another history entry
	store.SyncAuth(types.RuntimeClaudeCode, work.ID, types.AgentRuntimeAuth{
		Status: types.AuthSignedOut,
	})

	hist := store.History(types.RuntimeClaudeCode, 20)
	if len(hist) != 4 {
		// signed-out, signed-in, profile-switched, profile-created (newest first)
		t.Fatalf("expected 4 history entries, got %d: %+v", len(hist), hist)
	}
	if hist[0].Event != types.LoginEventSignedOut || hist[1].Event != types.LoginEventSignedIn || hist[1].Account != "work@acme.com" {
		t.Fatalf("unexpected history order/content: %+v", hist)
	}

	// Reload from disk and verify persistence
	reloaded := discovery.NewAgentProfileStore(dir)
	if err := reloaded.Load(); err != nil {
		t.Fatal(err)
	}
	if reloaded.ActiveProfileID(types.RuntimeClaudeCode) != work.ID {
		t.Fatalf("expected active profile %q after reload, got %q", work.ID, reloaded.ActiveProfileID(types.RuntimeClaudeCode))
	}
	if len(reloaded.List(types.RuntimeClaudeCode)) != 1 {
		t.Fatalf("expected 1 claude profile after reload")
	}

	// Switch back to System Default
	if _, err := reloaded.Switch(types.RuntimeClaudeCode, types.SystemDefaultProfileID); err != nil {
		t.Fatal(err)
	}
	if reloaded.ActiveProfileID(types.RuntimeClaudeCode) != "" {
		t.Fatalf("expected empty active profile for system default")
	}

	// Delete profile and verify config dir cleanup
	if err := reloaded.Delete(types.RuntimeClaudeCode, work.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(work.ConfigDir); !os.IsNotExist(err) {
		t.Fatalf("expected config dir %q to be deleted", work.ConfigDir)
	}
}

func TestWebUIProfilesAndLoginHistoryAPI(t *testing.T) {
	ctx := context.Background()
	svc := service.NewAgentRuntimeService(types.AgentHostConfig{
		AppID:         "profiles-api-test",
		AppName:       "Profiles API Test",
		DataDirectory: t.TempDir(),
	}, nil)
	if err := svc.Init(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = svc.Close(ctx) }()

	ui := webui.NewServer(svc)
	ts := httptest.NewServer(ui.Handler())
	defer ts.Close()

	// 1. Create a profile via POST /api/runtimes/{id}/profiles
	resp, err := http.Post(ts.URL+"/api/runtimes/codex-cli/profiles", "application/json", bytes.NewBufferString(`{
		"label": "Team Account",
		"env": {"OPENAI_API_KEY": "sk-test-secret"},
		"activate": true
	}`))
	if err != nil {
		t.Fatal(err)
	}
	var createRes struct {
		Profile  types.AgentLoginProfile   `json:"profile"`
		Profiles []types.AgentLoginProfile `json:"profiles"`
		Runtime  *webui.RuntimeView        `json:"runtime"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&createRes)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || createRes.Profile.ID == "" || !createRes.Profile.Active {
		t.Fatalf("unexpected create response: status=%d body=%+v", resp.StatusCode, createRes)
	}
	if createRes.Profile.Env != nil || len(createRes.Profile.EnvKeys) != 1 {
		t.Fatalf("expected secret env masked in HTTP response, got %+v", createRes.Profile)
	}
	if createRes.Runtime == nil || createRes.Runtime.ActiveProfileLabel != "Team Account" {
		t.Fatalf("expected activeProfileLabel on runtime view, got %+v", createRes.Runtime)
	}

	// 2. Rename profile via PATCH
	req, _ := http.NewRequest(http.MethodPatch, ts.URL+"/api/runtimes/codex-cli/profiles/"+createRes.Profile.ID,
		bytes.NewBufferString(`{"label":"Team Pro"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var updateRes struct {
		Profile types.AgentLoginProfile `json:"profile"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&updateRes)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || updateRes.Profile.Label != "Team Pro" {
		t.Fatalf("unexpected update response: status=%d %+v", resp.StatusCode, updateRes)
	}

	// 3. Switch back to System Default via POST .../switch
	resp, err = http.Post(ts.URL+"/api/runtimes/codex-cli/profiles/default/switch", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	var switchRes struct {
		ActiveProfileID string            `json:"activeProfileId"`
		Runtime         webui.RuntimeView `json:"runtime"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&switchRes)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || switchRes.ActiveProfileID != "default" || switchRes.Runtime.ActiveProfileID != "" {
		t.Fatalf("unexpected switch response: status=%d %+v", resp.StatusCode, switchRes)
	}

	// 4. Query login history via GET /api/login-history?runtime=codex-cli
	resp, err = http.Get(ts.URL + "/api/login-history?runtime=codex-cli&limit=10")
	if err != nil {
		t.Fatal(err)
	}
	var histRes struct {
		History []types.AgentLoginHistoryEntry `json:"history"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&histRes)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(histRes.History) < 3 {
		t.Fatalf("expected >=3 login history entries, got status=%d len=%d", resp.StatusCode, len(histRes.History))
	}

	// 5. Delete profile via DELETE
	req, _ = http.NewRequest(http.MethodDelete, ts.URL+"/api/runtimes/codex-cli/profiles/"+createRes.Profile.ID, nil)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 deleting profile, got %d", resp.StatusCode)
	}

	// 6. Clear login history via DELETE /api/login-history?runtime=codex-cli
	req, _ = http.NewRequest(http.MethodDelete, ts.URL+"/api/login-history?runtime=codex-cli", nil)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 clearing history, got %d", resp.StatusCode)
	}

	resp, err = http.Get(ts.URL + "/api/login-history?runtime=codex-cli")
	if err != nil {
		t.Fatal(err)
	}
	histRes.History = nil
	_ = json.NewDecoder(resp.Body).Decode(&histRes)
	_ = resp.Body.Close()
	if len(histRes.History) != 0 {
		t.Fatalf("expected empty history after clear, got %d", len(histRes.History))
	}
}

func makeFakeCodexAuthJSON(email, token string) []byte {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none"}`))
	payload := base64.RawURLEncoding.EncodeToString([]byte(`{"email":"` + email + `"}`))
	jwt := header + "." + payload + ".sig"
	raw, _ := json.Marshal(map[string]any{
		"auth_mode": "chatgpt",
		"tokens": map[string]string{
			"id_token":     jwt,
			"access_token": token,
		},
	})
	return raw
}

func TestVaultCaptureRestoreAndAutoBackupNoOverwrite(t *testing.T) {
	fakeHome := t.TempDir()
	dataDir := t.TempDir()
	codexDir := filepath.Join(fakeHome, ".codex")
	if err := os.MkdirAll(codexDir, 0o700); err != nil {
		t.Fatal(err)
	}
	authPath := filepath.Join(codexDir, "auth.json")

	// 1. User logs into Account 1 in the main Codex app
	acc1Raw := makeFakeCodexAuthJSON("acc1@acme.com", "tok-1")
	if err := os.WriteFile(authPath, acc1Raw, 0o600); err != nil {
		t.Fatal(err)
	}

	store := discovery.NewAgentProfileStore(dataDir)
	store.HomeDir = fakeHome

	// Capture Account 1 to vault
	p1, created, err := store.CaptureCurrent(types.RuntimeCodex, types.CaptureLoginProfileRequest{Activate: true})
	if err != nil {
		t.Fatal(err)
	}
	if !created || !p1.HasSnapshot || p1.Label != "" || p1.Account != "acc1@acme.com" {
		t.Fatalf("unexpected captured profile 1: created=%v %+v", created, p1)
	}

	// 2. User switches to Account 2 in the main Codex app (which overwrites ~/.codex/auth.json!)
	// Notice user does NOT even click "Save current login" for Account 2 before clicking Switch back to Account 1.
	acc2Raw := makeFakeCodexAuthJSON("acc2@acme.com", "tok-2")
	if err := os.WriteFile(authPath, acc2Raw, 0o600); err != nil {
		t.Fatal(err)
	}

	// 3. User clicks Switch to Account 1 -> Account 2 MUST be auto-saved (never lost!), and ~/.codex/auth.json restored to Account 1
	if _, err := store.Switch(types.RuntimeCodex, p1.ID); err != nil {
		t.Fatal(err)
	}

	gotAuth, err := os.ReadFile(authPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(gotAuth, []byte("tok-1")) {
		t.Fatalf("expected ~/.codex/auth.json restored to acc1, got: %s", string(gotAuth))
	}

	// Verify Account 2 was auto-saved as a second profile in the vault!
	profiles := store.List(types.RuntimeCodex)
	if len(profiles) != 2 {
		t.Fatalf("expected 2 profiles (acc1 + auto-saved acc2), got %d: %+v", len(profiles), profiles)
	}
	var p2ID string
	for _, p := range profiles {
		if p.Account == "acc2@acme.com" {
			p2ID = p.ID
		}
	}
	if p2ID == "" {
		t.Fatalf("expected auto-saved acc2@acme.com profile, got %+v", profiles)
	}

	// 4. Switch to Account 2 in 1 click -> ~/.codex/auth.json immediately becomes Account 2 again!
	if _, err := store.Switch(types.RuntimeCodex, p2ID); err != nil {
		t.Fatal(err)
	}
	gotAuth2, _ := os.ReadFile(authPath)
	if !bytes.Contains(gotAuth2, []byte("tok-2")) {
		t.Fatalf("expected ~/.codex/auth.json restored to acc2, got: %s", string(gotAuth2))
	}
}

func TestSymlinkVaultAutoScanLogoutAndLimits(t *testing.T) {
	fakeHome := t.TempDir()
	dataDir := t.TempDir()
	codexDir := filepath.Join(fakeHome, ".codex")
	if err := os.MkdirAll(codexDir, 0o700); err != nil {
		t.Fatal(err)
	}
	authPath := filepath.Join(codexDir, "auth.json")
	if err := os.WriteFile(authPath, makeFakeCodexAuthJSON("first@acme.com", "tok-first"), 0o600); err != nil {
		t.Fatal(err)
	}

	store := discovery.NewAgentProfileStore(dataDir)
	store.HomeDir = fakeHome

	// 1. Auto-scan on startup copies host auth into vault & replaces host file with a symlink
	store.AutoScanAll()

	profs := store.List(types.RuntimeCodex)
	if len(profs) != 1 || profs[0].Account != "first@acme.com" || !profs[0].Linked || !profs[0].Active {
		t.Fatalf("expected 1 auto-scanned linked profile, got: %+v", profs)
	}
	isLink, dest := discovery.IsHostAuthSymlink(types.RuntimeCodex, fakeHome)
	if !isLink || !strings.Contains(dest, profs[0].ID) {
		t.Fatalf("expected ~/.codex/auth.json to be symlink into vault, isLink=%v dest=%q", isLink, dest)
	}

	// Verify shared workspace: ProfileEnv must NOT override CODEX_HOME for linked vault profile
	rawP1, _ := store.Get(types.RuntimeCodex, profs[0].ID)
	if env := discovery.ProfileEnv(types.RuntimeCodex, &rawP1); env["CODEX_HOME"] != "" {
		t.Fatalf("expected shared workspace (no CODEX_HOME override) for linked profile, got %+v", env)
	}

	// 2. Sync per-profile usage limits
	store.SyncLimits(types.RuntimeCodex, profs[0].ID, []types.AgentUsageLimit{
		{ID: "five_hour", Label: "5-hour", UsedPercent: 42},
	})
	profs = store.List(types.RuntimeCodex)
	if len(profs[0].Limits) != 1 || profs[0].Limits[0].UsedPercent != 42 {
		t.Fatalf("expected synced limits on profile, got %+v", profs[0].Limits)
	}

	// 3. SDK Logout clears BOTH host symlink and vault file, but keeps profile & history
	if err := store.Logout(types.RuntimeCodex, profs[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(authPath); !os.IsNotExist(err) {
		t.Fatalf("expected host auth symlink removed on logout")
	}
	if _, err := os.Stat(discovery.ProfileAuthFilePath(types.RuntimeCodex, rawP1.SnapshotDir)); !os.IsNotExist(err) {
		t.Fatalf("expected vault auth file removed on logout")
	}
	profs = store.List(types.RuntimeCodex)
	if len(profs) != 1 || profs[0].AuthStatus != types.AuthSignedOut || profs[0].HasSnapshot {
		t.Fatalf("expected profile preserved as signed-out after logout, got %+v", profs)
	}
	hist := store.History(types.RuntimeCodex, 10)
	if len(hist) == 0 || hist[0].Event != types.LoginEventSignedOut {
		t.Fatalf("expected signed-out history entry, got %+v", hist)
	}

	// 4. Simulate host-side sign-in then host-side sign-out (main app deletes symlink)
	if err := os.WriteFile(authPath, makeFakeCodexAuthJSON("first@acme.com", "tok-relogin"), 0o600); err != nil {
		t.Fatal(err)
	}
	store.AutoScanAndLink(types.RuntimeCodex)
	rawP1, _ = store.Get(types.RuntimeCodex, profs[0].ID)
	if !rawP1.HasSnapshot || !rawP1.Linked {
		t.Fatalf("expected re-linked profile after re-login, got %+v", rawP1)
	}
	// Main app signs out by removing ~/.codex/auth.json
	_ = os.Remove(authPath)
	store.AutoScanAndLink(types.RuntimeCodex)
	if _, err := os.Stat(discovery.ProfileAuthFilePath(types.RuntimeCodex, rawP1.SnapshotDir)); !os.IsNotExist(err) {
		t.Fatalf("expected vault file also deleted when main app signs out")
	}
	profs = store.List(types.RuntimeCodex)
	if profs[0].AuthStatus != types.AuthSignedOut {
		t.Fatalf("expected signed-out status after host-side logout, got %+v", profs[0])
	}
}

func makeFakeAntigravityKeychainPayload(email, token string) []byte {
	raw, _ := json.Marshal(map[string]any{
		"token":          map[string]string{"access_token": token},
		"auth_method":    "oauth",
		"id_token_email": email,
		"writer_id":      "test",
	})
	return []byte("go-keyring-base64:" + base64.StdEncoding.EncodeToString(raw))
}

func TestAntigravityProfilesWithoutVaultDoNotShareLimitsOrSwitch(t *testing.T) {
	dataDir := t.TempDir()
	seed := `{"version":1,"profiles":[{"id":"orphan","runtime":"antigravity-cli","label":"orphan@gmail.com","authStatus":"signed-in","billing":"subscription","limits":[{"id":"gemini-5h","label":"Gemini 5h","usedPercent":98,"windowMinutes":300,"resetsAt":1796469244}],"limitsCheckedAt":"2026-12-05T10:14:06Z"}]}`
	if err := os.WriteFile(filepath.Join(dataDir, "agent-profiles.json"), []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}
	store := discovery.NewAgentProfileStore(dataDir)
	store.HomeDir = t.TempDir()
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	profs := store.List(types.RuntimeAntigravity)
	if len(profs) != 1 || len(profs[0].Limits) != 0 || profs[0].AuthStatus != types.AuthSignedOut {
		t.Fatalf("expected limits dropped and signed-out for vault-less Antigravity profile, got %+v", profs)
	}
	if _, err := store.Switch(types.RuntimeAntigravity, "orphan"); err == nil {
		t.Fatalf("expected Switch to fail for Antigravity profile without saved credentials")
	}
}

func TestAntigravityVaultCaptureSwitchAndLogout(t *testing.T) {
	fakeHome := t.TempDir()
	dataDir := t.TempDir()
	agyDir := filepath.Join(fakeHome, ".gemini", "antigravity-cli")
	if err := os.MkdirAll(agyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	hostCredPath, err := discovery.HostAuthFilePath(types.RuntimeAntigravity, fakeHome)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Account 1 active on host
	acc1 := makeFakeAntigravityKeychainPayload("agy1@gmail.com", "agy-tok-1")
	if err := os.WriteFile(hostCredPath, acc1, 0o600); err != nil {
		t.Fatal(err)
	}
	store := discovery.NewAgentProfileStore(dataDir)
	store.HomeDir = fakeHome
	store.AutoScanAndLink(types.RuntimeAntigravity)

	profs := store.List(types.RuntimeAntigravity)
	if len(profs) != 1 || profs[0].Account != "agy1@gmail.com" || profs[0].Label != "" || !profs[0].HasSnapshot {
		t.Fatalf("expected auto-captured Antigravity profile 1, got %+v", profs)
	}
	p1ID := profs[0].ID

	// 2. Account 2 logs in on host
	acc2 := makeFakeAntigravityKeychainPayload("agy2@gmail.com", "agy-tok-2")
	if err := os.WriteFile(hostCredPath, acc2, 0o600); err != nil {
		t.Fatal(err)
	}
	store.AutoScanAndLink(types.RuntimeAntigravity)
	profs = store.List(types.RuntimeAntigravity)
	if len(profs) != 2 {
		t.Fatalf("expected 2 Antigravity profiles after second account login, got %d", len(profs))
	}

	// 3. Switch back to Account 1 -> host credentials must restore to agy-tok-1
	if _, err := store.Switch(types.RuntimeAntigravity, p1ID); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(hostCredPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, acc1) {
		t.Fatalf("expected host Antigravity credentials restored to account 1")
	}

	// 4. Logout Account 1 -> removes host & vault credentials while preserving profile
	if err := store.Logout(types.RuntimeAntigravity, p1ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(hostCredPath); !os.IsNotExist(err) {
		t.Fatalf("expected host Antigravity credential removed on logout")
	}
	p1After, ok := store.Get(types.RuntimeAntigravity, p1ID)
	if !ok || p1After.AuthStatus != types.AuthSignedOut || p1After.HasSnapshot {
		t.Fatalf("expected Account 1 marked signed-out after logout, got %+v", p1After)
	}
}

func TestAutoSwitchPriorityAndQuota(t *testing.T) {
	dataDir := t.TempDir()
	fakeHome := t.TempDir()
	store := discovery.NewAgentProfileStore(dataDir)
	store.HomeDir = fakeHome

	hostCredPath, err := discovery.HostAuthFilePath(types.RuntimeAntigravity, fakeHome)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(hostCredPath), 0o700); err != nil {
		t.Fatal(err)
	}

	// Capture 3 Antigravity accounts
	for _, acc := range []struct {
		email string
		tok   string
	}{
		{"a1@gmail.com", "tok-1"},
		{"a2@gmail.com", "tok-2"},
		{"a3@gmail.com", "tok-3"},
	} {
		if err := os.WriteFile(hostCredPath, makeFakeAntigravityKeychainPayload(acc.email, acc.tok), 0o600); err != nil {
			t.Fatal(err)
		}
		store.AutoScanAndLink(types.RuntimeAntigravity)
	}

	profs := store.List(types.RuntimeAntigravity)
	if len(profs) != 3 {
		t.Fatalf("expected 3 profiles, got %d", len(profs))
	}
	id1, id2, id3 := profs[0].ID, profs[1].ID, profs[2].ID // active is id3

	// Reorder priority: id2 first, id1 second, id3 third
	if err := store.Reorder(types.RuntimeAntigravity, []string{id2, id1, id3}); err != nil {
		t.Fatal(err)
	}
	reordered := store.List(types.RuntimeAntigravity)
	if reordered[0].ID != id2 || reordered[1].ID != id1 || reordered[2].ID != id3 {
		t.Fatalf("unexpected order: %+v", reordered)
	}

	// Mark id2 as exhausted (7d = 100%)
	futureReset := time.Now().Add(24 * time.Hour).Unix()
	store.SyncLimits(types.RuntimeAntigravity, id2, []types.AgentUsageLimit{
		{ID: "gemini-weekly", Label: "Gemini 7d", UsedPercent: 100, WindowMinutes: 10080, ResetsAt: futureReset},
		{ID: "gemini-5h", Label: "Gemini 5h", UsedPercent: 10, WindowMinutes: 300, ResetsAt: futureReset},
	})

	// Enable auto-switch
	if err := store.SetAutoSwitch(types.RuntimeAntigravity, true); err != nil {
		t.Fatal(err)
	}
	if !store.AutoSwitchEnabled(types.RuntimeAntigravity) {
		t.Fatalf("expected auto-switch enabled")
	}

	// Active id3 hits 100% on 5h -> should skip exhausted id2 and auto-switch to id1
	store.SyncLimits(types.RuntimeAntigravity, id3, []types.AgentUsageLimit{
		{ID: "gemini-weekly", Label: "Gemini 7d", UsedPercent: 20, WindowMinutes: 10080, ResetsAt: futureReset},
		{ID: "gemini-5h", Label: "Gemini 5h", UsedPercent: 100, WindowMinutes: 300, ResetsAt: futureReset},
	})
	if gotActive := store.ActiveProfileID(types.RuntimeAntigravity); gotActive != id1 {
		t.Fatalf("expected auto-switch to id1 (%s), got %s", id1, gotActive)
	}

	// Test SortOptimal: healthy active account (id1) comes first, then healthy accounts by earliest 7d reset (id3),
	// with exhausted 100% accounts (id2) demoted below healthy accounts.
	now := time.Now()
	store.SyncLimits(types.RuntimeAntigravity, id1, []types.AgentUsageLimit{
		{ID: "gemini-weekly", Label: "Gemini 7d", UsedPercent: 10, WindowMinutes: 10080, ResetsAt: now.Add(72 * time.Hour).Unix()},
	})
	store.SyncLimits(types.RuntimeAntigravity, id2, []types.AgentUsageLimit{
		{ID: "gemini-weekly", Label: "Gemini 7d", UsedPercent: 100, WindowMinutes: 10080, ResetsAt: now.Add(24 * time.Hour).Unix()},
	})
	store.SyncLimits(types.RuntimeAntigravity, id3, []types.AgentUsageLimit{
		{ID: "gemini-weekly", Label: "Gemini 7d", UsedPercent: 50, WindowMinutes: 10080, ResetsAt: now.Add(48 * time.Hour).Unix()},
	})
	if err := store.SortOptimal(types.RuntimeAntigravity); err != nil {
		t.Fatal(err)
	}
	opt := store.List(types.RuntimeAntigravity)
	if opt[0].ID != id1 || opt[1].ID != id3 || opt[2].ID != id2 {
		t.Fatalf("expected optimal order [id1, id3, id2], got [%s, %s, %s]", opt[0].ID, opt[1].ID, opt[2].ID)
	}
}
