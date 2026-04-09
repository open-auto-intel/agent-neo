# Custom Correlators

YAML-defined correlation rules. Neo hot-reloads these — no restart needed.

## How it works

Drop a YAML file here. Neo picks it up on the next sweep and starts evaluating it alongside the 5 builtin correlators (temporal, dependency, historical, trend, change).

## Format

```yaml
name: my-correlator
description: "What this catches"
trigger:
  all_of:               # ALL conditions must match (AND)
    - signal: "error_*"           # signal name (glob)
      source: "loki"              # observer (optional)
      value_above: 100            # threshold (optional)
      value_below: 10
    - change_type: "deploy"       # recent change event
    - entity_tag: "pci-scope"     # from enrichment
    - entity_missing: "backup"    # entity lacks this enrichment
    - time_outside: "09:00-17:00" # business hours
  any_of:               # ANY condition matches (OR)
    - signal: "..."
  count:                # N occurrences in window
    signal: "oom_*"
    min: 3
window: "15m"           # time window (0 = instant)
severity: critical      # critical, high, medium, low
output:
  root_cause: "..."
  suggested_action: "..."
  runbook: "https://..."
  notify: ["team-name"]
```

## Examples

- `after-hours-deploy.yaml` — deploy outside 9-5 without change ticket
- `deploy-then-errors.yaml` — error spike within 15m of deploy
- `cert-no-renewal.yaml` — cert expiring with no Let's Encrypt
