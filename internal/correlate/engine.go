package correlate

import (
	"context"
	"fmt"
	"log"
	"sort"
	"time"

	"github.com/open-auto-intel/agent-neo/internal/observer"
)

// Correlator is the interface for all correlation strategies — builtin and custom.
type Correlator interface {
	Name() string
	Correlate(ctx context.Context, signals []observer.Signal, state *EngineState) ([]Correlation, error)
}

// EngineState is shared read-only context for correlators.
type EngineState struct {
	RecentSignals []observer.Signal
	RecentChanges []ChangeEvent
	Dependencies  *DependencyGraph
}

// Engine is the correlation engine — Neo's brain.
type Engine struct {
	signals     *SignalBuffer
	changes     *ChangeBuffer
	deps        *DependencyGraph
	correlators []Correlator
	minScore    float64
}

// NewEngine creates a correlation engine.
func NewEngine(signalWindow, changeWindow time.Duration, minScore float64) *Engine {
	return &Engine{
		signals:  NewSignalBuffer(signalWindow),
		changes:  NewChangeBuffer(changeWindow),
		deps:     NewDependencyGraph(),
		minScore: minScore,
	}
}

// AddCorrelator registers a correlation strategy (builtin or custom).
func (e *Engine) AddCorrelator(c Correlator) {
	e.correlators = append(e.correlators, c)
}

// Graph returns the dependency graph for external updates.
func (e *Engine) Graph() *DependencyGraph {
	return e.deps
}

// Changes returns the change buffer for recording change events.
func (e *Engine) Changes() *ChangeBuffer {
	return e.changes
}

// Run processes a batch of signals through all correlators and returns merged results.
// This is called on every sweep, between observation and triage.
func (e *Engine) Run(ctx context.Context, signals []observer.Signal) []Correlation {
	// Buffer the signals
	e.signals.AddBatch(signals)

	// Build engine state (shared across all correlators)
	state := &EngineState{
		RecentSignals: e.signals.Recent(),
		RecentChanges: e.changes.Recent(),
		Dependencies:  e.deps,
	}

	// Run ALL correlators — builtin + custom
	var all []Correlation
	for _, c := range e.correlators {
		results, err := c.Correlate(ctx, signals, state)
		if err != nil {
			log.Printf("WARN correlate => %s: %v", c.Name(), err)
			continue
		}
		all = append(all, results...)
	}

	// Merge, dedup, rank
	merged := e.mergeAndRank(all)

	if len(merged) > 0 {
		log.Printf("[neo] correlations: %d from %d correlators", len(merged), len(e.correlators))
		for _, c := range merged {
			log.Printf("[neo]   [%.0f%%] %s: %s", c.Confidence*100, c.Type, truncate(c.RootCause, 100))
		}
	}

	return merged
}

// Predict runs trend-only correlation (no signals needed).
// Called periodically for capacity planning.
func (e *Engine) Predict(ctx context.Context) []Correlation {
	state := &EngineState{
		RecentSignals: e.signals.Recent(),
		RecentChanges: e.changes.Recent(),
		Dependencies:  e.deps,
	}

	var predictions []Correlation
	for _, c := range e.correlators {
		if c.Name() != "trend" {
			continue
		}
		// Feed empty signals — trend correlator uses its own metric queries
		results, err := c.Correlate(ctx, nil, state)
		if err != nil {
			continue
		}
		predictions = append(predictions, results...)
	}

	return predictions
}

// mergeAndRank deduplicates, sorts by confidence, and filters low-score correlations.
func (e *Engine) mergeAndRank(correlations []Correlation) []Correlation {
	if len(correlations) == 0 {
		return nil
	}

	// Dedup by root cause (fuzzy — same type + overlapping signals)
	deduped := make(map[string]Correlation)
	for _, c := range correlations {
		key := c.Type + ":" + signalKey(c.Signals)

		if existing, ok := deduped[key]; ok {
			// Keep the higher-confidence one, merge evidence
			if c.Confidence > existing.Confidence {
				c.Evidence = append(c.Evidence, existing.Evidence...)
				deduped[key] = c
			} else {
				existing.Evidence = append(existing.Evidence, c.Evidence...)
				deduped[key] = existing
			}
		} else {
			deduped[key] = c
		}
	}

	// Filter by minimum score
	var filtered []Correlation
	for _, c := range deduped {
		if c.Confidence >= e.minScore {
			filtered = append(filtered, c)
		}
	}

	// Sort by confidence descending
	sort.Slice(filtered, func(i, j int) bool {
		return filtered[i].Confidence > filtered[j].Confidence
	})

	// Assign IDs
	for i := range filtered {
		filtered[i].ID = fmt.Sprintf("corr-%d-%d", time.Now().Unix(), i)
	}

	return filtered
}

func signalKey(signals []observer.Signal) string {
	if len(signals) == 0 {
		return ""
	}
	// Simple key from first signal's service + name
	key := ""
	for _, s := range signals {
		key += s.Service + "/" + s.Name + "+"
	}
	return key
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// FormatCorrelations produces a human-readable summary for CLI output or issue bodies.
func FormatCorrelations(correlations []Correlation) string {
	if len(correlations) == 0 {
		return "No correlations found."
	}

	var b []byte
	b = append(b, fmt.Sprintf("## Correlations (%d)\n\n", len(correlations))...)

	for _, c := range correlations {
		icon := "🔵"
		if c.Confidence >= 0.8 {
			icon = "🔴"
		} else if c.Confidence >= 0.6 {
			icon = "🟡"
		}

		b = append(b, fmt.Sprintf("%s **[%.0f%%]** %s\n", icon, c.Confidence*100, c.RootCause)...)

		if c.Prediction != "" {
			b = append(b, fmt.Sprintf("   ⏱ Prediction: %s\n", c.Prediction)...)
		}
		if c.SuggestedAction != "" {
			b = append(b, fmt.Sprintf("   💡 Action: %s\n", c.SuggestedAction)...)
		}
		if c.HistoricalMatch != "" {
			b = append(b, fmt.Sprintf("   📎 Similar: %s\n", c.HistoricalMatch)...)
		}
		if c.Runbook != "" {
			b = append(b, fmt.Sprintf("   📖 Runbook: %s\n", c.Runbook)...)
		}

		for _, ev := range c.Evidence {
			b = append(b, fmt.Sprintf("   → %s: %s\n", ev.Source, ev.Detail)...)
		}
		b = append(b, '\n')
	}

	return string(b)
}
