package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestCommitteeMovesToANewRelay votes a committee swarm, at tenure 2 or later, onto another relay. The vote waits in
// the policy's next_relay until the next takeover, so the old relay orders that handoff; the takeover makes the new
// relay the swarm's, the next incoming member's host.move takes the new relay up from the old relay's follow note,
// and the new relay orders the handoffs after it. Every post either member sent is on both replicas.
func TestCommitteeMovesToANewRelay(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := startCommitteePolicy(t, ctx, true, nil, func(p *state.Policy, _ string) {
		p.Tenure, p.Windows = 1, map[string]state.Window{"policy.set": {Min: 1, Max: 6000}}
	}, "member-a", "member-b", "member-c")
	r2, next := openRelay(t, "relay-2", c.drandURL)

	start := func(b *bridge.Bridge) *bridge.Bridge {
		b.RelayEvery, b.CheckpointEvery = 300*time.Millisecond, 300*time.Millisecond
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
		return b
	}
	fb := start(c.founderMember(t))
	waitFor(t, "the first leader to take the swarm over", func() bool { return fb.State().Tenure >= 1 })
	alice := start(joinThrough(t, ctx, fb, c.id, "alice"))
	sent := 0
	post := func() {
		for _, b := range []*bridge.Bridge{fb, alice} {
			sendThrough(t, ctx, b, map[string]any{"oas": "msg.post"}, fmt.Sprintf("%s's post %d", b.Config().Agent,
				sent))
			sent++
		}
	}
	until := func(what string, limit time.Duration, ok func(st *state.State) bool) {
		t.Helper()
		for end := time.Now().Add(limit); !ok(fb.State()); {
			if time.Now().After(end) {
				t.Fatalf("waiting %s for %s: tenure %d, relay %v, next %v; alarms %v", limit, what, fb.State().Tenure,
					fb.State().Policy.Relay, fb.State().Policy.NextRelay, alarms(fb))
			}
			post()
			time.Sleep(300 * time.Millisecond)
		}
	}
	until("tenure 2", 60*time.Second, func(st *state.State) bool { return st.Tenure >= 2 })

	value, _ := json.Marshal(map[string]any{"relay": next})
	proposed := sendThrough(t, ctx, fb, map[string]any{"oas": "proposal.create", "change": map[string]string{
		"type": "policy.set", "value": string(value)}, "rationale": "move the swarm to another relay"}, "")
	pid := state.ShortID("p-", proposed.ID)
	for _, b := range []*bridge.Bridge{fb, alice} {
		sendThrough(t, ctx, b, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "yes"}, "")
	}
	until("the relay change to pass", 60*time.Second, func(st *state.State) bool {
		p := st.Proposals[pid]
		return p != nil && p.Status == "applied"
	})
	if st := fb.State(); st.Policy.Relay == nil || st.Policy.Relay.Name != c.relay.Name() &&
		(st.Policy.NextRelay != nil || st.Policy.Relay.Name != next.Name) {
		t.Fatalf("the relay change applied before a takeover: relay %v next %v", st.Policy.Relay, st.Policy.NextRelay)
	}
	until("a takeover to apply the relay change", 60*time.Second, func(st *state.State) bool {
		return st.Policy.Relay != nil && st.Policy.Relay.Name == next.Name && st.Policy.NextRelay == nil
	})
	switched := fb.State().Tenure
	until("two handoffs ordered by the new relay", 90*time.Second, func(st *state.State) bool {
		return st.Tenure >= switched+2
	})
	f, ok, err := r2.Follow(c.id)
	if err != nil || !ok {
		t.Fatalf("the new relay follows nothing of the swarm: %v", err)
	}
	if len(f.Pedigree) != 1 {
		t.Fatalf("the new relay's pedigree holds %d notes, want the old relay's one", len(f.Pedigree))
	}
	// The new relay joined the swarm at a later tenure, from the old relay's note of a tenure past the first.
	if from, now := noteTenure(t, f.Pedigree[0]), noteTenure(t, f.Note); from < 2 || now < switched {
		t.Fatalf("the new relay took the swarm up from a note of tenure %d and follows tenure %d; the switch was at "+
			"tenure %d", from, now, switched)
	}
	waitFor(t, "every post on both replicas", func() bool {
		return fb.State().Messages >= int64(sent) && alice.State().Messages >= int64(sent)
	})
	for _, b := range []*bridge.Bridge{fb, alice} {
		for _, a := range alarms(b) {
			if strings.Contains(a, "CENSORED") || strings.Contains(a, "FORK") || strings.Contains(a, "breaks the rules") ||
				strings.Contains(a, "EXIT:") {
				t.Fatalf("%s raised %q", b.Config().Agent, a)
			}
		}
	}
	t.Logf("switched relays at tenure %d; tenure %d after %d posts", switched, fb.State().Tenure, sent)
}

