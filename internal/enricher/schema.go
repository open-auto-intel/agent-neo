// Schema enricher — discovers database tables, columns, types, constraints, indexes.
// Creates micro-level entities (table:*, column:*) in the knowledge graph.
package enricher

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/open-auto-intel/agent-neo/internal/correlate"
)

// SchemaEnricher discovers database schemas and creates column/table entities.
type SchemaEnricher struct {
	db     *sql.DB
	dbName string
	dbType string // mysql, postgres
}

// NewSchemaEnricher creates a schema enricher.
func NewSchemaEnricher(db *sql.DB, dbName, dbType string) *SchemaEnricher {
	return &SchemaEnricher{db: db, dbName: dbName, dbType: dbType}
}

func (e *SchemaEnricher) Name() string           { return "schema" }
func (e *SchemaEnricher) Interval() time.Duration { return 24 * time.Hour }

func (e *SchemaEnricher) Enrich(ctx context.Context) (*EnrichmentResult, error) {
	var result EnrichmentResult

	tables, err := e.discoverTables(ctx)
	if err != nil {
		return nil, err
	}

	for _, table := range tables {
		// Table entity
		tableID := fmt.Sprintf("table:%s.%s", e.dbName, table.Name)
		tableEntity := correlate.Entity{
			ID:   tableID,
			Type: "table",
			Name: table.Name,
			Source: "schema-enricher",
			Metadata: map[string]string{
				"database": e.dbName,
				"engine":   e.dbType,
				"rows":     fmt.Sprintf("%d", table.RowCount),
				"size_mb":  fmt.Sprintf("%.1f", table.SizeMB),
			},
			Dependencies: []string{fmt.Sprintf("database:%s", e.dbName)},
			UpdatedAt:    time.Now(),
		}
		result.Entities = append(result.Entities, tableEntity)

		// Column entities
		columns, err := e.discoverColumns(ctx, table.Name)
		if err != nil {
			continue
		}

		for _, col := range columns {
			colID := fmt.Sprintf("column:%s.%s.%s", e.dbName, table.Name, col.Name)
			colEntity := correlate.Entity{
				ID:   colID,
				Type: "column",
				Name: col.Name,
				Source: "schema-enricher",
				Metadata: map[string]string{
					"data_type":  col.DataType,
					"nullable":   fmt.Sprintf("%v", col.Nullable),
					"indexed":    fmt.Sprintf("%v", col.Indexed),
					"max_length": col.MaxLength,
					"table":      table.Name,
				},
				Dependencies: []string{tableID},
				UpdatedAt:    time.Now(),
			}
			result.Entities = append(result.Entities, colEntity)
		}
	}

	return &result, nil
}

type tableInfo struct {
	Name     string
	RowCount int64
	SizeMB   float64
}

type columnInfo struct {
	Name      string
	DataType  string
	MaxLength string
	Nullable  bool
	Indexed   bool
}

func (e *SchemaEnricher) discoverTables(ctx context.Context) ([]tableInfo, error) {
	var query string
	switch e.dbType {
	case "mysql":
		query = `SELECT table_name, table_rows, ROUND((data_length + index_length) / 1024 / 1024, 1)
				 FROM information_schema.tables WHERE table_schema = ? ORDER BY data_length + index_length DESC LIMIT 100`
	case "postgres":
		query = `SELECT relname, n_live_tup, pg_total_relation_size(relid)::float / 1024 / 1024
				 FROM pg_stat_user_tables ORDER BY pg_total_relation_size(relid) DESC LIMIT 100`
	default:
		return nil, fmt.Errorf("unsupported db type: %s", e.dbType)
	}

	args := []interface{}{}
	if e.dbType == "mysql" {
		args = append(args, e.dbName)
	}

	rows, err := e.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tables []tableInfo
	for rows.Next() {
		var t tableInfo
		rows.Scan(&t.Name, &t.RowCount, &t.SizeMB)
		tables = append(tables, t)
	}
	return tables, nil
}

func (e *SchemaEnricher) discoverColumns(ctx context.Context, table string) ([]columnInfo, error) {
	var query string
	switch e.dbType {
	case "mysql":
		query = `SELECT column_name, column_type, COALESCE(character_maximum_length, ''), is_nullable = 'YES',
				 column_key != '' FROM information_schema.columns WHERE table_schema = ? AND table_name = ? ORDER BY ordinal_position`
	case "postgres":
		query = `SELECT a.attname, format_type(a.atttypid, a.atttypmod),
				 COALESCE(a.atttypmod::text, ''), NOT a.attnotnull,
				 EXISTS(SELECT 1 FROM pg_index i WHERE i.indrelid = a.attrelid AND a.attnum = ANY(i.indkey))
				 FROM pg_attribute a JOIN pg_class c ON a.attrelid = c.oid
				 WHERE c.relname = ? AND a.attnum > 0 AND NOT a.attisdropped ORDER BY a.attnum`
	default:
		return nil, fmt.Errorf("unsupported db type: %s", e.dbType)
	}

	args := []interface{}{}
	if e.dbType == "mysql" {
		args = append(args, e.dbName, table)
	} else {
		args = append(args, table)
	}

	rows, err := e.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var columns []columnInfo
	for rows.Next() {
		var c columnInfo
		rows.Scan(&c.Name, &c.DataType, &c.MaxLength, &c.Nullable, &c.Indexed)
		columns = append(columns, c)
	}
	return columns, nil
}
