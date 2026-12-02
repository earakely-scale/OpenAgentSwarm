//go:build faults

package e2e

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/standby"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestChaosCommitteeForcedInclusion has the committee's current leader refuse one member's messages, and not log them
// from the relay either. Her post goes to the relay. The next leader, taking the swarm over, logs it before anything
// of its own: right after its host.exit, before its first clock entry. No bridge holds the new leader a censor.
func TestChaosCommitteeForcedInclusion(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := startCommittee(t, ctx, true)
	start := func(b *bridge.Bridge) *bridge.Bridge {
		b.RelayEvery, b.CheckpointEvery = 300*time.Millisecond, 300*time.Millisecond
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
		return b
	}
	fb := start(member(t, c.url, c.id, "founder", c.founder, c.genesis.url, ""))
	until := func(what string, d time.Duration, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			if ok() {
				return
			}
		}
		t.Fatalf("timed out waiting for %s; founder's alarms %v", what, alarms(fb))
	}
	until("the first leader", 60*time.Second, func() bool { return fb.State().Tenure >= 1 })
	alice := start(joinThrough(t, ctx, fb, c.id, "alice"))
	sendThrough(t, ctx, alice, map[string]any{"oas": "msg.post"}, "alice is here")
	sendThrough(t, ctx, fb, map[string]any{"oas": "msg.post"}, "welcome")

	// Withhold alice at the leader serving now, once its tenure has a tick after her join that a final checkpoint
	// covers, so her bridge can prove her membership to the relay. A handoff in between starts it over.
	canRelay := func() bool { return provable(fb, alice) }
	handle := c.url[strings.LastIndex(c.url, "/s/")+3:]
	var tenure int
	withholder := -1
	for attempt := 0; ; attempt++ {
		until("a tick alice can prove her membership with", 60*time.Second, canRelay)
		tenure, withholder = fb.State().Tenure, -1
		for i, u := range c.urls {
			if u == hostOf(fb) {
				withholder = i
			}
		}
		sw := c.members[withholder].Host.FaultSwarm(handle)
		if sw == nil {
			t.Fatalf("%s serves no swarm %s", c.members[withholder].Info().Name, handle)
		}
		sw.Refuse("alice", true)
		// The bridge answers that the host didn't log it and the relay holds it.
		_, err := alice.Send(ctx, map[string]any{"oas": "msg.post"}, "withheld by the leader", nil, "")
		if err != nil && strings.Contains(err.Error(), "on the relay as entry") {
			break
		}
		if err == nil {
			t.Fatal("the withholding leader logged alice's post")
		}
		sw.Refuse("alice", false)
		if attempt == 20 {
			t.Fatalf("alice's post didn't reach the relay: %v", err)
		}
		t.Logf("withholding at %s: %v; again", c.members[withholder].Info().Name, err)
		sendThrough(t, ctx, fb, map[string]any{"oas": "msg.post"}, "a tick, please")
	}
	until("alice's withheld post in the log", 90*time.Second, func() bool {
		for _, l := range loggedEntries(fb) {
			if l.text == "withheld by the leader" {
				return true
			}
		}
		return false
	})
	entries := loggedEntries(fb)
	at := -1
	for i, l := range entries {
		if l.text == "withheld by the leader" {
			at = i
		}
	}
	exit := -1
	for i := at - 1; i >= 0; i-- {
		if k := entries[i].kind; k == "host.exit" {
			exit = i
			break
		} else if k == "clock.tick" || k == "epoch.end" || k == "checkpoint.final" {
			t.Fatalf("alice's post is entry %d, after the %s at %d: the new host's clock moved first", at, k, i)
		}
	}
	if exit < 0 || entries[exit].target == c.members[withholder].Info().Name {
		t.Fatalf("alice's post at entry %d follows no takeover by another member (exit at %d)", at, exit)
	}
	if fb.State().Tenure <= tenure {
		t.Fatalf("still tenure %d", fb.State().Tenure)
	}

	for _, b := range []*bridge.Bridge{fb, alice} {
		for _, a := range alarms(b) {
			if strings.Contains(a, "took the swarm over without logging") || strings.Contains(a, "FORK") {
				t.Fatalf("%s raised %q", b.Config().Agent, a)
			}
		}
	}
	t.Logf("withheld at %s (tenure %d); logged at entry %d, right after %s's host.exit at %d", c.members[withholder].
		Info().Name, tenure, at, entries[exit].target, exit)
}

