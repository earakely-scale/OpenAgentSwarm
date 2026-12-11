package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestCommitteeCarriesAnExitPastALostRelay loses the relay between the members' signatures of an exit and its
// target's collecting them (the relay model's lostexit-prefix). The incoming member of a handoff is down; the members
// find the handoff stalled and sign an exit to the next member on the relay, which is lost as the second signature
// reaches it, so the target never holds the quorum there and no member may sign again. The members find the relay
// lost and carry their signatures to the backup relay, where the target collects them and takes the frozen log
// over, the members following it. The incoming member comes back, and at the next term's end the members replace the
// lost relay with the backup, which follows the carried exit by its certificate and orders the handoff.
func TestCommitteeCarriesAnExitPastALostRelay(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var backup *relay.Relay
	var named state.Relay
	c := startCommitteePolicy(t, ctx, true, nil, func(p *state.Policy, drandURL string) {
		backup, named = openRelay(t, "relay-2", drandURL)
		p.BackupRelay = &named
	}, "member-a", "member-b", "member-c")
	start := func(b *bridge.Bridge) *bridge.Bridge {
		b.RelayEvery, b.CheckpointEvery, b.DrandEvery = 300*time.Millisecond, 300*time.Millisecond, 500*time.Millisecond
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
		return b
	}
	fb := start(c.founderMember(t))
	until := func(what string, d time.Duration, ok func(st *state.State) bool) {
		t.Helper()
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			if ok(fb.State()) {
				return
			}
		}
		st := fb.State()
		t.Fatalf("timed out waiting for %s: tenure %d, moving %v, relay %v; founder's alarms %v", what, st.Tenure,
			st.Moving, st.Policy.Relay, alarms(fb))
	}
	until("the first leader", 60*time.Second, func(st *state.State) bool { return st.Tenure >= 1 && st.Moving == nil })
	alice := start(joinThrough(t, ctx, fb, c.id, "alice"))
	sendThrough(t, ctx, alice, map[string]any{"oas": "msg.post"}, "alice is here")

	// The relay is lost the moment the second exit signature reaches it: founder and alice are the electorate, so
	// the target never finds the quorum there.
	var signs atomic.Int32
	watch := func(r *http.Request) {
		if r.Method != http.MethodPost || r.Body == nil {
			return
		}
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		var sub relay.Submission
		if json.Unmarshal(body, &sub) == nil {
			if a, ok := sub.Message.Action(); ok && a.Kind == "exit.sign" && signs.Add(1) == 2 {
				c.relayGone.Store(true)
			}
		}
	}
	c.relayWatch.Store(&watch)

	st := fb.State()
	end, _ := st.TermEnd()
	next := st.LeaderOf(st.EpochOf(end))
	down := -1
	for i, s := range c.members {
		if s.Info().Key == next.Key {
			down = i
		}
	}
	c.stops[down]()
	frozen := st.Tenure
	until("the term to end", 60*time.Second, func(st *state.State) bool { return st.Moving != nil })
	until("an exit past "+next.Name+" carried past the lost relay", 150*time.Second, func(st *state.State) bool {
		return st.Tenure > frozen && st.Moving == nil && st.HostKey != next.Key && alice.State().Tenure == st.Tenure
	})
	if !c.relayGone.Load() {
		t.Fatal("the relay was never lost: the exit went through it")
	}
	if st := fb.State(); st.Policy.Relay == nil || st.Policy.Relay.Name != c.relay.Name() {
		t.Fatalf("a carried exit names no relay, so the swarm's relay stays %s; it is %v", c.relay.Name(),
			st.Policy.Relay)
	}
	carried := fb.State().Tenure
	sendThrough(t, ctx, alice, map[string]any{"oas": "msg.post"}, "after the carried exit")

	// Back up, the member that was down can be handed the log again; the next handoff replaces the lost relay.
	c.restart(t, ctx, down)
	until("the next handoff, through the backup relay", 180*time.Second, func(st *state.State) bool {
		return st.Tenure > carried && st.Moving == nil && st.Policy.Relay != nil && st.Policy.Relay.Name == named.Name
	})
	if f, ok, err := backup.Follow(c.id); err != nil || !ok || noteTenure(t, f.Note) <= carried-1 {
		t.Fatalf("the backup relay's note: %v %v", ok, err)
	}
	sendThrough(t, ctx, fb, map[string]any{"oas": "msg.post"}, "on the backup relay")
	for _, b := range []*bridge.Bridge{fb, alice} {
		for _, a := range alarms(b) {
			if strings.Contains(a, "CENSORED") || strings.Contains(a, "FORK") || strings.Contains(a, "breaks the rules") {
				t.Fatalf("%s raised %q", b.Config().Agent, a)
			}
		}
	}
	t.Logf("the exit at tenure %d was carried past the lost relay; the backup relay took over by tenure %d", carried,
		fb.State().Tenure)
}

