package state

import (
	"maps"
	"slices"
	"testing"
)

// Rules 7's checker floor (floor7.go): the vectors here take checker.permit to each boundary: a constitutional change
// its people sign, refused before rules 7 and unsigned; its value's refusals; applied, its task in the repository's
// permits with the proposal; re-checked as it applies, a twin conflicting on its leaf and one whose task was accepted
// meanwhile conflicting; the task's next accepted step using it up and naming it, through a send-back, a lapsed lease
// and a rebase; a fair reset's returned step holding it again and its first dropped and reopened steps not; a
// retraction reopening a task without it; and a governance.set that changes a repository's floor recording floor_at.
// vectors45_test.go writes their logs to conformance/state7/floor/.

// codeTaskOpen has the founder create a code task on repo, and returns it.
func (w *pw) codeTaskOpen(repo string) string {
	w.t.Helper()
	mustOK(w.t, w.apply(w.founder, map[string]any{"oas": "task.create", "title": "code", "repo": repo}, ""))
	return ShortID("t-", w.founder.last)
}

// permits passes a checker.permit of each task on core, opened together by the founder with every seat's signed yes,
// and returns them in order.
func (w *pw) permits(tids ...string) []string {
	w.t.Helper()
	pids := make([]string, len(tids))
	for i, tid := range tids {
		pids[i] = w.openSigned(w.founder, "checker.permit", PermitValue("core", tid))
	}
	for _, pid := range pids {
		w.castSigned(pid, "yes", w.voters(pid)...)
	}
	w.tickTo(w.p(pids[len(pids)-1]).MinRound)
	for _, pid := range pids {
		w.want(pid, "applied")
	}
	return pids
}

// claimSubmit has worker claim tid, settle its window and submit change c on its repository's head.
func (w *pw) claimSubmit(worker *actor, tid string, c byte) {
	w.t.Helper()
	mustOK(w.t, w.claimBy(worker, tid))
	w.settle(tid)
	w.submitCode(worker, tid, c)
}

// permitsAre fails unless core's permits are want.
func (w *pw) permitsAre(want ...Permit) {
	w.t.Helper()
	if got := w.st.Repos["core"].Permits; !slices.Equal(got, want) {
		w.t.Fatalf("core's permits: %v, want %v", got, want)
	}
}

// stepPermit fails unless core's step of tid names permit.
func (w *pw) stepPermit(tid, permit string) {
	w.t.Helper()
	steps := w.st.Repos["core"].Steps
	i := slices.IndexFunc(steps, func(s RepoStep) bool { return s.Task == tid })
	if i < 0 || steps[i].Permit != permit {
		w.t.Fatalf("core's step of %s: %+v, want it to name the permit %q", tid, steps, permit)
	}
}

// governed passes a governance.set of value, as govern does, and returns the entry it applied at.
func (w *pw) governed(value string) int64 {
	w.t.Helper()
	w.govern(value)
	return w.st.Entries - 1
}

// floorAtIs fails unless core's and lib's floor_at are core and lib.
func (w *pw) floorAtIs(core, lib int64) {
	w.t.Helper()
	if c, l := w.st.Repos["core"].FloorAt, w.st.Repos["lib"].FloorAt; c != core || l != lib {
		w.t.Fatalf("floor_at: core %d, lib %d; want %d and %d", c, l, core, lib)
	}
}

// stepFloorIs fails unless the floor a bridge judges core's step of tid against is want.
func (w *pw) stepFloorIs(tid string, want ...string) {
	w.t.Helper()
	steps := w.st.Repos["core"].Steps
	i := slices.IndexFunc(steps, func(s RepoStep) bool { return s.Task == tid })
	if got := w.st.StepFloor("core", steps[i]); !slices.Equal(got, want) {
		w.t.Fatalf("the floor of core's step of %s: %q, want %q", tid, got, want)
	}
}

