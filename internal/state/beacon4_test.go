package state

import (
	"crypto/ed25519"
	"encoding/hex"
	"strings"
	"sync"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/beacon"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// testSigner is the beacon the state tests sign rounds with. Rules-4 swarms whose policy names no beacon verify
// against it here (defaultBeaconKey), so generated logs and vectors need no beacon in their genesis.
var testSigner = beacon.NewSigner([]byte("oas state tests"))

func init() { defaultBeaconKey = testSigner.PublicKeyHex() }

var testSigs sync.Map

// testSig is round's signature by testSigner, in hex.
func testSig(round uint64) string {
	if s, ok := testSigs.Load(round); ok {
		return s.(string)
	}
	s := hex.EncodeToString(testSigner.Sign(round))
	testSigs.Store(round, s)
	return s
}

// A real quicknet beacon (beacon's tests have more).
const (
	quicknetRound      = 12345678
	quicknetSignature  = "b0a199d51b7c29117d2155c4fc2322dbacd9d1e1f11da5b5c0e4e19947e4aaf634970e85eceef450681d27baa3a03f20"
	quicknetRandomness = "47175ae9652cb6704c2b509e5d2aa03b609e67039251ff1e162282136c515bf0"
)

func TestTickBeacon(t *testing.T) {
	t.Run("rules 4 refuses a tick its signature doesn't verify", func(t *testing.T) {
		w, _ := newWorldRules(t, "open", 4)
		for _, sig := range []string{"", "00", testSig(1001), testSig(1000)[:94], strings.Repeat("zz", 48)} {
			err := w.apply(w.host, map[string]any{"oas": "clock.tick", "round": 1000, "signature": sig,
				"root": w.st.Root()}, "")
			mustFailWith(t, err, "tick round 1000: beacon:")
			if w.st.Round != 0 {
				t.Fatalf("a refused tick moved the round to %d", w.st.Round)
			}
		}
		mustOK(t, w.tick(1000))
		if w.st.Round != 1000 {
			t.Fatal("a signed tick advances the round")
		}
		r, err := w.st.VerifyBeacon(1000, testSig(1000))
		sig, _ := hex.DecodeString(testSig(1000))
		if err != nil || r != beacon.Randomness(sig) {
			t.Fatalf("randomness %x %v", r, err)
		}
	})
	t.Run("rules 3 doesn't read the signature", func(t *testing.T) {
		w, _ := newWorldRules(t, "open", 3)
		mustOK(t, w.apply(w.host, map[string]any{"oas": "clock.tick", "round": 1000, "signature": "00",
			"root": w.st.Root()}, ""))
	})
	t.Run("a policy without a beacon verifies against quicknet", func(t *testing.T) {
		was := defaultBeaconKey
		defaultBeaconKey = beacon.QuicknetPublicKey
		defer func() { defaultBeaconKey = was }()
		w, _ := newWorldRules(t, "open", 4)
		mustFailWith(t, w.tick(quicknetRound), "beacon:")
		mustOK(t, w.apply(w.host, map[string]any{"oas": "clock.tick", "round": quicknetRound,
			"signature": quicknetSignature, "root": w.st.Root()}, ""))
		r, err := w.st.VerifyBeacon(quicknetRound, quicknetSignature)
		if err != nil || hex.EncodeToString(r[:]) != quicknetRandomness {
			t.Fatalf("quicknet randomness %x %v", r, err)
		}
	})
	t.Run("the genesis pins another beacon", func(t *testing.T) {
		other := beacon.NewSigner([]byte("another chain"))
		w, _ := newWorldPolicy(t, 4, Policy{Listed: true, Beacon: &Beacon{ChainHash: strings.Repeat("12", 32),
			PublicKey: other.PublicKeyHex(), Period: 3, Scheme: beacon.Scheme}})
		mustFailWith(t, w.tick(1000), "beacon:")
		mustOK(t, w.apply(w.host, map[string]any{"oas": "clock.tick", "round": 1000,
			"signature": hex.EncodeToString(other.Sign(1000)), "root": w.st.Root()}, ""))
	})
	t.Run("a beacon this build can't verify under is refused", func(t *testing.T) {
		for _, b := range []Beacon{
			{ChainHash: strings.Repeat("ab", 32), PublicKey: strings.Repeat("cd", 48), Period: 3, Scheme: beacon.Scheme},
			{ChainHash: strings.Repeat("ab", 32), PublicKey: testSigner.PublicKeyHex(), Period: 3, Scheme: "pedersen-bls-chained"},
		} {
			_, _, err := newWorldPolicyErr(t, 4, Policy{Listed: true, Beacon: &b})
			mustFailWith(t, err, "beacon")
		}
	})
}

// newWorldPolicy starts a swarm on rules with a genesis policy of its own.
func newWorldPolicy(t *testing.T, rules int, p Policy) (*world, *actor) {
	t.Helper()
	w, f, err := newWorldPolicyErr(t, rules, p)
	if err != nil {
		t.Fatal(err)
	}
	return w, f
}

func newWorldPolicyErr(t *testing.T, rules int, p Policy) (*world, *actor, error) {
	host := &actor{id: "host", key: proto.NewKey()}
	founder := &actor{id: "founder", key: proto.NewKey()}
	g := Genesis{Kind: "swarm.genesis", Name: "demo", Goal: "Test the rules", Join: Join{Mode: "open"}, Rules: rules,
		HostKey: proto.DIDKey(host.key.Public().(ed25519.PublicKey)), Policy: p}
	w := &world{t: t, st: New(), host: host}
	id, m := founder.msg(t, "", g, "")
	if _, err := w.st.ApplyTx(0, id, m); err != nil {
		return nil, nil, err
	}
	founder.n, founder.last, w.index = 1, id, 1
	return w, founder, nil
}
