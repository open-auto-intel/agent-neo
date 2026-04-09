// Package security implements agent-to-agent trust via ECDSA identity
// and ephemeral ECDH session encryption.
//
// Each Neo has an ECDSA P-256 key pair. The private key never leaves the machine.
// The public key IS the identity. Gossip messages are signed. Sessions are encrypted
// with ECDH-derived ephemeral keys. Swarm secret rotates via gossip. Workers that
// miss rotation prove identity and get re-keyed automatically.
package security

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
)

// Identity holds this Neo's ECDSA key pair.
type Identity struct {
	PrivateKey *ecdsa.PrivateKey
	PublicKey  *ecdsa.PublicKey
	PublicB64  string // base64-encoded public key for display/transport
}

// GenerateIdentity creates a new ECDSA P-256 key pair.
func GenerateIdentity() (*Identity, error) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate key: %w", err)
	}
	return identityFromKey(priv), nil
}

// LoadOrCreateIdentity loads identity from disk, or generates a new one.
func LoadOrCreateIdentity(dir string) (*Identity, error) {
	keyPath := filepath.Join(dir, "identity.key")

	// Try loading existing
	data, err := os.ReadFile(keyPath)
	if err == nil {
		id, err := parseIdentity(data)
		if err == nil {
			return id, nil
		}
	}

	// Generate new
	id, err := GenerateIdentity()
	if err != nil {
		return nil, err
	}

	// Save
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	pemData := marshalPrivateKey(id.PrivateKey)
	if err := os.WriteFile(keyPath, pemData, 0600); err != nil {
		return nil, fmt.Errorf("save identity: %w", err)
	}

	return id, nil
}

// Sign produces an ECDSA signature over the SHA-256 hash of the data.
func (id *Identity) Sign(data []byte) ([]byte, error) {
	hash := sha256.Sum256(data)
	r, s, err := ecdsa.Sign(rand.Reader, id.PrivateKey, hash[:])
	if err != nil {
		return nil, err
	}
	// Encode r and s as fixed-size byte arrays
	sig := make([]byte, 64)
	rBytes := r.Bytes()
	sBytes := s.Bytes()
	copy(sig[32-len(rBytes):32], rBytes)
	copy(sig[64-len(sBytes):64], sBytes)
	return sig, nil
}

// VerifySignature checks an ECDSA signature against a public key.
func VerifySignature(pubKey *ecdsa.PublicKey, data, signature []byte) bool {
	if len(signature) != 64 {
		return false
	}
	hash := sha256.Sum256(data)
	r := new(big.Int).SetBytes(signature[:32])
	s := new(big.Int).SetBytes(signature[32:])
	return ecdsa.Verify(pubKey, hash[:], r, s)
}

// MarshalPublicKey encodes a public key to base64 for transport.
func MarshalPublicKey(pub *ecdsa.PublicKey) string {
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return ""
	}
	return base64.StdEncoding.EncodeToString(der)
}

// UnmarshalPublicKey decodes a base64 public key.
func UnmarshalPublicKey(b64 string) (*ecdsa.PublicKey, error) {
	der, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil, err
	}
	pub, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, err
	}
	ecPub, ok := pub.(*ecdsa.PublicKey)
	if !ok {
		return nil, fmt.Errorf("not an ECDSA public key")
	}
	return ecPub, nil
}

func identityFromKey(priv *ecdsa.PrivateKey) *Identity {
	return &Identity{
		PrivateKey: priv,
		PublicKey:  &priv.PublicKey,
		PublicB64:  MarshalPublicKey(&priv.PublicKey),
	}
}

func marshalPrivateKey(priv *ecdsa.PrivateKey) []byte {
	der, _ := x509.MarshalECPrivateKey(priv)
	return pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der})
}

func parseIdentity(pemData []byte) (*Identity, error) {
	block, _ := pem.Decode(pemData)
	if block == nil {
		return nil, fmt.Errorf("no PEM block found")
	}
	priv, err := x509.ParseECPrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	return identityFromKey(priv), nil
}
