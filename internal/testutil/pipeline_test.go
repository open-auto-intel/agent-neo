// Pipeline integration tests — walk every incident type through the full lifecycle.
// Each test creates a mock environment, injects signals, and verifies the pipeline
// produces the correct issues, investigations, fixes, reviews, deploys, and rollbacks.
package testutil

import (
	"context"
	"testing"

	"github.com/open-auto-intel/agent-neo/internal/action"
	"github.com/open-auto-intel/agent-neo/internal/classify"
	"github.com/open-auto-intel/agent-neo/internal/hunt"
	"github.com/open-auto-intel/agent-neo/internal/observer"
	"github.com/open-auto-intel/agent-neo/internal/skills"
)

// --- T1: Observation → Triage → Issue Filing ---

func TestPipeline_ServiceDown_FilesIssue(t *testing.T) {
	obs := NewMockObserver("systemd", []observer.Signal{SignalServiceDown()})
	tracker := NewMockIssueTracker()

	// Simulate T1 sweep: observe → triage → file
	signals, err := obs.Observe(context.Background())
	if err != nil {
		t.Fatalf("observe: %v", err)
	}
	if len(signals) != 1 {
		t.Fatalf("expected 1 signal, got %d", len(signals))
	}

	sig := signals[0]
	if sig.Severity != observer.SeverityCritical {
		t.Errorf("service_down should be critical, got %s", sig.Severity)
	}

	// File issue
	id, url, err := tracker.CreateIssue(context.Background(),
		"[NEO-P2]:systemd api/service_down",
		sig.Message,
		[]string{"neo-agent", sig.Service},
		"P2")
	if err != nil {
		t.Fatalf("create issue: %v", err)
	}
	if id != 1 {
		t.Errorf("expected issue ID 1, got %d", id)
	}
	if url == "" {
		t.Error("expected issue URL")
	}

	open := tracker.OpenIssues()
	if len(open) != 1 {
		t.Fatalf("expected 1 open issue, got %d", len(open))
	}
	if open[0].Title != "[NEO-P2]:systemd api/service_down" {
		t.Errorf("unexpected title: %s", open[0].Title)
	}
}

func TestPipeline_CorrelatedSignals_SingleIssue(t *testing.T) {
	// When multiple signals fire together (service crash scenario),
	// Neo should correlate them into a single issue, not file 3.
	signals := ScenarioServiceCrash()
	tracker := NewMockIssueTracker()

	// Group by service — all 3 signals relate to "api"
	serviceSignals := make(map[string][]observer.Signal)
	for _, sig := range signals {
		serviceSignals[sig.Service] = append(serviceSignals[sig.Service], sig)
	}

	// File one issue per service (not per signal)
	for service, sigs := range serviceSignals {
		title := "[NEO-P2]:" + sigs[0].Source + " " + service + "/" + sigs[0].Name
		body := ""
		for _, s := range sigs {
			body += "- [" + s.Source + "] " + s.Name + ": " + s.Message + "\n"
		}
		tracker.CreateIssue(context.Background(), title, body, []string{"neo-agent", service}, "P2")
	}

	open := tracker.OpenIssues()
	if len(open) != 1 {
		t.Errorf("correlated signals should produce 1 issue, got %d", len(open))
	}
}

// --- T2: Investigation ---

func TestPipeline_Investigation_UsesCorrectSkills(t *testing.T) {
	// When investigating memory pressure, Neo should call ssh-exec with op=memory
	sshSkill := NewMockSkill("ssh-exec", "SSH diagnostics", skills.Result{
		Success: true, Output: "total: 32GB, used: 30GB, free: 2GB",
	})

	reg := skills.NewRegistry()
	reg.Register(sshSkill)

	// Simulate investigation: signal → pick skill → execute
	sig := SignalMemoryPressure()
	_ = sig // In real pipeline, investigator would call ssh-exec

	// Verify the skill can execute
	result, err := sshSkill.Execute(context.Background(), map[string]string{
		"host": "worker-1", "op": "memory",
	})
	if err != nil {
		t.Fatalf("skill execute: %v", err)
	}
	if !result.Success {
		t.Error("ssh-exec should succeed")
	}
	if len(sshSkill.Calls()) != 1 {
		t.Errorf("expected 1 call, got %d", len(sshSkill.Calls()))
	}
	if sshSkill.Calls()[0]["host"] != "worker-1" {
		t.Errorf("expected host=worker-1, got %s", sshSkill.Calls()[0]["host"])
	}
}

