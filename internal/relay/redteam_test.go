package relay

import (
	"context"
	"crypto/ed25519"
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

// quietChain is a rules-5 swarm whose relay follows a handoff's winner that took over from a quiet tenure, one that
// logged no tick of its own: the founder's host logged the swarm's last tick (last, whose root commits to at) and an
// exit handed the log on to the quiet host, whose log froze for the winner. The winner's host.move decided its tenure
// and alice's exit skipping it the one after; the relay followed the winner's log on a proof against last, or against a
// tick of the winner's own when the winner ticks. The skip's target logs no tick either, and handed the log on at its
// term's end before any member posted to the relay: its host.move, posted with a proof of the winner's log, is the
// tenure after the skip's (Then). skip is the skip's target's log, with the skip's certificate; then is the log of
// next, the Then's target. early is an older tick of the founder's host the relay verified, and spare a standby no
// tenure took.
type quietChain struct {
	w, late, skip, then *world
	cert                *exitcert.Certificate
	early, last         *Proof
	earlyAt, at         *smt.Tree
	next, spare         standby
	spareKey            ed25519.PrivateKey
}

// newQuietChain leads the relay r to the quiet chain, the policy naming backup as the backup relay when it is given.
func newQuietChain(t *testing.T, r *Relay, winnerTicks bool, backup *Relay) *quietChain {
	t.Helper()
	w := newWorldOn(t, r.VKey(), 5, true)
	w.certified = true
	if backup != nil {
		w.policy["backup_relay"] = relayEntry(backup)
	}
	quiet, quietKey := w.addStandby("member-d")
	win, winKey := w.addStandby("member-c")
	skipped, skippedKey := w.addStandby("member-a")
	next, nextKey := w.addStandby("member-b")
	spare, spareKey := w.addStandby("member-e")
	q := &quietChain{w: w, next: next, spare: spare, spareKey: spareKey}
	alice, bob := w.keys["alice"], w.keys["bob"]
	q.early = w.tick(990, "bob")
	q.earlyAt = w.state()
	if err := w.say(r, "bob", bob, q.early); err != nil {
		t.Fatal(err)
	}
	q.last = w.tick(1000, "alice")
	q.at = w.state()
	if err := w.say(r, "alice", alice, q.last); err != nil {
		t.Fatal(err)
	}
	p := clone(q.last)
	p.Moving, p.Electorate = w.prove("moving"), w.prove(exitcert.SummaryKey)
	if err := w.announce(r, w.notice("host.failure", "alice", alice, quiet), p); err != nil {
		t.Fatalf("alice's exit to the quiet host: %v", err)
	}
	quietCert := w.certify(quiet, []string{"founder", "alice"}, nil)
	w.exitTo(quiet, quietKey)
	p = w.under(q.last, q.at, "alice")
	p.Exit = quietCert
	if err := w.say(r, "alice", alice, p); err != nil {
		t.Fatalf("the quiet host's log: %v", err)
	}
	w.moving, w.handoff = &win, map[string]any{"round": 1001, "from": w.hostKey()}
	if err := w.announce(r, w.frozenNotice("host.move", win.Name, winKey, w.tenure+1, win),
		w.withLeaves(w.under(q.last, q.at, "alice"))); err != nil {
		t.Fatalf("the winner's host.move: %v", err)
	}
	if err := w.announce(r, w.frozenNotice("host.failure", "alice", alice, w.tenure+2, skipped),
		w.withLeaves(w.under(q.last, q.at, "alice"))); err != nil {
		t.Fatalf("alice's skip: %v", err)
	}
	q.late = w.fork()
	q.late.exitTo(win, winKey)
	q.late.handoff = nil
	lp, np := q.late.under(q.last, q.at, "bob"), q.late.under(q.last, q.at, "alice")
	if winnerTicks {
		lp, np = q.late.tick(1010, "bob"), q.late.tick(1011, "alice")
	}
	if err := q.late.say(r, "bob", bob, lp); err != nil {
		t.Fatalf("the late winner's log: %v", err)
	}
	q.skip, q.cert = w.skipTo(skipped, skippedKey)
	q.skip.moving, q.skip.handoff = &next, map[string]any{"round": 1002, "from": q.skip.hostKey()}
	if err := q.skip.announce(r, q.skip.frozenNotice("host.move", next.Name, nextKey, q.skip.tenure+1, next),
		q.skip.withLeaves(np)); err != nil {
		t.Fatalf("the skip's target's host.move, posted with a proof of the winner's log: %v", err)
	}
	q.then = q.skip.fork()
	q.then.exitTo(next, nextKey)
	q.then.handoff = nil
	return q
}

// skipProof is a member's proof of the skip's log as a bridge on it sends it: against the newest tick of that log, the
// founder's host's last, with the skip's certificate and the checkpoint of the frozen log it began from.
func (q *quietChain) skipProof(author string) *Proof {
	p := q.skip.under(q.last, q.at, author)
	p.Exit, p.BaseNote = q.cert, q.w.checkpoint()
	return p
}

// onTheSkip fails a test unless the relay r follows the skip's tenure, holding the Then as its next decision.
func (q *quietChain) onTheSkip(t *testing.T, r *Relay, when string) {
	t.Helper()
	h := r.heldTrust(q.w.swarm)
	if h.Tenure != q.skip.tenure || h.Decided == nil || h.Decided.Tenure != q.then.tenure ||
		h.Decided.Target != q.next {
		t.Fatalf("%s the relay follows tenure %d, deciding %+v", when, h.Tenure, h.Decided)
	}
}

// TestRelayFollowsASkipPastALateWinnerAfterAQuietTenure has the relay follow a handoff's winner whose tenure began
// after a quiet one, with a skip of the winner and the tenure after it both decided, while no post proved the skip's
// log. A proof of the log after the skip's is refused: following it would pass over the skip's exit unchecked, its
// certificate and the base its log extends. A bridge that follows that log sends again its proof of the skip's log, as
// it does whenever the relay refuses the newer one, against the skip's newest tick: the founder's host's, from before
// the quiet tenure. The relay verified that tick as its newest, so it takes it whoever signed it, follows the skip's log
// by its certificate, and then the tenure after; a member's exit from there decides the next tenure. Before, the relay
// held a tick before a skip's base to the key of the host before the winner, which logged none, and refused every
// member's proof: the swarm stalled at the next exit.
func TestRelayFollowsASkipPastALateWinnerAfterAQuietTenure(t *testing.T) {
	for _, c := range []struct {
		name  string
		ticks bool
	}{{"a winner without a tick", false}, {"a winner that ticks", true}} {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t, func(*Relay) {}).open()
			q := newQuietChain(t, r, c.ticks, nil)
			alice, bob := q.w.keys["alice"], q.w.keys["bob"]
			if err := q.then.say(r, "alice", alice, q.then.under(q.last, q.at, "alice")); err == nil ||
				!strings.Contains(err.Error(), "the relay follows") {
				t.Fatalf("the log of the tenure after the skip's, before the relay followed the skip: %v", err)
			}
			if err := q.skip.say(r, "alice", alice, q.skipProof("alice")); err != nil {
				t.Fatalf("the skip's log against its newest tick, from before the quiet tenure: %v", err)
			}
			q.onTheSkip(t, r, "after the skip's log,")
			if err := q.then.say(r, "alice", alice, q.then.under(q.last, q.at, "alice")); err != nil {
				t.Fatalf("the log of the tenure after the skip's: %v", err)
			}
			following(t, r, q.then, q.late, 1400)
			q.then.propose(r, "host.failure", "bob", bob, 1500, q.spare)
			if h := r.heldTrust(q.w.swarm); h.Tenure != q.then.tenure || h.Decided == nil ||
				h.Decided.Tenure != q.then.tenure+1 {
				t.Fatalf("after bob's exit the relay follows tenure %d, deciding %+v", h.Tenure, h.Decided)
			}
		})
	}
}

