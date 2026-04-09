// Package timeline reconstructs the full incident timeline from signals,
// investigations, fixes, deploys, and resolutions. Powers `neo timeline <incident>`.
package timeline

import (
	"fmt"
	"strings"
	"time"
)

// Event is a single entry in an incident timeline.
type Event struct {
	Time        time.Time `json:"time"`
	Type        string    `json:"type"`    // signal, investigation, correlation, fix, review, deploy, rollback, resolve, teach
	Source      string    `json:"source"`  // prometheus, t2, t3, human, etc.
	Summary     string    `json:"summary"`
	Details     string    `json:"details,omitempty"`
	Actor       string    `json:"actor,omitempty"` // neo-t1, neo-t3, alice@example.com
}

// Timeline is the full chain of events for an incident.
type Timeline struct {
	IncidentID  string    `json:"incident_id"`
	Service     string    `json:"service"`
	Severity    string    `json:"severity"`
	StartedAt   time.Time `json:"started_at"`
	ResolvedAt  time.Time `json:"resolved_at,omitempty"`
	Duration    string    `json:"duration,omitempty"`
	Events      []Event   `json:"events"`
}

// AddEvent appends an event to the timeline.
func (t *Timeline) AddEvent(e Event) {
	t.Events = append(t.Events, e)
	if t.StartedAt.IsZero() || e.Time.Before(t.StartedAt) {
		t.StartedAt = e.Time
	}
}

// Resolve marks the incident as resolved.
func (t *Timeline) Resolve(at time.Time, by string) {
	t.ResolvedAt = at
	t.Duration = at.Sub(t.StartedAt).Round(time.Second).String()
	t.AddEvent(Event{Time: at, Type: "resolve", Source: "human", Summary: "incident resolved", Actor: by})
}

// Format produces a human-readable timeline for CLI or issue body.
func (t *Timeline) Format() string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("## Incident Timeline: %s\n", t.IncidentID))
	b.WriteString(fmt.Sprintf("Service: %s | Severity: %s\n", t.Service, t.Severity))
	if !t.ResolvedAt.IsZero() {
		b.WriteString(fmt.Sprintf("Duration: %s (resolved)\n", t.Duration))
	} else {
		b.WriteString(fmt.Sprintf("Duration: %s (ongoing)\n", time.Since(t.StartedAt).Round(time.Second)))
	}
	b.WriteString("\n```\n")

	for _, e := range t.Events {
		ts := e.Time.Format("15:04:05")
		actor := ""
		if e.Actor != "" {
			actor = " (" + e.Actor + ")"
		}
		icon := timelineIcon(e.Type)
		b.WriteString(fmt.Sprintf("%s %s [%s]%s %s\n", ts, icon, e.Type, actor, e.Summary))
	}
	b.WriteString("```\n")

	return b.String()
}

func timelineIcon(eventType string) string {
	switch eventType {
	case "signal":
		return "!"
	case "correlation":
		return "~"
	case "investigation":
		return "?"
	case "fix":
		return ">"
	case "review":
		return "R"
	case "deploy":
		return "D"
	case "rollback":
		return "X"
	case "resolve":
		return "."
	case "teach":
		return "+"
	default:
		return "-"
	}
}
