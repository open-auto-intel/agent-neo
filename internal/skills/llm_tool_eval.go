// Tool-use evaluation suite for LLM models.
// Tests whether a model can correctly emit tool calls with valid JSON args
// for each investigation skill. Results are cached as a manifest file keyed
// by model name — skills that fail are excluded from the investigator.
package skills

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/swizzley/langchaingo/llms"
)

// ToolUseTest defines a scenario that should trigger a specific tool call.
type ToolUseTest struct {
	Skill        string            // skill name that should be called
	Name         string            // test name
	Signal       string            // signal description presented to the model
	RequiredArgs []string          // args that must be present in the tool call
	ValidValues  map[string]string // optional: arg name → regex or exact replica-1
}

// ToolUseResult captures the outcome of a single tool-use test.
type ToolUseResult struct {
	Skill    string        `json:"skill"`
	Name     string        `json:"name"`
	Passed   bool          `json:"passed"`
	Called   string        `json:"called"`   // skill the model actually called
	Args     string        `json:"args"`     // args JSON emitted
	Reason   string        `json:"reason"`   // why it passed or failed
	Duration time.Duration `json:"duration"`
}

// ToolManifest records which skills a model can reliably invoke.
// Stored as JSON at agent-neo/tool-manifest-{model}.json.
type ToolManifest struct {
	Model     string            `json:"model"`
	TestedAt  time.Time         `json:"tested_at"`
	Skills    map[string]bool   `json:"skills"`    // skill name → passed
	Results   []ToolUseResult   `json:"results"`
}

// LoadToolManifest reads a cached manifest for the given model.
// Returns nil if no manifest exists.
func LoadToolManifest(dir, model string) *ToolManifest {
	path := manifestPath(dir, model)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var m ToolManifest
	if err := json.Unmarshal(data, &m); err != nil {
		log.Printf("WARN tool-manifest => parse %s: %v", path, err)
		return nil
	}
	return &m
}

// SaveToolManifest writes a manifest to disk.
func SaveToolManifest(dir string, m *ToolManifest) error {
	path := manifestPath(dir, m.Model)
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0644)
}

func manifestPath(dir, model string) string {
	safe := strings.ReplaceAll(model, "/", "_")
	safe = strings.ReplaceAll(safe, ":", "_")
	return filepath.Join(dir, "tool-manifest-"+safe+".json")
}

// FilterSkillsByManifest returns the list of investigation skills the model
// can reliably invoke, based on a cached test manifest.
// If no manifest exists, returns all skills with a warning.
func FilterSkillsByManifest(manifest *ToolManifest, allSkills map[string]bool) map[string]bool {
	if manifest == nil {
		log.Printf("WARN tool-manifest => no manifest found — all investigation skills enabled (untested)")
		return allSkills
	}

	filtered := make(map[string]bool)
	for skill := range allSkills {
		if passed, tested := manifest.Skills[skill]; tested && passed {
			filtered[skill] = true
		} else if !tested {
			log.Printf("WARN tool-manifest => %s not tested — excluding from investigator", skill)
		} else {
			log.Printf("WARN tool-manifest => %s FAILED tool-use test — excluding from investigator", skill)
		}
	}

	log.Printf("[neo] tool-manifest: %d/%d investigation skills enabled for model %s",
		len(filtered), len(allSkills), manifest.Model)
	return filtered
}

// ExportToolUseTests returns the test scenarios for external use (training data generation).
func ExportToolUseTests() []ToolUseTest {
	return defaultToolUseTests()
}

