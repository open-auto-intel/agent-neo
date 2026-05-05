// Package diagnosis provides a two-stage diagnosis pipeline:
// Stage 1: qwen3.5 pre-screen (fast, free, local) — "is this worth investigating?"
// Stage 2: Full diagnosis (same or different model) — only if stage 1 says yes
//
// Both stages receive RAG context from the neo_knowledge Qdrant collection.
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
)

// TwoStageDiagnoser uses a cheap local model for pre-screening
// and a (possibly different) model for full diagnosis.
type TwoStageDiagnoser struct {
	prescreen    llms.Model // fast local model (pre-screen)
	full         llms.Model // full diagnosis model (ollama or claude)
	fullProvider string     // metrics label: "ollama-full" or "claude-code"
	ragQuery     func(ctx context.Context, text string, limit int) (string, error)
	metrics      *neometrics.Pusher
}

// NewTwoStage creates a two-stage diagnoser.
// prescreen: local model for quick filtering (nil = skip pre-screen, always use full)
// full: model for accurate diagnosis
// fullProvider: metrics label for the full-stage provider (e.g. "ollama-full", "claude-code")
// ragQuery: function that retrieves relevant knowledge base chunks
func NewTwoStage(prescreen, full llms.Model, fullProvider string, metrics *neometrics.Pusher, ragQuery func(ctx context.Context, text string, limit int) (string, error)) *TwoStageDiagnoser {
	return &TwoStageDiagnoser{
		prescreen:    prescreen,
		full:         full,
		fullProvider: fullProvider,
		ragQuery:     ragQuery,
		metrics:      metrics,
	}
}

// Diagnose runs the two-stage pipeline.
// Stage 1: pre-screen (only for non-critical signals) decides if anything needs investigation.
// Stage 2: per-signal-group diagnosis — one LLM call per distinct signal type.
func (d *TwoStageDiagnoser) Diagnose(ctx context.Context, signals []observer.Signal) ([]Incident, error) {
	if len(signals) == 0 {
		return nil, nil
	}

	// Count actionable signals (not known conditions, not info)
	var actionable int
	hasCritical := false
	for _, s := range signals {
		if s.Labels["known_condition"] != "" || s.Severity == observer.SeverityInfo {
			continue
		}
		actionable++
		if s.Severity == observer.SeverityCritical {
			hasCritical = true
		}
	}

	if actionable == 0 {
		log.Printf("[neo] pre-screen: %d signals, 0 actionable (all known/info)", len(signals))
		return nil, nil
	}

	// Stage 1: Pre-screen (skip if any critical signals present)
	if hasCritical {
		log.Printf("[neo] pre-screen: bypassed — %d actionable signals include critical severity", actionable)
	} else if d.prescreen != nil {
		prescreenText := truncateForPrescreen(signals)
		ragCtx := ""
		if d.ragQuery != nil {
			ragCtx, _ = d.ragQuery(ctx, prescreenText, 7)
		}
		interesting, reason, err := d.preScreen(ctx, prescreenText, ragCtx)
		if err != nil {
			log.Printf("WARN twostage => prescreen error: %v (falling through to full diagnosis)", err)
		} else if !interesting {
			log.Printf("[neo] pre-screen: %d signals — skipped: %s", len(signals), reason)
			return nil, nil
		} else {
			log.Printf("[neo] pre-screen: %d signals — escalating to full diagnosis", len(signals))
		}
	}

	// Get RAG context for diagnosis (shared across all groups)
	var ragContext string
	if d.ragQuery != nil {
		diagText := truncateForDiagnosis(signals)
		ragCtx, err := d.ragQuery(ctx, diagText, 12)
		if err != nil {
			log.Printf("WARN twostage => RAG query: %v", err)
		} else {
			ragContext = ragCtx
		}
	}

	// Stage 2: Per-signal-group diagnosis
	return d.fullDiagnosis(ctx, "", ragContext, signals)
}

