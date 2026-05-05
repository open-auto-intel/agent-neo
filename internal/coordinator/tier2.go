// Package coordinator — Tier 2 deep investigation + code fix.
// Reads open T1 issues, investigates deeply via tool-use with qwen3-coder,
// and optionally creates code fix MRs when NOOP is disabled.
package coordinator

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/swizzley/langchaingo/llms"

	"github.com/open-auto-intel/agent-neo/internal/action/issues/gitlab"
	"github.com/open-auto-intel/agent-neo/internal/dedup"
)

const (
	tier2Timeout       = 5 * time.Minute
	tier2MaxPerSweep   = 3
	tier2MinIssueAge   = 10 * time.Minute // don't grab issues T1 just filed
	tier2InvestLabel   = "neo-t2-investigated"
	tier2FixLabel      = "neo-t2-fix"
)

// tier2Skills is the expanded skill set for T2 (investigation + code modification).
var tier2SkillWhitelist = map[string]bool{
	// Investigation (same as T1)
	"profile-inspector":  true,
	"db-query":           true,
	"loki-query":         true,
	"service-diag":       true,
	"prometheus-query":   true,
	"backfill-check":     true,
	"schema-inspector":   true,
	// Domain-specific skills added via config
	"grafana-query":      true,
	"pushgateway":        true,
	"ssh-exec":           true,
	// Code modification (T2 only)
	"code-search":        true,
	"file-ops":           true,
	"file-write":         true,
	"go-tools":           true,
	"git-ops":            true,
}

// tier2Sweep reads open T1 issues and processes them.
func (c *Coordinator) tier2Sweep(ctx context.Context) {
	if c.issues == nil || c.tier2LLM == nil {
		return
	}

	start := time.Now()
	log.Printf("[neo] t2: starting deep investigation sweep")

	// Collect issues across all service projects
	var allIssues []struct {
		pid   int
		issue gitlab.Issue
	}

	// Check all service projects + default project
	projectsSeen := make(map[int]bool)
	for service := range c.issues.ServiceProjects() {
		pid := c.issues.ProjectForService(service)
		if projectsSeen[pid] {
			continue
		}
		projectsSeen[pid] = true

		issues, err := c.issues.ListOpenIssuesByLabels(ctx, pid,
			[]string{"neo-agent"},
			[]string{tier2InvestLabel})
		if err != nil {
			log.Printf("WARN t2 => list issues pid=%d: %v", pid, err)
			continue
		}

		for _, iss := range issues {
			allIssues = append(allIssues, struct {
				pid   int
				issue gitlab.Issue
			}{pid, iss})
		}
	}

	if len(allIssues) == 0 {
		log.Printf("[neo] t2: no uninvestigated issues found (%v)", time.Since(start).Round(time.Millisecond))
		return
	}

	// Filter: only issues older than tier2MinIssueAge
	now := time.Now()
	var eligible []struct {
		pid   int
		issue gitlab.Issue
	}
	for _, item := range allIssues {
		created, err := time.Parse(time.RFC3339, item.issue.CreatedAt)
		if err != nil {
			// Can't parse — include it anyway
			eligible = append(eligible, item)
			continue
		}
		if now.Sub(created) >= tier2MinIssueAge {
			eligible = append(eligible, item)
		}
	}

	if len(eligible) == 0 {
		log.Printf("[neo] t2: %d issues found but all too recent (<%v), skipping", len(allIssues), tier2MinIssueAge)
		return
	}

	// Sort by severity (P0 first), then oldest first
	sort.Slice(eligible, func(i, j int) bool {
		si := extractSeverity(eligible[i].issue.Title)
		sj := extractSeverity(eligible[j].issue.Title)
		if si != sj {
			return si < sj
		}
		return eligible[i].issue.CreatedAt < eligible[j].issue.CreatedAt
	})

	// Process up to tier2MaxPerSweep issues
	processed := 0
	for _, item := range eligible {
		if processed >= tier2MaxPerSweep {
			break
		}
		c.tier2InvestigateIssue(ctx, item.pid, item.issue)
		processed++
	}

	log.Printf("[neo] t2: processed %d/%d issues (%v)", processed, len(eligible), time.Since(start).Round(time.Millisecond))
}

