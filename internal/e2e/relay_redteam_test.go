package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestCommitteeReplacesARelayLostWhileAChangeWaits votes a committee swarm onto another relay, and loses the relay for
// good while the change waits in next_relay for the next takeover. The next relay is then the replacement relay: the
// members find the relay lost at the next handoff and replace it there, the next relay takes the swarm up from the lost
// relay's note, decides the replacement and follows the incoming member's log by its certificate, and orders the
// handoffs after. Before, the next relay took the swarm up as for a handoff the old relay orders: it decided nothing,
// refused the incoming member's log, and the swarm froze for good (docs/rules-5/red-team-relay.md).
func TestCommitteeReplacesARelayLostWhileAChangeWaits(t *testing.T) {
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
				t.Fatalf("waiting %s for %s: tenure %d, moving %v, relay %v, next %v; alarms %v", limit, what,
					st.Tenure, st.Moving, st.Policy.Relay, st.Policy.NextRelay, alarms(fb))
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
	// The relay is lost the moment the change passes, before any takeover applies it.
	for end := time.Now().Add(60 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		st := fb.State()
		if st.Policy.NextRelay != nil && st.Policy.NextRelay.Name == next.Name && st.Moving == nil {
			c.relayGone.Store(true)
			break
		}
		if st.Policy.Relay != nil && st.Policy.Relay.Name == next.Name || time.Now().After(end) {
			t.Fatalf("the relay change took effect, or never passed, before the test could lose the relay: relay %v "+
				"next %v", st.Policy.Relay, st.Policy.NextRelay)
		}
	}
	lost := fb.State().Tenure
	until("a takeover past the lost relay", 120*time.Second, func(st *state.State) bool {
		return st.Tenure > lost && st.Policy.Relay != nil && st.Policy.Relay.Name == next.Name
	})
	replaced := fb.State().Tenure
	until("two handoffs ordered by the next relay", 90*time.Second, func(st *state.State) bool {
		return st.Tenure >= replaced+2
	})
	if f, ok, err := r2.Follow(c.id); err != nil || !ok || len(f.Pedigree) != 1 {
		t.Fatalf("the next relay's follow note: %v %v", ok, err)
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
	t.Logf("relay lost at tenure %d with the change waiting, replaced at tenure %d; tenure %d after %d posts", lost,
		replaced, fb.State().Tenure, sent)
}

// TestCommitteeBackupRefusesADisowningNote is TestCommitteeBackupRefusesALyingNote with a relay that disowns the
// decision it lies about, so that it isn't checked: naming no deciding relay, as a decision taken over from an old
// relay's note does, or signing the note as an old relay would, without firsts. The bridges send their own evidence of
// the first notice beside such a note, and the backup inherits that notice in place of the lie: an ordinal in the
// relay's own witnessed mailbox shows it stamps, and a decision taken over is one the note before it gave. Before, the
// backup inherited the lie on the note's word, and the swarm froze for good at the next handoff
// (docs/rules-5/red-team-relay.md).
func TestCommitteeBackupRefusesADisowningNote(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	t.Run("disowned", func(t *testing.T) { backupRefusesALyingNote(t, "disowned") })
	t.Run("old", func(t *testing.T) { backupRefusesALyingNote(t, "old") })
}

// TestCommitteeRelayAndBackupDownAcrossAHandoff takes the relay and the backup down together in the middle of a term.
// The log freezes for the next member, the members find the relay lost and can't reach the backup, and the swarm waits:
// no takeover while both are down. Then they come back in either order. Backup first: the members replace the relay
// there, and the relay, back later, is retired. Relay first: the members go back to it and the handoff proceeds by the
// incoming member's move, while the backup may have taken the members' replacement once it answered too; the relay is
// then lost for good mid-term, and the members replace it with the backup, which must follow the log the handoff began
// though its own decision may be the replacement the swarm didn't take (TestBackupsOwnReplacementYieldsToTheHandoff-
// TheSwarmTook in internal/relay is that state).
func TestCommitteeRelayAndBackupDownAcrossAHandoff(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	for _, order := range []string{"backup first", "relay first"} {
		t.Run(order, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var backup *restartable
			var named state.Relay
			c := startCommitteePolicy(t, ctx, true, nil, func(p *state.Policy, drandURL string) {
				backup, named = openRestartable(t, "relay-2", drandURL)
				p.BackupRelay = &named
			}, "member-a", "member-b", "member-c")
			start := func(b *bridge.Bridge) *bridge.Bridge {
				b.RelayEvery, b.CheckpointEvery = 300*time.Millisecond, 300*time.Millisecond
				goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
				return b
			}
			fb := start(c.founderMember(t))
			waitFor(t, "the first leader to take the swarm over", func() bool { return fb.State().Tenure >= 1 })
			alice := start(joinThrough(t, ctx, fb, c.id, "alice"))
			members := []*bridge.Bridge{fb, alice}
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
						t.Fatalf("waiting %s for %s: tenure %d, moving %v, relay %v; alarms %v", limit, what, st.Tenure,
							st.Moving, st.Policy.Relay, alarms(fb))
					}
					post()
					time.Sleep(300 * time.Millisecond)
				}
			}
			until("tenure 2", 60*time.Second, func(st *state.State) bool { return st.Tenure >= 2 && st.Moving == nil })
			down := fb.State().Tenure
			backup.down.Store(true)
			c.relayGone.Store(true)
			until("the log to freeze with both relays down", 60*time.Second, func(st *state.State) bool {
				return st.Moving != nil
			})
			for _, b := range members {
				// The relay is found lost handoff_rounds after its last answer, read every relay pass: on a loaded
				// runner that has come just past 10 s.
				waitAlarmWithin(t, b, "RELAY relay-1 hasn't answered", 40*time.Second)
			}
			time.Sleep(3 * time.Second)
			if st := fb.State(); st.Tenure != down || st.Moving == nil {
				t.Fatalf("the swarm moved on with both relays down: tenure %d, moving %v", st.Tenure, st.Moving)
			}
			if order == "backup first" {
				backup.restart(t)
				until("a takeover through the backup", 90*time.Second, func(st *state.State) bool {
					return st.Tenure > down && st.Policy.Relay != nil && st.Policy.Relay.Name == named.Name
				})
				c.relayGone.Store(false)
			} else {
				c.relayGone.Store(false)
				until("the handoff, past both relays' outage", 90*time.Second, func(st *state.State) bool {
					return st.Tenure > down && st.Moving == nil
				})
				backup.restart(t)
				if st := fb.State(); st.Policy.Relay == nil || st.Policy.Relay.Name != named.Name {
					// The swarm went on with the relay, which is now lost for good in the middle of a term.
					until("another handoff through the relay", 90*time.Second, func(st *state.State) bool {
						return st.Tenure > down+1 && st.Moving == nil
					})
					lost := fb.State().Tenure
					c.relayGone.Store(true)
					until("a takeover past the relay lost for good", 120*time.Second, func(st *state.State) bool {
						return st.Tenure > lost && st.Policy.Relay != nil && st.Policy.Relay.Name == named.Name
					})
				}
			}
			replaced := fb.State().Tenure
			until("two handoffs after", 90*time.Second, func(st *state.State) bool { return st.Tenure >= replaced+2 })
			waitFor(t, "every post on both replicas", func() bool {
				return fb.State().Messages >= int64(sent) && alice.State().Messages >= int64(sent)
			})
			for _, b := range members {
				for _, a := range alarms(b) {
					if strings.Contains(a, "CENSORED") || strings.Contains(a, "FORK") ||
						strings.Contains(a, "breaks the rules") {
						t.Fatalf("%s raised %q", b.Config().Agent, a)
					}
				}
			}
			t.Logf("%s: both down at tenure %d; tenure %d after %d posts, relay %s", order, down, fb.State().Tenure,
				sent, fb.State().Policy.Relay.Name)
		})
	}
}
