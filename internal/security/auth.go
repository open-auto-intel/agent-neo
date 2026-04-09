// OAuth/OIDC authentication — you're a Neo admin or you're not.
// No roles, no permissions matrix, no junior accounts.
// SSO proves you're on the team. That's the only gate.
package security

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// AuthConfig holds OAuth/OIDC configuration.
type AuthConfig struct {
	Enabled      bool     `yaml:"enabled"`
	Provider     string   `yaml:"provider"`      // oidc, google, github, okta, azure-ad
	Issuer       string   `yaml:"issuer"`        // OIDC issuer URL
	ClientID     string   `yaml:"client_id"`
	ClientSecret string   `yaml:"client_secret"`
	RedirectURL  string   `yaml:"redirect_url"`
	AllowedEmails []string `yaml:"allowed_emails"` // explicit allowlist (empty = all from issuer)
	AllowedDomain string  `yaml:"allowed_domain"`  // domain allowlist: "example.com"
}

// Token is a cached auth token.
type Token struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token"`
	Email        string    `json:"email"`
	ExpiresAt    time.Time `json:"expires_at"`
}

// Auth handles OAuth/OIDC authentication.
type Auth struct {
	config AuthConfig
	client *http.Client
}

// NewAuth creates an auth handler.
func NewAuth(config AuthConfig) *Auth {
	return &Auth{
		config: config,
		client: &http.Client{Timeout: 10 * time.Second},
	}
}

// IsEnabled returns true if auth is configured.
func (a *Auth) IsEnabled() bool {
	return a.config.Enabled && a.config.Issuer != ""
}

// LoginURL returns the OAuth authorization URL for browser-based login.
func (a *Auth) LoginURL() string {
	state := randomHex(16)
	return fmt.Sprintf("%s/authorize?client_id=%s&redirect_uri=%s&response_type=code&scope=openid+email+profile&state=%s",
		a.config.Issuer, a.config.ClientID, a.config.RedirectURL, state)
}

// ExchangeCode trades an OAuth code for a token.
func (a *Auth) ExchangeCode(ctx context.Context, code string) (*Token, error) {
	body := fmt.Sprintf("grant_type=authorization_code&code=%s&redirect_uri=%s&client_id=%s&client_secret=%s",
		code, a.config.RedirectURL, a.config.ClientID, a.config.ClientSecret)

	req, _ := http.NewRequestWithContext(ctx, "POST", a.config.Issuer+"/token",
		strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := a.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	var tokenResp struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
		IDToken      string `json:"id_token"`
	}
	if err := json.Unmarshal(respBody, &tokenResp); err != nil {
		return nil, fmt.Errorf("parse token response: %w", err)
	}

	// Get user info
	email, err := a.getUserEmail(ctx, tokenResp.AccessToken)
	if err != nil {
		return nil, err
	}

	// Check if allowed
	if !a.isAllowed(email) {
		return nil, fmt.Errorf("access denied: %s is not a Neo admin", email)
	}

	return &Token{
		AccessToken:  tokenResp.AccessToken,
		RefreshToken: tokenResp.RefreshToken,
		Email:        email,
		ExpiresAt:    time.Now().Add(time.Duration(tokenResp.ExpiresIn) * time.Second),
	}, nil
}

// ValidateToken checks if a bearer token is valid and the user is allowed.
func (a *Auth) ValidateToken(ctx context.Context, accessToken string) (string, error) {
	email, err := a.getUserEmail(ctx, accessToken)
	if err != nil {
		return "", fmt.Errorf("invalid token: %w", err)
	}
	if !a.isAllowed(email) {
		return "", fmt.Errorf("access denied: %s", email)
	}
	return email, nil
}

func (a *Auth) getUserEmail(ctx context.Context, accessToken string) (string, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", a.config.Issuer+"/userinfo", nil)
	req.Header.Set("Authorization", "Bearer "+accessToken)

	resp, err := a.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	var userInfo struct {
		Email string `json:"email"`
	}
	json.Unmarshal(body, &userInfo)

	if userInfo.Email == "" {
		return "", fmt.Errorf("no email in userinfo")
	}
	return userInfo.Email, nil
}

func (a *Auth) isAllowed(email string) bool {
	// If explicit allowlist is set, check it
	if len(a.config.AllowedEmails) > 0 {
		for _, allowed := range a.config.AllowedEmails {
			if strings.EqualFold(email, allowed) {
				return true
			}
		}
		return false
	}

	// If domain allowlist is set, check it
	if a.config.AllowedDomain != "" {
		parts := strings.Split(email, "@")
		if len(parts) != 2 {
			return false
		}
		return strings.EqualFold(parts[1], a.config.AllowedDomain)
	}

	// No restrictions = anyone from the IdP is allowed
	return true
}

// RequireAuth wraps an HTTP handler with OAuth token validation.
// You're an admin or you get 401. No roles.
func (a *Auth) RequireAuth(next http.HandlerFunc) http.HandlerFunc {
	if !a.IsEnabled() {
		return next // auth disabled = passthrough
	}

	return func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if auth == "" {
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}

		token := strings.TrimPrefix(auth, "Bearer ")
		email, err := a.ValidateToken(r.Context(), token)
		if err != nil {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}

		// You're in. No role check. You're an SRE or you're not.
		r.Header.Set("X-Neo-User", email)
		log.Printf("[auth] %s authenticated", email)
		next(w, r)
	}
}

// --- Local token cache for CLI ---

// SaveToken writes a token to the local config directory.
func SaveToken(token *Token) error {
	dir := configDir()
	os.MkdirAll(dir, 0700)
	data, _ := json.MarshalIndent(token, "", "  ")
	return os.WriteFile(filepath.Join(dir, "token.json"), data, 0600)
}

// LoadToken reads a cached token from disk.
func LoadToken() (*Token, error) {
	data, err := os.ReadFile(filepath.Join(configDir(), "token.json"))
	if err != nil {
		return nil, err
	}
	var token Token
	if err := json.Unmarshal(data, &token); err != nil {
		return nil, err
	}
	if token.ExpiresAt.Before(time.Now()) {
		return nil, fmt.Errorf("token expired")
	}
	return &token, nil
}

// DeleteToken removes the cached token (logout).
func DeleteToken() error {
	return os.Remove(filepath.Join(configDir(), "token.json"))
}

func configDir() string {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "neo")
}

func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}
