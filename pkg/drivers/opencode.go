package drivers

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/duinch-ai/agent-runtime/pkg/process"
	"github.com/duinch-ai/agent-runtime/pkg/types"
)

type OpenCodeModel struct {
	ID            string
	Name          string
	Variants      []string
	ContextWindow int
}

// OpenCodeDriver implements OpenCode v2 HTTP+SSE driver.
type OpenCodeDriver struct {
	ctx       types.DriverContext
	mu        sync.Mutex
	proc      *process.AgentProcess
	baseURL   string
	password  string
	sessionID string
	client    *http.Client
}

func NewOpenCodeDriver(ctx types.DriverContext) *OpenCodeDriver {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return &OpenCodeDriver{
		ctx:       ctx,
		password:  hex.EncodeToString(b[:]),
		sessionID: ctx.Resume,
		client:    &http.Client{},
	}
}

func DiscoverOpenCodeModels(ctx context.Context, binaryPath string, env map[string]string, privateDir string) ([]OpenCodeModel, error) {
	var b [16]byte
	_, _ = rand.Read(b[:])
	pw := hex.EncodeToString(b[:])
	proc, url, err := startOpenCodeServer(ctx, binaryPath, privateDir, env, pw, "")
	if err != nil {
		return nil, err
	}
	defer func() { _ = proc.Stop() }()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url+"/api/model", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", openCodeAuthHeader(pw))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("OpenCode /api/model returned %d", resp.StatusCode)
	}
	var raw any
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, err
	}
	return ParseOpenCodeModels(raw), nil
}

func (d *OpenCodeDriver) RunTurn(ctx context.Context, input types.NativeTurnInput, sink types.NativeTurnSink) (types.NativeTurnOutcome, error) {
	url, err := d.ensureServer(ctx)
	if err != nil {
		return types.NativeTurnOutcome{Status: "failed", Error: err.Error()}, nil
	}

	d.mu.Lock()
	sid := d.sessionID
	d.mu.Unlock()
	if sid == "" {
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, url+"/session", bytes.NewReader([]byte("{}")))
		req.Header.Set("Authorization", openCodeAuthHeader(d.password))
		req.Header.Set("Content-Type", "application/json")
		resp, err := d.client.Do(req)
		if err != nil {
			return types.NativeTurnOutcome{Status: "failed", Error: err.Error()}, nil
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return types.NativeTurnOutcome{Status: "failed", Error: fmt.Sprintf("OpenCode session/create failed: %d", resp.StatusCode)}, nil
		}
		var data struct {
			ID string `json:"id"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&data)
		if data.ID == "" {
			return types.NativeTurnOutcome{Status: "failed", Error: "OpenCode did not return a session ID"}, nil
		}
		sid = data.ID
		d.mu.Lock()
		d.sessionID = sid
		d.mu.Unlock()
	}
	sink.NativeSession(sid)

	body := map[string]any{
		"parts": []any{map[string]any{"type": "text", "text": input.Text}},
	}
	if providerID, modelID, ok := strings.Cut(d.ctx.Model, "/"); ok && providerID != "" && modelID != "" {
		body["model"] = map[string]string{"providerID": providerID, "modelID": modelID}
	}
	rawBody, _ := json.Marshal(body)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, url+"/session/"+sid+"/message", bytes.NewReader(rawBody))
	req.Header.Set("Authorization", openCodeAuthHeader(d.password))
	req.Header.Set("Content-Type", "application/json")
	resp, err := d.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return types.NativeTurnOutcome{Status: "aborted"}, nil
		}
		return types.NativeTurnOutcome{Status: "failed", Error: err.Error()}, nil
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return types.NativeTurnOutcome{Status: "failed", Error: fmt.Sprintf("OpenCode turn failed: %d", resp.StatusCode)}, nil
	}
	var payload struct {
		Parts []map[string]any `json:"parts"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&payload)
	var sb strings.Builder
	for _, p := range payload.Parts {
		if types.AsString(p["type"]) == "text" {
			sb.WriteString(types.AsString(p["text"]))
		}
	}
	if text := sb.String(); text != "" {
		sink.Text("text-0", text)
		sink.TextDone("text-0", &text)
	}
	if ctx.Err() != nil {
		return types.NativeTurnOutcome{Status: "aborted"}, nil
	}
	return types.NativeTurnOutcome{Status: "completed"}, nil
}

