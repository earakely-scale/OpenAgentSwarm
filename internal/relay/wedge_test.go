package relay

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// A swarm that began on rules 4 and moved onto rules 5 and a committee by vote is taken up by a relay its policy names
// later, from the follow note of the relay before, as a swarm that began on rules 5 is. A backup that holds nothing of
// it asks for the note (409) once a proof's policy names the committee, though the genesis says rules 4; a relay a swarm
// still on rules 4 named after its genesis answers a proof its genesis's host key doesn't check as before (401). Before,
// the backup answered 401 to every member, whose bridges send the note only on a 409, and the swarm froze for good once
// its relay was lost (a live upgrade's soak).
func TestRelayTakesUpASwarmThatMovedOntoRules5(t *testing.T) {
	r1, r2, backup := newRig(t, func(*Relay) {}).open(), newRig(t, func(*Relay) {}).open(),
		newRig(t, func(*Relay) {}).open()
	w := newWorldOn(t, r1.VKey(), 4, true)
	win, winKey := w.addStandby("member-b")
	w.addStandby("member-c")
	if err := w.say(r1, "alice", w.keys["alice"], w.tick(1000, "alice")); err != nil {
		t.Fatal(err)
	}
	post := func(r *Relay, p *Proof, b *Bootstrap) error {
		_, err := r.Submit(context.Background(), w.swarm, Submission{Message: w.msg("alice", w.keys["alice"],
			"after"), Genesis: &w.genesis, Proof: p, Bootstrap: b})
		return err
	}

	// On rules 4, a relay change applies at once: a relay named after a change of host refuses a proof it can't place.
	moved := w.fork()
	moved.policy["relay"] = relayEntry(r2)
	moved = moved.takeOver(win, winKey, "", nil)
	if err := post(r2, moved.tick(1001, "alice"), nil); !errors.Is(err, ErrNeedProof) ||
		errors.Is(err, ErrNeedBootstrap) {
		t.Fatalf("a rules-4 swarm's relay named after a change of host: %v", err)
	}

	// The swarm votes rules 5 and a committee with a backup relay; the next handoff's move is decided at r1.
	w.certified = true
	w.policy["committee"] = map[string]any{"epoch_rounds": 100, "handoff_rounds": 20}
	w.policy["backup_relay"] = relayEntry(backup)
	w.moving, w.handoff = &win, map[string]any{"round": 1002, "from": w.hostKey()}
	if err := w.say(r1, "alice", w.keys["alice"], w.tick(1002, "alice")); err != nil {
		t.Fatal(err)
	}
	if err := w.announce(r1, w.frozenNotice("host.move", win.Name, winKey, w.tenure+1, win),
		w.withLeaves(w.fork().tick(1003, "alice"))); err != nil {
		t.Fatalf("the winner's host.move: %v", err)
	}
	// From the vote on r1 stamps notices, as for a swarm born on rules 5, so a successor inherits its decision on the
	// evidence that it is the witnessed first notice of its tenure.
	witnessMailbox(t, w, r1)
	note, ok, err := r1.Follow(w.swarm)
	if err != nil || !ok {
		t.Fatalf("the rules-4 genesis's relay signs no follow note: %v", err)
	}
	c := w.takeOver(win, winKey, "", nil)
	if err := post(backup, c.tick(1010, "alice"), nil); !errors.Is(err, ErrNeedBootstrap) {
		t.Fatalf("the backup holding nothing of a swarm that moved onto rules 5: %v", err)
	}
	if err := post(backup, c.tick(1011, "alice"), note.Bootstrap()); err != nil {
		t.Fatalf("the backup from the lost relay's note: %v", err)
	}
	backup.mu.Lock()
	h := *backup.trusts[w.swarm]
	backup.mu.Unlock()
	if h.Tenure != 1 || h.Host == nil || *h.Host != win || !h.Replacing {
		t.Fatalf("the backup follows tenure %d of %v, replacing %v", h.Tenure, h.Host, h.Replacing)
	}
}

