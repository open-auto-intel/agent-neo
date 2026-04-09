// LinuxToolbox skill — common sysadmin commands: find, wc, tail, head, stat, du, env.
// Each invocation is a single atomic command — no pipes, no compound operators.
package skills

import (
	"context"
	"fmt"
	"os/exec"
	"time"
)

type LinuxToolboxSkill struct{}

func NewLinuxToolboxSkill() *LinuxToolboxSkill { return &LinuxToolboxSkill{} }

func (s *LinuxToolboxSkill) Name() string        { return "linux-toolbox" }
func (s *LinuxToolboxSkill) Description() string  { return "Common Linux commands: find, wc, tail, head, stat, du, env, whoami, date" }

func (s *LinuxToolboxSkill) Execute(ctx context.Context, input map[string]string) (Result, error) {
	op := input["op"]
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	var cmd *exec.Cmd
	switch op {
	case "tail":
		file := input["file"]
		if file == "" {
			return Result{Success: false, Output: "file required"}, nil
		}
		n := input["n"]
		if n == "" {
			n = "50"
		}
		cmd = exec.CommandContext(ctx, "tail", "-n", n, file)

	case "head":
		file := input["file"]
		if file == "" {
			return Result{Success: false, Output: "file required"}, nil
		}
		n := input["n"]
		if n == "" {
			n = "50"
		}
		cmd = exec.CommandContext(ctx, "head", "-n", n, file)

	case "wc":
		file := input["file"]
		if file == "" {
			return Result{Success: false, Output: "file required"}, nil
		}
		cmd = exec.CommandContext(ctx, "wc", "-l", file)

	case "stat":
		file := input["file"]
		if file == "" {
			return Result{Success: false, Output: "file required"}, nil
		}
		cmd = exec.CommandContext(ctx, "stat", file)

	case "du":
		dir := input["dir"]
		if dir == "" {
			dir = "."
		}
		cmd = exec.CommandContext(ctx, "du", "-sh", dir)

	case "find":
		dir := input["dir"]
		if dir == "" {
			dir = "."
		}
		name := input["name"]
		if name == "" {
			name = "*.go"
		}
		cmd = exec.CommandContext(ctx, "find", dir, "-name", name, "-not", "-path", "*/vendor/*")

	case "env":
		cmd = exec.CommandContext(ctx, "env")

	case "whoami":
		cmd = exec.CommandContext(ctx, "whoami")

	case "date":
		cmd = exec.CommandContext(ctx, "date", "-u", "+%Y-%m-%dT%H:%M:%SZ")

	case "cat":
		file := input["file"]
		if file == "" {
			return Result{Success: false, Output: "file required"}, nil
		}
		cmd = exec.CommandContext(ctx, "cat", file)

	default:
		return Result{Success: false, Output: "op must be: tail, head, wc, stat, du, find, env, whoami, date, cat"}, nil
	}

	out, err := cmd.CombinedOutput()
	output := string(out)
	if len(output) > 5000 {
		output = output[:5000] + "\n... (truncated)"
	}

	if err != nil {
		return Result{Success: false, Output: fmt.Sprintf("%s failed: %v\n%s", op, err, output)}, nil
	}

	return Result{Success: true, Output: output}, nil
}
