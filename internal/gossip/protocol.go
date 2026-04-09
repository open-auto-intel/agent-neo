package gossip

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	DefaultFanout     = 3
	DefaultTTL        = 10
	DefaultPeerMaxAge = 5 * time.Minute
	HeartbeatInterval = 30 * time.Second
)

// Protocol handles gossip message sending and receiving.
type Protocol struct {
	state       *State
	fanout      int
	client      *http.Client
	templateDir string // where to write received YAML files
	onFileReceived func(path string) // callback when a new file is hot-reloaded
}

// NewProtocol creates a gossip protocol handler.
func NewProtocol(state *State, templateDir string, onFileReceived func(string)) *Protocol {
	return &Protocol{
		state:          state,
		fanout:         DefaultFanout,
		client:         &http.Client{Timeout: 5 * time.Second},
		templateDir:    templateDir,
		onFileReceived: onFileReceived,
	}
}

// --- Sending ---

// AnnounceFile tells peers about a new/changed file.
func (p *Protocol) AnnounceFile(ctx context.Context, path string, content []byte) {
	sha := SHA256Sum(content)
	p.state.RecordFile(path, sha)

	msg := Message{
		Type:      MsgAnnounceFile,
		From:      p.state.WorkerID,
		FilePath:  path,
		FileSHA:   sha,
		Timestamp: time.Now(),
		TTL:       DefaultTTL,
	}

	p.broadcast(ctx, msg)
	log.Printf("[gossip] announced file %s (sha:%s)", path, sha[:8])
}

// AnnounceVersion tells peers about a new binary version.
func (p *Protocol) AnnounceVersion(ctx context.Context) {
	msg := Message{
		Type:      MsgAnnounceVersion,
		From:      p.state.WorkerID,
		Version:   p.state.Version,
		Timestamp: time.Now(),
		TTL:       DefaultTTL,
	}

	p.broadcast(ctx, msg)
	log.Printf("[gossip] announced version %s", p.state.Version)
}

// RejectVersion tells peers a version is bad (canary failed).
func (p *Protocol) RejectVersion(ctx context.Context, version, sha, reason string) {
	p.state.RejectVersion(sha, reason)

	msg := Message{
		Type:      MsgRejectVersion,
		From:      p.state.WorkerID,
		Version:   version,
		FileSHA:   sha,
		Reason:    reason,
		Timestamp: time.Now(),
		TTL:       DefaultTTL,
	}

	p.broadcast(ctx, msg)
	log.Printf("[gossip] REJECTED version %s: %s", version, reason)
}

// SendHeartbeat sends a heartbeat to all known peers.
func (p *Protocol) SendHeartbeat(ctx context.Context) {
	msg := Message{
		Type:      MsgHeartbeat,
		From:      p.state.WorkerID,
		Version:   p.state.Version,
		Timestamp: time.Now(),
	}
	p.broadcast(ctx, msg)
}

// broadcast sends a message to N random peers (fanout).
func (p *Protocol) broadcast(ctx context.Context, msg Message) {
	peers := p.state.RandomPeers(p.fanout, p.state.WorkerID)
	for _, peer := range peers {
		go p.send(ctx, peer.Address, msg)
	}
}

