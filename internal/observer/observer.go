// Package observer defines the interface for all observation providers.
// Each provider (prometheus, loki, systemd, etc.) implements this
// interface to report signals from its domain.
package observer

import "context"

// Signal is a single observation from any provider.
type Signal struct {
	Source   string            // provider name: "prometheus", "loki", "systemd", etc.
	Service  string            // which service this relates to
	Name     string            // signal name/identifier
	Value    float64           // numeric value (0 for non-numeric)
	Message  string            // human-readable description
	Severity Severity          // info, warn, critical
	Labels   map[string]string // arbitrary key-value context
}

type Severity string

const (
	SeverityInfo     Severity = "info"
	SeverityWarn     Severity = "warn"
	SeverityCritical Severity = "critical"
)

// Observer collects signals from a specific data source.
type Observer interface {
	// Name returns the provider name (e.g. "prometheus", "loki").
	Name() string

	// Observe collects current signals. Called on each sweep interval.
	Observe(ctx context.Context) ([]Signal, error)

	// Healthy returns true if the observer's data source is reachable.
	Healthy(ctx context.Context) bool
}
