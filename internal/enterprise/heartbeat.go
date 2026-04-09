package enterprise

import (
	"encoding/json"
	"net/http"
	"os"
	"sync/atomic"
	"time"
)

// Heartbeat tracks this worker's health for canary observation.
type Heartbeat struct {
	WorkerID      string
	Version       string
	StartedAt     time.Time
	workCompleted int64
	errors        int64
}

// NewHeartbeat creates a heartbeat tracker.
func NewHeartbeat(workerID, version string) *Heartbeat {
	return &Heartbeat{
		WorkerID:  workerID,
		Version:   version,
		StartedAt: time.Now(),
	}
}

// RecordWork increments the work completed counter.
func (h *Heartbeat) RecordWork() {
	atomic.AddInt64(&h.workCompleted, 1)
}

// RecordError increments the error counter.
func (h *Heartbeat) RecordError() {
	atomic.AddInt64(&h.errors, 1)
}

// ErrorRate returns errors / (work + errors). 0 if no work done yet.
func (h *Heartbeat) ErrorRate() float64 {
	work := atomic.LoadInt64(&h.workCompleted)
	errs := atomic.LoadInt64(&h.errors)
	total := work + errs
	if total == 0 {
		return 0
	}
	return float64(errs) / float64(total)
}

// HandleState serves the gossip state endpoint that canary observers check.
func (h *Heartbeat) HandleState(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"worker_id":      h.WorkerID,
		"version":        h.Version,
		"uptime":         time.Since(h.StartedAt).Round(time.Second).String(),
		"work_completed": atomic.LoadInt64(&h.workCompleted),
		"errors":         atomic.LoadInt64(&h.errors),
		"error_rate":     h.ErrorRate(),
	})
}

// HandleBinary serves the current binary for peer-to-peer binary transfer.
func HandleBinary(w http.ResponseWriter, r *http.Request) {
	// Serve the current running binary
	binaryPath, err := currentBinaryPath()
	if err != nil {
		http.Error(w, "cannot determine binary path", http.StatusInternalServerError)
		return
	}
	http.ServeFile(w, r, binaryPath)
}

func currentBinaryPath() (string, error) {
	return os.Executable()
}
