package wizard

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// GitHubRepo is metadata from `gh repo list`.
type GitHubRepo struct {
	Name            string `json:"name"`
	FullName        string `json:"nameWithOwner"`
	PrimaryLanguage string `json:"primaryLanguage"`
	Description     string `json:"description"`
	IsArchived      bool   `json:"isArchived"`
	IsFork          bool   `json:"isFork"`
	PushedAt        string `json:"pushedAt"`
}

// GitHubScanResult holds infrastructure signals from a single repo.
type GitHubScanResult struct {
	Repo         string
	Language     string
	Databases    []string
	Queues       []string
	InfraURLs    map[string]string
	DeployMethod string
	Ports        []int
	CIWorkflows  []string
}

// GitHubScanSummary aggregates results across scanned repos.
type GitHubScanSummary struct {
	Repos        []GitHubScanResult
	OrgRepoCount int               // total repos in org (metadata)
	ByLanguage   map[string]int    // language → count (all repos, not just scanned)
	APICallsUsed int
}

// APIBudget tracks GitHub API calls.
type APIBudget struct {
	mu    sync.Mutex
	used  int
	limit int
}

func NewAPIBudget(limit int) *APIBudget {
	return &APIBudget{limit: limit}
}

func (b *APIBudget) Use() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.used >= b.limit {
		return false
	}
	b.used++
	return true
}

func (b *APIBudget) Used() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.used
}

// ListGitHubRepos fetches repo metadata for an org/user.
func ListGitHubRepos(ctx context.Context, org string, limit int) ([]GitHubRepo, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "gh", "repo", "list", org,
		"--json", "name,nameWithOwner,primaryLanguage,description,isArchived,isFork,pushedAt",
		"--limit", fmt.Sprintf("%d", limit),
		"--sort", "pushed")

	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("gh repo list: %w", err)
	}

	var repos []GitHubRepo
	if err := json.Unmarshal(out, &repos); err != nil {
		return nil, fmt.Errorf("parse repos: %w", err)
	}

	// Filter out archived and forks
	var filtered []GitHubRepo
	for _, r := range repos {
		if !r.IsArchived && !r.IsFork {
			filtered = append(filtered, r)
		}
	}

	return filtered, nil
}

// BuildOrgMetadata creates a language breakdown from the full repo list.
func BuildOrgMetadata(repos []GitHubRepo) (int, map[string]int) {
	byLang := make(map[string]int)
	for _, r := range repos {
		lang := r.PrimaryLanguage
		if lang == "" {
			lang = "Other"
		}
		byLang[lang]++
	}
	return len(repos), byLang
}

// PromptRepoSelection presents repos for user selection.
func PromptRepoSelection(p *Prompter, repos []GitHubRepo, maxDefault int) []GitHubRepo {
	if len(repos) == 0 {
		return nil
	}

	// Build labels
	var labels []string
	var preSelected []int
	cutoff := time.Now().Add(-30 * 24 * time.Hour)

	for i, r := range repos {
		lang := r.PrimaryLanguage
		if lang == "" {
			lang = "?"
		}
		desc := r.Description
		if len(desc) > 50 {
			desc = desc[:50] + "..."
		}
		if desc == "" {
			desc = "(no description)"
		}
		labels = append(labels, fmt.Sprintf("%s (%s) — %s", r.Name, lang, desc))

		// Pre-select recently pushed repos
		if i < maxDefault {
			pushedAt, _ := time.Parse(time.RFC3339, r.PushedAt)
			if pushedAt.After(cutoff) {
				preSelected = append(preSelected, i)
			}
		}
	}

	// If nothing was recent, pre-select first N
	if len(preSelected) == 0 && len(repos) > 0 {
		for i := 0; i < maxDefault && i < len(repos); i++ {
			preSelected = append(preSelected, i)
		}
	}

	selected := p.MultiSelect("Select repos to deep-scan", labels, preSelected)

	var result []GitHubRepo
	for _, idx := range selected {
		if idx < len(repos) {
			result = append(result, repos[idx])
		}
	}
	return result
}

// ScanGitHubRepos scans selected repos in parallel for infrastructure signals.
func ScanGitHubRepos(ctx context.Context, p *Prompter, org string, repos []GitHubRepo, budget int) *GitHubScanSummary {
	b := NewAPIBudget(budget)
	summary := &GitHubScanSummary{}

	sem := make(chan struct{}, 3) // max 3 concurrent
	var mu sync.Mutex
	var wg sync.WaitGroup

	for i, repo := range repos {
		if !b.Use() {
			p.Info("API budget reached after %d/%d repos", i, len(repos))
			break
		}

		wg.Add(1)
		go func(repo GitHubRepo, idx int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			result := scanGitHubRepo(ctx, org, repo, b)

			mu.Lock()
			summary.Repos = append(summary.Repos, result)
			mu.Unlock()

			fmt.Printf("\r  Scanning... %d/%d (%s)          ", idx+1, len(repos), repo.Name)
		}(repo, i)
	}
	wg.Wait()
	fmt.Println()

	summary.APICallsUsed = b.Used()
	return summary
}