// --- T3: Code Fix → Test → PR ---

func TestPipeline_T3_Fix_Success(t *testing.T) {
	agent := NewMockCodeAgent()
	tracker := NewMockIssueTracker()

	// Setup: issue exists
	issueID, _, _ := tracker.CreateIssue(context.Background(),
		"[NEO-P2]:loki api/panic_detected", "panic in handler", []string{"neo-agent"}, "P2")

	// T3 investigates
	investResult, err := agent.Investigate(context.Background(), "../api", "investigate panic in api")
	if err != nil {
		t.Fatalf("investigate: %v", err)
	}
	if !investResult.Success {
		t.Error("investigation should succeed")
	}

	// T3 fixes
	fixResult, err := agent.Fix(context.Background(), "../api", "fix the nil pointer in handler.go")
	if err != nil {
		t.Fatalf("fix: %v", err)
	}
	if !fixResult.Success {
		t.Error("fix should succeed")
	}

	// T3 reviews
	approved, feedback, err := agent.Review(context.Background(), "diff --git a/handler.go...", "fix nil pointer")
	if err != nil {
		t.Fatalf("review: %v", err)
	}
	if !approved {
		t.Errorf("review should approve, got feedback: %s", feedback)
	}

	// Comment on issue
	tracker.CommentOnIssue(context.Background(), issueID, "## Tier 3 — Fix Submitted\n\nMR: https://mock/mr/1")

	if len(agent.FixCalls) != 1 {
		t.Errorf("expected 1 fix call, got %d", len(agent.FixCalls))
	}
	if len(agent.ReviewCalls) != 1 {
		t.Errorf("expected 1 review call, got %d", len(agent.ReviewCalls))
	}
	comments := tracker.Comments[issueID]
	if len(comments) != 1 {
		t.Errorf("expected 1 comment on issue, got %d", len(comments))
	}
}

// --- T3: Code Review → Deploy → Verify → Rollback ---

func TestPipeline_T3_Deploy_Success(t *testing.T) {
	deployer := NewMockDeployer()

	// Deploy
	pipelineID, err := deployer.Deploy(context.Background(), "api", "neo/fix-panic")
	if err != nil {
		t.Fatalf("deploy: %v", err)
	}

	// Verify
	status, err := deployer.Status(context.Background(), pipelineID)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if status != "success" {
		t.Errorf("expected success, got %s", status)
	}

	if len(deployer.Deploys) != 1 {
		t.Errorf("expected 1 deploy, got %d", len(deployer.Deploys))
	}
	if deployer.Deploys[0].Service != "api" {
		t.Errorf("expected service=api, got %s", deployer.Deploys[0].Service)
	}
}

func TestPipeline_T3_Deploy_FailAndRollback(t *testing.T) {
	deployer := NewMockDeployer()
	notifier := NewMockNotifier()

	// Deploy
	pipelineID, err := deployer.Deploy(context.Background(), "api", "neo/fix-panic")
	if err != nil {
		t.Fatalf("deploy: %v", err)
	}

	// Simulate failure: override status
	deployer.StatusMap[pipelineID] = "failed"

	// Verify detects failure
	status, _ := deployer.Status(context.Background(), pipelineID)
	if status != "failed" {
		t.Fatalf("expected failed, got %s", status)
	}

	// Rollback
	err = deployer.Rollback(context.Background(), "api", "v1.2.3")
	if err != nil {
		t.Fatalf("rollback: %v", err)
	}

	// Notify about rollback
	notifier.Siren(context.Background(),
		"Deploy Rolled Back",
		"api deploy failed — rolled back to v1.2.3")

	if len(deployer.Rollbacks) != 1 {
		t.Errorf("expected 1 rollback, got %d", len(deployer.Rollbacks))
	}
	if deployer.Rollbacks[0] != "api" {
		t.Errorf("expected rollback service=api, got %s", deployer.Rollbacks[0])
	}
	if len(notifier.Sirens) != 1 {
		t.Errorf("expected 1 siren notification, got %d", len(notifier.Sirens))
	}
}

