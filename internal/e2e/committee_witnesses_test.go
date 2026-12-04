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

// TestCommitteeVotedOnWithTheHostsWitnesses votes a committee onto a rules-5 swarm whose witnesses were set up as a
// rules-4 swarm's are: their lists name only the host's and the standbys' logs, not the relay's. A committee acts on
// its relay's order only once the witnesses cosign its mailbox, so at the first handoff the incoming member's
// host.move waited for good, and every bridge blamed that member.
//
//   - Following (the witness's default now): the witnesses read the relay's list through the host's /witness/lists,
//     the bridge's guard finds they will cosign the mailbox, and the incoming member takes the swarm over.
//   - Not following (--follow-lists=false): the guard refuses the proposal and the vote, a forced one goes through,
//     the handoff waits, and the bridge raises a RELAY alarm naming the witnesses and the list to read, blames the
//     witnesses rather than the incoming member, and shows the waiting mailbox in its status. Once the witnesses read
//     the relay's list, the incoming member takes over.
func TestCommitteeVotedOnWithTheHostsWitnesses(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	t.Run("following", func(t *testing.T) { committeeVotedOn(t, true) })
	t.Run("hosts' lists only", func(t *testing.T) { committeeVotedOn(t, false) })
}

func committeeVotedOn(t *testing.T, follow bool) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	wr := startWitnessRig(t, 3)
	c := startCommitteePolicy(t, ctx, true, nil, func(p *state.Policy, _ string) {
		wr.policy(p, 2)
		p.Committee = nil // a swarm on rules 5 that votes its committee on later
		p.Tenure, p.Windows = 1, map[string]state.Window{"policy.set": {Min: 1, Max: 6000}}
	}, "member-a", "member-b", "member-c")
	lists := []string{c.genesis.url + "/witness/logs"}
	for _, u := range c.urls {
		lists = append(lists, u+"/witness/logs")
	}
	for _, w := range wr.ws {
		w.FollowLists = follow
		for _, l := range lists {
			w.AddLogList(ctx, l)
		}
	}
	fb := c.founderMember(t)
	fb.RelayEvery, fb.CheckpointEvery, fb.DrandEvery = 300*time.Millisecond, 300*time.Millisecond, 500*time.Millisecond
	goWait(t, ctx, func(ctx context.Context) { fb.Serve(ctx) })
	client := bridge.NewClient(fb.Dir)
	until := func(what string, d time.Duration, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
			if ok() {
				return
			}
		}
		t.Fatalf("timed out waiting for %s; founder's alarms %v", what, alarms(fb))
	}
	until("the bridge's socket", 10*time.Second, func() bool { return client.Alive(ctx) })
	until("a final checkpoint", 60*time.Second, func() bool { return fb.State().Entries > 1 })

	value, _ := json.Marshal(map[string]any{"committee": state.Committee{EpochRounds: committeeEpoch,
		HandoffRounds: 40}})
	type answer struct {
		Proposal string `json:"proposal"`
		Warning  string `json:"warning"`
	}
	var out answer
	body := map[string]any{"type": "policy.set", "value": string(value), "rationale": "let the standbys host in turn"}
	err := client.Call(ctx, "/propose", body, &out)
	if follow && (err != nil || out.Warning != "") || !follow && (err == nil ||
		!strings.Contains(err.Error(), "wouldn't be witnessed") || !strings.Contains(err.Error(), c.relayURL+
		"/witness/logs")) {
		t.Fatalf("proposing the committee, witnesses following lists %v: %v (warning %q)", follow, err, out.Warning)
	}
	if !follow {
		body["force"] = true
		if err := client.Call(ctx, "/propose", body, &out); err != nil || !strings.Contains(out.Warning, "sent anyway") {
			t.Fatalf("a forced proposal: %v (warning %q)", err, out.Warning)
		}
	}
	vote := map[string]any{"proposal": out.Proposal, "choice": "yes"}
	err = client.Call(ctx, "/vote", vote, &out)
	if !follow {
		if err == nil || !strings.Contains(err.Error(), "wouldn't be witnessed") {
			t.Fatalf("a yes on the committee, witnesses not following lists: %v", err)
		}
		vote["force"] = true
		err = client.Call(ctx, "/vote", vote, &out)
	}
	if err != nil {
		t.Fatal(err)
	}
	until("the committee to host", 60*time.Second, func() bool { return fb.State().CommitteeOn() != nil })
	until("the term to end", 60*time.Second, func() bool { return fb.State().Moving != nil })
	in, frozen := fb.State().Moving.Name, fb.State().Tenure
	taken := func() bool { st := fb.State(); return st.Tenure >= 1 && st.Moving == nil && st.HostKey != "" }

	if !follow {
		// The incoming member's host.move waits on the relay, unwitnessed: past handoff_rounds and the bridge's
		// patience, it names the witnesses, not the member.
		raised := func() bool {
			for _, a := range openAlarms(fb) {
				if strings.Contains(a, "mailbox isn't witnessed") {
					return true
				}
			}
			return false
		}
		until("the RELAY alarm on the unwitnessed mailbox", 90*time.Second, raised)
		if taken() {
			t.Fatalf("%s took the swarm over with the relay's mailbox unwitnessed", in)
		}
		var relayAlarm, handoff string
		for _, a := range openAlarms(fb) {
			switch {
			case strings.Contains(a, "mailbox isn't witnessed"):
				relayAlarm = a
			case strings.Contains(a, "STANDBY "+in):
				t.Fatalf("the bridge blames %s for a handoff its witnesses hold: %s", in, a)
			case strings.Contains(a, "HANDOFF: the log froze for "+in):
				handoff = a
			}
		}
		for _, want := range []string{"doesn't know its log and doesn't read the relay's list",
			"--log-list " + c.relayURL + "/witness/logs"} {
			if !strings.Contains(relayAlarm, want) {
				t.Fatalf("the RELAY alarm lacks %q: %s", want, relayAlarm)
			}
		}
		if !strings.Contains(handoff, "waits on the witnesses, not on "+in) {
			t.Fatalf("the handoff alarm: %q; open alarms %v", handoff, openAlarms(fb))
		}
		var st struct {
			Relay struct {
				Mailbox struct {
					Waiting   int                  `json:"waiting"`
					Witnesses []bridge.WitnessHold `json:"witnesses"`
				} `json:"mailbox"`
			} `json:"relay"`
		}
		if err := client.Call(ctx, "/status", nil, &st); err != nil || st.Relay.Mailbox.Waiting == 0 ||
			len(st.Relay.Mailbox.Witnesses) != 3 {
			t.Fatalf("status: %+v, %v", st.Relay.Mailbox, err)
		}
		for _, w := range wr.ws {
			w.AddLogList(ctx, c.relayURL+"/witness/logs")
		}
	}
	until(in+" to take the swarm over", 90*time.Second, taken)
	until("the mailbox alarm to resolve", 30*time.Second, func() bool {
		for _, a := range openAlarms(fb) {
			if strings.Contains(a, "mailbox isn't witnessed") || strings.Contains(a, "HANDOFF") {
				return false
			}
		}
		return true
	})
	if x, ok := committeeExits(fb)[frozen+1]; !ok || x.Target.Name != in || len(x.Signatures) != 0 {
		t.Fatalf("tenure %d began with %+v, not %s's unsigned handoff", frozen+1, x, in)
	}
	for _, a := range alarms(fb) {
		if strings.Contains(a, "STANDBY "+in) {
			t.Fatalf("the bridge blamed %s: %s", in, a)
		}
	}
	t.Logf("witnesses following lists %v: %s took tenure %d over; alarms %v", follow, in, fb.State().Tenure,
		alarms(fb))
}

func openAlarms(b *bridge.Bridge) []string {
	a, _ := b.Status()["open_alarms"].([]string)
	return a
}
