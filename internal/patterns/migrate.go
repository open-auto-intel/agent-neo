// Package patterns — migration from hardcoded conditions to NEO.md patterns.
// Run once via MigrateKnownConditions(), then the pattern library takes over.
//
// This file ships with generic infrastructure patterns only.
// Domain-specific patterns are learned over time via the self-learning loop.
package patterns

import (
	"encoding/json"
	"log"
	"strings"
	"time"

	"github.com/open-auto-intel/agent-neo/internal/diagnosis/neomd"
)

// MigrateKnownConditions generates initial pattern entries for each service NEO.md.
// Only writes patterns to NEO.md files that don't already have a ## Patterns section.
func MigrateKnownConditions(neoMDs []*neomd.NeoMD) {
	today := time.Now().UTC().Format("2006-01-02")

	// Generic infrastructure patterns that apply to any environment
	servicePatterns := map[string][]Pattern{
		"agent-neo": {
			{Signal: "DatasourceError", Observer: "grafana",
				Action: "suppress", Reason: "Grafana datasource query error — alert misconfiguration, not a real incident",
				LearnedFrom: "bootstrap", Added: today},
			{Signal: "DatasourceNoData", Observer: "grafana",
				Action: "suppress", Reason: "Grafana datasource no data — alert misconfiguration",
				LearnedFrom: "bootstrap", Added: today},
			{Signal: "memory_pressure", Observer: "prometheus", Service: "infrastructure",
				Action: "annotate", SeverityCap: "P4",
				Context:     "Check ssh-exec host=<host> op=memory and op=top-processes. Determine if OOM or expected load.",
				LearnedFrom: "bootstrap", Added: today},
		},
	}

	for service, patterns := range servicePatterns {
		var target *neomd.NeoMD
		for _, neo := range neoMDs {
			if neo.Service == service {
				target = neo
				break
			}
		}
		if target == nil {
			log.Printf("WARN patterns => migrate: no NEO.md for %s, skipping %d patterns", service, len(patterns))
			continue
		}

		existing, _ := parsePatterns(target.Raw)
		existingSet := make(map[string]bool)
		for _, ep := range existing {
			existingSet[ep.Signal+"|"+ep.Observer] = true
		}

		added := 0
		for _, p := range patterns {
			key := p.Signal + "|" + p.Observer
			if !existingSet[key] {
				existing = append(existing, p)
				added++
			}
		}

		if added == 0 && len(existing) > 0 {
			log.Printf("[neo] patterns: %s already up to date (%d patterns)", service, len(existing))
			continue
		}

		data, _ := json.MarshalIndent(existing, "", "  ")
		content := "```json\n" + string(data) + "\n```"

		if idx := strings.Index(target.Raw, "## Patterns"); idx >= 0 {
			rest := target.Raw[idx:]
			nextH2 := strings.Index(rest[1:], "\n## ")
			if nextH2 >= 0 {
				target.Raw = target.Raw[:idx] + target.Raw[idx+1+nextH2:]
			} else {
				target.Raw = target.Raw[:idx]
			}
		}

		if err := target.Update("Patterns", content); err != nil {
			log.Printf("WARN patterns => migrate %s: %v", service, err)
			continue
		}
		log.Printf("[neo] patterns: migrated %d new patterns to %s/NEO.md (%d total)", added, service, len(existing))
	}
}

func float64Ptr(v float64) *float64 { return &v }
