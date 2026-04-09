// Package pipeline implements the 12-step deployment pipeline.
// Each step has a verification check and an escalation path.
// Every step is logged to the state store for full audit trail.
package pipeline

import "time"

// Step represents one stage in the pipeline.
type Step struct {
	Number      int           `json:"number"`
	Name        string        `json:"name"`
	Status      StepStatus    `json:"status"`
	StartedAt   time.Time     `json:"started_at"`
	CompletedAt time.Time     `json:"completed_at,omitempty"`
	Duration    time.Duration `json:"duration,omitempty"`
	Output      string        `json:"output,omitempty"`
	Error       string        `json:"error,omitempty"`
}

// StepStatus tracks step outcome.
type StepStatus string

const (
	StepPending   StepStatus = "pending"
	StepRunning   StepStatus = "running"
	StepPassed    StepStatus = "passed"
	StepFailed    StepStatus = "failed"
	StepSkipped   StepStatus = "skipped"
	StepEscalated StepStatus = "escalated"
)

// Run is a complete pipeline execution for one incident.
type Run struct {
	IncidentID int64    `json:"incident_id"`
	Service    string   `json:"service"`
	Steps      []Step   `json:"steps"`
	Status     string   `json:"status"` // running, completed, failed, escalated
	StartedAt  time.Time `json:"started_at"`
}

// StepNames defines the 12-step pipeline.
var StepNames = []string{
	"detect",          // 1. Observer finds anomaly
	"diagnose",        // 2. LLM correlates signals
	"file_issue",      // 3. GitLab issue created
	"safety_gate",     // 4. Autonomous vs human-required
	"create_branch",   // 5. git checkout -b neo/...
	"code_fix",        // 6. Claude Code sonnet writes fix
	"test",            // 7. go test ./...
	"code_review",     // 8. Claude Code opus reviews diff
	"create_mr",       // 9. Push + create MR
	"ci_pipeline",     // 10. GitLab CI runs
	"merge_or_approve", // 11. Auto-merge or wait for human
	"verify",          // 12. Re-run diagnostic
}

// NewRun creates a pipeline run with all steps in pending state.
func NewRun(incidentID int64, service string) *Run {
	steps := make([]Step, len(StepNames))
	for i, name := range StepNames {
		steps[i] = Step{Number: i + 1, Name: name, Status: StepPending}
	}
	return &Run{
		IncidentID: incidentID,
		Service:    service,
		Steps:      steps,
		Status:     "running",
		StartedAt:  time.Now(),
	}
}

// StartStep marks a step as running.
func (r *Run) StartStep(idx int) {
	if idx < len(r.Steps) {
		r.Steps[idx].Status = StepRunning
		r.Steps[idx].StartedAt = time.Now()
	}
}

// CompleteStep marks a step as passed with output.
func (r *Run) CompleteStep(idx int, output string) {
	if idx < len(r.Steps) {
		r.Steps[idx].Status = StepPassed
		r.Steps[idx].CompletedAt = time.Now()
		r.Steps[idx].Duration = r.Steps[idx].CompletedAt.Sub(r.Steps[idx].StartedAt)
		r.Steps[idx].Output = output
	}
}

// FailStep marks a step as failed with error.
func (r *Run) FailStep(idx int, errMsg string) {
	if idx < len(r.Steps) {
		r.Steps[idx].Status = StepFailed
		r.Steps[idx].CompletedAt = time.Now()
		r.Steps[idx].Duration = r.Steps[idx].CompletedAt.Sub(r.Steps[idx].StartedAt)
		r.Steps[idx].Error = errMsg
		r.Status = "failed"
	}
}

// EscalateStep marks a step as requiring escalation.
func (r *Run) EscalateStep(idx int, reason string) {
	if idx < len(r.Steps) {
		r.Steps[idx].Status = StepEscalated
		r.Steps[idx].CompletedAt = time.Now()
		r.Steps[idx].Output = reason
		r.Status = "escalated"
	}
}
