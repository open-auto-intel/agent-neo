// Package golangci implements the observer interface for golangci-lint.
// Runs golangci-lint on Go repos when git changes are detected.
package golangci

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os/exec"
	"strings"
	"time"

	"github.com/open-auto-intel/agent-neo/internal/observer"
)

// Observer runs golangci-lint and reports findings as signals.
type Observer struct {
	dirs    []string
	lastSHA map[string]string
}

// New creates a golangci-lint observer.
func New(dirs []string) *Observer {
	return &Observer{dirs: dirs, lastSHA: make(map[string]string)}
}

func (o *Observer) Name() string { return "golangci-lint" }

func (o *Observer) Healthy(_ context.Context) bool {
	_, err := exec.LookPath("golangci-lint")
	return err == nil
}

func (o *Observer) Observe(ctx context.Context) ([]observer.Signal, error) {
	var signals []observer.Signal

	for _, dir := range o.dirs {
		sha := getHeadSHA(ctx, dir)
		if sha == o.lastSHA[dir] {
			continue
		}

		findings := o.scan(ctx, dir)
		signals = append(signals, findings...)
		o.lastSHA[dir] = sha
	}

	if len(signals) > 0 {
		log.Printf("[neo] golangci-lint: %d findings across %d dirs", len(signals), len(o.dirs))
	}

	return signals, nil
}

func (o *Observer) scan(ctx context.Context, dir string) []observer.Signal {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()

	cmd := exec.CommandContext(ctx, "golangci-lint", "run", "--out-format=json", "./...")
	cmd.Dir = dir
	out, _ := cmd.Output() // non-zero exit is normal when issues found

	var result struct {
		Issues []struct {
			FromLinter string `json:"FromLinter"`
			Text       string `json:"Text"`
			Severity   string `json:"Severity"`
			Pos        struct {
				Filename string `json:"Filename"`
				Line     int    `json:"Line"`
				Column   int    `json:"Column"`
			} `json:"Pos"`
			SourceLines []string `json:"SourceLines"`
		} `json:"Issues"`
	}
	if json.Unmarshal(out, &result) != nil {
		return nil
	}

	service := inferService(dir)
	var signals []observer.Signal

	for _, issue := range result.Issues {
		sev := observer.SeverityInfo
		switch strings.ToLower(issue.Severity) {
		case "error":
			sev = observer.SeverityCritical
		case "warning":
			sev = observer.SeverityWarn
		}

		// Elevate certain linters to higher severity
		switch issue.FromLinter {
		case "gosec", "govet":
			if sev == observer.SeverityInfo {
				sev = observer.SeverityWarn
			}
		}

		signals = append(signals, observer.Signal{
			Source:   "golangci-lint",
			Service:  service,
			Name:     issue.FromLinter,
			Value:    1,
			Severity: sev,
			Message:  fmt.Sprintf("%s:%d: [%s] %s", issue.Pos.Filename, issue.Pos.Line, issue.FromLinter, issue.Text),
			Labels: map[string]string{
				"linter": issue.FromLinter,
				"file":   issue.Pos.Filename,
				"line":   fmt.Sprintf("%d", issue.Pos.Line),
			},
		})
	}

	return signals
}

func getHeadSHA(ctx context.Context, dir string) string {
	cmd := exec.CommandContext(ctx, "git", "rev-parse", "HEAD")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func inferService(dir string) string {
	parts := strings.Split(dir, "/")
	if len(parts) > 0 {
		return parts[len(parts)-1]
	}
	return dir
}