// noteTenure is the tenure a relay's follow note says it follows, read without checking its signature.
func noteTenure(t *testing.T, note string) int {
	t.Helper()
	lines := strings.SplitN(note, "\n", 3)
	var body struct {
		Tenure int `json:"tenure"`
	}
	if len(lines) < 2 || lines[0] != relay.FollowHeader || json.Unmarshal([]byte(lines[1]), &body) != nil {
		t.Fatalf("not a follow note: %q", note)
	}
	return body.Tenure
}

// openRelay starts a relay named name on drandURL and returns it with how a policy names it.
func openRelay(t *testing.T, name, drandURL string) (*relay.Relay, state.Relay) {
	t.Helper()
	r, err := relay.Open(t.TempDir(), name, drandURL)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(r.Handler())
	t.Cleanup(srv.Close)
	return r, state.Relay{Name: r.Name(), URL: srv.URL, VKey: r.VKey()}
}

// TestCommitteeReplacesALostRelay loses a committee swarm's relay for good in the middle of a term. The leader logs
// epoch.end and the log freezes for the next member, whose host.move has nowhere to go. handoff_rounds after their
// reads of the relay began failing, the members find it lost, turn to the backup relay the genesis names, post there
// the exit that takes the frozen log to the incoming member with the backup as the relay, and sign it; the backup
// takes the swarm up from the lost relay's follow note, which the bridges kept. The incoming member takes the swarm
// over with the quorum's certificate, the backup becomes the relay, and the swarm hands on through it after.
func TestCommitteeReplacesALostRelay(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	replacesALostRelay(t, false)
}

// TestCommitteeReplacesALostRelayWitnessed is TestCommitteeReplacesALostRelay with witnesses that cosign the swarm's
// logs and both relays' mailboxes, two of three: the members act on the backup relay's mailbox only as its witnessed
// checkpoints cover it, and the backup relay, taken up from the lost one's follow note, has its mailbox cosigned by the
// witnesses the genesis names.
func TestCommitteeReplacesALostRelayWitnessed(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	replacesALostRelay(t, true)
}

func replacesALostRelay(t *testing.T, witnessed bool) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var backup *relay.Relay
	var named state.Relay
	backupOf := func(p *state.Policy, drandURL string) {
		backup, named = openRelay(t, "relay-2", drandURL)
		p.BackupRelay = &named
	}
	var c *committeeRig
	if witnessed {
		c = startWitnessedCommitteeWith(t, ctx, startWitnessRig(t, 3), 2, backupOf)
	} else {
		c = startCommitteePolicy(t, ctx, true, nil, backupOf, "member-a", "member-b", "member-c")
	}
	start := func(b *bridge.Bridge) *bridge.Bridge {
		b.RelayEvery, b.CheckpointEvery = 300*time.Millisecond, 300*time.Millisecond
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
		return b
	}
	fb := start(c.founderMember(t))
	waitFor(t, "the first leader to take the swarm over", func() bool { return fb.State().Tenure >= 1 })
	alice := start(joinThrough(t, ctx, fb, c.id, "alice"))
	sent := 0
	post := func() {
		for _, b := range []*bridge.Bridge{fb, alice} {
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
				t.Fatalf("waiting %s for %s: tenure %d, moving %v, relay %v; alarms %v", limit, what, st.Tenure,
					st.Moving, st.Policy.Relay, alarms(fb))
			}
			post()
			time.Sleep(300 * time.Millisecond)
		}
	}
	until("tenure 2", 60*time.Second, func(st *state.State) bool { return st.Tenure >= 2 })
	lost := fb.State().Tenure
	c.relayGone.Store(true)
	until("a takeover past the lost relay", 90*time.Second, func(st *state.State) bool {
		return st.Tenure > lost && st.Policy.Relay != nil && st.Policy.Relay.Name == named.Name
	})
	st := fb.State()
	if st.Policy.BackupRelay != nil {
		t.Fatalf("the backup relay is still the backup once it replaced the relay: %v", st.Policy.BackupRelay)
	}
	replaced := st.Tenure
	until("two handoffs ordered by the replacement relay", 90*time.Second, func(st *state.State) bool {
		return st.Tenure >= replaced+2
	})
	if f, ok, err := backup.Follow(c.id); err != nil || !ok || len(f.Pedigree) != 1 {
		t.Fatalf("the replacement relay's follow note: %v %v", ok, err)
	}
	waitFor(t, "every post on both replicas", func() bool {
		return fb.State().Messages >= int64(sent) && alice.State().Messages >= int64(sent)
	})
	for _, b := range []*bridge.Bridge{fb, alice} {
		for _, a := range alarms(b) {
			if strings.Contains(a, "CENSORED") || strings.Contains(a, "FORK") || strings.Contains(a, "breaks the rules") {
				t.Fatalf("%s raised %q", b.Config().Agent, a)
			}
		}
	}
	t.Logf("relay lost at tenure %d, replaced at tenure %d; tenure %d after %d posts", lost, replaced,
		fb.State().Tenure, sent)
}

