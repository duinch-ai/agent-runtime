package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"agent-runtime-go/pkg/service"
	"agent-runtime-go/pkg/types"
	"agent-runtime-go/pkg/webui"
)

func main() {
	home, _ := os.UserHomeDir()
	defaultData := filepath.Join(home, ".agent-runtime-go")

	addr := flag.String("addr", "127.0.0.1:4317", "HTTP listen address")
	dataDir := flag.String("data", defaultData, "Data directory for runtime settings and session state")
	flag.Parse()

	svc := service.NewAgentRuntimeService(types.AgentHostConfig{
		AppID:         "agent-runtime-ui",
		AppName:       "Agent Runtime Manager",
		DataDirectory: *dataDir,
	}, nil)
	if err := svc.Init(); err != nil {
		log.Fatalf("init service: %v", err)
	}

	ui := webui.NewServer(svc)
	httpServer := &http.Server{
		Addr:              *addr,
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

	fmt.Printf("Agent Runtime Manager listening on http://%s\n", *addr)
	if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("server error: %v", err)
	}
}
