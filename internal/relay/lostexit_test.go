package relay

import (
	"context"
	"crypto/ed25519"
	"errors"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
)

// lostExit is a committee swarm as the backup relay meets it once the relay is lost, when the lost relay's first notice
// of the next tenure was a member's exit that never gathered the quorum: bob's exit to win from an early base, which
// only bob signed. The swarm went on, its term ended and the log froze for win, the member the exit named; the relay
// was lost by then. The backup took the swarm up from the lost relay's last follow note, which carries bob's exit, on
// bob's signature of it carried there.
type lostExit struct {
	w, early        *world // the frozen log; the log at the exit's base
	earlyNote       string // the host's checkpoint of the exit's base, the exit's base note
	backup          *Relay
	rig             *rig // the backup's, to open it again
	win, next       standby
	winKey, nextKey ed25519.PrivateKey
	other           standby // a third committee member, besides win and next
	otherKey        ed25519.PrivateKey
}

// newLostExit makes the swarm and its backup relay, on g if not nil.
func newLostExit(t *testing.T, g *rig) *lostExit {
	t.Helper()
	r1 := newRig(t, func(*Relay) {}).open()
	if g == nil {
		g = newRig(t, func(*Relay) {})
	}
	backup := g.open()
	w := newWorldOn(t, r1.VKey(), 5, true)
	w.certified = true
	win, winKey := w.addStandby("member-b")
	next, nextKey := w.addStandby("member-c")
	other, otherKey := w.addStandby("member-d")
	w.policy["backup_relay"] = relayEntry(backup)
	if err := w.say(r1, "alice", w.keys["alice"], w.tick(1000, "alice")); err != nil {
		t.Fatal(err)
	}
	w.propose(r1, "host.failure", "bob", w.keys["bob"], 1001, win)
	early, earlyNote := w.fork(), w.checkpoint()
	for round := uint64(1002); round < 1005; round++ {
		if err := w.say(r1, "alice", w.keys["alice"], w.tick(round, "alice")); err != nil {
			t.Fatalf("the host's log while bob's exit waits for signatures: %v", err)
		}
	}
	w.moving, w.handoff = &win, map[string]any{"round": 1005, "from": w.hostKey()}
	if err := w.say(r1, "alice", w.keys["alice"], w.tick(1005, "alice")); err != nil {
		t.Fatal(err)
	}
	witnessMailbox(t, w, r1)         // as the members read it, under a checkpoint the witnesses cosigned
	note, _, _ := r1.Follow(w.swarm) // what every bridge holds once r1 is gone
	if body, _ := openFollow(note.Note, r1.VKey()); body.Decided == nil || body.Decided.Base.Size != early.tree.Size() ||
		body.Decided.Target != win {
		t.Fatalf("the lost relay's note doesn't carry bob's exit: %+v", body.Decided)
	}
	sign, err := exitcert.Sign(early.certify(win, nil, nil).Statement, "bob", w.keys["bob"])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := backup.Submit(context.Background(), w.swarm, Submission{Message: sign, Genesis: &w.genesis,
		Proof: w.fork().tick(1006, "bob"), Bootstrap: note.Bootstrap()}); err != nil {
		t.Fatalf("bob's signature carried to the backup: %v", err)
	}
	return &lostExit{w: w, early: early, earlyNote: earlyNote, backup: backup, rig: g, win: win, next: next,
		winKey: winKey, nextKey: nextKey, other: other, otherKey: otherKey}
}

func (x *lostExit) held() trust {
	x.backup.mu.Lock()
	defer x.backup.mu.Unlock()
	return *x.backup.trusts[x.w.swarm]
}

// replace posts the members' replacement at the backup, from the frozen log to win, naming relay.
func (x *lostExit) replace(relay string, round uint64) error {
	return x.w.announce(x.backup, x.w.replacementNotice("alice", x.win, relay),
		x.w.withLeaves(x.w.fork().tick(round, "alice")))
}

