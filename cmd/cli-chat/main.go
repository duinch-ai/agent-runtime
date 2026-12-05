package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/duinch-ai/agent-runtime/pkg/service"
	"github.com/duinch-ai/agent-runtime/pkg/session"
	"github.com/duinch-ai/agent-runtime/pkg/types"
)

func main() {
	ctx := context.Background()
	rt := types.RuntimeAntigravity
	if len(os.Args) > 1 {
		rt = types.AgentRuntimeID(os.Args[1])
	}
	prompt := "Call get_app_status and summarize the result in one sentence."
	if len(os.Args) > 2 {
		prompt = strings.Join(os.Args[2:], " ")
	}

	dataDir := filepath.Join(os.TempDir(), "agent-runtime-go-demo")
	svc := service.NewAgentRuntimeService(types.AgentHostConfig{
		AppID:         "demo-app",
		AppName:       "Demo App",
		DataDirectory: dataDir,
	}, nil)
	if err := svc.Init(); err != nil {
		log.Fatal(err)
	}
	defer func() { _ = svc.Close(ctx) }()

	enabled := true
	perm := types.FullAccessPermissionMode(rt)
	status, err := svc.UpdateRuntime(ctx, rt, types.UpdateAgentRuntimeRequest{
		Enabled:        &enabled,
		PermissionMode: &perm,
	})
	if err != nil {
		log.Fatal(err)
	}
	if !status.Installed {
		log.Fatalf("%s is not installed on this machine", status.Name)
	}

	models, err := svc.GetModels(ctx, rt, false)
	if err != nil {
		log.Fatal(err)
	}
	if len(models) == 0 {
		log.Fatalf("no models returned by %s", status.Name)
	}
	model := models[0]
	level := ""
	if len(model.NativeReasoningLevels) > 0 {
		level = model.NativeReasoningLevels[0]
	}

	ver := status.Version
	if ver == "" {
		ver = "?"
	}
	fmt.Printf("Using %s v%s · model: %s\n", status.Name, ver, model.ID)

	cwd, _ := os.Getwd()
	sess, err := svc.CreateSession(service.CreateSessionRequest{
		Runtime:        rt,
		Model:          model.ID,
		ReasoningLevel: level,
		WorkspacePath:  cwd,
		Store:          session.NewJsonFileSessionStore(filepath.Join(dataDir, "sessions-store")),
		Tools: []types.AgentToolDefinition{
			{
				Name:        "get_app_status",
				Description: "Returns the demo host application's current status.",
				Parameters:  map[string]any{"type": "object", "properties": map[string]any{}},
				Execute: func(_ context.Context, _ string, _ map[string]any) (types.NativeToolResult, error) {
					raw, _ := json.Marshal(map[string]any{"status": "healthy", "uptimeSec": 42})
					return types.NativeToolResult{
						Content: []types.NativeContentBlock{{Type: "text", Text: string(raw)}},
					}, nil
				},
			},
		},
		OnEvent: func(ev session.AgentSessionEvent) {
			switch ev.Type {
			case "text_delta":
				fmt.Print(ev.Delta)
			case "tool_started":
				fmt.Fprintf(os.Stderr, "\n[tool] %s\n", ev.CallID)
			}
		},
	})
	if err != nil {
		log.Fatal(err)
	}
	defer func() { _ = sess.Dispose(ctx) }()

	res, err := sess.Send(ctx, prompt, session.SendOptions{})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("\n\n--- Done (%s) ---\n", res.Outcome.Status)
}
