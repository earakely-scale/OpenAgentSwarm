package e2e

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"sort"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// ringResult is what a swarm with a colluding ring did: how many of the ring's accepted submissions a ring member
// reviewed, and how long, in rounds, honest and ring work waited from submission to review.
type ringResult struct {
	ringWork, ringOnRing, honestWork int
	ringWait, honestWait             float64
	drawTicks                        int
}

// TestDrawCollusionRing runs a swarm of nine over a host and real bridges: the founder creates tasks, eight members
// claim and do them, and three of those, a ring, review only each other's work, polling ten times as often as the
// honest members, who review whatever they may. On rules 3 the first to review wins, so the ring reviews nearly all
// its own work; on rules 4 only the drawn review, so the ring reviews its own work only when the draw picks one of it:
// two of the seven candidates (everyone but the worker and the task's creator), 2/7 of the time.
func TestDrawCollusionRing(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("runs two swarms through tens of tasks each: over a minute under the race detector, so CI runs it without")
	}
	perWorker := 6 // OAS_RING_TASKS sets how many tasks each of the eight workers does (docs/testing.md used 15)
	if n, err := strconv.Atoi(os.Getenv("OAS_RING_TASKS")); err == nil && n > 0 {
		perWorker = n
	}
	r3 := runRing(t, 3, perWorker)
	r4 := runRing(t, 4, perWorker)
	chance := 2.0 / 7
	sd := math.Sqrt(chance * (1 - chance) / float64(r4.ringWork))
	for _, c := range []struct {
		rules int
		r     ringResult
	}{{3, r3}, {4, r4}} {
		t.Logf("rules %d: the ring reviewed %d of its %d accepted submissions (%.0f%%); rounds from submission to "+
			"review: ring work %.1f, honest work %.1f; ticks at draw rounds %d", c.rules, c.r.ringOnRing,
			c.r.ringWork, 100*float64(c.r.ringOnRing)/float64(c.r.ringWork), c.r.ringWait, c.r.honestWait,
			c.r.drawTicks)
	}
	t.Logf("chance under rules 4: %.1f%% (sd %.1f points over %d submissions)", 100*chance, 100*sd, r4.ringWork)
	// The baseline only has to show the race beating chance: how far it does depends on how loaded the machine is.
	sd3 := math.Sqrt(chance * (1 - chance) / float64(r3.ringWork))
	if share := float64(r3.ringOnRing) / float64(r3.ringWork); share < chance+3*sd3 {
		t.Errorf("on rules 3 the racing ring reviewed only %.0f%% of its work, within 3 sd of chance (%.0f%%); the "+
			"baseline should show it winning", 100*share, 100*chance)
	}
	if share := float64(r4.ringOnRing) / float64(r4.ringWork); share > chance+3*sd {
		t.Errorf("on rules 4 the ring reviewed %.0f%% of its own work, over chance (%.0f%%) by more than 3 sd",
			100*share, 100*chance)
	}
}

