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

// committeeWorld is a rules-5 swarm whose host's epoch.end froze the log for the incoming member: the relay has
// verified a tick, and the winner's host.move decided tenure 1. It returns the frozen world, the winner and the next
// member with their keys.
func committeeWorld(t *testing.T, r *Relay) (w *world, win standby, winKey ed25519.PrivateKey, next standby,
	nextKey ed25519.PrivateKey) {
	t.Helper()
	w = newWorldOn(t, r.VKey(), 5, true)
	w.certified = true
	win, winKey = w.addStandby("member-b")
	next, nextKey = w.addStandby("member-c")
	if err := w.say(r, "alice", w.keys["alice"], w.tick(1000, "alice")); err != nil {
		t.Fatal(err)
	}
	w.moving, w.handoff = &win, map[string]any{"round": 1001, "from": w.hostKey()}
	if err := w.say(r, "alice", w.keys["alice"], w.tick(1001, "alice")); err != nil {
		t.Fatal(err)
	}
	if err := w.announce(r, w.frozenNotice("host.move", win.Name, winKey, w.tenure+1, win),
		w.withLeaves(w.fork().tick(1002, "alice"))); err != nil {
		t.Fatalf("the winner's host.move: %v", err)
	}
	return w, win, winKey, next, nextKey
}

// frozenNotice is a notice of tenure from the world's whole log, with the host's checkpoint of it as its base note.
func (w *world) frozenNotice(kind, author string, key ed25519.PrivateKey, tenure int, target standby) proto.Message {
	w.t.Helper()
	size := w.tree.Size()
	root, _ := w.tree.Root(size)
	act := map[string]any{"oas": kind, "statement": map[string]any{"swarm": w.swarm, "tenure": tenure,
		"base_size": size, "base_root": base64.StdEncoding.EncodeToString(root[:]), "target": target},
		"base_note": w.checkpoint()}
	if kind == "host.failure" {
		act["kind"] = "handoff"
	}
	m, _ := proto.NewMessage(w.swarm, act, "")
	if err := proto.Sign(&m, proto.Meta{Swarm: w.swarm, Author: author}, key); err != nil {
		w.t.Fatal(err)
	}
	return m
}

// withLeaves adds to a proof the moving, electorate and handoff leaves of the world's state, as a bridge adds those of
// the state at a notice's base.
func (w *world) withLeaves(p *Proof) *Proof {
	q := clone(p)
	q.Moving, q.Electorate, q.Handoff = w.prove("moving"), w.prove(exitcert.SummaryKey), w.prove("handoff")
	return q
}

func (w *world) announce(r *Relay, m proto.Message, p *Proof) error {
	_, err := r.Submit(context.Background(), w.swarm, Submission{Message: m, Genesis: &w.genesis, Proof: p})
	return err
}

// skipTo is the frozen world's log carried over by an exit that skips the winner's tenure: the next member logs a
// host.exit of tenure 2 at the frozen log's base. It returns that log and the exit's certificate, signed by founder
// and alice.
func (w *world) skipTo(next standby, key ed25519.PrivateKey) (*world, *exitcert.Certificate) {
	w.tenure++
	cert := w.certify(next, []string{"founder", "alice"}, nil)
	w.tenure--
	c := w.fork()
	c.tenure++
	c.exitTo(next, key)
	c.handoff = nil
	return c, cert
}

