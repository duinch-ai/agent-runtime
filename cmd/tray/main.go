package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math"
	"net"
	"net/http"
	"net/url"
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

const (
	appDisplayName    = "Agent Runtime"
	maxTrayAgentSlots = 12
)

type trayLimit struct {
	ID          string  `json:"id"`
	Label       string  `json:"label"`
	UsedPercent float64 `json:"usedPercent"`
	ResetsAt    int64   `json:"resetsAt"`
}

type trayProfile struct {
	ID         string      `json:"id"`
	AuthStatus string      `json:"authStatus"`
	Active     bool        `json:"active"`
	Limits     []trayLimit `json:"limits"`
}

type trayRuntime struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Installed bool   `json:"installed"`
	Auth      struct {
		Status string `json:"status"`
	} `json:"auth"`
	Limits   []trayLimit   `json:"limits"`
	Profiles []trayProfile `json:"profiles"`
}

func main() {
	home, _ := os.UserHomeDir()
	if home != "" {
		_ = os.Chdir(home)
	}
	defaultData := filepath.Join(home, ".agent-runtime-go")

	addr := flag.String("addr", "127.0.0.1:4317", "HTTP listen address")
	dataDir := flag.String("data", defaultData, "Data directory for runtime settings, profiles, and session state")
	token := flag.String("token", os.Getenv("AGENT_RUNTIME_TOKEN"), "Optional bearer/query auth token for remote requests")
	startTailscale := flag.Bool("tailscale", false, "Enable Tailscale Serve on launch")
	tailscaleService := flag.String("tailscale-service", os.Getenv("TAILSCALE_SERVE_SERVICE"), "Optional Tailscale Service name (e.g. svc:ar)")
	windowMode := flag.Bool("window", false, "Internal: launch native WebView window for --url")
	windowURL := flag.String("url", "", "Internal: URL to display in native WebView window")
	windowDock := flag.Bool("dock", false, "Internal: show native window in macOS Dock")
	showVersion := flag.Bool("version", false, "Print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println("agent-runtime-tray " + Version)
		return
	}
	if *windowMode && *windowURL != "" {
		setDockIconVisible(*windowDock)
		runNativeWindow(appDisplayName, *windowURL)
		return
	}

	urlFile := filepath.Join(*dataDir, "tray-local-url")
	winPIDFile := filepath.Join(*dataDir, "tray-window.pid")
	prefsFile := filepath.Join(*dataDir, "tray-prefs.json")
	legacyPrefsFile := filepath.Join(*dataDir, "tray-visible-agents.json")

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
		p := loadTrayPrefs(prefsFile, legacyPrefsFile)
		setDockIconVisible(p.ShowInDock)
		runNativeWindow(appDisplayName, targetURL)
		return
	}

	authToken := strings.TrimSpace(*token)

	svc := core.New(core.HostConfig{
		AppID:         "agent-runtime-tray",
		AppName:       appDisplayName,
		AppVersion:    Version,
		DataDirectory: *dataDir,
	})
	if err := svc.Init(); err != nil {
		_ = ln.Close()
		log.Fatalf("init service: %v", err)
	}

	actualURL := "http://" + ln.Addr().String()
	httpServer := &http.Server{
		Handler:           ui.Handler(svc, ui.Options{AuthToken: authToken, LocalAddr: actualURL}),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		if err := httpServer.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Printf("server error: %v", err)
		}
	}()

	localURL := actualURL
	if authToken != "" {
		localURL = actualURL + "/?token=" + authToken
	}
	_ = os.WriteFile(urlFile, []byte(localURL), 0o600)

	var (
		tunMu        sync.Mutex
		activeTun    *tunnel.Tunnel
		winMu        sync.Mutex
		winCmd       *exec.Cmd
		winTargetURL string
		rootCtx      context.Context
		rootCancel   context.CancelFunc
	)
	rootCtx, rootCancel = context.WithCancel(context.Background())

	closeNativeWindow := func() {
		winMu.Lock()
		cmd := winCmd
		winCmd = nil
		winTargetURL = ""
		winMu.Unlock()
		if cmd != nil && cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = os.Remove(winPIDFile)
	}

	openNativeWindowAt := func(runtimeID string) {
		targetURL := localURL
		if runtimeID != "" {
			targetURL = localURL + "#" + url.PathEscape(runtimeID)
		}

		winMu.Lock()
		if winCmd != nil && winCmd.Process != nil {
			if winTargetURL == targetURL {
				pid := winCmd.Process.Pid
				winMu.Unlock()
				focusPID(pid)
				return
			}
			oldCmd := winCmd
			winCmd = nil
			winTargetURL = ""
			winMu.Unlock()
			if oldCmd.Process != nil {
				_ = oldCmd.Process.Kill()
			}
			_ = os.Remove(winPIDFile)
			winMu.Lock()
		}

		exe, err := os.Executable()
		if err != nil {
			winMu.Unlock()
			_ = launchBrowser(targetURL)
			return
		}
		cmd := exec.Command(exe, "--window", "--url", targetURL, fmt.Sprintf("--dock=%t", loadTrayPrefs(prefsFile, legacyPrefsFile).ShowInDock))
		if err := cmd.Start(); err != nil {
			winMu.Unlock()
			_ = launchBrowser(targetURL)
			return
		}
		winCmd = cmd
		winTargetURL = targetURL
		_ = os.WriteFile(winPIDFile, []byte(fmt.Sprintf("%d", cmd.Process.Pid)), 0o600)
		winMu.Unlock()

		go func() {
			_ = cmd.Wait()
			_ = os.Remove(winPIDFile)
			winMu.Lock()
			if winCmd == cmd {
				winCmd = nil
				winTargetURL = ""
			}
			winMu.Unlock()
		}()
	}

	onReady := func() {
		setDockIconVisible(false)
		setStatusFanClickHandler(openNativeWindowAt)
		if runtime.GOOS == "darwin" {
			systray.SetTemplateIcon(trayIcon, trayIcon)
		} else {
			systray.SetIcon(trayIcon)
		}
		systray.SetTooltip(appDisplayName)

		mShowAgents := systray.AddMenuItem("Show Agents", "")
		mShowAgents.Hide()
		toggleSlots := make([]*systray.MenuItem, maxTrayAgentSlots)
		for i := range toggleSlots {
			sub := mShowAgents.AddSubMenuItemCheckbox("", "", true)
			sub.Hide()
			toggleSlots[i] = sub
		}

		mDisplayStyle := systray.AddMenuItem("Display Style", "")
		mStyleStatusBar := mDisplayStyle.AddSubMenuItemCheckbox("Usage Fan", "", true)
		mStyleMenuOnly := mDisplayStyle.AddSubMenuItemCheckbox("App Icon", "", false)
		mDisplayStyle.AddSeparator()
		mAutoHide := mDisplayStyle.AddSubMenuItemCheckbox("Auto-hide Exhausted", "", true)
		mShowInDock := mDisplayStyle.AddSubMenuItemCheckbox("Show in Dock", "", false)
		if runtime.GOOS != "darwin" {
			mShowInDock.Hide()
		}

		systray.AddSeparator()
		mTailscale := systray.AddMenuItemCheckbox("Tailscale Serve", "Expose Web UI on your Tailnet", false)
		mCopyTailscaleURL := systray.AddMenuItem("Copy Tailscale URL", "")
		mCopyTailscaleURL.Hide()

		systray.AddSeparator()
		mOpenWindow := systray.AddMenuItem("Open App", "")
		mQuit := systray.AddMenuItem("Quit", "")

		var (
			trayMu          sync.Mutex
			activeRuntimes  []trayRuntime
			prefs           = loadTrayPrefs(prefsFile, legacyPrefsFile)
			toggleRuntimeID = make([]string, maxTrayAgentSlots)
			tsRunning       bool
			tsURL           string
			tsService       string
		)

		syncTailscaleMenu := func() {
			st, err := tunnel.Status(rootCtx, actualURL)
			if err != nil && !st.Installed {
				trayMu.Lock()
				tsRunning = false
				tsURL = ""
				tsService = ""
				trayMu.Unlock()
				mTailscale.Uncheck()
				mTailscale.SetTitle("Tailscale (Not Installed)")
				mCopyTailscaleURL.Hide()
				return
			}
			trayMu.Lock()
			tsRunning = st.Running
			tsURL = st.URL
			tsService = st.Service
			trayMu.Unlock()
			if st.Running {
				mTailscale.Check()
				label := strings.TrimPrefix(st.URL, "https://")
				if label != "" {
					mTailscale.SetTitle("Tailscale: " + label)
				} else {
					mTailscale.SetTitle("Tailscale: On")
				}
				mCopyTailscaleURL.Show()
			} else {
				mTailscale.Uncheck()
				mTailscale.SetTitle("Tailscale Serve")
				mCopyTailscaleURL.Hide()
			}
		}

		renderTrayAgents := func() {
			trayMu.Lock()
			defer trayMu.Unlock()

			if prefs.StatusBarMode {
				mStyleStatusBar.Check()
				mStyleMenuOnly.Uncheck()
			} else {
				mStyleStatusBar.Uncheck()
				mStyleMenuOnly.Check()
			}
			if prefs.ShowInDock {
				mShowInDock.Check()
			} else {
				mShowInDock.Uncheck()
			}
			if prefs.AutoHideExhausted {
				mAutoHide.Check()
			} else {
				mAutoHide.Uncheck()
			}

			toggleCount := 0
			tooltipLines := []string{appDisplayName}
			shownRuntimes := make([]trayRuntime, 0, maxTrayAgentSlots)

			for _, rt := range activeRuntimes {
				visible, exists := prefs.Visible[rt.ID]
				if !exists {
					visible = true
				}
				summary := formatAgentTrayLine(rt)

				if toggleCount < maxTrayAgentSlots {
					sub := toggleSlots[toggleCount]
					toggleRuntimeID[toggleCount] = rt.ID
					sub.SetTitle(summary)
					if visible {
						sub.Check()
					} else {
						sub.Uncheck()
					}
					sub.Show()
					toggleCount++
				}

				if visible {
					tooltipLines = append(tooltipLines, summary)
					shownRuntimes = append(shownRuntimes, rt)
				}
			}

			for i := toggleCount; i < maxTrayAgentSlots; i++ {
				toggleRuntimeID[i] = ""
				toggleSlots[i].Hide()
			}

			if toggleCount > 0 {
				mShowAgents.Show()
			} else {
				mShowAgents.Hide()
			}
			systray.SetTitle("")
			if runtime.GOOS == "darwin" {
				systray.SetTemplateIcon(trayIcon, trayIcon)
				if prefs.StatusBarMode && len(shownRuntimes) > 0 {
					now := time.Now().Unix()
					specs := make([]statusFanSpec, 0, len(shownRuntimes))
					for _, rt := range shownRuntimes {
						if prefs.AutoHideExhausted && shouldAutoHideOnBar(rt, now, &prefs, prefsFile) {
							continue
						}
						specs = append(specs, statusFanSpec{
							ID:      rt.ID,
							Tooltip: formatAgentFanTooltip(rt, now),
							PNG:     renderSingleAgentFanPNG(rt),
						})
					}
					syncStatusBarFans(specs)
				} else {
					syncStatusBarFans(nil)
				}
			} else if prefs.StatusBarMode && len(shownRuntimes) > 0 && runtime.GOOS != "windows" {
				systray.SetIcon(renderUsageFanPNG(shownRuntimes))
			} else {
				systray.SetIcon(trayIcon)
			}
			systray.SetTooltip(strings.Join(tooltipLines, "\n"))
		}

		refreshTrayAgents := func() {
			runtimes, err := fetchActiveTrayRuntimes(rootCtx, actualURL, authToken)
			if err != nil {
				return
			}
			trayMu.Lock()
			activeRuntimes = runtimes
			trayMu.Unlock()
			renderTrayAgents()
		}

		startTun := func() {
			tunMu.Lock()
			if activeTun != nil {
				tunMu.Unlock()
				return
			}
			tunMu.Unlock()

			tun, err := tunnel.Start(rootCtx, actualURL, *tailscaleService)
			if err != nil {
				log.Printf("tailscale serve start error: %v", err)
				return
			}

			tunMu.Lock()
			activeTun = tun
			tunMu.Unlock()
			syncTailscaleMenu()
		}

		stopTun := func() {
			tunMu.Lock()
			tun := activeTun
			activeTun = nil
			tunMu.Unlock()
			if tun != nil {
				tun.Stop()
			}
			trayMu.Lock()
			svcName := tsService
			trayMu.Unlock()
			_ = tunnel.Stop(rootCtx, actualURL, svcName)
			syncTailscaleMenu()
		}

		if *startTailscale || strings.TrimSpace(*tailscaleService) != "" {
			go startTun()
		}
		openNativeWindowAt("")

		go func() {
			refreshTrayAgents()
			syncTailscaleMenu()
			ticker := time.NewTicker(60 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-rootCtx.Done():
					return
				case <-ticker.C:
					refreshTrayAgents()
					syncTailscaleMenu()
				}
			}
		}()

		for i := 0; i < maxTrayAgentSlots; i++ {
			idx := i
			go func() {
				for {
					select {
					case <-rootCtx.Done():
						return
					case _, ok := <-toggleSlots[idx].ClickedCh:
						if !ok {
							return
						}
						trayMu.Lock()
						rtID := toggleRuntimeID[idx]
						if rtID != "" {
							cur, exists := prefs.Visible[rtID]
							if !exists {
								cur = true
							}
							prefs.Visible[rtID] = !cur
							saveTrayPrefs(prefsFile, prefs)
						}
						trayMu.Unlock()
						if rtID != "" {
							renderTrayAgents()
						}
					}
				}
			}()
		}

		go func() {
			for {
				select {
				case <-mStyleStatusBar.ClickedCh:
					trayMu.Lock()
					prefs.StatusBarMode = true
					saveTrayPrefs(prefsFile, prefs)
					trayMu.Unlock()
					renderTrayAgents()
				case <-mStyleMenuOnly.ClickedCh:
					trayMu.Lock()
					prefs.StatusBarMode = false
					saveTrayPrefs(prefsFile, prefs)
					trayMu.Unlock()
					renderTrayAgents()
				case <-mAutoHide.ClickedCh:
					trayMu.Lock()
					prefs.AutoHideExhausted = !prefs.AutoHideExhausted
					saveTrayPrefs(prefsFile, prefs)
					trayMu.Unlock()
					renderTrayAgents()
				case <-mShowInDock.ClickedCh:
					trayMu.Lock()
					prefs.ShowInDock = !prefs.ShowInDock
					saveTrayPrefs(prefsFile, prefs)
					trayMu.Unlock()
					renderTrayAgents()
					winMu.Lock()
					curURL := winTargetURL
					hasWin := winCmd != nil && winCmd.Process != nil
					winMu.Unlock()
					if hasWin {
						closeNativeWindow()
						rtID := ""
						if strings.Contains(curURL, "#") {
							parts := strings.SplitN(curURL, "#", 2)
							if decoded, err := url.PathUnescape(parts[1]); err == nil {
								rtID = decoded
							}
						}
						openNativeWindowAt(rtID)
					}
				case <-mTailscale.ClickedCh:
					trayMu.Lock()
					runningNow := tsRunning
					trayMu.Unlock()
					if runningNow {
						go stopTun()
					} else {
						go startTun()
					}
				case <-mCopyTailscaleURL.ClickedCh:
					trayMu.Lock()
					u := tsURL
					trayMu.Unlock()
					if u != "" && runtime.GOOS == "darwin" {
						cmd := exec.Command("pbcopy")
						cmd.Stdin = strings.NewReader(u)
						_ = cmd.Run()
					}
				case <-mOpenWindow.ClickedCh:
					openNativeWindowAt("")
				case <-mQuit.ClickedCh:
					closeNativeWindow()
					systray.Quit()
					return
				}
			}
		}()
	}

	onExit := func() {
		syncStatusBarFans(nil)
		closeNativeWindow()
		_ = os.Remove(winPIDFile)
		_ = os.Remove(urlFile)
		rootCancel()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutdownCtx)
		_ = svc.Close(shutdownCtx)
	}

	systray.Run(onReady, onExit)
}