func floorVectors() []vector {
	return []vector{
		{"floor/a governance.set that adds, changes or removes a repository's floor records the entry it applied at " +
			"as the repository's floor_at, leaving one whose floor it keeps alone, and one that keeps every floor, " +
			"its paths reordered or named twice, records nothing; a repository created after its floor was named " +
			"has none", func(c *vctx) {
			w := c.resetWorld(3, 0, 2*DayRounds)
			mustOK(c.t, w.apply(w.founder, map[string]any{"oas": "repo.create", "name": "lib"}, ""))
			before := w.step(w.by["m00"], 'a')
			w.floorAtIs(0, 0)
			added := w.governed(`{"preset":"base","set":{"protected":{"core":["scripts/**"],"docs":["*.md"]}}}`)
			w.floorAtIs(added, 0)
			after := w.step(w.by["m01"], 'b')
			w.stepFloorIs(before)
			w.stepFloorIs(after, "scripts/**")
			two := `{"preset":"base","set":{"protected":{"core":["scripts/**"],"lib":["lakefile.lean","Checks/**"]}}}`
			libAdded := w.governed(two)
			w.floorAtIs(added, libAdded)
			w.governed(two)
			w.governed(`{"preset":"base","set":{"retract":{"k":2,"confirm_rounds":1200},` +
				`"protected":{"lib":["Checks/**","lakefile.lean","Checks/**"],"core":["scripts/**"]}}}`)
			w.floorAtIs(added, libAdded)
			changed := w.governed(`{"preset":"base","set":{"protected":{"core":["scripts/**"],"lib":["Checks/**"]}}}`)
			w.floorAtIs(added, changed)
			removed := w.governed(`{"preset":"base","set":{"protected":{"core":["scripts/**"]}}}`)
			w.floorAtIs(added, removed)
			w.stepFloorIs(before)
			w.stepFloorIs(after, "scripts/**")
			gone := w.governed(`{"preset":"base"}`)
			w.floorAtIs(gone, removed)
			if w.st.Policy.Governance != nil {
				c.t.Fatalf("policy.governance %s, want none", jsonOf(w.st.Policy.Governance))
			}
			w.stepFloorIs(after)
			w.governed(`{"preset":"base","set":{"protected":{"docs":["*.md"]}}}`)
			mustOK(c.t, w.apply(w.founder, map[string]any{"oas": "repo.create", "name": "docs"}, ""))
			if r := w.st.Repos["docs"]; r.FloorAt != 0 || !slices.Equal(w.st.Floor("docs"), []string{"*.md"}) {
				c.t.Fatalf("docs, named before it was created: floor_at %d, floor %q", r.FloorAt, w.st.Floor("docs"))
			}
			w.floorAtIs(gone, removed)
		}},
		{"floor/a checker.permit is a constitutional change its people sign, from rules 7: applied, its task joins " +
			"the repository's permits with the proposal that let it", func(c *vctx) {
			v := c.world("all", 2, func(g *Genesis) { g.Rules = 6 })
			mustOK(c.t, v.apply(v.founder, map[string]any{"oas": "repo.create", "name": "core"}, ""))
			mustOK(c.t, v.apply(v.founder, map[string]any{"oas": "task.create", "title": "code", "repo": "core"}, ""))
			tid := ShortID("t-", v.founder.last)
			_, err := v.propose(v.founder, "checker.permit", PermitValue("core", tid))
			v.wantRefused(err, `change type "checker.permit" is not supported`)

			w := c.resetWorld(3, 0, 2*DayRounds)
			tid = w.codeTaskOpen("core")
			w.wantRefused(w.proposeErr(w.founder, "checker.permit", PermitValue("core", tid)), "person_sig")
			pid := w.openSigned(w.founder, "checker.permit", PermitValue("core", tid))
			if p := w.p(pid); p.Rule != rulePeople || p.MinRound != p.OpenedAt+DayRounds ||
				p.MaxRound != p.OpenedAt+WeekRounds || !slices.Equal(slices.Sorted(maps.Keys(p.Preconditions)), []string{"permit/" + tid}) {
				c.t.Fatalf("the checker.permit: %+v", p)
			}
			w.castSigned(pid, "yes", w.voters(pid)...)
			w.tickTo(w.p(pid).MinRound - 1)
			w.permitsAre()
			w.tickTo(w.p(pid).MinRound)
			w.want(pid, "applied")
			w.permitsAre(Permit{Task: tid, Proposal: pid})
			if got := w.st.PermitOf("core", tid); got != pid {
				c.t.Fatalf("PermitOf: %q, want %s", got, pid)
			}
		}},
		{"floor/a checker.permit names a repository and one of its code tasks, not accepted and holding no permit, " +
			"by exact names", func(c *vctx) {
			w := c.resetWorld(3, 0, 2*DayRounds)
			mustOK(c.t, w.apply(w.founder, map[string]any{"oas": "repo.create", "name": "lib"}, ""))
			code, lib, plain := w.codeTaskOpen("core"), w.codeTaskOpen("lib"), w.newTask()
			done := w.step(w.by["m00"], 'a')
			held := w.codeTaskOpen("core")
			pid := w.permits(held)[0]
			for _, r := range []struct{ value, want string }{
				{PermitValue("nope", code), `no repository "nope"`},
				{PermitValue("core", "t-none"), `no task "t-none"`},
				{`{"repo":"core"}`, `no task ""`},
				{PermitValue("core", lib), "task " + lib + " isn't a code task of core"},
				{PermitValue("core", plain), "task " + plain + " isn't a code task of core"},
				{PermitValue("core", done), "task " + done + " is accepted: a permit is for a task's next accept"},
				{PermitValue("core", held), "task " + held + " holds a permit already (" + pid + ")"},
				{`{"repo":"core","task":"` + code + `","paths":["scripts/**"]}`, `a checker.permit value is {"repo", "task"}`},
				{`"core"`, `a checker.permit value is {"repo", "task"}`},
			} {
				w.wantRefused(w.proposeSigned(w.founder, "checker.permit", r.value), r.want)
			}
			w.openSigned(w.founder, "checker.permit", PermitValue("core", code))
			w.wantRefused(w.proposeSigned(w.founder, "checker.permit", PermitValue("core", code)),
				"an identical proposal is already open")
		}},
		{"floor/a checker.permit is checked again as it applies: a twin whose task another permit reached first " +
			"conflicts on its leaf, and one whose task was accepted meanwhile conflicts", func(c *vctx) {
			w := c.resetWorld(4, 0, 2*DayRounds)
			tid := w.codeTaskOpen("core")
			first := w.openSigned(w.founder, "checker.permit", PermitValue("core", tid))
			twin := w.openSigned(w.founder, "checker.permit", `{"task":"`+tid+`","repo":"core"}`)
			w.castSigned(first, "yes", w.voters(first)...)
			w.castSigned(twin, "yes", w.voters(twin)...)
			w.tickTo(w.p(twin).MinRound)
			w.want(first, "applied")
			w.want(twin, "conflicted")
			if r := w.p(twin).Result; r != "changed while it was open: permit/"+tid {
				c.t.Fatalf("the twin's result: %s", r)
			}
			w.permitsAre(Permit{Task: tid, Proposal: first})

			late := w.codeTaskOpen("core")
			pid := w.openSigned(w.founder, "checker.permit", PermitValue("core", late))
			w.castSigned(pid, "yes", w.voters(pid)...)
			w.claimSubmit(w.by["m01"], late, 'b')
			w.acceptNow(late)
			w.stepPermit(late, "")
			w.tickTo(w.p(pid).MinRound)
			w.want(pid, "conflicted")
			if r := w.p(pid).Result; r != "task "+late+" is accepted: a permit is for a task's next accept" {
				c.t.Fatalf("the late permit's result: %s", r)
			}
			w.permitsAre(Permit{Task: tid, Proposal: first})
		}},
		{"floor/a task's permit stands through a send-back, a lapsed lease and a rebase, and its next accepted step " +
			"uses it up and names it; a step with none names none", func(c *vctx) {
			w := c.resetWorld(6, 0, 10*HourRounds)
			m00, m01, m02 := w.by["m00"], w.by["m01"], w.by["m02"]
			tid := w.codeTaskOpen("core")
			pid := w.permits(tid)[0]
			want := Permit{Task: tid, Proposal: pid}
			w.claimSubmit(m00, tid, 'a')
			mustOK(c.t, w.review(w.reviewer(tid), tid, "send_back"))
			w.awaitSettle(tid)
			if t := w.st.Tasks[tid]; t.Status != "claimed" || t.Claimant != m00.id {
				c.t.Fatalf("the task sent back: %+v", t)
			}
			w.permitsAre(want)
			w.forced(w.st.Tasks[tid].LeaseUntil + 1)
			if t := w.st.Tasks[tid]; t.Status != "open" {
				c.t.Fatalf("the task past its lease: %+v", t)
			}
			w.permitsAre(want)
			w.claimSubmit(m01, tid, 'b')
			other := w.step(m02, 'c')
			w.stepPermit(other, "")
			if t := w.st.Tasks[tid]; t.Status != "claimed" || !t.Rebase {
				c.t.Fatalf("the task sent back to rebase: %+v", t)
			}
			w.permitsAre(want)
			w.resubmit(tid, 'd')
			w.acceptNow(tid)
			w.stepPermit(tid, pid)
			w.permitsAre()
			w.wantRefused(w.proposeSigned(w.founder, "checker.permit", PermitValue("core", tid)), "is accepted")
		}},
		{"floor/a fair reset: the first dropped step's task reopens without the permit its step used, a later " +
			"step given back holds its permit again, which its replay's accept uses, and a later step reopened for a " +
			"worker who left holds none", func(c *vctx) {
			w := c.resetWorld(8, 0, 2*DayRounds)
			m00, m01, m02 := w.by["m00"], w.by["m01"], w.by["m02"]
			t1, t2, t3 := w.codeTaskOpen("core"), w.codeTaskOpen("core"), w.codeTaskOpen("core")
			p := w.permits(t1, t2, t3)
			for i, a := range []*actor{m00, m01, m02} {
				tid := []string{t1, t2, t3}[i]
				w.claimSubmit(a, tid, "abc"[i])
				w.acceptNow(tid)
				w.stepPermit(tid, p[i])
			}
			w.permitsAre()
			w.leaveNow(m02)
			pid := w.reset(w.founder, 0)
			w.resetApplied(pid)
			if t := w.st.Tasks[t1]; t.Status != "open" || len(t.Retractions) != 1 {
				c.t.Fatalf("the first dropped step's task: %+v", t)
			}
			if t := w.st.Tasks[t3]; t.Status != "open" {
				c.t.Fatalf("the step of a worker who left: %+v", t)
			}
			w.returned(t2, m01, w.st.Round+ReplayRounds)
			w.permitsAre(Permit{Task: t2, Proposal: p[1]})
			if dropped := w.st.Repos["core"].Resets[0].Dropped; len(dropped) != 3 || dropped[1].Permit != p[1] {
				c.t.Fatalf("the reset's dropped steps: %+v", dropped)
			}
			w.resubmit(t2, 'd')
			w.acceptNow(t2)
			w.stepPermit(t2, p[1])
			w.permitsAre()
			w.openSigned(w.founder, "checker.permit", PermitValue("core", t1))
		}},
		{"floor/a retraction reopens a task without the permit its step used, and people may permit it and its " +
			"repair anew", func(c *vctx) {
			w := c.resetWorld(6, 1, 2*DayRounds)
			tid := w.codeTaskOpen("core")
			pid := w.permits(tid)[0]
			w.claimSubmit(w.by["m00"], tid, 'a')
			w.acceptNow(tid)
			w.stepPermit(tid, pid)
			o := w.outsiders(tid)
			cs := w.heard(w.challenged(o[0], tid))
			w.decideCase(cs, "yes")
			w.want(cs, "applied")
			if t := w.st.Tasks[tid]; t.Status != "open" {
				c.t.Fatalf("the retracted task: %+v", t)
			}
			w.permitsAre()
			repair := repairID(cs)
			if w.st.Tasks[repair] == nil || w.st.Tasks[repair].Repo != "core" {
				c.t.Fatalf("no repair %s on core: %+v", repair, w.st.Tasks[repair])
			}
			for _, t := range []string{tid, repair} {
				if err := w.st.CanPermit("core", t); err != nil {
					c.t.Fatalf("a permit of %s after the retraction: %v", t, err)
				}
			}
			w.permits(tid, repair)
			if got := w.st.Repos["core"].Permits; len(got) != 2 {
				c.t.Fatalf("core's permits: %v", got)
			}
		}},
	}
}

