// Package tunnel manages remote HTTPS access to the local Agent Runtime Web UI
// via Tailscale Serve (tailnet-only HTTPS reverse proxy).
package tunnel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
)

// StatusInfo describes the current Tailscale Serve state for a local target URL.
type StatusInfo struct {
	Installed bool   `json:"installed"`
	Running   bool   `json:"running"`
	URL       string `json:"url"`
	Service   string `json:"service,omitempty"`
}

// Tunnel represents an active Tailscale Serve configuration for a local URL.
type Tunnel struct {
	url       string
	localURL  string
	service   string
	once      sync.Once
}

// FindBinary locates the `tailscale` CLI executable on the host.
func FindBinary() (string, error) {
	if p, err := exec.LookPath("tailscale"); err == nil && p != "" {
		return p, nil
	}
	candidates := []string{
		"/usr/local/bin/tailscale",
		"/opt/homebrew/bin/tailscale",
	}
	if runtime.GOOS == "darwin" {
		candidates = append(candidates, "/Applications/Tailscale.app/Contents/MacOS/Tailscale")
	}
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return c, nil
		}
	}
	return "", errors.New("tailscale CLI not found (install Tailscale from https://tailscale.com/download)")
}

// NormalizeServiceName normalizes an optional Tailscale Service name (e.g. "ar" -> "svc:ar").
func NormalizeServiceName(name string) string {
	s := strings.TrimSpace(name)
	if s == "" {
		return ""
	}
	if !strings.HasPrefix(s, "svc:") {
		s = "svc:" + s
	}
	return s
}

// Status inspects `tailscale serve status --json` to determine whether localURL
// is currently exposed via Tailscale Serve (either as a Service or node-level serve).
func Status(parent context.Context, localURL string) (StatusInfo, error) {
	binPath, err := FindBinary()
	if err != nil {
		return StatusInfo{Installed: false}, err
	}
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()

	out, err := exec.CommandContext(ctx, binPath, "serve", "status", "--json").Output()
	if err != nil {
		return StatusInfo{Installed: true}, fmt.Errorf("tailscale serve status: %w", err)
	}
	info, parseErr := parseServeStatusJSON(out, localURL)
	info.Installed = true
	return info, parseErr
}

// Start enables Tailscale Serve in the background for localURL.
// When serviceName is non-empty (e.g. "svc:ar" or "ar"), it serves under that Tailscale Service;
// otherwise it serves on the current device's Tailscale hostname.
func Start(parent context.Context, localURL, serviceName string) (*Tunnel, error) {
	binPath, err := FindBinary()
	if err != nil {
		return nil, err
	}
	localURL = normalizeLocalURL(localURL)
	svc := NormalizeServiceName(serviceName)

	// If already serving this localURL (with matching service if specified), reuse it.
	if st, stErr := Status(parent, localURL); stErr == nil && st.Running {
		if svc == "" || strings.EqualFold(st.Service, svc) {
			return &Tunnel{
				url:      st.URL,
				localURL: localURL,
				service:  st.Service,
			}, nil
		}
	}

	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()

	args := []string{"serve", "--bg"}
	if svc != "" {
		args = append(args, "--service="+svc)
	}
	args = append(args, "--https=443", localURL)

	cmd := exec.CommandContext(ctx, binPath, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return nil, fmt.Errorf("tailscale serve failed: %s", msg)
		}
		return nil, fmt.Errorf("tailscale serve failed: %w", err)
	}

	st, err := Status(parent, localURL)
	if err != nil {
		return nil, err
	}
	if !st.Running || st.URL == "" {
		return nil, errors.New("tailscale serve started but no HTTPS URL was reported")
	}
	return &Tunnel{
		url:      st.URL,
		localURL: localURL,
		service:  st.Service,
	}, nil
}

