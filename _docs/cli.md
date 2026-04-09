# CLI Reference

## Recon & Investigation

| Command | Description |
|---------|-------------|
| `neo recon` | Observe all sources, report signals to stdout |
| `neo recon --watch` | Continuous recon (Ctrl-C to stop) |
| `neo investigate --all` | Investigate all firing signals |
| `neo investigate --signal '{...}'` | Investigate a specific signal (JSON) |
| `neo sweep` | Run one T1 observation cycle |
| `neo sweep --t2` | Run one T2 investigation cycle |
| `neo sweep --t3` | Run one T3 code review cycle |
| `neo sweep --t3 --level 3` | Override autonomy level |
| `neo review` | Review open PRs/MRs with Opus |
| `neo status` | Show incidents, observer health, last sweep |

## Bug Hunting

| Command | Description |
|---------|-------------|
| `neo hunt` | Hunt next repo in queue |
| `neo hunt --target my-api` | Hunt specific repo |
| `neo hunt --all` | Hunt all repos |
| `neo hunt --classify-only` | Classify without LLM |
| `neo hunt --focus memory` | Focus on memory issues |
| `neo classify` | Run classifiers on current directory |
| `neo classify --dir ../api` | Classify specific directory |
| `neo classify --category security` | Filter by category |
| `neo classify --format json` | JSON output |

## Knowledge

| Command | Description |
|---------|-------------|
| `neo graph service:api` | Traverse knowledge graph |
| `neo graph --search users` | Search entities |
| `neo graph --stats` | Graph statistics |
| `neo gaps` | Detect observability gaps |
| `neo gaps --fill` | Auto-create missing alerts |
| `neo databridge --source prod --target staging` | Compare environments |

## Operations

| Command | Description |
|---------|-------------|
| `neo serve` | Run as continuous service |
| `neo teach 42 suppress` | Suppress signal |
| `neo teach 42 severity P5` | Cap severity |
| `neo teach 42 context "..."` | Add context |
| `neo init` | Interactive environment discovery |
| `neo init --full` | Show all config sections |

## Testing

| Command | Description |
|---------|-------------|
| `neo test llm` | Evaluate LLM reasoning |
| `neo test llm --tool-use` | Evaluate tool-use |
| `neo test llm --all` | Full suite |
| `neo test investigate --preset X` | Test investigation |
| `neo index` | Index codebase into Qdrant |
| `neo generate` | Generate skills from templates |

## Enterprise

| Command | Description |
|---------|-------------|
| `neo admin status` | All workers + coordinators |
| `neo admin queue` | Work queue depth |
| `neo admin costs --today` | LLM spend today |
| `neo admin workers` | Worker capabilities |
| `neo admin scopes` | Coordinator scopes |
| `neo admin throttle` | Rate limit status |

## Auth & Maintenance

| Command | Description |
|---------|-------------|
| `neo login` | OAuth SSO (opens browser) |
| `neo logout` | Clear token |
| `neo update` | Self-update |
| `neo update --check` | Check for updates |
| `neo version` | Print version + brand |

## Global Flags

`--config PATH` — path to neo.yaml (default: `./neo.yaml` or `~/.config/neo/neo.yaml`)