// A handoff's winner wins the relay and never serves. Members skip its tenure: the first exit of the tenure after,
// from the same frozen log, decides it at the relay, and its target's log, with a certificate of that exit, moves the
// relay there, past the winner's tenure. A skip naming the winner, or one of a later tenure, decides nothing, and one
// whose post doesn't prove the handoff leaf is refused. The winner's log is refused once the relay follows the skip.
func TestRelaySkipsASilentWinner(t *testing.T) {
	r := newRig(t, func(*Relay) {}).open()
	w, win, winKey, next, nextKey := committeeWorld(t, r)
	alice, bob := w.keys["alice"], w.keys["bob"]
	if err := w.announce(r, w.frozenNotice("host.failure", "bob", bob, w.tenure+2, win),
		w.withLeaves(w.fork().tick(1003, "bob"))); err != nil {
		t.Fatalf("a skip naming the winner itself: %v", err)
	}
	if err := w.announce(r, w.frozenNotice("host.failure", "bob", bob, w.tenure+3, next),
		w.withLeaves(w.fork().tick(1004, "bob"))); err != nil {
		t.Fatalf("an exit of a tenure past the skip's: %v", err)
	}
	bare := w.withLeaves(w.fork().tick(1005, "alice"))
	bare.Handoff = nil
	err := w.announce(r, w.frozenNotice("host.failure", "alice", alice, w.tenure+2, next), bare)
	if !errors.Is(err, ErrNeedProof) || !strings.Contains(err.Error(), "handoff") {
		t.Fatalf("a skip whose post doesn't prove the handoff leaf: %v", err)
	}
	if err := w.announce(r, w.frozenNotice("host.failure", "alice", alice, w.tenure+2, next),
		w.withLeaves(w.fork().tick(1006, "alice"))); err != nil {
		t.Fatalf("alice's skip: %v", err)
	}
	served := w.fork()
	served.exitTo(win, winKey)
	c, cert := w.skipTo(next, nextKey)

	if err := c.say(r, "alice", alice, c.tick(1010, "alice")); !errors.Is(err, ErrNeedProof) ||
		!strings.Contains(err.Error(), "carries no exit certificate") {
		t.Fatalf("the skip's target's log without a certificate: %v", err)
	}
	p := c.tick(1011, "alice")
	p.Exit = cert
	if err := c.say(r, "alice", alice, p); err != nil {
		t.Fatalf("the skip's target's log with its certificate: %v", err)
	}
	following(t, r, c, served, 1012)
}

// A winner that serves late, after a skip of its tenure was decided: the relay follows the winner, and the skip, which
// starts from the frozen log the host before it signed, still decides the next tenure, so the relay follows the skip's
// target once its certificate comes, as the members do.
func TestRelayFollowsASkipPastALateWinner(t *testing.T) {
	r := newRig(t, func(*Relay) {}).open()
	w, win, winKey, next, nextKey := committeeWorld(t, r)
	alice := w.keys["alice"]
	if err := w.announce(r, w.frozenNotice("host.failure", "alice", alice, w.tenure+2, next),
		w.withLeaves(w.fork().tick(1003, "alice"))); err != nil {
		t.Fatalf("alice's skip: %v", err)
	}
	late := w.fork()
	late.exitTo(win, winKey)
	c, cert := w.skipTo(next, nextKey)
	if err := late.say(r, "bob", w.keys["bob"], late.tick(1010, "bob")); err != nil {
		t.Fatalf("the late winner's log: %v", err)
	}
	p := c.tick(1011, "alice")
	p.Exit = cert
	if err := c.say(r, "alice", alice, p); err != nil {
		t.Fatalf("the skip's target's log, after the relay followed the winner: %v", err)
	}
	following(t, r, c, late, 1012)
}

// The relay followed a winner that served late before any skip: an exit of the next tenure from the base the winner's
// tenure began at, whose note the host before it signed, decides it, as it does for members that followed the winner;
// one naming the winner, the host it would leave, decides nothing.
func TestRelayTakesASkipFromTheFrozenLogAfterFollowingTheWinner(t *testing.T) {
	r := newRig(t, func(*Relay) {}).open()
	w, win, winKey, next, nextKey := committeeWorld(t, r)
	alice := w.keys["alice"]
	late := w.fork()
	late.exitTo(win, winKey)
	if err := late.say(r, "bob", w.keys["bob"], late.tick(1010, "bob")); err != nil {
		t.Fatalf("the late winner's log: %v", err)
	}
	if err := w.announce(r, w.frozenNotice("host.failure", "alice", alice, w.tenure+2, win),
		w.withLeaves(late.tick(1011, "alice"))); err != nil {
		t.Fatalf("a skip naming the winner, the relay's host now: %v", err)
	}
	if err := w.announce(r, w.frozenNotice("host.failure", "alice", alice, w.tenure+2, next),
		w.withLeaves(late.tick(1012, "alice"))); err != nil {
		t.Fatalf("alice's skip from the frozen log, posted with a proof of the winner's log: %v", err)
	}
	c, cert := w.skipTo(next, nextKey)
	p := c.tick(1013, "alice")
	p.Exit = cert
	if err := c.say(r, "alice", alice, p); err != nil {
		t.Fatalf("the skip's target's log: %v", err)
	}
	following(t, r, c, late, 1014)
}

