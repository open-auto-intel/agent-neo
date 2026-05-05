// Package correlate implements Neo's correlation engine — the brain that connects
// signals, enrichment, history, and changes to produce insights no human could.
package correlate

import (
	"time"

	"github.com/open-auto-intel/agent-neo/internal/observer"
)

// Correlation is the output of the correlation engine — a connected insight.
type Correlation struct {
	ID              string    `json:"id"`
	Type            string    `json:"type"`     // temporal, dependency, historical, trend, change, custom:*
	Confidence      float64   `json:"confidence"` // 0-1
	Signals         []observer.Signal `json:"signals"`
	RootCause       string    `json:"root_cause"`
	Evidence        []Evidence `json:"evidence"`
	Prediction      string    `json:"prediction,omitempty"`       // what will happen if unchecked
	SuggestedAction string    `json:"suggested_action,omitempty"`
	Runbook         string    `json:"runbook,omitempty"`
	HistoricalMatch string    `json:"historical_match,omitempty"` // JIRA ticket, issue URL
	TimeToImpact    time.Duration `json:"time_to_impact,omitempty"`
	CreatedAt       time.Time `json:"created_at"`
}

// Evidence is a single piece of supporting data for a correlation.
type Evidence struct {
	Source string `json:"source"` // "enrichment:cmdb", "history:JIRA-1234", "trend:7d"
	Detail string `json:"detail"`
}

// Entity is an infrastructure entity from enrichment.
type Entity struct {
	ID           string            `json:"id"`            // "service:api-gateway" or "host:worker-1"
	Type         string            `json:"type"`          // service, host, network, team, runbook, secret
	Name         string            `json:"name"`
	Source       string            `json:"source"`        // which enricher provided this
	Datacenter   string            `json:"datacenter"`
	Team         string            `json:"team"`
	Dependencies []string          `json:"dependencies"`  // entity IDs this depends on
	Metadata     map[string]string `json:"metadata"`
	UpdatedAt    time.Time         `json:"updated_at"`
}

// ChangeEvent is a recorded change (deploy, config, secret rotation, etc.).
type ChangeEvent struct {
	Time    time.Time `json:"time"`
	Type    string    `json:"type"`    // deploy, config, secret_rotation, dns, firewall, scaling
	Service string    `json:"service"`
	Source  string    `json:"source"`  // github-actions, terraform, vault, manual
	Details string    `json:"details"`
	Actor   string    `json:"actor"`
}

// CorrelationScore is the breakdown of confidence per correlator.
type CorrelationScore struct {
	Temporal   float64
	Dependency float64
	Historical float64
	Trend      float64
	Change     float64
}

// Combined returns a weighted confidence score.
func (s CorrelationScore) Combined() float64 {
	return s.Temporal*0.3 + s.Dependency*0.3 + s.Historical*0.2 + s.Change*0.15 + s.Trend*0.05
}
