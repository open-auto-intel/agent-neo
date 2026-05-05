// Package coordinator — comment handling for GitLab issue interaction.
// Polls open Neo-filed issues for new human comments, interprets them via LLM
// tool-use, and responds with investigation findings, escalation prompts, or closures.
package coordinator

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/swizzley/langchaingo/llms"

	"github.com/open-auto-intel/agent-neo/internal/action/issues/gitlab"
)

const (
	maxCommentIter = 5
	commentTimeout = 90 * time.Second
)

// commentSkills is the subset of skills available for comment-directed investigation.
var commentSkills = map[string]bool{
	"profile-inspector":  true,
	"db-query":           true,
	"loki-query":         true,
	"service-diag":       true,
	"prometheus-query":   true,
	"backfill-check":     true,
	"schema-inspector":   true,
	// Domain-specific skills added via config
	"grafana-query":      true,
	"ssh-exec":           true,
}

// checkComments polls all tracked Neo issues for new human comments.
func (c *Coordinator) checkComments(ctx context.Context) {
	if c.issues == nil || c.semanticDedup == nil || c.commentLLM == nil {
		return
	}

	tracked := c.semanticDedup.ListTrackedIssues(ctx)
	if len(tracked) == 0 {
		return
	}

	for _, ti := range tracked {
		pid := c.issues.ProjectForService(ti.Service)
		key := fmt.Sprintf("%d:%d", pid, ti.IssueIID)

		c.mu.RLock()
		sinceID := c.lastSeenNote[key]
		c.mu.RUnlock()

		notes, err := c.issues.GetIssueNotes(ctx, pid, ti.IssueIID, sinceID, c.gitlabUsername)
		if err != nil {
			log.Printf("WARN coordinator => get notes #%d: %v", ti.IssueIID, err)
			continue
		}

		for _, note := range notes {
			log.Printf("[neo] comment on #%d from %s: %s", ti.IssueIID, note.Author.Username, truncate(note.Body, 120))
			c.handleComment(ctx, ti.Service, pid, ti.IssueIID, note)

			c.mu.Lock()
			if note.ID > c.lastSeenNote[key] {
				c.lastSeenNote[key] = note.ID
			}
			c.mu.Unlock()
		}
	}
}

// handleComment processes a single human comment using LLM tool-use investigation.
func (c *Coordinator) handleComment(ctx context.Context, service string, projectID, issueIID int, note gitlab.Note) {
	// Check for @neo commands — handle deterministically, no LLM needed
	bodyLower := strings.ToLower(strings.TrimSpace(note.Body))
	if strings.HasPrefix(bodyLower, "@neo ") {
		command := strings.TrimPrefix(bodyLower, "@neo ")
		c.handleNeoCommand(ctx, service, projectID, issueIID, command)
		return
	}

	ctx, cancel := context.WithTimeout(ctx, commentTimeout)
	defer cancel()

	// Build issue context from what we know
	issueTitle := fmt.Sprintf("#%d (%s)", issueIID, service)

	systemPrompt := fmt.Sprintf(`You are Neo, an SRE agent for Swizzley FX. A human commented on one of your GitLab issues.
Read their comment and take action using the available tools.

The issue: %s (service: %s)

INVESTIGATION PROCESS:
1. Read the comment carefully — understand what the human wants
2. Use tools to investigate if needed
3. Respond with findings

TOOL TIPS:
- ssh-exec: Run diagnostics on remote hosts. check remote hosts — use ssh-exec to check service status, logs, memory, disk. 
- profile-inspector: Use "lifecycle" op with a profile name, "pipeline" for overall state, "stalled" for stuck profiles
- db-query: Run SELECT queries (read-only)
- loki-query: Check service logs
- service-diag: Check local services only (use ssh-exec for remote services)
- prometheus-query: Check metrics
- grafana-query: Query Grafana dashboards and alerts

After investigating, respond with ONLY one of these JSON objects:

To reply with findings:
{"action": "comment", "body": "your markdown response"}

To escalate to Claude Code for a code fix:
{"action": "escalate_claude", "prompt": "detailed prompt with investigation findings, root cause, files involved, and proposed fix direction"}

To close the issue:
{"action": "close_issue", "reason": "why this should be closed"}

If the human asks you to do something you cannot do, explain your limitations in a comment response.`, issueTitle, service)

	messages := []llms.MessageContent{
		{Role: llms.ChatMessageTypeSystem, Parts: []llms.ContentPart{llms.TextPart(systemPrompt)}},
		{Role: llms.ChatMessageTypeHuman, Parts: []llms.ContentPart{llms.TextPart(note.Body)}},
	}

	tools := c.buildCommentTools()

	for iteration := 0; iteration < maxCommentIter; iteration++ {
		resp, err := c.commentLLM.GenerateContent(ctx, messages,
			llms.WithTools(tools),
			llms.WithMaxTokens(1024))
		if err != nil {
			log.Printf("ERROR coordinator => comment LLM iter %d: %v", iteration, err)
			return
		}

		if len(resp.Choices) == 0 {
			log.Printf("ERROR coordinator => comment LLM: empty response")
			return
		}

		choice := resp.Choices[0]

		log.Printf("[neo]   comment iter %d: content=%d chars, toolCalls=%d",
			iteration, len(choice.Content), len(choice.ToolCalls))

		// If model made tool calls, execute them
		if len(choice.ToolCalls) > 0 {
			var parts []llms.ContentPart
			for _, tc := range choice.ToolCalls {
				parts = append(parts, tc)
			}
			if choice.Content != "" {
				parts = append([]llms.ContentPart{llms.TextPart(choice.Content)}, parts...)
			}
			messages = append(messages, llms.MessageContent{
				Role:  llms.ChatMessageTypeAI,
				Parts: parts,
			})

			for _, tc := range choice.ToolCalls {
				result := c.executeCommentSkill(ctx, tc)
				log.Printf("[neo]   tool call: %s → %d chars", tc.FunctionCall.Name, len(result))

				messages = append(messages, llms.MessageContent{
					Role: llms.ChatMessageTypeTool,
					Parts: []llms.ContentPart{
						llms.ToolCallResponse{
							ToolCallID: tc.ID,
							Name:       tc.FunctionCall.Name,
							Content:    truncateResult(result, 2000),
						},
					},
				})
			}
			continue
		}

		// No tool calls — parse the final response
		c.processCommentResponse(ctx, service, issueIID, choice.Content)
		return
	}

	// Max iterations — post what we have
	log.Printf("[neo] comment handler: max iterations reached for #%d", issueIID)
	c.issues.CommentOnIssueInProject(ctx, service, issueIID,
		"I investigated but reached my tool-use iteration limit. Here's what I found so far — a human may need to look deeper.")
}

