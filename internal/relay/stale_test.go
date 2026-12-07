package relay

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// carriedWorld is a committee swarm whose backup relay holds no decision of the next tenure and follows it by an exit's
// certificate alone: the lost relay ordered the members' exit to next from the log frozen for win, and was lost before
// the members could follow it there; the backup took the swarm up from its note on alice's carried signature. next
// served the tenure, and the log froze again for win. It returns that log, the exit's certificate and its base note,
// and two replacements of the tenure after, alice's and bob's, which name the backup and say the same.
func carriedWorld(t *testing.T, backup *Relay) (c *world, cert *exitcert.Certificate, baseNote string,
	notices [2]proto.Message) {
	t.Helper()
	r1 := newRig(t, func(*Relay) {}).open()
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
	cert, baseNote = w.certify(next, []string{"founder", "alice"}, nil), w.checkpoint()
	sign, err := exitcert.Sign(cert.Statement, "alice", w.keys["alice"])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := backup.Submit(context.Background(), w.swarm, Submission{Message: sign, Genesis: &w.genesis,
		Proof: w.fork().tick(1002, "alice"), Bootstrap: note.Bootstrap()}); err != nil {
		t.Fatalf("alice's signature carried to the backup: %v", err)
	}
	c = w.takeOver(next, nextKey, "", nil)
	c.tick(1010, "alice")
	c.moving, c.handoff = &win, map[string]any{"round": 1020, "from": c.hostKey()}
	c.tick(1020, "alice")
	notices = [2]proto.Message{c.replacementNotice("alice", win, backup.VKey()),
		c.replacementNotice("bob", win, backup.VKey())}
	return c, cert, baseNote, notices
}

// proof is a proof of the world's frozen log, as a member following it posts with a notice of the next tenure: the
// leaves of the state at its base, and the certificate of the exit that began the tenure with that exit's base note.
func (w *world) proofWith(round uint64, author string, cert *exitcert.Certificate, baseNote string) *Proof {
	p := w.withLeaves(w.fork().tick(round, author))
	p.Exit, p.BaseNote = cert, baseNote
	return p
}

// firstNotice is the message id of the first notice of tenure in the relay's mailbox, the one every member takes.
func firstNotice(t *testing.T, r *Relay, swarm string, tenure int) string {
	t.Helper()
	entries, err := r.Entries(swarm, 0, 1<<10)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		var m proto.Message
		var n noticeWire
		if json.Unmarshal(e.Message, &m) != nil {
			continue
		}
		if a, ok := m.Action(); ok && (a.Kind == "host.failure" || a.Kind == "host.move") && a.Decode(&n) == nil &&
			n.Statement.Tenure == tenure {
			id, _, _ := proto.ID(m)
			return id
		}
	}
	return ""
}

// A post's proof is checked against the trust as it stood when the post came in, outside the relay's lock. Two
// members' notices of the next tenure came together to a backup relay that followed the swarm's tenure by an exit's
// certificate alone, each with a proof of that tenure's log, as the live soak's did once the backup restarted: the
// first moved the relay to the tenure and its notice decided the next; the second's proof, checked before that, showed
// the same takeover. The relay followed it again, which undid the decision, and the second notice decided the tenure
// too: the relay held the decision of a notice no member followed and refused every log after. A stale takeover now
// leaves the relay where it is.
func TestRelayKeepsItsDecisionAgainstAStaleCarriedProof(t *testing.T) {
	backup := newRig(t, func(*Relay) {}).open()
	c, cert, baseNote, notices := carriedWorld(t, backup)
	meta, err := proto.Verify(notices[1])
	if err != nil {
		t.Fatal(err)
	}
	view, cached, _, err := backup.trustView(c.swarm, &c.genesis, nil, meta.Key, nil)
	if err != nil {
		t.Fatal(err)
	}
	stale, err := backup.check(view, cached, c.swarm, meta, "host.failure", c.proofWith(1031, "bob", cert, baseNote))
	if err != nil || stale == nil || stale.succeeds == nil || !stale.succeeds.Carried {
		t.Fatalf("bob's proof, checked before alice's post: %+v %v; want the carried takeover", stale, err)
	}
	if err := c.announce(backup, notices[0], c.proofWith(1030, "alice", cert, baseNote)); err != nil {
		t.Fatalf("alice's replacement: %v", err)
	}
	first := firstNotice(t, backup, c.swarm, 2)
	backup.mu.Lock()
	held := backup.trusts[c.swarm]
	if held.Tenure != 1 || held.Decided == nil || held.Decided.Notice != first {
		backup.mu.Unlock()
		t.Fatalf("after alice's replacement the backup follows tenure %d, deciding %+v; want tenure 1 and %s",
			held.Tenure, held.Decided, first)
	}
	held.keep(stale, c.swarm, backup.VKey())
	d := held.Decided
	backup.mu.Unlock()
	if d == nil || d.Notice != first {
		t.Fatalf("bob's stale proof undid the decision of tenure 2: %+v", d)
	}
}

