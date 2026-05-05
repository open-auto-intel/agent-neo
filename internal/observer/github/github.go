// Package github implements the observer interface for GitHub using the gh CLI.
// Watches issues, PRs, workflow runs, and Dependabot alerts to surface signals.
//
// Requires: gh CLI installed and authenticated (`gh auth status`).
// All queries go through `gh` — no API tokens needed in neo.yaml if gh is logged in.
package github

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

// Observer polls GitHub via the gh CLI for issues, PRs, and workflow status.
type Observer struct {
	owner string // GitHub org or user
	repo  string // repository name
	label string // issue label to watch (default: "neo-agent")
}

// New creates a GitHub observer for the given owner/repo.
// label is the issue label Neo watches (default "neo-agent" if empty).
func New(owner, repo, label string) *Observer {
	if label == "" {
		label = "neo-agent"
	}
	return &Observer{owner: owner, repo: repo, label: label}
}

func (o *Observer) Name() string { return "github" }

func (o *Observer) Healthy(ctx context.Context) bool {
	out, err := o.gh(ctx, "auth", "status")
	if err != nil {
		log.Printf("WARN github-observer => gh auth status: %v", err)
		return false
	}
	return strings.Contains(out, "Logged in")
}

// Observe collects signals from GitHub: open issues, failing workflows, stale PRs, dependabot.
func (o *Observer) Observe(ctx context.Context) ([]observer.Signal, error) {
	var signals []observer.Signal

	// 1. Open issues with neo-agent label (human-created tasks for Neo)
	issueSignals, err := o.observeIssues(ctx)
	if err != nil {
		log.Printf("WARN github-observer => issues: %v", err)
	} else {
		signals = append(signals, issueSignals...)
	}

	// 2. Failing workflow runs (CI health)
	workflowSignals, err := o.observeWorkflows(ctx)
	if err != nil {
		log.Printf("WARN github-observer => workflows: %v", err)
	} else {
		signals = append(signals, workflowSignals...)
	}

	// 3. Stale PRs (open > 7 days, no review)
	prSignals, err := o.observePRs(ctx)
	if err != nil {
		log.Printf("WARN github-observer => PRs: %v", err)
	} else {
		signals = append(signals, prSignals...)
	}

	// 4. Dependabot / security alerts
	depSignals, err := o.observeDependabot(ctx)
	if err != nil {
		log.Printf("WARN github-observer => dependabot: %v", err)
	} else {
		signals = append(signals, depSignals...)
	}

	log.Printf("[neo] github: %d signals", len(signals))
	return signals, nil
}

// observeIssues finds open issues with the neo-agent label.
func (o *Observer) observeIssues(ctx context.Context) ([]observer.Signal, error) {
	out, err := o.gh(ctx, "issue", "list",
		"--repo", o.repoSlug(),
		"--label", o.label,
		"--state", "open",
		"--json", "number,title,labels,url,createdAt",
		"--limit", "20")
	if err != nil {
		return nil, err
	}

	var issues []ghIssue
	if err := json.Unmarshal([]byte(out), &issues); err != nil {
		return nil, fmt.Errorf("parse issues: %w", err)
	}

	var signals []observer.Signal
	for _, issue := range issues {
		// Skip issues Neo already processed
		if hasLabel(issue.Labels, "auto-fix") || hasLabel(issue.Labels, "verified") {
			continue
		}

		signals = append(signals, observer.Signal{
			Source:   "github",
			Service:  extractServiceLabel(issue.Labels),
			Name:     fmt.Sprintf("issue_%d", issue.Number),
			Value:    float64(issue.Number),
			Message:  issue.Title,
			Severity: extractSeverity(issue.Labels),
			Labels: map[string]string{
				"number": fmt.Sprintf("%d", issue.Number),
				"url":    issue.URL,
			},
		})
	}
	return signals, nil
}

// observeWorkflows checks for recently failed workflow runs on the default branch.
func (o *Observer) observeWorkflows(ctx context.Context) ([]observer.Signal, error) {
	out, err := o.gh(ctx, "run", "list",
		"--repo", o.repoSlug(),
		"--status", "failure",
		"--json", "databaseId,name,conclusion,headBranch,url,createdAt",
		"--limit", "10")
	if err != nil {
		return nil, err
	}

	var runs []ghWorkflowRun
	if err := json.Unmarshal([]byte(out), &runs); err != nil {
		return nil, fmt.Errorf("parse runs: %w", err)
	}

	var signals []observer.Signal
	cutoff := time.Now().Add(-24 * time.Hour)
	for _, run := range runs {
		if run.CreatedAt.Before(cutoff) {
			continue // only report recent failures
		}
		// Only signal failures on main/master branch
		branch := strings.ToLower(run.HeadBranch)
		if branch != "main" && branch != "master" {
			continue
		}

		signals = append(signals, observer.Signal{
			Source:   "github",
			Service:  "ci",
			Name:     "workflow_failure",
			Value:    float64(run.DatabaseID),
			Severity: observer.SeverityWarn,
			Message:  fmt.Sprintf("workflow %q failed on %s", run.Name, run.HeadBranch),
			Labels: map[string]string{
				"workflow": run.Name,
				"branch":   run.HeadBranch,
				"url":      run.URL,
			},
		})
	}
	return signals, nil
}

