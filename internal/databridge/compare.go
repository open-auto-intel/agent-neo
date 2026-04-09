// Package databridge detects and bridges data gaps between environments.
// Compares schemas, row counts, column cardinality, date ranges, and edge cases
// between prod and staging/dev. Generates synthetic data scripts to fill gaps.
// Human-in-the-loop for all data operations.
package databridge

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// EnvDB is a database connection to a specific environment.
type EnvDB struct {
	Name string // "production", "staging", "dev"
	DB   *sql.DB
}

// TableComparison is the diff between a table across two environments.
type TableComparison struct {
	Table           string
	SourceEnv       string
	TargetEnv       string
	SourceRows      int64
	TargetRows      int64
	RowDelta        int64
	MissingColumns  []ColumnDiff
	DataGaps        []DataGap
	DateRange       DateRangeDiff
	EdgeCases       []EdgeCase
}

// ColumnDiff is a column that exists in source but not target (or differs).
type ColumnDiff struct {
	Column     string
	SourceType string
	TargetType string // empty = missing in target
	Issue      string // "missing", "type_mismatch", "nullable_diff"
}

// DataGap is a specific data shape that exists in source but not target.
type DataGap struct {
	Column    string
	Value     string
	SourceCount int64
	TargetCount int64
	Issue     string // "missing_value", "sparse", "zero_coverage"
}

// DateRangeDiff compares data freshness.
type DateRangeDiff struct {
	Column       string
	SourceMin    string
	SourceMax    string
	TargetMin    string
	TargetMax    string
	TargetStale  bool   // target's max date is significantly older
	StaleDays    int
}

// EdgeCase is a data pattern found in source but absent in target.
type EdgeCase struct {
	Description string
	Column      string
	SourceCount int64
	Query       string // SQL to check for this edge case
}

// Compare analyzes a table across two environments.
func Compare(ctx context.Context, source, target EnvDB, table string) (*TableComparison, error) {
	comp := &TableComparison{
		Table:     table,
		SourceEnv: source.Name,
		TargetEnv: target.Name,
	}

	// Row counts
	comp.SourceRows = countRows(ctx, source.DB, table)
	comp.TargetRows = countRows(ctx, target.DB, table)
	comp.RowDelta = comp.SourceRows - comp.TargetRows

	// Schema comparison
	srcCols := describeColumns(ctx, source.DB, table)
	tgtCols := describeColumns(ctx, target.DB, table)
	comp.MissingColumns = diffColumns(srcCols, tgtCols)

	// Data distribution comparison
	comp.DataGaps = compareDistributions(ctx, source.DB, target.DB, table, srcCols)

	// Date range comparison
	comp.DateRange = compareDateRanges(ctx, source.DB, target.DB, table, srcCols)

	// Edge cases
	comp.EdgeCases = findMissingEdgeCases(ctx, source.DB, target.DB, table, srcCols)

	return comp, nil
}

// CompareAll compares all shared tables between two environments.
func CompareAll(ctx context.Context, source, target EnvDB) ([]*TableComparison, error) {
	tables := sharedTables(ctx, source.DB, target.DB)

	var comparisons []*TableComparison
	for _, table := range tables {
		comp, err := Compare(ctx, source, target, table)
		if err != nil {
			continue
		}
		// Only include tables with meaningful differences
		if comp.RowDelta != 0 || len(comp.MissingColumns) > 0 || len(comp.DataGaps) > 0 || comp.DateRange.TargetStale {
			comparisons = append(comparisons, comp)
		}
	}

	return comparisons, nil
}

type columnInfo struct {
	Name     string
	Type     string
	Nullable bool
	IsDate   bool
}

func countRows(ctx context.Context, db *sql.DB, table string) int64 {
	var count int64
	db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&count)
	return count
}

func describeColumns(ctx context.Context, db *sql.DB, table string) []columnInfo {
	rows, err := db.QueryContext(ctx,
		"SELECT column_name, column_type, is_nullable FROM information_schema.columns WHERE table_name = ? ORDER BY ordinal_position", table)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var cols []columnInfo
	for rows.Next() {
		var c columnInfo
		var nullable string
		rows.Scan(&c.Name, &c.Type, &nullable)
		c.Nullable = nullable == "YES"
		c.IsDate = strings.Contains(strings.ToLower(c.Type), "date") || strings.Contains(strings.ToLower(c.Type), "time")
		cols = append(cols, c)
	}
	return cols
}

func diffColumns(source, target []columnInfo) []ColumnDiff {
	targetMap := make(map[string]columnInfo)
	for _, c := range target {
		targetMap[c.Name] = c
	}

	var diffs []ColumnDiff
	for _, src := range source {
		tgt, exists := targetMap[src.Name]
		if !exists {
			diffs = append(diffs, ColumnDiff{
				Column: src.Name, SourceType: src.Type, Issue: "missing",
			})
		} else if src.Type != tgt.Type {
			diffs = append(diffs, ColumnDiff{
				Column: src.Name, SourceType: src.Type, TargetType: tgt.Type, Issue: "type_mismatch",
			})
		} else if src.Nullable != tgt.Nullable {
			diffs = append(diffs, ColumnDiff{
				Column: src.Name, SourceType: src.Type, TargetType: tgt.Type, Issue: "nullable_diff",
			})
		}
	}
	return diffs
}

