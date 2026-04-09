package main

import (
	"context"
	"fmt"
	"time"
)

func cmdStatus(configPath string) {
	cfg := loadConfig(configPath)
	observers := buildObservers(cfg)

	fmt.Printf("Agent Neo v%s — %s\n\n", version, brand)
	fmt.Printf("Config:     %s\n", configPath)
	fmt.Printf("Autonomy:   %d (%s)\n", cfg.Agent.AutonomyLevel, autonomyName(cfg.Agent.AutonomyLevel))
	fmt.Printf("Sweep:      every %ds\n", cfg.Agent.SweepInterval)
	fmt.Printf("State:      %s\n", cfg.Providers.State)
	fmt.Println()

	// Observer health
	fmt.Printf("Observers (%d):\n", len(observers))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, obs := range observers {
		healthy := obs.Healthy(ctx)
		status := "✓"
		if !healthy {
			status = "✗"
		}
		fmt.Printf("  %s %s\n", status, obs.Name())
	}

	// TODO: query state store for open incidents, last sweep time
	fmt.Println()
	fmt.Println("Incidents:  (run 'neo serve' to enable state tracking)")
}

func autonomyName(level int) string {
	names := map[int]string{
		0: "observe", 1: "report", 2: "investigate",
		3: "propose", 4: "autonomous", 5: "deploy",
	}
	if n, ok := names[level]; ok {
		return n
	}
	return "unknown"
}