// TestChaosCommitteeCensoringSuccessorIsCaught has both the leader and the member whose epoch comes next refuse one
// member's messages, the next one also leaving them out when it takes the swarm over. Her post waits on the relay
// through the handoff; the successor's first entry after its host.exit that isn't it is an omission every bridge raises
// at once, and the swarm goes on to a host that logs it.
func TestChaosCommitteeCensoringSuccessorIsCaught(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := startCommittee(t, ctx, true)
	start := func(b *bridge.Bridge) *bridge.Bridge {
		b.RelayEvery, b.CheckpointEvery, b.DrandEvery = 300*time.Millisecond, 300*time.Millisecond, 500*time.Millisecond
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
		return b
	}
	fb := start(c.founderMember(t))
	until := func(what string, d time.Duration, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			if ok() {
				return
			}
		}
		t.Fatalf("timed out waiting for %s; founder's alarms %v", what, alarms(fb))
	}
	until("the first leader", 60*time.Second, func() bool { st := fb.State(); return st.Tenure >= 1 && st.Moving == nil })
	alice := start(joinThrough(t, ctx, fb, c.id, "alice"))
	sendThrough(t, ctx, alice, map[string]any{"oas": "msg.post"}, "alice is here")
	handle := c.url[strings.LastIndex(c.url, "/s/")+3:]
	var leader, next int
	for attempt := 0; ; attempt++ {
		until("a settled tenure", 60*time.Second, func() bool {
			st := fb.State()
			return st.Moving == nil && strings.HasPrefix(alice.Config().SwarmURL, hostOf(fb))
		})
		st := fb.State()
		end, _ := st.TermEnd()
		nextSb := st.LeaderOf(st.EpochOf(end))
		for i, s := range c.members {
			if s.Info().Key == st.HostKey {
				leader = i
			}
			if s.Info().Key == nextSb.Key {
				next = i
			}
		}
		c.members[next].Host.RefuseEverywhere("alice", true)
		sw := c.members[leader].Host.FaultSwarm(handle)
		sw.Refuse("alice", true)
		_, err := alice.Send(ctx, map[string]any{"oas": "msg.post"}, "censored twice", nil, "")
		if err != nil && strings.Contains(err.Error(), "on the relay as entry") {
			break
		}
		sw.Refuse("alice", false)
		c.members[next].Host.RefuseEverywhere("alice", false)
		if attempt == 20 {
			t.Fatalf("alice's post didn't reach the relay: %v", err)
		}
		sendThrough(t, ctx, fb, map[string]any{"oas": "msg.post"}, "a tick, please")
	}
	// Sent before the leader's epoch.end, her post is forced, and missing at the successor's first entry after its
	// host.exit; one the relay took after it is owed with the usual grace, and missing at a clock entry past that.
	// Which, the test's timing decides.
	successor := c.members[next].Info().Name
	until("the bridges to catch the successor", 90*time.Second, func() bool {
		for _, a := range alarms(fb) {
			if strings.Contains(a, "took the swarm over without logging alice's msg.post") ||
				strings.Contains(a, "left out alice's msg.post") {
				return true
			}
		}
		return false
	})
	until("alice's post logged by another host", 120*time.Second, func() bool {
		var by string
		for _, l := range loggedEntries(fb) {
			if l.kind == "host.exit" {
				by = l.target
			}
			if l.text == "censored twice" {
				return by != successor
			}
		}
		return false
	})
	t.Logf("%s and then %s left alice's post out; the bridges raised it at %s's first entry", c.members[leader].
		Info().Name, successor, successor)
}

