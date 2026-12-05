package process

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/duinch-ai/agent-runtime/pkg/types"
)

const DefaultRPCTimeout = 60 * time.Second

type RPCError struct {
	Err  error
	Code int
}

func (e *RPCError) Error() string { return e.Err.Error() }
func (e *RPCError) Unwrap() error { return e.Err }

func RPCErrorCode(err error) (int, bool) {
	var target *RPCError
	if errors.As(err, &target) {
		return target.Code, true
	}
	return 0, false
}

type JsonRpcHandlers struct {
	ProcessDirectory string
	Notification     func(method string, params map[string]any)
	Request          func(method string, params map[string]any, requestID any) (any, error)
	Exit             func(failure string)
}

type pendingRPC struct {
	ch chan rpcResult
}

type rpcResult struct {
	val any
	err error
}

// JsonRpcProcess speaks newline-delimited JSON-RPC 2.0 over a child process's stdio.
type JsonRpcProcess struct {
	Proc     *AgentProcess
	Name     string
	handlers JsonRpcHandlers
	nextID   atomic.Int64
	mu       sync.Mutex
	pending  map[int64]*pendingRPC
	closed   error
}

func StartJsonRpcProcess(
	binaryPath string,
	args []string,
	cwd string,
	env map[string]string,
	name string,
	handlers JsonRpcHandlers,
) (*JsonRpcProcess, error) {
	j := &JsonRpcProcess{
		Name:     name,
		handlers: handlers,
		pending:  make(map[int64]*pendingRPC),
	}
	proc, err := StartAgentProcess(AgentProcessOptions{
		BinaryPath:       binaryPath,
		Args:             args,
		Cwd:              cwd,
		Env:              env,
		ProcessDirectory: handlers.ProcessDirectory,
		OnLine:           j.receive,
		OnExit: func(code int, exitErr error, stderr string) {
			failMsg := ProcessFailure(name, code, exitErr, stderr)
			failErr := errors.New(failMsg)
			j.mu.Lock()
			j.closed = failErr
			for id, p := range j.pending {
				p.ch <- rpcResult{err: failErr}
				delete(j.pending, id)
			}
			j.mu.Unlock()
			if handlers.Exit != nil {
				handlers.Exit(failMsg)
			}
		},
	})
	if err != nil {
		return nil, err
	}
	j.Proc = proc
	return j, nil
}

// Request sends a JSON-RPC request. A zero or negative timeout waits until ctx is cancelled.
func (j *JsonRpcProcess) Request(ctx context.Context, method string, params any, timeout time.Duration) (map[string]any, error) {
	j.mu.Lock()
	if j.closed != nil {
		err := j.closed
		j.mu.Unlock()
		return nil, err
	}
	id := j.nextID.Add(1)
	p := &pendingRPC{ch: make(chan rpcResult, 1)}
	j.pending[id] = p
	j.mu.Unlock()

	req := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	}
	if err := j.Proc.WriteJSON(req); err != nil {
		j.mu.Lock()
		delete(j.pending, id)
		j.mu.Unlock()
		return nil, err
	}

	var timerCh <-chan time.Time
	if timeout > 0 {
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		timerCh = timer.C
	}

	select {
	case res := <-p.ch:
		if res.err != nil {
			return nil, res.err
		}
		if m := types.AsRecord(res.val); m != nil {
			return m, nil
		}
		return map[string]any{}, nil
	case <-timerCh:
		j.mu.Lock()
		delete(j.pending, id)
		j.mu.Unlock()
		return nil, fmt.Errorf("%s did not answer %s", j.Name, method)
	case <-ctx.Done():
		j.mu.Lock()
		delete(j.pending, id)
		j.mu.Unlock()
		return nil, ctx.Err()
	}
}

func (j *JsonRpcProcess) Notify(method string, params any) error {
	msg := map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
	}
	if params != nil {
		msg["params"] = params
	}
	return j.Proc.WriteJSON(msg)
}

func (j *JsonRpcProcess) Stop() error {
	return j.Proc.Stop()
}

func (j *JsonRpcProcess) receive(line string) {
	var msg map[string]any
	if err := json.Unmarshal([]byte(line), &msg); err != nil {
		return
	}
	id, hasID := msg["id"]
	if method, ok := msg["method"].(string); ok && method != "" {
		params := types.AsRecord(msg["params"])
		if params == nil {
			params = map[string]any{}
		}
		if !hasID || id == nil {
			if j.handlers.Notification != nil {
				j.handlers.Notification(method, params)
			}
			return
		}
		go func() {
			if j.handlers.Request == nil {
				j.Proc.AnswerJSON(map[string]any{
					"jsonrpc": "2.0",
					"id":      id,
					"error":   map[string]any{"code": -32601, "message": "Unsupported request " + method},
				})
				return
			}
			res, err := j.handlers.Request(method, params, id)
			if err != nil {
				code := -32000
				if c, ok := RPCErrorCode(err); ok {
					code = c
				}
				j.Proc.AnswerJSON(map[string]any{
					"jsonrpc": "2.0",
					"id":      id,
					"error":   map[string]any{"code": code, "message": err.Error()},
				})
				return
			}
			j.Proc.AnswerJSON(map[string]any{
				"jsonrpc": "2.0",
				"id":      id,
				"result":  res,
			})
		}()
		return
	}

	numID, ok := id.(float64)
	if !ok {
		return
	}
	reqID := int64(numID)
	j.mu.Lock()
	p, exists := j.pending[reqID]
	if exists {
		delete(j.pending, reqID)
	}
	j.mu.Unlock()
	if !exists {
		return
	}

	if errObj := types.AsRecord(msg["error"]); errObj != nil {
		errMsg := types.AsString(errObj["message"])
		if errMsg == "" {
			errMsg = j.Name + " request failed"
		}
		baseErr := types.CLIProbeError(j.Name, errMsg)
		if codeVal, ok := errObj["code"].(float64); ok {
			p.ch <- rpcResult{err: &RPCError{Err: baseErr, Code: int(codeVal)}}
		} else {
			p.ch <- rpcResult{err: baseErr}
		}
		return
	}
	p.ch <- rpcResult{val: msg["result"]}
}
