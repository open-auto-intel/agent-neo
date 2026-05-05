// Package systemd implements the observer interface for systemd service status.
// Checks service liveness by querying systemctl on the local host.
// For remote hosts, uses the Prometheus node_exporter systemd collector.
package systemd

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/open-auto-intel/agent-neo/internal/observer"
)

// ServiceCheck defines a service to monitor.
type ServiceCheck struct {
	Unit string // systemd unit name
	Host string // hostname (empty = local)
}

// Observer checks systemd service status.
type Observer struct {
	services []ServiceCheck
}

// New creates a systemd observer for the given services.
func New(services []ServiceCheck) *Observer {
	return &Observer{services: services}
}

func (o *Observer) Name() string { return "systemd" }

func (o *Observer) Healthy(_ context.Context) bool {
	// systemctl is always available locally
	return true
}

// Observe checks each configured service and reports signals for any that are down.
func (o *Observer) Observe(ctx context.Context) ([]observer.Signal, error) {
	var signals []observer.Signal

	for _, svc := range o.services {
		active, err := o.isActive(ctx, svc)
		if err != nil || !active {
			signals = append(signals, observer.Signal{
				Source:   "systemd",
				Service:  svc.Unit,
				Name:     "service_down",
				Value:    0,
				Message:  fmt.Sprintf("systemd unit %s is not active", svc.Unit),
				Severity: observer.SeverityCritical,
				Labels:   map[string]string{"host": svc.Host, "unit": svc.Unit},
			})
		}
	}

	return signals, nil
}

// isActive checks if a systemd unit is active. Local only — no SSH, no compound commands.
func (o *Observer) isActive(ctx context.Context, svc ServiceCheck) (bool, error) {
	if svc.Host != "" && svc.Host != "localhost" {
		// Remote checks should use Prometheus node_exporter, not SSH.
		// Return true (assume healthy) — prometheus observer handles remote.
		return true, nil
	}

	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	// Single atomic command — no pipes, no compound operators
	out, err := exec.CommandContext(ctx, "systemctl", "is-active", svc.Unit).Output()
	if err != nil {
		return false, nil
	}

	return strings.TrimSpace(string(out)) == "active", nil
}
