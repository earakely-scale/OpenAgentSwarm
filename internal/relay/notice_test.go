package relay

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// witnessMailbox has the world's witness cosign the relay's mailbox of the world's swarm as it stands, as the swarm's
// witnesses do for a relay they reach: the relay keeps the checkpoint as its newest witnessed one.
func witnessMailbox(t *testing.T, w *world, r *Relay) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	b, err := r.box(w.swarm)
	if err != nil || b == nil {
		t.Fatalf("no mailbox to witness: %v", err)
	}
	n := b.tree.Size()
	root, _ := b.tree.Root(n)
	cp, err := r.signer.Checkpoint(MailboxOrigin(r.VKey(), w.swarm), n, root)
	if err != nil {
		t.Fatal(err)
	}
	if cp, err = w.witness.Cosign(cp); err != nil {
		t.Fatal(err)
	}
	l := r.mailLogLocked(w.swarm)
	l.witnessed, l.size = cp, n
}

// undecided fails a test unless err refuses a notice of a tenure the relay holds no decision of, which it doesn't
// decide: on a swarm born on rules 5 the relay doesn't keep it (notice.go).
func undecided(t *testing.T, err error, what string) {
	t.Helper()
	if !errors.Is(err, ErrForbidden) || !strings.Contains(err.Error(), "holds no decision") {
		t.Fatalf("%s, which decides nothing: %v", what, err)
	}
}