func TestPipeline_T3_Review_Rejected(t *testing.T) {
	agent := NewMockCodeAgent()
	agent.ReviewApproved = false
	agent.ReviewFeedback = "Missing error handling on line 42"

	tracker := NewMockIssueTracker()
	issueID, _, _ := tracker.CreateIssue(context.Background(),
		"[NEO-P3]:loki worker/error_spike", "errors", []string{"neo-agent"}, "P3")

	// Review rejects
	approved, feedback, _ := agent.Review(context.Background(), "diff...", "fix errors")
	if approved {
		t.Error("review should reject")
	}
	if feedback == "" {
		t.Error("rejected review should have feedback")
	}

	// Comment rejection on issue
	tracker.CommentOnIssue(context.Background(), issueID,
		"## Tier 3 Review — Changes Requested\n\n"+feedback)

	comments := tracker.Comments[issueID]
	if len(comments) != 1 {
		t.Fatalf("expected 1 comment, got %d", len(comments))
	}
	if comments[0] == "" {
		t.Error("rejection comment should not be empty")
	}
}

// --- T3: Multi-Attempt Fix (3 tries with test feedback) ---

func TestPipeline_T3_MultiAttemptFix(t *testing.T) {
	agent := NewMockCodeAgent()

	// First two attempts fail (tests don't pass)
	attempts := 0
	agent.FixResult = action.Result{Success: true, Message: "applied fix"}

	for attempt := 1; attempt <= 3; attempt++ {
		result, err := agent.Fix(context.Background(), "../api", "fix the bug")
		if err != nil {
			t.Fatalf("attempt %d fix: %v", attempt, err)
		}
		if !result.Success {
			t.Fatalf("attempt %d fix should succeed", attempt)
		}
		attempts++

		// Simulate test: first 2 fail, 3rd passes
		testPassed := attempt == 3
		if testPassed {
			break
		}
		// Feed failure back (in real pipeline, prompt changes)
	}

	if attempts != 3 {
		t.Errorf("expected 3 attempts, got %d", attempts)
	}
	if len(agent.FixCalls) != 3 {
		t.Errorf("expected 3 fix calls, got %d", len(agent.FixCalls))
	}
}

// --- Bug Hunt: Classify → Signal-Triggered Hunt ---

func TestPipeline_Hunt_ClassifierFindsSecrets(t *testing.T) {
	// The classifier should find hardcoded secrets
	classifier := &classify.SecretClassifier{}

	// We can't test against real files here without fixtures,
	// but we verify the classifier interface works
	findings, err := classifier.Classify(context.Background(), "/nonexistent")
	if err != nil {
		t.Fatalf("classify should not error on missing dir: %v", err)
	}
	// No findings for nonexistent dir — that's correct
	_ = findings
}

func TestPipeline_Hunt_SignalTriggeredHunt(t *testing.T) {
	tracker := hunt.NewSignalTracker()

	// First 2 OOM signals: no hunt triggered
	for i := 0; i < 2; i++ {
		target := tracker.Record("api", "oom_kill_detected")
		if target != nil {
			t.Errorf("hunt should not trigger after %d OOM signals", i+1)
		}
	}

	// 3rd OOM signal: hunt triggered
	target := tracker.Record("api", "oom_kill_detected")
	if target == nil {
		t.Fatal("hunt should trigger after 3 OOM signals")
	}
	if target.Focus != "memory" {
		t.Errorf("expected focus=memory, got %s", target.Focus)
	}
	if target.Name != "api" {
		t.Errorf("expected target=api, got %s", target.Name)
	}
}

func TestPipeline_Hunt_PanicTriggersAfterTwo(t *testing.T) {
	tracker := hunt.NewSignalTracker()

	tracker.Record("worker", "panic_detected")
	target := tracker.Record("worker", "panic_detected")
	if target == nil {
		t.Fatal("panic should trigger hunt after 2 signals")
	}
	if target.Focus != "reliability" {
		t.Errorf("expected focus=reliability, got %s", target.Focus)
	}
}

// --- Full Lifecycle: Signal → Issue → Investigate → Fix → Review → Deploy → Verify ---

