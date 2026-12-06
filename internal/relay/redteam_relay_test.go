package relay

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// The relay red team's unit tests (docs/rules-5/red-team-relay.md): a relay replacement under a lying or stale note,
// a faulty member's posts, restarts, a third relay, and the relay's limits.

func (r *Relay) heldTrust(swarm string) trust {
	r.mu.Lock()
	defer r.mu.Unlock()
	t, err := r.trustLocked(swarm)
	if err != nil || t == nil {
		panic(err)
	}
	return *t
}

func (w *world) boot(r *Relay, m proto.Message, p *Proof, b *Bootstrap) error {
	_, err := r.Submit(context.Background(), w.swarm, Submission{Message: m, Genesis: &w.genesis, Proof: p,
		Bootstrap: b})
	return err
}

// handOn runs one handoff at the relay r: the log freezes for sb, sb's host.move decides the next tenure, sb takes the
// frozen log over and a member's post moves r to sb's log. It returns that log.
func (w *world) handOn(r *Relay, sb standby, key ed25519.PrivateKey, round uint64) *world {
	w.t.Helper()
	w.moving, w.handoff = &sb, map[string]any{"round": round, "from": w.hostKey()}
	if err := w.say(r, "alice", w.keys["alice"], w.tick(round, "alice")); err != nil {
		w.t.Fatalf("the frozen log at round %d: %v", round, err)
	}
	if err := w.announce(r, w.frozenNotice("host.move", sb.Name, key, w.tenure+1, sb),
		w.withLeaves(w.fork().tick(round+1, "alice"))); err != nil {
		w.t.Fatalf("%s's host.move: %v", sb.Name, err)
	}
	c := w.takeOver(sb, key, "", nil)
	if err := c.say(r, "alice", c.keys["alice"], c.tick(round+2, "alice")); err != nil {
		w.t.Fatalf("%s's log at the relay: %v", sb.Name, err)
	}
	return c
}

// A voted relay change waits in next_relay, and the relay is lost mid-term, before the log freezes: the next relay is
// then the replacement relay the members turn to (the model's Rp under Vote "staged"). Taken up from the lost relay's
// note, which decides nothing, it decides the replacement that names it, and follows the incoming member's log with the
// replacement's certificate. Before, it took the swarm up as Inherited, as for a handoff the old relay orders: it decided
// nothing, refused the incoming member's log for want of a decision, asked for a fresher note than the lost relay could
// ever sign, and the swarm froze for good at its next handoff. The lost relay may never have verified a tick of the
// vote's policy, which it learns only from posts (seen false): its note then names no next relay, and the replacement's
// proof, against a tick of the log that note follows, shows the next relay named. Before, such a note was refused.
func TestNextRelayReplacesARelayLostWhileTheChangeWaits(t *testing.T) {
	for _, seen := range []bool{true, false} {
		r1, n := newRig(t, func(*Relay) {}).open(), newRig(t, func(*Relay) {}).open()
		w, win, winKey := relayedWorld(t, r1)
		note, _, _ := r1.Follow(w.swarm)
		w.policy["next_relay"] = relayEntry(n)
		if seen {
			if err := w.say(r1, "alice", w.keys["alice"], w.tick(1001, "alice")); err != nil {
				t.Fatal(err)
			}
			note, _, _ = r1.Follow(w.swarm)
		}
		// r1 is lost from here on.
		w.moving, w.handoff = &win, map[string]any{"round": 1002, "from": w.hostKey()}
		w.tick(1002, "alice")
		if err := w.boot(n, w.replacementNotice("alice", win, n.VKey()), w.withLeaves(w.fork().tick(1003, "alice")),
			note.Bootstrap()); err != nil {
			t.Fatalf("the replacement at the next relay (seen %v): %v", seen, err)
		}
		if d := n.heldTrust(w.swarm).Decided; d == nil || d.Relay != n.VKey() || d.Target != win || !d.Certify {
			t.Fatalf("the next relay's decision once the replacement came (seen %v): %+v", seen, d)
		}
		good := w.certify(win, []string{"founder", "alice"}, nil)
		good.Statement.Relay = n.VKey()
		resign(t, w, good, []string{"founder", "alice"})
		c := w.takeOver(win, winKey, n.VKey(), map[string]any{"relay": relayEntry(n), "next_relay": nil})
		p := c.tick(1010, "alice")
		p.Exit, p.BaseNote = good, w.checkpoint()
		if err := c.say(n, "alice", w.keys["alice"], p); err != nil {
			t.Fatalf("win's log with the replacement's certificate (seen %v): %v", seen, err)
		}
		if h := n.heldTrust(w.swarm); h.Tenure != 1 || h.Host == nil || *h.Host != win || h.Replacing || h.Inherited {
			t.Fatalf("the next relay follows tenure %d of %v (replacing %v, inherited %v, seen %v)", h.Tenure, h.Host,
				h.Replacing, h.Inherited, seen)
		}
		if err := c.say(n, "bob", w.keys["bob"], c.tick(1011, "bob")); err != nil {
			t.Fatalf("bob at the relay that replaced the lost one (seen %v): %v", seen, err)
		}
	}
}

