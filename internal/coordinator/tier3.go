// Package coordinator — Tier 3 Claude Code review + worktree-isolated agentic investigation & fixes.
//
// Phase 1: Reviews T2's merge requests using Claude Code CLI (opus).
// Phase 2: Three-step pipeline for escalated issues:
//   Step 2a: Investigate (read-only, runs even in NOOP) — Claude reads code, plans fix
//   Step 2b: Fix in worktree (!noop only) — Claude writes code in isolated worktree
//   Step 2c: Test + commit + push + MR (!noop only) — verification and delivery
//
// Wired but gated by tier3_enabled config (default: false).
package coordinator

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/open-auto-intel/agent-neo/internal/action/issues/gitlab"
	"github.com/open-auto-intel/agent-neo/internal/dedup"
	neometrics "github.com/open-auto-intel/agent-neo/internal/metrics"
)

const (
	tier3ReviewedLabel     = "neo-t3-reviewed"
	tier3InvestigatedLabel = "neo-t3-investigated"
	tier3FixLabel          = "neo-t3-fix"
	tier3MaxReviewPerSweep = 2
	tier3MaxInvestPerSweep = 5 // investigate up to 5 issues per T3 sweep
)

// tier3Sweep runs both phases of T3: MR review + issue investigation.
func (c *Coordinator) tier3Sweep(ctx context.Context) {
	if c.issues == nil || c.codeAgent == nil {
		log.Printf("[neo] t3: skipped — issues or codeAgent not configured")
		return
	}

	start := time.Now()
	log.Printf("[neo] t3: starting sweep")

	// Phase 1: Review T2 MRs (always runs)
	c.tier3ReviewMRs(ctx)

	// Phase 2: Investigate escalated issues
	// Step 2a (investigate) runs even in NOOP mode
	// Steps 2b-2c (fix + MR) are gated by !noop inside tier3InvestigateIssue
	c.tier3InvestigateEscalations(ctx)

	log.Printf("[neo] t3: sweep complete (%v)", time.Since(start).Round(time.Millisecond))
}

// tier3ReviewMRs scans for T2 MRs needing review.
func (c *Coordinator) tier3ReviewMRs(ctx context.Context) {
	projectsSeen := make(map[int]bool)
	reviewed := 0

	for service := range c.issues.ServiceProjects() {
		pid := c.issues.ProjectForService(service)
		if projectsSeen[pid] {
			continue
		}
		projectsSeen[pid] = true

		mrs, err := c.issues.ListOpenMRs(ctx, pid, tier2FixLabel)
		if err != nil {
			log.Printf("WARN t3 => list MRs pid=%d: %v", pid, err)
			continue
		}

		for _, mr := range mrs {
			if reviewed >= tier3MaxReviewPerSweep {
				break
			}
			hasReviewLabel := false
			for _, l := range mr.Labels {
				if l == tier3ReviewedLabel {
					hasReviewLabel = true
					break
				}
			}
			if hasReviewLabel {
				continue
			}
			c.tier3ReviewMR(ctx, pid, mr)
			reviewed++
		}
	}

	if reviewed > 0 {
		log.Printf("[neo] t3: reviewed %d MRs", reviewed)
	}
}

