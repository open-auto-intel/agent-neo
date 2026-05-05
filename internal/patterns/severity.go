// Package patterns — deterministic severity mapping.
// Severity comes from observer source + signal severity + service overrides,
// NOT from LLM classification. The LLM provides root cause and remediation only.
package patterns

import (
	"github.com/open-auto-intel/agent-neo/internal/observer"
)

// Severity priority levels (lower = more urgent).
var severityOrder = map[string]int{
	"P0": 0, "P1": 1, "P2": 2, "P3": 3, "P4": 4, "P5": 5, "P6": 6,
}

// defaultSeverity maps observer:signalSeverity to a default priority.
var defaultSeverity = map[string]string{
	"systemd:critical":    "P2", // service crash
	"systemd:warn":        "P4", // service degraded
	"prometheus:critical":  "P3", // alert firing
	"prometheus:warn":      "P5", // quality issue
	"grafana:critical":     "P3", // alert firing
	"grafana:warn":         "P5", // quality issue
	"loki:critical":        "P3", // log error pattern
	"loki:warn":            "P5", // log warning pattern
}

// serviceFloor can be populated from configuration to set minimum severity per service.
// Example: {"production-db": "P1"} ensures database issues are always at least P1.
var serviceFloor = map[string]string{}

// SetServiceFloor configures the minimum severity for a service.
func SetServiceFloor(service, minSeverity string) {
	serviceFloor[service] = minSeverity
}

// DetermineSeverity computes severity deterministically from signal metadata.
// Priority order: pattern severity_cap > service floor > observer:severity default > P6.
func DetermineSeverity(sig observer.Signal, patternCap string) string {
	// Start with default based on observer + signal severity
	key := sig.Source + ":" + string(sig.Severity)
	sev, ok := defaultSeverity[key]
	if !ok {
		sev = "P6" // housekeeping fallback
	}

	// Apply service floor
	if floor, ok := serviceFloor[sig.Service]; ok {
		if moreUrgent(floor, sev) {
			sev = floor
		}
	}

	// Apply pattern severity cap (can only lower priority, not raise it)
	if patternCap != "" {
		if lessUrgent(patternCap, sev) {
			sev = patternCap
		}
	}

	return sev
}

// moreUrgent returns true if a is more urgent than b (lower P number).
func moreUrgent(a, b string) bool {
	return severityOrder[a] < severityOrder[b]
}

// lessUrgent returns true if a is less urgent than b (higher P number).
func lessUrgent(a, b string) bool {
	return severityOrder[a] > severityOrder[b]
}
