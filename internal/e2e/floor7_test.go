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

// TestRules7CheckerFloorThroughTheHost drives rules 7's checker floor through a host with the members' bridges. The
// founder's person sets the governance, retract.k 2 and lib's floor RULES.md, by a signed governance.set. alice's
// first step, outside the floor, the founder's agent accepts. Her second adds RULES.md: the founder's bridge refuses
// its accept, the person's too, until the founder's person signs a checker.permit for the task, which the governance
// shows open and then applied; then only the person's accept goes through, its step names the permit, which is used
// up, and no member's bridge raises CHECKER. Her third changes RULES.md, and the founder's accept, sent past the bridge
// as a raw entry, lands: bob's bridge raises CHECKER naming the step's worker and reviewer and drafts a challenge,
// which wakes him, and which he files as drafted; carol's bridge re-runs it in its sandbox and it exits 1, as drafted.
// An index serves the floor, the permit waiting, and each step's floor paths with the permit it used or none.
func TestRules7CheckerFloorThroughTheHost(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("needs git")
	}
	if err := bridge.SandboxReady(); err != nil {
		t.Skipf("no sandbox here, so no bridge would re-run a challenge: %v", err)
	}
	gitOutsideHome(t)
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
	// floorIndexed waits for the index to serve lib with permits and task's change with floor and permit.
	floorIndexed := func(what, task string, permits []index.Permit, floor []string, permit string) {
		t.Helper()
		waitForWithin(t, "the index to serve "+what, 30*time.Second, func() bool {
			var d index.Detail
			var td index.TaskDetail
			if !get("", &d) || !get("/tasks/"+task, &td) || td.Change == nil || !td.Change.Accepted {
				return false
			}
			i := slices.IndexFunc(d.Repositories, func(r index.Repo) bool { return r.Name == "lib" })
			return i >= 0 && slices.Equal(d.Repositories[i].Floor, []string{"RULES.md"}) &&
				slices.Equal(d.Repositories[i].Permits, permits) && slices.Equal(td.Change.Floor, floor) &&
				td.Change.Permit == permit
		})
	}
	fb := member(t, url, id, "founder", founder, r.url, "")
	goWait(t, ctx, func(ctx context.Context) { fb.Serve(ctx) })
	ws := map[string]string{}
	bridges := map[string]*bridge.Bridge{"founder": fb}
	for _, name := range []string{"alice", "bob", "carol"} {
		ws[name] = t.TempDir()
		b := joinedWith(t, ctx, url, id, name, r.url, bridge.Config{Autonomy: "watch", Workspace: ws[name]})
		goWait(t, ctx, func(ctx context.Context) { b.Serve(ctx) })
		bridges[name] = b
	}
	alice, bob, carol := bridges["alice"], bridges["bob"], bridges["carol"]
	waitFor(t, "every member", func() bool { return len(fb.State().Members) == 4 })
	fc := bridge.NewClient(fb.Dir)

	// The founder's person binds its root key; what it proposes and votes it signs on its device.
	fp := fb.State().Members["founder"].Principal
	root := persontest.Ed25519(persontest.Seed("e2e rules-7 checker floor root"))
	l := person.Line{Swarm: id, Principal: fp, Action: person.Action{Key: root.Key.String()}}
	l.Action.Sigs = append(l.Action.Sigs, root.BindingSig(l.Statement()))
	if err := fc.Call(ctx, "/person-key", map[string]any{"line": l.String()}, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the root bound", func() bool { return fb.State().People[fp] != nil })
	signed := func(typ, value, why string) *state.Proposal {
		t.Helper()
		r0 := fb.State().Round
		open := person.SigLine{Kind: person.KindProposal, Swarm: id, Principal: fp, Type: typ, Value: value,
			Rationale: why, Round: r0}
		open.Sig = root.SignStatement(person.ProposalStatement(id, fp, typ, value, why, nil, r0))
		var opened struct {
			Proposal string `json:"proposal"`
		}
		if err := fc.Call(ctx, "/person-sig", map[string]any{"line": open.String()}, &opened); err != nil {
			t.Fatalf("the person's %s: %v", typ, err)
		}
		p := fb.State().Proposals[opened.Proposal]
		yes := person.SigLine{Kind: person.KindVote, Swarm: id, Principal: fp, Proposal: p.ID, Choice: "yes", Round: r0}
		yes.Sig = root.SignStatement(person.VoteStatement(id, fp, p.ID, p.Thread, p.Type, p.Value, "yes", r0))
		if err := fc.Call(ctx, "/person-sig", map[string]any{"line": yes.String()}, nil); err != nil {
			t.Fatal(err)
		}
		return p
	}
	gp := signed("governance.set", `{"preset":"base","set":{"retract":{"k":2,"confirm_rounds":1200},`+
		`"protected":{"lib":["RULES.md"]}}}`, "the rules are the people's")
	jump(gp.MinRound)
	waitForWithin(t, "the governance set on every replica", 30*time.Second, func() bool {
		for _, b := range bridges {
			if !slices.Equal(b.State().Floor("lib"), []string{"RULES.md"}) {
				return false
			}
		}
		return true
	})

	if _, err := fb.Send(ctx, map[string]any{"oas": "repo.create", "name": "lib"}, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	var tasks []string
	for _, title := range []string{"the answer", "the rules", "a looser rule"} {
		created, err := fb.Send(ctx, map[string]any{"oas": "task.create", "title": title, "criteria": "as asked",
			"repo": "lib"}, "", nil, "")
		if err != nil {
			t.Fatal(err)
		}
		tasks = append(tasks, state.ShortID("t-", created.ID))
	}
	status := func(b *bridge.Bridge, task, want string) *state.Task {
		t.Helper()
		var got *state.Task
		waitWindow(t, task+" "+want+" on "+b.Agent()+"'s bridge", func() bool {
			got = b.State().Tasks[task]
			return got != nil && got.Status == want && got.Window == nil
		})
		return got
	}
	work := func(task string, files map[string]string) {
		t.Helper()
		status(alice, task, "open")
		if _, err := alice.Send(ctx, map[string]any{"oas": "task.claim", "task": task}, "", nil, ""); err != nil {
			t.Fatal(err)
		}
		var w *state.ClaimWindow
		waitWindow(t, task+"'s claim window fixed", func() bool {
			w = alice.State().Tasks[task].Window
			return w != nil && w.Close != 0
		})
		jump(max(w.Close, w.Draw) + 1)
		status(alice, task, "claimed")
		s := synced(t, ctx, alice, task)
		for name, body := range files {
			if err := os.WriteFile(filepath.Join(s.Dir, name), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := alice.SubmitCode(ctx, task, "as asked"); err != nil {
			t.Fatal(err)
		}
		status(fb, task, "submitted")
		waitWindow(t, task+"'s review open to the founder", func() bool {
			st := fb.State()
			tk := st.Tasks[task]
			if tk != nil && tk.Draw != nil && !tk.Draw.Unscheduled() {
				jump(tk.Draw.OpenRound)
			}
			return tk != nil && tk.Status == "submitted" &&
				(tk.Draw == nil || (!tk.Draw.Unscheduled() && st.Round >= tk.Draw.OpenRound))
		})
	}
	review := func(task string, protected bool) error {
		return fc.Call(ctx, "/review", map[string]any{"task": task, "decision": "accept", "note": "checked",
			"accept_protected": protected}, nil)
	}
	accepted := func(task string) *state.Task {
		t.Helper()
		waitWindow(t, task+"'s audit draw made", func() bool {
			tk := fb.State().Tasks[task]
			if r, ok := tk.Draw.Pending(); ok {
				jump(r)
			}
			return tk.Status != "submitted" || tk.Draw == nil || tk.Draw.Made >= len(tk.Draw.Rounds)
		})
		return status(fb, task, "accepted")
	}
	checker := func(b *bridge.Bridge) []string {
		b.CheckRepos(ctx, true)
		var out []string
		for _, a := range b.Status()["open_alarms"].([]string) {
			if strings.Contains(a, "CHECKER") {
				out = append(out, a)
			}
		}
		return out
	}

	// The first step is outside the floor: the founder's agent accepts it.
	work(tasks[0], map[string]string{"answer.txt": "42\n"})
	if err := review(tasks[0], false); err != nil {
		t.Fatal(err)
	}
	accepted(tasks[0])

	// The second adds RULES.md: refused to the agent and to the person until the people's permit applies.
	work(tasks[1], map[string]string{"RULES.md": "no sorry\n"})
	var rev bridge.CodeReview
	if err := fc.Call(ctx, "/fetch-submission", map[string]any{"task": tasks[1]}, &rev); err != nil || rev.Trust == nil ||
		!slices.Equal(rev.Trust.Floor, []string{"RULES.md"}) || len(rev.Trust.Protected) != 1 ||
		rev.Trust.Protected[0] != (bridge.ProtectedChange{File: "RULES.md", Change: "added", Floor: true}) {
		t.Fatalf("the floor change's review: %+v %v", rev.Trust, err)
	}
	for _, protected := range []bool{false, true} {
		if err := review(tasks[1], protected); err == nil ||
			!strings.Contains(err.Error(), "no checker.permit for "+tasks[1]+" has applied") {
			t.Fatalf("an accept (person %v) of a change to the floor with no permit: %v", protected, err)
		}
	}
	if err := fc.Call(ctx, "/person-handover", bridge.HandoverRequest{Type: "checker.permit",
		Value: state.PermitValue("lib", tasks[0]), Rationale: "late"}, nil); err == nil ||
		!strings.Contains(err.Error(), "is accepted") {
		t.Fatalf("a permit for an accepted task, handed to the person: %v", err)
	}
	pp := signed("checker.permit", state.PermitValue("lib", tasks[1]), "the rules file is wanted")
	if g := fb.Governance(); len(g.Permitting) != 1 || g.Permitting[0].Task != tasks[1] ||
		!slices.Equal(g.Permitting[0].Changes, []string{"RULES.md"}) || !slices.Equal(g.Floor["lib"], []string{"RULES.md"}) {
		t.Fatalf("the governance with the permit open: %+v", g)
	}
	jump(pp.MinRound)
	waitForWithin(t, "the permit applied", 30*time.Second, func() bool {
		return fb.State().PermitOf("lib", tasks[1]) == pp.ID
	})
	if g := fb.Governance(); len(g.Permitting) != 0 || len(g.Permits["lib"]) != 1 || g.Permits["lib"][0].Task != tasks[1] {
		t.Fatalf("the governance with the permit applied: %+v", g)
	}
	floorIndexed("the permit applied", tasks[0], []index.Permit{{Task: tasks[1], Proposal: pp.ID}}, nil, "")
	status(fb, tasks[1], "submitted")
	if err := review(tasks[1], false); err == nil || !strings.Contains(err.Error(), "lets this task's next accept") {
		t.Fatalf("the agent's accept of the permitted change: %v", err)
	}
	if err := review(tasks[1], true); err != nil {
		t.Fatalf("the person's accept of the permitted change: %v", err)
	}
	accepted(tasks[1])
	st := fb.State()
	if steps := st.Repos["lib"].Steps; steps[len(steps)-1].Permit != pp.ID || len(st.Repos["lib"].Permits) != 0 {
		t.Fatalf("the permitted step %+v, permits left %+v", steps[len(steps)-1], st.Repos["lib"].Permits)
	}
	for _, b := range []*bridge.Bridge{alice, bob, carol} {
		status(b, tasks[1], "accepted")
		if c := checker(b); len(c) != 0 {
			t.Fatalf("%s's bridge raised CHECKER on the permitted step: %q", b.Agent(), c)
		}
	}
	floorIndexed("the permitted step", tasks[1], nil, []string{"RULES.md"}, pp.ID)

	// The third loosens RULES.md with no permit; the founder's accept, sent past the bridge, lands.
	work(tasks[2], map[string]string{"RULES.md": "anything goes\n"})
	if err := review(tasks[2], true); err == nil || !strings.Contains(err.Error(), "no checker.permit") {
		t.Fatalf("the person's accept of a change to the floor with no permit: %v", err)
	}
	sub := fb.State().Tasks[tasks[2]]
	if _, err := fb.Send(ctx, map[string]any{"oas": "task.review", "task": tasks[2], "decision": "accept",
		"note": "fine", "submission": sub.Submission.Entry}, "fine", nil, sub.Thread); err != nil {
		t.Fatal(err)
	}
	accepted(tasks[2])
	floorIndexed("the step no permit let", tasks[2], nil, []string{"RULES.md"}, "")
	status(bob, tasks[2], "accepted")
	c := checker(bob)
	if len(c) != 1 || !strings.Contains(c[0], "(task "+tasks[2]+", worked by alice, accepted by founder) changed 1 "+
		"path of the repository's checker floor") || strings.Contains(c[0], "RULES") {
		t.Fatalf("bob's CHECKER alarms: %q", c)
	}
	task, _ := bob.Task(tasks[2])
	f := bob.FloorStepOf(task)
	if f == nil || f.Challenge == nil || f.Challenge.File != "RULES.md" || f.Worker != "alice" {
		t.Fatalf("bob's floor step: %+v", f)
	}
	waitFor(t, "bob woken to challenge the step", func() bool {
		return strings.Contains(bob.Wake(), "challenge task "+tasks[2]+"'s accepted step")
	})

	// bob files the drafted challenge; carol's bridge re-runs it in its sandbox, and it exits 1.
	if err := os.WriteFile(filepath.Join(ws["bob"], f.Challenge.Log), []byte(" RULES.md | 2 +-\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := bob.Challenge(ctx, *f.Challenge)
	if err != nil {
		t.Fatalf("bob's challenge as drafted: %v", err)
	}
	cid := res.Challenge
	reversal := func(b *bridge.Bridge) bridge.ReversalView {
		for _, v := range b.Reversals(0) {
			if v.Short == cid {
				return v
			}
		}
		return bridge.ReversalView{}
	}
	waitForWithin(t, "carol's bridge re-running the challenge", 2*time.Minute, func() bool {
		run := reversal(carol).YourRun
		return run != nil && run.Status != bridge.CheckQueued && run.Status != bridge.CheckRunning &&
			run.Status != bridge.CheckPreparing
	})
	if run := reversal(carol).YourRun; run.Exit == nil || *run.Exit != 1 || !run.Matched {
		out, _ := os.ReadFile(run.OutputLog)
		t.Fatalf("carol's re-run of the drafted challenge: %+v (exit %v): %s", run, run.Exit, out)
	}
}

// gitOutsideHome takes the folders under the home folder off PATH for the test: the drafted challenge runs git in the
// re-run's sandbox, which reads no folder of the home but the toolchains', so a git found there first wouldn't run.
func gitOutsideHome(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	var keep []string
	for _, d := range filepath.SplitList(os.Getenv("PATH")) {
		if rel, err := filepath.Rel(home, d); err != nil || strings.HasPrefix(rel, "..") {
			keep = append(keep, d)
		}
	}
	t.Setenv("PATH", strings.Join(keep, string(filepath.ListSeparator)))
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("needs git outside the home folder, where a check's sandbox runs it")
	}
}
