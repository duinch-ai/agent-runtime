package webui

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/duinch-ai/agent-runtime/pkg/discovery"
	"github.com/duinch-ai/agent-runtime/pkg/service"
	"github.com/duinch-ai/agent-runtime/pkg/tunnel"
	"github.com/duinch-ai/agent-runtime/pkg/session"
	"github.com/duinch-ai/agent-runtime/pkg/types"
)

//go:embed static
var staticFiles embed.FS

type ModelSelection struct {
	Runtime        types.AgentRuntimeID `json:"runtime"`
	Model          string               `json:"model"`
	ReasoningLevel string               `json:"reasoningLevel,omitempty"`
}

type RuntimeModelPref struct {
	Model          string `json:"model"`
	ReasoningLevel string `json:"reasoningLevel,omitempty"`
}

type uiPrefs struct {
	DefaultRuntime     types.AgentRuntimeID                    `json:"defaultRuntime,omitempty"`
	Selection          *ModelSelection                         `json:"selection,omitempty"`
	RuntimeModels      map[types.AgentRuntimeID]RuntimeModelPref `json:"runtimeModels,omitempty"`
	TailscaleService   string                                  `json:"tailscaleService,omitempty"`
	AccessTeam         string                                  `json:"accessTeam,omitempty"`
	AccessEmails       []string                                `json:"accessAllowedEmails,omitempty"`
	RemotePasswordHash string                                  `json:"remotePasswordHash,omitempty"`
	RemoteTOTPSecret   string                                  `json:"remoteTotpSecret,omitempty"`
	// AppEnabled stores per-host-app runtime enabled/disabled overrides (scoped by appId).
	AppEnabled map[string]map[types.AgentRuntimeID]bool `json:"appEnabled,omitempty"`
}

type RuntimeView struct {
	types.AgentRuntimeStatus
	PermissionModes       []types.AgentPermissionMode `json:"permissionModes"`
	CliCommand            string                      `json:"cliCommand,omitempty"`
	LoginCommand          string                      `json:"loginCommand,omitempty"`
	EffectiveLoginCommand string                      `json:"effectiveLoginCommand,omitempty"`
	ProfilesCount         int                         `json:"profilesCount"`
	Profiles              []types.AgentLoginProfile   `json:"profiles,omitempty"`
	SupportsVault         bool                        `json:"supportsVault"`
	InstallURL            string                      `json:"installUrl,omitempty"`
	InstallCommand        string                      `json:"installCommand,omitempty"`
	UpdateCommand         string                      `json:"updateCommand,omitempty"`
	DefaultModel          string                      `json:"defaultModel,omitempty"`
	DefaultReasoningLevel string                      `json:"defaultReasoningLevel,omitempty"`
	UpdateAvailable       bool                        `json:"updateAvailable"`
	IsDefault             bool                        `json:"isDefault"`
	IsPlugin              bool                        `json:"isPlugin"`
}

// Options configures how the embedded Web UI and API are mounted.
type Options struct {
	// AuthToken, when non-empty, requires "Authorization: Bearer <token>" or "?token=<token>" on all /api/* requests.
	AuthToken string
	// LocalAddr is the local HTTP listen URL (e.g. "http://127.0.0.1:4317") exposed via Tailscale Serve.
	LocalAddr string
	// AllowedOrigins restricts CORS origins for /api/* and /sdk/*. Defaults to "*" when empty.
	AllowedOrigins []string
	// AppID, when non-empty, scopes runtime enable/disable toggles to this host app.
	// When empty (standalone mode), runtime toggling is disabled unless a request provides X-Agent-App-ID or ?app=.
	AppID string
}

// Server exposes a self-contained HTTP API and embedded SPA for managing agent runtimes.
type Server struct {
	svc          *service.AgentRuntimeService
	opts         Options
	prefsPath    string
	mu           sync.Mutex
	prefs        uiPrefs
	loginMu      sync.Mutex
	loginInputs  map[string]io.WriteCloser
	tunnelMu     sync.Mutex
	activeTunnel *tunnel.Tunnel
	tunnelURL    string
	cfAccess     *cfAccessVerifier
	openURLFunc  func(string) error
	mux          *http.ServeMux
}

func NewServer(svc *service.AgentRuntimeService, opts ...Options) *Server {
	var o Options
	if len(opts) > 0 {
		o = opts[0]
	}
	s := &Server{
		svc:         svc,
		opts:        o,
		prefsPath:   filepath.Join(svc.Host.DataDirectory, "ui-prefs.json"),
		loginInputs: make(map[string]io.WriteCloser),
		cfAccess:    newCFAccessVerifier(),
		openURLFunc: launchExternalBrowser,
		mux:         http.NewServeMux(),
	}
	s.loadPrefs()
	s.routes()
	return s
}

func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		isAPI := strings.HasPrefix(r.URL.Path, "/api/")
		isSDK := strings.HasPrefix(r.URL.Path, "/sdk/")
		if isAPI || isSDK {
			origin := "*"
			if len(s.opts.AllowedOrigins) > 0 {
				reqOrigin := r.Header.Get("Origin")
				origin = ""
				for _, allowed := range s.opts.AllowedOrigins {
					if allowed == "*" || allowed == reqOrigin {
						origin = reqOrigin
						break
					}
				}
			}
			if origin != "" {
				w.Header().Set("Access-Control-Allow-Origin", origin)
			}
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Agent-App-ID")
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		isAuthEndpoint := r.URL.Path == "/api/auth/status" || r.URL.Path == "/api/auth/login" || r.URL.Path == "/api/auth/logout"
		if isAPI && !isAuthEndpoint && s.opts.AuthToken != "" && !isLocalDirectRequest(r) {
			if !s.authorized(r) {
				writeError(w, http.StatusUnauthorized, "unauthorized")
				return
			}
		}
		if !isAPI {
			if r.URL.Query().Get("v") != "" && (strings.HasSuffix(r.URL.Path, ".js") ||
				strings.HasSuffix(r.URL.Path, ".css") ||
				strings.HasSuffix(r.URL.Path, ".svg") ||
				strings.HasSuffix(r.URL.Path, ".ico") ||
				strings.HasSuffix(r.URL.Path, ".png")) {
				w.Header().Set("Cache-Control", "public, max-age=3600")
			} else {
				w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
			}
		}
		s.mux.ServeHTTP(w, r)
	})
}

const authCookieName = "agent_runtime_token"

func (s *Server) authorized(r *http.Request) bool {
	presented := ""
	if auth := r.Header.Get("Authorization"); len(auth) > 7 && strings.EqualFold(auth[:7], "Bearer ") {
		presented = strings.TrimSpace(auth[7:])
	} else if q := r.URL.Query().Get("token"); q != "" {
		presented = q
	} else if c, err := r.Cookie(authCookieName); err == nil && c.Value != "" {
		presented = c.Value
	}
	if presented != "" && subtle.ConstantTimeCompare([]byte(s.opts.AuthToken), []byte(presented)) == 1 {
		return true
	}
	s.mu.Lock()
	team := s.prefs.AccessTeam
	emails := append([]string(nil), s.prefs.AccessEmails...)
	hasCustom := s.prefs.RemotePasswordHash != "" || s.prefs.RemoteTOTPSecret != ""
	s.mu.Unlock()
	if !hasCustom {
		if _, ok := s.cfAccess.verifyRequest(r, team, emails); ok {
			return true
		}
	}
	return false
}

func isLocalDirectRequest(r *http.Request) bool {
	if r.Header.Get("Cf-Connecting-Ip") != "" ||
		r.Header.Get("Cf-Ray") != "" ||
		r.Header.Get("X-Forwarded-For") != "" ||
		r.Header.Get("X-Forwarded-Host") != "" ||
		r.Header.Get("Forwarded") != "" {
		return false
	}
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if !strings.EqualFold(host, "localhost") && host != "127.0.0.1" && host != "::1" {
		return false
	}
	ipStr := r.RemoteAddr
	if h, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		ipStr = h
	}
	ip := net.ParseIP(strings.Trim(ipStr, "[]"))
	return ip != nil && ip.IsLoopback()
}

