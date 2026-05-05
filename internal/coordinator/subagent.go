// Package coordinator — sub-agent framework for T2 investigation.
// Each sub-agent is a focused LLM call with 1-3 tools and a specific question.
// Max 3 iterations, 90 second timeout, 1024 tokens.
package coordinator

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/swizzley/langchaingo/llms"

	"github.com/open-auto-intel/agent-neo/internal/diagnosis"
)

const (
	subAgentMaxIter  = 3
	subAgentTimeout  = 90 * time.Second
	subAgentMaxToks  = 1024
)

// SubAgentResult is the structured output from a focused sub-agent.
type SubAgentResult struct {
	Name     string                    // agent name (e.g. "service-health")
	Success  bool                      // completed without error
	Findings string                    // human-readable summary
	Data     map[string]string         // structured key-value data
	ToolLog  []diagnosis.ToolCallRecord // what tools were called
}

// runSubAgent executes a focused LLM call with limited tools and a specific question.
func (c *Coordinator) runSubAgent(ctx context.Context, name string,
	systemPrompt string, question string,
	agentTools []llms.Tool) SubAgentResult {

	ctx, cancel := context.WithTimeout(ctx, subAgentTimeout)
	defer cancel()

	log.Printf("[neo] t2: sub-agent %s: %s", name, truncate(question, 80))

	messages := []llms.MessageContent{
		{Role: llms.ChatMessageTypeSystem, Parts: []llms.ContentPart{llms.TextPart(systemPrompt)}},
		{Role: llms.ChatMessageTypeHuman, Parts: []llms.ContentPart{llms.TextPart(question)}},
	}

	var toolLog []diagnosis.ToolCallRecord

	for iteration := 0; iteration < subAgentMaxIter; iteration++ {
		resp, err := c.tier2LLM.GenerateContent(ctx, messages,
			llms.WithTools(agentTools),
			llms.WithMaxTokens(subAgentMaxToks))
		if err != nil {
			log.Printf("[neo] t2: sub-agent %s error iter %d: %v", name, iteration, err)
			return SubAgentResult{Name: name, Findings: fmt.Sprintf("error: %v", err)}
		}
		if len(resp.Choices) == 0 {
			return SubAgentResult{Name: name, Findings: "empty response"}
		}

		choice := resp.Choices[0]

		if len(choice.ToolCalls) > 0 {
			// Execute tool calls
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
				result := c.executeTier2Skill(ctx, tc)
				args := tc.FunctionCall.Arguments
				if len(args) > 80 {
					args = args[:80] + "..."
				}
				log.Printf("[neo] t2: sub-agent %s: %s(%s) → %d chars",
					name, tc.FunctionCall.Name, args, len(result))

				toolLog = append(toolLog, diagnosis.ToolCallRecord{
					Tool:   tc.FunctionCall.Name,
					Args:   args,
					Result: truncateResult(result, 500),
				})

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

		// No tool calls — parse final response
		log.Printf("[neo] t2: sub-agent %s: concluded (%d iters)", name, iteration+1)
		return parseSubAgentResponse(name, choice.Content, toolLog)
	}

	// Max iterations — return what we have from tool outputs
	log.Printf("[neo] t2: sub-agent %s: max iterations, returning raw tool data", name)
	return SubAgentResult{
		Name:     name,
		Success:  true,
		Findings: "sub-agent reached max iterations — raw tool data available",
		Data:     make(map[string]string),
		ToolLog:  toolLog,
	}
}

// parseSubAgentResponse extracts structured data from the LLM's final text.
func parseSubAgentResponse(name, raw string, toolLog []diagnosis.ToolCallRecord) SubAgentResult {
	raw = strings.TrimSpace(raw)

	// Strip thinking tags
	if idx := strings.Index(raw, "</think>"); idx >= 0 {
		raw = strings.TrimSpace(raw[idx+8:])
	}
	// Strip markdown fences
	if strings.HasPrefix(raw, "```") {
		lines := strings.Split(raw, "\n")
		if len(lines) > 2 {
			raw = strings.Join(lines[1:len(lines)-1], "\n")
		}
	}
	// Find JSON
	if idx := strings.Index(raw, "{"); idx > 0 {
		raw = raw[idx:]
	}
	if idx := strings.LastIndex(raw, "}"); idx >= 0 && idx < len(raw)-1 {
		raw = raw[:idx+1]
	}

	var result struct {
		Findings string            `json:"findings"`
		Data     map[string]string `json:"data"`
	}

	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		// Can't parse JSON — use raw text as findings
		return SubAgentResult{
			Name:     name,
			Success:  true,
			Findings: raw,
			Data:     make(map[string]string),
			ToolLog:  toolLog,
		}
	}

	if result.Data == nil {
		result.Data = make(map[string]string)
	}

	return SubAgentResult{
		Name:     name,
		Success:  true,
		Findings: result.Findings,
		Data:     result.Data,
		ToolLog:  toolLog,
	}
}

