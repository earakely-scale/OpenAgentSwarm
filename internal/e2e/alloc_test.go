package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestAllocWorksTheGraph runs a rules-5 swarm over a host and real bridges through a graph of tasks: a needed by b and
// c, both needed by d, and e on its own. Four workers each claim the task the worker's schedule matches them to, submit
// it once its claim window has closed, and review each other's work. A claim of d before its needs are accepted is
// refused, every task is claimed only after each task it needs was accepted, and two workers who both claim e within
// its window are settled by the drand draw at the window's draw round.
func TestAllocWorksTheGraph(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("works a graph of tasks through claim windows of 100 rounds: about a minute, longer under the race detector")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: fakeDrand(t),
		AllowCreate: true, TickEvery: 100 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	founder := proto.NewKey()
	policy := state.Policy{Listed: true, Voting: "all", Lease: 6000,
		Review: &state.ReviewPolicy{Delay: 3, Window: 40, Draws: 3}}
	url, id := createSwarmRules(t, r, founder, policy, 5)
	fb := member(t, url, id, "founder", founder, r.url, "")
	goWait(t, ctx, func(ctx context.Context) { fb.Follow(ctx) })
	workers := []string{"w1", "w2", "w3", "w4"}
	bs := map[string]*bridge.Bridge{"founder": fb}
	for _, w := range workers {
		b := joinedAs(t, ctx, url, id, w, r.url, "e2e")
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
		bs[w] = b
	}
	for i := 0; i < 200 && len(fb.State().Members) < 5; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	create := func(title string, needs ...string) string {
		t.Helper()
		act := map[string]any{"oas": "task.create", "title": title}
		if needs != nil {
			act["needs"] = needs
		}
		res, err := fb.Send(ctx, act, "", nil, "")
		if err != nil {
			t.Fatalf("create %s: %v", title, err)
		}
		return state.ShortID("t-", res.ID)
	}
	a := create("a")
	b, c := create("b", a), create("c", a)
	d := create("d", b, c)
	e := create("e")
	if _, err := bs["w1"].Send(ctx, map[string]any{"oas": "task.claim", "task": d}, "", nil, ""); err == nil ||
		!strings.Contains(err.Error(), "accepted first") {
		t.Fatalf("a claim of %s before its needs are accepted: %v", d, err)
	}

	// w3 and w4 both claim e before its window closes; the draw at its draw round settles it.
	for _, w := range []string{"w3", "w4"} {
		if _, err := bs[w].Send(ctx, map[string]any{"oas": "task.claim", "task": e}, "", nil, ""); err != nil {
			t.Fatalf("%s claiming %s: %v", w, e, err)
		}
	}
	var contested state.ClaimWindow
	for i := 0; i < 400; i++ {
		if tk, ok := fb.Task(e); ok && tk.Window != nil && tk.Window.Close != 0 {
			contested = *tk.Window
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if len(contested.Bids) != 2 {
		t.Fatalf("e's window: %+v", contested)
	}

	var wg sync.WaitGroup
	done := make(chan struct{})
	for _, w := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-done:
					return
				case <-time.After(100 * time.Millisecond):
				}
				work(ctx, bs[w], w)
			}
		}()
	}
	deadline := time.Now().Add(3 * time.Minute)
	for {
		st := fb.State()
		left := 0
		for _, tk := range st.Tasks {
			if tk.Status != "accepted" {
				left++
			}
		}
		if left == 0 {
			break
		}
		if time.Now().After(deadline) {
			close(done)
			wg.Wait()
			for _, tk := range st.SortedTasks() {
				t.Logf("%s %s %s window %+v", tk.Title, tk.Status, tk.Claimant, tk.Window)
			}
			t.Fatalf("%d tasks not accepted in time", left)
		}
		time.Sleep(200 * time.Millisecond)
	}
	close(done)
	wg.Wait()

	// Replay the log to find where each task became accepted: under rules 5 an accept settles at its audit draw's
	// round, or at the audit's verdict or lapse, after the review that gave it.
	st := fb.State()
	acceptedAt, sigAt := map[string]int64{}, map[uint64]string{}
	replay := state.New()
	for i, le := range fb.Entries(0, 1<<30) {
		var m proto.Message
		if err := json.Unmarshal(le.Raw, &m); err != nil {
			t.Fatal(err)
		}
		eid, _, err := proto.ID(m)
		if err != nil {
			t.Fatal(err)
		}
		replay.ApplyTx(int64(i), eid, m)
		for tid, tk := range replay.Tasks {
			if _, ok := acceptedAt[tid]; !ok && tk.Status == "accepted" {
				acceptedAt[tid] = int64(i)
			}
		}
		if act, _ := m.Action(); act.Kind == "clock.tick" {
			var tk struct {
				Round     uint64
				Signature string
			}
			act.Decode(&tk)
			sigAt[tk.Round] = tk.Signature
		}
	}
	if replay.Root() != st.Root() && replay.Entries == st.Entries {
		t.Fatalf("the replay ends on %s, the founder's replica on %s", replay.Root(), st.Root())
	}
	for _, tk := range st.SortedTasks() {
		for _, n := range tk.Needs {
			if tk.Claim <= acceptedAt[n] {
				t.Errorf("%s was claimed at entry %d, before %s, which it needs, was accepted at entry %d", tk.Title,
					tk.Claim, st.Tasks[n].Title, acceptedAt[n])
			}
		}
	}
	sig, ok := sigAt[contested.Draw]
	if !ok {
		t.Fatalf("no tick at e's draw round %d", contested.Draw)
	}
	rnd, err := state.TickRandomness(sig)
	if err != nil {
		t.Fatal(err)
	}
	win := state.DrawClaim(rnd, e, contested.Bids)
	if got := st.Tasks[e]; got.Claimant != win.Member || got.Claim != win.Entry {
		t.Fatalf("e went to %s (claim %d); the draw at round %d gives %s (claim %d)", got.Claimant, got.Claim,
			contested.Draw, win.Member, win.Entry)
	}
	t.Logf("e's draw at round %d among %v went to %s; claims after needs: %v", contested.Draw, contested.Bids,
		win.Member, acceptedAt)
}

