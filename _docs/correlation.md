# Correlation Engine

Neo's brain. Connects signals, enrichment, history, and changes to produce insights no human could.

## 5 Builtin Correlators

| Correlator | What it does |
|------------|-------------|
| **Temporal** | Groups signals within a time window. Cross-service = shared infra failure. |
| **Dependency** | Walks knowledge graph. Redis down → predicts api + billing will fail. |
| **Historical** | Vector similarity to past investigations in Qdrant. "87% like JIRA-1234." |
| **Trend** | Linear regression on Prometheus metrics. "Disk full in 18 days." |
| **Change** | Correlates signals with recent deploys/config changes. Ranks by proximity. |

## Custom Correlators (YAML)

Drop a YAML file in `_templates/correlators/`. Hot-reloaded, no restart.

```yaml
name: deploy-then-errors
trigger:
  all_of:
    - change_type: "deploy"
    - signal: "error_log_spike"
window: "15m"
severity: high
output:
  root_cause: "Error spike after deploy"
  suggested_action: "Rollback the deploy"
```

See `_templates/correlators/README.md` for full format.

## Scoring

Combined confidence = temporal×0.3 + dependency×0.3 + historical×0.2 + change×0.15 + trend×0.05.
Below 0.4 = dropped. Above 0.7 = high confidence. Above 0.9 = act on it.