// gatedDrand is a fake drand for a relay whose posts a test has in flight together: once armed, it holds the next read
// until released. The relay reads drand after checking a post's proof and before taking its lock, and its drand client
// serves every read within a second from the one before.
type gatedDrand struct {
	url        string
	armed      atomic.Bool
	held, hold chan struct{}
}

func newGatedDrand(t *testing.T) *gatedDrand {
	g := &gatedDrand{held: make(chan struct{}), hold: make(chan struct{})}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if g.armed.CompareAndSwap(true, false) {
			close(g.held)
			<-g.hold
		}
		fmt.Fprint(w, `{"round":1000,"randomness":"00","signature":"00"}`)
	}))
	t.Cleanup(srv.Close)
	g.url = srv.URL
	return g
}

// rig is a rig for a relay on this drand.
func (g *gatedDrand) rig(t *testing.T) *rig {
	return &rig{t: t, dir: t.TempDir(), drand: g.url, reads: &atomic.Int64{}, limits: func(*Relay) {}}
}

// together runs two posts so that the second's proof is checked before the first takes the relay's lock, as two posts
// in flight together are. The first must read drand afresh: more than a second after the relay's last read.
func (g *gatedDrand) together(first, second func() error) [2]error {
	g.armed.Store(true)
	var errs [2]error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); errs[0] = first() }()
	<-g.held
	go func() { defer wg.Done(); errs[1] = second() }()
	time.Sleep(300 * time.Millisecond) // the second's proof checked; it waits for drand behind the first
	close(g.hold)
	wg.Wait()
	return errs
}

// The same through Submit, with the two posts in flight together. Whichever takes the lock first, the relay decides
// tenure 2 once, by the first notice in its mailbox.
func TestRelayDecidesATenureOnceFromConcurrentCarriedProofs(t *testing.T) {
	gd := newGatedDrand(t)
	backup := gd.rig(t).open()
	c, cert, baseNote, notices := carriedWorld(t, backup)
	time.Sleep(1100 * time.Millisecond) // past the drand client's copy of the carried signature's read
	errs := gd.together(func() error {
		return c.announce(backup, notices[0], c.proofWith(1030, "alice", cert, baseNote))
	}, func() error {
		return c.announce(backup, notices[1], c.proofWith(1031, "bob", cert, baseNote))
	})
	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("the replacements: %v", errs)
	}
	first := firstNotice(t, backup, c.swarm, 2)
	backup.mu.Lock()
	h := *backup.trusts[c.swarm]
	backup.mu.Unlock()
	if h.Tenure != 1 || h.Decided == nil || h.Decided.Notice != first {
		t.Fatalf("the backup follows tenure %d and decided tenure 2 by %+v; the first notice of tenure 2 in its "+
			"mailbox is %s", h.Tenure, h.Decided, first)
	}
	f, _, _ := backup.Follow(c.swarm)
	if body, err := openFollow(f.Note, backup.VKey()); err != nil || body.Decided == nil ||
		body.Decided.Notice != first {
		t.Fatalf("the backup's follow note decides %+v: %v", body.Decided, err)
	}
}