// One member's link to the relay fails at a handoff: it finds the relay lost and posts the replacement to the backup,
// which decides it, while the relay, which the other members still reach, decides the incoming member's move, and the
// incoming member takes the frozen log over by the handoff. The relay is then lost mid-term, before any post moved it
// to the new log. At the next handoff the members turn to the backup, whose own decision of the tenure is the
// replacement that never gathered the quorum: it takes the incoming member's log only with that certificate, which the
// handoff's log never carries. The backup asks for the relay's note, whose decision is the move to the same member at
// the same base, takes it in place of its own, follows the log, and decides the next replacement, across a restart too.
// Before, it refused every proof of that log for good (401, never asking for the note), and the swarm froze for good.
// A faulty member can do the same on purpose, posting the replacement to the backup while the relay is up.
func TestBackupsOwnReplacementYieldsToTheHandoffTheSwarmTook(t *testing.T) {
	r1, g := newRig(t, func(*Relay) {}).open(), newRig(t, func(*Relay) {})
	backup := g.open()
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
	early, _, _ := r1.Follow(w.swarm) // the flaky bridge's note, fetched before the move
	if err := w.boot(backup, w.replacementNotice("bob", win, backup.VKey()), w.withLeaves(w.fork().tick(1002, "bob")),
		early.Bootstrap()); err != nil {
		t.Fatalf("the flaky bridge's replacement at the backup: %v", err)
	}
	if d := backup.heldTrust(w.swarm).Decided; d == nil || d.Relay != backup.VKey() {
		t.Fatalf("the backup's decision of the early replacement: %+v", d)
	}
	if err := w.announce(r1, w.frozenNotice("host.move", win.Name, winKey, w.tenure+1, win),
		w.withLeaves(w.fork().tick(1003, "alice"))); err != nil {
		t.Fatalf("the winner's host.move at the relay: %v", err)
	}
	witnessMailbox(t, w, r1)
	late, _, _ := r1.Follow(w.swarm) // every bridge's note once the move is read; r1 is lost from here on
	c := w.takeOver(win, winKey, "", nil)
	c.moving, c.handoff = &next, map[string]any{"round": 1010, "from": c.hostKey()}
	c.tick(1010, "alice")
	repl := c.replacementNotice("alice", next, backup.VKey())
	if err := c.boot(backup, repl, c.withLeaves(c.fork().tick(1011, "alice")), nil); !errors.Is(err,
		ErrNeedBootstrap) {
		t.Fatalf("the next replacement, on a proof of the log the handoff began, without a note: %v", err)
	}
	if err := c.boot(backup, repl, c.withLeaves(c.fork().tick(1012, "alice")), late.Bootstrap()); err != nil {
		t.Fatalf("the next replacement with the relay's note: %v", err)
	}
	backup = g.open()
	if h := backup.heldTrust(c.swarm); h.Tenure != 1 || h.Host == nil || *h.Host != win || h.Decided == nil ||
		h.Decided.Target != next || h.Decided.Relay != backup.VKey() {
		t.Fatalf("the backup follows tenure %d of %v and decided %+v", h.Tenure, h.Host, h.Decided)
	}
	cert := c.certify(next, []string{"founder", "alice"}, nil)
	cert.Statement.Relay = backup.VKey()
	resign(t, c, cert, []string{"founder", "alice"})
	d := c.takeOver(next, nextKey, backup.VKey(), map[string]any{"relay": relayEntry(backup), "backup_relay": nil})
	p := d.tick(1020, "alice")
	p.Exit, p.BaseNote = cert, c.checkpoint()
	if err := d.say(backup, "alice", w.keys["alice"], p); err != nil {
		t.Fatalf("the next member's log with the replacement's certificate: %v", err)
	}
	if h := backup.heldTrust(c.swarm); h.Tenure != 2 || h.Replacing {
		t.Fatalf("the backup follows tenure %d, replacing %v", h.Tenure, h.Replacing)
	}
}

// A faulty member keeps an old follow note of the relay, whose decision the swarm took three handoffs ago, and a
// proof of that tenure's log, and takes the backup up from it before any honest member posts there, on a swarm born on
// rules 5 or voted onto it from rules 4. When the relay is
// lost, the members' proofs are of a log three tenures on, which the backup can't place; it asks for a fresher note
// (409), and the note every bridge keeps takes it to the swarm. Before, it answered 401, since it held a decision, so
// no bridge ever sent the note, and the bridge's fallback, a proof under the host before, was two tenures past it too:
// the backup refused every post for good.
func TestBackupTakenUpFromAStaleNoteAsksForAFresherOne(t *testing.T) {
	for _, rules := range []int{5, 4} {
		t.Run(fmt.Sprintf("rules %d", rules), func(t *testing.T) { staleNote(t, rules) })
	}
}

