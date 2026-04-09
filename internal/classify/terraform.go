package classify

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

// TerraformClassifier checks Terraform files for anti-patterns.
type TerraformClassifier struct{}

func (c *TerraformClassifier) Name() string { return "terraform" }

func (c *TerraformClassifier) Classify(ctx context.Context, dir string) ([]Finding, error) {
	var findings []Finding

	filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			if info != nil && info.IsDir() && (secretSkipDirs[info.Name()] || info.Name() == ".terraform") {
				return filepath.SkipDir
			}
			return nil
		}

		if !strings.HasSuffix(info.Name(), ".tf") {
			return nil
		}

		rel, _ := filepath.Rel(dir, path)
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}

		lines := strings.Split(string(data), "\n")
		for i, line := range lines {
			trimmed := strings.TrimSpace(line)

			// Hardcoded credentials
			lower := strings.ToLower(trimmed)
			if (strings.Contains(lower, "password") || strings.Contains(lower, "secret") ||
				strings.Contains(lower, "api_key")) && strings.Contains(trimmed, "\"") &&
				!strings.Contains(lower, "var.") && !strings.Contains(lower, "data.") {
				findings = append(findings, Finding{
					File: rel, Line: i + 1, Category: "security", Severity: "critical",
					Rule: "tf-hardcoded-secret", Message: "possible hardcoded credential in Terraform — use variables or data sources",
					Snippet: trimmed, Confidence: 0.75,
				})
			}

			// No tags on resources
			if strings.HasPrefix(trimmed, "resource ") && !strings.Contains(trimmed, "tags") {
				// Look ahead for tags block
				hasTags := false
				depth := 0
				for j := i; j < len(lines) && j < i+50; j++ {
					depth += strings.Count(lines[j], "{") - strings.Count(lines[j], "}")
					if strings.Contains(strings.TrimSpace(lines[j]), "tags") {
						hasTags = true
						break
					}
					if depth <= 0 && j > i {
						break
					}
				}
				if !hasTags {
					findings = append(findings, Finding{
						File: rel, Line: i + 1, Category: "maintainability", Severity: "low",
						Rule: "tf-no-tags", Message: "resource has no tags — makes it hard to track costs and ownership",
						Snippet: trimmed, Confidence: 0.7,
					})
				}
			}

			// Using default VPC
			if strings.Contains(lower, "aws_default_vpc") || strings.Contains(lower, "aws_default_subnet") {
				findings = append(findings, Finding{
					File: rel, Line: i + 1, Category: "security", Severity: "medium",
					Rule: "tf-default-vpc", Message: "using default VPC — create a dedicated VPC for isolation",
					Snippet: trimmed, Confidence: 0.9,
				})
			}

			// Public S3 bucket
			if strings.Contains(lower, "acl") && strings.Contains(lower, "public") {
				findings = append(findings, Finding{
					File: rel, Line: i + 1, Category: "security", Severity: "critical",
					Rule: "tf-public-bucket", Message: "S3 bucket with public ACL — review if intentional",
					Snippet: trimmed, Confidence: 0.85,
				})
			}
		}

		return nil
	})

	// Check for state locking
	backendFile := filepath.Join(dir, "backend.tf")
	if data, err := os.ReadFile(backendFile); err == nil {
		content := string(data)
		if strings.Contains(content, "backend") && !strings.Contains(content, "dynamodb_table") &&
			!strings.Contains(content, "lock") {
			findings = append(findings, Finding{
				File: "backend.tf", Line: 1, Category: "reliability", Severity: "high",
				Rule: "tf-no-state-lock", Message: "Terraform backend without state locking — concurrent applies can corrupt state",
				Confidence: 0.8,
			})
		}
	}

	return findings, nil
}
