# Skills

25 builtin skills. LLM invokes them via tool-use during investigation.

## Builtin Skills

| Skill | Category | What |
|-------|----------|------|
| ssh-exec | Infra | Whitelisted commands on remote hosts |
| service-diag | Infra | Local systemd status + logs + port check |
| node-inspector | Infra | Node exporter metrics |
| linux-toolbox | Infra | grep, find, sed, awk, etc. |
| network | Infra | curl, dig, ping, traceroute |
| dns | Infra | DNS resolution, fleet check |
| prometheus-query | Observe | PromQL queries |
| loki-query | Observe | LogQL queries |
| grafana-query | Observe | Alert rules, dashboards |
| pushgateway | Observe | Push/delete metrics |
| db-query | Investigate | Read-only SQL |
| schema-inspector | Investigate | Table schemas, indexes |
| code-search | Code | ripgrep search |
| file-ops | Code | Read files, list dirs |
| file-write | Code | Write files (sandboxed) |
| git-ops | Code | Git operations |
| go-tools | Code | go build/test/vet/fmt |
| browser | Code | Headless Chromium |
| ollama | LLM | Chat completions |
| qdrant | Vector | Semantic search |
| embed | Vector | Text embeddings |
| knowledge-base | Vector | Codebase RAG |
| gitlab | Platform | GitLab API |
| cloudflare | Platform | DNS, cache purge |
| wiki-sync | Platform | Wiki sync (GitLab/GitHub/Confluence) |

## Custom Skills

```go
type MySkill struct{}
func (s *MySkill) Name() string { return "my-skill" }
func (s *MySkill) Description() string { return "..." }
func (s *MySkill) Execute(ctx context.Context, input map[string]string) (Result, error) { ... }

// Register:
skillReg.Register(&MySkill{})
```

## Tool Manifests

`neo test llm --tool-use` tests which skills a model can invoke reliably. Results cached as `tool-manifest-{model}.json`. Investigator excludes failed skills.
