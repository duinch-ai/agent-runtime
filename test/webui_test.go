package test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/duinch-ai/agent-runtime/pkg/service"
	"github.com/duinch-ai/agent-runtime/pkg/types"
	"github.com/duinch-ai/agent-runtime/pkg/webui"
)

func TestWebUIServesEmbeddedAssetsAndAPI(t *testing.T) {
	ctx := context.Background()
	svc := service.NewAgentRuntimeService(types.AgentHostConfig{
		AppID:         "ui-test",
		AppName:       "UI Test",
		DataDirectory: t.TempDir(),
	}, nil)
	if err := svc.Init(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = svc.Close(ctx) }()

	ui := webui.NewServer(svc)
	ts := httptest.NewServer(ui.Handler())
	defer ts.Close()

	// 1. Serves embedded index.html
	resp, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(buf.String(), "Local Agent Runtimes") {
		t.Fatalf("expected embedded index.html, got status=%d", resp.StatusCode)
	}

	// 2. Lists built-in runtimes
	resp, err = http.Get(ts.URL + "/api/runtimes")
	if err != nil {
		t.Fatal(err)
	}
	var listPayload struct {
		Runtimes []webui.RuntimeView `json:"runtimes"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&listPayload)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || len(listPayload.Runtimes) != 4 {
		t.Fatalf("expected 4 built-in runtimes, got status=%d count=%d", resp.StatusCode, len(listPayload.Runtimes))
	}
	for _, r := range listPayload.Runtimes {
		if r.ID == types.RuntimeOpenCode && (r.InstallCommand == "" || r.UpdateCommand == "") {
			t.Fatalf("expected install/update commands for OpenCode, got %+v", r)
		}
	}

	// 3a. Standalone mode forbids toggling enabled
	req, _ := http.NewRequest(http.MethodPatch, ts.URL+"/api/runtimes/antigravity-cli",
		bytes.NewBufferString(`{"enabled":false}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 toggling enabled in standalone mode, got %d", resp.StatusCode)
	}

	// 3b. Updates permissionMode in standalone mode
	req, _ = http.NewRequest(http.MethodPatch, ts.URL+"/api/runtimes/antigravity-cli",
		bytes.NewBufferString(`{"permissionMode":"auto"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var updated webui.RuntimeView
	_ = json.NewDecoder(resp.Body).Decode(&updated)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || updated.PermissionMode != "auto" {
		t.Fatalf("unexpected updated runtime: status=%d %+v", resp.StatusCode, updated)
	}

	// 3c. App-scoped toggle only affects the requesting app
	req, _ = http.NewRequest(http.MethodPatch, ts.URL+"/api/runtimes/antigravity-cli",
		bytes.NewBufferString(`{"enabled":false}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Agent-App-ID", "app-alpha")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var alphaUpdated webui.RuntimeView
	_ = json.NewDecoder(resp.Body).Decode(&alphaUpdated)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || alphaUpdated.Enabled {
		t.Fatalf("expected app-alpha disable to succeed, got status=%d enabled=%v", resp.StatusCode, alphaUpdated.Enabled)
	}

	req, _ = http.NewRequest(http.MethodGet, ts.URL+"/api/runtimes", nil)
	req.Header.Set("X-Agent-App-ID", "app-beta")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var betaList struct {
		Runtimes []webui.RuntimeView `json:"runtimes"`
		Host     struct {
			ScopedApp   string `json:"scopedApp"`
			AllowToggle bool   `json:"allowToggle"`
		} `json:"host"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&betaList)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || !betaList.Host.AllowToggle || betaList.Host.ScopedApp != "app-beta" {
		t.Fatalf("expected app-beta allowToggle=true, got %+v", betaList.Host)
	}
	for _, r := range betaList.Runtimes {
		if r.ID == types.RuntimeAntigravity && r.Installed && !r.Enabled {
			t.Fatalf("expected app-beta antigravity-cli to remain enabled despite app-alpha disabling it")
		}
	}

	// 4. Rejects invalid permissionMode
	req, _ = http.NewRequest(http.MethodPatch, ts.URL+"/api/runtimes/antigravity-cli",
		bytes.NewBufferString(`{"permissionMode":"bogus-mode"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Fatalf("expected 400 for invalid permission mode, got %d", resp.StatusCode)
	}

	// 5. Sets default runtime
	resp, err = http.Post(ts.URL+"/api/runtimes/claude-code-cli/default", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200 setting default, got %d", resp.StatusCode)
	}

	// 6. Registers and unregisters a custom ACP agent
	resp, err = http.Post(ts.URL+"/api/runtimes/acp", "application/json", bytes.NewBufferString(`{
		"id": "agent.acme.demo.helper",
		"name": "Acme Helper",
		"binary": "acme-helper-nonexistent",
		"args": ["acp"],
		"httpMcp": true
	}`))
	if err != nil {
		t.Fatal(err)
	}
	var added webui.RuntimeView
	_ = json.NewDecoder(resp.Body).Decode(&added)
	_ = resp.Body.Close()
	if resp.StatusCode != 201 || added.ID != "agent.acme.demo.helper" || !added.IsPlugin {
		t.Fatalf("unexpected custom ACP register response: status=%d %+v", resp.StatusCode, added)
	}

	req, _ = http.NewRequest(http.MethodDelete, ts.URL+"/api/runtimes/acp/agent.acme.demo.helper", nil)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200 deleting custom ACP agent, got %d", resp.StatusCode)
	}

	// 7. Saves and reads active model selection (runtime + model + reasoningLevel)
	req, _ = http.NewRequest(http.MethodPut, ts.URL+"/api/selection",
		bytes.NewBufferString(`{"runtime":"antigravity-cli","model":"gemini-4-neon","reasoningLevel":"high"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200 saving selection, got %d", resp.StatusCode)
	}

	resp, err = http.Get(ts.URL + "/api/selection")
	if err != nil {
		t.Fatal(err)
	}
	var selPayload struct {
		Selection *webui.ModelSelection `json:"selection"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&selPayload)
	_ = resp.Body.Close()
	if selPayload.Selection == nil || selPayload.Selection.Model != "gemini-4-neon" || selPayload.Selection.ReasoningLevel != "high" {
		t.Fatalf("unexpected selection: %+v", selPayload.Selection)
	}

	// 8. Serves embeddable /sdk/model-picker.js Web Component with CORS header
	resp, err = http.Get(ts.URL + "/sdk/model-picker.js")
	if err != nil {
		t.Fatal(err)
	}
	buf.Reset()
	_, _ = buf.ReadFrom(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(buf.String(), "agent-model-picker") || resp.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("expected embedded /sdk/model-picker.js with CORS, got status=%d cors=%q", resp.StatusCode, resp.Header.Get("Access-Control-Allow-Origin"))
	}

	// 9. Serves unified /sdk/agent-runtime.js and /sdk/agent-runtime.d.ts
	resp, err = http.Get(ts.URL + "/sdk/agent-runtime.js")
	if err != nil {
		t.Fatal(err)
	}
	buf.Reset()
	_, _ = buf.ReadFrom(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(buf.String(), "agent-runtime-manager") {
		t.Fatalf("expected embedded /sdk/agent-runtime.js, got status=%d", resp.StatusCode)
	}
}

func TestWebUIAuthTokenEnforcement(t *testing.T) {
	ctx := context.Background()
	svc := service.NewAgentRuntimeService(types.AgentHostConfig{
		AppID:         "ui-auth-test",
		AppName:       "UI Auth Test",
		DataDirectory: t.TempDir(),
	}, nil)
	if err := svc.Init(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = svc.Close(ctx) }()

	ui := webui.NewServer(svc, webui.Options{AuthToken: "super-secret"})
	ts := httptest.NewServer(ui.Handler())
	defer ts.Close()

	// Unauthenticated remote API request must fail with 401
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/selection", nil)
	req.Header.Set("X-Forwarded-For", "203.0.113.10")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", resp.StatusCode)
	}

	// Bearer token succeeds on remote request
	req, _ = http.NewRequest(http.MethodGet, ts.URL+"/api/selection", nil)
	req.Header.Set("X-Forwarded-For", "203.0.113.10")
	req.Header.Set("Authorization", "Bearer super-secret")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 with Bearer token, got %d", resp.StatusCode)
	}

	// Query token succeeds on remote request (for iframe/SSE/WebView embeds)
	req, _ = http.NewRequest(http.MethodGet, ts.URL+"/api/selection?token=super-secret", nil)
	req.Header.Set("X-Forwarded-For", "203.0.113.10")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 with query token, got %d", resp.StatusCode)
	}
}
