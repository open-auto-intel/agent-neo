# Configuration

Neo is configured via `neo.yaml`. See [`examples/neo.yaml`](../examples/neo.yaml) for the full annotated reference.

## Sections

### agent
```yaml
agent:
  name: neo
  listen: ":8084"
  autonomy_level: 1     # 0-5
  sweep_interval: 300    # seconds
```

### llm
```yaml
llm:
  ollama:
    url: "http://localhost:11434"
    model: "llama3.1:8b"         # T1
    full_model: "qwen2.5:14b"   # T2
  claude:
    enabled: false
    model: "sonnet"              # T3 fix
    review_model: "opus"         # T3 review
```

### tiers
```yaml
tiers:
  t2:
    enabled: true
    interval: 900
    max_iterations: 15
  t3:
    enabled: false
    interval: 3600
    max_budget_usd: 5.0
    auto_merge: false
```

### providers
```yaml
providers:
  issues: github       # github | gitlab
  state: sqlite        # sqlite | mysql
  notify: webhook      # pushover | webhook
  observe_metrics: prometheus
  observe_logs: loki
  alerts: grafana
  similarity: qdrant
```

### github / gitlab
```yaml
github:
  owner: "my-org"
  repo: "my-platform"

gitlab:
  url: "${GITLAB_URL}"
  token: "${GITLAB_TOKEN}"
  project_id: 1
```

### services
```yaml
services:
  - name: "api"
    dir: "../api"
    systemd_unit: "api"
    ports: [8080]
```

### infra
```yaml
infra:
  ssh_user: "neo"
  ssh_key: "~/.ssh/neo-key"
  hosts:
    web-1: "10.0.0.10"
    db-1: "10.0.0.20"
```

### safety
```yaml
safety:
  human_required:
    services: ["database"]
    actions: ["schema_change", "deploy"]
  autonomous:
    services: ["staging-*"]
```

### enterprise
```yaml
enterprise:
  enabled: true
  role: coordinator    # coordinator | worker
  worker_id: "team-a"
  scope:
    repos: ["api-*"]
    hosts: ["app-1"]
    labels: ["team-a"]
  budgets:
    global_daily_usd: 500
    per_investigation_usd: 5
  throttle:
    max_concurrent_workers: 10
    max_investigations_per_hour: 50
```

## Secrets

Use `${ENV_VAR}` syntax in YAML. Or `NEO_*` env var overrides:

| Env Var | What |
|---------|------|
| `NEO_GITLAB_TOKEN` | GitLab PAT |
| `NEO_GITHUB_TOKEN` | GitHub token |
| `NEO_DB_PASS` | MySQL password |
| `NEO_PUSHOVER_TOKEN` | Pushover API token |
| `NEO_PUSHOVER_USER` | Pushover user key |

## Autonomy Levels

| Level | Name | Capabilities |
|:---:|---|---|
| 0 | observe | Observe only |
| 1 | report | + file issues |
| 2 | investigate | + T3 read-only investigation |
| 3 | propose | + fix code + create PRs |
| 4 | autonomous | + auto-merge |
| 5 | deploy | + deploy + verify + rollback |
