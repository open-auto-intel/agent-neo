# Knowledge Graph

Micro to macro. From a VARCHAR column to a datacenter. Every entity connected to every entity it touches.

## Entity Types

**Code-level:** column, table, config_key, env_var, api_endpoint, dependency
**Service-level:** service, database, queue, cache
**Infrastructure:** host, container, pod, network, storage, certificate, secret
**Macro:** rack, datacenter, region, team, runbook

## Relationships

`runs_on`, `depends_on`, `contains`, `located_in`, `owned_by`, `reads_from`, `writes_to`, `protected_by`, `documented_in`

## CLI

```
neo graph service:api-gateway     # tree view
neo graph --search "users"        # find entities
neo graph --type column           # filter by type
neo graph --stats                 # counts
```

## Enrichers

| Enricher | Entities | Interval |
|----------|----------|----------|
| Schema | tables, columns | 24h |
| Code | SQL refs, HTTP deps, config refs | 6h |
| Confluence | runbooks, architecture docs | 24h |
| PagerDuty | on-call, services, incidents | 1h |
| CI/CD | deploy/release change events | 5m |
| Terraform | infra entities, drift detection | 6h |
