package test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/duinch-ai/agent-runtime/pkg/bridge"
	"github.com/duinch-ai/agent-runtime/pkg/discovery"
	"github.com/duinch-ai/agent-runtime/pkg/drivers"
	"github.com/duinch-ai/agent-runtime/pkg/service"
	"github.com/duinch-ai/agent-runtime/pkg/session"
	"github.com/duinch-ai/agent-runtime/pkg/types"
)

func TestResolveHostConfigDefaults(t *testing.T) {
	cfg := types.ResolveHostConfig(types.AgentHostConfig{
		AppID:         "my-studio",
		AppName:       "My Studio",
		DataDirectory: "/tmp/my-studio",
	})
	if cfg.BridgeServerName != "my-studio" {
		t.Fatalf("expected bridgeServerName=my-studio, got %q", cfg.BridgeServerName)
	}
	if cfg.ExternalMcpDisabledEnv != "MY_STUDIO_EXTERNAL_MCP_DISABLED" {
		t.Fatalf("expected externalMcpDisabledEnv=MY_STUDIO_EXTERNAL_MCP_DISABLED, got %q", cfg.ExternalMcpDisabledEnv)
	}
	if !strings.Contains(cfg.NativeInstructions, "my-studio") {
		t.Fatalf("expected nativeInstructions to contain my-studio, got %q", cfg.NativeInstructions)
	}
}

func TestAgentEnvironmentIsolation(t *testing.T) {
	env := discovery.AgentEnvironment(
		types.RuntimeAntigravity,
		"/usr/local/bin/agy",
		nil,
		map[string]string{
			"AGY_ADC_AUTH":   "1",
			"GEMINI_API_KEY": "do-not-leak",
			"OPENAI_API_KEY": "nope",
		},
		"",
		"MY_APP_EXTERNAL_MCP_DISABLED",
	)
	if env["AGY_ADC_AUTH"] != "1" {
		t.Fatalf("expected AGY_ADC_AUTH=1")
	}
	if env["MY_APP_EXTERNAL_MCP_DISABLED"] != "1" {
		t.Fatalf("expected MY_APP_EXTERNAL_MCP_DISABLED=1")
	}
	if _, ok := env["GEMINI_API_KEY"]; ok {
		t.Fatalf("GEMINI_API_KEY should not leak")
	}
	if _, ok := env["OPENAI_API_KEY"]; ok {
		t.Fatalf("OPENAI_API_KEY should not leak")
	}
}

func TestAntigravityAcpAgentConfig(t *testing.T) {
	a1 := drivers.AntigravityAcpAgent("auto", nil)
	if a1.Name != "Antigravity" || !a1.HttpMcp || a1.WorkingMode != "auto" || !slices.Equal(a1.Args, []string{"acp"}) {
		t.Fatalf("unexpected agent config: %+v", a1)
	}
	a2 := drivers.AntigravityAcpAgent("allow", &types.SealedOptions{Ephemeral: true})
	if a2.WorkingMode != "" || !slices.Equal(a2.Args, []string{"acp", "--include-default-customizations=false"}) {
		t.Fatalf("unexpected sealed agent config: %+v", a2)
	}
}

func TestToolBridgeOverLoopbackHTTP(t *testing.T) {
	ctx := context.Background()
	tb := bridge.NewToolBridge([]types.AgentToolDefinition{
		{
			Name:        "add",
			Description: "Adds two numbers",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"a": map[string]any{"type": "number"},
					"b": map[string]any{"type": "number"},
				},
				"required": []string{"a", "b"},
			},
			Execute: func(_ context.Context, _ string, params map[string]any) (types.NativeToolResult, error) {
				a, _ := params["a"].(float64)
				b, _ := params["b"].(float64)
				return types.NativeToolResult{
					Content: []types.NativeContentBlock{{Type: "text", Text: fmt.Sprintf("%g", a+b)}},
				}, nil
			},
		},
	}, bridge.ToolBridgeOptions{ServerName: "demo-tools"})

	srv, err := bridge.CreateLoopbackMcpBridge(func(ctx context.Context, auth string, body any) (bridge.BridgeResponse, error) {
		if auth != "Bearer secret-token" {
			return bridge.BridgeResponse{Status: 401, Body: map[string]string{"error": "Unauthorized"}}, nil
		}
		ans, _ := tb.Handle(ctx, body, nil, "active", nil)
		if ans == nil {
			return bridge.BridgeResponse{Status: 202}, nil
		}
		return bridge.BridgeResponse{Status: 200, Body: ans}, nil
	}, "/mcp")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = srv.Close(ctx) }()

	// Unauthorized
	resp, err := http.Post(srv.EndpointURL, "application/json", bytes.NewBufferString(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Fatalf("expected 401, got %d", resp.StatusCode)
	}

	// Authorized tools/list
	req, _ := http.NewRequest(http.MethodPost, srv.EndpointURL, bytes.NewBufferString(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`))
	req.Header.Set("Authorization", "Bearer secret-token")
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var listRes struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&listRes)
	_ = resp.Body.Close()
	if len(listRes.Result.Tools) != 1 || listRes.Result.Tools[0].Name != "add" {
		t.Fatalf("unexpected tools/list: %+v", listRes)
	}

	// Authorized tools/call
	req, _ = http.NewRequest(http.MethodPost, srv.EndpointURL, bytes.NewBufferString(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"add","arguments":{"a":7,"b":5}}}`))
	req.Header.Set("Authorization", "Bearer secret-token")
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var callRes struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&callRes)
	_ = resp.Body.Close()
	if len(callRes.Result.Content) == 0 || callRes.Result.Content[0].Text != "12" {
		t.Fatalf("expected 12, got %+v", callRes)
	}
}

