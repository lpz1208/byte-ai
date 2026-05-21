package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/super-individual/backend/internal/config"
	"github.com/super-individual/backend/internal/orchestrator"
	"github.com/super-individual/backend/internal/server"
)

func main() {
	// 1. Load config
	cfgPath := "config.yaml"
	if len(os.Args) > 1 {
		cfgPath = os.Args[1]
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		log.Printf("[Main] config load error, falling back to defaults: %v", err)
		cfg = config.Default()
		// Apply env overrides on defaults.
		if v := os.Getenv("DOUBAO_API_KEY"); v != "" {
			cfg.Model.APIKey = v
		}
		if v := os.Getenv("DOUBAO_MODEL"); v != "" {
			cfg.Model.Model = v
		}
	}

	log.Println("[Main] config loaded")

	// 2-5. Create orchestrator with all dependencies.
	orch, _, err := orchestrator.NewOrchestratorFromConfig(cfg)
	if err != nil {
		log.Fatalf("[Main] failed to create orchestrator: %v", err)
	}
	log.Println("[Main] orchestrator created")

	// 6. Init WebSocket hub.
	hub := server.NewHub()

	// 7. Wire orchestrator events to hub.
	orch.OnEvent = func(event orchestrator.PipelineEvent) {
		hub.Send(event)
	}

	// 8. Start hub goroutine.
	go hub.Run()
	log.Println("[Main] WebSocket hub started")

	// 9. Init router.
	router := server.NewRouter(orch, hub)

	// 10. Start server in a goroutine so we can handle shutdown.
	serverErr := make(chan error, 1)
	go func() {
		serverErr <- router.Serve(cfg.Server.Addr)
	}()

	log.Printf("[Main] server starting on %s", cfg.Server.Addr)

	// 11. Handle graceful shutdown.
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	select {
	case err := <-serverErr:
		if err != nil {
			log.Fatalf("[Main] server error: %v", err)
		}
	case sig := <-quit:
		log.Printf("[Main] received signal %s, shutting down...", sig)
		_, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
	}

	log.Println("[Main] server stopped")
	fmt.Println("Goodbye!")
}
