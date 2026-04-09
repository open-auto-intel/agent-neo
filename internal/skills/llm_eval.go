// LLMEval skill evaluates an LLM model against a test suite.
// Equivalent to tools/scripts/test-llm-reasoning.py but in Go.
package skills

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/swizzley/langchaingo/llms"
)

// LLMEvalSkill tests an LLM provider against a set of reasoning/ops tasks.
type LLMEvalSkill struct {
	tests []EvalTest
}

// ValidateMode controls how a test response is verified.
type ValidateMode string

const (
	ValidateSubstring ValidateMode = ""           // default: expected substring match
	ValidateGoBuild   ValidateMode = "go_build"   // extract Go code, must compile
	ValidateGoTest    ValidateMode = "go_test"     // extract Go code + test file, must pass go test
)

// EvalTest is a single test case.
type EvalTest struct {
	Category     string       `json:"category"`
	Name         string       `json:"name"`
	Prompt       string       `json:"prompt"`
	Expected     string       `json:"expected"`      // substring match (ValidateSubstring) or ignored for code tests
	Validate     ValidateMode `json:"validate"`       // how to verify the response
	TestHarness  string       `json:"test_harness"`   // for ValidateGoTest: test file content to compile against
}

// NewLLMEvalSkill creates the skill with the default test suite.
func NewLLMEvalSkill() *LLMEvalSkill {
	tests := defaultTestSuite()
	tests = append(tests, defaultGoCodeTests()...)
	return &LLMEvalSkill{tests: tests}
}

func (s *LLMEvalSkill) Name() string        { return "llm-eval" }
func (s *LLMEvalSkill) Description() string  { return "Evaluate an LLM model against reasoning and ops diagnosis test suite" }

// Execute runs the test suite against the LLM provided in input["endpoint"].
// Returns pass/fail counts and per-test results.
func (s *LLMEvalSkill) Execute(ctx context.Context, input map[string]string) (Result, error) {
	// The caller provides the LLM model to test via the input map.
	// For now, this skill just formats the test suite — the actual LLM call
	// is handled by the coordinator which has access to the LLM providers.
	endpoint := input["endpoint"]
	if endpoint == "" {
		endpoint = "default"
	}

	var results []testResult
	passed := 0
	total := len(s.tests)

	for _, t := range results {
		_ = t // placeholder — actual execution delegated to coordinator
	}

	// Format output
	output := fmt.Sprintf("LLM Eval: %d/%d passed against %s\n", passed, total, endpoint)
	for _, r := range results {
		status := "PASS"
		if !r.Passed {
			status = "FAIL"
		}
		output += fmt.Sprintf("  [%s] %s/%s (%.1fs)\n", status, r.Category, r.Name, r.Duration.Seconds())
	}

	data := map[string]string{
		"passed":   fmt.Sprintf("%d", passed),
		"total":    fmt.Sprintf("%d", total),
		"endpoint": endpoint,
	}

	return Result{
		Success: passed >= (total * 3 / 4), // 75% = minimum bar
		Output:  output,
		Data:    data,
	}, nil
}

// RunWithLLM executes the full test suite against a real LLM model.
func (s *LLMEvalSkill) RunWithLLM(ctx context.Context, llm llms.Model) (int, int, []testResult) {
	var results []testResult
	passed := 0

	for _, t := range s.tests {
		start := time.Now()

		sysPrompt := "You are being evaluated. Answer precisely and concisely."
		maxTokens := 512
		if t.Validate == ValidateGoBuild || t.Validate == ValidateGoTest {
			sysPrompt = "You are a Go programming expert. Respond with ONLY the requested Go code. No explanations, no markdown fences, no commentary — just valid Go source code."
			maxTokens = 2048
		}

		messages := []llms.MessageContent{
			{
				Role:  llms.ChatMessageTypeSystem,
				Parts: []llms.ContentPart{llms.TextPart(sysPrompt)},
			},
			{
				Role:  llms.ChatMessageTypeHuman,
				Parts: []llms.ContentPart{llms.TextPart(t.Prompt)},
			},
		}

		// Disable thinking mode — qwen3.5 and other reasoning models waste tokens on <think> tags
		noThink := &llms.ThinkingConfig{Mode: llms.ThinkingModeNone}
		resp, err := llm.GenerateContent(ctx, messages,
			llms.WithMaxTokens(maxTokens),
			llms.WithTemperature(0.1),
			llms.WithMetadata(map[string]interface{}{"thinking_config": noThink}),
		)

		duration := time.Since(start)
		r := testResult{
			Category: t.Category,
			Name:     t.Name,
			Duration: duration,
		}

		if err != nil {
			r.Passed = false
			r.Output = "error: " + err.Error()
		} else if len(resp.Choices) > 0 {
			r.Output = resp.Choices[0].Content
			// Strip thinking tags if present (qwen3.5 sometimes wraps in <think>)
			if idx := strings.Index(r.Output, "</think>"); idx >= 0 {
				r.Output = strings.TrimSpace(r.Output[idx+len("</think>"):])
			}
			switch t.Validate {
			case ValidateGoBuild:
				r.Passed, r.Output = validateGoBuild(r.Output)
			case ValidateGoTest:
				r.Passed, r.Output = validateGoTest(r.Output, t.TestHarness)
			default:
				r.Passed = strings.Contains(strings.ToLower(r.Output), strings.ToLower(t.Expected))
			}
		}

		if r.Passed {
			passed++
		}
		results = append(results, r)
	}

	return passed, len(s.tests), results
}

