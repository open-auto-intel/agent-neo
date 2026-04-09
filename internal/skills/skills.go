// Package skills provides a registry of executable capabilities.
// Skills wrap reusable operations: LLM evaluation, database queries,
// service diagnostics, infrastructure inspection, etc. They are the "hands"
// that the coordinator and diagnosis layer can invoke via LLM tool-use.
//
// Each skill is a self-contained operation with typed input/output.
// Skills are registered by name and discoverable at runtime.
package skills

import (
	"context"
	"fmt"
	"sync"
)

// Skill is a named, executable capability.
type Skill interface {
	// Name returns the skill identifier (e.g. "llm-eval", "db-query").
	Name() string

	// Description returns a one-line description for LLM context.
	Description() string

	// Execute runs the skill with the given input and returns output.
	Execute(ctx context.Context, input map[string]string) (Result, error)
}

// Result is the output of a skill execution.
type Result struct {
	Success bool              `json:"success"`
	Output  string            `json:"output"`
	Data    map[string]string `json:"data,omitempty"`
}

// Registry holds all registered skills.
type Registry struct {
	mu     sync.RWMutex
	skills map[string]Skill
}

// NewRegistry creates an empty skill registry.
func NewRegistry() *Registry {
	return &Registry{skills: make(map[string]Skill)}
}

// Register adds a skill to the registry.
func (r *Registry) Register(s Skill) {
	r.mu.Lock()
	r.skills[s.Name()] = s
	r.mu.Unlock()
}

// Get returns a skill by name.
func (r *Registry) Get(name string) (Skill, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	s, ok := r.skills[name]
	if !ok {
		return nil, fmt.Errorf("skill not found: %s", name)
	}
	return s, nil
}

// List returns all registered skill names and descriptions.
func (r *Registry) List() []SkillInfo {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var info []SkillInfo
	for _, s := range r.skills {
		info = append(info, SkillInfo{Name: s.Name(), Description: s.Description()})
	}
	return info
}

// All returns all registered skills.
func (r *Registry) All() map[string]Skill {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make(map[string]Skill, len(r.skills))
	for k, v := range r.skills {
		out[k] = v
	}
	return out
}

// Clone creates a shallow copy of the registry (for tier-specific skill sets).
func (r *Registry) Clone() *Registry {
	r.mu.RLock()
	defer r.mu.RUnlock()
	clone := NewRegistry()
	for k, v := range r.skills {
		clone.skills[k] = v
	}
	return clone
}

// SkillInfo is metadata about a registered skill.
type SkillInfo struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

