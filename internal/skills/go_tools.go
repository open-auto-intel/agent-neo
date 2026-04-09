// GoTools skill — Go build, test, vet operations on service directories.
package skills

import (
	"context"
	"fmt"
	"os/exec"
	"time"
)

type GoToolsSkill struct{}

func NewGoToolsSkill() *GoToolsSkill { return &GoToolsSkill{} }

func (s *GoToolsSkill) Name() string        { return "go-tools" }
func (s *GoToolsSkill) Description() string  { return "Go build, test, vet on a service directory" }

func (s *GoToolsSkill) Execute(ctx context.Context, input map[string]string) (Result, error) {
	dir := input["dir"]
	if dir == "" {
		return Result{Success: false, Output: "dir required"}, nil
	}
	op := input["op"]

	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	var cmd *exec.Cmd
	switch op {
	case "build":
		cmd = exec.CommandContext(ctx, "go", "build", "-mod=vendor", "./...")
	case "test":
		cmd = exec.CommandContext(ctx, "go", "test", "-mod=vendor", "./...")
	case "test-verbose":
		cmd = exec.CommandContext(ctx, "go", "test", "-mod=vendor", "-v", "./...")
	case "vet":
		cmd = exec.CommandContext(ctx, "go", "vet", "-mod=vendor", "./...")
	case "mod-tidy":
		cmd = exec.CommandContext(ctx, "go", "mod", "tidy")
	default:
		return Result{Success: false, Output: "op must be: build, test, test-verbose, vet, mod-tidy"}, nil
	}

	cmd.Dir = dir
	cmd.Env = append(cmd.Environ(), "GOWORK=off")

	out, err := cmd.CombinedOutput()
	output := string(out)
	if len(output) > 5000 {
		output = output[:5000] + "\n... (truncated)"
	}

	if err != nil {
		return Result{
			Success: false,
			Output:  fmt.Sprintf("%s failed:\n%s", op, output),
		}, nil
	}

	return Result{
		Success: true,
		Output:  fmt.Sprintf("%s OK\n%s", op, output),
	}, nil
}
