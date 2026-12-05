package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"sync"

	"github.com/duinch-ai/agent-runtime/pkg/types"
)

const mcpProtocolVersion = "2025-06-18"

var agentOwnTools = map[string]bool{
	"read":         true,
	"write":        true,
	"edit":         true,
	"bash":         true,
	"grep":         true,
	"find":         true,
	"ls":           true,
	"recall_image": true,
}

type BridgeTool struct {
	Name         string         `json:"name"`
	Description  string         `json:"description"`
	InputSchema  map[string]any `json:"inputSchema"`
	OutputSchema map[string]any `json:"outputSchema,omitempty"`
	Meta         map[string]any `json:"_meta,omitempty"`
}

type ToolBridgeOptions struct {
	ServerName   string
	Instructions string
	Hooks        *types.ToolHooks
	Sealed       bool
	OnSealedCall func(name string)
}

// ToolBridge exposes host application tools to coding agent CLIs over MCP JSON-RPC.
type ToolBridge struct {
	mu                 sync.RWMutex
	tools              map[string]types.AgentToolDefinition
	order              []string
	active             map[string]bool
	serverName         string
	serverInstructions string
	hooks              *types.ToolHooks
	onCall             func(name string)
}

func NewToolBridge(tools []types.AgentToolDefinition, opts ToolBridgeOptions) *ToolBridge {
	serverName := opts.ServerName
	if serverName == "" {
		serverName = "host-tools"
	}
	b := &ToolBridge{
		tools:              make(map[string]types.AgentToolDefinition),
		serverName:         serverName,
		serverInstructions: opts.Instructions,
		hooks:              opts.Hooks,
		onCall:             opts.OnSealedCall,
	}
	for _, t := range tools {
		if !opts.Sealed && agentOwnTools[t.Name] {
			continue
		}
		if _, exists := b.tools[t.Name]; !exists {
			b.order = append(b.order, t.Name)
		}
		b.tools[t.Name] = t
	}
	return b
}

func (b *ToolBridge) ServerName() string {
	return b.serverName
}

func (b *ToolBridge) Names() []string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]string, len(b.order))
	copy(out, b.order)
	return out
}

func (b *ToolBridge) SetActive(names []string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.active = make(map[string]bool, len(names))
	for _, n := range names {
		b.active[n] = true
	}
}

func (b *ToolBridge) List(scope string) []BridgeTool {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if scope == "" {
		scope = "active"
	}
	out := make([]BridgeTool, 0, len(b.order))
	for _, name := range b.order {
		if scope != "all" && b.active != nil && !b.active[name] {
			continue
		}
		tool := b.tools[name]
		bt := BridgeTool{
			Name:        tool.Name,
			Description: tool.Description,
			InputSchema: normalizeSchema(tool.Parameters),
			Meta:        map[string]any{"anthropic/alwaysLoad": true},
		}
		if tool.OutputSchema != nil {
			bt.OutputSchema = normalizeSchema(tool.OutputSchema)
		}
		out = append(out, bt)
	}
	return out
}

func (b *ToolBridge) Call(ctx context.Context, name string, args any, callID string) types.ToolOutcome {
	if b.onCall != nil {
		b.onCall(name)
	}
	if ctx.Err() != nil {
		return failure("The turn was cancelled")
	}
	b.mu.RLock()
	tool, ok := b.tools[name]
	isActive := b.active == nil || b.active[name]
	b.mu.RUnlock()
	if !ok || !isActive {
		return failure(fmt.Sprintf("Tool %s is not available", name))
	}

	input := types.AsRecord(args)
	if input == nil {
		input = map[string]any{}
	}
	if err := validateArgs(tool.Parameters, input); err != nil {
		return failure(fmt.Sprintf("Invalid arguments for %s: %s", name, err.Error()))
	}

	cloned := maps.Clone(input)
	hookCall := types.ToolHookCall{CallID: callID, Tool: name, Args: cloned}
	started := false
	if b.hooks != nil && b.hooks.Before != nil {
		if err := b.hooks.Before(ctx, hookCall); err != nil {
			return failure(err.Error())
		}
	}
	if ctx.Err() != nil {
		return failure("The turn was cancelled")
	}
	started = true
	res, err := tool.Execute(ctx, callID, input)
	if err != nil {
		out := failure(err.Error())
		if started && b.hooks != nil && b.hooks.After != nil {
			_ = b.hooks.After(ctx, hookCall, out)
		}
		return out
	}
	outcome := types.ToolOutcome{Result: res, IsError: false}
	if b.hooks != nil && b.hooks.After != nil {
		_ = b.hooks.After(ctx, hookCall, outcome)
	}
	return outcome
}

