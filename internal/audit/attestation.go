package audit

import (
	"bytes"
	"time"
)

// Attestation represents a signed checkpoint of the hash chain.
type Attestation struct {
	Sequence  uint64    `json:"seq"`        // Entry sequence at checkpoint
	RootHash  string    `json:"root_hash"`  // Hash of last entry at this point
	Timestamp time.Time `json:"timestamp"`  // When attestation was created
	Signature []byte    `json:"signature"`  // Ed25519 signature of root hash
	PublicKey []byte    `json:"public_key"` // Signer's public key as recorded; never trusted by itself
}

// Verify reports whether the attestation was signed by one of the trusted
// keys. The PublicKey field stored in the attestation is not trusted: anyone
// can embed their own key. The signature is checked against the matching
// trusted key, and Verify returns false when no trusted key is supplied or
// when the recorded key is not one of them.
func (a *Attestation) Verify(trusted ...[]byte) bool {
	for _, key := range trusted {
		if len(key) == 0 || !bytes.Equal(key, a.PublicKey) {
			continue
		}
		if VerifySignature(key, []byte(a.RootHash), a.Signature) {
			return true
		}
	}
	return false
}
