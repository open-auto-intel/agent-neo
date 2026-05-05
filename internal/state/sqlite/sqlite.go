// Package sqlite implements persistent state storage using SQLite.
// Zero-dependency default backend — no external database required.
package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/open-auto-intel/agent-neo/internal/state"
)

// Store persists neo-agent operational state in SQLite.
type Store struct {
	db *sql.DB
}

// New creates a SQLite state store at the given path.
func New(dbPath string) (*Store, error) {
	db, err := sql.Open("sqlite", dbPath+"?_journal_mode=WAL&_busy_timeout=5000")
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	s := &Store{db: db}
	if err := s.ensureSchema(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) ensureSchema() error {
	tables := []string{
		`CREATE TABLE IF NOT EXISTS neo_incidents (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			severity TEXT NOT NULL,
			category TEXT NOT NULL,
			service TEXT NOT NULL,
			root_cause TEXT,
			confidence REAL DEFAULT 0,
			status TEXT DEFAULT 'new' CHECK(status IN ('new','triaged','in_progress','fix_submitted','deployed','verified','closed','blocked')),
			safety_gate TEXT DEFAULT 'autonomous',
			issue_iid INTEGER DEFAULT 0,
			mr_iid INTEGER DEFAULT 0,
			signals TEXT,
			remediation TEXT,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			resolved_at DATETIME
		)`,
		`CREATE INDEX IF NOT EXISTS idx_incidents_status ON neo_incidents(status)`,
		`CREATE INDEX IF NOT EXISTS idx_incidents_service ON neo_incidents(service)`,

		`CREATE TABLE IF NOT EXISTS neo_actions (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			incident_id INTEGER,
			action_type TEXT NOT NULL,
			service TEXT,
			description TEXT,
			result TEXT DEFAULT 'pending' CHECK(result IN ('success','failure','pending','skipped')),
			details TEXT,
			duration_ms INTEGER DEFAULT 0,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE INDEX IF NOT EXISTS idx_actions_incident ON neo_actions(incident_id)`,

		`CREATE TABLE IF NOT EXISTS neo_sweeps (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			sweep_type TEXT NOT NULL,
			signals_collected INTEGER DEFAULT 0,
			incidents_found INTEGER DEFAULT 0,
			duration_ms INTEGER DEFAULT 0,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP
		)`,
	}

	for _, ddl := range tables {
		if _, err := s.db.Exec(ddl); err != nil {
			return fmt.Errorf("ensure sqlite schema: %w", err)
		}
	}
	return nil
}

func (s *Store) RecordSweep(ctx context.Context, sweepType string, signals, incidents int, duration time.Duration) error {
	_, err := s.db.ExecContext(ctx,
		"INSERT INTO neo_sweeps (sweep_type, signals_collected, incidents_found, duration_ms) VALUES (?, ?, ?, ?)",
		sweepType, signals, incidents, duration.Milliseconds())
	return err
}

func (s *Store) RecordIncident(ctx context.Context, severity, category, service, rootCause, remediation, safetyGate string, confidence float64, signals interface{}, issueIID int) (int64, error) {
	signalsJSON, _ := json.Marshal(signals)
	result, err := s.db.ExecContext(ctx,
		`INSERT INTO neo_incidents (severity, category, service, root_cause, confidence, remediation, safety_gate, signals, issue_iid)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		severity, category, service, rootCause, confidence, remediation, safetyGate, string(signalsJSON), issueIID)
	if err != nil {
		return 0, err
	}
	return result.LastInsertId()
}

func (s *Store) RecordAction(ctx context.Context, incidentID int64, actionType, service, description, result string, details map[string]string, durationMs int) error {
	detailsJSON, _ := json.Marshal(details)
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO neo_actions (incident_id, action_type, service, description, result, details, duration_ms)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		incidentID, actionType, service, description, result, string(detailsJSON), durationMs)
	return err
}

func (s *Store) UpdateIncidentStatus(ctx context.Context, id int64, status string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE neo_incidents SET status = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?", status, id)
	return err
}

func (s *Store) CloseIncidentByIssueIID(ctx context.Context, issueIID int) error {
	_, err := s.db.ExecContext(ctx,
		"UPDATE neo_incidents SET status = 'closed', updated_at = CURRENT_TIMESTAMP WHERE issue_iid = ? AND status != 'closed'",
		issueIID)
	return err
}

func (s *Store) OpenIncidentCount(ctx context.Context) (int, error) {
	var count int
	err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM neo_incidents WHERE status NOT IN ('closed', 'verified')").Scan(&count)
	return count, err
}

func (s *Store) RecentSweeps(ctx context.Context, limit int) ([]state.SweepRecord, error) {
	rows, err := s.db.QueryContext(ctx,
		"SELECT id, sweep_type, signals_collected, incidents_found, duration_ms, created_at FROM neo_sweeps ORDER BY id DESC LIMIT ?", limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var records []state.SweepRecord
	for rows.Next() {
		var r state.SweepRecord
		if err := rows.Scan(&r.ID, &r.SweepType, &r.Signals, &r.Incidents, &r.DurationMs, &r.CreatedAt); err != nil {
			continue
		}
		records = append(records, r)
	}
	return records, nil
}

func (s *Store) FindOpenByServiceCategory(ctx context.Context, service, category string) ([]state.IncidentRecord, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, service, category, root_cause, status, issue_iid, created_at
		 FROM neo_incidents
		 WHERE service = ? AND category = ? AND status NOT IN ('closed', 'verified')
		 ORDER BY created_at DESC
		 LIMIT 10`,
		service, category)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var records []state.IncidentRecord
	for rows.Next() {
		var r state.IncidentRecord
		if err := rows.Scan(&r.ID, &r.Service, &r.Category, &r.RootCause, &r.Status, &r.GitLabIssueIID, &r.CreatedAt); err != nil {
			continue
		}
		records = append(records, r)
	}
	return records, nil
}

func (s *Store) LoadRecentOpen(ctx context.Context) ([]state.IncidentRecord, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, service, category, root_cause, status, issue_iid, created_at
		 FROM neo_incidents
		 WHERE status NOT IN ('closed', 'verified')
		   AND created_at > datetime('now', '-24 hours')
		 ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var records []state.IncidentRecord
	for rows.Next() {
		var r state.IncidentRecord
		if err := rows.Scan(&r.ID, &r.Service, &r.Category, &r.RootCause, &r.Status, &r.GitLabIssueIID, &r.CreatedAt); err != nil {
			continue
		}
		records = append(records, r)
	}
	return records, nil
}

// Close closes the SQLite database.
func (s *Store) Close() error {
	return s.db.Close()
}
