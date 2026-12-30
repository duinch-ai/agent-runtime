package discovery

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/duinch-ai/agent-runtime/pkg/drivers"
	"github.com/duinch-ai/agent-runtime/pkg/process"
	"github.com/duinch-ai/agent-runtime/pkg/types"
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
	case types.RuntimeAntigravity:
		if auth.Status == types.AuthSignedOut {
			return nil
		}
		return probeAntigravityLimits(probeCtx, binaryPath, env)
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
	if cfgDir := strings.TrimSpace(env["CLAUDE_CONFIG_DIR"]); cfgDir != "" {
		if raw, err := os.ReadFile(filepath.Join(cfgDir, ".credentials.json")); err == nil {
			if tok := extractClaudeAccessToken(raw); tok != "" {
				return tok
			}
		}
		// Do not leak the host's default account token when probing an explicit profile config dir.
		return ""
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

// runAntigravityUsageCLI streams stdout from `agy usage --json` and returns as soon as a complete
// JSON payload is emitted, avoiding hangs if `agy` stalls during post-command shutdown under launchd.
func runAntigravityUsageCLI(ctx context.Context, binaryPath string, env map[string]string) (stdout, stderr string, code int) {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	cmd := exec.CommandContext(runCtx, binaryPath, "usage", "--json")
	envSlice := make([]string, 0, len(env))
	for k, v := range env {
		envSlice = append(envSlice, k+"="+v)
	}
	cmd.Env = envSlice

	outPipe, err := cmd.StdoutPipe()
	if err != nil {
		return RunCLI(ctx, binaryPath, []string{"usage", "--json"}, env, "")
	}
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf
	if err := cmd.Start(); err != nil {
		return "", err.Error(), 1
	}

	var outBuf bytes.Buffer
	buf := make([]byte, 4096)
	gotValidJSON := false
	for {
		n, rerr := outPipe.Read(buf)
		if n > 0 {
			outBuf.Write(buf[:n])
			trimmed := bytes.TrimSpace(outBuf.Bytes())
			if len(trimmed) > 2 && trimmed[0] == '{' && trimmed[len(trimmed)-1] == '}' && json.Valid(trimmed) {
				gotValidJSON = true
				break
			}
		}
		if rerr != nil {
			if rerr != io.EOF {
				break
			}
			break
		}
	}

	if gotValidJSON {
		// Give agy a brief grace window to exit cleanly, then force-kill if it stalls in shutdown.
		done := make(chan struct{})
		go func() {
			_ = cmd.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(400 * time.Millisecond):
			cancel()
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			<-done
		}
		return outBuf.String(), errBuf.String(), 0
	}

	if err := cmd.Wait(); err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			return outBuf.String(), errBuf.String(), exitErr.ExitCode()
		}
		return outBuf.String(), errBuf.String(), 1
	}
	return outBuf.String(), errBuf.String(), 0
}

// ProbeAntigravityUsage runs `agy usage --json` once and extracts both auth status and quota limits.
func ProbeAntigravityUsage(ctx context.Context, binaryPath string, env map[string]string) (types.AgentRuntimeAuth, []types.AgentUsageLimit) {
	stdout, stderr, code := runAntigravityUsageCLI(ctx, binaryPath, env)
	if code != 0 || strings.TrimSpace(stdout) == "" {
		if agySignedOutRe.MatchString(stdout + "\n" + stderr) {
			return types.AgentRuntimeAuth{Status: types.AuthSignedOut, Billing: types.BillingUnknown}, nil
		}
		return types.AgentRuntimeAuth{Status: types.AuthUnknown, Billing: types.BillingUnknown}, nil
	}
	var payload struct {
		Status  string `json:"status"`
		Command struct {
			Data struct {
				Groups []struct {
					Name    string `json:"name"`
					Buckets []struct {
						ID                string  `json:"id"`
						Name              string  `json:"name"`
						Window            string  `json:"window"`
						RemainingFraction float64 `json:"remaining_fraction"`
						ResetTime         string  `json:"reset_time"`
					} `json:"buckets"`
				} `json:"groups"`
			} `json:"data"`
		} `json:"command"`
	}
	if err := json.Unmarshal([]byte(stdout), &payload); err != nil || !strings.EqualFold(payload.Status, "SUCCESS") {
		if agySignedOutRe.MatchString(stdout + "\n" + stderr) {
			return types.AgentRuntimeAuth{Status: types.AuthSignedOut, Billing: types.BillingUnknown}, nil
		}
		return types.AgentRuntimeAuth{Status: types.AuthUnknown, Billing: types.BillingUnknown}, nil
	}

	var limits []types.AgentUsageLimit
	for _, g := range payload.Command.Data.Groups {
		prefix := ""
		if strings.Contains(strings.ToLower(g.Name), "gemini") {
			prefix = "Gemini "
		} else if strings.Contains(strings.ToLower(g.Name), "claude") {
			prefix = "Claude "
		}
		for _, b := range g.Buckets {
			winLabel := b.Window
			winMins := 0
			switch strings.ToLower(b.Window) {
			case "5h":
				winLabel = "5h"
				winMins = 300
			case "weekly":
				winLabel = "7d"
				winMins = 10080
			}
			lim := types.AgentUsageLimit{
				ID:            b.ID,
				Label:         strings.TrimSpace(prefix + winLabel),
				UsedPercent:   clampPercent((1.0 - b.RemainingFraction) * 100.0),
				WindowMinutes: winMins,
			}
			if ts, err := time.Parse(time.RFC3339, b.ResetTime); err == nil && ts.Year() > 1971 {
				lim.ResetsAt = ts.Unix()
			}
			limits = append(limits, lim)
		}
	}
	return types.AgentRuntimeAuth{
		Status:  types.AuthSignedIn,
		Billing: types.BillingSubscription,
	}, limits
}

func probeAntigravityLimits(ctx context.Context, binaryPath string, env map[string]string) []types.AgentUsageLimit {
	_, limits := ProbeAntigravityUsage(ctx, binaryPath, env)
	return limits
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
