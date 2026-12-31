package discovery

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/duinch-ai/agent-runtime/pkg/types"
)

func makeTestAgyPayload(email, token string, unified bool, withExpiresIn bool) []byte {
	tok := map[string]any{"access_token": token}
	if withExpiresIn {
		tok["expires_in"] = 3599
	}
	doc := map[string]any{
		"token":          tok,
		"auth_method":    "consumer",
		"id_token_email": email,
		"writer_id":      "test-writer",
	}
	if unified {
		doc["unified"] = true
	}
	raw, _ := json.Marshal(doc)
	return []byte("go-keyring-base64:" + base64.StdEncoding.EncodeToString(raw))
}

func TestIsLegacyAntigravityPayload(t *testing.T) {
	trueUnified := makeTestAgyPayload("unified@gmail.com", "tok-u", true, false)
	if isLegacyAntigravityPayload(trueUnified) {
		t.Fatalf("expected true unified payload not to be flagged as legacy")
	}
	legacy := makeTestAgyPayload("legacy@gmail.com", "tok-l", false, true)
	if !isLegacyAntigravityPayload(legacy) {
		t.Fatalf("expected legacy payload to be flagged as legacy")
	}
	poisonedUnified := makeTestAgyPayload("poisoned@gmail.com", "tok-p", true, true)
	if !isLegacyAntigravityPayload(poisonedUnified) {
		t.Fatalf("expected poisoned promoted unified payload (with expires_in) to be flagged as legacy")
	}
}

