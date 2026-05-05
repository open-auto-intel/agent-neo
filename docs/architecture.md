# agent-neo — Architecture Spec
# github.com/open-auto-intel/agent-neo

## Vision

Neo is an autonomous AI SRE agent that plugs into any monorepo. You give it a `neo.yaml` manifest describing your environment (VCS, CI, alerts, metrics, chat, cloud), and Claude Code builds out the integrations. Neo observes, investigates, files issues, creates PRs, deploys fixes, and learns — regardless of whether your stack is GitLab+Pushover+systemd or GitHub+PagerDuty+Lambda.

## Repository Structure

```
agent-neo/
├── neo.yaml                    # Bootstrap manifest — describes YOUR environment
├── cmd/agent-neo/main.go             # Entry point — reads neo.yaml, wires providers
├── internal/
│   ├── core/                   # Universal, never changes per environment
│   │   ├── coordinator.go      # Main event loop, tier scheduling, signal pipeline
│   │   ├── subagent.go         # Sub-agent runner (3 iter, focused tools)
│   │   ├── patterns.go         # Self-learning pattern library (JSON in service manifests)
│   │   ├── severity.go         # Deterministic severity mapping
│   │   ├── diffing.go          # Signal fingerprinting + diff
│   │   ├── training.go         # Training data collection (pluggable vector store)
│   │   ├── learner.go          # Learn from closures, @neo commands
│   │   └── types.go            # Signal, Incident, Pattern, ToolCallRecord
│   │
│   ├── provider/               # Provider interfaces — one impl per integration
│   │   ├── provider.go         # Interface definitions
│   │   ├── vcs/                # Version control + issues + PRs
│   │   │   ├── github/         # GitHub: issues, PRs, webhooks, Actions
│   │   │   ├── gitlab/         # GitLab: issues, MRs, webhooks, CI
│   │   │   └── bitbucket/      # (future)
│   │   ├── issues/             # Issue trackers (when separate from VCS)
│   │   │   ├── jira/           # Jira: create/update/transition issues
│   │   │   └── linear/         # (future)
│   │   ├── alerts/             # Alert/notification sinks
│   │   │   ├── pagerduty/      # PagerDuty: incidents, escalations
│   │   │   ├── opsgenie/       # (future)
│   │   │   ├── slack/          # Slack: webhook notifications
│   │   │   └── pushover/       # Pushover: mobile alerts
│   │   ├── metrics/            # Metric sources
│   │   │   ├── prometheus/     # Prometheus: PromQL queries
│   │   │   ├── cloudwatch/     # AWS CloudWatch metrics
│   │   │   ├── datadog/        # (future)
│   │   │   └── pushgateway/    # Pushgateway: push metrics
│   │   ├── logs/               # Log sources
│   │   │   ├── loki/           # Grafana Loki: LogQL
│   │   │   ├── cloudwatch/     # CloudWatch Logs
│   │   │   └── datadog/        # (future)
│   │   ├── deploy/             # Deployment triggers
│   │   │   ├── jenkins/        # Jenkins: trigger builds
│   │   │   ├── github_actions/ # GitHub Actions: trigger workflows
│   │   │   ├── gitlab_ci/      # GitLab CI: trigger pipelines
│   │   │   └── cloudformation/ # AWS CFN: stack updates
│   │   ├── chat/               # Chat integrations
│   │   │   ├── slack/          # Slack: bot messages, threads
│   │   │   └── teams/          # (future)
│   │   ├── dashboards/         # Dashboard management
│   │   │   └── grafana/        # Grafana: alerts, dashboards, datasources
│   │   ├── infra/              # Infrastructure access
│   │   │   ├── ssh/            # SSH: whitelisted commands on hosts
│   │   │   ├── aws/            # AWS SDK: Lambda, ECS, EC2, RDS
│   │   │   ├── gce/            # GCP Compute Engine: instances, health checks
│   │   │   ├── cloudfoundry/   # CF: apps, spaces, service bindings, logs
│   │   │   ├── runpod/         # RunPod: serverless GPU pods, endpoints
│   │   │   └── k8s/            # Kubernetes: kubectl commands
│   │   └── llm/                # LLM backends
│   │       ├── ollama/         # Self-hosted Ollama (beast, sage)
│   │       ├── anthropic/      # Claude API
│   │       ├── openai/         # OpenAI API (+ compatible endpoints)
│   │       ├── claudecode/     # Claude Code CLI
│   │       ├── nvidia/         # NVIDIA NIM (integrate.api.nvidia.com)
│   │       ├── sambanova/      # SambaNova Cloud (api.sambanova.ai)
│   │       ├── mistral/        # Mistral AI (api.mistral.ai)
│   │       ├── huggingface/    # HuggingFace Inference API
│   │       ├── github_models/  # GitHub Models (models.inference.ai.azure.com)
│   │       └── cloudflare/     # Cloudflare Workers AI
│   │
│   ├── skill/                  # Skill framework
│   │   ├── skill.go            # Skill interface + Registry
│   │   └── builtin/            # Auto-generated skills from providers
│   │
│   └── manifest/               # neo.yaml parser + validator
│       ├── manifest.go         # Parse neo.yaml → typed config
│       └── bootstrap.go        # Wire providers from manifest
│
├── service.yaml                # Per-service manifest (replaces NEO.md)
└── patterns/                   # Learned patterns (git-tracked, per-service)
    ├── user-service.json
    └── order-api.json
```

