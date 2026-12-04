package exitcert

import (
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/smt"
)

// electorate is a made-up base: n principals of one agent each, the first early ones early, their leaves in an inner
// map, and a state map holding the summary among other leaves.
type electorate struct {
	x      Statement
	keys   map[string]ed25519.PrivateKey
	leaves map[string][]Agent
	inner  smt.Tree
	outer  smt.Tree
	sum    Summary
}

func newElectorate(n, early int) *electorate {
	e := &electorate{keys: map[string]ed25519.PrivateKey{}, leaves: map[string][]Agent{}}
	e.x = Statement{Swarm: "oas1" + strings.Repeat("a", 52), Tenure: 2, BaseSize: 12345,
		BaseRoot: "1M0/6UWqCmsRTSFOuWNew48yFCde6V234ypN7GwuVHk=", Target: Standby{Name: "standby-b",
			URL: "https://standby-b.example", Key: proto.DIDKey(seedKey(99999).Public().(ed25519.PublicKey)),
			VKey: "standby-b+0123abcd+AQIDBAUGBwgJCgsMDQ4PEBESExQVFhcYGRobHB0eHyA="}}
	for i := 0; i < n; i++ {
		id, p := fmt.Sprintf("agent-%04d", i), fmt.Sprintf("anon:%016x", uint64(i)*0x9e3779b97f4a7c15)
		k := seedKey(i)
		e.keys[id] = k
		a := []Agent{{ID: id, Key: proto.DIDKey(k.Public().(ed25519.PublicKey)), Early: i < early}}
		e.leaves[p] = a
		e.inner.Set(p, LeafValue(a))
	}
	e.sum = Summary{Active: n - early, Count: n, Root: smt.FormatRoot(e.inner.Root())}
	for i := 0; i < 3*n+50; i++ {
		e.outer.Set(fmt.Sprintf("tasks/t-%06d", i), []byte(`{"status":"open"}`))
	}
	e.outer.Set(SummaryKey, SummaryValue(e.sum))
	return e
}

func seedKey(i int) ed25519.PrivateKey {
	seed := make([]byte, 32)
	copy(seed, fmt.Sprintf("seed-%d", i))
	return ed25519.NewKeyFromSeed(seed)
}

func (e *electorate) root() string { return smt.FormatRoot(e.outer.Root()) }

// cert signs e.x from the principals named, in the form rules 5 counts, and proves them.
func (e *electorate) cert(t testing.TB, principals []string) Certificate {
	c := Certificate{Statement: e.x}
	_, found, p := e.outer.Prove(SummaryKey)
	if !found {
		t.Fatal("no summary leaf")
	}
	c.Electorate = SummaryLeaf{Value: e.sum, Proof: p}
	for _, pr := range principals {
		a := e.leaves[pr]
		m, err := Sign(e.x, a[0].ID, e.keys[a[0].ID])
		if err != nil {
			t.Fatal(err)
		}
		sig, ok := Signature(m, e.x)
		if !ok {
			t.Fatal("Sign's message isn't the form Signature takes")
		}
		c.Signers = append(c.Signers, Signer{Principal: pr, Agents: a, Sig: sig})
	}
	_, mp, err := e.inner.ProveMulti(principals)
	if err != nil {
		t.Fatal(err)
	}
	c.Proof = mp
	return c
}

func (e *electorate) principals() []string {
	out := make([]string, 0, len(e.leaves))
	for p := range e.leaves {
		out = append(out, p)
	}
	slices.Sort(out)
	return out
}

