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
