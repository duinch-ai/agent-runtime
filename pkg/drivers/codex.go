package drivers

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/duinch-ai/agent-runtime/pkg/process"
	"github.com/duinch-ai/agent-runtime/pkg/types"
)

type CodexAppServer struct {
	*process.JsonRpcProcess
}

func StartCodexAppServer(binaryPath, cwd string, env map[string]string, handlers process.JsonRpcHandlers) (*CodexAppServer, error) {
	rpc, err := process.StartJsonRpcProcess(binaryPath, []string{"app-server"}, cwd, env, "Codex", handlers)
	if err != nil {
		return nil, err
	}
	return &CodexAppServer{JsonRpcProcess: rpc}, nil
}

func (s *CodexAppServer) Initialize(ctx context.Context, clientName, clientVersion string, timeout time.Duration) (map[string]any, error) {
	res, err := s.Request(ctx, "initialize", map[string]any{
		"clientInfo":   map[string]any{"name": clientName, "version": clientVersion},
		"capabilities": map[string]any{"experimentalApi": true},
	}, timeout)
	if err != nil {
		return nil, err
	}
	_ = s.Notify("initialized", map[string]any{})
	return res, nil
}

type codexTurn struct {
	ctx    context.Context
	sink   types.NativeTurnSink
	turnID string
	done   chan types.NativeTurnOutcome
}

// CodexDriver implements Codex App Server JSON-RPC.
type CodexDriver struct {
	ctx            types.DriverContext
	mu             sync.Mutex
	server         *CodexAppServer
	threadID       string
	turn           *codexTurn
	lifetimeCancel context.CancelFunc
}

func NewCodexDriver(ctx types.DriverContext) *CodexDriver {
	return &CodexDriver{
		ctx:      ctx,
		threadID: ctx.Resume,
	}
}

func (d *CodexDriver) RunTurn(ctx context.Context, input types.NativeTurnInput, sink types.NativeTurnSink) (types.NativeTurnOutcome, error) {
	srv, threadID, err := d.ensureThread(ctx)
	if err != nil {
		return types.NativeTurnOutcome{Status: "failed", Error: err.Error()}, nil
	}
	sink.NativeSession(threadID)

	turn := &codexTurn{
		ctx:  ctx,
		sink: sink,
		done: make(chan types.NativeTurnOutcome, 1),
	}
	d.mu.Lock()
	d.turn = turn
	d.mu.Unlock()

	items := []any{map[string]any{"type": "text", "text": input.Text}}
	for _, img := range input.Images {
		items = append(items, map[string]any{
			"type": "image",
			"url":  fmt.Sprintf("data:%s;base64,%s", img.MimeType, img.Data),
		})
	}
	params := map[string]any{
		"threadId": threadID,
		"input":    items,
		"model":    d.ctx.Model,
	}
	if d.ctx.ReasoningLevel != "" {
		params["effort"] = d.ctx.ReasoningLevel
	}
	if input.ReadOnly {
		params["sandboxPolicy"] = map[string]any{"type": "readOnly"}
	}

	res, err := srv.Request(ctx, "turn/start", params, process.DefaultRPCTimeout)
	if err != nil {
		d.mu.Lock()
		if d.turn == turn {
			d.turn = nil
		}
		d.mu.Unlock()
		return types.NativeTurnOutcome{Status: "failed", Error: err.Error()}, nil
	}
	if tObj := types.AsRecord(res["turn"]); tObj != nil {
		d.mu.Lock()
		turn.turnID = types.AsString(tObj["id"])
		d.mu.Unlock()
	}

	select {
	case out := <-turn.done:
		return out, nil
	case <-ctx.Done():
		_ = d.Interrupt(context.Background())
		return types.NativeTurnOutcome{Status: "aborted", Resumable: true}, nil
	}
}

func (d *CodexDriver) Interrupt(ctx context.Context) error {
	d.mu.Lock()
	srv := d.server
	tid := d.threadID
	turnID := ""
	if d.turn != nil {
		turnID = d.turn.turnID
	}
	d.mu.Unlock()
	if srv == nil || tid == "" || turnID == "" {
		return nil
	}
	_, _ = srv.Request(ctx, "turn/interrupt", map[string]any{"threadId": tid, "turnId": turnID}, 5*time.Second)
	return nil
}