// tier3ReviewMR reviews a single MR using Claude Code.
func (c *Coordinator) tier3ReviewMR(ctx context.Context, projectID int, mr gitlab.MergeRequest) {
	log.Printf("[neo] t3: reviewing MR !%d: %s", mr.IID, truncate(mr.Title, 80))

	diff, err := c.issues.GetMRDiff(ctx, projectID, mr.IID)
	if err != nil {
		log.Printf("WARN t3 => get MR diff !%d: %v", mr.IID, err)
		return
	}
	if len(diff) == 0 {
		log.Printf("[neo] t3: MR !%d has no changes, skipping", mr.IID)
		c.issues.AddLabelToMR(ctx, projectID, mr.IID, tier3ReviewedLabel)
		return
	}
	if len(diff) > 50000 {
		diff = diff[:50000] + "\n... (diff truncated at 50KB)"
	}

	reviewContext := fmt.Sprintf("MR: %s\nDescription:\n%s", mr.Title, mr.Description)

	approved, feedback, err := c.codeAgent.Review(ctx, diff, reviewContext)
	if err != nil {
		log.Printf("ERROR t3 => review MR !%d: %v", mr.IID, err)
		c.tier3Issues().CommentOnMR(ctx, projectID, mr.IID,
			"## Tier 3 Review — Error\n\nCould not complete review: "+err.Error())
		c.issues.AddLabelToMR(ctx, projectID, mr.IID, tier3ReviewedLabel)
		return
	}

	if approved {
		log.Printf("[neo] t3: MR !%d APPROVED: %s", mr.IID, truncate(feedback, 100))
		c.tier3Issues().CommentOnMR(ctx, projectID, mr.IID,
			fmt.Sprintf("## Tier 3 Review — Approved\n\n%s", feedback))

		// Auto-merge if enabled (requires autonomy level 4)
		if c.autoMerge && c.autonomyLevel >= 4 {
			if err := c.issues.MergeMR(ctx, projectID, mr.IID); err != nil {
				log.Printf("ERROR t3 => auto-merge MR !%d: %v", mr.IID, err)
			} else {
				log.Printf("[neo] t3: auto-merged MR !%d", mr.IID)
			}
		}
	} else {
		log.Printf("[neo] t3: MR !%d REJECTED: %s", mr.IID, truncate(feedback, 100))
		c.tier3Issues().CommentOnMR(ctx, projectID, mr.IID,
			fmt.Sprintf("## Tier 3 Review — Changes Requested\n\n%s", feedback))
	}

	// Record training data for the review
	if c.trainingStore != nil {
		outcome := "rejected"
		if approved {
			outcome = "approved"
		}
		c.trainingStore.Record(ctx, dedup.TrainingPoint{
			Type:           "review",
			IssueIID:       mr.IID,
			Service:        extractServiceFromLabels(mr.Labels),
			Context:        mr.Title + "\n" + mr.Description,
			CodeDiff:       diff,
			ReviewFeedback: feedback,
			Outcome:        outcome,
		})
	}

	c.issues.AddLabelToMR(ctx, projectID, mr.IID, tier3ReviewedLabel)
}

// tier3InvestigateEscalations finds issues T2 couldn't handle and investigates with Claude.
func (c *Coordinator) tier3InvestigateEscalations(ctx context.Context) {
	projectsSeen := make(map[int]bool)
	investigated := 0

	for service := range c.issues.ServiceProjects() {
		pid := c.issues.ProjectForService(service)
		if projectsSeen[pid] {
			continue
		}
		projectsSeen[pid] = true

		// Find all open Neo issues not yet investigated by T3
		issues, err := c.issues.ListOpenIssuesByLabels(ctx, pid,
			[]string{"neo-agent"},
			[]string{tier3InvestigatedLabel})
		if err != nil {
			log.Printf("WARN t3 => list issues pid=%d: %v", pid, err)
			continue
		}

		for _, iss := range issues {
			if investigated >= tier3MaxInvestPerSweep {
				break
			}

			// Get existing notes for context
			notes, err := c.issues.GetIssueNotes(ctx, pid, iss.IID, 0, c.gitlabUsername)
			if err != nil {
				notes = nil
			}

			c.tier3InvestigateIssue(ctx, pid, iss, notes)
			investigated++
		}
	}

	if investigated > 0 {
		log.Printf("[neo] t3: investigated %d escalated issues", investigated)
	}
}

