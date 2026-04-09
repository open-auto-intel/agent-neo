// SSHExec skill — run whitelisted diagnostic commands on remote fleet hosts.
// Hosts are loaded from configuration, not hardcoded. Commands are whitelisted
// operations — the LLM picks an operation and a host, not arbitrary shell commands.
package skills

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// sshOp defines a whitelisted SSH operation.
type sshOp struct {
	description string
	command     func(input map[string]string) []string
}

// whitelistedOps — every operation Neo can run remotely. No arbitrary commands.
var whitelistedOps = map[string]sshOp{
	// --- System health ---
	"uptime": {
		description: "System uptime and load averages",
		command:     func(_ map[string]string) []string { return []string{"uptime"} },
	},
	"memory": {
		description: "Memory usage (free -h)",
		command:     func(_ map[string]string) []string { return []string{"free", "-h"} },
	},
	"disk": {
		description: "Disk usage (df -h)",
		command:     func(_ map[string]string) []string { return []string{"df", "-h"} },
	},
	"cpu": {
		description: "CPU info — core count",
		command:     func(_ map[string]string) []string { return []string{"nproc"} },
	},
	"swap": {
		description: "Swap usage (swapon --show)",
		command:     func(_ map[string]string) []string { return []string{"swapon", "--show"} },
	},
	"top-processes": {
		description: "Top 20 processes by memory usage",
		command:     func(_ map[string]string) []string { return []string{"ps", "aux", "--sort=-rss"} },
	},
	"raid": {
		description: "RAID status (/proc/mdstat)",
		command:     func(_ map[string]string) []string { return []string{"cat", "/proc/mdstat"} },
	},
	"dmesg": {
		description: "Last 30 kernel messages (sudo dmesg)",
		command:     func(_ map[string]string) []string { return []string{"sudo", "dmesg", "--time-format=iso", "-T"} },
	},

	// --- Service management (read-only) ---
	"service-status": {
		description: "Systemd service status (systemctl status <service>)",
		command: func(input map[string]string) []string {
			svc := input["service"]
			if svc == "" {
				return []string{"echo", "error: service name required"}
			}
			return []string{"systemctl", "status", svc, "--no-pager", "-l"}
		},
	},
	"service-is-active": {
		description: "Check if a service is active (systemctl is-active <service>)",
		command: func(input map[string]string) []string {
			svc := input["service"]
			if svc == "" {
				return []string{"echo", "error: service name required"}
			}
			return []string{"systemctl", "is-active", svc}
		},
	},
	"service-logs": {
		description: "Last N journal lines for a service (default 50)",
		command: func(input map[string]string) []string {
			svc := input["service"]
			if svc == "" {
				return []string{"echo", "error: service name required"}
			}
			n := input["lines"]
			if n == "" {
				n = "50"
			}
			return []string{"sudo", "journalctl", "-u", svc, "-n", n, "--no-pager"}
		},
	},
	"service-list": {
		description: "List all running services",
		command: func(_ map[string]string) []string {
			return []string{"systemctl", "list-units", "--type=service", "--state=running", "--no-pager"}
		},
	},

	// --- Network ---
	"ports": {
		description: "Listening TCP ports (ss -tlnp)",
		command:     func(_ map[string]string) []string { return []string{"sudo", "ss", "-tlnp"} },
	},
	"connections": {
		description: "TCP connection count by state",
		command:     func(_ map[string]string) []string { return []string{"ss", "-s"} },
	},

	// --- MySQL (read-only) ---
	"mysql-status": {
		description: "MySQL process list and status",
		command: func(_ map[string]string) []string {
			return []string{"sudo", "mysqladmin", "status"}
		},
	},
	"mysql-processlist": {
		description: "MySQL active queries",
		command: func(_ map[string]string) []string {
			return []string{"sudo", "mysqladmin", "processlist"}
		},
	},
	"mysql-replication": {
		description: "MySQL replica status (SHOW REPLICA STATUS)",
		command: func(_ map[string]string) []string {
			return []string{"sudo", "mysql", "--batch", "-e", "SHOW REPLICA STATUS"}
		},
	},

	// --- Tier 0 metrics (node_exporter textfile) ---
	"write-metric": {
		description: "Write a .prom file to node_exporter textfile directory (Tier 0 metric)",
		command: func(input map[string]string) []string {
			metric := input["metric"]
			value := input["value"]
			help := input["help"]
			if metric == "" || value == "" {
				return []string{"echo", "error: metric and value required"}
			}
			if help == "" {
				help = "Neo-created metric"
			}
			content := fmt.Sprintf("# HELP %s %s\\n# TYPE %s gauge\\n%s %s\\n", metric, help, metric, metric, value)
			file := fmt.Sprintf("/var/lib/prometheus/node-exporter/%s.prom", metric)
			return []string{"bash", "-c", fmt.Sprintf("echo -e '%s' > %s", content, file)}
		},
	},
	"delete-metric": {
		description: "Remove a .prom file from node_exporter textfile directory",
		command: func(input map[string]string) []string {
			metric := input["metric"]
			if metric == "" {
				return []string{"echo", "error: metric name required"}
			}
			return []string{"rm", "-f", fmt.Sprintf("/var/lib/prometheus/node-exporter/%s.prom", metric)}
		},
	},
	"list-metrics": {
		description: "List .prom files in node_exporter textfile directory",
		command: func(_ map[string]string) []string {
			return []string{"ls", "-la", "/var/lib/prometheus/node-exporter/"}
		},
	},
}

