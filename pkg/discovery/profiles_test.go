package discovery

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/duinch-ai/agent-runtime/pkg/types"
)

func TestSortOptimal(t *testing.T) {
	now := time.Now().Unix()
	store := NewAgentProfileStore(filepath.Join(t.TempDir(), "profiles.json"))

	store.profiles = []types.AgentLoginProfile{
		{
			ID:          "exhausted-early",
			Runtime:     types.RuntimeAntigravity,
			Label:       "chungnh33@gmail.com",
			AuthStatus:  types.AuthSignedIn,
			HasSnapshot: true,
			Limits: []types.AgentUsageLimit{
				{ID: "gemini-7d", Label: "Gemini 7d", WindowMinutes: 10080, UsedPercent: 100, ResetsAt: now + 4*86400},
				{ID: "gemini-5h", Label: "Gemini 5h", WindowMinutes: 300, UsedPercent: 0, ResetsAt: now + 3600},
			},
		},
		{
			ID:          "signed-out",
			Runtime:     types.RuntimeAntigravity,
			Label:       "aaa-signedout@gmail.com",
			AuthStatus:  types.AuthSignedOut,
			HasSnapshot: false,
		},
		{
			ID:          "healthy-later-b",
			Runtime:     types.RuntimeAntigravity,
			Label:       "chungnh3396@gmail.com",
			AuthStatus:  types.AuthSignedIn,
			HasSnapshot: true,
			Limits: []types.AgentUsageLimit{
				{ID: "gemini-7d", Label: "Gemini 7d", WindowMinutes: 10080, UsedPercent: 53, ResetsAt: now + 6*86400 + 21600},
				{ID: "gemini-5h", Label: "Gemini 5h", WindowMinutes: 300, UsedPercent: 0},
			},
		},
		{
			ID:          "healthy-later-a",
			Runtime:     types.RuntimeAntigravity,
			Label:       "chung3396@gmail.com",
			AuthStatus:  types.AuthSignedIn,
			HasSnapshot: true,
			Limits: []types.AgentUsageLimit{
				{ID: "gemini-7d", Label: "Gemini 7d", WindowMinutes: 10080, UsedPercent: 53, ResetsAt: now + 6*86400 + 21600},
				{ID: "gemini-5h", Label: "Gemini 5h", WindowMinutes: 300, UsedPercent: 0},
			},
		},
		{
			ID:          "healthy-earlier",
			Runtime:     types.RuntimeAntigravity,
			Label:       "nchung.dev@gmail.com",
			AuthStatus:  types.AuthSignedIn,
			HasSnapshot: true,
			Limits: []types.AgentUsageLimit{
				{ID: "gemini-7d", Label: "Gemini 7d", WindowMinutes: 10080, UsedPercent: 99, ResetsAt: now + 6*86400},
				{ID: "gemini-5h", Label: "Gemini 5h", WindowMinutes: 300, UsedPercent: 91, ResetsAt: now + 7200},
				// Secondary hidden limit is exhausted and has an earlier reset; must not demote or scramble primary order.
				{ID: "claude-7d", Label: "Claude 7d", WindowMinutes: 10080, UsedPercent: 100, ResetsAt: now + 2*86400},
			},
		},
		{
			ID:          "exhausted-later",
			Runtime:     types.RuntimeAntigravity,
			Label:       "zzz-exhausted@gmail.com",
			AuthStatus:  types.AuthSignedIn,
			HasSnapshot: true,
			Limits: []types.AgentUsageLimit{
				{ID: "gemini-7d", Label: "Gemini 7d", WindowMinutes: 10080, UsedPercent: 100, ResetsAt: now + 5*86400},
			},
		},
	}

	if err := store.SortOptimal(types.RuntimeAntigravity); err != nil {
		t.Fatalf("SortOptimal failed: %v", err)
	}

	got := make([]string, 0, len(store.profiles))
	for _, p := range store.profiles {
		got = append(got, p.ID)
	}
	want := []string{
		"healthy-earlier", // available, resets soonest (Jan 6 12:33)
		"healthy-later-a", // available, resets later (Jan 6 18:28), label a < b
		"healthy-later-b", // available, resets later (Jan 6 18:28)
		"exhausted-early", // exhausted 100%, recovers sooner (+4d)
		"exhausted-later", // exhausted 100%, recovers later (+5d)
		"signed-out",      // unusable
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("index %d: got %v, want %v", i, got, want)
		}
	}
}

