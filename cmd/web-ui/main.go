package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/duinch-ai/agent-runtime/core"
	"github.com/duinch-ai/agent-runtime/pkg/tunnel"
	"github.com/duinch-ai/agent-runtime/ui"
)

// Version is overridden at build time via -ldflags "-X main.Version=...".
var Version = "0.1.0"

func main() {
	home, _ := os.UserHomeDir()
	defaultData := filepath.Join(home, ".agent-runtime-go")

	addr := flag.String("addr", "127.0.0.1:4317", "HTTP listen address (use 0.0.0.0:4317 for LAN/headless)")
	dataDir := flag.String("data", defaultData, "Data directory for runtime settings, profiles, and session state")
	openBrowser := flag.Bool("open", true, "Open the Web UI in the default browser on startup")
	headless := flag.Bool("headless", false, "Run in headless mode (do not open a local browser)")
	enableTailscale := flag.Bool("tailscale", false, "Expose the Web UI on your tailnet via Tailscale Serve")
	tailscaleService := flag.String("tailscale-service", os.Getenv("TAILSCALE_SERVE_SERVICE"), "Optional Tailscale Service name (e.g. svc:ar)")
	token := flag.String("token", os.Getenv("AGENT_RUNTIME_TOKEN"), "Optional bearer/query auth token for remote API requests")
	showVersion := flag.Bool("version", false, "Print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println("agent-runtime-manager " + Version)
		return
	}

	shouldOpen := *openBrowser && !*headless
	authToken := strings.TrimSpace(*token)

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		// If already running (e.g., user launched the desktop app twice), just open the UI.
		if shouldOpen {
			_ = launchBrowser("http://" + *addr)
			return
		}
		log.Fatalf("listen %s: %v", *addr, err)
	}

	svc := core.New(core.HostConfig{
		AppID:         "agent-runtime-ui",
		AppName:       "Agent Runtime",
		AppVersion:    Version,
		DataDirectory: *dataDir,
	})
	if err := svc.Init(); err != nil {
		_ = ln.Close()
		log.Fatalf("init service: %v", err)
	}

	actualURL := "http://" + ln.Addr().String()
	uiHandler := ui.Handler(svc, ui.Options{
		AuthToken: authToken,
		LocalAddr: actualURL,
	})
	httpServer := &http.Server{
		Handler:           uiHandler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	localDisplayURL := actualURL
	if authToken != "" {
		localDisplayURL = actualURL + "/?token=" + authToken
	}

	var activeTunnel *tunnel.Tunnel
	if *enableTailscale || strings.TrimSpace(*tailscaleService) != "" {
		fmt.Println("Starting Tailscale Serve…")
		tun, tunErr := tunnel.Start(ctx, actualURL, *tailscaleService)
		if tunErr != nil {
			_ = ln.Close()
			_ = svc.Close(context.Background())
			log.Fatalf("tailscale serve error: %v", tunErr)
		}
		activeTunnel = tun
	}

	go func() {
		<-ctx.Done()
		if activeTunnel != nil {
			activeTunnel.Stop()
		}
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutdownCtx)
		_ = svc.Close(shutdownCtx)
	}()

	fmt.Printf("Agent Runtime %s listening on %s\n", Version, localDisplayURL)
	if activeTunnel != nil {
		remoteURL := activeTunnel.URL()
		if authToken != "" {
			remoteURL += "/?token=" + authToken
		}
		fmt.Printf("Tailscale URL: %s\n", remoteURL)
	}

	if shouldOpen {
		go func() {
			time.Sleep(150 * time.Millisecond)
			_ = launchBrowser(localDisplayURL)
		}()
	}

	if err := httpServer.Serve(ln); err != nil && err != http.ErrServerClosed {
		log.Fatalf("server error: %v", err)
	}
}

func launchBrowser(url string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", url).Start()
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	default:
		return exec.Command("xdg-open", url).Start()
	}
}