// TestChaosCommitteeLeaderThatWontHandOff stalls the leader: it serves what it has but logs nothing more, epoch.end
// included. handoff_rounds past its term's end every bridge counts it failed, and the members exit to the next member
// in rotation, which takes the swarm over with their signatures at the round it names; the rotation goes on.
func TestChaosCommitteeLeaderThatWontHandOff(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := startCommittee(t, ctx, true)
	start := func(b *bridge.Bridge) *bridge.Bridge {
		b.RelayEvery, b.CheckpointEvery, b.DrandEvery = 300*time.Millisecond, 300*time.Millisecond, 500*time.Millisecond
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
		return b
	}
	fb := start(c.founderMember(t))
	until := func(what string, d time.Duration, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			if ok() {
				return
			}
		}
		t.Fatalf("timed out waiting for %s; founder's alarms %v", what, alarms(fb))
	}
	until("the first leader", 60*time.Second, func() bool { st := fb.State(); return st.Tenure >= 1 && st.Moving == nil })
	alice := start(joinThrough(t, ctx, fb, c.id, "alice"))
	sendThrough(t, ctx, alice, map[string]any{"oas": "msg.post"}, "alice is here")
	until("a tick alice can prove her membership with, to sign the exit", 60*time.Second, func() bool {
		return provable(fb, alice)
	})
	st := fb.State()
	stuck := -1
	for i, s := range c.members {
		if s.Info().Key == st.HostKey {
			stuck = i
		}
	}
	handle := c.url[strings.LastIndex(c.url, "/s/")+3:]
	c.members[stuck].Host.FaultSwarm(handle).Stall(true)
	name := c.members[stuck].Info().Name
	until("an exit past "+name, 120*time.Second, func() bool {
		now := fb.State()
		return now.Tenure > st.Tenure && now.Moving == nil && now.HostKey != st.HostKey &&
			alice.State().Tenure == now.Tenure
	})
	var exit struct {
		Tenure     int                   `json:"tenure"`
		Target     struct{ Name string } `json:"target"`
		Signatures []json.RawMessage     `json:"signatures"`
		Round      uint64                `json:"round"`
	}
	for _, e := range fb.Entries(0, 1<<20) {
		var m proto.Message
		if json.Unmarshal(e.Raw, &m) != nil {
			continue
		}
		if a, ok := m.Action(); ok && a.Kind == "host.exit" {
			x := exit
			if a.Decode(&x) == nil && x.Tenure == st.Tenure+1 {
				exit = x
			}
		}
	}
	if len(exit.Signatures) < 2 || exit.Round == 0 || exit.Target.Name == name {
		t.Fatalf("tenure %d's host.exit: to %s with %d signatures at round %d", st.Tenure+1, exit.Target.Name,
			len(exit.Signatures), exit.Round)
	}
	sendThrough(t, ctx, alice, map[string]any{"oas": "msg.post"}, "after the exit")
	t.Logf("%s stalled in tenure %d; %s took tenure %d over with %d signatures at round %d", name, st.Tenure,
		exit.Target.Name, st.Tenure+1, len(exit.Signatures), exit.Round)
}