// The live soak's recovery, on a backup that held the lost relay's exit (bob's, to win from an early base) and had kept
// the members' replacement in its mailbox without deciding it, as the build before held it, refusing every proof of
// win's log. win took the frozen log over with the replacement's certificate and served its term; the log froze again
// for next, and alice's exit to the third member and next's own move waited for the backup, both in flight when it
// restarted. A restart drops the lost relay's exit, whose notice isn't in the backup's mailbox; both posts' proofs show
// win's tenure by the replacement's certificate alone. The first decides tenure 2 and the second doesn't undo it: the
// backup follows win's tenure, then the tenure the members take by the first notice, and orders three handoffs after.
func TestRelayRestartedBehindTheSwarmFollowsTheTenuresItTook(t *testing.T) {
	gd := newGatedDrand(t)
	x := newLostExit(t, gd.rig(t))
	w, alice, bob := x.w, x.w.keys["alice"], x.w.keys["bob"]
	inherited := x.held().Decided
	if err := x.replace(x.backup.VKey(), 1007); err != nil {
		t.Fatalf("the replacement: %v", err)
	}
	x.backup.mu.Lock()
	held := x.backup.trusts[w.swarm]
	held.Decided = inherited
	err := x.backup.saveTrustLocked(w.swarm, held)
	x.backup.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	repl := w.certify(x.win, []string{"founder", "alice"}, nil)
	repl.Statement.Relay = x.backup.VKey()
	resign(t, w, repl, []string{"founder", "alice"})
	frozen := w.checkpoint()
	c := w.takeOver(x.win, x.winKey, x.backup.VKey(), map[string]any{"relay": relayEntry(x.backup),
		"backup_relay": nil})
	c.tick(1010, "alice")
	c.moving, c.handoff = &x.next, map[string]any{"round": 1020, "from": c.hostKey()}
	c.tick(1020, "alice")
	exit := c.frozenNotice("host.failure", "alice", alice, 2, x.other)
	move := c.frozenNotice("host.move", x.next.Name, x.nextKey, 2, x.next)

	x.backup = x.rig.open()
	errs := gd.together(func() error {
		return c.announce(x.backup, exit, c.proofWith(1030, "alice", repl, frozen))
	}, func() error {
		return c.announce(x.backup, move, c.proofWith(1031, "alice", repl, frozen))
	})
	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("alice's exit and next's move, in flight as the backup restarted: %v", errs)
	}
	first := firstNotice(t, x.backup, w.swarm, 2)
	if h := x.held(); h.Tenure != 1 || h.Base.Size != w.tree.Size() || h.Decided == nil || h.Decided.Notice != first {
		t.Fatalf("the restarted backup follows tenure %d from entry %d and decided tenure 2 by %+v; the first notice "+
			"of tenure 2 in its mailbox is %s", h.Tenure, h.Base.Size, h.Decided, first)
	}
	// The members take tenure 2 by the first notice: alice's exit, once two-thirds signed it, or next's move.
	type member struct {
		sb  standby
		key ed25519.PrivateKey
	}
	var cur *world
	var p *Proof
	if exitID, _, _ := proto.ID(exit); first == exitID {
		cert := c.certify(x.other, []string{"founder", "alice"}, nil)
		cur = c.takeOver(x.other, x.otherKey, "", nil)
		p = cur.tick(1040, "alice")
		p.Exit, p.BaseNote = cert, c.checkpoint()
	} else {
		cur = c.takeOver(x.next, x.nextKey, "", nil)
		p = cur.tick(1040, "alice")
	}
	if err := cur.say(x.backup, "alice", alice, p); err != nil {
		t.Fatalf("the log of tenure 2, which the members took by the first notice: %v", err)
	}
	committee := []member{{x.win, x.winKey}, {x.next, x.nextKey}, {x.other, x.otherKey}}
	round := uint64(1100)
	for handoff := 0; handoff < 3; handoff++ {
		h := x.held()
		if h.Tenure != cur.tenure || h.Host == nil || h.Host.Name != cur.name || h.Decided != nil {
			t.Fatalf("handoff %d: the backup follows tenure %d of %v, deciding %+v; the swarm is at tenure %d of %s",
				handoff, h.Tenure, h.Host, h.Decided, cur.tenure, cur.name)
		}
		var to member
		for _, m := range committee {
			if m.sb.Name != cur.name {
				to = m
			}
		}
		cur.moving, cur.handoff = &to.sb, map[string]any{"round": round, "from": cur.hostKey()}
		if err := cur.say(x.backup, "bob", bob, cur.tick(round, "bob")); err != nil {
			t.Fatalf("handoff %d: the frozen log: %v", handoff, err)
		}
		if err := cur.announce(x.backup, cur.frozenNotice("host.move", to.sb.Name, to.key, cur.tenure+1, to.sb),
			cur.withLeaves(cur.fork().tick(round+1, "alice"))); err != nil {
			t.Fatalf("handoff %d: %s's move: %v", handoff, to.sb.Name, err)
		}
		if d := x.held().Decided; d == nil || d.Tenure != cur.tenure+1 || d.Target != to.sb {
			t.Fatalf("handoff %d: the backup decided %+v; want %s's move", handoff, d, to.sb.Name)
		}
		cur = cur.takeOver(to.sb, to.key, "", nil)
		if err := cur.say(x.backup, "alice", alice, cur.tick(round+2, "alice")); err != nil {
			t.Fatalf("handoff %d: %s's log: %v", handoff, to.sb.Name, err)
		}
		round += 10
	}
	if h := x.held(); h.Tenure != 5 || h.Host == nil || h.Host.Name != cur.name {
		t.Fatalf("after three handoffs the backup follows tenure %d of %v; the swarm is at tenure %d of %s", h.Tenure,
			h.Host, cur.tenure, cur.name)
	}
}