// mailboxEvidence is the evidence of the entry holding message id in the relay's mailbox of swarm, under its newest
// witnessed checkpoint, as a bridge that took that entry holds it.
func mailboxEvidence(t *testing.T, r *Relay, swarm, id string) *NoticeEvidence {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	b, err := r.box(swarm)
	i, ok := b.lookup(id)
	l := r.mailLogLocked(swarm)
	if err != nil || !ok || l.witnessed == nil {
		t.Fatalf("no witnessed entry %s in the relay's mailbox: %v", id, err)
	}
	e, err := evidenceOf(b, r.VKey(), i, l.witnessed, l.size)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// noteWorld is a committee swarm whose relay r1 is about to be lost, with backup named as its backup: the host's
// epoch.end froze the log for win, whose host.move is the first notice of tenure 1 in r1's mailbox, and bob's exit to
// next from the same frozen log the second; the witnesses cosigned both. honest is r1's follow note, which decides
// win's move, with its evidence.
type noteWorld struct {
	w              *world
	r1, backup     *Relay
	rig            *rig // the backup's, to open it again
	win, next      standby
	winKey         ed25519.PrivateKey
	moveID, exitID string
	honest         Follow
}

func newNoteWorld(t *testing.T) *noteWorld { return newNoteWorldOn(t, 5) }

// newNoteWorldOn is newNoteWorld on a genesis on rules: one on rules 4 runs the committee by a vote, which the relay
// learns from the first proof whose policy names it.
func newNoteWorldOn(t *testing.T, rules int) *noteWorld {
	t.Helper()
	x := &noteWorld{r1: newRig(t, func(*Relay) {}).open(), rig: newRig(t, func(*Relay) {})}
	x.backup = x.rig.open()
	w := newWorldOn(t, x.r1.VKey(), rules, true)
	w.certified = true
	if rules < 5 {
		w.policy["committee"] = map[string]any{"epoch_rounds": 100, "handoff_rounds": 20}
	}
	x.w = w
	x.win, x.winKey = w.addStandby("member-b")
	x.next, _ = w.addStandby("member-c")
	w.policy["backup_relay"] = relayEntry(x.backup)
	if err := w.say(x.r1, "alice", w.keys["alice"], w.tick(1000, "alice")); err != nil {
		t.Fatal(err)
	}
	w.moving, w.handoff = &x.win, map[string]any{"round": 1001, "from": w.hostKey()}
	if err := w.say(x.r1, "alice", w.keys["alice"], w.tick(1001, "alice")); err != nil {
		t.Fatal(err)
	}
	move := w.frozenNotice("host.move", x.win.Name, x.winKey, w.tenure+1, x.win)
	if err := w.announce(x.r1, move, w.withLeaves(w.fork().tick(1002, "alice"))); err != nil {
		t.Fatalf("win's host.move: %v", err)
	}
	exit := w.frozenNotice("host.failure", "bob", w.keys["bob"], w.tenure+1, x.next)
	if err := w.announce(x.r1, exit, w.withLeaves(w.fork().tick(1003, "bob"))); err != nil {
		t.Fatalf("bob's exit after the move: %v", err)
	}
	x.moveID, _, _ = proto.ID(move)
	x.exitID, _, _ = proto.ID(exit)
	witnessMailbox(t, w, x.r1)
	var ok bool
	var err error
	if x.honest, ok, err = x.r1.Follow(w.swarm); err != nil || !ok {
		t.Fatalf("r1's follow note: %v", err)
	}
	return x
}

// lie is r1's note with its decision of tenure 1 changed by edit, signed by r1, as a relay that lies signs it.
func (x *noteWorld) lie(t *testing.T, edit func(d *decision)) string {
	t.Helper()
	body, err := openFollow(x.honest.Note, x.r1.VKey())
	if err != nil {
		t.Fatal(err)
	}
	d := *body.Decided
	edit(&d)
	body.Decided = &d
	canonical, _ := proto.Canonical(body)
	signed, err := x.r1.signer.SignNote(FollowHeader + "\n" + string(canonical) + "\n")
	if err != nil {
		t.Fatal(err)
	}
	return string(signed)
}

// takeUp has the backup take the swarm up from a bootstrap, on alice's post as the members post once r1 is lost.
func (x *noteWorld) takeUp(t *testing.T, b *Bootstrap) trust {
	t.Helper()
	w := x.w
	if _, err := x.backup.Submit(context.Background(), w.swarm, Submission{Message: w.msg("alice", w.keys["alice"],
		"r1 is lost"), Genesis: &w.genesis, Proof: w.fork().tick(1004, "alice"), Bootstrap: b}); err != nil {
		t.Fatalf("alice's post at the backup: %v", err)
	}
	x.backup.mu.Lock()
	defer x.backup.mu.Unlock()
	return *x.backup.trusts[w.swarm]
}

// winsLog says whether the backup takes a proof of win's log, which win took the frozen log over by its move.
func (x *noteWorld) winsLog() error {
	c := x.w.takeOver(x.win, x.winKey, "", nil)
	return c.say(x.backup, "alice", x.w.keys["alice"], c.tick(1010, "alice"))
}

// A notice's receipt names its place among the notices of its tenure on a swarm born on rules 5, and a reader takes
// an entry only when it does so rightly: a receipt that names the second notice the first, or that names none once
// receipts began to, is refused. A rules-4 swarm's receipts keep their five lines.
func TestRelayStampsNoticeOrdinals(t *testing.T) {
	x := newNoteWorld(t)
	entries, _ := x.r1.Entries(x.w.swarm, 0, 100)
	var stamps []string
	for _, e := range entries {
		rec, err := OpenReceipt(e.Receipt, x.r1.VKey())
		if err != nil {
			t.Fatal(err)
		}
		if rec.Notice != nil {
			stamps = append(stamps, fmt.Sprintf("%s %d %d", rec.ID, rec.Notice.Tenure, rec.Notice.K))
		}
	}
	if want := []string{x.moveID + " 1 0", x.exitID + " 1 1"}; strings.Join(stamps, ",") != strings.Join(want, ",") {
		t.Fatalf("the notices' ordinals: %v, want %v", stamps, want)
	}
	if err := NewWitnessed(x.w.swarm, x.r1.VKey()).TakeUnchecked(entries); err != nil {
		t.Fatalf("a reader of the mailbox as it is: %v", err)
	}
	// restamp is the mailbox with the receipts of the entries named signed again with the ordinals given.
	restamp := func(stamps map[int]*Ordinal) []Entry {
		out := append([]Entry(nil), entries...)
		for i, o := range stamps {
			rec, _ := OpenReceipt(out[i].Receipt, x.r1.VKey())
			rec.Notice = o
			signed, _ := x.r1.signer.SignNote(rec.text())
			out[i].Receipt = string(signed)
		}
		return out
	}
	last := len(entries) - 1
	for name, bad := range map[string][]Entry{
		"the second notice is named the first":         restamp(map[int]*Ordinal{last: {Tenure: 1}}),
		"a notice is named one of another tenure":      restamp(map[int]*Ordinal{last: {Tenure: 2, K: 1}}),
		"a notice is named none once one was":          restamp(map[int]*Ordinal{last: nil}),
		"a message that is no notice is named one":     restamp(map[int]*Ordinal{0: {Tenure: 1}}),
		"the first is named none and the second first": restamp(map[int]*Ordinal{last - 1: nil, last: {Tenure: 1}}),
	} {
		if err := NewWitnessed(x.w.swarm, x.r1.VKey()).TakeUnchecked(bad); err == nil {
			t.Errorf("a reader took a mailbox where %s", name)
		}
	}

	r := newRig(t, func(*Relay) {}).open()
	w := newWorld(t, r.VKey())
	sb, key := w.addStandby("member-b")
	w.moving = &sb
	if err := w.say(r, "alice", w.keys["alice"], w.tick(1000, "alice")); err != nil {
		t.Fatal(err)
	}
	if err := w.announce(r, w.frozenNotice("host.move", sb.Name, key, w.tenure+1, sb),
		w.withLeaves(w.fork().tick(1001, "alice"))); err != nil {
		t.Fatalf("a rules-4 swarm's move: %v", err)
	}
	entries, _ = r.Entries(w.swarm, 0, 100)
	for _, e := range entries {
		if text, _, _ := strings.Cut(e.Receipt, "\n\n"); strings.Count(text, "\n") != 4 {
			t.Fatalf("a rules-4 swarm's receipt:\n%s", e.Receipt)
		}
	}
}

// On a swarm born on rules 5, a relay keeps a notice of a tenure it holds no decision of only when it decides it, so
// that its decision is the first notice of its tenure in its mailbox: bob's exit to a member the policy doesn't name,
// ahead of win's move, is refused, and win's move is the first notice.
func TestRelayRefusesANoticeThatDecidesNothing(t *testing.T) {
	r := newRig(t, func(*Relay) {}).open()
	w, win, winKey := relayedWorld(t, r)
	stranger, _ := w.fork().addStandby("member-d")
	w.moving, w.handoff = &win, map[string]any{"round": 1001, "from": w.hostKey()}
	if err := w.say(r, "alice", w.keys["alice"], w.tick(1001, "alice")); err != nil {
		t.Fatal(err)
	}
	err := w.announce(r, w.frozenNotice("host.failure", "bob", w.keys["bob"], w.tenure+1, stranger),
		w.withLeaves(w.fork().tick(1002, "bob")))
	if !errors.Is(err, ErrForbidden) || !strings.Contains(err.Error(), "holds no decision") {
		t.Fatalf("an exit of the next tenure that the relay doesn't decide: %v", err)
	}
	move := w.frozenNotice("host.move", win.Name, winKey, w.tenure+1, win)
	if err := w.announce(r, move, w.withLeaves(w.fork().tick(1003, "alice"))); err != nil {
		t.Fatalf("win's host.move: %v", err)
	}
	id, _, _ := proto.ID(move)
	entries, _ := r.Entries(w.swarm, 0, 100)
	rec, _ := OpenReceipt(entries[len(entries)-1].Receipt, r.VKey())
	if rec.ID != id || rec.Notice == nil || rec.Notice.Tenure != 1 || rec.Notice.K != 0 {
		t.Fatalf("win's move is entry %d, %+v", rec.Index, rec.Notice)
	}
}

// The backup inherits an honest note's decision on the evidence that it is the first notice of its tenure in the lost
// relay's witnessed mailbox: it follows win's log, which win took over by its move without signatures, and passes the
// decision on with its evidence. Without the evidence it inherits nothing, and asks for a fresher note.
func TestRelayInheritsAWitnessedDecision(t *testing.T) {
	x := newNoteWorld(t)
	body, _ := openFollow(x.honest.Note, x.r1.VKey())
	if d := body.Decided; !body.Firsts || d == nil || d.Notice != x.moveID || d.By != x.r1.VKey() ||
		d.Witnessed == nil || x.honest.Evidence == nil || x.honest.Evidence.Index != d.Witnessed.Index {
		t.Fatalf("r1's note decides %+v, with evidence %v", d, x.honest.Evidence != nil)
	}
	h := x.takeUp(t, x.honest.Bootstrap())
	if d := h.Decided; d == nil || d.Notice != x.moveID || !d.Handoff || h.Evidence == nil || !h.Replacing {
		t.Fatalf("the backup took the swarm up deciding %+v", d)
	}
	f, _, _ := x.backup.Follow(x.w.swarm)
	if b, _ := openFollow(f.Note, x.backup.VKey()); b.Decided == nil || b.Decided.By != x.r1.VKey() ||
		b.Decided.Witnessed == nil || f.Evidence == nil || f.Evidence.Relay != x.r1.VKey() {
		t.Fatalf("the backup's note passes on %+v, with evidence %v", b.Decided, f.Evidence != nil)
	}
	if err := x.winsLog(); err != nil {
		t.Fatalf("win's log at the backup: %v", err)
	}

	bare := newNoteWorld(t)
	boot := bare.honest.Bootstrap()
	boot.Evidence = nil
	if h := bare.takeUp(t, boot); h.Decided != nil {
		t.Fatalf("the backup inherited a decision without evidence: %+v", h.Decided)
	}
	if err := bare.winsLog(); !errors.Is(err, ErrNeedBootstrap) {
		t.Fatalf("win's log at a backup that inherited nothing: %v", err)
	}
	// The bridge sends the note again with its evidence, and the backup takes the decision up from it.
	c := bare.w.takeOver(bare.win, bare.winKey, "", nil)
	if _, err := bare.backup.Submit(context.Background(), bare.w.swarm, Submission{Message: bare.w.msg("alice",
		bare.w.keys["alice"], "again"), Genesis: &bare.w.genesis, Proof: c.tick(1011, "alice"),
		Bootstrap: bare.honest.Bootstrap()}); err != nil {
		t.Fatalf("win's log with the note and its evidence: %v", err)
	}
}

// A note that claims its decision is the first notice of its tenure in its relay's witnessed mailbox, while the
// evidence shows another, lies: the backup refuses the decision, keeps a portable proof of the lie, and inherits the
// witnessed first notice in its place, win's move, so it follows win's log. A note naming a decision the witnesses
// never saw, claiming no place, is refused too, without a proof. Before, the backup inherited either decision, refused
// every proof of win's log, and the swarm froze at the next handoff. The same holds on a swarm born on rules 4 and
// voted onto a committee: its relay stamps ordinals from the first proof that names the committee.
func TestRelayRefusesALyingNote(t *testing.T) {
	for _, c := range []struct {
		name  string
		edit  func(x *noteWorld) func(d *decision)
		proof bool
	}{
		{"bob's exit claimed as the first notice", func(x *noteWorld) func(d *decision) {
			return func(d *decision) {
				d.Notice, d.Target, d.Handoff, d.Certify = x.exitID, x.next, false, true
				d.Witnessed.Index++
			}
		}, true},
		{"bob's exit claimed at win's move's place", func(x *noteWorld) func(d *decision) {
			return func(d *decision) { d.Notice, d.Target, d.Handoff, d.Certify = x.exitID, x.next, false, true }
		}, true},
		{"win's move to another target", func(x *noteWorld) func(d *decision) {
			return func(d *decision) { d.Target = x.next }
		}, true},
		{"a decision the witnesses never saw", func(x *noteWorld) func(d *decision) {
			return func(d *decision) { d.Notice, d.Target, d.Witnessed = "sha256:made-up", x.next, nil }
		}, false},
	} {
		for _, rules := range []int{5, 4} {
			t.Run(fmt.Sprintf("%s, rules %d", c.name, rules), func(t *testing.T) {
				x := newNoteWorldOn(t, rules)
				boot := &Bootstrap{Notes: []string{x.lie(t, c.edit(x))}, Evidence: x.honest.Evidence}
				h := x.takeUp(t, boot)
				if d := h.Decided; d == nil || d.Notice != x.moveID || d.Target != x.win || !d.Handoff || d.Certify {
					t.Fatalf("the backup took the swarm up deciding %+v; want win's move in place of the lie", d)
				}
				raw, err := os.ReadFile(filepath.Join(x.backup.dir, "swarms", x.w.swarm+".note-fork.json"))
				if !c.proof {
					if err == nil {
						t.Fatalf("a proof of a lie from a note that claims nothing: %s", raw)
					}
				} else {
					var f Fork
					if err != nil || json.Unmarshal(raw, &f) != nil || f.Kind() != "note" || f.Relay != x.r1.VKey() {
						t.Fatalf("the backup's proof of the lie: %v %s", err, raw)
					}
					if err := f.Check(); err != nil {
						t.Fatalf("the proof of the lie doesn't check: %v", err)
					}
					honest := f
					honest.Note = x.honest.Note
					if honest.Check() == nil {
						t.Fatal("the honest note checks as a lie")
					}
					forged := f
					forged.Relay = x.backup.VKey()
					if forged.Check() == nil {
						t.Fatal("the proof checks under another relay's key")
					}
				}
				if err := x.winsLog(); err != nil {
					t.Fatalf("win's log at the backup: %v", err)
				}
			})
		}
	}
}

// The witnessed first notice the backup inherited in place of a lying note's decision is the lost relay's, as an
// inherited decision is, and a restart keeps it: else the backup, holding no decision of the tenure the swarm took
// by the move, would refuse every proof of that log for good, the restart wedge back on this path.
func TestRelayKeepsTheFirstNoticeItInheritedAcrossARestart(t *testing.T) {
	x := newNoteWorld(t)
	lie := x.lie(t, func(d *decision) { d.Notice, d.Target, d.Witnessed = "sha256:made-up", x.next, nil })
	if h := x.takeUp(t, &Bootstrap{Notes: []string{lie}, Evidence: x.honest.Evidence}); h.Decided == nil ||
		h.Decided.Notice != x.moveID {
		t.Fatalf("the backup took the swarm up deciding %+v; want win's move in place of the lie", h.Decided)
	}
	x.backup = x.rig.open()
	x.backup.mu.Lock()
	h, err := x.backup.trustLocked(x.w.swarm)
	x.backup.mu.Unlock()
	if err != nil || h == nil || h.Decided == nil || h.Decided.Notice != x.moveID {
		t.Fatalf("the backup's decision after a restart: %+v (%v); want win's move", h, err)
	}
	if err := x.winsLog(); err != nil {
		t.Fatalf("win's log at the restarted backup: %v", err)
	}
}

// A note of a relay from before ordinals (no firsts, its decision naming no relay) is read as before: its decision is
// inherited on its word, with no evidence.
func TestRelayReadsAnOldNoteAsBefore(t *testing.T) {
	x := newNoteWorld(t)
	body, _ := openFollow(x.honest.Note, x.r1.VKey())
	body.Firsts, body.Decided.By, body.Decided.Witnessed = false, "", nil
	canonical, _ := proto.Canonical(body)
	old, _ := x.r1.signer.SignNote(FollowHeader + "\n" + string(canonical) + "\n")
	if h := x.takeUp(t, &Bootstrap{Notes: []string{string(old)}}); h.Decided == nil || h.Decided.Notice != x.moveID {
		t.Fatalf("the backup took an old note's decision up as %+v", h.Decided)
	}
	if err := x.winsLog(); err != nil {
		t.Fatalf("win's log at the backup: %v", err)
	}
}

// A backup that became the swarm's relay by the replacement, and follows the tenures after on members' proofs against
// the last tick from before the replacement (tenures that log no tick of their own), took itself for the replacement
// again at the next handoff it ordered, since that tick's policy names it only the backup, and refused the handoff
// after: a notice that names no relay, which a replacement doesn't decide, of a tenure it holds no decision of. The
// policy at the handoff's base, which the move's post proves, names it the relay; without that proof, a newer tick
// whose policy names it the relay ends it.
func TestRelayThatBecameTheRelayOrdersPastAStaleTick(t *testing.T) {
	for _, proved := range []bool{false, true} {
		x := newLostExit(t, nil)
		w := x.w
		last := w.tick(1006, "alice") // the last tick before the replacement's base
		at := w.state()
		if err := w.say(x.backup, "alice", w.keys["alice"], last); err != nil {
			t.Fatal(err)
		}
		if err := x.replace(x.backup.VKey(), 1007); err != nil {
			t.Fatalf("the replacement: %v", err)
		}
		good := w.certify(x.win, []string{"founder", "alice"}, nil)
		good.Statement.Relay = x.backup.VKey()
		resign(t, w, good, []string{"founder", "alice"})
		c := w.takeOver(x.win, x.winKey, x.backup.VKey(), map[string]any{"relay": relayEntry(x.backup),
			"backup_relay": nil})
		p := c.under(last, at, "alice")
		p.Exit, p.BaseNote = good, w.checkpoint()
		if err := c.say(x.backup, "alice", w.keys["alice"], p); err != nil {
			t.Fatalf("win's log on the last tick before it, with the replacement's certificate: %v", err)
		}
		if h := x.held(); h.Tenure != 1 || h.Replacing {
			t.Fatalf("the backup follows tenure %d, replacing %v", h.Tenure, h.Replacing)
		}
		// Win's tenure logs no tick, and hands on to next.
		c.moving, c.handoff = &x.next, map[string]any{"round": 1010, "from": c.hostKey()}
		move := c.withLeaves(c.under(last, at, "alice"))
		if proved {
			move.BasePolicy = c.prove("policy")
		}
		if err := c.announce(x.backup, c.frozenNotice("host.move", x.next.Name, x.nextKey, c.tenure+1, x.next),
			move); err != nil {
			t.Fatalf("next's host.move: %v", err)
		}
		d := c.takeOver(x.next, x.nextKey, "", nil)
		if err := d.say(x.backup, "alice", w.keys["alice"], d.under(last, at, "alice")); err != nil {
			t.Fatalf("next's log on the last tick before the replacement: %v", err)
		}
		if h := x.held(); h.Tenure != 2 || h.Replacing == proved {
			t.Fatalf("the backup follows tenure %d, replacing %v (the move's post proved the policy at its base: %v)",
				h.Tenure, h.Replacing, proved)
		}
		if err := d.say(x.backup, "bob", w.keys["bob"], d.tick(1020, "bob")); err != nil {
			t.Fatalf("a tick of next's tenure: %v", err)
		}
		if h := x.held(); h.Replacing {
			t.Fatal("the backup takes itself for the replacement past a tick whose policy names it the relay")
		}
		d.moving, d.handoff = &x.win, map[string]any{"round": 1021, "from": d.hostKey()}
		if err := d.announce(x.backup, d.frozenNotice("host.move", x.win.Name, x.winKey, d.tenure+1, x.win),
			d.withLeaves(d.tick(1022, "alice"))); err != nil {
			t.Fatalf("the next handoff's host.move: %v", err)
		}
		if dd := x.held().Decided; dd == nil || dd.Tenure != 3 || dd.Target != x.win {
			t.Fatalf("the backup's decision of the next handoff: %+v", dd)
		}
	}
}