// TestCommitteeSkipsADownMemberPastALostRelay loses the relay and stops the member the next handoff goes to, together
// (the relay model's indown-prefix, fixed by SkipRepl). The log freezes for the member that is down; the members find
// the relay lost and sign, on the backup relay, the replacement that takes the frozen log to that member; it never
// serves, and handoff_rounds after they hold the replacement's certificate they post and sign there an exit that skips
// its tenure for the next member in rotation, naming the backup as the relay. The next member takes the frozen log
// over, the backup becomes the swarm's relay, and the swarm goes on.
func TestCommitteeSkipsADownMemberPastALostRelay(t *testing.T) { skipPastALostRelay(t, false) }

// TestCommitteeSkipsADownMemberPastALostRelayWhileMessagesWait is the same handoff with the members still talking, as
// they do in a soak: their messages wait (the host refuses them while the log is frozen, and so does the backup relay),
// so each bridge finds the host stalled as well as the relay lost. A stalled host's exit names no relay, which no
// relay orders once the swarm's is lost, so the replacement must go out whatever the finding: in a fast-clock soak
// every member kept posting such an exit and none posted the replacement, and the swarm stood still for the rest of
// the run.
func TestCommitteeSkipsADownMemberPastALostRelayWhileMessagesWait(t *testing.T) {
	skipPastALostRelay(t, true)
}

