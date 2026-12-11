package bridge

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// graphSwarm is a rules-5 swarm of n members at round 5000 with a graph of tasks: a needed by b and c, both needed by
// d, e on its own, and x accepted, which nothing open needs.
func graphSwarm(n int) *state.State {
	st, sub := reviewSwarm(n)
	delete(st.Tasks, sub.ID)
	st.Round = 5000
	for _, m := range st.Members {
		m.LastActive = st.Round
	}
	add := func(id string, at int64, status string, needs ...string) {
		st.Tasks[id] = &state.Task{ID: id, Status: status, Creator: "founder", CreatedAt: at, Needs: needs}
	}
	add("t-x", 1, "accepted")
	add("t-a", 2, "open", "t-x")
	add("t-b", 3, "open", "t-a")
	add("t-c", 4, "open", "t-a")
	add("t-d", 5, "open", "t-b", "t-c")
	add("t-e", 6, "open")
	return st
}

func TestCriticalPathOrdersTheGraph(t *testing.T) {
	st := graphSwarm(3)
	chain, waiting := CriticalPath(st)
	for id, want := range map[string][2]int{"t-a": {3, 3}, "t-b": {2, -1}, "t-c": {2, -1}, "t-d": {1, -1},
		"t-e": {1, 0}} {
		w, ok := waiting[id]
		if chain[id] != want[0] || (want[1] < 0 && ok) || (want[1] >= 0 && w != want[1]) {
			t.Errorf("%s: chain %d, waiting %d (%v); want %v (waiting counted for tasks in play only)", id, chain[id],
				w, ok, want)
		}
	}
	if _, ok := chain["t-x"]; ok {
		t.Error("an accepted task is on the critical path")
	}
	var open []*state.Task
	for _, id := range []string{"t-e", "t-d", "t-a"} {
		if OffersTask(st, st.Tasks[id], "a1") {
			open = append(open, st.Tasks[id])
		}
	}
	OfferOrder(st, open)
	if got := []string{open[0].ID, open[1].ID}; len(open) != 2 || !slices.Equal(got, []string{"t-a", "t-e"}) {
		t.Fatalf("offered %v: t-d waits on its needs, and t-a, which three tasks wait on, comes first", got)
	}
}

func TestScheduleSpreadsFreeMembersOverTheWork(t *testing.T) {
	st := graphSwarm(4)
	st.Tasks["t-f"] = &state.Task{ID: "t-f", Status: "open", Creator: "founder", CreatedAt: 7}
	st.Members["a3"].LastActive = st.Round - state.DayRounds - 1 // gone quiet
	st.Tasks["t-g"] = &state.Task{ID: "t-g", Status: "claimed", Claimant: "a2", Creator: "founder", CreatedAt: 8}
	got := Schedule(st)
	if len(got) != 2 || got["a0"] == "" || got["a1"] == "" || got["a0"] == got["a1"] {
		t.Fatalf("schedule %v: a0 and a1, the free and active members, each matched to a task of their own", got)
	}
	if got["a0"] != "t-a" && got["a1"] != "t-a" {
		t.Fatalf("schedule %v: the task the most work waits on goes first", got)
	}
	for _, id := range got {
		if len(st.UnmetNeeds(st.Tasks[id])) > 0 {
			t.Fatalf("schedule %v matched a blocked task", got)
		}
	}

	// A claim another member may still contest is in play, and so is its claimant.
	st.Tasks["t-a"].Status, st.Tasks["t-a"].Claimant = "claimed", "a0"
	st.Tasks["t-a"].Window = &state.ClaimWindow{Bids: []state.Bid{{Member: "a0", Entry: 9}}, Close: st.Round + 50}
	if got := Schedule(st); !slices.Contains(mapValues(got), "t-a") || len(got) != 2 {
		t.Fatalf("schedule %v: t-a, claimed within its window, still in play", got)
	}
	st.Round += 50
	if got := Schedule(st); slices.Contains(mapValues(got), "t-a") || got["a0"] != "" {
		t.Fatalf("schedule %v: once t-a's window closes neither it nor its claimant is in play", got)
	}
}

