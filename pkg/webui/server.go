package webui

import (
	"bufio"
	"context"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"agent-runtime-go/pkg/discovery"
	"agent-runtime-go/pkg/service"
	"agent-runtime-go/pkg/session"
	"agent-runtime-go/pkg/types"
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
	DefaultRuntime types.AgentRuntimeID                    `json:"defaultRuntime,omitempty"`
	Selection      *ModelSelection                         `json:"selection,omitempty"`
	RuntimeModels  map[types.AgentRuntimeID]RuntimeModelPref `json:"runtimeModels,omitempty"`
}

type RuntimeView struct {
	types.AgentRuntimeStatus
	PermissionModes       []types.AgentPermissionMode `json:"permissionModes"`
	LoginCommand          string                      `json:"loginCommand,omitempty"`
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
	// AllowedOrigins restricts CORS origins for /api/* and /sdk/*. Defaults to "*" when empty.
	AllowedOrigins []string
}

// Server exposes a self-contained HTTP API and embedded SPA for managing agent runtimes.
type Server struct {
	svc       *service.AgentRuntimeService
	opts      Options
	prefsPath string
	mu        sync.Mutex
	prefs     uiPrefs
	mux       *http.ServeMux
}

func NewServer(svc *service.AgentRuntimeService, opts ...Options) *Server {
	var o Options
	if len(opts) > 0 {
		o = opts[0]
	}
	s := &Server{
		svc:       svc,
		opts:      o,
		prefsPath: filepath.Join(svc.Host.DataDirectory, "ui-prefs.json"),
		mux:       http.NewServeMux(),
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
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		if isAPI && s.opts.AuthToken != "" {
			if !s.authorized(r) {
				writeError(w, http.StatusUnauthorized, "unauthorized")
				return
			}
		}
		s.mux.ServeHTTP(w, r)
	})
}

func (s *Server) authorized(r *http.Request) bool {
	presented := ""
	if auth := r.Header.Get("Authorization"); len(auth) > 7 && strings.EqualFold(auth[:7], "Bearer ") {
		presented = strings.TrimSpace(auth[7:])
	} else if q := r.URL.Query().Get("token"); q != "" {
		presented = q
	}
	if presented == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(s.opts.AuthToken), []byte(presented)) == 1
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
	s.mux.HandleFunc("PATCH /api/runtimes/{id}", s.handleUpdateRuntime)
	s.mux.HandleFunc("POST /api/runtimes/{id}/default", s.handleSetDefault)
	s.mux.HandleFunc("GET /api/runtimes/{id}/models", s.handleGetModels)
	s.mux.HandleFunc("GET /api/models", s.handleGetAllModels)
	s.mux.HandleFunc("GET /api/selection", s.handleGetSelection)
	s.mux.HandleFunc("PUT /api/selection", s.handlePutSelection)
	s.mux.HandleFunc("POST /api/runtimes/{id}/test", s.handleTestRuntime)
	s.mux.HandleFunc("POST /api/runtimes/{id}/install", s.handleInstallRuntime)
	s.mux.HandleFunc("POST /api/runtimes/acp", s.handleRegisterAcp)
	s.mux.HandleFunc("DELETE /api/runtimes/acp/{id}", s.handleUnregisterAcp)

	sub, err := fs.Sub(staticFiles, "static")
	if err != nil {
		panic(err)
	}
	fileServer := http.FileServer(http.FS(sub))
	s.mux.Handle("/", fileServer)
}

func (s *Server) toView(st types.AgentRuntimeStatus) RuntimeView {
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
	return RuntimeView{
		AgentRuntimeStatus:    st,
		PermissionModes:       types.AgentPermissionModes(st.ID),
		LoginCommand:          def.LoginCommand,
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
	statuses, err := s.svc.ListRuntimes(r.Context(), recheck)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	views := make([]RuntimeView, 0, len(statuses))
	for _, st := range statuses {
		views = append(views, s.toView(st))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"runtimes":  views,
		"selection": s.getSelection(),
		"host": map[string]string{
			"appName": s.svc.Host.AppName,
			"os":      runtime.GOOS,
			"arch":    runtime.GOARCH,
		},
	})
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
	st, err := s.svc.UpdateRuntime(r.Context(), id, req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.toView(st))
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
	if sel.Model == "" {
		writeError(w, http.StatusBadRequest, "model is required")
		return
	}
	s.mu.Lock()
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

	cmd := exec.CommandContext(r.Context(), exePath, cmdArgs[1:]...)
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
	cmd.Env = updatedEnv

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		sendSSE("error", map[string]string{"message": err.Error()})
		return
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		sendSSE("error", map[string]string{"message": err.Error()})
		return
	}
	if err := cmd.Start(); err != nil {
		sendSSE("error", map[string]string{"message": err.Error()})
		return
	}

	var wg sync.WaitGroup
	streamPipe := func(rd io.Reader) {
		defer wg.Done()
		reader := bufio.NewReaderSize(rd, 32*1024)
		for {
			line, rerr := reader.ReadString('\n')
			if len(line) > 0 {
				clean := ansiEscapeRe.ReplaceAllString(strings.TrimRight(line, "\r\n"), "")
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

	waitErr := cmd.Wait()
	st, statusErr := s.svc.Status(context.Background(), id, true)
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
	sendSSE("done", map[string]any{
		"ok":      true,
		"runtime": view,
	})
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
