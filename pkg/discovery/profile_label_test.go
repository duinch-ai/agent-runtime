package discovery

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/duinch-ai/agent-runtime/pkg/types"
)

func TestLoadMigratesLegacyEmailLabel(t *testing.T) {
	dir := t.TempDir()
	data := profilesFile{Version: 1, Profiles: []types.AgentLoginProfile{
		{ID: "a", Runtime: types.RuntimeAntigravity, Label: "Me@Gmail.com", Account: "me@gmail.com"},
		{ID: "b", Runtime: types.RuntimeAntigravity, Label: "Work", Account: "w@x.com"},
	}}
	raw, _ := json.Marshal(data)
	if err := os.WriteFile(filepath.Join(dir, "agent-profiles.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	s := NewAgentProfileStore(dir)
	if err := s.Load(); err != nil {
		t.Fatal(err)
	}
	if s.profiles[0].Label != "" || s.profiles[0].Account != "me@gmail.com" {
		t.Fatalf("legacy duplicate label not cleared: %+v", s.profiles[0])
	}
	if s.profiles[1].Label != "Work" || s.profiles[1].Account != "w@x.com" {
		t.Fatalf("user label must be preserved: %+v", s.profiles[1])
	}
}

func TestUpdateLabelKeepsAccountAndAllowsClearing(t *testing.T) {
	s := NewAgentProfileStore(t.TempDir())
	s.profiles = []types.AgentLoginProfile{
		{ID: "a", Runtime: types.RuntimeAntigravity, Account: "me@gmail.com"},
		{ID: "n", Runtime: types.RuntimeAntigravity, Label: "Pending"},
	}
	l := "Personal"
	p, err := s.Update(types.RuntimeAntigravity, "a", types.UpdateLoginProfileRequest{Label: &l})
	if err != nil || p.Label != "Personal" || p.Account != "me@gmail.com" {
		t.Fatalf("rename: %+v %v", p, err)
	}
	empty := ""
	p, err = s.Update(types.RuntimeAntigravity, "a", types.UpdateLoginProfileRequest{Label: &empty})
	if err != nil || p.Label != "" || p.Account != "me@gmail.com" {
		t.Fatalf("clear label: %+v %v", p, err)
	}
	if _, err := s.Update(types.RuntimeAntigravity, "n", types.UpdateLoginProfileRequest{Label: &empty}); err == nil {
		t.Fatal("profile without account must keep a label")
	}
	if got := ProfileDisplayName(p); got != "me@gmail.com" {
		t.Fatalf("display name = %q", got)
	}
}

func TestDuplicateAccountNewestOverwritesOlder(t *testing.T) {
	s := NewAgentProfileStore(t.TempDir())
	rt := types.RuntimeAntigravity
	s.profiles = []types.AgentLoginProfile{
		{ID: "old", Runtime: rt, Account: "Me@Gmail.com", Label: "Work", LastLoginAt: "2026-01-01T00:00:00Z"},
		{ID: "mid", Runtime: rt, Account: "other@x.com"},
		{ID: "new", Runtime: rt, Account: "me@gmail.com", LastLoginAt: "2026-02-01T00:00:00Z", Fingerprint: "fp2"},
	}
	s.activeProfiles[rt] = "old"
	snap := s.snapshotLocked()
	if len(snap.Profiles) != 2 || snap.Profiles[0].ID != "new" || snap.Profiles[1].ID != "mid" {
		t.Fatalf("unexpected profiles: %+v", snap.Profiles)
	}
	if snap.Profiles[0].Label != "Work" || snap.Profiles[0].Fingerprint != "fp2" {
		t.Fatalf("newest must win and inherit label: %+v", snap.Profiles[0])
	}
	if snap.ActiveProfiles[rt] != "new" {
		t.Fatalf("active not moved: %v", snap.ActiveProfiles)
	}
}

func TestCreateAllowsEmptyLabelAndInsertsAtPositionZero(t *testing.T) {
	s := NewAgentProfileStore(t.TempDir())
	rt := types.RuntimeAntigravity
	first, err := s.Create(rt, types.CreateLoginProfileRequest{Label: "First"})
	if err != nil {
		t.Fatalf("create first: %v", err)
	}
	second, err := s.Create(rt, types.CreateLoginProfileRequest{})
	if err != nil {
		t.Fatalf("create empty label: %v", err)
	}
	if second.Label != "" {
		t.Fatalf("expected empty label, got %q", second.Label)
	}
	list := s.List(rt)
	if len(list) != 2 || list[0].ID != second.ID || list[1].ID != first.ID {
		t.Fatalf("expected new profile at index 0, got %+v", list)
	}
}

func TestLoadPrunesOrphanedEmptyProfiles(t *testing.T) {
	dir := t.TempDir()
	data := profilesFile{Version: 1, Profiles: []types.AgentLoginProfile{
		{ID: "ghost-1", Runtime: types.RuntimeAntigravity, AuthStatus: types.AuthUnknown},
		{ID: "ghost-2", Runtime: types.RuntimeAntigravity, AuthStatus: types.AuthSignedOut},
		{ID: "real-1", Runtime: types.RuntimeAntigravity, Account: "ok@gmail.com", AuthStatus: types.AuthSignedIn, HasSnapshot: true},
	}}
	raw, _ := json.Marshal(data)
	if err := os.WriteFile(filepath.Join(dir, "agent-profiles.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	s := NewAgentProfileStore(dir)
	if err := s.Load(); err != nil {
		t.Fatal(err)
	}
	if len(s.profiles) != 1 || s.profiles[0].ID != "real-1" {
		t.Fatalf("expected orphaned empty profiles pruned, got %+v", s.profiles)
	}
}
