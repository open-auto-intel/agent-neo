// Code enricher — discovers service dependencies, SQL table references, API endpoints
// by scanning source code. Creates micro-level entities and relationships.
package enricher

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/open-auto-intel/agent-neo/internal/correlate"
)

// CodeEnricher scans source code for dependency and schema references.
type CodeEnricher struct {
	serviceDirs map[string]string // service name → directory
}

// NewCodeEnricher creates a code enricher.
func NewCodeEnricher(serviceDirs map[string]string) *CodeEnricher {
	return &CodeEnricher{serviceDirs: serviceDirs}
}

func (e *CodeEnricher) Name() string           { return "code" }
func (e *CodeEnricher) Interval() time.Duration { return 6 * time.Hour }

func (e *CodeEnricher) Enrich(ctx context.Context) (*EnrichmentResult, error) {
	var result EnrichmentResult

	for service, dir := range e.serviceDirs {
		serviceID := "service:" + service

		// Scan for SQL table references
		tables := e.findSQLTables(dir)
		for _, table := range tables {
			// Create reads_from / writes_to relationships
			result.Entities = append(result.Entities, correlate.Entity{
				ID:     serviceID,
				Type:   "service",
				Name:   service,
				Source: "code-enricher",
				Dependencies: []string{"table:" + table},
				UpdatedAt: time.Now(),
			})
		}

		// Scan for HTTP client calls (service → service dependencies)
		deps := e.findHTTPDependencies(dir)
		for _, dep := range deps {
			result.Entities = append(result.Entities, correlate.Entity{
				ID:     serviceID,
				Type:   "service",
				Name:   service,
				Source: "code-enricher",
				Dependencies: []string{"service:" + dep},
				UpdatedAt: time.Now(),
			})
		}

		// Scan for config references
		configs := e.findConfigReferences(dir)
		for _, cfg := range configs {
			result.Entities = append(result.Entities, correlate.Entity{
				ID:   "config_key:" + service + "." + cfg,
				Type: "config_key",
				Name: cfg,
				Source: "code-enricher",
				Metadata: map[string]string{"service": service},
				UpdatedAt: time.Now(),
			})
		}

		// Scan dependencies (go.mod, package.json, requirements.txt)
		pkgDeps := e.findPackageDependencies(dir)
		for _, dep := range pkgDeps {
			result.Entities = append(result.Entities, correlate.Entity{
				ID:   "dependency:" + service + "." + dep.Name,
				Type: "dependency",
				Name: dep.Name,
				Source: "code-enricher",
				Metadata: map[string]string{
					"version": dep.Version,
					"service": service,
				},
				UpdatedAt: time.Now(),
			})
		}
	}

	return &result, nil
}

// SQL table reference patterns
var sqlTablePatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(?:FROM|JOIN|INTO|UPDATE|DELETE\s+FROM)\s+["\x60]?(\w+)["\x60]?`),
	regexp.MustCompile(`(?i)INSERT\s+(?:IGNORE\s+)?INTO\s+["\x60]?(\w+)["\x60]?`),
	regexp.MustCompile(`(?i)CREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?["\x60]?(\w+)["\x60]?`),
}

func (e *CodeEnricher) findSQLTables(dir string) []string {
	seen := make(map[string]bool)
	filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			if info != nil && info.IsDir() && skipDir(info.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if info.Size() > 512*1024 { // skip files > 512KB
			return nil
		}

		ext := filepath.Ext(path)
		if ext != ".go" && ext != ".py" && ext != ".java" && ext != ".js" && ext != ".ts" && ext != ".rb" {
			return nil
		}

		f, err := os.Open(path)
		if err != nil {
			return nil
		}
		defer f.Close()

		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			line := scanner.Text()
			for _, pat := range sqlTablePatterns {
				matches := pat.FindStringSubmatch(line)
				if len(matches) > 1 {
					table := strings.ToLower(matches[1])
					if !isReservedWord(table) {
						seen[table] = true
					}
				}
			}
		}
		return nil
	})

	var tables []string
	for t := range seen {
		tables = append(tables, t)
	}
	return tables
}

// HTTP dependency patterns
var httpPatterns = []*regexp.Regexp{
	regexp.MustCompile(`https?://([a-zA-Z0-9_-]+)(?::\d+)?/`),                    // URLs
	regexp.MustCompile(`(?i)(?:http\.Get|fetch|axios|requests\.get)\s*\(\s*["']`), // HTTP client calls
}