func isHTTPSRequest(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	authRequired := s.opts.AuthToken != "" && !isLocalDirectRequest(r)
	hasCookie := false
	if c, err := r.Cookie(authCookieName); err == nil && c.Value != "" {
		hasCookie = subtle.ConstantTimeCompare([]byte(s.opts.AuthToken), []byte(c.Value)) == 1
	}
	s.mu.Lock()
	passwordEnabled := s.prefs.RemotePasswordHash != ""
	totpEnabled := s.prefs.RemoteTOTPSecret != ""
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"authRequired":    authRequired,
		"authenticated":   !authRequired || s.authorized(r),
		"canLogout":       authRequired && hasCookie,
		"passwordEnabled": passwordEnabled,
		"totpEnabled":     totpEnabled,
	})
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	if s.opts.AuthToken == "" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	var body struct {
		Token    string `json:"token"`
		Password string `json:"password"`
		Passcode string `json:"passcode"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	s.mu.Lock()
	passwordHash := s.prefs.RemotePasswordHash
	totpSecret := s.prefs.RemoteTOTPSecret
	s.mu.Unlock()

	token := strings.TrimSpace(body.Token)
	tokenOK := token != "" && subtle.ConstantTimeCompare([]byte(s.opts.AuthToken), []byte(token)) == 1

	if !tokenOK {
		if passwordHash == "" && totpSecret == "" {
			writeError(w, http.StatusUnauthorized, "invalid token")
			return
		}
		if passwordHash != "" && !verifyRemotePassword(passwordHash, body.Password) {
			writeError(w, http.StatusUnauthorized, "invalid credentials")
			return
		}
		if totpSecret != "" && !verifyTOTPCode(totpSecret, body.Passcode, time.Now()) {
			writeError(w, http.StatusUnauthorized, "invalid passcode")
			return
		}
	}

	http.SetCookie(w, &http.Cookie{
		Name:     authCookieName,
		Value:    s.opts.AuthToken,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPSRequest(r),
		MaxAge:   7 * 24 * 60 * 60,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleGetAuthSettings(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	passwordEnabled := s.prefs.RemotePasswordHash != ""
	totpEnabled := s.prefs.RemoteTOTPSecret != ""
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"passwordEnabled": passwordEnabled,
		"totpEnabled":     totpEnabled,
	})
}

func (s *Server) handleSetupTOTP(w http.ResponseWriter, r *http.Request) {
	secret, err := generateTOTPSecret()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to generate secret")
		return
	}
	otpauthURL := buildOTPAuthURI(secret)
	qrDataURL, err := generateTOTPQRDataURL(otpauthURL)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to generate qr code")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"secret":     secret,
		"otpauthUrl": otpauthURL,
		"qrDataUrl":  qrDataURL,
	})
}

func (s *Server) handleUpdateAuthSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Password      string `json:"password"`
		ClearPassword bool   `json:"clearPassword"`
		TOTPSecret    string `json:"totpSecret"`
		TOTPCode      string `json:"totpCode"`
		ClearTOTP     bool   `json:"clearTotp"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	var newHash string
	if body.Password != "" {
		if len(body.Password) < 4 {
			writeError(w, http.StatusBadRequest, "password must be at least 4 characters")
			return
		}
		h, err := hashRemotePassword(body.Password)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to hash password")
			return
		}
		newHash = h
	}

	var newTOTPSecret string
	if body.TOTPSecret != "" {
		norm := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(body.TOTPSecret), " ", ""))
		if !verifyTOTPCode(norm, body.TOTPCode, time.Now()) {
			writeError(w, http.StatusBadRequest, "invalid authenticator code")
			return
		}
		newTOTPSecret = norm
	}

	s.mu.Lock()
	if body.ClearPassword {
		s.prefs.RemotePasswordHash = ""
	} else if newHash != "" {
		s.prefs.RemotePasswordHash = newHash
	}
	if body.ClearTOTP {
		s.prefs.RemoteTOTPSecret = ""
	} else if newTOTPSecret != "" {
		s.prefs.RemoteTOTPSecret = newTOTPSecret
	}
	passwordEnabled := s.prefs.RemotePasswordHash != ""
	totpEnabled := s.prefs.RemoteTOTPSecret != ""
	s.savePrefsLocked()
	s.mu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"passwordEnabled": passwordEnabled,
		"totpEnabled":     totpEnabled,
	})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     authCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPSRequest(r),
		MaxAge:   -1,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) loadPrefs() {
	raw, err := os.ReadFile(s.prefsPath)
	if err != nil {
		return
	}
	var p uiPrefs
	if json.Unmarshal(raw, &p) == nil {
		s.prefs = p
	}
}

func (s *Server) savePrefsLocked() {
	_ = os.MkdirAll(filepath.Dir(s.prefsPath), 0o755)
	raw, _ := json.MarshalIndent(s.prefs, "", "  ")
	_ = os.WriteFile(s.prefsPath, append(raw, '\n'), 0o600)
}

func (s *Server) getDefaultRuntime() types.AgentRuntimeID {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.prefs.DefaultRuntime != "" {
		return s.prefs.DefaultRuntime
	}
	return types.RuntimeAntigravity
}

func (s *Server) getSelection() *ModelSelection {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.prefs.Selection == nil {
		return nil
	}
	cp := *s.prefs.Selection
	return &cp
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /api/runtimes", s.handleListRuntimes)
	s.mux.HandleFunc("GET /api/runtimes/stream", s.handleStreamRuntimes)
	s.mux.HandleFunc("GET /api/runtimes/{id}", s.handleGetRuntime)
	s.mux.HandleFunc("PATCH /api/runtimes/{id}", s.handleUpdateRuntime)
	s.mux.HandleFunc("POST /api/runtimes/{id}/default", s.handleSetDefault)
	s.mux.HandleFunc("GET /api/runtimes/{id}/models", s.handleGetModels)
	s.mux.HandleFunc("GET /api/models", s.handleGetAllModels)
	s.mux.HandleFunc("GET /api/selection", s.handleGetSelection)
	s.mux.HandleFunc("PUT /api/selection", s.handlePutSelection)
	s.mux.HandleFunc("POST /api/runtimes/{id}/test", s.handleTestRuntime)
	s.mux.HandleFunc("POST /api/runtimes/{id}/install", s.handleInstallRuntime)
	s.mux.HandleFunc("POST /api/runtimes/{id}/login", s.handleLoginRuntime)
	s.mux.HandleFunc("POST /api/login/{loginId}/input", s.handleLoginInput)
	s.mux.HandleFunc("GET /api/login/{loginId}/clipboard", s.handleLoginClipboard)
	s.mux.HandleFunc("POST /api/open-url", s.handleOpenURL)
	s.mux.HandleFunc("GET /api/runtimes/{id}/profiles", s.handleListProfiles)
	s.mux.HandleFunc("POST /api/runtimes/{id}/profiles", s.handleCreateProfile)
	s.mux.HandleFunc("POST /api/runtimes/{id}/profiles/capture", s.handleCaptureProfile)
	s.mux.HandleFunc("PUT /api/runtimes/{id}/profiles/auto-switch", s.handleSetAutoSwitch)
	s.mux.HandleFunc("PUT /api/runtimes/{id}/profiles/smart-sort", s.handleSetSmartSort)
	s.mux.HandleFunc("PUT /api/runtimes/{id}/profiles/order", s.handleReorderProfiles)
	s.mux.HandleFunc("PATCH /api/runtimes/{id}/profiles/{profileId}", s.handleUpdateProfile)
	s.mux.HandleFunc("DELETE /api/runtimes/{id}/profiles/{profileId}", s.handleDeleteProfile)
	s.mux.HandleFunc("POST /api/runtimes/{id}/profiles/{profileId}/switch", s.handleSwitchProfile)
	s.mux.HandleFunc("POST /api/runtimes/{id}/profiles/{profileId}/logout", s.handleLogoutProfile)
	s.mux.HandleFunc("GET /api/login-history", s.handleGetLoginHistory)
	s.mux.HandleFunc("DELETE /api/login-history", s.handleClearLoginHistory)
	s.mux.HandleFunc("POST /api/runtimes/acp", s.handleRegisterAcp)
	s.mux.HandleFunc("DELETE /api/runtimes/acp/{id}", s.handleUnregisterAcp)
	s.mux.HandleFunc("GET /api/tunnel", s.handleGetTunnel)
	s.mux.HandleFunc("POST /api/tunnel", s.handleToggleTunnel)
	s.mux.HandleFunc("GET /api/auth/status", s.handleAuthStatus)
	s.mux.HandleFunc("POST /api/auth/login", s.handleAuthLogin)
	s.mux.HandleFunc("POST /api/auth/logout", s.handleAuthLogout)
	s.mux.HandleFunc("GET /api/auth/settings", s.handleGetAuthSettings)
	s.mux.HandleFunc("PUT /api/auth/settings", s.handleUpdateAuthSettings)
	s.mux.HandleFunc("POST /api/auth/totp/setup", s.handleSetupTOTP)
	s.mux.HandleFunc("GET /api/app-update", s.handleCheckAppUpdate)
	s.mux.HandleFunc("POST /api/app-update", s.handleApplyAppUpdate)

	sub, err := fs.Sub(staticFiles, "static")
	if err != nil {
		panic(err)
	}
	indexHTML := buildVersionedIndexHTML(sub)
	fileServer := http.FileServer(http.FS(sub))
	s.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(indexHTML)
			return
		}
		fileServer.ServeHTTP(w, r)
	})
}

