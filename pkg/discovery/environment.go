package discovery

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/duinch-ai/agent-runtime/pkg/types"
)

var sharedEnvVars = map[string]bool{
	"PATH": true, "HOME": true, "USER": true, "LOGNAME": true, "SHELL": true,
	"TMPDIR": true, "TEMP": true, "TMP": true, "LANG": true, "LANGUAGE": true, "TZ": true,
	"XDG_CONFIG_HOME": true, "XDG_DATA_HOME": true, "XDG_STATE_HOME": true,
	"XDG_CACHE_HOME": true, "XDG_RUNTIME_DIR": true,
	"HTTP_PROXY": true, "HTTPS_PROXY": true, "ALL_PROXY": true, "NO_PROXY": true,
	"http_proxy": true, "https_proxy": true, "all_proxy": true, "no_proxy": true,
	"NODE_EXTRA_CA_CERTS": true, "SSL_CERT_FILE": true, "SSL_CERT_DIR": true,
	"SYSTEMROOT": true, "SYSTEMDRIVE": true, "WINDIR": true, "COMSPEC": true,
	"PATHEXT": true, "USERPROFILE": true, "APPDATA": true, "LOCALAPPDATA": true,
	"PROGRAMDATA": true, "PROGRAMFILES": true, "PROGRAMFILES(X86)": true,
	"HOMEDRIVE": true, "HOMEPATH": true, "USERNAME": true,
}

var runtimeKeepEnv = map[types.AgentRuntimeID][]string{
	types.RuntimeClaudeCode:  {"CLAUDE_CODE_OAUTH_TOKEN"},
	types.RuntimeCodex:       nil,
	types.RuntimeOpenCode:    {"OPENCODE_CONFIG_DIR", "OPENCODE_CONFIG"},
	types.RuntimeAntigravity: {"AGY_ADC_AUTH"},
}

// AgentEnvironment builds a sanitized child environment so host secrets and stray API keys
// never leak into a coding agent CLI.
func AgentEnvironment(
	rt types.AgentRuntimeID,
	binaryPath string,
	extra map[string]string,
	source map[string]string,
	shellPath string,
	externalMcpDisabledEnv string,
) map[string]string {
	if source == nil {
		source = envMapFromOS()
	}
	keep := make(map[string]bool, len(sharedEnvVars)+4)
	for k := range sharedEnvVars {
		keep[k] = true
	}
	for _, k := range runtimeKeepEnv[rt] {
		keep[k] = true
	}

	result := make(map[string]string)
	pathKey := "PATH"
	for name, val := range source {
		upper := strings.ToUpper(name)
		if keep[name] || keep[upper] || strings.HasPrefix(upper, "LC_") {
			result[name] = val
			if upper == "PATH" {
				pathKey = name
			}
		}
	}

	parts := []string{filepath.Dir(binaryPath)}
	if shellPath != "" {
		parts = append(parts, shellPath)
	}
	if cur := result[pathKey]; cur != "" {
		parts = append(parts, cur)
	}
	parts = append(parts, CommonBinaryDirectories("")...)
	result[pathKey] = uniquePath(parts)

	if externalMcpDisabledEnv != "" {
		result[externalMcpDisabledEnv] = "1"
	}
	for k, v := range extra {
		result[k] = v
	}
	return result
}

func envMapFromOS() map[string]string {
	out := make(map[string]string)
	for _, entry := range os.Environ() {
		if k, v, ok := strings.Cut(entry, "="); ok {
			out[k] = v
		}
	}
	return out
}

func CommonBinaryDirectories(home string) []string {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if runtime.GOOS == "windows" {
		var dirs []string
		if appData := os.Getenv("APPDATA"); appData != "" {
			dirs = append(dirs, filepath.Join(appData, "npm"))
		}
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			dirs = append(dirs,
				filepath.Join(local, "Programs", "claude"),
				filepath.Join(local, "Microsoft", "WinGet", "Links"),
			)
		}
		dirs = append(dirs,
			filepath.Join(home, ".local", "bin"),
			filepath.Join(home, ".bun", "bin"),
			filepath.Join(home, ".opencode", "bin"),
		)
		return dirs
	}
	dirs := []string{
		filepath.Join(home, ".local", "bin"),
		filepath.Join(home, ".claude", "local"),
		filepath.Join(home, ".opencode", "bin"),
		filepath.Join(home, ".bun", "bin"),
		filepath.Join(home, ".npm-global", "bin"),
		filepath.Join(home, ".volta", "bin"),
		filepath.Join(home, ".local", "share", "fnm", "aliases", "default", "bin"),
	}
	if matches, err := filepath.Glob(filepath.Join(home, ".local", "share", "fnm", "node-versions", "*", "installation", "bin")); err == nil {
		sort.Sort(sort.Reverse(sort.StringSlice(matches)))
		dirs = append(dirs, matches...)
	}
	if matches, err := filepath.Glob(filepath.Join(home, ".nvm", "versions", "node", "*", "bin")); err == nil {
		sort.Sort(sort.Reverse(sort.StringSlice(matches)))
		dirs = append(dirs, matches...)
	}
	dirs = append(dirs, "/opt/homebrew/bin", "/usr/local/bin")
	return dirs
}

var (
	shellPathMu        sync.Mutex
	cachedShellPath    string
	shellPathLoaded    bool
	shellPathUpdatedAt time.Time
	shellPathInFlight  chan struct{}
)

const shellPathRecheckCooldown = 5 * time.Second

func LoginShellPath(recheck bool) string {
	if runtime.GOOS == "windows" {
		return ""
	}
	for {
		shellPathMu.Lock()
		if shellPathLoaded && (!recheck || time.Since(shellPathUpdatedAt) < shellPathRecheckCooldown) {
			p := cachedShellPath
			shellPathMu.Unlock()
			return p
		}
		if shellPathInFlight != nil {
			ch := shellPathInFlight
			shellPathMu.Unlock()
			<-ch
			recheck = false
			continue
		}
		ch := make(chan struct{})
		shellPathInFlight = ch
		shellPathMu.Unlock()

		shell := os.Getenv("SHELL")
		if shell == "" {
			shell = "/bin/zsh"
		}
		home, _ := os.UserHomeDir()
		const marker = "__AGENT_RUNTIME_PATH__"
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		cmd := exec.CommandContext(ctx, shell, "-ilc", "printf '%s%s%s' '"+marker+"' \"$PATH\" '"+marker+"'")
		cmd.Env = []string{"HOME=" + home, "SHELL=" + shell, "TERM=dumb"}
		out, _ := cmd.Output()
		cancel()
		re := regexp.MustCompile(marker + `(.*)` + marker)
		found := ""
		if m := re.FindStringSubmatch(string(out)); len(m) > 1 {
			found = m[1]
		}

		shellPathMu.Lock()
		if found != "" || !shellPathLoaded {
			cachedShellPath = found
		}
		shellPathLoaded = cachedShellPath != ""
		shellPathUpdatedAt = time.Now()
		shellPathInFlight = nil
		close(ch)
		res := cachedShellPath
		shellPathMu.Unlock()
		return res
	}
}

func uniquePath(parts []string) string {
	sep := string(os.PathListSeparator)
	seen := make(map[string]bool)
	var out []string
	for _, part := range parts {
		for _, item := range strings.Split(part, sep) {
			if item == "" || seen[item] {
				continue
			}
			seen[item] = true
			out = append(out, item)
		}
	}
	return strings.Join(out, sep)
}
