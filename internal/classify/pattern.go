package classify

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// PatternClassifier detects code quality patterns: TODO age, large functions,
// deep nesting, duplicated blocks, error swallowing.
type PatternClassifier struct{}

func (c *PatternClassifier) Name() string { return "patterns" }

func (c *PatternClassifier) Classify(ctx context.Context, dir string) ([]Finding, error) {
	var findings []Finding

	filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if info.IsDir() {
			if secretSkipDirs[info.Name()] {
				return filepath.SkipDir
			}
			return nil
		}

		ext := strings.ToLower(filepath.Ext(path))
		if secretSkipExts[ext] {
			return nil
		}
		if info.Size() > 1024*1024 {
			return nil
		}

		rel, _ := filepath.Rel(dir, path)

		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		lines := strings.Split(string(data), "\n")

		// Check for aged TODOs/FIXMEs
		findings = append(findings, checkTODOs(ctx, path, rel, lines)...)

		// Check for large functions
		findings = append(findings, checkLargeFunctions(rel, lines, ext)...)

		// Check for deep nesting
		findings = append(findings, checkDeepNesting(rel, lines)...)

		// Check for error swallowing (Go-specific)
		if ext == ".go" {
			findings = append(findings, checkErrorSwallowing(rel, lines)...)
		}

		return nil
	})

	return findings, nil
}

// checkTODOs finds TODO/FIXME/HACK/XXX comments and checks their age via git blame.
func checkTODOs(ctx context.Context, absPath, relPath string, lines []string) []Finding {
	var findings []Finding
	markers := []string{"TODO", "FIXME", "HACK", "XXX", "BUG"}

	for i, line := range lines {
		upper := strings.ToUpper(line)
		for _, marker := range markers {
			if strings.Contains(upper, marker) {
				lineNum := i + 1
				age := blameLineAge(ctx, absPath, lineNum)
				severity := "info"
				if age > 365 {
					severity = "medium"
				} else if age > 180 {
					severity = "low"
				}

				ageStr := "unknown age"
				if age > 0 {
					if age > 365 {
						ageStr = fmt.Sprintf("%d years old", age/365)
					} else if age > 30 {
						ageStr = fmt.Sprintf("%d months old", age/30)
					} else {
						ageStr = fmt.Sprintf("%d days old", age)
					}
				}

				findings = append(findings, Finding{
					File:       relPath,
					Line:       lineNum,
					Category:   "maintainability",
					Severity:   severity,
					Rule:       "stale-" + strings.ToLower(marker),
					Message:    fmt.Sprintf("%s comment (%s)", marker, ageStr),
					Snippet:    strings.TrimSpace(line),
					Confidence: 0.9,
				})
				break
			}
		}
	}
	return findings
}

// blameLineAge returns the age in days of a specific line via git blame.
func blameLineAge(ctx context.Context, path string, line int) int {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "git", "blame", "-L", fmt.Sprintf("%d,%d", line, line),
		"--porcelain", path)
	out, err := cmd.Output()
	if err != nil {
		return 0
	}

	// Parse "committer-time <unix timestamp>" from porcelain output
	for _, blameLine := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(blameLine, "committer-time ") {
			var ts int64
			fmt.Sscanf(blameLine, "committer-time %d", &ts)
			if ts > 0 {
				age := time.Since(time.Unix(ts, 0))
				return int(age.Hours() / 24)
			}
		}
	}
	return 0
}

