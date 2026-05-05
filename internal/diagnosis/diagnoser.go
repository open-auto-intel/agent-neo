// Package diagnosis defines the interface for incident diagnosis.
// The diagnoser correlates signals, matches NEO.md rules, and classifies
// incidents with severity and confidence.
package diagnosis

import (
	"context"

	"github.com/open-auto-intel/agent-neo/internal/observer"
)

// ToolCallRecord captures a single tool invocation during investigation.
type ToolCallRecord struct {
	Tool   string // skill name (e.g. "ssh-exec", "db-query")
	Args   string // arguments JSON
	Result string // truncated result
}

// Incident is a correlated group of signals pointing to a single root cause.
type Incident struct {
	ID             string
	Severity       Priority
	Category       string              // "infrastructure", "application", "database", "network", "security"
	Service        string              // which service this relates to
	Signals        []observer.Signal   // raw signals that formed this incident
	RootCause      string              // diagnosed root cause (or "unknown")
	Confidence     float64             // 0-1 confidence in diagnosis
	Remediation    string              // proposed fix
	SafetyGate     SafetyGate          // autonomous or human-approval-required
	Novel          bool                // true if this incident type has never been seen
	ToolTranscript []ToolCallRecord    // tool calls made during investigation
}

type Priority string

const (
	P0 Priority = "P0" // critical — service down, data loss risk
	P1 Priority = "P1" // high — degraded functionality
	P2 Priority = "P2" // medium — service crash, partial outage
	P3 Priority = "P3" // low — alert firing, non-urgent
	P4 Priority = "P4" // info — scheduled finding
	P5 Priority = "P5" // minor — quality regression
	P6 Priority = "P6" // trivial — housekeeping
)

type SafetyGate string

const (
	Autonomous    SafetyGate = "autonomous"
	HumanRequired SafetyGate = "human-approval-required"
)

// Diagnoser correlates signals into incidents.
type Diagnoser interface {
	// Diagnose takes raw signals and produces classified incidents.
	Diagnose(ctx context.Context, signals []observer.Signal) ([]Incident, error)
}
