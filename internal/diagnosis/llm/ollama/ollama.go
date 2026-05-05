// Package ollama implements diagnosis using a local Ollama model.
// Fallback provider when Claude Code is unavailable or for cost savings.
package ollama

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/swizzley/langchaingo/llms"
	"github.com/swizzley/langchaingo/llms/ollama"

	"github.com/open-auto-intel/agent-neo/internal/diagnosis"
	"github.com/open-auto-intel/agent-neo/internal/observer"
)

// Diagnoser uses Ollama for signal diagnosis.
type Diagnoser struct {
	llm llms.Model
}

// New creates an Ollama diagnoser.
func New(serverURL, model string) (*Diagnoser, error) {
	llm, err := ollama.New(
		ollama.WithServerURL(serverURL),
		ollama.WithModel(model),
	)
	if err != nil {
		return nil, fmt.Errorf("ollama diagnoser: %w", err)
	}
	return &Diagnoser{llm: llm}, nil
}

// Diagnose sends signals to Ollama for correlation and root cause analysis.
func (d *Diagnoser) Diagnose(ctx context.Context, signals []observer.Signal) ([]diagnosis.Incident, error) {
	if len(signals) == 0 {
		return nil, nil
	}

	prompt := buildPrompt(signals)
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

	resp, err := d.llm.GenerateContent(ctx, messages, llms.WithMaxTokens(2048))
	if err != nil {
		return nil, fmt.Errorf("ollama diagnose: %w", err)
	}

	if len(resp.Choices) == 0 {
		return nil, fmt.Errorf("ollama diagnose: empty response")
	}

	return parseResponse(resp.Choices[0].Content, signals)
}

const systemPrompt = `You are an SRE agent. Correlate signals into incidents. Respond with ONLY a JSON array:
[{"service":"name","category":"data_pipeline|trading|optimizer|infrastructure","severity":"P0-P6","root_cause":"one line","confidence":0.0-1.0,"remediation":"fix","safety_gate":"autonomous|human-approval-required","novel":true/false}]
Safety: Critical service changes = human-approval-required.`

func buildPrompt(signals []observer.Signal) string {
	var b strings.Builder
	b.WriteString("Signals:\n")
	for _, s := range signals {
		b.WriteString(fmt.Sprintf("[%s] %s/%s: %s (value=%.2f, severity=%s)\n",
			s.Source, s.Service, s.Name, s.Message, s.Value, s.Severity))
	}
	return b.String()
}

func parseResponse(raw string, signals []observer.Signal) ([]diagnosis.Incident, error) {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "```") {
		lines := strings.Split(raw, "\n")
		if len(lines) > 2 {
			raw = strings.Join(lines[1:len(lines)-1], "\n")
		}
	}

	var parsed []struct {
		Service     string  `json:"service"`
		Category    string  `json:"category"`
		Severity    string  `json:"severity"`
		RootCause   string  `json:"root_cause"`
		Confidence  float64 `json:"confidence"`
		Remediation string  `json:"remediation"`
		SafetyGate  string  `json:"safety_gate"`
		Novel       bool    `json:"novel"`
	}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return nil, fmt.Errorf("parse ollama diagnosis: %w", err)
	}

	var incidents []diagnosis.Incident
	for _, p := range parsed {
		incidents = append(incidents, diagnosis.Incident{
			Service:     p.Service,
			Category:    p.Category,
			Severity:    diagnosis.Priority(p.Severity),
			RootCause:   p.RootCause,
			Confidence:  p.Confidence,
			Remediation: p.Remediation,
			SafetyGate:  diagnosis.SafetyGate(p.SafetyGate),
			Novel:       p.Novel,
			Signals:     signals,
		})
	}
	return incidents, nil
}
