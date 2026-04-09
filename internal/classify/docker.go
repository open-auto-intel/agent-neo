package classify

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

// DockerClassifier checks Dockerfiles and docker-compose files for best practices.
type DockerClassifier struct{}

func (c *DockerClassifier) Name() string { return "docker" }

func (c *DockerClassifier) Classify(ctx context.Context, dir string) ([]Finding, error) {
	var findings []Finding

	// Scan Dockerfiles
	filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			if info != nil && info.IsDir() && secretSkipDirs[info.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		base := filepath.Base(path)
		rel, _ := filepath.Rel(dir, path)

		if base == "Dockerfile" || strings.HasPrefix(base, "Dockerfile.") {
			findings = append(findings, checkDockerfile(rel, path)...)
		}
		if base == "docker-compose.yml" || base == "docker-compose.yaml" {
			findings = append(findings, checkCompose(rel, path)...)
		}
		return nil
	})

	return findings, nil
}

func checkDockerfile(relPath, absPath string) []Finding {
	var findings []Finding
	data, err := os.ReadFile(absPath)
	if err != nil {
		return nil
	}

	lines := strings.Split(string(data), "\n")
	hasHealthcheck := false
	hasUser := false
	usesLatest := false

	for i, line := range lines {
		trimmed := strings.TrimSpace(strings.ToUpper(line))

		if strings.HasPrefix(trimmed, "HEALTHCHECK ") {
			hasHealthcheck = true
		}
		if strings.HasPrefix(trimmed, "USER ") && !strings.Contains(trimmed, "ROOT") {
			hasUser = true
		}
		if strings.HasPrefix(trimmed, "FROM ") {
			if strings.HasSuffix(trimmed, ":LATEST") || (!strings.Contains(trimmed, ":") && !strings.Contains(trimmed, "@")) {
				usesLatest = true
				findings = append(findings, Finding{
					File: relPath, Line: i + 1, Category: "reliability", Severity: "medium",
					Rule: "docker-latest-tag", Message: "using :latest or untagged base image — pin to a specific version",
					Snippet: strings.TrimSpace(line), Confidence: 0.9,
				})
			}
		}

		// ADD vs COPY
		if strings.HasPrefix(trimmed, "ADD ") && !strings.Contains(trimmed, "HTTP") && !strings.HasSuffix(trimmed, ".TAR.GZ") {
			findings = append(findings, Finding{
				File: relPath, Line: i + 1, Category: "maintainability", Severity: "low",
				Rule: "docker-add-vs-copy", Message: "prefer COPY over ADD for local files (ADD has implicit tar extraction)",
				Snippet: strings.TrimSpace(line), Confidence: 0.8,
			})
		}

		// apt-get without --no-install-recommends
		if strings.Contains(trimmed, "APT-GET INSTALL") && !strings.Contains(trimmed, "--NO-INSTALL-RECOMMENDS") {
			findings = append(findings, Finding{
				File: relPath, Line: i + 1, Category: "performance", Severity: "low",
				Rule: "docker-apt-recommends", Message: "apt-get install without --no-install-recommends increases image size",
				Snippet: strings.TrimSpace(line), Confidence: 0.85,
			})
		}
	}

	if !hasHealthcheck {
		findings = append(findings, Finding{
			File: relPath, Line: 1, Category: "reliability", Severity: "medium",
			Rule: "docker-no-healthcheck", Message: "no HEALTHCHECK instruction — container orchestrators can't detect unhealthy state",
			Confidence: 0.9,
		})
	}
	if !hasUser {
		findings = append(findings, Finding{
			File: relPath, Line: 1, Category: "security", Severity: "high",
			Rule: "docker-runs-as-root", Message: "no USER instruction — container runs as root",
			Confidence: 0.85,
		})
	}
	_ = usesLatest

	return findings
}

func checkCompose(relPath, absPath string) []Finding {
	var findings []Finding
	data, err := os.ReadFile(absPath)
	if err != nil {
		return nil
	}

	content := string(data)
	lines := strings.Split(content, "\n")

	// Check for exposed debug ports
	debugPorts := map[string]string{
		"5432:5432": "PostgreSQL port exposed to host",
		"3306:3306": "MySQL port exposed to host",
		"6379:6379": "Redis port exposed to host",
		"27017:27017": "MongoDB port exposed to host",
		"9200:9200": "Elasticsearch port exposed to host",
		"5672:5672": "RabbitMQ port exposed to host",
	}

	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		for port, msg := range debugPorts {
			if strings.Contains(trimmed, port) {
				findings = append(findings, Finding{
					File: relPath, Line: i + 1, Category: "security", Severity: "medium",
					Rule: "compose-exposed-port", Message: msg + " — consider using internal network only",
					Snippet: trimmed, Confidence: 0.7,
				})
			}
		}
	}

	if !strings.Contains(content, "restart:") {
		findings = append(findings, Finding{
			File: relPath, Line: 1, Category: "reliability", Severity: "low",
			Rule: "compose-no-restart", Message: "no restart policy defined — containers won't restart on failure",
			Confidence: 0.8,
		})
	}

	return findings
}
