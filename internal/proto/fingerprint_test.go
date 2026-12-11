package proto

import "testing"

// TestFingerprintPinned pins a key's fingerprint to what Python's hashlib gives for the same did:key, so another
// implementation shows people the same sixteen digits.
func TestFingerprintPinned(t *testing.T) {
	did := "did:key:z6MkhAMA5LBu5peWw2R2a18dgxdZPU8aSVADjd5WErMUrjHh"
	if got, want := Fingerprint(did), "8eea 2462 186e aa4d"; got != want {
		t.Fatalf("fingerprint %q, want %q", got, want)
	}
}
