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
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

func relayEntry(r *Relay) map[string]string {
	return map[string]string{"name": r.Name(), "url": "https://" + r.Name() + ".example", "vkey": r.VKey()}
}

// relayedWorld is a rules-5 committee swarm of the relay r, its genesis's, with two committee members: the relay has
// verified a tick, and further holds what the policy sets with set.
func relayedWorld(t *testing.T, r *Relay) (w *world, win standby, winKey ed25519.PrivateKey) {
	t.Helper()
	w = newWorldOn(t, r.VKey(), 5, true)
	w.certified = true
	win, winKey = w.addStandby("member-b")
	w.addStandby("member-c")
	if err := w.say(r, "alice", w.keys["alice"], w.tick(1000, "alice")); err != nil {
		t.Fatal(err)
	}
	return w, win, winKey
}

// takeOver is the frozen world's log carried over by the member it is frozen for, its host.exit carrying statement
// x's relay (none for a handoff), under a committee that keeps every member, with the relay the takeover leaves the
// policy naming.
func (w *world) takeOver(sb standby, key ed25519.PrivateKey, relay string, policy map[string]any) *world {
	c := w.fork()
	m, _ := proto.NewMessage(w.swarm, map[string]any{"oas": "host.exit", "swarm": w.swarm, "tenure": w.tenure + 1,
		"base_size": w.tree.Size(), "target": sb, "relay": relay}, "")
	if err := proto.Sign(&m, proto.Meta{Swarm: w.swarm, Author: sb.Key, N: 1}, key); err != nil {
		w.t.Fatal(err)
	}
	_, canonical, _ := proto.ID(m)
	c.base = c.tree.Size()
	c.add(canonical)
	c.host, c.hostN, c.name, c.tenure, c.moving, c.handoff = key, 1, sb.Name, w.tenure+1, nil, nil
	for k, v := range policy {
		if v == nil {
			delete(c.policy, k)
		} else {
			c.policy[k] = v
		}
	}
	return c
}

