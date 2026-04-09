package enterprise

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"sync"
	"time"
)

// Budget tracks LLM costs and enforces spending limits.
type Budget struct {
	mu sync.Mutex

	// Limits from config
	GlobalDailyUSD        float64
	PerInvestigationUSD   float64
	PerHuntUSD            float64
	PerReviewUSD          float64

	// In-process accumulator (flushed to DB)
	todaySpend float64
	todayDate  string

	db *sql.DB // nil = no persistent tracking
}

// NewBudget creates a budget tracker.
func NewBudget(globalDaily, perInvestigation, perHunt, perReview float64, db *sql.DB) *Budget {
	b := &Budget{
		GlobalDailyUSD:      globalDaily,
		PerInvestigationUSD: perInvestigation,
		PerHuntUSD:          perHunt,
		PerReviewUSD:        perReview,
		todayDate:           time.Now().UTC().Format("2006-01-02"),
		db:                  db,
	}
	if db != nil {
		b.ensureSchema()
		b.loadTodaySpend()
	}
	return b
}

func (b *Budget) ensureSchema() {
	if b.db == nil {
		return
	}
	b.db.Exec(`CREATE TABLE IF NOT EXISTS neo_costs (
		id BIGINT AUTO_INCREMENT PRIMARY KEY,
		worker_id VARCHAR(64),
		work_item_id VARCHAR(128),
		work_type VARCHAR(32),
		scope VARCHAR(128),
		llm_provider VARCHAR(64),
		llm_model VARCHAR(128),
		input_tokens INT DEFAULT 0,
		output_tokens INT DEFAULT 0,
		cache_tokens INT DEFAULT 0,
		cost_usd DECIMAL(10,6) DEFAULT 0,
		duration_ms INT DEFAULT 0,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		INDEX idx_scope_date (scope, created_at),
		INDEX idx_worker (worker_id, created_at)
	)`)
}

func (b *Budget) loadTodaySpend() {
	if b.db == nil {
		return
	}
	var total float64
	b.db.QueryRow(
		`SELECT COALESCE(SUM(cost_usd), 0) FROM neo_costs WHERE created_at >= ?`,
		b.todayDate).Scan(&total)
	b.mu.Lock()
	b.todaySpend = total
	b.mu.Unlock()
}

// CanSpend checks if spending amount is within budget for the given work type.
// Returns false if budget would be exceeded.
func (b *Budget) CanSpend(workType string, estimatedUSD float64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()

	// Check daily reset
	today := time.Now().UTC().Format("2006-01-02")
	if today != b.todayDate {
		b.todaySpend = 0
		b.todayDate = today
		b.loadTodaySpend()
	}

	// Global daily limit
	if b.GlobalDailyUSD > 0 && b.todaySpend+estimatedUSD > b.GlobalDailyUSD {
		log.Printf("[neo] budget: daily limit reached ($%.2f / $%.2f)", b.todaySpend, b.GlobalDailyUSD)
		return false
	}

	// Per-type limit
	var typeLimit float64
	switch workType {
	case "investigate":
		typeLimit = b.PerInvestigationUSD
	case "hunt":
		typeLimit = b.PerHuntUSD
	case "review":
		typeLimit = b.PerReviewUSD
	}
	if typeLimit > 0 && estimatedUSD > typeLimit {
		return false
	}

	return true
}

// Record logs a cost event.
func (b *Budget) Record(ctx context.Context, cost CostRecord) {
	b.mu.Lock()
	b.todaySpend += cost.CostUSD
	b.mu.Unlock()

	if b.db == nil {
		return
	}

	b.db.ExecContext(ctx,
		`INSERT INTO neo_costs (worker_id, work_item_id, work_type, scope, llm_provider, llm_model, input_tokens, output_tokens, cache_tokens, cost_usd, duration_ms)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		cost.WorkerID, cost.WorkItemID, cost.WorkType, cost.Scope,
		cost.LLMProvider, cost.LLMModel,
		cost.InputTokens, cost.OutputTokens, cost.CacheTokens,
		cost.CostUSD, cost.DurationMS)
}

// TodaySpend returns today's total spend.
func (b *Budget) TodaySpend() float64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.todaySpend
}

// Remaining returns remaining daily budget.
func (b *Budget) Remaining() float64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.GlobalDailyUSD <= 0 {
		return -1 // unlimited
	}
	return b.GlobalDailyUSD - b.todaySpend
}

// CostsByScope returns spending breakdown by scope for a time range.
func (b *Budget) CostsByScope(ctx context.Context, since time.Time) (map[string]float64, error) {
	if b.db == nil {
		return nil, fmt.Errorf("no database configured")
	}

	rows, err := b.db.QueryContext(ctx,
		`SELECT scope, SUM(cost_usd) FROM neo_costs WHERE created_at >= ? GROUP BY scope ORDER BY SUM(cost_usd) DESC`,
		since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := make(map[string]float64)
	for rows.Next() {
		var scope string
		var total float64
		rows.Scan(&scope, &total)
		result[scope] = total
	}
	return result, nil
}

// CostsByModel returns spending breakdown by LLM model.
func (b *Budget) CostsByModel(ctx context.Context, since time.Time) (map[string]float64, error) {
	if b.db == nil {
		return nil, fmt.Errorf("no database configured")
	}

	rows, err := b.db.QueryContext(ctx,
		`SELECT llm_model, SUM(cost_usd) FROM neo_costs WHERE created_at >= ? GROUP BY llm_model ORDER BY SUM(cost_usd) DESC`,
		since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := make(map[string]float64)
	for rows.Next() {
		var model string
		var total float64
		rows.Scan(&model, &total)
		result[model] = total
	}
	return result, nil
}

// CostRecord is a single LLM cost event.
type CostRecord struct {
	WorkerID     string
	WorkItemID   string
	WorkType     string
	Scope        string
	LLMProvider  string
	LLMModel     string
	InputTokens  int
	OutputTokens int
	CacheTokens  int
	CostUSD      float64
	DurationMS   int
}