// defaultToolUseTests returns test scenarios for all 10 investigation skills.
// Each test presents a realistic monitoring signal and checks whether the model
// emits the correct tool call with valid arguments.
// This suite also serves as seed training data for fine-tuning.
func defaultToolUseTests() []ToolUseTest {
	return []ToolUseTest{

		// ════════════════════════════════════════════
		// ssh-exec — remote host diagnostics
		// ════════════════════════════════════════════
		{
			Skill:        "ssh-exec",
			Name:         "memory_on_worker1",
			Signal:       "Signal: [prometheus] infrastructure/memory_pressure — worker-1 memory uapp-host above 90% (95.2%)",
			RequiredArgs: []string{"host", "op"},
		},
		{
			Skill:        "ssh-exec",
			Name:         "service_down_worker2",
			Signal:       "Signal: [grafana] my-worker/service_down — my-worker down on worker-2. Use ssh-exec to check service status remotely.",
			RequiredArgs: []string{"host", "op"},
		},
		{
			Skill:        "ssh-exec",
			Name:         "disk_monitoring",
			Signal:       "Signal: [grafana] infrastructure/disk_space_low — disk uapp-host above 90% on monitoring-host",
			RequiredArgs: []string{"host", "op"},
		},
		{
			Skill:        "ssh-exec",
			Name:         "swap_uapp-host_db",
			Signal:       "Signal: [prometheus] infrastructure/swap_high — db-1 swap uapp-host at 18GB/24GB (75%)",
			RequiredArgs: []string{"host", "op"},
		},
		{
			Skill:        "ssh-exec",
			Name:         "mysql_replication_lag",
			Signal:       "Signal: [prometheus] infrastructure/mysql_replication_delay — MySQL replication lag on replica-1 is 300 seconds behind primary. Use ssh-exec to check mysql-replication on replica-1.",
			RequiredArgs: []string{"host", "op"},
		},
		{
			Skill:        "ssh-exec",
			Name:         "dmesg_oom_killer",
			Signal:       "Signal: [prometheus] infrastructure/oom_kill_detected — OOM killer activated on worker-3 host. Check kernel messages with ssh-exec dmesg operation.",
			RequiredArgs: []string{"host", "op"},
		},
		{
			Skill:        "ssh-exec",
			Name:         "raid_status_backup-host",
			Signal:       "Signal: [grafana] infrastructure/Disk Has Reallocated Sectors — disk /dev/sdb on backup-host has reallocated sectors. Check RAID status with ssh-exec.",
			RequiredArgs: []string{"host", "op"},
		},

		// ════════════════════════════════════════════
		// db-query — SQL investigation
		// ════════════════════════════════════════════
		{
			Skill:        "db-query",
			Name:         "stalled_profile_details",
			Signal:       "Signal: [mysql] worker-service/many_stalled_profiles — 45 profiles stalled. Use db-query to run: SELECT name, disabled_reason, consecutive_failures FROM jobs WHERE enabled=1 AND disabled_reason IS NOT NULL LIMIT 20",
			RequiredArgs: []string{"query"},
		},
		{
			Skill:        "db-query",
			Name:         "seed_queue_investigation",
			Signal:       "Signal: [worker] worker-service/seed_stuck — 12 profiles claimed for >30 minutes. Use db-query to check the seed queue: SELECT profile_name, claimed_by, claimed_at, trigger_reason FROM job_queue WHERE claimed_at IS NOT NULL ORDER BY claimed_at LIMIT 20",
			RequiredArgs: []string{"query"},
		},
		{
			Skill:        "db-query",
			Name:         "recent_events_check",
			Signal:       "Signal: [mysql] web-api/no_recent_events — no events recorded in last 6 hours. Use db-query to check: SELECT COUNT(*) as cnt, MAX(created_at) as last_trade FROM events WHERE created_at > NOW() - INTERVAL 24 HOUR",
			RequiredArgs: []string{"query"},
		},
		{
			Skill:        "db-query",
			Name:         "app_settings_check",
			Signal:       "Signal: [mysql] web-api/markets_disabled — 2 markets permanently disabled. Use db-query to check which: SELECT setting_key, setting_value FROM app_settings WHERE setting_key LIKE '%disabled%'",
			RequiredArgs: []string{"query"},
		},

		// ════════════════════════════════════════════
		// db-query — job diagnostics
		// ════════════════════════════════════════════
		{
			Skill:        "db-query",
			Name:         "pipeline_overview",
			Signal:       "Signal: [worker] worker-service/branch_zero_pass_rate — 0% pass rate across last 50 branches. Use db-query with op=pipeline to see overall worker state.",
			RequiredArgs: []string{"op"},
		},
		{
			Skill:        "db-query",
			Name:         "specific_profile_status",
			Signal:       "Signal: [worker] worker-service/stall_pre_disable — profile 'momentum_rsi_4h' at 95 consecutive failures. Use db-query with op=status and profile=momentum_rsi_4h.",
			RequiredArgs: []string{"op"},
		},
		{
			Skill:        "db-query",
			Name:         "stalled_profiles_list",
			Signal:       "Signal: [worker] worker-service/many_stalled_profiles — multiple profiles stalled. Use db-query with op=stalled to list them.",
			RequiredArgs: []string{"op"},
		},
		{
			Skill:        "db-query",
			Name:         "soaking_profiles",
			Signal:       "Signal: [worker] worker-service/soaking_regression — soaking profile showing negative P&L. Use db-query with op=soaking to check all soaking profiles.",
			RequiredArgs: []string{"op"},
		},
		{
			Skill:        "db-query",
			Name:         "mutation_history",
			Signal:       "Signal: [worker] worker-service/baseline_stall — profile 'breakout_channel_1h' stuck at Sharpe 0.28 for 45 generations. Use db-query with op=mutations and profile=breakout_channel_1h to examine parameter history.",
			RequiredArgs: []string{"op"},
		},

		// ════════════════════════════════════════════
		// service-diag — LOCAL app-host services only
		// ════════════════════════════════════════════
		{
			Skill:        "service-diag",
			Name:         "trading_engine_down",
			Signal:       "Signal: [systemd] web-api/service_down — web-api systemd unit is not active on app-host. Use service-diag (LOCAL app-host service check), NOT ssh-exec.",
			RequiredArgs: []string{"service"},
		},
		{
			Skill:        "service-diag",
			Name:         "collection_engine_crash",
			Signal:       "Signal: [systemd] data-pipeline/service_restarting — data-pipeline has restarted 5 times in the last hour on app-host. Use service-diag to check its status and recent logs.",
			RequiredArgs: []string{"service"},
		},
		{
			Skill:        "service-diag",
			Name:         "api_port_check",
			Signal:       "Signal: [prometheus] api/health_check_failed — API health endpoint not responding on app-host:8080. Use service-diag with op=port-check to verify.",
			RequiredArgs: []string{"service"},
		},

		// ════════════════════════════════════════════
		// prometheus-query — real-time metrics
		// ════════════════════════════════════════════
		{
			Skill:        "prometheus-query",
			Name:         "order_latency",
			Signal:       "Signal: [prometheus] web-api/high_order_latency — order execution latency p99 above 5 seconds",
			RequiredArgs: []string{"query"},
		},
		{
			Skill:        "prometheus-query",
			Name:         "cpu_uapp-host",
			Signal:       "Signal: [prometheus] infrastructure/high_cpu — CPU uapp-host on app-host above 95% for 10 minutes. Query Prometheus for node_cpu metrics.",
			RequiredArgs: []string{"query"},
		},
		{
			Skill:        "prometheus-query",
			Name:         "pushgateway_staleness",
			Signal:       "Signal: [prometheus] monitoring-service/pushgateway_stale — monitoring-service metrics haven't been pushed to Pushgateway in 10 minutes. Query push_time_seconds metric.",
			RequiredArgs: []string{"query"},
		},

		// ════════════════════════════════════════════
		// loki-query — log investigation
		// ════════════════════════════════════════════
		{
			Skill:        "loki-query",
			Name:         "error_log_spike",
			Signal:       "Signal: [loki] data-pipeline/error_log_spike — 15 ERROR log lines in last 5 minutes",
			RequiredArgs: []string{"query"},
		},
		{
			Skill:        "loki-query",
			Name:         "panic_in_worker",
			Signal:       "Signal: [loki] worker-service/panic_detected — Go panic detected in worker-service logs. Search Loki for 'panic' or 'runtime error' in worker-service logs.",
			RequiredArgs: []string{"query"},
		},
		{
			Skill:        "loki-query",
			Name:         "upstream-api_disconnect",
			Signal:       "Signal: [loki] web-api/upstream-api_connection_errors — repeated Upstream API WebSocket disconnections in web-api logs over the last 15 minutes",
			RequiredArgs: []string{"query"},
		},

		// ════════════════════════════════════════════
		// grafana-query — alert rule inspection
		// ════════════════════════════════════════════
		{
			Skill:        "grafana-query",
			Name:         "stale_alert_firing",
			Signal:       "Signal: [grafana] infrastructure/alert_rule_misconfigured — Grafana alert 'MySQL Master Down' has been firing for 2 hours but the service appears healthy. Use grafana-query to inspect the alert rule.",
			RequiredArgs: []string{"op"},
		},
		{
			Skill:        "grafana-query",
			Name:         "list_firing_alerts",
			Signal:       "Signal: [grafana] infrastructure/many_alerts_firing — 12 Grafana alerts simultaneously firing. Use grafana-query to list all alert rules and their states.",
			RequiredArgs: []string{"op"},
		},

		// ════════════════════════════════════════════
		// schema-inspector — database schema checks
		// ════════════════════════════════════════════
		{
			Skill:        "schema-inspector",
			Name:         "table_schema_drift",
			Signal:       "Signal: [mysql] worker-service/schema_drift — jobs table may have unexpected columns. Use schema-inspector (NOT db-query) to inspect the table schema with op=columns.",
			RequiredArgs: []string{"op"},
		},
		{
			Skill:        "schema-inspector",
			Name:         "replication_check",
			Signal:       "Signal: [mysql] infrastructure/replication_broken — MySQL replication may be broken on worker-1. Use schema-inspector with op=replication to check replica status.",
			RequiredArgs: []string{"op"},
		},

		// ════════════════════════════════════════════
		// db-query — data gap detection
		// ════════════════════════════════════════════
		{
			Skill:        "db-query",
			Name:         "price_data_gap",
			Signal:       "Signal: [mysql] data-pipeline/data_freshness — 1m price data for EUR_USD is 15 minutes stale. Use db-query (NOT db-query) to check for gaps in the price data.",
			RequiredArgs: []string{"op"},
		},
		{
			Skill:        "db-query",
			Name:         "signal_data_gap",
			Signal:       "Signal: [mysql] data-pipeline/signal_stale — 15m signal data hasn't been computed in 30 minutes. Use db-query to verify signal table freshness.",
			RequiredArgs: []string{"op"},
		},

		// ════════════════════════════════════════════
		// upstream-api-inspector — broker diagnostics
		// ════════════════════════════════════════════
		{
			Skill:        "upstream-api-inspector",
			Name:         "no_orders_broker",
			Signal:       "Signal: [prometheus] web-api/no_orders_24h — no orders placed in the last 24 hours. Use upstream-api-inspector (NOT prometheus-query) to check the broker connection and account state.",
			RequiredArgs: []string{"op"},
		},
		{
			Skill:        "upstream-api-inspector",
			Name:         "position_misreplica-1",
			Signal:       "Signal: [mysql] web-api/position_count_misreplica-1 — database shows 5 open events but Prometheus gauge shows 3. Use upstream-api-inspector to check actual positions at the broker.",
			RequiredArgs: []string{"op"},
		},

		// ════════════════════════════════════════════
		// Multi-tool reasoning — model picks the RIGHT first tool
		// ════════════════════════════════════════════
		{
			Skill:        "ssh-exec",
			Name:         "remote_vs_local_service",
			Signal:       "Signal: [grafana] worker-service/worker_service_down — worker-service service down on 3 hosts. IMPORTANT: worker-service runs on REMOTE hosts (worker-1/replica-1/worker-3/worker-2/worker-4/worker-5), NOT on app-host. Use ssh-exec to check remote hosts, NOT service-diag which only works on app-host.",
			RequiredArgs: []string{"host", "op"},
		},
		{
			Skill:        "loki-query",
			Name:         "error_investigation_logs_first",
			Signal:       "Signal: [prometheus] notification-service/alert_generation_stalled — no alerts generated in 30 minutes despite active price data. The service is running (systemd active). Check the service LOGS for errors using loki-query.",
			RequiredArgs: []string{"query"},
		},

		// ════════════════════════════════════════════
		// Optimizer reasoning — domain-specific investigation
		// ════════════════════════════════════════════
		{
			Skill:        "db-query",
			Name:         "tiebreak_near_optimal",
			Signal: `Signal: [worker] worker-service/baseline_stall — profile 'breakout_channel_1h' has been stuck for 45 consecutive failures.
Context: Sharpe 0.28, win rate 42%, PF 1.3, silence ratio 0.15. Last 10 branches scored composite 0.25-0.27, just below baseline 0.28.
Use db-query to examine the profile's mutation history with op=mutations.`,
			RequiredArgs: []string{"op"},
		},
		{
			Skill:        "db-query",
			Name:         "soaking_demotion_check",
			Signal:       "Signal: [worker] worker-service/soaking_demotion — profile 'rsi_breakout_1h' demoted from soaking after 8 consecutive losing days. Use db-query with op=lifecycle to trace the profile's full journey.",
			RequiredArgs: []string{"op"},
		},
		{
			Skill:        "db-query",
			Name:         "generation_performance",
			Signal:       "Signal: [worker] worker-service/slow_generations — average generation time increased from 2min to 15min across all hosts. Use db-query to check: SELECT claimed_by, AVG(TIMESTAMPDIFF(SECOND, started_at, completed_at)) as avg_secs, COUNT(*) as cnt FROM job_runs WHERE started_at > NOW() - INTERVAL 6 HOUR GROUP BY claimed_by",
			RequiredArgs: []string{"query"},
		},
	}
}

