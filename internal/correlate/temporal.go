package correlate

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/open-auto-intel/agent-neo/internal/observer"
)

// TemporalCorrelator groups signals that fire within a time window.
type TemporalCorrelator struct {
	Window   time.Duration
	MinScore float64
}

func NewTemporalCorrelator(window time.Duration, minScore float64) *TemporalCorrelator {
	return &TemporalCorrelator{Window: window, MinScore: minScore}
}

func (c *TemporalCorrelator) Name() string { return "temporal" }

func (c *TemporalCorrelator) Correlate(_ context.Context, signals []observer.Signal, state *EngineState) ([]Correlation, error) {
	if len(signals) < 2 {
		return nil, nil
	}

	// Group signals by service — signals from the same service within the window are correlated
	byService := make(map[string][]observer.Signal)
	for _, sig := range signals {
		byService[sig.Service] = append(byService[sig.Service], sig)
	}

	var correlations []Correlation

	// Same-service temporal grouping
	for service, sigs := range byService {
		if len(sigs) < 2 {
			continue
		}

		// Confidence based on how many signals and their severity
		criticalCount := 0
		for _, s := range sigs {
			if s.Severity == observer.SeverityCritical {
				criticalCount++
			}
		}

		confidence := float64(len(sigs)) / 10.0 // more signals = higher confidence
		if confidence > 1.0 {
			confidence = 1.0
		}
		if criticalCount > 0 {
			confidence += 0.2
		}
		if confidence > 1.0 {
			confidence = 1.0
		}

		if confidence < c.MinScore {
			continue
		}

		var signalNames []string
		for _, s := range sigs {
			signalNames = append(signalNames, s.Name)
		}

		correlations = append(correlations, Correlation{
			Type:       "temporal",
			Confidence: confidence,
			Signals:    sigs,
			RootCause:  fmt.Sprintf("%d signals on %s within %s: %s", len(sigs), service, c.Window, strings.Join(signalNames, ", ")),
			Evidence: []Evidence{
				{Source: "temporal", Detail: fmt.Sprintf("%d co-occurring signals within %s window", len(sigs), c.Window)},
			},
			CreatedAt: time.Now(),
		})
	}

	// Cross-service temporal grouping — signals from different services in the same window
	// suggest a shared root cause (e.g., infrastructure failure)
	if len(byService) > 1 {
		var allCritical []observer.Signal
		var services []string
		for service, sigs := range byService {
			for _, s := range sigs {
				if s.Severity == observer.SeverityCritical {
					allCritical = append(allCritical, s)
				}
			}
			services = append(services, service)
		}

		if len(allCritical) >= 2 {
			correlations = append(correlations, Correlation{
				Type:       "temporal",
				Confidence: 0.7,
				Signals:    allCritical,
				RootCause:  fmt.Sprintf("Critical signals across %d services simultaneously: %s — likely shared infrastructure failure", len(services), strings.Join(services, ", ")),
				Evidence: []Evidence{
					{Source: "temporal", Detail: fmt.Sprintf("%d critical signals across %d services", len(allCritical), len(services))},
				},
				CreatedAt: time.Now(),
			})
		}
	}

	return correlations, nil
}