// A notice whose base note is a checkpoint of the winner's own tenure shows the winner served: a skip after it decides
// nothing, and its target's log doesn't move the relay.
func TestRelayTakesNoSkipOnceTheWinnerServed(t *testing.T) {
	r := newRig(t, func(*Relay) {}).open()
	w, win, winKey, next, nextKey := committeeWorld(t, r)
	alice, bob := w.keys["alice"], w.keys["bob"]
	served := w.fork()
	served.exitTo(win, winKey)
	served.handoff = nil
	served.tick(1005, "alice")
	if err := served.announce(r, served.frozenNotice("host.failure", "bob", bob, w.tenure+2, next),
		served.withLeaves(w.fork().tick(1006, "bob"))); err != nil {
		t.Fatalf("a notice carrying the winner's checkpoint: %v", err)
	}
	if err := w.announce(r, w.frozenNotice("host.failure", "alice", alice, w.tenure+2, next),
		w.withLeaves(w.fork().tick(1007, "alice"))); err != nil {
		t.Fatalf("alice's skip: %v", err)
	}
	c, cert := w.skipTo(next, nextKey)
	p := c.tick(1010, "alice")
	p.Exit = cert
	if err := c.say(r, "alice", alice, p); !errors.Is(err, ErrNeedProof) ||
		!strings.Contains(err.Error(), "the relay follows") {
		t.Fatalf("the target of a skip posted after the winner served: %v", err)
	}
}

// The winner's own notice carrying a checkpoint of its tenure doesn't show it served: a winner that serves only
// witnesses would otherwise hold every skip off. A skip after it decides, and its target's log moves the relay.
func TestRelaySkipsAWinnerThatOnlyVouchesForItself(t *testing.T) {
	r := newRig(t, func(*Relay) {}).open()
	w, win, winKey, next, nextKey := committeeWorld(t, r)
	alice := w.keys["alice"]
	own := w.fork()
	own.exitTo(win, winKey)
	own.handoff = nil
	own.tick(1005, "alice")
	if err := own.announce(r, own.frozenNotice("host.move", win.Name, winKey, w.tenure+2, win),
		own.withLeaves(w.fork().tick(1006, "alice"))); err != nil {
		t.Fatalf("the winner's notice carrying its own checkpoint: %v", err)
	}
	if err := w.announce(r, w.frozenNotice("host.failure", "alice", alice, w.tenure+2, next),
		w.withLeaves(w.fork().tick(1007, "alice"))); err != nil {
		t.Fatalf("alice's skip: %v", err)
	}
	c, cert := w.skipTo(next, nextKey)
	p := c.tick(1010, "alice")
	p.Exit = cert
	if err := c.say(r, "alice", alice, p); err != nil {
		t.Fatalf("the skip's target's log: %v", err)
	}
	following(t, r, c, own, 1011)
}

// A handoff whose incoming member never answers, in a committee with no third member: the electorate may hand the
// frozen log back to the host it leaves. The relay decides that exit and follows the host's log of the next tenure
// with its certificate.
func TestRelayFollowsAHandoffBackToTheHostItLeaves(t *testing.T) {
	r := newRig(t, func(*Relay) {}).open()
	w := newWorldOn(t, r.VKey(), 5, true)
	w.certified = true
	back, backKey := w.addStandby("member-a")
	down, _ := w.addStandby("member-b")
	if err := w.say(r, "alice", w.keys["alice"], w.tick(1000, "alice")); err != nil {
		t.Fatal(err)
	}
	w.moving, w.handoff = &down, map[string]any{"round": 1001, "from": back.Key}
	if err := w.say(r, "alice", w.keys["alice"], w.tick(1001, "alice")); err != nil {
		t.Fatal(err)
	}
	if err := w.announce(r, w.frozenNotice("host.failure", "bob", w.keys["bob"], w.tenure+1, back),
		w.withLeaves(w.fork().tick(1002, "bob"))); err != nil {
		t.Fatalf("an exit from the frozen log back to the host it leaves: %v", err)
	}
	cert := w.certify(back, []string{"founder", "alice"}, nil)
	old := w.fork()
	w.exitTo(back, backKey)
	w.moving, w.handoff = nil, nil
	p := w.tick(1010, "alice")
	p.Exit = cert
	if err := w.say(r, "alice", w.keys["alice"], p); err != nil {
		t.Fatalf("the host's log of the next tenure with the exit's certificate: %v", err)
	}
	following(t, r, w, old, 1011)
}
