package correlate

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/open-auto-intel/agent-neo/internal/observer"
	"gopkg.in/yaml.v3"
)

// YAMLCorrelatorDef is a declarative correlation rule defined in YAML.
type YAMLCorrelatorDef struct {
	Name        string       `yaml:"name"`
	Description string       `yaml:"description"`
	Trigger     TriggerDef   `yaml:"trigger"`
	Window      string       `yaml:"window"`  // duration string: "15m", "1h", "0" for instant
	Severity    string       `yaml:"severity"`
	Output      OutputDef    `yaml:"output"`
}

// TriggerDef defines when a YAML correlator fires.
type TriggerDef struct {
	AllOf []ConditionDef `yaml:"all_of"` // AND
	AnyOf []ConditionDef `yaml:"any_of"` // OR
	Count *CountDef      `yaml:"count"`  // N occurrences
}

// ConditionDef is a single trigger condition.
type ConditionDef struct {
	Signal            string  `yaml:"signal"`             // signal name pattern
	Source            string  `yaml:"source"`             // observer source
	ValueAbove        float64 `yaml:"value_above"`
	ValueBelow        float64 `yaml:"value_below"`
	ChangeType        string  `yaml:"change_type"`        // deploy, config, etc.
	EntityTag         string  `yaml:"entity_tag"`         // entity must have this tag
	EntityMissing     string  `yaml:"entity_missing"`     // entity must NOT have this
	EntityMissingLabel string `yaml:"entity_missing_label"`
	TimeOutside       string  `yaml:"time_outside"`       // "09:00-17:00"
	TimeWithin        string  `yaml:"time_within"`
}

// CountDef triggers on N occurrences of a signal.
type CountDef struct {
	Signal string `yaml:"signal"`
	Min    int    `yaml:"min"`
}

// OutputDef defines what the correlator produces.
type OutputDef struct {
	RootCause       string   `yaml:"root_cause"`
	SuggestedAction string   `yaml:"suggested_action"`
	Runbook         string   `yaml:"runbook"`
	Notify          []string `yaml:"notify"`
}

// YAMLCorrelator implements the Correlator interface from a YAML definition.
type YAMLCorrelator struct {
	def YAMLCorrelatorDef
}

// NewYAMLCorrelator creates a runtime correlator from a YAML definition.
func NewYAMLCorrelator(def YAMLCorrelatorDef) *YAMLCorrelator {
	return &YAMLCorrelator{def: def}
}

func (c *YAMLCorrelator) Name() string { return "custom:" + c.def.Name }

func (c *YAMLCorrelator) Correlate(_ context.Context, signals []observer.Signal, state *EngineState) ([]Correlation, error) {
	// Check all_of conditions (AND)
	if len(c.def.Trigger.AllOf) > 0 {
		allMatch := true
		var matchedSignals []observer.Signal
		for _, cond := range c.def.Trigger.AllOf {
			matched, sigs := c.evalCondition(cond, signals, state)
			if !matched {
				allMatch = false
				break
			}
			matchedSignals = append(matchedSignals, sigs...)
		}
		if allMatch {
			return []Correlation{c.buildCorrelation(matchedSignals)}, nil
		}
	}

	// Check any_of conditions (OR)
	if len(c.def.Trigger.AnyOf) > 0 {
		for _, cond := range c.def.Trigger.AnyOf {
			matched, sigs := c.evalCondition(cond, signals, state)
			if matched {
				return []Correlation{c.buildCorrelation(sigs)}, nil
			}
		}
	}

	// Check count conditions
	if c.def.Trigger.Count != nil {
		count := 0
		var matchedSignals []observer.Signal
		for _, sig := range append(signals, state.RecentSignals...) {
			if matchSignalName(sig.Name, c.def.Trigger.Count.Signal) {
				count++
				matchedSignals = append(matchedSignals, sig)
			}
		}
		if count >= c.def.Trigger.Count.Min {
			return []Correlation{c.buildCorrelation(matchedSignals)}, nil
		}
	}

	return nil, nil
}