// A relay change voted while a committee hosts waits for the next takeover: the relay the genesis names orders the
// handoff, and the relay the policy then names takes the swarm up at the new tenure from the old relay's follow note,
// which it refuses to do without, or from a note another key signed, or that doesn't name it. It follows the winner
// from there, its proofs naming it as the relay or, against the tick before the takeover, as the next one; the old
// relay refuses those, which name another relay.
func TestRelayTakesASwarmUpFromTheRelayBefore(t *testing.T) {
	r1, r2 := newRig(t, func(*Relay) {}).open(), newRig(t, func(*Relay) {}).open()
	w, win, winKey := relayedWorld(t, r1)
	w.policy["next_relay"] = relayEntry(r2)
	if err := w.say(r1, "alice", w.keys["alice"], w.tick(1001, "alice")); err != nil {
		t.Fatalf("a proof whose policy waits to change the relay, at the relay it names: %v", err)
	}
	early, ok, err := r1.Follow(w.swarm)
	if err != nil || !ok {
		t.Fatalf("the relay's follow note: %v", err)
	}
	w.moving, w.handoff = &win, map[string]any{"round": 1002, "from": w.hostKey()}
	last := w.tick(1002, "alice")
	if err := w.say(r1, "alice", w.keys["alice"], last); err != nil {
		t.Fatal(err)
	}
	if err := w.announce(r1, w.frozenNotice("host.move", win.Name, winKey, w.tenure+1, win),
		w.withLeaves(w.fork().tick(1003, "alice"))); err != nil {
		t.Fatalf("the winner's host.move: %v", err)
	}
	note, _, _ := r1.Follow(w.swarm)
	c := w.takeOver(win, winKey, "", map[string]any{"relay": relayEntry(r2), "next_relay": nil})
	post := func(r *Relay, p *Proof, b *Bootstrap) error {
		_, err := r.Submit(context.Background(), w.swarm, Submission{Message: w.msg("alice", w.keys["alice"],
			"after"), Genesis: &w.genesis, Proof: p, Bootstrap: b})
		return err
	}
	if err := post(r2, c.tick(1010, "alice"), nil); !errors.Is(err, ErrNeedBootstrap) {
		t.Fatalf("the new relay without a bootstrap: %v", err)
	}
	other := newRig(t, func(*Relay) {}).open()
	text, err := tlog.OpenNote([]byte(note.Note), r1.VKey())
	if err != nil {
		t.Fatal(err)
	}
	forged, _ := other.signer.SignNote(text)
	if err := post(r2, c.tick(1011, "alice"), (&Follow{Note: string(forged)}).Bootstrap()); !errors.Is(err,
		ErrNeedBootstrap) {
		t.Fatalf("a note the genesis's relay didn't sign: %v", err)
	}
	stranger := newRig(t, func(*Relay) {}).open()
	if err := post(stranger, c.tick(1012, "alice"), note.Bootstrap()); !errors.Is(err, ErrForbidden) {
		t.Fatalf("a relay neither the note nor the proof names: %v", err)
	}
	if err := post(r2, c.tick(1013, "alice"), early.Bootstrap()); err == nil {
		t.Fatal("the new relay took the winner's log from a note without the decision it follows")
	}
	// Taken up from the early note on a proof its tenure places (a tick whose policy names the new relay next), the
	// new relay decides nothing, and asks for a fresher note for the winner's log, which it then takes.
	if err := post(r2, clone(last), early.Bootstrap()); err != nil {
		t.Fatalf("the new relay from the early note, on a proof of the tenure it follows: %v", err)
	}
	if err := post(r2, c.tick(1013, "alice"), nil); !errors.Is(err, ErrNeedBootstrap) {
		t.Fatalf("the winner's log at a relay taken up from a note without a decision: %v", err)
	}
	if err := post(r2, c.tick(1014, "alice"), note.Bootstrap()); err != nil {
		t.Fatalf("the new relay from the old relay's note: %v", err)
	}
	f, ok, err := r2.Follow(w.swarm)
	if err != nil || !ok || len(f.Pedigree) != 1 {
		t.Fatalf("the new relay's follow note: %v %v %d", err, ok, len(f.Pedigree))
	}
	body, err := openFollow(f.Note, r2.VKey())
	if err != nil || body.Tenure != 1 || body.Host == nil || *body.Host != win {
		t.Fatalf("the new relay follows %+v: %v", body, err)
	}
	if err := c.say(r2, "bob", w.keys["bob"], c.tick(1015, "bob")); err != nil {
		t.Fatalf("bob at the new relay: %v", err)
	}
	if err := c.say(r1, "bob", w.keys["bob"], c.tick(1016, "bob")); !errors.Is(err, ErrForbidden) &&
		!errors.Is(err, ErrNeedProof) {
		t.Fatalf("the old relay took a post of a tenure whose relay is another: %v", err)
	}
}

// replacementNotice is a host.failure of the next tenure from the frozen world's whole log, naming the relay that
// replaces the swarm's: the replacement the quorum signs.
func (w *world) replacementNotice(author string, target standby, relay string) proto.Message {
	w.t.Helper()
	size := w.tree.Size()
	root, _ := w.tree.Root(size)
	act := map[string]any{"oas": "host.failure", "kind": "relay", "statement": map[string]any{"swarm": w.swarm,
		"tenure": w.tenure + 1, "base_size": size, "base_root": base64.StdEncoding.EncodeToString(root[:]),
		"target": target, "relay": relay}, "base_note": w.checkpoint()}
	m, _ := proto.NewMessage(w.swarm, act, "")
	if err := proto.Sign(&m, proto.Meta{Swarm: w.swarm, Author: author}, w.keys[author]); err != nil {
		w.t.Fatal(err)
	}
	return m
}

