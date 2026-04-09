// Package classify provides Go-native static analysis for bug hunting.
// Classifiers run before the LLM touches anything — fast, free, deterministic.
// Each classifier implements a focused check and returns structured findings.
package classify

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

// Finding is a single classified issue found in source code.
type Finding struct {
	File       string  `json:"file"`
	Line       int     `json:"line"`
	Category   string  `json:"category"`   // security, reliability, performance, maintainability
	Severity   string  `json:"severity"`   // critical, high, medium, low, info
	Rule       string  `json:"rule"`       // unchecked-error, hardcoded-secret, sql-injection
	Message    string  `json:"message"`
	Snippet    string  `json:"snippet"`    // surrounding code context
	Confidence float64 `json:"confidence"` // 0-1
}

// Classifier is a single-purpose code analysis check.
type Classifier interface {
	Name() string
	Classify(ctx context.Context, dir string) ([]Finding, error)
}

// RunAll executes all classifiers against a directory and returns merged findings.
func RunAll(ctx context.Context, dir string, classifiers []Classifier) []Finding {
	var all []Finding
	for _, c := range classifiers {
		findings, err := c.Classify(ctx, dir)
		if err != nil {
			continue
		}
		all = append(all, findings...)
	}
	// Sort: critical first, then by file+line
	sort.Slice(all, func(i, j int) bool {
		si := severityOrder(all[i].Severity)
		sj := severityOrder(all[j].Severity)
		if si != sj {
			return si < sj
		}
		if all[i].File != all[j].File {
			return all[i].File < all[j].File
		}
		return all[i].Line < all[j].Line
	})
	return all
}

// DefaultClassifiers returns all built-in classifiers.
func DefaultClassifiers() []Classifier {
	return []Classifier{
		&SecretClassifier{},
		&PatternClassifier{},
		&DockerClassifier{},
		&TerraformClassifier{},
		// GoAnalysisClassifier added separately (needs Go tooling)
	}
}

// FormatFindings produces a human-readable report.
func FormatFindings(findings []Finding) string {
	if len(findings) == 0 {
		return "No issues found."
	}

	var b strings.Builder
	b.WriteString(fmt.Sprintf("Found %d issues:\n\n", len(findings)))

	// Group by severity
	bySeverity := map[string][]Finding{}
	for _, f := range findings {
		bySeverity[f.Severity] = append(bySeverity[f.Severity], f)
	}

	for _, sev := range []string{"critical", "high", "medium", "low", "info"} {
		group := bySeverity[sev]
		if len(group) == 0 {
			continue
		}
		b.WriteString(fmt.Sprintf("  %s (%d):\n", strings.ToUpper(sev), len(group)))
		for _, f := range group {
			b.WriteString(fmt.Sprintf("    %s:%d [%s] %s\n", f.File, f.Line, f.Rule, f.Message))
		}
		b.WriteString("\n")
	}

	return b.String()
}

// FilterByCategory returns findings matching a category.
func FilterByCategory(findings []Finding, category string) []Finding {
	var filtered []Finding
	for _, f := range findings {
		if f.Category == category {
			filtered = append(filtered, f)
		}
	}
	return filtered
}

func severityOrder(s string) int {
	switch s {
	case "critical":
		return 0
	case "high":
		return 1
	case "medium":
		return 2
	case "low":
		return 3
	case "info":
		return 4
	default:
		return 5
	}
}
