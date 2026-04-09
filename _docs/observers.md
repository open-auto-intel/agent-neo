# Observers

9 observers collect signals from your infrastructure.

| Observer | Source | What |
|----------|--------|------|
| prometheus | Prometheus API | Node up/down, memory, disk, custom PromQL |
| loki | Loki API | ERROR/FATAL spikes, panics |
| systemd | Local systemd | Service up/down |
| grafana | Webhook | Any firing Grafana alert |
| gitlab | GitLab API | Open issues with neo-agent label |
| github | gh CLI | Issues, CI failures, stale PRs, Dependabot |
| sonarqube | SonarQube API | Code quality issues (BLOCKER/CRITICAL/MAJOR) |
| semgrep | semgrep CLI | Static analysis findings (git-change triggered) |
| golangci-lint | golangci-lint CLI | Go linting findings (git-change triggered) |
