package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// TestCommitteeSendsDuringAStalledHandoff has a committee of three hand the log to a member that is down. While the log
// is frozen the founder creates three tasks one after another through its bridge's socket, as oas task-create and the
// MCP tools do: each answer is a success that names the relay entry the task went to and says the next host logs it.
// Once the members skip the member that is down, the next host logs all three, in the order they were sent, before its
// first tick, and a task created after that goes straight to the log.
func TestCommitteeSendsDuringAStalledHandoff(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := startCommittee(t, ctx, true)
	fb := c.founderMember(t)
	fb.RelayEvery, fb.CheckpointEvery, fb.DrandEvery = 300*time.Millisecond, 300*time.Millisecond, 500*time.Millisecond
	goWait(t, ctx, func(ctx context.Context) { fb.Serve(ctx) })
	client := bridge.NewClient(fb.Dir)
	until := func(what string, d time.Duration, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			if ok() {
				return
			}
		}
		t.Fatalf("timed out waiting for %s; founder's alarms %v", what, alarms(fb))
	}
	until("the bridge's socket", 10*time.Second, func() bool { return client.Alive(ctx) })
	until("the first leader", 60*time.Second, func() bool { st := fb.State(); return st.Tenure >= 1 && st.Moving == nil })

	st := fb.State()
	end, _ := st.TermEnd()
	next := st.LeaderOf(st.EpochOf(end))
	for i, s := range c.members {
		if s.Info().Key == next.Key {
			c.stops[i]()
		}
	}
	frozen := st.Tenure
	until("the term to end", 60*time.Second, func() bool { return fb.State().Moving != nil })

	type answer struct {
		Index      int64  `json:"index"`
		Task       string `json:"task"`
		RelayEntry *int64 `json:"relay_entry"`
		Relayed    string `json:"relayed"`
	}
	titles := []string{"pairwise", "partition", "a third, sent at once after them"}
	var tasks []string
	for _, title := range titles {
		var out answer
		if err := client.Call(ctx, "/task", map[string]any{"title": title, "starter": true}, &out); err != nil {
			t.Fatalf("creating %q while the log is frozen for %s: %v", title, next.Name, err)
		}
		if out.RelayEntry == nil || out.Index != -1 || !strings.Contains(out.Relayed, "the next host logs") ||
			!strings.Contains(out.Relayed, fmt.Sprintf("entry %d", *out.RelayEntry)) {
			t.Fatalf("creating %q while the log is frozen: answer %+v, want the relay entry and what happens to it",
				title, out)
		}
		if fb.State().Moving == nil {
			t.Fatalf("the log moved on before %q was sent: the test sent it too late", title)
		}
		tasks = append(tasks, out.Task)
	}

	until("a skip past "+next.Name, 120*time.Second, func() bool {
		st := fb.State()
		return st.Tenure > frozen && st.Moving == nil && st.HostKey != next.Key
	})
	until("the three tasks in the log", 60*time.Second, func() bool {
		st := fb.State()
		for _, id := range tasks {
			if st.Tasks[id] == nil {
				return false
			}
		}
		return true
	})
	// In the order they were sent, right after the takeover's host.exit, before any clock entry of the new host's.
	var order []string
	after := false
	for _, e := range fb.Entries(0, 1<<20) {
		var m proto.Message
		if json.Unmarshal(e.Raw, &m) != nil {
			continue
		}
		a, _ := m.Action()
		var x struct {
			Tenure int    `json:"tenure"`
			Title  string `json:"title"`
		}
		a.Decode(&x)
		switch {
		case a.Kind == "host.exit" && x.Tenure == frozen+1:
			after = true
		case !after:
		case a.Kind == "task.create":
			order = append(order, x.Title)
		case a.Kind == "clock.tick" || a.Kind == "epoch.end" || a.Kind == "checkpoint.final":
			after = false
		}
	}
	if strings.Join(order, "|") != strings.Join(titles, "|") {
		t.Fatalf("between the takeover's host.exit and the new host's first clock entry the log holds %v, want %v",
			order, titles)
	}
	until("the bridge to let go of what the next host logged", 20*time.Second, func() bool {
		rs, _ := fb.Status()["relay"].(map[string]any)
		return rs == nil || rs["your_pending_entry"] == nil
	})

	var out answer
	if err := client.Call(ctx, "/task", map[string]any{"title": "after the takeover", "starter": true}, &out); err != nil ||
		out.Index < 0 || out.RelayEntry != nil {
		t.Fatalf("a task created after the takeover: answer %+v, error %v", out, err)
	}
	t.Logf("%s was down at its turn; three tasks went to the relay while the log was frozen and the next host logged "+
		"them in order", next.Name)
}