func (p *Protocol) send(ctx context.Context, address string, msg Message) error {
	data, _ := json.Marshal(msg)
	url := fmt.Sprintf("http://%s/api/neo/gossip/receive", address)

	req, _ := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")

	resp, err := p.client.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

// --- Receiving ---

// HandleMessage processes an incoming gossip message.
func (p *Protocol) HandleMessage(ctx context.Context, msg Message) {
	// Update peer state
	p.state.UpdatePeer(PeerState{
		WorkerID: msg.From,
		Version:  msg.Version,
		LastSeen: time.Now(),
		Healthy:  true,
	})

	switch msg.Type {
	case MsgAnnounceFile:
		p.handleAnnounceFile(ctx, msg)
	case MsgAnnounceVersion:
		p.handleAnnounceVersion(ctx, msg)
	case MsgRejectVersion:
		p.handleRejectVersion(msg)
	case MsgFileResponse:
		p.handleFileResponse(msg)
	case MsgHeartbeat:
		// Already updated peer state above
	}
}

func (p *Protocol) handleAnnounceFile(ctx context.Context, msg Message) {
	// Already have it?
	if p.state.HasFile(msg.FilePath, msg.FileSHA) {
		return
	}

	log.Printf("[gossip] peer %s has new file %s (sha:%s), requesting", msg.From, msg.FilePath, msg.FileSHA[:8])

	// Request the file content from the announcing peer
	peer := p.state.Peers[msg.From]
	if peer == nil {
		return
	}

	reqMsg := Message{
		Type:     MsgRequestFile,
		From:     p.state.WorkerID,
		FilePath: msg.FilePath,
		FileSHA:  msg.FileSHA,
	}

	// Send request and wait for response
	data, _ := json.Marshal(reqMsg)
	url := fmt.Sprintf("http://%s/api/neo/gossip/request", peer.Address)
	req, _ := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")

	resp, err := p.client.Do(req)
	if err != nil {
		log.Printf("[gossip] request file from %s failed: %v", msg.From, err)
		return
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	var response Message
	if json.Unmarshal(body, &response) != nil || len(response.FileData) == 0 {
		return
	}

	p.handleFileResponse(response)

	// Forward the announcement (we now have the file, become a seeder)
	if msg.TTL > 0 {
		msg.TTL--
		msg.From = p.state.WorkerID
		p.broadcast(ctx, msg)
	}
}

func (p *Protocol) handleFileResponse(msg Message) {
	// Verify SHA
	if SHA256Sum(msg.FileData) != msg.FileSHA {
		log.Printf("[gossip] file %s SHA mismatch, discarding", msg.FilePath)
		return
	}

	// Write to local filesystem
	destPath := filepath.Join(p.templateDir, msg.FilePath)
	if err := os.MkdirAll(filepath.Dir(destPath), 0755); err != nil {
		log.Printf("[gossip] mkdir for %s: %v", destPath, err)
		return
	}
	if err := os.WriteFile(destPath, msg.FileData, 0644); err != nil {
		log.Printf("[gossip] write %s: %v", destPath, err)
		return
	}

	p.state.RecordFile(msg.FilePath, msg.FileSHA)
	log.Printf("[gossip] received and loaded %s (sha:%s)", msg.FilePath, msg.FileSHA[:8])

	// Trigger hot-reload callback
	if p.onFileReceived != nil {
		p.onFileReceived(destPath)
	}
}

func (p *Protocol) handleAnnounceVersion(ctx context.Context, msg Message) {
	if msg.Version == p.state.Version {
		return // same version, nothing to do
	}

	// Check if rejected
	if p.state.IsRejected(msg.FileSHA) {
		log.Printf("[gossip] ignoring version %s from %s — rejected (sha:%s)", msg.Version, msg.From, msg.FileSHA[:8])
		return
	}

	// This peer has a version we don't — they're the canary
	log.Printf("[gossip] peer %s is on version %s (we're on %s) — observing as canary",
		msg.From, msg.Version, p.state.Version)

	p.state.mu.Lock()
	if _, exists := p.state.Canaries[msg.Version]; !exists {
		p.state.Canaries[msg.Version] = &CanaryInfo{
			WorkerID:  msg.From,
			Version:   msg.Version,
			StartedAt: time.Now(),
		}
	}
	p.state.mu.Unlock()

	// Forward announcement
	if msg.TTL > 0 {
		msg.TTL--
		p.broadcast(ctx, msg)
	}
}

func (p *Protocol) handleRejectVersion(msg Message) {
	p.state.RejectVersion(msg.FileSHA, msg.Reason)
	log.Printf("[gossip] version %s REJECTED by %s: %s", msg.Version, msg.From, msg.Reason)

	// Remove from canary tracking
	p.state.mu.Lock()
	delete(p.state.Canaries, msg.Version)
	p.state.mu.Unlock()
}

// HandleFileRequest serves a file to a requesting peer.
func (p *Protocol) HandleFileRequest(msg Message) *Message {
	filePath := filepath.Join(p.templateDir, msg.FilePath)
	data, err := os.ReadFile(filePath)
	if err != nil {
		return nil
	}

	return &Message{
		Type:     MsgFileResponse,
		From:     p.state.WorkerID,
		FilePath: msg.FilePath,
		FileSHA:  SHA256Sum(data),
		FileData: data,
	}
}

// --- Background loops ---

// RunHeartbeat sends periodic heartbeats and prunes stale peers.
func (p *Protocol) RunHeartbeat(ctx context.Context) {
	ticker := time.NewTicker(HeartbeatInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			p.SendHeartbeat(ctx)
			removed := p.state.RemoveStalePeers(DefaultPeerMaxAge)
			if removed > 0 {
				log.Printf("[gossip] pruned %d stale peers", removed)
			}
		}
	}
}

// --- Peer Discovery ---

// DiscoverFromPeer asks a known peer for its peer list (bootstrap).
func (p *Protocol) DiscoverFromPeer(ctx context.Context, address string) error {
	url := fmt.Sprintf("http://%s/api/neo/gossip/peers", address)
	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)

	resp, err := p.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	var peers []PeerState
	if err := json.Unmarshal(body, &peers); err != nil {
		return err
	}

	for _, peer := range peers {
		if peer.WorkerID != p.state.WorkerID {
			p.state.UpdatePeer(peer)
		}
	}

	log.Printf("[gossip] discovered %d peers from %s", len(peers), address)
	return nil
}

// KnownPeers returns all known peers (for the /gossip/peers endpoint).
func (p *Protocol) KnownPeers() []PeerState {
	p.state.mu.RLock()
	defer p.state.mu.RUnlock()

	peers := make([]PeerState, 0, len(p.state.Peers)+1)
	// Include self
	peers = append(peers, PeerState{
		WorkerID: p.state.WorkerID,
		Address:  p.state.Address,
		Version:  p.state.Version,
		LastSeen: time.Now(),
		Healthy:  true,
	})
	for _, p := range p.state.Peers {
		peers = append(peers, *p)
	}
	return peers
}

// ensure strings import
var _ = strings.Contains