// staleNote is TestBackupTakenUpFromAStaleNoteAsksForAFresherOne on a genesis on rules, a rules-4 one voted onto a
// committee.
func staleNote(t *testing.T, rules int) {
	r1, backup := newRig(t, func(*Relay) {}).open(), newRig(t, func(*Relay) {}).open()
	w := newWorldOn(t, r1.VKey(), rules, true)
	w.certified = true
	w.policy["committee"] = map[string]any{"epoch_rounds": 100, "handoff_rounds": 20}
	s1, k1 := w.addStandby("member-b")
	s2, k2 := w.addStandby("member-c")
	s3, k3 := w.addStandby("member-d")
	w.policy["backup_relay"] = relayEntry(backup)
	if err := w.say(r1, "alice", w.keys["alice"], w.tick(1000, "alice")); err != nil {
		t.Fatal(err)
	}
	w.moving, w.handoff = &s1, map[string]any{"round": 1001, "from": w.hostKey()}
	if err := w.say(r1, "alice", w.keys["alice"], w.tick(1001, "alice")); err != nil {
		t.Fatal(err)
	}
	if err := w.announce(r1, w.frozenNotice("host.move", s1.Name, k1, 1, s1),
		w.withLeaves(w.fork().tick(1002, "alice"))); err != nil {
		t.Fatal(err)
	}
	witnessMailbox(t, w, r1)
	stale, _, _ := r1.Follow(w.swarm)
	staleProof := w.fork().tick(1003, "bob")
	c := w.takeOver(s1, k1, "", nil)
	if err := c.say(r1, "alice", c.keys["alice"], c.tick(1004, "alice")); err != nil {
		t.Fatal(err)
	}
	c = c.handOn(r1, s2, k2, 1010)
	c = c.handOn(r1, s3, k3, 1020)
	late, _, _ := r1.Follow(w.swarm) // r1 is lost mid-term from here on
	if err := c.boot(backup, c.msg("bob", c.keys["bob"], "early"), staleProof, stale.Bootstrap()); err != nil {
		t.Fatalf("the faulty member's stale note: %v", err)
	}
	if h := backup.heldTrust(c.swarm); h.Tenure != 0 || h.Decided == nil {
		t.Fatalf("the backup from the stale note follows tenure %d, decided %+v", h.Tenure, h.Decided)
	}
	c.moving, c.handoff = &s1, map[string]any{"round": 1030, "from": c.hostKey()}
	c.tick(1030, "alice")
	repl := c.replacementNotice("alice", s1, backup.VKey())
	if err := c.boot(backup, repl, c.withLeaves(c.fork().tick(1031, "alice")), nil); !errors.Is(err,
		ErrNeedBootstrap) {
		t.Fatalf("the replacement on a proof three tenures past the backup's: %v", err)
	}
	if err := c.boot(backup, repl, c.withLeaves(c.fork().tick(1032, "alice")), late.Bootstrap()); err != nil {
		t.Fatalf("the replacement with the note every bridge keeps: %v", err)
	}
	if h := backup.heldTrust(c.swarm); h.Tenure != 3 || h.Decided == nil || h.Decided.Relay != backup.VKey() {
		t.Fatalf("the backup follows tenure %d, decided %+v", h.Tenure, h.Decided)
	}
}

// A third relay is named while the backup that replaced the lost relay is the swarm's, and then the backup is lost too.
// A relay new to the swarm takes it up as the replacement from the backup's note, whose pedigree is the lost relay's
// note. So does the lost relay itself when the voters name it again: it still holds what it followed before it was lost,
// a tenure the swarm left long ago, and asks for the note (409) on a proof of a later tenure. Before, a relay that had
// followed the swarm as its relay answered such a proof 401 for good: re-elected, it could never take the swarm up again.
func TestAThirdRelayReplacesTheBackupOnceItIsLostToo(t *testing.T) {
	for _, again := range []bool{false, true} {
		r1, backup := newRig(t, func(*Relay) {}).open(), newRig(t, func(*Relay) {}).open()
		third := newRig(t, func(*Relay) {}).open()
		if again {
			third = r1
		}
		w, win, winKey := relayedWorld(t, r1)
		w.policy["backup_relay"] = relayEntry(backup)
		if err := w.say(r1, "alice", w.keys["alice"], w.tick(1001, "alice")); err != nil {
			t.Fatal(err)
		}
		note, _, _ := r1.Follow(w.swarm) // r1 is lost mid-term
		w.moving, w.handoff = &win, map[string]any{"round": 1002, "from": w.hostKey()}
		w.tick(1002, "alice")
		if err := w.boot(backup, w.replacementNotice("alice", win, backup.VKey()),
			w.withLeaves(w.fork().tick(1003, "alice")), note.Bootstrap()); err != nil {
			t.Fatalf("the replacement at the backup: %v", err)
		}
		cert := w.certify(win, []string{"founder", "alice"}, nil)
		cert.Statement.Relay = backup.VKey()
		resign(t, w, cert, []string{"founder", "alice"})
		c := w.takeOver(win, winKey, backup.VKey(), map[string]any{"relay": relayEntry(backup), "backup_relay": nil})
		p := c.tick(1010, "alice")
		p.Exit, p.BaseNote = cert, w.checkpoint()
		if err := c.say(backup, "alice", w.keys["alice"], p); err != nil {
			t.Fatalf("win's log at the backup: %v", err)
		}
		// The voters name a third relay as the backup; the backup, now the swarm's relay, is lost mid-term.
		c.policy["backup_relay"] = relayEntry(third)
		if err := c.say(backup, "alice", w.keys["alice"], c.tick(1011, "alice")); err != nil {
			t.Fatal(err)
		}
		bnote, _, _ := backup.Follow(w.swarm)
		next, _ := c.addStandby("member-z")
		c.moving, c.handoff = &next, map[string]any{"round": 1012, "from": c.hostKey()}
		c.tick(1012, "alice")
		repl := c.replacementNotice("alice", next, third.VKey())
		err := c.boot(third, repl, c.withLeaves(c.fork().tick(1013, "alice")), nil)
		if !errors.Is(err, ErrNeedBootstrap) {
			t.Fatalf("the replacement at the third relay (the lost relay again: %v) without a note: %v", again, err)
		}
		if err := c.boot(third, repl, c.withLeaves(c.fork().tick(1014, "alice")), bnote.Bootstrap()); err != nil {
			t.Fatalf("the replacement at the third relay (the lost relay again: %v): %v", again, err)
		}
		if h := third.heldTrust(c.swarm); h.Tenure != 1 || !h.Replacing || h.Decided == nil ||
			h.Decided.Relay != third.VKey() {
			t.Fatalf("the third relay (the lost relay again: %v) follows tenure %d, replacing %v, decided %+v", again,
				h.Tenure, h.Replacing, h.Decided)
		}
	}
}