// checkLargeFunctions detects functions over 100 lines.
func checkLargeFunctions(relPath string, lines []string, ext string) []Finding {
	var findings []Finding

	// Simple brace-counting approach for C-like languages
	if ext != ".go" && ext != ".js" && ext != ".ts" && ext != ".java" && ext != ".c" &&
		ext != ".cpp" && ext != ".cs" && ext != ".rs" && ext != ".kt" && ext != ".swift" {
		return nil
	}

	funcStart := -1
	funcName := ""
	braceDepth := 0

	for i, line := range lines {
		trimmed := strings.TrimSpace(line)

		// Detect function start (crude but effective)
		if funcStart == -1 && braceDepth == 0 {
			if isFuncDecl(trimmed, ext) {
				funcStart = i
				funcName = extractFuncName(trimmed, ext)
			}
		}

		braceDepth += strings.Count(trimmed, "{") - strings.Count(trimmed, "}")

		if funcStart >= 0 && braceDepth == 0 {
			funcLen := i - funcStart + 1
			if funcLen > 100 {
				severity := "low"
				if funcLen > 200 {
					severity = "medium"
				}
				if funcLen > 500 {
					severity = "high"
				}
				findings = append(findings, Finding{
					File:       relPath,
					Line:       funcStart + 1,
					Category:   "maintainability",
					Severity:   severity,
					Rule:       "large-function",
					Message:    fmt.Sprintf("function %s is %d lines", funcName, funcLen),
					Confidence: 0.95,
				})
			}
			funcStart = -1
			funcName = ""
		}
	}

	return findings
}

func isFuncDecl(line, ext string) bool {
	switch ext {
	case ".go":
		return strings.HasPrefix(line, "func ")
	case ".js", ".ts":
		return strings.Contains(line, "function ") || strings.Contains(line, "=> {")
	case ".java", ".kt":
		return (strings.Contains(line, "public ") || strings.Contains(line, "private ") ||
			strings.Contains(line, "protected ")) && strings.Contains(line, "(")
	case ".rs":
		return strings.HasPrefix(line, "fn ") || strings.HasPrefix(line, "pub fn ")
	default:
		return false
	}
}

func extractFuncName(line, ext string) string {
	switch ext {
	case ".go":
		// "func (r *Foo) Bar(" or "func Bar("
		line = strings.TrimPrefix(line, "func ")
		if idx := strings.Index(line, ") "); idx > 0 {
			line = line[idx+2:]
		}
		if idx := strings.Index(line, "("); idx > 0 {
			return line[:idx]
		}
	case ".java", ".kt":
		// find last word before (
		if idx := strings.Index(line, "("); idx > 0 {
			before := strings.TrimSpace(line[:idx])
			parts := strings.Fields(before)
			if len(parts) > 0 {
				return parts[len(parts)-1]
			}
		}
	}
	return "anonymous"
}

// checkDeepNesting detects deeply nested code (>5 indent levels).
func checkDeepNesting(relPath string, lines []string) []Finding {
	var findings []Finding
	maxReported := 0 // only report the worst per file

	for i, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		// Count leading tabs or 4-space groups
		depth := 0
		for _, ch := range line {
			if ch == '\t' {
				depth++
			} else if ch == ' ' {
				depth++ // simplified — counts each space
			} else {
				break
			}
		}
		// Normalize: assume 4 spaces = 1 indent level if using spaces
		if !strings.HasPrefix(line, "\t") {
			depth = depth / 4
		}

		if depth > 5 && depth > maxReported {
			maxReported = depth
			findings = append(findings, Finding{
				File:       relPath,
				Line:       i + 1,
				Category:   "maintainability",
				Severity:   "low",
				Rule:       "deep-nesting",
				Message:    fmt.Sprintf("code is %d levels deep — consider extracting to a function", depth),
				Snippet:    strings.TrimSpace(line),
				Confidence: 0.7,
			})
		}
	}

	return findings
}

// checkErrorSwallowing detects Go error variables that are assigned but never checked.
func checkErrorSwallowing(relPath string, lines []string) []Finding {
	var findings []Finding

	for i, line := range lines {
		trimmed := strings.TrimSpace(line)

		// Pattern: "_ = someFunc()" or "result, _ := errorReturningFunc()"
		// where _ is explicitly discarding an error
		if strings.Contains(trimmed, ", _ :=") || strings.Contains(trimmed, ", _ =") {
			// Check if line likely has an error-returning function
			if strings.Contains(trimmed, "(") && strings.Contains(trimmed, ")") {
				findings = append(findings, Finding{
					File:       relPath,
					Line:       i + 1,
					Category:   "reliability",
					Severity:   "medium",
					Rule:       "error-swallowed",
					Message:    "error return value explicitly discarded",
					Snippet:    trimmed,
					Confidence: 0.8,
				})
			}
		}
	}

	return findings
}