func mapValues(m map[string]string) []string {
	var out []string
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

// TestTheOfferNamesTheMatchOrAContest checks the worker's rules-5 offer: a free member is offered its match first,
// and a member whose match another claimed within its window is offered the contest.
func TestTheOfferNamesTheMatchOrAContest(t *testing.T) {
	st := graphSwarm(2)
	match := Schedule(st)
	for _, id := range []string{"a0", "a1"} {
		b := &Bridge{st: st, cfg: Config{Agent: id}}
		ok, why, key := b.actionable()
		if !ok || !strings.Contains(why, "matches you to "+match[id]) || !strings.HasSuffix(key, "|"+match[id]) {
			t.Fatalf("%s: offer %v %q %q, its match %s", id, ok, why, key, match[id])
		}
		if strings.Contains(why, "t-b") || strings.Contains(why, "t-d") {
			t.Fatalf("%s was offered a blocked task: %q", id, why)
		}
	}
	matched, rival := "a0", "a1"
	if match["a0"] != "t-a" {
		matched, rival = "a1", "a0"
	}
	st.Tasks["t-a"].Status, st.Tasks["t-a"].Claimant = "claimed", rival
	st.Tasks["t-a"].Window = &state.ClaimWindow{Bids: []state.Bid{{Member: rival, Entry: 9}}}
	if match := Schedule(st); match[matched] != "t-a" {
		t.Fatalf("schedule %v after %s claimed %s's match", match, rival, matched)
	}
	b := &Bridge{st: st, cfg: Config{Agent: matched}}
	if ok, why, key := b.actionable(); !ok || !strings.HasPrefix(why, "contest t-a") || key != "contest t-a@9" {
		t.Fatalf("%s: offer %v %q %q", matched, ok, why, key)
	}
}

// TestTicksLagForClaimWindows checks the TICKS LAG measure of rules-5 claim windows: a tick that fixes a window's rounds,
// or closes one with several claims, is measured against the window's draw round, and only then.
func TestTicksLagForClaimWindows(t *testing.T) {
	st := graphSwarm(3)
	st.Tasks["t-a"].Status, st.Tasks["t-a"].Claimant = "claimed", "a0"
	st.Tasks["t-a"].Window = &state.ClaimWindow{Bids: []state.Bid{{Member: "a0", Entry: 9}, {Member: "a1", Entry: 10}},
		Close: st.Round, Draw: st.Round + 20}
	st.Tasks["t-e"].Status, st.Tasks["t-e"].Claimant = "claimed", "a2"
	st.Tasks["t-e"].Window = &state.ClaimWindow{Bids: []state.Bid{{Member: "a2", Entry: 11}}, Close: st.Round + 100,
		Draw: st.Round + 120}
	c, ok := windowLagCheck(st, 12, []string{"t-e"})
	if !ok || !slices.Equal(c.tasks, []string{"t-a", "t-e"}) || !slices.Equal(c.first, []uint64{st.Round + 20,
		st.Round + 120}) || !c.claims {
		t.Fatalf("check %+v", c)
	}
	if _, ok := windowLagCheck(st, 12, nil); !ok {
		t.Fatal("a tick that closed a contested window isn't measured")
	}
	b := &Bridge{st: st}
	b.lagChecks = []lagCheck{c}
	b.checkLagLocked(st.Round+19, c.at)
	if len(b.alarms) != 0 {
		t.Fatalf("drand short of the draw round: %v", b.alarms)
	}
	b.lagChecks = []lagCheck{c}
	b.checkLagLocked(st.Round+20, c.at)
	if len(b.alarms) != 1 || !strings.Contains(b.alarms[0], "TICKS LAG: the tick at entry 12 fixed or closed the "+
		"claim windows of t-a (drawn at round") || strings.Contains(b.alarms[0], "t-e") {
		t.Fatalf("drand at t-a's draw round: %v", b.alarms)
	}
}

// TestOffersWaitForAnAuditToSettle checks the offers while a need's accept waits for its rules-5 audit: the need is
// still unaccepted, so what needs it isn't offered or scheduled, and it still counts on the critical path.
func TestOffersWaitForAnAuditToSettle(t *testing.T) {
	st := graphSwarm(3)
	x := st.Tasks["t-x"]
	x.Status, x.Submission = "submitted", &state.Submitted{By: "a0", Entry: 3}
	x.Draw = &state.Draw{Stage: 1, Verdicts: []state.Verdict{{By: "a1", Decision: "accept"}}}
	if OffersTask(st, st.Tasks["t-a"], "a2") {
		t.Fatal("t-a is offered while the accept of t-x, which it needs, waits for its audit")
	}
	if chain, _ := CriticalPath(st); chain["t-x"] != 4 {
		t.Fatalf("t-x, its accept waiting: chain %d", chain["t-x"])
	}
	for m, id := range Schedule(st) {
		if id != "t-e" {
			t.Fatalf("%s matched to %s, which waits on t-x", m, id)
		}
	}
}

// TestTicksLagForDrawsAndWindowsOnOneTick checks that a tick that fixed both an audit stage's rounds and a claim
// window's is measured for each: drand at the window's draw but short of the stage's first round raises one alarm,
// for the window, and drand at the stage's first round one for the stage.
func TestTicksLagForDrawsAndWindowsOnOneTick(t *testing.T) {
	st := graphSwarm(3)
	st.Tasks["t-e"].Status, st.Tasks["t-e"].Claimant = "claimed", "a2"
	st.Tasks["t-e"].Window = &state.ClaimWindow{Bids: []state.Bid{{Member: "a2", Entry: 11}}, Close: st.Round + 100,
		Draw: st.Round + 120}
	c, ok := windowLagCheck(st, 12, []string{"t-e"})
	if !ok {
		t.Fatal("no window check")
	}
	review := lagCheck{index: 12, round: st.Round, at: c.at, tasks: []string{"t-x"}, first: []uint64{st.Round + 200}}
	b := &Bridge{st: st}
	b.lagChecks = []lagCheck{review, c}
	b.checkLagLocked(st.Round+150, c.at)
	if len(b.alarms) != 1 || !strings.Contains(b.alarms[0], "claim windows of t-e") {
		t.Fatalf("alarms %v", b.alarms)
	}
	b.lagChecks = []lagCheck{review}
	b.checkLagLocked(st.Round+200, c.at)
	if len(b.alarms) != 2 || !strings.Contains(b.alarms[1], "review draws of t-x") {
		t.Fatalf("alarms %v", b.alarms)
	}
}

// TestAHeldClaimWaitsWithoutWakes checks that the worker doesn't wake a member to finish a claim whose need a reset
// reopened, and tells a claimant whose claim may still be contested when it may submit.
func TestAHeldClaimWaitsWithoutWakes(t *testing.T) {
	st := graphSwarm(2)
	a := st.Tasks["t-a"]
	a.Status, a.Claimant, a.Claim = "claimed", "a0", 7
	st.Tasks["t-x"].Status = "open" // the need a reset reopened
	b := &Bridge{st: st, cfg: Config{Agent: "a0"}}
	if _, why, _ := b.actionable(); strings.HasPrefix(why, "finish claimed task t-a") {
		t.Fatalf("woken to finish a held claim: %q", why)
	}
	st.Tasks["t-x"].Status = "accepted"
	a.Window = &state.ClaimWindow{Bids: []state.Bid{{Member: "a0", Entry: 7}}, Close: st.Round + 10, Draw: st.Round + 30}
	if _, why, _ := b.actionable(); !strings.HasPrefix(why, "finish claimed task t-a (others may claim it too") {
		t.Fatalf("a claim still open to contests: %q", why)
	}
	a.Window = nil
	if _, why, _ := b.actionable(); why != "finish claimed task t-a" {
		t.Fatalf("a settled claim: %q", why)
	}
}

// TestCriticalPathCostsLinearTime checks that a creator of tasks can't make every free member's bridge spend time in
// the square of the tasks at each entry: a chain of 20,000 tasks, each needing the one before, beside 2,000 open tasks
// that the first hundred links need, is ordered and scheduled in well under two seconds. Counting every task waiting
// on every task took 91 seconds for it, and the worker's offer counts three times.
func TestCriticalPathCostsLinearTime(t *testing.T) {
	bound := 2 * time.Second
	if raceEnabled {
		bound = 20 * time.Second // the race detector slows it tenfold; the square of the tasks took over a minute
	}
	st := graphSwarm(4)
	prev := ""
	for i := range 20000 {
		id := fmt.Sprintf("t-chain%05d", i)
		tk := &state.Task{ID: id, Status: "open", Creator: "founder", CreatedAt: int64(100 + i)}
		if prev != "" {
			tk.Needs = []string{prev}
		}
		if i < 100 {
			for j := range 19 {
				tk.Needs = append(tk.Needs, fmt.Sprintf("t-root%05d", i*19+j))
			}
		}
		st.Tasks[id], prev = tk, id
	}
	for i := range 2000 {
		id := fmt.Sprintf("t-root%05d", i)
		st.Tasks[id] = &state.Task{ID: id, Status: "open", Creator: "founder", CreatedAt: int64(30000 + i)}
	}
	start := time.Now()
	chain, waiting := CriticalPath(st)
	Schedule(st)
	if took := time.Since(start); took > bound {
		t.Fatalf("ordering and scheduling 22,000 tasks took %v", took)
	}
	if chain["t-root00000"] != 20001 || waiting["t-root00000"] != maxWaiting {
		t.Fatalf("t-root00000: chain %d, waiting %d", chain["t-root00000"], waiting["t-root00000"])
	}
}

// TestHandedClaimIsNoted checks that a claim handed to a runner-up of its draw is filed for that member, and that the
// task's claim note names the runners-up until the claim is submitted.
func TestHandedClaimIsNoted(t *testing.T) {
	st := graphSwarm(3)
	st.Tasks["t-a"].Status, st.Tasks["t-a"].Claimant = "claimed", "a1"
	st.Tasks["t-a"].RunnersUp = []state.Bid{{Member: "a2", Entry: 9}}
	if note := windowNote(st, st.Tasks["t-a"]); !strings.Contains(note, "lapse") || !strings.Contains(note, "a2") {
		t.Fatalf("claim note %q: want the runner-up", note)
	}
	st.Tasks["t-a"].Status = "submitted"
	if note := windowNote(st, st.Tasks["t-a"]); note != "" {
		t.Fatalf("claim note %q once submitted", note)
	}
	st.Tasks["t-a"].Status = "claimed"
	for _, me := range []string{"a1", "a2"} {
		b := &Bridge{st: st}
		b.cfg.Agent = me
		var got []string
		b.noteClaimsLocked(state.Effect{Handed: []string{"t-a"}}, func(kind, why string, t *state.Task) {
			got = append(got, kind+": "+why)
		})
		if want := me == "a1"; (len(got) == 1 && strings.HasPrefix(got[0], "task.assigned")) != want {
			t.Errorf("%s noted %v; want a task.assigned for the claimant it was handed to only", me, got)
		}
	}
}

// TestStatusShowsOpenBids checks what status shows of a rules-5 member's bids: each claim window it bids in until the
// window is settled, its own claim's and a contest of another member's, with the bids the window holds and, once a tick
// fixed them, the rounds it closes and is drawn at. A contest is no task the member holds, yet the rules take no other
// claim from its bidder while it stands, as they take none from a claimant. Status before rules 5 shows no bids.
func TestStatusShowsOpenBids(t *testing.T) {
	g := newLoadLog(t, filepath.Join(t.TempDir(), "log.jsonl"), 17)
	g.genesis(3)
	for _, title := range []string{"first", "second"} {
		if !g.send(g.byID["founder"], map[string]any{"oas": "task.create", "title": title, "body": "Do it.",
			"criteria": "Done.", "starter": true}, "", nil) {
			t.Fatalf("task %q refused", title)
		}
	}
	ids := sortedIDs(g.st.Tasks)
	task, other := g.st.Tasks[ids[0]], ids[1]
	status := func(agent string) map[string]any {
		return (&Bridge{st: g.st.Clone(), cfg: Config{Agent: agent}}).Status()
	}
	bids := func(agent string) []map[string]any {
		got, _ := status(agent)["open_bids"].([]map[string]any)
		return got
	}
	claim := func(agent, id string) bool {
		return g.send(g.byID[agent], map[string]any{"oas": "task.claim", "task": id}, "", nil)
	}
	if !claim("load-0", task.ID) {
		t.Fatal("claim refused")
	}
	if got := bids("load-0"); len(got) != 1 || !maps.Equal(got[0], map[string]any{"task": task.ID,
		"title": task.Title, "claimant": "load-0", "bids": 1}) {
		t.Fatalf("the claimant's window, its rounds not fixed yet: %v", got)
	}
	if !claim("load-1", task.ID) {
		t.Fatal("contest refused")
	}
	g.tick()
	w := g.st.Tasks[task.ID].Window
	if w == nil || w.Close == 0 || w.Draw <= w.Close {
		t.Fatalf("the tick fixed no rounds: %+v", w)
	}
	want := map[string]any{"task": task.ID, "title": task.Title, "claimant": "load-0", "bids": 2,
		"close_round": w.Close, "draw_round": w.Draw}
	for _, agent := range []string{"load-0", "load-1"} {
		if got := bids(agent); len(got) != 1 || !maps.Equal(got[0], want) {
			t.Fatalf("%s's bids: %v, want %v", agent, got, want)
		}
	}
	if got, ok := status("load-2")["open_bids"].([]map[string]any); !ok || len(got) != 0 {
		t.Fatalf("a member that bids nowhere: %v", got)
	}
	if held := status("load-1")["held_tasks"].([]map[string]any); len(held) != 0 {
		t.Fatalf("a contest shows as a held task: %v", held)
	}
	if claim("load-1", other) {
		t.Fatal("the rules took another claim from a member whose contest stands")
	}
	if !claim("load-2", other) {
		t.Fatal("a member that bids nowhere can't claim the other task")
	}

	st, _ := reviewSwarm(2)
	st.Rules = 4
	if _, ok := (&Bridge{st: st, cfg: Config{Agent: "a0"}}).Status()["open_bids"]; ok {
		t.Fatal("rules-4 status shows open_bids")
	}
}
