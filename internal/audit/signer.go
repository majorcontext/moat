package audit

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"os"
	"strings"
)

// Signer handles Ed25519 signing for audit logs.
type Signer struct {
	privateKey ed25519.PrivateKey
	publicKey  ed25519.PublicKey
}

// NewSigner creates or loads an Ed25519 keypair.
// If keyPath exists, loads the existing key. Otherwise generates a new one.
func NewSigner(keyPath string) (*Signer, error) {
	// Try to load existing key
	if data, err := os.ReadFile(keyPath); err == nil {
		block, _ := pem.Decode(data)
		if block == nil || block.Type != "PRIVATE KEY" {
			return nil, fmt.Errorf("invalid key file format")
		}
		privateKey := ed25519.PrivateKey(block.Bytes)
		publicKey, ok := privateKey.Public().(ed25519.PublicKey)
		if !ok {
			return nil, fmt.Errorf("invalid public key type")
		}
		return &Signer{
			privateKey: privateKey,
			publicKey:  publicKey,
		}, nil
	}

	// Generate new keypair
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generating key: %w", err)
	}

	// Save private key
	block := &pem.Block{
		Type:  "PRIVATE KEY",
		Bytes: privateKey,
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(block), 0o600); err != nil {
		return nil, fmt.Errorf("saving key: %w", err)
	}

	return &Signer{
		privateKey: privateKey,
		publicKey:  publicKey,
	}, nil
}

// PublicKey returns the public key bytes.
func (s *Signer) PublicKey() []byte {
	return s.publicKey
}

// Sign signs a message and returns the signature.
func (s *Signer) Sign(message []byte) []byte {
	return ed25519.Sign(s.privateKey, message)
}

// Verify checks if a signature is valid for the message.
func (s *Signer) Verify(message, signature []byte) bool {
	return ed25519.Verify(s.publicKey, message, signature)
}

// VerifySignature verifies a signature using only the public key.
// This is useful for third-party verification without the private key.
func VerifySignature(publicKey, message, signature []byte) bool {
	if len(publicKey) != ed25519.PublicKeySize {
		return false
	}
	return ed25519.Verify(publicKey, message, signature)
}

// LoadPublicKey reads a trusted signer public key from a file. The file holds
// one of: a PKIX "PUBLIC KEY" PEM block, a hex-encoded 32-byte Ed25519 public
// key, or the signer's own "PRIVATE KEY" file written by NewSigner (the public
// key is derived from it).
func LoadPublicKey(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading trusted key %s: %w", path, err)
	}
	return ParsePublicKey(data)
}

// ParsePublicKey parses the formats accepted by LoadPublicKey.
func ParsePublicKey(data []byte) ([]byte, error) {
	if block, _ := pem.Decode(data); block != nil {
		switch block.Type {
		case "PUBLIC KEY":
			pub, err := x509.ParsePKIXPublicKey(block.Bytes)
			if err != nil {
				return nil, fmt.Errorf("parsing public key: %w", err)
			}
			edPub, ok := pub.(ed25519.PublicKey)
			if !ok {
				return nil, fmt.Errorf("public key is %T, want an Ed25519 key", pub)
			}
			return edPub, nil
		case "PRIVATE KEY":
			if len(block.Bytes) != ed25519.PrivateKeySize {
				return nil, fmt.Errorf("invalid private key size %d", len(block.Bytes))
			}
			priv := ed25519.PrivateKey(block.Bytes)
			pub, ok := priv.Public().(ed25519.PublicKey)
			if !ok {
				return nil, fmt.Errorf("invalid public key type")
			}
			return pub, nil
		default:
			return nil, fmt.Errorf("unsupported PEM block type %q", block.Type)
		}
	}
	decoded, err := hex.DecodeString(strings.TrimSpace(string(data)))
	if err != nil || len(decoded) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("trusted key must be a PEM public key, a signer key file, or %d hex-encoded bytes", ed25519.PublicKeySize)
	}
	return decoded, nil
}
