# agent-runtime

**Embeddable Go SDK, Headless/Tray Manager & Web UI** for discovering, installing, managing multi-account quotas, and running local coding-agent CLIs (`agy`, `claude`, `codex`, `opencode`, and any ACP v1 CLI) across **macOS, Windows, and Linux**.

Repo: `github.com/duinch-ai/agent-runtime`

---

## Supported Runtimes

| Runtime ID | CLI | Protocol | Multi-Account & Quota | Auto Install / Update |
| --- | --- | --- | --- | --- |
| `antigravity-cli` | `agy` | ACP v1 (`agy acp`) | Keychain vault + `5h`/`7d` quota | Antigravity App |
| `claude-code-cli` | `claude` | `stream-json` + control | Vault symlink + Keychain + `5h`/`7d` | `npm install -g @anthropic-ai/claude-code@latest` |
| `codex-cli` | `codex` | App Server JSON-RPC | Vault symlink + `account/rateLimits/read` | `npm install -g @openai/codex@latest` |
| `opencode-cli` | `opencode` | Local HTTP (`v2.1+`) | Vault symlink | `npm install -g opencode-ai@latest` |
| `agent.<pub>.<pkg>.<id>` | Any ACP CLI | ACP v1 (`core.RegisterACP`) | Isolated `XDG_*` env | Custom |

---

## Choose Your Mode

| Use Case | What to Run / Import | Dependencies |
| --- | --- | --- |
| **1. Go library (Core only: ACP, drivers, sessions, accounts)** | `import "github.com/duinch-ai/agent-runtime/core"` | Pure Go stdlib |
| **2. Go library + Embedded Web UI** | `import "github.com/duinch-ai/agent-runtime/ui"` | Pure Go stdlib |
| **3. Headless server / SSH / Docker (+ optional remote tunnel)** | `go run ./cmd/web-ui --headless` | Pure Go (`CGO_ENABLED=0`) |
| **4. Desktop System Tray app (macOS, Windows, Linux)** | `go run ./cmd/tray` | `fyne.io/systray` |
| **5. Non-Go apps (Electron, Tauri, Python, Node.js, Flutter)** | Sidecar binary `cmd/agent-runtime-sdk` (`-print-ready`) + REST/SSE API + Web Components | Any language (HTTP + SSE) |

---

## 1. Go Library Integration

```bash
go get github.com/duinch-ai/agent-runtime@latest
```

### 1.1 Core Only (ACP, CLI Drivers, Sessions, Multi-Account)

Zero UI dependencies. Use this when your app only needs to discover/run agents or manage accounts programmatically.

```go
package main

import (
	"context"
	"fmt"
	"log"

	"github.com/duinch-ai/agent-runtime/core"
)

func main() {
	svc := core.New(core.HostConfig{
		AppID:         "my-app",
		AppName:       "My App",
		DataDirectory: "/tmp/my-app-agents",
	})
	if err := svc.Init(); err != nil {
		log.Fatal(err)
	}
	defer svc.Close(context.Background())

	// List installed runtimes & active accounts
	statuses, err := svc.ListRuntimes(context.Background(), false)
	if err != nil {
		log.Fatal(err)
	}
	for _, st := range statuses {
		fmt.Printf("%s installed=%v auth=%s\n", st.ID, st.Installed, st.Auth.Status)
	}

	// Register a custom ACP v1 CLI runtime
	core.RegisterACP(core.RuntimeDefinition{
		ID:       "agent.acme.cli.custom",
		Name:     "Custom Agent",
		Binaries: []string{"my-agent"},
		ACP:      &core.AcpRuntimeConfig{Args: []string{"acp"}, HttpMcp: true},
	})
}
```

### 1.2 Core + Embedded Web UI (`http.Handler`)

Mount the full dark-mode dashboard and REST/SSE API into any Go HTTP server:

```go
package main

import (
	"context"
	"log"
	"net/http"

	"github.com/duinch-ai/agent-runtime/core"
	"github.com/duinch-ai/agent-runtime/ui"
)

func main() {
	svc := core.New(core.HostConfig{
		AppID:         "my-app",
		AppName:       "My Studio",
		DataDirectory: "/tmp/my-app-agents",
	})
	if err := svc.Init(); err != nil {
		log.Fatal(err)
	}
	defer svc.Close(context.Background())

	handler := ui.Handler(svc, ui.Options{
		AuthToken:      "optional-secret-token",
		AllowedOrigins: []string{"http://localhost:3000"},
	})

	mux := http.NewServeMux()
	mux.Handle("/agents/", http.StripPrefix("/agents", handler))
	log.Fatal(http.ListenAndServe("127.0.0.1:8080", mux))
}
```

---

## 2. Headless Web GUI (Servers, SSH, Docker)

Quick install (macOS / Linux):

```bash
curl -fsSL https://raw.githubusercontent.com/duinch-ai/agent-runtime/main/scripts/install.sh | bash
```

Or run from source without opening a local browser (`CGO_ENABLED=0` compatible):

