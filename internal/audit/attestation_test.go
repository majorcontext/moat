package audit

import (
	"path/filepath"
	"testing"
	"time"
)

func TestAttestation_CreateAndSave(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "test.db")
	store, _ := OpenStore(dbPath)
	defer store.Close()

	// Add some entries
	store.AppendConsole("test log")
	root := store.LastHash()

	// Create attestation
	signer, _ := NewSigner(filepath.Join(dir, "run.key"))
	att := &Attestation{
		Sequence:  1,
		RootHash:  root,
		Timestamp: time.Now().UTC(),
		PublicKey: signer.PublicKey(),
	}
	att.Signature = signer.Sign([]byte(att.RootHash))

	// Save to store
	err := store.SaveAttestation(att)
	if err != nil {
		t.Fatalf("SaveAttestation: %v", err)
	}
}

func TestAttestation_LoadAll(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "test.db")
	store, _ := OpenStore(dbPath)
	defer store.Close()

	// Add entries and attestations
	store.AppendConsole("test 1")
	signer, _ := NewSigner(filepath.Join(dir, "run.key"))

	att1 := &Attestation{
		Sequence:  1,
		RootHash:  store.LastHash(),
		Timestamp: time.Now().UTC(),
		PublicKey: signer.PublicKey(),
	}
	att1.Signature = signer.Sign([]byte(att1.RootHash))
	store.SaveAttestation(att1)

	store.AppendConsole("test 2")
	att2 := &Attestation{
		Sequence:  2,
		RootHash:  store.LastHash(),
		Timestamp: time.Now().UTC(),
		PublicKey: signer.PublicKey(),
	}
	att2.Signature = signer.Sign([]byte(att2.RootHash))
	store.SaveAttestation(att2)

	// Load all attestations
	attestations, err := store.LoadAttestations()
	if err != nil {
		t.Fatalf("LoadAttestations: %v", err)
	}

	if len(attestations) != 2 {
		t.Errorf("got %d attestations, want 2", len(attestations))
	}
}

func TestAttestation_Verify(t *testing.T) {
	dir := t.TempDir()
	signer, _ := NewSigner(filepath.Join(dir, "run.key"))

	att := &Attestation{
		Sequence:  1,
		RootHash:  "abc123",
		Timestamp: time.Now().UTC(),
		PublicKey: signer.PublicKey(),
	}
	att.Signature = signer.Sign([]byte(att.RootHash))

	// Valid signature should verify
	if !att.Verify(signer.PublicKey()) {
		t.Error("Verify() returned false for valid attestation")
	}

	// Tampered root hash should fail
	att.RootHash = "tampered"
	if att.Verify(signer.PublicKey()) {
		t.Error("Verify() returned true for tampered attestation")
	}
}

func newTestAttestation(t *testing.T, signer *Signer) *Attestation {
	t.Helper()
	att := &Attestation{
		Sequence:  1,
		RootHash:  "abc123",
		Timestamp: time.Now().UTC(),
		PublicKey: signer.PublicKey(),
	}
	att.Signature = signer.Sign([]byte(att.RootHash))
	return att
}

func TestAttestation_Verify_RejectsOtherKey(t *testing.T) {
	dir := t.TempDir()
	trusted, _ := NewSigner(filepath.Join(dir, "trusted.key"))
	attacker, _ := NewSigner(filepath.Join(dir, "attacker.key"))

	att := newTestAttestation(t, attacker)
	if att.Verify(trusted.PublicKey()) {
		t.Error("attestation signed by an untrusted key verified")
	}

	att = newTestAttestation(t, trusted)
	if !att.Verify(trusted.PublicKey()) {
		t.Error("attestation signed by the trusted key did not verify")
	}
}

func TestAttestation_Verify_RejectsSubstitutedKey(t *testing.T) {
	dir := t.TempDir()
	trusted, _ := NewSigner(filepath.Join(dir, "trusted.key"))
	attacker, _ := NewSigner(filepath.Join(dir, "attacker.key"))

	att := newTestAttestation(t, trusted)
	att.PublicKey = attacker.PublicKey()
	if att.Verify(trusted.PublicKey()) {
		t.Error("attestation with a swapped embedded key verified")
	}

	att = newTestAttestation(t, attacker)
	att.PublicKey = trusted.PublicKey()
	if att.Verify(trusted.PublicKey()) {
		t.Error("attacker signature under the trusted key field verified")
	}
}

func TestAttestation_Verify_NoTrustedKeyFails(t *testing.T) {
	dir := t.TempDir()
	signer, _ := NewSigner(filepath.Join(dir, "run.key"))
	att := newTestAttestation(t, signer)

	if att.Verify() {
		t.Error("Verify() with no trusted key returned true")
	}
	if att.Verify(nil, []byte{}) {
		t.Error("Verify() with empty trusted keys returned true")
	}
}

func TestAttestation_Verify_AnyTrustedKeyMatches(t *testing.T) {
	dir := t.TempDir()
	a, _ := NewSigner(filepath.Join(dir, "a.key"))
	b, _ := NewSigner(filepath.Join(dir, "b.key"))
	att := newTestAttestation(t, b)

	if !att.Verify(a.PublicKey(), b.PublicKey()) {
		t.Error("attestation signed by the second trusted key did not verify")
	}
}

func TestAuditor_Verify_OtherKeyAndNoKey(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "test.db")
	store, _ := OpenStore(dbPath)
	store.AppendConsole("line")
	signer, _ := NewSigner(filepath.Join(dir, "signer.key"))
	other, _ := NewSigner(filepath.Join(dir, "other.key"))
	att := &Attestation{Sequence: 1, RootHash: store.LastHash(), Timestamp: time.Now().UTC(), PublicKey: signer.PublicKey()}
	att.Signature = signer.Sign([]byte(att.RootHash))
	store.SaveAttestation(att)
	bundle, _ := store.Export()
	store.Close()

	for name, keys := range map[string][][]byte{
		"other key": {other.PublicKey()},
		"no key":    nil,
	} {
		auditor, err := NewAuditor(dbPath, keys...)
		if err != nil {
			t.Fatalf("%s: NewAuditor: %v", name, err)
		}
		result, err := auditor.Verify()
		auditor.Close()
		if err != nil {
			t.Fatalf("%s: Verify: %v", name, err)
		}
		if result.Valid || result.AttestationsValid {
			t.Errorf("%s: auditor accepted attestation", name)
		}
		if bundle.Verify(keys...).Valid {
			t.Errorf("%s: bundle accepted attestation", name)
		}
	}

	auditor, _ := NewAuditor(dbPath, signer.PublicKey())
	defer auditor.Close()
	if result, _ := auditor.Verify(); !result.Valid {
		t.Errorf("trusted key rejected: %s", result.Error)
	}
	if !bundle.Verify(signer.PublicKey()).Valid {
		t.Error("bundle rejected trusted key")
	}
}

func TestProofBundle_Verify_EmptyEntriesStillChecksAttestations(t *testing.T) {
	dir := t.TempDir()
	signer, _ := NewSigner(filepath.Join(dir, "a.key"))
	other, _ := NewSigner(filepath.Join(dir, "b.key"))
	bundle := &ProofBundle{Version: BundleVersion, Attestations: []*Attestation{newTestAttestation(t, signer)}}

	if bundle.Verify().Valid {
		t.Error("empty bundle with attestation accepted without trusted key")
	}
	if bundle.Verify(other.PublicKey()).Valid {
		t.Error("empty bundle with attestation accepted for another key")
	}
	if !bundle.Verify(signer.PublicKey()).Valid {
		t.Error("empty bundle rejected for the signing key")
	}
}
