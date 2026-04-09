package security

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
	"sync"
	"time"
)

// SwarmSecret handles swarm-wide encryption for gossip messages.
// Rotates via gossip propagation — FIFO, no grace window.
type SwarmSecret struct {
	mu      sync.RWMutex
	current []byte    // 256-bit current swarm secret
	gcm     cipher.AEAD
	version uint64    // monotonic version counter
}

// NewSwarmSecret creates a swarm secret from the initial key (from registration).
func NewSwarmSecret(secret []byte) (*SwarmSecret, error) {
	if len(secret) != 32 {
		// Hash to 256 bits if not already
		h := sha256.Sum256(secret)
		secret = h[:]
	}

	ss := &SwarmSecret{current: secret, version: 1}
	if err := ss.initCipher(); err != nil {
		return nil, err
	}
	return ss, nil
}

// GenerateSwarmSecret creates a random 256-bit swarm secret.
func GenerateSwarmSecret() ([]byte, error) {
	secret := make([]byte, 32)
	_, err := io.ReadFull(rand.Reader, secret)
	return secret, err
}

func (s *SwarmSecret) initCipher() error {
	block, err := aes.NewCipher(s.current)
	if err != nil {
		return err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}
	s.gcm = gcm
	return nil
}

// Encrypt encrypts a gossip message with the swarm secret.
// Format: [12 nonce][N ciphertext+tag][8 timestamp][8 version]
func (s *SwarmSecret) Encrypt(plaintext []byte) ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	nonce := make([]byte, s.gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}

	ciphertext := s.gcm.Seal(nil, nonce, plaintext, nil)

	// Build message: nonce + ciphertext + timestamp + version
	now := uint64(time.Now().UnixNano())
	msg := make([]byte, 0, len(nonce)+len(ciphertext)+16)
	msg = append(msg, nonce...)
	msg = append(msg, ciphertext...)

	ts := make([]byte, 8)
	binary.BigEndian.PutUint64(ts, now)
	msg = append(msg, ts...)

	ver := make([]byte, 8)
	binary.BigEndian.PutUint64(ver, s.version)
	msg = append(msg, ver...)

	return msg, nil
}

// Decrypt decrypts a gossip message. Rejects stale timestamps (>60s drift).
func (s *SwarmSecret) Decrypt(msg []byte) ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	nonceSize := s.gcm.NonceSize()
	if len(msg) < nonceSize+16 {
		return nil, fmt.Errorf("message too short")
	}

	// Extract timestamp + version from end
	verBytes := msg[len(msg)-8:]
	tsBytes := msg[len(msg)-16 : len(msg)-8]
	ciphertextEnd := len(msg) - 16

	ts := binary.BigEndian.Uint64(tsBytes)
	_ = binary.BigEndian.Uint64(verBytes) // version for future use

	// Check timestamp freshness (reject >60s drift)
	now := uint64(time.Now().UnixNano())
	drift := int64(now) - int64(ts)
	if drift < 0 {
		drift = -drift
	}
	if drift > int64(60*time.Second) {
		return nil, fmt.Errorf("message too old (drift: %dms)", drift/int64(time.Millisecond))
	}

	// Decrypt
	nonce := msg[:nonceSize]
	ciphertext := msg[nonceSize:ciphertextEnd]

	return s.gcm.Open(nil, nonce, ciphertext, nil)
}

// Rotate generates a new swarm secret and returns the encrypted rotation message.
// The new secret is encrypted with the OLD secret so only current swarm members can read it.
func (s *SwarmSecret) Rotate() (newSecretEncrypted []byte, newSecretRaw []byte, err error) {
	newSecret, err := GenerateSwarmSecret()
	if err != nil {
		return nil, nil, err
	}

	// Encrypt the new secret with the old one
	encrypted, err := s.Encrypt(newSecret)
	if err != nil {
		return nil, nil, err
	}

	return encrypted, newSecret, nil
}

// ApplyRotation switches to a new swarm secret. FIFO — immediate, no grace window.
func (s *SwarmSecret) ApplyRotation(newSecret []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(newSecret) != 32 {
		h := sha256.Sum256(newSecret)
		newSecret = h[:]
	}

	s.current = newSecret
	s.version++
	return s.initCipher()
}

// Version returns the current secret version.
func (s *SwarmSecret) Version() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.version
}
