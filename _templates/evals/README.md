# Custom LLM Evaluation Tests

Define domain-specific reasoning and tool-use tests for your LLM models.
These YAML files are processed by `neo generate` into Go test code that
runs via `neo test llm`.

## File format

```yaml
name: my-evals
description: "Custom eval suite for my infrastructure"

# Reasoning tests — can the model think about your domain?
reasoning:
  - name: dependency-chain
    prompt: "If the auth service goes down, what downstream services are affected and why?"
    expected: "api-gateway"  # substring that must appear in the response
    category: reasoning

  - name: false-positive
    prompt: "The batch processor shows 0 jobs in 6 hours. It runs at midnight. Is this an incident?"
    expected: "schedule"
    category: reasoning

  - name: priority
    prompt: "Two incidents: (A) API p99 at 5s, (B) background worker OOM. Which is higher priority?"
    expected: "API"
    category: reasoning

# JSON compliance — can the model output structured data?
json:
  - name: incident-format
    prompt: 'Respond with ONLY a JSON object: {"service": "api", "severity": "P1", "root_cause": "connection pool exhausted"}'
    expected: '"severity"'
    category: json_compliance

  - name: array-output
    prompt: "List 3 infrastructure risks as a JSON array of strings. Respond with ONLY the JSON array."
    expected: "["
    category: json_compliance

# Tool-use tests — can the model correctly invoke your skills?
tool_use:
  - name: check-service-health
    signal: "Signal: [systemd] api/service_down — api systemd unit is not active"
    expected_skill: service-diag
    required_args: [service]

  - name: check-remote-host
    signal: "Signal: [prometheus] infra/memory_pressure — worker-1 at 95% memory"
    expected_skill: ssh-exec
    required_args: [host, op]

  - name: query-database
    signal: "Signal: [mysql] worker/failed_jobs — 45 jobs stuck in failed state"
    expected_skill: db-query
    required_args: [query]
```

## Usage

```bash
neo generate        # generates Go test code from YAML
neo test llm        # runs reasoning + JSON tests
neo test llm --tool-use  # runs tool-use tests
neo test llm --all  # runs everything
```

## Tips

- **Reasoning tests**: ask questions only YOUR team would know the answer to.
  Generic ops questions are already covered by the builtin suite.
- **Tool-use tests**: write signals that match your actual monitoring.
  The test checks whether the model calls the right skill with the right args.
- **Expected strings**: use a substring that must appear in a correct answer.
  Don't require exact matches — LLMs are non-deterministic.
- **Keep it small**: 10-20 tests is enough. More tests = slower eval runs.
