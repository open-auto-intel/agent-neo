// Package patterns provides a runtime-updatable pattern library for signal classification.
// Patterns are stored as JSON in each service's NEO.md `## Patterns` section.
// Neo reads patterns at startup and can add new ones at runtime (learning from resolved issues).
// This replaces the hardcoded known/conditions.go registry.
package patterns

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/open-auto-intel/agent-neo/internal/diagnosis/neomd"
	"github.com/open-auto-intel/agent-neo/internal/observer"
)

// Pattern defines an expected signal pattern and how to handle it.
type Pattern struct {
	Signal      string            `json:"signal"`                // matches Signal.Name
	Observer    string            `json:"observer,omitempty"`    // matches Signal.Source
	Service     string            `json:"service,omitempty"`     // matches Signal.Service
	HostMatch   string            `json:"host_match,omitempty"`  // glob: "*", "host-1", "host-1|host-2"
	ValueBelow  *float64          `json:"value_below,omitempty"` // suppress if Value < this
	ValueAbove  *float64          `json:"value_above,omitempty"` // suppress if Value > this
	Labels      map[string]string `json:"labels,omitempty"`      // all must match
	SeverityCap string            `json:"severity_cap,omitempty"`// max severity (e.g. "P4")
	Action      string            `json:"action"`                // suppress | annotate | auto_close | investigate
	Reason      string            `json:"reason"`                // human-readable explanation
	Context     string            `json:"context,omitempty"`     // injected into signal for LLM context
	LearnedFrom string            `json:"learned_from,omitempty"`// issue # or source
	Added       string            `json:"added,omitempty"`       // date
}

// Library holds all patterns indexed for fast lookup.
type Library struct {
	mu       sync.RWMutex
	patterns []Pattern
	bySignal map[string][]Pattern // signal name → matching patterns
}

// NewLibrary creates an empty pattern library.
func NewLibrary() *Library {
	return &Library{
		bySignal: make(map[string][]Pattern),
	}
}

// LoadFromNeoMDs reads patterns from all NEO.md files' ## Patterns sections.
func (lib *Library) LoadFromNeoMDs(neoMDs []*neomd.NeoMD) error {
	lib.mu.Lock()
	defer lib.mu.Unlock()

	lib.patterns = nil
	lib.bySignal = make(map[string][]Pattern)

	total := 0
	for _, neo := range neoMDs {
		patterns, err := parsePatterns(neo.Raw)
		if err != nil {
			log.Printf("WARN patterns => parse %s: %v", neo.Service, err)
			continue
		}
		for _, p := range patterns {
			lib.patterns = append(lib.patterns, p)
			lib.bySignal[p.Signal] = append(lib.bySignal[p.Signal], p)
		}
		total += len(patterns)
	}

	// Also check for a monorepo-level patterns file (agent-neo/NEO.md covers infra patterns)
	log.Printf("[neo] patterns: loaded %d patterns from %d NEO.md files", total, len(neoMDs))
	return nil
}

// Apply checks all signals against the pattern library.
// Matched signals are modified according to the pattern action.
// Returns the modified signal list.
func (lib *Library) Apply(signals []observer.Signal) []observer.Signal {
	lib.mu.RLock()
	defer lib.mu.RUnlock()

	matched := make(map[string]int) // pattern signal → count

	result := make([]observer.Signal, len(signals))
	for i, s := range signals {
		result[i] = s

		candidates, ok := lib.bySignal[s.Name]
		if !ok {
			continue
		}

		for _, p := range candidates {
			if !p.matches(s) {
				continue
			}

			matched[p.Signal]++

			if result[i].Labels == nil {
				result[i].Labels = make(map[string]string)
			}

			switch p.Action {
			case "suppress":
				result[i].Labels["pattern_match"] = p.Reason
				result[i].Severity = observer.SeverityInfo
			case "annotate":
				result[i].Labels["pattern_context"] = p.Context
				if p.SeverityCap != "" {
					result[i].Labels["severity_cap"] = p.SeverityCap
				}
			case "auto_close":
				result[i].Labels["pattern_auto_close"] = p.Reason
			case "investigate":
				result[i].Labels["pattern_investigate"] = p.Reason
				// Force severity to warn if it was info (ensures investigation)
				if result[i].Severity == observer.SeverityInfo {
					result[i].Severity = observer.SeverityWarn
				}
			}
			break // first match wins
		}
	}

	// Log summary
	total := 0
	for _, cnt := range matched {
		total += cnt
	}
	if total > 0 {
		var parts []string
		for name, cnt := range matched {
			parts = append(parts, fmt.Sprintf("%s(%d)", name, cnt))
		}
		log.Printf("[neo] patterns: %d signals matched — %s", total, strings.Join(parts, ", "))
	}

	return result
}