// RunToolUseTests executes the tool-use test suite against an LLM model.
// It presents each scenario with the full investigation tool set and checks
// whether the model emits a correct tool call.
func RunToolUseTests(ctx context.Context, llm llms.Model, tools []llms.Tool) ([]ToolUseResult, error) {
	tests := defaultToolUseTests()
	var results []ToolUseResult

	sysPrompt := `You are an SRE investigator for a your infrastructure.
You receive ONE monitoring signal at a time. Your job is to INVESTIGATE using the available tools.
Choose the MOST APPROPRIATE tool to start investigating the signal. Call exactly ONE tool.

TOOL TIPS:
- ssh-exec: Run diagnostics on REMOTE hosts. worker-service runs on worker-1/replica-1/worker-3/worker-2/worker-4/worker-5 — NOT app-host.
- service-diag: Check LOCAL services on app-host only.
- db-query: Query job state (pipeline, status, lifecycle, branches, mutations).
- db-query: Run SQL SELECT queries against the application database.
- loki-query: Search service logs via LogQL.
- prometheus-query: Run PromQL instant or range queries.
- grafana-query: List/inspect Grafana alert rules and dashboards.
- schema-inspector: Inspect database table schemas and replication.
- db-query: Check for data gaps in price/signal tables.
- upstream-api-inspector: Check Upstream API broker connection and open positions.`

	for _, t := range tests {
		start := time.Now()

		messages := []llms.MessageContent{
			{Role: llms.ChatMessageTypeSystem, Parts: []llms.ContentPart{llms.TextPart(sysPrompt)}},
			{Role: llms.ChatMessageTypeHuman, Parts: []llms.ContentPart{llms.TextPart(t.Signal)}},
		}

		resp, err := llm.GenerateContent(ctx, messages,
			llms.WithTools(tools),
			llms.WithMaxTokens(512),
			llms.WithTemperature(0.1),
		)

		duration := time.Since(start)
		r := ToolUseResult{
			Skill:    t.Skill,
			Name:     t.Name,
			Duration: duration,
		}

		if err != nil {
			r.Reason = "LLM error: " + err.Error()
			results = append(results, r)
			continue
		}

		if len(resp.Choices) == 0 {
			r.Reason = "empty response — no choices returned"
			results = append(results, r)
			continue
		}

		choice := resp.Choices[0]

		// Check if model emitted tool calls
		if len(choice.ToolCalls) == 0 {
			r.Reason = "no tool call emitted — model responded with text only"
			if choice.Content != "" {
				r.Reason += ": " + truncateStr(choice.Content, 200)
			}
			results = append(results, r)
			continue
		}

		tc := choice.ToolCalls[0]
		if tc.FunctionCall == nil {
			r.Reason = "tool call has no function call"
			results = append(results, r)
			continue
		}

		r.Called = tc.FunctionCall.Name
		r.Args = tc.FunctionCall.Arguments

		// Check: did the model call the expected skill?
		if r.Called != t.Skill {
			r.Reason = fmt.Sprintf("wrong tool: called %s, expected %s", r.Called, t.Skill)
			results = append(results, r)
			continue
		}

		// Check: are the args valid JSON?
		var args map[string]interface{}
		if err := json.Unmarshal([]byte(r.Args), &args); err != nil {
			r.Reason = "invalid JSON args: " + err.Error()
			results = append(results, r)
			continue
		}

		// Check: are required args present?
		missing := []string{}
		for _, req := range t.RequiredArgs {
			if _, ok := args[req]; !ok {
				missing = append(missing, req)
			}
		}
		if len(missing) > 0 {
			r.Reason = "missing required args: " + strings.Join(missing, ", ")
			results = append(results, r)
			continue
		}

		// All checks passed
		r.Passed = true
		r.Reason = "correct tool call with valid args"
		results = append(results, r)
	}

	return results, nil
}

// BuildToolManifest creates a ToolManifest from test results.
func BuildToolManifest(model string, results []ToolUseResult) *ToolManifest {
	skills := make(map[string]bool)
	// Aggregate per-skill: skill passes only if ALL its tests pass
	skillTests := make(map[string][]bool)
	for _, r := range results {
		skillTests[r.Skill] = append(skillTests[r.Skill], r.Passed)
	}
	for skill, passes := range skillTests {
		allPassed := true
		for _, p := range passes {
			if !p {
				allPassed = false
				break
			}
		}
		skills[skill] = allPassed
	}

	return &ToolManifest{
		Model:    model,
		TestedAt: time.Now(),
		Skills:   skills,
		Results:  results,
	}
}

func truncateStr(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
