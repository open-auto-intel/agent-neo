// Package claude implements diagnosis using Claude Code CLI via ai-lib.
package claude

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/swizzley/langchaingo/llms"
	"github.com/swizzley/langchaingo/llms/claudecode"

	"github.com/open-auto-intel/agent-neo/internal/diagnosis"
	neometrics "github.com/open-auto-intel/agent-neo/internal/metrics"
	"github.com/open-auto-intel/agent-neo/internal/observer"
)

// Diagnoser uses Claude Code to reason about signals and produce incidents.
type Diagnoser struct {
	llm     llms.Model
	metrics *neometrics.Pusher
}

// New creates a Claude-based diagnoser.
func New(claudePath, model string, metrics *neometrics.Pusher) (*Diagnoser, error) {
	opts := []claudecode.Option{
		claudecode.WithModel(model),
	}
	if claudePath != "" {
		opts = append(opts, claudecode.WithClaudePath(claudePath))
	}

	llm, err := claudecode.New(opts...)
	if err != nil {
		return nil, fmt.Errorf("claude diagnoser: %w", err)
	}

	return &Diagnoser{llm: llm, metrics: metrics}, nil
}

// Diagnose sends signals to Claude for correlation and root cause analysis.
func (d *Diagnoser) Diagnose(ctx context.Context, signals []observer.Signal) ([]diagnosis.Incident, error) {
	if len(signals) == 0 {
		return nil, nil
	}

	prompt := buildDiagnosisPrompt(signals)

	messages := []llms.MessageContent{
		{
			Role:  llms.ChatMessageTypeSystem,
			Parts: []llms.ContentPart{llms.TextPart(systemPrompt)},
		},
		{
			Role:  llms.ChatMessageTypeHuman,
			Parts: []llms.ContentPart{llms.TextPart(prompt)},
		},
	}

	start := time.Now()
	resp, err := d.llm.GenerateContent(ctx, messages, llms.WithMaxTokens(2048))
	duration := time.Since(start).Seconds()

	if err != nil {
		if d.metrics != nil {
			d.metrics.PushLLMCall("claude-code", neometrics.LLMUsage{}, duration, true)
		}
		return nil, fmt.Errorf("claude diagnose: %w", err)
	}

	if len(resp.Choices) == 0 {
		if d.metrics != nil {
			d.metrics.PushLLMCall("claude-code", neometrics.LLMUsage{}, duration, true)
		}
		return nil, fmt.Errorf("claude diagnose: empty response")
	}

	// Extract token usage from GenerationInfo
	var usage neometrics.LLMUsage
	if info := resp.Choices[0].GenerationInfo; info != nil {
		if v, ok := info["InputTokens"].(int); ok {
			usage.InputTokens = v
		}
		if v, ok := info["CacheCreationInputTokens"].(int); ok {
			usage.CacheCreationTokens = v
		}
		if v, ok := info["CacheReadInputTokens"].(int); ok {
			usage.CacheReadTokens = v
		}
		if v, ok := info["OutputTokens"].(int); ok {
			usage.OutputTokens = v
		}
	}
	if d.metrics != nil {
		d.metrics.PushLLMCall("claude-code", usage, duration, false)
	}

	return parseDiagnosisResponse(resp.Choices[0].Content, signals)
}

const systemPrompt = `You are an SRE agent diagnosing issues in your infrastructure.
You receive signals from monitoring systems (Prometheus metrics, Loki logs, MySQL queries, systemd status).
Correlate related signals into incidents. For each incident, provide:

Respond with a JSON array of incidents:
[{
  "service": "service-name",
  "category": "data_pipeline|trading|optimizer|infrastructure",
  "severity": "P0|P1|P2|P3|P4|P5|P6",
  "root_cause": "one-line root cause",
  "confidence": 0.0-1.0,
  "remediation": "proposed fix",
  "safety_gate": "autonomous|human-approval-required",
  "novel": true/false
}]

Severity guide:
- P0: critical — service down, data loss risk
- P1: data pipeline break (stale prices/signals, service down)
- P2: service crash / health check failure
- P3: alert firing (quality regression, disk health)
- P4: scheduled diagnostic finding
- P5: optimization quality issue
- P6: housekeeping

Safety rules:
- Changes to critical services = human-approval-required
- Service restarts for non-trading services = autonomous
- Trading-engine restart with open positions = human-approval-required
- Novel incidents with confidence < 0.7 = human-approval-required
- scoring_settings changes = human-approval-required

Respond ONLY with the JSON array. No explanation.`

func buildDiagnosisPrompt(signals []observer.Signal) string {
	var b strings.Builder
	b.WriteString("Current signals:\n\n")
	for _, s := range signals {
		b.WriteString(fmt.Sprintf("[%s] %s/%s: %s (value=%.2f, severity=%s)\n",
			s.Source, s.Service, s.Name, s.Message, s.Value, s.Severity))
		if len(s.Labels) > 0 {
			b.WriteString("  labels: ")
			for k, v := range s.Labels {
				b.WriteString(fmt.Sprintf("%s=%s ", k, v))
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}

type llmIncident struct {
	Service     string  `json:"service"`
	Category    string  `json:"category"`
	Severity    string  `json:"severity"`
	RootCause   string  `json:"root_cause"`
	Confidence  float64 `json:"confidence"`
	Remediation string  `json:"remediation"`
	SafetyGate  string  `json:"safety_gate"`
	Novel       bool    `json:"novel"`
}

func parseDiagnosisResponse(raw string, signals []observer.Signal) ([]diagnosis.Incident, error) {
	// Strip markdown fences if present
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "```") {
		lines := strings.Split(raw, "\n")
		if len(lines) > 2 {
			raw = strings.Join(lines[1:len(lines)-1], "\n")
		}
	}

	var parsed []llmIncident
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return nil, fmt.Errorf("parse diagnosis: %w\nraw: %s", err, raw)
	}

	var incidents []diagnosis.Incident
	for _, p := range parsed {
		inc := diagnosis.Incident{
			Service:     p.Service,
			Category:    p.Category,
			Severity:    diagnosis.Priority(p.Severity),
			RootCause:   p.RootCause,
			Confidence:  p.Confidence,
			Remediation: p.Remediation,
			SafetyGate:  diagnosis.SafetyGate(p.SafetyGate),
			Novel:       p.Novel,
			Signals:     signals,
		}
		incidents = append(incidents, inc)
	}

	return incidents, nil
}
