package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	neoapi "github.com/open-auto-intel/agent-neo/api"
	"github.com/open-auto-intel/agent-neo/internal/config"
	grafanaobs "github.com/open-auto-intel/agent-neo/internal/observer/grafana"
)

func cmdServe(configPath string) {
	cfg := loadConfig(configPath)
	observers := buildObservers(cfg)

	fmt.Printf("[neo] Agent Neo v%s — %s\n", version, brand)
	log.Printf("[neo] service mode (autonomy=%d/%s, sweep=%ds, %d observers)",
		cfg.Agent.AutonomyLevel, config.AutonomyName(cfg.Agent.AutonomyLevel),
		cfg.Agent.SweepInterval, len(observers))

	// API server (webhooks + status)
	apiSrv := neoapi.New(cfg.Agent.ListenAddr, nil)

	// Wire Grafana webhook observer
	if cfg.Grafana.URL != "" {
		grafObs := grafanaobs.New(apiSrv.AlertCh())
		observers = append(observers, grafObs)
		log.Printf("[neo] observer: grafana (webhook)")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		sig := <-sigCh
		log.Printf("[neo] received %v, shutting down...", sig)
		cancel()
	}()

	go func() {
		log.Printf("[neo] API server listening on %s", cfg.Agent.ListenAddr)
		if err := apiSrv.Serve(ctx); err != nil {
			log.Printf("WARN serve => API: %v", err)
		}
	}()

	// Main observation loop
	// TODO: wire full coordinator with T1/T2/T3 tiers, diagnosis, dedup, patterns
	ticker := time.NewTicker(time.Duration(cfg.Agent.SweepInterval) * time.Second)
	defer ticker.Stop()

	log.Printf("[neo] entering service loop")
	for {
		select {
		case <-ctx.Done():
			log.Printf("[neo] shutdown complete")
			return
		case <-ticker.C:
			runRecon(ctx, observers)
		}
	}
}