// TestRelayFollowsASkipPastALateWinnerAfterAQuietTenureAcrossARestart is the same with the relay restarted from what it
// saved after it decided the tenure after the skip's, and again after each tenure it followed: it holds the same trust
// each time and moves on the same proofs.
func TestRelayFollowsASkipPastALateWinnerAfterAQuietTenureAcrossARestart(t *testing.T) {
	rg := newRig(t, func(*Relay) {})
	q := newQuietChain(t, rg.open(), false, nil)
	alice := q.w.keys["alice"]
	r := rg.open()
	h := r.heldTrust(q.w.swarm)
	if h.Tenure != q.late.tenure || h.Decided == nil || h.Decided.Tenure != q.skip.tenure || h.Then == nil ||
		h.Then.Tenure != q.then.tenure || h.Prior == nil || h.Prior.Newest == nil {
		t.Fatalf("restarted, the relay follows tenure %d, deciding %+v then %+v, prior %+v", h.Tenure, h.Decided,
			h.Then, h.Prior)
	}
	if err := q.then.say(r, "alice", alice, q.then.under(q.last, q.at, "alice")); err == nil ||
		!strings.Contains(err.Error(), "the relay follows") {
		t.Fatalf("the log of the tenure after the skip's, before the relay followed the skip: %v", err)
	}
	if err := q.skip.say(r, "alice", alice, q.skipProof("alice")); err != nil {
		t.Fatalf("the skip's log against its newest tick, after a restart: %v", err)
	}
	r = rg.open()
	q.onTheSkip(t, r, "restarted after the skip's log,")
	if err := q.then.say(r, "alice", alice, q.then.under(q.last, q.at, "alice")); err != nil {
		t.Fatalf("the log of the tenure after the skip's: %v", err)
	}
	r = rg.open()
	if h := r.heldTrust(q.w.swarm); h.Tenure != q.then.tenure || h.Host == nil || *h.Host != q.next {
		t.Fatalf("restarted, the relay follows tenure %d of %v", h.Tenure, h.Host)
	}
	following(t, r, q.then, q.late, 1400)
}

