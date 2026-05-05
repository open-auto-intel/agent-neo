// Package diagnosis — Investigator implements skill-based signal investigation.
// Instead of asking an LLM to reformat signals, the LLM investigates each signal
// by calling skills (profile-inspector, db-query, loki-query, etc.) via native
// tool-use/function-calling. The issue filed contains real investigation results.
package diagnosis

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/swizzley/langchaingo/llms"

	neometrics "github.com/open-auto-intel/agent-neo/internal/metrics"
	"github.com/open-auto-intel/agent-neo/internal/observer"
	"github.com/open-auto-intel/agent-neo/internal/skills"
)

// Investigator uses an LLM with tool-use to investigate signals via skills.
// Implements the Diagnoser interface.
type Investigator struct {
	llm      llms.Model
	provider string
	skills   *skills.Registry
	tools    []llms.Tool
	metrics  *neometrics.Pusher
	manifest *skills.ToolManifest // optional: filters out skills the model can't use
}

// NewInvestigator creates an Investigator that uses tool-use for signal investigation.
func NewInvestigator(llm llms.Model, provider string, skillReg *skills.Registry, metrics *neometrics.Pusher) *Investigator {
	inv := &Investigator{
		llm:      llm,
		provider: provider,
		skills:   skillReg,
		metrics:  metrics,
	}
	inv.tools = inv.buildTools()
	log.Printf("[neo] investigator: %d tools available for investigation", len(inv.tools))
	return inv
}

// SetToolManifest applies a tool manifest to filter skills. Skills that failed
// testing are excluded from the investigator's tool set. Call after construction.
func (inv *Investigator) SetToolManifest(m *skills.ToolManifest) {
	inv.manifest = m
	inv.tools = inv.buildTools()
	log.Printf("[neo] investigator: tool manifest applied — %d tools available", len(inv.tools))
}

// Investigation-relevant skills only. Skip browser, cloudflare, embed, etc.
var investigationSkills = map[string]bool{
	"profile-inspector":  true,
	"db-query":           true,
	"loki-query":         true,
	"service-diag":       true,
	"prometheus-query":   true,
	"backfill-check":     true,
	"schema-inspector":   true,
	// Domain-specific skills added via configuration
	"grafana-query":      true,
	"ssh-exec":           true,
}

func (inv *Investigator) buildTools() []llms.Tool {
	// Filter investigation skills through manifest if available
	allowed := skills.FilterSkillsByManifest(inv.manifest, investigationSkills)

	var tools []llms.Tool
	for _, info := range inv.skills.List() {
		if !allowed[info.Name] {
			continue
		}
		tools = append(tools, llms.Tool{
			Type: "function",
			Function: &llms.FunctionDefinition{
				Name:        info.Name,
				Description: info.Description,
				Parameters:  skillSchema(info.Name),
			},
		})
	}
	return tools
}

