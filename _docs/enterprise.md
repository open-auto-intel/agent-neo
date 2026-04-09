# Enterprise Mode

## Architecture

Coordinator (1-2): observes, triages, produces work items.
Workers (N): pull from queue, execute investigations/hunts/fixes/reviews.
Centralized MySQL for reporting. Centralized Qdrant for learning.

## Queue Backends

SQLite (default), MySQL, Redis, RabbitMQ, Kafka, SQS.

## Scoping

Coordinators are scoped (repos, hosts, labels). Workers pull any work they're capable of.

## Cost Controls

```yaml
enterprise:
  budgets:
    global_daily_usd: 500
    per_investigation_usd: 5
```

`neo admin costs --today` shows spend by scope and model.

## Gossip Updates

YAML changes: hot-reload, propagate via gossip in seconds.
Binary updates: organic canary → peers watch → adopt or reject.

## Zero Trust

ECDSA identity per Neo. ECDH ephemeral sessions. Swarm secret rotation via gossip. Imposter rejection is cryptographic.
