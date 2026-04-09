# Self-Learning

Neo uses Qdrant as its learning backbone.

## Collections

| Collection | Purpose | Written when |
|------------|---------|-------------|
| `neo_dedup` | Semantic deduplication | Every issue filed |
| `neo_training` | Investigation transcripts + resolutions | Every investigation + closure |
| `neo_knowledge` | Codebase architecture (RAG) | `neo index` command |
| `neo_infrastructure` | Knowledge graph entities | Every enricher cycle |

## Learning Loop

1. Signal → dedup check → novel? → LLM investigates (with RAG from past investigations)
2. Issue filed → transcript stored in `neo_training`
3. Issue closed → `@neo suppress/severity/context` → pattern stored
4. Next similar signal: dedup catches duplicates, patterns suppress, RAG provides context

## NEO.md

Static service context (goals, constraints). Not the pattern store — that's Qdrant.
