package correlate

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/open-auto-intel/agent-neo/internal/observer"
)

// DependencyCorrelator walks the dependency graph to predict cascading failures.
type DependencyCorrelator struct {
	Graph    *DependencyGraph
	MaxDepth int
}

func NewDependencyCorrelator(graph *DependencyGraph, maxDepth int) *DependencyCorrelator {
	return &DependencyCorrelator{Graph: graph, MaxDepth: maxDepth}
}

func (c *DependencyCorrelator) Name() string { return "dependency" }

func (c *DependencyCorrelator) Correlate(_ context.Context, signals []observer.Signal, state *EngineState) ([]Correlation, error) {
	if c.Graph.Size() == 0 {
		return nil, nil
	}

	var correlations []Correlation

	for _, sig := range signals {
		if sig.Severity != observer.SeverityCritical && sig.Severity != observer.SeverityWarn {
			continue
		}

		// Find the entity for this signal's service
		entityID := "service:" + sig.Service
		node := c.Graph.Get(entityID)
		if node == nil {
			// Try host
			if host := sig.Labels["instance"]; host != "" {
				entityID = "host:" + host
				node = c.Graph.Get(entityID)
			}
		}
		if node == nil {
			continue
		}

		// Walk UP: what will be affected if this entity fails?
		impacted := c.Graph.Impact(entityID, c.MaxDepth)
		if len(impacted) > 0 {
			var impactedNames []string
			for _, n := range impacted {
				impactedNames = append(impactedNames, n.Entity.Name)
			}

			confidence := 0.6
			if sig.Severity == observer.SeverityCritical {
				confidence = 0.8
			}
			if len(impacted) > 3 {
				confidence = 0.9 // wide impact = high confidence this matters
			}

			correlations = append(correlations, Correlation{
				Type:       "dependency",
				Confidence: confidence,
				Signals:    []observer.Signal{sig},
				RootCause:  fmt.Sprintf("%s is degraded — %d dependent services at risk: %s", sig.Service, len(impacted), strings.Join(impactedNames, ", ")),
				Prediction: fmt.Sprintf("Expect failures in: %s", strings.Join(impactedNames, ", ")),
				Evidence: []Evidence{
					{Source: "dependency-graph", Detail: fmt.Sprintf("%s → %s (depth %d)", sig.Service, strings.Join(impactedNames, " → "), len(impacted))},
				},
				SuggestedAction: fmt.Sprintf("Fix %s before cascading failure. Alert teams owning: %s", sig.Service, strings.Join(impactedNames, ", ")),
				CreatedAt:       time.Now(),
			})
		}

		// Walk DOWN: is this service failing because something it depends on is broken?
		roots := c.Graph.RootCause(entityID, c.MaxDepth)
		for _, root := range roots {
			// Check if we have a signal for the root cause too
			for _, otherSig := range state.RecentSignals {
				if otherSig.Service == root.Entity.Name &&
					(otherSig.Severity == observer.SeverityCritical || otherSig.Severity == observer.SeverityWarn) {

					correlations = append(correlations, Correlation{
						Type:       "dependency",
						Confidence: 0.85,
						Signals:    []observer.Signal{sig, otherSig},
						RootCause:  fmt.Sprintf("%s is failing because %s (which it depends on) is also failing", sig.Service, root.Entity.Name),
						Evidence: []Evidence{
							{Source: "dependency-graph", Detail: fmt.Sprintf("%s depends on %s", sig.Service, root.Entity.Name)},
							{Source: "signal", Detail: fmt.Sprintf("%s also has %s signal: %s", root.Entity.Name, otherSig.Severity, otherSig.Message)},
						},
						SuggestedAction: fmt.Sprintf("Fix %s first — %s will likely recover automatically", root.Entity.Name, sig.Service),
						CreatedAt:       time.Now(),
					})
				}
			}
		}
	}

	return correlations, nil
}