func (c *YAMLCorrelator) evalCondition(cond ConditionDef, signals []observer.Signal, state *EngineState) (bool, []observer.Signal) {
	// Signal match
	if cond.Signal != "" {
		for _, sig := range signals {
			if !matchSignalName(sig.Name, cond.Signal) {
				continue
			}
			if cond.Source != "" && sig.Source != cond.Source {
				continue
			}
			if cond.ValueAbove > 0 && sig.Value <= cond.ValueAbove {
				continue
			}
			if cond.ValueBelow > 0 && sig.Value >= cond.ValueBelow {
				continue
			}
			return true, []observer.Signal{sig}
		}
		return false, nil
	}

	// Change type match
	if cond.ChangeType != "" {
		for _, change := range state.RecentChanges {
			if change.Type == cond.ChangeType {
				return true, nil
			}
		}
		return false, nil
	}

	// Entity tag match
	if cond.EntityTag != "" {
		for _, id := range state.Dependencies.Entities() {
			node := state.Dependencies.Get(id)
			if node != nil {
				if tag, ok := node.Entity.Metadata["tags"]; ok && strings.Contains(tag, cond.EntityTag) {
					return true, nil
				}
			}
		}
		return false, nil
	}

	// Time window match
	if cond.TimeOutside != "" {
		if isOutsideHours(time.Now(), cond.TimeOutside) {
			return true, nil
		}
		return false, nil
	}
	if cond.TimeWithin != "" {
		if !isOutsideHours(time.Now(), cond.TimeWithin) {
			return true, nil
		}
		return false, nil
	}

	return false, nil
}

func (c *YAMLCorrelator) buildCorrelation(signals []observer.Signal) Correlation {
	severity := c.def.Severity
	confidence := 0.7
	switch severity {
	case "critical":
		confidence = 0.9
	case "high":
		confidence = 0.8
	case "medium":
		confidence = 0.7
	case "low":
		confidence = 0.5
	}

	return Correlation{
		Type:            "custom:" + c.def.Name,
		Confidence:      confidence,
		Signals:         signals,
		RootCause:       c.def.Output.RootCause,
		SuggestedAction: c.def.Output.SuggestedAction,
		Runbook:         c.def.Output.Runbook,
		Evidence: []Evidence{
			{Source: "yaml:" + c.def.Name, Detail: c.def.Description},
		},
		CreatedAt: time.Now(),
	}
}

func matchSignalName(name, pattern string) bool {
	// Support glob-style matching
	matched, _ := filepath.Match(pattern, name)
	return matched || name == pattern || strings.Contains(name, pattern)
}

func isOutsideHours(t time.Time, window string) bool {
	// Parse "HH:MM-HH:MM"
	parts := strings.Split(window, "-")
	if len(parts) != 2 {
		return false
	}
	var startH, startM, endH, endM int
	fmt.Sscanf(parts[0], "%d:%d", &startH, &startM)
	fmt.Sscanf(parts[1], "%d:%d", &endH, &endM)

	h, m := t.Hour(), t.Minute()
	minutes := h*60 + m
	startMinutes := startH*60 + startM
	endMinutes := endH*60 + endM

	if startMinutes < endMinutes {
		return minutes < startMinutes || minutes > endMinutes
	}
	// Wraps midnight
	return minutes < startMinutes && minutes > endMinutes
}

// LoadYAMLCorrelators reads YAML correlator files from a directory.
func LoadYAMLCorrelators(dir string) ([]*YAMLCorrelator, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil // dir doesn't exist — that's fine
	}

	var correlators []*YAMLCorrelator
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".yaml") {
			continue
		}

		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			continue
		}

		var def YAMLCorrelatorDef
		if err := yaml.Unmarshal(data, &def); err != nil {
			continue
		}
		if def.Name == "" {
			continue
		}

		correlators = append(correlators, NewYAMLCorrelator(def))
	}

	return correlators, nil
}
