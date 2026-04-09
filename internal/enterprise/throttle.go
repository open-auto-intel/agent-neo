package enterprise

import (
	"sync"
	"time"
)

// Throttle enforces rate limits on Neo operations.
type Throttle struct {
	mu sync.Mutex

	MaxConcurrentWorkers      int
	MaxInvestigationsPerHour  int
	MaxHuntsPerDay            int
	MaxLLMCallsPerMinute      int

	// Sliding window counters
	investigationTimes []time.Time
	huntTimes          []time.Time
	llmCallTimes       []time.Time
	activeWorkers      int
}

// NewThrottle creates a throttle with the given limits. Zero = unlimited.
func NewThrottle(maxWorkers, maxInvestPerHour, maxHuntsPerDay, maxLLMPerMin int) *Throttle {
	return &Throttle{
		MaxConcurrentWorkers:     maxWorkers,
		MaxInvestigationsPerHour: maxInvestPerHour,
		MaxHuntsPerDay:           maxHuntsPerDay,
		MaxLLMCallsPerMinute:     maxLLMPerMin,
	}
}

// CanStartWorker checks if another worker can start.
func (t *Throttle) CanStartWorker() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.MaxConcurrentWorkers <= 0 {
		return true
	}
	return t.activeWorkers < t.MaxConcurrentWorkers
}

// WorkerStarted increments active worker count.
func (t *Throttle) WorkerStarted() {
	t.mu.Lock()
	t.activeWorkers++
	t.mu.Unlock()
}

// WorkerStopped decrements active worker count.
func (t *Throttle) WorkerStopped() {
	t.mu.Lock()
	if t.activeWorkers > 0 {
		t.activeWorkers--
	}
	t.mu.Unlock()
}

// CanInvestigate checks if another investigation is allowed this hour.
func (t *Throttle) CanInvestigate() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.MaxInvestigationsPerHour <= 0 {
		return true
	}
	t.investigationTimes = pruneOlderThan(t.investigationTimes, time.Hour)
	return len(t.investigationTimes) < t.MaxInvestigationsPerHour
}

// RecordInvestigation tracks an investigation for rate limiting.
func (t *Throttle) RecordInvestigation() {
	t.mu.Lock()
	t.investigationTimes = append(t.investigationTimes, time.Now())
	t.mu.Unlock()
}

// CanHunt checks if another bug hunt is allowed today.
func (t *Throttle) CanHunt() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.MaxHuntsPerDay <= 0 {
		return true
	}
	t.huntTimes = pruneOlderThan(t.huntTimes, 24*time.Hour)
	return len(t.huntTimes) < t.MaxHuntsPerDay
}

// RecordHunt tracks a hunt for rate limiting.
func (t *Throttle) RecordHunt() {
	t.mu.Lock()
	t.huntTimes = append(t.huntTimes, time.Now())
	t.mu.Unlock()
}

// CanCallLLM checks if another LLM API call is allowed this minute.
func (t *Throttle) CanCallLLM() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.MaxLLMCallsPerMinute <= 0 {
		return true
	}
	t.llmCallTimes = pruneOlderThan(t.llmCallTimes, time.Minute)
	return len(t.llmCallTimes) < t.MaxLLMCallsPerMinute
}

// RecordLLMCall tracks an LLM call for rate limiting.
func (t *Throttle) RecordLLMCall() {
	t.mu.Lock()
	t.llmCallTimes = append(t.llmCallTimes, time.Now())
	t.mu.Unlock()
}

// Status returns current throttle state for admin display.
type ThrottleStatus struct {
	ActiveWorkers            int `json:"active_workers"`
	MaxWorkers               int `json:"max_workers"`
	InvestigationsThisHour   int `json:"investigations_this_hour"`
	MaxInvestigationsPerHour int `json:"max_investigations_per_hour"`
	HuntsToday               int `json:"hunts_today"`
	MaxHuntsPerDay           int `json:"max_hunts_per_day"`
	LLMCallsThisMinute       int `json:"llm_calls_this_minute"`
	MaxLLMCallsPerMinute     int `json:"max_llm_calls_per_minute"`
}

func (t *Throttle) Status() ThrottleStatus {
	t.mu.Lock()
	defer t.mu.Unlock()
	return ThrottleStatus{
		ActiveWorkers:            t.activeWorkers,
		MaxWorkers:               t.MaxConcurrentWorkers,
		InvestigationsThisHour:   len(pruneOlderThan(t.investigationTimes, time.Hour)),
		MaxInvestigationsPerHour: t.MaxInvestigationsPerHour,
		HuntsToday:               len(pruneOlderThan(t.huntTimes, 24*time.Hour)),
		MaxHuntsPerDay:           t.MaxHuntsPerDay,
		LLMCallsThisMinute:       len(pruneOlderThan(t.llmCallTimes, time.Minute)),
		MaxLLMCallsPerMinute:     t.MaxLLMCallsPerMinute,
	}
}

func pruneOlderThan(times []time.Time, window time.Duration) []time.Time {
	cutoff := time.Now().Add(-window)
	var kept []time.Time
	for _, t := range times {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	return kept
}
