// Package action defines interfaces for all remediation actions.
// Each sub-package (code, deploy, infra, alert, notify) implements
// domain-specific action providers.
package action

import "context"

// Result is the outcome of an action execution.
type Result struct {
	Success        bool
	Message        string
	Details        map[string]string // arbitrary context (MR URL, pipeline ID, etc.)
	ToolTranscript []ToolCallRecord  // tool calls captured from stream-json output
}

// ToolCallRecord captures a single tool invocation from Claude Code's stream-json output.
type ToolCallRecord struct {
	Tool   string `json:"tool"`
	Args   string `json:"args"`
	Result string `json:"result"`
}

// IssueTracker creates and manages issues.
type IssueTracker interface {
	CreateIssue(ctx context.Context, title, body string, labels []string, severity string) (issueID int, url string, err error)
	CommentOnIssue(ctx context.Context, issueID int, comment string) error
	CloseIssue(ctx context.Context, issueID int, comment string) error
}

// CodeAgent writes code fixes.
type CodeAgent interface {
	Fix(ctx context.Context, serviceDir string, prompt string) (Result, error)
}

// ReviewAgent reviews code changes.
type ReviewAgent interface {
	Review(ctx context.Context, diff string, context string) (approved bool, feedback string, err error)
}

// Deployer triggers deployments.
type Deployer interface {
	Deploy(ctx context.Context, service string, ref string) (pipelineID string, err error)
	Status(ctx context.Context, pipelineID string) (status string, err error)
}

// Notifier sends alerts to humans.
type Notifier interface {
	Notify(ctx context.Context, title, message string, priority int) error
	Siren(ctx context.Context, title, message string) error
}

// AlertManager creates and manages alert rules.
type AlertManager interface {
	CreateAlert(ctx context.Context, name string, query string, threshold float64, severity string) error
}
