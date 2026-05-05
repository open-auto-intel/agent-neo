// Package coordinator — signal diffing.
// Tracks signals from the previous sweep and only passes through novel or
// significantly changed signals. Eliminates the "1300 identical signals every sweep" problem.
package coordinator

import (
	"fmt"
	"log"
	"math"

	"github.com/open-auto-intel/agent-neo/internal/diagnosis"
	"github.com/open-auto-intel/agent-neo/internal/observer"
)

// ToolCallRecord is an alias for use in this package.
type ToolCallRecord = diagnosis.ToolCallRecord

// signalAliases maps Grafana alert names to their canonical Prometheus/observer equivalents.
// Both observers report the same underlying condition — normalize so dedup and patterns
// see a single signal name regardless of source.
var signalAliases = map[string]string{
	"Memory Usage >90%":                "memory_pressure",
	"Optimizer Down (match)":           "optimizer_service_down",
	// Signal aliases loaded from configuration
	"Soaking Profile Below Sharpe Floor": "soaking_below_floor",
	"Profile Has Negative OOS Sharpe":  "negative_sharpe_profile",
	"Composite Score Regression":       "baseline_regression_surge",
	"Markets Permanently Disabled":     "markets_disabled",
}

// normalizeSignalAliases replaces Grafana alert names with canonical signal names.
// Preserves the original name in Labels["original_signal"] for audit trail.
func normalizeSignalAliases(signals []observer.Signal) []observer.Signal {
	aliased := 0
	for i, s := range signals {
		if canonical, ok := signalAliases[s.Name]; ok {
			if signals[i].Labels == nil {
				signals[i].Labels = make(map[string]string)
			}
			signals[i].Labels["original_signal"] = s.Name
			signals[i].Name = canonical
			aliased++
		}
	}
	if aliased > 0 {
		log.Printf("[neo] signal aliases: normalized %d signals", aliased)
	}
	return signals
}

// SignalFingerprint uniquely identifies a signal across sweeps.
type SignalFingerprint struct {
	Observer string
	Service  string
	Name     string
	Host     string // from Labels["instance"] or Labels["host"]
}

// diffSignals returns only signals that are new or significantly changed since last sweep.
func (c *Coordinator) diffSignals(current []observer.Signal) []observer.Signal {
	c.mu.Lock()
	defer c.mu.Unlock()

	currentMap := make(map[SignalFingerprint]float64, len(current))
	var novel []observer.Signal

	for _, s := range current {
		fp := fingerprint(s)
		currentMap[fp] = s.Value

		prevVal, existed := c.prevSignals[fp]
		if !existed {
			// New signal — never seen before
			novel = append(novel, s)
		} else if significantChange(prevVal, s.Value) {
			// Value changed significantly
			novel = append(novel, s)
		}
		// else: same signal, same value — skip
	}

	// Update for next sweep
	c.prevSignals = currentMap

	if len(novel) < len(current) {
		log.Printf("[neo] signal diff: %d/%d novel (skipped %d unchanged)",
			len(novel), len(current), len(current)-len(novel))
	}

	return novel
}

func fingerprint(s observer.Signal) SignalFingerprint {
	host := s.Labels["instance"]
	if host == "" {
		host = s.Labels["host"]
	}
	if host == "" {
		host = s.Labels["claimed_by"]
	}
	if host == "" {
		host = s.Labels["profile"]
	}
	return SignalFingerprint{
		Observer: s.Source,
		Service:  s.Service,
		Name:     s.Name,
		Host:     host,
	}
}

// significantChange returns true if the value changed meaningfully.
// For values near zero, use absolute threshold. For larger values, use percentage.
func significantChange(prev, current float64) bool {
	diff := math.Abs(current - prev)
	if diff < 0.01 {
		return false // negligible change
	}
	if math.Abs(prev) < 1 {
		return diff > 0.5 // absolute threshold for small values
	}
	return diff/math.Abs(prev) > 0.1 // 10% relative change
}

// validateDiagnosis checks the LLM's root cause against evidence from tool outputs.
// Returns a warning message if contradictions are found, empty string if clean.
func validateDiagnosis(rootCause string, toolTranscript []ToolCallRecord) string {
	lower := toLower(rootCause)

	for _, tc := range toolTranscript {
		resultLower := toLower(tc.Result)

		// Contradiction: LLM says "down" or "not active" but tool output shows "active (running)"
		if (contains(lower, "not active") || contains(lower, "is down") || contains(lower, "completely down")) &&
			contains(resultLower, "active (running)") {
			return fmt.Sprintf("CONTRADICTION: diagnosis says service down, but %s returned 'active (running)'", tc.Tool)
		}

		// Contradiction: LLM says "permission denied" or "inaccessible" but tool returned valid data (>50 chars, no error)
		if (contains(lower, "permission denied") || contains(lower, "inaccessible via ssh")) &&
			tc.Tool == "ssh-exec" && len(tc.Result) > 50 && !contains(resultLower, "error") && !contains(resultLower, "permission denied") {
			return fmt.Sprintf("CONTRADICTION: diagnosis says SSH inaccessible, but ssh-exec returned %d chars of valid data", len(tc.Result))
		}

		// Contradiction: LLM says "no logs" but loki-query returned data
		if contains(lower, "no logs") && tc.Tool == "loki-query" && len(tc.Result) > 50 {
			return fmt.Sprintf("CONTRADICTION: diagnosis says no logs, but loki-query returned %d chars", len(tc.Result))
		}
	}

	return "" // no contradictions
}

func toLower(s string) string {
	b := make([]byte, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		} else {
			b[i] = c
		}
	}
	return string(b)
}

func contains(s, substr string) bool {
	return len(s) >= len(substr) && findSubstring(s, substr)
}

func findSubstring(s, sub string) bool {
	for i := 0; i <= len(s)-len(sub); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