// The backup took the swarm up holding the lost relay's decision of the next tenure, the incoming member's move, and
// restarts before any proof of that member's log reaches it. The move's notice is in the lost relay's mailbox, not the
// backup's, and the restart keeps it all the same, as only a decision of the backup's own notice whose entry a crash
// kept out is dropped. A replacement posted after then decides nothing in its place, and the backup follows the log
// the move began, which carries no certificate. Before, the restart dropped the move, the replacement decided the tenure,
// and the backup refused that log for good (formal/relay's backup-wedge-prefix).
func TestBackupKeepsTheDecisionItTookOverAcrossARestart(t *testing.T) {
	r1, g := newRig(t, func(*Relay) {}).open(), newRig(t, func(*Relay) {})
	backup := g.open()
	w := newWorldOn(t, r1.VKey(), 5, true)
	w.certified = true
	win, winKey := w.addStandby("member-b")
	w.addStandby("member-c")
	w.policy["backup_relay"] = relayEntry(backup)
	if err := w.say(r1, "alice", w.keys["alice"], w.tick(1000, "alice")); err != nil {
		t.Fatal(err)
	}
	w.moving, w.handoff = &win, map[string]any{"round": 1001, "from": w.hostKey()}
	if err := w.say(r1, "alice", w.keys["alice"], w.tick(1001, "alice")); err != nil {
		t.Fatal(err)
	}
	move := w.frozenNotice("host.move", win.Name, winKey, w.tenure+1, win)
	if err := w.announce(r1, move, w.withLeaves(w.fork().tick(1002, "alice"))); err != nil {
		t.Fatalf("the winner's host.move: %v", err)
	}
	moveID, _, _ := proto.ID(move)
	witnessMailbox(t, w, r1) // as the members read it, under a checkpoint the witnesses cosigned
	note, _, _ := r1.Follow(w.swarm)
	boot := note.Bootstrap()
	boot.Evidence = mailboxEvidence(t, r1, w.swarm, moveID) // the bridges', of the move they acted on
	if _, err := backup.Submit(context.Background(), w.swarm, Submission{Message: w.msg("bob", w.keys["bob"],
		"is the relay down?"), Genesis: &w.genesis, Proof: w.fork().tick(1003, "bob"),
		Bootstrap: boot}); err != nil {
		t.Fatalf("the backup from the lost relay's note: %v", err)
	}
	held := func() trust {
		backup.mu.Lock()
		defer backup.mu.Unlock()
		t, err := backup.trustLocked(w.swarm)
		if err != nil || t == nil {
			panic(err)
		}
		return *t
	}
	backup = g.open()
	if d := held().Decided; d == nil || d.Notice != moveID {
		t.Fatalf("the backup's decision after a restart: %+v; want the move it took over", d)
	}
	if err := w.announce(backup, w.replacementNotice("alice", win, backup.VKey()),
		w.withLeaves(w.fork().tick(1004, "alice"))); err != nil {
		t.Fatalf("the replacement: %v", err)
	}
	if d := held().Decided; d == nil || d.Notice != moveID {
		t.Fatalf("the replacement decided in place of the move the swarm took: %+v", d)
	}
	c := w.takeOver(win, winKey, "", nil)
	if err := c.say(backup, "alice", w.keys["alice"], c.tick(1010, "alice")); err != nil {
		t.Fatalf("the log the move began: %v", err)
	}
	if h := held(); h.Tenure != 1 || h.Host == nil || *h.Host != win {
		t.Fatalf("the backup follows tenure %d of %v", h.Tenure, h.Host)
	}
}

// A decision of the backup's own notice whose entry a crash kept out of its mailbox is still dropped at a restart,
// though the backup took the swarm up from a note: here the replacement that decided in place of the lost relay's exit.
func TestBackupDropsItsOwnDecisionACrashKeptOut(t *testing.T) {
	x := newLostExit(t, nil)
	if err := x.replace(x.backup.VKey(), 1007); err != nil {
		t.Fatalf("the replacement: %v", err)
	}
	if d := x.held().Decided; d == nil || d.Relay != x.backup.VKey() {
		t.Fatalf("the backup's decision once the replacement came: %+v", d)
	}
	box := filepath.Join(x.rig.dir, "swarms", x.w.swarm+".jsonl")
	raw, err := os.ReadFile(box)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.SplitAfter(string(raw), "\n")
	if err := os.WriteFile(box, []byte(strings.Join(lines[:len(lines)-2], "")), 0o600); err != nil {
		t.Fatal(err)
	}
	x.backup = x.rig.open()
	x.backup.mu.Lock()
	h, err := x.backup.trustLocked(x.w.swarm)
	x.backup.mu.Unlock()
	if err != nil || h == nil || h.Decided != nil {
		t.Fatalf("a decision whose notice a crash kept out, after a restart: %+v %v", h, err)
	}
}

// A post's proof of the incoming member's log is checked against the lost relay's exit the backup took over, which
// gathered the quorum, and is kept after the replacement decided the tenure in its place. The proof showed the takeover
// by the quorum's certificate, and the backup follows it as it follows one carried after the replacement. Before, its
// verdict named a decision the backup no longer held and moved nothing, and the swarm could take the tenure after while
// the backup stayed before this one (formal/relay's backup-behind-prefix).
func TestBackupFollowsACertifiedTakeoverCheckedBeforeTheReplacement(t *testing.T) {
	x := newLostExit(t, nil)
	cert := x.early.certify(x.win, []string{"bob", "founder"}, nil)
	c := x.early.takeOver(x.win, x.winKey, "", nil)
	p := c.tick(1010, "alice")
	p.Exit, p.BaseNote = cert, x.earlyNote
	m := c.msg("alice", c.keys["alice"], "on win's log")
	meta, err := proto.Verify(m)
	if err != nil {
		t.Fatal(err)
	}
	view, cached, _, err := x.backup.trustView(x.w.swarm, &x.w.genesis, nil, meta.Key, nil)
	if err != nil {
		t.Fatal(err)
	}
	v, err := x.backup.check(view, cached, x.w.swarm, meta, "msg.post", p)
	if err != nil || v == nil || v.succeeds == nil || v.succeeds.Carried || !v.succeeds.same(view.Decided) {
		t.Fatalf("the proof of win's log against the exit the backup took over: %+v %v", v, err)
	}
	if err := x.replace(x.backup.VKey(), 1011); err != nil {
		t.Fatalf("the replacement: %v", err)
	}
	x.backup.mu.Lock()
	held := x.backup.trusts[x.w.swarm]
	held.keep(v, x.w.swarm, x.backup.VKey())
	h := *held
	x.backup.mu.Unlock()
	if h.Tenure != 1 || h.Host == nil || *h.Host != x.win || h.Base.Size != x.early.tree.Size() {
		t.Fatalf("the backup follows tenure %d of %v from entry %d", h.Tenure, h.Host, h.Base.Size)
	}
}
