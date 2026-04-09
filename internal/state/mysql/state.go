// Package mysql implements persistent state storage for neo-agent.
// Tracks incidents, actions, and sweep history in the database.
package mysql

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// Store persists neo-agent operational state.
type Store struct {
	db *sql.DB
}

// New creates a state store. Calls EnsureSchema on init.
func New(db *sql.DB) (*Store, error) {
	s := &Store{db: db}
	if err := s.EnsureSchema(); err != nil {
		return nil, err
	}
	return s, nil
}

// EnsureSchema creates neo-agent tables if they don't exist.
func (s *Store) EnsureSchema() error {
	tables := []string{
		`CREATE TABLE IF NOT EXISTS neo_incidents (
			id BIGINT AUTO_INCREMENT PRIMARY KEY,
			severity VARCHAR(4) NOT NULL,
			category VARCHAR(32) NOT NULL,
			service VARCHAR(64) NOT NULL,
			root_cause TEXT,
			confidence DECIMAL(3,2) DEFAULT 0,
			status ENUM('new','triaged','in_progress','fix_submitted','deployed','verified','closed','blocked') DEFAULT 'new',
			safety_gate VARCHAR(32) DEFAULT 'autonomous',
			gitlab_issue_iid INT DEFAULT 0,
			gitlab_mr_iid INT DEFAULT 0,
			signals JSON,
			remediation TEXT,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
			resolved_at DATETIME,
			INDEX idx_status (status),
			INDEX idx_service (service)
		) ENGINE=InnoDB`,

		`CREATE TABLE IF NOT EXISTS neo_actions (
			id BIGINT AUTO_INCREMENT PRIMARY KEY,
			incident_id BIGINT,
			action_type VARCHAR(32) NOT NULL,
			service VARCHAR(64),
			description TEXT,
			result ENUM('success','failure','pending','skipped') DEFAULT 'pending',
			details JSON,
			duration_ms INT DEFAULT 0,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			INDEX idx_incident (incident_id)
		) ENGINE=InnoDB`,

		`CREATE TABLE IF NOT EXISTS neo_sweeps (
			id BIGINT AUTO_INCREMENT PRIMARY KEY,
			sweep_type VARCHAR(32) NOT NULL,
			signals_collected INT DEFAULT 0,
			incidents_found INT DEFAULT 0,
			duration_ms INT DEFAULT 0,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP
		) ENGINE=InnoDB`,
	}

	for _, ddl := range tables {
		if _, err := s.db.Exec(ddl); err != nil {
			return fmt.Errorf("ensure neo schema: %w", err)
		}
	}
	return nil
}

// RecordSweep logs a completed sweep cycle.
func (s *Store) RecordSweep(ctx context.Context, sweepType string, signals, incidents int, duration time.Duration) error {
	_, err := s.db.ExecContext(ctx,
		"INSERT INTO neo_sweeps (sweep_type, signals_collected, incidents_found, duration_ms) VALUES (?, ?, ?, ?)",
		sweepType, signals, incidents, duration.Milliseconds())
	return err
}

// RecordIncident persists a new incident and returns its ID.
func (s *Store) RecordIncident(ctx context.Context, severity, category, service, rootCause, remediation, safetyGate string, confidence float64, signals interface{}, issueIID int) (int64, error) {
	signalsJSON, _ := json.Marshal(signals)
	result, err := s.db.ExecContext(ctx,
		`INSERT INTO neo_incidents (severity, category, service, root_cause, confidence, remediation, safety_gate, signals, gitlab_issue_iid)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		severity, category, service, rootCause, confidence, remediation, safetyGate, signalsJSON, issueIID)
	if err != nil {
		return 0, err
	}
	return result.LastInsertId()
}

// RecordAction logs an action taken for an incident.
func (s *Store) RecordAction(ctx context.Context, incidentID int64, actionType, service, description, result string, details map[string]string, durationMs int) error {
	detailsJSON, _ := json.Marshal(details)
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO neo_actions (incident_id, action_type, service, description, result, details, duration_ms)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		incidentID, actionType, service, description, result, detailsJSON, durationMs)
	return err
}

// UpdateIncidentStatus changes the status of an incident.
func (s *Store) UpdateIncidentStatus(ctx context.Context, id int64, status string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE neo_incidents SET status = ? WHERE id = ?", status, id)
	return err
}

// CloseIncidentByIssueIID marks all incidents with the given GitLab issue IID as closed.
func (s *Store) CloseIncidentByIssueIID(ctx context.Context, issueIID int) error {
	_, err := s.db.ExecContext(ctx,
		"UPDATE neo_incidents SET status = 'closed' WHERE gitlab_issue_iid = ? AND status != 'closed'",
		issueIID)
	return err
}

// OpenIncidentCount returns the number of non-closed incidents.
func (s *Store) OpenIncidentCount(ctx context.Context) (int, error) {
	var count int
	err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM neo_incidents WHERE status NOT IN ('closed', 'verified')").Scan(&count)
	return count, err
}

// RecentSweeps returns the last N sweep records.
func (s *Store) RecentSweeps(ctx context.Context, limit int) ([]SweepRecord, error) {
	rows, err := s.db.QueryContext(ctx,
		"SELECT id, sweep_type, signals_collected, incidents_found, duration_ms, created_at FROM neo_sweeps ORDER BY id DESC LIMIT ?", limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var records []SweepRecord
	for rows.Next() {
		var r SweepRecord
		if err := rows.Scan(&r.ID, &r.SweepType, &r.Signals, &r.Incidents, &r.DurationMs, &r.CreatedAt); err != nil {
			continue
		}
		records = append(records, r)
	}
	return records, nil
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

// IncidentRecord is a row from neo_incidents for dedup queries.
type IncidentRecord struct {
	ID             int64
	Service        string
	Category       string
	RootCause      string
	Status         string
	GitLabIssueIID int
	CreatedAt      time.Time
}

// FindOpenByServiceCategory returns non-closed incidents for a service+category pair.
func (s *Store) FindOpenByServiceCategory(ctx context.Context, service, category string) ([]IncidentRecord, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, service, category, root_cause, status, gitlab_issue_iid, created_at
		 FROM neo_incidents
		 WHERE service = ? AND category = ? AND status NOT IN ('closed', 'verified')
		 ORDER BY created_at DESC
		 LIMIT 10`,
		service, category)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var records []IncidentRecord
	for rows.Next() {
		var r IncidentRecord
		if err := rows.Scan(&r.ID, &r.Service, &r.Category, &r.RootCause, &r.Status, &r.GitLabIssueIID, &r.CreatedAt); err != nil {
			continue
		}
		records = append(records, r)
	}
	return records, nil
}

// LoadRecentOpen returns all non-closed incidents from the last 24 hours.
// Used at startup to rehydrate the in-memory dedup map.
func (s *Store) LoadRecentOpen(ctx context.Context) ([]IncidentRecord, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, service, category, root_cause, status, gitlab_issue_iid, created_at
		 FROM neo_incidents
		 WHERE status NOT IN ('closed', 'verified')
		   AND created_at > DATE_SUB(NOW(), INTERVAL 24 HOUR)
		 ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var records []IncidentRecord
	for rows.Next() {
		var r IncidentRecord
		if err := rows.Scan(&r.ID, &r.Service, &r.Category, &r.RootCause, &r.Status, &r.GitLabIssueIID, &r.CreatedAt); err != nil {
			continue
		}
		records = append(records, r)
	}
	return records, nil
}
