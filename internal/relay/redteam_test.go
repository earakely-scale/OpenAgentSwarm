package relay

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
	"github.com/earakely-scale/OpenAgentSwarm/internal/smt"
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

// TestRelayFollowsATenureWithoutATick moves a swarm by a passed move to a standby that logs no tick of its own: the
// relay follows it on a member's proof against the last tick before the move under the new host's checkpoint, refuses
// proofs under the host the swarm left from then on, and keeps taking members' proofs against that tick
// (docs/rules-5/red-team-hosting.md). Before, it waited for a tick of the new tenure that never came.
func TestRelayFollowsATenureWithoutATick(t *testing.T) {
	r := newRig(t, func(*Relay) {}).open()
	w := newWorld(t, r.VKey())
	sb, key := w.addStandby("standby-a")
	if err := w.say(r, "alice", w.keys["alice"], w.tick(1000, "alice")); err != nil {
		t.Fatal(err)
	}
	w.moving = &sb
	last := w.tick(1001, sb.Key)
	at := w.state() // the map the last tick's root commits to
	n := w.notice("host.move", sb.Key, key, sb)
	last.Moving, last.Electorate = w.prove("moving"), w.prove(exitcert.SummaryKey)
	if _, err := r.Submit(context.Background(), w.swarm, Submission{Message: n, Genesis: &w.genesis,
		Proof: last}); err != nil {
		t.Fatal(err)
	}
	old := w.fork()
	w.exitTo(sb, key)
	under := func(author string) *Proof { return w.under(last, at, author) }
	if err := w.say(r, "alice", w.keys["alice"], under("alice")); err != nil {
		t.Fatalf("alice's proof under the new host against the last tick before it: %v", err)
	}
	r.mu.Lock()
	tenure := r.trusts[w.swarm].Tenure
	r.mu.Unlock()
	if tenure != 1 {
		t.Fatalf("the relay follows tenure %d", tenure)
	}
	if err := w.say(r, "bob", w.keys["bob"], under("bob")); err != nil {
		t.Fatalf("bob's proof against the same tick: %v", err)
	}
	if err := old.say(r, "founder", w.keys["founder"], old.tick(1002, "founder")); !errors.Is(err, ErrNeedProof) {
		t.Fatalf("the founder's proof under the host the swarm left: %v", err)
	}
}

// under is a proof for author under the world's checkpoint now, against last, a tick from before the tenure's base,
// whose root commits to at: what a bridge sends while its tenure has no tick of its own.
func (w *world) under(last *Proof, at *smt.Tree, author string) *Proof {
	w.t.Helper()
	size := w.tree.Size()
	incl, err := w.tree.InclusionProof(size, last.Tick.Index)
	if err != nil {
		w.t.Fatal(err)
	}
	cons, err := w.tree.ConsistencyProof(size, w.base)
	if err != nil {
		w.t.Fatal(err)
	}
	leaf := func(key string) Leaf {
		v, found, p := at.Prove(key)
		return Leaf{Key: key, Found: found, Value: v, Proof: p}
	}
	host := leaf("host_key")
	return &Proof{Checkpoint: w.checkpoint(), Tick: TickProof{Index: last.Tick.Index, Message: last.Tick.Message,
		Inclusion: incl}, Member: leaf("members/" + author), Policy: leaf("policy"),
		Base: &BaseProof{Size: w.base, Consistency: cons}, Host: &host}
}

// TestRelayFollowsAnExitWithoutATickOnlyWithItsCertificate is the same for an exit at a rules-5 base: the target logs
// no tick, and a proof against the last tick before the base moves the relay only with the exit's certificate.
func TestRelayFollowsAnExitWithoutATickOnlyWithItsCertificate(t *testing.T) {
	r := newRig(t, func(*Relay) {}).open()
	w := newWorldOn(t, r.VKey(), 5, true)
	w.certified = true
	sbA, keyA := w.addStandby("standby-a")
	if err := w.say(r, "alice", w.keys["alice"], w.tick(1000, "alice")); err != nil {
		t.Fatal(err)
	}
	last := w.tick(1001, "bob")
	at := w.state()
	n := w.notice("host.failure", "bob", w.keys["bob"], sbA)
	last.Moving, last.Electorate = w.prove("moving"), w.prove(exitcert.SummaryKey)
	if _, err := r.Submit(context.Background(), w.swarm, Submission{Message: n, Genesis: &w.genesis,
		Proof: last}); err != nil {
		t.Fatal(err)
	}
	good := w.certify(sbA, []string{"founder", "alice"}, nil)
	short := w.certify(sbA, []string{"alice"}, nil)
	w.exitTo(sbA, keyA)
	for name, c := range map[string]*exitcert.Certificate{"no certificate": nil, "one voter of three": short} {
		p := w.under(last, at, "alice")
		p.Exit = c
		if err := w.say(r, "alice", w.keys["alice"], p); !errors.Is(err, ErrNeedProof) ||
			!strings.Contains(err.Error(), "certificate") && !strings.Contains(err.Error(), "two-thirds") {
			t.Fatalf("the new host's log with %s: %v", name, err)
		}
	}
	p := w.under(last, at, "alice")
	p.Exit = good
	if err := w.say(r, "alice", w.keys["alice"], p); err != nil {
		t.Fatalf("the new host's log with a certificate of two voters of three: %v", err)
	}
	r.mu.Lock()
	tenure := r.trusts[w.swarm].Tenure
	r.mu.Unlock()
	if tenure != 1 {
		t.Fatalf("the relay follows tenure %d", tenure)
	}
}