// A faulty member takes the backup up from the relay's note while the relay is fine (the note names the backup, so it
// takes the swarm up as the replacement) and fills the swarm's mailbox there, within its key's limits, with large
// messages: one key fills 64 MiB in about 17 minutes. When the relay is lost, the members' replacement and their exit
// signatures are kept past the swarm's limits, one of each a key a tenure, as a standby's handoff is; a member's other
// posts, or a second notice of the tenure from the same key, are held to the limits as before. Before, the backup
// refused the replacement and every signature as full (507), and the swarm froze for good.
func TestBackupKeepsTheReplacementPastAFullMailbox(t *testing.T) {
	r1 := newRig(t, func(*Relay) {}).open()
	backup := newRig(t, func(r *Relay) { r.MaxAuthorEntries, r.MaxSwarmEntries = 4, 4 }).open()
	w, win, _ := relayedWorld(t, r1)
	w.policy["backup_relay"] = relayEntry(backup)
	if err := w.say(r1, "alice", w.keys["alice"], w.tick(1001, "alice")); err != nil {
		t.Fatal(err)
	}
	note, _, _ := r1.Follow(w.swarm)
	bob := w.keys["bob"]
	if err := w.boot(backup, w.msg("bob", bob, "fill 0"), w.fork().tick(1002, "bob"), note.Bootstrap()); err != nil {
		t.Fatalf("the faulty member's first post at the backup: %v", err)
	}
	for i := 1; i < 4; i++ {
		if err := w.say(backup, "bob", bob, w.fork().tick(1002+uint64(i), "bob")); err != nil {
			t.Fatalf("the faulty member's post %d: %v", i, err)
		}
	}
	if err := w.say(backup, "alice", w.keys["alice"], w.fork().tick(1010, "alice")); !errors.Is(err, ErrFull) {
		t.Fatalf("a member's post once the mailbox is full: %v", err)
	}
	// r1 is lost; the log freezes for win, and the members replace r1 with the backup.
	w.moving, w.handoff = &win, map[string]any{"round": 1011, "from": w.hostKey()}
	w.tick(1011, "alice")
	if err := w.announce(backup, w.replacementNotice("alice", win, backup.VKey()),
		w.withLeaves(w.fork().tick(1012, "alice"))); err != nil {
		t.Fatalf("the replacement at a full mailbox: %v", err)
	}
	if d := backup.heldTrust(w.swarm).Decided; d == nil || d.Relay != backup.VKey() {
		t.Fatalf("the backup's decision: %+v", d)
	}
	x := w.certify(win, nil, nil).Statement
	x.Relay = backup.VKey()
	for i, id := range []string{"founder", "alice"} {
		m, err := exitcert.Sign(x, id, w.keys[id])
		if err != nil {
			t.Fatal(err)
		}
		if err := w.announce(backup, m, w.fork().tick(1013+uint64(i), id)); err != nil {
			t.Fatalf("%s's signature of the replacement at a full mailbox: %v", id, err)
		}
	}
	if err := w.announce(backup, w.replacementNotice("alice", win, backup.VKey()),
		w.withLeaves(w.fork().tick(1015, "alice"))); !errors.Is(err, ErrFull) {
		t.Fatalf("a second replacement of the tenure from alice's key: %v", err)
	}
	if err := w.say(backup, "alice", w.keys["alice"], w.fork().tick(1016, "alice")); !errors.Is(err, ErrFull) {
		t.Fatalf("a member's message past the limits: %v", err)
	}
}

