# Contributing

## Adding a Skill Template

1. Create YAML in `_templates/skills/<category>/`
2. Define: name, description, kind (http/command/sql), ops
3. `neo generate` produces Go code + tests
4. `make build`

## Adding a Correlator

1. Create YAML in `_templates/correlators/`
2. Define: name, trigger conditions, output
3. Hot-reloaded — no build needed

## Adding an Observer

1. Implement the `Observer` interface in `internal/observer/<name>/`
2. Wire in `cmd/neo/helpers.go`

## Adding an Enricher

1. Implement the `Enricher` interface in `internal/enricher/`
2. Return entities + change events
3. Wire in coordinator

## Code Style

Go conventions. Error handling: `log.Printf("WARN ...")` for recoverable, `log.Fatal()` for startup. YAML config with `${ENV_VAR}` for secrets.
