# agent-runtime-go

**Zero-dependency Go SDK & embeddable dark-mode Web UI** for discovering, managing, installing, and running local coding-agent CLIs (`agy`, `claude`, `codex`, `opencode`, and any ACP v1 CLI) from any platform — Go backends, Electron, Tauri, Flutter, native desktop apps, or Web frontends (React/Vue/Next.js/HTML).

## Highlights

- **Zero external dependencies**: pure Go standard library (`net/http`, `encoding/json`, `os/exec`, `embed`).
- **All-in-one sidecar binary (~7 MB)**: bundles all 5 CLI drivers, loopback HTTP MCP tool bridge, usage-limit probing, 1-click CLI install/update, and the dark-mode Settings UI via `//go:embed`.
- **Safe child-process isolation**: allowlisted environment variables (never leaks host API keys), detached process groups, cross-platform tree kill, and orphan PID/folder crash recovery.
- **Persistent multi-turn sessions**: `MemorySessionStore` and `JsonFileSessionStore` with native session resume and automatic bounded handoff when a native session expires.
- **Embeddable everywhere**: mount as a Go `http.Handler`, spawn as a desktop sidecar (`-print-ready`), or drop `<agent-runtime-manager>` / `<agent-model-picker>` Web Components into any web app.

## Supported CLIs

| Runtime ID | CLI | Protocol | Tool Bridge | Usage Limits | 1-Click Install / Update |
| --- | --- | --- | --- | --- | --- |
| `antigravity-cli` | `agy` | ACP v1 (`agy acp`) | Loopback HTTP MCP | — | Antigravity App |
| `claude-code-cli` | `claude` | `stream-json` + control protocol | Stdio `mcp_message` | `5-hour` & `Weekly` | `npm install -g @anthropic-ai/claude-code@latest` |
| `codex-cli` | `codex` | App Server JSON-RPC | Loopback HTTP MCP | `account/rateLimits/read` | `npm install -g @openai/codex@latest` |
| `opencode-cli` | `opencode` | Local HTTP (`v2.1+`) | Loopback HTTP MCP | — | `npm install -g opencode-ai@latest` / `opencode upgrade --major` |
| `agent.<pub>.<pkg>.<id>` | Any ACP v1 CLI | ACP v1 (`RegisterAcpAgent`) | Loopback HTTP MCP | — | Custom |

---

## Quick Start

```bash
# Run unit & HTTP API tests
go test -v ./...

# Launch the local Coding Agents Manager UI
go run ./cmd/web-ui
# Open http://127.0.0.1:4317

# Run live CLI examples against locally installed `agy` (or `claude-code-cli` / `codex-cli` / `opencode-cli`)
go run ./cmd/sealed-task antigravity-cli
go run ./cmd/cli-chat antigravity-cli "Check the app status"

# Build cross-platform SDK binaries + JS/TS Web SDK into dist/
./scripts/build-sdk.sh
```

---

## 1. Go Library SDK

### 1.1 Mount the Embedded Web UI + REST/SSE API (1 line)

```go
package main

import (
	"log"
	"net/http"

	"agent-runtime-go/pkg/service"
	"agent-runtime-go/pkg/types"
	"agent-runtime-go/pkg/webui"
)

func main() {
	svc := service.NewAgentRuntimeService(types.AgentHostConfig{
		AppID:         "my-app",
		AppName:       "My Studio",
		DataDirectory: "/tmp/my-app-agents",
	}, nil)
	if err := svc.Init(); err != nil {
		log.Fatal(err)
	}
	defer svc.Close(nil)

	ui := webui.NewServer(svc, webui.Options{
		AuthToken:      "my-secret-token", // optional; omit for no auth
		AllowedOrigins: []string{"http://localhost:3000"},
	})

	mux := http.NewServeMux()
	// Mount at root or any subpath:
	mux.Handle("/agents/", http.StripPrefix("/agents", ui.Handler()))
	log.Fatal(http.ListenAndServe("127.0.0.1:8080", mux))
}
```

### 1.2 Multi-Turn Session with Custom MCP Tools & Streaming