func (e *CodeEnricher) findHTTPDependencies(dir string) []string {
	seen := make(map[string]bool)
	filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			if info != nil && info.IsDir() && skipDir(info.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if info.Size() > 512*1024 {
			return nil
		}

		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}

		for _, pat := range httpPatterns {
			matches := pat.FindAllStringSubmatch(string(data), -1)
			for _, m := range matches {
				if len(m) > 1 {
					host := strings.ToLower(m[1])
					// Skip common non-service hosts
					if host != "localhost" && host != "127" && host != "example" &&
						!strings.Contains(host, "google") && !strings.Contains(host, "amazonaws") {
						seen[host] = true
					}
				}
			}
		}
		return nil
	})

	var deps []string
	for d := range seen {
		deps = append(deps, d)
	}
	return deps
}

// Config reference patterns
var configPatterns = []*regexp.Regexp{
	regexp.MustCompile(`os\.Getenv\("([A-Z_]+)"\)`),                    // Go
	regexp.MustCompile(`process\.env\.([A-Z_]+)`),                       // Node
	regexp.MustCompile(`os\.environ\[["']([A-Z_]+)["']\]`),             // Python
	regexp.MustCompile(`(?i)viper\.Get(?:String|Int|Bool)\("([^"]+)"\)`), // Go Viper
}

func (e *CodeEnricher) findConfigReferences(dir string) []string {
	seen := make(map[string]bool)
	filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			if info != nil && info.IsDir() && skipDir(info.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if info.Size() > 512*1024 {
			return nil
		}

		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}

		for _, pat := range configPatterns {
			matches := pat.FindAllStringSubmatch(string(data), -1)
			for _, m := range matches {
				if len(m) > 1 {
					seen[m[1]] = true
				}
			}
		}
		return nil
	})

	var configs []string
	for c := range seen {
		configs = append(configs, c)
	}
	return configs
}

type packageDep struct {
	Name    string
	Version string
}

func (e *CodeEnricher) findPackageDependencies(dir string) []packageDep {
	var deps []packageDep

	// Go: go.mod
	if data, err := os.ReadFile(filepath.Join(dir, "go.mod")); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "require") || strings.HasPrefix(line, ")") || line == "" || strings.HasPrefix(line, "//") || strings.HasPrefix(line, "module") || strings.HasPrefix(line, "go ") {
				continue
			}
			parts := strings.Fields(line)
			if len(parts) >= 2 {
				deps = append(deps, packageDep{Name: parts[0], Version: parts[1]})
			}
		}
	}

	// Node: package.json (just the dependency names, not the full parse)
	if data, err := os.ReadFile(filepath.Join(dir, "package.json")); err == nil {
		content := string(data)
		// Simple regex to find dependency names
		depPattern := regexp.MustCompile(`"([^"]+)"\s*:\s*"([^"]+)"`)
		inDeps := false
		for _, line := range strings.Split(content, "\n") {
			if strings.Contains(line, "dependencies") {
				inDeps = true
				continue
			}
			if inDeps && strings.Contains(line, "}") {
				inDeps = false
				continue
			}
			if inDeps {
				matches := depPattern.FindStringSubmatch(line)
				if len(matches) > 2 {
					deps = append(deps, packageDep{Name: matches[1], Version: matches[2]})
				}
			}
		}
	}

	// Python: requirements.txt
	if data, err := os.ReadFile(filepath.Join(dir, "requirements.txt")); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			parts := strings.FieldsFunc(line, func(r rune) bool { return r == '=' || r == '>' || r == '<' || r == '!' })
			if len(parts) >= 1 {
				ver := ""
				if len(parts) >= 2 {
					ver = parts[1]
				}
				deps = append(deps, packageDep{Name: parts[0], Version: ver})
			}
		}
	}

	return deps
}

func skipDir(name string) bool {
	skip := map[string]bool{
		".git": true, "node_modules": true, "vendor": true, "__pycache__": true,
		".venv": true, "venv": true, "dist": true, "build": true, ".next": true,
	}
	return skip[name]
}

func isReservedWord(word string) bool {
	reserved := map[string]bool{
		"select": true, "from": true, "where": true, "and": true, "or": true,
		"not": true, "in": true, "is": true, "null": true, "true": true, "false": true,
		"set": true, "values": true, "into": true, "as": true, "on": true,
		"dual": true, "information_schema": true,
	}
	return reserved[word]
}