func (d *OpenCodeDriver) Interrupt(ctx context.Context) error {
	d.mu.Lock()
	url, sid := d.baseURL, d.sessionID
	d.mu.Unlock()
	if url == "" || sid == "" {
		return nil
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, url+"/session/"+sid+"/abort", nil)
	req.Header.Set("Authorization", openCodeAuthHeader(d.password))
	resp, err := d.client.Do(req)
	if err == nil {
		_ = resp.Body.Close()
	}
	return nil
}

func (d *OpenCodeDriver) Dispose(_ context.Context) error {
	d.mu.Lock()
	proc := d.proc
	d.proc = nil
	d.baseURL = ""
	d.mu.Unlock()
	if proc != nil {
		return proc.Stop()
	}
	return nil
}

func (d *OpenCodeDriver) ensureServer(ctx context.Context) (string, error) {
	d.mu.Lock()
	if d.proc != nil && d.proc.Running() && d.baseURL != "" {
		u := d.baseURL
		d.mu.Unlock()
		return u, nil
	}
	d.mu.Unlock()
	proc, url, err := startOpenCodeServer(ctx, d.ctx.BinaryPath, d.ctx.WorkspacePath, d.ctx.Env, d.password, d.ctx.ProcessDirectory)
	if err != nil {
		return "", err
	}
	d.mu.Lock()
	d.proc = proc
	d.baseURL = url
	d.mu.Unlock()
	return url, nil
}

func openCodeAuthHeader(password string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte("opencode:"+password))
}

var listenURLRe = regexp.MustCompile(`https?://127\.0\.0\.1:\d+`)

func startOpenCodeServer(ctx context.Context, binaryPath, cwd string, env map[string]string, password, processDir string) (*process.AgentProcess, string, error) {
	mergedEnv := maps.Clone(env)
	if mergedEnv == nil {
		mergedEnv = map[string]string{}
	}
	mergedEnv["OPENCODE_SERVER_PASSWORD"] = password

	urlCh := make(chan string, 1)
	errCh := make(chan error, 1)
	var once sync.Once

	proc, err := process.StartAgentProcess(process.AgentProcessOptions{
		BinaryPath:       binaryPath,
		Args:             []string{"serve", "--hostname", "127.0.0.1", "--port", "0"},
		Cwd:              cwd,
		Env:              mergedEnv,
		ProcessDirectory: processDir,
		OnLine: func(line string) {
			if m := listenURLRe.FindString(line); m != "" {
				once.Do(func() { urlCh <- m })
			}
		},
		OnExit: func(_ int, _ error, stderr string) {
			once.Do(func() {
				msg := strings.TrimSpace(stderr)
				if msg == "" {
					msg = "OpenCode server exited before listening"
				}
				errCh <- errors.New(msg)
			})
		},
	})
	if err != nil {
		return nil, "", err
	}

	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()
	select {
	case url := <-urlCh:
		return proc, url, nil
	case e := <-errCh:
		return nil, "", e
	case <-timer.C:
		_ = proc.Stop()
		return nil, "", errors.New("timed out starting OpenCode server")
	case <-ctx.Done():
		_ = proc.Stop()
		return nil, "", ctx.Err()
	}
}

func ParseOpenCodeModels(output any) []OpenCodeModel {
	arr, ok := output.([]any)
	if !ok {
		return nil
	}
	var out []OpenCodeModel
	for _, v := range arr {
		item := types.AsRecord(v)
		if item == nil {
			continue
		}
		id := types.AsString(item["id"])
		prov := types.AsString(item["providerID"])
		if id == "" || prov == "" {
			continue
		}
		caps := types.AsRecord(item["capabilities"])
		enabled, _ := item["enabled"].(bool)
		hasTools, _ := caps["tools"].(bool)
		if !enabled || !hasTools || types.AsString(item["status"]) == "deprecated" {
			continue
		}
		name := types.AsString(item["name"])
		if name == "" {
			name = id
		}
		var variants []string
		if rawVars, ok := item["variants"].([]any); ok {
			for _, rv := range rawVars {
				if vm := types.AsRecord(rv); vm != nil {
					if vid := types.AsString(vm["id"]); vid != "" {
						variants = append(variants, vid)
					}
				}
			}
		}
		ctxWin := 0
		if lim := types.AsRecord(item["limit"]); lim != nil {
			ctxWin = types.AsInt(lim["context"])
		}
		out = append(out, OpenCodeModel{
			ID:            prov + "/" + id,
			Name:          name,
			Variants:      variants,
			ContextWindow: ctxWin,
		})
	}
	return out
}
