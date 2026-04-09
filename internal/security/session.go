package security

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"io"
)

// Session is an ephemeral encrypted channel between two Neos.
// Derived via ECDH from both parties' ECDSA keys.
// Lives in memory only — never persisted, never reused.
type Session struct {
	gcm       cipher.AEAD
	sharedKey []byte // 256-bit AES key derived from ECDH
}

// NewSession creates an ephemeral encrypted session with a peer.
// Uses ECDH: my private key + their public key → shared secret → AES-256-GCM key.
func NewSession(myPriv *ecdsa.PrivateKey, theirPub *ecdsa.PublicKey) (*Session, error) {
	// Convert ECDSA keys to ECDH keys
	myECDH, err := myPriv.ECDH()
	if err != nil {
		return nil, fmt.Errorf("convert private key to ECDH: %w", err)
	}

	theirECDH, err := ecdsaPubToECDH(theirPub)
	if err != nil {
		return nil, fmt.Errorf("convert public key to ECDH: %w", err)
	}

	// ECDH shared secret
	shared, err := myECDH.ECDH(theirECDH)
	if err != nil {
		return nil, fmt.Errorf("ECDH: %w", err)
	}

	// Derive AES-256 key from shared secret via SHA-256
	key := sha256.Sum256(shared)

	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}

	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}

	return &Session{gcm: gcm, sharedKey: key[:]}, nil
}

// Encrypt encrypts plaintext with the session key. Each call uses a random nonce.
func (s *Session) Encrypt(plaintext []byte) ([]byte, error) {
	nonce := make([]byte, s.gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	// nonce is prepended to ciphertext
	return s.gcm.Seal(nonce, nonce, plaintext, nil), nil
}

// Decrypt decrypts ciphertext with the session key.
func (s *Session) Decrypt(ciphertext []byte) ([]byte, error) {
	nonceSize := s.gcm.NonceSize()
	if len(ciphertext) < nonceSize {
		return nil, fmt.Errorf("ciphertext too short")
	}
	nonce := ciphertext[:nonceSize]
	return s.gcm.Open(nil, nonce, ciphertext[nonceSize:], nil)
}

// ecdsaPubToECDH converts an ECDSA public key to an ECDH public key.
func ecdsaPubToECDH(pub *ecdsa.PublicKey) (*ecdh.PublicKey, error) {
	// Marshal the ECDSA public key as uncompressed point
	raw := elliptic.Marshal(pub.Curve, pub.X, pub.Y)
	return ecdh.P256().NewPublicKey(raw)
}