// observePRs finds stale open PRs (no review activity in 7 days).
func (o *Observer) observePRs(ctx context.Context) ([]observer.Signal, error) {
	out, err := o.gh(ctx, "pr", "list",
		"--repo", o.repoSlug(),
		"--state", "open",
		"--json", "number,title,url,createdAt,updatedAt,reviewDecision,isDraft",
		"--limit", "20")
	if err != nil {
		return nil, err
	}

	var prs []ghPR
	if err := json.Unmarshal([]byte(out), &prs); err != nil {
		return nil, fmt.Errorf("parse PRs: %w", err)
	}

	var signals []observer.Signal
	staleThreshold := time.Now().Add(-7 * 24 * time.Hour)
	for _, pr := range prs {
		if pr.IsDraft {
			continue
		}
		if pr.UpdatedAt.After(staleThreshold) {
			continue
		}
		// PR is open, not draft, and hasn't been updated in 7+ days
		signals = append(signals, observer.Signal{
			Source:   "github",
			Service:  "code-review",
			Name:     "stale_pr",
			Value:    float64(pr.Number),
			Severity: observer.SeverityInfo,
			Message:  fmt.Sprintf("PR #%d %q has been stale for 7+ days", pr.Number, pr.Title),
			Labels: map[string]string{
				"number":          fmt.Sprintf("%d", pr.Number),
				"url":             pr.URL,
				"review_decision": pr.ReviewDecision,
			},
		})
	}
	return signals, nil
}

// observeDependabot checks for open Dependabot/security alerts.
func (o *Observer) observeDependabot(ctx context.Context) ([]observer.Signal, error) {
	// gh api repos/{owner}/{repo}/dependabot/alerts --jq
	out, err := o.gh(ctx, "api",
		fmt.Sprintf("repos/%s/dependabot/alerts?state=open&per_page=10", o.repoSlug()),
		"--jq", `[.[] | {number, security_advisory: .security_advisory.summary, severity: .security_advisory.severity, package: .dependency.package.name, url: .html_url}]`)
	if err != nil {
		// Dependabot may not be enabled — not an error
		return nil, nil
	}

	var alerts []ghDependabotAlert
	if err := json.Unmarshal([]byte(out), &alerts); err != nil {
		return nil, nil // silently skip if response isn't expected format
	}

	var signals []observer.Signal
	for _, alert := range alerts {
		sev := observer.SeverityInfo
		switch alert.Severity {
		case "critical", "high":
			sev = observer.SeverityCritical
		case "medium":
			sev = observer.SeverityWarn
		}

		signals = append(signals, observer.Signal{
			Source:   "github",
			Service:  "security",
			Name:     "dependabot_alert",
			Value:    float64(alert.Number),
			Severity: sev,
			Message:  fmt.Sprintf("[%s] %s in %s", alert.Severity, alert.Advisory, alert.Package),
			Labels: map[string]string{
				"number":   fmt.Sprintf("%d", alert.Number),
				"severity": alert.Severity,
				"package":  alert.Package,
				"url":      alert.URL,
			},
		})
	}
	return signals, nil
}

// gh runs the gh CLI with the given arguments and returns stdout.
func (o *Observer) gh(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "gh", args...)
	out, err := cmd.Output()
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			return "", fmt.Errorf("gh %s: %s", strings.Join(args[:min(len(args), 2)], " "), string(exitErr.Stderr))
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func (o *Observer) repoSlug() string {
	return o.owner + "/" + o.repo
}

// --- JSON types for gh CLI output ---

type ghIssue struct {
	Number    int       `json:"number"`
	Title     string    `json:"title"`
	Labels    []ghLabel `json:"labels"`
	URL       string    `json:"url"`
	CreatedAt time.Time `json:"createdAt"`
}

type ghLabel struct {
	Name string `json:"name"`
}

type ghWorkflowRun struct {
	DatabaseID int       `json:"databaseId"`
	Name       string    `json:"name"`
	Conclusion string    `json:"conclusion"`
	HeadBranch string    `json:"headBranch"`
	URL        string    `json:"url"`
	CreatedAt  time.Time `json:"createdAt"`
}

type ghPR struct {
	Number         int       `json:"number"`
	Title          string    `json:"title"`
	URL            string    `json:"url"`
	CreatedAt      time.Time `json:"createdAt"`
	UpdatedAt      time.Time `json:"updatedAt"`
	ReviewDecision string    `json:"reviewDecision"`
	IsDraft        bool      `json:"isDraft"`
}

type ghDependabotAlert struct {
	Number   int    `json:"number"`
	Advisory string `json:"security_advisory"`
	Severity string `json:"severity"`
	Package  string `json:"package"`
	URL      string `json:"url"`
}

// --- helpers ---

func hasLabel(labels []ghLabel, target string) bool {
	for _, l := range labels {
		if l.Name == target {
			return true
		}
	}
	return false
}

func extractServiceLabel(labels []ghLabel) string {
	metaLabels := map[string]bool{
		"neo-agent": true, "bug": true, "enhancement": true, "question": true,
		"auto-fix": true, "verified": true, "wontfix": true, "duplicate": true,
		"good first issue": true, "help wanted": true, "invalid": true,
	}
	for _, l := range labels {
		if !metaLabels[l.Name] {
			return l.Name
		}
	}
	return "unknown"
}

func extractSeverity(labels []ghLabel) observer.Severity {
	for _, l := range labels {
		switch l.Name {
		case "P0", "P1", "critical":
			return observer.SeverityCritical
		case "P2", "P3", "warning":
			return observer.SeverityWarn
		}
	}
	return observer.SeverityInfo
}