func TestVerify(t *testing.T) {
	e := newElectorate(30, 3)
	all := e.principals()
	c := e.cert(t, all[:20])
	if n1, n2, err := Verify(c, e.x, e.root()); err != nil || n2 != 20 {
		t.Fatalf("two-thirds of 30: %d/%d %v", n1, n2, err)
	}
	raw, _ := json.Marshal(c)
	var back Certificate
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Verify(back, e.x, e.root()); err != nil {
		t.Fatalf("after JSON: %v", err)
	}
	if _, _, err := Verify(e.cert(t, all[:19]), e.x, e.root()); err == nil ||
		!strings.Contains(err.Error(), "two-thirds") {
		t.Fatalf("19 of 30: %v", err)
	}
	other := e.x
	other.Target.Name = "standby-c"
	if _, _, err := Verify(c, other, e.root()); err == nil {
		t.Fatal("a certificate of another statement verifies")
	}
	bad := c
	bad.Signers = slices.Clone(c.Signers)
	bad.Signers[3].Sig = c.Signers[4].Sig
	if _, _, err := Verify(bad, e.x, e.root()); err == nil || !strings.Contains(err.Error(), "signature") {
		t.Fatalf("a signature moved to another signer: %v", err)
	}
	if _, _, err := Verify(c, e.x, smt.FormatRoot(smt.Empty)); err == nil {
		t.Fatal("a certificate verifies against another state root")
	}
}

// TestSignature checks that only the exit.sign Sign makes is taken: not one with a random messageId, a text part, a
// recipient or a chain position, though each verifies.
func TestSignature(t *testing.T) {
	e := newElectorate(1, 0)
	k := e.keys["agent-0000"]
	m, err := Sign(e.x, "agent-0000", k)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := Signature(m, e.x); !ok {
		t.Fatal("Sign's own message isn't taken")
	}
	if _, ok := Signature(m, Statement{}); ok {
		t.Fatal("taken for another statement")
	}
	act := map[string]any{"oas": "exit.sign", "swarm": e.x.Swarm, "tenure": e.x.Tenure, "base_size": e.x.BaseSize,
		"base_root": e.x.BaseRoot, "target": e.x.Target}
	for name, meta := range map[string]proto.Meta{"random id": {}, "a recipient": {To: []string{"*"}},
		"a chain position": {N: 3}} {
		m, _ := proto.NewMessage(e.x.Swarm, act, "")
		meta.Swarm, meta.Author = e.x.Swarm, "agent-0000"
		if err := proto.Sign(&m, meta, k); err != nil {
			t.Fatal(err)
		}
		if _, err := proto.Verify(m); err != nil {
			t.Fatal(err)
		}
		if _, ok := Signature(m, e.x); ok {
			t.Fatalf("an exit.sign with %s is taken", name)
		}
	}
	m2, _ := proto.NewMessage(e.x.Swarm, act, "leaving")
	m2.MessageID = MessageID("agent-0000", e.x)
	_ = proto.Sign(&m2, proto.Meta{Swarm: e.x.Swarm, Author: "agent-0000"}, k)
	if _, ok := Signature(m2, e.x); ok {
		t.Fatal("an exit.sign with a text part is taken")
	}
}

// TestSize measures a certificate of two-thirds of electorates of 10, 100, 1,000 and 2,500 voters, as JSON, and
// checks each fits MaxSize.
func TestSize(t *testing.T) {
	for _, n := range []int{10, 100, 1000, 2500} {
		e := newElectorate(n, 0)
		all := e.principals()
		k := (2*n + 2) / 3
		c := e.cert(t, all[:k])
		if _, _, err := Verify(c, e.x, e.root()); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(c)
		proof, _ := json.Marshal(c.Proof)
		t.Logf("%5d voters, %5d signers: %4d multiproof hashes (%6d bytes), certificate %7d bytes, %d a signer",
			n, k, len(c.Proof.Hashes), len(proof), len(raw), len(raw)/k)
		if len(raw) > MaxSize {
			t.Errorf("%d voters: a certificate of %d bytes, past MaxSize %d", n, len(raw), MaxSize)
		}
	}
}

func BenchmarkVerify1000(b *testing.B) {
	e := newElectorate(1000, 0)
	c := e.cert(b, e.principals()[:667])
	root := e.root()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := Verify(c, e.x, root); err != nil {
			b.Fatal(err)
		}
	}
}
