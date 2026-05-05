package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/open-auto-intel/agent-neo/internal/correlate"
	"github.com/open-auto-intel/agent-neo/internal/gapfill"
)

func cmdGaps(configPath string) {
	fs := flag.NewFlagSet("gaps", flag.ExitOnError)
	autoFill := fs.Bool("fill", false, "Auto-create missing Grafana alerts (requires grafana token)")
	service := fs.String("service", "", "Check gaps for a specific service only")
	fs.Parse(os.Args[2:])

	cfg := loadConfig(configPath)
	_ = cfg

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	// Build knowledge graph from current state
	// In production this loads from Qdrant; for now it's populated by enrichers
	graph := correlate.NewKnowledgeGraph()
	// TODO: load from Qdrant neo_infrastructure collection

	// Create detector (grafana + prometheus queriers come from skills)
	detector := gapfill.NewDetector(graph, nil, nil)

	fmt.Println("[neo] scanning for observability gaps...\n")

	gaps := detector.Detect(ctx)

	// Filter by service if specified
	if *service != "" {
		var filtered []gapfill.Gap
		for _, g := range gaps {
			if g.Service == *service {
				filtered = append(filtered, g)
			}
		}
		gaps = filtered
	}

	if len(gaps) == 0 {
		fmt.Println("No observability gaps detected.")
		return
	}

	// Fill or report
	filler := gapfill.NewFiller(nil, *autoFill) // TODO: wire grafana skill
	report := filler.Fill(ctx, gaps)
	fmt.Print(report.Format())
}