func scanGitHubRepo(ctx context.Context, org string, repo GitHubRepo, budget *APIBudget) GitHubScanResult {
	result := GitHubScanResult{
		Repo:      repo.Name,
		Language:  repo.PrimaryLanguage,
		InfraURLs: make(map[string]string),
	}

	owner := org
	fullName := owner + "/" + repo.Name

	// Tier 1: docker-compose
	for _, name := range []string{"docker-compose.yml", "docker-compose.yaml"} {
		if !budget.Use() {
			return result
		}
		content := ghReadFile(ctx, fullName, name)
		if content != "" {
			result.DeployMethod = "docker-compose"
			dbs, queues, urls, ports := extractInfraFromCompose(content)
			result.Databases = append(result.Databases, dbs...)
			result.Queues = append(result.Queues, queues...)
			result.Ports = append(result.Ports, ports...)
			for k, v := range urls {
				result.InfraURLs[k] = v
			}
			break
		}
	}

	// Tier 1: Dockerfile
	if budget.Use() {
		if content := ghReadFile(ctx, fullName, "Dockerfile"); content != "" {
			if result.DeployMethod == "" {
				result.DeployMethod = "dockerfile"
			}
		}
	}

	// Tier 1: CI workflows
	if budget.Use() {
		if files := ghListDir(ctx, fullName, ".github/workflows"); len(files) > 0 {
			result.DeployMethod = "github-actions"
			result.CIWorkflows = files
		}
	}

	// Tier 2: .env.example
	if budget.Use() {
		if content := ghReadFile(ctx, fullName, ".env.example"); content != "" {
			urls := extractInfraFromEnv(content)
			for k, v := range urls {
				if _, exists := result.InfraURLs[k]; !exists {
					result.InfraURLs[k] = v
				}
			}
		}
	}

	// Tier 3: terraform directory
	if budget.Use() {
		if files := ghListDir(ctx, fullName, "terraform"); len(files) > 0 {
			for _, f := range files {
				if strings.HasSuffix(f, ".tf") && budget.Use() {
					content := ghReadFile(ctx, fullName, "terraform/"+f)
					resources := extractInfraFromTerraform(content)
					for _, r := range resources {
						if isDatabase(r) {
							result.Databases = appendUnique(result.Databases, terraformResourceToType(r))
						}
					}
				}
			}
		}
	}

	return result
}

// ghReadFile reads a file from a GitHub repo via `gh api`. Returns empty string if not found.
func ghReadFile(ctx context.Context, fullName, path string) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "gh", "api",
		fmt.Sprintf("repos/%s/contents/%s", fullName, path),
		"--jq", ".content")

	out, err := cmd.Output()
	if err != nil {
		return ""
	}

	// Base64 decode
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(out)))
	if err != nil {
		return ""
	}
	return string(decoded)
}

// ghListDir lists files in a directory of a repo. Returns filenames.
func ghListDir(ctx context.Context, fullName, path string) []string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "gh", "api",
		fmt.Sprintf("repos/%s/contents/%s", fullName, path),
		"--jq", ".[].name")

	out, err := cmd.Output()
	if err != nil {
		return nil
	}

	var files []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line != "" {
			files = append(files, line)
		}
	}
	return files
}

// countRecent counts repos pushed within the last N days.
func countRecent(repos []GitHubRepo, days int) int {
	cutoff := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	count := 0
	for _, r := range repos {
		pushed, _ := time.Parse(time.RFC3339, r.PushedAt)
		if pushed.After(cutoff) {
			count++
		}
	}
	return count
}

// MergeGitHubScan applies scan results to the DiscoveryResult.
func MergeGitHubScan(disc *DiscoveryResult, summary *GitHubScanSummary) {
	for _, repo := range summary.Repos {
		// Add as discovered service if not already found locally
		found := false
		for _, svc := range disc.Services {
			if svc.Name == repo.Repo {
				found = true
				break
			}
		}
		if !found {
			disc.Services = append(disc.Services, DiscoveredService{
				Name:     repo.Repo,
				Language: repo.Language,
				Ports:    repo.Ports,
			})
		}

		// Merge infrastructure URLs
		for key, url := range repo.InfraURLs {
			switch key {
			case "prometheus":
				if disc.PrometheusURL == "" {
					disc.PrometheusURL = url
				}
			case "grafana":
				if disc.GrafanaURL == "" {
					disc.GrafanaURL = url
				}
			case "loki":
				if disc.LokiURL == "" {
					disc.LokiURL = url
				}
			}
		}
	}
}
