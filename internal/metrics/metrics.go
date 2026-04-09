// Package metrics tracks neo-agent's own operational metrics.
// Pushes to Pushgateway (same pattern as services).
package metrics

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// Pusher sends neo-agent metrics to Pushgateway.
type Pusher struct {
	pushgatewayURL string
	hostname       string
	client         *http.Client

	mu           sync.Mutex
	llmCallCount map[string]int64 // provider → cumulative call count
	llmErrors    map[string]int64 // provider → cumulative error count
}

// New creates a metrics pusher.
func New(pushgatewayURL string) *Pusher {
	hostname, _ := os.Hostname()
	if hostname == "" {
		hostname = "unknown"
	}
	return &Pusher{
		pushgatewayURL: pushgatewayURL,
		hostname:       hostname,
		client:         &http.Client{Timeout: 5 * time.Second},
		llmCallCount:   make(map[string]int64),
		llmErrors:      make(map[string]int64),
	}
}

// PushSweep records sweep metrics.
func (p *Pusher) PushSweep(sweepType string, signals, incidents int, duration time.Duration) {
	if p.pushgatewayURL == "" {
		return
	}
	body := fmt.Sprintf(
		"# HELP neo_sweep_duration_seconds Duration of last sweep\n"+
			"# TYPE neo_sweep_duration_seconds gauge\n"+
			"neo_sweep_duration_seconds{type=%q} %.3f\n"+
			"# HELP neo_sweep_signals_total Signals collected in last sweep\n"+
			"# TYPE neo_sweep_signals_total gauge\n"+
			"neo_sweep_signals_total{type=%q} %d\n"+
			"# HELP neo_sweep_incidents_total Incidents found in last sweep\n"+
			"# TYPE neo_sweep_incidents_total gauge\n"+
			"neo_sweep_incidents_total{type=%q} %d\n",
		sweepType, duration.Seconds(),
		sweepType, signals,
		sweepType, incidents,
	)
	p.push(body)
}

// PushState records agent operational state.
func (p *Pusher) PushState(incidentsOpen int, sweepCount int64, paused bool) {
	if p.pushgatewayURL == "" {
		return
	}
	pausedVal := 0
	if paused {
		pausedVal = 1
	}
	body := fmt.Sprintf(
		"# HELP neo_incidents_open Currently open incidents\n"+
			"# TYPE neo_incidents_open gauge\n"+
			"neo_incidents_open %d\n"+
			"# HELP neo_sweep_count_total Total sweeps since startup\n"+
			"# TYPE neo_sweep_count_total counter\n"+
			"neo_sweep_count_total %d\n"+
			"# HELP neo_paused Whether agent is in observe-only mode\n"+
			"# TYPE neo_paused gauge\n"+
			"neo_paused %d\n",
		incidentsOpen, sweepCount, pausedVal,
	)
	p.push(body)
}

// LLMUsage holds token counts from an LLM call.
type LLMUsage struct {
	InputTokens         int
	CacheCreationTokens int
	CacheReadTokens     int
	OutputTokens        int
}

// PushLLMCall records an LLM API call.
// Cumulative counters (calls, errors) are tracked in-process and pushed as gauges
// to Pushgateway so they accumulate correctly across multiple pushes.
func (p *Pusher) PushLLMCall(provider string, usage LLMUsage, durationSec float64, errored bool) {
	if p.pushgatewayURL == "" {
		return
	}

	p.mu.Lock()
	p.llmCallCount[provider]++
	if errored {
		p.llmErrors[provider]++
	}
	calls := p.llmCallCount[provider]
	errors := p.llmErrors[provider]
	p.mu.Unlock()

	body := fmt.Sprintf(
		"# HELP neo_llm_calls_total Total LLM API calls since startup\n"+
			"# TYPE neo_llm_calls_total gauge\n"+
			"neo_llm_calls_total{provider=%q} %d\n"+
			"# HELP neo_llm_input_tokens Input tokens from last LLM call\n"+
			"# TYPE neo_llm_input_tokens gauge\n"+
			"neo_llm_input_tokens{provider=%q} %d\n"+
			"# HELP neo_llm_cache_creation_tokens Tokens written to cache this call\n"+
			"# TYPE neo_llm_cache_creation_tokens gauge\n"+
			"neo_llm_cache_creation_tokens{provider=%q} %d\n"+
			"# HELP neo_llm_cache_read_tokens Tokens read from cache this call\n"+
			"# TYPE neo_llm_cache_read_tokens gauge\n"+
			"neo_llm_cache_read_tokens{provider=%q} %d\n"+
			"# HELP neo_llm_output_tokens Output tokens from last LLM call\n"+
			"# TYPE neo_llm_output_tokens gauge\n"+
			"neo_llm_output_tokens{provider=%q} %d\n"+
			"# HELP neo_llm_duration_seconds Duration of last LLM call\n"+
			"# TYPE neo_llm_duration_seconds gauge\n"+
			"neo_llm_duration_seconds{provider=%q} %.3f\n"+
			"# HELP neo_llm_errors_total LLM calls that returned errors since startup\n"+
			"# TYPE neo_llm_errors_total gauge\n"+
			"neo_llm_errors_total{provider=%q} %d\n",
		provider, calls,
		provider, usage.InputTokens,
		provider, usage.CacheCreationTokens,
		provider, usage.CacheReadTokens,
		provider, usage.OutputTokens,
		provider, durationSec,
		provider, errors,
	)
	p.push(body)
}

func (p *Pusher) push(body string) {
	url := fmt.Sprintf("%s/metrics/job/neo-agent/instance/%s", strings.TrimRight(p.pushgatewayURL, "/"), p.hostname)
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "text/plain")
	resp, err := p.client.Do(req)
	if err != nil {
		return
	}
	resp.Body.Close()
}
