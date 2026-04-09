# Bug Hunting

T3 has free cycles → hunts for bugs proactively. Built-in Go classifier pre-screens before Claude sees anything.

## Classifier (no LLM)

| Classifier | What it finds |
|------------|--------------|
| Secrets | API keys, passwords, tokens in source |
| Patterns | Stale TODOs (with age), large functions, deep nesting, swallowed errors |
| Docker | Running as root, no healthcheck, :latest tags, exposed DB ports |
| Terraform | Hardcoded creds, no state locking, no tags, public S3 |

## Hunt Queue

Git-SHA aware. New commits → repo re-enters queue. Signal-triggered priority hunts cut ahead.

## Signal-Triggered Hunts (25 rules)

3 OOM signals → hunt for memory leaks. 2 panics → hunt for nil dereferences. 5 timeouts → hunt for slow operations. CPU throttling, disk pressure, connection resets — all trigger targeted hunts.

## CLI

```
neo classify --dir ../api
neo hunt --target my-api
neo hunt --all --classify-only
```
