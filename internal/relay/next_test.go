package relay

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
)

// A handoff's winner took the swarm over late, and the first notice of the tenure after its own, an exit from its log,
// came before any post proved that log to the relay: the notice's author proved membership under the frozen log, as a
// bridge does until a checkpoint of the new log covers a tick. Bridges that follow the winner take that exit as the
// next tenure's first notice. The relay took it only as evidence that the winner served, so once later posts moved it
// to the winner's log it held no decision of the next tenure, refused every proof of the exit's target's log, and the
// swarm froze at the next handoff. The relay keeps it as the tenure after the winner's (Then), across a restart; it
// still moves to the target's log only through the winner's, and follows the target once its certificate comes.
func TestRelayTakesTheNextTenuresNoticeFromBeforeItFollowedTheWinner(t *testing.T) {
	g := newRig(t, func(*Relay) {})
	r := g.open()
	w, win, winKey, next, nextKey := committeeWorld(t, r)
	alice, bob := w.keys["alice"], w.keys["bob"]
	served := w.fork()
	served.exitTo(win, winKey)
	served.handoff = nil
	served.tick(1005, "alice")
	if err := served.announce(r, served.frozenNotice("host.failure", "bob", bob, w.tenure+2, next),
		served.withLeaves(w.fork().tick(1006, "bob"))); err != nil {
		t.Fatalf("bob's exit from the winner's log, with his proof of the frozen log: %v", err)
	}
	cert := served.certify(next, []string{"founder", "alice"}, nil)
	c := served.fork()
	c.exitTo(next, nextKey)
	p := c.tick(1007, "alice")
	p.Exit = cert
	if err := c.say(r, "alice", alice, p); !errors.Is(err, ErrNeedProof) ||
		!strings.Contains(err.Error(), "the relay follows") {
		t.Fatalf("the exit's target's log before the relay followed the winner's: %v", err)
	}
	r = g.open()
	if err := served.say(r, "alice", alice, served.tick(1010, "alice")); err != nil {
		t.Fatalf("the winner's log: %v", err)
	}
	p = c.tick(1011, "alice")
	p.Exit = cert
	if err := c.say(r, "alice", alice, p); err != nil {
		t.Fatalf("the exit's target's log with its certificate, once the relay followed the winner: %v", err)
	}
	following(t, r, c, served, 1012)
}

// The same without a committee: an exit decided tenure 1, and a notice of tenure 2 from its target's log came while
// the relay still followed the host before. The notice is refused without the leaves of the state at its base, as
// any notice the relay may decide; the first with them decides tenure 2 once the relay follows tenure 1, and a later
// one doesn't.
func TestRelayTakesTheNextTenuresNoticeFromBeforeItFollowedTheExit(t *testing.T) {
	r := newRig(t, func(*Relay) {}).open()
	w := newWorldOn(t, r.VKey(), 5, true)
	w.certified = true
	sbA, keyA := w.addStandby("standby-a")
	sbB, keyB := w.addStandby("standby-b")
	alice, bob := w.keys["alice"], w.keys["bob"]
	if err := w.say(r, "alice", alice, w.tick(1000, "alice")); err != nil {
		t.Fatal(err)
	}
	w.propose(r, "host.failure", "alice", alice, 1001, sbA)
	first := w.certify(sbA, []string{"founder", "alice"}, nil)
	old := w.fork()
	w.exitTo(sbA, keyA)
	w.tick(1002, "alice")

	n := w.notice("host.failure", "bob", bob, sbB)
	bare := old.tick(1003, "bob")
	if _, err := r.Submit(context.Background(), w.swarm, Submission{Message: n, Proof: bare}); !errors.Is(err,
		ErrNeedProof) || !strings.Contains(err.Error(), "moving leaf") {
		t.Fatalf("a notice of tenure 2 without the leaves of the state at its base: %v", err)
	}
	p := old.tick(1004, "bob")
	p.Moving, p.Electorate = w.prove("moving"), w.prove(exitcert.SummaryKey)
	if _, err := r.Submit(context.Background(), w.swarm, Submission{Message: n, Proof: p}); err != nil {
		t.Fatalf("bob's notice of tenure 2, with his proof of the log before: %v", err)
	}
	cert := w.certify(sbB, []string{"founder", "alice"}, nil)
	c := w.fork()
	c.exitTo(sbB, keyB)

	w.tick(1005, "alice")
	later := w.notice("host.failure", "alice", alice, sbB)
	p = old.tick(1006, "alice")
	p.Moving, p.Electorate = w.prove("moving"), w.prove(exitcert.SummaryKey)
	if _, err := r.Submit(context.Background(), w.swarm, Submission{Message: later, Proof: p}); err != nil {
		t.Fatalf("alice's later notice of tenure 2: %v", err)
	}
	p = w.tick(1007, "alice")
	p.Exit = first
	if err := w.say(r, "alice", alice, p); err != nil {
		t.Fatalf("tenure 1's log with its certificate: %v", err)
	}
	p = c.tick(1008, "alice")
	p.Exit = cert
	if err := c.say(r, "alice", alice, p); err != nil {
		t.Fatalf("the log of tenure 2 that bob's notice decided: %v", err)
	}
	following(t, r, c, w, 1009)
}

// The same after a skip: members skipped a silent winner, and the first notice of the tenure after the skip's, an exit
// from the skip's target's log, came before any post proved that log to the relay. It decides that tenure once the
// relay follows the skip's target.
func TestRelayTakesTheNextTenuresNoticeFromBeforeItFollowedASkip(t *testing.T) {
	r := newRig(t, func(*Relay) {}).open()
	w, win, winKey, next, nextKey := committeeWorld(t, r)
	alice, bob := w.keys["alice"], w.keys["bob"]
	if err := w.announce(r, w.frozenNotice("host.failure", "alice", alice, w.tenure+2, next),
		w.withLeaves(w.fork().tick(1003, "alice"))); err != nil {
		t.Fatalf("alice's skip: %v", err)
	}
	c, cert := w.skipTo(next, nextKey)
	c.tick(1004, "alice")
	if err := c.announce(r, c.frozenNotice("host.failure", "bob", bob, c.tenure+1, win),
		c.withLeaves(w.fork().tick(1005, "bob"))); err != nil {
		t.Fatalf("bob's exit from the skip's target's log, with his proof of the frozen log: %v", err)
	}
	after := c.certify(win, []string{"founder", "alice"}, nil)
	d := c.fork()
	d.exitTo(win, winKey)
	p := c.tick(1010, "alice")
	p.Exit = cert
	if err := c.say(r, "alice", alice, p); err != nil {
		t.Fatalf("the skip's target's log with its certificate: %v", err)
	}
	p = d.tick(1011, "alice")
	p.Exit = after
	if err := d.say(r, "alice", alice, p); err != nil {
		t.Fatalf("the log of the tenure after the skip's, with its certificate: %v", err)
	}
	following(t, r, d, c, 1012)
}