// A relay lost for good is replaced by the policy's backup: it takes the swarm up from the lost relay's last follow
// note, which names it as the backup, and decides only a notice that names it, here the replacement of the frozen
// handoff by its incoming member. It follows the winner's log only with the replacement's certificate.
func TestRelayTakesASwarmUpAsTheReplacementOfALostRelay(t *testing.T) {
	r1, backup := newRig(t, func(*Relay) {}).open(), newRig(t, func(*Relay) {}).open()
	w, win, winKey := relayedWorld(t, r1)
	w.policy["backup_relay"] = relayEntry(backup)
	w.moving, w.handoff = &win, map[string]any{"round": 1001, "from": w.hostKey()}
	if err := w.say(r1, "alice", w.keys["alice"], w.tick(1001, "alice")); err != nil {
		t.Fatal(err)
	}
	note, _, _ := r1.Follow(w.swarm) // what every bridge holds once r1 is gone
	boot := note.Bootstrap()
	announce := func(m proto.Message, b *Bootstrap) error {
		_, err := backup.Submit(context.Background(), w.swarm, Submission{Message: m, Genesis: &w.genesis,
			Proof: w.withLeaves(w.fork().tick(1002, "alice")), Bootstrap: b})
		return err
	}
	if err := announce(w.frozenNotice("host.move", win.Name, winKey, w.tenure+1, win), boot); err != nil {
		t.Fatalf("the winner's host.move at the backup: %v", err)
	}
	backup.mu.Lock()
	held := *backup.trusts[w.swarm]
	backup.mu.Unlock()
	if !held.Replacing || held.Decided != nil {
		t.Fatalf("the backup decided a notice that doesn't name it: %+v", held.Decided)
	}
	if err := announce(w.replacementNotice("alice", win, r1.VKey()), nil); err != nil {
		t.Fatalf("a replacement naming the lost relay: %v", err)
	}
	if err := announce(w.replacementNotice("alice", win, backup.VKey()), nil); err != nil {
		t.Fatalf("the replacement: %v", err)
	}
	backup.mu.Lock()
	held = *backup.trusts[w.swarm]
	backup.mu.Unlock()
	if d := held.Decided; d == nil || d.Relay != backup.VKey() || !d.Certify || d.Target != win {
		t.Fatalf("the backup's decision: %+v", d)
	}
	good := w.certify(win, []string{"founder", "alice"}, nil)
	good.Statement.Relay = backup.VKey()
	resign(t, w, good, []string{"founder", "alice"})
	plain := w.certify(win, []string{"founder", "alice"}, nil)
	c := w.takeOver(win, winKey, backup.VKey(), map[string]any{"relay": relayEntry(backup), "backup_relay": nil})
	p := c.tick(1010, "alice")
	if err := c.say(backup, "alice", w.keys["alice"], p); !errors.Is(err, ErrNeedProof) {
		t.Fatalf("the winner's log without the replacement's certificate: %v", err)
	}
	p = c.tick(1011, "alice")
	p.Exit = plain
	if err := c.say(backup, "alice", w.keys["alice"], p); !errors.Is(err, ErrNeedProof) {
		t.Fatalf("the winner's log with the certificate of a statement naming no relay: %v", err)
	}
	p = c.tick(1012, "alice")
	p.Exit = good
	if err := c.say(backup, "alice", w.keys["alice"], p); err != nil {
		t.Fatalf("the winner's log with the replacement's certificate: %v", err)
	}
	if err := c.say(backup, "bob", w.keys["bob"], c.tick(1013, "bob")); err != nil {
		t.Fatalf("bob at the relay that replaced the lost one: %v", err)
	}
}

// resign signs a certificate's statement again by the members named, after the test changed it.
func resign(t *testing.T, w *world, c *exitcert.Certificate, ids []string) {
	t.Helper()
	for i, id := range ids {
		m, err := exitcert.Sign(c.Statement, id, w.keys[id])
		if err != nil {
			t.Fatal(err)
		}
		meta, _ := m.SwarmMeta()
		c.Signers[i].Sig = meta.Sig[strings.LastIndex(meta.Sig, ".")+1:]
	}
}

// A relay a rules-5 swarm named after its genesis, at its first tenure, takes its members' posts on the genesis as
// before: the genesis's host key checks their proofs, so it needs no bootstrap.
func TestRelayNamedAtTheFirstTenureNeedsNoBootstrap(t *testing.T) {
	r1, r2 := newRig(t, func(*Relay) {}).open(), newRig(t, func(*Relay) {}).open()
	w := newWorldOn(t, r1.VKey(), 5, true)
	w.certified = true
	w.policy["relay"] = relayEntry(r2)
	if err := w.say(r2, "alice", w.keys["alice"], w.tick(1000, "alice")); err != nil {
		t.Fatalf("a post at the first tenure to a relay the genesis doesn't name: %v", err)
	}
	if _, ok, _ := r2.Follow(w.swarm); !ok {
		t.Fatal("the relay follows nothing of the swarm")
	}
}

