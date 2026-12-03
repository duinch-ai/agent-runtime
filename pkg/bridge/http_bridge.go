package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
)

type BridgeResponse struct {
	Status int
	Body   any
}

type BridgeRequestHandler func(ctx context.Context, authorization string, body any) (BridgeResponse, error)

// LoopbackMcpBridgeServer is a zero-dependency loopback HTTP server for MCP tool bridging.
type LoopbackMcpBridgeServer struct {
	BaseURL     string
	EndpointURL string
	server      *http.Server
}

func CreateLoopbackMcpBridge(handler BridgeRequestHandler, endpointPath string) (*LoopbackMcpBridgeServer, error) {
	if endpointPath == "" {
		endpointPath = "/mcp"
	}
	mux := http.NewServeMux()
	mux.HandleFunc(endpointPath, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != endpointPath {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "Failed to read body"})
			return
		}
		var parsed any
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &parsed); err != nil {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "Invalid JSON body"})
				return
			}
		}
		ans, err := handler(r.Context(), r.Header.Get("Authorization"), parsed)
		if err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
			return
		}
		if ans.Body == nil {
			w.WriteHeader(ans.Status)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(ans.Status)
		_ = json.NewEncoder(w).Encode(ans.Body)
	})

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()

	addr := ln.Addr().(*net.TCPAddr)
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", addr.Port)
	return &LoopbackMcpBridgeServer{
		BaseURL:     baseURL,
		EndpointURL: baseURL + endpointPath,
		server:      srv,
	}, nil
}

func (s *LoopbackMcpBridgeServer) Close(ctx context.Context) error {
	if s == nil || s.server == nil {
		return nil
	}
	return s.server.Shutdown(ctx)
}