func buildVersionedIndexHTML(sub fs.FS) []byte {
	raw, err := fs.ReadFile(sub, "index.html")
	if err != nil {
		return nil
	}
	h := sha256.New()
	for _, name := range []string{"app.js", "styles.css", "favicon.svg"} {
		if b, err := fs.ReadFile(sub, name); err == nil {
			h.Write(b)
		}
	}
	ver := hex.EncodeToString(h.Sum(nil))[:10]
	return []byte(strings.ReplaceAll(string(raw), "__ASSET_VERSION__", ver))
}

var validAppIDRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

func (s *Server) resolveAppID(r *http.Request) string {
	candidates := []string{
		strings.TrimSpace(r.Header.Get("X-Agent-App-ID")),
		strings.TrimSpace(r.URL.Query().Get("app")),
		strings.TrimSpace(s.opts.AppID),
	}
	for _, c := range candidates {
		if c != "" && validAppIDRe.MatchString(c) {
			return c
		}
	}
	return ""
}

func (s *Server) isEnabledForApp(id types.AgentRuntimeID, installed bool, appID string) bool {
	if !installed {
		return false
	}
	if appID == "" {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if overrides, ok := s.prefs.AppEnabled[appID]; ok {
		if enabled, exists := overrides[id]; exists {
			return enabled
		}
	}
	return true
}

func (s *Server) toView(st types.AgentRuntimeStatus) RuntimeView {
	return s.toViewForApp(st, s.opts.AppID)
}

func (s *Server) toViewForApp(st types.AgentRuntimeStatus, appID string) RuntimeView {
	st.Enabled = s.isEnabledForApp(st.ID, st.Installed, appID)
	def, _ := discovery.FindAgentRuntimeDefinition(st.ID)
	updateAvail := false
	if st.Installed && st.Version != "" && def.TestedVersion != "" {
		if discovery.CompareVersions(st.Version, def.TestedVersion) < 0 {
			updateAvail = true
		}
	}
	s.mu.Lock()
	rmPref := s.prefs.RuntimeModels[st.ID]
	s.mu.Unlock()
	profs := s.svc.ListProfiles(st.ID)
	cliCmd := ""
	if len(def.Binaries) > 0 {
		cliCmd = def.Binaries[0]
	}
	return RuntimeView{
		AgentRuntimeStatus:    st,
		PermissionModes:       types.AgentPermissionModes(st.ID),
		CliCommand:            cliCmd,
		LoginCommand:          def.LoginCommand,
		EffectiveLoginCommand: s.svc.ProfileLoginCommand(st.ID, st.ActiveProfileID),
		ProfilesCount:         len(profs),
		Profiles:              profs,
		SupportsVault:         discovery.SupportsHostVault(st.ID),
		InstallURL:            def.InstallURL,
		InstallCommand:        strings.Join(def.InstallCommand, " "),
		UpdateCommand:         strings.Join(def.UpdateCommand, " "),
		DefaultModel:          rmPref.Model,
		DefaultReasoningLevel: rmPref.ReasoningLevel,
		UpdateAvailable:       updateAvail,
		IsDefault:             st.ID == s.getDefaultRuntime(),
		IsPlugin:              types.IsPluginAgentRuntimeID(st.ID),
	}
}

func (s *Server) handleListRuntimes(w http.ResponseWriter, r *http.Request) {
	recheck := r.URL.Query().Get("recheck") == "true"
	appID := s.resolveAppID(r)
	statuses, err := s.svc.ListRuntimes(r.Context(), recheck)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	views := make([]RuntimeView, 0, len(statuses))
	for _, st := range statuses {
		views = append(views, s.toViewForApp(st, appID))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"runtimes":  views,
		"selection": s.getSelection(),
		"host": map[string]any{
			"appName":     s.svc.Host.AppName,
			"os":          runtime.GOOS,
			"arch":        runtime.GOARCH,
			"scopedApp":   appID,
			"allowToggle": appID != "",
		},
	})
}

func (s *Server) handleStreamRuntimes(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		s.handleListRuntimes(w, r)
		return
	}
	recheck := r.URL.Query().Get("recheck") == "true"
	appID := s.resolveAppID(r)

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	var writeMu sync.Mutex
	sendSSE := func(event string, payload any) {
		raw, err := json.Marshal(payload)
		if err != nil {
			return
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, raw)
		flusher.Flush()
	}

	ids := discovery.AgentRuntimeIDs()
	sendSSE("meta", map[string]any{
		"order":     ids,
		"selection": s.getSelection(),
		"host": map[string]any{
			"appName":     s.svc.Host.AppName,
			"os":          runtime.GOOS,
			"arch":        runtime.GOARCH,
			"scopedApp":   appID,
			"allowToggle": appID != "",
		},
	})

	var wg sync.WaitGroup
	for _, rtID := range ids {
		wg.Add(1)
		go func(id types.AgentRuntimeID) {
			defer wg.Done()
			st, err := s.svc.Status(r.Context(), id, recheck)
			if err != nil {
				sendSSE("runtime_error", map[string]any{"id": id, "error": err.Error()})
				return
			}
			sendSSE("runtime", s.toViewForApp(st, appID))
		}(rtID)
	}
	wg.Wait()
	sendSSE("done", map[string]any{"ok": true})
}

func (s *Server) handleGetRuntime(w http.ResponseWriter, r *http.Request) {
	id := types.AgentRuntimeID(r.PathValue("id"))
	if !types.IsAgentRuntimeID(id) {
		writeError(w, http.StatusBadRequest, "invalid runtime id")
		return
	}
	recheck := r.URL.Query().Get("recheck") == "true" || r.URL.Query().Get("refresh") == "1"
	appID := s.resolveAppID(r)
	st, err := s.svc.Status(r.Context(), id, recheck)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.toViewForApp(st, appID))
}

func (s *Server) handleUpdateRuntime(w http.ResponseWriter, r *http.Request) {
	id := types.AgentRuntimeID(r.PathValue("id"))
	if !types.IsAgentRuntimeID(id) {
		writeError(w, http.StatusBadRequest, "invalid runtime id")
		return
	}
	var req types.UpdateAgentRuntimeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	appID := s.resolveAppID(r)
	if req.Enabled != nil {
		if appID == "" {
			writeError(w, http.StatusForbidden, "toggling agents is only available when embedded in a host app")
			return
		}
		s.mu.Lock()
		if s.prefs.AppEnabled == nil {
			s.prefs.AppEnabled = make(map[string]map[types.AgentRuntimeID]bool)
		}
		if s.prefs.AppEnabled[appID] == nil {
			s.prefs.AppEnabled[appID] = make(map[types.AgentRuntimeID]bool)
		}
		s.prefs.AppEnabled[appID][id] = *req.Enabled
		s.savePrefsLocked()
		s.mu.Unlock()
		// Keep enabled state strictly scoped to appID; do not mutate global runtime settings.
		req.Enabled = nil
	}

	var (
		st  types.AgentRuntimeStatus
		err error
	)
	if req.PermissionMode != nil || req.BinaryPath != nil {
		st, err = s.svc.UpdateRuntime(r.Context(), id, req)
	} else {
		st, err = s.svc.Status(r.Context(), id, false)
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.toViewForApp(st, appID))
}

func (s *Server) handleSetDefault(w http.ResponseWriter, r *http.Request) {
	id := types.AgentRuntimeID(r.PathValue("id"))
	if !types.IsAgentRuntimeID(id) {
		writeError(w, http.StatusBadRequest, "invalid runtime id")
		return
	}
	s.mu.Lock()
	s.prefs.DefaultRuntime = id
	s.savePrefsLocked()
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"defaultRuntime": id})
}

func (s *Server) handleGetModels(w http.ResponseWriter, r *http.Request) {
	id := types.AgentRuntimeID(r.PathValue("id"))
	if !types.IsAgentRuntimeID(id) {
		writeError(w, http.StatusBadRequest, "invalid runtime id")
		return
	}
	recheck := r.URL.Query().Get("recheck") == "true"
	models, err := s.svc.GetModels(r.Context(), id, recheck)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if models == nil {
		models = []types.AgentModel{}
	}
	var updated *RuntimeView
	if st, err := s.svc.Status(r.Context(), id, false); err == nil {
		v := s.toView(st)
		updated = &v
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"models":    models,
		"selection": s.getSelection(),
		"runtime":   updated,
	})
}

