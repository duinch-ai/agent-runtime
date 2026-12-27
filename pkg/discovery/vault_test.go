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

func makeTestAgyPayload(email, token string, unified bool) []byte {
	doc := map[string]any{
		"token":          map[string]string{"access_token": token},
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

func TestPromoteAntigravityPayloadToUnified(t *testing.T) {
	legacy := makeTestAgyPayload("legacy@gmail.com", "tok-legacy", false)
	promoted := promoteAntigravityPayloadToUnified(legacy)

	const prefix = "go-keyring-base64:"
	if !bytes.HasPrefix(promoted, []byte(prefix)) {
		t.Fatalf("expected go-keyring-base64 prefix, got %q", string(promoted))
	}
	decoded, err := base64.StdEncoding.DecodeString(string(promoted[len(prefix):]))
	if err != nil {
		t.Fatalf("decode promoted payload: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(decoded, &doc); err != nil {
		t.Fatalf("unmarshal promoted payload: %v", err)
	}
	if u, _ := doc["unified"].(bool); !u {
		t.Fatalf("expected unified=true in promoted payload, got %v", doc)
	}
	if email := parseAntigravityKeychainEmail(promoted); email != "legacy@gmail.com" {
		t.Fatalf("expected email preserved, got %q", email)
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
	acc1 := makeTestAgyPayload("one@gmail.com", "tok-1", true)
	fakeKeychain[kcKey(agyKeychainService, agyKeychainUnifiedAccount)] = acc1

	store.AutoScanAndLink(types.RuntimeAntigravity)
	profs := store.List(types.RuntimeAntigravity)
	if len(profs) != 1 || profs[0].Account != "one@gmail.com" || !profs[0].HasSnapshot || !profs[0].Active {
		t.Fatalf("expected active unified profile one@gmail.com, got %+v", profs)
	}
	p1ID := profs[0].ID

	// 2. User switches Antigravity account on host -> antigravity-unified updated to Account 2.
	acc2 := makeTestAgyPayload("two@gmail.com", "tok-2", true)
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
	// must promote into antigravity-unified so modern agy/Antigravity sees the switch.
	legacyDir := filepath.Join(dataDir, "legacy-snap")
	if err := os.MkdirAll(legacyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	legacyRaw := makeTestAgyPayload("legacy@gmail.com", "tok-legacy", false)
	if err := os.WriteFile(ProfileAuthFilePath(types.RuntimeAntigravity, legacyDir), legacyRaw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := LinkProfileToHost(types.RuntimeAntigravity, legacyDir, ""); err != nil {
		t.Fatalf("LinkProfileToHost legacy snapshot failed: %v", err)
	}
	gotPromoted := fakeKeychain[kcKey(agyKeychainService, agyKeychainUnifiedAccount)]
	if parseAntigravityKeychainEmail(gotPromoted) != "legacy@gmail.com" {
		t.Fatalf("expected legacy snapshot promoted to antigravity-unified, got email=%q", parseAntigravityKeychainEmail(gotPromoted))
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