// skillSchema returns a JSON schema for a skill's parameters.
func skillSchema(name string) map[string]interface{} {
	// Per-skill schemas for better LLM guidance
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
					"description": "SQL SELECT query to run (read-only, no INSERT/UPDATE/DELETE)",
				},
			},
			"required": []string{"query"},
		}
	case "loki-query":
		return map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"query": map[string]interface{}{
					"type":        "string",
					"description": "LogQL query to run against Loki",
				},
				"start": map[string]interface{}{
					"type":        "string",
					"description": "Start time (RFC3339 or relative like -5m)",
				},
				"end": map[string]interface{}{
					"type":        "string",
					"description": "End time (RFC3339 or relative like now)",
				},
				"limit": map[string]interface{}{
					"type":        "string",
					"description": "Max log lines to return (default 50)",
				},
			},
			"required": []string{"query"},
		}
	case "service-diag":
		return map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"service": map[string]interface{}{
					"type":        "string",
					"description": "Service name (e.g. your-service-1, your-service-2)",
				},
				"op": map[string]interface{}{
					"type":        "string",
					"description": "Operation: status, logs, port-check",
				},
			},
			"required": []string{"service"},
		}
	case "prometheus-query":
		return map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"query": map[string]interface{}{
					"type":        "string",
					"description": "PromQL query to run",
				},
				"type": map[string]interface{}{
					"type":        "string",
					"description": "Query type: instant (default) or range",
				},
			},
			"required": []string{"query"},
		}
	case "ssh-exec":
		return map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"host": map[string]interface{}{
					"type":        "string",
					"description": "Target host: see configured hosts in neo.yaml",
				},
				"op": map[string]interface{}{
					"type":        "string",
					"description": "Operation: uptime, memory, disk, swap, top-processes, raid, dmesg, service-status, service-is-active, service-logs, service-list, ports, connections, mysql-status, mysql-processlist, mysql-replication, optimizer-config, optimizer-pid",
				},
				"service": map[string]interface{}{
					"type":        "string",
					"description": "Service name for service-status/service-logs (specify service name)",
				},
				"lines": map[string]interface{}{
					"type":        "string",
					"description": "Number of log lines for service-logs (default: 50)",
				},
			},
			"required": []string{"host", "op"},
		}
	default:
		// Generic schema for other skills
		return map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"op": map[string]interface{}{
					"type":        "string",
					"description": "Operation to perform",
				},
			},
		}
	}
}

const investigatorSystemPrompt = `You are an SRE investigator for your infrastructure.
You receive ONE monitoring signal at a time. Your job is to INVESTIGATE using the available tools.

INVESTIGATION PROCESS:
1. Read the signal carefully — understand what it's reporting
2. Use tools to gather evidence about the root cause
3. Be specific — name hosts, profiles, error messages you find
4. After gathering enough evidence, provide your final diagnosis

IMPORTANT DOMAIN KNOWLEDGE:
- Domain objects are discovered from NEO.md files. Check each service NEO.md for entity definitions.
- 
- 
- Hosts: see neo.yaml for your fleet configuration.

TOOL TIPS:
- ssh-exec: Run diagnostics on REMOTE hosts. Use ssh-exec to check service status, logs, memory, disk on remote hosts. Use service-diag for local services.
- db-query: Run SELECT queries against your database.
- loki-query: Check service logs for errors. Use LogQL: {service="my-service"} |= "error"
- service-diag: Check LOCAL services only. Use ssh-exec for remote hosts.
- prometheus-query: Check real-time metrics via PromQL.

After investigating, respond with ONLY this JSON (no other text):
{
  "action": "file_issue",
  "severity": "P0|P1|P2|P3|P4|P5|P6",
  "category": "data_pipeline|trading|optimizer|infrastructure",
  "root_cause": "specific root cause with evidence from your investigation",
  "remediation": "specific action plan based on what you found",
  "safety_gate": "autonomous|human-approval-required"
}

If investigation reveals this is expected/known, respond with:
{"action": "expected_condition", "reason": "why this is expected"}

Severity guide: P0=live trading safety, P1=data pipeline break, P2=service crash, P3=alert firing, P4=diagnostic finding, P5=quality issue, P6=housekeeping.
Safety: Critical service changes = human-approval-required.`

// Diagnose investigates each actionable signal individually using tool-use.
func (inv *Investigator) Diagnose(ctx context.Context, signals []observer.Signal) ([]Incident, error) {
	// Filter out known conditions, info severity, and gitlab observer signals
	// (gitlab signals are Neo's own issues being polled back — investigating them creates feedback loops)
	var actionable []observer.Signal
	for _, s := range signals {
		if s.Labels["known_condition"] != "" {
			continue
		}
		if s.Severity == observer.SeverityInfo {
			continue
		}
		if s.Source == "gitlab" {
			continue
		}
		actionable = append(actionable, s)
	}

	if len(actionable) == 0 {
		return nil, nil
	}

	// Group identical signals by Name to avoid investigating the same type 50 times
	groups := make(map[string][]observer.Signal)
	for _, s := range actionable {
		groups[s.Name] = append(groups[s.Name], s)
	}

	log.Printf("[neo] investigator: %d actionable signal groups to investigate", len(groups))

	var allIncidents []Incident
	for name, sigs := range groups {
		// Investigate one representative signal per group
		inc, err := inv.investigateSignal(ctx, name, sigs[0], len(sigs))
		if err != nil {
			log.Printf("WARN investigator => %s: %v", name, err)
			continue
		}
		if inc != nil {
			// Attach all signals in the group
			inc.Signals = sigs
			allIncidents = append(allIncidents, *inc)
		}
	}

	return allIncidents, nil
}