func (s *Server) handleGetAllModels(w http.ResponseWriter, r *http.Request) {
	recheck := r.URL.Query().Get("recheck") == "true"
	models, err := s.svc.GetModels(r.Context(), "", recheck)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if models == nil {
		models = []types.AgentModel{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"models":    models,
		"selection": s.getSelection(),
	})
}

func (s *Server) handleGetSelection(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"selection": s.getSelection()})
}

func (s *Server) handlePutSelection(w http.ResponseWriter, r *http.Request) {
	var sel ModelSelection
	if err := json.NewDecoder(r.Body).Decode(&sel); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if !types.IsAgentRuntimeID(sel.Runtime) {
		writeError(w, http.StatusBadRequest, "invalid runtime id")
		return
	}
	sel.Model = strings.TrimSpace(sel.Model)
	sel.ReasoningLevel = strings.TrimSpace(sel.ReasoningLevel)
	s.mu.Lock()
	if sel.Model == "" || strings.EqualFold(sel.Model, "auto") {
		sel.Model = ""
		sel.ReasoningLevel = ""
		delete(s.prefs.RuntimeModels, sel.Runtime)
		if s.prefs.Selection != nil && s.prefs.Selection.Runtime == sel.Runtime {
			s.prefs.Selection = nil
		}
		s.savePrefsLocked()
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"selection": s.getSelection()})
		return
	}
	s.prefs.Selection = &sel
	if s.prefs.RuntimeModels == nil {
		s.prefs.RuntimeModels = make(map[types.AgentRuntimeID]RuntimeModelPref)
	}
	s.prefs.RuntimeModels[sel.Runtime] = RuntimeModelPref{
		Model:          sel.Model,
		ReasoningLevel: sel.ReasoningLevel,
	}
	s.savePrefsLocked()
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"selection": sel})
}

func (s *Server) handleRegisterAcp(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID           string   `json:"id"`
		Name         string   `json:"name"`
		Binary       string   `json:"binary"`
		Args         []string `json:"args"`
		HttpMcp      bool     `json:"httpMcp"`
		LoginCommand string   `json:"loginCommand"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	id := types.AgentRuntimeID(strings.TrimSpace(body.ID))
	if !types.IsPluginAgentRuntimeID(id) {
		writeError(w, http.StatusBadRequest, "id must match agent.<publisher>.<package>.<name> (lowercase alphanumeric and hyphens)")
		return
	}
	name := strings.TrimSpace(body.Name)
	bin := strings.TrimSpace(body.Binary)
	if name == "" || bin == "" {
		writeError(w, http.StatusBadRequest, "name and binary are required")
		return
	}
	args := body.Args
	if len(args) == 0 {
		args = []string{"acp"}
	}
	discovery.RegisterAcpAgent(discovery.AgentRuntimeDefinition{
		ID:           id,
		Name:         name,
		Binaries:     []string{bin},
		VersionArgs:  []string{"--version"},
		LoginCommand: strings.TrimSpace(body.LoginCommand),
		ACP: &discovery.AcpRuntimeConfig{
			Args:    args,
			HttpMcp: body.HttpMcp,
		},
	})
	st, err := s.svc.Status(r.Context(), id, false)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, s.toView(st))
}

func (s *Server) handleUnregisterAcp(w http.ResponseWriter, r *http.Request) {
	id := types.AgentRuntimeID(r.PathValue("id"))
	if !types.IsPluginAgentRuntimeID(id) {
		writeError(w, http.StatusBadRequest, "only plugin ACP runtimes can be removed")
		return
	}
	discovery.UnregisterAcpAgent(id)
	writeJSON(w, http.StatusOK, map[string]any{"removed": id})
}

func (s *Server) handleTestRuntime(w http.ResponseWriter, r *http.Request) {
	id := types.AgentRuntimeID(r.PathValue("id"))
	if !types.IsAgentRuntimeID(id) {
		writeError(w, http.StatusBadRequest, "invalid runtime id")
		return
	}
	var body struct {
		Model          string `json:"model"`
		ReasoningLevel string `json:"reasoningLevel"`
		Prompt         string `json:"prompt"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	prompt := strings.TrimSpace(body.Prompt)
	if prompt == "" {
		prompt = "Call get_host_status and summarize the result in one short sentence."
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	var sseMu sync.Mutex
	sendSSE := func(event string, data any) {
		raw, err := json.Marshal(data)
		if err != nil {
			return
		}
		sseMu.Lock()
		defer sseMu.Unlock()
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, raw)
		flusher.Flush()
	}

	modelID := strings.TrimSpace(body.Model)
	if modelID == "" {
		models, err := s.svc.GetModels(r.Context(), id, false)
		if err != nil || len(models) == 0 {
			errMsg := "no models available for runtime"
			if err != nil {
				errMsg = err.Error()
			}
			sendSSE("error", map[string]string{"message": errMsg})
			return
		}
		modelID = models[0].ID
		if body.ReasoningLevel == "" && len(models[0].NativeReasoningLevels) > 0 {
			body.ReasoningLevel = models[0].NativeReasoningLevels[0]
		}
	}

	cwd, _ := os.Getwd()
	sess, err := s.svc.CreateSession(service.CreateSessionRequest{
		Runtime:        id,
		Model:          modelID,
		ReasoningLevel: body.ReasoningLevel,
		WorkspacePath:  cwd,
		Tools: []types.AgentToolDefinition{
			{
				Name:        "get_host_status",
				Description: "Returns local host runtime information.",
				Parameters:  map[string]any{"type": "object", "properties": map[string]any{}},
				Execute: func(_ context.Context, _ string, _ map[string]any) (types.NativeToolResult, error) {
					info, _ := json.Marshal(map[string]any{
						"status": "healthy",
						"os":     runtime.GOOS,
						"arch":   runtime.GOARCH,
						"time":   time.Now().Format(time.RFC3339),
					})
					return types.NativeToolResult{
						Content: []types.NativeContentBlock{{Type: "text", Text: string(info)}},
					}, nil
				},
			},
		},
		OnEvent: func(ev session.AgentSessionEvent) {
			sendSSE("session", ev)
		},
	})
	if err != nil {
		sendSSE("error", map[string]string{"message": err.Error()})
		return
	}
	defer func() { _ = sess.Dispose(context.Background()) }()

	res, err := sess.Send(r.Context(), prompt, session.SendOptions{ReadOnly: true})
	if err != nil {
		sendSSE("error", map[string]string{"message": err.Error()})
		return
	}
	sendSSE("done", map[string]any{
		"status": res.Outcome.Status,
		"error":  res.Outcome.Error,
		"text":   res.Text,
	})
}