## neo.yaml — The Bootstrap Manifest

```yaml
# neo.yaml — Everything Claude Code needs to build Neo for your environment

neo:
  name: "neo-agent"
  version: "1.0.0"

# === Where does code live? ===
vcs:
  provider: github              # github | gitlab | bitbucket
  org: "acme-corp"
  token_env: "GITHUB_TOKEN"     # env var name, never the actual secret
  bot_user: "neo-bot"           # Neo's own account
  default_branch: "main"

# === Where are issues tracked? ===
issues:
  provider: jira                # jira | github | gitlab | linear
  url: "https://acme.atlassian.net"
  token_env: "JIRA_TOKEN"
  project: "OPS"
  labels:
    agent: "neo-agent"
    tier2: "neo-t2-investigated"
    tier2_fix: "neo-t2-fix"
    tier3_reviewed: "neo-t3-reviewed"

# === Who gets paged? ===
alerts:
  provider: pagerduty           # pagerduty | opsgenie | pushover | slack
  token_env: "PD_TOKEN"
  escalation_policy: "default"
  # Severity mapping: Neo's P0-P6 → provider-specific urgency
  severity_map:
    P0: critical                # pages immediately
    P1: critical
    P2: high
    P3: low
    P4: info                    # no page, just log
    P5: info
    P6: info

# === Where do metrics come from? ===
metrics:
  - provider: prometheus
    url_env: "PROMETHEUS_URL"   # or url: "http://prometheus:9090"
    neo_can: read
  - provider: cloudwatch
    region: "us-east-1"
    neo_can: read
  - provider: pushgateway
    url: "http://pushgateway:9091"
    neo_can: read_write
    metric_prefix: "neo_"      # Neo's metrics must start with this

# === Where do logs come from? ===
logs:
  provider: loki                # loki | cloudwatch | datadog
  url_env: "LOKI_URL"

# === How are things deployed? ===
deploy:
  provider: jenkins             # jenkins | github_actions | gitlab_ci
  url: "https://jenkins.acme.com"
  token_env: "JENKINS_TOKEN"
  # Per-service deploy config lives in service.yaml

# === Dashboard management ===
dashboards:
  provider: grafana
  url_env: "GRAFANA_URL"
  token_env: "GRAFANA_TOKEN"
  role: "Editor"

# === Chat / notifications ===
chat:
  provider: slack
  webhook_env: "SLACK_WEBHOOK"
  channel: "#neo-alerts"
  # Optional: separate channels per severity
  channels:
    critical: "#incidents"
    normal: "#neo-alerts"

# === Infrastructure access ===
infra:
  type: cloud                   # cloud | bare_metal | hybrid
  provider: aws                 # aws | gcp | azure | cloudfoundry | runpod | ssh
  region: "us-east-1"
  # For GCP:
  # provider: gce
  # project: "acme-prod"
  # zone: "us-central1-a"
  # For Cloud Foundry:
  # provider: cloudfoundry
  # api: "https://api.cf.acme.com"
  # org: "acme"
  # space: "production"
  # token_env: "CF_TOKEN"
  # For bare_metal / hybrid:
  # provider: ssh
  # user: "neo"
  # key_path: "/home/agent-neo/.ssh/id_ed25519"
  # hosts:
  #   web1: "10.0.0.1"
  #   web2: "10.0.0.2"

# === LLM backends (tiered) ===
# Providers: ollama | anthropic | openai | claude_code | nvidia | sambanova | mistral | huggingface | github_models | cloudflare
# All cloud providers use OpenAI-compatible /v1/chat/completions (except claude_code which shells out)
llm:
  tier1:                        # Fast triage (runs every 5 min, must be fast)
    provider: ollama
    url: "http://localhost:11434"
    model: "qwen3.5:latest"
  tier2:                        # Deep investigation (sub-agents, tool-use)
    provider: ollama
    url: "http://gpu-host:11434"
    model: "qwen3-coder:30b"
  tier3:                        # Code review + escalation
    provider: claude_code       # or anthropic (API)
    model: "opus"
    enabled: false              # flip when ready
  # Optional: round-robin cloud providers for fallback/scaling
  cloud_providers:
    - name: nvidia
      provider: openai_compatible
      url: "https://integrate.api.nvidia.com/v1"
      token_env: "NVIDIA_API_KEY"
      model: "meta/llama-3.3-70b-instruct"
      enabled: false
    - name: sambanova
      provider: openai_compatible
      url: "https://api.sambanova.ai/v1"
      token_env: "SAMBANOVA_API_KEY"
      model: "Meta-Llama-3.3-70B-Instruct"
      enabled: false
    - name: mistral
      provider: openai_compatible
      url: "https://api.mistral.ai/v1"
      token_env: "MISTRAL_API_KEY"
      model: "mistral-large-latest"
      enabled: false
    - name: huggingface
      provider: openai_compatible
      url: "https://api-inference.huggingface.co/v1"
      token_env: "HF_TOKEN"
      model: "meta-llama/Llama-3.3-70B-Instruct"
      enabled: false
    - name: github_models
      provider: openai_compatible
      url: "https://models.inference.ai.azure.com"
      token_env: "GITHUB_TOKEN"
      model: "Meta-Llama-3.3-70B-Instruct"
      enabled: false
    - name: cloudflare
      provider: openai_compatible
      url: "https://api.cloudflare.com/client/v4/accounts/{account_id}/ai/v1"
      token_env: "CF_AI_TOKEN"
      model: "@cf/meta/llama-3.3-70b-instruct-fp8-fast"
      enabled: false

# === Vector store (for dedup + training data) ===
vector_store:
  provider: qdrant              # qdrant | pinecone | pgvector
  url: "http://localhost:6333"
  embed_url: "http://localhost:8090"
  collections:
    dedup: "neo_dedup"
    training: "neo_training"
    knowledge: "neo_knowledge"

# === Operating mode ===
mode:
  noop: true                    # observe + file issues only
  auto_merge: false             # T3 auto-merges approved PRs
  sweep_interval: 300           # T1 every 5 min (wall-clock aligned)
  tier2_interval: 900           # T2 every 15 min
  tier3_interval: 3600          # T3 every 60 min

# === Metric safety rules (universal) ===
metric_rules:
  prefix: "neo_"
  name_format: "snake_case"
  forbidden_label_values:
    - timestamps
    - ip_addresses
    - error_messages
    - user_ids
    - request_ids
  max_label_cardinality: 20     # any label with >20 values = probably dynamic
```

