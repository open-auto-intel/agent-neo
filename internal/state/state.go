// Package state defines the interface for persistent state storage.
// Implementations: mysql (production), sqlite (zero-dependency default).
package state

import (
	"context"
	"time"
)

// Store persists neo-agent operational state: incidents, actions, sweeps.
type Store interface {
	// RecordSweep logs a completed sweep cycle.
	RecordSweep(ctx context.Context, sweepType string, signals, incidents int, duration time.Duration) error

	// RecordIncident persists a new incident and returns its ID.
	RecordIncident(ctx context.Context, severity, category, service, rootCause, remediation, safetyGate string, confidence float64, signals interface{}, issueIID int) (int64, error)

	// RecordAction logs an action taken for an incident.
	RecordAction(ctx context.Context, incidentID int64, actionType, service, description, result string, details map[string]string, durationMs int) error

	// UpdateIncidentStatus changes the status of an incident.
	UpdateIncidentStatus(ctx context.Context, id int64, status string) error

	// CloseIncidentByIssueIID marks all incidents matching the issue IID as closed.
	CloseIncidentByIssueIID(ctx context.Context, issueIID int) error

	// OpenIncidentCount returns the number of non-closed incidents.
	OpenIncidentCount(ctx context.Context) (int, error)

	// RecentSweeps returns the last N sweep records.
	RecentSweeps(ctx context.Context, limit int) ([]SweepRecord, error)

	// FindOpenByServiceCategory returns non-closed incidents for a service+category pair.
	FindOpenByServiceCategory(ctx context.Context, service, category string) ([]IncidentRecord, error)

	// LoadRecentOpen returns all non-closed incidents from the last 24 hours.
	LoadRecentOpen(ctx context.Context) ([]IncidentRecord, error)
}

// SweepRecord is a persisted sweep result.
type SweepRecord struct {
	ID         int64     `json:"id"`
	SweepType  string    `json:"sweep_type"`
	Signals    int       `json:"signals"`
	Incidents  int       `json:"incidents"`
	DurationMs int       `json:"duration_ms"`
	CreatedAt  time.Time `json:"created_at"`
}

// IncidentRecord is a persisted incident for dedup queries.
type IncidentRecord struct {
	ID             int64
	Service        string
	Category       string
	RootCause      string
	Status         string
	GitLabIssueIID int
	CreatedAt      time.Time
}
