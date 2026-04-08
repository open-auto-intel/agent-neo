<div align="center">

# agent-neo

**Autonomous AI SRE that learns your system and fixes it.**

[![Apache 2.0](https://img.shields.io/badge/license-Apache%202.0-blue.svg)](LICENSE)
[![Go](https://img.shields.io/badge/Go-1.22+-00ADD8.svg)](https://go.dev)
[![Written by AI](https://img.shields.io/badge/written%20by-AI-8A2BE2.svg)](#written-by-ai)

*Drop a manifest into your monorepo. Claude Code builds the integrations. Neo observes, investigates, fixes, and learns.*

[Website](https://open-ai.org) | [Architecture](#architecture) | [Quick Start](#quick-start) | [neo.yaml Reference](#neoyaml-reference)

</div>

---

## What is agent-neo?

agent-neo is a portable, self-learning AI SRE agent that plugs into any infrastructure. You describe your environment in a `neo.yaml` manifest — your VCS, issue tracker, CI/CD, metrics, alerts, cloud provider — and Claude Code generates the integrations. Neo then:

- **Observes** your system through metrics, logs, and alerts
- **Investigates** anomalies using focused sub-agents with whitelisted tools
- **Files issues** with deterministic titles and full investigation transcripts
- **Creates PRs** with code fixes, reviewed by a higher-tier model
- **Learns** from every resolution — patterns are stored as data, not code
- **Fills observability gaps** by creating metrics and alert rules
- **Trains itself** — every interaction becomes fine-tuning data

## Architecture

```
Signals → Pattern Library → Signal Diff → Sub-Agent Investigation → Evidence Validation → Issue/PR

           T1 (fast, 5min)          T2 (deep, 15min)              T3 (code, 60min)
           qwen3.5 / small          qwen3-coder / medium          Claude / large
           observe + triage         sub-agent investigation       code review + fix
           file issues              create PRs                    auto-merge (optional)
```

### Three Tiers, Serialized

| Tier | Model | Interval | Role |
|------|-------|----------|------|
| **T1** | Small/fast (qwen3.5, Haiku) | 5 min | Observe signals, apply patterns, file issues |
| **T2** | Medium/capable (qwen3-coder, Sonnet) | 15 min | Focused sub-agent investigation, code fix PRs |
| **T3** | Large/powerful (Claude Opus, GPT-4) | 60 min | Code review, deep investigation, auto-merge |

Only one tier runs at a time. Wall-clock aligned (restart-resilient).

### Self-Learning Pattern Engine

Neo starts with zero knowledge. As it investigates signals and you close issues, it learns:

```
Signal arrives → No pattern match → LLM investigates → Issue filed
                                                          ↓
Issue closed → Neo extracts pattern → Writes to patterns.json
                                                          ↓
Same signal arrives → Pattern match → Handled deterministically (no LLM)
```

Patterns are JSON files tracked in git. Every pattern links back to the issue that taught it.

### Sub-Agent Investigation (T2)

T2 does NOT use a monolithic LLM conversation. It dispatches focused sub-agents:

1. **Triage** (Go, no LLM) — direct API call to check if signal is still active
2. **Investigate** (1 sub-agent) — single LLM call, 1-3 tools, max 3 iterations
3. **Decide** (Go) — deterministic rules on structured data from sub-agent
4. **Report** — post findings with full tool call transcript

Each sub-agent gets a tight prompt and minimal tools. Can't loop forever.

## Quick Start

### 1. Create `neo.yaml`

```yaml
neo:
  name: "my-neo"

vcs:
  provider: github
  org: "my-org"
  token_env: "GITHUB_TOKEN"
  bot_user: "neo-bot"

issues:
  provider: github  # or: jira, gitlab, linear

alerts:
  provider: pagerduty  # or: opsgenie, slack, pushover

metrics:
  - provider: prometheus
    url_env: "PROMETHEUS_URL"

logs:
  provider: loki  # or: cloudwatch, datadog

deploy:
  provider: github_actions  # or: jenkins, gitlab_ci

dashboards:
  provider: grafana
  url_env: "GRAFANA_URL"
  token_env: "GRAFANA_TOKEN"

llm:
  tier1:
    provider: ollama
    url: "http://localhost:11434"
    model: "qwen3.5:latest"
  tier2:
    provider: ollama
    model: "qwen3-coder:30b"
  tier3:
    provider: anthropic
    model: "claude-sonnet-4-20250514"
    enabled: false

mode:
  noop: true  # observe only — flip when ready
```

### 2. Bootstrap with Claude Code

```bash
claude "Read neo.yaml and build the provider integrations for my environment"
```

Claude Code reads the manifest, generates the provider implementations, wires `main.go`, and builds.

### 3. Deploy

```bash
go build -o agent-neo ./cmd/agent-neo/
./agent-neo
```

Neo starts observing. In NOOP mode, it files issues but doesn't touch anything.

### 4. Teach

Close an issue with a comment:
- `@neo suppress` — Neo learns to suppress this signal
- `@neo severity P5` — Neo caps severity for this signal
- `@neo context: this service auto-restarts via systemd` — Neo adds investigation context

Every closed issue makes Neo smarter.

## neo.yaml Reference

See [neo.yaml.example](neo.yaml.example) for the full annotated manifest.

### Supported Providers

| Category | Providers |
|----------|-----------|
| **VCS** | GitHub, GitLab, Bitbucket |
| **Issues** | GitHub, GitLab, Jira, Linear |
| **Alerts** | PagerDuty, OpsGenie, Slack, Pushover |
| **Metrics** | Prometheus, CloudWatch, Datadog, Pushgateway |
| **Logs** | Loki, CloudWatch Logs, Datadog |
| **Deploy** | GitHub Actions, GitLab CI, Jenkins, CloudFormation |
| **Dashboards** | Grafana |
| **Infrastructure** | SSH, AWS, GCE, Cloud Foundry, Kubernetes, RunPod |
| **LLM** | Ollama, Anthropic, OpenAI, Claude Code, NVIDIA NIM, SambaNova, Mistral, HuggingFace, GitHub Models, Cloudflare Workers AI |
| **Vector Store** | Qdrant, Pinecone, pgvector |

### Autonomy Progression

```
noop: true                    → observe + file issues only
noop: false                   → T2 creates PRs, T3 reviews, human merges
noop: false + auto_merge      → T3 auto-merges approved PRs
```

## Metric Safety

Neo can create metrics and alert rules. Strict safety rules are enforced:

- Metric names must start with `neo_` (snake_case)
- Only bounded-cardinality labels allowed (service, host, severity — not user IDs or error messages)
- Once live, metrics are never edited — only deprecated and recreated
- Alert thresholds can be tuned based on observed stddev

## Training Data

Every interaction is stored in a vector database:
- Investigations, code fixes, reviews, resolutions
- Past similar signals are retrieved before calling the LLM
- Export for fine-tuning: train a model that knows YOUR system

## Written by AI

This project was designed and implemented through human-AI collaboration. The architecture, code, documentation, and this README were produced in extended pair-programming sessions between a human SRE and Claude (Anthropic). The human provided domain expertise, architectural direction, and quality gates. The AI provided implementation, pattern recognition, and tireless iteration.

Every line of code was reviewed by a human before merge. The AI doesn't deploy itself.

---

<div align="center">

**[open-ai.org](https://open-ai.org)**

Apache 2.0 | Built with Claude | Go

</div>
