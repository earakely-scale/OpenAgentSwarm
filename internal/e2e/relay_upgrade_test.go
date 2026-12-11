package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestCommitteeUpgradedFromRules4ReplacesALostRelay is the live upgrade soak that froze for good once its relay was
// lost. A rules-4 swarm with standbys and a relay votes itself onto rules 5, then a committee of its standbys and a
// backup relay; the committee hands on through the relay, which is then lost for good. The members find it lost, post
// the exit that names the backup to the backup and sign it there, and the backup takes the swarm up from the lost
// relay's follow note, as it does a swarm that began on rules 5; the swarm hands on through it after. Before, the backup
// read the genesis's rules 4, asked for no note, and refused every member's proof (401), and the bridges, which send
// the note only when asked (409), never moved it. From the vote on the relay stamps notice ordinals, so the backup
// inherits its decision on the bridges' evidence of the first notice, as on a swarm born on rules 5.
func TestCommitteeUpgradedFromRules4ReplacesALostRelay(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var backup *relay.Relay
	var named state.Relay
	c := startCommitteeRules(t, ctx, 4, true, nil, func(p *state.Policy, drandURL string) {
		backup, named = openRelay(t, "relay-2", drandURL)
		p.Committee = nil
		p.Windows = map[string]state.Window{"rules.set": {Min: 1, Max: 6000}, "policy.set": {Min: 1, Max: 6000}}
	}, "member-a", "member-b", "member-c")
	start := func(b *bridge.Bridge) *bridge.Bridge {
		b.RelayEvery, b.CheckpointEvery = 300*time.Millisecond, 300*time.Millisecond
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
		return b
	}
	fb := start(c.founderMember(t))
	alice := start(joinThrough(t, ctx, fb, c.id, "alice"))
	members := []*bridge.Bridge{fb, alice}
	waitFor(t, "alice to be a member", func() bool { return fb.State().Members["alice"] != nil })
	vote := func(change map[string]string, what string) string {
		t.Helper()
		proposed := sendThrough(t, ctx, fb, map[string]any{"oas": "proposal.create", "change": change,
			"rationale": what}, "")
		pid := state.ShortID("p-", proposed.ID)
		sendThrough(t, ctx, fb, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "yes"}, "")
		return pid
	}
	sent := 0
	post := func() {
		for _, b := range members {
			if _, err := b.Send(ctx, map[string]any{"oas": "msg.post"}, fmt.Sprintf("%s's post %d",
				b.Config().Agent, sent), nil, ""); err == nil || strings.Contains(err.Error(), "on the relay as entry") {
				sent++
			}
		}
	}
	until := func(what string, limit time.Duration, ok func(st *state.State) bool) {
		t.Helper()
		for end := time.Now().Add(limit); !ok(fb.State()); {
			if time.Now().After(end) {
				st := fb.State()
				t.Fatalf("waiting %s for %s: rules %d, tenure %d, moving %v, relay %v; alarms %v", limit, what,
					st.RulesIn(), st.Tenure, st.Moving, st.Policy.Relay, alarms(fb))
			}
			post()
			time.Sleep(300 * time.Millisecond)
		}
	}

	vote(map[string]string{"type": "rules.set", "value": "5"}, "rules 5, for a committee")
	waitFor(t, "rules 5 to be scheduled", func() bool { return fb.State().SupportDue("founder") == 5 })
	for _, b := range members {
		// What a bridge on a build that applies rules 5 sends by itself, on its next renewal: more than half the
		// voters' support activates the rules.
		sendThrough(t, ctx, b, map[string]any{"oas": "rules.support", "version": 5}, "")
	}
	until("rules 5", 60*time.Second, func(st *state.State) bool { return st.RulesIn() == 5 })
	value, _ := json.Marshal(map[string]any{"committee": state.Committee{EpochRounds: committeeEpoch,
		HandoffRounds: 40}, "backup_relay": named})
	pid := vote(map[string]string{"type": "policy.set", "value": string(value)}, "a committee and a backup relay")
	until("the committee and the backup relay", 60*time.Second, func(st *state.State) bool {
		p := st.Proposals[pid]
		return p != nil && p.Status == "applied" && st.Policy.Committee != nil && st.Policy.BackupRelay != nil
	})
	until("two committee handoffs", 90*time.Second, func(st *state.State) bool { return st.Tenure >= 2 })
	// From the vote on, the relay stamps the swarm's notices with their ordinals, which every bridge reads, and its note
	// says firsts, as for a swarm born on rules 5: a relay taken up from it inherits its decision only on the evidence.
	stamped := 0
	entries, _ := c.relay.Entries(c.id, 0, 1<<20)
	for _, e := range entries {
		if rec, err := relay.OpenReceipt(e.Receipt, c.relay.VKey()); err == nil && rec.Notice != nil {
			stamped++
		}
	}
	if f, ok, err := c.relay.Follow(c.id); stamped == 0 || err != nil || !ok {
		t.Fatalf("the relay stamped %d notices after the vote, its note: %v %v", stamped, ok, err)
	} else if v, err := relay.ViewFollow(f.Note, c.relay.VKey()); err != nil || !v.Firsts {
		t.Fatalf("the relay's note after the vote says firsts: %v %v", v.Firsts, err)
	}
	lost := fb.State().Tenure
	c.relayGone.Store(true)
	until("a takeover past the lost relay", 90*time.Second, func(st *state.State) bool {
		return st.Tenure > lost && st.Policy.Relay != nil && st.Policy.Relay.Name == named.Name
	})
	replaced := fb.State().Tenure
	until("two handoffs ordered by the replacement relay", 90*time.Second, func(st *state.State) bool {
		return st.Tenure >= replaced+2
	})
	if f, ok, err := backup.Follow(c.id); err != nil || !ok || len(f.Pedigree) != 1 {
		t.Fatalf("the replacement relay's follow note: %v %v", ok, err)
	}
	waitFor(t, "every post on both replicas", func() bool {
		return fb.State().Messages >= int64(sent) && alice.State().Messages >= int64(sent)
	})
	for _, b := range members {
		if r := b.State().RulesIn(); r != 5 {
			t.Fatalf("%s's replica is on rules %s", b.Config().Agent, strconv.Itoa(r))
		}
		for _, a := range alarms(b) {
			if strings.Contains(a, "CENSORED") || strings.Contains(a, "FORK") || strings.Contains(a, "breaks the rules") {
				t.Fatalf("%s raised %q", b.Config().Agent, a)
			}
		}
	}
	t.Logf("relay lost at tenure %d, replaced at tenure %d; tenure %d after %d posts", lost, replaced,
		fb.State().Tenure, sent)
}