// preScreen asks the local model: "are any of these signals real problems?"
func (d *TwoStageDiagnoser) preScreen(ctx context.Context, signalText, ragContext string) (bool, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	var contextSection string
	if ragContext != "" {
		contextSection = fmt.Sprintf("=== Architecture Context (from knowledge base) ===\n%s\n\n", ragContext)
	}

	prompt := fmt.Sprintf(`You are a pre-screening filter for an SRE alert system.

%sGiven these monitoring signals, answer on ONE line:
- "YES" if any signal indicates a real problem that needs investigation
- "NO: <brief reason>" if all signals are normal, expected, or transient noise

Rules:
1. ANY signal with severity=critical ALWAYS requires "YES" — critical means something is broken or at risk.
2. Services being down, OOM kills, memory >95%%, stuck seeds, 0%% pass rates — these are ALWAYS real problems.
3. Only filter out TRUE noise: info-level signals, transient metric blips.
4. When in doubt, answer YES. False negatives are worse than false positives.

Signals:
%s

Answer on one line (YES or NO: reason):`, contextSection, signalText)

	messages := []llms.MessageContent{
		{Role: llms.ChatMessageTypeHuman, Parts: []llms.ContentPart{llms.TextPart(prompt)}},
	}

	start := time.Now()
	// Disable thinking mode — qwen3.5 thinks by default, wasting all tokens on <think> tags
	// and never producing the YES/NO answer. With thinking off: 0.2s, with thinking on: timeout.
	noThink := &llms.ThinkingConfig{Mode: llms.ThinkingModeNone}
	resp, err := d.prescreen.GenerateContent(ctx, messages,
		llms.WithMaxTokens(50),
		llms.WithTemperature(0.1),
		llms.WithMetadata(map[string]interface{}{"thinking_config": noThink}),
	)
	duration := time.Since(start).Seconds()
	if err != nil {
		d.pushLLMMetrics("ollama-prescreen", neometrics.LLMUsage{}, duration, true)
		return true, "", err // fail open — if pre-screen errors, pass through to full diagnosis
	}
	d.pushLLMMetrics("ollama-prescreen", neometrics.LLMUsage{}, duration, false)

	if len(resp.Choices) == 0 {
		return true, "", nil
	}

	answer := strings.TrimSpace(resp.Choices[0].Content)
	// Strip thinking tags if present (qwen3.5 sometimes wraps in <think>)
	if idx := strings.Index(answer, "</think>"); idx >= 0 {
		answer = strings.TrimSpace(answer[idx+8:])
	}

	log.Printf("[neo] pre-screen raw answer: %q", answer)

	upper := strings.ToUpper(answer)
	if strings.HasPrefix(upper, "YES") {
		return true, answer, nil
	}
	return false, answer, nil
}

// fullDiagnosis runs one LLM call per signal group (grouped by Name).
// Each group gets its own focused diagnosis — no cross-signal correlation.
func (d *TwoStageDiagnoser) fullDiagnosis(ctx context.Context, signalText, ragContext string, signals []observer.Signal) ([]Incident, error) {
	// Group actionable signals by Name (skip known conditions and info)
	groups := make(map[string][]observer.Signal)
	for _, s := range signals {
		if s.Labels["known_condition"] != "" {
			continue
		}
		if s.Severity == observer.SeverityInfo {
			continue
		}
		groups[s.Name] = append(groups[s.Name], s)
	}

	if len(groups) == 0 {
		log.Printf("[neo] full diagnosis: 0 actionable signal groups (all known/info)")
		return nil, nil
	}

	log.Printf("[neo] full diagnosis: %d signal groups to diagnose", len(groups))

	var allIncidents []Incident
	for name, groupSignals := range groups {
		inc, err := d.diagnoseSignalGroup(ctx, name, groupSignals, ragContext)
		if err != nil {
			log.Printf("WARN twostage => diagnose group %s: %v", name, err)
			continue
		}
		if inc != nil {
			allIncidents = append(allIncidents, *inc)
		}
	}

	return allIncidents, nil
}