```go
ctx := context.Background()

// 1. Discover runtimes & models
models, err := svc.GetModels(ctx, types.RuntimeAntigravity, false)
if err != nil || len(models) == 0 {
	log.Fatal("no models available")
}

// 2. Create a persistent session with custom host tools
sess, err := svc.CreateSession(service.CreateSessionRequest{
	ID:            "chat-001", // reuse ID to resume across restarts
	Runtime:       types.RuntimeAntigravity,
	Model:         models[0].ID,
	WorkspacePath: "/path/to/workspace",
	Store:         session.NewJsonFileSessionStore("/tmp/my-app-agents/sessions"),
	Tools: []types.AgentToolDefinition{
		{
			Name:        "get_app_status",
			Description: "Returns host application health.",
			Parameters:  map[string]any{"type": "object", "properties": map[string]any{}},
			Execute: func(_ context.Context, _ string, _ map[string]any) (types.NativeToolResult, error) {
				return types.NativeToolResult{
					Content: []types.NativeContentBlock{{Type: "text", Text: `{"status":"healthy"}`}},
				}, nil
			},
		},
	},
	OnEvent: func(ev session.AgentSessionEvent) {
		switch ev.Type {
		case "text_delta":
			fmt.Print(ev.Delta)
		case "tool_started":
			fmt.Printf("\n[tool] %s\n", ev.CallID)
		}
	},
})
defer sess.Dispose(ctx)

res, err := sess.Send(ctx, "Check app status and summarize in one sentence.", session.SendOptions{})
```

### 1.3 Sealed One-Off Turn (`RunOnce`)

Run an isolated turn outside any conversation with only your custom tools:

```go
res, err := svc.RunOnce(ctx, service.RunOnceRequest{
	Runtime:      types.RuntimeAntigravity,
	Model:        "gemini-4-carbon",
	Instructions: "Always call ping and return only its output.",
	Prompt:       "Run ping now.",
	Tools: []types.AgentToolDefinition{
		{
			Name:        "ping",
			Description: "Echoes pong",
			Parameters: map[string]any{
				"type":       "object",
				"properties": map[string]any{"message": map[string]any{"type": "string"}},
				"required":   []string{"message"},
			},
			Execute: func(_ context.Context, _ string, params map[string]any) (types.NativeToolResult, error) {
				return types.NativeToolResult{
					Content: []types.NativeContentBlock{{Type: "text", Text: fmt.Sprintf("PONG:%v", params["message"])}},
				}, nil
			},
		},
	},
})
```

### 1.4 Registering a Custom ACP v1 CLI

```go
discovery.RegisterAcpAgent(discovery.AgentRuntimeDefinition{
	ID:          "agent.acme.cli.helper",
	Name:        "Acme Helper",
	Binaries:    []string{"acme-helper"},
	VersionArgs: []string{"--version"},
	ACP: &discovery.AcpRuntimeConfig{
		Args:    []string{"acp"},
		HttpMcp: true,
	},
})
```

---

## 2. Desktop Sidecar SDK (Electron / Tauri / Flutter / Native)

Build standalone binaries for macOS (arm64/amd64), Linux (amd64/arm64), and Windows (amd64):

```bash
./scripts/build-sdk.sh
# Outputs:
#   dist/bin/agent-runtime-sdk-darwin-arm64
#   dist/bin/agent-runtime-sdk-darwin-amd64
#   dist/bin/agent-runtime-sdk-linux-arm64
#   dist/bin/agent-runtime-sdk-linux-amd64
#   dist/bin/agent-runtime-sdk-windows-amd64.exe
#   dist/sdk/agent-runtime.js
#   dist/sdk/model-picker.js
#   dist/sdk/agent-runtime.d.ts
```

### Sidecar CLI Flags (`agent-runtime-sdk serve`)

| Flag | Default | Description |
| --- | --- | --- |
| `-addr` | `127.0.0.1:0` (with `-print-ready`) or `127.0.0.1:4317` | HTTP listen address |
| `-data` | `~/.agent-runtime-go` | Directory for settings, preferences, and session state |
| `-app-id` | `agent-runtime-sdk` | Host app machine ID (MCP server name & ACP clientInfo) |
| `-app-name` | `Agent Runtime Manager` | Host app display name |
| `-token` | `""` | API auth token (`auto` generates a cryptographically random token) |
| `-origins` | `*` | Comma-separated CORS allowed origins |
| `-print-ready` | `false` | Prints a single JSON ready line on `stdout` once listening |

### Electron / Node.js Sidecar Example

