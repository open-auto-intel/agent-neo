package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"
)

func cmdSweep(configPath string) {
	fs := flag.NewFlagSet("sweep", flag.ExitOnError)
	t2 := fs.Bool("t2", false, "Run T2 deep investigation cycle")
	t3 := fs.Bool("t3", false, "Run T3 code review + fix cycle")
	level := fs.Int("level", 0, "Override autonomy level")
	fs.Parse(os.Args[2:])

	cfg := loadConfig(configPath)
	if *level > 0 {
		cfg.Agent.AutonomyLevel = *level
	}

	observers := buildObservers(cfg)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	switch {
	case *t3:
		fmt.Printf("[neo] sweep T3 (autonomy=%d) — code review + fix\n", cfg.Agent.AutonomyLevel)
		// TODO: wire coordinator.RunSweepT3()
		fmt.Println("[neo] T3 sweep requires full coordinator — use 'neo serve' for now")
	case *t2:
		fmt.Printf("[neo] sweep T2 (autonomy=%d) — deep investigation\n", cfg.Agent.AutonomyLevel)
		// TODO: wire coordinator.RunSweepT2()
		fmt.Println("[neo] T2 sweep requires full coordinator — use 'neo serve' for now")
	default:
		fmt.Printf("[neo] sweep T1 (autonomy=%d) — observe + triage\n", cfg.Agent.AutonomyLevel)
		runRecon(ctx, observers)
	}
}
