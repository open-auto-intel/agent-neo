// SQLite queue — default for single-machine / workstation mode.
// Uses a local SQLite database as a simple work queue.
package queue

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// SQLiteQueue implements Queue using a local SQLite database.
type SQLiteQueue struct {
	db *sql.DB
}

// NewSQLite creates a SQLite-backed queue.
func NewSQLite(dbPath string) (*SQLiteQueue, error) {
	db, err := sql.Open("sqlite", dbPath+"?_journal_mode=WAL&_busy_timeout=5000")
	if err != nil {
		return nil, err
	}
	q := &SQLiteQueue{db: db}
	if err := q.ensureSchema(); err != nil {
		return nil, err
	}
	return q, nil
}

func (q *SQLiteQueue) ensureSchema() error {
	_, err := q.db.Exec(`
		CREATE TABLE IF NOT EXISTS neo_queue (
			id TEXT PRIMARY KEY,
			type TEXT NOT NULL,
			priority INTEGER DEFAULT 5,
			payload TEXT,
			requirements TEXT,
			scope TEXT DEFAULT '',
			status TEXT DEFAULT 'pending',
			worker TEXT DEFAULT '',
			result TEXT DEFAULT '',
			cost_usd REAL DEFAULT 0,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			claimed_at DATETIME,
			completed_at DATETIME
		);
		CREATE INDEX IF NOT EXISTS idx_queue_status ON neo_queue(status, priority, created_at);
		CREATE INDEX IF NOT EXISTS idx_queue_type ON neo_queue(type, status);
	`)
	return err
}

func (q *SQLiteQueue) Enqueue(ctx context.Context, item *WorkItem) (string, error) {
	if item.ID == "" {
		item.ID = uuid.New().String()[:8]
	}
	item.Status = "pending"
	item.Created = time.Now()

	reqJSON, _ := json.Marshal(item.Requirements)
	_, err := q.db.ExecContext(ctx,
		`INSERT INTO neo_queue (id, type, priority, payload, requirements, scope) VALUES (?, ?, ?, ?, ?, ?)`,
		item.ID, item.Type, item.Priority, string(item.Payload), string(reqJSON), item.Scope)
	return item.ID, err
}

func (q *SQLiteQueue) Dequeue(ctx context.Context, workerID string, caps Requirements, timeout time.Duration) (*WorkItem, error) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		item, err := q.tryDequeue(ctx, workerID)
		if err != nil {
			return nil, err
		}
		if item != nil {
			return item, nil
		}
		// Poll interval
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(1 * time.Second):
		}
	}
	return nil, nil
}

func (q *SQLiteQueue) tryDequeue(ctx context.Context, workerID string) (*WorkItem, error) {
	tx, err := q.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var item WorkItem
	var payloadStr, reqStr string
	var claimedAt sql.NullTime

	err = tx.QueryRowContext(ctx,
		`SELECT id, type, priority, payload, requirements, scope, created_at
		 FROM neo_queue WHERE status = 'pending'
		 ORDER BY priority ASC, created_at ASC LIMIT 1`).
		Scan(&item.ID, &item.Type, &item.Priority, &payloadStr, &reqStr, &item.Scope, &item.Created)

	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	item.Payload = json.RawMessage(payloadStr)
	json.Unmarshal([]byte(reqStr), &item.Requirements)
	item.Worker = workerID
	item.Status = "claimed"
	item.Claimed = time.Now()

	_, err = tx.ExecContext(ctx,
		`UPDATE neo_queue SET status = 'claimed', worker = ?, claimed_at = CURRENT_TIMESTAMP WHERE id = ?`,
		workerID, item.ID)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	_ = claimedAt
	return &item, nil
}

func (q *SQLiteQueue) Ack(ctx context.Context, itemID string, result string, costUSD float64) error {
	_, err := q.db.ExecContext(ctx,
		`UPDATE neo_queue SET status = 'done', result = ?, cost_usd = ?, completed_at = CURRENT_TIMESTAMP WHERE id = ?`,
		result, costUSD, itemID)
	return err
}

func (q *SQLiteQueue) Nack(ctx context.Context, itemID string, reason string) error {
	_, err := q.db.ExecContext(ctx,
		`UPDATE neo_queue SET status = 'pending', worker = '', result = ?, claimed_at = NULL WHERE id = ?`,
		reason, itemID)
	return err
}

func (q *SQLiteQueue) Dead(ctx context.Context, itemID string, reason string) error {
	_, err := q.db.ExecContext(ctx,
		`UPDATE neo_queue SET status = 'dead', result = ?, completed_at = CURRENT_TIMESTAMP WHERE id = ?`,
		reason, itemID)
	return err
}

func (q *SQLiteQueue) Stats(ctx context.Context) (QueueStats, error) {
	stats := QueueStats{
		Pending: make(map[string]int),
		Claimed: make(map[string]int),
		Failed:  make(map[string]int),
	}

	rows, err := q.db.QueryContext(ctx,
		`SELECT type, status, COUNT(*) FROM neo_queue WHERE status IN ('pending','claimed','failed') GROUP BY type, status`)
	if err != nil {
		return stats, err
	}
	defer rows.Close()

	for rows.Next() {
		var typ, status string
		var count int
		rows.Scan(&typ, &status, &count)
		switch status {
		case "pending":
			stats.Pending[typ] = count
		case "claimed":
			stats.Claimed[typ] = count
		case "failed":
			stats.Failed[typ] = count
		}
	}

	q.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM neo_queue WHERE status = 'done' AND completed_at > datetime('now', '-24 hours')`).
		Scan(&stats.Done)

	q.db.QueryRowContext(ctx,
		`SELECT COUNT(DISTINCT worker) FROM neo_queue WHERE status = 'claimed'`).
		Scan(&stats.Workers)

	return stats, nil
}

func (q *SQLiteQueue) Pending(ctx context.Context, workType string, limit int) ([]WorkItem, error) {
	query := `SELECT id, type, priority, payload, scope, status, created_at FROM neo_queue WHERE status = 'pending'`
	args := []interface{}{}
	if workType != "" {
		query += ` AND type = ?`
		args = append(args, workType)
	}
	query += ` ORDER BY priority ASC, created_at ASC LIMIT ?`
	args = append(args, limit)

	rows, err := q.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []WorkItem
	for rows.Next() {
		var item WorkItem
		var payloadStr string
		rows.Scan(&item.ID, &item.Type, &item.Priority, &payloadStr, &item.Scope, &item.Status, &item.Created)
		item.Payload = json.RawMessage(payloadStr)
		items = append(items, item)
	}
	return items, nil
}

func (q *SQLiteQueue) Close() error {
	return q.db.Close()
}

// ensure uuid import is used
var _ = fmt.Sprintf