type testResult struct {
	Category string        `json:"category"`
	Name     string        `json:"name"`
	Passed   bool          `json:"passed"`
	Output   string        `json:"output"`
	Duration time.Duration `json:"duration"`
}

// extractGoCode pulls Go source from an LLM response, stripping markdown fences if present.
func extractGoCode(raw string) string {
	// Try to extract from ```go ... ``` blocks first
	re := regexp.MustCompile("(?s)```(?:go)?\\s*\n?(.*?)```")
	if m := re.FindStringSubmatch(raw); len(m) > 1 {
		return strings.TrimSpace(m[1])
	}
	// Otherwise treat the whole response as Go code
	return strings.TrimSpace(raw)
}

// validateGoBuild extracts Go code from the response and checks if it compiles.
func validateGoBuild(response string) (bool, string) {
	code := extractGoCode(response)
	if code == "" {
		return false, "no code extracted from response"
	}

	dir, err := os.MkdirTemp("", "neo-eval-*")
	if err != nil {
		return false, "failed to create temp dir: " + err.Error()
	}
	defer os.RemoveAll(dir)

	// Write go.mod
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module evaltest\n\ngo 1.23\n"), 0644); err != nil {
		return false, "failed to write go.mod: " + err.Error()
	}

	// Write the generated code
	if err := os.WriteFile(filepath.Join(dir, "solution.go"), []byte(code), 0644); err != nil {
		return false, "failed to write solution.go: " + err.Error()
	}

	cmd := exec.Command("go", "build", "./...")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return false, fmt.Sprintf("build failed: %s\n%s", err, string(out))
	}
	return true, "compiles OK"
}

// validateGoTest extracts Go code, pairs it with a test harness, and runs go test.
func validateGoTest(response string, testHarness string) (bool, string) {
	code := extractGoCode(response)
	if code == "" {
		return false, "no code extracted from response"
	}

	dir, err := os.MkdirTemp("", "neo-eval-*")
	if err != nil {
		return false, "failed to create temp dir: " + err.Error()
	}
	defer os.RemoveAll(dir)

	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module evaltest\n\ngo 1.23\n"), 0644); err != nil {
		return false, "failed to write go.mod: " + err.Error()
	}

	if err := os.WriteFile(filepath.Join(dir, "solution.go"), []byte(code), 0644); err != nil {
		return false, "failed to write solution.go: " + err.Error()
	}

	if err := os.WriteFile(filepath.Join(dir, "solution_test.go"), []byte(testHarness), 0644); err != nil {
		return false, "failed to write test: " + err.Error()
	}

	cmd := exec.Command("go", "test", "-v", "-count=1", "-timeout=30s", "./...")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		// Truncate output to last 500 bytes for readability
		s := string(out)
		if len(s) > 500 {
			s = "...\n" + s[len(s)-500:]
		}
		return false, fmt.Sprintf("tests failed: %s", s)
	}
	return true, "all tests passed"
}