// processCommentResponse parses the LLM's final JSON and acts on it.
func (c *Coordinator) processCommentResponse(ctx context.Context, service string, issueIID int, raw string) {
	raw = strings.TrimSpace(raw)

	// Strip thinking tags
	if idx := strings.Index(raw, "</think>"); idx >= 0 {
		raw = strings.TrimSpace(raw[idx+8:])
	}

	// Strip markdown code fences
	if strings.HasPrefix(raw, "```") {
		lines := strings.Split(raw, "\n")
		if len(lines) > 2 {
			raw = strings.Join(lines[1:len(lines)-1], "\n")
		}
	}

	// Find JSON object
	if idx := strings.Index(raw, "{"); idx > 0 {
		raw = raw[idx:]
	}
	if idx := strings.LastIndex(raw, "}"); idx >= 0 && idx < len(raw)-1 {
		raw = raw[:idx+1]
	}

	var result struct {
		Action string `json:"action"`
		Body   string `json:"body"`
		Prompt string `json:"prompt"`
		Reason string `json:"reason"`
	}

	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		log.Printf("WARN coordinator => parse comment response: %v (raw: %.200s)", err, raw)
		// Post the raw text as a comment — better than silence
		c.issues.CommentOnIssueInProject(ctx, service, issueIID, raw)
		return
	}

	switch result.Action {
	case "comment":
		log.Printf("[neo] replying to #%d with findings (%d chars)", issueIID, len(result.Body))
		c.issues.CommentOnIssueInProject(ctx, service, issueIID, result.Body)

	case "escalate_claude":
		log.Printf("[neo] escalating #%d to Claude Code", issueIID)
		escalation := composeEscalation(service, issueIID, result.Prompt)
		c.issues.CommentOnIssueInProject(ctx, service, issueIID, escalation)

	case "close_issue":
		log.Printf("[neo] closing #%d: %s", issueIID, result.Reason)
		closeComment := fmt.Sprintf("Closing this issue.\n\n**Reason:** %s", result.Reason)
		c.issues.CloseIssueInProject(ctx, service, issueIID, closeComment)
		if c.semanticDedup != nil {
			c.semanticDedup.CloseIssue(ctx, issueIID)
		}

	default:
		log.Printf("WARN coordinator => unknown comment action: %q", result.Action)
		// Post raw as fallback
		if result.Body != "" {
			c.issues.CommentOnIssueInProject(ctx, service, issueIID, result.Body)
		}
	}
}

// composeEscalation builds a ready-to-paste Claude Code prompt.
func composeEscalation(service string, issueIID int, llmPrompt string) string {
	return fmt.Sprintf(`## Escalation to Claude Code

This issue needs a code fix that's beyond my current capabilities. Below is a ready-to-paste prompt for Claude Code with my investigation findings.

`+"```"+`
## Claude Code Escalation — GitLab Issue #%d

**Service:** %s

### Investigation Findings & Proposed Fix

%s

---
Please investigate and fix this issue. The above findings are from Neo's automated investigation — verify before acting.
`+"```"+`

Copy the above into a Claude Code session to begin the fix.`, issueIID, service, llmPrompt)
}