func fetchActiveTrayRuntimes(ctx context.Context, baseURL, authToken string) ([]trayRuntime, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	endpoint := baseURL + "/api/runtimes"
	if authToken != "" {
		endpoint += "?token=" + url.QueryEscape(authToken)
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}

	var payload struct {
		Runtimes []trayRuntime `json:"runtimes"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}

	active := make([]trayRuntime, 0, len(payload.Runtimes))
	for _, rt := range payload.Runtimes {
		if rt.Installed && rt.Auth.Status == "signed-in" {
			active = append(active, rt)
		}
	}
	return active, nil
}

func formatAgentTrayLine(rt trayRuntime) string {
	now := time.Now().Unix()
	parts := make([]string, 0, 2)
	for _, l := range rt.Limits {
		if len(parts) >= 2 {
			break
		}
		pct := int(math.Round(l.UsedPercent))
		if l.ResetsAt > 0 && l.ResetsAt <= now {
			pct = 0
		}
		if pct < 0 {
			pct = 0
		} else if pct > 100 {
			pct = 100
		}
		label := strings.TrimSpace(l.Label)
		if label == "" {
			label = strings.TrimSpace(l.ID)
		}
		if label == "" {
			parts = append(parts, fmt.Sprintf("%d%%", pct))
		} else {
			parts = append(parts, fmt.Sprintf("%s %d%%", label, pct))
		}
	}
	if len(parts) == 0 {
		return rt.Name + " — Active"
	}
	return rt.Name + " — " + strings.Join(parts, " · ")
}

type trayPrefs struct {
	Visible           map[string]bool  `json:"visible"`
	StatusBarMode     bool             `json:"statusBarMode"`
	ShowInDock        bool             `json:"showInDock"`
	AutoHideExhausted bool             `json:"autoHideExhausted"`
	ExhaustedSince    map[string]int64 `json:"exhaustedSince,omitempty"`
}

func formatAgentFanTooltip(rt trayRuntime, now int64) string {
	lines := []string{rt.Name}
	for _, l := range rt.Limits {
		pct := int(math.Round(effectiveLimitPct(l)))
		label := strings.TrimSpace(l.Label)
		if label == "" {
			label = strings.TrimSpace(l.ID)
		}
		if label == "" {
			label = "Usage"
		}
		var line string
		if l.ResetsAt <= 0 && pct == 0 {
			line = fmt.Sprintf("%s: --", label)
		} else {
			line = fmt.Sprintf("%s: %d%%", label, pct)
			if l.ResetsAt > now {
				line += fmt.Sprintf(" (resets %s)", core.FormatResetTime(l.ResetsAt))
			}
		}
		lines = append(lines, line)
	}
	if len(lines) == 1 {
		lines = append(lines, "Active")
	}
	return strings.Join(lines, "\n")
}

// shouldAutoHideOnBar evaluates exhaustion and reset windows across ALL accounts (active + saved profiles)
// of the agent: it hides the status bar fan immediately if all accounts are exhausted and the soonest
// reset across all accounts is > 1 day away (or 1 hour after exhaustion), and restores it 10 minutes
// before the soonest account reset.
func shouldAutoHideOnBar(rt trayRuntime, now int64, prefs *trayPrefs, prefsPath string) bool {
	const (
		hideAfterSec  = 3600  // 1 hour after hitting 100%
		oneDaySec     = 86400 // hide immediately if soonest reset across all accounts > 1 day away
		showBeforeSec = 600   // 10 minutes before soonest reset
	)
	if prefs.ExhaustedSince == nil {
		prefs.ExhaustedSince = make(map[string]int64)
	}

	inspectLimits := func(limits []trayLimit) (exhausted bool, soonestReset int64) {
		for _, l := range limits {
			if effectiveLimitPct(l) >= 100 {
				exhausted = true
				if l.ResetsAt > now && (soonestReset == 0 || l.ResetsAt < soonestReset) {
					soonestReset = l.ResetsAt
				}
			}
		}
		return exhausted, soonestReset
	}

	// Collect limit sets across active account + all saved profiles that have known limits.
	allExhausted := true
	globalSoonestReset := int64(0)
	checkedAny := false

	if len(rt.Limits) > 0 {
		checkedAny = true
		ex, rst := inspectLimits(rt.Limits)
		if !ex {
			allExhausted = false
		} else if rst > 0 && (globalSoonestReset == 0 || rst < globalSoonestReset) {
			globalSoonestReset = rst
		}
	}

	for _, p := range rt.Profiles {
		if p.AuthStatus != "" && p.AuthStatus != "signed-in" {
			continue
		}
		if len(p.Limits) == 0 {
			continue
		}
		checkedAny = true
		ex, rst := inspectLimits(p.Limits)
		if !ex {
			allExhausted = false
			break
		}
		if rst > 0 && (globalSoonestReset == 0 || rst < globalSoonestReset) {
			globalSoonestReset = rst
		}
	}

	if !checkedAny || !allExhausted {
		if _, had := prefs.ExhaustedSince[rt.ID]; had {
			delete(prefs.ExhaustedSince, rt.ID)
			saveTrayPrefs(prefsPath, *prefs)
		}
		return false
	}

	// Show again when any account's reset is within 10 minutes
	if globalSoonestReset > 0 && globalSoonestReset-now <= showBeforeSec {
		return false
	}

	// Hide immediately when the soonest reset across all accounts is more than 1 day away
	if globalSoonestReset > 0 && globalSoonestReset-now > oneDaySec {
		return true
	}

	since, exists := prefs.ExhaustedSince[rt.ID]
	if !exists || since <= 0 {
		prefs.ExhaustedSince[rt.ID] = now
		saveTrayPrefs(prefsPath, *prefs)
		return false
	}
	return now-since >= hideAfterSec
}

func loadTrayPrefs(path, legacyPath string) trayPrefs {
	prefs := trayPrefs{
		Visible:           make(map[string]bool),
		StatusBarMode:     true,
		AutoHideExhausted: true,
		ExhaustedSince:    make(map[string]int64),
	}
	if raw, err := os.ReadFile(path); err == nil {
		var rawMap map[string]json.RawMessage
		if json.Unmarshal(raw, &rawMap) == nil {
			if json.Unmarshal(raw, &prefs) == nil {
				if prefs.Visible == nil {
					prefs.Visible = make(map[string]bool)
				}
				if prefs.ExhaustedSince == nil {
					prefs.ExhaustedSince = make(map[string]int64)
				}
				if _, hasKey := rawMap["autoHideExhausted"]; !hasKey {
					prefs.AutoHideExhausted = true
				}
				return prefs
			}
		}
	}
	if raw, err := os.ReadFile(legacyPath); err == nil {
		_ = json.Unmarshal(raw, &prefs.Visible)
	}
	return prefs
}

func saveTrayPrefs(path string, prefs trayPrefs) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	raw, err := json.MarshalIndent(prefs, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(path, raw, 0o600)
}

func randomToken(bytesLen int) string {
	b := make([]byte, bytesLen)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("rt-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

func launchBrowser(targetURL string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", targetURL).Start()
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", targetURL).Start()
	default:
		return exec.Command("xdg-open", targetURL).Start()
	}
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
