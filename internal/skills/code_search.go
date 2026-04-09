// CodeSearch skill — search codebase for patterns, function definitions, TODO/FIXME.
package skills

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

type CodeSearchSkill struct {
	repoRoot string
}

func NewCodeSearchSkill(repoRoot string) *CodeSearchSkill {
	return &CodeSearchSkill{repoRoot: repoRoot}
}

func (s *CodeSearchSkill) Name() string        { return "code-search" }
func (s *CodeSearchSkill) Description() string  { return "Search codebase: grep for patterns, find function defs, list files" }

func (s *CodeSearchSkill) Execute(ctx context.Context, input map[string]string) (Result, error) {
	op := input["op"]
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	dir := input["dir"]
	if dir == "" {
		dir = s.repoRoot
	}

	var cmd *exec.Cmd
	switch op {
	case "grep":
		pattern := input["pattern"]
		if pattern == "" {
			return Result{Success: false, Output: "pattern required"}, nil
		}
		glob := input["glob"]
		if glob == "" {
			glob = "*.go"
		}
		cmd = exec.CommandContext(ctx, "grep", "-rn", "--include="+glob, pattern, dir)

	case "func":
		// Find function definitions matching a name
		name := input["name"]
		if name == "" {
			return Result{Success: false, Output: "name required"}, nil
		}
		cmd = exec.CommandContext(ctx, "grep", "-rn", "--include=*.go", fmt.Sprintf("func.*%s", name), dir)

	case "files":
		// List Go files in a directory
		cmd = exec.CommandContext(ctx, "find", dir, "-name", "*.go", "-not", "-path", "*/vendor/*")

	case "todos":
		cmd = exec.CommandContext(ctx, "grep", "-rn", "--include=*.go", "-E", "TODO|FIXME|HACK|XXX", dir)

	default:
		return Result{Success: false, Output: "op must be: grep, func, files, todos"}, nil
	}

	out, err := cmd.CombinedOutput()
	if err != nil {
		// grep returns exit 1 on no matches
		if len(out) == 0 {
			return Result{Success: true, Output: "(no matches)"}, nil
		}
	}

	output := string(out)
	lines := strings.Split(output, "\n")
	if len(lines) > 100 {
		output = strings.Join(lines[:100], "\n") + fmt.Sprintf("\n... (%d more lines)", len(lines)-100)
	}

	return Result{Success: true, Output: output, Data: map[string]string{"lines": fmt.Sprintf("%d", len(lines))}}, nil
}