// TestRelayFollowsASkipPastALateWinnerWithoutATick is TestRelayFollowsASkipPastALateWinner with a skip's target that
// logs no tick of its own: the relay, following the late winner, takes its log by a proof against the last tick of the
// host before the winner, from before the frozen log both tenures began at.
func TestRelayFollowsASkipPastALateWinnerWithoutATick(t *testing.T) {
	r := newRig(t, func(*Relay) {}).open()
	w, win, winKey, next, nextKey := committeeWorld(t, r)
	alice := w.keys["alice"]
	i := w.tree.Size() - 1 // committeeWorld's last tick, the frozen log's last
	last := &Proof{Tick: TickProof{Index: i, Message: w.leaves[i]}}
	at := w.state()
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
	p := c.under(last, at, "alice")
	p.Exit = cert
	if err := c.say(r, "alice", alice, p); err != nil {
		t.Fatalf("the skip's target's log without a tick, after the relay followed the winner: %v", err)
	}
	r.mu.Lock()
	tenure := r.trusts[w.swarm].Tenure
	r.mu.Unlock()
	if tenure != 2 {
		t.Fatalf("the relay follows tenure %d", tenure)
	}
}

// TestRelayFollowsASkipPastALateWinnersTermWithoutATick is TestRelayFollowsASkipPastALateWinnerWithoutATick with a
// winner that ticks on for longer than a proof may trail. The members exit the skip's target before it logs a tick, by
// a notice the relay keeps as the tenure after the skip's (Then), and prove the skip's log against the frozen log's last
// tick, as they prove the log after it once they follow that. The relay takes that tick as fresh by the newest tick it
// verified before it followed the winner, across a restart: the winner's newer ticks are of a log the skip drops, and
// refusing it would leave the relay on the winner's log, refusing every member's proof for good. A tick of the frozen
// log older than a proof may trail is still refused.
func TestRelayFollowsASkipPastALateWinnersTermWithoutATick(t *testing.T) {
	rg := newRig(t, func(*Relay) {})
	r := rg.open()
	w := newWorldOn(t, r.VKey(), 5, true)
	w.certified = true
	win, winKey := w.addStandby("member-b")
	next, nextKey := w.addStandby("member-c")
	third, thirdKey := w.addStandby("member-a")
	alice, bob := w.keys["alice"], w.keys["bob"]
	early := w.tick(500, "bob")
	earlyAt := w.state()
	if err := w.say(r, "bob", bob, early); err != nil {
		t.Fatal(err)
	}
	w.moving, w.handoff = &win, map[string]any{"round": 1001, "from": w.hostKey()}
	last := w.tick(1001, "alice")
	at := w.state()
	if err := w.say(r, "alice", alice, last); err != nil {
		t.Fatal(err)
	}
	if err := w.announce(r, w.frozenNotice("host.move", win.Name, winKey, w.tenure+1, win),
		w.withLeaves(w.fork().tick(1002, "alice"))); err != nil {
		t.Fatalf("the winner's host.move: %v", err)
	}
	if err := w.announce(r, w.frozenNotice("host.failure", "alice", alice, w.tenure+2, next),
		w.withLeaves(w.fork().tick(1003, "alice"))); err != nil {
		t.Fatalf("alice's skip: %v", err)
	}
	late := w.fork()
	late.exitTo(win, winKey)
	if err := late.say(r, "bob", bob, late.tick(1300, "bob")); err != nil {
		t.Fatalf("the late winner's log: %v", err)
	}
	c, cert := w.skipTo(next, nextKey)
	if err := c.announce(r, c.frozenNotice("host.failure", "bob", bob, c.tenure+1, third),
		c.withLeaves(late.tick(1301, "bob"))); err != nil {
		t.Fatalf("bob's exit from the skip's log, posted with a proof of the winner's log: %v", err)
	}
	after := c.certify(third, []string{"founder", "alice"}, nil)
	d := c.fork()
	d.exitTo(third, thirdKey)
	p := d.under(last, at, "alice")
	p.Exit = after
	if err := d.say(r, "alice", alice, p); !errors.Is(err, ErrNeedProof) ||
		!strings.Contains(err.Error(), "the relay follows") {
		t.Fatalf("the log of the tenure after the skip's, before the relay followed the skip: %v", err)
	}
	r = rg.open()
	p = c.under(early, earlyAt, "founder")
	p.Exit = cert
	if err := c.say(r, "founder", w.keys["founder"], p); !errors.Is(err, ErrNeedProof) ||
		!strings.Contains(err.Error(), "against a tick at round 500") {
		t.Fatalf("the skip's log against a tick of the frozen log older than a proof may trail: %v", err)
	}
	p = c.under(last, at, "alice")
	p.Exit = cert
	if err := c.say(r, "alice", alice, p); err != nil {
		t.Fatalf("the skip's log against the frozen log's last tick, with its certificate: %v", err)
	}
	p = d.under(last, at, "bob")
	p.Exit = after
	if err := d.say(r, "bob", bob, p); err != nil {
		t.Fatalf("the log of the tenure after the skip's, with its certificate: %v", err)
	}
	following(t, r, d, late, 1400)
}
