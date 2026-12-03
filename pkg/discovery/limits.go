package discovery

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"agent-runtime-go/pkg/drivers"
	"agent-runtime-go/pkg/process"
	"agent-runtime-go/pkg/types"
)

const limitsProbeTimeout = 8 * time.Second

// ProbeLimits fetches current subscription/account usage limits for supported CLIs.
// Failures are non-fatal and return nil so runtime discovery never blocks.
func ProbeLimits(
	ctx context.Context,
	binaryPath string,
	id types.AgentRuntimeID,
	auth types.AgentRuntimeAuth,
	env map[string]string,
	privateDir string,
	host types.ResolvedHostConfig,
) []types.AgentUsageLimit {
	probeCtx, cancel := context.WithTimeout(ctx, limitsProbeTimeout)
	defer cancel()

	switch id {
	case types.RuntimeClaudeCode:
		if auth.Status != types.AuthSignedIn || auth.Billing != types.BillingSubscription {
			return nil
		}
		return probeClaudeLimits(probeCtx, env)
	case types.RuntimeCodex:
		if auth.Status == types.AuthSignedOut {
			return nil
		}
		return probeCodexLimits(probeCtx, binaryPath, env, privateDir, host)
	default:
		return nil
	}
}

func probeClaudeLimits(ctx context.Context, env map[string]string) []types.AgentUsageLimit {
	token := readClaudeOAuthToken(env)
	if token == "" {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.anthropic.com/api/oauth/usage", nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("anthropic-beta", "oauth-2025-04-20")
	req.Header.Set("Accept", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}

	var payload struct {
		FiveHour *struct {
			Utilization float64 `json:"utilization"`
			ResetsAt    string  `json:"resets_at"`
		} `json:"five_hour"`
		SevenDay *struct {
			Utilization float64 `json:"utilization"`
			ResetsAt    string  `json:"resets_at"`
		} `json:"seven_day"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil
	}

	var limits []types.AgentUsageLimit
	if payload.FiveHour != nil {
		lim := types.AgentUsageLimit{
			ID:            "five_hour",
			Label:         "5-hour",
			UsedPercent:   clampPercent(payload.FiveHour.Utilization),
			WindowMinutes: 300,
		}
		if ts, err := time.Parse(time.RFC3339, payload.FiveHour.ResetsAt); err == nil {
			lim.ResetsAt = ts.Unix()
		}
		limits = append(limits, lim)
	}
	if payload.SevenDay != nil {
		lim := types.AgentUsageLimit{
			ID:            "seven_day",
			Label:         "Weekly",
			UsedPercent:   clampPercent(payload.SevenDay.Utilization),
			WindowMinutes: 10080,
		}
		if ts, err := time.Parse(time.RFC3339, payload.SevenDay.ResetsAt); err == nil {
			lim.ResetsAt = ts.Unix()
		}
		limits = append(limits, lim)
	}
	return limits
}

func readClaudeOAuthToken(env map[string]string) string {
	if tok := strings.TrimSpace(env["CLAUDE_CODE_OAUTH_TOKEN"]); tok != "" {
		return tok
	}
	if home, err := os.UserHomeDir(); err == nil {
		if raw, err := os.ReadFile(filepath.Join(home, ".claude", ".credentials.json")); err == nil {
			if tok := extractClaudeAccessToken(raw); tok != "" {
				return tok
			}
		}
	}
	if runtime.GOOS == "darwin" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "/usr/bin/security", "find-generic-password", "-s", "Claude Code-credentials", "-w").Output()
		if err == nil {
			if tok := extractClaudeAccessToken(out); tok != "" {
				return tok
			}
		}
	}
	return ""
}

func extractClaudeAccessToken(raw []byte) string {
	var parsed struct {
		ClaudeAiOauth *struct {
			AccessToken string `json:"accessToken"`
		} `json:"claudeAiOauth"`
		AccessToken string `json:"accessToken"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return ""
	}
	if parsed.ClaudeAiOauth != nil && parsed.ClaudeAiOauth.AccessToken != "" {
		return parsed.ClaudeAiOauth.AccessToken
	}
	return parsed.AccessToken
}

func probeCodexLimits(
	ctx context.Context,
	binaryPath string,
	env map[string]string,
	privateDir string,
	host types.ResolvedHostConfig,
) []types.AgentUsageLimit {
	srv, err := drivers.StartCodexAppServer(binaryPath, privateDir, env, process.JsonRpcHandlers{})
	if err != nil {
		return nil
	}
	defer func() { _ = srv.Stop() }()

	if _, err := srv.Initialize(ctx, host.AppID, host.AppVersion, limitsProbeTimeout); err != nil {
		return nil
	}
	res, err := srv.Request(ctx, "account/rateLimits/read", map[string]any{}, limitsProbeTimeout)
	if err != nil {
		return nil
	}
	rl := types.AsRecord(res["rateLimits"])
	if rl == nil {
		return nil
	}

	var limits []types.AgentUsageLimit
	appendWindow := func(id string, obj map[string]any) {
		if obj == nil {
			return
		}
		used, ok := obj["usedPercent"].(float64)
		if !ok {
			return
		}
		mins := types.AsInt(obj["windowDurationMins"])
		lim := types.AgentUsageLimit{
			ID:            id,
			Label:         formatWindowLabel(mins, id),
			UsedPercent:   clampPercent(used),
			WindowMinutes: mins,
		}
		if resets, ok := obj["resetsAt"].(float64); ok && resets > 0 {
			lim.ResetsAt = int64(resets)
		}
		limits = append(limits, lim)
	}
	appendWindow("primary", types.AsRecord(rl["primary"]))
	appendWindow("secondary", types.AsRecord(rl["secondary"]))
	return limits
}

func formatWindowLabel(mins int, fallback string) string {
	switch {
	case mins == 300:
		return "5-hour"
	case mins == 10080:
		return "Weekly"
	case mins == 43200:
		return "Monthly"
	case mins > 0 && mins%1440 == 0:
		return fmt.Sprintf("%d-day", mins/1440)
	case mins > 0 && mins%60 == 0:
		return fmt.Sprintf("%d-hour", mins/60)
	default:
		return fallback
	}
}

func clampPercent(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}