// A relay change that passed after the last tick the old relay verified shows in no tick it holds; the takeover's notice
// proves the policy at its base, which names the new relay as the next one, and the old relay's decision records it, so
// the new relay takes the swarm up from that note.
func TestRelayTakesASwarmUpFromADecisionsBase(t *testing.T) {
	r1, r2 := newRig(t, func(*Relay) {}).open(), newRig(t, func(*Relay) {}).open()
	w, win, winKey := relayedWorld(t, r1)
	w.moving, w.handoff = &win, map[string]any{"round": 1002, "from": w.hostKey()}
	p := w.fork().tick(1003, "alice") // a tick whose policy names no next relay: the newest the old relay verifies
	w.policy["next_relay"] = relayEntry(r2)
	p.Moving, p.Electorate, p.Handoff = w.prove("moving"), w.prove(exitcert.SummaryKey), w.prove("handoff")
	p.BasePolicy = w.prove("policy")
	move := w.frozenNotice("host.move", win.Name, winKey, w.tenure+1, win)
	unproved := clone(p)
	unproved.BasePolicy = nil
	if err := w.announce(r1, move, unproved); err != nil {
		t.Fatalf("the winner's host.move: %v", err)
	}
	r1.mu.Lock()
	if d := r1.trusts[w.swarm].Decided; d == nil || d.Relays != nil {
		t.Fatalf("a decision without the base's policy: %+v", d)
	}
	r1.trusts[w.swarm].Decided = nil // as if the move hadn't come yet: decide it again with the base's policy
	r1.mu.Unlock()
	if err := w.announce(r1, w.frozenNotice("host.move", win.Name, winKey, w.tenure+1, win), p); err != nil {
		t.Fatalf("the winner's host.move with the base's policy: %v", err)
	}
	note, _, _ := r1.Follow(w.swarm)
	if body, _ := openFollow(note.Note, r1.VKey()); body.Relays.names(r2.VKey()) != "" {
		t.Fatal("the old relay's newest tick names the new relay; the test needs one that doesn't")
	}
	c := w.takeOver(win, winKey, "", map[string]any{"relay": relayEntry(r2), "next_relay": nil})
	_, err := r2.Submit(context.Background(), w.swarm, Submission{Message: w.msg("alice", w.keys["alice"], "after"),
		Genesis: &w.genesis, Proof: c.tick(1010, "alice"), Bootstrap: note.Bootstrap()})
	if err != nil {
		t.Fatalf("the new relay from a note whose decision's base names it next: %v", err)
	}
}

// A relay that replaces a lost one follows a takeover its own mailbox never ordered, an exit the lost relay ordered
// and the members carried here, by its certificate alone: checked against the state root of the base's checkpoint,
// which the proof carries beside it. Without that checkpoint, or with a certificate short of the quorum, it doesn't.
func TestRelayFollowsACarriedExitByItsCertificate(t *testing.T) {
	r1, backup := newRig(t, func(*Relay) {}).open(), newRig(t, func(*Relay) {}).open()
	w := newWorldOn(t, r1.VKey(), 5, true)
	w.certified = true
	win, _ := w.addStandby("member-b")
	next, nextKey := w.addStandby("member-c")
	w.policy["backup_relay"] = relayEntry(backup)
	if err := w.say(r1, "alice", w.keys["alice"], w.tick(1000, "alice")); err != nil {
		t.Fatal(err)
	}
	w.moving, w.handoff = &win, map[string]any{"round": 1001, "from": w.hostKey()}
	if err := w.say(r1, "alice", w.keys["alice"], w.tick(1001, "alice")); err != nil {
		t.Fatal(err)
	}
	note, _, _ := r1.Follow(w.swarm)
	// The members carry their signatures to the backup, which takes the swarm up from the lost relay's note.
	sign, err := exitcert.Sign(exitcert.Statement{Swarm: w.swarm, Tenure: 1, BaseSize: w.tree.Size(),
		BaseRoot: "x", Target: exitcert.Standby(next)}, "alice", w.keys["alice"])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := backup.Submit(context.Background(), w.swarm, Submission{Message: sign, Genesis: &w.genesis,
		Proof: w.fork().tick(1002, "alice"), Bootstrap: note.Bootstrap()}); err != nil {
		t.Fatalf("a carried signature at the backup: %v", err)
	}
	good := w.certify(next, []string{"founder", "alice"}, nil)
	short := w.certify(next, []string{"alice"}, nil)
	base := w.checkpoint()
	c := w.takeOver(next, nextKey, "", nil)
	post := func(round uint64, cert *exitcert.Certificate, baseNote string) error {
		p := c.tick(round, "alice")
		p.Exit, p.BaseNote = cert, baseNote
		return c.say(backup, "alice", w.keys["alice"], p)
	}
	if err := post(1010, good, ""); err == nil {
		t.Fatal("the backup followed a carried exit without the base's checkpoint")
	}
	if err := post(1011, short, base); err == nil {
		t.Fatal("the backup followed a carried exit short of the quorum")
	}
	if err := post(1012, good, base); err != nil {
		t.Fatalf("the carried exit with its certificate and the base's checkpoint: %v", err)
	}
	backup.mu.Lock()
	held := *backup.trusts[w.swarm]
	backup.mu.Unlock()
	if held.Tenure != 1 || held.Host == nil || *held.Host != next || !held.Replacing {
		t.Fatalf("the backup follows tenure %d of %v, replacing %v", held.Tenure, held.Host, held.Replacing)
	}
}