func TestSortOptimalExpired100TreatedAsAvailableAndLowerUsageWinsTie(t *testing.T) {
	now := time.Now().Unix()
	store := NewAgentProfileStore(filepath.Join(t.TempDir(), "profiles.json"))

	sameReset := now + 5*86400
	store.profiles = []types.AgentLoginProfile{
		{
			ID:          "high-usage",
			Runtime:     types.RuntimeCodex,
			Label:       "a-high",
			AuthStatus:  types.AuthSignedIn,
			HasSnapshot: true,
			Limits: []types.AgentUsageLimit{
				{ID: "7d", Label: "7d", WindowMinutes: 10080, UsedPercent: 85, ResetsAt: sameReset},
			},
		},
		{
			ID:          "low-usage",
			Runtime:     types.RuntimeCodex,
			Label:       "b-low",
			AuthStatus:  types.AuthSignedIn,
			HasSnapshot: true,
			Limits: []types.AgentUsageLimit{
				{ID: "7d", Label: "7d", WindowMinutes: 10080, UsedPercent: 20, ResetsAt: sameReset},
			},
		},
		{
			ID:          "expired-100",
			Runtime:     types.RuntimeCodex,
			Label:       "c-expired",
			AuthStatus:  types.AuthSignedIn,
			HasSnapshot: true,
			Limits: []types.AgentUsageLimit{
				// 100% but already passed ResetsAt => treated as available (not exhausted), no future reset.
				{ID: "7d", Label: "7d", WindowMinutes: 10080, UsedPercent: 100, ResetsAt: now - 60},
			},
		},
		{
			ID:          "still-exhausted",
			Runtime:     types.RuntimeCodex,
			Label:       "d-exhausted",
			AuthStatus:  types.AuthSignedIn,
			HasSnapshot: true,
			Limits: []types.AgentUsageLimit{
				{ID: "7d", Label: "7d", WindowMinutes: 10080, UsedPercent: 100, ResetsAt: now + 3600},
			},
		},
	}

	if err := store.SortOptimal(types.RuntimeCodex); err != nil {
		t.Fatalf("SortOptimal failed: %v", err)
	}

	want := []string{"low-usage", "high-usage", "expired-100", "still-exhausted"}
	for i, w := range want {
		if store.profiles[i].ID != w {
			t.Fatalf("index %d: got %s, want %s", i, store.profiles[i].ID, w)
		}
	}
}

func TestSortOptimalPinsHealthyActiveAndListReSortsLive(t *testing.T) {
	now := time.Now().Unix()
	store := NewAgentProfileStore(filepath.Join(t.TempDir(), "profiles.json"))
	store.smartSort[types.RuntimeAntigravity] = true
	store.activeProfiles[types.RuntimeAntigravity] = "active-healthy"

	// Intentionally store in stale order (exhausted first).
	store.profiles = []types.AgentLoginProfile{
		{
			ID:          "exhausted",
			Runtime:     types.RuntimeAntigravity,
			Label:       "chungnh33@gmail.com",
			AuthStatus:  types.AuthSignedIn,
			HasSnapshot: true,
			Limits: []types.AgentUsageLimit{
				{ID: "gemini-7d", Label: "Gemini 7d", WindowMinutes: 10080, UsedPercent: 100, ResetsAt: now + 4*86400},
			},
		},
		{
			ID:          "healthy-earlier",
			Runtime:     types.RuntimeAntigravity,
			Label:       "nchung.dev@gmail.com",
			AuthStatus:  types.AuthSignedIn,
			HasSnapshot: true,
			Limits: []types.AgentUsageLimit{
				{ID: "gemini-7d", Label: "Gemini 7d", WindowMinutes: 10080, UsedPercent: 98, ResetsAt: now + 6*86400},
			},
		},
		{
			ID:          "active-healthy",
			Runtime:     types.RuntimeAntigravity,
			Label:       "chung3396@gmail.com",
			AuthStatus:  types.AuthSignedIn,
			HasSnapshot: true,
			Limits: []types.AgentUsageLimit{
				{ID: "gemini-7d", Label: "Gemini 7d", WindowMinutes: 10080, UsedPercent: 53, ResetsAt: now + 6*86400 + 21600},
			},
		},
	}

	listed := store.List(types.RuntimeAntigravity)
	want := []string{"active-healthy", "healthy-earlier", "exhausted"}
	for i, w := range want {
		if listed[i].ID != w {
			t.Fatalf("healthy active index %d: got %s, want %s", i, listed[i].ID, w)
		}
	}

	// If active account becomes exhausted, it must drop below healthy accounts.
	store.activeProfiles[types.RuntimeAntigravity] = "exhausted"
	listed = store.List(types.RuntimeAntigravity)
	wantExhaustedActive := []string{"healthy-earlier", "active-healthy", "exhausted"}
	for i, w := range wantExhaustedActive {
		if listed[i].ID != w {
			t.Fatalf("exhausted active index %d: got %s, want %s", i, listed[i].ID, w)
		}
	}
}