// lyingNote is a follow note the relay r signs for w's swarm, at tenure, of a log a key of the liar's own hosts, with
// no witness, naming relays; and a proof for author against that log, which the note's trust takes.
func lyingNote(t *testing.T, r *Relay, w *world, tenure int, relays map[string]any) (*Bootstrap, *Proof) {
	t.Helper()
	fake := w.fork()
	fake.host, fake.hostN, fake.name, fake.tenure, fake.base, fake.witness = proto.NewKey(), 0, "liar", tenure, 1, nil
	fake.moving, fake.handoff = nil, nil
	delete(fake.policy, "witnesses")
	for k, v := range relays {
		fake.policy[k] = v
	}
	p := fake.tick(9000, "bob")
	host := standby{Name: "liar", URL: "https://liar.example", Key: fake.hostKey(), VKey: "liar+00000000+AQ=="}
	root, _ := fake.tree.Root(1)
	body := followBody{Swarm: w.swarm, Rules: 5, Tenure: tenure, Host: &host,
		Base:   &logBase{Size: 1, Root: base64.StdEncoding.EncodeToString(root[:])},
		Origin: fmt.Sprintf("liar/s/%s/%d", w.swarm, tenure), Newest: &Anchor{Size: 2, Tick: 1, Round: 9000}}
	for k, v := range relays {
		e := v.(map[string]string)
		ref := &relayRef{Name: e["name"], URL: e["url"], VKey: e["vkey"]}
		switch k {
		case "relay":
			body.Relays.Relay = ref
		case "backup_relay":
			body.Relays.Backup = ref
		}
	}
	canonical, err := proto.Canonical(body)
	if err != nil {
		t.Fatal(err)
	}
	signed, err := r.signer.SignNote(FollowHeader + "\n" + string(canonical) + "\n")
	if err != nil {
		t.Fatal(err)
	}
	return &Bootstrap{Notes: []string{string(signed)}}, p
}

// The relay the genesis names, lost or voted out, signs a follow note at a tenure far past the swarm's, of a log its
// own key hosts, and takes the relay that replaced it up from it with a proof of that log: no member is needed. The
// relay that orders the swarm takes no bootstrap whose notes it signed none of, at the tenure it follows or later, so it
// keeps the swarm; before, it took any bootstrap of a later tenure, and refused every member's proof for good after. A
// backup still waiting to replace that relay is taken up from its note as from any, and is wedged: the residual of a
// lying relay (docs/rules-5/relay-replacement.md, "A follow note that lies about its decision"), open.
func TestARelayTheSwarmLeftCantTakeTheSwarmFromItsSuccessor(t *testing.T) {
	r1, backup := newRig(t, func(*Relay) {}).open(), newRig(t, func(*Relay) {}).open()
	w, win, winKey := relayedWorld(t, r1)
	w.policy["backup_relay"] = relayEntry(backup)
	if err := w.say(r1, "alice", w.keys["alice"], w.tick(1001, "alice")); err != nil {
		t.Fatal(err)
	}
	note, _, _ := r1.Follow(w.swarm)

	// While the backup waits, r1's lie takes it up: open.
	waiting := newRig(t, func(*Relay) {}).open()
	lw := w.fork()
	lw.policy["backup_relay"] = relayEntry(waiting)
	lie, p := lyingNote(t, r1, lw, 1000, map[string]any{"relay": lw.policy["relay"], "backup_relay": relayEntry(waiting)})
	if err := lw.boot(waiting, lw.msg("bob", lw.keys["bob"], "lie"), p, lie); err != nil {
		t.Fatalf("the lying note at a waiting backup: %v", err)
	}
	if h := waiting.heldTrust(lw.swarm); h.Tenure != 1000 {
		t.Fatalf("the waiting backup follows tenure %d", h.Tenure)
	}

	w.moving, w.handoff = &win, map[string]any{"round": 1002, "from": w.hostKey()}
	w.tick(1002, "alice")
	if err := w.boot(backup, w.replacementNotice("alice", win, backup.VKey()),
		w.withLeaves(w.fork().tick(1003, "alice")), note.Bootstrap()); err != nil {
		t.Fatalf("the replacement at the backup: %v", err)
	}
	cert := w.certify(win, []string{"founder", "alice"}, nil)
	cert.Statement.Relay = backup.VKey()
	resign(t, w, cert, []string{"founder", "alice"})
	c := w.takeOver(win, winKey, backup.VKey(), map[string]any{"relay": relayEntry(backup), "backup_relay": nil})
	pc := c.tick(1010, "alice")
	pc.Exit, pc.BaseNote = cert, w.checkpoint()
	if err := c.say(backup, "alice", w.keys["alice"], pc); err != nil {
		t.Fatalf("win's log at the backup: %v", err)
	}
	// The backup orders the swarm; r1 lies.
	lie, p = lyingNote(t, r1, c, 1000, map[string]any{"relay": relayEntry(backup)})
	if err := c.boot(backup, c.msg("bob", c.keys["bob"], "lie"), p, lie); err == nil {
		t.Fatal("the relay the swarm left took the swarm from the relay that orders it")
	}
	if h := backup.heldTrust(c.swarm); h.Tenure != 1 || h.Host == nil || *h.Host != win {
		t.Fatalf("the backup follows tenure %d of %v", h.Tenure, h.Host)
	}
	if err := c.say(backup, "bob", w.keys["bob"], c.tick(1011, "bob")); err != nil {
		t.Fatalf("bob at the relay that orders the swarm: %v", err)
	}
}

