package drivers

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"

	"github.com/duinch-ai/agent-runtime/pkg/process"
	"github.com/duinch-ai/agent-runtime/pkg/types"
)

func randID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

type claudeTurn struct {
	ctx           context.Context
	sink          types.NativeTurnSink
	readOnly      bool
	done          chan types.NativeTurnOutcome
	bridgeResults *types.BridgeResults
}

// ClaudeCodeDriver implements Claude Code's stream-json + stdio control protocol.
type ClaudeCodeDriver struct {
	ctx       types.DriverContext
	mu        sync.Mutex
	proc      *process.AgentProcess
	sessionID string
	turn      *claudeTurn
}

func NewClaudeCodeDriver(ctx types.DriverContext) *ClaudeCodeDriver {
	return &ClaudeCodeDriver{
		ctx:       ctx,
		sessionID: ctx.Resume,
	}
}

func (d *ClaudeCodeDriver) RunTurn(ctx context.Context, input types.NativeTurnInput, sink types.NativeTurnSink) (types.NativeTurnOutcome, error) {
	cli, err := d.ensureProcess()
	if err != nil {
		return types.NativeTurnOutcome{Status: "failed", Error: err.Error()}, nil
	}

	turn := &claudeTurn{
		ctx:           ctx,
		sink:          sink,
		readOnly:      input.ReadOnly,
		done:          make(chan types.NativeTurnOutcome, 1),
		bridgeResults: types.NewBridgeResults(),
	}
	d.mu.Lock()
	d.turn = turn
	sid := d.sessionID
	d.mu.Unlock()

	content := []any{map[string]any{"type": "text", "text": input.Text}}
	for _, img := range input.Images {
		content = append(content, map[string]any{
			"type": "image",
			"source": map[string]any{
				"type":       "base64",
				"media_type": img.MimeType,
				"data":       img.Data,
			},
		})
	}
	msg := map[string]any{
		"type":    "user",
		"message": map[string]any{"role": "user", "content": content},
	}
	if sid != "" {
		msg["session_id"] = sid
	}
	if err := cli.WriteJSON(msg); err != nil {
		d.mu.Lock()
		if d.turn == turn {
			d.turn = nil
		}
		d.mu.Unlock()
		return types.NativeTurnOutcome{Status: "failed", Error: err.Error()}, nil
	}

	select {
	case out := <-turn.done:
		return out, nil
	case <-ctx.Done():
		_ = d.Interrupt(context.Background())
		return types.NativeTurnOutcome{Status: "aborted", Resumable: true}, nil
	}
}

func (d *ClaudeCodeDriver) Interrupt(_ context.Context) error {
	d.mu.Lock()
	proc := d.proc
	d.mu.Unlock()
	if proc != nil {
		proc.AnswerJSON(map[string]any{
			"type":       "control_request",
			"request_id": "interrupt-" + randID(),
			"request":    map[string]any{"subtype": "interrupt"},
		})
	}
	return nil
}

func (d *ClaudeCodeDriver) Dispose(_ context.Context) error {
	d.mu.Lock()
	proc := d.proc
	d.proc = nil
	d.mu.Unlock()
	if proc != nil {
		return proc.Stop()
	}
	return nil
}