const signalDiagSystemPrompt = `You are an SRE agent diagnosing a specific monitoring signal from a infrastructure.
You receive one signal group (possibly multiple instances of the same signal) plus architecture context.

Decide: is this a real problem that needs a GitLab issue, or is it expected/known?

RULES:
1. Check the Architecture Context — if this matches a documented expected condition, return [].
2. If it IS a real problem, return a JSON array with exactly ONE incident.
3. Be specific — name the affected hosts, profiles, or services in the root_cause.

Respond with a JSON array: either [] (no issue) or [{single incident}]:
[{
  "service": "service-name",
  "category": "data_pipeline|trading|optimizer|infrastructure",
  "severity": "P0|P1|P2|P3|P4|P5|P6",
  "root_cause": "specific one-line root cause",
  "confidence": 0.0-1.0,
  "remediation": "proposed fix",
  "safety_gate": "autonomous|human-approval-required",
  "novel": true/false
}]

Severity: P0=live trading safety, P1=data pipeline break, P2=service crash, P3=alert firing, P4=diagnostic finding, P5=quality issue, P6=housekeeping.
Safety: Critical service changes = human-approval-required.

Respond ONLY with the JSON array.`

// diagnoseSignalGroup runs one LLM call for a group of signals with the same Name.
func (d *TwoStageDiagnoser) diagnoseSignalGroup(ctx context.Context, name string, signals []observer.Signal, ragContext string) (*Incident, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	// Format this group's signals
	var signalLines strings.Builder
	for _, s := range signals {
		signalLines.WriteString(fmt.Sprintf("[%s] %s/%s: %s (value=%.2f, severity=%s)\n",
			s.Source, s.Service, s.Name, s.Message, s.Value, s.Severity))
	}
	if len(signals) > 1 {
		signalLines.WriteString(fmt.Sprintf("\n(%d instances of this signal)\n", len(signals)))
	}

	var userPrompt strings.Builder
	if ragContext != "" {
		userPrompt.WriteString("=== Architecture Context ===\n")
		userPrompt.WriteString(ragContext)
		userPrompt.WriteString("\n\n")
	}
	userPrompt.WriteString("=== Signal Group: " + name + " ===\n")
	userPrompt.WriteString(signalLines.String())

	messages := []llms.MessageContent{
		{Role: llms.ChatMessageTypeSystem, Parts: []llms.ContentPart{llms.TextPart(signalDiagSystemPrompt)}},
		{Role: llms.ChatMessageTypeHuman, Parts: []llms.ContentPart{llms.TextPart(userPrompt.String())}},
	}

	start := time.Now()
	resp, err := d.full.GenerateContent(ctx, messages, llms.WithMaxTokens(512))
	duration := time.Since(start).Seconds()

	if err != nil {
		d.pushLLMMetrics(d.fullProvider, neometrics.LLMUsage{}, duration, true)
		return nil, fmt.Errorf("diagnose %s: %w", name, err)
	}

	if len(resp.Choices) == 0 {
		d.pushLLMMetrics(d.fullProvider, neometrics.LLMUsage{}, duration, true)
		return nil, fmt.Errorf("diagnose %s: empty response", name)
	}

	d.pushLLMMetrics(d.fullProvider, neometrics.LLMUsage{}, duration, false)

	rawContent := resp.Choices[0].Content
	log.Printf("[neo] diagnosis [%s]: %s", name, strings.ReplaceAll(strings.TrimSpace(rawContent), "\n", " "))

	incidents, err := parseResponse(rawContent, signals)
	if err != nil {
		return nil, err
	}
	if len(incidents) == 0 {
		return nil, nil
	}
	return &incidents[0], nil
}

func (d *TwoStageDiagnoser) pushLLMMetrics(provider string, usage neometrics.LLMUsage, duration float64, errored bool) {
	if d.metrics != nil {
		d.metrics.PushLLMCall(provider, usage, duration, errored)
	}
}

