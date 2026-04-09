// Drain protocol — worker gracefully stops accepting work, finishes current item,
// and restarts with a new binary. Work is never lost — unfinished items are Nack'd
// back to the queue.
package enterprise

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
)

// WorkerState tracks what a worker is currently doing for drain purposes.
type WorkerState struct {
	mu          sync.Mutex
	accepting   bool        // accepting new work?
	currentWork string      // ID of current work item (empty = idle)
	done        chan struct{} // closed when current work completes
	version     string
	binaryPath  string      // path to current binary
}

// NewWorkerState creates worker state for drain tracking.
func NewWorkerState(version, binaryPath string) *WorkerState {
	return &WorkerState{
		accepting:  true,
		done:       make(chan struct{}),
		version:    version,
		binaryPath: binaryPath,
	}
}

// IsAccepting returns true if the worker is accepting new work.
func (w *WorkerState) IsAccepting() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.accepting
}

// StartWork marks the worker as busy with a work item.
func (w *WorkerState) StartWork(itemID string) {
	w.mu.Lock()
	w.currentWork = itemID
	w.done = make(chan struct{})
	w.mu.Unlock()
}

// FinishWork marks the current work item as complete.
func (w *WorkerState) FinishWork() {
	w.mu.Lock()
	w.currentWork = ""
	ch := w.done
	w.mu.Unlock()

	select {
	case <-ch:
	default:
		close(ch)
	}
}

// CurrentWork returns the ID of the current work item.
func (w *WorkerState) CurrentWork() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.currentWork
}

// Drain stops accepting new work and waits for the current item to finish.
// Returns true if drained cleanly, false if timed out.
func (w *WorkerState) Drain(timeout time.Duration) bool {
	w.mu.Lock()
	w.accepting = false
	current := w.currentWork
	ch := w.done
	w.mu.Unlock()

	if current == "" {
		log.Printf("[drain] idle, ready immediately")
		return true
	}

	log.Printf("[drain] waiting for current work to finish: %s (timeout: %s)", current, timeout)

	select {
	case <-ch:
		log.Printf("[drain] current work completed, ready")
		return true
	case <-time.After(timeout):
		log.Printf("[drain] timeout waiting for %s — will Nack", current)
		return false
	}
}

// DrainAndRestart performs the full update cycle:
// 1. Stop accepting work
// 2. Wait for current work to finish (or Nack on timeout)
// 3. Download/swap binary
// 4. Exec into new binary (replaces current process)
func DrainAndRestart(ctx context.Context, worker *WorkerState, newBinaryPath string, drainTimeout time.Duration) error {
	log.Printf("[drain] starting drain for update")

	// 1. Drain
	clean := worker.Drain(drainTimeout)
	if !clean {
		log.Printf("[drain] timed out — current work will be Nack'd back to queue")
		// The Nack happens at the caller level (queue.Nack)
	}

	// 2. Verify new binary exists and is executable
	info, err := os.Stat(newBinaryPath)
	if err != nil {
		return fmt.Errorf("new binary not found: %w", err)
	}
	if info.Mode()&0111 == 0 {
		os.Chmod(newBinaryPath, 0755)
	}

	// 3. Replace current binary
	currentPath := worker.binaryPath
	if currentPath == "" {
		currentPath, _ = os.Executable()
	}

	backupPath := currentPath + ".bak"
	if err := os.Rename(currentPath, backupPath); err != nil {
		return fmt.Errorf("backup current binary: %w", err)
	}
	if err := copyFile(newBinaryPath, currentPath); err != nil {
		// Restore backup on failure
		os.Rename(backupPath, currentPath)
		return fmt.Errorf("install new binary: %w", err)
	}

	log.Printf("[drain] binary replaced: %s → %s", backupPath, currentPath)

	// 4. Exec into new binary (replaces this process)
	args := os.Args
	env := os.Environ()

	log.Printf("[drain] exec-ing into new binary: %s %v", currentPath, args[1:])
	return execBinary(currentPath, args, env)
}

// DownloadFromPeer downloads a binary from a gossip peer.
func DownloadFromPeer(ctx context.Context, peerAddress, version, destPath string) error {
	// For now: peers share binaries via a simple HTTP endpoint
	// In production: use artifact store (S3, NFS, container registry)
	url := fmt.Sprintf("http://%s/api/neo/binary?version=%s", peerAddress, version)

	cmd := exec.CommandContext(ctx, "curl", "-sf", "-o", destPath, url)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("download from %s: %v (%s)", peerAddress, err, string(out))
	}

	os.Chmod(destPath, 0755)
	return nil
}

// DownloadFromArtifact downloads a binary from an artifact store.
func DownloadFromArtifact(ctx context.Context, artifactURL, version, destPath string) error {
	url := fmt.Sprintf("%s/neo-%s", artifactURL, version)

	cmd := exec.CommandContext(ctx, "curl", "-sf", "-o", destPath, url)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("download from artifact: %v (%s)", err, string(out))
	}

	os.Chmod(destPath, 0755)
	return nil
}

func copyFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, data, 0755)
}

// execBinary replaces the current process with a new binary.
// On Unix this uses syscall.Exec. On other platforms it spawns + exits.
func execBinary(path string, args []string, env []string) error {
	// Use exec.Command as a portable fallback
	// On real Unix systems, you'd use syscall.Exec for true process replacement
	cmd := exec.Command(path, args[1:]...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin
	cmd.Env = env

	if err := cmd.Start(); err != nil {
		return err
	}

	// Exit current process — new one takes over
	os.Exit(0)
	return nil // unreachable
}

// TempBinaryPath returns a path for downloading a new binary version.
func TempBinaryPath(version string) string {
	return filepath.Join(os.TempDir(), fmt.Sprintf("neo-%s", version))
}
