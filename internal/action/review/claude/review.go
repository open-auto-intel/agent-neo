// Package claude implements the ReviewAgent using Claude Code opus.
// Separate from the code fix agent — reviews diffs before merge.
package claude

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// Reviewer uses Claude Code opus for PR review.
type Reviewer struct {
	claudePath string
}

// New creates an opus reviewer.
func New(claudePath string) *Reviewer {
	if claudePath == "" {
		claudePath = "claude"
	}
	return &Reviewer{claudePath: claudePath}
}

// Review sends a diff to Claude Code opus for review.
// Returns approved (bool), feedback (string), and any error.
func (r *Reviewer) Review(ctx context.Context, diff, issueContext string) (bool, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	prompt := fmt.Sprintf(`Review this code change for your infrastructure.

Context: %s

Diff:
%s

Check for:
1. Correctness — does the fix address the stated issue?
2. Safety — does it touch trading paths? (critical services, guardrails, scoring, trader_settings)
3. Go conventions — error handling, naming, imports
4. Test coverage — are tests included/updated?
5. No unintended side effects

Respond with JSON only: {"approved": true/false, "feedback": "explanation"}`, issueContext, diff)

	cmd := exec.CommandContext(ctx, r.claudePath,
		"--print",
		"--output-format", "json",
		"--model", "opus",
		"-p", prompt,
	)

	output, err := cmd.CombinedOutput()
	if err != nil {
		return false, fmt.Sprintf("opus review failed: %v", err), err
	}

	// Parse Claude Code JSON wrapper
	var resp struct {
		Result string `json:"result"`
	}
	if err := json.Unmarshal(output, &resp); err == nil {
		// Parse the inner review JSON
		inner := strings.TrimSpace(resp.Result)
		if strings.HasPrefix(inner, "```") {
			lines := strings.Split(inner, "\n")
			if len(lines) > 2 {
				inner = strings.Join(lines[1:len(lines)-1], "\n")
			}
		}
		var review struct {
			Approved bool   `json:"approved"`
			Feedback string `json:"feedback"`
		}
		if err := json.Unmarshal([]byte(inner), &review); err == nil {
			return review.Approved, review.Feedback, nil
		}
	}

	return false, "could not parse review response", nil
}
