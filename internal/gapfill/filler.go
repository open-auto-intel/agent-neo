package gapfill

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/open-auto-intel/agent-neo/internal/skills"
)

// Filler creates Grafana alerts and Prometheus metrics to fill detected gaps.
type Filler struct {
	grafanaSkill skills.Skill // grafana-query skill
	autoFill     bool        // whether to create alerts automatically (vs just report)
}

// NewFiller creates a gap filler.
func NewFiller(grafanaSkill skills.Skill, autoFill bool) *Filler {
	return &Filler{grafanaSkill: grafanaSkill, autoFill: autoFill}
}

// AlertTemplate defines a standard alert to create for a service.
type AlertTemplate struct {
	Name     string
	Expr     string // PromQL expression (with {{service}} placeholder)
	For      string // evaluation duration
	Severity string
	Summary  string
}

// StandardAlerts returns the essential alerts every service should have.
func StandardAlerts() []AlertTemplate {
	return []AlertTemplate{
		{
			Name:     "{{service}} Down",
			Expr:     `up{job="{{service}}"} == 0`,
			For:      "1m",
			Severity: "critical",
			Summary:  "{{service}} is not responding",
		},
		{
			Name:     "{{service}} High Error Rate",
			Expr:     `rate(http_requests_total{job="{{service}}",status=~"5.."}[5m]) / rate(http_requests_total{job="{{service}}"}[5m]) > 0.01`,
			For:      "5m",
			Severity: "warning",
			Summary:  "{{service}} error rate above 1%",
		},
		{
			Name:     "{{service}} High Latency",
			Expr:     `histogram_quantile(0.99, rate(http_request_duration_seconds_bucket{job="{{service}}"}[5m])) > 1`,
			For:      "5m",
			Severity: "warning",
			Summary:  "{{service}} p99 latency above 1 second",
		},
		{
			Name:     "{{service}} High Memory",
			Expr:     `process_resident_memory_bytes{job="{{service}}"} / 1024 / 1024 / 1024 > 2`,
			For:      "10m",
			Severity: "warning",
			Summary:  "{{service}} memory usage above 2GB",
		},
	}
}

// Fill attempts to create missing alerts for detected gaps.
// Returns a report of what was created vs what needs manual action.
func (f *Filler) Fill(ctx context.Context, gaps []Gap) FillReport {
	var report FillReport

	for _, gap := range gaps {
		switch gap.Type {
		case "no_alerts":
			if f.autoFill && f.grafanaSkill != nil {
				created := f.createStandardAlerts(ctx, gap.Service)
				report.AlertsCreated += created
				report.Actions = append(report.Actions, FillAction{
					Gap:    gap,
					Action: fmt.Sprintf("created %d standard alerts", created),
					Status: "done",
				})
			} else {
				report.Actions = append(report.Actions, FillAction{
					Gap:    gap,
					Action: gap.Suggestion,
					Status: "manual",
				})
			}

		case "missing_alert_health", "missing_alert_errors", "missing_alert_latency", "missing_alert_memory":
			alertType := strings.TrimPrefix(gap.Type, "missing_alert_")
			if f.autoFill && f.grafanaSkill != nil {
				if f.createSingleAlert(ctx, gap.Service, alertType) {
					report.AlertsCreated++
					report.Actions = append(report.Actions, FillAction{
						Gap:    gap,
						Action: fmt.Sprintf("created %s alert", alertType),
						Status: "done",
					})
				}
			} else {
				report.Actions = append(report.Actions, FillAction{
					Gap:    gap,
					Action: gap.Suggestion,
					Status: "manual",
				})
			}

		default:
			// Can't auto-fill (no_metrics, no_dashboard, no_runbook, no_oncall)
			report.Actions = append(report.Actions, FillAction{
				Gap:    gap,
				Action: gap.Suggestion,
				Status: "manual",
			})
		}

		report.GapsDetected++
	}

	return report
}

func (f *Filler) createStandardAlerts(ctx context.Context, service string) int {
	created := 0
	for _, tmpl := range StandardAlerts() {
		if f.createAlertFromTemplate(ctx, service, tmpl) {
			created++
		}
	}
	return created
}

func (f *Filler) createSingleAlert(ctx context.Context, service, alertType string) bool {
	for _, tmpl := range StandardAlerts() {
		lower := strings.ToLower(tmpl.Name)
		if (alertType == "health" && strings.Contains(lower, "down")) ||
			(alertType == "errors" && strings.Contains(lower, "error")) ||
			(alertType == "latency" && strings.Contains(lower, "latency")) ||
			(alertType == "memory" && strings.Contains(lower, "memory")) {
			return f.createAlertFromTemplate(ctx, service, tmpl)
		}
	}
	return false
}

func (f *Filler) createAlertFromTemplate(ctx context.Context, service string, tmpl AlertTemplate) bool {
	name := strings.ReplaceAll(tmpl.Name, "{{service}}", service)
	expr := strings.ReplaceAll(tmpl.Expr, "{{service}}", service)
	summary := strings.ReplaceAll(tmpl.Summary, "{{service}}", service)

	result, err := f.grafanaSkill.Execute(ctx, map[string]string{
		"op":          "create-alert-rule",
		"title":       name,
		"expr":        expr,
		"for":         tmpl.For,
		"severity":    tmpl.Severity,
		"service":     service,
		"summary":     summary,
		"description": "Auto-created by Neo gap-filler",
		"folder":      "neo",
		"group":       "neo-auto",
	})
	if err != nil {
		log.Printf("[gapfill] create alert %s: %v", name, err)
		return false
	}
	if !result.Success {
		log.Printf("[gapfill] create alert %s: %s", name, result.Output)
		return false
	}

	log.Printf("[gapfill] created alert: %s", name)
	return true
}

// FillReport summarizes gap-filling actions.
type FillReport struct {
	GapsDetected  int          `json:"gaps_detected"`
	AlertsCreated int          `json:"alerts_created"`
	Actions       []FillAction `json:"actions"`
}

// FillAction is a single gap-filling action (done or manual).
type FillAction struct {
	Gap    Gap    `json:"gap"`
	Action string `json:"action"`
	Status string `json:"status"` // done, manual, failed
}

// Format produces a human-readable report.
func (r FillReport) Format() string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("Observability Gap Report\n"))
	b.WriteString(fmt.Sprintf("  Gaps detected:  %d\n", r.GapsDetected))
	b.WriteString(fmt.Sprintf("  Alerts created: %d\n", r.AlertsCreated))
	b.WriteString(fmt.Sprintf("  Manual actions: %d\n\n", r.ManualCount()))

	for _, a := range r.Actions {
		icon := "✓"
		if a.Status == "manual" {
			icon = "→"
		} else if a.Status == "failed" {
			icon = "✗"
		}
		b.WriteString(fmt.Sprintf("  %s [%s] %s/%s: %s\n", icon, a.Gap.Severity, a.Gap.Service, a.Gap.Type, a.Action))
	}

	return b.String()
}

// ManualCount returns the number of gaps requiring manual action.
func (r FillReport) ManualCount() int {
	count := 0
	for _, a := range r.Actions {
		if a.Status == "manual" {
			count++
		}
	}
	return count
}

// ensure json import used
var _ = json.Marshal
var _ = time.Now
