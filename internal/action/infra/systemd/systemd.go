// Package systemd implements service management actions.
// Restarts services via systemctl — single atomic commands only.
package systemd

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/open-auto-intel/agent-neo/internal/action"
)

// Manager handles systemd service operations.
type Manager struct{}

// New creates a systemd manager.
func New() *Manager { return &Manager{} }

// Restart restarts a systemd unit. Returns the result.
// Only runs locally — no SSH. Neo-agent runs on the same host as the services.
func (m *Manager) Restart(ctx context.Context, unit string) action.Result {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	// Single atomic command — no compound operators
	out, err := exec.CommandContext(ctx, "sudo", "systemctl", "restart", unit).CombinedOutput()
	if err != nil {
		return action.Result{
			Success: false,
			Message: fmt.Sprintf("restart %s failed: %v", unit, err),
			Details: map[string]string{"output": string(out)},
		}
	}

	// Verify it came up
	time.Sleep(2 * time.Second)
	statusOut, _ := exec.CommandContext(ctx, "systemctl", "is-active", unit).Output()
	status := strings.TrimSpace(string(statusOut))

	return action.Result{
		Success: status == "active",
		Message: fmt.Sprintf("%s is %s after restart", unit, status),
		Details: map[string]string{"status": status},
	}
}

// Status checks if a unit is active.
func (m *Manager) Status(ctx context.Context, unit string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	out, err := exec.CommandContext(ctx, "systemctl", "is-active", unit).Output()
	if err != nil {
		return "inactive", nil
	}
	return strings.TrimSpace(string(out)), nil
}
