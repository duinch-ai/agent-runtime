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
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/duinch-ai/agent-runtime/core"
	"github.com/duinch-ai/agent-runtime/pkg/tunnel"
	"github.com/duinch-ai/agent-runtime/ui"

	"fyne.io/systray"
)

// Version is overridden at build time via -ldflags "-X main.Version=...".
var Version = "0.1.0"

func main() {
	home, _ := os.UserHomeDir()
	defaultData := filepath.Join(home, ".agent-runtime-go")

	addr := flag.String("addr", "127.0.0.1:4317", "HTTP listen address")
	dataDir := flag.String("data", defaultData, "Data directory for runtime settings, profiles, and session state")
	token := flag.String("token", os.Getenv("AGENT_RUNTIME_TOKEN"), "Optional bearer/query auth token (auto-generated when tunnel starts)")
	startTunnel := flag.Bool("tunnel", false, "Start a Cloudflare Quick Tunnel on launch")
	windowMode := flag.Bool("window", false, "Internal: launch native WebView window for --url")
	windowURL := flag.String("url", "", "Internal: URL to display in native WebView window")
	showVersion := flag.Bool("version", false, "Print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println("agent-runtime-tray " + Version)
		return
	}
	if *windowMode && *windowURL != "" {
		runNativeWindow("Agent Runtime Manager", *windowURL)
		return
	}

	urlFile := filepath.Join(*dataDir, "tray-local-url")
	winPIDFile := filepath.Join(*dataDir, "tray-window.pid")

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		// If already running, focus existing native window or open a native window instead of launching a browser.
		if focusRunningWindow(winPIDFile) {
			return
		}
		targetURL := "http://" + *addr
		if raw, readErr := os.ReadFile(urlFile); readErr == nil {
			if saved := strings.TrimSpace(string(raw)); saved != "" {
				targetURL = saved
			}
		}
		runNativeWindow("Agent Runtime Manager", targetURL)
		return
	}

	authToken := strings.TrimSpace(*token)
	if authToken == "" {
		authToken = randomToken(16)
	}

	svc := core.New(core.HostConfig{
		AppID:         "agent-runtime-tray",
		AppName:       "Agent Runtime Manager",
		AppVersion:    Version,
		DataDirectory: *dataDir,
	})
	if err := svc.Init(); err != nil {
		_ = ln.Close()
		log.Fatalf("init service: %v", err)
	}

	httpServer := &http.Server{
		Handler:           ui.Handler(svc, ui.Options{AuthToken: authToken}),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		if err := httpServer.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Printf("server error: %v", err)
		}
	}()

	actualURL := "http://" + ln.Addr().String()
	localURL := actualURL + "/?token=" + authToken
	_ = os.WriteFile(urlFile, []byte(localURL), 0o600)

	var (
		tunMu      sync.Mutex
		activeTun  *tunnel.Tunnel
		remoteURL  string
		winMu      sync.Mutex
		winCmd     *exec.Cmd
		rootCtx    context.Context
		rootCancel context.CancelFunc
	)
	rootCtx, rootCancel = context.WithCancel(context.Background())

	openNativeWindow := func() {
		winMu.Lock()
		if winCmd != nil && winCmd.Process != nil {
			pid := winCmd.Process.Pid
			winMu.Unlock()
			focusPID(pid)
			return
		}
		exe, err := os.Executable()
		if err != nil {
			winMu.Unlock()
			_ = launchBrowser(localURL)
			return
		}
		cmd := exec.Command(exe, "--window", "--url", localURL)
		if err := cmd.Start(); err != nil {
			winMu.Unlock()
			_ = launchBrowser(localURL)
			return
		}
		winCmd = cmd
		_ = os.WriteFile(winPIDFile, []byte(fmt.Sprintf("%d", cmd.Process.Pid)), 0o600)
		winMu.Unlock()

		go func() {
			_ = cmd.Wait()
			_ = os.Remove(winPIDFile)
			winMu.Lock()
			if winCmd == cmd {
				winCmd = nil
			}
			winMu.Unlock()
		}()
	}

	closeNativeWindow := func() {
		winMu.Lock()
		cmd := winCmd
		winCmd = nil
		winMu.Unlock()
		if cmd != nil && cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	}

	onReady := func() {
		if runtime.GOOS == "darwin" {
			systray.SetTemplateIcon(trayIcon, trayIcon)
		} else {
			systray.SetIcon(trayIcon)
		}
		systray.SetTooltip("Agent Runtime Manager")

		mOpenWindow := systray.AddMenuItem("Open", "Open Agent Runtime Manager window")
		mOpenBrowser := systray.AddMenuItem("Open in Browser", "Open Web UI in your default browser")
		mCopyLocal := systray.AddMenuItem("Copy Local URL", "Copy local Web UI URL to clipboard")
		systray.AddSeparator()
		mTunnelToggle := systray.AddMenuItem("Start Remote Tunnel", "Expose Web UI over HTTPS via cloudflared")
		mCopyRemote := systray.AddMenuItem("Copy Remote URL", "Copy public tunnel URL to clipboard")
		mCopyRemote.Disable()
		systray.AddSeparator()
		mQuit := systray.AddMenuItem("Quit", "Stop server and quit")

		startTun := func() {
			tunMu.Lock()
			if activeTun != nil {
				tunMu.Unlock()
				return
			}
			tunMu.Unlock()

			mTunnelToggle.Disable()
			mTunnelToggle.SetTitle("Starting Tunnel…")
			tun, err := tunnel.Start(rootCtx, actualURL)
			mTunnelToggle.Enable()
			if err != nil {
				mTunnelToggle.SetTitle("Start Remote Tunnel")
				log.Printf("tunnel start error: %v", err)
				return
			}

			rURL := tun.URL() + "/?token=" + authToken
			tunMu.Lock()
			activeTun = tun
			remoteURL = rURL
			tunMu.Unlock()

			mTunnelToggle.SetTitle("Stop Remote Tunnel")
			mCopyRemote.SetTitle("Copy Remote URL")
			mCopyRemote.Enable()
			_ = copyClipboard(rURL)
		}

		stopTun := func() {
			tunMu.Lock()
			tun := activeTun
			activeTun = nil
			remoteURL = ""
			tunMu.Unlock()
			if tun != nil {
				tun.Stop()
			}
			mTunnelToggle.SetTitle("Start Remote Tunnel")
			mCopyRemote.Disable()
		}

		if *startTunnel {
			go startTun()
		}
		openNativeWindow()

		go func() {
			for {
				select {
				case <-mOpenWindow.ClickedCh:
					openNativeWindow()
				case <-mOpenBrowser.ClickedCh:
					_ = launchBrowser(localURL)
				case <-mCopyLocal.ClickedCh:
					_ = copyClipboard(localURL)
				case <-mTunnelToggle.ClickedCh:
					tunMu.Lock()
					running := activeTun != nil
					tunMu.Unlock()
					if running {
						stopTun()
					} else {
						go startTun()
					}
				case <-mCopyRemote.ClickedCh:
					tunMu.Lock()
					u := remoteURL
					tunMu.Unlock()
					if u != "" {
						_ = copyClipboard(u)
					}
				case <-mQuit.ClickedCh:
					closeNativeWindow()
					stopTun()
					systray.Quit()
					return
				}
			}
		}()
	}

	onExit := func() {
		closeNativeWindow()
		_ = os.Remove(winPIDFile)
		_ = os.Remove(urlFile)
		tunMu.Lock()
		tun := activeTun
		activeTun = nil
		tunMu.Unlock()
		if tun != nil {
			tun.Stop()
		}
		rootCancel()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutdownCtx)
		_ = svc.Close(shutdownCtx)
	}

	systray.Run(onReady, onExit)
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

func copyClipboard(text string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("pbcopy")
	case "windows":
		cmd = exec.Command("clip")
	default:
		if _, err := exec.LookPath("wl-copy"); err == nil {
			cmd = exec.Command("wl-copy")
		} else {
			cmd = exec.Command("xclip", "-selection", "clipboard")
		}
	}
	cmd.Stdin = strings.NewReader(text)
	return cmd.Run()
}

func focusRunningWindow(pidFile string) bool {
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		return false
	}
	var pid int
	if _, err := fmt.Sscanf(strings.TrimSpace(string(raw)), "%d", &pid); err != nil || pid <= 0 {
		return false
	}
	return focusPID(pid)
}

func focusPID(pid int) bool {
	if runtime.GOOS != "darwin" || pid <= 0 {
		return false
	}
	script := fmt.Sprintf(`tell application "System Events" to set frontmost of every process whose unix id is %d to true`, pid)
	return exec.Command("osascript", "-e", script).Run() == nil
}
