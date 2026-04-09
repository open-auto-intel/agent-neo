package wizard

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// DiscoveryResult holds everything found during environment scanning.
type DiscoveryResult struct {
	// Source control
	GitRemotes []GitRemote
	GitHubOrg  string
	GitLabURL  string
	GitLabOrg  string

	// Observability
	PrometheusURL string
	LokiURL       string
	GrafanaURL    string

	// Issue trackers / docs
	JiraURL       string
	ConfluenceURL string

	// Infrastructure
	SSHHosts []SSHHost

	// Cloud
	AWSAccount string
	AWSRegion  string
	GCPProject string
	AzureSub   string

	// Services
	Services []DiscoveredService

	// Tools
	Tools []DetectedTool

	// Bookmarks
	BookmarkURLs []BookmarkMatch

	// Ollama
	OllamaURL    string
	OllamaModels []string

	// Warnings (non-fatal discovery errors)
	Warnings []string
}

// GitRemote is a parsed git remote.
type GitRemote struct {
	Name  string
	URL   string
	Host  string
	Owner string
	Repo  string
}

// SSHHost is a host from ~/.ssh/config.
type SSHHost struct {
	Name     string
	Hostname string
	User     string
}

// DiscoveredService is a project directory with identifiable markers.
type DiscoveredService struct {
	Name     string
	Dir      string
	Language string
	Markers  []string
	Ports    []int
}

// DetectedTool is a CLI tool found on PATH.
type DetectedTool struct {
	Name    string
	Binary  string
	Version string
	AuthOK  bool
}

// Discover runs all discovery checks in parallel.
func Discover(ctx context.Context) *DiscoveryResult {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	r := &DiscoveryResult{}
	var mu sync.Mutex
	warn := func(msg string) {
		mu.Lock()
		r.Warnings = append(r.Warnings, msg)
		mu.Unlock()
	}

	var wg sync.WaitGroup

	// Wave 1: fast, no dependencies
	wg.Add(6)
	go func() { defer wg.Done(); discoverEnvVars(r) }()
	go func() { defer wg.Done(); discoverGitRemotes(ctx, r, warn) }()
	go func() { defer wg.Done(); discoverTools(ctx, r) }()
	go func() { defer wg.Done(); discoverSSHConfig(r, warn) }()
	go func() { defer wg.Done(); discoverBookmarks(r, warn) }()
	go func() { defer wg.Done(); discoverServices(r, warn) }()
	wg.Wait()

	// Wave 2: depends on tool detection
	wg.Add(1)
	go func() { defer wg.Done(); discoverOllama(ctx, r, warn) }()
	if hasToolBinary(r, "aws") {
		wg.Add(1)
		go func() { defer wg.Done(); discoverAWS(ctx, r, warn) }()
	}
	if hasToolBinary(r, "gcloud") {
		wg.Add(1)
		go func() { defer wg.Done(); discoverGCP(ctx, r, warn) }()
	}
	if hasToolBinary(r, "az") {
		wg.Add(1)
		go func() { defer wg.Done(); discoverAzure(ctx, r, warn) }()
	}
	wg.Wait()

	// Merge bookmark discoveries into URL fields
	for _, bm := range r.BookmarkURLs {
		switch bm.Pattern {
		case "grafana":
			if r.GrafanaURL == "" {
				r.GrafanaURL = bm.URL
			}
		case "prometheus":
			if r.PrometheusURL == "" {
				r.PrometheusURL = bm.URL
			}
		case "jira":
			if r.JiraURL == "" {
				r.JiraURL = bm.URL
			}
		case "confluence":
			if r.ConfluenceURL == "" {
				r.ConfluenceURL = bm.URL
			}
		case "loki":
			if r.LokiURL == "" {
				r.LokiURL = bm.URL
			}
		}
	}

	return r
}

func discoverEnvVars(r *DiscoveryResult) {
	envMap := map[string]*string{
		"PROMETHEUS_URL": &r.PrometheusURL,
		"LOKI_URL":       &r.LokiURL,
		"GRAFANA_URL":    &r.GrafanaURL,
		"JIRA_URL":       &r.JiraURL,
		"CONFLUENCE_URL": &r.ConfluenceURL,
		"OLLAMA_URL":     &r.OllamaURL,
		"OLLAMA_HOST":    &r.OllamaURL,
	}
	for env, target := range envMap {
		if v := os.Getenv(env); v != "" && *target == "" {
			*target = v
		}
	}
}

