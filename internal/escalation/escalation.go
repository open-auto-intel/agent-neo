// Package escalation handles human handoff when Neo can't fix something.
// Integrates with PagerDuty/OpsGenie to page the right person at the right time.
package escalation

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"
)

// Severity thresholds for escalation.
const (
	PageThreshold  = "P0" // page immediately
	AlertThreshold = "P1" // alert but don't wake anyone
)

// Policy defines when and how to escalate.
type Policy struct {
	Service        string        `yaml:"service"`
	PageSeverities []string      `yaml:"page_severities"` // ["P0"] = page for P0 only
	AlertAfter     time.Duration `yaml:"alert_after"`      // alert if unresolved after this
	PageAfter      time.Duration `yaml:"page_after"`       // page if unresolved after this
	Channel        string        `yaml:"channel"`          // slack channel for alerts
}

// Escalator decides when to hand off to humans.
type Escalator struct {
	policies  []Policy
	pager     Pager
	notifier  Notifier
	tracked   map[string]*TrackedIncident
}

// Pager sends pages (PagerDuty, OpsGenie, etc).
type Pager interface {
	Page(ctx context.Context, title, body, service, severity string) error
}

// Notifier sends non-urgent alerts (Slack, webhook).
type Notifier interface {
	Alert(ctx context.Context, channel, title, body string) error
}

// TrackedIncident is an incident being monitored for escalation.
type TrackedIncident struct {
	ID        string
	Service   string
	Severity  string
	StartedAt time.Time
	Alerted   bool
	Paged     bool
}

// NewEscalator creates an escalator.
func NewEscalator(policies []Policy, pager Pager, notifier Notifier) *Escalator {
	return &Escalator{
		policies: policies,
		pager:    pager,
		notifier: notifier,
		tracked:  make(map[string]*TrackedIncident),
	}
}

// Track begins monitoring an incident for escalation.
func (e *Escalator) Track(id, service, severity string) {
	e.tracked[id] = &TrackedIncident{
		ID: id, Service: service, Severity: severity, StartedAt: time.Now(),
	}
}

// Resolve stops tracking an incident.
func (e *Escalator) Resolve(id string) {
	delete(e.tracked, id)
}

// Check evaluates all tracked incidents and escalates as needed.
func (e *Escalator) Check(ctx context.Context) {
	now := time.Now()

	for _, inc := range e.tracked {
		policy := e.findPolicy(inc.Service)
		if policy == nil {
			continue
		}

		age := now.Sub(inc.StartedAt)

		// Immediate page for critical severities
		if !inc.Paged && shouldPageImmediately(inc.Severity, policy.PageSeverities) {
			e.page(ctx, inc, "immediate escalation — "+inc.Severity)
			inc.Paged = true
			continue
		}

		// Alert after threshold
		if !inc.Alerted && policy.AlertAfter > 0 && age > policy.AlertAfter {
			e.alert(ctx, inc, policy.Channel, fmt.Sprintf("unresolved for %s", age.Round(time.Minute)))
			inc.Alerted = true
		}

		// Page after threshold
		if !inc.Paged && policy.PageAfter > 0 && age > policy.PageAfter {
			e.page(ctx, inc, fmt.Sprintf("unresolved for %s — paging", age.Round(time.Minute)))
			inc.Paged = true
		}
	}
}

func (e *Escalator) findPolicy(service string) *Policy {
	for i, p := range e.policies {
		if p.Service == service || p.Service == "*" {
			return &e.policies[i]
		}
	}
	return nil
}

func shouldPageImmediately(severity string, pageSeverities []string) bool {
	for _, s := range pageSeverities {
		if strings.EqualFold(s, severity) {
			return true
		}
	}
	return false
}

func (e *Escalator) page(ctx context.Context, inc *TrackedIncident, reason string) {
	if e.pager == nil {
		log.Printf("[escalation] WOULD PAGE for %s/%s: %s (no pager configured)", inc.Service, inc.ID, reason)
		return
	}
	title := fmt.Sprintf("[%s] %s — %s", inc.Severity, inc.Service, reason)
	e.pager.Page(ctx, title, reason, inc.Service, inc.Severity)
	log.Printf("[escalation] PAGED for %s/%s: %s", inc.Service, inc.ID, reason)
}

func (e *Escalator) alert(ctx context.Context, inc *TrackedIncident, channel, reason string) {
	if e.notifier == nil {
		log.Printf("[escalation] WOULD ALERT %s for %s/%s: %s (no notifier configured)", channel, inc.Service, inc.ID, reason)
		return
	}
	title := fmt.Sprintf("[%s] %s — %s", inc.Severity, inc.Service, reason)
	e.notifier.Alert(ctx, channel, title, reason)
	log.Printf("[escalation] ALERTED %s for %s/%s: %s", channel, inc.Service, inc.ID, reason)
}
