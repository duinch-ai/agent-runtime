# agent-runtime-go

Zero-dependency Go port of `agent-runtime-template`: a reusable, framework-agnostic coding-agent CLI runtime kit for embedding local CLIs (`agy`, `claude`, `codex`, `opencode`, and any ACP v1 CLI) into Go CLIs, daemons, or desktop sidecars.

## Supported CLIs

| Runtime ID | CLI | Protocol | Tool Bridge |
| --- | --- | --- | --- |
| `antigravity-cli` | `agy` | ACP v1 (`agy acp`) | Loopback HTTP MCP |
| `claude-code-cli` | `claude` | `stream-json` + control protocol | Stdio `mcp_message` |
| `codex-cli` | `codex` | App Server JSON-RPC | Loopback HTTP MCP |
| `opencode-cli` | `opencode` | Local HTTP | Loopback HTTP MCP |
| `agent.<pub>.<pkg>.<id>` | Any ACP v1 CLI | ACP v1 (`RegisterAcpAgent`) | Loopback HTTP MCP |

## Quick Start

```bash
# Run tests
go test -v ./...

# Start the embedded Web UI to manage local coding agents
go run ./cmd/web-ui
# Open http://127.0.0.1:4317

# Or build standalone binaries
go build -o bin/agent-runtime-ui ./cmd/web-ui
go build ./cmd/sealed-task
go build ./cmd/cli-chat

# Run live CLI examples against locally installed `agy` (or pass `claude-code-cli` / `codex-cli`)
go run ./cmd/sealed-task antigravity-cli
go run ./cmd/cli-chat antigravity-cli "Check the app status"
```

## Embedding as an SDK (Any Platform)

Build cross-platform standalone sidecar binaries + JS/TS Web SDK into `dist/`:

```bash
./scripts/build-sdk.sh
```

### 1. Go Backend / CLI (1-line mount)
```go
ui := webui.NewServer(svc, webui.Options{AuthToken: "secret"})
mux.Handle("/agents/", http.StripPrefix("/agents", ui.Handler()))
```

### 2. Electron / Tauri / Flutter / Native Desktop (Sidecar binary)
Spawn `dist/bin/agent-runtime-sdk-<os>-<arch>` with `-print-ready`:
```bash
./dist/bin/agent-runtime-sdk-darwin-arm64 serve -token auto -print-ready
# stdout (1 JSON line):
# {"url":"http://127.0.0.1:54321","token":"...","uiUrl":"http://127.0.0.1:54321/?embed=1&token=...","sdkUrl":"...","pickerUrl":"...","version":"0.1.0"}
```
Open `uiUrl` inside any `WebView` / `BrowserWindow` / `<iframe>` to inherit the full UI + runtime management.

### 3. Web Apps (React / Vue / Next.js / HTML)
```html
<script src="http://127.0.0.1:4317/sdk/agent-runtime.js"></script>
<script src="http://127.0.0.1:4317/sdk/model-picker.js"></script>

<!-- Full Coding Agents Settings UI -->
<agent-runtime-manager base-url="http://127.0.0.1:4317" token="..."></agent-runtime-manager>

<!-- Compact Model Picker for your chat input bar -->
<agent-model-picker base-url="http://127.0.0.1:4317" token="..."></agent-model-picker>
```

## Architecture

```text
pkg/
├── types/       # AgentHostConfig, runtime contracts, AgentToolDefinition, DriverContext
├── skills/      # Skill staging, $skill mention parsing, project skill discovery
├── bridge/      # MCP ToolBridge + zero-dependency loopback HTTP server
├── process/     # AgentProcess, JsonRpcProcess, process-group tree kill, orphan recovery
├── drivers/     # AcpDriver, Antigravity (agy), ClaudeCodeDriver, CodexDriver, OpenCodeDriver
├── discovery/   # CLI definitions, PATH + login-shell discovery, version/auth/model/limits probes, settings store
├── session/     # AgentSession (resume + bounded handoff + event stream) + Memory/JSON SessionStore
├── service/     # AgentRuntimeService facade
└── webui/       # Embedded dark-mode Web UI (//go:embed) + REST/SSE API + /sdk/ Web Components
cmd/
├── agent-runtime-sdk/ # Cross-platform sidecar SDK binary (serve -print-ready)
├── web-ui/            # Local web dashboard (default http://127.0.0.1:4317)
├── sealed-task/       # Sealed one-off turn example
└── cli-chat/          # Multi-turn session + tool call example
scripts/
└── build-sdk.sh       # Builds dist/bin/* (macOS/Linux/Windows) + dist/sdk/* (JS + .d.ts)
```