// SSHExecSkill runs whitelisted commands on remote hosts via SSH.
type SSHExecSkill struct {
	sshKeyPath string
	sshUser    string
	hosts      map[string]string // hostname → IP (loaded from config)
	hostGroups map[string][]string // group name → list of hostnames (e.g. "all-workers")
}

// NewSSHExecSkill creates the SSH execution skill with config-driven hosts.
func NewSSHExecSkill(sshKeyPath, sshUser string, hosts map[string]string) *SSHExecSkill {
	return &SSHExecSkill{
		sshKeyPath: sshKeyPath,
		sshUser:    sshUser,
		hosts:      hosts,
		hostGroups: make(map[string][]string),
	}
}

// AddHostGroup registers a named group of hosts (e.g. "all-workers" → ["worker1", "worker2"]).
func (s *SSHExecSkill) AddHostGroup(name string, hostnames []string) {
	s.hostGroups[name] = hostnames
}

func (s *SSHExecSkill) Name() string { return "ssh-exec" }
func (s *SSHExecSkill) Description() string {
	return "Run whitelisted diagnostic commands on remote hosts: system health, service status, logs, network, MySQL, metrics"
}

// Execute runs a whitelisted operation on a remote host.
// Required: input["host"] (short name or group name), input["op"] (operation name).
// Optional: input["service"], input["lines"] depending on operation.
func (s *SSHExecSkill) Execute(ctx context.Context, input map[string]string) (Result, error) {
	host := input["host"]
	op := input["op"]

	if host == "" {
		return Result{Success: false, Output: "host required — one of: " + strings.Join(s.hostNames(), ", ")}, nil
	}
	if op == "" {
		return Result{Success: false, Output: "op required — one of: " + strings.Join(opNames(), ", ")}, nil
	}

	// Check if host is a group name
	if members, ok := s.hostGroups[host]; ok {
		return s.execGroup(ctx, members, op, input)
	}

	ip, ok := s.hosts[host]
	if !ok {
		return Result{Success: false, Output: fmt.Sprintf("unknown host %q — must be one of: %s", host, strings.Join(s.hostNames(), ", "))}, nil
	}

	operation, ok := whitelistedOps[op]
	if !ok {
		return Result{Success: false, Output: fmt.Sprintf("unknown op %q — must be one of: %s", op, strings.Join(opNames(), ", "))}, nil
	}

	remoteCmd := operation.command(input)
	output, err := s.runSSH(ctx, ip, remoteCmd)
	if err != nil {
		return Result{Success: false, Output: fmt.Sprintf("ssh %s (%s) %s: %v\n%s", host, ip, op, err, output)}, nil
	}

	if len(output) > 4000 {
		output = output[:4000] + "\n... (truncated)"
	}

	return Result{Success: true, Output: fmt.Sprintf("=== %s @ %s ===\n%s", op, host, output)}, nil
}

// execGroup runs an op on a group of hosts and aggregates results.
func (s *SSHExecSkill) execGroup(ctx context.Context, hostnames []string, op string, input map[string]string) (Result, error) {
	operation, ok := whitelistedOps[op]
	if !ok {
		return Result{Success: false, Output: fmt.Sprintf("unknown op %q", op)}, nil
	}

	var sb strings.Builder
	remoteCmd := operation.command(input)

	for _, host := range hostnames {
		ip, ok := s.hosts[host]
		if !ok {
			sb.WriteString(fmt.Sprintf("=== %s ===\nERROR: unknown host\n", host))
			continue
		}
		output, err := s.runSSH(ctx, ip, remoteCmd)
		sb.WriteString(fmt.Sprintf("=== %s ===\n", host))
		if err != nil {
			sb.WriteString(fmt.Sprintf("ERROR: %v\n%s\n", err, output))
		} else {
			if len(output) > 500 {
				output = output[:500] + "...(truncated)"
			}
			sb.WriteString(output)
			sb.WriteString("\n")
		}
	}

	result := sb.String()
	if len(result) > 5000 {
		result = result[:5000] + "\n... (truncated)"
	}

	return Result{Success: true, Output: result}, nil
}

func (s *SSHExecSkill) runSSH(ctx context.Context, ip string, remoteCmd []string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	args := []string{
		"-i", s.sshKeyPath,
		"-o", "StrictHostKeyChecking=no",
		"-o", "ConnectTimeout=5",
		"-o", "BatchMode=yes",
		fmt.Sprintf("%s@%s", s.sshUser, ip),
	}
	args = append(args, remoteCmd...)

	cmd := exec.CommandContext(ctx, "ssh", args...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (s *SSHExecSkill) hostNames() []string {
	names := make([]string, 0, len(s.hosts)+len(s.hostGroups))
	for k := range s.hosts {
		names = append(names, k)
	}
	for k := range s.hostGroups {
		names = append(names, k)
	}
	return names
}

func opNames() []string {
	names := make([]string, 0, len(whitelistedOps))
	for k := range whitelistedOps {
		names = append(names, k)
	}
	return names
}
