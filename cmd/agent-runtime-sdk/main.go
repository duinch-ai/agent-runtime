package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/duinch-ai/agent-runtime/pkg/service"
	"github.com/duinch-ai/agent-runtime/pkg/types"
	"github.com/duinch-ai/agent-runtime/pkg/webui"
)

// Version is overridden at build time via -ldflags "-X main.Version=...".
var Version = "0.1.0"

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "version", "--version", "-v":
			fmt.Println("agent-runtime-sdk " + Version)
			return
		case "serve":
			runServe(os.Args[2:])
			return
		case "usage", "fan", "status":
			runUsage(os.Args[2:])
			return
		case "help", "-h", "--help":
			printUsage()
			return
		}
	}
	// Default to serve when invoked directly with flags.
	runServe(os.Args[1:])
}

func printUsage() {
	fmt.Printf(`agent-runtime-sdk %s — Cross-platform Coding Agent Runtime & UI Sidecar

Usage:
  agent-runtime-sdk serve [flags]
  agent-runtime-sdk usage [flags]
  agent-runtime-sdk version

Usage flags:
  -data string       Data directory for settings & sessions (default "~/.agent-runtime-go")
  -recheck           Force fresh probe instead of cached limits (default true)
  -all               Include non-active runtimes (default false)
  -watch             Refresh usage view continuously every 60s
  -json              Emit JSON output instead of terminal fan gauge
  -no-color          Disable ANSI colors

Serve flags:
  -addr string       Listen address (default "127.0.0.1:0" when -print-ready, else "127.0.0.1:4317")
  -data string       Data directory for settings & sessions (default "~/.agent-runtime-go")
  -app-id string     Host app identifier (default "agent-runtime-sdk")
  -app-name string   Host app display name (default "Agent Runtime")
  -token string      Auth token for /api/* ("auto" generates a random token; "" disables auth)
  -origins string    Comma-separated CORS allowed origins (default "*")
  -print-ready       Emit a single JSON ready line on stdout for sidecar parents (Electron/Tauri/Flutter)
`, Version)
}

func runServe(args []string) {
	home, _ := os.UserHomeDir()
	defaultData := filepath.Join(home, ".agent-runtime-go")

	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fs.String("addr", "", "HTTP listen address")
	dataDir := fs.String("data", defaultData, "Data directory")
	appID := fs.String("app-id", "agent-runtime-sdk", "Host app ID")
	appName := fs.String("app-name", "Agent Runtime", "Host app name")
	tokenFlag := fs.String("token", "", "API auth token ('auto' to generate random token)")
	originsFlag := fs.String("origins", "", "Comma-separated CORS allowed origins")
	printReady := fs.Bool("print-ready", false, "Print single-line JSON ready payload to stdout")
	_ = fs.Parse(args)

	listenAddr := *addr
	if listenAddr == "" {
		if *printReady {
			listenAddr = "127.0.0.1:0"
		} else {
			listenAddr = "127.0.0.1:4317"
		}
	}

	authToken := *tokenFlag
	if authToken == "auto" {
		var raw [24]byte
		_, _ = rand.Read(raw[:])
		authToken = base64.RawURLEncoding.EncodeToString(raw[:])
	}

	var allowedOrigins []string
	for _, o := range strings.Split(*originsFlag, ",") {
		if t := strings.TrimSpace(o); t != "" {
			allowedOrigins = append(allowedOrigins, t)
		}
	}

	svc := service.NewAgentRuntimeService(types.AgentHostConfig{
		AppID:         *appID,
		AppName:       *appName,
		AppVersion:    Version,
		DataDirectory: *dataDir,
	}, nil)
	if err := svc.Init(); err != nil {
		log.Fatalf("init service: %v", err)
	}

	ui := webui.NewServer(svc, webui.Options{
		AuthToken:      authToken,
		AllowedOrigins: allowedOrigins,
	})

	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		_ = svc.Close(context.Background())
		log.Fatalf("listen %s: %v", listenAddr, err)
	}

	baseURL := "http://" + ln.Addr().String()
	uiURL := baseURL + "/?embed=1"
	if authToken != "" {
		uiURL += "&token=" + authToken
	}

	httpServer := &http.Server{
		Handler:           ui.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutdownCtx)
		_ = svc.Close(shutdownCtx)
	}()

	if *printReady {
		ready := map[string]any{
			"url":       baseURL,
			"uiUrl":     uiURL,
			"sdkUrl":    baseURL + "/sdk/agent-runtime.js",
			"pickerUrl": baseURL + "/sdk/model-picker.js",
			"version":   Version,
		}
		if authToken != "" {
			ready["token"] = authToken
		}
		line, _ := json.Marshal(ready)
		fmt.Println(string(line))
	} else {
		fmt.Printf("agent-runtime-sdk %s listening on %s\n", Version, baseURL)
		if authToken != "" {
			fmt.Printf("Embed UI URL: %s\n", uiURL)
		}
	}

	if err := httpServer.Serve(ln); err != nil && err != http.ErrServerClosed {
		log.Fatalf("server error: %v", err)
	}
}
