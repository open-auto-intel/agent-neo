<div align="center">

# Agent Neo

### A.I. Recon — Automated Intelligent Reconnaissance

*You don't need to think about air, it's just there, keeping everything alive... just like Neo.*

[![Go](https://img.shields.io/badge/Go-1.22+-00ADD8.svg)](https://go.dev)
[![Apache 2.0](https://img.shields.io/badge/license-Apache%202.0-blue.svg)](LICENSE)

</div>

---

### Install

```
brew install open-auto-intel/tap/neo
```

or `go install github.com/open-auto-intel/agent-neo/cmd/neo@latest` or [build from source](_docs/quickstart.md)

### Set up

```
neo init
```

### Go

```
neo recon                     # observe your infrastructure
neo investigate --all         # investigate what's firing
neo serve                     # run as autonomous service
```

---

### What it does

Neo uses the tools already on your workstation — `gh`, `kubectl`, `aws`, `ssh`, database clients, Ollama — and orchestrates them with LLM-powered investigation. One binary. No Python.

It observes, correlates, investigates, fixes code, creates PRs, and learns from every resolution. Start on your laptop, scale to 2000 workers.

---

### Docs

| | |
|---|---|
| **[Quick Start](_docs/quickstart.md)** | Install, bootstrap, first recon |
| **[CLI Reference](_docs/cli.md)** | All 17 commands |
| **[Architecture](_docs/architecture.md)** | 3-tier engine, correlation, knowledge graph |
| **[Configuration](_docs/configuration.md)** | neo.yaml reference |
| **[Skills](_docs/skills.md)** | 24 builtin + 72 templates (624 ops) |
| **[Correlation Engine](_docs/correlation.md)** | Temporal, dependency, historical, trend, change |
| **[Knowledge Graph](_docs/knowledge-graph.md)** | Micro to macro — VARCHAR to datacenter |
| **[Bug Hunting](_docs/bug-hunting.md)** | Classifier, hunt queue, signal-triggered |
| **[Enterprise](_docs/enterprise.md)** | Coordinator/worker, queue, budget, gossip |
| **[Self-Learning](_docs/self-learning.md)** | Qdrant, training data, patterns |
| **[Security](_docs/security.md)** | Safety gates, sandboxing, audit |
| **[Deployment](_docs/deployment.md)** | Docker, Compose, Homebrew, releases |

---

### Battle Tested

Neo started by reporting memory pressure on a host, and the reporting it again and again, then he began filing issues about having the ability to create duplicate issues. 
He proceeded to file 28 duplicate alerts complaining he had the ability to create duplicate alerts. Each was slightly different. Each landed on a different project. Each was technically correct. 
The dedup fix that followed is now one of Neo’s most robust patterns — signal fingerprints are hashed before any LLM involvement, keyed globally across all projects. 
Neo has not filed a duplicate alert since.
The AI doesn’t deploy itself. But it will absolutely report its own bugs 28 times if you let it.

<div align="center">

**[open-ai.org](https://open-ai.org)** · Apache 2.0 · Built with Claude · Go

</div>