## service.yaml — Per-Service Manifest (replaces NEO.md)

Lives in each service directory. Describes what Neo needs to know about ONE service.

```yaml
# user-service/service.yaml

service:
  name: "user-service"
  repo: "acme-corp/user-service"
  language: "python"
  framework: "fastapi"

runtime:
  type: lambda                  # lambda | ecs | k8s | systemd | docker | gce | cf_app | runpod
  region: "us-east-1"
  function_name: "user-service-prod"
  health_check: "/health"

deploy:
  pipeline: "user-service-deploy"  # Jenkins job name / GH Actions workflow
  rollback_strategy: "previous_version"  # or "git_revert"
  # Signals that indicate a bad deploy:
  canary_signals:
    - metric: "http_5xx_rate"
      threshold: "> 0.01"       # >1% error rate = bad deploy
    - metric: "p99_latency_ms"
      threshold: "> 500"

# What Neo should monitor for this service
observe:
  metrics:
    - "http_requests_total"
    - "http_request_duration_seconds"
    - "http_5xx_total"
  log_queries:
    - '{service="user-service"} |= "ERROR"'
    - '{service="user-service"} |= "FATAL"'
  health_endpoints:
    - url: "https://api.acme.com/users/health"
      interval: "60s"
      timeout: "5s"

# Safety gates — what Neo must NEVER do without human approval
safety:
  - "database migrations"
  - "IAM/permission changes"
  - "payment processing code"
  - "PII handling code"

# Known operational patterns (starts empty, Neo fills these)
patterns: []
```

## Provider Interface — What Each Integration Must Implement