// tier2InvestigateIssue runs a phased investigation using focused sub-agents.
// Phase 1: Triage (Go code, no LLM) — check if signal is still active
// Phase 2: Investigate (sub-agents) — dispatch focused LLM calls by signal type
// Phase 3: Decide (Go code) — aggregate results, determine action
// Phase 4: Report — post findings, add label, record training data
func (c *Coordinator) tier2InvestigateIssue(ctx context.Context, projectID int, issue gitlab.Issue) {
	ctx, cancel := context.WithTimeout(ctx, tier2Timeout)
	defer cancel()

	service := extractService(issue.Labels)
	observer, signalName := parseTitleComponents(issue.Title)
	if signalName == "" {
		signalName = "unknown"
	}

	log.Printf("[neo] t2: investigating #%d: %s (signal=%s/%s)", issue.IID, truncate(issue.Title, 60), observer, signalName)

	// Build tool subsets for sub-agents
	toolSubsets := c.buildToolSubsets()
	if toolSubsets == nil {
		log.Printf("WARN t2 => no tool subsets available")
		c.issues.AddLabelToIssue(ctx, projectID, issue.IID, tier2InvestLabel)
		return
	}

	// === Phase 1: TRIAGE (deterministic, no LLM) ===
	triage := c.tier2Triage(ctx, service, signalName)
	if triage.resolved {
		log.Printf("[neo] t2: #%d triage → resolved: %s", issue.IID, triage.summary)
		c.tier2PostFindings(ctx, service, projectID, issue, "no_fix_needed",
			"## Tier 2 Triage — Resolved\n\n"+triage.summary)
		return
	}
	log.Printf("[neo] t2: #%d triage → active, dispatching sub-agents", issue.IID)

	// === Phase 2: INVESTIGATE (sub-agents by signal type) ===
	category := categorizeSignal(signalName)
	tools := toolSubsets[category]
	if tools == nil {
		tools = toolSubsets["general"]
	}

	var prompt string
	var question string
	switch category {
	case "service_health":
		prompt = serviceHealthPrompt
		question = fmt.Sprintf("Is %s currently running? Check all relevant hosts. The original alert was: %s", service, signalName)
	case "resource_pressure":
		prompt = resourcePrompt
		question = fmt.Sprintf("Check resource usage (memory, disk) on hosts running %s. Signal: %s", service, signalName)
	case "baseline_regression":
		prompt = regressionPrompt
		question = fmt.Sprintf("Find which profile promotion caused a baseline regression. Signal: %s", signalName)
	case "optimizer_pipeline":
		prompt = optimizerPrompt
		question = fmt.Sprintf("Check the optimizer pipeline state. Signal: %s. What's the health of the pipeline?", signalName)
	default:
		prompt = generalPrompt
		question = fmt.Sprintf("Investigate signal %s on service %s. Determine root cause and current status.", signalName, service)
	}

	// Include issue description as context
	fullIssue, err := c.issues.GetIssue(ctx, projectID, issue.IID)
	if err == nil && fullIssue.Description != "" {
		question += "\n\n## Original Issue Description\n" + truncate(fullIssue.Description, 1000)
	}

	result := c.runSubAgent(ctx, category, prompt, question, tools)

	// === Phase 3: DECIDE (deterministic) ===
	dec := c.tier2Decide(service, signalName, category, result)
	log.Printf("[neo] t2: #%d decision: %s — %s", issue.IID, dec.action, truncate(dec.summary, 100))

	// === Phase 4: REPORT ===
	var body strings.Builder
	actionTitle := strings.ReplaceAll(dec.action, "_", " ")
	if len(actionTitle) > 0 {
		actionTitle = strings.ToUpper(actionTitle[:1]) + actionTitle[1:]
	}
	body.WriteString(fmt.Sprintf("## Tier 2 Investigation — %s\n\n", actionTitle))
	body.WriteString(dec.summary)
	body.WriteString("\n\n### Sub-Agent: " + result.Name)
	if result.Findings != "" {
		body.WriteString("\n" + result.Findings)
	}

	// Append tool log
	if len(result.ToolLog) > 0 {
		body.WriteString("\n\n<details><summary>Tool Calls (" + fmt.Sprintf("%d", len(result.ToolLog)) + ")</summary>\n\n")
		for _, tc := range result.ToolLog {
			body.WriteString(fmt.Sprintf("**%s**(`%s`)\n```\n%s\n```\n\n", tc.Tool, tc.Args, tc.Result))
		}
		body.WriteString("</details>\n")
	}

	c.tier2PostFindings(ctx, service, projectID, issue, dec.action, body.String())
}

