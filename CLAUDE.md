# CLAUDE.md — Agent Neo

**A.I. Recon — Automated Intelligent Reconnaissance**

## What is this?

Agent Neo is an AI SRE tool. Workstation-first CLI, enterprise-scalable service. Observes infrastructure, correlates signals, investigates anomalies, fixes code, learns from every resolution.

## Build

```bash
make build       # generates skills from templates + builds neo binary
make test        # run all tests
make generate    # generate skills only
```

## Repository Structure

```
cmd/neo/                  — CLI entry point (17 subcommands)
cmd/neo-generate/         — YAML template → Go code generator
api/                      — HTTP API (webhooks, status, health, gossip)
internal/
  config/                 — YAML config with ${ENV_VAR} overlay
  coordinator/            — Event loop, 3-tier scheduling, sub-agents
  correlate/              — Correlation engine (5 correlators + knowledge graph)
  enricher/               — Infrastructure enrichment (schema, code, CMDB)
  observer/               — Signal collection (prometheus, loki, systemd, grafana, gitlab, github)
  diagnosis/              — Two-stage diagnosis, tool-use investigation, LLM providers
  action/                 — Remediation (issues, code, deploy, review, notify, alerts)
  skills/                 — 24 builtin skills + wiki-sync
  classify/               — Go-native static analysis (secrets, patterns, docker, terraform)
  hunt/                   — Proactive bug hunting queue + signal tracker
  enterprise/             — Coordinator/worker, queue, scope, budget, throttle
  enterprise/queue/       — Queue interface (SQLite default, MySQL, Redis, RabbitMQ)
  mcp/                    — MCP server (expose skills to external AI)
  wizard/                 — Interactive neo init (discovery, bookmarks, GitHub scan)
  patterns/               — Deterministic pattern matching
  dedup/                  — Semantic dedup + training data (Qdrant)
  state/{sqlite,mysql}/   — Incident + sweep persistence
  safety/                 — Config-driven safety gates
  testutil/               — Mock framework + pipeline integration tests
_templates/
  skills/                 — 72 YAML skill templates across 17 categories
  evals/                  — Custom LLM evaluation test templates
  correlators/            — YAML correlation rules (hot-reloadable)
_docs/                    — Full documentation
```

## Key Concepts

- **Skill** — executable capability (ssh-exec, db-query, etc). LLM invokes via tool-use.
- **Observer** — collects signals from a data source (Prometheus, Loki, systemd, GitHub)
- **Enricher** — collects context (schema, config, CMDB) for the knowledge graph
- **Correlator** — connects signals + enrichment + history into insights
- **Knowledge Graph** — micro-to-macro entity relationships (column → table → database → host → datacenter)
- **Classifier** — Go-native static analysis (no LLM). Runs before Claude sees anything.
- **Hunt Queue** — proactive bug hunting. Git-SHA aware. Signal-triggered priority hunts.

## LLM Models

- T1: llama3.1:8b (Ollama, prescreen)
- T2: qwen2.5:14b (Ollama, investigation + tool-use)
- T3: Sonnet (investigate + fix), Opus (PR review)
