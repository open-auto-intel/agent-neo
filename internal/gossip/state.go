// Package gossip implements peer-to-peer propagation for Neo workers.
// Files (YAML correlators, configs) propagate instantly via content transfer.
// Binary updates propagate cautiously via organic canary + swarm adoption.
//
// Inspired by BitTorrent (file propagation) and Kubernetes gossip (node awareness).
package gossip

import (
	"crypto/sha256"
	"encoding/hex"
	"sync"
	"time"
)

// Message is a gossip message between Neo peers.
type Message struct {
	Type      string    `json:"type"`       // announce_file, announce_version, request_file, reject_version, heartbeat
	From      string    `json:"from"`       // sender workerID
	Version   string    `json:"version"`    // binary version
	FilePath  string    `json:"file_path"`  // for file messages
	FileSHA   string    `json:"file_sha"`   // SHA256 of file content
	FileData  []byte    `json:"file_data,omitempty"` // file content (only in responses)
	Reason    string    `json:"reason"`     // for reject messages
	Timestamp time.Time `json:"timestamp"`
	TTL       int       `json:"ttl"`        // remaining hops (decrements on forward)
}

// Message types
const (
	MsgAnnounceFile    = "announce_file"
	MsgAnnounceVersion = "announce_version"
	MsgRequestFile     = "request_file"
	MsgFileResponse    = "file_response"
	MsgRejectVersion   = "reject_version"
	MsgHeartbeat       = "heartbeat"
)

// PeerState tracks what we know about a remote Neo instance.
type PeerState struct {
	WorkerID  string    `json:"worker_id"`
	Address   string    `json:"address"`  // host:port
	Version   string    `json:"version"`
	LastSeen  time.Time `json:"last_seen"`
	Healthy   bool      `json:"healthy"`
	ErrorRate float64   `json:"error_rate"`
	WorkDone  int       `json:"work_done"` // items completed since version change
}

// State holds this Neo's gossip state — identity, known peers, file inventory, rejections.
type State struct {
	mu sync.RWMutex

	// This Neo
	WorkerID string
	Version  string
	Address  string // host:port for gossip HTTP

	// Known peers
	Peers map[string]*PeerState // workerID → state

	// File SHAs we have (for dedup — don't re-request what we already have)
	Files map[string]string // path → SHA256

	// Rejected versions — canary failures, never accept these
	Rejected map[string]string // SHA → reason

	// Canary tracking — who's the canary for each pending version
	Canaries map[string]*CanaryInfo // version → canary info
}

// CanaryInfo tracks canary observation.
type CanaryInfo struct {
	WorkerID  string
	Version   string
	StartedAt time.Time
	Healthy   bool
	ErrorRate float64
	WorkDone  int
}

// NewState creates gossip state for a Neo instance.
func NewState(workerID, version, address string) *State {
	return &State{
		WorkerID: workerID,
		Version:  version,
		Address:  address,
		Peers:    make(map[string]*PeerState),
		Files:    make(map[string]string),
		Rejected: make(map[string]string),
		Canaries: make(map[string]*CanaryInfo),
	}
}

// HasFile returns true if we already have this file SHA.
func (s *State) HasFile(path, sha string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.Files[path] == sha
}

// RecordFile marks a file as received.
func (s *State) RecordFile(path, sha string) {
	s.mu.Lock()
	s.Files[path] = sha
	s.mu.Unlock()
}

// IsRejected returns true if a version SHA has been rejected.
func (s *State) IsRejected(sha string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, rejected := s.Rejected[sha]
	return rejected
}

// RejectVersion marks a version as rejected (canary failure).
func (s *State) RejectVersion(sha, reason string) {
	s.mu.Lock()
	s.Rejected[sha] = reason
	s.mu.Unlock()
}

// UpdatePeer records or updates a peer's state.
func (s *State) UpdatePeer(p PeerState) {
	s.mu.Lock()
	s.Peers[p.WorkerID] = &p
	s.mu.Unlock()
}

// RemoveStalePeers removes peers not seen within the given duration.
func (s *State) RemoveStalePeers(maxAge time.Duration) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	cutoff := time.Now().Add(-maxAge)
	removed := 0
	for id, peer := range s.Peers {
		if peer.LastSeen.Before(cutoff) {
			delete(s.Peers, id)
			removed++
		}
	}
	return removed
}

// RandomPeers returns N random peers (for fanout announcements).
func (s *State) RandomPeers(n int, exclude string) []*PeerState {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var candidates []*PeerState
	for _, p := range s.Peers {
		if p.WorkerID != exclude {
			candidates = append(candidates, p)
		}
	}

	if len(candidates) <= n {
		return candidates
	}

	// Simple shuffle + take first N (good enough for gossip)
	for i := len(candidates) - 1; i > 0; i-- {
		j := int(time.Now().UnixNano()) % (i + 1)
		candidates[i], candidates[j] = candidates[j], candidates[i]
	}
	return candidates[:n]
}

// PeerCount returns the number of known peers.
func (s *State) PeerCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.Peers)
}

// AllOnVersion returns true if all known peers are on the given version.
func (s *State) AllOnVersion(version string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, p := range s.Peers {
		if p.Version != version {
			return false
		}
	}
	return true
}

// SHA256 computes SHA256 of content.
func SHA256Sum(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}
