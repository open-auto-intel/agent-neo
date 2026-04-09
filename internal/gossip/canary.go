package gossip

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"time"
)

// CanaryObserver watches canary peers and decides whether to adopt or reject their version.
type CanaryObserver struct {
	state    *State
	protocol *Protocol
	window   time.Duration // observation window before adopting
	client   *http.Client
	onAdopt  func(version, binaryPath string) // called when canary passes and we want to update
}

// SetAdoptHandler sets the callback for when a version is adopted.
// The handler should drain the worker and restart with the new binary.
func (c *CanaryObserver) SetAdoptHandler(handler func(version, binaryPath string)) {
	c.onAdopt = handler
}

// NewCanaryObserver creates a canary observer.
func NewCanaryObserver(state *State, protocol *Protocol, window time.Duration) *CanaryObserver {
	return &CanaryObserver{
		state:    state,
		protocol: protocol,
		window:   window,
		client:   &http.Client{Timeout: 5 * time.Second},
	}
}

// Run periodically checks canary health and decides whether to adopt.
func (c *CanaryObserver) Run(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.checkCanaries(ctx)
		}
	}
}

func (c *CanaryObserver) checkCanaries(ctx context.Context) {
	c.state.mu.RLock()
	canaries := make(map[string]*CanaryInfo)
	for k, v := range c.state.Canaries {
		canaries[k] = v
	}
	c.state.mu.RUnlock()

	for version, canary := range canaries {
		// Skip if already rejected
		if c.state.IsRejected(version) {
			c.state.mu.Lock()
			delete(c.state.Canaries, version)
			c.state.mu.Unlock()
			continue
		}

		// Get canary's current state
		peer := c.state.Peers[canary.WorkerID]
		if peer == nil {
			continue
		}

		// Check if canary is alive
		health := c.checkPeerHealth(ctx, peer.Address)

		c.state.mu.Lock()
		canary.Healthy = health.Alive && health.ErrorRate < 0.05
		canary.ErrorRate = health.ErrorRate
		canary.WorkDone = health.WorkCompleted
		c.state.mu.Unlock()

		elapsed := time.Since(canary.StartedAt)

		if !health.Alive {
			// Canary is dead — reject the version
			log.Printf("[gossip] canary %s for %s is DEAD — rejecting", canary.WorkerID, version)
			c.protocol.RejectVersion(ctx, version, version, fmt.Sprintf("canary %s died", canary.WorkerID))
			continue
		}

		if health.ErrorRate > 0.05 {
			// Canary has high error rate — reject
			log.Printf("[gossip] canary %s for %s has error rate %.2f%% — rejecting",
				canary.WorkerID, version, health.ErrorRate*100)
			c.protocol.RejectVersion(ctx, version, version,
				fmt.Sprintf("canary %s error rate %.2f%%", canary.WorkerID, health.ErrorRate*100))
			continue
		}

		if elapsed < c.window {
			// Still observing
			log.Printf("[gossip] canary %s for %s: healthy, observing (%.0f/%s remaining)",
				canary.WorkerID, version, (c.window - elapsed).Seconds(), c.window)
			continue
		}

		// Canary passed observation window + is healthy + has done work
		if health.WorkCompleted > 0 {
			log.Printf("[gossip] canary %s for %s PASSED — adopting update", canary.WorkerID, version)
			c.adoptVersion(ctx, version, peer)
		} else {
			log.Printf("[gossip] canary %s for %s passed window but no work completed — waiting", canary.WorkerID, version)
		}
	}
}

// HealthCheck is the result of probing a peer's health.
type HealthCheck struct {
	Alive         bool
	ErrorRate     float64
	WorkCompleted int
	Version       string
}

func (c *CanaryObserver) checkPeerHealth(ctx context.Context, address string) HealthCheck {
	url := fmt.Sprintf("http://%s/api/neo/gossip/state", address)
	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)

	resp, err := c.client.Do(req)
	if err != nil {
		return HealthCheck{Alive: false}
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		return HealthCheck{Alive: false}
	}

	body, _ := io.ReadAll(resp.Body)
	var state struct {
		Version       string  `json:"version"`
		ErrorRate     float64 `json:"error_rate"`
		WorkCompleted int     `json:"work_completed"`
	}
	if json.Unmarshal(body, &state) != nil {
		return HealthCheck{Alive: true} // alive but can't parse
	}

	return HealthCheck{
		Alive:         true,
		ErrorRate:     state.ErrorRate,
		WorkCompleted: state.WorkCompleted,
		Version:       state.Version,
	}
}

func (c *CanaryObserver) adoptVersion(ctx context.Context, version string, source *PeerState) {
	log.Printf("[gossip] ADOPTING version %s (source: %s at %s)", version, source.WorkerID, source.Address)

	// Clean up canary tracking
	c.state.mu.Lock()
	delete(c.state.Canaries, version)
	c.state.mu.Unlock()

	// Download binary from peer
	destPath := fmt.Sprintf("%s/neo-%s", os.TempDir(), version)
	url := fmt.Sprintf("http://%s/api/neo/binary?version=%s", source.Address, version)

	log.Printf("[gossip] downloading binary from %s", url)
	cmd := exec.CommandContext(ctx, "curl", "-sf", "-o", destPath, url)
	if out, err := cmd.CombinedOutput(); err != nil {
		log.Printf("[gossip] download failed: %v (%s) — will retry next cycle", err, string(out))
		return
	}
	os.Chmod(destPath, 0755)

	// Trigger drain + restart via callback (set by whoever owns the worker lifecycle)
	if c.onAdopt != nil {
		c.onAdopt(version, destPath)
	} else {
		log.Printf("[gossip] binary downloaded to %s — no drain handler registered, manual restart needed", destPath)
	}
}
