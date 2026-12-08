// Package beacon verifies drand beacons for the scheme drand quicknet uses, bls-unchained-g1-rfc9380: a round's
// signature is a BLS signature on G1 of SHA-256(round as 8 bytes, big-endian), hashed to the curve as RFC 9380 says
// with the DST BLS_SIG_BLS12381G1_XMD:SHA-256_SSWU_RO_NUL_, under the chain's public key on G2. A round has exactly
// one signature, so its randomness, SHA-256 of the signature, is the chain's and nobody's choice.
package beacon

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"

	"github.com/cloudflare/circl/ecc/bls12381"
)

// Scheme is the drand scheme this package verifies.
const Scheme = "bls-unchained-g1-rfc9380"

// QuicknetPublicKey is drand quicknet's public key, hex: a compressed G2 point (from its /info).
const QuicknetPublicKey = "83cf0f2896adee7eb8b5f01fcad3912212c437e0073e911fb90022d3e760183c8c4b450b6a0a6c3ac6a5776a2d1064510d1fec758c921cc22b0e17e63aaf4bcb5ed66304de9cf809bd274ca73bab4af5a6e9c76a4bc09e76eae8991ef5ece45a"

// SignatureSize is a signature's size: a compressed G1 point. Only that encoding is taken, so a round's signature,
// and with it its randomness, has one form.
const SignatureSize = bls12381.G1SizeCompressed

var dst = []byte("BLS_SIG_BLS12381G1_XMD:SHA-256_SSWU_RO_NUL_")

// Message is what round's signature signs.
func Message(round uint64) []byte {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], round)
	sum := sha256.Sum256(b[:])
	return sum[:]
}

// Randomness is a round's randomness as drand defines it: SHA-256 of the round's signature. It is the beacon's only
// once Verify has accepted the signature; a tick's signature has been, by every replica that accepted the tick.
func Randomness(sig []byte) [32]byte { return sha256.Sum256(sig) }

// ErrBadSignature is Verify's error for a signature that isn't the round's under the key.
var ErrBadSignature = errors.New("beacon: the signature isn't the round's under the chain's key")

// Verify checks that sig is the chain's signature of round, the chain's public key being pub (a compressed G2 point).
// A signature it accepted once is remembered, so checking the same round again costs a hash.
func Verify(pub []byte, round uint64, sig []byte) error {
	if len(sig) != SignatureSize {
		return fmt.Errorf("beacon: a signature is %d bytes, not %d", SignatureSize, len(sig))
	}
	k := cacheKey(pub, round, sig)
	if seen.has(k) {
		return nil
	}
	pk, err := publicKey(pub)
	if err != nil {
		return err
	}
	var s, h bls12381.G1
	if err := s.SetBytes(sig); err != nil || s.IsIdentity() {
		return ErrBadSignature
	}
	h.Hash(Message(round), dst)
	// e(sig, g2) = e(H(m), pk)
	if !bls12381.ProdPairFrac([]*bls12381.G1{&s, &h}, []*bls12381.G2{bls12381.G2Generator(), pk},
		[]int{1, -1}).IsIdentity() {
		return ErrBadSignature
	}
	seen.add(k)
	return nil
}

// VerifyHex is Verify with the key and signature in hex, as drand's API and ticks carry them.
func VerifyHex(pub string, round uint64, sig string) error {
	p, err := hex.DecodeString(pub)
	if err != nil {
		return fmt.Errorf("beacon: public key: %w", err)
	}
	s, err := hex.DecodeString(sig)
	if err != nil {
		return fmt.Errorf("beacon: signature: %w", err)
	}
	return Verify(p, round, s)
}

// CheckPublicKey reports whether pub, in hex, is a public key Verify takes.
func CheckPublicKey(pub string) error {
	p, err := hex.DecodeString(pub)
	if err != nil {
		return fmt.Errorf("beacon: public key: %w", err)
	}
	_, err = publicKey(p)
	return err
}

var (
	keysMu sync.Mutex
	keys   = map[string]*bls12381.G2{}
)

// publicKey decodes and checks a public key once: a G2 point in the prime-order subgroup, not the identity.
func publicKey(pub []byte) (*bls12381.G2, error) {
	keysMu.Lock()
	defer keysMu.Unlock()
	if pk := keys[string(pub)]; pk != nil {
		return pk, nil
	}
	if len(pub) != bls12381.G2SizeCompressed {
		return nil, fmt.Errorf("beacon: a public key is %d bytes, not %d", bls12381.G2SizeCompressed, len(pub))
	}
	pk := new(bls12381.G2)
	if err := pk.SetBytes(pub); err != nil || pk.IsIdentity() {
		return nil, errors.New("beacon: the public key isn't a point of G2")
	}
	if len(keys) >= 64 {
		clear(keys)
	}
	keys[string(pub)] = pk
	return pk, nil
}

// seen remembers verified (key, round, signature) triples: replicas replaying a log, and tests replaying the same
// logs many ways, check each tick once per process.
var seen = &verified{m: map[[32]byte]struct{}{}}

type verified struct {
	mu sync.Mutex
	m  map[[32]byte]struct{}
}

const maxSeen = 1 << 16

// Forget drops what Verify remembers, so a benchmark or test measures verifying afresh.
func Forget() {
	seen.mu.Lock()
	defer seen.mu.Unlock()
	clear(seen.m)
}

func cacheKey(pub []byte, round uint64, sig []byte) [32]byte {
	h := sha256.New()
	h.Write(pub)
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], round)
	h.Write(b[:])
	h.Write(sig)
	var k [32]byte
	h.Sum(k[:0])
	return k
}

func (v *verified) has(k [32]byte) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	_, ok := v.m[k]
	return ok
}

func (v *verified) add(k [32]byte) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.m) >= maxSeen {
		clear(v.m)
	}
	v.m[k] = struct{}{}
}

// Signer signs rounds as a drand chain of its own would: a local beacon for tests, whose public key a swarm's
// policy.beacon pins.
type Signer struct {
	sk  bls12381.Scalar
	pub []byte
}

// NewSigner derives a signer's key from seed.
func NewSigner(seed []byte) *Signer {
	sum := sha256.Sum256(append([]byte("oas beacon signer\n"), seed...))
	s := &Signer{}
	s.sk.SetBytes(sum[:])
	var pk bls12381.G2
	pk.ScalarMult(&s.sk, bls12381.G2Generator())
	s.pub = pk.BytesCompressed()
	return s
}

// PublicKey is the signer's public key, a compressed G2 point.
func (s *Signer) PublicKey() []byte { return s.pub }

// PublicKeyHex is PublicKey in hex.
func (s *Signer) PublicKeyHex() string { return hex.EncodeToString(s.pub) }

// Sign returns round's signature, a compressed G1 point.
func (s *Signer) Sign(round uint64) []byte {
	var h, sig bls12381.G1
	h.Hash(Message(round), dst)
	sig.ScalarMult(&s.sk, &h)
	return sig.BytesCompressed()
}
