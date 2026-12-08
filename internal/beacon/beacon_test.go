package beacon

import (
	"encoding/hex"
	"testing"
)

// Real drand quicknet beacons, read from https://api.drand.sh/52db9ba70e0cc0f6eaf7803dd07447a1f5477735fd3f661792ba94600c84e971/public/<round>.
var quicknet = []struct {
	round                 uint64
	randomness, signature string
}{
	{1, "1466a6cd24e327188770752f6134001c64d6efcc590ccc26b721611ad96f165a",
		"b55e7cb2d5c613ee0b2e28d6750aabbb78c39dcc96bd9d38c2c2e12198df95571de8e8e402a0cc48871c7089a2b3af4b"},
	{2, "5782d6987841c654515a0e72b2d1ebb4e741234042c37cb19608ae50d93fb60c",
		"b6b6a585449b66eb12e875b64fcbab3799861a00e4dbf092d99e969a5eac57dd3f798acf61e705fe4f093db926626807"},
	{1000, "fe290beca10872ef2fb164d2aa4442de4566183ec51c56ff3cd603d930e54fdd",
		"b44679b9a59af2ec876b1a6b1ad52ea9b1615fc3982b19576350f93447cb1125e342b73a8dd2bacbe47e4b6b63ed5e39"},
	{12345678, "47175ae9652cb6704c2b509e5d2aa03b609e67039251ff1e162282136c515bf0",
		"b0a199d51b7c29117d2155c4fc2322dbacd9d1e1f11da5b5c0e4e19947e4aaf634970e85eceef450681d27baa3a03f20"},
	{20000000, "f39c98df5525968e6622e0c63edb3d1f9c5607cf780db78abdded36e4b3dba95",
		"96892582a33552a7b67ba44ef09c3ccd535bbebe760c93ecf45be8958d0c0f06390c6d19d7bf492eb806af7eef6b125c"},
	{34433833, "6ce9ce14eb7dcf93cd7a402229b59b18f05a530268ce1fa544bb430235b61f91",
		"934c96977cf119f2c062090e05ee6bc6559c563e07ccbbb6ccb22ed37d81ed25a13d57832e3575a18065ede8bfca913f"},
}

func TestQuicknetBeacons(t *testing.T) {
	for _, b := range quicknet {
		if err := VerifyHex(QuicknetPublicKey, b.round, b.signature); err != nil {
			t.Fatalf("round %d: %v", b.round, err)
		}
		sig, _ := hex.DecodeString(b.signature)
		if r := Randomness(sig); hex.EncodeToString(r[:]) != b.randomness {
			t.Fatalf("round %d: randomness %x, drand says %s", b.round, r, b.randomness)
		}
	}
	// Each signature is its own round's only.
	for i, b := range quicknet {
		other := quicknet[(i+1)%len(quicknet)]
		if VerifyHex(QuicknetPublicKey, other.round, b.signature) == nil {
			t.Fatalf("round %d's signature verified for round %d", b.round, other.round)
		}
	}
}

func TestRefusals(t *testing.T) {
	b := quicknet[2]
	sig, _ := hex.DecodeString(b.signature)
	pub, _ := hex.DecodeString(QuicknetPublicKey)
	flipped := append([]byte(nil), sig...)
	flipped[47] ^= 1
	for name, err := range map[string]error{
		"a flipped bit":          Verify(pub, b.round, flipped),
		"a short signature":      Verify(pub, b.round, sig[:47]),
		"the identity":           Verify(pub, b.round, append([]byte{0xc0}, make([]byte, 47)...)),
		"another key":            Verify(NewSigner([]byte("other")).PublicKey(), b.round, sig),
		"a key that is no point": Verify(make([]byte, 96), b.round, sig),
		"an empty signature":     VerifyHex(QuicknetPublicKey, b.round, ""),
		"hex that isn't":         VerifyHex(QuicknetPublicKey, b.round, "zz"),
	} {
		if err == nil {
			t.Errorf("%s verified", name)
		}
	}
	if CheckPublicKey(QuicknetPublicKey) != nil || CheckPublicKey("cd") == nil || CheckPublicKey(hex.EncodeToString(make([]byte, 96))) == nil {
		t.Error("CheckPublicKey")
	}
}

func TestSigner(t *testing.T) {
	s := NewSigner([]byte("test"))
	for _, round := range []uint64{1, 2, 1 << 40, 1<<64 - 1} {
		if err := Verify(s.PublicKey(), round, s.Sign(round)); err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		if Verify(s.PublicKey(), round+1, s.Sign(round)) == nil {
			t.Fatalf("round %d's signature verified for the next", round)
		}
	}
	if string(NewSigner([]byte("test")).Sign(7)) != string(s.Sign(7)) {
		t.Fatal("a signer's signatures are deterministic")
	}
}

func BenchmarkVerify(b *testing.B) {
	s := NewSigner([]byte("bench"))
	sigs := make([][]byte, b.N)
	for i := range sigs {
		sigs[i] = s.Sign(uint64(i) + 1<<50)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := Verify(s.PublicKey(), uint64(i)+1<<50, sigs[i]); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSign(b *testing.B) {
	s := NewSigner([]byte("bench"))
	for i := 0; i < b.N; i++ {
		s.Sign(uint64(i))
	}
}