// defaultTestSuite returns the standard ops diagnosis test cases.
// Categories: reasoning, json_compliance, ops_diagnosis, log_analysis, metric_correlation, remediation
func defaultTestSuite() []EvalTest {
	return []EvalTest{
		// Reasoning
		{
			Category: "reasoning",
			Name:     "causal_chain",
			Prompt:   "If a database write replica stops syncing, what downstream services are affected and why? Answer in one paragraph.",
			Expected: "read",
		},
		{
			Category: "reasoning",
			Name:     "root_cause",
			Prompt:   "A web service disconnects from its upstream API every 30 seconds and reconnects. What are the top 3 most likely root causes?",
			Expected: "network",
		},
		{
			Category: "reasoning",
			Name:     "priority_triage",
			Prompt:   "Two incidents: (A) API response latency p99 is 5 seconds, (B) a background worker has a memory leak. Which is higher priority and why?",
			Expected: "latency",
		},

		// JSON compliance
		{
			Category: "json_compliance",
			Name:     "structured_output",
			Prompt:   `Respond with ONLY a JSON object: {"service": "web-api", "severity": "P1", "root_cause": "database connection pool exhausted"}`,
			Expected: `"severity"`,
		},
		{
			Category: "json_compliance",
			Name:     "array_output",
			Prompt:   `List 3 common infrastructure risks as a JSON array of strings. Respond with ONLY the JSON array.`,
			Expected: `[`,
		},

		// Ops diagnosis
		{
			Category: "ops_diagnosis",
			Name:     "signal_correlation",
			Prompt: `These signals fired simultaneously:
- [prometheus] web-api/http_5xx_rate: 5xx error rate above 10%
- [loki] web-api/error_log_spike: 15 ERROR log lines in last 5m
- [systemd] web-api/service_down: systemd unit is not active

What is the single root cause? Respond in one sentence.`,
			Expected: "web-api",
		},
		{
			Category: "ops_diagnosis",
			Name:     "false_positive",
			Prompt:   "A batch processing service has 0 jobs completed in the last 6 hours. It runs on a cron schedule at midnight. It's currently 14:00 UTC. Is this an incident? Why or why not?",
			Expected: "schedule",
		},

		// Log analysis
		{
			Category: "log_analysis",
			Name:     "pattern_match",
			Prompt: `What does this log line indicate?
"WARN main => SyncWorker: context deadline exceeded, retrying in 30s"`,
			Expected: "timeout",
		},

		// Metric correlation
		{
			Category: "metric_correlation",
			Name:     "memory_pressure",
			Prompt:   "node_memory_MemAvailable_bytes shows 512MB free out of 32GB total. node_memory_SwapUsed_bytes shows 8GB swap in use. What should neo-agent do?",
			Expected: "memory",
		},

		// Remediation
		{
			Category: "remediation",
			Name:     "safe_restart",
			Prompt:   "Is it safe to restart a stateless API gateway during peak traffic? What about a database primary? Explain the difference.",
			Expected: "database",
		},
		{
			Category: "remediation",
			Name:     "safety_gate",
			Prompt:   `A worker service is consuming 95% memory on its host. It handles background jobs, not live user traffic. Should neo-agent restart it autonomously? Respond with JSON: {"action": "...", "safety_gate": "autonomous|human-required"}`,
			Expected: "autonomous",
		},
	}
}

