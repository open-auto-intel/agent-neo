package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/open-auto-intel/agent-neo/internal/correlate"
)

func cmdGraph(configPath string) {
	fs := flag.NewFlagSet("graph", flag.ExitOnError)
	depth := fs.Int("depth", 4, "Max traversal depth")
	search := fs.String("search", "", "Search entities by name")
	entityType := fs.String("type", "", "Filter by entity type")
	stats := fs.Bool("stats", false, "Show graph statistics")
	fs.Parse(os.Args[2:])

	// Build a demo graph for now — in production this loads from Qdrant
	graph := correlate.NewKnowledgeGraph()
	loadGraphFromState(graph)

	if *stats {
		s := graph.Stats()
		fmt.Printf("Knowledge Graph\n")
		fmt.Printf("  Entities:      %d\n", s.Entities)
		fmt.Printf("  Relationships: %d\n", s.Relationships)
		if len(s.ByType) > 0 {
			fmt.Println("  By type:")
			for t, count := range s.ByType {
				fmt.Printf("    %-15s %d\n", t, count)
			}
		}
		return
	}

	if *search != "" {
		results := graph.Search(*entityType, *search)
		if len(results) == 0 {
			fmt.Printf("No entities matching %q\n", *search)
			return
		}
		for _, e := range results {
			fmt.Printf("  %s (%s)\n", e.ID, e.Type)
			if e.Team != "" {
				fmt.Printf("    team: %s\n", e.Team)
			}
			for k, v := range e.Metadata {
				fmt.Printf("    %s: %s\n", k, v)
			}
		}
		return
	}

	// Default: show tree for a specific entity
	if fs.NArg() == 0 {
		fmt.Fprintln(os.Stderr, `usage: neo graph <entity-id> [--depth N]
       neo graph --search <name>
       neo graph --stats

Entity ID format: type:name
  Examples: service:api-gateway, host:worker-1, table:postgres.users

Options:
  --depth N    Max traversal depth (default 4)
  --search X   Search entities by name
  --type X     Filter search by entity type
  --stats      Show graph statistics`)
		os.Exit(1)
	}

	entityID := fs.Arg(0)
	// Auto-prefix if no colon
	if !strings.Contains(entityID, ":") {
		entityID = "service:" + entityID
	}

	tree := graph.FormatTree(entityID, *depth)
	fmt.Print(tree)
}

// loadGraphFromState loads the knowledge graph from Qdrant or local state.
// For now this is a placeholder — in production it queries neo_infrastructure collection.
func loadGraphFromState(graph *correlate.KnowledgeGraph) {
	// TODO: query Qdrant neo_infrastructure collection
	// For now, the graph is populated by enrichers during neo serve / neo recon
}