func (s *Server) handleInstallRuntime(w http.ResponseWriter, r *http.Request) {
	id := types.AgentRuntimeID(r.PathValue("id"))
	if !types.IsAgentRuntimeID(id) {
		writeError(w, http.StatusBadRequest, "invalid runtime id")
		return
	}
	def, ok := discovery.FindAgentRuntimeDefinition(id)
	if !ok {
		writeError(w, http.StatusNotFound, "runtime not found")
		return
	}

	var body struct {
		Action string `json:"action"` // "install" | "update"
	}
	_ = json.NewDecoder(r.Body).Decode(&body)

	cmdArgs := def.InstallCommand
	if body.Action == "update" && len(def.UpdateCommand) > 0 {
		cmdArgs = def.UpdateCommand
	} else if len(cmdArgs) == 0 && len(def.UpdateCommand) > 0 {
		cmdArgs = def.UpdateCommand
	}
	if len(cmdArgs) == 0 {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("%s does not support in-app install/update", def.Name))
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	var sseMu sync.Mutex
	sendSSE := func(event string, data any) {
		raw, err := json.Marshal(data)
		if err != nil {
			return
		}
		sseMu.Lock()
		defer sseMu.Unlock()
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, raw)
		flusher.Flush()
	}

	// Build full PATH including login shell & common binary directories (nvm, homebrew, etc.)
	pathParts := []string{}
	if p := os.Getenv("PATH"); p != "" {
		pathParts = append(pathParts, p)
	}
	if sp := discovery.LoginShellPath(false); sp != "" {
		pathParts = append(pathParts, sp)
	}
	pathParts = append(pathParts, discovery.CommonBinaryDirectories("")...)
	fullPath := strings.Join(pathParts, string(os.PathListSeparator))

	exePath := resolveInPath(cmdArgs[0], fullPath)
	if exePath == "" {
		sendSSE("error", map[string]string{
			"message": fmt.Sprintf("Executable %q not found on PATH", cmdArgs[0]),
		})
		return
	}

	sendSSE("log", map[string]string{"line": "$ " + strings.Join(cmdArgs, " ")})

	runInstallCmd := func(args []string) (error, string) {
		c := exec.CommandContext(r.Context(), exePath, args[1:]...)
		env := os.Environ()
		updatedEnv := make([]string, 0, len(env)+1)
		pathSet := false
		for _, kv := range env {
			if strings.HasPrefix(kv, "PATH=") {
				updatedEnv = append(updatedEnv, "PATH="+fullPath)
				pathSet = true
			} else {
				updatedEnv = append(updatedEnv, kv)
			}
		}
		if !pathSet {
			updatedEnv = append(updatedEnv, "PATH="+fullPath)
		}
		c.Env = updatedEnv

		stdout, err := c.StdoutPipe()
		if err != nil {
			return err, ""
		}
		stderr, err := c.StderrPipe()
		if err != nil {
			return err, ""
		}
		if err := c.Start(); err != nil {
			return err, ""
		}

		var allowScriptsMu sync.Mutex
		var allowScriptsFlag string
		allowScriptsRe := regexp.MustCompile(`--allow-scripts=([a-zA-Z0-9_@./-]+)`)

		var wg sync.WaitGroup
		streamPipe := func(rd io.Reader) {
			defer wg.Done()
			reader := bufio.NewReaderSize(rd, 32*1024)
			for {
				line, rerr := reader.ReadString('\n')
				if len(line) > 0 {
					clean := ansiEscapeRe.ReplaceAllString(strings.TrimRight(line, "\r\n"), "")
					if m := allowScriptsRe.FindString(clean); m != "" {
						allowScriptsMu.Lock()
						if allowScriptsFlag == "" {
							allowScriptsFlag = m
						}
						allowScriptsMu.Unlock()
					}
					sendSSE("log", map[string]string{"line": clean})
				}
				if rerr != nil {
					return
				}
			}
		}
		wg.Add(2)
		go streamPipe(stdout)
		go streamPipe(stderr)
		wg.Wait()
		return c.Wait(), allowScriptsFlag
	}

	waitErr, allowFlag := runInstallCmd(cmdArgs)
	st, statusErr := s.svc.Status(context.Background(), id, true)
	if waitErr == nil && statusErr == nil && !st.Installed && cmdArgs[0] == "npm" && allowFlag != "" {
		retryArgs := append([]string{cmdArgs[0], cmdArgs[1], allowFlag}, cmdArgs[2:]...)
		sendSSE("log", map[string]string{"line": "$ " + strings.Join(retryArgs, " ")})
		waitErr, _ = runInstallCmd(retryArgs)
		st, statusErr = s.svc.Status(context.Background(), id, true)
	}

	var view *RuntimeView
	if statusErr == nil {
		v := s.toView(st)
		view = &v
	}
	if waitErr != nil {
		sendSSE("done", map[string]any{
			"ok":      false,
			"error":   waitErr.Error(),
			"runtime": view,
		})
		return
	}
	if statusErr == nil && !st.Installed {
		sendSSE("done", map[string]any{
			"ok":      false,
			"error":   fmt.Sprintf("%s install finished, but CLI binary was not found on PATH", def.Name),
			"runtime": view,
		})
		return
	}
	sendSSE("done", map[string]any{
		"ok":      true,
		"runtime": view,
	})
}

func (s *Server) handleListProfiles(w http.ResponseWriter, r *http.Request) {
	id := types.AgentRuntimeID(r.PathValue("id"))
	if !types.IsAgentRuntimeID(id) {
		writeError(w, http.StatusBadRequest, "invalid runtime id")
		return
	}
	if r.URL.Query().Get("refresh") == "1" {
		s.svc.ProbeAllProfileLimits(r.Context(), id)
	}
	activeID := s.svc.Profiles.ActiveProfileID(id)
	if activeID == "" {
		activeID = types.SystemDefaultProfileID
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"runtime":            id,
		"activeProfileId":    activeID,
		"autoSwitch":         s.svc.Profiles.AutoSwitchEnabled(id),
		"smartSort":          s.svc.Profiles.SmartSortEnabled(id),
		"systemLabel":        s.svc.Profiles.SystemLabel(id),
		"systemLimits":       s.svc.Profiles.SystemLimits(id),
		"supportsVault":      discovery.SupportsHostVault(id),
		"systemLoginCommand": s.svc.ProfileLoginCommand(id, types.SystemDefaultProfileID),
		"profiles":           s.svc.ListProfiles(id),
	})
}

