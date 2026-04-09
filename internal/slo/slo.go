// Package slo tracks SLA/SLO compliance and error budget burn rate.
// Queries Prometheus for SLI metrics, computes remaining error budget,
// and alerts when burn rate is too high.
package slo

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// SLO defines a Service Level Objective.
type SLO struct {
	Name      string  `yaml:"name"`      // "api-availability"
	Service   string  `yaml:"service"`
	Metric    string  `yaml:"metric"`    // PromQL for the SLI
	Target    float64 `yaml:"target"`    // 0.999 = 99.9%
	Window    string  `yaml:"window"`    // "30d"
}

// SLOStatus is the current state of an SLO.
type SLOStatus struct {
	SLO            SLO
	Current        float64       // current SLI value (e.g. 0.998)
	ErrorBudget    float64       // total budget (1 - target) as minutes
	BudgetConsumed float64       // minutes consumed
	BudgetRemaining float64      // minutes remaining
	BurnRate       float64       // current burn rate (1.0 = normal, 2.0 = 2x faster than expected)
	Healthy        bool
	Message        string
}

// MetricsQuerier queries Prometheus for SLO metrics.
type MetricsQuerier interface {
	QueryInstant(ctx context.Context, query string) (float64, error)
}

// Tracker evaluates SLOs against live metrics.
type Tracker struct {
	slos    []SLO
	metrics MetricsQuerier
}

// NewTracker creates an SLO tracker.
func NewTracker(slos []SLO, metrics MetricsQuerier) *Tracker {
	return &Tracker{slos: slos, metrics: metrics}
}

// Evaluate checks all SLOs and returns their current status.
func (t *Tracker) Evaluate(ctx context.Context) []SLOStatus {
	var statuses []SLOStatus

	for _, slo := range t.slos {
		status := t.evaluateSLO(ctx, slo)
		statuses = append(statuses, status)
	}

	return statuses
}

func (t *Tracker) evaluateSLO(ctx context.Context, slo SLO) SLOStatus {
	status := SLOStatus{SLO: slo}

	val, err := t.metrics.QueryInstant(ctx, slo.Metric)
	if err != nil {
		status.Message = "query failed: " + err.Error()
		return status
	}

	status.Current = val

	// Calculate error budget
	windowMinutes := parseWindowMinutes(slo.Window)
	errorBudgetFraction := 1.0 - slo.Target // e.g. 0.001 for 99.9%
	status.ErrorBudget = windowMinutes * errorBudgetFraction

	// Budget consumed = (1 - current SLI) * window
	errorFraction := 1.0 - val
	status.BudgetConsumed = windowMinutes * errorFraction
	status.BudgetRemaining = status.ErrorBudget - status.BudgetConsumed

	// Burn rate = actual error rate / allowed error rate
	if errorBudgetFraction > 0 {
		status.BurnRate = errorFraction / errorBudgetFraction
	}

	status.Healthy = status.BudgetRemaining > 0

	if status.BudgetRemaining <= 0 {
		status.Message = fmt.Sprintf("ERROR BUDGET EXHAUSTED: %.1f min over budget", -status.BudgetRemaining)
	} else if status.BurnRate > 2.0 {
		hoursLeft := status.BudgetRemaining / (errorFraction * 60)
		status.Message = fmt.Sprintf("BURNING FAST: %.1fx burn rate, budget exhausted in %.1f hours", status.BurnRate, hoursLeft)
	} else {
		status.Message = fmt.Sprintf("healthy: %.2f%% (target: %.2f%%), %.0f min budget remaining",
			val*100, slo.Target*100, status.BudgetRemaining)
	}

	return status
}

// Format produces a human-readable SLO report.
func FormatStatus(statuses []SLOStatus) string {
	var b strings.Builder
	b.WriteString("SLO Status\n\n")

	for _, s := range statuses {
		icon := "G"
		if !s.Healthy {
			icon := "R"
			_ = icon
		} else if s.BurnRate > 2.0 {
			icon = "Y"
		}

		b.WriteString(fmt.Sprintf("  %s %-30s %s\n", icon, s.SLO.Name, s.Message))
	}

	return b.String()
}

func parseWindowMinutes(window string) float64 {
	dur, err := time.ParseDuration(window)
	if err != nil {
		// Try custom formats: "30d", "7d"
		var days int
		fmt.Sscanf(window, "%dd", &days)
		if days > 0 {
			return float64(days) * 24 * 60
		}
		return 30 * 24 * 60 // default 30 days
	}
	return dur.Minutes()
}
