// Package audit provides proactive code and infrastructure inspection.
package audit

import (
	"bufio"
	"context"
	"database/sql"
	"fmt"
	"os"
	"regexp"
	"strings"
)

// SchemaDiff compares tools/sql/schema.sql against the live database.
// Returns tables/columns that exist in schema.sql but not in live DB (missing)
// and those in live DB but not in schema.sql (extra).
func SchemaDiff(ctx context.Context, db *sql.DB, schemaPath string) (missing, extra []string, err error) {
	// Parse CREATE TABLE statements from schema.sql
	fileTables, err := parseSchemaFile(schemaPath)
	if err != nil {
		return nil, nil, fmt.Errorf("parse schema: %w", err)
	}

	// Get live tables
	liveTables := make(map[string]bool)
	rows, err := db.QueryContext(ctx, "SELECT table_name FROM information_schema.tables WHERE table_schema = DATABASE()")
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		rows.Scan(&name)
		liveTables[name] = true
	}

	// Compare
	for table := range fileTables {
		if !liveTables[table] {
			missing = append(missing, table)
		}
	}
	for table := range liveTables {
		if !fileTables[table] {
			extra = append(extra, table)
		}
	}

	return missing, extra, nil
}

// parseSchemaFile extracts table names from CREATE TABLE statements.
func parseSchemaFile(path string) (map[string]bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	tables := make(map[string]bool)
	re := regexp.MustCompile(`(?i)CREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?` + "`?" + `(\w+)` + "`?")

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		matches := re.FindStringSubmatch(scanner.Text())
		if len(matches) >= 2 {
			tables[strings.ToLower(matches[1])] = true
		}
	}

	return tables, scanner.Err()
}