// The backup relay holds the lost relay's decision of the next tenure, bob's exit to win from an early base, which
// never gathered the quorum, and the members sign the replacement that takes the frozen log to win instead. The first
// replacement that names the backup decides the tenure in place of bob's exit, as it does for the members; a
// replacement naming the lost relay, or win's own move, doesn't. The backup then follows win's log from the frozen
// base with the replacement's certificate, refusing it without one or with bob's, and orders the next handoff. Before,
// it kept bob's exit, whose target and tenure make the same log origin as the replacement's, and refused every proof
// of win's log for not extending bob's base: the swarm froze for good at win's term's end.
func TestRelayDecidesTheReplacementInPlaceOfTheLostRelaysExit(t *testing.T) {
	x := newLostExit(t, nil)
	w, alice := x.w, x.w.keys["alice"]
	if h := x.held(); !h.Replacing || h.Decided == nil || h.Decided.Base.Size != x.early.tree.Size() {
		t.Fatalf("the backup took the swarm up with %+v, replacing %v; want bob's exit", h.Decided, h.Replacing)
	}
	undecided(t, x.replace(w.policy["relay"].(map[string]string)["vkey"], 1007),
		"a replacement naming the lost relay, while the backup holds its exit")
	undecided(t, w.announce(x.backup, w.frozenNotice("host.move", x.win.Name, x.winKey, w.tenure+1, x.win),
		w.withLeaves(w.fork().tick(1008, "alice"))), "win's host.move at the backup, while it holds the lost relay's exit")
	if d := x.held().Decided; d == nil || d.Base.Size != x.early.tree.Size() {
		t.Fatalf("a notice that doesn't name the backup decided the tenure in place of bob's exit: %+v", d)
	}
	if err := x.replace(x.backup.VKey(), 1009); err != nil {
		t.Fatalf("the replacement: %v", err)
	}
	for _, restarted := range []bool{false, true} {
		if restarted {
			x.backup = x.rig.open() // the decision is the backup's own notice, kept across a restart
			if err := w.say(x.backup, "bob", w.keys["bob"], w.fork().tick(1010, "bob")); err != nil {
				t.Fatalf("bob's post after the backup restarted: %v", err)
			}
		}
		h := x.held()
		if d := h.Decided; d == nil || d.Relay != x.backup.VKey() || d.Base.Size != w.tree.Size() || !d.Certify ||
			!d.Handoff || d.Target != x.win || h.Then != nil {
			t.Fatalf("the backup's decision of tenure 1 once the replacement came (restarted %v): %+v, then %+v",
				restarted, d, h.Then)
		}
	}

	good := w.certify(x.win, []string{"founder", "alice"}, nil)
	good.Statement.Relay = x.backup.VKey()
	resign(t, w, good, []string{"founder", "alice"})
	c := w.takeOver(x.win, x.winKey, x.backup.VKey(), map[string]any{"relay": relayEntry(x.backup),
		"backup_relay": nil})
	try := func(round uint64, cert *exitcert.Certificate) error {
		p := c.tick(round, "alice")
		p.Exit, p.BaseNote = cert, w.checkpoint()
		return c.say(x.backup, "alice", alice, p)
	}
	if err := try(1011, nil); !errors.Is(err, ErrNeedProof) {
		t.Fatalf("win's log without the replacement's certificate: %v", err)
	}
	if err := try(1012, x.early.certify(x.win, []string{"bob"}, nil)); !errors.Is(err, ErrNeedProof) {
		t.Fatalf("win's log with bob's exit's certificate, which only bob signed: %v", err)
	}
	if err := try(1013, good); err != nil {
		t.Fatalf("win's log with the replacement's certificate: %v", err)
	}
	h := x.held()
	if h.Tenure != 1 || h.Host == nil || *h.Host != x.win || h.Base.Size != w.tree.Size() || h.Replacing ||
		h.Decided != nil {
		t.Fatalf("the backup follows tenure %d of %v from entry %d, replacing %v, deciding %+v", h.Tenure, h.Host,
			h.Base.Size, h.Replacing, h.Decided)
	}
	if err := c.say(x.backup, "bob", w.keys["bob"], c.tick(1014, "bob")); err != nil {
		t.Fatalf("bob at the backup, now the swarm's relay: %v", err)
	}
	c.moving, c.handoff = &x.next, map[string]any{"round": 1020, "from": c.hostKey()}
	if err := c.say(x.backup, "alice", alice, c.tick(1020, "alice")); err != nil {
		t.Fatal(err)
	}
	if err := c.announce(x.backup, c.frozenNotice("host.move", x.next.Name, x.nextKey, c.tenure+1, x.next),
		c.withLeaves(c.fork().tick(1021, "alice"))); err != nil {
		t.Fatalf("the next handoff's host.move: %v", err)
	}
	if d := x.held().Decided; d == nil || d.Tenure != 2 || d.Target != x.next || d.Base.Size != c.tree.Size() {
		t.Fatalf("the backup's decision of the next handoff: %+v", d)
	}
}

// Should bob's exit gather the quorum after all, from signatures carried to the backup once it decided the
// replacement, its target takes the swarm over from bob's base, and the backup follows that log by the exit's
// certificate, checked against the state root of the base's checkpoint, though it decided the replacement of the
// same tenure to the same member. Without the base's checkpoint, or with a certificate short of the quorum, it doesn't.
func TestRelayFollowsTheLostRelaysExitThatGatheredTheQuorum(t *testing.T) {
	x := newLostExit(t, nil)
	alice := x.w.keys["alice"]
	if err := x.replace(x.backup.VKey(), 1007); err != nil {
		t.Fatalf("the replacement: %v", err)
	}
	if d := x.held().Decided; d == nil || d.Relay != x.backup.VKey() {
		t.Fatalf("the backup's decision once the replacement came: %+v", d)
	}
	cert, short := x.early.certify(x.win, []string{"bob", "founder"}, nil), x.early.certify(x.win, []string{"bob"}, nil)
	c := x.early.takeOver(x.win, x.winKey, "", nil)
	try := func(round uint64, cert *exitcert.Certificate, baseNote string) error {
		p := c.tick(round, "alice")
		p.Exit, p.BaseNote = cert, baseNote
		return c.say(x.backup, "alice", alice, p)
	}
	if err := try(1010, short, x.earlyNote); !errors.Is(err, ErrNeedProof) {
		t.Fatalf("win's log from bob's base with bob's signature alone: %v", err)
	}
	if err := try(1011, cert, ""); !errors.Is(err, ErrNeedProof) {
		t.Fatalf("win's log from bob's base without the base's checkpoint: %v", err)
	}
	if err := try(1012, cert, x.earlyNote); err != nil {
		t.Fatalf("win's log from bob's base with the exit's certificate: %v", err)
	}
	h := x.held()
	if h.Tenure != 1 || h.Host == nil || *h.Host != x.win || h.Base.Size != x.early.tree.Size() || !h.Replacing {
		t.Fatalf("the backup follows tenure %d of %v from entry %d, replacing %v", h.Tenure, h.Host, h.Base.Size,
			h.Replacing)
	}
	if err := c.say(x.backup, "bob", x.w.keys["bob"], c.tick(1013, "bob")); err != nil {
		t.Fatalf("bob on win's log: %v", err)
	}
	if err := x.w.say(x.backup, "founder", x.w.keys["founder"], x.w.fork().tick(1014, "founder")); err == nil ||
		!strings.Contains(err.Error(), "the relay follows") {
		t.Fatalf("a proof of the frozen log the swarm left: %v", err)
	}
}
