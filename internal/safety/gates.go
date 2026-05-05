// Package safety evaluates whether an action is safe to execute autonomously.
// Safety rules are loaded from configuration, not hardcoded.
package safety

import (
	"strings"

	"github.com/open-auto-intel/agent-neo/internal/diagnosis"
)

// Rules holds the safety configuration loaded from neo.yaml.
type Rules struct {
	// Services that always require human approval.
	humanRequiredServices []string
	// Services that are autonomous.
	autonomousServices []string
	// Action types that always require human approval.
	humanRequiredActions []string
	// Action types that are autonomous.
	autonomousActions []string
}

// NewRules creates safety rules from config.
func NewRules(humanServices, autoServices, humanActions, autoActions []string) *Rules {
	return &Rules{
		humanRequiredServices: humanServices,
		autonomousServices:    autoServices,
		humanRequiredActions:  humanActions,
		autonomousActions:     autoActions,
	}
}

// DefaultRules returns conservative defaults — everything requires human approval
// except restarts.
func DefaultRules() *Rules {
	return &Rules{
		humanRequiredActions: []string{"schema_change", "deploy"},
		autonomousActions:    []string{"restart"},
	}
}

// Evaluate returns the safety gate for a proposed action on a service.
func (r *Rules) Evaluate(service, actionType string) diagnosis.SafetyGate {
	svc := strings.ToLower(service)
	act := strings.ToLower(actionType)

	// Never self-modify without human approval
	if svc == "agent-neo" || svc == "neo" {
		return diagnosis.HumanRequired
	}

	// Check explicit human-required services
	for _, s := range r.humanRequiredServices {
		if matchPattern(svc, strings.ToLower(s)) {
			return diagnosis.HumanRequired
		}
	}

	// Check explicit human-required actions
	for _, a := range r.humanRequiredActions {
		if strings.ToLower(a) == act {
			return diagnosis.HumanRequired
		}
	}

	// Check explicit autonomous services
	for _, s := range r.autonomousServices {
		if matchPattern(svc, strings.ToLower(s)) {
			return diagnosis.Autonomous
		}
	}

	// Check explicit autonomous actions
	for _, a := range r.autonomousActions {
		if strings.ToLower(a) == act {
			return diagnosis.Autonomous
		}
	}

	// Default: require human approval for unknown services/actions
	return diagnosis.HumanRequired
}

// IsCriticalPath returns true if the file path touches critical service code.
// Override this in your safety configuration for domain-specific rules.
func (r *Rules) IsCriticalPath(service, filePath string) bool {
	// Check if service is human-required
	for _, s := range r.humanRequiredServices {
		if matchPattern(strings.ToLower(service), strings.ToLower(s)) {
			return true
		}
	}
	return false
}

// matchPattern supports simple glob matching with * suffix.
func matchPattern(value, pattern string) bool {
	if strings.HasSuffix(pattern, "*") {
		return strings.HasPrefix(value, strings.TrimSuffix(pattern, "*"))
	}
	return value == pattern
}
