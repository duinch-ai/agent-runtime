package process

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

type processRecord struct {
	Version       int    `json:"version"`
	PID           int    `json:"pid"`
	Identity      string `json:"identity"`
	Owner         int    `json:"owner"`
	OwnerIdentity string `json:"ownerIdentity"`
}

type dirLeaseRecord struct {
	Version  int    `json:"version"`
	PID      int    `json:"pid"`
	Identity string `json:"identity"`
}

var (
	ownIdentityMu sync.Mutex
	ownIdentity   string
)

func ProcessIdentity(pid int) string {
	if pid <= 0 {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
			fmt.Sprintf(`$p = Get-Process -Id %d -ErrorAction SilentlyContinue; if ($p) { $p.StartTime.ToUniversalTime().Ticks; $p.Path }`, pid))
	} else {
		cmd = exec.CommandContext(ctx, "/bin/ps", "-p", strconv.Itoa(pid), "-o", "lstart=", "-o", "comm=")
	}
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func daemonIdentity() string {
	ownIdentityMu.Lock()
	defer ownIdentityMu.Unlock()
	if ownIdentity == "" {
		ownIdentity = ProcessIdentity(os.Getpid())
	}
	return ownIdentity
}

func originalProcessLives(pid int, identity string, cache map[int]string) bool {
	current, ok := cache[pid]
	if !ok {
		current = ProcessIdentity(pid)
		cache[pid] = current
	}
	if current != "" {
		return current == identity
	}
	return isProcessAlive(pid)
}

type AgentDirectoryLease struct {
	mu       sync.Mutex
	released bool
	done     chan struct{}
}

func LeaseAgentDirectory(dir string) *AgentDirectoryLease {
	lease := &AgentDirectoryLease{done: make(chan struct{})}
	go func() {
		defer close(lease.done)
		id := daemonIdentity()
		if id == "" {
			return
		}
		lease.mu.Lock()
		rel := lease.released
		lease.mu.Unlock()
		if rel {
			return
		}
		raw, _ := json.Marshal(dirLeaseRecord{Version: 1, PID: os.Getpid(), Identity: id})
		_ = os.WriteFile(filepath.Join(dir, ".owner.json"), raw, 0o600)
	}()
	return lease
}

func (l *AgentDirectoryLease) Release() {
	l.mu.Lock()
	l.released = true
	l.mu.Unlock()
	<-l.done
}

func RecoverAgentDirectories(root string) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	cache := make(map[int]string)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		raw, err := os.ReadFile(filepath.Join(dir, ".owner.json"))
		if err != nil {
			continue
		}
		var lease dirLeaseRecord
		if err := json.Unmarshal(raw, &lease); err != nil {
			continue
		}
		if lease.Version != 1 || lease.PID <= 0 || lease.Identity == "" {
			continue
		}
		if !originalProcessLives(lease.PID, lease.Identity, cache) {
			_ = os.RemoveAll(dir)
		}
	}
}

func TrackAgentProcess(directory string, pid int) func() {
	var mu sync.Mutex
	var recordPath string
	closed := false

	go func() {
		id := ProcessIdentity(pid)
		ownerID := daemonIdentity()
		mu.Lock()
		isClosed := closed
		mu.Unlock()
		if id == "" || ownerID == "" || isClosed {
			return
		}
		_ = os.MkdirAll(directory, 0o700)
		p := filepath.Join(directory, fmt.Sprintf("%d-%d.json", os.Getpid(), pid))
		raw, _ := json.Marshal(processRecord{
			Version:       1,
			PID:           pid,
			Identity:      id,
			Owner:         os.Getpid(),
			OwnerIdentity: ownerID,
		})
		if err := os.WriteFile(p, raw, 0o600); err != nil {
			return
		}
		mu.Lock()
		recordPath = p
		isClosed = closed
		mu.Unlock()
		if isClosed {
			_ = os.Remove(p)
		}
	}()

	return func() {
		mu.Lock()
		closed = true
		p := recordPath
		mu.Unlock()
		if p != "" {
			_ = os.Remove(p)
		}
	}
}

var pidFileRe = regexp.MustCompile(`^\d+-\d+\.json$`)

func RecoverAgentProcesses(directory string) {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return
	}
	cache := make(map[int]string)
	for _, entry := range entries {
		if !pidFileRe.MatchString(entry.Name()) {
			continue
		}
		p := filepath.Join(directory, entry.Name())
		raw, err := os.ReadFile(p)
		if err != nil {
			_ = os.Remove(p)
			continue
		}
		var rec processRecord
		if err := json.Unmarshal(raw, &rec); err != nil || rec.Version != 1 || rec.Owner <= 0 || rec.PID <= 0 || rec.Identity == "" || rec.OwnerIdentity == "" {
			_ = os.Remove(p)
			continue
		}
		if originalProcessLives(rec.Owner, rec.OwnerIdentity, cache) {
			continue
		}
		if ProcessIdentity(rec.PID) == rec.Identity {
			SignalProcessTree(rec.PID, true)
		}
		_ = os.Remove(p)
	}
}