// investigateSignal runs the tool-use investigation loop for one signal.
func (inv *Investigator) investigateSignal(ctx context.Context, name string, sig observer.Signal, groupSize int) (*Incident, error) {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	log.Printf("[neo] investigating: %s (%d instances) — %s", name, groupSize, sig.Message)

	// Build the signal description for the LLM
	signalDesc := fmt.Sprintf("Signal: %s/%s\nService: %s\nSeverity: %s\nMessage: %s\nValue: %.2f",
		sig.Source, sig.Name, sig.Service, sig.Severity, sig.Message, sig.Value)
	if groupSize > 1 {
		signalDesc += fmt.Sprintf("\n\nThis signal has %d instances (showing representative). Investigate the pattern, not just one instance.", groupSize)
	}
	if len(sig.Labels) > 0 {
		signalDesc += "\nLabels: "
		for k, v := range sig.Labels {
			if k == "known_condition" {
				continue
			}
			signalDesc += fmt.Sprintf("%s=%s ", k, v)
		}
	}

	messages := []llms.MessageContent{
		{Role: llms.ChatMessageTypeSystem, Parts: []llms.ContentPart{llms.TextPart(investigatorSystemPrompt)}},
		{Role: llms.ChatMessageTypeHuman, Parts: []llms.ContentPart{llms.TextPart(signalDesc)}},
	}

	var transcript []ToolCallRecord
	var totalInput, totalOutput int

	start := time.Now()
	for iteration := 0; iteration < 5; iteration++ {
		// Thinking mode disabled at LLM construction via WithThink(false)
		resp, err := inv.llm.GenerateContent(ctx, messages,
			llms.WithTools(inv.tools),
			llms.WithMaxTokens(1024))
		if err != nil {
			return nil, fmt.Errorf("investigation %s iter %d: %w", name, iteration, err)
		}

		if len(resp.Choices) == 0 {
			return nil, fmt.Errorf("investigation %s: empty response", name)
		}

		choice := resp.Choices[0]

		// Accumulate token usage across iterations
		if gi := choice.GenerationInfo; gi != nil {
			if v, ok := gi["PromptTokens"].(int); ok {
				totalInput += v
			}
			if v, ok := gi["CompletionTokens"].(int); ok {
				totalOutput += v
			}
		}

		log.Printf("[neo]   iter %d: content=%d chars, toolCalls=%d, stopReason=%q, reasoning=%d chars",
			iteration, len(choice.Content), len(choice.ToolCalls), choice.StopReason, len(choice.ReasoningContent))

		// If model made tool calls, execute them
		if len(choice.ToolCalls) > 0 {
			// Add assistant message with tool calls
			var parts []llms.ContentPart
			for _, tc := range choice.ToolCalls {
				parts = append(parts, tc)
			}
			// Also include any text the model produced alongside tool calls
			if choice.Content != "" {
				parts = append([]llms.ContentPart{llms.TextPart(choice.Content)}, parts...)
			}
			messages = append(messages, llms.MessageContent{
				Role:  llms.ChatMessageTypeAI,
				Parts: parts,
			})

			// Execute each tool call
			for _, tc := range choice.ToolCalls {
				result := inv.executeSkill(ctx, tc)
				log.Printf("[neo]   tool call: %s(%s) → %d chars",
					tc.FunctionCall.Name, truncateArgs(tc.FunctionCall.Arguments), len(result))

				transcript = append(transcript, ToolCallRecord{
					Tool:   tc.FunctionCall.Name,
					Args:   truncateArgs(tc.FunctionCall.Arguments),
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
			continue // Let LLM see results and decide next step
		}

		// No tool calls — this is the final answer
		duration := time.Since(start).Seconds()
		log.Printf("[neo]   investigation complete: %s (%d iterations, %.1fs)", name, iteration+1, duration)

		if inv.metrics != nil {
			inv.metrics.PushLLMCall(inv.provider, neometrics.LLMUsage{
				InputTokens:  totalInput,
				OutputTokens: totalOutput,
			}, duration, false)
		}

		inc, err := inv.parseResult(choice.Content, sig)
		if inc != nil {
			inc.ToolTranscript = transcript
		}
		return inc, err
	}

	// Max iterations — file with what we have
	log.Printf("[neo]   investigation %s: max iterations reached", name)
	if inv.metrics != nil {
		duration := time.Since(start).Seconds()
		inv.metrics.PushLLMCall(inv.provider, neometrics.LLMUsage{
			InputTokens:  totalInput,
			OutputTokens: totalOutput,
		}, duration, false)
	}
	return &Incident{
		Service:        sig.Service,
		Category:       "unknown",
		Severity:       mapSeverity(sig.Severity),
		RootCause:      sig.Message + " (investigation reached max tool-use iterations without concluding)",
		Remediation:    "Manual investigation required",
		SafetyGate:     HumanRequired,
		Signals:        []observer.Signal{sig},
		ToolTranscript: transcript,
	}, nil
}

// executeSkill runs a skill based on an LLM tool call.
func (inv *Investigator) executeSkill(ctx context.Context, tc llms.ToolCall) string {
	if tc.FunctionCall == nil {
		return "error: no function call in tool call"
	}

	skill, err := inv.skills.Get(tc.FunctionCall.Name)
	if err != nil {
		return fmt.Sprintf("error: skill not found: %s", tc.FunctionCall.Name)
	}

	// Parse arguments from JSON string into map[string]string
	var args map[string]string
	if err := json.Unmarshal([]byte(tc.FunctionCall.Arguments), &args); err != nil {
		// Try parsing as map[string]interface{} and convert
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

// parseResult parses the LLM's final investigation response into an Incident.
func (inv *Investigator) parseResult(raw string, sig observer.Signal) (*Incident, error) {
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
		Action      string  `json:"action"`
		Severity    string  `json:"severity"`
		Category    string  `json:"category"`
		RootCause   string  `json:"root_cause"`
		Remediation string  `json:"remediation"`
		SafetyGate  string  `json:"safety_gate"`
		Reason      string  `json:"reason"`
	}

	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		// If JSON parsing fails, create incident from raw text
		log.Printf("WARN investigator => parse result: %v (raw: %.200s)", err, raw)
		return &Incident{
			Service:     sig.Service,
			Category:    "unknown",
			Severity:    mapSeverity(sig.Severity),
			RootCause:   sig.Message,
			Remediation: raw,
			SafetyGate:  HumanRequired,
		}, nil
	}

	if result.Action == "expected_condition" {
		log.Printf("[neo]   expected condition: %s — %s", sig.Name, result.Reason)
		return nil, nil
	}

	return &Incident{
		Service:     sig.Service,
		Category:    result.Category,
		Severity:    Priority(result.Severity),
		RootCause:   result.RootCause,
		Remediation: result.Remediation,
		SafetyGate:  SafetyGate(result.SafetyGate),
		Signals:     []observer.Signal{sig},
	}, nil
}

func mapSeverity(s observer.Severity) Priority {
	switch s {
	case observer.SeverityCritical:
		return P2
	case observer.SeverityWarn:
		return P4
	default:
		return P6
	}
}

func truncateArgs(args string) string {
	if len(args) > 100 {
		return args[:100] + "..."
	}
	return args
}

func truncateResult(s string, max int) string {
	if len(s) > max {
		return s[:max] + "\n... (truncated)"
	}
	return s
}