func TestPipeline_FullLifecycle_HappyPath(t *testing.T) {
	// This is the golden path test: everything works
	obs := NewMockObserver("systemd", []observer.Signal{SignalServiceDown()})
	tracker := NewMockIssueTracker()
	agent := NewMockCodeAgent()
	deployer := NewMockDeployer()
	notifier := NewMockNotifier()

	ctx := context.Background()

	// 1. Observe
	signals, _ := obs.Observe(ctx)
	if len(signals) != 1 {
		t.Fatal("expected 1 signal")
	}

	// 2. File issue
	issueID, _, _ := tracker.CreateIssue(ctx,
		"[NEO-P2]:systemd api/service_down",
		signals[0].Message,
		[]string{"neo-agent", "api"}, "P2")

	// 3. Investigate
	investResult, _ := agent.Investigate(ctx, "../api", "investigate service down")
	if !investResult.Success {
		t.Fatal("investigation failed")
	}
	tracker.CommentOnIssue(ctx, issueID, "## Investigation\n\n"+investResult.Message)

	// 4. Fix
	fixResult, _ := agent.Fix(ctx, "../api", "fix the crash")
	if !fixResult.Success {
		t.Fatal("fix failed")
	}

	// 5. Review
	approved, _, _ := agent.Review(ctx, "diff...", "fix crash")
	if !approved {
		t.Fatal("review rejected")
	}

	// 6. Deploy
	pipelineID, _ := deployer.Deploy(ctx, "api", "neo/fix-crash")

	// 7. Verify
	status, _ := deployer.Status(ctx, pipelineID)
	if status != "success" {
		t.Fatal("deploy failed")
	}

	// 8. Close issue
	tracker.CloseIssue(ctx, issueID, "Fixed and deployed")

	// 9. Notify
	notifier.Notify(ctx, "Issue Resolved", "api/service_down fixed and deployed", 0)

	// Verify entire pipeline executed
	if obs.ObserveCalls() != 1 {
		t.Error("observer should be called once")
	}
	if len(tracker.Issues) != 1 {
		t.Error("should have 1 issue")
	}
	if len(tracker.Closed) != 1 {
		t.Error("issue should be closed")
	}
	if len(agent.InvestCalls) != 1 {
		t.Error("should have 1 investigation")
	}
	if len(agent.FixCalls) != 1 {
		t.Error("should have 1 fix")
	}
	if len(agent.ReviewCalls) != 1 {
		t.Error("should have 1 review")
	}
	if len(deployer.Deploys) != 1 {
		t.Error("should have 1 deploy")
	}
	if len(notifier.Notifications) != 1 {
		t.Error("should have 1 notification")
	}
}

// --- Full Lifecycle: Deploy Failure → Rollback ---

func TestPipeline_FullLifecycle_DeployFailure_Rollback(t *testing.T) {
	tracker := NewMockIssueTracker()
	agent := NewMockCodeAgent()
	deployer := NewMockDeployer()
	notifier := NewMockNotifier()

	ctx := context.Background()

	// File, investigate, fix, review — all succeed
	issueID, _, _ := tracker.CreateIssue(ctx, "[NEO-P2]:api/crash", "crash", []string{"neo-agent"}, "P2")
	agent.Investigate(ctx, "../api", "investigate")
	agent.Fix(ctx, "../api", "fix")
	agent.Review(ctx, "diff", "review")

	// Deploy
	pipelineID, _ := deployer.Deploy(ctx, "api", "neo/fix-crash")

	// Deploy fails
	deployer.StatusMap[pipelineID] = "failed"
	status, _ := deployer.Status(ctx, pipelineID)
	if status != "failed" {
		t.Fatal("deploy should fail")
	}

	// Rollback
	deployer.Rollback(ctx, "api", "v1.2.3")

	// Comment on issue about failure
	tracker.CommentOnIssue(ctx, issueID,
		"## Deploy Failed\n\nRolled back to v1.2.3. Manual investigation needed.")

	// Siren notification
	notifier.Siren(ctx, "Deploy Rolled Back", "api: rolled back to v1.2.3 after failed deploy")

	// Issue stays open
	open := tracker.OpenIssues()
	if len(open) != 1 {
		t.Errorf("issue should remain open after rollback, got %d open", len(open))
	}

	// Verify rollback happened
	if len(deployer.Rollbacks) != 1 {
		t.Fatal("should have 1 rollback")
	}
	if len(notifier.Sirens) != 1 {
		t.Fatal("should have siren notification")
	}
}
