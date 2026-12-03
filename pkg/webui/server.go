package webui

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"agent-runtime-go/pkg/discovery"
	"agent-runtime-go/pkg/service"
	"agent-runtime-go/pkg/session"
	"agent-runtime-go/pkg/types"
)

//go:embed static/*
var staticFiles embed.FS

type uiPrefs struct {
	DefaultRuntime types.AgentRuntimeID `json:"defaultRuntime,omitempty"`
}

type RuntimeView struct {
	types.AgentRuntimeStatus
	PermissionModes []types.AgentPermissionMode `json:"permissionModes"`
	LoginCommand    string                      `json:"loginCommand,omitempty"`
	InstallURL      string                      `json:"installUrl,omitempty"`
	UpdateAvailable bool                        `json:"updateAvailable"`
	IsDefault       bool                        `json:"isDefault"`
	IsPlugin        bool                        `json:"isPlugin"`
}

// Server exposes a self-contained HTTP API and embedded SPA for managing agent runtimes.
type Server struct {
	svc       *service.AgentRuntimeService
	prefsPath string
	mu        sync.Mutex
	prefs     uiPrefs
	mux       *http.ServeMux
}

func NewServer(svc *service.AgentRuntimeService) *Server {
	s := &Server{
		svc:       svc,
		prefsPath: filepath.Join(svc.Host.DataDirectory, "ui-prefs.json"),
		mux:       http.NewServeMux(),
	}
	s.loadPrefs()
	s.routes()
	return s
}

func (s *Server) Handler() http.Handler {
	return s.mux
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

func (s *Server) routes() {
	s.mux.HandleFunc("GET /api/runtimes", s.handleListRuntimes)
	s.mux.HandleFunc("PATCH /api/runtimes/{id}", s.handleUpdateRuntime)
	s.mux.HandleFunc("POST /api/runtimes/{id}/default", s.handleSetDefault)
	s.mux.HandleFunc("GET /api/runtimes/{id}/models", s.handleGetModels)
	s.mux.HandleFunc("POST /api/runtimes/{id}/test", s.handleTestRuntime)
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
	return RuntimeView{
		AgentRuntimeStatus: st,
		PermissionModes:    types.AgentPermissionModes(st.ID),
		LoginCommand:       def.LoginCommand,
		InstallURL:         def.InstallURL,
		UpdateAvailable:    updateAvail,
		IsDefault:          st.ID == s.getDefaultRuntime(),
		IsPlugin:           types.IsPluginAgentRuntimeID(st.ID),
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
		"runtimes": views,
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
	writeJSON(w, http.StatusOK, map[string]any{"models": models})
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

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
