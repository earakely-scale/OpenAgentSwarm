package relay

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/drand"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// The relay red team's open items, closed (docs/rules-5/red-team-relay.md): a note at a far tenure that takes a
// waiting relay up, a note's skip, and a swarm voted onto a committee from rules 4.

// The relay r1, lost to the members but faulty, signs a follow note at tenure 1000 of a log its own key hosts, naming
// the backup, and takes the backup up from it while the backup only waits: no member's proof is of that log. The
// members find r1 lost and post the replacement: the backup, holding only a note, asks for the note the members hold
// (409) though their proof is of a tenure before the one it follows, and takes the swarm up from it, deciding the
// replacement. r1 does it again, past that decision, now at tenure 2000; the backup comes back the same way, holding its
// own replacement again, and follows win's log by the replacement's certificate, across a restart. Once the swarm's
// relay, r1's next lie doesn't take it. Before, the backup answered every member 401 from the first lie on, and the swarm
// froze for good.
func TestAWaitingBackupComesBackFromAFarLie(t *testing.T) {
	r1, g := newRig(t, func(*Relay) {}).open(), newRig(t, func(*Relay) {})
	backup := g.open()
	w, win, winKey := relayedWorld(t, r1)
	w.policy["backup_relay"] = relayEntry(backup)
	if err := w.say(r1, "alice", w.keys["alice"], w.tick(1001, "alice")); err != nil {
		t.Fatal(err)
	}
	note, _, _ := r1.Follow(w.swarm) // every bridge's; r1 is lost to the members from here on
	relays := map[string]any{"relay": w.policy["relay"], "backup_relay": relayEntry(backup)}
	lie := func(tenure int) {
		t.Helper()
		boot, p := lyingNote(t, r1, w, tenure, relays)
		if err := w.boot(backup, w.msg("bob", w.keys["bob"], fmt.Sprint("lie ", tenure)), p, boot); err != nil {
			t.Fatalf("r1's note at tenure %d: %v", tenure, err)
		}
		if h := backup.heldTrust(w.swarm); h.Tenure != tenure {
			t.Fatalf("the backup follows tenure %d after the lie at %d", h.Tenure, tenure)
		}
	}
	lie(1000)

	w.moving, w.handoff = &win, map[string]any{"round": 1002, "from": w.hostKey()}
	w.tick(1002, "alice")
	repl := w.replacementNotice("alice", win, backup.VKey())
	if err := w.boot(backup, repl, w.withLeaves(w.fork().tick(1003, "alice")), nil); !errors.Is(err,
		ErrNeedBootstrap) {
		t.Fatalf("the replacement at the backup a far note took up, without a note: %v", err)
	}
	if err := w.boot(backup, repl, w.withLeaves(w.fork().tick(1004, "alice")), note.Bootstrap()); err != nil {
		t.Fatalf("the replacement with the note the members hold: %v", err)
	}
	h := backup.heldTrust(w.swarm)
	if h.Tenure != 0 || h.Decided == nil || h.Decided.Relay != backup.VKey() || h.Decided.By != backup.VKey() {
		t.Fatalf("the backup follows tenure %d, decided %+v", h.Tenure, h.Decided)
	}
	replID := h.Decided.Notice

	lie(2000)
	backup = g.open()
	cert := w.certify(win, []string{"founder", "alice"}, nil)
	cert.Statement.Relay = backup.VKey()
	resign(t, w, cert, []string{"founder", "alice"})
	c := w.takeOver(win, winKey, backup.VKey(), map[string]any{"relay": relayEntry(backup), "backup_relay": nil})
	pc := c.tick(1010, "alice")
	pc.Exit, pc.BaseNote = cert, w.checkpoint()
	if err := c.say(backup, "alice", w.keys["alice"], pc); !errors.Is(err, ErrNeedBootstrap) {
		t.Fatalf("win's log at the backup the second lie took, without a note: %v", err)
	}
	if err := c.boot(backup, c.msg("alice", w.keys["alice"], "back"), pc, note.Bootstrap()); err != nil {
		t.Fatalf("win's log with the note the members hold: %v", err)
	}
	if h := backup.heldTrust(w.swarm); h.Tenure != 1 || h.Host == nil || *h.Host != win || h.Replacing {
		t.Fatalf("the backup follows tenure %d of %v, replacing %v", h.Tenure, h.Host, h.Replacing)
	}
	f, _, _ := backup.Follow(w.swarm)
	if b, _ := openFollow(f.Note, backup.VKey()); b.Tenure != 1 {
		t.Fatalf("the backup's note is of tenure %d", b.Tenure)
	}
	boot, p := lyingNote(t, r1, c, 3000, map[string]any{"relay": relayEntry(backup)})
	if err := c.boot(backup, c.msg("bob", w.keys["bob"], "lie 3000"), p, boot); err == nil {
		t.Fatal("r1's note took the relay that orders the swarm")
	}
	if err := c.say(backup, "bob", w.keys["bob"], c.tick(1011, "bob")); err != nil {
		t.Fatalf("bob at the relay that orders the swarm: %v", err)
	}
	if !strings.HasPrefix(replID, "sha256:") {
		t.Fatalf("the replacement's notice: %q", replID)
	}
}