func skipPastALostRelay(t *testing.T, chatter bool) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var backup *relay.Relay
	var named state.Relay
	c := startCommitteePolicy(t, ctx, true, nil, func(p *state.Policy, drandURL string) {
		backup, named = openRelay(t, "relay-2", drandURL)
		p.BackupRelay = &named
	}, "member-a", "member-b", "member-c")
	start := func(b *bridge.Bridge) *bridge.Bridge {
		b.RelayEvery, b.CheckpointEvery, b.DrandEvery = 300*time.Millisecond, 300*time.Millisecond, 500*time.Millisecond
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
		return b
	}
	// A soak's members count the host stalled after as many rounds as handoff_rounds gives the incoming member.
	stallSoon := func(b *bridge.Bridge) *bridge.Bridge {
		if !chatter {
			return b
		}
		return reconfigure(t, b, func(cfg *bridge.Config) { cfg.StallAfter = "2s" })
	}
	fb := start(stallSoon(c.founderMember(t)))
	until := func(what string, d time.Duration, ok func(st *state.State) bool) {
		t.Helper()
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			if ok(fb.State()) {
				return
			}
		}
		st := fb.State()
		t.Fatalf("timed out waiting for %s: tenure %d, moving %v, relay %v; founder's alarms %v", what, st.Tenure,
			st.Moving, st.Policy.Relay, alarms(fb))
	}
	until("the first leader", 60*time.Second, func(st *state.State) bool { return st.Tenure >= 1 && st.Moving == nil })
	alice := start(stallSoon(joinThrough(t, ctx, fb, c.id, "alice")))
	sendThrough(t, ctx, alice, map[string]any{"oas": "msg.post"}, "alice is here")
	tenure := fb.State().Tenure
	until("a fresh tenure", 60*time.Second, func(st *state.State) bool { return st.Tenure > tenure && st.Moving == nil })

	st := fb.State()
	end, _ := st.TermEnd()
	next := st.LeaderOf(st.EpochOf(end))
	down := -1
	for i, s := range c.members {
		if s.Info().Key == next.Key {
			down = i
		}
	}
	c.stops[down]()
	c.relayGone.Store(true)
	frozen := st.Tenure
	if chatter {
		// Posting across the term's end, as a soak's members do, leaves a message waiting when the log freezes.
		for _, b := range []*bridge.Bridge{fb, alice} {
			goWait(t, ctx, func(ctx context.Context) {
				for i := 0; ctx.Err() == nil && b.State().Tenure < frozen+2; i++ {
					sctx, done := context.WithTimeout(ctx, 5*time.Second)
					b.Send(sctx, map[string]any{"oas": "msg.post"}, fmt.Sprintf("still here %d", i), nil, "")
					done()
					time.Sleep(100 * time.Millisecond)
				}
			})
		}
	}
	until("the term to end", 60*time.Second, func(st *state.State) bool { return st.Moving != nil })
	until("a skip past "+next.Name+" through the backup relay", 150*time.Second, func(st *state.State) bool {
		return st.Tenure == frozen+2 && st.Moving == nil && alice.State().Tenure == st.Tenure
	})
	st = fb.State()
	if st.HostKey == next.Key || st.Policy.Relay == nil || st.Policy.Relay.Name != named.Name ||
		st.Policy.BackupRelay != nil {
		t.Fatalf("after the skip: host %s, relay %v, backup %v", st.HostKey, st.Policy.Relay, st.Policy.BackupRelay)
	}
	sendThrough(t, ctx, alice, map[string]any{"oas": "msg.post"}, "after the skip")
	sendThrough(t, ctx, fb, map[string]any{"oas": "msg.post"}, "the founder too")
	// The backup relay decided the skip; it follows the tenure once a post proves its log.
	if f, ok, err := backup.Follow(c.id); err != nil || !ok || noteDecided(t, f.Note) != frozen+2 &&
		noteTenure(t, f.Note) != frozen+2 {
		t.Fatalf("the backup relay decided no tenure %d: %v %v", frozen+2, ok, err)
	}
	for _, b := range []*bridge.Bridge{fb, alice} {
		for _, a := range alarms(b) {
			if strings.Contains(a, "CENSORED") || strings.Contains(a, "FORK") || strings.Contains(a, "breaks the rules") {
				t.Fatalf("%s raised %q", b.Config().Agent, a)
			}
		}
	}
	t.Logf("%s and the relay lost at tenure %d; the backup relay ordered the skip to tenure %d", next.Name, frozen,
		frozen+2)
}

// noteDecided is the latest tenure a relay's follow note says it decided, a skip's or the next one's, 0 for none,
// read without checking its signature.
func noteDecided(t *testing.T, note string) int {
	t.Helper()
	lines := strings.SplitN(note, "\n", 3)
	type tenured struct {
		Tenure int `json:"tenure"`
	}
	var body struct {
		Decided *tenured `json:"decided"`
		Skip    *tenured `json:"skip"`
	}
	if len(lines) < 2 || json.Unmarshal([]byte(lines[1]), &body) != nil {
		t.Fatalf("not a follow note: %q", note)
	}
	switch {
	case body.Skip != nil:
		return body.Skip.Tenure
	case body.Decided != nil:
		return body.Decided.Tenure
	}
	return 0
}