// truncateForPrescreen produces a compact signal summary for the pre-screen model.
// Includes all critical signals verbatim, then a count summary of the rest.
// This keeps the prompt small enough for qwen3.5 9B (~8K context).
func truncateForPrescreen(signals []observer.Signal) string {
	var critical, warn, info []observer.Signal
	for _, s := range signals {
		switch s.Severity {
		case observer.SeverityCritical:
			critical = append(critical, s)
		case observer.SeverityWarn:
			warn = append(warn, s)
		default:
			info = append(info, s)
		}
	}

	var b strings.Builder
	// All critical signals (these MUST be seen)
	for _, s := range critical {
		b.WriteString(fmt.Sprintf("[CRITICAL] %s/%s: %s\n", s.Service, s.Name, s.Message))
	}
	// First 10 warnings
	shown := 0
	for _, s := range warn {
		if shown >= 10 {
			break
		}
		b.WriteString(fmt.Sprintf("[WARN] %s/%s: %s\n", s.Service, s.Name, s.Message))
		shown++
	}
	// Summary
	b.WriteString(fmt.Sprintf("\nTotal: %d critical, %d warnings, %d info\n", len(critical), len(warn), len(info)))
	return b.String()
}

// truncateForDiagnosis keeps all critical signals + top 30 warnings for the full diagnosis model.
// Known conditions are included with their annotation so the LLM can see they're expected.
func truncateForDiagnosis(signals []observer.Signal) string {
	var critical, warn, known []observer.Signal
	for _, s := range signals {
		if s.Labels["known_condition"] != "" {
			known = append(known, s)
			continue
		}
		switch s.Severity {
		case observer.SeverityCritical:
			critical = append(critical, s)
		case observer.SeverityWarn:
			warn = append(warn, s)
		}
	}

	var b strings.Builder
	for _, s := range critical {
		b.WriteString(fmt.Sprintf("[%s] %s/%s: %s (severity=%s)\n", s.Source, s.Service, s.Name, s.Message, s.Severity))
	}
	shown := 0
	for _, s := range warn {
		if shown >= 30 {
			break
		}
		b.WriteString(fmt.Sprintf("[%s] %s/%s: %s (severity=%s)\n", s.Source, s.Service, s.Name, s.Message, s.Severity))
		shown++
	}
	if len(warn) > 30 {
		b.WriteString(fmt.Sprintf("\n... and %d more warnings omitted\n", len(warn)-30))
	}
	if len(known) > 0 {
		b.WriteString("\n--- Known Conditions (expected, do NOT create incidents) ---\n")
		for _, s := range known {
			b.WriteString(fmt.Sprintf("[KNOWN] %s/%s: %s — %s\n", s.Service, s.Name, s.Message, s.Labels["known_condition"]))
		}
	}
	b.WriteString(fmt.Sprintf("\nTotal: %d critical, %d warnings, %d known-expected\n", len(critical), len(warn), len(known)))
	return b.String()
}

func formatSignals(signals []observer.Signal) string {
	var b strings.Builder
	for _, s := range signals {
		b.WriteString(fmt.Sprintf("[%s] %s/%s: %s (value=%.2f, severity=%s)\n",
			s.Source, s.Service, s.Name, s.Message, s.Value, s.Severity))
	}
	return b.String()
}

func parseResponse(raw string, signals []observer.Signal) ([]Incident, error) {
	raw = strings.TrimSpace(raw)

	// Strip thinking tags (qwen models wrap output in <think>...</think>)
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

	// Find first [ to start of JSON array (skip any preamble text)
	if idx := strings.Index(raw, "["); idx > 0 {
		raw = raw[idx:]
	}
	// Find last ] to end of JSON array (strip any trailing text)
	if idx := strings.LastIndex(raw, "]"); idx >= 0 && idx < len(raw)-1 {
		raw = raw[:idx+1]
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
		return nil, fmt.Errorf("parse diagnosis: %w\nraw: %s", err, raw[:min(len(raw), 200)])
	}

	var incidents []Incident
	for _, p := range parsed {
		incidents = append(incidents, Incident{
			Service:     p.Service,
			Category:    p.Category,
			Severity:    Priority(p.Severity),
			RootCause:   p.RootCause,
			Confidence:  p.Confidence,
			Remediation: p.Remediation,
			SafetyGate:  SafetyGate(p.SafetyGate),
			Novel:       p.Novel,
			Signals:     signals,
		})
	}
	return incidents, nil
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