```bash
# Local headless
go run ./cmd/web-ui --headless

# Listen on LAN / VPS with auth token
go run ./cmd/web-ui --headless --addr 0.0.0.0:4317 --token my-secret

# Headless + instant HTTPS remote access via Cloudflare Quick Tunnel
# (auto-generates a secure ?token=... if --token is omitted)
go run ./cmd/web-ui --headless --tunnel
```

**Flags (`cmd/web-ui`):**
- `--addr`: HTTP listen address (default `127.0.0.1:4317`)
- `--data`: data directory for profiles, settings, and sessions (default `~/.agent-runtime-go`)
- `--headless`: do not auto-open a browser window
- `--token`: Bearer/query auth token (or `AGENT_RUNTIME_TOKEN` env var)
- `--tunnel`: expose locally over `https://*.trycloudflare.com` (requires `cloudflared` in `PATH`)

---

## 3. Desktop System Tray App (macOS, Windows, Linux)

Runs the local manager in the background with a native tray icon and menu (**Open Web UI**, **Copy Local URL**, **Start/Stop Remote Tunnel**, **Copy Remote URL**, **Quit**):

```bash
go run ./cmd/tray

# Start with Remote Tunnel enabled immediately
go run ./cmd/tray --tunnel
```

---

## 4. Non-Go Apps (Sidecar + HTTP/SSE + Web Components)

For **Electron, Tauri, Node.js, Python, Flutter, or Web apps**:

1. **Spawn the sidecar binary** (`cmd/agent-runtime-sdk`):
   ```bash
   agent-runtime-sdk -port 0 -print-ready -token my-secret
   # Prints JSON on stdout: {"port": 54321, "url": "http://127.0.0.1:54321"}
   ```
2. **Call the REST/SSE API** at `http://127.0.0.1:<port>/api/*` with `Authorization: Bearer <token>` (or `?token=<token>`):
   - `GET /api/runtimes` — list all runtimes, install status, active accounts, and limits
   - `GET /api/runtimes/{id}/profiles?refresh=1` — list accounts, priority order, `smartSort`, `autoSwitch`
   - `POST /api/runtimes/{id}/profiles/{profileId}/switch` — switch active account
   - `PUT /api/runtimes/{id}/profiles/smart-sort` — toggle `Smart sort` (`{"enabled": true}`)
   - `PUT /api/runtimes/{id}/profiles/auto-switch` — toggle `Auto switch` (`{"enabled": true}`)
   - `PUT /api/runtimes/{id}/profiles/order` — manual priority order (`{"order": [...]}`)
   - `POST /api/runtimes/{id}/install` — SSE stream for 1-click CLI install/update
   - `POST /api/runtimes/{id}/login` — SSE stream for interactive CLI sign-in
3. **Or embed the Web Components** served from `/sdk/agent-runtime.js` and `/sdk/model-picker.js`:
   ```html
   <script type="module" src="http://127.0.0.1:4317/sdk/agent-runtime.js"></script>
   <agent-runtime-manager api-base="http://127.0.0.1:4317" auth-token="my-secret"></agent-runtime-manager>
   ```

---

## Running Alongside Third-Party Host Apps

When a user installs **Agent Runtime** (desktop app) alongside a third-party app that embeds `core`/`ui` or spawns `agent-runtime-sdk`:

1. **Avoid port collisions (`127.0.0.1:4317`)**:
   - The standalone **Agent Runtime** desktop app binds `127.0.0.1:4317` by default.
   - Host apps should either call `core.Service` in-process without opening an HTTP listener, or bind an ephemeral port (`127.0.0.1:0`, e.g., `agent-runtime-sdk serve -print-ready -token auto`). Do **not** hardcode `:4317` in embedded host apps, or launching alongside the desktop app will fail with `address already in use`.
2. **Isolate host preferences with `AppID` & `DataDirectory`**:
   - Always pass a unique `AppID` in `core.HostConfig` / `service.NewAgentRuntimeService` so per-app runtime enable/disable toggles stay scoped to your app.
   - Pass an app-specific `DataDirectory` if you want completely isolated settings/vault files instead of sharing `~/.agent-runtime-go` (concurrent writes from two separate processes to the same `DataDirectory` are not cross-process locked).
3. **Shared host CLI state**:
   - All apps manage the user's actual installed CLI tools (`~/.claude`, `~/.codex`, Antigravity, etc.). Switching an active Vault account or signing in/out from one app changes the underlying CLI authentication state for other apps on the same machine.

---

## Build & Test

```bash
# Run test suite
go test ./test/...

# Build all binaries for current OS
go build ./cmd/web-ui
go build ./cmd/tray
go build ./cmd/agent-runtime-sdk

# Cross-compile headless Web UI for Linux
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o agent-runtime-web ./cmd/web-ui

# Cross-compile System Tray for Windows
GOOS=windows GOARCH=amd64 go build -ldflags "-H=windowsgui" -o agent-runtime-tray.exe ./cmd/tray
```
