// Package ui provides the embeddable Web UI and HTTP API handler for agent-runtime-go.
// Host applications can import both "github.com/duinch-ai/agent-runtime/core" and "github.com/duinch-ai/agent-runtime/ui"
// to mount the management dashboard and Web Components SDK into their own HTTP server.
package ui

import (
	"net/http"

	"github.com/duinch-ai/agent-runtime/core"
	"github.com/duinch-ai/agent-runtime/pkg/webui"
)

// Server wraps the embedded Web UI and REST/SSE API.
type Server = webui.Server

// Options configures CORS, Bearer/query-token authentication, and host app scoping.
type Options = webui.Options

// New creates a new Web UI server backed by svc.
func New(svc *core.Service, opts ...Options) *Server {
	return webui.NewServer(svc, opts...)
}

// Handler creates a Server and returns its http.Handler directly for mounting in an existing router.
func Handler(svc *core.Service, opts ...Options) http.Handler {
	return webui.NewServer(svc, opts...).Handler()
}
