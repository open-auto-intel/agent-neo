// Package gapfill detects and fills observability gaps.
// If a service exists in the knowledge graph but has no Grafana alerts,
// no Prometheus scrape target, or no Loki log queries — that's a gap.
// Neo fills gaps by creating alerts, suggesting scrape configs, and filing issues.
package gapfill

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/open-auto-intel/agent-neo/internal/correlate"
)

// Gap is a detected observability gap.
type Gap struct {
	Service     string    `json:"service"`
	Type        string    `json:"type"`     // no_alerts, no_metrics, no_logs, no_healthcheck, no_dashboard, no_runbook, no_oncall
	Severity    string    `json:"severity"` // critical, high, medium, low
	Description string    `json:"description"`
	Suggestion  string    `json:"suggestion"`
	DetectedAt  time.Time `json:"detected_at"`
}

// Detector analyzes the knowledge graph + observability state to find gaps.
type Detector struct {
	graph    *correlate.KnowledgeGraph
	grafana  GrafanaQuerier
	prom     PrometheusQuerier
}

// GrafanaQuerier checks Grafana for existing alert rules.
type GrafanaQuerier interface {
	ListAlertRules(ctx context.Context) ([]AlertRule, error)
	ListDashboards(ctx context.Context) ([]Dashboard, error)
}

// PrometheusQuerier checks Prometheus for scrape targets.
type PrometheusQuerier interface {
	ListTargets(ctx context.Context) ([]ScrapeTarget, error)
}

// AlertRule is a Grafana alert rule.
type AlertRule struct {
	Title     string
	FolderUID string
	RuleGroup string
	Labels    map[string]string
}

// Dashboard is a Grafana dashboard.
type Dashboard struct {
	Title       string
	UID         string
	FolderTitle string
}

// ScrapeTarget is a Prometheus scrape target.
type ScrapeTarget struct {
	Job      string
	Instance string
	Health   string // up, down, unknown
}

// NewDetector creates a gap detector.
func NewDetector(graph *correlate.KnowledgeGraph, grafana GrafanaQuerier, prom PrometheusQuerier) *Detector {
	return &Detector{graph: graph, grafana: grafana, prom: prom}
}

// Detect scans for observability gaps across all known services.
func (d *Detector) Detect(ctx context.Context) []Gap {
	var gaps []Gap

	// Get all service entities from the knowledge graph
	services := d.graph.Search("service", "")

	// Get existing Grafana alerts
	var alertsByService map[string][]AlertRule
	if d.grafana != nil {
		rules, err := d.grafana.ListAlertRules(ctx)
		if err == nil {
			alertsByService = groupAlertsByService(rules)
		}
	}

	// Get existing dashboards
	var dashboardsByService map[string]bool
	if d.grafana != nil {
		dashboards, err := d.grafana.ListDashboards(ctx)
		if err == nil {
			dashboardsByService = mapDashboardsToServices(dashboards)
		}
	}

	// Get Prometheus targets
	var targetsByJob map[string]bool
	if d.prom != nil {
		targets, err := d.prom.ListTargets(ctx)
		if err == nil {
			targetsByJob = make(map[string]bool)
			for _, t := range targets {
				targetsByJob[t.Job] = true
			}
		}
	}

	for _, svc := range services {
		serviceName := svc.Name

		// Gap: no Grafana alerts for this service
		if alertsByService != nil {
			if _, hasAlerts := alertsByService[serviceName]; !hasAlerts {
				gaps = append(gaps, Gap{
					Service:     serviceName,
					Type:        "no_alerts",
					Severity:    "high",
					Description: fmt.Sprintf("service %s has no Grafana alert rules", serviceName),
					Suggestion:  suggestAlerts(svc),
					DetectedAt:  time.Now(),
				})
			} else {
				// Has alerts but check for common missing ones
				alerts := alertsByService[serviceName]
				gaps = append(gaps, checkMissingAlertTypes(serviceName, alerts)...)
			}
		}

		// Gap: no Prometheus scrape target
		if targetsByJob != nil {
			if !targetsByJob[serviceName] {
				gaps = append(gaps, Gap{
					Service:     serviceName,
					Type:        "no_metrics",
					Severity:    "high",
					Description: fmt.Sprintf("service %s has no Prometheus scrape target", serviceName),
					Suggestion:  fmt.Sprintf("Add scrape config for %s to prometheus.yml", serviceName),
					DetectedAt:  time.Now(),
				})
			}
		}

		// Gap: no dashboard
		if dashboardsByService != nil {
			if !dashboardsByService[serviceName] {
				gaps = append(gaps, Gap{
					Service:     serviceName,
					Type:        "no_dashboard",
					Severity:    "medium",
					Description: fmt.Sprintf("service %s has no Grafana dashboard", serviceName),
					Suggestion:  fmt.Sprintf("Create a dashboard for %s with key metrics (requests, errors, latency, saturation)", serviceName),
					DetectedAt:  time.Now(),
				})
			}
		}

		// Gap: no runbook (check knowledge graph for runbook entity)
		runbooks := d.graph.Search("runbook", serviceName)
		if len(runbooks) == 0 {
			gaps = append(gaps, Gap{
				Service:     serviceName,
				Type:        "no_runbook",
				Severity:    "medium",
				Description: fmt.Sprintf("service %s has no runbook", serviceName),
				Suggestion:  fmt.Sprintf("Create a runbook for %s covering: restart procedure, common errors, escalation path", serviceName),
				DetectedAt:  time.Now(),
			})
		}

		// Gap: no on-call
		oncalls := d.graph.Search("oncall", serviceName)
		if len(oncalls) == 0 {
			// Check if any oncall entity mentions this service
			found := false
			allOncalls := d.graph.Search("oncall", "")
			for _, oc := range allOncalls {
				if oc.Metadata["service"] == serviceName {
					found = true
					break
				}
			}
			if !found {
				gaps = append(gaps, Gap{
					Service:     serviceName,
					Type:        "no_oncall",
					Severity:    "high",
					Description: fmt.Sprintf("service %s has no on-call rotation configured", serviceName),
					Suggestion:  "Set up on-call rotation in PagerDuty/OpsGenie for this service",
					DetectedAt:  time.Now(),
				})
			}
		}
	}

	// Check hosts for health monitoring gaps
	hosts := d.graph.Search("host", "")
	for _, host := range hosts {
		if targetsByJob != nil && !targetsByJob["node"] {
			gaps = append(gaps, Gap{
				Service:     host.Name,
				Type:        "no_metrics",
				Severity:    "high",
				Description: fmt.Sprintf("host %s may not have node_exporter metrics", host.Name),
				Suggestion:  "Install node_exporter and add to Prometheus scrape targets",
				DetectedAt:  time.Now(),
			})
		}
	}

	return gaps
}