// Stop disables the Tailscale Serve configuration for localURL (without affecting other services).
func Stop(parent context.Context, localURL, serviceName string) error {
	binPath, err := FindBinary()
	if err != nil {
		return err
	}
	localURL = normalizeLocalURL(localURL)
	svc := NormalizeServiceName(serviceName)

	if svc == "" {
		if st, stErr := Status(parent, localURL); stErr == nil && st.Running {
			svc = st.Service
		} else if stErr == nil && !st.Running {
			return nil
		}
	}

	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()

	var args []string
	if svc != "" {
		args = []string{"serve", "clear", svc}
	} else {
		args = []string{"serve", "--https=443", "off"}
	}
	out, err := exec.CommandContext(ctx, binPath, args...).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("tailscale serve stop failed: %s", msg)
		}
		return fmt.Errorf("tailscale serve stop failed: %w", err)
	}
	return nil
}

// URL returns the tailnet HTTPS URL (e.g. https://ar.tailnet.ts.net).
func (t *Tunnel) URL() string {
	if t == nil {
		return ""
	}
	return t.url
}

// Service returns the Tailscale Service name (e.g. "svc:ar"), or empty for node-level serve.
func (t *Tunnel) Service() string {
	if t == nil {
		return ""
	}
	return t.service
}

// Stop turns off this Tailscale Serve route.
func (t *Tunnel) Stop() {
	if t == nil {
		return
	}
	t.once.Do(func() {
		_ = Stop(context.Background(), t.localURL, t.service)
	})
}

type serveHandler struct {
	Proxy string `json:"Proxy"`
}

type serveWebConfig struct {
	Handlers map[string]serveHandler `json:"Handlers"`
}

type serveConfig struct {
	Web      map[string]serveWebConfig `json:"Web"`
	Services map[string]struct {
		Web map[string]serveWebConfig `json:"Web"`
	} `json:"Services"`
}

func parseServeStatusJSON(raw []byte, localURL string) (StatusInfo, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "{}" || trimmed == "null" {
		return StatusInfo{}, nil
	}
	var cfg serveConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return StatusInfo{}, fmt.Errorf("parse tailscale serve status: %w", err)
	}
	targetPort := extractPort(localURL)

	// 1. Check Tailscale Services (e.g. svc:ar)
	for svcName, svcCfg := range cfg.Services {
		if u := matchWebMap(svcCfg.Web, targetPort); u != "" {
			return StatusInfo{
				Running: true,
				URL:     u,
				Service: svcName,
			}, nil
		}
	}

	// 2. Check node-level Web serve
	if u := matchWebMap(cfg.Web, targetPort); u != "" {
		return StatusInfo{
			Running: true,
			URL:     u,
		}, nil
	}
	return StatusInfo{}, nil
}

func matchWebMap(web map[string]serveWebConfig, targetPort string) string {
	for hostPort, wc := range web {
		for _, h := range wc.Handlers {
			if proxyMatchesPort(h.Proxy, targetPort) {
				return formatHTTPSHost(hostPort)
			}
		}
	}
	return ""
}

func normalizeLocalURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "http://127.0.0.1:4317"
	}
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	return s
}

func extractPort(raw string) string {
	u, err := url.Parse(normalizeLocalURL(raw))
	if err != nil {
		return "4317"
	}
	if p := u.Port(); p != "" {
		return p
	}
	return "4317"
}

func proxyMatchesPort(proxyTarget, targetPort string) bool {
	if strings.TrimSpace(proxyTarget) == "" {
		return false
	}
	u, err := url.Parse(normalizeLocalURL(proxyTarget))
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host != "127.0.0.1" && host != "localhost" && host != "::1" && host != "" {
		return false
	}
	return u.Port() == targetPort
}

func formatHTTPSHost(hostPort string) string {
	h := strings.TrimSpace(hostPort)
	h = strings.TrimSuffix(h, ":443")
	if h == "" {
		return ""
	}
	if strings.HasPrefix(h, "https://") || strings.HasPrefix(h, "http://") {
		return h
	}
	return "https://" + h
}