func (s *Server) handleSetAutoSwitch(w http.ResponseWriter, r *http.Request) {
	id := types.AgentRuntimeID(r.PathValue("id"))
	if !types.IsAgentRuntimeID(id) {
		writeError(w, http.StatusBadRequest, "invalid runtime id")
		return
	}
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	switched, err := s.svc.SetAutoSwitch(r.Context(), id, body.Enabled)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	activeID := s.svc.Profiles.ActiveProfileID(id)
	if activeID == "" {
		activeID = types.SystemDefaultProfileID
	}
	resp := map[string]any{
		"runtime":         id,
		"autoSwitch":      s.svc.Profiles.AutoSwitchEnabled(id),
		"activeProfileId": activeID,
		"profiles":        s.svc.ListProfiles(id),
	}
	if switched != nil {
		resp["switchedTo"] = switched
		if st, statusErr := s.svc.Status(r.Context(), id, true); statusErr == nil {
			resp["runtimeView"] = s.toView(st)
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleSetSmartSort(w http.ResponseWriter, r *http.Request) {
	id := types.AgentRuntimeID(r.PathValue("id"))
	if !types.IsAgentRuntimeID(id) {
		writeError(w, http.StatusBadRequest, "invalid runtime id")
		return
	}
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	switched, err := s.svc.SetSmartSort(r.Context(), id, body.Enabled)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	activeID := s.svc.Profiles.ActiveProfileID(id)
	if activeID == "" {
		activeID = types.SystemDefaultProfileID
	}
	resp := map[string]any{
		"runtime":         id,
		"smartSort":       s.svc.Profiles.SmartSortEnabled(id),
		"activeProfileId": activeID,
		"profiles":        s.svc.ListProfiles(id),
	}
	if switched != nil {
		resp["switchedTo"] = switched
		if st, statusErr := s.svc.Status(r.Context(), id, true); statusErr == nil {
			resp["runtimeView"] = s.toView(st)
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleReorderProfiles(w http.ResponseWriter, r *http.Request) {
	id := types.AgentRuntimeID(r.PathValue("id"))
	if !types.IsAgentRuntimeID(id) {
		writeError(w, http.StatusBadRequest, "invalid runtime id")
		return
	}
	var body struct {
		Order []string `json:"order"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if err := s.svc.ReorderProfiles(id, body.Order); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"runtime":  id,
		"profiles": s.svc.ListProfiles(id),
	})
}

func (s *Server) handleCaptureProfile(w http.ResponseWriter, r *http.Request) {
	id := types.AgentRuntimeID(r.PathValue("id"))
	if !types.IsAgentRuntimeID(id) {
		writeError(w, http.StatusBadRequest, "invalid runtime id")
		return
	}
	var req types.CaptureLoginProfileRequest
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	prof, created, err := s.svc.CaptureProfile(r.Context(), id, req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var view *RuntimeView
	if st, err := s.svc.Status(r.Context(), id, req.Activate); err == nil {
		v := s.toView(st)
		view = &v
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, map[string]any{
		"profile":  prof,
		"created":  created,
		"profiles": s.svc.ListProfiles(id),
		"runtime":  view,
	})
}

func (s *Server) handleCreateProfile(w http.ResponseWriter, r *http.Request) {
	id := types.AgentRuntimeID(r.PathValue("id"))
	if !types.IsAgentRuntimeID(id) {
		writeError(w, http.StatusBadRequest, "invalid runtime id")
		return
	}
	var req types.CreateLoginProfileRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	prof, err := s.svc.CreateProfile(r.Context(), id, req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var view *RuntimeView
	if req.Activate {
		if st, err := s.svc.Status(r.Context(), id, true); err == nil {
			v := s.toView(st)
			view = &v
		}
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"profile":  prof,
		"profiles": s.svc.ListProfiles(id),
		"runtime":  view,
	})
}

func (s *Server) handleUpdateProfile(w http.ResponseWriter, r *http.Request) {
	id := types.AgentRuntimeID(r.PathValue("id"))
	profileID := r.PathValue("profileId")
	if !types.IsAgentRuntimeID(id) || profileID == "" {
		writeError(w, http.StatusBadRequest, "invalid runtime or profile id")
		return
	}
	var req types.UpdateLoginProfileRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	prof, err := s.svc.UpdateProfile(id, profileID, req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var view *RuntimeView
	if st, err := s.svc.Status(r.Context(), id, false); err == nil {
		v := s.toView(st)
		view = &v
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"profile":     prof,
		"systemLabel": s.svc.Profiles.SystemLabel(id),
		"profiles":    s.svc.ListProfiles(id),
		"runtime":     view,
	})
}

func (s *Server) handleDeleteProfile(w http.ResponseWriter, r *http.Request) {
	id := types.AgentRuntimeID(r.PathValue("id"))
	profileID := r.PathValue("profileId")
	if !types.IsAgentRuntimeID(id) || profileID == "" {
		writeError(w, http.StatusBadRequest, "invalid runtime or profile id")
		return
	}
	st, err := s.svc.DeleteProfile(r.Context(), id, profileID)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"removed":  profileID,
		"profiles": s.svc.ListProfiles(id),
		"runtime":  s.toView(st),
	})
}

func (s *Server) handleSwitchProfile(w http.ResponseWriter, r *http.Request) {
	id := types.AgentRuntimeID(r.PathValue("id"))
	profileID := r.PathValue("profileId")
	if !types.IsAgentRuntimeID(id) || profileID == "" {
		writeError(w, http.StatusBadRequest, "invalid runtime or profile id")
		return
	}
	st, err := s.svc.SwitchProfile(r.Context(), id, profileID)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	activeID := st.ActiveProfileID
	if activeID == "" {
		activeID = types.SystemDefaultProfileID
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"activeProfileId": activeID,
		"profiles":        s.svc.ListProfiles(id),
		"runtime":         s.toView(st),
	})
}

func (s *Server) handleLogoutProfile(w http.ResponseWriter, r *http.Request) {
	id := types.AgentRuntimeID(r.PathValue("id"))
	profileID := r.PathValue("profileId")
	if !types.IsAgentRuntimeID(id) || profileID == "" {
		writeError(w, http.StatusBadRequest, "invalid runtime or profile id")
		return
	}
	st, err := s.svc.LogoutProfile(r.Context(), id, profileID)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"loggedOut": profileID,
		"profiles":  s.svc.ListProfiles(id),
		"runtime":   s.toView(st),
	})
}

func (s *Server) resolvedLocalAddr(r *http.Request) string {
	if addr := strings.TrimSpace(s.opts.LocalAddr); addr != "" {
		return addr
	}
	if r != nil && isLocalDirectRequest(r) && strings.TrimSpace(r.Host) != "" {
		return "http://" + r.Host
	}
	return "http://127.0.0.1:4317"
}

func (s *Server) handleGetTunnel(w http.ResponseWriter, r *http.Request) {
	localAddr := s.resolvedLocalAddr(r)
	st, err := tunnel.Status(r.Context(), localAddr)
	s.mu.Lock()
	savedSvc := strings.TrimSpace(s.prefs.TailscaleService)
	s.mu.Unlock()

	svc := st.Service
	if svc == "" {
		svc = savedSvc
	}
	remoteURL := st.URL
	if st.Running && s.opts.AuthToken != "" && strings.HasPrefix(remoteURL, "http") {
		remoteURL += "/?token=" + s.opts.AuthToken
	}

	s.tunnelMu.Lock()
	if st.Running {
		s.tunnelURL = remoteURL
	} else {
		s.tunnelURL = ""
	}
	s.tunnelMu.Unlock()

	resp := map[string]any{
		"provider":  "tailscale",
		"installed": st.Installed,
		"running":   st.Running,
		"url":       remoteURL,
		"service":   svc,
	}
	if err != nil && !st.Installed {
		resp["error"] = err.Error()
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleToggleTunnel(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled *bool   `json:"enabled"`
		Service *string `json:"service,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	if body.Service != nil {
		normalized := tunnel.NormalizeServiceName(*body.Service)
		s.mu.Lock()
		s.prefs.TailscaleService = normalized
		s.savePrefsLocked()
		s.mu.Unlock()
		if body.Enabled == nil {
			s.handleGetTunnel(w, r)
			return
		}
	}

	localAddr := s.resolvedLocalAddr(r)
	s.mu.Lock()
	savedSvc := strings.TrimSpace(s.prefs.TailscaleService)
	s.mu.Unlock()

	enabled := body.Enabled != nil && *body.Enabled
	if !enabled {
		s.tunnelMu.Lock()
		tun := s.activeTunnel
		s.activeTunnel = nil
		s.tunnelURL = ""
		s.tunnelMu.Unlock()
		if tun != nil {
			tun.Stop()
		}
		if err := tunnel.Stop(r.Context(), localAddr, savedSvc); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"provider":  "tailscale",
			"installed": true,
			"running":   false,
			"url":       "",
			"service":   savedSvc,
		})
		return
	}

	tun, err := tunnel.Start(r.Context(), localAddr, savedSvc)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	remoteURL := tun.URL()
	if s.opts.AuthToken != "" && strings.HasPrefix(remoteURL, "http") {
		remoteURL += "/?token=" + s.opts.AuthToken
	}

	s.tunnelMu.Lock()
	s.activeTunnel = tun
	s.tunnelURL = remoteURL
	s.tunnelMu.Unlock()

	activeSvc := tun.Service()
	if activeSvc != "" {
		s.mu.Lock()
		if s.prefs.TailscaleService == "" {
			s.prefs.TailscaleService = activeSvc
			s.savePrefsLocked()
		}
		s.mu.Unlock()
	} else {
		activeSvc = savedSvc
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"provider":  "tailscale",
		"installed": true,
		"running":   true,
		"url":       remoteURL,
		"service":   activeSvc,
	})
}

const githubReleaseLatestAPI = "https://api.github.com/repos/duinch-ai/agent-runtime/releases/latest"

type ghReleaseAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

type ghReleaseInfo struct {
	TagName string           `json:"tag_name"`
	HTMLURL string           `json:"html_url"`
	Assets  []ghReleaseAsset `json:"assets"`
}

func (s *Server) fetchLatestRelease(ctx context.Context) (ghReleaseInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, githubReleaseLatestAPI, nil)
	if err != nil {
		return ghReleaseInfo{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "agent-runtime-manager")
	client := &http.Client{Timeout: 12 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return ghReleaseInfo{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ghReleaseInfo{}, fmt.Errorf("github release check failed: HTTP %d", resp.StatusCode)
	}
	var rel ghReleaseInfo
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return ghReleaseInfo{}, err
	}
	return rel, nil
}

func selectReleaseAsset(rel ghReleaseInfo, appID string) (ghReleaseAsset, bool) {
	ver := strings.TrimPrefix(rel.TagName, "v")
	isTray := strings.Contains(appID, "tray")
	if exe, err := os.Executable(); err == nil && strings.Contains(strings.ToLower(filepath.Base(exe)), "tray") {
		isTray = true
	}

	var wantNames []string
	if isTray {
		switch runtime.GOOS {
		case "darwin":
			wantNames = []string{
				fmt.Sprintf("Agent-Runtime-%s-macos-%s.dmg", ver, runtime.GOARCH),
				fmt.Sprintf("Agent-Runtime-%s-macos-universal.dmg", ver),
				fmt.Sprintf("Agent-Runtime-Manager-%s-macos-%s.dmg", ver, runtime.GOARCH),
				fmt.Sprintf("Agent-Runtime-Manager-%s-macos-universal.dmg", ver),
			}
		case "windows":
			wantNames = []string{
				fmt.Sprintf("Agent-Runtime-%s-windows-%s.exe", ver, runtime.GOARCH),
				fmt.Sprintf("Agent-Runtime-Tray-%s-windows-%s.exe", ver, runtime.GOARCH),
			}
		default:
			wantNames = []string{
				fmt.Sprintf("Agent-Runtime-%s-%s-%s.tar.gz", ver, runtime.GOOS, runtime.GOARCH),
				fmt.Sprintf("Agent-Runtime-Tray-%s-%s-%s.tar.gz", ver, runtime.GOOS, runtime.GOARCH),
			}
		}
	} else {
		if runtime.GOOS == "windows" {
			wantNames = []string{fmt.Sprintf("agent-runtime-headless-%s-windows-%s.zip", ver, runtime.GOARCH)}
		} else {
			wantNames = []string{fmt.Sprintf("agent-runtime-headless-%s-%s-%s.tar.gz", ver, runtime.GOOS, runtime.GOARCH)}
		}
	}
	for _, want := range wantNames {
		for _, a := range rel.Assets {
			if a.Name == want {
				return a, true
			}
		}
	}
	return ghReleaseAsset{}, false
}

func (s *Server) handleCheckAppUpdate(w http.ResponseWriter, r *http.Request) {
	rel, err := s.fetchLatestRelease(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	cur := strings.TrimPrefix(strings.TrimSpace(s.svc.Host.AppVersion), "v")
	latest := strings.TrimPrefix(strings.TrimSpace(rel.TagName), "v")
	updateAvail := latest != "" && (cur == "" || discovery.CompareVersions(cur, latest) < 0)
	asset, _ := selectReleaseAsset(rel, s.svc.Host.AppID)
	writeJSON(w, http.StatusOK, map[string]any{
		"currentVersion":  cur,
		"latestVersion":   latest,
		"updateAvailable": updateAvail,
		"releaseUrl":      rel.HTMLURL,
		"assetName":       asset.Name,
		"assetUrl":        asset.BrowserDownloadURL,
	})
}

func (s *Server) handleApplyAppUpdate(w http.ResponseWriter, r *http.Request) {
	rel, err := s.fetchLatestRelease(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	asset, ok := selectReleaseAsset(rel, s.svc.Host.AppID)
	if !ok || asset.BrowserDownloadURL == "" {
		writeError(w, http.StatusNotFound, "no matching release asset found for this platform")
		return
	}

	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, asset.BrowserDownloadURL, nil)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	req.Header.Set("User-Agent", "agent-runtime-manager")
	client := &http.Client{Timeout: 120 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		writeError(w, http.StatusBadGateway, fmt.Sprintf("download failed: HTTP %d", resp.StatusCode))
		return
	}

	// For macOS .dmg, save to ~/Downloads and open it for the user.
	if strings.HasSuffix(asset.Name, ".dmg") {
		home, _ := os.UserHomeDir()
		dlPath := filepath.Join(home, "Downloads", asset.Name)
		out, err := os.Create(dlPath)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if _, err := io.Copy(out, resp.Body); err != nil {
			out.Close()
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		out.Close()
		_ = exec.Command("open", dlPath).Start()
		writeJSON(w, http.StatusOK, map[string]any{
			"updated":        false,
			"downloadedPath": dlPath,
			"latestVersion":  strings.TrimPrefix(rel.TagName, "v"),
			"message":        fmt.Sprintf("Downloaded %s to Downloads", asset.Name),
		})
		return
	}

	tmpDir, err := os.MkdirTemp("", "agent-runtime-update-*")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer os.RemoveAll(tmpDir)

	archivePath := filepath.Join(tmpDir, asset.Name)
	f, err := os.Create(archivePath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if _, err := io.Copy(f, resp.Body); err != nil {
		f.Close()
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	f.Close()

	var newBinPath string
	switch {
	case strings.HasSuffix(asset.Name, ".tar.gz"):
		newBinPath, err = extractFirstTarGzBinary(archivePath, tmpDir)
	case strings.HasSuffix(asset.Name, ".zip"):
		newBinPath, err = extractFirstZipBinary(archivePath, tmpDir)
	default:
		newBinPath = archivePath
	}
	if err != nil || newBinPath == "" {
		msg := "failed to extract binary"
		if err != nil {
			msg = err.Error()
		}
		writeError(w, http.StatusInternalServerError, msg)
		return
	}
	_ = os.Chmod(newBinPath, 0o755)

	exePath, err := os.Executable()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// If running via `go run` temporary build binary, install to ~/.local/bin instead of replacing temp cache.
	targetPath := exePath
	if strings.Contains(exePath, "go-build") {
		home, _ := os.UserHomeDir()
		targetDir := filepath.Join(home, ".local", "bin")
		_ = os.MkdirAll(targetDir, 0o755)
		targetPath = filepath.Join(targetDir, filepath.Base(newBinPath))
	} else if runtime.GOOS == "windows" {
		_ = os.Remove(targetPath + ".old")
		_ = os.Rename(targetPath, targetPath+".old")
	}

	if err := copyFileAtomic(newBinPath, targetPath); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"updated":       true,
		"installedPath": targetPath,
		"latestVersion": strings.TrimPrefix(rel.TagName, "v"),
		"message":       fmt.Sprintf("Updated to v%s (%s)", strings.TrimPrefix(rel.TagName, "v"), targetPath),
	})
}

func extractFirstTarGzBinary(archivePath, dstDir string) (string, error) {
	f, err := os.Open(archivePath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return "", err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		base := filepath.Base(hdr.Name)
		if strings.HasPrefix(base, "agent-runtime-") && !strings.HasSuffix(base, ".desktop") {
			outPath := filepath.Join(dstDir, base)
			out, err := os.Create(outPath)
			if err != nil {
				return "", err
			}
			_, cerr := io.Copy(out, tr)
			out.Close()
			if cerr != nil {
				return "", cerr
			}
			return outPath, nil
		}
	}
	return "", fmt.Errorf("binary not found in %s", filepath.Base(archivePath))
}

func extractFirstZipBinary(archivePath, dstDir string) (string, error) {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return "", err
	}
	defer zr.Close()
	for _, zf := range zr.File {
		base := filepath.Base(zf.Name)
		if strings.HasPrefix(base, "agent-runtime-") && strings.HasSuffix(base, ".exe") {
			rc, err := zf.Open()
			if err != nil {
				return "", err
			}
			outPath := filepath.Join(dstDir, base)
			out, err := os.Create(outPath)
			if err != nil {
				rc.Close()
				return "", err
			}
			_, cerr := io.Copy(out, rc)
			out.Close()
			rc.Close()
			if cerr != nil {
				return "", cerr
			}
			return outPath, nil
		}
	}
	return "", fmt.Errorf("binary not found in %s", filepath.Base(archivePath))
}

func copyFileAtomic(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

func (s *Server) handleGetLoginHistory(w http.ResponseWriter, r *http.Request) {
	rtParam := strings.TrimSpace(r.URL.Query().Get("runtime"))
	var rt types.AgentRuntimeID
	if rtParam != "" {
		rt = types.AgentRuntimeID(rtParam)
		if !types.IsAgentRuntimeID(rt) {
			writeError(w, http.StatusBadRequest, "invalid runtime id")
			return
		}
	}
	limit := 50
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		if n, err := strconv.Atoi(rawLimit); err == nil && n > 0 {
			limit = n
		}
	}
	history := s.svc.LoginHistory(rt, limit)
	if history == nil {
		history = []types.AgentLoginHistoryEntry{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"history": history,
	})
}

func (s *Server) handleClearLoginHistory(w http.ResponseWriter, r *http.Request) {
	rtParam := strings.TrimSpace(r.URL.Query().Get("runtime"))
	var rt types.AgentRuntimeID
	if rtParam != "" {
		rt = types.AgentRuntimeID(rtParam)
		if !types.IsAgentRuntimeID(rt) {
			writeError(w, http.StatusBadRequest, "invalid runtime id")
			return
		}
	}
	if err := s.svc.ClearLoginHistory(rt); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"cleared": true})
}

var loginURLRe = regexp.MustCompile(`https?://[^\s"'<>]+`)

func (s *Server) handleLoginRuntime(w http.ResponseWriter, r *http.Request) {
	id := types.AgentRuntimeID(r.PathValue("id"))
	if !types.IsAgentRuntimeID(id) {
		writeError(w, http.StatusBadRequest, "invalid runtime id")
		return
	}
	var body struct {
		ProfileID string `json:"profileId"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	def, ok := discovery.FindAgentRuntimeDefinition(id)
	if !ok || strings.TrimSpace(def.LoginCommand) == "" {
		writeError(w, http.StatusBadRequest, "no login command configured for this runtime")
		return
	}
	bin, err := discovery.ResolveBinary(id, s.svc.Settings.Get(id).BinaryPath, false)
	if err != nil || bin == nil {
		writeError(w, http.StatusBadRequest, def.Name+" CLI is not installed")
		return
	}

	targetProfileID := strings.TrimSpace(body.ProfileID)
	if targetProfileID == "" {
		targetProfileID = s.svc.Profiles.ActiveProfileID(id)
	}
	profileName := "System Default"
	if targetProfileID != "" && targetProfileID != types.SystemDefaultProfileID {
		prof, exists := s.svc.Profiles.Get(id, targetProfileID)
		if !exists {
			writeError(w, http.StatusBadRequest, "profile not found: "+targetProfileID)
			return
		}
		profileName = discovery.ProfileDisplayName(prof)
	} else {
		targetProfileID = types.SystemDefaultProfileID
	}

	preparedLogin := false
	finalizedLogin := false
	if targetProfileID != "" && targetProfileID != types.SystemDefaultProfileID {
		if err := s.svc.PrepareProfileLogin(id, targetProfileID); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		preparedLogin = true
		defer func() {
			if preparedLogin && !finalizedLogin {
				s.svc.FinalizeProfileLogin(id, targetProfileID, false)
			}
		}()
	}
	envMap, err := s.svc.BuildProfileEnv(id, bin.Path, targetProfileID)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	cmdArgs := strings.Fields(def.LoginCommand)
	if len(cmdArgs) == 0 {
		writeError(w, http.StatusBadRequest, "empty login command")
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	var sseMu sync.Mutex
	sendSSE := func(event string, data any) {
		raw, err := json.Marshal(data)
		if err != nil {
			return
		}
		sseMu.Lock()
		defer sseMu.Unlock()
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, raw)
		flusher.Flush()
	}

	_ = s.svc.Profiles.RecordEvent(types.AgentLoginHistoryEntry{
		Runtime:     id,
		ProfileID:   targetProfileID,
		ProfileName: profileName,
		Event:       types.LoginEventLoginAttempt,
		Note:        def.LoginCommand,
	})

	displayCmd := s.svc.ProfileLoginCommand(id, targetProfileID)
	sendSSE("log", map[string]string{"line": "$ " + displayCmd})

	cmd := exec.CommandContext(r.Context(), bin.Path, cmdArgs[1:]...)
	envSlice := make([]string, 0, len(envMap))
	for k, v := range envMap {
		envSlice = append(envSlice, k+"="+v)
	}
	cmd.Env = envSlice

	stdin, err := cmd.StdinPipe()
	if err != nil {
		sendSSE("error", map[string]string{"message": err.Error()})
		return
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		sendSSE("error", map[string]string{"message": err.Error()})
		return
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		sendSSE("error", map[string]string{"message": err.Error()})
		return
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		sendSSE("error", map[string]string{"message": err.Error()})
		return
	}

	var idBytes [8]byte
	_, _ = rand.Read(idBytes[:])
	loginID := hex.EncodeToString(idBytes[:])

	s.loginMu.Lock()
	s.loginInputs[loginID] = stdin
	s.loginMu.Unlock()
	defer func() {
		s.loginMu.Lock()
		delete(s.loginInputs, loginID)
		s.loginMu.Unlock()
		_ = stdin.Close()
	}()

	sendSSE("started", map[string]string{"loginId": loginID})

	var wg sync.WaitGroup
	streamPipe := func(rd io.Reader) {
		defer wg.Done()
		buf := make([]byte, 4096)
		for {
			n, rerr := rd.Read(buf)
			if n > 0 {
				chunk := ansiEscapeRe.ReplaceAllString(string(buf[:n]), "")
				chunk = strings.ReplaceAll(chunk, "\r\n", "\n")
				chunk = strings.ReplaceAll(chunk, "\r", "\n")
				sendSSE("chunk", map[string]string{"text": chunk})
				if u := loginURLRe.FindString(chunk); u != "" {
					sendSSE("url", map[string]string{"url": u})
				}
			}
			if rerr != nil {
				return
			}
		}
	}
	wg.Add(2)
	go streamPipe(stdout)
	go streamPipe(stderr)
	wg.Wait()

	waitErr := cmd.Wait()
	if preparedLogin {
		finalizedLogin = true
		s.svc.FinalizeProfileLogin(id, targetProfileID, waitErr == nil)
	}

	// Recheck auth for the targeted profile
	activeID := s.svc.Profiles.ActiveProfileID(id)
	if activeID == "" {
		activeID = types.SystemDefaultProfileID
	}
	var view *RuntimeView
	if targetProfileID == activeID {
		if st, statusErr := s.svc.Status(context.Background(), id, true); statusErr == nil {
			v := s.toView(st)
			view = &v
		}
	} else {
		if prof, ok := s.svc.Profiles.Get(id, targetProfileID); !(id == types.RuntimeAntigravity && ok && prof.HasSnapshot) {
			probeCtx, cancel := context.WithTimeout(context.Background(), discovery.ProbeTimeout)
			auth := discovery.ProbeAuth(probeCtx, bin.Path, id, envMap)
			cancel()
			s.svc.Profiles.SyncAuth(id, targetProfileID, auth)
		}
		if st, statusErr := s.svc.Status(context.Background(), id, false); statusErr == nil {
			v := s.toView(st)
			view = &v
		}
	}

	payload := map[string]any{
		"ok":       waitErr == nil,
		"runtime":  view,
		"profiles": s.svc.ListProfiles(id),
	}
	if waitErr != nil {
		payload["error"] = waitErr.Error()
	}
	sendSSE("done", payload)
}

func isLocalCallbackURL(raw string) (*url.URL, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u == nil {
		return nil, false
	}
	if !strings.EqualFold(u.Scheme, "http") {
		return nil, false
	}
	host := strings.ToLower(u.Hostname())
	if host != "localhost" && host != "127.0.0.1" {
		return nil, false
	}
	if u.Port() == "" {
		return nil, false
	}
	if p, err := strconv.Atoi(u.Port()); err != nil || p < 1 || p > 65535 {
		return nil, false
	}
	return u, true
}

func (s *Server) handleLoginInput(w http.ResponseWriter, r *http.Request) {
	loginID := r.PathValue("loginId")
	if loginID == "" {
		writeError(w, http.StatusBadRequest, "missing login id")
		return
	}
	var body struct {
		Input string `json:"input"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	s.loginMu.Lock()
	stdin, ok := s.loginInputs[loginID]
	s.loginMu.Unlock()
	if !ok {
		writeError(w, http.StatusNotFound, "login session is no longer active")
		return
	}

	// If the user pasted a localhost OAuth callback URL (e.g. from a remote phone browser),
	// relay the HTTP GET directly to the CLI's loopback callback listener on this machine first.
	if cbURL, isCB := isLocalCallbackURL(body.Input); isCB {
		client := &http.Client{
			Timeout: 8 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
		req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, cbURL.String(), nil)
		if err == nil {
			if resp, reqErr := client.Do(req); reqErr == nil {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
				_ = resp.Body.Close()
				writeJSON(w, http.StatusOK, map[string]any{"sent": true, "relayed": true})
				return
			}
		}
	}

	text := body.Input
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	if _, err := io.WriteString(stdin, text); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sent": true})
}

func isLoopbackRemote(remoteAddr string) bool {
	host := remoteAddr
	if h, _, err := net.SplitHostPort(remoteAddr); err == nil {
		host = h
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

func (s *Server) handleLoginClipboard(w http.ResponseWriter, r *http.Request) {
	if !isLoopbackRemote(r.RemoteAddr) || r.Header.Get("X-Forwarded-For") != "" {
		writeError(w, http.StatusForbidden, "clipboard read is only allowed on localhost")
		return
	}
	loginID := r.PathValue("loginId")
	if loginID == "" {
		writeError(w, http.StatusBadRequest, "missing login id")
		return
	}
	s.loginMu.Lock()
	_, ok := s.loginInputs[loginID]
	s.loginMu.Unlock()
	if !ok {
		writeError(w, http.StatusNotFound, "login session is no longer active")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 1500*time.Millisecond)
	defer cancel()

	var out []byte
	var err error
	switch runtime.GOOS {
	case "darwin":
		out, err = exec.CommandContext(ctx, "pbpaste").Output()
	case "linux":
		if out, err = exec.CommandContext(ctx, "wl-paste", "--no-newline").Output(); err != nil {
			out, err = exec.CommandContext(ctx, "xclip", "-o", "-selection", "clipboard").Output()
		}
	default:
		writeJSON(w, http.StatusOK, map[string]any{"text": ""})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"text": ""})
		return
	}
	if len(out) > 8192 {
		out = out[:8192]
	}
	writeJSON(w, http.StatusOK, map[string]any{"text": strings.TrimSpace(string(out))})
}

func launchExternalBrowser(targetURL string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", targetURL).Start()
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", targetURL).Start()
	default:
		return exec.Command("xdg-open", targetURL).Start()
	}
}

func (s *Server) handleOpenURL(w http.ResponseWriter, r *http.Request) {
	if !isLoopbackRemote(r.RemoteAddr) || r.Header.Get("X-Forwarded-For") != "" {
		writeError(w, http.StatusForbidden, "opening URLs is only allowed on localhost")
		return
	}
	var body struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	parsed, err := url.Parse(strings.TrimSpace(body.URL))
	if err != nil || parsed == nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		writeError(w, http.StatusBadRequest, "invalid http/https URL")
		return
	}
	opener := s.openURLFunc
	if opener == nil {
		opener = launchExternalBrowser
	}
	if err := opener(parsed.String()); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"opened": true})
}

var ansiEscapeRe = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)

func resolveInPath(name, pathEnv string) string {
	if filepath.IsAbs(name) {
		return name
	}
	for _, dir := range strings.Split(pathEnv, string(os.PathListSeparator)) {
		if dir == "" {
			continue
		}
		cand := filepath.Join(dir, name)
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			return cand
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	return ""
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