// A note that leaves out a skip, or claims one no notice made, gives a successor nothing on its word: the skip of the
// incoming member's tenure is inherited only on the evidence that it is the first notice of the tenure after in the
// deciding relay's witnessed mailbox (Bootstrap.Next), as a decision is, and in place of a note that leaves it out, the
// skip that evidence shows. The swarm skipped win, who never served: the backup takes next's log up by the skip's
// certificate. Without the evidence it holds no skip, and refuses that log.
func TestASkipIsInheritedOnItsEvidence(t *testing.T) {
	for _, c := range []string{"the note's skip", "a note that leaves the skip out", "no evidence"} {
		t.Run(c, func(t *testing.T) {
			r1, backup := newRig(t, func(*Relay) {}).open(), newRig(t, func(*Relay) {}).open()
			w := newWorldOn(t, r1.VKey(), 5, true)
			w.certified = true
			win, winKey := w.addStandby("member-b")
			next, nextKey := w.addStandby("member-c")
			w.policy["backup_relay"] = relayEntry(backup)
			if err := w.say(r1, "alice", w.keys["alice"], w.tick(1000, "alice")); err != nil {
				t.Fatal(err)
			}
			w.moving, w.handoff = &win, map[string]any{"round": 1001, "from": w.hostKey()}
			if err := w.say(r1, "alice", w.keys["alice"], w.tick(1001, "alice")); err != nil {
				t.Fatal(err)
			}
			if err := w.announce(r1, w.frozenNotice("host.move", win.Name, winKey, 1, win),
				w.withLeaves(w.fork().tick(1002, "alice"))); err != nil {
				t.Fatalf("win's move: %v", err)
			}
			skip := w.frozenNotice("host.failure", "alice", w.keys["alice"], 2, next)
			if err := w.announce(r1, skip, w.withLeaves(w.fork().tick(1003, "alice"))); err != nil {
				t.Fatalf("alice's skip of win: %v", err)
			}
			witnessMailbox(t, w, r1)
			honest, _, _ := r1.Follow(w.swarm)
			skipID, _, _ := proto.ID(skip)
			body, _ := openFollow(honest.Note, r1.VKey())
			if body.Skip == nil || body.Skip.Notice != skipID || honest.Next == nil {
				t.Fatalf("r1's note skips %+v, with evidence %v", body.Skip, honest.Next != nil)
			}
			boot := honest.Bootstrap()
			switch c {
			case "a note that leaves the skip out":
				body.Skip = nil
				boot.Notes = []string{signNote(t, r1, body)}
				boot.Next = mailboxEvidence(t, r1, w.swarm, skipID) // the bridges', which acted on it
			case "no evidence":
				boot.Next = nil
			}
			s, cert := w.skipTo(next, nextKey)
			p := s.tick(1010, "alice")
			p.Exit = cert
			err := s.boot(backup, s.msg("alice", w.keys["alice"], "on next's log"), p, boot)
			if c == "no evidence" {
				if err == nil {
					t.Fatal("the backup took next's log up from a note whose skip came without evidence")
				}
				return
			}
			if err != nil {
				t.Fatalf("next's log at the backup: %v", err)
			}
			if h := backup.heldTrust(w.swarm); h.Tenure != 2 || h.Host == nil || *h.Host != next {
				t.Fatalf("the backup follows tenure %d of %v", h.Tenure, h.Host)
			}
		})
	}
}

// A swarm born on rules 4 and voted onto a committee: its relay stamps notice ordinals from the first post whose proof
// names the committee, counting the notices before it, unstamped, by their messages, as every reader counts them; a
// relay restarted keeps stamping, and its note says firsts. Before the vote the receipts keep their five lines.
func TestRelayStampsNoticesFromTheCommitteeOnAnUpgradedSwarm(t *testing.T) {
	g := newRig(t, func(*Relay) {})
	r := g.open()
	w := newWorldOn(t, r.VKey(), 4, true)
	sb, key := w.addStandby("member-b")
	other, _ := w.addStandby("member-c")
	w.moving = &sb
	if err := w.say(r, "alice", w.keys["alice"], w.tick(1000, "alice")); err != nil {
		t.Fatal(err)
	}
	if err := w.announce(r, w.frozenNotice("host.move", sb.Name, key, 1, sb),
		w.withLeaves(w.fork().tick(1001, "alice"))); err != nil {
		t.Fatalf("the voted move on rules 4: %v", err)
	}
	if f, _, _ := r.Follow(w.swarm); f.Note == "" {
		t.Fatal("no note")
	} else if b, _ := openFollow(f.Note, r.VKey()); b.Firsts {
		t.Fatal("a rules-4 swarm's note says firsts before any committee")
	}
	// The vote: rules 5 and a committee.
	w.certified = true
	w.policy["committee"] = map[string]any{"epoch_rounds": 100, "handoff_rounds": 20}
	if err := w.say(r, "alice", w.keys["alice"], w.tick(1002, "alice")); err != nil {
		t.Fatal(err)
	}
	r = g.open()
	exit := w.frozenNotice("host.failure", "bob", w.keys["bob"], 1, other)
	if err := w.announce(r, exit, w.withLeaves(w.fork().tick(1003, "bob"))); err != nil {
		t.Fatalf("bob's exit after the vote: %v", err)
	}
	entries, _ := r.Entries(w.swarm, 0, 100)
	var lines []string
	for _, e := range entries {
		rec, err := OpenReceipt(e.Receipt, r.VKey())
		if err != nil {
			t.Fatal(err)
		}
		switch {
		case rec.Notice != nil:
			lines = append(lines, fmt.Sprintf("notice %d %d", rec.Notice.Tenure, rec.Notice.K))
		default:
			lines = append(lines, "-")
		}
	}
	if got, want := strings.Join(lines, ","), "-,-,-,notice 1 1"; got != want {
		t.Fatalf("the receipts' ordinals: %s, want %s", got, want)
	}
	if err := NewWitnessed(w.swarm, r.VKey()).TakeUnchecked(entries); err != nil {
		t.Fatalf("a reader of the upgraded swarm's mailbox: %v", err)
	}
	if f, _, _ := r.Follow(w.swarm); f.Note == "" {
		t.Fatal("no note")
	} else if b, _ := openFollow(f.Note, r.VKey()); !b.Firsts {
		t.Fatal("the upgraded swarm's note doesn't say firsts")
	}
}

