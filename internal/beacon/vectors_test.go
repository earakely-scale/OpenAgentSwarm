package beacon

import (
	"encoding/hex"
	"flag"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/conformance"
)

var update = flag.Bool("update", false, "rewrite the beacon vectors in conformance/ from this code")

type beaconVector struct {
	Name       string `json:"name"`
	PublicKey  string `json:"public_key"`
	Round      uint64 `json:"round"`
	Message    string `json:"message"`
	Signature  string `json:"signature"`
	Randomness string `json:"randomness,omitempty"`
	Valid      bool   `json:"valid"`
}

// TestBeaconVectorsCurrent writes conformance/beacon/drand.json: drand quicknet's real beacons and a test chain's,
// each with the message its signature signs and its randomness, and signatures that must not verify.
func TestBeaconVectorsCurrent(t *testing.T) {
	var out []beaconVector
	add := func(name, pub string, round uint64, sig string, valid bool) {
		v := beaconVector{Name: name, PublicKey: pub, Round: round, Message: hex.EncodeToString(Message(round)),
			Signature: sig, Valid: valid}
		if (VerifyHex(pub, round, sig) == nil) != valid {
			t.Fatalf("%s: Verify disagrees with the vector", name)
		}
		if valid {
			raw, _ := hex.DecodeString(sig)
			r := Randomness(raw)
			v.Randomness = hex.EncodeToString(r[:])
		}
		out = append(out, v)
	}
	for _, b := range quicknet {
		add("quicknet round "+itoa(b.round), QuicknetPublicKey, b.round, b.signature, true)
	}
	b := quicknet[2]
	add("quicknet: another round's signature", QuicknetPublicKey, b.round+1, b.signature, false)
	flipped, _ := hex.DecodeString(b.signature)
	flipped[47] ^= 1
	add("quicknet: a flipped bit", QuicknetPublicKey, b.round, hex.EncodeToString(flipped), false)
	test := NewSigner([]byte("conformance"))
	for _, r := range []uint64{1, 1000, 1 << 40} {
		add("a test chain, round "+itoa(r), test.PublicKeyHex(), r, hex.EncodeToString(test.Sign(r)), true)
	}
	add("a test chain's signature under quicknet's key", QuicknetPublicKey, 1000,
		hex.EncodeToString(test.Sign(1000)), false)
	files := map[string][]byte{"beacon/drand.json": conformance.Encode(map[string]any{"format": conformance.Format,
		"kind": "drand-beacon", "description": "drand beacons of the bls-unchained-g1-rfc9380 scheme (drand " +
			"quicknet's): the chain's public key (compressed G2), the round, the message its signature signs " +
			"(SHA-256 of the round as 8 bytes, big-endian), the signature (compressed G1), whether it verifies, and " +
			"a valid round's randomness (SHA-256 of the signature).", "vectors": out})}
	if err := conformance.Sync("../../conformance", files, *update, "beacon"); err != nil {
		t.Fatal(err)
	}
}

func itoa(v uint64) string {
	b := []byte{}
	for {
		b = append([]byte{byte('0' + v%10)}, b...)
		if v /= 10; v == 0 {
			return string(b)
		}
	}
}