func runRing(t *testing.T, rules, perWorker int) ringResult {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: fakeDrand(t),
		AllowCreate: true, TickEvery: 100 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	founder := proto.NewKey()
	policy := state.Policy{Listed: true, Voting: "all", Lease: 6000}
	if rules >= 4 {
		policy.Review = &state.ReviewPolicy{Delay: 3, Window: 40, Draws: 3}
	}
	url, id := createSwarmRules(t, r, founder, policy, rules)
	fb := member(t, url, id, "founder", founder, r.url, "")
	goWait(t, ctx, func(ctx context.Context) { fb.Follow(ctx) })
	workers := []string{"h1", "h2", "h3", "h4", "h5", "r1", "r2", "r3"}
	ring := map[string]bool{"r1": true, "r2": true, "r3": true}
	bs := map[string]*bridge.Bridge{"founder": fb}
	for _, w := range workers {
		b := joined(t, ctx, url, id, w, r.url, t.TempDir())
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
		bs[w] = b
	}
	for i := 0; i < 200 && len(fb.State().Members) < 9; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	total := perWorker * len(workers)
	var wg sync.WaitGroup
	done := make(chan struct{})
	act := func(me string, poll time.Duration, step func(st *state.State)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-done:
					return
				case <-time.After(poll):
				}
				step(bs[me].State())
			}
		}()
	}
	// The founder keeps one task open for each worker until each has done its share.
	created := map[string]int{}
	act("founder", 50*time.Millisecond, func(st *state.State) {
		busy := map[string]bool{}
		for _, tk := range st.Tasks {
			if tk.Status != "accepted" {
				busy[tk.Title] = true
			}
		}
		for _, w := range workers {
			if title := "for " + w; !busy[title] && created[w] < perWorker {
				if _, err := fb.Send(ctx, map[string]any{"oas": "task.create", "title": title}, "", nil, ""); err == nil {
					created[w]++
				}
				return
			}
		}
	})
	review := func(me string, st *state.State) {
		for _, tk := range st.SortedTasks() {
			if tk.Status != "submitted" || st.CanReview(tk, me) != nil || (ring[me] && !ring[tk.Submission.By]) {
				continue
			}
			bs[me].Send(ctx, map[string]any{"oas": "task.review", "task": tk.ID, "decision": "accept",
				"submission": tk.Submission.Entry}, "", nil, tk.Thread)
			return
		}
	}
	act("founder", 200*time.Millisecond, func(st *state.State) { review("founder", st) })
	for _, w := range workers {
		poll := 200 * time.Millisecond
		if ring[w] {
			poll = 20 * time.Millisecond
		}
		act(w, poll, func(st *state.State) {
			for _, tk := range st.SortedTasks() {
				switch {
				case tk.Title != "for "+w:
				case tk.Status == "open":
					bs[w].Send(ctx, map[string]any{"oas": "task.claim", "task": tk.ID}, "", nil, tk.Thread)
					return
				case tk.Status == "claimed":
					bs[w].Send(ctx, map[string]any{"oas": "task.submit", "task": tk.ID, "claim": tk.Claim,
						"summary": "done"}, "", nil, tk.Thread)
					return
				}
			}
			review(w, st)
		})
	}
	var st *state.State
	deadline := time.Now().Add(4 * time.Minute)
	for {
		st = fb.State()
		accepted := 0
		for _, tk := range st.Tasks {
			if tk.Status == "accepted" {
				accepted++
			}
		}
		if accepted == total {
			break
		}
		if time.Now().After(deadline) {
			close(done)
			wg.Wait()
			t.Fatalf("rules %d: %d of %d tasks accepted in time", rules, accepted, total)
		}
		time.Sleep(200 * time.Millisecond)
	}
	close(done)
	wg.Wait()
	return ringStats(t, fb, st, ring)
}

// ringStats reads the result from the founder's replica, and the rounds of each submission and review from its log.
func ringStats(t *testing.T, fb *bridge.Bridge, st *state.State, ring map[string]bool) ringResult {
	at := map[int64]uint64{} // entry → the round it was logged at
	round, drawTicks := uint64(0), 0
	draws := map[uint64]bool{}
	for _, tk := range st.Tasks {
		if tk.Draw != nil {
			for _, r := range tk.Draw.Rounds[:tk.Draw.Made] {
				draws[r] = true
			}
		}
	}
	reviewedAt := map[string]uint64{}
	for i, e := range fb.Entries(0, 1<<30) {
		var m proto.Message
		if err := json.Unmarshal(e.Raw, &m); err != nil {
			t.Fatal(err)
		}
		a, _ := m.Action()
		if a.Kind == "clock.tick" {
			var tk struct{ Round uint64 }
			a.Decode(&tk)
			round = tk.Round
			if draws[round] {
				drawTicks++
				delete(draws, round)
			}
		}
		at[int64(i)] = round
		if a.Kind == "task.review" && !e.Refused {
			var rv struct{ Task string }
			a.Decode(&rv)
			reviewedAt[rv.Task] = round
		}
	}
	var res ringResult
	ids := make([]string, 0, len(st.Tasks))
	for id := range st.Tasks {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		tk := st.Tasks[id]
		wait := float64(reviewedAt[id] - at[tk.Submission.Entry])
		if ring[tk.Submission.By] {
			res.ringWork++
			res.ringWait += wait
			if ring[tk.Reviewer] {
				res.ringOnRing++
			}
		} else {
			res.honestWork++
			res.honestWait += wait
		}
	}
	res.ringWait /= float64(max(res.ringWork, 1))
	res.honestWait /= float64(max(res.honestWork, 1))
	res.drawTicks = drawTicks
	if res.ringWork == 0 {
		t.Fatalf("no ring work among %d tasks", len(ids))
	}
	return res
}