```go
// provider.go — Universal interfaces

// VCS provides version control operations.
type VCS interface {
    CreateBranch(ctx context.Context, repo, branch, from string) error
    CreatePR(ctx context.Context, repo, title, body, branch, target string, labels []string) (PR, error)
    MergePR(ctx context.Context, repo string, prID int) error
    GetDiff(ctx context.Context, repo string, prID int) (string, error)
    ListOpenPRs(ctx context.Context, repo string, labels []string) ([]PR, error)
}

// IssueTracker provides issue management.
type IssueTracker interface {
    CreateIssue(ctx context.Context, title, body string, labels []string) (Issue, error)
    CloseIssue(ctx context.Context, id string, comment string) error
    CommentOnIssue(ctx context.Context, id string, comment string) error
    ListOpenIssues(ctx context.Context, labels, excludeLabels []string) ([]Issue, error)
    AddLabel(ctx context.Context, id string, label string) error
    GetIssue(ctx context.Context, id string) (Issue, error)
    GetComments(ctx context.Context, id string, since int) ([]Comment, error)
}

// Alerter sends notifications.
type Alerter interface {
    Alert(ctx context.Context, severity, title, body string) error
    Notify(ctx context.Context, title, body string) error // non-urgent
}

// MetricSource reads metrics.
type MetricSource interface {
    Query(ctx context.Context, query string) ([]MetricResult, error)
    RangeQuery(ctx context.Context, query string, start, end time.Time, step time.Duration) ([]MetricResult, error)
}

// MetricWriter pushes metrics (not all sources support this).
type MetricWriter interface {
    Push(ctx context.Context, name string, value float64, labels map[string]string) error
    Delete(ctx context.Context, name string) error
}

// LogSource queries logs.
type LogSource interface {
    Query(ctx context.Context, query string, start, end time.Time, limit int) ([]LogEntry, error)
}

// Deployer triggers deployments.
type Deployer interface {
    Deploy(ctx context.Context, service, version string) error
    Rollback(ctx context.Context, service, toVersion string) error
    Status(ctx context.Context, service string) (DeployStatus, error)
}

// DashboardManager manages alert rules.
type DashboardManager interface {
    ListAlertRules(ctx context.Context) ([]AlertRule, error)
    CreateAlertRule(ctx context.Context, rule AlertRule) error
    UpdateAlertRule(ctx context.Context, id string, rule AlertRule) error
}

// InfraAccess provides infrastructure operations.
type InfraAccess interface {
    Exec(ctx context.Context, target, command string) (string, error)
    GetServiceStatus(ctx context.Context, service string) (ServiceStatus, error)
    GetResourceUsage(ctx context.Context, target string) (ResourceUsage, error)
}
```

## Bootstrap Flow — What Claude Code Does

When you run Claude Code in a repo with `neo.yaml`:

```
1. Claude reads neo.yaml
2. For each provider, checks if an implementation exists in provider/
3. If missing: generates the implementation from the interface + provider docs
   - "I see issues.provider=jira, but no provider/issues/jira/ exists. Building it."
   - Creates jira.go implementing IssueTracker interface
   - Uses Jira REST API v3 based on the url and token_env
4. Reads each service.yaml to understand what to observe
5. Generates observer configs from service.yaml observe blocks
6. Creates pattern files (empty initially — Neo learns them)
7. Wires everything in main.go based on neo.yaml
8. Builds, tests, deploys
```

The skeleton repo ships with:
- `internal/core/` — complete, universal, never changes
- `internal/provider/provider.go` — interfaces only
- `internal/provider/prometheus/` — reference implementation
- `internal/provider/grafana/` — reference implementation
- `neo.yaml.example` — annotated template
- `service.yaml.example` — annotated template

Claude Code fills in the rest based on your specific stack.

## What's Portable (from Swizzley) vs What's Generated

| Component | Portable | Generated |
|-----------|----------|-----------|
| Coordinator (event loop, tier scheduling) | ✓ | |
| Sub-agent runner | ✓ | |
| Pattern library (JSON format, Apply, Match, Learn) | ✓ | |
| Signal diffing | ✓ | |
| Training data collection | ✓ | |
| Severity mapping framework | ✓ | |
| Evidence validation | ✓ | |
| Skill interface | ✓ | |
| GitHub provider | | ✓ (from neo.yaml) |
| Jira provider | | ✓ (from neo.yaml) |
| PagerDuty provider | | ✓ (from neo.yaml) |
| AWS/Lambda observer | | ✓ (from service.yaml) |
| Jenkins deployer | | ✓ (from neo.yaml) |
| Prometheus provider | ✓ (reference) | |
| Grafana provider | ✓ (reference) | |
| SSH provider | ✓ (reference) | |

## Repository

**GitHub:** `github.com/open-auto-intel/agent-neo`
**Module:** `github.com/open-auto-intel/agent-neo`
**License:** TBD