```ts
import { spawn } from "node:child_process";
import readline from "node:readline";

const child = spawn("./dist/bin/agent-runtime-sdk-darwin-arm64", [
  "serve",
  "-token", "auto",
  "-print-ready",
]);

const rl = readline.createInterface({ input: child.stdout });
rl.once("line", (line) => {
  const ready = JSON.parse(line);
  // ready = { url, token, uiUrl, sdkUrl, pickerUrl, version }
  // Open ready.uiUrl in a BrowserWindow, WebView, or <iframe>!
  console.log("Sidecar ready:", ready.uiUrl);
});

process.on("exit", () => child.kill("SIGTERM"));
```

---

## 3. Web App SDK (React / Vue / Next.js / HTML)

Load the Web Components directly from the running sidecar (or copy `dist/sdk/*` into your project):

```html
<script src="http://127.0.0.1:4317/sdk/agent-runtime.js"></script>
<script src="http://127.0.0.1:4317/sdk/model-picker.js"></script>

<!-- 1. Full Coding Agents Settings UI (embed mode: transparent background, no outer padding) -->
<agent-runtime-manager
  base-url="http://127.0.0.1:4317"
  token="YOUR_TOKEN"
  height="640px"
></agent-runtime-manager>

<!-- 2. Compact Model Picker for your chat input bar -->
<agent-model-picker
  id="picker"
  base-url="http://127.0.0.1:4317"
></agent-model-picker>

<script>
  // Listen to model + reasoning changes from <agent-model-picker>
  document.getElementById("picker").addEventListener("change", (e) => {
    console.log("Active selection:", e.detail);
    // { runtime: "antigravity-cli", model: "gemini-4-neon", reasoningLevel: "high" }
  });

  // Or call the typed JS client directly
  const client = new window.AgentRuntimeClient("http://127.0.0.1:4317", {
    token: "YOUR_TOKEN",
  });
  const { runtimes } = await client.listRuntimes();
  const { models } = await client.getAllModels();
  await client.testRuntime("antigravity-cli", {
    model: "gemini-4-neon",
    reasoningLevel: "medium",
    prompt: "Hello!",
  }, (event, data) => console.log(event, data));
</script>
```

### Theming `<agent-model-picker>` via CSS Variables

```css
agent-model-picker {
  --arm-surface: #1d1d20;
  --arm-hover: #252529;
  --arm-border: rgba(255, 255, 255, 0.12);
  --arm-text: #f4f4f5;
  --arm-accent: #3b82f6;
}
```

---

## 4. HTTP REST & SSE API Reference

When `AuthToken` is configured, pass `Authorization: Bearer <token>` (or `?token=<token>` for iframe/WebView/SSE).

| Method & Path | Description |
| --- | --- |
| `GET /` | Embedded dark-mode Settings UI (`?embed=1` removes outer padding & uses transparent background) |
| `GET /sdk/agent-runtime.js` | `AgentRuntimeClient` + `<agent-runtime-manager>` Web Component |
| `GET /sdk/model-picker.js` | `<agent-model-picker>` Web Component |
| `GET /sdk/agent-runtime.d.ts` | TypeScript declarations |
| `GET /api/runtimes?recheck=false` | List all runtimes with version, auth, usage limits, diagnostics, and per-runtime default model |
| `PATCH /api/runtimes/{id}` | Update `enabled`, `permissionMode`, or absolute `binaryPath` |
| `POST /api/runtimes/{id}/default` | Set the global default runtime |
| `GET /api/runtimes/{id}/models?recheck=false` | Probe models for a specific runtime (also infers `signed-in`/`signed-out` for ACP CLIs) |
| `GET /api/models?recheck=false` | Aggregate models across all currently enabled runtimes |
| `GET /api/selection` | Read active `{ runtime, model, reasoningLevel }` |
| `PUT /api/selection` | Save active `{ runtime, model, reasoningLevel }` and update that runtime's default model |
| `POST /api/runtimes/{id}/install` | **SSE**: Run install or update (`{"action":"install"|"update"}`), stream ANSI-stripped logs, and recheck |
| `POST /api/runtimes/{id}/test` | **SSE**: Run a read-only test turn with MCP tool bridge (`{"model","reasoningLevel","prompt"}`) |
| `POST /api/runtimes/acp` | Register a custom ACP v1 CLI (`id`, `name`, `binary`, `args`, `httpMcp`, `loginCommand`) |
| `DELETE /api/runtimes/acp/{id}` | Unregister a custom ACP v1 CLI |

---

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