// tier2Triage does a quick deterministic check — is the signal still active?
func (c *Coordinator) tier2Triage(ctx context.Context, service, signalName string) triageResult {
	if c.tier2Skills == nil {
		return triageResult{resolved: false, summary: "no skills available"}
	}

	category := categorizeSignal(signalName)

	switch category {
	case "service_health":
		// Direct skill call: is the service running?
		skill, err := c.tier2Skills.Get("ssh-exec")
		if err != nil {
			return triageResult{resolved: false}
		}
		// Check all optimizer hosts if it's the service
		host := "localhost" // default to local host
		if service == "the service" {
			host = "all-optimizers"
		}
		result, err := skill.Execute(ctx, map[string]string{
			"host": host, "op": "service-is-active", "service": service,
		})
		if err != nil {
			return triageResult{resolved: false}
		}
		// If all hosts report "active", the signal is transient
		if result.Success && strings.Contains(result.Output, "active") && !strings.Contains(strings.ToLower(result.Output), "inactive") {
			return triageResult{resolved: true, summary: fmt.Sprintf("Service %s is currently active on %s — signal was transient (likely deploy restart).\n\n```\n%s\n```", service, host, truncate(result.Output, 500))}
		}

	case "resource_pressure":
		// Direct skill call: current memory
		skill, err := c.tier2Skills.Get("ssh-exec")
		if err != nil {
			return triageResult{resolved: false}
		}
		result, err := skill.Execute(ctx, map[string]string{
			"host": "all-optimizers", "op": "memory",
		})
		if err != nil || !result.Success {
			return triageResult{resolved: false}
		}
		// If memory is now below 90%, signal resolved
		if !strings.Contains(result.Output, "ERROR") {
			// Can't easily parse "free -h" across 6 hosts — let sub-agent handle
			return triageResult{resolved: false, summary: "memory data collected, sub-agent will analyze"}
		}
	}

	return triageResult{resolved: false}
}

// tier2Decide applies deterministic rules to sub-agent results.
func (c *Coordinator) tier2Decide(service, signalName, category string, result SubAgentResult) decision {
	if !result.Success {
		return decision{action: "needs_human", summary: "Sub-agent failed: " + result.Findings}
	}

	// Check structured data from sub-agent
	data := result.Data

	// Service health: running now = transient
	if data["running"] == "true" {
		if data["last_restart"] != "" {
			return decision{action: "no_fix_needed",
				summary: fmt.Sprintf("Service is running (last restart: %s). Signal was transient.", data["last_restart"])}
		}
		return decision{action: "no_fix_needed", summary: "Service is currently running — signal was transient."}
	}
	if data["running"] == "false" {
		return decision{action: "needs_human",
			summary: fmt.Sprintf("Service is DOWN. %s", result.Findings)}
	}

	// Memory: check percentage
	if memPct := data["mem_pct"]; memPct != "" {
		pct := 0
		fmt.Sscanf(memPct, "%d", &pct)
		if pct >= 98 {
			return decision{action: "needs_human",
				summary: fmt.Sprintf("CRITICAL: memory at %d%% on %s. Top process: %s", pct, service, data["top_process"])}
		}
		if pct >= 95 {
			return decision{action: "needs_human",
				summary: fmt.Sprintf("Memory at %d%% — risk of OOM. Top process: %s", pct, data["top_process"])}
		}
		if pct < 90 {
			return decision{action: "no_fix_needed",
				summary: fmt.Sprintf("Memory at %d%% — below alert threshold, signal resolved.", pct)}
		}
	}

	// Regression: check delta
	if delta := data["regression_delta"]; delta != "" {
		d := 0.0
		fmt.Sscanf(delta, "%f", &d)
		if d > 0.03 {
			return decision{action: "needs_human",
				summary: fmt.Sprintf("REAL regression: profile %s dropped %.3f composite (%s → %s). Investigate the promotion.",
					data["profile"], d, data["old_score"], data["new_score"])}
		}
		return decision{action: "no_fix_needed",
			summary: fmt.Sprintf("Minor regression (delta=%.4f) within normal OOS variance.", d)}
	}

	// Default: use the sub-agent's findings directly
	if result.Findings != "" {
		return decision{action: "no_fix_needed", summary: result.Findings}
	}

	return decision{action: "needs_human", summary: "Sub-agent could not determine status — manual review needed."}
}

