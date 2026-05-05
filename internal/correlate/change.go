package correlate

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/open-auto-intel/agent-neo/internal/observer"
)

// ChangeCorrelator correlates signals with recent changes (deploys, config, secrets).
type ChangeCorrelator struct {
	Changes  *ChangeBuffer
	Lookback time.Duration
}

func NewChangeCorrelator(changes *ChangeBuffer, lookback time.Duration) *ChangeCorrelator {
	return &ChangeCorrelator{Changes: changes, Lookback: lookback}
}

func (c *ChangeCorrelator) Name() string { return "change" }

func (c *ChangeCorrelator) Correlate(_ context.Context, signals []observer.Signal, state *EngineState) ([]Correlation, error) {
	recentChanges := c.Changes.Since(time.Now().Add(-c.Lookback))
	if len(recentChanges) == 0 {
		return nil, nil
	}

	var correlations []Correlation

	for _, sig := range signals {
		if sig.Severity != observer.SeverityCritical && sig.Severity != observer.SeverityWarn {
			continue
		}

		// Find changes that affect this signal's service
		var related []ChangeEvent
		for _, change := range recentChanges {
			if changeAffectsService(change, sig.Service) {
				related = append(related, change)
			}
		}

		// Also include global changes (infra-level)
		for _, change := range recentChanges {
			if isGlobalChange(change) {
				related = append(related, change)
			}
		}

		if len(related) == 0 {
			continue
		}

		// Rank changes by temporal proximity (closest change = most likely cause)
		now := time.Now()
		bestChange := related[0]
		bestProximity := now.Sub(related[0].Time)
		for _, change := range related[1:] {
			proximity := now.Sub(change.Time)
			if proximity < bestProximity {
				bestChange = change
				bestProximity = proximity
			}
		}

		// Confidence based on proximity + number of correlated changes
		confidence := 0.5
		if bestProximity < 5*time.Minute {
			confidence = 0.9
		} else if bestProximity < 15*time.Minute {
			confidence = 0.75
		} else if bestProximity < 30*time.Minute {
			confidence = 0.6
		}

		var evidence []Evidence
		for _, change := range related {
			ago := now.Sub(change.Time).Round(time.Second)
			evidence = append(evidence, Evidence{
				Source: fmt.Sprintf("change:%s", change.Source),
				Detail: fmt.Sprintf("%s %s on %s (%s ago) by %s: %s", change.Type, change.Service, change.Time.Format("15:04"), ago, change.Actor, change.Details),
			})
		}

		var changeDescs []string
		for _, ch := range related {
			changeDescs = append(changeDescs, fmt.Sprintf("%s (%s, %s ago)", ch.Type, ch.Source, now.Sub(ch.Time).Round(time.Minute)))
		}

		correlations = append(correlations, Correlation{
			Type:       "change",
			Confidence: confidence,
			Signals:    []observer.Signal{sig},
			RootCause:  fmt.Sprintf("Signal %s/%s appeared after %d recent change(s): %s", sig.Service, sig.Name, len(related), strings.Join(changeDescs, ", ")),
			Evidence:   evidence,
			SuggestedAction: fmt.Sprintf("Most likely cause: %s (%s on %s, %s ago). Consider rollback.",
				bestChange.Type, bestChange.Source, bestChange.Service, bestProximity.Round(time.Minute)),
			CreatedAt: time.Now(),
		})
	}

	return correlations, nil
}

func changeAffectsService(change ChangeEvent, service string) bool {
	if change.Service == service {
		return true
	}
	// Wildcard match — a change to "database" could affect any service
	if strings.Contains(strings.ToLower(change.Service), "database") ||
		strings.Contains(strings.ToLower(change.Service), "redis") ||
		strings.Contains(strings.ToLower(change.Service), "infra") {
		return true
	}
	return false
}

func isGlobalChange(change ChangeEvent) bool {
	globalTypes := []string{"dns", "firewall", "network", "certificate", "infrastructure"}
	lower := strings.ToLower(change.Type)
	for _, g := range globalTypes {
		if strings.Contains(lower, g) {
			return true
		}
	}
	return false
}
