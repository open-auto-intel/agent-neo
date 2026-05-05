package main

import (
	"context"
	"log"
	"os"
	"path/filepath"

	"github.com/open-auto-intel/agent-neo/internal/config"
	"github.com/open-auto-intel/agent-neo/internal/observer"
	githubobs "github.com/open-auto-intel/agent-neo/internal/observer/github"
	gitlabobs "github.com/open-auto-intel/agent-neo/internal/observer/gitlab"
	lokiobs "github.com/open-auto-intel/agent-neo/internal/observer/loki"
	promobs "github.com/open-auto-intel/agent-neo/internal/observer/prometheus"
	sysobs "github.com/open-auto-intel/agent-neo/internal/observer/systemd"
)

// loadConfig loads neo.yaml from the given path, or auto-discovers it.
func loadConfig(configPath string) config.Cfg {
	if configPath == "" {
		// Try local first, then XDG
		if _, err := os.Stat("neo.yaml"); err == nil {
			configPath = "neo.yaml"
		} else {
			xdg := os.Getenv("XDG_CONFIG_HOME")
			if xdg == "" {
				home, _ := os.UserHomeDir()
				xdg = filepath.Join(home, ".config")
			}
			xdgPath := filepath.Join(xdg, "neo", "neo.yaml")
			if _, err := os.Stat(xdgPath); err == nil {
				configPath = xdgPath
			}
		}
	}
	return config.Load(configPath)
}

// buildObservers creates all configured observers from the config.
func buildObservers(cfg config.Cfg) []observer.Observer {
	var observers []observer.Observer

	if cfg.Prometheus.URL != "" {
		observers = append(observers, promobs.New(cfg.Prometheus.URL))
	}

	if cfg.Loki.URL != "" {
		var services []string
		for _, svc := range cfg.Services {
			services = append(services, svc.Name)
		}
		observers = append(observers, lokiobs.New(cfg.Loki.URL, services...))
	}

	var checks []sysobs.ServiceCheck
	for _, svc := range cfg.Services {
		if svc.SystemdUnit != "" {
			checks = append(checks, sysobs.ServiceCheck{Unit: svc.SystemdUnit})
		}
	}
	if len(checks) > 0 {
		observers = append(observers, sysobs.New(checks))
	}

	if cfg.GitLab.Token != "" {
		observers = append(observers, gitlabobs.New(cfg.GitLab.URL, cfg.GitLab.Token, cfg.GitLab.ProjectID))
	}

	if cfg.GitHub.Owner != "" && cfg.GitHub.Repo != "" {
		obs := githubobs.New(cfg.GitHub.Owner, cfg.GitHub.Repo, "neo-agent")
		if obs.Healthy(context.Background()) {
			observers = append(observers, obs)
		} else {
			log.Printf("WARN: github observer: gh CLI not authenticated — run 'gh auth login'")
		}
	}

	return observers
}