func discoverGitRemotes(ctx context.Context, r *DiscoveryResult, warn func(string)) {
	// Check current dir and parent
	for _, dir := range []string{".", ".."} {
		cmd := exec.CommandContext(ctx, "git", "remote", "-v")
		cmd.Dir = dir
		out, err := cmd.Output()
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(out), "\n") {
			parts := strings.Fields(line)
			if len(parts) < 2 {
				continue
			}
			remote := parseGitRemote(parts[0], parts[1])
			if remote.Host != "" {
				r.GitRemotes = append(r.GitRemotes, remote)
				if strings.Contains(remote.Host, "github.com") && r.GitHubOrg == "" {
					r.GitHubOrg = remote.Owner
				}
				if strings.Contains(remote.Host, "gitlab") {
					if r.GitLabURL == "" {
						r.GitLabURL = "https://" + remote.Host
					}
					if r.GitLabOrg == "" {
						r.GitLabOrg = remote.Owner
					}
				}
			}
		}
	}
}

func parseGitRemote(name, url string) GitRemote {
	r := GitRemote{Name: name, URL: url}
	// SSH: git@github.com:owner/repo.git
	if strings.HasPrefix(url, "git@") {
		url = strings.TrimPrefix(url, "git@")
		parts := strings.SplitN(url, ":", 2)
		if len(parts) == 2 {
			r.Host = parts[0]
			path := strings.TrimSuffix(parts[1], ".git")
			segments := strings.Split(path, "/")
			if len(segments) >= 2 {
				r.Owner = segments[0]
				r.Repo = segments[1]
			}
		}
	}
	// HTTPS: https://github.com/owner/repo.git
	if strings.HasPrefix(url, "https://") || strings.HasPrefix(url, "http://") {
		url = strings.TrimPrefix(strings.TrimPrefix(url, "https://"), "http://")
		parts := strings.SplitN(url, "/", 3)
		if len(parts) >= 3 {
			r.Host = parts[0]
			r.Owner = parts[1]
			r.Repo = strings.TrimSuffix(parts[2], ".git")
		}
	}
	return r
}

func discoverTools(ctx context.Context, r *DiscoveryResult) {
	checks := []struct {
		name   string
		binary string
		args   []string
		auth   []string // separate auth check
	}{
		{"GitHub CLI", "gh", []string{"--version"}, []string{"auth", "status"}},
		{"GitLab CLI", "glab", []string{"--version"}, []string{"auth", "status"}},
		{"Kubernetes", "kubectl", []string{"version", "--client", "--short"}, nil},
		{"AWS CLI", "aws", []string{"--version"}, []string{"sts", "get-caller-identity"}},
		{"GCP CLI", "gcloud", []string{"--version"}, []string{"config", "get-value", "project"}},
		{"Azure CLI", "az", []string{"version"}, []string{"account", "show"}},
		{"Docker", "docker", []string{"--version"}, nil},
		{"Podman", "podman", []string{"--version"}, nil},
		{"Terraform", "terraform", []string{"version"}, nil},
		{"Ansible", "ansible", []string{"--version"}, nil},
		{"Helm", "helm", []string{"version", "--short"}, nil},
		{"Ollama", "ollama", []string{"--version"}, nil},
		{"Go", "go", []string{"version"}, nil},
		{"Node.js", "node", []string{"-v"}, nil},
		{"Python", "python3", []string{"--version"}, nil},
		{"Java", "java", []string{"-version"}, nil},
		{"Rust", "rustc", []string{"--version"}, nil},
		{".NET", "dotnet", []string{"--version"}, nil},
	}

	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, c := range checks {
		c := c
		wg.Add(1)
		go func() {
			defer wg.Done()
			path, err := exec.LookPath(c.binary)
			if err != nil {
				return
			}

			t := DetectedTool{Name: c.name, Binary: c.binary}

			vCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			out, err := exec.CommandContext(vCtx, path, c.args...).CombinedOutput()
			if err == nil {
				t.Version = strings.TrimSpace(strings.Split(string(out), "\n")[0])
			}

			if c.auth != nil {
				aCtx, aCancel := context.WithTimeout(ctx, 5*time.Second)
				defer aCancel()
				if err := exec.CommandContext(aCtx, path, c.auth...).Run(); err == nil {
					t.AuthOK = true
				}
			}

			mu.Lock()
			r.Tools = append(r.Tools, t)
			mu.Unlock()
		}()
	}
	wg.Wait()
}

