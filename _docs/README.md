# Agent Neo Documentation

### Getting Started
- [Quick Start](quickstart.md) — install, bootstrap, first recon
- [CLI Reference](cli.md) — all 17 commands with flags and examples
- [Configuration](configuration.md) — neo.yaml reference with every field

### Core Architecture
- [Architecture](architecture.md) — 3-tier engine, observers, diagnosis, actions
- [Correlation Engine](correlation.md) — temporal, dependency, historical, trend, change correlators
- [Knowledge Graph](knowledge-graph.md) — micro to macro entity traversal
- [Self-Learning](self-learning.md) — Qdrant collections, training data, pattern extraction

### Capabilities
- [Skills](skills.md) — 24 builtin skills + how to write custom skills
- [Skill Templates](templates.md) — 72 YAML templates across 17 categories (624 ops)
- [Bug Hunting](bug-hunting.md) — classifier, hunt queue, signal-triggered proactive analysis
- [Observers](observers.md) — 6 builtin observers + how to add custom
- [MCP Server](mcp.md) — expose Neo's skills to external AI clients

### Operations
- [Deployment](deployment.md) — Docker, Compose, Homebrew, binary releases, self-update
- [Security](security.md) — safety gates, file sandboxing, SSH whitelisting, audit trail
- [Meta-Neo](meta-neo.md) — Neo watching and improving itself

### Enterprise
- [Enterprise Mode](enterprise.md) — coordinator/worker architecture, work queue, scoping
- [Cost Controls](enterprise.md#cost-controls) — budget enforcement, LLM spend tracking
- [Gossip Protocol](enterprise.md#gossip-updates) — peer-to-peer zero-downtime updates
- [Contributing](contributing.md) — how to add skills, correlators, enrichers