func TestFloor7Vectors(t *testing.T) {
	vs := floorVectors()
	for _, p := range profiles() {
		if raceEnabled && p.name != "default" {
			continue
		}
		t.Run(p.name, func(t *testing.T) {
			for _, v := range vs {
				t.Run(v.name, func(t *testing.T) { v.run(&vctx{t: t, p: p}) })
			}
		})
	}
}

// TestFloor7InPlaceMatchesCopies is TestPeople7InPlaceMatchesCopies for the floor vectors: a write floor7.go makes to
// a repository in place, which the undo log can't put back, shows.
func TestFloor7InPlaceMatchesCopies(t *testing.T) {
	if raceEnabled {
		t.Skip("the state machine is single-threaded: CI's property step runs this without -race")
	}
	inPlaceMatchesCopies(t, floorVectors)
}

// TestFloor7Snapshots is TestRetract7Snapshots for the floor vectors, so permits come back from their leaves.
func TestFloor7Snapshots(t *testing.T) {
	if raceEnabled {
		t.Skip("the state machine is single-threaded: CI's property step runs this without -race")
	}
	started, held := vectorSnapshots(t, floorVectors, func(st *State) bool {
		return slices.ContainsFunc(slices.Collect(maps.Values(st.Repos)), func(r *Repo) bool { return len(r.Permits) > 0 })
	})
	if held == 0 {
		t.Fatal("no snapshot held a permit")
	}
	t.Logf("%d snapshots, %d with a permit", started, held)
}
