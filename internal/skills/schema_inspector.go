// SchemaInspector skill — inspect MySQL schema, compare to schema.sql,
// find unused columns, check replication status.
package skills

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

type SchemaInspectorSkill struct {
	db *sql.DB
}

func NewSchemaInspectorSkill(db *sql.DB) *SchemaInspectorSkill {
	return &SchemaInspectorSkill{db: db}
}

func (s *SchemaInspectorSkill) Name() string        { return "schema-inspector" }
func (s *SchemaInspectorSkill) Description() string  { return "Inspect MySQL schema — table list, column details, replication status, table sizes" }

func (s *SchemaInspectorSkill) Execute(ctx context.Context, input map[string]string) (Result, error) {
	op := input["op"]
	switch op {
	case "tables":
		return s.listTables(ctx)
	case "columns":
		return s.listColumns(ctx, input["table"])
	case "replication":
		return s.replicationStatus(ctx)
	case "sizes":
		return s.tableSizes(ctx)
	case "variables":
		return s.mysqlVariables(ctx, input["pattern"])
	default:
		return Result{Success: false, Output: "op must be: tables, columns, replication, sizes, variables"}, nil
	}
}

func (s *SchemaInspectorSkill) listTables(ctx context.Context) (Result, error) {
	rows, err := s.db.QueryContext(ctx, "SHOW TABLES")
	if err != nil {
		return Result{Success: false, Output: err.Error()}, nil
	}
	defer rows.Close()

	var sb strings.Builder
	count := 0
	for rows.Next() {
		var name string
		rows.Scan(&name)
		sb.WriteString(name + "\n")
		count++
	}

	return Result{Success: true, Output: sb.String(), Data: map[string]string{"count": fmt.Sprintf("%d", count)}}, nil
}

func (s *SchemaInspectorSkill) listColumns(ctx context.Context, table string) (Result, error) {
	if table == "" {
		return Result{Success: false, Output: "table name required"}, nil
	}
	rows, err := s.db.QueryContext(ctx, "DESCRIBE "+table)
	if err != nil {
		return Result{Success: false, Output: err.Error()}, nil
	}
	defer rows.Close()

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Columns for %s:\n", table))
	for rows.Next() {
		var field, colType, null, key, extra string
		var def sql.NullString
		rows.Scan(&field, &colType, &null, &key, &def, &extra)
		sb.WriteString(fmt.Sprintf("  %-30s %-20s null=%s key=%s\n", field, colType, null, key))
	}

	return Result{Success: true, Output: sb.String()}, nil
}

func (s *SchemaInspectorSkill) replicationStatus(ctx context.Context) (Result, error) {
	rows, err := s.db.QueryContext(ctx, "SHOW REPLICA STATUS")
	if err != nil {
		// Might be master — try SHOW MASTER STATUS
		rows2, err2 := s.db.QueryContext(ctx, "SHOW MASTER STATUS")
		if err2 != nil {
			return Result{Success: true, Output: "Not a replica and no master status available"}, nil
		}
		defer rows2.Close()
		cols, _ := rows2.Columns()
		return Result{Success: true, Output: "Master node (columns: " + strings.Join(cols, ", ") + ")"}, nil
	}
	defer rows.Close()

	cols, _ := rows.Columns()
	values := make([]interface{}, len(cols))
	ptrs := make([]interface{}, len(cols))
	for i := range values {
		ptrs[i] = &values[i]
	}

	var sb strings.Builder
	if rows.Next() {
		rows.Scan(ptrs...)
		for i, col := range cols {
			if values[i] != nil {
				sb.WriteString(fmt.Sprintf("%-35s %v\n", col, values[i]))
			}
		}
	}

	return Result{Success: true, Output: sb.String()}, nil
}

func (s *SchemaInspectorSkill) tableSizes(ctx context.Context) (Result, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT table_name,
			ROUND(data_length / 1024 / 1024, 2) AS data_mb,
			ROUND(index_length / 1024 / 1024, 2) AS index_mb,
			table_rows
		FROM information_schema.tables
		WHERE table_schema = DATABASE()
		ORDER BY data_length DESC
		LIMIT 20`)
	if err != nil {
		return Result{Success: false, Output: err.Error()}, nil
	}
	defer rows.Close()

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("%-35s %10s %10s %12s\n", "Table", "Data MB", "Index MB", "Rows"))
	sb.WriteString(strings.Repeat("-", 70) + "\n")
	for rows.Next() {
		var name string
		var dataMB, indexMB float64
		var rowCount int64
		rows.Scan(&name, &dataMB, &indexMB, &rowCount)
		sb.WriteString(fmt.Sprintf("%-35s %10.2f %10.2f %12d\n", name, dataMB, indexMB, rowCount))
	}

	return Result{Success: true, Output: sb.String()}, nil
}

func (s *SchemaInspectorSkill) mysqlVariables(ctx context.Context, pattern string) (Result, error) {
	if pattern == "" {
		pattern = "%"
	}
	rows, err := s.db.QueryContext(ctx, "SHOW VARIABLES LIKE ?", pattern)
	if err != nil {
		return Result{Success: false, Output: err.Error()}, nil
	}
	defer rows.Close()

	var sb strings.Builder
	for rows.Next() {
		var name, value string
		rows.Scan(&name, &value)
		sb.WriteString(fmt.Sprintf("%-40s %s\n", name, value))
	}

	return Result{Success: true, Output: sb.String()}, nil
}
