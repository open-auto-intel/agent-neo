// Package hunt manages the proactive bug hunting queue.
// When T3 has free cycles, it picks repos from the queue and hunts for bugs.
// The queue is git-aware — repos re-enter when new commits appear.
// Signals can trigger targeted hunts (e.g., OOM signals trigger memory leak analysis).
package hunt

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Target is a repo in the hunt queue.
type Target struct {
	Name    string
	Dir     string
	Lang    string
	Reason  string // "" for rolling, "oom:3" for signal-triggered
	Focus   string // "" for general, "memory" for targeted hunt
}

// Queue manages the rolling bug hunt queue.
type Queue struct {
	mu       sync.Mutex
	targets  []Target
	current  int
	lastSHA  map[string]string // repo name → last hunted commit SHA
	lastHunt map[string]time.Time

	// Signal-triggered priority queue (cuts ahead of rolling)
	priority []Target
}

// New creates an empty hunt queue.
func New() *Queue {
	return &Queue{
		lastSHA:  make(map[string]string),
		lastHunt: make(map[string]time.Time),
	}
}

// AddTarget adds a repo to the rolling queue.
func (q *Queue) AddTarget(name, dir, lang string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, t := range q.targets {
		if t.Name == name {
			return
		}
	}
	q.targets = append(q.targets, Target{Name: name, Dir: dir, Lang: lang})
}

// QueueTargetedHunt adds a signal-triggered hunt to the priority queue.
// These run before rolling hunts. Focus narrows what the classifier looks for.
func (q *Queue) QueueTargetedHunt(name, dir, lang, reason, focus string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	// Don't queue duplicates
	for _, t := range q.priority {
		if t.Name == name && t.Focus == focus {
			return
		}
	}
	q.priority = append(q.priority, Target{
		Name:   name,
		Dir:    dir,
		Lang:   lang,
		Reason: reason,
		Focus:  focus,
	})
}

// HasWork returns true if there's anything to hunt.
func (q *Queue) HasWork() bool {
	q.mu.Lock()
	defer q.mu.Unlock()

	// Priority queue always has work
	if len(q.priority) > 0 {
		return true
	}

	// Check rolling queue for repos with new commits
	for _, t := range q.targets {
		if t.Dir == "" {
			continue
		}
		currentSHA := getHeadSHA(t.Dir)
		if currentSHA != "" && currentSHA != q.lastSHA[t.Name] {
			return true
		}
	}
	return false
}

// Next returns the next target to hunt. Priority queue first, then rolling.
// Returns nil if nothing needs hunting.
func (q *Queue) Next() *Target {
	q.mu.Lock()
	defer q.mu.Unlock()

	// Priority queue first (signal-triggered hunts)
	if len(q.priority) > 0 {
		t := q.priority[0]
		q.priority = q.priority[1:]
		return &t
	}

	// Rolling queue — find next repo with new commits
	if len(q.targets) == 0 {
		return nil
	}

	// Cycle through targets starting from current position
	for i := 0; i < len(q.targets); i++ {
		idx := (q.current + i) % len(q.targets)
		t := q.targets[idx]
		if t.Dir == "" {
			continue
		}

		currentSHA := getHeadSHA(t.Dir)
		if currentSHA == "" {
			continue
		}
		if currentSHA == q.lastSHA[t.Name] {
			continue
		}

		q.current = (idx + 1) % len(q.targets)
		return &t
	}

	return nil
}

// Complete marks a target as hunted at the current commit SHA.
func (q *Queue) Complete(name, dir string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	sha := getHeadSHA(dir)
	if sha != "" {
		q.lastSHA[name] = sha
	}
	q.lastHunt[name] = time.Now()
}

// Stats returns queue statistics.
func (q *Queue) Stats() (total, pending, priority int) {
	q.mu.Lock()
	defer q.mu.Unlock()

	total = len(q.targets)
	priority = len(q.priority)

	for _, t := range q.targets {
		if t.Dir == "" {
			continue
		}
		sha := getHeadSHA(t.Dir)
		if sha != "" && sha != q.lastSHA[t.Name] {
			pending++
		}
	}
	return
}

// getHeadSHA returns the current HEAD SHA of a git repo.
func getHeadSHA(dir string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "rev-parse", "HEAD")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// SignalTracker tracks recurring signals to detect patterns that should trigger
// targeted bug hunts. Example: 3 OOM signals on the same service → hunt for memory leaks.
type SignalTracker struct {
	mu     sync.Mutex
	counts map[string][]time.Time // "service:signal_type" → timestamps
}

