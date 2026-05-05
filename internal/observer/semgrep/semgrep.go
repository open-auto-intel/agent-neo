// Package semgrep implements the observer interface for Semgrep.
// Runs semgrep scan on configured directories when git changes are detected.
package semgrep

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

// Observer runs semgrep and reports findings as signals.
type Observer struct {
	dirs    []string // directories to scan
	lastSHA map[string]string // dir → last scanned git SHA
}

// New creates a semgrep observer.
func New(dirs []string) *Observer {
	return &Observer{dirs: dirs, lastSHA: make(map[string]string)}
}

func (o *Observer) Name() string { return "semgrep" }

func (o *Observer) Healthy(_ context.Context) bool {
	_, err := exec.LookPath("semgrep")
	return err == nil
}

func (o *Observer) Observe(ctx context.Context) ([]observer.Signal, error) {
	var signals []observer.Signal

	for _, dir := range o.dirs {
		// Check if there are new commits since last scan
		sha := getGitSHA(ctx, dir)
		if sha == o.lastSHA[dir] {
			continue // no changes
		}

		findings := o.scan(ctx, dir)
		signals = append(signals, findings...)
		o.lastSHA[dir] = sha
	}

	if len(signals) > 0 {
		log.Printf("[neo] semgrep: %d findings across %d dirs", len(signals), len(o.dirs))
	}

	return signals, nil
}

func (o *Observer) scan(ctx context.Context, dir string) []observer.Signal {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	cmd := exec.CommandContext(ctx, "semgrep", "scan", "--json", "--config=auto", dir)
	out, err := cmd.Output()
	if err != nil {
		// Semgrep returns non-zero when findings exist — that's fine
		if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 1 {
			out = exitErr.Stderr
			// Try stdout
			out, _ = cmd.Output()
		} else {
			return nil
		}
	}

	var result struct {
		Results []struct {
			CheckID string `json:"check_id"`
			Path    string `json:"path"`
			Start   struct {
				Line int `json:"line"`
			} `json:"start"`
			Extra struct {
				Message  string `json:"message"`
				Severity string `json:"severity"` // ERROR, WARNING, INFO
				Metadata struct {
					Category string `json:"category"`
				} `json:"metadata"`
			} `json:"extra"`
		} `json:"results"`
	}
	if json.Unmarshal(out, &result) != nil {
		return nil
	}

	service := inferServiceName(dir)
	var signals []observer.Signal

	for _, r := range result.Results {
		sev := observer.SeverityInfo
		switch strings.ToUpper(r.Extra.Severity) {
		case "ERROR":
			sev = observer.SeverityCritical
		case "WARNING":
			sev = observer.SeverityWarn
		}

		signals = append(signals, observer.Signal{
			Source:   "semgrep",
			Service:  service,
			Name:     r.CheckID,
			Value:    1,
			Severity: sev,
			Message:  fmt.Sprintf("%s:%d: %s", r.Path, r.Start.Line, r.Extra.Message),
			Labels: map[string]string{
				"rule":     r.CheckID,
				"file":     r.Path,
				"line":     fmt.Sprintf("%d", r.Start.Line),
				"category": r.Extra.Metadata.Category,
			},
		})
	}

	return signals
}

func getGitSHA(ctx context.Context, dir string) string {
	cmd := exec.CommandContext(ctx, "git", "rev-parse", "HEAD")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func inferServiceName(dir string) string {
	parts := strings.Split(dir, "/")
	if len(parts) > 0 {
		return parts[len(parts)-1]
	}
	return dir
}
