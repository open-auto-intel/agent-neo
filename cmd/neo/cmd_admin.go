package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"
)

func cmdAdmin(configPath string) {
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, `usage: neo admin <subcommand>

Subcommands:
  status        All coordinators + workers, health, last heartbeat
  queue         Pending/claimed/failed work items by type
  costs         LLM spend tracking
  workers       Worker capabilities, current work, uptime
  scopes        What each coordinator is watching
  throttle      Current rate limits and headroom`)
		os.Exit(1)
	}

	sub := os.Args[2]
	switch sub {
	case "status":
		cmdAdminStatus(configPath)
	case "queue":
		cmdAdminQueue(configPath)
	case "costs":
		cmdAdminCosts(configPath)
	case "workers":
		cmdAdminWorkers(configPath)
	case "scopes":
		cmdAdminScopes(configPath)
	case "throttle":
		cmdAdminThrottle(configPath)
	default:
		fmt.Fprintf(os.Stderr, "unknown admin subcommand: %s\n", sub)
		os.Exit(1)
	}
}

func cmdAdminStatus(configPath string) {
	fmt.Printf("Agent Neo v%s — %s (Enterprise)\n\n", version, brand)
	cfg := loadConfig(configPath)
	fmt.Printf("Role:       %s\n", cfg.Agent.Name)
	fmt.Printf("Autonomy:   %d (%s)\n", cfg.Agent.AutonomyLevel, autonomyName(cfg.Agent.AutonomyLevel))
	// TODO: query shared state for coordinator + worker heartbeats
	fmt.Println("\n(full status requires enterprise MySQL — showing local config)")
}

func cmdAdminQueue(configPath string) {
	fmt.Println("Work Queue Status\n")
	// TODO: connect to queue backend, show stats
	fmt.Println("(requires enterprise queue backend — configure enterprise.queue in neo.yaml)")
}

func cmdAdminCosts(configPath string) {
	// Parse flags
	today := false
	scope := ""
	byModel := false
	month := false
	week := false

	for _, arg := range os.Args[3:] {
		switch {
		case arg == "--today":
			today = true
		case arg == "--month":
			month = true
		case arg == "--week":
			week = true
		case arg == "--by-model":
			byModel = true
		case strings.HasPrefix(arg, "--scope"):
			parts := strings.SplitN(arg, "=", 2)
			if len(parts) == 2 {
				scope = parts[1]
			}
		}
	}

	var since time.Time
	label := "all time"
	if today {
		since = time.Now().UTC().Truncate(24 * time.Hour)
		label = "today"
	} else if week {
		since = time.Now().UTC().Add(-7 * 24 * time.Hour)
		label = "last 7 days"
	} else if month {
		since = time.Now().UTC().Add(-30 * 24 * time.Hour)
		label = "last 30 days"
	}

	fmt.Printf("LLM Costs (%s)\n\n", label)

	_ = scope
	_ = since
	_ = byModel
	// TODO: query neo_costs table via budget.CostsByScope / CostsByModel
	fmt.Println("(requires enterprise MySQL — configure enterprise.database in neo.yaml)")
}

func cmdAdminWorkers(configPath string) {
	fmt.Println("Active Workers\n")
	// TODO: query worker heartbeat table
	fmt.Println("(requires enterprise MySQL)")
}

func cmdAdminScopes(configPath string) {
	cfg := loadConfig(configPath)
	fmt.Println("Coordinator Scopes\n")

	// Show this instance's scope from config
	// In enterprise, you'd query all coordinator registrations from MySQL
	fmt.Printf("  This instance: %s\n", cfg.Agent.Name)
	// TODO: print scope from enterprise config
	fmt.Println("\n(full scope view requires enterprise MySQL)")
}

func cmdAdminThrottle(configPath string) {
	fmt.Println("Throttle Status\n")
	// TODO: read from enterprise throttle state
	fmt.Println("(requires enterprise mode — configure enterprise.throttle in neo.yaml)")
}

// jsonPrint pretty-prints any value as JSON.
func jsonPrint(v interface{}) {
	data, _ := json.MarshalIndent(v, "", "  ")
	fmt.Println(string(data))
}

func init() {
	_ = context.Background // ensure import
}
