package databridge

import (
	"fmt"
	"strings"
	"time"
)

// SyncPlan is the human-reviewable plan for bridging a data gap.
type SyncPlan struct {
	Table       string
	SourceEnv   string
	TargetEnv   string
	Comparison  *TableComparison
	Actions     []SyncAction
	GeneratedAt time.Time
	Script      string // generated SQL
}

// SyncAction is a single step in the sync plan.
type SyncAction struct {
	Type        string // add_column, generate_data, backfill_nulls, extend_date_range
	Description string
	SQL         string
	RowsAffected int64
	Risk        string // low, medium, high
}

// GenerateSyncPlan creates a human-reviewable sync plan from a comparison.
// Does NOT execute anything — outputs SQL for human review.
func GenerateSyncPlan(comp *TableComparison) *SyncPlan {
	plan := &SyncPlan{
		Table:       comp.Table,
		SourceEnv:   comp.SourceEnv,
		TargetEnv:   comp.TargetEnv,
		Comparison:  comp,
		GeneratedAt: time.Now(),
	}

	// Schema fixes (missing columns)
	for _, col := range comp.MissingColumns {
		switch col.Issue {
		case "missing":
			plan.Actions = append(plan.Actions, SyncAction{
				Type:        "add_column",
				Description: fmt.Sprintf("Add missing column %s (%s)", col.Column, col.SourceType),
				SQL:         fmt.Sprintf("ALTER TABLE `%s` ADD COLUMN `%s` %s;", comp.Table, col.Column, col.SourceType),
				Risk:        "low",
			})
		case "type_mismatch":
			plan.Actions = append(plan.Actions, SyncAction{
				Type:        "alter_column",
				Description: fmt.Sprintf("Column %s type mismatch: source=%s target=%s", col.Column, col.SourceType, col.TargetType),
				SQL:         fmt.Sprintf("-- MANUAL REVIEW: ALTER TABLE `%s` MODIFY COLUMN `%s` %s;\n-- Current type: %s", comp.Table, col.Column, col.SourceType, col.TargetType),
				Risk:        "high",
			})
		}
	}

	// Data generation for missing values
	for _, gap := range comp.DataGaps {
		if gap.Issue == "missing_value" {
			plan.Actions = append(plan.Actions, SyncAction{
				Type:        "generate_data",
				Description: fmt.Sprintf("Generate rows with %s=%s (%d in source, 0 in target)", gap.Column, gap.Value, gap.SourceCount),
				SQL:         generateInsertSample(comp.Table, gap.Column, gap.Value, minInt64(gap.SourceCount, 100)),
				RowsAffected: minInt64(gap.SourceCount, 100),
				Risk:        "medium",
			})
		}
	}

	// Date range extension
	if comp.DateRange.TargetStale {
		plan.Actions = append(plan.Actions, SyncAction{
			Type:        "extend_date_range",
			Description: fmt.Sprintf("Target data is %d days stale (source max: %s, target max: %s)", comp.DateRange.StaleDays, comp.DateRange.SourceMax, comp.DateRange.TargetMax),
			SQL:         fmt.Sprintf("-- Generate synthetic data for date range %s to %s\n-- Use the data profile from existing target rows as a template", comp.DateRange.TargetMax, comp.DateRange.SourceMax),
			RowsAffected: comp.RowDelta,
			Risk:        "medium",
		})
	}

	// Edge case backfills
	for _, edge := range comp.EdgeCases {
		plan.Actions = append(plan.Actions, SyncAction{
			Type:        "backfill_edge_case",
			Description: edge.Description,
			SQL:         fmt.Sprintf("-- Backfill edge case: %s\n-- Source has %d rows matching this pattern\n-- Query: %s", edge.Description, edge.SourceCount, edge.Query),
			RowsAffected: minInt64(edge.SourceCount, 50),
			Risk:        "low",
		})
	}

	// Row count gap (if significant)
	if comp.RowDelta > 1000 && len(plan.Actions) == 0 {
		ratio := float64(comp.TargetRows) / float64(comp.SourceRows) * 100
		plan.Actions = append(plan.Actions, SyncAction{
			Type:        "generate_bulk",
			Description: fmt.Sprintf("Target has %.0f%% of source rows (%d vs %d)", ratio, comp.TargetRows, comp.SourceRows),
			SQL:         fmt.Sprintf("-- Target needs ~%d more rows to match source data volume\n-- Generate synthetic data matching source distribution profile", comp.RowDelta),
			RowsAffected: comp.RowDelta,
			Risk:        "medium",
		})
	}

	// Build the combined script
	plan.Script = plan.buildScript()

	return plan
}