// A relay that replaces a lost one decides, after the replacement that takes a handoff's frozen log to its incoming
// member, a replacement that skips that member's tenure (tenure + 2) from the same frozen log, which the members sign
// once that member never serves; one whose post proves no leaf of the state at its base is refused.
func TestRelayDecidesASkipPastADownMember(t *testing.T) {
	r1, backup := newRig(t, func(*Relay) {}).open(), newRig(t, func(*Relay) {}).open()
	w := newWorldOn(t, r1.VKey(), 5, true)
	w.certified = true
	win, _ := w.addStandby("member-b")
	next, _ := w.addStandby("member-c")
	w.policy["backup_relay"] = relayEntry(backup)
	if err := w.say(r1, "alice", w.keys["alice"], w.tick(1000, "alice")); err != nil {
		t.Fatal(err)
	}
	w.moving, w.handoff = &win, map[string]any{"round": 1001, "from": w.hostKey()}
	if err := w.say(r1, "alice", w.keys["alice"], w.tick(1001, "alice")); err != nil {
		t.Fatal(err)
	}
	note, _, _ := r1.Follow(w.swarm)
	notice := func(tenure int, target standby) proto.Message {
		size := w.tree.Size()
		root, _ := w.tree.Root(size)
		m, _ := proto.NewMessage(w.swarm, map[string]any{"oas": "host.failure", "kind": "relay",
			"statement": map[string]any{"swarm": w.swarm, "tenure": tenure, "base_size": size,
				"base_root": base64.StdEncoding.EncodeToString(root[:]), "target": target, "relay": backup.VKey()},
			"base_note": w.checkpoint()}, "")
		if err := proto.Sign(&m, proto.Meta{Swarm: w.swarm, Author: "alice"}, w.keys["alice"]); err != nil {
			t.Fatal(err)
		}
		return m
	}
	submit := func(m proto.Message, p *Proof) error {
		_, err := backup.Submit(context.Background(), w.swarm, Submission{Message: m, Genesis: &w.genesis, Proof: p,
			Bootstrap: note.Bootstrap()})
		return err
	}
	if err := submit(notice(2, next), w.withLeaves(w.fork().tick(1002, "alice"))); err != nil {
		t.Fatalf("a skip before any replacement: %v", err)
	}
	backup.mu.Lock()
	d := backup.trusts[w.swarm].Decided
	backup.mu.Unlock()
	if d != nil {
		t.Fatalf("the backup decided a skip with no replacement before it: %+v", d)
	}
	if err := submit(notice(1, win), w.withLeaves(w.fork().tick(1003, "alice"))); err != nil {
		t.Fatalf("the replacement: %v", err)
	}
	if err := submit(notice(2, next), w.fork().tick(1004, "alice")); err == nil {
		t.Fatal("the backup kept a skip whose post proves no leaf of the state at its base")
	}
	if err := submit(notice(2, next), w.withLeaves(w.fork().tick(1005, "alice"))); err != nil {
		t.Fatalf("the skip: %v", err)
	}
	backup.mu.Lock()
	held := *backup.trusts[w.swarm]
	backup.mu.Unlock()
	if d := held.Decided; d == nil || d.Tenure != 1 || d.Target != win || !d.Handoff {
		t.Fatalf("the backup's replacement: %+v", d)
	}
	if s := held.Skip; s == nil || s.Tenure != 2 || s.Target != next || s.Relay != backup.VKey() || !s.Certify {
		t.Fatalf("the backup's skip: %+v", s)
	}
}