func (d *CodexDriver) Dispose(_ context.Context) error {
	d.mu.Lock()
	cancel := d.lifetimeCancel
	srv := d.server
	d.server = nil
	d.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if srv != nil {
		return srv.Stop()
	}
	return nil
}

func (d *CodexDriver) ensureThread(ctx context.Context) (*CodexAppServer, string, error) {
	d.mu.Lock()
	if d.server != nil && d.server.Proc.Running() && d.threadID != "" {
		s, t := d.server, d.threadID
		d.mu.Unlock()
		return s, t, nil
	}
	resumeID := d.threadID
	d.mu.Unlock()

	lifetimeCtx, cancel := context.WithCancel(context.Background())
	var srv *CodexAppServer
	var err error
	srv, err = StartCodexAppServer(d.ctx.BinaryPath, d.ctx.WorkspacePath, d.ctx.Env, process.JsonRpcHandlers{
		ProcessDirectory: d.ctx.ProcessDirectory,
		Notification:     d.onNotification,
		Request: func(method string, params map[string]any, _ any) (any, error) {
			return d.onRequest(method, params)
		},
		Exit: func(_ string) {
			cancel()
			d.mu.Lock()
			if d.server == srv {
				d.server = nil
			}
			turn := d.turn
			d.turn = nil
			d.mu.Unlock()
			if turn != nil {
				if turn.ctx.Err() != nil {
					turn.done <- types.NativeTurnOutcome{Status: "aborted"}
				} else {
					turn.done <- types.NativeTurnOutcome{Status: "failed", Error: "Codex app-server exited unexpectedly"}
				}
			}
		},
	})
	if err != nil {
		cancel()
		return nil, "", err
	}

	if _, err := srv.Initialize(ctx, d.ctx.Host.AppID, d.ctx.Host.AppVersion, process.DefaultRPCTimeout); err != nil {
		cancel()
		_ = srv.Stop()
		return nil, "", err
	}

	mcpServers := map[string]any{}
	if d.ctx.HttpBridge != nil && d.ctx.Bridge != nil && len(d.ctx.Bridge.Names()) > 0 {
		reg, err := d.ctx.HttpBridge(types.HttpBridgeHandlers{
			Ctx:     lifetimeCtx,
			ListAll: true,
			Active: func() bool {
				d.mu.Lock()
				t := d.turn
				d.mu.Unlock()
				return t != nil && t.ctx.Err() == nil
			},
			CallCtx: func() context.Context {
				d.mu.Lock()
				t := d.turn
				d.mu.Unlock()
				if t != nil {
					return t.ctx
				}
				return lifetimeCtx
			},
			OnStart: func(call types.BridgeCallInfo) {
				d.mu.Lock()
				t := d.turn
				d.mu.Unlock()
				if t != nil {
					args := types.AsRecord(call.Args)
					if args == nil {
						args = map[string]any{}
					}
					t.sink.ToolCall(call.CallID, call.Name, args)
					t.sink.ToolStarted(call.CallID)
				}
			},
			Observe: func(call types.BridgeCallInfo, outcome types.ToolOutcome) {
				d.mu.Lock()
				t := d.turn
				d.mu.Unlock()
				if t != nil {
					t.sink.ToolResult(call.CallID, outcome.Result, outcome.IsError)
				}
			},
		})
		if err != nil {
			cancel()
			_ = srv.Stop()
			return nil, "", err
		}
		mcpServers[d.ctx.Bridge.ServerName()] = map[string]any{
			"url":          reg.URL,
			"http_headers": map[string]string{"Authorization": "Bearer " + reg.Token},
		}
	}

	var threadRes map[string]any
	if resumeID != "" {
		threadRes, err = srv.Request(ctx, "thread/resume", map[string]any{
			"threadId": resumeID,
			"cwd":      d.ctx.WorkspacePath,
		}, process.DefaultRPCTimeout)
	} else {
		p := map[string]any{
			"cwd":   d.ctx.WorkspacePath,
			"model": d.ctx.Model,
		}
		if d.ctx.Instructions != "" {
			p["developerInstructions"] = d.ctx.Instructions
		}
		if len(mcpServers) > 0 {
			p["config"] = map[string]any{"mcp_servers": mcpServers}
		}
		threadRes, err = srv.Request(ctx, "thread/start", p, process.DefaultRPCTimeout)
	}
	if err != nil {
		cancel()
		_ = srv.Stop()
		return nil, "", err
	}

	tid := resumeID
	if tObj := types.AsRecord(threadRes["thread"]); tObj != nil {
		if id := types.AsString(tObj["id"]); id != "" {
			tid = id
		}
	}
	if tid == "" {
		cancel()
		_ = srv.Stop()
		return nil, "", errors.New("Codex did not return a thread ID")
	}

	d.mu.Lock()
	d.server = srv
	d.threadID = tid
	d.lifetimeCancel = cancel
	d.mu.Unlock()
	return srv, tid, nil
}

