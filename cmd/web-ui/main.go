package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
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
	enableTunnel := flag.Bool("tunnel", false, "Expose the Web UI remotely via Cloudflare Tunnel")
	tunnelToken := flag.String("tunnel-token", os.Getenv("CLOUDFLARE_TUNNEL_TOKEN"), "Optional Cloudflare Named Tunnel token (for fixed custom domain)")
	tunnelURL := flag.String("tunnel-url", os.Getenv("CLOUDFLARE_TUNNEL_URL"), "Optional public URL of your named Cloudflare Tunnel (e.g. https://agents.example.com)")
	token := flag.String("token", os.Getenv("AGENT_RUNTIME_TOKEN"), "Bearer/query auth token for API requests (auto-generated when --tunnel is enabled)")
	showVersion := flag.Bool("version", false, "Print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println("agent-runtime-manager " + Version)
		return
	}

	shouldOpen := *openBrowser && !*headless
	authToken := strings.TrimSpace(*token)
	if *enableTunnel && authToken == "" {
		authToken = randomToken(16)
	}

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
		AppName:       "Agent Runtime Manager",
		AppVersion:    Version,
		DataDirectory: *dataDir,
	})
	if err := svc.Init(); err != nil {
		_ = ln.Close()
		log.Fatalf("init service: %v", err)
	}

	uiHandler := ui.Handler(svc, ui.Options{
		AuthToken: authToken,
	})
	httpServer := &http.Server{
		Handler:           uiHandler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	actualURL := "http://" + ln.Addr().String()
	localDisplayURL := actualURL
	if authToken != "" {
		localDisplayURL = actualURL + "/?token=" + authToken
	}

	var activeTunnel *tunnel.Tunnel
	if *enableTunnel || strings.TrimSpace(*tunnelToken) != "" {
		fmt.Println("Starting Cloudflare Tunnel…")
		var (
			tun    *tunnel.Tunnel
			tunErr error
		)
		if strings.TrimSpace(*tunnelToken) != "" {
			tun, tunErr = tunnel.StartWithToken(ctx, *tunnelToken, *tunnelURL)
		} else {
			tun, tunErr = tunnel.Start(ctx, actualURL)
		}
		if tunErr != nil {
			_ = ln.Close()
			_ = svc.Close(context.Background())
			log.Fatalf("tunnel error: %v", tunErr)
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

	fmt.Printf("Agent Runtime Manager %s listening on %s\n", Version, localDisplayURL)
	if activeTunnel != nil {
		remoteURL := activeTunnel.URL()
		if authToken != "" {
			remoteURL += "/?token=" + authToken
		}
		fmt.Printf("Remote Tunnel URL: %s\n", remoteURL)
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

func randomToken(bytesLen int) string {
	b := make([]byte, bytesLen)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("rt-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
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