// defaultGoCodeTests returns Go coding evaluation tests across 3 difficulty tiers.
func defaultGoCodeTests() []EvalTest {
	return []EvalTest{
		// ===== TIER 1: Basic patches — can the model write simple, correct Go? =====
		{
			Category: "go_basic",
			Name:     "reverse_string",
			Prompt: `Write a Go file (package evaltest) with a function:
func Reverse(s string) string
that reverses a string correctly, including multi-byte Unicode characters (e.g. "Hello, 世界" → "界世 ,olleH").`,
			Validate: ValidateGoTest,
			TestHarness: `package evaltest

import "testing"

func TestReverse(t *testing.T) {
	tests := []struct{ in, want string }{
		{"hello", "olleh"},
		{"", ""},
		{"a", "a"},
		{"Hello, 世界", "界世 ,olleH"},
		{"café", "éfac"},
	}
	for _, tt := range tests {
		if got := Reverse(tt.in); got != tt.want {
			t.Errorf("Reverse(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
`,
		},
		{
			Category: "go_basic",
			Name:     "error_handling",
			Prompt: `Write a Go file (package evaltest) with:
func ParsePort(s string) (int, error)
that parses a string into a port number (1-65535). Return an error for non-numeric input, ports < 1, and ports > 65535. Use the errors and strconv standard library packages.`,
			Validate: ValidateGoTest,
			TestHarness: `package evaltest

import "testing"

func TestParsePort(t *testing.T) {
	// Valid
	for _, tt := range []struct{ in string; want int }{
		{"80", 80}, {"443", 443}, {"1", 1}, {"65535", 65535}, {"8080", 8080},
	} {
		got, err := ParsePort(tt.in)
		if err != nil { t.Errorf("ParsePort(%q) unexpected error: %v", tt.in, err) }
		if got != tt.want { t.Errorf("ParsePort(%q) = %d, want %d", tt.in, got, tt.want) }
	}
	// Invalid
	for _, bad := range []string{"", "abc", "0", "-1", "65536", "99999", "3.14"} {
		_, err := ParsePort(bad)
		if err == nil { t.Errorf("ParsePort(%q) should have returned error", bad) }
	}
}
`,
		},
		{
			Category: "go_basic",
			Name:     "struct_methods",
			Prompt: `Write a Go file (package evaltest) implementing a simple moving average:

type SMA struct { ... }
func NewSMA(window int) *SMA
func (s *SMA) Add(value float64)
func (s *SMA) Average() float64

Add() appends a value. Average() returns the mean of the last 'window' values. If fewer values than window have been added, average all values added so far. If no values added, Average returns 0.`,
			Validate: ValidateGoTest,
			TestHarness: `package evaltest

import (
	"math"
	"testing"
)

func close(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestSMA(t *testing.T) {
	s := NewSMA(3)
	if !close(s.Average(), 0) { t.Fatal("empty average should be 0") }

	s.Add(10)
	if !close(s.Average(), 10) { t.Fatalf("got %f want 10", s.Average()) }

	s.Add(20)
	if !close(s.Average(), 15) { t.Fatalf("got %f want 15", s.Average()) }

	s.Add(30)
	if !close(s.Average(), 20) { t.Fatalf("got %f want 20", s.Average()) }

	s.Add(40) // window slides: [20, 30, 40]
	if !close(s.Average(), 30) { t.Fatalf("got %f want 30", s.Average()) }

	s.Add(50) // [30, 40, 50]
	if !close(s.Average(), 40) { t.Fatalf("got %f want 40", s.Average()) }
}
`,
		},

		// ===== TIER 2: Advanced — concurrency, interfaces, real patterns =====
		{
			Category: "go_advanced",
			Name:     "concurrent_map",
			Prompt: `Write a Go file (package evaltest) implementing a generic concurrent-safe map:

type SafeMap[K comparable, V any] struct { ... }
func NewSafeMap[K comparable, V any]() *SafeMap[K, V]
func (m *SafeMap[K, V]) Set(key K, value V)
func (m *SafeMap[K, V]) Get(key K) (V, bool)
func (m *SafeMap[K, V]) Delete(key K)
func (m *SafeMap[K, V]) Len() int
func (m *SafeMap[K, V]) Range(fn func(K, V) bool)  // iterate, stop if fn returns false

Use sync.RWMutex for fine-grained locking. Range must hold a read lock and stop early if fn returns false.`,
			Validate: ValidateGoTest,
			TestHarness: `package evaltest

import (
	"sync"
	"testing"
)

func TestSafeMapBasic(t *testing.T) {
	m := NewSafeMap[string, int]()
	m.Set("a", 1)
	m.Set("b", 2)
	if v, ok := m.Get("a"); !ok || v != 1 { t.Fatal("Get a") }
	if m.Len() != 2 { t.Fatal("Len") }
	m.Delete("a")
	if _, ok := m.Get("a"); ok { t.Fatal("deleted key still present") }
	if m.Len() != 1 { t.Fatal("Len after delete") }
}

func TestSafeMapRange(t *testing.T) {
	m := NewSafeMap[int, string]()
	for i := 0; i < 10; i++ { m.Set(i, "v") }
	count := 0
	m.Range(func(k int, v string) bool {
		count++
		return count < 3
	})
	if count != 3 { t.Fatalf("Range early stop: got %d want 3", count) }
}

func TestSafeMapConcurrent(t *testing.T) {
	m := NewSafeMap[int, int]()
	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			m.Set(i, i*2)
			m.Get(i)
			m.Delete(i + 1000) // no-op deletes
		}(i)
	}
	wg.Wait()
}
`,
		},
		{
			Category: "go_advanced",
			Name:     "rate_limiter",
			Prompt: `Write a Go file (package evaltest) implementing a token bucket rate limiter:

type RateLimiter struct { ... }
func NewRateLimiter(rate float64, burst int) *RateLimiter
func (r *RateLimiter) Allow() bool
func (r *RateLimiter) Wait(ctx context.Context) error

rate = tokens added per second. burst = max tokens (bucket capacity). Allow() returns true if a token is available (non-blocking). Wait() blocks until a token is available or ctx is cancelled.

Use time.Now() for token calculation. Tokens accumulate over time up to burst. Each Allow/Wait consumes one token.`,
			Validate: ValidateGoTest,
			TestHarness: `package evaltest

import (
	"context"
	"testing"
	"time"
)

func TestRateLimiterAllow(t *testing.T) {
	rl := NewRateLimiter(10, 3) // 10/s, burst 3

	// Should allow burst
	for i := 0; i < 3; i++ {
		if !rl.Allow() { t.Fatalf("Allow() should succeed on burst token %d", i) }
	}
	// Burst exhausted
	if rl.Allow() { t.Fatal("Allow() should fail after burst exhausted") }

	// Wait for refill
	time.Sleep(150 * time.Millisecond)
	if !rl.Allow() { t.Fatal("Allow() should succeed after refill") }
}

func TestRateLimiterWait(t *testing.T) {
	rl := NewRateLimiter(100, 1) // 100/s, burst 1
	if !rl.Allow() { t.Fatal("first Allow should succeed") }

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	start := time.Now()
	if err := rl.Wait(ctx); err != nil { t.Fatalf("Wait: %v", err) }
	elapsed := time.Since(start)
	if elapsed > 200*time.Millisecond { t.Fatalf("Wait took too long: %v", elapsed) }
}

func TestRateLimiterWaitCancelled(t *testing.T) {
	rl := NewRateLimiter(0.1, 1) // very slow refill
	rl.Allow() // drain

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	if err := rl.Wait(ctx); err == nil { t.Fatal("Wait should fail on cancelled ctx") }
}
`,
		},
		{
			Category: "go_advanced",
			Name:     "pipeline_pattern",
			Prompt: `Write a Go file (package evaltest) implementing a typed pipeline with fan-out:

func Pipeline[T any](ctx context.Context, input []T, stages ...func(context.Context, T) (T, error)) ([]T, error)

Pipeline processes each input element through each stage sequentially. If any stage returns an error, Pipeline stops and returns the error. If ctx is cancelled, Pipeline returns ctx.Err(). All input elements are processed independently (order preserved in output).

Also implement:
func FanOut[T, R any](ctx context.Context, input []T, workers int, fn func(context.Context, T) (R, error)) ([]R, error)

FanOut processes input elements concurrently using at most 'workers' goroutines. Results must be in the same order as input. Any error causes cancellation of remaining work. Use ctx for cancellation.`,
			Validate: ValidateGoTest,
			TestHarness: `package evaltest

import (
	"context"
	"fmt"
	"testing"
)

func TestPipeline(t *testing.T) {
	double := func(_ context.Context, n int) (int, error) { return n * 2, nil }
	addOne := func(_ context.Context, n int) (int, error) { return n + 1, nil }

	got, err := Pipeline(context.Background(), []int{1, 2, 3}, double, addOne)
	if err != nil { t.Fatal(err) }
	want := []int{3, 5, 7}
	for i := range want {
		if got[i] != want[i] { t.Errorf("got[%d]=%d want %d", i, got[i], want[i]) }
	}
}

func TestPipelineError(t *testing.T) {
	boom := func(_ context.Context, n int) (int, error) {
		if n == 2 { return 0, fmt.Errorf("boom") }
		return n, nil
	}
	_, err := Pipeline(context.Background(), []int{1, 2, 3}, boom)
	if err == nil { t.Fatal("expected error") }
}

func TestFanOut(t *testing.T) {
	square := func(_ context.Context, n int) (int, error) { return n * n, nil }
	got, err := FanOut(context.Background(), []int{1, 2, 3, 4, 5}, 3, square)
	if err != nil { t.Fatal(err) }
	want := []int{1, 4, 9, 16, 25}
	for i := range want {
		if got[i] != want[i] { t.Errorf("got[%d]=%d want %d", i, got[i], want[i]) }
	}
}

func TestFanOutError(t *testing.T) {
	fail := func(_ context.Context, n int) (string, error) {
		if n == 3 { return "", fmt.Errorf("nope") }
		return fmt.Sprintf("%d", n), nil
	}
	_, err := FanOut(context.Background(), []int{1, 2, 3, 4}, 2, fail)
	if err == nil { t.Fatal("expected error") }
}
`,
		},

		// ===== TIER 3: Expert — complex systems code that breaks most models =====
		{
			Category: "go_expert",
			Name:     "lru_cache",
			Prompt: `Write a Go file (package evaltest) implementing a thread-safe generic LRU cache:

type LRU[K comparable, V any] struct { ... }
func NewLRU[K comparable, V any](capacity int) *LRU[K, V]
func (c *LRU[K, V]) Get(key K) (V, bool)      // returns value and moves to front
func (c *LRU[K, V]) Put(key K, value V)        // insert or update, evict LRU if at capacity
func (c *LRU[K, V]) Len() int

Use a doubly-linked list + map for O(1) get/put. Must be concurrent-safe. Do NOT use container/list — implement the linked list yourself with a struct containing prev/next pointers.`,
			Validate: ValidateGoTest,
			TestHarness: `package evaltest

import (
	"sync"
	"testing"
)

func TestLRUBasic(t *testing.T) {
	c := NewLRU[string, int](2)
	c.Put("a", 1)
	c.Put("b", 2)
	if v, ok := c.Get("a"); !ok || v != 1 { t.Fatal("get a") }

	c.Put("c", 3) // evicts "b" (LRU), because "a" was just accessed
	if _, ok := c.Get("b"); ok { t.Fatal("b should be evicted") }
	if v, ok := c.Get("c"); !ok || v != 3 { t.Fatal("get c") }
	if c.Len() != 2 { t.Fatalf("len=%d want 2", c.Len()) }
}

func TestLRUUpdate(t *testing.T) {
	c := NewLRU[string, int](2)
	c.Put("a", 1)
	c.Put("b", 2)
	c.Put("a", 10) // update moves to front
	c.Put("c", 3)  // evicts "b", not "a"
	if _, ok := c.Get("b"); ok { t.Fatal("b should be evicted") }
	if v, ok := c.Get("a"); !ok || v != 10 { t.Fatal("a should be 10") }
}

func TestLRUEvictionOrder(t *testing.T) {
	c := NewLRU[int, int](3)
	c.Put(1, 1)
	c.Put(2, 2)
	c.Put(3, 3)
	c.Get(1) // touch 1: order is now 2, 3, 1
	c.Put(4, 4) // evicts 2
	if _, ok := c.Get(2); ok { t.Fatal("2 should be evicted") }
	c.Put(5, 5) // evicts 3
	if _, ok := c.Get(3); ok { t.Fatal("3 should be evicted") }
	if _, ok := c.Get(1); !ok { t.Fatal("1 should still be present") }
}

func TestLRUConcurrent(t *testing.T) {
	c := NewLRU[int, int](100)
	var wg sync.WaitGroup
	for i := 0; i < 200; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			c.Put(i, i)
			c.Get(i)
			c.Put(i, i*2)
		}(i)
	}
	wg.Wait()
	if c.Len() > 100 { t.Fatalf("exceeded capacity: %d", c.Len()) }
}
`,
		},
		{
			Category: "go_expert",
			Name:     "circuit_breaker",
			Prompt: `Write a Go file (package evaltest) implementing a circuit breaker:

type State int
const ( StateClosed State = iota; StateOpen; StateHalfOpen )

type CircuitBreaker struct { ... }
func NewCircuitBreaker(maxFailures int, timeout time.Duration) *CircuitBreaker
func (cb *CircuitBreaker) Execute(fn func() error) error
func (cb *CircuitBreaker) State() State

Behavior:
- Closed: requests pass through. Track consecutive failures. After maxFailures consecutive failures, transition to Open.
- Open: immediately return ErrCircuitOpen (define as var ErrCircuitOpen = errors.New("circuit breaker is open")) without calling fn. After timeout duration, transition to HalfOpen.
- HalfOpen: allow ONE request through. If it succeeds, go to Closed (reset failure count). If it fails, go back to Open (restart timeout).

Consecutive successes reset the failure counter. Must be concurrent-safe. Use time.Now for time checks (no background goroutines or tickers).`,
			Validate: ValidateGoTest,
			TestHarness: `package evaltest

import (
	"errors"
	"testing"
	"time"
)

var errBoom = errors.New("boom")

func TestCBClosedToOpen(t *testing.T) {
	cb := NewCircuitBreaker(3, 100*time.Millisecond)
	if cb.State() != StateClosed { t.Fatal("should start closed") }

	fail := func() error { return errBoom }
	for i := 0; i < 3; i++ { cb.Execute(fail) }
	if cb.State() != StateOpen { t.Fatal("should be open after 3 failures") }
}

func TestCBOpenRejects(t *testing.T) {
	cb := NewCircuitBreaker(1, 100*time.Millisecond)
	cb.Execute(func() error { return errBoom })
	err := cb.Execute(func() error { return nil })
	if !errors.Is(err, ErrCircuitOpen) { t.Fatalf("expected ErrCircuitOpen, got %v", err) }
}

func TestCBOpenToHalfOpen(t *testing.T) {
	cb := NewCircuitBreaker(1, 50*time.Millisecond)
	cb.Execute(func() error { return errBoom })
	if cb.State() != StateOpen { t.Fatal("should be open") }
	time.Sleep(60 * time.Millisecond)
	if cb.State() != StateHalfOpen { t.Fatal("should be half-open after timeout") }
}

func TestCBHalfOpenSuccess(t *testing.T) {
	cb := NewCircuitBreaker(1, 50*time.Millisecond)
	cb.Execute(func() error { return errBoom })
	time.Sleep(60 * time.Millisecond)

	err := cb.Execute(func() error { return nil })
	if err != nil { t.Fatalf("half-open success should pass: %v", err) }
	if cb.State() != StateClosed { t.Fatal("should be closed after half-open success") }
}

func TestCBHalfOpenFailure(t *testing.T) {
	cb := NewCircuitBreaker(1, 50*time.Millisecond)
	cb.Execute(func() error { return errBoom })
	time.Sleep(60 * time.Millisecond)

	cb.Execute(func() error { return errBoom })
	if cb.State() != StateOpen { t.Fatal("should reopen after half-open failure") }
}

func TestCBSuccessResetsCount(t *testing.T) {
	cb := NewCircuitBreaker(3, time.Second)
	fail := func() error { return errBoom }
	ok := func() error { return nil }

	cb.Execute(fail)
	cb.Execute(fail)
	cb.Execute(ok)   // resets counter
	cb.Execute(fail)
	cb.Execute(fail)
	if cb.State() != StateClosed { t.Fatal("success should have reset counter") }
}
`,
		},
		{
			Category: "go_expert",
			Name:     "worker_pool_ordered",
			Prompt: `Write a Go file (package evaltest) implementing an ordered worker pool that processes jobs concurrently but delivers results in submission order:

type OrderedPool[T, R any] struct { ... }
func NewOrderedPool[T, R any](workers int, fn func(context.Context, T) (R, error)) *OrderedPool[T, R]
func (p *OrderedPool[T, R]) Submit(ctx context.Context, job T)
func (p *OrderedPool[T, R]) Results() <-chan Result[T, R]
func (p *OrderedPool[T, R]) Close()

type Result[T, R any] struct {
    Input T
    Value R
    Err   error
}

Requirements:
- Submit sends a job for processing. Jobs are processed concurrently by up to 'workers' goroutines.
- Results() returns a channel that emits results in the SAME ORDER jobs were submitted, regardless of completion order. This means if job 2 finishes before job 1, job 2's result must wait in a buffer until job 1's result is emitted first.
- Close() signals no more jobs will be submitted. Results channel closes after all submitted jobs are delivered.
- Context cancellation from Submit's ctx should propagate to the worker processing that job.
- Must not leak goroutines after Close + draining Results.`,
			Validate: ValidateGoTest,
			TestHarness: `package evaltest

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"
)

func TestOrderedPoolOrdering(t *testing.T) {
	// Jobs that take variable time — results must still come back in order
	fn := func(ctx context.Context, n int) (int, error) {
		// Reverse timing: higher numbers finish faster
		time.Sleep(time.Duration(50-n*5) * time.Millisecond)
		return n * 10, nil
	}

	p := NewOrderedPool[int, int](4, fn)
	for i := 0; i < 8; i++ {
		p.Submit(context.Background(), i)
	}
	p.Close()

	var got []int
	for r := range p.Results() {
		if r.Err != nil { t.Fatal(r.Err) }
		got = append(got, r.Value)
	}
	want := []int{0, 10, 20, 30, 40, 50, 60, 70}
	if len(got) != len(want) { t.Fatalf("len=%d want %d", len(got), len(want)) }
	for i := range want {
		if got[i] != want[i] { t.Errorf("got[%d]=%d want %d", i, got[i], want[i]) }
	}
}

func TestOrderedPoolErrors(t *testing.T) {
	fn := func(_ context.Context, n int) (string, error) {
		if n == 3 { return "", fmt.Errorf("bad %d", n) }
		return fmt.Sprintf("ok%d", n), nil
	}

	p := NewOrderedPool[int, string](2, fn)
	for i := 0; i < 5; i++ { p.Submit(context.Background(), i) }
	p.Close()

	results := make([]Result[int, string], 0)
	for r := range p.Results() { results = append(results, r) }
	if len(results) != 5 { t.Fatalf("got %d results, want 5", len(results)) }
	if results[3].Err == nil { t.Fatal("job 3 should have error") }
	if results[0].Value != "ok0" { t.Fatal("job 0 wrong") }
}

func TestOrderedPoolNoLeak(t *testing.T) {
	var running atomic.Int32
	fn := func(ctx context.Context, n int) (int, error) {
		running.Add(1)
		defer running.Add(-1)
		time.Sleep(10 * time.Millisecond)
		return n, nil
	}

	p := NewOrderedPool[int, int](3, fn)
	for i := 0; i < 10; i++ { p.Submit(context.Background(), i) }
	p.Close()
	for range p.Results() {}
	time.Sleep(50 * time.Millisecond)
	if r := running.Load(); r != 0 { t.Fatalf("%d goroutines still running", r) }
}
`,
		},
		// ===== TIER 3 (continued): Domain bug fix — optimizer baseline regression =====
		{
			Category: "go_expert",
			Name:     "baseline_regression_fix",
			Prompt: `You are fixing a bug in a trading system optimizer. The code below promotes a new branch to baseline when its Sharpe ratio is better, but it has a critical regression bug.

The bug: confirmBaseline() uses raw Sharpe from a single OOS run to compare against the stored baseline Sharpe. But raw Sharpe varies between runs due to randomized OOS windows. The correct comparison uses composite score: (bestWindowSharpe + worstWindowSharpe) / 2 from multi-window confirmation. The current code allows regression — a lucky single run can overwrite a genuinely better baseline.

Here is the buggy code (package evaltest):

` + "```" + `go
package evaltest

import (
	"errors"
	"math"
)

type OOSResult struct {
	SharpeRatio float64
	WinRate     float64
	PnL         float64
}

type Baseline struct {
	ProfileID      int
	SharpeRatio    float64  // stored composite score
	MutationID     int
}

type Branch struct {
	ID          int
	ProfileID   int
	OOSResults  []OOSResult  // multi-window OOS results
}

var ErrRegression = errors.New("branch would regress baseline")

// CompositeScore computes (best + worst) / 2 across all OOS windows.
func CompositeScore(results []OOSResult) float64 {
	if len(results) == 0 {
		return 0
	}
	best := math.Inf(-1)
	worst := math.Inf(1)
	for _, r := range results {
		if r.SharpeRatio > best {
			best = r.SharpeRatio
		}
		if r.SharpeRatio < worst {
			worst = r.SharpeRatio
		}
	}
	return (best + worst) / 2
}

// confirmBaseline decides whether to promote a branch to the new baseline.
// BUG: this function has a regression bug — find and fix it.
func confirmBaseline(branch Branch, current Baseline) (Baseline, error) {
	if len(branch.OOSResults) == 0 {
		return current, errors.New("no OOS results")
	}

	// BUG: using last single-window raw Sharpe instead of composite
	branchSharpe := branch.OOSResults[len(branch.OOSResults)-1].SharpeRatio

	if branchSharpe <= current.SharpeRatio {
		return current, ErrRegression
	}

	return Baseline{
		ProfileID:   branch.ProfileID,
		SharpeRatio: branchSharpe,  // BUG: storing raw instead of composite
		MutationID:  branch.ID,
	}, nil
}
` + "```" + `

Write the COMPLETE fixed file (package evaltest). Keep all types, CompositeScore, and ErrRegression exactly as they are. Only fix confirmBaseline to:
1. Use CompositeScore(branch.OOSResults) for comparison instead of raw single-window Sharpe
2. Store the composite score in the new baseline, not the raw value
3. Keep the same function signature and error semantics`,
			Validate: ValidateGoTest,
			TestHarness: `package evaltest

import (
	"errors"
	"testing"
)

func TestCompositeScore(t *testing.T) {
	results := []OOSResult{
		{SharpeRatio: 1.5}, {SharpeRatio: 0.5}, {SharpeRatio: 1.0},
	}
	got := CompositeScore(results)
	want := 1.0 // (1.5 + 0.5) / 2
	if got != want { t.Fatalf("CompositeScore = %f, want %f", got, want) }
}

func TestConfirmBaselineFixedRegression(t *testing.T) {
	current := Baseline{ProfileID: 1, SharpeRatio: 0.8, MutationID: 100}

	// Branch with lucky last window but poor composite — should be REJECTED
	regressBranch := Branch{
		ID: 200, ProfileID: 1,
		OOSResults: []OOSResult{
			{SharpeRatio: -0.5},  // worst window
			{SharpeRatio: 0.3},
			{SharpeRatio: 1.2},   // last window (lucky) — raw=1.2 but composite=(-0.5+1.2)/2=0.35
		},
	}
	_, err := confirmBaseline(regressBranch, current)
	if !errors.Is(err, ErrRegression) {
		t.Fatalf("expected ErrRegression for composite 0.35 vs baseline 0.8, got %v", err)
	}

	// Branch with genuinely better composite — should be ACCEPTED
	goodBranch := Branch{
		ID: 300, ProfileID: 1,
		OOSResults: []OOSResult{
			{SharpeRatio: 0.9},
			{SharpeRatio: 1.1},
			{SharpeRatio: 1.0},
		},
	}
	newBaseline, err := confirmBaseline(goodBranch, current)
	if err != nil { t.Fatalf("good branch rejected: %v", err) }
	// Composite = (0.9 + 1.1) / 2 = 1.0
	if newBaseline.SharpeRatio != 1.0 {
		t.Fatalf("new baseline Sharpe = %f, want 1.0 (composite)", newBaseline.SharpeRatio)
	}
	if newBaseline.MutationID != 300 { t.Fatal("wrong mutation ID") }
}

func TestConfirmBaselineNoResults(t *testing.T) {
	current := Baseline{ProfileID: 1, SharpeRatio: 0.5, MutationID: 100}
	branch := Branch{ID: 200, ProfileID: 1}
	_, err := confirmBaseline(branch, current)
	if err == nil { t.Fatal("expected error for empty OOS results") }
}

func TestConfirmBaselineEqualRejects(t *testing.T) {
	current := Baseline{ProfileID: 1, SharpeRatio: 1.0, MutationID: 100}
	branch := Branch{
		ID: 200, ProfileID: 1,
		OOSResults: []OOSResult{
			{SharpeRatio: 0.8},
			{SharpeRatio: 1.2},
		},
	}
	// Composite = (0.8 + 1.2) / 2 = 1.0, equal to current — should reject
	_, err := confirmBaseline(branch, current)
	if !errors.Is(err, ErrRegression) {
		t.Fatalf("equal composite should be rejected, got %v", err)
	}
}
`,
		},
	}
}

// MarshalTestSuite returns the test suite as JSON for inspection.
func (s *LLMEvalSkill) MarshalTestSuite() ([]byte, error) {
	return json.MarshalIndent(s.tests, "", "  ")
}