// tier3InvestigateIssue runs the 3-step dev-mode pipeline:
//   Step 2a: Investigate (read-only, always runs) — Claude reads code and plans fix
//   Step 2b: Fix in worktree (!noop) — Claude writes code in isolated worktree
//   Step 2c: Test + commit + push + MR (!noop) — verification and delivery
func (c *Coordinator) tier3InvestigateIssue(ctx context.Context, projectID int, issue gitlab.Issue, existingNotes []gitlab.Note) {
	log.Printf("[neo] t3: investigating escalation #%d: %s", issue.IID, truncate(issue.Title, 80))

	// Fetch full issue
	fullIssue, err := c.issues.GetIssue(ctx, projectID, issue.IID)
	if err != nil {
		log.Printf("WARN t3 => get issue #%d: %v", issue.IID, err)
		c.issues.AddLabelToIssue(ctx, projectID, issue.IID, tier3InvestigatedLabel)
		return
	}

	// Extract service and find service directory
	service := extractService(issue.Labels)
	serviceDir := c.findServiceDir(service)
	if serviceDir == "" {
		log.Printf("WARN t3 => no service dir for %s", service)
		c.tier3Issues().CommentOnIssueInProject(ctx, service, issue.IID,
			"## Tier 3 Investigation\n\nCould not find service directory for "+service)
		c.issues.AddLabelToIssue(ctx, projectID, issue.IID, tier3InvestigatedLabel)
		return
	}

	// Collect NEO.md context
	var neoContext string
	for _, n := range c.neoMDs {
		if n.Service == service {
			neoContext = n.Raw
			break
		}
	}

	// Collect T2 investigation notes
	var t2Findings string
	for _, n := range existingNotes {
		t2Findings += fmt.Sprintf("\n--- Comment by %s ---\n%s\n", n.Author.Username, n.Body)
	}

	// ── Step 2a: Investigate (read-only, runs even in NOOP) ──

	investigationPrompt := fmt.Sprintf(`You are investigating a bug in the %s service of your infrastructure.
A lower-tier agent investigated but could not resolve this issue. You have full read access to the codebase.

## Operational Context (project-state.md)
%s

## Service Rules (NEO.md)
%s

## Issue #%d: %s

### Description
%s

### Previous Investigation (Tier 2 — qwen3-coder)
%s

## Instructions
1. Read the relevant source files to understand the current implementation
2. Identify the root cause based on the investigation findings above
3. Plan a minimal, focused fix — describe what files to change and how
4. Report your findings including: root cause, affected files, proposed fix, and any risks

Do NOT modify any files. This is a read-only investigation.`,
		service,
		truncateForPrompt(c.projectState, 3000),
		truncateForPrompt(neoContext, 2000),
		issue.IID, issue.Title,
		fullIssue.Description,
		truncateForPrompt(t2Findings, 2000))

	investigationResult, err := c.codeAgent.Investigate(ctx, serviceDir, investigationPrompt)
	if c.metrics != nil {
		c.metrics.PushLLMCall("claude-code", parseLLMUsageFromDetails(investigationResult.Details), parseDurationFromDetails(investigationResult.Details), err != nil)
	}
	if err != nil {
		log.Printf("ERROR t3 => investigate #%d: %v", issue.IID, err)
		c.tier3Issues().CommentOnIssueInProject(ctx, service, issue.IID,
			fmt.Sprintf("## Tier 3 Investigation — Error\n\nCould not complete investigation: %v", err))
		c.issues.AddLabelToIssue(ctx, projectID, issue.IID, tier3InvestigatedLabel)
		return
	}

	findings := investigationResult.Details["output"]
	if findings == "" {
		findings = investigationResult.Message
	}

	// Post investigation findings to GitLab issue
	c.tier3Issues().CommentOnIssueInProject(ctx, service, issue.IID,
		fmt.Sprintf("## Tier 3 Investigation\n\n%s", truncateForPrompt(findings, 3000)))

	log.Printf("[neo] t3: investigation complete for #%d (%d chars)", issue.IID, len(findings))

	// Record training data for the investigation (including tool call traces)
	if c.trainingStore != nil {
		var transcriptJSON string
		if len(investigationResult.ToolTranscript) > 0 {
			if data, err := json.Marshal(investigationResult.ToolTranscript); err == nil {
				transcriptJSON = string(data)
			}
		}
		c.trainingStore.Record(ctx, dedup.TrainingPoint{
			Type:           "investigation",
			IssueIID:       issue.IID,
			Service:        service,
			SignalName:     extractRootCause(issue.Title),
			Context:        issue.Title + "\n" + fullIssue.Description + "\n" + findings,
			ToolTranscript: transcriptJSON,
			Outcome:        "investigated",
		})
	}

	// Autonomy gate — levels 0-2 stop after investigation
	if c.autonomyLevel < 3 {
		log.Printf("[neo] t3: autonomy level %d — investigation posted, skipping fix for #%d", c.autonomyLevel, issue.IID)
		c.issues.AddLabelToIssue(ctx, projectID, issue.IID, tier3InvestigatedLabel)
		return
	}

	// ── Step 2b: Fix in worktree (!noop only) ──

	branchName := fmt.Sprintf("neo/t3-%d-%s", issue.IID, slugify(extractRootCause(issue.Title)))
	worktreePath, err := c.codeAgent.CreateWorktree(c.repoRoot, branchName)
	if err != nil {
		log.Printf("ERROR t3 => create worktree for #%d: %v", issue.IID, err)
		c.tier3Issues().CommentOnIssueInProject(ctx, service, issue.IID,
			fmt.Sprintf("## Tier 3 — Worktree Error\n\nCould not create worktree: %v", err))
		c.issues.AddLabelToIssue(ctx, projectID, issue.IID, tier3InvestigatedLabel)
		return
	}
	// Always clean up the worktree
	defer c.codeAgent.RemoveWorktree(c.repoRoot, worktreePath)

	// Map service directory inside the worktree
	serviceBaseName := filepath.Base(serviceDir)
	worktreeServiceDir := filepath.Join(worktreePath, serviceBaseName)

	const maxFixAttempts = 3

	fixPrompt := fmt.Sprintf(`You are fixing a bug in the %s service of your infrastructure.
You are working in an isolated git worktree — you can freely edit files.

## Investigation Findings
%s

## Instructions
1. Implement the minimal fix described in the investigation findings
2. Run tests after making changes: go test -mod=vendor ./...
3. If tests fail, fix the issues and re-run tests
4. Do NOT restart services, deploy, or modify production state
5. Do NOT commit — the coordinator handles git operations

Focus on the fix. Do not refactor unrelated code.`,
		service,
		truncateForPrompt(findings, 4000))

	var lastTestOutput string
	fixSucceeded := false

	for attempt := 1; attempt <= maxFixAttempts; attempt++ {
		log.Printf("[neo] t3: fix attempt %d/%d for #%d", attempt, maxFixAttempts, issue.IID)

		fixResult, err := c.codeAgent.FixInWorktree(ctx, worktreeServiceDir, fixPrompt)
		if c.metrics != nil {
			c.metrics.PushLLMCall("claude-code", parseLLMUsageFromDetails(fixResult.Details), parseDurationFromDetails(fixResult.Details), err != nil)
		}
		if err != nil || !fixResult.Success {
			msg := "fix attempt failed"
			if err != nil {
				msg = err.Error()
			} else {
				msg = fixResult.Message
			}
			log.Printf("ERROR t3 => fix #%d attempt %d: %s", issue.IID, attempt, msg)
			break // Claude itself failed — no point retrying
		}

		// Verification test pass
		log.Printf("[neo] t3: running verification tests for %s (attempt %d)", service, attempt)
		testCmd := exec.CommandContext(ctx, "go", "test", "-mod=vendor", "./...")
		testCmd.Dir = worktreeServiceDir
		testOutput, testErr := testCmd.CombinedOutput()
		if testErr == nil {
			fixSucceeded = true
			break
		}

		lastTestOutput = truncate(string(testOutput), 2000)
		log.Printf("[neo] t3: tests failed for #%d attempt %d — %d chars of output", issue.IID, attempt, len(testOutput))

		if attempt < maxFixAttempts {
			// Feed the test failure back to Claude for another attempt in the same worktree
			fixPrompt = fmt.Sprintf(`You are fixing test failures in the %s service of your infrastructure.
You are working in an isolated git worktree where a previous fix attempt was made.
The fix was applied but the verification tests failed.

## Test Failure Output
`+"```"+`
%s
`+"```"+`

## Original Investigation Findings
%s

## Instructions
1. Read the failing test output carefully
2. Fix the code so that tests pass: go test -mod=vendor ./...
3. The previous edits are still in place — build on them, don't start over
4. Do NOT restart services, deploy, or modify production state
5. Do NOT commit — the coordinator handles git operations

Focus on making the tests pass.`,
				service,
				lastTestOutput,
				truncateForPrompt(findings, 2000))
		}
	}

	if !fixSucceeded {
		c.tier3Issues().CommentOnIssueInProject(ctx, service, issue.IID,
			fmt.Sprintf("## Tier 3 — Fix Failed (%d attempts)\n\nVerification tests failed after %d fix attempts.\n\n```\n%s\n```",
				maxFixAttempts, maxFixAttempts, truncate(lastTestOutput, 1000)))
		c.codeAgent.GitCmd(c.repoRoot, "branch", "-D", branchName)
		c.issues.AddLabelToIssue(ctx, projectID, issue.IID, tier3InvestigatedLabel)
		return
	}

	// ── Step 2c: Tests passed — commit + push + MR ──

	// Stage + commit + push from within the service submodule.
	// Worktree submodules are detached HEAD — create a branch, commit, and push
	// from the submodule dir. MR is created on the submodule's GitLab project.
	if err := c.codeAgent.GitCmd(worktreeServiceDir, "checkout", "-b", branchName); err != nil {
		log.Printf("ERROR t3 => git checkout -b in submodule #%d: %v", issue.IID, err)
		c.issues.AddLabelToIssue(ctx, projectID, issue.IID, tier3InvestigatedLabel)
		return
	}

	if err := c.codeAgent.GitCmd(worktreeServiceDir, "add", "-A"); err != nil {
		log.Printf("ERROR t3 => git add #%d: %v", issue.IID, err)
		c.issues.AddLabelToIssue(ctx, projectID, issue.IID, tier3InvestigatedLabel)
		return
	}

	commitMsg := fmt.Sprintf("fix: %s\n\nCloses neo-agent issue #%d.\nCo-Authored-By: neo-agent (claude) <agent-neo@localhost>",
		extractRootCause(issue.Title), issue.IID)
	if err := c.codeAgent.GitCmd(worktreeServiceDir, "commit", "-m", commitMsg); err != nil {
		// No changes to commit — Claude may not have modified files
		log.Printf("WARN t3 => git commit #%d: %v (may be no changes)", issue.IID, err)
		c.tier3Issues().CommentOnIssueInProject(ctx, service, issue.IID,
			"## Tier 3 — No Changes\n\nClaude Code ran but did not produce file changes.")
		c.codeAgent.GitCmd(c.repoRoot, "branch", "-D", branchName)
		c.issues.AddLabelToIssue(ctx, projectID, issue.IID, tier3InvestigatedLabel)
		return
	}

	if err := c.codeAgent.GitCmd(worktreeServiceDir, "push", "origin", branchName); err != nil {
		log.Printf("ERROR t3 => git push #%d: %v", issue.IID, err)
		c.issues.AddLabelToIssue(ctx, projectID, issue.IID, tier3InvestigatedLabel)
		return
	}

	// Create MR
	mrTitle := fmt.Sprintf("Fix: %s — %s", service, truncate(extractRootCause(issue.Title), 60))
	mrBody := fmt.Sprintf("## Root Cause\n%s\n\n## Investigation\n%s\n\n## Fix\nApplied by Neo Tier 3 (Claude Code) in isolated worktree.\n\n## Related Issue\n#%d",
		extractRootCause(issue.Title),
		truncateForPrompt(findings, 1000),
		issue.IID)

	mrIID, mrURL, err := c.tier3Issues().CreateMR(ctx, mrTitle, mrBody, branchName, "master",
		[]string{"neo-agent", tier3FixLabel, service})
	if err != nil {
		log.Printf("ERROR t3 => create MR: %v", err)
	} else {
		log.Printf("[neo] t3: created MR !%d: %s", mrIID, mrURL)
		c.tier3Issues().CommentOnIssueInProject(ctx, service, issue.IID,
			fmt.Sprintf("## Tier 3 — Fix Submitted\n\nMR: %s", mrURL))
	}

	// Record training data for the fix
	if c.trainingStore != nil {
		c.trainingStore.Record(ctx, dedup.TrainingPoint{
			Type:       "code_fix",
			IssueIID:   issue.IID,
			Service:    service,
			SignalName: extractRootCause(issue.Title),
			Context:    issue.Title + "\n" + fullIssue.Description + "\n" + findings,
			Outcome:    "fix_submitted",
		})
	}

	c.issues.AddLabelToIssue(ctx, projectID, issue.IID, tier3InvestigatedLabel)
}

