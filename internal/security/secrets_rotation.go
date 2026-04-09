// Secrets rotation tracking — monitors secret age and alerts when rotation is due.
// Integrates with Vault enricher and the knowledge graph.
package security

import (
	"fmt"
	"strings"
	"time"
)

// SecretInfo tracks a secret's lifecycle.
type SecretInfo struct {
	Name       string    `json:"name"`
	Service    string    `json:"service"`
	Type       string    `json:"type"`    // api_key, password, certificate, ssh_key, token
	Source     string    `json:"source"`  // vault, env, config, manual
	CreatedAt  time.Time `json:"created_at"`
	RotatedAt  time.Time `json:"rotated_at"`
	ExpiresAt  time.Time `json:"expires_at,omitempty"`
	MaxAgeDays int       `json:"max_age_days"` // policy: rotate after N days
}

// AgeDays returns how many days since last rotation.
func (s *SecretInfo) AgeDays() int {
	ref := s.RotatedAt
	if ref.IsZero() {
		ref = s.CreatedAt
	}
	return int(time.Since(ref).Hours() / 24)
}

// NeedsRotation returns true if the secret exceeds max age or is near expiry.
func (s *SecretInfo) NeedsRotation() bool {
	if s.MaxAgeDays > 0 && s.AgeDays() > s.MaxAgeDays {
		return true
	}
	if !s.ExpiresAt.IsZero() && time.Until(s.ExpiresAt) < 14*24*time.Hour {
		return true
	}
	return false
}

// DaysUntilExpiry returns days until the secret expires (-1 if no expiry).
func (s *SecretInfo) DaysUntilExpiry() int {
	if s.ExpiresAt.IsZero() {
		return -1
	}
	return int(time.Until(s.ExpiresAt).Hours() / 24)
}

// RotationTracker monitors all known secrets for rotation compliance.
type RotationTracker struct {
	secrets []SecretInfo
}

// NewRotationTracker creates a tracker.
func NewRotationTracker() *RotationTracker {
	return &RotationTracker{}
}

// Add registers a secret for tracking.
func (t *RotationTracker) Add(s SecretInfo) {
	t.secrets = append(t.secrets, s)
}

// NeedingRotation returns all secrets that need rotation.
func (t *RotationTracker) NeedingRotation() []SecretInfo {
	var due []SecretInfo
	for _, s := range t.secrets {
		if s.NeedsRotation() {
			due = append(due, s)
		}
	}
	return due
}

// Format produces a human-readable rotation report.
func (t *RotationTracker) Format() string {
	var b strings.Builder
	b.WriteString("Secret Rotation Status\n\n")

	due := t.NeedingRotation()
	if len(due) == 0 {
		b.WriteString("  All secrets within rotation policy.\n")
		return b.String()
	}

	b.WriteString(fmt.Sprintf("  %d secrets need rotation:\n\n", len(due)))
	for _, s := range due {
		age := s.AgeDays()
		expiry := ""
		if days := s.DaysUntilExpiry(); days >= 0 {
			expiry = fmt.Sprintf(", expires in %d days", days)
		}
		b.WriteString(fmt.Sprintf("  ! %-30s %s (%d days old, max %d%s)\n",
			s.Name, s.Service, age, s.MaxAgeDays, expiry))
	}

	return b.String()
}
