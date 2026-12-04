//go:build faults

package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestChaosASubmissionRelayedDuringAHandoffReachesTheNextHost is a live soak's finding. A committee member hands the
// log on; the incoming member posts its host.move, and right after it, while the log is still frozen, a member submits
// a task with a file: the frozen host refuses the submission, so it goes to the relay, after the notice, and the file
// to the frozen host alone. The incoming member then takes the swarm over (late, as a busy machine does), and logs what
// the relay holds; it can't log the submission, whose file it lacks and the relay doesn't carry. The member's bridge
// uploads the file to the new host and sends the submission again, which the host logs, and no bridge finds the host,
// which never had the file, censoring it.
func TestChaosASubmissionRelayedDuringAHandoffReachesTheNextHost(t *testing.T) {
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
	created := sendThrough(t, ctx, fb, map[string]any{"oas": "task.create", "title": "Write the notes",
		"starter": true}, "")
	task := state.ShortID("t-", created.ID)
	until("alice in the founder's replica", 30*time.Second, func() bool { return fb.State().Members["alice"] != nil })
	sendThrough(t, ctx, alice, map[string]any{"oas": "task.claim", "task": task}, "")
	until("alice's claim to stand once its window closes", 60*time.Second, func() bool {
		tk := alice.State().Tasks[task]
		return tk != nil && tk.Status == "claimed" && tk.Claimant == "alice" && tk.Window == nil
	})

	// The member whose epoch comes next claims its turn and doesn't take it over until alice's submission is relayed.
	st := alice.State()
	for st.Moving != nil || st.Tenure != fb.State().Tenure {
		time.Sleep(100 * time.Millisecond)
		st = alice.State()
	}
	end, _ := st.TermEnd()
	next := st.LeaderOf(st.EpochOf(end))
	incoming := -1
	for i, s := range c.members {
		if s.Info().Key == next.Key {
			incoming = i
		}
	}
	c.members[incoming].Silent(true)
	frozen := st.Tenure
	until("the incoming member's host.move on the relay", 60*time.Second, func() bool {
		st := alice.State()
		return st.Moving != nil && relayHasMove(st.Policy.Relay.URL, c.id, frozen+1, next.Key)
	})

	ws := alice.Config().Workspace
	if err := os.WriteFile(filepath.Join(ws, "notes.txt"), []byte("the notes, written during a handoff\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	art, err := alice.Upload(ctx, "notes.txt")
	if err != nil {
		t.Fatalf("uploading to the frozen host: %v", err)
	}
	tk := alice.State().Tasks[task]
	res, err := alice.Send(ctx, map[string]any{"oas": "task.submit", "task": task, "claim": tk.Claim,
		"summary": "the notes", "artifacts": []state.Artifact{art}}, "", nil, tk.Thread)
	if err != nil || res.RelayEntry == nil {
		t.Fatalf("submitting while the log is frozen: %+v, %v", res, err)
	}
	c.members[incoming].Silent(false)

	until(next.Name+" to take the swarm over", 60*time.Second, func() bool {
		st := fb.State()
		return st.Tenure == frozen+1 && st.Moving == nil && st.HostKey == next.Key
	})
	until("alice's submission in the log", 60*time.Second, func() bool {
		tk := fb.State().Tasks[task]
		return tk != nil && tk.Status == "submitted"
	})
	time.Sleep(3 * time.Second) // past the relay's grace from the new host's first tick
	for _, b := range []*bridge.Bridge{fb, alice} {
		for _, a := range alarms(b) {
			if strings.Contains(a, "CENSORED") || strings.Contains(a, "EXIT:") {
				t.Fatalf("%s raised %q against a host that never had the file", b.Config().Agent, a)
			}
		}
	}
	if st := fb.State(); st.Tenure != frozen+1 || st.HostKey != next.Key {
		t.Fatalf("the members left %s: tenure %d", next.Name, st.Tenure)
	}
	if kept, _ := os.ReadDir(filepath.Join(alice.Dir, "uploads")); len(kept) != 0 {
		t.Fatalf("alice's bridge still keeps %d uploaded files once the submission is logged", len(kept))
	}
	t.Logf("%s took the swarm over after alice's submission reached the relay as entry %d; her bridge uploaded the "+
		"file to it and sent the submission again", next.Name, *res.RelayEntry)
}

// relayHasMove says whether the relay at url holds a host.move of tenure for swarm, by the member whose key it names.
func relayHasMove(url, swarm string, tenure int, key string) bool {
	resp, err := http.Get(url + "/relay/v1/" + swarm + "/messages?from=0")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	var entries []struct {
		Message proto.Message `json:"message"`
	}
	if json.NewDecoder(resp.Body).Decode(&entries) != nil {
		return false
	}
	for _, e := range entries {
		a, _ := e.Message.Action()
		var x struct {
			Statement state.ExitStatement `json:"statement"`
		}
		if a.Kind == "host.move" && a.Decode(&x) == nil && x.Statement.Tenure == tenure && x.Statement.Target.Key == key {
			return true
		}
	}
	return false
}
