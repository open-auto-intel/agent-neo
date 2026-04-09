// NodeInspector skill — inspect system health on the local host.
// Disk, memory, CPU, process list, network. All atomic commands.
package skills

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

type NodeInspectorSkill struct{}

func NewNodeInspectorSkill() *NodeInspectorSkill { return &NodeInspectorSkill{} }

func (s *NodeInspectorSkill) Name() string        { return "node-inspector" }
func (s *NodeInspectorSkill) Description() string  { return "Inspect local host: disk, memory, CPU, processes, network, uptime" }

func (s *NodeInspectorSkill) Execute(ctx context.Context, input map[string]string) (Result, error) {
	op := input["op"]
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	var cmd *exec.Cmd
	switch op {
	case "disk":
		cmd = exec.CommandContext(ctx, "df", "-h")
	case "memory":
		cmd = exec.CommandContext(ctx, "free", "-h")
	case "cpu":
		cmd = exec.CommandContext(ctx, "uptime")
	case "processes":
		cmd = exec.CommandContext(ctx, "ps", "aux", "--sort=-rss")
	case "network":
		cmd = exec.CommandContext(ctx, "ss", "-tlnp")
	case "uptime":
		cmd = exec.CommandContext(ctx, "uptime")
	case "hostname":
		cmd = exec.CommandContext(ctx, "hostname")
	case "raid":
		cmd = exec.CommandContext(ctx, "cat", "/proc/mdstat")
	default:
		return Result{Success: false, Output: "op must be: disk, memory, cpu, processes, network, uptime, hostname, raid"}, nil
	}

	out, err := cmd.CombinedOutput()
	if err != nil {
		return Result{Success: false, Output: fmt.Sprintf("%s failed: %v", op, err)}, nil
	}

	// Truncate process list to top 20
	output := string(out)
	if op == "processes" {
		lines := strings.Split(output, "\n")
		if len(lines) > 21 {
			output = strings.Join(lines[:21], "\n") + fmt.Sprintf("\n... (%d more processes)", len(lines)-21)
		}
	}

	return Result{Success: true, Output: output}, nil
}
