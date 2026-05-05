// Package testutil provides mock implementations of all external dependencies
// for pipeline integration testing. Every mock records calls for assertions.
package testutil

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/open-auto-intel/agent-neo/internal/action"
	"github.com/open-auto-intel/agent-neo/internal/observer"
	"github.com/open-auto-intel/agent-neo/internal/skills"
)

// --- Mock Observer ---

// MockObserver returns preset signals.
type MockObserver struct {
	name    string
	signals []observer.Signal
	healthy bool
	calls   int
	mu      sync.Mutex
}

func NewMockObserver(name string, signals []observer.Signal) *MockObserver {
	return &MockObserver{name: name, signals: signals, healthy: true}
}

func (o *MockObserver) Name() string { return o.name }
func (o *MockObserver) Healthy(_ context.Context) bool { return o.healthy }
func (o *MockObserver) Observe(_ context.Context) ([]observer.Signal, error) {
	o.mu.Lock()
	o.calls++
	o.mu.Unlock()
	return o.signals, nil
}
func (o *MockObserver) ObserveCalls() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.calls
}

// --- Mock Issue Tracker ---

// MockIssueTracker records all issue operations in memory.
type MockIssueTracker struct {
	mu      sync.Mutex
	Issues  []MockIssue
	nextID  int
	Closed  []int
	Comments map[int][]string
}

type MockIssue struct {
	ID       int
	Title    string
	Body     string
	Labels   []string
	Severity string
	Status   string // open, closed
}

func NewMockIssueTracker() *MockIssueTracker {
	return &MockIssueTracker{
		Comments: make(map[int][]string),
	}
}

func (t *MockIssueTracker) CreateIssue(_ context.Context, title, body string, labels []string, severity string) (int, string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.nextID++
	t.Issues = append(t.Issues, MockIssue{
		ID: t.nextID, Title: title, Body: body, Labels: labels, Severity: severity, Status: "open",
	})
	return t.nextID, fmt.Sprintf("https://mock/issues/%d", t.nextID), nil
}

func (t *MockIssueTracker) CommentOnIssue(_ context.Context, issueID int, comment string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.Comments[issueID] = append(t.Comments[issueID], comment)
	return nil
}

func (t *MockIssueTracker) CloseIssue(_ context.Context, issueID int, comment string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.Closed = append(t.Closed, issueID)
	if comment != "" {
		t.Comments[issueID] = append(t.Comments[issueID], comment)
	}
	for i := range t.Issues {
		if t.Issues[i].ID == issueID {
			t.Issues[i].Status = "closed"
		}
	}
	return nil
}

func (t *MockIssueTracker) OpenIssues() []MockIssue {
	t.mu.Lock()
	defer t.mu.Unlock()
	var open []MockIssue
	for _, iss := range t.Issues {
		if iss.Status == "open" {
			open = append(open, iss)
		}
	}
	return open
}

// --- Mock Code Agent ---

// MockCodeAgent records fix/investigate/review calls and returns preset results.
type MockCodeAgent struct {
	mu             sync.Mutex
	FixCalls       []MockFixCall
	InvestCalls    []string
	ReviewCalls    []MockReviewCall
	FixResult      action.Result
	InvestResult   action.Result
	ReviewApproved bool
	ReviewFeedback string
	DeployCalls    []MockDeployCall
	DeployStatus   string // success, failure
}

type MockFixCall struct {
	ServiceDir string
	Prompt     string
}

type MockReviewCall struct {
	Diff    string
	Context string
}

type MockDeployCall struct {
	Service string
	Ref     string
}

func NewMockCodeAgent() *MockCodeAgent {
	return &MockCodeAgent{
		FixResult:      action.Result{Success: true, Message: "fixed"},
		InvestResult:   action.Result{Success: true, Message: "investigated"},
		ReviewApproved: true,
		ReviewFeedback: "LGTM",
		DeployStatus:   "success",
	}
}

func (a *MockCodeAgent) Fix(_ context.Context, serviceDir, prompt string) (action.Result, error) {
	a.mu.Lock()
	a.FixCalls = append(a.FixCalls, MockFixCall{serviceDir, prompt})
	a.mu.Unlock()
	return a.FixResult, nil
}

func (a *MockCodeAgent) Investigate(_ context.Context, serviceDir, prompt string) (action.Result, error) {
	a.mu.Lock()
	a.InvestCalls = append(a.InvestCalls, prompt)
	a.mu.Unlock()
	return a.InvestResult, nil
}

func (a *MockCodeAgent) Review(_ context.Context, diff, ctx string) (bool, string, error) {
	a.mu.Lock()
	a.ReviewCalls = append(a.ReviewCalls, MockReviewCall{diff, ctx})
	a.mu.Unlock()
	return a.ReviewApproved, a.ReviewFeedback, nil
}

// --- Mock Deployer ---

type MockDeployer struct {
	mu          sync.Mutex
	Deploys     []MockDeployCall
	Rollbacks   []string
	StatusMap   map[string]string // pipelineID → status
	DeployError error
}

func NewMockDeployer() *MockDeployer {
	return &MockDeployer{StatusMap: map[string]string{}}
}

func (d *MockDeployer) Deploy(_ context.Context, service, ref string) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.Deploys = append(d.Deploys, MockDeployCall{service, ref})
	if d.DeployError != nil {
		return "", d.DeployError
	}
	pipelineID := fmt.Sprintf("pipeline-%d", len(d.Deploys))
	d.StatusMap[pipelineID] = "success"
	return pipelineID, nil
}

func (d *MockDeployer) Status(_ context.Context, pipelineID string) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if s, ok := d.StatusMap[pipelineID]; ok {
		return s, nil
	}
	return "unknown", nil
}

func (d *MockDeployer) Rollback(_ context.Context, service, ref string) error {
	d.mu.Lock()
	d.Rollbacks = append(d.Rollbacks, service)
	d.mu.Unlock()
	return nil
}

// --- Mock Skill ---

type MockSkill struct {
	name   string
	desc   string
	result skills.Result
	calls  []map[string]string
	mu     sync.Mutex
}

func NewMockSkill(name, desc string, result skills.Result) *MockSkill {
	return &MockSkill{name: name, desc: desc, result: result}
}

func (s *MockSkill) Name() string        { return s.name }
func (s *MockSkill) Description() string { return s.desc }
func (s *MockSkill) Execute(_ context.Context, input map[string]string) (skills.Result, error) {
	s.mu.Lock()
	s.calls = append(s.calls, input)
	s.mu.Unlock()
	return s.result, nil
}
func (s *MockSkill) Calls() []map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

// --- Mock Notifier ---

type MockNotifier struct {
	mu      sync.Mutex
	Notifications []MockNotification
	Sirens        []MockNotification
}

type MockNotification struct {
	Title    string
	Message  string
	Priority int
}

func NewMockNotifier() *MockNotifier { return &MockNotifier{} }

func (n *MockNotifier) Notify(_ context.Context, title, message string, priority int) error {
	n.mu.Lock()
	n.Notifications = append(n.Notifications, MockNotification{title, message, priority})
	n.mu.Unlock()
	return nil
}

func (n *MockNotifier) Siren(_ context.Context, title, message string) error {
	n.mu.Lock()
	n.Sirens = append(n.Sirens, MockNotification{title, message, 2})
	n.mu.Unlock()
	return nil
}

// --- Test Clock ---

type TestClock struct {
	now time.Time
}

func NewTestClock(t time.Time) *TestClock { return &TestClock{now: t} }
func (c *TestClock) Now() time.Time       { return c.now }
func (c *TestClock) Advance(d time.Duration) { c.now = c.now.Add(d) }