func (b *ToolBridge) Handle(
	ctx context.Context,
	message any,
	observe func(call types.BridgeCallInfo, outcome types.ToolOutcome),
	scope string,
	onStart func(call types.BridgeCallInfo),
) (map[string]any, error) {
	req := types.AsRecord(message)
	if req == nil {
		return nil, nil
	}
	id, hasID := req["id"]
	if !hasID || id == nil {
		return nil, nil
	}
	method := types.AsString(req["method"])
	params := types.AsRecord(req["params"])
	if params == nil {
		params = map[string]any{}
	}

	switch method {
	case "initialize":
		proto := types.AsString(params["protocolVersion"])
		if proto == "" {
			proto = mcpProtocolVersion
		}
		result := map[string]any{
			"protocolVersion": proto,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": b.serverName, "version": "1"},
		}
		if b.serverInstructions != "" {
			result["instructions"] = b.serverInstructions
		}
		return map[string]any{"jsonrpc": "2.0", "id": id, "result": result}, nil

	case "ping":
		return map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{}}, nil

	case "tools/list":
		return map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"result":  map[string]any{"tools": b.List(scope)},
		}, nil

	case "tools/call":
		name := types.AsString(params["name"])
		meta := types.AsRecord(params["_meta"])
		callID := ""
		if meta != nil {
			callID = types.AsString(meta["claudecode/toolUseId"])
		}
		if callID == "" {
			callID = fmt.Sprintf("%s:%v", name, id)
		}
		info := types.BridgeCallInfo{Name: name, Args: params["arguments"], CallID: callID}
		if onStart != nil {
			onStart(info)
		}
		outcome := b.Call(ctx, name, params["arguments"], callID)
		if observe != nil {
			observe(info, outcome)
		}
		res := map[string]any{
			"content": outcome.Result.Content,
		}
		if outcome.Result.StructuredContent != nil {
			res["structuredContent"] = outcome.Result.StructuredContent
		}
		if outcome.IsError {
			res["isError"] = true
		}
		return map[string]any{"jsonrpc": "2.0", "id": id, "result": res}, nil

	case "resources/list":
		return map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"resources": []any{}}}, nil

	case "prompts/list":
		return map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"prompts": []any{}}}, nil

	default:
		return map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"error": map[string]any{
				"code":    -32601,
				"message": fmt.Sprintf("Method not found: %s", method),
			},
		}, nil
	}
}

func failure(text string) types.ToolOutcome {
	return types.ToolOutcome{
		Result: types.NativeToolResult{
			Content: []types.NativeContentBlock{{Type: "text", Text: text}},
		},
		IsError: true,
	}
}

func normalizeSchema(schema map[string]any) map[string]any {
	if schema == nil {
		return map[string]any{"type": "object", "properties": map[string]any{}}
	}
	raw, err := json.Marshal(schema)
	if err != nil {
		return map[string]any{"type": "object", "properties": map[string]any{}}
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil || out == nil {
		return map[string]any{"type": "object", "properties": map[string]any{}}
	}
	if _, hasType := out["type"]; !hasType {
		out["type"] = "object"
		if _, hasProps := out["properties"]; !hasProps {
			out["properties"] = map[string]any{}
		}
	}
	return out
}

func validateArgs(schema map[string]any, input map[string]any) error {
	if schema == nil {
		return nil
	}
	if reqs, ok := schema["required"].([]string); ok {
		for _, field := range reqs {
			if _, present := input[field]; !present {
				return fmt.Errorf("/%s is required", field)
			}
		}
	} else if reqsAny, ok := schema["required"].([]any); ok {
		for _, r := range reqsAny {
			if field, ok := r.(string); ok {
				if _, present := input[field]; !present {
					return fmt.Errorf("/%s is required", field)
				}
			}
		}
	}
	props := types.AsRecord(schema["properties"])
	for k, v := range input {
		if props == nil {
			continue
		}
		propSchema := types.AsRecord(props[k])
		if propSchema == nil {
			continue
		}
		expectedType := types.AsString(propSchema["type"])
		if expectedType == "" || v == nil {
			continue
		}
		switch expectedType {
		case "string":
			if _, ok := v.(string); !ok {
				return fmt.Errorf("/%s must be a string", k)
			}
		case "number", "integer":
			if _, ok := v.(float64); !ok {
				if _, okInt := v.(int); !okInt {
					return fmt.Errorf("/%s must be a number", k)
				}
			}
		case "boolean":
			if _, ok := v.(bool); !ok {
				return fmt.Errorf("/%s must be a boolean", k)
			}
		case "object":
			if _, ok := v.(map[string]any); !ok {
				return fmt.Errorf("/%s must be an object", k)
			}
		case "array":
			if _, ok := v.([]any); !ok {
				return fmt.Errorf("/%s must be an array", k)
			}
		}
	}
	return nil
}