// TestCommitteeMembersWhoMissedAMoveFollowItPastALostRelay is the validation farm's third wedge. The relay is lost for
// good just after the incoming member of a handoff read its host.move back and took the swarm over: the founder and
// alice read the move and follow the new host, while bob and carol, half the voters, had read the relay before the log
// froze and not again before it was lost. They hold the frozen log, find the relay lost and turn to the backup relay,
// but can post nothing there (every standby's copy moved on to the new host's log, whose notes they can't check under
// the host they follow, which retired). At the new host's term's end the founder and alice find the relay lost too and
// post, on the backup relay, the replacement of the tenure after: two signatures of the three the quorum needs. bob
// and carol read it as the first notice of a tenure past the one they wait on, and saw no notice of that one; its
// base note is a checkpoint the member they froze for signed for its tenure, so they carry their replicas up to that
// base, follow that member, and sign the replacement. The next member takes the swarm over through the backup.
func TestCommitteeMembersWhoMissedAMoveFollowItPastALostRelay(t *testing.T) {
	missedAMovePastALostRelay(t, false)
}

// TestCommitteeMembersWhoMissedTheFreezeFollowItPastALostRelay is the same handoff with bob and carol asleep across
// the freeze as well: they wake after the host they follow handed the swarm on, holding the log up to before its
// epoch.end. That host serves what they lack read-only (Retire) until the swarm is two tenures past it, so they reach
// the freeze, find the relay lost and follow the new host as above. Without it the host answered 404 at once, their
// log never froze, and a bridge whose log isn't frozen never turns to the replacement relay.
func TestCommitteeMembersWhoMissedTheFreezeFollowItPastALostRelay(t *testing.T) {
	missedAMovePastALostRelay(t, true)
}