func (p *SyncPlan) buildScript() string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("-- Data Bridge Sync Script\n"))
	b.WriteString(fmt.Sprintf("-- Table: %s\n", p.Table))
	b.WriteString(fmt.Sprintf("-- Source: %s → Target: %s\n", p.SourceEnv, p.TargetEnv))
	b.WriteString(fmt.Sprintf("-- Generated: %s by Agent Neo\n", p.GeneratedAt.Format("2006-01-02 15:04")))
	b.WriteString(fmt.Sprintf("-- REVIEW BEFORE EXECUTING\n\n"))

	b.WriteString("START TRANSACTION;\n\n")

	for i, action := range p.Actions {
		b.WriteString(fmt.Sprintf("-- Step %d: %s [risk: %s]\n", i+1, action.Description, action.Risk))
		b.WriteString(action.SQL)
		b.WriteString("\n\n")
	}

	b.WriteString("-- Verify counts after sync:\n")
	b.WriteString(fmt.Sprintf("SELECT COUNT(*) as row_count FROM `%s`;\n\n", p.Table))
	b.WriteString("-- COMMIT or ROLLBACK after review:\n")
	b.WriteString("-- COMMIT;\n")
	b.WriteString("-- ROLLBACK;\n")

	return b.String()
}

// Format produces a human-readable sync plan.
func (p *SyncPlan) Format() string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("## Data Bridge: %s (%s → %s)\n\n", p.Table, p.SourceEnv, p.TargetEnv))

	if p.Comparison.RowDelta != 0 {
		b.WriteString(fmt.Sprintf("Row count: source=%d target=%d (delta: %d)\n", p.Comparison.SourceRows, p.Comparison.TargetRows, p.Comparison.RowDelta))
	}

	if len(p.Actions) == 0 {
		b.WriteString("No sync actions needed — environments are aligned.\n")
		return b.String()
	}

	b.WriteString(fmt.Sprintf("\n%d actions planned:\n\n", len(p.Actions)))

	for i, action := range p.Actions {
		risk := action.Risk
		b.WriteString(fmt.Sprintf("  %d. [%s] %s", i+1, risk, action.Description))
		if action.RowsAffected > 0 {
			b.WriteString(fmt.Sprintf(" (~%d rows)", action.RowsAffected))
		}
		b.WriteString("\n")
	}

	b.WriteString(fmt.Sprintf("\nScript saved to: %s-sync.sql\n", p.Table))
	b.WriteString("Review the script before executing. Human approval required.\n")

	return b.String()
}

// FormatAllPlans formats multiple sync plans.
func FormatAllPlans(plans []*SyncPlan) string {
	if len(plans) == 0 {
		return "Environments are aligned — no data gaps detected."
	}

	var b strings.Builder
	b.WriteString(fmt.Sprintf("# Data Bridge Report\n\n"))
	b.WriteString(fmt.Sprintf("%d tables with data gaps:\n\n", len(plans)))

	totalActions := 0
	for _, p := range plans {
		totalActions += len(p.Actions)
		b.WriteString(p.Format())
		b.WriteString("\n---\n\n")
	}

	b.WriteString(fmt.Sprintf("Total: %d tables, %d actions. All require human review.\n", len(plans), totalActions))

	return b.String()
}

func generateInsertSample(table, column, value string, count int64) string {
	return fmt.Sprintf(
		"-- Generate %d rows with %s = '%s'\n"+
			"-- Template: copy structure from existing rows, set %s = '%s'\n"+
			"INSERT INTO `%s` SELECT * FROM `%s` WHERE `%s` != '%s' LIMIT %d;\n"+
			"-- Then UPDATE the inserted rows: UPDATE `%s` SET `%s` = '%s' WHERE id IN (SELECT id FROM ... LIMIT %d);",
		count, column, value, column, value,
		table, table, column, value, count,
		table, column, value, count)
}

func minInt64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}
