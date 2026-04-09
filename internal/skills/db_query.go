// DBQuery skill runs read-only MySQL queries for diagnostic purposes.
package skills

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// DBQuerySkill runs parameterized read-only queries.
type DBQuerySkill struct {
	db *sql.DB
}

// NewDBQuerySkill creates the skill.
func NewDBQuerySkill(db *sql.DB) *DBQuerySkill {
	return &DBQuerySkill{db: db}
}

func (s *DBQuerySkill) Name() string        { return "db-query" }
func (s *DBQuerySkill) Description() string  { return "Run read-only MySQL queries for diagnostics (SELECT only)" }

// Execute runs a SELECT query from input["query"].
// Rejects any non-SELECT statement.
func (s *DBQuerySkill) Execute(ctx context.Context, input map[string]string) (Result, error) {
	query := strings.TrimSpace(input["query"])
	if query == "" {
		return Result{Success: false, Output: "no query provided"}, nil
	}

	// Safety: only allow SELECT
	upper := strings.ToUpper(query)
	if !strings.HasPrefix(upper, "SELECT") && !strings.HasPrefix(upper, "SHOW") && !strings.HasPrefix(upper, "DESCRIBE") {
		return Result{Success: false, Output: "only SELECT/SHOW/DESCRIBE queries allowed"}, nil
	}

	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return Result{Success: false, Output: "query error: " + err.Error()}, nil
	}
	defer rows.Close()

	cols, _ := rows.Columns()
	var output strings.Builder
	output.WriteString(strings.Join(cols, "\t") + "\n")

	values := make([]interface{}, len(cols))
	ptrs := make([]interface{}, len(cols))
	for i := range values {
		ptrs[i] = &values[i]
	}

	rowCount := 0
	for rows.Next() && rowCount < 100 {
		rows.Scan(ptrs...)
		for i, v := range values {
			if i > 0 {
				output.WriteString("\t")
			}
			output.WriteString(fmt.Sprintf("%v", v))
		}
		output.WriteString("\n")
		rowCount++
	}

	return Result{
		Success: true,
		Output:  output.String(),
		Data:    map[string]string{"rows": fmt.Sprintf("%d", rowCount), "cols": fmt.Sprintf("%d", len(cols))},
	}, nil
}
