// Package audit provides proactive code inspection capabilities.
package audit

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// FindDeadCode runs `go vet` on a service directory and returns any findings.
func FindDeadCode(ctx context.Context, serviceDir string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "go", "vet", "-mod=vendor", "./...")
	cmd.Dir = serviceDir
	output, err := cmd.CombinedOutput()
	if err != nil {
		return string(output), nil // vet findings are in output, not an error
	}
	return "", nil // clean
}

// FindTODOs searches for TODO/FIXME/HACK comments in Go files.
func FindTODOs(serviceDir string) ([]string, error) {
	cmd := exec.Command("grep", "-rn", "--include=*.go", "-E", "TODO|FIXME|HACK", serviceDir)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return nil, nil // no matches = exit 1 from grep
	}
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return nil, nil
	}
	return lines, nil
}

// CheckTestCoverage runs go test with coverage and returns the percentage.
func CheckTestCoverage(ctx context.Context, serviceDir string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	cmd := exec.CommandContext(ctx, "go", "test", "-mod=vendor", "-cover", "./...")
	cmd.Dir = serviceDir
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Sprintf("tests failed: %s", string(output)), nil
	}
	return string(output), nil
}
