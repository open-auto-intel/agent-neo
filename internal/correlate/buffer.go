package correlate

import (
	"sync"
	"time"

	"github.com/open-auto-intel/agent-neo/internal/observer"
)

// SignalBuffer holds recent signals for temporal correlation.
type SignalBuffer struct {
	mu      sync.RWMutex
	signals []timestampedSignal
	maxAge  time.Duration
}

type timestampedSignal struct {
	Signal observer.Signal
	Time   time.Time
}

// NewSignalBuffer creates a signal buffer with a max age window.
func NewSignalBuffer(maxAge time.Duration) *SignalBuffer {
	return &SignalBuffer{maxAge: maxAge}
}

// Add records a signal.
func (b *SignalBuffer) Add(sig observer.Signal) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.signals = append(b.signals, timestampedSignal{Signal: sig, Time: time.Now()})
	b.prune()
}

// AddBatch records multiple signals.
func (b *SignalBuffer) AddBatch(signals []observer.Signal) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	for _, sig := range signals {
		b.signals = append(b.signals, timestampedSignal{Signal: sig, Time: now})
	}
	b.prune()
}

// Recent returns all signals within the max age window.
func (b *SignalBuffer) Recent() []observer.Signal {
	b.mu.RLock()
	defer b.mu.RUnlock()
	cutoff := time.Now().Add(-b.maxAge)
	var result []observer.Signal
	for _, ts := range b.signals {
		if ts.Time.After(cutoff) {
			result = append(result, ts.Signal)
		}
	}
	return result
}

// Since returns signals since a specific time.
func (b *SignalBuffer) Since(t time.Time) []observer.Signal {
	b.mu.RLock()
	defer b.mu.RUnlock()
	var result []observer.Signal
	for _, ts := range b.signals {
		if ts.Time.After(t) {
			result = append(result, ts.Signal)
		}
	}
	return result
}

func (b *SignalBuffer) prune() {
	cutoff := time.Now().Add(-b.maxAge)
	start := 0
	for i, ts := range b.signals {
		if ts.Time.After(cutoff) {
			start = i
			break
		}
	}
	if start > 0 {
		b.signals = b.signals[start:]
	}
}

// ChangeBuffer holds recent change events.
type ChangeBuffer struct {
	mu      sync.RWMutex
	events  []ChangeEvent
	maxAge  time.Duration
}

// NewChangeBuffer creates a change event buffer.
func NewChangeBuffer(maxAge time.Duration) *ChangeBuffer {
	return &ChangeBuffer{maxAge: maxAge}
}

// Add records a change event.
func (b *ChangeBuffer) Add(event ChangeEvent) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.events = append(b.events, event)
	b.prune()
}

// Recent returns change events within the max age window.
func (b *ChangeBuffer) Recent() []ChangeEvent {
	b.mu.RLock()
	defer b.mu.RUnlock()
	cutoff := time.Now().Add(-b.maxAge)
	var result []ChangeEvent
	for _, e := range b.events {
		if e.Time.After(cutoff) {
			result = append(result, e)
		}
	}
	return result
}

// Since returns changes since a specific time.
func (b *ChangeBuffer) Since(t time.Time) []ChangeEvent {
	b.mu.RLock()
	defer b.mu.RUnlock()
	var result []ChangeEvent
	for _, e := range b.events {
		if e.Time.After(t) {
			result = append(result, e)
		}
	}
	return result
}

func (b *ChangeBuffer) prune() {
	cutoff := time.Now().Add(-b.maxAge)
	start := 0
	for i, e := range b.events {
		if e.Time.After(cutoff) {
			start = i
			break
		}
	}
	if start > 0 {
		b.events = b.events[start:]
	}
}
