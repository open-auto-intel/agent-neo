// Package enterprise provides coordinator/worker architecture for scaled deployments.
package enterprise

import (
	"path/filepath"
	"strings"
)

// Scope defines what a coordinator observes.
type Scope struct {
	Repos       []string `yaml:"repos"`        // glob patterns: "api-*", "billing-service"
	Hosts       []string `yaml:"hosts"`        // host names
	Labels      []string `yaml:"labels"`       // issue tracker labels
	AlertGroups []string `yaml:"alert_groups"` // Grafana alert group patterns
}

// MatchRepo returns true if the repo name matches any scope pattern.
func (s *Scope) MatchRepo(repo string) bool {
	if len(s.Repos) == 0 {
		return true // no scope = match all
	}
	for _, pattern := range s.Repos {
		if matched, _ := filepath.Match(pattern, repo); matched {
			return true
		}
	}
	return false
}

// MatchHost returns true if the host matches the scope.
func (s *Scope) MatchHost(host string) bool {
	if len(s.Hosts) == 0 {
		return true
	}
	for _, h := range s.Hosts {
		if h == host {
			return true
		}
		if matched, _ := filepath.Match(h, host); matched {
			return true
		}
	}
	return false
}

// MatchLabel returns true if any of the given labels match the scope.
func (s *Scope) MatchLabel(labels []string) bool {
	if len(s.Labels) == 0 {
		return true
	}
	for _, scopeLabel := range s.Labels {
		for _, label := range labels {
			if scopeLabel == label {
				return true
			}
		}
	}
	return false
}

// MatchAlertGroup returns true if the alert group matches the scope.
func (s *Scope) MatchAlertGroup(group string) bool {
	if len(s.AlertGroups) == 0 {
		return true
	}
	for _, pattern := range s.AlertGroups {
		if matched, _ := filepath.Match(pattern, group); matched {
			return true
		}
	}
	return false
}

// IsEmpty returns true if no scope constraints are defined.
func (s *Scope) IsEmpty() bool {
	return len(s.Repos) == 0 && len(s.Hosts) == 0 && len(s.Labels) == 0 && len(s.AlertGroups) == 0
}

// String returns a human-readable scope summary.
func (s *Scope) String() string {
	var parts []string
	if len(s.Repos) > 0 {
		parts = append(parts, "repos:"+strings.Join(s.Repos, ","))
	}
	if len(s.Hosts) > 0 {
		parts = append(parts, "hosts:"+strings.Join(s.Hosts, ","))
	}
	if len(s.Labels) > 0 {
		parts = append(parts, "labels:"+strings.Join(s.Labels, ","))
	}
	if len(s.AlertGroups) > 0 {
		parts = append(parts, "alerts:"+strings.Join(s.AlertGroups, ","))
	}
	if len(parts) == 0 {
		return "(all)"
	}
	return strings.Join(parts, " ")
}