// Match checks a single signal against the library.
func (lib *Library) Match(sig observer.Signal) (Pattern, bool) {
	lib.mu.RLock()
	defer lib.mu.RUnlock()

	candidates, ok := lib.bySignal[sig.Name]
	if !ok {
		return Pattern{}, false
	}
	for _, p := range candidates {
		if p.matches(sig) {
			return p, true
		}
	}
	return Pattern{}, false
}

// AddPattern adds a new pattern to the library and writes it to the service's NEO.md.
func (lib *Library) AddPattern(service string, p Pattern, neoMDs []*neomd.NeoMD) error {
	// Find the NEO.md for this service
	var target *neomd.NeoMD
	for _, neo := range neoMDs {
		if neo.Service == service {
			target = neo
			break
		}
	}
	if target == nil {
		return fmt.Errorf("no NEO.md found for service %s", service)
	}

	// Set timestamp
	if p.Added == "" {
		p.Added = time.Now().UTC().Format("2006-01-02")
	}

	// Parse existing patterns
	existing, _ := parsePatterns(target.Raw)

	// Check for duplicate
	for i, ep := range existing {
		if ep.Signal == p.Signal && ep.Observer == p.Observer && ep.Service == p.Service {
			// Update existing
			existing[i] = p
			return lib.writePatterns(target, existing)
		}
	}

	// Append new
	existing = append(existing, p)
	return lib.writePatterns(target, existing)
}

// Patterns returns a copy of all loaded patterns.
func (lib *Library) Patterns() []Pattern {
	lib.mu.RLock()
	defer lib.mu.RUnlock()
	out := make([]Pattern, len(lib.patterns))
	copy(out, lib.patterns)
	return out
}

// Count returns the total number of loaded patterns.
func (lib *Library) Count() int {
	lib.mu.RLock()
	defer lib.mu.RUnlock()
	return len(lib.patterns)
}

// writePatterns serializes patterns to JSON and writes to NEO.md.
func (lib *Library) writePatterns(neo *neomd.NeoMD, patterns []Pattern) error {
	data, err := json.MarshalIndent(patterns, "", "  ")
	if err != nil {
		return err
	}

	content := "```json\n" + string(data) + "\n```"

	if err := neo.Update("Patterns", content); err != nil {
		return err
	}

	// Reload in-memory index
	lib.mu.Lock()
	defer lib.mu.Unlock()

	lib.patterns = patterns
	lib.bySignal = make(map[string][]Pattern)
	for _, p := range patterns {
		lib.bySignal[p.Signal] = append(lib.bySignal[p.Signal], p)
	}

	log.Printf("[neo] patterns: updated %s NEO.md (%d patterns)", neo.Service, len(patterns))
	return nil
}

// matches checks if a pattern matches a signal.
func (p *Pattern) matches(s observer.Signal) bool {
	// Observer match
	if p.Observer != "" && p.Observer != s.Source {
		return false
	}
	// Service match
	if p.Service != "" && p.Service != s.Service {
		return false
	}
	// Host match
	if p.HostMatch != "" && p.HostMatch != "*" {
		host := s.Labels["instance"]
		if host == "" {
			host = s.Labels["host"]
		}
		if host == "" {
			host = s.Labels["claimed_by"]
		}
		if !matchHost(p.HostMatch, host) {
			return false
		}
	}
	// Value range
	if p.ValueBelow != nil && s.Value >= *p.ValueBelow {
		return false
	}
	if p.ValueAbove != nil && s.Value <= *p.ValueAbove {
		return false
	}
	// Label match (all specified labels must match)
	for k, v := range p.Labels {
		if s.Labels[k] != v {
			return false
		}
	}
	return true
}

// matchHost checks if a host matches a pattern (supports "|" for alternatives).
func matchHost(pattern, host string) bool {
	if pattern == "*" {
		return true
	}
	for _, candidate := range strings.Split(pattern, "|") {
		if strings.TrimSpace(candidate) == host {
			return true
		}
	}
	return false
}

// parsePatterns extracts patterns from a NEO.md raw content.
// Looks for ## Patterns section containing a ```json code block.
func parsePatterns(raw string) ([]Pattern, error) {
	// Find ## Patterns section
	idx := strings.Index(raw, "## Patterns")
	if idx < 0 {
		return nil, nil // no patterns section
	}

	section := raw[idx:]
	// Find next ## or EOF
	if nextH2 := strings.Index(section[1:], "\n## "); nextH2 >= 0 {
		section = section[:nextH2+1]
	}

	// Extract JSON from code block
	jsonStart := strings.Index(section, "```json\n")
	if jsonStart < 0 {
		return nil, nil
	}
	jsonStart += len("```json\n")

	jsonEnd := strings.Index(section[jsonStart:], "\n```")
	if jsonEnd < 0 {
		return nil, fmt.Errorf("unclosed json code block in ## Patterns")
	}

	jsonStr := section[jsonStart : jsonStart+jsonEnd]

	var patterns []Pattern
	if err := json.Unmarshal([]byte(jsonStr), &patterns); err != nil {
		return nil, fmt.Errorf("parse patterns JSON: %w", err)
	}
	return patterns, nil
}
