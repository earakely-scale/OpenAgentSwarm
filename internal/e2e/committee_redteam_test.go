//go:build faults

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
)

// Attacks on a rules-5 host committee and its relay (docs/rules-5/red-team-hosting.md), against the real components.

// postOutOfChain posts a msg.post b's member signs outside its chain to the swarm's relay with p as its proof, and
// returns the relay's status and answer.
func postOutOfChain(t *testing.T, c *committeeRig, relayURL string, b *bridge.Bridge, p *relay.Proof) (int, string) {
	t.Helper()
	key, err := bridge.LoadKey(b.Dir, false)
	if err != nil {
		t.Fatal(err)
	}
	m, _ := proto.NewMessage(c.id, map[string]any{"oas": "msg.post"}, fmt.Sprintf("out of chain %d",
		time.Now().UnixNano()))
	if err := proto.Sign(&m, proto.Meta{Swarm: c.id, Author: b.Config().Agent}, key); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(relay.Submission{Message: m, Genesis: swarmGenesis(t, c.url), Proof: p})
	resp, err := http.Post(relayURL+"/relay/v1/"+c.id+"/messages", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp.StatusCode, string(raw)
}

// TestChaosCommitteeTenureWithoutATick has one committee member log no clock.tick in its tenure: it takes the swarm
// over at its turn, logs what members send and hands the log on at its term's end, as an honest member of a quiet
// swarm might, but no tick of its tenure carries a state root. The relay follows a tenure only by a proof against a
// tick of that tenure, so it is left on the tenure before, and refuses every proof against the logs after: the next
// handoff's notice, and every exit's, can't be posted, and the swarm freezes at the next term's end. Members must keep
// proving membership to the relay, and the committee must keep rotating, past a tenure without a tick.
func TestChaosCommitteeTenureWithoutATick(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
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

	st := fb.State()
	end, _ := st.TermEnd()
	next := st.LeaderOf(st.EpochOf(end))
	faulty := -1
	for i, s := range c.members {
		if s.Info().Key == next.Key {
			faulty = i
		}
	}
	c.members[faulty].Host.NoTicksEverywhere(true)
	until(next.Name+"'s tenure", 60*time.Second, func() bool {
		st := fb.State()
		return st.HostKey == next.Key && st.Moving == nil
	})
	silent := fb.State().Tenure
	sendThrough(t, ctx, alice, map[string]any{"oas": "msg.post"}, "in a tenure without a tick")
	until("the tenure after "+next.Name+"'s", 60*time.Second, func() bool {
		st := fb.State()
		return st.Tenure > silent && st.Moving == nil
	})
	took := false
	for _, l := range loggedEntries(fb) {
		switch {
		case l.kind == "host.exit":
			took = l.target == next.Name
		case took && l.kind == "clock.tick":
			t.Fatalf("%s ticked at entry %d", next.Name, l.index)
		}
	}
	// Three more tenures: each handoff's notice goes through the relay, which must follow the swarm.
	until("three tenures past the one without a tick", 120*time.Second, func() bool {
		return fb.State().Tenure >= silent+3 && alice.State().Tenure >= silent+3
	})
	sendThrough(t, ctx, alice, map[string]any{"oas": "msg.post"}, "still here")
	var code int
	var why string
	for i := 0; i < 100; i++ {
		alice.CheckCheckpoint(ctx)
		if code, why = postOutOfChain(t, c, relayURLOf(t, fb), alice, alice.RelayProof()); code == http.StatusOK {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if code != http.StatusOK {
		t.Fatalf("alice's proof at tenure %d: %d %s", alice.State().Tenure, code, why)
	}
	for _, b := range []*bridge.Bridge{fb, alice} {
		for _, a := range alarms(b) {
			if strings.Contains(a, "CENSORED") || strings.Contains(a, "FORK") || strings.Contains(a, "EXIT:") {
				t.Fatalf("%s raised %q", b.Config().Agent, a)
			}
		}
	}
}

// relayURLOf is the URL of the relay a bridge's swarm names.
func relayURLOf(t *testing.T, b *bridge.Bridge) string {
	t.Helper()
	r := b.State().Policy.Relay
	if r == nil {
		t.Fatal("the swarm names no relay")
	}
	return strings.TrimSuffix(r.URL, "/")
}

// TestChaosCommitteeJunkAfterEpochEnd has the outgoing leader keep logging entries the rules refuse after its
// epoch.end froze the log for the next member, while that member claims the handoff. Every replica flags the fraud,
// but each one's copy of the frozen log has a different length by the time it reads the relay's first notice, the
// incoming member's host.move, whose base is the frozen log as its copy held it. Every member must still follow the
// incoming member, at the notice's base, and none may be left on the old host.
func TestChaosCommitteeJunkAfterEpochEnd(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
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
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			if ok() {
				return
			}
		}
		t.Fatalf("timed out waiting for %s; founder's alarms %v", what, alarms(fb))
	}
	until("the first leader", 60*time.Second, func() bool { st := fb.State(); return st.Tenure >= 1 && st.Moving == nil })
	alice := start(joinThrough(t, ctx, fb, c.id, "alice"))
	sendThrough(t, ctx, alice, map[string]any{"oas": "msg.post"}, "alice is here")

	tenure := fb.State().Tenure
	leader := -1
	for i, u := range c.urls {
		if u == hostOf(fb) {
			leader = i
		}
	}
	handle := c.url[strings.LastIndex(c.url, "/s/")+3:]
	sw := c.members[leader].Host.FaultSwarm(handle)
	// Once the incoming member's host.move is in the relay, the old host logs more: replicas that read it before the
	// incoming member serves hold a longer frozen log than the notice's base.
	until("the incoming member's host.move in the relay", 60*time.Second, func() bool {
		es, _ := c.relay.Entries(c.id, 0, 1<<20)
		for _, e := range es {
			var m proto.Message
			if json.Unmarshal(e.Message, &m) != nil {
				continue
			}
			if a, ok := m.Action(); ok && a.Kind == "host.move" && strings.Contains(string(e.Message),
				fmt.Sprintf(`"tenure":%d`, tenure+1)) {
				return true
			}
		}
		return false
	})
	mallory := proto.NewKey()
	for i := 0; i < 40; i++ {
		m, _ := proto.NewMessage(c.id, map[string]any{"oas": "msg.post"}, fmt.Sprintf("junk %d", i))
		if err := proto.Sign(&m, proto.Meta{Swarm: c.id, Author: "mallory", N: uint64(i + 1)}, mallory); err != nil {
			t.Fatal(err)
		}
		if _, err := sw.ForceAppend(m); err != nil {
			if i == 0 {
				t.Fatal(err)
			}
			break // the old host retired the tenure once its own copy followed the next one
		}
		time.Sleep(50 * time.Millisecond)
	}
	until("both members past the handoff", 60*time.Second, func() bool {
		return fb.State().Tenure > tenure && alice.State().Tenure > tenure && hostOf(fb) == hostOf(alice)
	})
	sendThrough(t, ctx, alice, map[string]any{"oas": "msg.post"}, "past the junk")
	sendThrough(t, ctx, fb, map[string]any{"oas": "msg.post"}, "the founder too")
}

// TestChaosCommitteeOutlivesTheRelaysLimits runs a committee whose relay lets one key keep two entries in a swarm's
// mailbox, as the default 2,000 do over a longer life: each member posts a host.move every turn it takes, which the
// relay keeps for good. Once a member's key is at its limit its notice is refused, its turn's handoff can't be
// announced, and every handoff after stalls the same way. The committee must keep rotating past every member's limit.
func TestChaosCommitteeOutlivesTheRelaysLimits(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := startCommitteeWith(t, ctx, true, func(r *relay.Relay) { r.MaxAuthorEntries, r.MaxSwarmEntries = 2, 8 },
		"member-a", "member-b", "member-c")
	start := func(b *bridge.Bridge) *bridge.Bridge {
		b.RelayEvery, b.CheckpointEvery, b.DrandEvery = 300*time.Millisecond, 300*time.Millisecond, 500*time.Millisecond
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
		return b
	}
	fb := start(c.founderMember(t))
	for end := time.Now().Add(240 * time.Second); fb.State().Tenure < 12 && time.Now().Before(end); {
		time.Sleep(200 * time.Millisecond)
	}
	if st := fb.State(); st.Tenure < 12 {
		es, _ := c.relay.Entries(c.id, 0, 1<<20)
		t.Fatalf("the committee stopped at tenure %d (moving %v) with %d relay entries; alarms %v", st.Tenure,
			st.Moving != nil, len(es), alarms(fb))
	}
	es, _ := c.relay.Entries(c.id, 0, 1<<20)
	size := 0
	for _, e := range es {
		line, _ := json.Marshal(e)
		size += len(line) + 1
	}
	t.Logf("%d relay entries, %d bytes a handoff", len(es), size/max(len(es), 1))
}