func TestAntigravityUnifiedKeychainAutoScanSwitchAndLegacyPromote(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("darwin keychain path only executes when runtime.GOOS == darwin")
	}

	fakeKeychain := make(map[string][]byte)
	kcKey := func(svc, acc string) string { return svc + "\x00" + acc }

	origRead := darwinKeychainReadAccount
	origReadErr := darwinKeychainReadAccountErr
	origWrite := darwinKeychainWriteAccount
	origDelete := darwinKeychainDeleteAccount
	t.Cleanup(func() {
		darwinKeychainReadAccount = origRead
		darwinKeychainReadAccountErr = origReadErr
		darwinKeychainWriteAccount = origWrite
		darwinKeychainDeleteAccount = origDelete
	})

	darwinKeychainReadAccountErr = func(service, account string) ([]byte, error) {
		if v, ok := fakeKeychain[kcKey(service, account)]; ok {
			cp := make([]byte, len(v))
			copy(cp, v)
			return cp, nil
		}
		return nil, errKeychainItemNotFound
	}
	darwinKeychainReadAccount = func(service, account string) []byte {
		raw, _ := darwinKeychainReadAccountErr(service, account)
		return raw
	}
	darwinKeychainWriteAccount = func(service, account string, secret []byte) error {
		cp := make([]byte, len(secret))
		copy(cp, secret)
		fakeKeychain[kcKey(service, account)] = cp
		return nil
	}
	darwinKeychainDeleteAccount = func(service, account string) {
		delete(fakeKeychain, kcKey(service, account))
	}

	// Isolate HOME so ensureAntigravityUnifiedMarker does not touch the developer's real ~/.gemini.
	t.Setenv("HOME", t.TempDir())
	dataDir := t.TempDir()
	store := NewAgentProfileStore(dataDir)

	// 1. Account 1 signed in via antigravity-unified (no legacy keys present).
	acc1 := makeTestAgyPayload("one@gmail.com", "tok-1", true, false)
	fakeKeychain[kcKey(agyKeychainService, agyKeychainUnifiedAccount)] = acc1

	store.AutoScanAndLink(types.RuntimeAntigravity)
	profs := store.List(types.RuntimeAntigravity)
	if len(profs) != 1 || profs[0].Account != "one@gmail.com" || !profs[0].HasSnapshot || !profs[0].Active {
		t.Fatalf("expected active unified profile one@gmail.com, got %+v", profs)
	}
	p1ID := profs[0].ID

	// 2. User switches Antigravity account on host -> antigravity-unified updated to Account 2.
	acc2 := makeTestAgyPayload("two@gmail.com", "tok-2", true, false)
	fakeKeychain[kcKey(agyKeychainService, agyKeychainUnifiedAccount)] = acc2

	store.AutoScanAndLink(types.RuntimeAntigravity)
	profs = store.List(types.RuntimeAntigravity)
	if len(profs) != 2 {
		t.Fatalf("expected 2 profiles after host account switch, got %d: %+v", len(profs), profs)
	}
	active := store.ActiveProfile(types.RuntimeAntigravity)
	if active == nil || active.Account != "two@gmail.com" {
		t.Fatalf("expected active profile switched to two@gmail.com, got %+v", active)
	}

	// 3. Switch back to Account 1 from Agent Runtime -> antigravity-unified restored to tok-1.
	if _, err := store.Switch(types.RuntimeAntigravity, p1ID); err != nil {
		t.Fatal(err)
	}
	gotUnified := fakeKeychain[kcKey(agyKeychainService, agyKeychainUnifiedAccount)]
	if !bytes.Equal(gotUnified, acc1) {
		t.Fatalf("expected antigravity-unified restored to acc1, got %q", string(gotUnified))
	}

	// 4. Legacy snapshot profile (only keychain-antigravity.dat) switched while host uses unified:
	// must reject instead of promoting an incompatible OAuth client token, and keep host keychain intact.
	legacyDir := filepath.Join(dataDir, "legacy-snap")
	if err := os.MkdirAll(legacyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	legacyRaw := makeTestAgyPayload("legacy@gmail.com", "tok-legacy", false, true)
	if err := os.WriteFile(ProfileAuthFilePath(types.RuntimeAntigravity, legacyDir), legacyRaw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := LinkProfileToHost(types.RuntimeAntigravity, legacyDir, ""); err == nil {
		t.Fatalf("expected LinkProfileToHost to reject legacy-only snapshot when host uses unified auth")
	}
	if !bytes.Equal(fakeKeychain[kcKey(agyKeychainService, agyKeychainUnifiedAccount)], acc1) {
		t.Fatalf("expected host antigravity-unified to remain intact after rejected legacy switch")
	}

	// 4b. Poisoned unified snapshot (previously promoted from legacy, containing token.expires_in):
	// must also reject and leave host keychain intact.
	poisonedDir := filepath.Join(dataDir, "poisoned-snap")
	if err := os.MkdirAll(poisonedDir, 0o700); err != nil {
		t.Fatal(err)
	}
	poisonedRaw := makeTestAgyPayload("poisoned@gmail.com", "tok-poisoned", true, true)
	if err := os.WriteFile(filepath.Join(poisonedDir, agyUnifiedVaultFile), poisonedRaw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := LinkProfileToHost(types.RuntimeAntigravity, poisonedDir, ""); err == nil {
		t.Fatalf("expected LinkProfileToHost to reject poisoned legacy-promoted unified snapshot")
	}
	if !bytes.Equal(fakeKeychain[kcKey(agyKeychainService, agyKeychainUnifiedAccount)], acc1) {
		t.Fatalf("expected host antigravity-unified to remain intact after rejected poisoned switch")
	}

	// 5. Logout clears antigravity-unified as well as legacy keys.
	fakeKeychain[kcKey(agyKeychainService, agyKeychainUnifiedAccount)] = acc1
	if err := store.Logout(types.RuntimeAntigravity, p1ID); err != nil {
		t.Fatal(err)
	}
	if len(fakeKeychain[kcKey(agyKeychainService, agyKeychainUnifiedAccount)]) != 0 {
		t.Fatalf("expected antigravity-unified cleared on logout")
	}
	if len(fakeKeychain[kcKey(agyKeychainService, agyKeychainAccount)]) != 0 {
		t.Fatalf("expected legacy antigravity cleared on logout")
	}
}

func TestAntigravityPrepareLoginPreservesLiveKeychainAndCancelsCleanly(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("darwin keychain path only executes when runtime.GOOS == darwin")
	}

	fakeKeychain := make(map[string][]byte)
	kcKey := func(svc, acc string) string { return svc + "\x00" + acc }

	origRead := darwinKeychainReadAccount
	origReadErr := darwinKeychainReadAccountErr
	origWrite := darwinKeychainWriteAccount
	origDelete := darwinKeychainDeleteAccount
	t.Cleanup(func() {
		darwinKeychainReadAccount = origRead
		darwinKeychainReadAccountErr = origReadErr
		darwinKeychainWriteAccount = origWrite
		darwinKeychainDeleteAccount = origDelete
	})

	darwinKeychainReadAccountErr = func(service, account string) ([]byte, error) {
		if v, ok := fakeKeychain[kcKey(service, account)]; ok {
			cp := make([]byte, len(v))
			copy(cp, v)
			return cp, nil
		}
		return nil, errKeychainItemNotFound
	}
	darwinKeychainReadAccount = func(service, account string) []byte {
		raw, _ := darwinKeychainReadAccountErr(service, account)
		return raw
	}
	darwinKeychainWriteAccount = func(service, account string, secret []byte) error {
		cp := make([]byte, len(secret))
		copy(cp, secret)
		fakeKeychain[kcKey(service, account)] = cp
		return nil
	}
	darwinKeychainDeleteAccount = func(service, account string) {
		delete(fakeKeychain, kcKey(service, account))
	}

	t.Setenv("HOME", t.TempDir())
	dataDir := t.TempDir()
	store := NewAgentProfileStore(dataDir)

	// Account 1 is signed in and active (shared with Antigravity Desktop App).
	acc1 := makeTestAgyPayload("one@gmail.com", "tok-1", true, false)
	fakeKeychain[kcKey(agyKeychainService, agyKeychainUnifiedAccount)] = acc1
	store.AutoScanAndLink(types.RuntimeAntigravity)
	p1 := store.ActiveProfile(types.RuntimeAntigravity)
	if p1 == nil || p1.Account != "one@gmail.com" {
		t.Fatalf("expected active profile one@gmail.com, got %+v", p1)
	}

	// User creates a brand-new profile with Activate=true (UI default) and initiates login.
	p2, err := store.Create(types.RuntimeAntigravity, types.CreateLoginProfileRequest{
		Label:    "Personal",
		Activate: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.PrepareLogin(types.RuntimeAntigravity, p2.ID); err != nil {
		t.Fatal(err)
	}

	// 1. Live host keychain MUST remain intact so Antigravity Desktop App does NOT sign out.
	if got := fakeKeychain[kcKey(agyKeychainService, agyKeychainUnifiedAccount)]; !bytes.Equal(got, acc1) {
		t.Fatalf("PrepareLogin must not delete live antigravity-unified keychain; got %q", string(got))
	}

	// 2. Concurrent AutoScanAndLink while login is in progress must not sign out or corrupt p1.
	store.AutoScanAndLink(types.RuntimeAntigravity)
	gotP1, ok := store.Get(types.RuntimeAntigravity, p1.ID)
	if !ok || !gotP1.HasSnapshot || gotP1.AuthStatus != types.AuthSignedIn {
		t.Fatalf("AutoScanAndLink during login must preserve p1, got %+v", gotP1)
	}

	// 3. If login is canceled/fails, p2 must NOT steal acc1, live keychain stays acc1, and active reverts to p1.
	store.FinalizeLoginWithStatus(types.RuntimeAntigravity, p2.ID, false)
	if got := fakeKeychain[kcKey(agyKeychainService, agyKeychainUnifiedAccount)]; !bytes.Equal(got, acc1) {
		t.Fatalf("canceled login must keep live antigravity-unified as acc1, got %q", string(got))
	}
	gotP2, _ := store.Get(types.RuntimeAntigravity, p2.ID)
	if gotP2.HasSnapshot || gotP2.Account != "" {
		t.Fatalf("canceled login must not capture previous account into p2, got %+v", gotP2)
	}
	active := store.ActiveProfile(types.RuntimeAntigravity)
	if active == nil || active.ID != p1.ID {
		t.Fatalf("canceled login must revert active profile to p1 (%s), got %+v", p1.ID, active)
	}
}

func TestAntigravityLoginNonActiveRestoresHostWithoutClearing(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("darwin keychain path only executes when runtime.GOOS == darwin")
	}

	fakeKeychain := make(map[string][]byte)
	kcKey := func(svc, acc string) string { return svc + "\x00" + acc }

	origRead := darwinKeychainReadAccount
	origReadErr := darwinKeychainReadAccountErr
	origWrite := darwinKeychainWriteAccount
	origDelete := darwinKeychainDeleteAccount
	t.Cleanup(func() {
		darwinKeychainReadAccount = origRead
		darwinKeychainReadAccountErr = origReadErr
		darwinKeychainWriteAccount = origWrite
		darwinKeychainDeleteAccount = origDelete
	})

	darwinKeychainReadAccountErr = func(service, account string) ([]byte, error) {
		if v, ok := fakeKeychain[kcKey(service, account)]; ok {
			cp := make([]byte, len(v))
			copy(cp, v)
			return cp, nil
		}
		return nil, errKeychainItemNotFound
	}
	darwinKeychainReadAccount = func(service, account string) []byte {
		raw, _ := darwinKeychainReadAccountErr(service, account)
		return raw
	}
	darwinKeychainWriteAccount = func(service, account string, secret []byte) error {
		cp := make([]byte, len(secret))
		copy(cp, secret)
		fakeKeychain[kcKey(service, account)] = cp
		return nil
	}
	darwinKeychainDeleteAccount = func(service, account string) {
		delete(fakeKeychain, kcKey(service, account))
	}

	t.Setenv("HOME", t.TempDir())
	dataDir := t.TempDir()
	store := NewAgentProfileStore(dataDir)

	// Host has acc1 signed in under System Default (no active custom profile yet).
	acc1 := makeTestAgyPayload("sys@gmail.com", "tok-sys", true, false)
	fakeKeychain[kcKey(agyKeychainService, agyKeychainUnifiedAccount)] = acc1

	// Create non-active profile p2, prepare login, simulate OAuth writing acc2, then finalize.
	p2, err := store.Create(types.RuntimeAntigravity, types.CreateLoginProfileRequest{
		Label:    "Secondary",
		Activate: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.PrepareLogin(types.RuntimeAntigravity, p2.ID); err != nil {
		t.Fatal(err)
	}
	acc2 := makeTestAgyPayload("two@gmail.com", "tok-2", true, false)
	fakeKeychain[kcKey(agyKeychainService, agyKeychainUnifiedAccount)] = acc2
	store.FinalizeLoginWithStatus(types.RuntimeAntigravity, p2.ID, true)

	// p2 must have captured acc2, and host keychain MUST be restored to acc1 (NOT cleared!).
	gotP2, _ := store.Get(types.RuntimeAntigravity, p2.ID)
	if !gotP2.HasSnapshot || gotP2.Account != "two@gmail.com" {
		t.Fatalf("expected p2 to capture two@gmail.com, got %+v", gotP2)
	}
	if got := fakeKeychain[kcKey(agyKeychainService, agyKeychainUnifiedAccount)]; !bytes.Equal(got, acc1) {
		t.Fatalf("expected host keychain restored to sys@gmail.com (not wiped), got %q", string(got))
	}
}

func TestAntigravityTransientKeychainReadErrorDoesNotSignOut(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("darwin keychain path only executes when runtime.GOOS == darwin")
	}

	fakeKeychain := make(map[string][]byte)
	kcKey := func(svc, acc string) string { return svc + "\x00" + acc }
	simulateLockedKeychain := false

	origRead := darwinKeychainReadAccount
	origReadErr := darwinKeychainReadAccountErr
	origWrite := darwinKeychainWriteAccount
	origDelete := darwinKeychainDeleteAccount
	t.Cleanup(func() {
		darwinKeychainReadAccount = origRead
		darwinKeychainReadAccountErr = origReadErr
		darwinKeychainWriteAccount = origWrite
		darwinKeychainDeleteAccount = origDelete
	})

	darwinKeychainReadAccount = func(service, account string) []byte {
		if simulateLockedKeychain {
			return nil
		}
		if v, ok := fakeKeychain[kcKey(service, account)]; ok {
			cp := make([]byte, len(v))
			copy(cp, v)
			return cp
		}
		return nil
	}
	darwinKeychainReadAccountErr = func(service, account string) ([]byte, error) {
		if simulateLockedKeychain {
			return nil, errors.New("keychain locked (errSecInteractionNotAllowed)")
		}
		if v, ok := fakeKeychain[kcKey(service, account)]; ok {
			cp := make([]byte, len(v))
			copy(cp, v)
			return cp, nil
		}
		return nil, errKeychainItemNotFound
	}
	darwinKeychainWriteAccount = func(service, account string, secret []byte) error {
		cp := make([]byte, len(secret))
		copy(cp, secret)
		fakeKeychain[kcKey(service, account)] = cp
		return nil
	}
	darwinKeychainDeleteAccount = func(service, account string) {
		delete(fakeKeychain, kcKey(service, account))
	}

	t.Setenv("HOME", t.TempDir())
	dataDir := t.TempDir()
	store := NewAgentProfileStore(dataDir)

	acc1 := makeTestAgyPayload("one@gmail.com", "tok-1", true, false)
	fakeKeychain[kcKey(agyKeychainService, agyKeychainUnifiedAccount)] = acc1
	store.AutoScanAndLink(types.RuntimeAntigravity)
	p1 := store.ActiveProfile(types.RuntimeAntigravity)
	if p1 == nil || !p1.HasSnapshot {
		t.Fatalf("expected active profile with snapshot, got %+v", p1)
	}

	// Simulate macOS keychain temporarily locked / timed out during sleep.
	simulateLockedKeychain = true
	store.AutoScanAndLink(types.RuntimeAntigravity)

	// Must NOT sign out p1 or delete host keychain!
	gotP1, _ := store.Get(types.RuntimeAntigravity, p1.ID)
	if !gotP1.HasSnapshot || gotP1.AuthStatus != types.AuthSignedIn {
		t.Fatalf("transient keychain read error must not sign out profile, got %+v", gotP1)
	}
	if !bytes.Equal(fakeKeychain[kcKey(agyKeychainService, agyKeychainUnifiedAccount)], acc1) {
		t.Fatalf("transient keychain read error must not delete host keychain")
	}
}