// NewSignalTracker creates a signal tracker.
func NewSignalTracker() *SignalTracker {
	return &SignalTracker{counts: make(map[string][]time.Time)}
}

// Record tracks a signal occurrence. Returns a targeted hunt if thresholds are met.
func (st *SignalTracker) Record(service, signalName string) *Target {
	st.mu.Lock()
	defer st.mu.Unlock()

	key := service + ":" + signalName
	now := time.Now()
	cutoff := now.Add(-24 * time.Hour)

	// Clean old entries and add new
	var recent []time.Time
	for _, t := range st.counts[key] {
		if t.After(cutoff) {
			recent = append(recent, t)
		}
	}
	recent = append(recent, now)
	st.counts[key] = recent

	// Check thresholds
	return st.checkThreshold(service, signalName, len(recent))
}

func (st *SignalTracker) checkThreshold(service, signal string, count int) *Target {
	// Signal patterns that trigger targeted hunts
	type rule struct {
		signalContains string
		minCount       int
		focus          string
		reason         string
	}

	rules := []rule{
		// Memory
		{"oom", 3, "memory", "OOM detected %dx in 24h — hunting for memory leaks"},
		{"memory_pressure", 3, "memory", "memory pressure %dx in 24h — hunting for memory leaks"},
		{"heap", 3, "memory", "heap pressure %dx in 24h — hunting for allocation hotspots"},

		// CPU
		{"cpu_throttl", 3, "cpu", "CPU throttling %dx in 24h — hunting for hot loops and unbounded concurrency"},
		{"cpu_saturat", 3, "cpu", "CPU saturation %dx in 24h — hunting for compute-heavy operations"},
		{"load_average", 3, "cpu", "high load average %dx in 24h — hunting for CPU oversubscription"},

		// Disk / Filesystem
		{"disk_pressure", 3, "filesystem", "disk pressure %dx in 24h — hunting for log/temp file leaks"},
		{"disk_full", 2, "filesystem", "disk full %dx in 24h — hunting for unbounded writes"},
		{"inode", 2, "filesystem", "inode exhaustion %dx in 24h — hunting for small file proliferation"},
		{"stale_mount", 2, "filesystem", "stale NFS mount %dx in 24h — check NFS server and mount options"},

		// Network
		{"connection_refused", 5, "network", "connection refused %dx in 24h — hunting for port/service binding issues"},
		{"connection_timeout", 5, "network", "connection timeouts %dx in 24h — hunting for network path issues"},
		{"connection_reset", 5, "network", "connection resets %dx in 24h — hunting for keepalive/buffer issues"},
		{"dns_failure", 3, "network", "DNS failures %dx in 24h — hunting for resolver/NXDOMAIN issues"},
		{"packet_loss", 3, "network", "packet loss %dx in 24h — check interface errors, MTU, congestion"},
		{"socket_exhaust", 2, "network", "socket exhaustion %dx in 24h — hunting for connection pool leaks"},
		{"port_exhaust", 2, "network", "ephemeral port exhaustion %dx in 24h — hunting for connection leaks"},
		{"tls_handshake", 3, "network", "TLS handshake failures %dx in 24h — check certs, cipher suites, SNI"},
		{"bandwidth", 3, "network", "bandwidth saturation %dx in 24h — check for bulk transfers or DDoS"},

		// Process / reliability
		{"crash", 5, "reliability", "service crashed %dx in 24h — hunting for crash root cause"},
		{"panic", 2, "reliability", "panic detected %dx in 24h — hunting for nil dereferences and race conditions"},
		{"restart", 5, "reliability", "service restarting %dx in 24h — hunting for crash loop root cause"},
		{"timeout", 5, "performance", "timeouts %dx in 24h — hunting for slow operations"},
		{"deadlock", 1, "reliability", "deadlock detected — hunting for lock ordering issues"},
	}

	lower := strings.ToLower(signal)
	for _, r := range rules {
		if strings.Contains(lower, r.signalContains) && count >= r.minCount {
			return &Target{
				Name:   service,
				Reason: fmt.Sprintf(r.reason, count),
				Focus:  r.focus,
			}
		}
	}

	return nil
}
