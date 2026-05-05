// Package enricher defines the interface for infrastructure enrichment sources.
// Enrichers produce context (not signals) — background knowledge about the system
// that makes investigation smarter.
package enricher

import (
	"context"
	"time"

	"github.com/open-auto-intel/agent-neo/internal/correlate"
)

// Enricher is a source of infrastructure knowledge.
type Enricher interface {
	// Name returns the enricher identifier.
	Name() string

	// Enrich queries the source and returns entity/change data.
	Enrich(ctx context.Context) (*EnrichmentResult, error)

	// Interval returns how often this enricher should run.
	Interval() time.Duration
}

// EnrichmentResult holds data from one enricher run.
type EnrichmentResult struct {
	Entities []correlate.Entity
	Changes  []correlate.ChangeEvent
}

// Runner manages periodic enrichment from all registered enrichers.
type Runner struct {
	enrichers []Enricher
	engine    *correlate.Engine
	lastRun   map[string]time.Time
}

// NewRunner creates an enricher runner.
func NewRunner(engine *correlate.Engine) *Runner {
	return &Runner{
		engine:  engine,
		lastRun: make(map[string]time.Time),
	}
}

// Register adds an enricher.
func (r *Runner) Register(e Enricher) {
	r.enrichers = append(r.enrichers, e)
}

// RunDue runs all enrichers that are due based on their interval.
func (r *Runner) RunDue(ctx context.Context) {
	now := time.Now()
	for _, e := range r.enrichers {
		last := r.lastRun[e.Name()]
		if now.Sub(last) < e.Interval() {
			continue
		}

		result, err := e.Enrich(ctx)
		if err != nil {
			continue
		}

		r.lastRun[e.Name()] = now

		// Feed entities into the dependency graph
		for _, entity := range result.Entities {
			r.engine.Graph().AddEntity(entity)
		}

		// Feed changes into the change buffer
		for _, change := range result.Changes {
			r.engine.Changes().Add(change)
		}
	}
}

// Count returns the number of registered enrichers.
func (r *Runner) Count() int {
	return len(r.enrichers)
}
