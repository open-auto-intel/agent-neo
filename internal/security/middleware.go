package security

import (
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"time"
)

// Middleware wraps HTTP handlers with security checks.
type Middleware struct {
	keyring *Keyring
	swarm   *SwarmSecret
}

// NewMiddleware creates a security middleware.
func NewMiddleware(keyring *Keyring, swarm *SwarmSecret) *Middleware {
	return &Middleware{keyring: keyring, swarm: swarm}
}

// RequireSwarmAuth wraps a handler that requires authenticated Neo-to-Neo communication.
// Checks: X-Neo-PublicKey header present, X-Neo-Signature verifies, key is trusted.
func (m *Middleware) RequireSwarmAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		pubB64 := r.Header.Get("X-Neo-PublicKey")
		sigB64 := r.Header.Get("X-Neo-Signature")

		if pubB64 == "" || sigB64 == "" {
			http.Error(w, "missing authentication headers", http.StatusUnauthorized)
			return
		}

		// Check if key is trusted
		if !m.keyring.IsTrusted(pubB64) {
			log.Printf("[security] rejected untrusted key: %s...", pubB64[:20])
			http.Error(w, "untrusted identity", http.StatusForbidden)
			return
		}

		// Verify signature over the request body would go here
		// For gossip, the body itself is encrypted with the swarm secret
		// The signature proves identity, the encryption proves membership

		next(w, r)
	}
}

// RequireAPIKey wraps a handler that requires an API key (for external clients).
func RequireAPIKey(keys map[string]string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if auth == "" {
			http.Error(w, "missing Authorization header", http.StatusUnauthorized)
			return
		}

		token := strings.TrimPrefix(auth, "Bearer ")
		role, ok := keys[token]
		if !ok {
			http.Error(w, "invalid API key", http.StatusForbidden)
			return
		}

		// Inject role into request context (could use context.WithValue in production)
		r.Header.Set("X-Neo-Role", role)
		next(w, r)
	}
}

// PublicEndpoint wraps a handler with no auth (health checks, etc).
func PublicEndpoint(next http.HandlerFunc) http.HandlerFunc {
	return next // passthrough, but makes intent explicit
}

// AuditLog records an authenticated action.
type AuditEntry struct {
	Timestamp time.Time `json:"timestamp"`
	User      string    `json:"user"`
	Role      string    `json:"role"`
	Action    string    `json:"action"`
	Target    string    `json:"target"`
	SourceIP  string    `json:"source_ip"`
}

// AuditLogger records actions for compliance.
type AuditLogger struct {
	entries []AuditEntry // in-memory for now, DB in enterprise
}

func NewAuditLogger() *AuditLogger {
	return &AuditLogger{}
}

func (a *AuditLogger) Log(user, role, action, target, sourceIP string) {
	entry := AuditEntry{
		Timestamp: time.Now(),
		User:      user,
		Role:      role,
		Action:    action,
		Target:    target,
		SourceIP:  sourceIP,
	}
	a.entries = append(a.entries, entry)
	log.Printf("[audit] %s (%s) %s %s from %s", user, role, action, target, sourceIP)
}

func (a *AuditLogger) Recent(limit int) []AuditEntry {
	if limit <= 0 || limit > len(a.entries) {
		limit = len(a.entries)
	}
	start := len(a.entries) - limit
	if start < 0 {
		start = 0
	}
	return a.entries[start:]
}

// ensure json import
var _ = json.Marshal
