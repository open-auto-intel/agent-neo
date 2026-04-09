// ServiceDiag skill runs diagnostic checks on a specific service.
// Checks systemd status, recent log lines, port availability.
package skills

import (
	"context"
	"fmt"
	"net"
	"os/exec"
	"strings"
	"time"
)

// ServiceDiagSkill runs targeted diagnostics on a service.
type ServiceDiagSkill struct {
	// remoteOnlyServices lists services that don't run locally.
	// Checking systemd for these locally would always show "NOT ACTIVE".
	remoteOnlyServices map[string]string
}

// NewServiceDiagSkill creates the skill. Pass remote-only services (name → note) or nil.
func NewServiceDiagSkill(remoteOnly map[string]string) *ServiceDiagSkill {
	if remoteOnly == nil {
		remoteOnly = make(map[string]string)
	}
	return &ServiceDiagSkill{remoteOnlyServices: remoteOnly}
}

func (s *ServiceDiagSkill) Name() string        { return "service-diag" }
func (s *ServiceDiagSkill) Description() string  { return "Run diagnostic checks on a service: systemd status, log tail, port check" }

// Execute runs diagnostics. input["service"] is the systemd unit name.
// Optional: input["port"] for TCP port check, input["log_lines"] for tail count.
func (s *ServiceDiagSkill) Execute(ctx context.Context, input map[string]string) (Result, error) {
	service := input["service"]
	if service == "" {
		return Result{Success: false, Output: "no service specified"}, nil
	}

	if where, ok := s.remoteOnlyServices[service]; ok {
		return Result{
			Success: true,
			Output:  fmt.Sprintf("NOTE: %s %s — use ssh-exec to check this service remotely.", service, where),
		}, nil
	}

	var output strings.Builder

	output.WriteString("=== systemd status ===\n")
	statusCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	statusOut, err := exec.CommandContext(statusCtx, "systemctl", "is-active", service).Output()
	if err != nil {
		output.WriteString(fmt.Sprintf("NOT ACTIVE (err: %v)\n", err))
	} else {
		output.WriteString(strings.TrimSpace(string(statusOut)) + "\n")
	}

	output.WriteString("\n=== last 20 log lines ===\n")
	lines := input["log_lines"]
	if lines == "" {
		lines = "20"
	}
	journalCtx, cancel2 := context.WithTimeout(ctx, 5*time.Second)
	defer cancel2()
	journalOut, _ := exec.CommandContext(journalCtx, "journalctl", "-u", service, "-n", lines, "--no-pager").Output()
	output.Write(journalOut)

	if port := input["port"]; port != "" {
		output.WriteString(fmt.Sprintf("\n=== port %s ===\n", port))
		conn, err := net.DialTimeout("tcp", "127.0.0.1:"+port, 3*time.Second)
		if err != nil {
			output.WriteString("CLOSED or UNREACHABLE\n")
		} else {
			conn.Close()
			output.WriteString("OPEN\n")
		}
	}

	return Result{
		Success: true,
		Output:  output.String(),
	}, nil
}