func groupAlertsByService(rules []AlertRule) map[string][]AlertRule {
	m := make(map[string][]AlertRule)
	for _, r := range rules {
		svc := r.Labels["service"]
		if svc == "" {
			svc = extractServiceFromAlertTitle(r.Title)
		}
		if svc != "" {
			m[svc] = append(m[svc], r)
		}
	}
	return m
}

func mapDashboardsToServices(dashboards []Dashboard) map[string]bool {
	m := make(map[string]bool)
	for _, d := range dashboards {
		// Assume dashboard title contains service name
		lower := strings.ToLower(d.Title)
		m[lower] = true
	}
	return m
}

func extractServiceFromAlertTitle(title string) string {
	// Common patterns: "API Gateway High Latency", "billing-service Down"
	parts := strings.Fields(strings.ToLower(title))
	if len(parts) > 0 {
		if strings.Contains(parts[0], "-") || strings.Contains(parts[0], "_") {
			return parts[0]
		}
	}
	return ""
}

func suggestAlerts(svc *correlate.Entity) string {
	var suggestions []string

	suggestions = append(suggestions, fmt.Sprintf("Create alerts for %s:", svc.Name))

	// Based on service type and metadata
	lang := svc.Metadata["language"]
	ports := svc.Metadata["ports"]

	if ports != "" {
		suggestions = append(suggestions, "  - Service down (health endpoint not responding)")
		suggestions = append(suggestions, "  - High error rate (5xx > 1%)")
		suggestions = append(suggestions, "  - High latency (p99 > 1s)")
	}

	suggestions = append(suggestions, "  - High memory usage (> 90%)")
	suggestions = append(suggestions, "  - High CPU usage (> 80%)")

	if lang == "Go" || lang == "Java" {
		suggestions = append(suggestions, "  - OOM / heap pressure")
	}

	suggestions = append(suggestions, "  - Error log spike (> 10 errors/5m)")

	return strings.Join(suggestions, "\n")
}

// checkMissingAlertTypes checks if common alert types are missing for a service.
func checkMissingAlertTypes(service string, existing []AlertRule) []Gap {
	var gaps []Gap

	has := make(map[string]bool)
	for _, r := range existing {
		lower := strings.ToLower(r.Title)
		if strings.Contains(lower, "down") || strings.Contains(lower, "health") {
			has["health"] = true
		}
		if strings.Contains(lower, "error") || strings.Contains(lower, "5xx") {
			has["errors"] = true
		}
		if strings.Contains(lower, "latency") || strings.Contains(lower, "response") {
			has["latency"] = true
		}
		if strings.Contains(lower, "memory") || strings.Contains(lower, "oom") {
			has["memory"] = true
		}
		if strings.Contains(lower, "disk") {
			has["disk"] = true
		}
	}

	essentialAlerts := map[string]string{
		"health":  "service health check (up/down)",
		"errors":  "error rate monitoring (5xx, exceptions)",
		"latency": "latency monitoring (p99 response time)",
		"memory":  "memory usage alert",
	}

	for alertType, description := range essentialAlerts {
		if !has[alertType] {
			gaps = append(gaps, Gap{
				Service:     service,
				Type:        "missing_alert_" + alertType,
				Severity:    "medium",
				Description: fmt.Sprintf("service %s has alerts but is missing: %s", service, description),
				Suggestion:  fmt.Sprintf("Add a %s alert for %s", alertType, service),
				DetectedAt:  time.Now(),
			})
		}
	}

	return gaps
}
