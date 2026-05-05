// Package correlator provides deterministic signal correlation.
// Groups related signals by service before sending to LLM diagnosis.
// This pre-processing reduces LLM token usage and improves accuracy.
package correlator

import (
	"github.com/open-auto-intel/agent-neo/internal/observer"
)

// GroupByService partitions signals by service name.
func GroupByService(signals []observer.Signal) map[string][]observer.Signal {
	groups := make(map[string][]observer.Signal)
	for _, s := range signals {
		groups[s.Service] = append(groups[s.Service], s)
	}
	return groups
}

// FilterBySeverity returns signals at or above the given severity.
func FilterBySeverity(signals []observer.Signal, minSev observer.Severity) []observer.Signal {
	priority := map[observer.Severity]int{
		observer.SeverityCritical: 3,
		observer.SeverityWarn:     2,
		observer.SeverityInfo:     1,
	}

	minPriority := priority[minSev]
	var filtered []observer.Signal
	for _, s := range signals {
		if priority[s.Severity] >= minPriority {
			filtered = append(filtered, s)
		}
	}
	return filtered
}

// Deduplicate removes signals with the same source+service+name combination.
// Keeps the first occurrence.
func Deduplicate(signals []observer.Signal) []observer.Signal {
	seen := make(map[string]bool)
	var result []observer.Signal
	for _, s := range signals {
		key := s.Source + "|" + s.Service + "|" + s.Name
		if !seen[key] {
			seen[key] = true
			result = append(result, s)
		}
	}
	return result
}