// tier2PostFindings posts the investigation result and records training data.
func (c *Coordinator) tier2PostFindings(ctx context.Context, service string, projectID int, issue gitlab.Issue, action, body string) {
	c.issues.CommentOnIssueInProject(ctx, service, issue.IID, body)

	// Record training data
	if c.trainingStore != nil {
		c.trainingStore.Record(ctx, dedup.TrainingPoint{
			Type:       "investigation",
			IssueIID:   issue.IID,
			Service:    service,
			SignalName: extractRootCause(issue.Title),
			Severity:   extractSeverity(issue.Title),
			Context:    issue.Title,
			Resolution: truncate(body, 500),
			Outcome:    action,
		})
	}

	c.issues.AddLabelToIssue(ctx, projectID, issue.IID, tier2InvestLabel)
}

// executeTier2Skill runs a skill from an LLM tool call.
func (c *Coordinator) executeTier2Skill(ctx context.Context, tc llms.ToolCall) string {
	if tc.FunctionCall == nil {
		return "error: no function call"
	}
	skill, err := c.tier2Skills.Get(tc.FunctionCall.Name)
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

// --- Helpers ---

// extractSeverity extracts P0-P6 from a title like "[NEO-P2] service: root cause".
func extractSeverity(title string) string {
	lower := strings.ToLower(title)
	for _, sev := range []string{"p0", "p1", "p2", "p3", "p4", "p5", "p6"} {
		if strings.Contains(lower, "[neo-"+sev+"]") {
			return sev
		}
	}
	return "p6"
}

// extractService extracts the service name from issue labels.
func extractService(labels []string) string {
	known := map[string]bool{
		// Service names are loaded from configuration
		"agent-neo": true, "infrastructure": true,
		"agent-neo": true,
		// Host validation loaded from configuration
		
		"infrastructure": true,
	}
	for _, l := range labels {
		if known[l] {
			return l
		}
	}
	return "infrastructure"
}

// tier2SkillSchema returns tool schemas for T2 skills.
func tier2SkillSchema(name string) map[string]interface{} {
	// Reuse investigator schemas for investigation skills
	switch name {
	case "profile-inspector":
		return map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"op":      map[string]interface{}{"type": "string", "description": "Operation: status, history, pipeline, stalled, soaking, live, lifecycle, branches, mutations, param-sensitivity, generation-perf, queue-status"},
				"profile": map[string]interface{}{"type": "string", "description": "Profile name (required for status/history/lifecycle)"},
			},
			"required": []string{"op"},
		}
	case "db-query":
		return map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"query": map[string]interface{}{"type": "string", "description": "SQL SELECT query (read-only)"},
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
				"service": map[string]interface{}{"type": "string", "description": "Service name (local services only)"},
				"op":      map[string]interface{}{"type": "string", "description": "Operation: status, logs, port-check"},
			},
			"required": []string{"service"},
		}
	case "prometheus-query":
		return map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"query": map[string]interface{}{"type": "string", "description": "PromQL query"},
				"type":  map[string]interface{}{"type": "string", "description": "instant or range"},
			},
			"required": []string{"query"},
		}
	case "ssh-exec":
		return map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"host":    map[string]interface{}{"type": "string", "description": "Target host: configured hosts (see neo.yaml)"},
				"op":      map[string]interface{}{"type": "string", "description": "Operation: uptime, memory, disk, swap, top-processes, service-status, service-is-active, service-logs, service-list, ports, mysql-status, mysql-replication, optimizer-pid"},
				"service": map[string]interface{}{"type": "string", "description": "Service name for service-status/service-logs"},
				"lines":   map[string]interface{}{"type": "string", "description": "Log lines (default 50)"},
			},
			"required": []string{"host", "op"},
		}
	case "code-search":
		return map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"query": map[string]interface{}{"type": "string", "description": "Search query (grep pattern)"},
				"path":  map[string]interface{}{"type": "string", "description": "Path to search in"},
				"op":    map[string]interface{}{"type": "string", "description": "Operation: grep, find"},
			},
			"required": []string{"query"},
		}
	case "file-ops":
		return map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"op":   map[string]interface{}{"type": "string", "description": "Operation: read, exists, list, checksum, size"},
				"path": map[string]interface{}{"type": "string", "description": "File or directory path"},
			},
			"required": []string{"op", "path"},
		}
	case "file-write":
		return map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"path":    map[string]interface{}{"type": "string", "description": "Absolute file path to write"},
				"content": map[string]interface{}{"type": "string", "description": "File content to write"},
			},
			"required": []string{"path", "content"},
		}
	case "go-tools":
		return map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"op":  map[string]interface{}{"type": "string", "description": "Operation: build, test, vet, fmt, mod-tidy"},
				"dir": map[string]interface{}{"type": "string", "description": "Directory to run in"},
			},
			"required": []string{"op"},
		}
	case "git-ops":
		return map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"op":      map[string]interface{}{"type": "string", "description": "Operation: log, diff, blame, branches, tags, show, status, diff-staged, checkout-branch, add, commit, push, checkout-master"},
				"dir":     map[string]interface{}{"type": "string", "description": "Directory to run in"},
				"branch":  map[string]interface{}{"type": "string", "description": "Branch name (for checkout-branch, push)"},
				"message": map[string]interface{}{"type": "string", "description": "Commit message (for commit)"},
				"ref":     map[string]interface{}{"type": "string", "description": "Git ref (for diff, show)"},
				"file":    map[string]interface{}{"type": "string", "description": "File path (for blame)"},
				"n":       map[string]interface{}{"type": "string", "description": "Number of entries (for log)"},
			},
			"required": []string{"op", "dir"},
		}
	case "pushgateway":
		return map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"op":     map[string]interface{}{"type": "string", "description": "Operation: push, delete, list"},
				"metric": map[string]interface{}{"type": "string", "description": "Metric name (must start with neo_, snake_case)"},
				"value":  map[string]interface{}{"type": "string", "description": "Metric value (number)"},
				"job":    map[string]interface{}{"type": "string", "description": "Pushgateway job grouping key"},
				"label_service":   map[string]interface{}{"type": "string", "description": "Service label (bounded: your services)"},
				"label_host":      map[string]interface{}{"type": "string", "description": "Host label (your hosts)"},
				"label_timeframe": map[string]interface{}{"type": "string", "description": "Timeframe label (bounded: 1m, 5m, 15m, 1h, 4h, daily, weekly)"},
				"label_severity":  map[string]interface{}{"type": "string", "description": "Severity label (bounded: info, warn, critical)"},
				"label_state":     map[string]interface{}{"type": "string", "description": "State label (bounded: seeding, optimizing, lhc, soaking, live)"},
			},
			"required": []string{"op"},
		}
	case "grafana-query":
		return map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"op":          map[string]interface{}{"type": "string", "description": "Operation: alerts, dashboards, list-alert-rules, create-alert-rule, health"},
				"folder":      map[string]interface{}{"type": "string", "description": "Folder for alert rules: your Grafana folders"},
				"group":       map[string]interface{}{"type": "string", "description": "Alert rule group name"},
				"title":       map[string]interface{}{"type": "string", "description": "Alert rule title (for create)"},
				"expr":        map[string]interface{}{"type": "string", "description": "PromQL expression (for create)"},
				"severity":    map[string]interface{}{"type": "string", "description": "Alert severity: warning or critical"},
				"service":     map[string]interface{}{"type": "string", "description": "Service label for the alert"},
				"summary":     map[string]interface{}{"type": "string", "description": "Alert summary annotation"},
				"description": map[string]interface{}{"type": "string", "description": "Alert description annotation"},
				"for":         map[string]interface{}{"type": "string", "description": "Evaluation duration before firing (default 5m)"},
			},
			"required": []string{"op"},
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