// --- Signal categorization ---

func categorizeSignal(signalName string) string {
	lower := strings.ToLower(signalName)
	switch {
	case strings.Contains(lower, "service_down") || strings.Contains(lower, "optimizer down") ||
		strings.Contains(lower, "health_down") || strings.Contains(lower, "health"):
		return "service_health"
	case strings.Contains(lower, "memory") || strings.Contains(lower, "disk") ||
		strings.Contains(lower, "cpu") || strings.Contains(lower, "swap"):
		return "resource_pressure"
	case strings.Contains(lower, "regression") || strings.Contains(lower, "composite"):
		return "baseline_regression"
	case strings.Contains(lower, "seed_") || strings.Contains(lower, "branch_") ||
		strings.Contains(lower, "stall_") || strings.Contains(lower, "soaking") ||
		strings.Contains(lower, "lhc_") || strings.Contains(lower, "pipeline"):
		return "optimizer_pipeline"
	default:
		return "general"
	}
}

// --- Sub-agent prompts (tight, focused, per-type) ---

const subAgentBasePrompt = `You are investigating ONE specific question. Use the available tools to gather evidence.
After 1-3 tool calls, respond with ONLY this JSON (no tool calls):
{"findings": "your concise answer", "data": {"key": "value", ...}}
Do NOT call more tools once you have the answer.`

const serviceHealthPrompt = subAgentBasePrompt + `

You are checking if a service is running on remote hosts.
Use ssh-exec with op=service-is-active or op=service-status to check.
Data keys: "running" (true/false), "uptime" (if available), "last_restart" (if visible in status output).`

const resourcePrompt = subAgentBasePrompt + `

You are checking resource usage (memory, disk, CPU) on a host.
Use ssh-exec with op=memory, op=disk, or op=top-processes.
Data keys: "mem_pct" (number), "disk_pct" (number), "top_process" (name of biggest process), "swap_used" (if relevant).`

const regressionPrompt = subAgentBasePrompt + `

You are finding which profile promotion caused a baseline regression.
Query optimize_profile_history for recent entries where composite_score decreased.
Data keys: "profile" (name), "old_score" (before), "new_score" (after), "regression_delta" (absolute difference), "promotion_date" (when).`

const optimizerPrompt = subAgentBasePrompt + `

You are checking the optimizer pipeline state.
Use profile-inspector with op=pipeline for overall state, op=stalled for stuck profiles.
Data keys: "seeding" (count), "optimizing" (count), "soaking" (count), "live" (count), "stalled" (count), "assessment" (brief health summary).`

const generalPrompt = subAgentBasePrompt + `

Investigate the issue using available tools. Check service status, logs, metrics, or database state as appropriate.
Data keys: use whatever keys describe your findings.`

// --- Tool subsets (built from skill registry at init) ---

// buildToolSubsets constructs focused tool arrays for each sub-agent type.
func (c *Coordinator) buildToolSubsets() map[string][]llms.Tool {
	if c.tier2Skills == nil {
		return nil
	}

	subsets := make(map[string][]llms.Tool)

	// Map skill names to their tool definitions
	allTools := make(map[string]llms.Tool)
	for _, info := range c.tier2Skills.List() {
		allTools[info.Name] = llms.Tool{
			Type: "function",
			Function: &llms.FunctionDefinition{
				Name:        info.Name,
				Description: info.Description,
				Parameters:  tier2SkillSchema(info.Name),
			},
		}
	}

	pick := func(names ...string) []llms.Tool {
		var tools []llms.Tool
		for _, n := range names {
			if t, ok := allTools[n]; ok {
				tools = append(tools, t)
			}
		}
		return tools
	}

	subsets["service_health"] = pick("ssh-exec", "service-diag")
	subsets["resource_pressure"] = pick("ssh-exec")
	subsets["baseline_regression"] = pick("db-query", "profile-inspector")
	subsets["optimizer_pipeline"] = pick("profile-inspector", "db-query", "ssh-exec")
	subsets["code_search"] = pick("code-search", "file-ops")
	subsets["code_fix"] = pick("file-ops", "file-write", "go-tools")
	subsets["general"] = pick("ssh-exec", "db-query", "loki-query", "prometheus-query", "profile-inspector")
	subsets["observability"] = pick("grafana-query", "prometheus-query", "pushgateway")

	return subsets
}

// --- Decision types ---

type triageResult struct {
	resolved bool
	summary  string
}

type decision struct {
	action  string // no_fix_needed, needs_code_investigation, needs_human
	summary string
}