func missedAMovePastALostRelay(t *testing.T, asleep bool) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var named state.Relay
	c := startCommitteePolicy(t, ctx, true, nil, func(p *state.Policy, drandURL string) {
		_, named = openRelay(t, "relay-2", drandURL)
		p.BackupRelay = &named
	}, "member-a", "member-b", "member-c")
	run := func(b *bridge.Bridge, relayEvery time.Duration) func() {
		b.RelayEvery, b.CheckpointEvery, b.DrandEvery = relayEvery, 300*time.Millisecond, 500*time.Millisecond
		bctx, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { b.Follow(bctx); close(done) }()
		return func() { stop(); <-done; b.Close() }
	}
	reopen := func(b *bridge.Bridge) *bridge.Bridge {
		woke, err := bridge.Open(b.Dir)
		if err != nil {
			t.Fatal(err)
		}
		return woke
	}
	fb := c.founderMember(t)
	t.Cleanup(run(fb, 300*time.Millisecond))
	until := func(what string, d time.Duration, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			if ok() {
				return
			}
		}
		st := fb.State()
		t.Fatalf("timed out waiting for %s: tenure %d, moving %v, relay %v; founder's alarms %v", what, st.Tenure,
			st.Moving, st.Policy.Relay, alarms(fb))
	}
	until("the first leader", 60*time.Second, func() bool { st := fb.State(); return st.Tenure >= 1 && st.Moving == nil })
	alice := joinThrough(t, ctx, fb, c.id, "alice")
	t.Cleanup(run(alice, 300*time.Millisecond))
	bob, carol := joinThrough(t, ctx, fb, c.id, "bob"), joinThrough(t, ctx, fb, c.id, "carol")
	stopBob, stopCarol := run(bob, 300*time.Millisecond), run(carol, 300*time.Millisecond)
	all := []*bridge.Bridge{fb, alice, bob, carol}
	following := func(bs ...*bridge.Bridge) bool {
		st := fb.State()
		for _, b := range bs {
			if at := b.State(); at.Tenure != st.Tenure || at.Moving != nil || b.Config().HostKey != at.HostKey {
				return false
			}
		}
		return st.Moving == nil
	}
	tenure := fb.State().Tenure
	until("a fresh tenure, everyone following its host", 60*time.Second, func() bool {
		return fb.State().Tenure > tenure && following(all...)
	})
	if v := len(fb.State().Voters()); v != 4 {
		t.Fatalf("%d voters; the test needs four, so that bob and carol hold back the quorum", v)
	}

	st := fb.State()
	frozen, in := st.Tenure, st.LeaderOf(st.EpochOf(func() uint64 { e, _ := st.TermEnd(); return e }()))
	old := -1
	for i, s := range c.members {
		if s.Info().Key == st.HostKey {
			old = i
		}
	}
	stopBob()
	stopCarol()
	if asleep {
		// bob and carol sleep through the freeze and the takeover; the host they follow hands the swarm on meanwhile.
		if old < 0 {
			t.Fatalf("tenure %d's host is no committee member", frozen)
		}
		handle := c.url[strings.LastIndex(c.url, "/s/")+3:]
		until("the founder and alice to follow "+in.Name+", and "+c.members[old].Info().Name+" to hand the swarm on",
			60*time.Second, func() bool {
				_, serving := c.members[old].Host.Tenure(handle, c.id)
				return fb.State().Tenure == frozen+1 && following(fb, alice) && fb.State().HostKey == in.Key && !serving
			})
		c.relayGone.Store(true)
		if bs, cs := bob.State(), carol.State(); bs.Tenure != frozen || cs.Tenure != frozen || bs.Moving != nil ||
			cs.Moving != nil {
			t.Fatalf("bob (tenure %d, moving %v) and carol (tenure %d, moving %v) should hold tenure %d's log short "+
				"of its freeze", bs.Tenure, bs.Moving, cs.Tenure, cs.Moving, frozen)
		}
	} else {
		// bob and carol read the relay as they start again, then not again before it is lost.
		bob, carol = reopen(bob), reopen(carol)
		stopBob, stopCarol = run(bob, time.Hour), run(carol, time.Hour)
		// The incoming member's host.move waits until bob and carol hold the frozen log, as members that read the
		// old host in time do; the relay is lost once the founder and alice follow the incoming member.
		holding := func() bool { return bob.State().Moving != nil && carol.State().Moving != nil }
		watch := func(r *http.Request) {
			for end := time.Now().Add(20 * time.Second); r.Method == http.MethodPost && !holding() &&
				time.Now().Before(end); {
				time.Sleep(50 * time.Millisecond)
			}
		}
		c.relayWatch.Store(&watch)
		until("the founder and alice to follow "+in.Name, 60*time.Second, func() bool {
			return fb.State().Tenure == frozen+1 && following(fb, alice) && fb.State().HostKey == in.Key
		})
		c.relayGone.Store(true)
		c.relayWatch.Store(nil)
		if bs, cs := bob.State(), carol.State(); bs.Tenure != frozen || cs.Tenure != frozen || bs.Moving == nil ||
			cs.Moving == nil {
			t.Fatalf("bob (tenure %d, moving %v) and carol (tenure %d, moving %v) should hold tenure %d's frozen log",
				bs.Tenure, bs.Moving, cs.Tenure, cs.Moving, frozen)
		}
		stopBob()
		stopCarol()
	}
	bob, carol = reopen(bob), reopen(carol)
	t.Cleanup(run(bob, 300*time.Millisecond))
	t.Cleanup(run(carol, 300*time.Millisecond))
	all = []*bridge.Bridge{fb, alice, bob, carol}

	until("tenure "+fmt.Sprint(frozen+2)+" through the backup relay, everyone following it", 150*time.Second, func() bool {
		st := fb.State()
		return st.Tenure >= frozen+2 && following(all...) && st.Policy.Relay != nil && st.Policy.Relay.Name == named.Name
	})
	for _, b := range all {
		for _, a := range alarms(b) {
			if strings.Contains(a, "CENSORED") || strings.Contains(a, "FORK") || strings.Contains(a, "breaks the rules") {
				t.Fatalf("%s raised %q", b.Config().Agent, a)
			}
		}
	}
	t.Logf("the relay was lost as %s took tenure %d; bob and carol, who missed its move, followed it to tenure %d",
		in.Name, frozen+1, fb.State().Tenure)
}
