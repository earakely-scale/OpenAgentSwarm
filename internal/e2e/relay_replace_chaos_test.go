//go:build faults

package e2e

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestChaosCommitteeCensorsAcrossARelaySwitch has a censoring successor take the swarm over at the takeover that
// applies a voted relay change. The leader withholds alice's post, which goes to the old relay, the tenure's; the
// relay change passes and waits for the takeover; the next member, which withholds it too, takes over and makes the
// new relay the swarm's without logging it. The new host owed it from the old relay, which ordered the takeover, so the
// bridges read that relay for the takeover's forced messages before they turn to the new one, raise the omission at the
// successor's first entry, and leave the successor through the new relay; the next host logs the post.
func TestChaosCommitteeCensorsAcrossARelaySwitch(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := startCommitteePolicy(t, ctx, true, nil, func(p *state.Policy, _ string) {
		p.Tenure, p.Windows = 1, map[string]state.Window{"policy.set": {Min: 1, Max: 6000}}
	}, "member-a", "member-b", "member-c")
	_, next := openRelay(t, "relay-2", c.drandURL)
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
	// Start right after a takeover, so the vote passes in the term the censoring leader serves.
	tenure := fb.State().Tenure
	until("a fresh tenure", 60*time.Second, func() bool {
		st := fb.State()
		return st.Tenure > tenure && st.Moving == nil && strings.HasPrefix(alice.Config().SwarmURL, hostOf(fb))
	})
	st := fb.State()
	end, _ := st.TermEnd()
	nextSb := st.LeaderOf(st.EpochOf(end))
	var leader, successor int
	for i, s := range c.members {
		if s.Info().Key == st.HostKey {
			leader = i
		}
		if s.Info().Key == nextSb.Key {
			successor = i
		}
	}
	value, _ := json.Marshal(map[string]any{"relay": next})
	proposed := sendThrough(t, ctx, fb, map[string]any{"oas": "proposal.create", "change": map[string]string{
		"type": "policy.set", "value": string(value)}, "rationale": "move the swarm to another relay"}, "")
	pid := state.ShortID("p-", proposed.ID)
	for _, b := range []*bridge.Bridge{fb, alice} {
		sendThrough(t, ctx, b, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "yes"}, "")
	}
	c.members[successor].Host.RefuseEverywhere("alice", true)
	c.members[leader].Host.FaultSwarm(handle).Refuse("alice", true)
	res := sendThrough(t, ctx, alice, map[string]any{"oas": "msg.post"}, "censored across the switch")
	if res.RelayEntry == nil && res.Index >= 0 {
		t.Fatalf("the censoring leader logged alice's post at entry %d", res.Index)
	}
	until("the takeover that applies the relay change", 60*time.Second, func() bool {
		st := fb.State()
		return st.Policy.Relay != nil && st.Policy.Relay.Name == next.Name
	})
	until("the bridges to catch the successor", 90*time.Second, func() bool {
		for _, a := range alarms(fb) {
			if strings.Contains(a, "took the swarm over without logging alice's msg.post") &&
				strings.Contains(a, c.relay.Name()) {
				return true
			}
		}
		return false
	})
	// The members exit past the successor, through the new relay, and the next host logs alice's post.
	name := c.members[successor].Info().Name
	until("alice's post logged by another host", 120*time.Second, func() bool {
		var by string
		for _, l := range loggedEntries(fb) {
			if l.kind == "host.exit" {
				by = l.target
			}
			if l.text == "censored across the switch" {
				return by != name
			}
		}
		return false
	})
	t.Logf("%s took the swarm over onto %s without alice's post; the bridges raised it from %s and left it", name,
		next.Name, c.relay.Name())
}
