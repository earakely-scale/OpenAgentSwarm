package relay

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// certify is the certificate of an exit from w's whole log to target, signed by the members named with the keys
// given (their own where nil), proved against the world's state now, its base.
func (w *world) certify(target standby, signers []string, keys map[string]ed25519.PrivateKey) *exitcert.Certificate {
	w.t.Helper()
	root, _ := w.tree.Root(w.tree.Size())
	x := exitcert.Statement{Swarm: w.swarm, Tenure: w.tenure + 1, BaseSize: w.tree.Size(),
		BaseRoot: base64.StdEncoding.EncodeToString(root[:]), Target: exitcert.Standby(target)}
	inner, sum := w.electorate()
	_, found, p := w.state().Prove(exitcert.SummaryKey)
	if !found {
		w.t.Fatal("the world's state holds no electorate leaf")
	}
	c := &exitcert.Certificate{Statement: x, Electorate: exitcert.SummaryLeaf{Value: sum, Proof: p}}
	var principals []string
	for _, id := range signers {
		key := w.keys[id]
		if keys[id] != nil {
			key = keys[id]
		}
		m, err := exitcert.Sign(x, id, key)
		if err != nil {
			w.t.Fatal(err)
		}
		meta, _ := m.SwarmMeta()
		pr := w.members[id]["principal"].(string)
		c.Signers = append(c.Signers, exitcert.Signer{Principal: pr, Agents: []exitcert.Agent{{ID: id,
			Key: w.members[id]["key"].(string)}}, Sig: meta.Sig[strings.LastIndex(meta.Sig, ".")+1:]})
		principals = append(principals, pr)
	}
	if len(principals) > 0 {
		if _, mp, err := inner.ProveMulti(principals); err == nil {
			c.Proof = mp
		}
	}
	return c
}

// An exit at a rules-5 base moves the relay only with its certificate. The notice decides the tenure, as under rules
// 4; then the target's log, extending the base, is refused without a certificate, and with one that is short of
// two-thirds, forged, signed by a key the electorate doesn't hold, for another target, for the electorate of another
// state, or naming a principal twice. Meanwhile the relay keeps taking the old host's proofs. A certificate of two of
// the three voters moves it, and from then it follows the new host alone.
func TestRelayFollowsARules5ExitOnlyWithACertificate(t *testing.T) {
	r := newRig(t, func(*Relay) {}).open()
	w := newWorldOn(t, r.VKey(), 5, true)
	w.certified = true
	sbA, keyA := w.addStandby("standby-a")
	sbB, _ := w.addStandby("standby-b")
	if err := w.say(r, "alice", w.keys["alice"], w.tick(1000, "alice")); err != nil {
		t.Fatal(err)
	}
	w.propose(r, "host.failure", "bob", w.keys["bob"], 1001, sbA)
	good := w.certify(sbA, []string{"founder", "alice"}, nil)
	short := w.certify(sbA, []string{"alice"}, nil)
	forged := w.certify(sbA, []string{"founder", "alice"}, nil)
	sig := []byte(forged.Signers[1].Sig)
	sig[3] ^= 1
	forged.Signers[1].Sig = string(sig)
	stranger := w.certify(sbA, []string{"founder", "alice"}, map[string]ed25519.PrivateKey{"alice": proto.NewKey()})
	elsewhere := w.certify(sbB, []string{"founder", "alice"}, nil)
	twice := w.certify(sbA, []string{"founder", "founder"}, nil)
	w.dormant = map[string]bool{"bob": true}
	stale := w.certify(sbA, []string{"founder", "alice"}, nil)
	w.dormant = nil
	old := w.fork()
	w.exitTo(sbA, keyA)

	round := uint64(1010)
	refused := func(name string, c *exitcert.Certificate, why string) {
		t.Helper()
		round++
		p := w.tick(round, "alice")
		p.Exit = c
		if err := w.say(r, "alice", w.keys["alice"], p); !errors.Is(err, ErrNeedProof) || !strings.Contains(err.Error(), why) {
			t.Fatalf("the new host's log with %s: %v", name, err)
		}
	}
	refused("no certificate", nil, "carries no exit certificate")
	refused("a certificate of one voter of three", short, "two-thirds")
	refused("a forged signature", forged, "doesn't verify")
	refused("a signature by a key the electorate doesn't hold", stranger, "doesn't verify")
	refused("the certificate of an exit to another standby", elsewhere, "another statement")
	refused("a certificate of another state's electorate", stale, "doesn't verify against the base's state root")
	refused("a principal signing twice", twice, "signs twice")
	round++
	if err := old.say(r, "bob", w.keys["bob"], old.tick(round, "bob")); err != nil {
		t.Fatalf("the old host's proof while no certificate moved the relay: %v", err)
	}
	round++
	p := w.tick(round, "alice")
	p.Exit = good
	if err := w.say(r, "alice", w.keys["alice"], p); err != nil {
		t.Fatalf("the new host's log with a certificate of two voters of three: %v", err)
	}
	following(t, r, w, old, round+1)
}

// A notice that doesn't prove the electorate leaf of the state at its base is refused, so that a notice can't hide that
// its base runs rules 5; and a rules-5 voted move needs no certificate, its moving leaf proving the vote.
func TestRelayNeedsTheElectorateLeafAtANoticesBase(t *testing.T) {
	r := newRig(t, func(*Relay) {}).open()
	w := newWorldOn(t, r.VKey(), 5, true)
	w.certified = true
	sbA, keyA := w.addStandby("standby-a")
	if err := w.say(r, "alice", w.keys["alice"], w.tick(1000, "alice")); err != nil {
		t.Fatal(err)
	}
	p := w.tick(1001, "bob")
	p.Moving = w.prove("moving")
	if _, err := r.Submit(context.Background(), w.swarm, Submission{Message: w.notice("host.failure", "bob",
		w.keys["bob"], sbA), Genesis: &w.genesis, Proof: p}); !errors.Is(err, ErrNeedProof) ||
		!strings.Contains(err.Error(), "electorate leaf") {
		t.Fatalf("a notice without the electorate leaf: %v", err)
	}
	if d := r.trusts[w.swarm].Decided; d != nil {
		t.Fatalf("a notice without the electorate leaf decided tenure %d", d.Tenure)
	}
	w.moving = &sbA
	w.propose(r, "host.move", sbA.Key, keyA, 1002, sbA)
	if d := r.trusts[w.swarm].Decided; d == nil || d.Certify {
		t.Fatalf("a rules-5 move's notice: decision %+v", d)
	}
	old := w.fork()
	w.exitTo(sbA, keyA)
	following(t, r, w, old, 1010)
}