func (d *ClaudeCodeDriver) ensureProcess() (*process.AgentProcess, error) {
	d.mu.Lock()
	if d.proc != nil && d.proc.Running() {
		p := d.proc
		d.mu.Unlock()
		return p, nil
	}
	d.mu.Unlock()

	c := d.ctx
	args := []string{
		"-p",
		"--input-format", "stream-json",
		"--output-format", "stream-json",
		"--verbose",
		"--include-partial-messages",
		"--permission-prompt-tool", "stdio",
		"--model", c.Model,
	}
	if c.ReasoningLevel != "" {
		args = append(args, "--effort", c.ReasoningLevel)
	}
	if c.PermissionMode != "" && c.PermissionMode != "default" {
		args = append(args, "--permission-mode", string(c.PermissionMode))
	}
	if c.Resume != "" {
		args = append(args, "--resume", c.Resume)
	}
	if c.Sealed != nil {
		args = append(args, "--setting-sources", "", "--strict-mcp-config", "--tools", "")
		if c.Instructions != "" {
			args = append(args, "--system-prompt", c.Instructions)
		}
		if c.Sealed.Ephemeral {
			args = append(args, "--no-session-persistence")
		}
	} else if c.Instructions != "" {
		args = append(args, "--append-system-prompt", c.Instructions)
	}

	var cli *process.AgentProcess
	var err error
	cli, err = process.StartAgentProcess(process.AgentProcessOptions{
		BinaryPath:       c.BinaryPath,
		Args:             args,
		Cwd:              c.WorkspacePath,
		Env:              c.Env,
		ProcessDirectory: c.ProcessDirectory,
		OnLine: func(line string) {
			d.onLine(line, cli)
		},
		OnExit: func(_ int, _ error, stderr string) {
			d.mu.Lock()
			if d.proc == cli {
				d.proc = nil
			}
			turn := d.turn
			d.turn = nil
			d.mu.Unlock()
			if turn != nil {
				if turn.ctx.Err() != nil {
					turn.done <- types.NativeTurnOutcome{Status: "aborted"}
				} else {
					lines := strings.Split(strings.TrimSpace(stderr), "\n")
					msg := strings.TrimSpace(lines[len(lines)-1])
					if msg == "" {
						msg = "Claude Code exited unexpectedly"
					}
					turn.done <- types.NativeTurnOutcome{Status: "failed", Error: msg}
				}
			}
		},
	})
	if err != nil {
		return nil, err
	}
	d.mu.Lock()
	d.proc = cli
	d.mu.Unlock()

	sdkServers := []string{}
	if c.Bridge != nil && len(c.Bridge.Names()) > 0 {
		sdkServers = []string{c.Bridge.ServerName()}
	}
	_ = cli.WriteJSON(map[string]any{
		"type":       "control_request",
		"request_id": "init-" + randID(),
		"request": map[string]any{
			"subtype":       "initialize",
			"sdkMcpServers": sdkServers,
		},
	})
	return cli, nil
}

var claudeSessionNotFoundRe = regexp.MustCompile(`(?i)no conversation found|session .* not found`)

func (d *ClaudeCodeDriver) onLine(line string, cli *process.AgentProcess) {
	var msg map[string]any
	if err := json.Unmarshal([]byte(line), &msg); err != nil {
		return
	}
	if sid := types.AsString(msg["session_id"]); sid != "" {
		d.mu.Lock()
		if d.sessionID == "" {
			d.sessionID = sid
			if d.turn != nil {
				d.turn.sink.NativeSession(sid)
			}
		}
		d.mu.Unlock()
	}

	if types.AsString(msg["type"]) == "control_request" {
		go d.handleControl(msg, cli)
		return
	}

	d.mu.Lock()
	turn := d.turn
	d.mu.Unlock()
	if turn == nil {
		return
	}

	switch types.AsString(msg["type"]) {
	case "stream_event":
		ev := types.AsRecord(msg["event"])
		if ev != nil && types.AsString(ev["type"]) == "content_block_delta" {
			delta := types.AsRecord(ev["delta"])
			key := fmt.Sprintf("block-%d", types.AsInt(ev["index"]))
			if delta != nil {
				switch types.AsString(delta["type"]) {
				case "text_delta":
					if t := types.AsString(delta["text"]); t != "" {
						turn.sink.Text(key, t)
					}
				case "thinking_delta":
					if t := types.AsString(delta["thinking"]); t != "" {
						turn.sink.Thinking(key, t)
					}
				}
			}
		}
	case "result":
		d.mu.Lock()
		if d.turn == turn {
			d.turn = nil
		}
		d.mu.Unlock()

		if usage := types.AsRecord(msg["usage"]); usage != nil {
			turn.sink.Spent(types.NativeUsage{
				Input:      types.AsInt(usage["input_tokens"]),
				Output:     types.AsInt(usage["output_tokens"]),
				CacheRead:  types.AsInt(usage["cache_read_input_tokens"]),
				CacheWrite: types.AsInt(usage["cache_creation_input_tokens"]),
			})
		}
		if isErr, _ := msg["is_error"].(bool); isErr {
			errText := types.AsString(msg["result"])
			if errText == "" {
				errText = "Claude Code turn failed"
			}
			turn.done <- types.NativeTurnOutcome{Status: "failed", Error: errText}
			return
		}
		if turn.ctx.Err() != nil {
			turn.done <- types.NativeTurnOutcome{Status: "aborted", Resumable: true}
			return
		}
		turn.done <- types.NativeTurnOutcome{Status: "completed"}
	}
}