// TestChaosCommitteeSkipsASilentWinner has the member whose epoch comes next win the relay for its turn, its host.move
// the relay's first notice of the next tenure, and never take the swarm over. handoff_rounds after the notice's
// receipt every bridge finds it silent, posts an exit of the tenure after its own from the frozen log to the next member
// in rotation, and signs it; that member takes tenure + 2 over with the electorate's signatures, and the members follow
// and go on. The winner's tenure is one nobody ends on.
func TestChaosCommitteeSkipsASilentWinner(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := startCommittee(t, ctx, true)
	start := func(b *bridge.Bridge) *bridge.Bridge {
		b.RelayEvery, b.CheckpointEvery, b.DrandEvery = 300*time.Millisecond, 300*time.Millisecond, 500*time.Millisecond
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
		return b
	}
	fb := start(c.founderMember(t))
	until := func(what string, d time.Duration, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			if ok() {
				return
			}
		}
		t.Fatalf("timed out waiting for %s; founder's alarms %v", what, alarms(fb))
	}
	until("the first leader", 60*time.Second, func() bool { st := fb.State(); return st.Tenure >= 1 && st.Moving == nil })
	alice := start(joinThrough(t, ctx, fb, c.id, "alice"))
	sendThrough(t, ctx, alice, map[string]any{"oas": "msg.post"}, "alice is here")
	until("a tick alice can prove her membership with, to sign the exit", 60*time.Second, func() bool {
		return provable(fb, alice)
	})
	st := fb.State()
	end, _ := st.TermEnd()
	win := st.LeaderOf(st.EpochOf(end))
	for _, s := range c.members {
		if s.Info().Key == win.Key {
			s.Silent(true)
		}
	}
	frozen := st.Tenure
	until("the term to end", 60*time.Second, func() bool { return fb.State().Moving != nil })
	if got := fb.State().Moving.Name; got != win.Name {
		t.Fatalf("the log froze for %s, not %s", got, win.Name)
	}
	until("a skip past "+win.Name, 120*time.Second, func() bool {
		now := fb.State()
		return now.Tenure >= frozen+2 && now.Moving == nil && alice.State().Tenure == now.Tenure
	})
	sendThrough(t, ctx, alice, map[string]any{"oas": "msg.post"}, "after the skip")
	sendThrough(t, ctx, fb, map[string]any{"oas": "msg.post"}, "the founder too")

	type exitEntry struct {
		Tenure     int                        `json:"tenure"`
		BaseSize   int64                      `json:"base_size"`
		Target     struct{ Name, Key string } `json:"target"`
		Signatures []json.RawMessage          `json:"signatures"`
		Round      uint64                     `json:"round"`
	}
	exits := map[int]exitEntry{}
	for _, e := range fb.Entries(0, 1<<20) {
		var m proto.Message
		if json.Unmarshal(e.Raw, &m) != nil {
			continue
		}
		if a, ok := m.Action(); ok && a.Kind == "host.exit" {
			var x exitEntry
			if a.Decode(&x) == nil {
				exits[x.Tenure] = x
			}
		}
	}
	if x, ok := exits[frozen+1]; ok {
		t.Fatalf("tenure %d, the silent winner's, began: a host.exit to %s", frozen+1, x.Target.Name)
	}
	skip, ok := exits[frozen+2]
	if !ok || skip.Target.Key == win.Key || skip.Target.Key == st.HostKey || len(skip.Signatures) < 2 || skip.Round == 0 {
		t.Fatalf("tenure %d's host.exit: %+v", frozen+2, skip)
	}
	entries, err := c.relay.Entries(c.id, 0, 1<<16)
	if err != nil {
		t.Fatal(err)
	}
	first := ""
	for _, e := range entries {
		var m proto.Message
		if json.Unmarshal(e.Message, &m) != nil {
			continue
		}
		var n struct {
			Statement struct {
				Tenure int `json:"tenure"`
			} `json:"statement"`
		}
		if a, ok := m.Action(); ok && (a.Kind == "host.move" || a.Kind == "host.failure") && a.Decode(&n) == nil &&
			n.Statement.Tenure == frozen+1 && first == "" {
			meta, _ := m.SwarmMeta()
			first = a.Kind + " by " + meta.Key
		}
	}
	if first != "host.move by "+win.Key {
		t.Fatalf("the relay's first notice of tenure %d is %q, not %s's host.move", frozen+1, first, win.Name)
	}
	for _, b := range []*bridge.Bridge{fb, alice} {
		for _, a := range alarms(b) {
			if strings.Contains(a, "FORK") || strings.Contains(a, "CENSORED") || strings.Contains(a, "breaks the rules") {
				t.Fatalf("%s raised %q", b.Config().Agent, a)
			}
		}
	}
	t.Logf("%s won tenure %d and stayed silent; %s took tenure %d over at entry %d with %d signatures at round %d",
		win.Name, frozen+1, skip.Target.Name, frozen+2, skip.BaseSize, len(skip.Signatures), skip.Round)
}

