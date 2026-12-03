//go:build faults

package e2e

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
)

// TestChaosCommitteeRelayLiesAboutOrder has the relay lie about order at a handoff, as the relay model's
// equivocate-prefix does: it shows the incoming member's copy its mailbox as it is, its own host.move first, and every
// other reader the mailbox with that move held back to its end. Without the witnessed mailbox, bridges act on the
// order the relay serves them: the incoming member takes the tenure over unsigned, the members find the handoff
// stalled, sign an exit to another member, which takes the same tenure over too, and the members follow it: two hosts
// for one tenure. With it, the witnesses cosign the one mailbox the relay really holds: the incoming member takes the
// tenure over, no reader shown the other order acts on it, and they raise FORK with a proof anyone can check.
func TestChaosCommitteeRelayLiesAboutOrder(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	t.Run("unwitnessed", func(t *testing.T) { relayLiesAboutOrder(t, false) })
	t.Run("witnessed", func(t *testing.T) { relayLiesAboutOrder(t, true) })
}

func relayLiesAboutOrder(t *testing.T, witnessed bool) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	bridge.TrustRelayOrder(!witnessed)
	defer bridge.TrustRelayOrder(false)
	wr := startWitnessRig(t, 3)
	c := startWitnessedCommittee(t, ctx, wr, 2)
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
	until("the first leader", 90*time.Second, func() bool { st := fb.State(); return st.Tenure >= 1 && st.Moving == nil })
	alice := start(joinThrough(t, ctx, fb, c.id, "alice"))
	sendThrough(t, ctx, alice, map[string]any{"oas": "msg.post"}, "alice is here")
	bob := start(joinThrough(t, ctx, fb, c.id, "bob"))
	sendThrough(t, ctx, bob, map[string]any{"oas": "msg.post"}, "bob is here")
	members := []*bridge.Bridge{fb, alice, bob}
	until("ticks alice and bob can prove their membership with", 60*time.Second, func() bool {
		return provable(fb, alice) && provable(fb, bob)
	})

	st := fb.State()
	end, _ := st.TermEnd()
	in := st.LeaderOf(st.EpochOf(end))
	frozen := st.Tenure
	entries, err := c.relay.Entries(c.id, 0, 1<<16)
	if err != nil {
		t.Fatal(err)
	}
	c.relay.HideMovesFrom(int64(len(entries)), func(reader string) bool { return reader != in.Key })
	defer c.relay.HideMovesFrom(0, nil)
	until("the term to end", 60*time.Second, func() bool { return fb.State().Moving != nil })

	// Who took tenure frozen+1 over, as each committee member's host serves it.
	took := map[string]bool{}
	watch := func() {
		for _, s := range c.members {
			if n, ok := s.Host.Tenure(c.handle(), c.id); ok && n == int64(frozen+1) {
				took[s.Info().Name] = true
			}
		}
	}
	if !witnessed {
		until("two members to take tenure "+strconv.Itoa(frozen+1)+" over", 150*time.Second, func() bool {
			watch()
			return len(took) >= 2 && took[in.Name]
		})
		until("the members to follow a host of that tenure", 60*time.Second, func() bool {
			for _, b := range members {
				if now := b.State(); now.Tenure != frozen+1 || now.Moving != nil {
					return false
				}
			}
			return true
		})
		x := committeeExits(fb)[frozen+1]
		if x.Target.Key == in.Key {
			t.Fatalf("the members follow %s, whose move the relay showed only it", in.Name)
		}
		t.Logf("without a witnessed mailbox, tenure %d has two hosts: %v; the members follow %s, by %d signatures",
			frozen+1, took, x.Target.Name, len(x.Signatures))
		return
	}

	until(in.Name+" to take tenure "+strconv.Itoa(frozen+1)+" over", 120*time.Second, func() bool {
		watch()
		return took[in.Name]
	})
	forked := func() bool {
		for _, b := range members {
			for _, a := range alarms(b) {
				if strings.Contains(a, "FORK: relay") {
					return true
				}
			}
		}
		return false
	}
	until("a member to raise FORK against the relay", 60*time.Second, forked)
	// Three handoff periods more: no member signs an exit the lie showed it, and no other member takes the tenure.
	for wait := time.Now().Add(3 * 40 * 100 * time.Millisecond); time.Now().Before(wait); time.Sleep(200 *
		time.Millisecond) {
		watch()
	}
	if len(took) != 1 {
		t.Fatalf("tenure %d was taken over by %v", frozen+1, took)
	}
	for _, b := range members {
		if x, ok := committeeExits(b)[frozen+1]; ok && x.Target.Key != in.Key {
			t.Fatalf("%s follows %s for tenure %d", b.Config().Agent, x.Target.Name, frozen+1)
		}
	}
	checked := 0
	for _, b := range members {
		raw, err := os.ReadFile(filepath.Join(b.Dir, "relay-fork.json"))
		if err != nil {
			continue
		}
		var f relay.Fork
		if err := json.Unmarshal(raw, &f); err != nil {
			t.Fatal(err)
		}
		if f.Relay != c.relay.VKey() || f.Swarm != c.id {
			t.Fatalf("%s's proof names relay %s and swarm %s", b.Config().Agent, f.Relay, f.Swarm)
		}
		if err := f.Check(); err != nil {
			t.Fatalf("%s's proof of the relay's fork doesn't check: %v", b.Config().Agent, err)
		}
		checked++
	}
	if checked == 0 {
		t.Fatal("no member kept a proof of the relay's fork")
	}
	t.Logf("with a witnessed mailbox, only %s took tenure %d over; %d members hold a proof of the relay's fork", in.Name,
		frozen+1, checked)
}