// work is one step of a worker: submit its claim once its window has closed, review a submission it may review, or
// claim the task the schedule matches it to.
func work(ctx context.Context, b *bridge.Bridge, me string) {
	st := b.State()
	for _, tk := range st.SortedTasks() {
		if tk.Status == "claimed" && tk.Claimant == me && tk.Window == nil {
			b.Send(ctx, map[string]any{"oas": "task.submit", "task": tk.ID, "claim": tk.Claim, "summary": "done"}, "",
				nil, tk.Thread)
			return
		}
	}
	for _, tk := range st.SortedTasks() {
		if tk.Status == "submitted" && st.CanReview(tk, me) == nil {
			b.Send(ctx, map[string]any{"oas": "task.review", "task": tk.ID, "decision": "accept",
				"submission": tk.Submission.Entry}, "", nil, tk.Thread)
			return
		}
	}
	for _, tk := range st.Tasks {
		if tk.Status == "claimed" && (tk.Claimant == me || tk.Window.Bidder(me)) {
			return
		}
	}
	if id, ok := bridge.Schedule(st)[me]; ok && st.Tasks[id].Status == "open" {
		b.Send(ctx, map[string]any{"oas": "task.claim", "task": id}, "", nil, st.Tasks[id].Thread)
	}
}

// joinedAs is joined for a member whose join names harness, so the worker's schedule counts it.
func joinedAs(t *testing.T, ctx context.Context, url, id, agent, hostURL, harness string) *bridge.Bridge {
	t.Helper()
	key := proto.NewKey()
	m, _ := proto.NewMessage(id, map[string]any{"oas": "member.join", "harness": harness}, "")
	if err := proto.Sign(&m, proto.Meta{Swarm: id, Author: agent, N: 1}, key); err != nil {
		t.Fatal(err)
	}
	if _, err := bridge.SendMessage(ctx, http.DefaultClient, url, m); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	hk, vk := hostVKey(t, hostURL)
	if err := bridge.WriteConfig(dir, bridge.Config{SwarmURL: url, SwarmID: id, Agent: agent, HostKey: hk,
		HostVKey: vk, Harness: "none", Autonomy: "watch", Workspace: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	writeKey(t, dir, key)
	b, err := bridge.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
