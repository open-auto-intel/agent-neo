package wizard

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/open-auto-intel/agent-neo/internal/config"
)

// Options controls wizard behavior.
type Options struct {
	OutputPath string // where to write neo.yaml (default: ./neo.yaml)
	Full       bool   // show all sections including advanced
}

// EnvVarNeeded is an env var the user must set before running.
type EnvVarNeeded struct {
	Name        string
	Description string
}

// Run executes the interactive wizard.
func Run(opts Options) error {
	if opts.OutputPath == "" {
		opts.OutputPath = "neo.yaml"
	}

	p := NewPrompter()

	fmt.Println("Agent Neo v0.1.0 — A.I. Recon")
	fmt.Println("Discovering your environment...")
	fmt.Println()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	disc := Discover(ctx)

	// Print discovery summary
	if len(disc.Tools) > 0 {
		fmt.Printf("  ✓ %d tools detected\n", len(disc.Tools))
	}
	if len(disc.GitRemotes) > 0 {
		host := disc.GitRemotes[0].Host
		if disc.GitHubOrg != "" {
			host = "github.com/" + disc.GitHubOrg
		}
		fmt.Printf("  ✓ %d git remotes (%s)\n", len(disc.GitRemotes), host)
	}
	if len(disc.Services) > 0 {
		fmt.Printf("  ✓ %d services found in parent directory\n", len(disc.Services))
	}
	if len(disc.SSHHosts) > 0 {
		fmt.Printf("  ✓ %d SSH hosts in ~/.ssh/config\n", len(disc.SSHHosts))
	}
	if len(disc.BookmarkURLs) > 0 {
		for _, bm := range disc.BookmarkURLs {
			fmt.Printf("  ✓ %s URL found in %s bookmarks\n", bm.Pattern, bm.Source)
		}
	}
	if len(disc.OllamaModels) > 0 {
		fmt.Printf("  ✓ Ollama: %d models available\n", len(disc.OllamaModels))
	}
	if disc.AWSAccount != "" {
		fmt.Printf("  ✓ AWS account %s (%s)\n", disc.AWSAccount, disc.AWSRegion)
	}
	if disc.GCPProject != "" {
		fmt.Printf("  ✓ GCP project %s\n", disc.GCPProject)
	}
	if disc.AzureSub != "" {
		fmt.Printf("  ✓ Azure subscription %s\n", disc.AzureSub)
	}
	for _, w := range disc.Warnings {
		fmt.Printf("  ⚠ %s\n", w)
	}

	// --- LOCAL SCAN ---
	p.Section("Scanning Local Repos")
	startDir, _ := filepath.Abs("..")
	localRepos := ScanLocalRepos(startDir, 3)
	if len(localRepos) > 0 {
		p.Info("Found %d repos with project markers:", len(localRepos))
		for _, repo := range localRepos {
			details := repo.Language
			if len(repo.Databases) > 0 {
				details += ", " + strings.Join(repo.Databases, "+")
			}
			if repo.DeployMethod != "" {
				details += ", " + repo.DeployMethod
			}
			p.Info("  %s (%s)", repo.Name, details)
		}
	} else {
		p.Info("No local repos found")
	}

	// --- GITHUB CODE SCAN (optional, interactive) ---
	var ghSummary *GitHubScanSummary

	ghAuthenticated := false
	for _, t := range disc.Tools {
		if t.Binary == "gh" && t.AuthOK {
			ghAuthenticated = true
			break
		}
	}

	if ghAuthenticated && disc.GitHubOrg != "" {
		p.Section("GitHub Code Scan")
		if p.AskYN(fmt.Sprintf("Scan repos in %s for infrastructure patterns?", disc.GitHubOrg), true) {
			scanCtx, scanCancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer scanCancel()

			allRepos, err := ListGitHubRepos(scanCtx, disc.GitHubOrg, 200)
			if err != nil {
				p.Info("Could not list repos: %s", err)
			} else {
				orgCount, byLang := BuildOrgMetadata(allRepos)
				p.Info("%d repos in %s (%d active in last 30 days)",
					orgCount, disc.GitHubOrg, countRecent(allRepos, 30))

				selected := PromptRepoSelection(p, allRepos, 20)
				if len(selected) > 0 {
					ghSummary = ScanGitHubRepos(scanCtx, p, disc.GitHubOrg, selected, 200)
					ghSummary.OrgRepoCount = orgCount
					ghSummary.ByLanguage = byLang
					MergeGitHubScan(disc, ghSummary)
					p.Info("Scanned %d repos, used %d API calls", len(ghSummary.Repos), ghSummary.APICallsUsed)
				}
			}
		}
	}

	p.Separator()

	// --- GENERATE INFRA MAP ---
	infraMap := GenerateInfraMap(disc, localRepos, ghSummary)

	// Build config from interactive prompts
	cfg := config.Cfg{}
	var envVars []EnvVarNeeded

	// --- AGENT ---
	p.Section("Agent Identity")
	cfg.Agent.Name, _ = p.Confirm("Name", "neo")
	cfg.Agent.ListenAddr, _ = p.Confirm("Listen address", ":8084")

	levelChoice := p.Choose("Autonomy level", []string{
		"0 — observe only",
		"1 — report (file issues)",
		"2 — investigate (read-only)",
		"3 — propose (fix code, create PRs)",
		"4 — autonomous (auto-merge)",
		"5 — deploy (full autonomy)",
	}, 1)
	cfg.Agent.AutonomyLevel = levelChoice

	cfg.Agent.SweepInterval = 300

	// --- LLM ---
	p.Section("LLM Providers")

	ollamaDefault := disc.OllamaURL
	if ollamaDefault == "" {
		ollamaDefault = "http://localhost:11434"
	}
	cfg.LLM.Ollama.URL, _ = p.Confirm("Ollama URL", ollamaDefault)

	// Pick T1 model
	t1Default := "llama3.1:8b"
	if len(disc.OllamaModels) > 0 {
		// Suggest first small model found
		for _, m := range disc.OllamaModels {
			if strings.Contains(m, "llama") || strings.Contains(m, "qwen") {
				t1Default = m
				break
			}
		}
	}
	cfg.LLM.Ollama.Model, _ = p.Confirm("T1 model (fast, prescreen)", t1Default)

	t2Default := "qwen2.5:14b"
	cfg.LLM.Ollama.FullModel, _ = p.Confirm("T2 model (investigation)", t2Default)

	cfg.LLM.Claude.Enabled = p.AskYN("Enable Claude Code for T3?", false)
	if cfg.LLM.Claude.Enabled {
		cfg.LLM.Claude.Model = "sonnet"
	}

	// --- SOURCE CONTROL ---
	p.Section("Source Control & Issues")

	issueOptions := []string{"GitHub", "GitLab", "Jira", "None"}
	issueDefault := 3 // none
	if disc.GitHubOrg != "" {
		issueDefault = 0
	} else if disc.GitLabURL != "" {
		issueDefault = 1
	} else if disc.JiraURL != "" {
		issueDefault = 2
	}
	issueChoice := p.Choose("Issue tracker", issueOptions, issueDefault)

	switch issueChoice {
	case 0: // GitHub
		cfg.Providers.Issues = "github"
		cfg.GitHub.Owner, _ = p.Confirm("GitHub owner (org or user)", disc.GitHubOrg)
		repo := ""
		if len(disc.GitRemotes) > 0 {
			repo = disc.GitRemotes[0].Repo
		}
		cfg.GitHub.Repo, _ = p.Confirm("GitHub repo", repo)
		cfg.GitHub.Token = p.Secret("GitHub token", "NEO_GITHUB_TOKEN")
		if strings.HasPrefix(cfg.GitHub.Token, "${") {
			envVars = append(envVars, EnvVarNeeded{"NEO_GITHUB_TOKEN", "GitHub personal access token"})
		}
	case 1: // GitLab
		cfg.Providers.Issues = "gitlab"
		cfg.GitLab.URL, _ = p.Confirm("GitLab URL", disc.GitLabURL)
		cfg.GitLab.Token = p.Secret("GitLab token", "NEO_GITLAB_TOKEN")
		if strings.HasPrefix(cfg.GitLab.Token, "${") {
			envVars = append(envVars, EnvVarNeeded{"NEO_GITLAB_TOKEN", "GitLab personal access token"})
		}
	case 2: // Jira
		p.Info("Jira support requires the jira skill template: neo generate")
		cfg.Providers.Issues = "jira"
	}

	// --- OBSERVABILITY ---
	p.Section("Observability")
	cfg.Prometheus.URL, _ = p.Confirm("Prometheus URL", disc.PrometheusURL)
	cfg.Loki.URL, _ = p.Confirm("Loki URL", disc.LokiURL)

	grafDefault := disc.GrafanaURL
	cfg.Grafana.URL, _ = p.Confirm("Grafana URL", grafDefault)
	if cfg.Grafana.URL != "" {
		cfg.Grafana.Token = p.Secret("Grafana token", "GRAFANA_TOKEN")
		if strings.HasPrefix(cfg.Grafana.Token, "${") {
			envVars = append(envVars, EnvVarNeeded{"GRAFANA_TOKEN", "Grafana service account token (Editor role)"})
		}
	}

	// --- SERVICES ---
	if len(disc.Services) > 0 {
		p.Section("Services")
		p.Info("Found %d services in parent directory:", len(disc.Services))

		var serviceLabels []string
		var preSelected []int
		for i, svc := range disc.Services {
			serviceLabels = append(serviceLabels, fmt.Sprintf("%s (%s, %s)", svc.Name, svc.Language, svc.Dir))
			preSelected = append(preSelected, i) // all selected by default
		}

		selected := p.MultiSelect("Include these services?", serviceLabels, preSelected)
		for _, idx := range selected {
			svc := disc.Services[idx]
			cfg.Services = append(cfg.Services, config.ServiceCfg{
				Name: svc.Name,
				Dir:  svc.Dir,
			})
		}
	}

	// --- INFRASTRUCTURE ---
	if len(disc.SSHHosts) > 0 || opts.Full {
		p.Section("Infrastructure")

		if len(disc.SSHHosts) > 0 {
			p.Info("Found %d SSH hosts:", len(disc.SSHHosts))
			for _, h := range disc.SSHHosts {
				p.Info("  %s → %s", h.Name, h.Hostname)
			}
			if p.AskYN("Include these SSH hosts?", true) {
				cfg.Infra.Hosts = make(map[string]string)
				for _, h := range disc.SSHHosts {
					cfg.Infra.Hosts[h.Name] = h.Hostname
				}
				cfg.Infra.SSHUser, _ = p.Confirm("SSH user", "neo")
				cfg.Infra.SSHKey, _ = p.Confirm("SSH key path", "~/.ssh/id_ed25519")
			}
		}
	}

	// --- DEFAULTS ---
	cfg.Providers.State = "sqlite"
	cfg.Providers.ObserveMetrics = "prometheus"
	cfg.Providers.ObserveLogs = "loki"
	cfg.Providers.Alerts = "grafana"
	cfg.Tiers.T2.Enabled = true
	cfg.Tiers.T2.Interval = 900
	cfg.Tiers.T2.MaxIter = 15
	cfg.Tiers.T3.Interval = 3600
	cfg.Tiers.T3.MaxBudget = 5.0

	p.Separator()

	// --- WRITE ---
	yamlData, err := marshalConfig(cfg)
	if err != nil {
		return fmt.Errorf("generate yaml: %w", err)
	}

	// Check for existing file
	if _, err := os.Stat(opts.OutputPath); err == nil {
		if !p.AskYN(fmt.Sprintf("%s already exists — overwrite?", opts.OutputPath), false) {
			fmt.Println("Aborted.")
			return nil
		}
		// Backup
		backup := opts.OutputPath + ".bak"
		os.Rename(opts.OutputPath, backup)
		fmt.Printf("  backed up to %s\n", backup)
	}

	if err := os.WriteFile(opts.OutputPath, yamlData, 0644); err != nil {
		return fmt.Errorf("write %s: %w", opts.OutputPath, err)
	}
	fmt.Printf("  ✓ wrote %s\n", opts.OutputPath)

	// Write infrastructure map
	infraPath := "neo-infra.md"
	if err := os.WriteFile(infraPath, []byte(infraMap), 0644); err != nil {
		fmt.Printf("  ⚠ could not write %s: %v\n", infraPath, err)
	} else {
		fmt.Printf("  ✓ wrote %s (Neo reads this on every investigation)\n", infraPath)
	}

	// --- SUMMARY ---
	fmt.Println()
	if len(envVars) > 0 {
		fmt.Println("Set these environment variables before running:")
		for _, ev := range envVars {
			fmt.Printf("  export %s=\"...\"    # %s\n", ev.Name, ev.Description)
		}
		fmt.Println()
	}

	fmt.Println("Next steps:")
	fmt.Println("  neo recon          # observe your infrastructure")
	fmt.Println("  neo serve          # run as continuous service")
	fmt.Println("  neo help           # all commands")

	return nil
}

