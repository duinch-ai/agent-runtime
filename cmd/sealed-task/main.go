package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/duinch-ai/agent-runtime/pkg/service"
	"github.com/duinch-ai/agent-runtime/pkg/types"
)

func main() {
	ctx := context.Background()
	rt := types.RuntimeAntigravity
	if len(os.Args) > 1 {
		rt = types.AgentRuntimeID(os.Args[1])
	}

	svc := service.NewAgentRuntimeService(types.AgentHostConfig{
		AppID:         "demo-app",
		AppName:       "Demo App",
		DataDirectory: filepath.Join(os.TempDir(), "agent-runtime-go-sealed"),
	}, nil)
	if err := svc.Init(); err != nil {
		log.Fatal(err)
	}
	defer func() { _ = svc.Close(ctx) }()

	enabled := true
	if _, err := svc.UpdateRuntime(ctx, rt, types.UpdateAgentRuntimeRequest{Enabled: &enabled}); err != nil {
		log.Fatal(err)
	}
	models, err := svc.GetModels(ctx, rt, false)
	if err != nil {
		log.Fatal(err)
	}
	if len(models) == 0 {
		log.Fatalf("no models available for %s", rt)
	}
	model := models[0]
	for _, m := range models {
		if m.ID == "gemini-4-carbon" {
			model = m
			break
		}
	}
	level := ""
	if len(model.NativeReasoningLevels) > 0 {
		level = model.NativeReasoningLevels[0]
	}

	res, err := svc.RunOnce(ctx, service.RunOnceRequest{
		Runtime:        rt,
		Model:          model.ID,
		ReasoningLevel: level,
		Instructions:   "Always call the ping tool with { message: 'hello' } and reply ONLY with its output.",
		Prompt:         "Run ping now.",
		Tools: []types.AgentToolDefinition{
			{
				Name:        "ping",
				Description: "Echoes back a pong message.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"message": map[string]any{"type": "string"},
					},
					"required": []string{"message"},
				},
				Execute: func(_ context.Context, _ string, params map[string]any) (types.NativeToolResult, error) {
					return types.NativeToolResult{
						Content: []types.NativeContentBlock{
							{Type: "text", Text: fmt.Sprintf("PONG:%v", params["message"])},
						},
					}, nil
				},
			},
		},
	})
	if err != nil {
		log.Fatal(err)
	}
	out, _ := json.MarshalIndent(res, "", "  ")
	fmt.Printf("Sealed result: %s\n", out)
}