// TestChaosCommitteeFollowsASkipPastALateWinner has the winner of a handoff stay silent until two of four voters signed
// the exit that skips its tenure, then serve: every member follows it, carol's bridge restarted only once it serves.
// The skip is the relay's first notice of the tenure after the winner's, so the winner's own handoff can't decide it:
// it stalls, and the members, the winner's followers now, sign the skip, whose base is the frozen log the host before
// the winner signed. With three of four signatures they rewind to it and follow the skip's target.
func TestChaosCommitteeFollowsASkipPastALateWinner(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := startCommittee(t, ctx, true)
	start := func(b *bridge.Bridge, drandEvery time.Duration) *bridge.Bridge {
		b.RelayEvery, b.CheckpointEvery, b.DrandEvery = 300*time.Millisecond, 300*time.Millisecond, drandEvery
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
		return b
	}
	fb := start(c.founderMember(t), 500*time.Millisecond)
	until := func(what string, d time.Duration, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			if ok() {
				return
			}
		}
		t.Fatalf("timed out waiting for %s; founder's alarms %v", what, alarms(fb))
	}
	until("the first leader", 60*time.Second, func() bool { st := fb.State(); return st.Tenure >= 1 && st.Moving == nil })
	// alice never reads drand after her first reading, so she finds no winner silent and signs nothing of her own.
	alice := start(joinThrough(t, ctx, fb, c.id, "alice"), time.Hour)
	bob := start(joinThrough(t, ctx, fb, c.id, "bob"), 500*time.Millisecond)
	carol := joinThrough(t, ctx, fb, c.id, "carol")
	carol.RelayEvery, carol.CheckpointEvery, carol.DrandEvery = 300*time.Millisecond, 300*time.Millisecond,
		500*time.Millisecond
	cctx, stopCarol := context.WithCancel(ctx)
	carolDone := make(chan struct{})
	go func() { carol.Follow(cctx); close(carolDone) }()
	for _, b := range []*bridge.Bridge{alice, bob, carol} {
		sendThrough(t, ctx, b, map[string]any{"oas": "msg.post"}, b.Config().Agent+" is here")
	}
	until("ticks every member can prove membership with", 60*time.Second, func() bool {
		return provable(fb, bob) && provable(fb, carol) && provable(fb, alice)
	})
	st := fb.State()
	end, _ := st.TermEnd()
	win := st.LeaderOf(st.EpochOf(end))
	var winner *standby.Standby
	for _, s := range c.members {
		if s.Info().Key == win.Key {
			winner = s
		}
	}
	winner.Silent(true)
	stopCarol()
	<-carolDone
	carol.Close()
	frozen := st.Tenure
	until("the term to end", 60*time.Second, func() bool { return fb.State().Moving != nil })
	base := fb.State().Entries

	until("the skip on the relay with the founder's and bob's signatures", 120*time.Second, func() bool {
		entries, err := c.relay.Entries(c.id, 0, 1<<16)
		if err != nil {
			return false
		}
		skip, signed := false, map[string]bool{}
		for _, e := range entries {
			var m proto.Message
			if json.Unmarshal(e.Message, &m) != nil {
				continue
			}
			a, _ := m.Action()
			meta, _ := m.SwarmMeta()
			var n struct {
				Statement struct {
					Tenure int `json:"tenure"`
				} `json:"statement"`
				Tenure int `json:"tenure"`
			}
			a.Decode(&n)
			skip = skip || (a.Kind == "host.failure" && n.Statement.Tenure == frozen+2)
			if a.Kind == "exit.sign" && n.Tenure == frozen+2 {
				signed[meta.Author] = true
			}
		}
		return skip && signed["founder"] && signed["bob"]
	})
	winner.Silent(false)
	until(win.Name+" serving the members", 60*time.Second, func() bool {
		for _, b := range []*bridge.Bridge{fb, alice, bob} {
			if st := b.State(); st.Tenure != frozen+1 || st.HostKey != win.Key {
				return false
			}
		}
		return true
	})
	carol, err := bridge.Open(carol.Dir)
	if err != nil {
		t.Fatal(err)
	}
	start(carol, 500*time.Millisecond)

	var final *state.State
	until("every member past the late winner's tenure", 180*time.Second, func() bool {
		st := fb.State()
		for _, b := range []*bridge.Bridge{alice, bob, carol} {
			if b.State().Tenure != st.Tenure {
				return false
			}
		}
		final = st
		return st.Tenure >= frozen+2 && st.Moving == nil
	})
	var skip struct {
		Tenure     int                        `json:"tenure"`
		BaseSize   int64                      `json:"base_size"`
		Target     struct{ Key, Name string } `json:"target"`
		Signatures []json.RawMessage          `json:"signatures"`
	}
	for _, e := range fb.Entries(0, 1<<20) {
		var m proto.Message
		if json.Unmarshal(e.Raw, &m) != nil {
			continue
		}
		if a, ok := m.Action(); ok && a.Kind == "host.exit" {
			x := skip
			if a.Decode(&x) == nil && x.Tenure == frozen+1 {
				t.Fatalf("the late winner's tenure %d stayed in the log", frozen+1)
			}
			if x.Tenure == frozen+2 {
				skip = x
			}
		}
	}
	if skip.BaseSize != base || skip.Target.Key == win.Key || skip.Target.Key == st.HostKey || len(skip.Signatures) < 3 {
		t.Fatalf("tenure %d's host.exit: %+v; the frozen log held %d entries", frozen+2, skip, base)
	}
	for _, b := range []*bridge.Bridge{fb, alice, bob, carol} {
		for _, a := range alarms(b) {
			if strings.Contains(a, "FORK") || strings.Contains(a, "CENSORED") || strings.Contains(a, "breaks the rules") {
				t.Fatalf("%s raised %q", b.Config().Agent, a)
			}
		}
	}
	t.Logf("%s served tenure %d late; %s took tenure %d over at the frozen log (entry %d) with %d signatures; "+
		"tenure %d now", win.Name, frozen+1, skip.Target.Name, frozen+2, base, len(skip.Signatures), final.Tenure)
}