// buildCommentTools constructs LLM tools from the comment-relevant skills subset.
func (c *Coordinator) buildCommentTools() []llms.Tool {
	if c.commentSkills == nil {
		return nil
	}

	var tools []llms.Tool
	for _, info := range c.commentSkills.List() {
		if !commentSkills[info.Name] {
			continue
		}
		tools = append(tools, llms.Tool{
			Type: "function",
			Function: &llms.FunctionDefinition{
				Name:        info.Name,
				Description: info.Description,
				Parameters:  commentSkillSchema(info.Name),
			},
		})
	}
	return tools
}

// executeCommentSkill runs a skill from an LLM tool call.
func (c *Coordinator) executeCommentSkill(ctx context.Context, tc llms.ToolCall) string {
	if tc.FunctionCall == nil {
		return "error: no function call in tool call"
	}

	skill, err := c.commentSkills.Get(tc.FunctionCall.Name)
	if err != nil {
		return fmt.Sprintf("error: skill not found: %s", tc.FunctionCall.Name)
	}

	var args map[string]string
	if err := json.Unmarshal([]byte(tc.FunctionCall.Arguments), &args); err != nil {
		var argsAny map[string]interface{}
		if err2 := json.Unmarshal([]byte(tc.FunctionCall.Arguments), &argsAny); err2 != nil {
			return fmt.Sprintf("error: invalid arguments JSON: %v", err)
		}
		args = make(map[string]string, len(argsAny))
		for k, v := range argsAny {
			args[k] = fmt.Sprintf("%v", v)
		}
	}

	result, err := skill.Execute(ctx, args)
	if err != nil {
		return fmt.Sprintf("error executing %s: %v", tc.FunctionCall.Name, err)
	}

	if !result.Success {
		return "skill failed: " + result.Output
	}
	return result.Output
}

// commentSkillSchema reuses the same schemas as the investigator.
func commentSkillSchema(name string) map[string]interface{} {
	switch name {
	case "profile-inspector":
		return map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"op": map[string]interface{}{
					"type":        "string",
					"description": "Operation: status, history, pipeline, stalled, soaking, live, lifecycle, branches, mutations, param-sensitivity, generation-perf, queue-status",
				},
				"profile": map[string]interface{}{
					"type":        "string",
					"description": "Profile name (required for status, history, lifecycle, branches, mutations, param-sensitivity, generation-perf, queue-status)",
				},
			},
			"required": []string{"op"},
		}
	case "db-query":
		return map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"query": map[string]interface{}{
					"type":        "string",
					"description": "SQL SELECT query to run (read-only)",
				},
			},
			"required": []string{"query"},
		}
	case "loki-query":
		return map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"query": map[string]interface{}{"type": "string", "description": "LogQL query"},
				"start": map[string]interface{}{"type": "string", "description": "Start time (RFC3339 or relative like -5m)"},
				"end":   map[string]interface{}{"type": "string", "description": "End time"},
				"limit": map[string]interface{}{"type": "string", "description": "Max lines (default 50)"},
			},
			"required": []string{"query"},
		}
	case "service-diag":
		return map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"service": map[string]interface{}{"type": "string", "description": "Service name"},
				"op":      map[string]interface{}{"type": "string", "description": "Operation: status, logs, port-check"},
			},
			"required": []string{"service"},
		}
	case "prometheus-query":
		return map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"query": map[string]interface{}{"type": "string", "description": "PromQL query"},
				"type":  map[string]interface{}{"type": "string", "description": "Query type: instant or range"},
			},
			"required": []string{"query"},
		}
	case "ssh-exec":
		return map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"host":    map[string]interface{}{"type": "string", "description": "Target host: configured hosts (see neo.yaml)"},
				"op":      map[string]interface{}{"type": "string", "description": "Operation: uptime, memory, disk, swap, top-processes, raid, dmesg, service-status, service-is-active, service-logs, service-list, ports, connections, mysql-status, mysql-processlist, mysql-replication, optimizer-config, optimizer-pid"},
				"service": map[string]interface{}{"type": "string", "description": "Service name for service-status/service-logs (specify service name)"},
				"lines":   map[string]interface{}{"type": "string", "description": "Log lines for service-logs (default: 50)"},
			},
			"required": []string{"host", "op"},
		}
	default:
		return map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"op": map[string]interface{}{"type": "string", "description": "Operation to perform"},
			},
		}
	}
}

// truncateResult caps a string to max length — defined here to avoid import cycle.
// The coordinator package already has truncate() but this mirrors the investigator's version.
func truncateResult(s string, max int) string {
	if len(s) > max {
		return s[:max] + "\n... (truncated)"
	}
	return s
}