func (d *ClaudeCodeDriver) handleControl(msg map[string]any, cli *process.AgentProcess) {
	reqID := types.AsString(msg["request_id"])
	req := types.AsRecord(msg["request"])
	if req == nil {
		return
	}
	d.mu.Lock()
	turn := d.turn
	d.mu.Unlock()

	switch types.AsString(req["subtype"]) {
	case "mcp_message":
		ctx := context.Background()
		if turn != nil {
			ctx = turn.ctx
		}
		answer, _ := d.ctx.Bridge.Handle(
			ctx,
			req["message"],
			func(call types.BridgeCallInfo, outcome types.ToolOutcome) {
				if turn != nil {
					turn.bridgeResults.Record(call.CallID, outcome)
					turn.sink.ToolResult(call.CallID, outcome.Result, outcome.IsError)
				}
			},
			"active",
			func(call types.BridgeCallInfo) {
				if turn != nil {
					args := types.AsRecord(call.Args)
					if args == nil {
						args = map[string]any{}
					}
					turn.sink.ToolCall(call.CallID, call.Name, args)
					turn.sink.ToolStarted(call.CallID)
				}
			},
		)
		if answer == nil {
			answer = map[string]any{}
		}
		cli.AnswerJSON(map[string]any{
			"type": "control_response",
			"response": map[string]any{
				"subtype":    "success",
				"request_id": reqID,
				"response":   map[string]any{"mcp_response": answer},
			},
		})

	case "can_use_tool":
		toolName := types.AsString(req["tool_name"])
		if toolName == "" {
			toolName = "tool"
		}
		input := types.AsRecord(req["input"])
		if input == nil {
			input = map[string]any{}
		}
		isBridged := d.ctx.Bridge != nil && strings.HasPrefix(toolName, "mcp__"+d.ctx.Bridge.ServerName()+"__")
		if isBridged || d.ctx.PermissionMode == "bypassPermissions" {
			cli.AnswerJSON(map[string]any{
				"type": "control_response",
				"response": map[string]any{
					"subtype":    "success",
					"request_id": reqID,
					"response":   map[string]any{"behavior": "allow", "updatedInput": input},
				},
			})
			return
		}
		if turn == nil || turn.readOnly || d.ctx.Sealed != nil {
			cli.AnswerJSON(map[string]any{
				"type": "control_response",
				"response": map[string]any{
					"subtype":    "success",
					"request_id": reqID,
					"response":   map[string]any{"behavior": "deny", "message": types.PlanningDenial},
				},
			})
			return
		}
		rawIn, _ := json.Marshal(input)
		decision, err := turn.sink.RequestApproval(turn.ctx, types.ApprovalRequestDetails{
			Kind:  types.ApprovalTool,
			Tool:  toolName,
			Input: string(rawIn),
		}, "")
		if err != nil || decision == types.DecisionDeny {
			cli.AnswerJSON(map[string]any{
				"type": "control_response",
				"response": map[string]any{
					"subtype":    "success",
					"request_id": reqID,
					"response":   map[string]any{"behavior": "deny", "message": "Denied by user"},
				},
			})
			return
		}
		cli.AnswerJSON(map[string]any{
			"type": "control_response",
			"response": map[string]any{
				"subtype":    "success",
				"request_id": reqID,
				"response":   map[string]any{"behavior": "allow", "updatedInput": input},
			},
		})
	}
}
