package classify

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// SecretClassifier detects hardcoded secrets, API keys, and credentials.
type SecretClassifier struct{}

func (c *SecretClassifier) Name() string { return "secrets" }

var secretPatterns = []struct {
	name    string
	pattern *regexp.Regexp
	message string
}{
	{"aws-access-key", regexp.MustCompile(`AKIA[0-9A-Z]{16}`), "AWS access key ID"},
	{"aws-secret-key", regexp.MustCompile(`(?i)aws.{0,20}secret.{0,20}['\"][0-9a-zA-Z/+=]{40}['\"]`), "AWS secret access key"},
	{"github-token", regexp.MustCompile(`ghp_[0-9a-zA-Z]{36}`), "GitHub personal access token"},
	{"github-oauth", regexp.MustCompile(`gho_[0-9a-zA-Z]{36}`), "GitHub OAuth token"},
	{"gitlab-token", regexp.MustCompile(`glpat-[0-9a-zA-Z\-_]{20,}`), "GitLab personal access token"},
	{"slack-token", regexp.MustCompile(`xox[baprs]-[0-9a-zA-Z\-]{10,}`), "Slack token"},
	{"slack-webhook", regexp.MustCompile(`https://hooks\.slack\.com/services/T[0-9A-Z]+/B[0-9A-Z]+/[0-9a-zA-Z]+`), "Slack webhook URL"},
	{"private-key", regexp.MustCompile(`-----BEGIN (RSA |EC |DSA |OPENSSH )?PRIVATE KEY-----`), "Private key"},
	{"generic-api-key", regexp.MustCompile(`(?i)(api[_-]?key|apikey)\s*[:=]\s*['\"][0-9a-zA-Z]{20,}['\"]`), "API key"},
	{"generic-secret", regexp.MustCompile(`(?i)(secret|password|passwd|pwd)\s*[:=]\s*['\"][^'\"]{8,}['\"]`), "Hardcoded secret/password"},
	{"generic-token", regexp.MustCompile(`(?i)(token|bearer)\s*[:=]\s*['\"][0-9a-zA-Z\-_.]{20,}['\"]`), "Hardcoded token"},
	{"jdbc-password", regexp.MustCompile(`(?i)jdbc:.*password\s*=\s*[^\s&;]+`), "JDBC connection with password"},
	{"connection-string", regexp.MustCompile(`(?i)(mongodb|postgres|mysql|redis)://[^@\s]+:[^@\s]+@`), "Connection string with credentials"},
	{"heroku-api", regexp.MustCompile(`(?i)heroku.{0,20}[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`), "Heroku API key"},
	{"sendgrid", regexp.MustCompile(`SG\.[0-9a-zA-Z\-_]{22}\.[0-9a-zA-Z\-_]{43}`), "SendGrid API key"},
	{"stripe-live", regexp.MustCompile(`sk_live_[0-9a-zA-Z]{24,}`), "Stripe live secret key"},
	{"stripe-test", regexp.MustCompile(`sk_test_[0-9a-zA-Z]{24,}`), "Stripe test secret key"},
	{"twilio", regexp.MustCompile(`SK[0-9a-fA-F]{32}`), "Twilio API key"},
	{"gcp-service-account", regexp.MustCompile(`"type"\s*:\s*"service_account"`), "GCP service account JSON"},
}

// Files/dirs to skip
var secretSkipDirs = map[string]bool{
	".git": true, "node_modules": true, "vendor": true, "__pycache__": true,
	".venv": true, "venv": true, ".tox": true, "dist": true, "build": true,
	".next": true, ".nuxt": true, "coverage": true, ".nyc_output": true,
}

var secretSkipExts = map[string]bool{
	".exe": true, ".dll": true, ".so": true, ".dylib": true, ".o": true,
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".svg": true,
	".ico": true, ".woff": true, ".woff2": true, ".ttf": true, ".eot": true,
	".zip": true, ".tar": true, ".gz": true, ".bz2": true, ".7z": true,
	".pdf": true, ".doc": true, ".xls": true, ".ppt": true,
	".lock": true, ".sum": true, // dependency locks are noisy
}

func (c *SecretClassifier) Classify(ctx context.Context, dir string) ([]Finding, error) {
	var findings []Finding

	filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}

		if info.IsDir() {
			if secretSkipDirs[info.Name()] {
				return filepath.SkipDir
			}
			return nil
		}

		// Skip binary/media files
		ext := strings.ToLower(filepath.Ext(path))
		if secretSkipExts[ext] {
			return nil
		}

		// Skip large files (>1MB)
		if info.Size() > 1024*1024 {
			return nil
		}

		// Skip .env files (they're supposed to have secrets — check .env.example instead)
		base := filepath.Base(path)
		if base == ".env" || base == ".env.local" || base == ".env.production" {
			return nil
		}

		rel, _ := filepath.Rel(dir, path)
		f, err := os.Open(path)
		if err != nil {
			return nil
		}
		defer f.Close()

		scanner := bufio.NewScanner(f)
		lineNum := 0
		for scanner.Scan() {
			lineNum++
			line := scanner.Text()

			// Skip comments in most languages
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "*") {
				// Still check — secrets in comments are still secrets
			}

			for _, pat := range secretPatterns {
				if pat.pattern.MatchString(line) {
					// Redact the actual secret in the snippet
					snippet := redactLine(line)
					findings = append(findings, Finding{
						File:       rel,
						Line:       lineNum,
						Category:   "security",
						Severity:   "critical",
						Rule:       pat.name,
						Message:    pat.message,
						Snippet:    snippet,
						Confidence: 0.85,
					})
					break // one finding per line
				}
			}
		}
		return nil
	})

	return findings, nil
}

// redactLine replaces likely secret values with [REDACTED].
func redactLine(line string) string {
	// Redact anything that looks like a value after = or : with quotes
	re := regexp.MustCompile(`([:=]\s*)['\"]([^'\"]{8,})['\"]`)
	return re.ReplaceAllString(line, `${1}"[REDACTED]"`)
}

func init() {
	// Compile check — ensures all patterns are valid at startup
	for _, p := range secretPatterns {
		_ = p.pattern
	}
}
