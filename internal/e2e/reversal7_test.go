package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/index"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person/persontest"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// jumpingDrand is a drand whose rounds run ten a second, as fakeDrand's do, and which jump moves forward to a round:
// for a wait of a day of rounds, such as a constitutional change's, in a test that otherwise lets time run.
func jumpingDrand(t *testing.T) (jump func(to uint64), url string) {
	start := time.Now()
	var offset atomic.Uint64
	now := func() uint64 { return 1000 + offset.Load() + uint64(time.Since(start)/(100*time.Millisecond)) }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serveDrand(w, r, now())
	}))
	t.Cleanup(srv.Close)
	return func(to uint64) {
		if n := now(); to > n {
			offset.Add(to - n)
		}
	}, srv.URL
}

// actionAt is the action of entry i of b's log.
func actionAt(t *testing.T, b *bridge.Bridge, i int64) map[string]any {
	t.Helper()
	es := b.Entries(i, 1)
	if len(es) != 1 {
		t.Fatalf("no entry %d in %s's log", i, b.Agent())
	}
	var m proto.Message
	if err := json.Unmarshal(es[0].Raw, &m); err != nil {
		t.Fatal(err)
	}
	a, _ := m.Action()
	var out map[string]any
	if err := json.Unmarshal(a.Raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestARules7ReversalThroughTheHost drives one rules-7 reversal through a host with the members' bridges. The
// founder's person sets the governance, retraction at k 2 with a 30-round case window, by a signed governance.set.
// alice's step answers 41 where its task asked for 42, and the founder accepts it. bob challenges it: his bridge posts
// the claim as an evidence entry and the challenge citing it, and refuses a second challenge and alice's, in the
// rules' words. carol's bridge re-runs the command in its sandbox and her confirmation, citing the run's own entry,
// brings two principals behind it: the task.retract case opens with dave and erin as its seats, who vote yes, and it
// retracts the step at its min_round. The task reopens, its repair task is created, and alice's bridge refuses her
// claim of either; her inbox says why, as dave's gives a seat the case's rubric. dave's repair replaces alice's line,
// erin's bridge checks that it does, and her accept pays the repository's debt. An index following the swarm serves
// the challenge, the case, the retraction, the repair and the debt as the state holds them.
func TestARules7ReversalThroughTheHost(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("needs git")
	}
	if err := bridge.SandboxReady(); err != nil {
		t.Skipf("no sandbox here, so no bridge would re-run a challenge: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	jump, drandURL := jumpingDrand(t)
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: drandURL,
		AllowCreate: true, TickEvery: 100 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	founder := proto.NewKey()
	url, id := createSwarmRules(t, r, founder, state.Policy{Listed: true, Voting: "all", Lease: 60000,
		Review: &state.ReviewPolicy{Delay: 1, Window: 20, Draws: 1}}, 7)
	x := index.New(filepath.Join(t.TempDir(), "index"), func() ([]string, error) { return []string{r.url}, nil })
	x.Refresh, x.CheckpointEvery = 300*time.Millisecond, 300*time.Millisecond
	x.Clock = func() uint64 { return 0 }
	goWait(t, ctx, func(ctx context.Context) { x.Run(ctx) })
	api := httptest.NewServer(x.Handler())
	t.Cleanup(api.Close)
	get := func(path string, v any) bool {
		resp, err := http.Get(api.URL + "/v1/swarms/" + id + path)
		if err != nil {
			return false
		}
		defer resp.Body.Close()
		return resp.StatusCode == http.StatusOK && json.NewDecoder(resp.Body).Decode(v) == nil
	}
	libOwes := func() ([]string, bool) {
		var d index.Detail
		if !get("", &d) {
			return nil, false
		}
		for _, rp := range d.Repositories {
			if rp.Name == "lib" {
				return rp.Owes, true
			}
		}
		return nil, false
	}
	fb := member(t, url, id, "founder", founder, r.url, "")
	goWait(t, ctx, func(ctx context.Context) { fb.Serve(ctx) })
	ws := map[string]string{}
	bridges := map[string]*bridge.Bridge{"founder": fb}
	for _, name := range []string{"alice", "bob", "carol", "dave", "erin"} {
		ws[name] = t.TempDir()
		b := joinedWith(t, ctx, url, id, name, r.url, bridge.Config{Autonomy: "watch", Workspace: ws[name]})
		goWait(t, ctx, func(ctx context.Context) { b.Serve(ctx) })
		bridges[name] = b
	}
	alice, bob, carol, dave, erin := bridges["alice"], bridges["bob"], bridges["carol"], bridges["dave"],
		bridges["erin"]
	waitFor(t, "every member", func() bool { return len(fb.State().Members) == 6 })
	fc := bridge.NewClient(fb.Dir)

	// The founder's person binds its root key and sets the governance.
	fp := fb.State().Members["founder"].Principal
	root := persontest.Ed25519(persontest.Seed("e2e rules-7 reversal root"))
	l := person.Line{Swarm: id, Principal: fp, Action: person.Action{Key: root.Key.String()}}
	l.Action.Sigs = append(l.Action.Sigs, root.BindingSig(l.Statement()))
	if err := fc.Call(ctx, "/person-key", map[string]any{"line": l.String()}, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the root bound", func() bool { return fb.State().People[fp] != nil })
	const value = `{"preset":"base","set":{"window":{"min":30,"max":6000},"retract":{"k":2,"confirm_rounds":1200}}}`
	const why = "retract work a re-run shows wrong"
	r0 := fb.State().Round
	open := person.SigLine{Kind: person.KindProposal, Swarm: id, Principal: fp, Type: "governance.set", Value: value,
		Rationale: why, Round: r0}
	open.Sig = root.SignStatement(person.ProposalStatement(id, fp, "governance.set", value, why, nil, r0))
	var opened struct {
		Proposal string `json:"proposal"`
	}
	if err := fc.Call(ctx, "/person-sig", map[string]any{"line": open.String()}, &opened); err != nil {
		t.Fatal(err)
	}
	gp := fb.State().Proposals[opened.Proposal]
	yes := person.SigLine{Kind: person.KindVote, Swarm: id, Principal: fp, Proposal: gp.ID, Choice: "yes", Round: r0}
	yes.Sig = root.SignStatement(person.VoteStatement(id, fp, gp.ID, gp.Thread, gp.Type, gp.Value, "yes", r0))
	if err := fc.Call(ctx, "/person-sig", map[string]any{"line": yes.String()}, nil); err != nil {
		t.Fatal(err)
	}
	jump(gp.MinRound)
	waitForWithin(t, "the governance set on every replica", 30*time.Second, func() bool {
		for _, b := range bridges {
			if g := b.State().Policy.Governance; g == nil || g.Retract.K != 2 {
				return false
			}
		}
		return true
	})
	if g := fb.Governance(); !g.Chosen || g.Governance.Window != (state.Window{Min: 30, Max: 6000}) ||
		!slices.Equal(g.Governance.Overrides, []string{"window", "retract"}) {
		t.Fatalf("the governance view: %+v", g)
	}

	// alice's step, which the founder accepts.
	if _, err := fb.Send(ctx, map[string]any{"oas": "repo.create", "name": "lib"}, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	created, err := fb.Send(ctx, map[string]any{"oas": "task.create", "title": "the answer", "body": "answer.txt",
		"criteria": "it is 42", "repo": "lib"}, "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	step := state.ShortID("t-", created.ID)
	status := func(b *bridge.Bridge, task, want string) *state.Task {
		t.Helper()
		var got *state.Task
		waitWindow(t, task+" "+want+" on "+b.Agent()+"'s bridge", func() bool {
			got = b.State().Tasks[task]
			return got != nil && got.Status == want && got.Window == nil
		})
		return got
	}
	work := func(b *bridge.Bridge, task string, files map[string]string) *state.Task {
		t.Helper()
		status(b, task, "open")
		if _, err := b.Send(ctx, map[string]any{"oas": "task.claim", "task": task}, "", nil, ""); err != nil {
			t.Fatal(err)
		}
		var w *state.ClaimWindow
		waitWindow(t, task+"'s claim window fixed", func() bool {
			w = b.State().Tasks[task].Window
			return w != nil && w.Close != 0
		})
		jump(max(w.Close, w.Draw) + 1) // no one contests it
		status(b, task, "claimed")
		s := synced(t, ctx, b, task)
		for name, body := range files {
			if err := os.WriteFile(filepath.Join(s.Dir, name), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := b.SubmitCode(ctx, task, "the answer"); err != nil {
			t.Fatal(err)
		}
		return status(fb, task, "submitted")
	}
	accepted := func(b *bridge.Bridge, task string) *state.Task {
		t.Helper()
		waitWindow(t, task+"'s review open to "+b.Agent(), func() bool {
			st := b.State()
			tk := st.Tasks[task]
			if tk != nil && tk.Draw != nil && !tk.Draw.Unscheduled() {
				jump(tk.Draw.OpenRound) // to the round any voter may review it
			}
			return tk != nil && tk.Status == "submitted" &&
				(tk.Draw == nil || (!tk.Draw.Unscheduled() && st.Round >= tk.Draw.OpenRound))
		})
		if err := bridge.NewClient(b.Dir).Call(ctx, "/review", map[string]any{"task": task, "decision": "accept",
			"note": "checked"}, nil); err != nil {
			t.Fatalf("%s accepting %s: %v", b.Agent(), task, err)
		}
		waitWindow(t, task+"'s audit draw made", func() bool {
			tk := fb.State().Tasks[task]
			if r, ok := tk.Draw.Pending(); ok {
				jump(r)
			}
			return tk.Status != "submitted" || tk.Draw == nil || tk.Draw.Made >= len(tk.Draw.Rounds)
		})
		return status(fb, task, "accepted")
	}
	accepted(fb, work(alice, step, map[string]string{"answer.txt": "41\n"}).ID)

	// bob challenges it; the rules refuse a second challenge and alice's, and his bridge says so first.
	if err := os.WriteFile(filepath.Join(ws["bob"], "run.log"), []byte("answer.txt holds 41\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	one := 1
	in := bridge.ChallengeIn{Task: step, File: "answer.txt", Lines: []int{1, 1},
		Command: []string{"sh", "-c", `test "$(cat answer.txt)" = 42`}, Exit: &one, Log: "run.log"}
	status(alice, step, "accepted")
	if _, err := alice.Challenge(ctx, in); err == nil ||
		!strings.Contains(err.Error(), "is a party to "+step+", as its worker's or an accepting reviewer's principal") {
		t.Fatalf("alice's challenge: %v", err)
	}
	status(bob, step, "accepted")
	res, err := bob.Challenge(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	cid := res.Challenge
	waitFor(t, "bob's and the founder's bridges read the challenge", func() bool {
		return bob.State().Challenges[cid] != nil && fb.State().Challenges[cid] != nil
	})
	if _, err := bob.Challenge(ctx, in); err == nil ||
		!strings.Contains(err.Error(), "challenge "+cid+" of "+step+" is open: confirm it instead") {
		t.Fatalf("bob's second challenge: %v", err)
	}
	c := fb.State().Challenges[cid]
	if len(c.Evidence) != 1 {
		t.Fatalf("the challenge cites %v", c.Evidence)
	}
	claim := actionAt(t, fb, c.Evidence[0])
	if claim["oas"] != bridge.ChallengeEvidence || claim["task"] != step || claim["file"] != "answer.txt" {
		t.Fatalf("the challenge's evidence entry: %v", claim)
	}

	// carol's bridge re-runs it and she confirms it: two principals stand behind it, and its case opens.
	reversal := func(b *bridge.Bridge) bridge.ReversalView {
		for _, v := range b.Reversals(0) {
			if v.Short == cid {
				return v
			}
		}
		return bridge.ReversalView{}
	}
	if _, err := alice.Confirm(ctx, cid); err == nil || !strings.Contains(err.Error(), "is a party to") {
		t.Fatalf("alice's confirmation: %v", err)
	}
	waitForWithin(t, "carol's bridge re-running the challenge", 2*time.Minute, func() bool {
		run := reversal(carol).YourRun
		return run != nil && run.Status == bridge.CheckFailed
	})
	if run := reversal(carol).YourRun; run.Exit == nil || *run.Exit != 1 || !run.Matched {
		t.Fatalf("carol's re-run: %+v", run)
	}
	if _, err := carol.Confirm(ctx, cid); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the challenge heard", func() bool { return fb.State().Challenges[cid].Status == "heard" })
	c = fb.State().Challenges[cid]
	rerun := actionAt(t, fb, c.Confirmations[0].Evidence[0])
	if len(c.Confirmations) != 1 || c.Confirmations[0].By != "carol" || rerun["oas"] != bridge.ChallengeRerun ||
		rerun["matched"] != true || !strings.HasPrefix(rerun["output"].(string), "sha256:") {
		t.Fatalf("carol's confirmation %+v cites %v", c.Confirmations, rerun)
	}
	pid := c.Case
	p := fb.State().Proposals[pid]
	if p.Type != "task.retract" || p.Value != step || !slices.Equal(p.Electorate, []string{"dave", "erin"}) {
		t.Fatalf("the case: %+v", p)
	}
	waitFor(t, "dave's bridge reads the case", func() bool { return dave.State().Proposals[pid] != nil })
	if v := reversal(dave); v.Case == nil || !v.Case.YourSeat || v.Case.ID != pid {
		t.Fatalf("dave's view of the case: %+v", v.Case)
	}
	for _, seat := range []*bridge.Bridge{dave, erin} {
		waitFor(t, seat.Agent()+"'s bridge reads the case", func() bool { return seat.State().Proposals[pid] != nil })
		if err := bridge.NewClient(seat.Dir).Call(ctx, "/vote", map[string]any{"proposal": pid, "choice": "yes",
			"reason": "the re-run exits 1: answer.txt holds 41"}, nil); err != nil {
			t.Fatalf("%s's vote: %v", seat.Agent(), err)
		}
	}
	jump(p.MinRound)
	waitForWithin(t, "the case applied", 30*time.Second, func() bool {
		return fb.State().Proposals[pid].Status == "applied"
	})

	// The task reopens with its repair, neither of them alice's.
	st := fb.State()
	repair := "t-" + strings.TrimPrefix(pid, "p-")
	if tk := st.Tasks[step]; tk.Status != "open" || len(tk.Retractions) != 1 || tk.Retractions[0].Worker != "alice" {
		t.Fatalf("the retracted task: %+v", tk)
	}
	if rt := st.Tasks[repair]; rt == nil || rt.Repairs != step || rt.Status != "open" ||
		!slices.Equal(st.Repos["lib"].Owes, []string{repair}) {
		t.Fatalf("the repair %s: %+v, lib owes %v", repair, rt, st.Repos["lib"].Owes)
	}

	// The index serves the case, the task's retraction and its challenge, the repair and lib's debt.
	var cs index.ProposalDetail
	waitForWithin(t, "the index to read the case applied", 30*time.Second, func() bool {
		cs = index.ProposalDetail{}
		return get("/proposals/"+pid, &cs) && cs.Status == "applied"
	})
	sp := st.Proposals[pid]
	if k := cs.Case; k == nil || k.Adjudicator != sp.Adjudicator || k.Challenge != cid || len(k.Parties) == 0 ||
		!slices.Equal(k.Parties, sp.Parties) || !slices.Equal(k.Evidence, sp.Evidence) || k.Unheard {
		t.Fatalf("the index's case %+v; the state's adjudicator %q, parties %v, evidence %v", cs.Case, sp.Adjudicator,
			sp.Parties, sp.Evidence)
	}
	var td index.TaskDetail
	if !get("/tasks/"+step, &td) || td.Status != "open" || td.Retracted != 1 || len(td.Retractions) != 1 ||
		td.Retractions[0] != (index.Retraction{Case: pid, At: td.Retractions[0].At, Worker: "alice",
			Submission: st.Tasks[step].Retractions[0].Submission}) {
		t.Fatalf("the index's retracted task: %+v", td)
	}
	if len(td.Challenges) != 1 {
		t.Fatalf("the index's challenges of %s: %+v", step, td.Challenges)
	}
	if ch := td.Challenges[0]; ch.ID != cid || ch.By != "bob" || ch.Status != "heard" || ch.Case != pid ||
		ch.Behind != 2 || !slices.Equal(ch.Evidence, c.Evidence) || len(ch.Confirmations) != 1 ||
		ch.Confirmations[0].By != "carol" || !slices.Equal(ch.Confirmations[0].Evidence, c.Confirmations[0].Evidence) {
		t.Fatalf("the index's challenge: %+v", ch)
	}
	var rd index.TaskDetail
	if !get("/tasks/"+repair, &rd) || rd.Repairs != step || rd.Status != "open" {
		t.Fatalf("the index's repair: %+v", rd.Task)
	}
	if owes, ok := libOwes(); !ok || !slices.Equal(owes, []string{repair}) {
		t.Fatalf("the index's lib owes %v (listed %v)", owes, ok)
	}
	noted := func(b *bridge.Bridge, kind, has string) bool {
		for _, it := range b.Inbox(false) {
			if it.Kind == kind && it.Task == step && strings.Contains(it.Why, has) {
				return true
			}
		}
		return false
	}
	waitFor(t, "the challenge's, the case's and the retraction's notes", func() bool {
		return noted(alice, bridge.TaskChallenge, "challenged your accepted work") &&
			noted(dave, "task.retract", "Decide on the evidence") &&
			noted(alice, "task.retracted", "nor its repair, "+repair+",")
	})
	for _, task := range []string{step, repair} {
		status(alice, task, "open")
		if _, err := alice.Send(ctx, map[string]any{"oas": "task.claim", "task": task}, "", nil, ""); err == nil ||
			!strings.Contains(err.Error(), "a retraction took back your principal's work") {
			t.Fatalf("alice's claim of %s: %v", task, err)
		}
	}

	// dave's repair replaces alice's line; erin's bridge checks it does and accepts it.
	fix := work(dave, repair, map[string]string{"answer.txt": "42\n"})
	status(erin, fix.ID, "submitted")
	if rev, err := erin.VerifyCode(ctx, fix); err != nil || !rev.OK {
		t.Fatalf("the repair's review: %+v %v", rev, err)
	}
	accepted(erin, fix.ID)
	waitFor(t, "lib's debt paid", func() bool { return len(fb.State().Repos["lib"].Owes) == 0 })
	waitForWithin(t, "the index to read lib's debt paid", 30*time.Second, func() bool {
		var rd index.TaskDetail
		owes, ok := libOwes()
		return ok && len(owes) == 0 && get("/tasks/"+repair, &rd) && rd.Status == "accepted"
	})
	if g := fb.Governance(); len(g.Retractions) != 1 || g.Retractions[0].Repair != repair ||
		g.Retractions[0].RepairStatus != "accepted" {
		t.Fatalf("the governance view's retractions: %+v", g.Retractions)
	}
}
