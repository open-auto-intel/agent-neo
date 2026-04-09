// Package diagnosis provides response validation for LLM-generated diagnoses.
// Catches hallucinations by cross-checking against known facts.
// If validation fails, the diagnosis is rejected and escalated to Claude.
package diagnosis

import (
	"strings"
)

// KnownServices is the set of real services in the platform.
var KnownServices = map[string]bool{
	// Services are discovered from configuration
	"api":                 true,
	"monitoring-service":  true,
	"agent-neo":           true,
	"infrastructure":      true,
	"unknown":             true, // allowed for escalation
}

// KnownTables is a subset of real MySQL tables.
var KnownTables = map[string]bool{
	"optimize_profiles": true, "optimize_profile_mutations": true,
	"optimize_profile_history": true, "optimize_generations": true,
	"optimize_branches": true, "optimize_lhc_runs": true,
	"optimize_seed_queue": true, "optimize_seed_runs": true,
	"optimize_param_stats": true, "optimize_branch_signals": true,
	"orders": true, "alerts": true, "service_versions": true,
	"scoring_settings": true, "trader_settings": true,
	"prices": true, "prices_1m": true, "prices_5m": true,
	"prices_15m": true, "prices_1h": true, "prices_4h": true, "prices_1w": true,
	"signals": true, "signals_1m": true, "signals_5m": true,
	"signals_15m": true, "signals_1h": true, "signals_4h": true, "signals_1w": true,
	"markets": true, "pips": true, "articles": true,
	"pair_summary": true, "feed_sites": true,
}

// HallucinationMarkers are phrases that indicate the model invented something.
var HallucinationMarkers = []string{
	"approval console",
	"admin dashboard",
	"manual trigger",
	"lambda",
	"kubernetes",
	"docker",
	"container",
	"microservice gateway",
	"api gateway",
	"load balancer",
	"nginx",
	"redis",
	"kafka",
	"rabbitmq",
	"mongodb",
	"postgresql",
}

// UncertaintyMarkers indicate the model is guessing (lower confidence override).
var UncertaintyMarkers = []string{
	"possibly",
	"might be",
	"could be caused",
	"may indicate",
	"it's unclear",
	"not enough data",
	"speculative",
	"one possibility",
	"hard to determine",
}

// ValidateIncidents checks a list of incidents for hallucinations and returns
// (valid incidents, rejected incidents, escalate bool).
// If any incident references non-existent services or contains hallucination
// markers, it's rejected. If >50% rejected, escalate everything to Claude.
func ValidateIncidents(incidents []Incident) (valid []Incident, rejected []Incident, escalate bool) {
	for i := range incidents {
		inc := &incidents[i]
		issues := validateSingle(inc)
		if len(issues) > 0 {
			inc.RootCause = "REJECTED: " + strings.Join(issues, "; ") + " | Original: " + inc.RootCause
			rejected = append(rejected, *inc)
		} else {
			// Check for uncertainty — override confidence
			if containsUncertainty(inc.RootCause) || containsUncertainty(inc.Remediation) {
				if inc.Confidence > 0.5 {
					inc.Confidence = 0.4 // force low confidence
				}
			}
			valid = append(valid, *inc)
		}
	}

	// If more than half were rejected, don't trust any of them
	if len(rejected) > 0 && len(rejected) >= len(valid) {
		escalate = true
	}

	return valid, rejected, escalate
}

func validateSingle(inc *Incident) []string {
	var issues []string

	// Check service name exists
	if !KnownServices[inc.Service] {
		issues = append(issues, "unknown service: "+inc.Service)
	}

	// Check for hallucination markers in root cause and remediation
	combined := strings.ToLower(inc.RootCause + " " + inc.Remediation)
	for _, marker := range HallucinationMarkers {
		if strings.Contains(combined, marker) {
			issues = append(issues, "hallucination marker: "+marker)
			break
		}
	}

	// Check severity is valid
	validSeverity := map[Priority]bool{P0: true, P1: true, P2: true, P3: true, P4: true, P5: true, P6: true}
	if !validSeverity[inc.Severity] {
		issues = append(issues, "invalid severity: "+string(inc.Severity))
	}

	// Check safety gate is valid
	if inc.SafetyGate != Autonomous && inc.SafetyGate != HumanRequired {
		issues = append(issues, "invalid safety gate: "+string(inc.SafetyGate))
	}

	// ESCALATE signal — model explicitly says it can't diagnose
	if strings.Contains(strings.ToLower(inc.RootCause), "escalate") {
		inc.Novel = true
		inc.Confidence = 0.0
	}

	return issues
}

func containsUncertainty(text string) bool {
	lower := strings.ToLower(text)
	for _, marker := range UncertaintyMarkers {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}
