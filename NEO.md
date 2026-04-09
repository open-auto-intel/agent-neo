# NEO.md — agent-neo

## Goal
Keep the agent-neo codebase healthy, well-tested, and continuously improving.
Hunt for bugs in Neo's own code. File issues. Fix them. Review PRs. Self-improve.

## Constraints
- Do not modify the enterprise queue interface without human approval
- Do not change the config YAML schema without human approval
- Do not auto-merge PRs that touch coordinator.go, budget.go, or throttle.go
- Test coverage must not decrease
- All generated code (gen_*) must pass `go vet`