type mockDriver struct {
	run func(ctx context.Context, input types.NativeTurnInput, sink types.NativeTurnSink) (types.NativeTurnOutcome, error)
}

func (m *mockDriver) RunTurn(ctx context.Context, input types.NativeTurnInput, sink types.NativeTurnSink) (types.NativeTurnOutcome, error) {
	return m.run(ctx, input, sink)
}
func (m *mockDriver) Interrupt(context.Context) error { return nil }
func (m *mockDriver) Dispose(context.Context) error   { return nil }

func TestSessionPersistenceAndBoundedHandoff(t *testing.T) {
	ctx := context.Background()
	store := session.NewJsonFileSessionStore(t.TempDir())
	var seenPrompts []string
	attempt := 0

	makeDriver := func(resume string) types.NativeDriver {
		return &mockDriver{
			run: func(_ context.Context, input types.NativeTurnInput, sink types.NativeTurnSink) (types.NativeTurnOutcome, error) {
				attempt++
				seenPrompts = append(seenPrompts, input.Text)
				if attempt == 2 && resume == "native-1" {
					return types.NativeTurnOutcome{}, &types.NativeSessionExpiredError{Message: "expired"}
				}
				if attempt == 1 {
					sink.NativeSession("native-1")
				} else {
					sink.NativeSession("native-2")
				}
				reply := fmt.Sprintf("reply-%d", attempt)
				sink.Text("t", reply)
				sink.TextDone("t", &reply)
				return types.NativeTurnOutcome{Status: "completed"}, nil
			},
		}
	}

	s1 := session.NewAgentSession(session.AgentSessionOptions{
		ID:           "chat-1",
		Runtime:      types.RuntimeAntigravity,
		Model:        "gemini-4-neon",
		Store:        store,
		CreateDriver: makeDriver,
	})
	r1, err := s1.Send(ctx, "hello world", session.SendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if r1.Text != "reply-1" {
		t.Fatalf("expected reply-1, got %q", r1.Text)
	}
	_ = s1.Dispose(ctx)

	s2 := session.NewAgentSession(session.AgentSessionOptions{
		ID:           "chat-1",
		Runtime:      types.RuntimeAntigravity,
		Model:        "gemini-4-neon",
		Store:        store,
		CreateDriver: makeDriver,
	})
	r2, err := s2.Send(ctx, "follow up", session.SendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if r2.Text != "reply-3" {
		t.Fatalf("expected reply-3, got %q", r2.Text)
	}
	lastPrompt := seenPrompts[len(seenPrompts)-1]
	if !strings.Contains(lastPrompt, "<conversation-handoff>") || !strings.Contains(lastPrompt, "hello world") || !strings.Contains(lastPrompt, "follow up") {
		t.Fatalf("expected handoff prompt, got %q", lastPrompt)
	}
	_ = s2.Dispose(ctx)
}

func TestAgentRuntimeServiceInitAndList(t *testing.T) {
	ctx := context.Background()
	svc := service.NewAgentRuntimeService(types.AgentHostConfig{
		AppID:         "test-app",
		AppName:       "Test App",
		DataDirectory: t.TempDir(),
	}, nil)
	if err := svc.Init(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = svc.Close(ctx) }()

	runtimes, err := svc.ListRuntimes(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]types.AgentRuntimeID, 0, len(runtimes))
	for _, r := range runtimes {
		got = append(got, r.ID)
	}
	want := []types.AgentRuntimeID{
		types.RuntimeClaudeCode,
		types.RuntimeCodex,
		types.RuntimeOpenCode,
		types.RuntimeAntigravity,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("expected %v, got %v", want, got)
	}
}