// extractRootCause extracts the signal portion from a Neo issue title.
// New format: "[NEO-P2]:prometheus my-service/memory_pressure" → "memory_pressure"
// Old format: "[NEO-P2] service: root cause" → "root cause"
func extractRootCause(title string) string {
	if idx := strings.LastIndex(title, "/"); idx >= 0 {
		return strings.TrimSpace(title[idx+1:])
	}
	if idx := strings.Index(title, ": "); idx >= 0 {
		return strings.TrimSpace(title[idx+2:])
	}
	return title
}

// extractServiceFromLabels finds a service name in MR labels.
func extractServiceFromLabels(labels []string) string {
	return extractService(labels)
}

// parseLLMUsageFromDetails extracts token counts from Claude stream-json Result.Details.
func parseLLMUsageFromDetails(details map[string]string) neometrics.LLMUsage {
	if details == nil {
		return neometrics.LLMUsage{}
	}
	return neometrics.LLMUsage{
		InputTokens:         atoiSafe(details["input_tokens"]),
		OutputTokens:        atoiSafe(details["output_tokens"]),
		CacheCreationTokens: atoiSafe(details["cache_creation_tokens"]),
		CacheReadTokens:     atoiSafe(details["cache_read_tokens"]),
	}
}

// parseDurationFromDetails extracts duration in seconds from Claude stream-json Result.Details.
func parseDurationFromDetails(details map[string]string) float64 {
	if details == nil {
		return 0
	}
	ms := atoiSafe(details["duration_ms"])
	return float64(ms) / 1000.0
}

func atoiSafe(s string) int {
	var n int
	fmt.Sscanf(s, "%d", &n)
	return n
}

// truncateForPrompt truncates text for LLM prompts, keeping it reasonable.
func truncateForPrompt(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "\n... (truncated)"
}