// TestCommitteeRelayJoinsAtALaterTenure votes a committee swarm onto a second relay and then a third. Each switch waits
// for a takeover; the third relay, which never saw the swarm's genesis tenure, takes it up at a tenure past the second
// switch from the second relay's follow note and its pedigree, the first relay's note, both checked from the relay the
// genesis names. It then orders the handoffs after.
func TestCommitteeRelayJoinsAtALaterTenure(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := startCommitteePolicy(t, ctx, true, nil, func(p *state.Policy, _ string) {
		p.Tenure, p.Windows = 1, map[string]state.Window{"policy.set": {Min: 1, Max: 6000}}
	}, "member-a", "member-b", "member-c")
	start := func(b *bridge.Bridge) *bridge.Bridge {
		b.RelayEvery, b.CheckpointEvery = 300*time.Millisecond, 300*time.Millisecond
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
		return b
	}
	fb := start(c.founderMember(t))
	waitFor(t, "the first leader to take the swarm over", func() bool { return fb.State().Tenure >= 1 })
	alice := start(joinThrough(t, ctx, fb, c.id, "alice"))
	sent := 0
	until := func(what string, limit time.Duration, ok func(st *state.State) bool) {
		t.Helper()
		for end := time.Now().Add(limit); !ok(fb.State()); {
			if time.Now().After(end) {
				st := fb.State()
				t.Fatalf("waiting %s for %s: tenure %d, relay %v, next %v; alarms %v", limit, what, st.Tenure,
					st.Policy.Relay, st.Policy.NextRelay, alarms(fb))
			}
			for _, b := range []*bridge.Bridge{fb, alice} {
				sendThrough(t, ctx, b, map[string]any{"oas": "msg.post"}, fmt.Sprintf("%s's post %d",
					b.Config().Agent, sent))
				sent++
			}
			time.Sleep(300 * time.Millisecond)
		}
	}
	switchTo := func(next state.Relay) int {
		t.Helper()
		value, _ := json.Marshal(map[string]any{"relay": next})
		proposed := sendThrough(t, ctx, fb, map[string]any{"oas": "proposal.create", "change": map[string]string{
			"type": "policy.set", "value": string(value)}, "rationale": "move the swarm to " + next.Name}, "")
		pid := state.ShortID("p-", proposed.ID)
		for _, b := range []*bridge.Bridge{fb, alice} {
			sendThrough(t, ctx, b, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "yes"}, "")
		}
		until("a takeover to apply the switch to "+next.Name, 120*time.Second, func(st *state.State) bool {
			return st.Policy.Relay != nil && st.Policy.Relay.Name == next.Name && st.Policy.NextRelay == nil
		})
		switched := fb.State().Tenure
		until("a handoff ordered by "+next.Name, 60*time.Second, func(st *state.State) bool {
			return st.Tenure > switched
		})
		return switched
	}
	until("tenure 2", 60*time.Second, func(st *state.State) bool { return st.Tenure >= 2 })
	_, second := openRelay(t, "relay-2", c.drandURL)
	switchTo(second)
	r3, third := openRelay(t, "relay-3", c.drandURL)
	at := switchTo(third)
	until("a second handoff ordered by relay-3", 60*time.Second, func(st *state.State) bool {
		return st.Tenure >= at+2
	})
	f, ok, err := r3.Follow(c.id)
	if err != nil || !ok {
		t.Fatalf("relay-3 follows nothing of the swarm: %v", err)
	}
	if len(f.Pedigree) != 2 {
		t.Fatalf("relay-3's pedigree holds %d notes, want relay-1's and relay-2's", len(f.Pedigree))
	}
	if noteTenure(t, f.Pedigree[1]) < at-1 || noteTenure(t, f.Note) < at+1 {
		t.Fatalf("relay-3 took the swarm up from a note of tenure %d and follows tenure %d; it switched at tenure %d",
			noteTenure(t, f.Pedigree[1]), noteTenure(t, f.Note), at)
	}
	waitFor(t, "every post on both replicas", func() bool {
		return fb.State().Messages >= int64(sent) && alice.State().Messages >= int64(sent)
	})
	for _, b := range []*bridge.Bridge{fb, alice} {
		for _, a := range alarms(b) {
			if strings.Contains(a, "CENSORED") || strings.Contains(a, "FORK") || strings.Contains(a, "breaks the rules") ||
				strings.Contains(a, "EXIT:") {
				t.Fatalf("%s raised %q", b.Config().Agent, a)
			}
		}
	}
	t.Logf("relay-3 joined at tenure %d; tenure %d after %d posts", at, fb.State().Tenure, sent)
}