// A member's notice is checked against the trust the members' note gave the backup and waits in its drand read; r1's
// note at tenure 1000 takes the backup elsewhere meanwhile, and the notice is then kept against that trust. It is
// refused: kept, it would stand undecided ahead of the decision the backup makes of its tenure once a member's post
// takes it back, and the backup's own decision could never be shown the first notice of its tenure. The member posts
// it again, with the note the backup asks for, and it decides tenure 1 as the first notice of it in the mailbox.
func TestAWaitingRelayRefusesANoticeOfATenureItPassed(t *testing.T) {
	r1, backup := newRig(t, func(*Relay) {}).open(), newRig(t, func(*Relay) {}).open()
	w, win, _ := relayedWorld(t, r1)
	w.policy["backup_relay"] = relayEntry(backup)
	if err := w.say(r1, "alice", w.keys["alice"], w.tick(1001, "alice")); err != nil {
		t.Fatal(err)
	}
	note, _, _ := r1.Follow(w.swarm)
	if err := w.boot(backup, w.msg("alice", w.keys["alice"], "up"), w.fork().tick(1002, "alice"),
		note.Bootstrap()); err != nil {
		t.Fatalf("the backup from r1's note: %v", err)
	}
	w.moving, w.handoff = &win, map[string]any{"round": 1003, "from": w.hostKey()}
	w.tick(1003, "alice")
	repl := w.replacementNotice("alice", win, backup.VKey())
	held := &heldDrand{at: make(chan struct{}), release: make(chan bool, 1)}
	backup.drand = drand.New("http://drand.invalid")
	backup.drand.HTTP = &http.Client{Transport: held}
	done := make(chan error, 1)
	go func() {
		_, err := backup.Submit(context.Background(), w.swarm, Submission{Message: repl, Genesis: &w.genesis,
			Proof: w.withLeaves(w.fork().tick(1004, "alice"))})
		done <- err
	}()
	select {
	case <-held.at:
	case err := <-done:
		t.Fatalf("the replacement didn't reach the drand read: %v", err)
	}
	now := &heldDrand{at: make(chan struct{}), release: make(chan bool, 1)}
	now.release <- true
	backup.drand = drand.New("http://drand.invalid")
	backup.drand.HTTP = &http.Client{Transport: now}
	boot, p := lyingNote(t, r1, w, 1000, map[string]any{"relay": w.policy["relay"], "backup_relay": relayEntry(backup)})
	if err := w.boot(backup, w.msg("bob", w.keys["bob"], "lie"), p, boot); err != nil {
		t.Fatalf("r1's note at tenure 1000: %v", err)
	}
	held.release <- true
	if err := <-done; !errors.Is(err, ErrForbidden) {
		t.Fatalf("the replacement kept against the note at tenure 1000: %v", err)
	}
	if err := w.boot(backup, repl, w.withLeaves(w.fork().tick(1005, "alice")), nil); !errors.Is(err, ErrNeedBootstrap) {
		t.Fatalf("the replacement again, without a note: %v", err)
	}
	e, err := backup.Submit(context.Background(), w.swarm, Submission{Message: repl, Genesis: &w.genesis,
		Proof: w.withLeaves(w.fork().tick(1006, "alice")), Bootstrap: note.Bootstrap()})
	if err != nil {
		t.Fatalf("the replacement again, with the note: %v", err)
	}
	rec, _ := OpenReceipt(e.Receipt, backup.VKey())
	if h := backup.heldTrust(w.swarm); h.Decided == nil || h.Decided.Relay != backup.VKey() || rec.Notice == nil ||
		rec.Notice.Tenure != 1 || rec.Notice.K != 0 {
		t.Fatalf("the backup decided %+v by a notice stamped %+v", h.Decided, rec.Notice)
	}
}
