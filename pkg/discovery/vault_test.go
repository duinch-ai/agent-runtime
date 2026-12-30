package discovery

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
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
	origWrite := darwinKeychainWriteAccount
	origDelete := darwinKeychainDeleteAccount
	t.Cleanup(func() {
		darwinKeychainReadAccount = origRead
		darwinKeychainWriteAccount = origWrite
		darwinKeychainDeleteAccount = origDelete
	})

	darwinKeychainReadAccount = func(service, account string) []byte {
		if v, ok := fakeKeychain[kcKey(service, account)]; ok {
			cp := make([]byte, len(v))
			copy(cp, v)
			return cp
		}
		return nil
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
