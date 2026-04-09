package security

import (
	"crypto/ecdsa"
	"fmt"
	"log"
	"sync"
	"time"
)

// Keyring holds trusted public keys. Backed by shared database in enterprise,
// in-memory for workstation mode.
type Keyring struct {
	mu      sync.RWMutex
	trusted map[string]*TrustedKey // base64 public key → trust info
}

// TrustedKey is a trusted Neo identity.
type TrustedKey struct {
	PublicKeyB64 string
	PublicKey    *ecdsa.PublicKey
	WorkerID     string
	TrustedAt    time.Time
	TrustedBy    string // who ran `neo admin trust`
}

// NewKeyring creates an empty keyring.
func NewKeyring() *Keyring {
	return &Keyring{trusted: make(map[string]*TrustedKey)}
}

// Trust adds a public key to the keyring.
func (k *Keyring) Trust(pubB64, workerID, trustedBy string) error {
	pub, err := UnmarshalPublicKey(pubB64)
	if err != nil {
		return fmt.Errorf("invalid public key: %w", err)
	}

	k.mu.Lock()
	defer k.mu.Unlock()

	k.trusted[pubB64] = &TrustedKey{
		PublicKeyB64: pubB64,
		PublicKey:    pub,
		WorkerID:     workerID,
		TrustedAt:    time.Now(),
		TrustedBy:    trustedBy,
	}

	log.Printf("[security] trusted key for %s (by %s)", workerID, trustedBy)
	return nil
}

// Revoke removes a public key from the keyring.
func (k *Keyring) Revoke(pubB64 string) {
	k.mu.Lock()
	defer k.mu.Unlock()

	if tk, ok := k.trusted[pubB64]; ok {
		log.Printf("[security] revoked key for %s", tk.WorkerID)
		delete(k.trusted, pubB64)
	}
}

// IsTrusted returns true if the public key is in the keyring.
func (k *Keyring) IsTrusted(pubB64 string) bool {
	k.mu.RLock()
	defer k.mu.RUnlock()
	_, ok := k.trusted[pubB64]
	return ok
}

// GetKey returns the parsed public key if trusted.
func (k *Keyring) GetKey(pubB64 string) *ecdsa.PublicKey {
	k.mu.RLock()
	defer k.mu.RUnlock()
	if tk, ok := k.trusted[pubB64]; ok {
		return tk.PublicKey
	}
	return nil
}

// Verify checks that a message was signed by a trusted identity.
// Returns the worker ID if valid, empty string if not.
func (k *Keyring) Verify(pubB64 string, data, signature []byte) string {
	k.mu.RLock()
	tk, ok := k.trusted[pubB64]
	k.mu.RUnlock()

	if !ok {
		return ""
	}

	if VerifySignature(tk.PublicKey, data, signature) {
		return tk.WorkerID
	}
	return ""
}

// List returns all trusted keys.
func (k *Keyring) List() []TrustedKey {
	k.mu.RLock()
	defer k.mu.RUnlock()

	var keys []TrustedKey
	for _, tk := range k.trusted {
		keys = append(keys, *tk)
	}
	return keys
}

// Count returns the number of trusted keys.
func (k *Keyring) Count() int {
	k.mu.RLock()
	defer k.mu.RUnlock()
	return len(k.trusted)
}
