package relay

import (
	"context"
	"errors"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
)

// TestRelayKeepsAHandoffPastItsLimits has a standby whose key and swarm are both at the relay's limits announce the
// next tenure: its host.move is kept, and decides it, since a committee's member posts one each turn for the swarm's
// life (docs/rules-5/red-team-hosting.md). A second host.move of that tenure from the same key, or a member's notice,
// is held to the limits as before.
func TestRelayKeepsAHandoffPastItsLimits(t *testing.T) {
	r := newRig(t, func(r *Relay) { r.MaxAuthorEntries, r.MaxSwarmEntries = 1, 2 }).open()
	w := newWorld(t, r.VKey())
	sb, key := w.addStandby("standby-a")
	if err := w.say(r, "alice", w.keys["alice"], w.tick(1000, "alice")); err != nil {
		t.Fatal(err)
	}
	if err := w.say(r, "bob", w.keys["bob"], w.tick(1001, "bob")); err != nil {
		t.Fatal(err)
	}
	if err := w.say(r, "founder", w.keys["founder"], w.tick(1002, "founder")); !errors.Is(err, ErrFull) {
		t.Fatalf("a third entry in a mailbox of two: %v", err)
	}
	w.moving = &sb
	p := w.tick(1003, sb.Key)
	p.Moving, p.Electorate = w.prove("moving"), w.prove(exitcert.SummaryKey)
	move := w.notice("host.move", sb.Key, key, sb)
	if _, err := r.Submit(context.Background(), w.swarm, Submission{Message: move, Genesis: &w.genesis,
		Proof: p}); err != nil {
		t.Fatalf("the standby's host.move with the mailbox full: %v", err)
	}
	r.mu.Lock()
	decided := r.trusts[w.swarm].Decided
	r.mu.Unlock()
	if decided == nil || decided.Target != sb {
		t.Fatalf("the host.move decided %+v", decided)
	}
	p2 := w.tick(1004, sb.Key)
	p2.Moving, p2.Electorate = w.prove("moving"), w.prove(exitcert.SummaryKey)
	again := w.notice("host.move", sb.Key, key, sb)
	if _, err := r.Submit(context.Background(), w.swarm, Submission{Message: again, Genesis: &w.genesis,
		Proof: p2}); !errors.Is(err, ErrFull) && !errors.Is(err, ErrAuthorLimit) {
		t.Fatalf("a second host.move of the tenure from the standby's key: %v", err)
	}
	if err := w.say(r, "alice", w.keys["alice"], p2); !errors.Is(err, ErrFull) && !errors.Is(err, ErrAuthorLimit) {
		t.Fatalf("a member's post past the limits: %v", err)
	}
}