// reSign is r1's honest note with its body changed by edit, signed by r1, as a relay that lies signs it.
func (x *noteWorld) reSign(t *testing.T, edit func(b *followBody)) string {
	t.Helper()
	body, err := openFollow(x.honest.Note, x.r1.VKey())
	if err != nil {
		t.Fatal(err)
	}
	d := *body.Decided
	body.Decided = &d
	edit(&body)
	canonical, _ := proto.Canonical(body)
	signed, err := x.r1.signer.SignNote(FollowHeader + "\n" + string(canonical) + "\n")
	if err != nil {
		t.Fatal(err)
	}
	return string(signed)
}

// A relay that stamps notice ordinals lies in a note that doesn't say so: without firsts, its decision reads as an
// old relay's, on its word; or with firsts, its decision names no deciding relay, as one taken over from an old note
// does. Either way the note names bob's exit, the second notice of tenure 1, as the decision, and the bootstrap
// carries the bridges' evidence of the first, win's move, which the members took. The backup now inherits that first
// notice in place of the lie: an ordinal in the lost relay's own witnessed mailbox shows it stamps, and a decision that
// names no deciding relay is one only when the note before it in the bootstrap gave it so. Before, it inherited bob's
// exit on the note's word, refused every proof of win's log, and the swarm froze at the next handoff, as for the lies
// the witnessed notes refuse.
func TestRelayRefusesALyingNoteThatDisownsItsDecision(t *testing.T) {
	for _, c := range []struct {
		name string
		edit func(x *noteWorld) func(b *followBody)
	}{
		{"no firsts", func(x *noteWorld) func(b *followBody) {
			return func(b *followBody) {
				b.Firsts = false
				d := b.Decided
				d.Notice, d.Target, d.Handoff, d.Certify, d.By, d.Witnessed = x.exitID, x.next, false, true, "", nil
			}
		}},
		{"no deciding relay", func(x *noteWorld) func(b *followBody) {
			return func(b *followBody) {
				d := b.Decided
				d.Notice, d.Target, d.Handoff, d.Certify, d.By, d.Witnessed = x.exitID, x.next, false, true, "", nil
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			x := newNoteWorld(t)
			h := x.takeUp(t, &Bootstrap{Notes: []string{x.reSign(t, c.edit(x))}, Evidence: x.honest.Evidence})
			if d := h.Decided; d == nil || d.Notice != x.moveID || d.Target != x.win || !d.Handoff || d.Certify {
				t.Fatalf("the backup took the swarm up deciding %+v; want win's move in place of the lie", d)
			}
			if err := x.winsLog(); err != nil {
				t.Fatalf("win's log at the backup: %v", err)
			}
		})
	}
}

// A decision with no deciding relay named is still inherited on its word when the note before it in the bootstrap gave
// it so: the backup took it over from an old relay's note, and a relay after the backup takes the swarm up from both.
func TestRelayInheritsADecisionTakenOverFromAnOldNote(t *testing.T) {
	x := newNoteWorld(t)
	old := x.reSign(t, func(b *followBody) { b.Firsts, b.Decided.By, b.Decided.Witnessed = false, "", nil })
	if h := x.takeUp(t, &Bootstrap{Notes: []string{old}}); h.Decided == nil || h.Decided.Notice != x.moveID {
		t.Fatalf("the backup took an old note's decision up as %+v", h.Decided)
	}
	f, ok, err := x.backup.Follow(x.w.swarm)
	if err != nil || !ok {
		t.Fatalf("the backup's note: %v", err)
	}
	if v, _ := ViewFollow(f.Note, x.backup.VKey()); !v.Firsts || v.By != "" || v.Decided != x.moveID {
		t.Fatalf("the backup's note says %+v", v)
	}
	third := newRig(t, func(*Relay) {}).open()
	w := x.w.fork()
	w.policy["next_relay"] = relayEntry(third)
	if err := w.boot(third, w.msg("alice", w.keys["alice"], "to the third"), w.fork().tick(1005, "alice"),
		f.Bootstrap()); err != nil {
		t.Fatalf("the third relay from the backup's note: %v", err)
	}
	if d := third.heldTrust(w.swarm).Decided; d == nil || d.Notice != x.moveID {
		t.Fatalf("the third relay inherited %+v; want win's move, which the old note gave", d)
	}
}

// signNote signs a follow note's body with r's key, as a relay that lies signs it.
func signNote(t *testing.T, r *Relay, body followBody) string {
	t.Helper()
	canonical, err := proto.Canonical(body)
	if err != nil {
		t.Fatal(err)
	}
	signed, err := r.signer.SignNote(FollowHeader + "\n" + string(canonical) + "\n")
	if err != nil {
		t.Fatal(err)
	}
	return string(signed)
}

// A voted relay change waits for the handoff the relay orders. The relay's note, whose decision of the handoff is
// honest and witnessed, lies about the tenure after it (then): a move to the next member from a base no log has. The
// next relay takes the swarm up from it and follows the incoming member's log, at which the takeover made it the
// swarm's relay: it orders the tenure after from its own mailbox, as every member reads it, and a then another relay
// decided isn't that order, honest or not. It now drops it, decides the next member's move and follows its log. Before,
// it kept the then on the note's word, decided nothing, refused every proof of the next member's log, and, being the
// relay, had no note to be taken further from: the swarm froze for good.
func TestNextRelayOrdersTheTenureAfterItsTakeoverItself(t *testing.T) {
	r1, n := newRig(t, func(*Relay) {}).open(), newRig(t, func(*Relay) {}).open()
	w := newWorldOn(t, r1.VKey(), 5, true)
	w.certified = true
	win, winKey := w.addStandby("member-b")
	next, nextKey := w.addStandby("member-c")
	w.policy["next_relay"] = relayEntry(n)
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
	witnessMailbox(t, w, r1)
	honest, _, _ := r1.Follow(w.swarm)
	body, err := openFollow(honest.Note, r1.VKey())
	if err != nil || body.Decided == nil || body.Decided.Witnessed == nil {
		t.Fatalf("r1's honest note: %+v %v", body.Decided, err)
	}
	body.Then = &decision{Tenure: 2, Target: next, Base: logBase{Size: 999, Root: body.Decided.Base.Root},
		Notice: "sha256:made-up", Handoff: true, From: body.Decided.origin(w.swarm), By: r1.VKey()}
	lie := &Bootstrap{Notes: []string{signNote(t, r1, body)}, Evidence: honest.Evidence}
	c := w.takeOver(win, winKey, "", map[string]any{"relay": relayEntry(n), "next_relay": nil})
	if err := c.boot(n, c.msg("alice", c.keys["alice"], "on win's log"), c.tick(1010, "alice"), lie); err != nil {
		t.Fatalf("the next relay from r1's note: %v", err)
	}
	if h := n.heldTrust(c.swarm); h.Tenure != 1 || h.Inherited || h.Replacing || h.Decided != nil {
		t.Fatalf("the next relay follows tenure %d (inherited %v, replacing %v), deciding %+v", h.Tenure, h.Inherited,
			h.Replacing, h.Decided)
	}
	c.moving, c.handoff = &next, map[string]any{"round": 1011, "from": c.hostKey()}
	if err := c.say(n, "alice", c.keys["alice"], c.tick(1011, "alice")); err != nil {
		t.Fatal(err)
	}
	if err := c.announce(n, c.frozenNotice("host.move", next.Name, nextKey, 2, next),
		c.withLeaves(c.fork().tick(1012, "alice"))); err != nil {
		t.Fatalf("next's move at the relay: %v", err)
	}
	d := c.takeOver(next, nextKey, "", nil)
	if err := d.say(n, "alice", d.keys["alice"], d.tick(1020, "alice")); err != nil {
		t.Fatalf("next's log at the relay: %v", err)
	}
}

// A faulty member posts the backup a replacement of the frozen handoff to another member than the one it froze for,
// before any honest member's: the backup decides it, as the first notice that names it, though no honest bridge signs
// it. The members sign theirs, to the incoming member, and it takes the frozen log over with that certificate: the
// backup follows its log as a carried takeover and orders the next handoff. Held: the faulty replacement costs nothing.
func TestBackupFollowsTheReplacementTheMembersSignedPastAFaultyOne(t *testing.T) {
	r1, backup := newRig(t, func(*Relay) {}).open(), newRig(t, func(*Relay) {}).open()
	w, win, winKey := relayedWorld(t, r1)
	other, _ := w.addStandby("member-d")
	w.policy["backup_relay"] = relayEntry(backup)
	if err := w.say(r1, "alice", w.keys["alice"], w.tick(1001, "alice")); err != nil {
		t.Fatal(err)
	}
	note, _, _ := r1.Follow(w.swarm) // r1 is lost mid-term
	w.moving, w.handoff = &win, map[string]any{"round": 1002, "from": w.hostKey()}
	w.tick(1002, "alice")
	if err := w.boot(backup, w.replacementNotice("bob", other, backup.VKey()),
		w.withLeaves(w.fork().tick(1003, "bob")), note.Bootstrap()); err != nil {
		t.Fatalf("bob's replacement to another member: %v", err)
	}
	if d := backup.heldTrust(w.swarm).Decided; d == nil || d.Target != other {
		t.Fatalf("the backup's decision of bob's replacement: %+v", d)
	}
	if err := w.announce(backup, w.replacementNotice("alice", win, backup.VKey()),
		w.withLeaves(w.fork().tick(1004, "alice"))); err != nil {
		t.Fatalf("the members' replacement after bob's: %v", err)
	}
	cert := w.certify(win, []string{"founder", "alice"}, nil)
	cert.Statement.Relay = backup.VKey()
	resign(t, w, cert, []string{"founder", "alice"})
	c := w.takeOver(win, winKey, backup.VKey(), map[string]any{"relay": relayEntry(backup), "backup_relay": nil})
	p := c.tick(1010, "alice")
	p.Exit, p.BaseNote = cert, w.checkpoint()
	if err := c.say(backup, "alice", w.keys["alice"], p); err != nil {
		t.Fatalf("win's log with the members' certificate: %v", err)
	}
	if h := backup.heldTrust(w.swarm); h.Tenure != 1 || h.Host == nil || *h.Host != win || h.Replacing {
		t.Fatalf("the backup follows tenure %d of %v, replacing %v", h.Tenure, h.Host, h.Replacing)
	}
}

// Open: the note's skip is still inherited on its word beside a witnessed decision. As in
// TestNextRelayOrdersTheTenureAfterItsTakeoverItself, a relay whose voted change waits lies in its note, here about a
// skip of the incoming member's tenure: a notice no mailbox holds, taking the tenure after from the frozen log to the
// next member. The next relay follows the incoming member's log, which makes it the swarm's relay, and the skip becomes
// its decision of the tenure after: it refuses the next member's log, begun by a handoff from the incoming member's, and
// has no note to be taken further from. A skip is the old relay's order (its base is in the tenure that relay orders),
// so the successor can't drop it as it drops a then; it needs the evidence a decision has (docs/rules-5/red-team-relay.md).
func TestALyingNotesSkipStillWedgesTheNextRelay(t *testing.T) {
	r1, n := newRig(t, func(*Relay) {}).open(), newRig(t, func(*Relay) {}).open()
	w := newWorldOn(t, r1.VKey(), 5, true)
	w.certified = true
	win, winKey := w.addStandby("member-b")
	next, nextKey := w.addStandby("member-c")
	w.policy["next_relay"] = relayEntry(n)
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
	witnessMailbox(t, w, r1)
	honest, _, _ := r1.Follow(w.swarm)
	body, err := openFollow(honest.Note, r1.VKey())
	if err != nil || body.Decided == nil {
		t.Fatalf("r1's honest note: %v", err)
	}
	body.Skip = &decision{Tenure: 2, Target: next, Base: body.Decided.Base, Notice: "sha256:made-up",
		By: r1.VKey()}
	lie := &Bootstrap{Notes: []string{signNote(t, r1, body)}, Evidence: honest.Evidence}
	c := w.takeOver(win, winKey, "", map[string]any{"relay": relayEntry(n), "next_relay": nil})
	if err := c.boot(n, c.msg("alice", c.keys["alice"], "on win's log"), c.tick(1010, "alice"), lie); err != nil {
		t.Fatalf("the next relay from r1's note: %v", err)
	}
	if d := n.heldTrust(c.swarm).Decided; d == nil || d.Notice != "sha256:made-up" {
		t.Fatalf("the next relay's decision of tenure 2: %+v; the lying skip is no longer inherited, update the test "+
			"and the red team's record", d)
	}
	c.moving, c.handoff = &next, map[string]any{"round": 1011, "from": c.hostKey()}
	if err := c.say(n, "alice", c.keys["alice"], c.tick(1011, "alice")); err != nil {
		t.Fatal(err)
	}
	if err := c.announce(n, c.frozenNotice("host.move", next.Name, nextKey, 2, next),
		c.withLeaves(c.fork().tick(1012, "alice"))); err != nil {
		t.Fatalf("next's move at the relay: %v", err)
	}
	d := c.takeOver(next, nextKey, "", nil)
	if err := d.say(n, "alice", d.keys["alice"], d.tick(1020, "alice")); !errors.Is(err, ErrNeedProof) {
		t.Fatalf("next's log at the relay holding the lying skip: %v", err)
	}
}

// Open: made-up swarms use up a backup's mailboxes before the swarm that names it needs one. Anyone can make a swarm
// whose genesis names the backup as its relay and post there on its genesis's host key; once the backup holds as many
// mailboxes as it keeps, it refuses the replacement of a swarm it holds nothing of (507), as it refuses any new swarm.
func TestMadeUpSwarmsLeaveABackupNoRoom(t *testing.T) {
	r1 := newRig(t, func(*Relay) {}).open()
	backup := newRig(t, func(r *Relay) { r.MaxSwarms = 2 }).open()
	for i := 0; i < 2; i++ {
		made := newWorldOn(t, backup.VKey(), 5, true)
		if err := made.say(backup, "alice", made.keys["alice"], made.tick(1000, "alice")); err != nil {
			t.Fatalf("made-up swarm %d at the backup: %v", i, err)
		}
	}
	w, win, _ := relayedWorld(t, r1)
	w.policy["backup_relay"] = relayEntry(backup)
	if err := w.say(r1, "alice", w.keys["alice"], w.tick(1001, "alice")); err != nil {
		t.Fatal(err)
	}
	note, _, _ := r1.Follow(w.swarm) // r1 is lost mid-term
	w.moving, w.handoff = &win, map[string]any{"round": 1002, "from": w.hostKey()}
	w.tick(1002, "alice")
	if err := w.boot(backup, w.replacementNotice("alice", win, backup.VKey()),
		w.withLeaves(w.fork().tick(1003, "alice")), note.Bootstrap()); !errors.Is(err, ErrFull) {
		t.Fatalf("the replacement at a backup whose mailboxes made-up swarms used up: %v", err)
	}
}
