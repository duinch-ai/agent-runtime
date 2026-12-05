package process

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/duinch-ai/agent-runtime/pkg/types"
)

const stderrTailLimit = 8000

var (
	hookMu           sync.RWMutex
	processEventHook func(types.ProcessEvent)

	liveMu sync.Mutex
	live   = make(map[*AgentProcess]struct{})
)

func SetProcessLifecycleHook(hook func(types.ProcessEvent)) {
	hookMu.Lock()
	defer hookMu.Unlock()
	processEventHook = hook
}

func emitProcessEvent(action string, pid int) {
	hookMu.RLock()
	h := processEventHook
	hookMu.RUnlock()
	if h != nil && pid > 0 {
		h(types.ProcessEvent{Action: action, PID: pid})
	}
}

// StopAllAgentProcesses gracefully terminates all active managed agent processes.
func StopAllAgentProcesses() {
	liveMu.Lock()
	procs := make([]*AgentProcess, 0, len(live))
	for p := range live {
		procs = append(procs, p)
	}
	liveMu.Unlock()

	var wg sync.WaitGroup
	for _, p := range procs {
		wg.Add(1)
		go func(ap *AgentProcess) {
			defer wg.Done()
			_ = ap.Stop()
		}(p)
	}
	wg.Wait()
}

type AgentProcessOptions struct {
	BinaryPath       string
	Args             []string
	Cwd              string
	Env              map[string]string
	ProcessDirectory string
	OnLine           func(line string)
	OnExit           func(code int, err error, stderr string)
}

func ProcessFailure(name string, code int, err error, stderr string) string {
	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	if last := strings.TrimSpace(lines[len(lines)-1]); last != "" {
		return last
	}
	if err != nil {
		return fmt.Sprintf("%s exited: %v", name, err)
	}
	if code != 0 {
		return fmt.Sprintf("%s exited with code %d", name, code)
	}
	return fmt.Sprintf("%s exited unexpectedly", name)
}

type AgentProcess struct {
	cmd      *exec.Cmd
	stdin    io.WriteCloser
	stdinMu  sync.Mutex
	stderrMu sync.Mutex
	stderr   string
	running  atomic.Bool
	done     chan struct{}
	stopOnce sync.Once
	pid      int
}

func StartAgentProcess(opts AgentProcessOptions) (*AgentProcess, error) {
	cmd := exec.Command(opts.BinaryPath, opts.Args...)
	cmd.Dir = opts.Cwd
	envSlice := make([]string, 0, len(opts.Env))
	for k, v := range opts.Env {
		envSlice = append(envSlice, k+"="+v)
	}
	cmd.Env = envSlice
	configureProcAttr(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}

	if err := cmd.Start(); err != nil {
		return nil, err
	}

	ap := &AgentProcess{
		cmd:   cmd,
		stdin: stdin,
		done:  make(chan struct{}),
		pid:   cmd.Process.Pid,
	}
	ap.running.Store(true)

	liveMu.Lock()
	live[ap] = struct{}{}
	liveMu.Unlock()

	emitProcessEvent("started", ap.pid)
	var untrack func()
	if opts.ProcessDirectory != "" {
		untrack = TrackAgentProcess(opts.ProcessDirectory, ap.pid)
	}

	var ioWG sync.WaitGroup
	ioWG.Add(2)
	go func() {
		defer ioWG.Done()
		buf := make([]byte, 4096)
		for {
			n, rerr := stderrPipe.Read(buf)
			if n > 0 {
				ap.appendStderr(string(buf[:n]))
			}
			if rerr != nil {
				return
			}
		}
	}()

	go func() {
		defer ioWG.Done()
		reader := bufio.NewReaderSize(stdout, 64*1024)
		for {
			line, rerr := reader.ReadString('\n')
			if len(line) > 0 && opts.OnLine != nil {
				trimmed := strings.TrimRight(line, "\r\n")
				opts.OnLine(trimmed)
			}
			if rerr != nil {
				return
			}
		}
	}()

	go func() {
		ioWG.Wait()
		waitErr := cmd.Wait()
		ap.running.Store(false)
		liveMu.Lock()
		delete(live, ap)
		liveMu.Unlock()
		if untrack != nil {
			untrack()
		}
		emitProcessEvent("stopped", ap.pid)
		code := 0
		if cmd.ProcessState != nil {
			code = cmd.ProcessState.ExitCode()
		}
		if opts.OnExit != nil {
			opts.OnExit(code, waitErr, ap.Stderr())
		}
		close(ap.done)
	}()

	return ap, nil
}

func (p *AgentProcess) appendStderr(chunk string) {
	p.stderrMu.Lock()
	defer p.stderrMu.Unlock()
	p.stderr += chunk
	if len(p.stderr) > stderrTailLimit {
		p.stderr = p.stderr[len(p.stderr)-stderrTailLimit:]
	}
}

func (p *AgentProcess) Stderr() string {
	p.stderrMu.Lock()
	defer p.stderrMu.Unlock()
	return p.stderr
}

func (p *AgentProcess) Running() bool {
	return p.running.Load()
}

func (p *AgentProcess) WriteJSON(msg any) error {
	raw, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	p.stdinMu.Lock()
	defer p.stdinMu.Unlock()
	if !p.running.Load() || p.stdin == nil {
		return errors.New("the agent process is not running")
	}
	_, err = p.stdin.Write(raw)
	return err
}

func (p *AgentProcess) AnswerJSON(msg any) {
	if !p.running.Load() {
		return
	}
	_ = p.WriteJSON(msg)
}

func (p *AgentProcess) Stop() error {
	p.stopOnce.Do(func() {
		p.stdinMu.Lock()
		if p.stdin != nil {
			_ = p.stdin.Close()
		}
		p.stdinMu.Unlock()

		if !p.running.Load() {
			SignalProcessTree(p.pid, true)
			<-p.done
			return
		}
		SignalProcessTree(p.pid, false)
		select {
		case <-p.done:
			SignalProcessTree(p.pid, true)
			return
		case <-time.After(3 * time.Second):
		}
		SignalProcessTree(p.pid, true)
		select {
		case <-p.done:
		case <-time.After(500 * time.Millisecond):
		}
	})
	return nil
}
