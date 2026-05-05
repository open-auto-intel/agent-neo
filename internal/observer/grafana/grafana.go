// Package grafana implements the observer interface for Grafana alert webhooks.
// Receives webhook payloads via the API server and converts them to signals.
package grafana

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"sync"

	"github.com/open-auto-intel/agent-neo/internal/observer"
)

// Observer receives Grafana alert webhook payloads and converts to signals.
type Observer struct {
	mu      sync.Mutex
	pending []observer.Signal
	alertCh <-chan []byte
}

// New creates a Grafana webhook observer.
// alertCh receives raw webhook payloads from the API server.
func New(alertCh <-chan []byte) *Observer {
	return &Observer{alertCh: alertCh}
}

func (o *Observer) Name() string { return "grafana" }

func (o *Observer) Healthy(_ context.Context) bool { return true }

// Observe drains the alert channel and returns any pending signals.
func (o *Observer) Observe(_ context.Context) ([]observer.Signal, error) {
	// Drain channel into pending
	for {
		select {
		case payload := <-o.alertCh:
			signals := parseGrafanaPayload(payload)
			o.mu.Lock()
			o.pending = append(o.pending, signals...)
			o.mu.Unlock()
		default:
			goto done
		}
	}
done:

	o.mu.Lock()
	signals := o.pending
	o.pending = nil
	o.mu.Unlock()

	return signals, nil
}

// parseGrafanaPayload converts a Grafana webhook JSON payload into signals.
func parseGrafanaPayload(data []byte) []observer.Signal {
	var payload grafanaWebhook
	if err := json.Unmarshal(data, &payload); err != nil {
		log.Printf("WARN grafana => parseGrafanaPayload: unmarshal error: %v", err)
		return nil
	}

	log.Printf("[neo] grafana webhook: status=%s, alerts=%d", payload.Status, len(payload.Alerts))

	var signals []observer.Signal
	for _, alert := range payload.Alerts {
		sev := observer.SeverityWarn
		if alert.Labels["severity"] == "critical" {
			sev = observer.SeverityCritical
		}

		service := alert.Labels["service"]
		if service == "" {
			service = "unknown"
		}

		summary := alert.Annotations["summary"]

		// Detect garbled Grafana template output (e.g. %!f from printf on structs,
		// or [no value] from unresolved template variables) and skip the signal.
		if strings.Contains(summary, "%!f(") || strings.Contains(summary, "%!s(") ||
			strings.Contains(summary, "[no value]") {
			log.Printf("WARN grafana => parseGrafanaPayload: garbled summary for %s, skipping: %q",
				alert.Labels["alertname"], summary)
			continue
		}

		log.Printf("[neo] grafana alert: status=%s alertname=%s service=%s severity=%s summary=%q",
			alert.Status, alert.Labels["alertname"], service, alert.Labels["severity"], summary)

		signals = append(signals, observer.Signal{
			Source:   "grafana",
			Service:  service,
			Name:     alert.Labels["alertname"],
			Value:    0,
			Message:  summary,
			Severity: sev,
			Labels:   alert.Labels,
		})
	}

	return signals
}

type grafanaWebhook struct {
	Status string         `json:"status"`
	Alerts []grafanaAlert `json:"alerts"`
}

type grafanaAlert struct {
	Status      string            `json:"status"`
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations"`
	StartsAt    string            `json:"startsAt"`
	EndsAt      string            `json:"endsAt"`
}
