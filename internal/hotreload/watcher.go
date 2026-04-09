// Package hotreload watches directories for file changes and triggers callbacks.
// Used for YAML correlators, skill templates, and config changes without restart.
package hotreload

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Watcher polls directories for file changes.
type Watcher struct {
	dirs     []string
	interval time.Duration
	onChange func(path string, content []byte) // called when a file changes
	hashes   map[string]string                 // path → content SHA
	mu       sync.Mutex
}

// NewWatcher creates a file watcher.
func NewWatcher(dirs []string, interval time.Duration, onChange func(string, []byte)) *Watcher {
	return &Watcher{
		dirs:     dirs,
		interval: interval,
		onChange: onChange,
		hashes:   make(map[string]string),
	}
}

// Run starts the watcher loop. Blocks until ctx is cancelled.
func (w *Watcher) Run(ctx context.Context) {
	// Initial scan — build hash map without triggering callbacks
	w.scan(true)

	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()

	log.Printf("[hotreload] watching %d directories (every %s)", len(w.dirs), w.interval)

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.scan(false)
		}
	}
}

func (w *Watcher) scan(initial bool) {
	w.mu.Lock()
	defer w.mu.Unlock()

	for _, dir := range w.dirs {
		filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() {
				return nil
			}
			if !strings.HasSuffix(info.Name(), ".yaml") && !strings.HasSuffix(info.Name(), ".yml") {
				return nil
			}

			data, err := os.ReadFile(path)
			if err != nil {
				return nil
			}

			hash := sha256hex(data)
			oldHash, known := w.hashes[path]

			if !known {
				// New file
				w.hashes[path] = hash
				if !initial {
					log.Printf("[hotreload] new file: %s", path)
					w.onChange(path, data)
				}
			} else if hash != oldHash {
				// Changed file
				w.hashes[path] = hash
				if !initial {
					log.Printf("[hotreload] changed: %s", path)
					w.onChange(path, data)
				}
			}

			return nil
		})
	}

	// Check for deleted files
	for path := range w.hashes {
		if _, err := os.Stat(path); os.IsNotExist(err) {
			delete(w.hashes, path)
			if !initial {
				log.Printf("[hotreload] deleted: %s", path)
			}
		}
	}
}

func sha256hex(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}
