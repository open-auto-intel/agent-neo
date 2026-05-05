# Quick Start

## Install

**Homebrew:**
```
brew tap open-auto-intel/tap
brew install neo
```

**Go install:**
```
go install github.com/open-auto-intel/agent-neo/cmd/neo@latest
```

**From source:**
```
git clone https://github.com/open-auto-intel/agent-neo.git
cd agent-neo
make build
```

**Docker (try before you buy):**
```
docker compose up
```
Neo + Ollama + Qdrant + Prometheus + Grafana + Loki — pre-wired, zero config.

## Set up

```
neo init
```

Interactive wizard discovers your environment — tools on PATH, git remotes, browser bookmarks, SSH config, cloud CLIs — and generates `neo.yaml` + `neo-infra.md`.

Or let Claude do it:
```
claude -p "$(cat bootstrap.md)"
```

Or manual:
```
cp examples/neo.yaml neo.yaml
# edit with your infrastructure URLs
```

## First recon

```
neo recon
```

One-shot: observes all configured sources, reports signals to stdout.

```
neo recon --watch
```

Continuous: re-runs every sweep interval.

## Investigate

```
neo investigate --all
```

Investigates all firing signals interactively using your local tools.

## Go autonomous

```
neo serve
```

Runs the full 3-tier event loop (T1 observe, T2 investigate, T3 code review + fix).

## Teach

When Neo files an issue, close it with a comment:
- `@neo suppress` — never alert on this again
- `@neo severity P5` — cap severity
- `@neo context: runs on a cron, idle is normal` — add investigation context
