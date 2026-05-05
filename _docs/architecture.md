<div align="center">

# Agent Neo

### A.I. Recon — Automated Intelligent Reconnaissance

*You don't need to think about air, it's just there, keeping everything alive... just like Neo.*

[![Apache 2.0](https://img.shields.io/badge/license-Apache%202.0-blue.svg)](LICENSE)
[![Go](https://img.shields.io/badge/Go-1.22+-00ADD8.svg)](https://go.dev)
[![Skills](https://img.shields.io/badge/skills-24%20builtin-00ff88.svg)](#builtin-skills)
[![Templates](https://img.shields.io/badge/templates-72-00ff88.svg)](#skill-templates)
[![Correlators](https://img.shields.io/badge/correlators-5%20builtin-00ff88.svg)](#correlation-engine)

*27,000 lines of Go. 72 templates. 624 ops. Zero Python. Runs on your workstation.*

[Quick Start](#quick-start) | [CLI](#cli) | [Architecture](#architecture) | [Correlation Engine](#correlation-engine) | [Knowledge Graph](#knowledge-graph) | [Website](https://open-ai.org)

</div>

---

## Bootstrap with Claude Code

Clone this repo next to your services and run:

```
claude -p "$(cat agent-neo/bootstrap.md)"
```

This discovers your services, finds infrastructure URLs from config files and environment, detects available tools (gh, systemctl, kubectl, docker), creates per-service `NEO.md` context files, and generates a working `neo.yaml`.

Review it, set the listed env vars, and run `neo recon`.

> **What's in the prompt?** See [`bootstrap.md`](bootstrap.md) — it tells Claude to scan your environment, discover infrastructure from config files and env vars, detect running services, generate NEO.md per service, and write neo.yaml with everything wired up.

---

## What is Agent Neo?

Neo is an A.I. Recon tool for your SRE workstation. It uses the tools you already have — `gh`, `kubectl`, `aws`, `gcloud`, `ssh`, database clients, Ollama — and orchestrates them with LLM-powered investigation. Single Go binary, no Python, no auth bootstrapping. If it works in your terminal, it works in Neo.

- **Recon** your infrastructure from your laptop — one command, all your sources
- **Investigate** anomalies interactively using your local tools and credentials
- **Learn** from every resolution — patterns and investigation history stored in Qdrant
- **File issues** with deterministic severity and full investigation transcripts
- **Fix code** in isolated worktrees, verified by tests, reviewed by Opus
- **Serve** continuously as a 3-tier autonomous agent when you're ready

Neo also runs in **service mode** (`neo serve`) for continuous autonomous operation — the same 3-tier architecture (T1 observe, T2 investigate, T3 code review) runs 24/7 with configurable autonomy levels. But the default experience is your workstation.

---

## Architecture

```
                  ┌─────────────────── Agent Neo ───────────────────┐
                  │                                                 │
Prometheus ──┐    │  T1 (5m)       T2 (15m)        T3 (60m)         │
Loki ────────┤    │  llama3.1:8b   qwen2.5:14b     Sonnet           │
Grafana ─────┤───>│  observe       investigate      review + fix    │
GitHub (gh) ─┤    │  + triage      + fix PRs        + merge         │
GitLab ──────┤    │      │              │                │          │
systemd ─────┘    │      ▼              ▼                ▼          │
                  │  ┌────────────────────────────────────────┐     │
                  │  │             Qdrant                     │     │
                  │  │  neo_dedup     semantic dedup          │     │
                  │  │  neo_training  investigation RAG       │     │
                  │  │  neo_knowledge codebase RAG            │     │
                  │  └────────────────────────────────────────┘     │
                  │                                                 │
                  │  Safety Gates (config-driven)                   │
                  └──────────────┬──────────────┬───────────────────┘
                                 │              │
                            Issues/PRs     Code Fixes
                          (GitHub/GitLab)  (worktrees)
```

### Three Tiers, Serialized

Only one tier runs at a time. Wall-clock aligned so they survive restarts.

| Tier | Model | Interval | What it does |
|------|-------|----------|--------------|
| **T1** | Small/fast (llama3.1:8b) | 5 min | Collect signals from all observers. Apply learned patterns. Semantic dedup against Qdrant. File issues for novel signals. |
| **T2** | Medium (qwen2.5:14b) | 15 min | Dispatch focused sub-agents with 1-3 tools each. Investigate open issues. Create PRs with code fixes. Max 3 tool-use iterations per signal. |
| **T3** | Sonnet (investigate + fix) / Opus (PR review) | 60 min | Investigate all open Neo issues. Fix code in isolated git worktrees with up to 3 test-feedback attempts. Opus reviews PRs. Auto-merge if approved (level 4+). |

### T3 Code Fix Pipeline

When T3 finds a fixable issue:

1. **Investigate** (read-only, Sonnet) — plan mode, reads the codebase
2. **Fix** (worktree, Sonnet) — creates isolated git worktree, edits code
3. **Test** — runs `go test ./...` in the worktree
4. **Retry** — if tests fail, feeds failure output back to Sonnet (up to 3 attempts)
5. **Commit + Push + PR** — creates branch, pushes to service repo, opens MR/PR
6. **Review** (Opus) — on the next T3 sweep, Opus reviews T2 and T3 merge requests

Worktrees are initialized with submodules so vendor directories and cross-repo code are available.

### Self-Learning via Qdrant

Neo uses Qdrant as its learning backbone. Three vector collections power the system:

| Collection | Purpose | When |
|------------|---------|------|
| `neo_dedup` | Semantic deduplication — prevents filing the same issue twice | Every issue filed |
| `neo_training` | Investigation transcripts + resolutions — RAG context for future diagnosis | Every investigation + every closure |
| `neo_knowledge` | Codebase architecture — chunked NEO.md, README, code comments | On `index-knowledge` command |

The learning loop:

1. **Signal arrives** -- check `neo_dedup` for semantic similarity to open issues
2. **Duplicate?** -- if cosine similarity > 0.85, skip (already tracked)
3. **Novel signal** -- retrieve similar past investigations from `neo_training` (RAG)
4. **LLM investigates** -- with RAG context from past resolutions injected into prompt
5. **Issue filed** -- investigation transcript stored in `neo_training`
6. **Issue closed** -- human adds `@neo suppress` / `severity` / `context`
7. **Pattern extracted** -- deterministic rule stored for this signal
8. **Resolution recorded** -- full closure context stored in `neo_training`
9. **Next time** -- dedup catches duplicates, patterns suppress known signals, RAG provides context

Every interaction makes Neo smarter. Patterns provide deterministic handling (zero LLM cost). Training data provides RAG context when the LLM does need to investigate. The dedup layer prevents noise. Over time, LLM calls decrease as more signals are handled by patterns.

### Sub-Agent Investigation (T2)

T2 does NOT use a monolithic LLM conversation. It dispatches focused sub-agents:

1. **Triage** (Go, no LLM) — Direct API call to check if signal is still active
2. **Investigate** (1 sub-agent) — Single LLM call, 1-3 tools, max 3 iterations
3. **Decide** (Go) — Deterministic rules on structured data
4. **Report** — Post findings with full tool call transcript to the issue

Each sub-agent gets a tight prompt and a minimal tool set. Can't loop forever. Every tool call is recorded as training data.

### Evidence Validation

Neo's diagnosis layer validates LLM claims against tool output. If the LLM says "service is down" but the tool output shows it's running, the diagnosis is dropped. This catches hallucinations before they become issues.

---

## Quick Start

### Try it (Docker)

```bash
docker compose up
```

Neo + Ollama + Qdrant + Prometheus + Grafana + Loki — pre-wired, zero config. Open Grafana at `http://localhost:3000`.

### Install (workstation)

```bash
go install github.com/open-auto-intel/agent-neo/cmd/neo@latest
```

Or build from source:

```bash
git clone https://github.com/open-auto-intel/agent-neo.git
cd agent-neo
make build
```

### 2. Set up

```bash
neo init                                    # discover your environment
# or
claude -p "$(cat agent-neo/bootstrap.md)"   # let Claude discover + generate config
# or
cp examples/neo.yaml neo.yaml               # manual setup
```

### 3. Recon

```bash
neo recon                  # one-shot: observe everything, report signals
neo recon --watch          # continuous: re-run every sweep interval
neo investigate --all      # investigate all firing signals interactively
```

### 4. Go autonomous

```bash
neo serve                  # run as a service (3-tier event loop)
```

### 4. Teach

When Neo files an issue, close it with a comment to teach it:

| Comment | What Neo learns |
|---------|----------------|
| `@neo suppress` | Store a pattern to suppress this signal (no LLM cost next time) |
| `@neo severity P5` | Store a pattern capping this signal's severity to P5 |
| `@neo context: runs on a cron, idle between jobs is normal` | Store investigation context — injected into future LLM prompts for this signal |

Every closed issue stores a resolution in Qdrant's `neo_training` collection and extracts a deterministic pattern. The investigation transcript (what tools Neo called, what it found) becomes RAG context for future similar signals. After a week, most signals are handled deterministically or with rich RAG context from past investigations.

---

## Autonomy Levels

| Level | Name | Observe | File Issues | T3 Investigate | Fix Code | Create MR/PR | Auto-Merge | Deploy |
|:---:|---|:---:|:---:|:---:|:---:|:---:|:---:|:---:|
| **0** | observe | yes | - | - | - | - | - | - |
| **1** | report | yes | yes | - | - | - | - | - |
| **2** | investigate | yes | yes | yes (read-only) | - | - | - | - |
| **3** | propose | yes | yes | yes | yes (worktree) | yes | - | - |
| **4** | autonomous | yes | yes | yes | yes | yes | yes | - |
| **5** | deploy | yes | yes | yes | yes | yes | yes | yes + verify + rollback |

- **Level 2** is the recommended starting point. Sonnet investigates in read-only mode (`--permission-mode plan`), posts findings to issues. Tool call traces are captured as training data. No code is modified.
- **Level 3** fixes code in isolated git worktrees and creates MRs/PRs for human review.
- **Level 4** auto-merges MRs/PRs that Opus approves. No deploy.
- **Level 5** adds deploy + verification + auto-rollback. Full autonomy.

---

## CLI

```bash
# Recon & Investigation
neo recon                              # observe all sources, report signals
neo recon --watch                      # continuous recon (Ctrl-C to stop)
neo investigate --all                  # investigate all firing signals
neo investigate --signal '{"source":"prometheus","name":"high_latency"}'
neo sweep                              # run one T1 observation cycle
neo sweep --t2                         # run one T2 investigation cycle
neo sweep --t3                         # run one T3 code review cycle
neo sweep --t3 --level 3               # override autonomy (enable worktree fixes)

# Operations
neo serve                              # run as continuous service (3-tier event loop)
neo review                             # review open PRs/MRs with Opus
neo status                             # show incidents, observer health, last sweep
neo teach 42 suppress                  # suppress signals from issue #42
neo teach 42 severity P5               # cap severity for issue #42
neo teach 42 context "cron job, idle is normal"

# Setup & Tooling
neo init                               # discover environment, generate config
neo generate                           # generate skills from _templates/*.yaml
neo index                              # index codebase into Qdrant (RAG)
neo index /path/to/repo

# Testing
neo test llm -model llama3.1:8b        # evaluate LLM reasoning (21 tests)
neo test llm -model qwen2.5:14b --tool-use  # evaluate tool-use (42 tests)
neo test llm -model qwen2.5:14b --all  # full suite
neo test investigate --preset memory_pressure
neo test investigate --all

# Info
neo version                            # Agent Neo v0.1.0 — A.I. Recon
neo help
```

Global flag: `--config PATH` (default: `./neo.yaml` or `~/.config/neo/neo.yaml`)

Tool manifests: `neo test llm --tool-use` saves a `tool-manifest-{model}.json` recording which skills the model can reliably invoke. The investigator loads this at startup and excludes skills the model can't handle.

---

## Observers

Neo ships with 6 observers that collect signals from your infrastructure:

| Observer | Source | Signals | How |
|----------|--------|---------|-----|
| **prometheus** | Prometheus HTTP API | Node up/down, memory pressure, disk pressure, custom queries | Config-driven PromQL queries + builtin infra checks |
| **loki** | Grafana Loki HTTP API | ERROR/FATAL log spikes, panics, OOM | LogQL per configured service |
| **systemd** | Local systemd | Service up/down, restart loops | `systemctl is-active` per configured unit |
| **grafana** | Grafana webhook | Any firing Grafana alert | POST `/api/neo/alert` — Grafana sends alerts to Neo |
| **gitlab** | GitLab API | Open issues with `neo-agent` label | Polls for human-created tasks |
| **github** | `gh` CLI | Open issues, CI failures, stale PRs, Dependabot | Uses `gh issue list`, `gh run list`, `gh pr list`, `gh api` |

The GitHub observer requires the `gh` CLI installed and authenticated (`gh auth login`). No API tokens needed in config — it uses whatever `gh` is logged in as.

---

## Builtin Skills

24 skills ship out of the box. The LLM invokes them via tool-use during investigation.

| Skill | Category | What it does |
|-------|----------|-------------|
| **ssh-exec** | Infra | Whitelisted commands on remote hosts: memory, disk, swap, services, logs, RAID, MySQL, ports. Hosts loaded from config. |
| **service-diag** | Infra | Local systemd status + journal tail + port check for a service |
| **node-inspector** | Infra | Parse node_exporter `/metrics` endpoint for CPU, memory, disk, network |
| **linux-toolbox** | Infra | grep, find, sed, awk, head, tail, wc, sort, uniq, cut |
| **network** | Infra | curl, dig, ping, traceroute, nc (port scan) |
| **dns** | Infra | A/AAAA/MX/CNAME resolution, reverse lookup, fleet DNS validation |
| **prometheus-query** | Observe | PromQL instant + range queries with label extraction |
| **loki-query** | Observe | LogQL queries against Grafana Loki |
| **grafana-query** | Observe | List/create/update Grafana alert rules and dashboards. Auto-discovers datasource UIDs. |
| **pushgateway** | Observe | Push/delete Prometheus metrics via Pushgateway |
| **db-query** | Investigate | Read-only SQL SELECT against MySQL (parameterized) |
| **schema-inspector** | Investigate | Table schemas, column types, indexes, replication status, foreign keys |
| **code-search** | Code | ripgrep-based codebase search with regex support |
| **file-ops** | Code | Read files, list directories, checksums, file size |
| **file-write** | Code | Write files (sandboxed to service directories, blocks .git/vendor/go.mod) |
| **git-ops** | Code | log, diff, blame, branch, tag, show, status. Write mode: checkout, add, commit, push. |
| **go-tools** | Code | go build, test, vet, fmt, mod tidy |
| **browser** | Code | Headless Chromium screenshots + DOM interaction |
| **ollama** | LLM | Chat completions against local Ollama models |
| **qdrant** | Vector | Semantic search against Qdrant collections |
| **embed** | Vector | Text → embedding vector via HTTP embedding service |
| **knowledge-base** | Vector | Index codebase into Qdrant, query by natural language |
| **gitlab** | Platform | GitLab API: issues, MRs, pipelines, projects, tags, branches |
| **cloudflare** | Platform | DNS record management, cache purge |

### Tool Manifests

Not all LLM models can use all tools reliably. Neo ships with a **tool-use evaluation suite** (`neo test llm --tool-use`) that tests whether a model can correctly invoke each skill. Results are cached as a JSON manifest. Skills that fail testing are automatically excluded from the investigator.

```bash
neo test llm -model qwen2.5:14b -url http://localhost:11434 --tool-use
```

### Writing Custom Skills

```go
package skills

type MyCustomSkill struct {
    db *sql.DB
}

func (s *MyCustomSkill) Name() string        { return "my-custom-skill" }
func (s *MyCustomSkill) Description() string { return "Check application-specific health metrics" }

func (s *MyCustomSkill) Execute(ctx context.Context, input map[string]string) (Result, error) {
    op := input["op"]
    switch op {
    case "health":
        // your domain logic here
        return Result{Success: true, Output: "all healthy"}, nil
    default:
        return Result{Success: false, Output: "op must be: health"}, nil
    }
}
```

Register in `main.go`:

```go
skillReg.Register(&MyCustomSkill{db: db})
```

The LLM discovers skills from the registry at runtime — it sees the name, description, and available ops.

---

## Configuration

Full annotated example: [`examples/neo.yaml`](examples/neo.yaml)

```yaml
agent:
  name: neo
  listen: ":8084"
  autonomy_level: 1         # start in report-only mode
  sweep_interval: 300        # T1 every 5 minutes

llm:
  ollama:
    url: "http://localhost:11434"
    model: "llama3.1:8b"              # T1 pre-screen
    full_model: "qwen2.5:14b"         # T2 investigation
  claude:
    enabled: false                     # T3 — enable when ready
    model: "sonnet"                    # investigate + fix
    review_model: "opus"               # PR/MR reviews

providers:
  issues: github             # github | gitlab
  state: sqlite              # sqlite (default) | mysql
  notify: webhook            # pushover | webhook

github:
  owner: "my-org"
  repo: "my-platform"

services:
  - name: "api"
    dir: "../api"
    systemd_unit: "api"
    ports: [8080]

infra:
  ssh_user: "neo"
  ssh_key: "~/.ssh/neo-key"
  hosts:
    web-1: "10.0.0.10"
    db-1:  "10.0.0.20"

safety:
  human_required:
    services: ["database"]
    actions: ["schema_change", "deploy"]
```

Secrets use `${ENV_VAR}` syntax (resolved at load time) or `NEO_*` env var overrides:

| Env Var | What |
|---------|------|
| `NEO_GITLAB_TOKEN` | GitLab personal access token |
| `NEO_GITHUB_TOKEN` | GitHub token (or use `gh auth login`) |
| `NEO_DB_PASS` | MySQL password (if using mysql state backend) |
| `NEO_PUSHOVER_TOKEN` | Pushover API token |
| `NEO_PUSHOVER_USER` | Pushover user key |

---

## Safety

Neo enforces safety at every level:

**Config-driven safety gates** — Define which services require human approval and which actions are autonomous. Neo never self-modifies without approval.

**Metric safety** — Neo can create Prometheus metrics and Grafana alerts, but:
- Names must start with `neo_` (snake_case)
- Labels must be bounded cardinality (service, host, severity — never error messages or IPs)
- Live metrics are never edited — only deprecated and recreated

**File write sandboxing** — The `file-write` skill is restricted to configured service directories. Writes to `.git/`, `vendor/`, `go.mod`, `go.sum` are blocked.

**SSH whitelisting** — `ssh-exec` runs a fixed set of diagnostic operations (memory, disk, service status, logs). No arbitrary shell commands.

**Worktree isolation** — T3 code fixes happen in disposable git worktrees, not in the main repo. If tests fail after 3 attempts, the branch is deleted.

---

## NEO.md — Service Context

Each monitored service gets a lightweight `NEO.md` that tells Neo what the service does and what it should never do:

```markdown
# NEO.md — api

## Goal
Keep the API responsive with <500ms p99 latency and zero downtime.

## Constraints
- Do not restart during business hours (9am-6pm ET) without human approval
- Database migrations always require human approval
- Rate limit changes require human approval
```

Neo reads `## Goal` and `## Constraints` as system prompt context injected into every LLM call about that service. This gives the LLM domain knowledge without needing it in the training data.

NEO.md files are static context — you write them once and update them when the service changes. The self-learning (patterns, investigation history, dedup) lives in Qdrant, not in NEO.md files.

---

## Training Data & RAG

Every Neo interaction is recorded as structured training data in the `neo_training` Qdrant collection:

- **Investigation transcripts** — signal → tool calls with full arguments and results → diagnosis
- **Code fixes** — diff + test output + review feedback
- **Resolutions** — how the issue was closed, what pattern was extracted
- **Human corrections** — `@neo` commands and manual issue closures

When Neo investigates a new signal, it retrieves similar past investigations from `neo_training` via semantic search and injects them as RAG context. This means the LLM sees how similar problems were diagnosed before — which tools to call, what to look for, and what the resolution was.

The `neo_knowledge` collection stores chunked architecture docs and code comments for broader codebase understanding:

```bash
neo index /path/to/your/monorepo
```

All training data can be exported for fine-tuning a model that knows YOUR system — investigations, tool call patterns, resolutions, and the relationships between signals.

---

## Repository Structure

```
agent-neo/
├── cmd/neo/main.go              # Entry point — wires everything from neo.yaml
├── api/server.go                       # HTTP API (webhooks, status, health)
├── internal/
│   ├── config/                         # YAML config with ${ENV_VAR} overlay
│   ├── coordinator/                    # Event loop, 3-tier scheduling, sub-agents
│   │   ├── coordinator.go             # Main loop, Init(), Run(), sweep()
│   │   ├── subagent.go                # Focused sub-agent runner
│   │   ├── tier2.go                   # T2 deep investigation + code fix PRs
│   │   ├── tier3.go                   # T3 Claude review + worktree fixes (3 attempts)
│   │   ├── learner.go                 # Learn from closures, @neo commands
│   │   ├── comments.go               # GitLab/GitHub comment interaction
│   │   └── diffing.go                # Signal fingerprinting + diff
│   ├── observer/                       # Signal collection
│   │   ├── prometheus/                # PromQL queries (config-driven + builtin)
│   │   ├── loki/                      # LogQL per service
│   │   ├── systemd/                   # systemctl unit checks
│   │   ├── grafana/                   # Webhook receiver for Grafana alerts
│   │   ├── gitlab/                    # Issue polling
│   │   └── github/                    # gh CLI: issues, CI, PRs, Dependabot
│   ├── diagnosis/                      # Two-stage diagnosis + tool-use investigation
│   │   ├── investigator.go            # LLM tool-use loop with manifest filtering
│   │   ├── twostage.go               # Pre-screen (fast) + full diagnosis
│   │   ├── validator.go              # Evidence validation (catches hallucinations)
│   │   ├── neomd/                    # NEO.md parser
│   │   └── llm/{ollama,claude}/      # LLM providers
│   ├── action/                         # Remediation
│   │   ├── issues/{gitlab,github}/   # Issue trackers
│   │   ├── code/claude/              # Claude Code CLI (investigate, fix, worktree)
│   │   ├── review/claude/            # Code review via Claude
│   │   ├── deploy/gitlab_ci/         # GitLab CI pipeline trigger
│   │   ├── notify/{pushover,webhook}/ # Notifications
│   │   ├── alert/{grafana,prometheus}/ # Alert rule management
│   │   └── infra/systemd/            # Service management
│   ├── skills/                         # 24 builtin skills (see table above)
│   ├── patterns/                       # Deterministic pattern matching
│   ├── dedup/                          # Semantic dedup + training data (Qdrant)
│   ├── state/{sqlite,mysql}/          # Incident + sweep persistence
│   ├── safety/                         # Config-driven safety gates
│   ├── metrics/                        # Self-monitoring via Pushgateway
│   ├── pipeline/                       # 12-step deployment pipeline state machine
│   └── audit/                          # Code review + schema drift detection
├── examples/neo.yaml                   # Annotated reference config
├── docs/architecture.md                # Detailed architecture spec
├── Makefile                            # build, test, lint, docker
├── Dockerfile                          # Multi-stage Go build
└── CLAUDE.md                           # Project context for Claude Code
```

---

## Written by AI

This project was designed and built through human-AI collaboration — extended pair-programming sessions between a human SRE and Claude (Anthropic). The human provided domain expertise, architectural direction, and quality gates. The AI provided implementation, pattern recognition, and iteration.

The agent was born from a real production system. The architecture, skill set, 3-tier escalation, pattern engine, evidence validation, and safety gates were all battle-tested on live infrastructure before being extracted and generalized for open source.

Every line of code was reviewed by a human. The AI doesn't deploy itself.

---

<div align="center">

**[open-ai.org](https://open-ai.org)**

Agent Neo — A.I. Recon | Apache 2.0 | Built with Claude | Go

</div>