func compareDistributions(ctx context.Context, srcDB, tgtDB *sql.DB, table string, cols []columnInfo) []DataGap {
	var gaps []DataGap

	for _, col := range cols {
		// Skip large text/blob columns
		lower := strings.ToLower(col.Type)
		if strings.Contains(lower, "text") || strings.Contains(lower, "blob") {
			continue
		}

		// Get distinct values from source (top 20 by count)
		srcDist := getDistribution(ctx, srcDB, table, col.Name, 20)
		tgtDist := getDistribution(ctx, tgtDB, table, col.Name, 20)

		tgtMap := make(map[string]int64)
		for _, d := range tgtDist {
			tgtMap[d.Value] = d.Count
		}

		for _, d := range srcDist {
			tgtCount := tgtMap[d.Value]
			if tgtCount == 0 && d.Count > 10 {
				gaps = append(gaps, DataGap{
					Column:      col.Name,
					Value:       d.Value,
					SourceCount: d.Count,
					TargetCount: 0,
					Issue:       "missing_value",
				})
			} else if tgtCount > 0 && float64(tgtCount)/float64(d.Count) < 0.1 {
				gaps = append(gaps, DataGap{
					Column:      col.Name,
					Value:       d.Value,
					SourceCount: d.Count,
					TargetCount: tgtCount,
					Issue:       "sparse",
				})
			}
		}
	}

	return gaps
}

type distEntry struct {
	Value string
	Count int64
}

func getDistribution(ctx context.Context, db *sql.DB, table, column string, limit int) []distEntry {
	query := fmt.Sprintf("SELECT CAST(`%s` AS CHAR), COUNT(*) FROM `%s` GROUP BY 1 ORDER BY 2 DESC LIMIT %d",
		column, table, limit)
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var entries []distEntry
	for rows.Next() {
		var e distEntry
		rows.Scan(&e.Value, &e.Count)
		entries = append(entries, e)
	}
	return entries
}

func compareDateRanges(ctx context.Context, srcDB, tgtDB *sql.DB, table string, cols []columnInfo) DateRangeDiff {
	for _, col := range cols {
		if !col.IsDate {
			continue
		}

		diff := DateRangeDiff{Column: col.Name}
		srcDB.QueryRowContext(ctx, fmt.Sprintf("SELECT MIN(`%s`), MAX(`%s`) FROM `%s`", col.Name, col.Name, table)).
			Scan(&diff.SourceMin, &diff.SourceMax)
		tgtDB.QueryRowContext(ctx, fmt.Sprintf("SELECT MIN(`%s`), MAX(`%s`) FROM `%s`", col.Name, col.Name, table)).
			Scan(&diff.TargetMin, &diff.TargetMax)

		if diff.SourceMax != "" && diff.TargetMax != "" && diff.SourceMax > diff.TargetMax {
			diff.TargetStale = true
			// Rough day calculation
			var staleDays int
			srcDB.QueryRowContext(ctx, fmt.Sprintf(
				"SELECT DATEDIFF(MAX(`%s`), (SELECT MAX(`%s`) FROM `%s`)) FROM `%s`",
				col.Name, col.Name, table, table)).Scan(&staleDays)
			diff.StaleDays = staleDays
		}

		return diff // return first date column found
	}
	return DateRangeDiff{}
}

func findMissingEdgeCases(ctx context.Context, srcDB, tgtDB *sql.DB, table string, cols []columnInfo) []EdgeCase {
	var edges []EdgeCase

	for _, col := range cols {
		if !col.Nullable {
			continue
		}

		// Check NULLs in source vs target
		var srcNulls, tgtNulls int64
		srcDB.QueryRowContext(ctx, fmt.Sprintf("SELECT COUNT(*) FROM `%s` WHERE `%s` IS NULL", table, col.Name)).Scan(&srcNulls)
		tgtDB.QueryRowContext(ctx, fmt.Sprintf("SELECT COUNT(*) FROM `%s` WHERE `%s` IS NULL", table, col.Name)).Scan(&tgtNulls)

		if srcNulls > 0 && tgtNulls == 0 {
			edges = append(edges, EdgeCase{
				Description: fmt.Sprintf("NULL values in %s.%s exist in %s (%d) but not target", table, col.Name, "source", srcNulls),
				Column:      col.Name,
				SourceCount: srcNulls,
				Query:       fmt.Sprintf("SELECT * FROM `%s` WHERE `%s` IS NULL LIMIT 5", table, col.Name),
			})
		}

		// Check empty strings
		if strings.Contains(strings.ToLower(col.Type), "char") || strings.Contains(strings.ToLower(col.Type), "text") {
			var srcEmpty, tgtEmpty int64
			srcDB.QueryRowContext(ctx, fmt.Sprintf("SELECT COUNT(*) FROM `%s` WHERE `%s` = ''", table, col.Name)).Scan(&srcEmpty)
			tgtDB.QueryRowContext(ctx, fmt.Sprintf("SELECT COUNT(*) FROM `%s` WHERE `%s` = ''", table, col.Name)).Scan(&tgtEmpty)

			if srcEmpty > 100 && tgtEmpty == 0 {
				edges = append(edges, EdgeCase{
					Description: fmt.Sprintf("Empty strings in %s.%s (%d in source, 0 in target)", table, col.Name, srcEmpty),
					Column:      col.Name,
					SourceCount: srcEmpty,
				})
			}
		}
	}

	return edges
}

func sharedTables(ctx context.Context, db1, db2 *sql.DB) []string {
	t1 := listTables(ctx, db1)
	t2Set := make(map[string]bool)
	for _, t := range listTables(ctx, db2) {
		t2Set[t] = true
	}

	var shared []string
	for _, t := range t1 {
		if t2Set[t] {
			shared = append(shared, t)
		}
	}
	return shared
}

func listTables(ctx context.Context, db *sql.DB) []string {
	rows, err := db.QueryContext(ctx, "SHOW TABLES")
	if err != nil {
		return nil
	}
	defer rows.Close()

	var tables []string
	for rows.Next() {
		var t string
		rows.Scan(&t)
		tables = append(tables, t)
	}
	return tables
}