func marshalConfig(cfg config.Cfg) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString("# neo.yaml — Agent Neo configuration\n")
	buf.WriteString("# Generated by 'neo init' on " + time.Now().Format("2006-01-02") + "\n")
	buf.WriteString("# Secrets use ${ENV_VAR} syntax — set them in your shell.\n\n")

	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(cfg); err != nil {
		return nil, err
	}
	enc.Close()

	// Clean up empty sections (yaml encodes zero-value structs as empty maps)
	output := buf.String()
	output = cleanEmptySections(output)

	return []byte(output), nil
}

func cleanEmptySections(s string) string {
	lines := strings.Split(s, "\n")
	var result []string
	for i, line := range lines {
		// Skip lines that are just "key: {}" (empty maps/structs)
		trimmed := strings.TrimSpace(line)
		if strings.HasSuffix(trimmed, ": {}") {
			continue
		}
		// Skip lines that are just "key:" followed by nothing useful
		if strings.HasSuffix(trimmed, ":") && i+1 < len(lines) {
			next := strings.TrimSpace(lines[i+1])
			if next == "" || (!strings.HasPrefix(next, " ") && !strings.HasPrefix(next, "-")) {
				continue
			}
		}
		result = append(result, line)
	}
	return strings.Join(result, "\n")
}

// GenerateNEOMD creates a minimal NEO.md for a service.
func GenerateNEOMD(name, language string) string {
	return fmt.Sprintf(`# NEO.md — %s

## Goal
Keep %s healthy and responding.

## Constraints
- Do not modify database schemas without human approval
- Do not restart during business hours without human approval
`, name, name)
}

// ServiceDirsFromConfig extracts absolute paths of service directories.
func ServiceDirsFromConfig(cfg config.Cfg) []string {
	var dirs []string
	for _, svc := range cfg.Services {
		if svc.Dir != "" {
			abs, err := filepath.Abs(svc.Dir)
			if err == nil {
				dirs = append(dirs, abs)
			}
		}
	}
	return dirs
}