func discoverSSHConfig(r *DiscoveryResult, warn func(string)) {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}

	data, err := os.ReadFile(filepath.Join(home, ".ssh", "config"))
	if err != nil {
		return
	}

	var current SSHHost
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#") {
			continue
		}

		parts := strings.Fields(line)
		if len(parts) < 2 {
			continue
		}

		key := strings.ToLower(parts[0])
		val := parts[1]

		switch key {
		case "host":
			if current.Name != "" && current.Hostname != "" {
				r.SSHHosts = append(r.SSHHosts, current)
			}
			current = SSHHost{Name: val}
		case "hostname":
			current.Hostname = val
		case "user":
			current.User = val
		}
	}
	if current.Name != "" && current.Hostname != "" {
		r.SSHHosts = append(r.SSHHosts, current)
	}
}

func discoverServices(r *DiscoveryResult, warn func(string)) {
	parentDir := ".."
	entries, err := os.ReadDir(parentDir)
	if err != nil {
		warn("cannot read parent directory: " + err.Error())
		return
	}

	languageMarkers := map[string]string{
		"go.mod":          "Go",
		"package.json":    "Node.js",
		"requirements.txt": "Python",
		"Cargo.toml":      "Rust",
		"pom.xml":         "Java",
		"build.gradle":    "Java",
		"mix.exs":         "Elixir",
		"Gemfile":         "Ruby",
		"Package.swift":   "Swift",
		"*.csproj":        ".NET",
	}

	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}

		dir := filepath.Join(parentDir, entry.Name())
		svc := DiscoveredService{Name: entry.Name(), Dir: dir}

		for marker, lang := range languageMarkers {
			path := filepath.Join(dir, marker)
			if _, err := os.Stat(path); err == nil {
				svc.Markers = append(svc.Markers, marker)
				if svc.Language == "" {
					svc.Language = lang
				}
			}
		}

		// Check for Dockerfile
		if _, err := os.Stat(filepath.Join(dir, "Dockerfile")); err == nil {
			svc.Markers = append(svc.Markers, "Dockerfile")
		}

		if len(svc.Markers) > 0 {
			r.Services = append(r.Services, svc)
		}
	}
}

func discoverOllama(ctx context.Context, r *DiscoveryResult, warn func(string)) {
	if r.OllamaURL == "" {
		// Try default
		cmd := exec.CommandContext(ctx, "curl", "-sf", "http://localhost:11434/api/version")
		if err := cmd.Run(); err == nil {
			r.OllamaURL = "http://localhost:11434"
		}
	}

	if r.OllamaURL == "" {
		return
	}

	// List models
	cmd := exec.CommandContext(ctx, "curl", "-sf", r.OllamaURL+"/api/tags")
	out, err := cmd.Output()
	if err != nil {
		return
	}

	var resp struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if json.Unmarshal(out, &resp) == nil {
		for _, m := range resp.Models {
			r.OllamaModels = append(r.OllamaModels, m.Name)
		}
	}
}

func discoverAWS(ctx context.Context, r *DiscoveryResult, warn func(string)) {
	cmd := exec.CommandContext(ctx, "aws", "sts", "get-caller-identity", "--output", "json")
	out, err := cmd.Output()
	if err != nil {
		return
	}
	var resp struct {
		Account string `json:"Account"`
	}
	if json.Unmarshal(out, &resp) == nil {
		r.AWSAccount = resp.Account
	}
	r.AWSRegion = os.Getenv("AWS_REGION")
	if r.AWSRegion == "" {
		r.AWSRegion = os.Getenv("AWS_DEFAULT_REGION")
	}
}

func discoverGCP(ctx context.Context, r *DiscoveryResult, warn func(string)) {
	cmd := exec.CommandContext(ctx, "gcloud", "config", "get-value", "project")
	out, err := cmd.Output()
	if err != nil {
		return
	}
	r.GCPProject = strings.TrimSpace(string(out))
}

func discoverAzure(ctx context.Context, r *DiscoveryResult, warn func(string)) {
	cmd := exec.CommandContext(ctx, "az", "account", "show", "--output", "json")
	out, err := cmd.Output()
	if err != nil {
		return
	}
	var resp struct {
		Name string `json:"name"`
		ID   string `json:"id"`
	}
	if json.Unmarshal(out, &resp) == nil {
		r.AzureSub = fmt.Sprintf("%s (%s)", resp.Name, resp.ID)
	}
}

func hasToolBinary(r *DiscoveryResult, binary string) bool {
	for _, t := range r.Tools {
		if t.Binary == binary {
			return true
		}
	}
	return false
}