// TestBackupFollowsASkipPastALateWinnerAfterAQuietTenure is the same at a backup taken up from the follow note of the
// relay that decided the skip and the tenure after it, with the evidence of both in that relay's witnessed mailbox:
// the decisions taken over with the note move it as the relay's own moved the relay, on the same proofs.
func TestBackupFollowsASkipPastALateWinnerAfterAQuietTenure(t *testing.T) {
	r1, backup := newRig(t, func(*Relay) {}).open(), newRig(t, func(*Relay) {}).open()
	q := newQuietChain(t, r1, false, backup)
	alice := q.w.keys["alice"]
	witnessMailbox(t, q.w, r1)
	f, _, _ := r1.Follow(q.w.swarm)
	body, err := openFollow(f.Note, r1.VKey())
	if err != nil || body.Decided == nil || body.Then == nil || body.Prior == nil || f.Evidence == nil ||
		f.Next == nil {
		t.Fatalf("r1's note decides %+v then %+v, prior %+v, evidence %v and %v: %v", body.Decided, body.Then,
			body.Prior, f.Evidence != nil, f.Next != nil, err)
	}
	boot := f.Bootstrap()
	if err := q.then.boot(backup, q.then.msg("alice", alice, "on the log after the skip's"),
		q.then.under(q.last, q.at, "alice"), boot); err == nil || !strings.Contains(err.Error(), "the relay follows") {
		t.Fatalf("the log of the tenure after the skip's at the backup, with r1's note: %v", err)
	}
	if err := q.skip.boot(backup, q.skip.msg("alice", alice, "on the skip's log"), q.skipProof("alice"),
		boot); err != nil {
		t.Fatalf("the skip's log at the backup, with r1's note: %v", err)
	}
	q.onTheSkip(t, backup, "at the backup, after the skip's log,")
	if err := q.then.say(backup, "alice", alice, q.then.under(q.last, q.at, "alice")); err != nil {
		t.Fatalf("the log of the tenure after the skip's at the backup: %v", err)
	}
	if h := backup.heldTrust(q.w.swarm); h.Tenure != q.then.tenure || h.Host == nil || *h.Host != q.next {
		t.Fatalf("the backup follows tenure %d of %v", h.Tenure, h.Host)
	}
}

// TestRelayTakesOnlyTheChainsLogsPastALateWinnerAfterAQuietTenure has members post proofs off the decisions the relay
// holds in the quiet chain. The skip's log is refused without its certificate, and against a tick of the founder's
// host the relay verified but that isn't the newest it holds; the log of a tenure past the one after the skip's, which
// no notice the relay saw decided, is refused before the relay follows the skip and after; and so is a log of the
// tenure after the skip's under a checkpoint its target's key didn't sign.
func TestRelayTakesOnlyTheChainsLogsPastALateWinnerAfterAQuietTenure(t *testing.T) {
	r := newRig(t, func(*Relay) {}).open()
	q := newQuietChain(t, r, false, nil)
	alice, bob := q.w.keys["alice"], q.w.keys["bob"]
	p := q.skipProof("alice")
	p.Exit, p.BaseNote = nil, ""
	if err := q.skip.say(r, "alice", alice, p); !errors.Is(err, ErrNeedProof) ||
		!strings.Contains(err.Error(), "exit certificate") {
		t.Fatalf("the skip's log without its certificate: %v", err)
	}
	p = q.skip.under(q.early, q.earlyAt, "bob")
	p.Exit = q.cert
	if err := q.skip.say(r, "bob", bob, p); !errors.Is(err, ErrNeedProof) ||
		!strings.Contains(err.Error(), "isn't signed by the swarm's host key") {
		t.Fatalf("the skip's log against an older tick of the founder's host: %v", err)
	}
	past := q.then.fork()
	past.exitTo(q.spare, q.spareKey)
	if err := past.say(r, "alice", alice, past.under(q.last, q.at, "alice")); err == nil ||
		!strings.Contains(err.Error(), "the relay follows") {
		t.Fatalf("a log past the tenure after the skip's, before the relay followed the skip: %v", err)
	}
	if err := q.skip.say(r, "alice", alice, q.skipProof("alice")); err != nil {
		t.Fatalf("the skip's log against its newest tick: %v", err)
	}
	if err := past.say(r, "alice", alice, past.under(q.last, q.at, "alice")); err == nil ||
		!strings.Contains(err.Error(), "the relay follows") {
		t.Fatalf("a log past the tenure after the skip's, after the relay followed the skip: %v", err)
	}
	forged := q.skip.fork()
	forged.exitTo(q.next, q.spareKey)
	if err := forged.say(r, "alice", alice, forged.under(q.last, q.at, "alice")); !errors.Is(err, ErrNeedProof) ||
		!strings.Contains(err.Error(), "doesn't verify under the key of "+q.next.Name) {
		t.Fatalf("the log of the tenure after the skip's under a checkpoint another key signed: %v", err)
	}
	q.onTheSkip(t, r, "after the refused proofs,")
}