func (d *CodexDriver) onNotification(method string, params map[string]any) {
	d.mu.Lock()
	turn := d.turn
	d.mu.Unlock()
	if turn == nil {
		return
	}
	switch method {
	case "item/agentMessage/delta":
		if delta := types.AsString(params["delta"]); delta != "" {
			key := types.AsString(params["itemId"])
			if key == "" {
				key = "text"
			}
			turn.sink.Text(key, delta)
		}
	case "item/reasoning/summaryTextDelta":
		if delta := types.AsString(params["delta"]); delta != "" {
			key := types.AsString(params["itemId"])
			if key == "" {
				key = "thought"
			}
			turn.sink.Thinking(key, delta)
		}
	case "turn/completed":
		d.mu.Lock()
		if d.turn == turn {
			d.turn = nil
		}
		d.mu.Unlock()
		tObj := types.AsRecord(params["turn"])
		if usage := types.AsRecord(tObj["usage"]); usage != nil {
			turn.sink.Spent(types.NativeUsage{
				Input:     types.AsInt(usage["input_tokens"]),
				Output:    types.AsInt(usage["output_tokens"]),
				CacheRead: types.AsInt(usage["cached_input_tokens"]),
			})
		}
		switch types.AsString(tObj["status"]) {
		case "interrupted":
			turn.done <- types.NativeTurnOutcome{Status: "aborted", Resumable: true}
		case "failed":
			errMsg := "Codex turn failed"
			if eObj := types.AsRecord(tObj["error"]); eObj != nil {
				if m := types.AsString(eObj["message"]); m != "" {
					errMsg = m
				}
			}
			turn.done <- types.NativeTurnOutcome{Status: "failed", Error: errMsg}
		default:
			turn.done <- types.NativeTurnOutcome{Status: "completed"}
		}
	}
}

func (d *CodexDriver) onRequest(method string, params map[string]any) (any, error) {
	d.mu.Lock()
	turn := d.turn
	d.mu.Unlock()
	if method == "item/commandExecution/requestApproval" || method == "item/fileChange/requestApproval" {
		if d.ctx.PermissionMode == ":danger-full-access" {
			return map[string]any{"decision": "accept"}, nil
		}
		if turn == nil || d.ctx.Sealed != nil {
			return map[string]any{"decision": "decline"}, nil
		}
		kind := types.ApprovalFile
		tool := "edit"
		if strings.Contains(method, "command") {
			kind = types.ApprovalCommand
			tool = "shell"
		}
		decision, err := turn.sink.RequestApproval(turn.ctx, types.ApprovalRequestDetails{
			Kind:    kind,
			Tool:    tool,
			Command: types.AsString(params["command"]),
			Reason:  types.AsString(params["reason"]),
		}, "")
		if err != nil || decision == types.DecisionDeny {
			return map[string]any{"decision": "decline"}, nil
		}
		return map[string]any{"decision": "accept"}, nil
	}
	return map[string]any{}, nil
}