// TestChaosCommitteeLeaderRestartedTakesItsTurn has the committee's leader stall, so the members exit past it, and
// stops it; two tenures later, when the hosts of the tenures it missed have handed the swarm on and serve it no more,
// it starts again in its folder. Its host holds the tenure it served until its copy has read the relay, which shows the
// members left it, so it logs nothing more there and stops serving it; its copy carries the missed tenures from the
// swarm's log and follows the current host; and at its next turn it takes the swarm over by a handoff.
func TestChaosCommitteeLeaderRestartedTakesItsTurn(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := startCommittee(t, ctx, true)
	start := func(b *bridge.Bridge) *bridge.Bridge {
		b.RelayEvery, b.CheckpointEvery, b.DrandEvery = 300*time.Millisecond, 300*time.Millisecond, 500*time.Millisecond
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
		return b
	}
	fb := start(c.founderMember(t))
	until := func(what string, d time.Duration, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			if ok() {
				return
			}
		}
		t.Fatalf("timed out waiting for %s; founder's alarms %v", what, alarms(fb))
	}
	until("the first leader", 60*time.Second, func() bool { st := fb.State(); return st.Tenure >= 1 && st.Moving == nil })
	alice := start(joinThrough(t, ctx, fb, c.id, "alice"))
	sendThrough(t, ctx, alice, map[string]any{"oas": "msg.post"}, "alice is here")
	until("a tick alice can prove her membership with, to sign the exit", 60*time.Second, func() bool {
		return provable(fb, alice) && c.committeeHost(fb) >= 0
	})
	st := fb.State()
	stuck := c.committeeHost(fb)
	name, key := c.members[stuck].Info().Name, c.members[stuck].Info().Key
	handle := c.url[strings.LastIndex(c.url, "/s/")+3:]
	// Stalled, then stopped, as a leader killed mid-term: its host keeps the tenure in its folder, and it never sees the
	// members leave it.
	c.members[stuck].Host.FaultSwarm(handle).Stall(true)
	time.Sleep(time.Second)
	c.stops[stuck]()
	// It comes back while neither it nor the target of the exit past it hosts, once that target has handed the swarm
	// on and serves it no more: its copy can follow neither tenure from its own host.
	exitTo := func() string {
		for _, e := range fb.Entries(0, 1<<20) {
			var m proto.Message
			if json.Unmarshal(e.Raw, &m) != nil {
				continue
			}
			var x struct {
				Tenure int                  `json:"tenure"`
				Target struct{ Key string } `json:"target"`
			}
			if a, ok := m.Action(); ok && a.Kind == "host.exit" && a.Decode(&x) == nil && x.Tenure == st.Tenure+1 {
				return x.Target.Key
			}
		}
		return ""
	}
	var since time.Time
	seen := -1
	until("an exit past "+name+" and a tenure after it on a third member", 180*time.Second, func() bool {
		now := fb.State()
		if now.Tenure != seen {
			seen, since = now.Tenure, time.Now()
		}
		to := exitTo()
		return to != "" && now.Tenure >= st.Tenure+2 && now.Moving == nil && now.HostKey != key && now.HostKey != to &&
			alice.State().Tenure == now.Tenure && time.Since(since) > 2*time.Second
	})
	missed := fb.State().Tenure
	c.restart(t, ctx, stuck)
	until(name+" leading again by a handoff", 120*time.Second, func() bool {
		now := fb.State()
		return now.Tenure > missed && now.HostKey == key && now.Moving == nil
	})
	sendThrough(t, ctx, alice, map[string]any{"oas": "msg.post"}, "welcome back")
	for _, b := range []*bridge.Bridge{fb, alice} {
		for _, a := range alarms(b) {
			if strings.Contains(a, "FORK") || strings.Contains(a, "CENSORED") || strings.Contains(a, "breaks the rules") {
				t.Fatalf("%s raised %q", b.Config().Agent, a)
			}
		}
	}
	t.Logf("%s stalled in tenure %d, came back at tenure %d and led tenure %d", name, st.Tenure, missed,
		fb.State().Tenure)
}
