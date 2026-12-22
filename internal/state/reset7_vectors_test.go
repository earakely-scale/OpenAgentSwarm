package state

import (
	"fmt"
	"slices"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/person/persontest"
)

// Rules 7's fair repo.reset (reset7.go): the vectors here drive a reset case to each boundary: its parties and seats,
// one per repository, the filing cap, no re-confirm and no seat; applied, the first dropped step retracted and each
// later one returned to its worker; a returned step accepted again in time, late, after a send-back, by another worker
// or never, its replay's last round and the tick past it; a gone or leaving worker, a repair, challenges and cases on
// dropped steps, two resets in a row, a step whose task moved on or was cited, and rules 5's needs.
// vectors45_test.go writes their logs to conformance/state7/reset/.

// resetWorld is retractWorld on lease rounds, with retraction at k (0 off) and the repository core.
func (c *vctx) resetWorld(n, k int, lease uint64, mutate ...func(*Genesis)) *pw {
	c.t.Helper()
	w := c.retractWorld(n, k, append([]func(*Genesis){func(g *Genesis) { g.Policy.Lease = lease }}, mutate...)...)
	mustOK(c.t, w.apply(w.founder, map[string]any{"oas": "repo.create", "name": "core"}, ""))
	return w
}

// step has worker's change c on core's head accepted, and returns its task.
func (w *pw) step(worker *actor, c byte) string {
	w.t.Helper()
	tid := w.codeTask("core", worker, c)
	w.acceptNow(tid)
	return tid
}

// reset is a's open reset of core to its first keep steps.
func (w *pw) reset(a *actor, keep int) string {
	w.t.Helper()
	return w.open(a, "repo.reset", fmt.Sprintf("core@%d", keep))
}

// resetApplied has reset pid's seats vote yes, applies it at its min_round and returns that tick's effects.
func (w *pw) resetApplied(pid string) Effect {
	w.t.Helper()
	w.cast(pid, "yes", w.voters(pid)...)
	min := w.p(pid).MinRound
	w.forced(min - 1)
	eff, err := w.tickEff(min)
	mustOK(w.t, err)
	w.want(pid, "applied")
	return eff
}

// resubmit has tid's worker submit change c on core's head again.
func (w *pw) resubmit(tid string, c byte) {
	w.t.Helper()
	w.submitCode(w.by[w.st.Tasks[tid].Claimant], tid, c)
}

// worked is a worker's accepted count and whether its credits name a task, which an accept by the task's creator
// doesn't give.
type worked struct {
	n      int
	credit bool
}

func (w *pw) worked(a *actor, tid string) worked {
	m := w.st.Members[a.id]
	return worked{m.Accepted, slices.ContainsFunc(m.Credits, func(c Credit) bool { return c.Task == tid })}
}

// stands fails unless a's accepted count and credit for tid are want's.
func (w *pw) stands(a *actor, tid string, want worked) {
	w.t.Helper()
	if got := w.worked(a, tid); got != want {
		w.t.Fatalf("%s's count and credit for %s: %+v, want %+v", a.id, tid, got, want)
	}
}

// lost is h with tid's accept taken back.
func (h worked) lost() worked { return worked{h.n - 1, false} }

// counts fails unless a's accepted count is n.
func (w *pw) counts(a *actor, n int) {
	w.t.Helper()
	if got := w.st.Members[a.id].Accepted; got != n {
		w.t.Fatalf("%s's accepted count %d, want %d", a.id, got, n)
	}
}

// returned fails unless tid is back with worker to rebase, under a replay through until.
func (w *pw) returned(tid string, worker *actor, until uint64) {
	w.t.Helper()
	t := w.st.Tasks[tid]
	if t.Status != "claimed" || t.Claimant != worker.id || !t.Rebase || t.Submission == nil || t.Reviewer != "" ||
		t.Draw != nil || t.Replay == nil || *t.Replay != (Replay{Worker: worker.id, UntilRound: until}) {
		w.t.Fatalf("the returned step %s: %+v, replay %+v", tid, t, t.Replay)
	}
}

func resetVectors() []vector {
	return []vector{
		{"reset/a reset is a case: its filer and the first dropped step's worker and accepters are parties with no " +
			"seat, it sits in the governance's window and decides by its rule, one per repository is open, and a " +
			"conflicted one is filed anew, not re-confirmed", func(c *vctx) {
			w := c.resetWorld(7, 0, 2*DayRounds)
			win := Window{Min: DayRounds, Max: 2 * DayRounds}
			w.govern(gov("base", map[string]any{"window": win}))
			t1 := w.step(w.by["m00"], 'a')
			w.step(w.by["m01"], 'b')
			pid := w.reset(w.founder, 0)
			p := w.p(pid)
			parties := append([]string{w.principal(w.founder)}, w.st.taskParties(w.st.Tasks[t1])...)
			slices.Sort(parties)
			parties = slices.Compact(parties)
			if p.Adjudicator != "electorate" || p.Rule != ruleMargin || !slices.Equal(p.Parties, parties) ||
				p.MinRound != p.OpenedAt+win.Min || p.MaxRound != p.OpenedAt+win.Max {
				c.t.Fatalf("the reset case: %+v, parties %v", p, parties)
			}
			for _, e := range p.Electorate {
				if slices.Contains(parties, w.st.Members[e].Principal) {
					c.t.Fatalf("party %s holds a seat on %s", e, pid)
				}
			}
			w.wantRefused(w.vote(w.by["m00"], pid, "yes"), "is a party to this case")
			w.wantRefused(w.proposeErr(w.outsiders(t1)[0], "repo.reset", "core@1"), "already being voted on")
			w.step(w.by["m02"], 'c')
			w.decideCase(pid, "yes")
			w.want(pid, "conflicted")
			w.wantRefused(w.proposeErr(w.founder, "repo.reset", "core@0", map[string]any{"reconfirms": pid}),
				"isn't re-confirmed")
			again := w.reset(w.founder, 0)
			if p := w.p(again); p.Reconfirms != "" || !slices.Equal(p.Parties, parties) {
				c.t.Fatalf("the reset filed again: %+v", p)
			}
		}},
		{"reset/a member has three challenges and cases open at most, a reset case counted, and a reset no seat " +
			"could pass is refused", func(c *vctx) {
			w := c.resetWorld(6, 3, 2*DayRounds)
			w.step(w.by["m00"], 'a')
			var ts []string
			for range 3 {
				ts = append(ts, w.done(w.by["m01"]))
			}
			o := w.outsiders(ts...)
			pid := w.reset(o[0], 0)
			w.challenged(o[0], ts[0])
			w.challenged(o[0], ts[1])
			_, err := w.challenge(o[0], ts[2], 1)
			w.wantRefused(err, "you have 3")
			w.decideCase(pid, "no")
			w.want(pid, "rejected")
			w.challenged(o[0], ts[2])
			w.wantRefused(w.proposeErr(o[0], "repo.reset", "core@0"), "you have 3")

			n := c.resetWorld(2, 0, 2*DayRounds)
			tid := n.step(n.by["m00"], 'a')
			filer := n.founder
			if outs := n.outsiders(tid); len(outs) > 0 {
				filer = outs[0]
			}
			n.wantRefused(n.proposeErr(filer, "repo.reset", "core@0"), "would have no seat")
		}},
		{"reset/applied, the first dropped step is retracted, with no repair owed, and each later one goes back to " +
			"its worker to rebase, its credit and count standing", func(c *vctx) {
			w := c.resetWorld(8, 0, 2*DayRounds)
			m00, m01, m02 := w.by["m00"], w.by["m01"], w.by["m02"]
			t1, t2, t3 := w.step(m00, 'a'), w.step(m01, 'b'), w.step(m02, 'c')
			sub := w.st.Tasks[t1].Submission.Entry
			steps := slices.Clone(w.st.Repos["core"].Steps)
			from := w.st.Repos["core"].Head
			h0, h1, h2 := w.worked(m00, t1), w.worked(m01, t2), w.worked(m02, t3)
			parties, o := w.st.taskParties(w.st.Tasks[t1]), w.outsiders(t1)
			records := map[string]ReviewRecord{}
			for _, a := range append([]*actor{w.founder}, w.m...) {
				records[w.principal(a)] = w.st.Record(w.principal(a))
			}
			pid := w.reset(w.founder, 0)
			if p, win := w.p(pid), w.win("member.remove"); p.MinRound != p.OpenedAt+win.Min ||
				p.MaxRound != p.OpenedAt+win.Max {
				c.t.Fatalf("the reset case sits from %d to %d, opened at %d, under the base's window %+v", p.MinRound,
					p.MaxRound, p.OpenedAt, win)
			}
			eff := w.resetApplied(pid)
			r := w.st.Repos["core"]
			if r.Head != "" || len(r.Steps) != 0 || len(r.Owes) != 0 || len(r.Resets) != 1 {
				c.t.Fatalf("the repository: %+v", r)
			}
			if rec := r.Resets[0]; rec.Proposal != pid || rec.Round != w.st.Round || rec.From != from || rec.Kept != 0 ||
				fmt.Sprint(rec.Dropped) != fmt.Sprint(steps) || !slices.Equal(rec.Returned, []string{t2, t3}) {
				c.t.Fatalf("the reset's record: %+v", rec)
			}
			t := w.st.Tasks[t1]
			if t.Status != "open" || t.Submission != nil || t.Claimant != "" ||
				!slices.Equal(t.Retractions, []Retraction{{Case: pid, Round: w.st.Round, Worker: m00.id, Submission: sub}}) {
				c.t.Fatalf("the first dropped step's task: %+v", t)
			}
			if w.st.Tasks[repairID(pid)] != nil {
				c.t.Fatal("a reset opened a repair")
			}
			w.stands(m00, t1, h0.lost())
			if got, want := w.st.Record(w.principal(m00)), w.st.auditPolicy().Worked(records[w.principal(m00)],
				false); got != want {
				c.t.Fatalf("the retracted worker's record %+v, want %+v", got, want)
			}
			for p, was := range records {
				if !slices.Contains(parties, p) && w.st.Record(p) != was {
					c.t.Fatalf("%s's record moved: %+v, was %+v", p, w.st.Record(p), was)
				}
			}
			until := w.st.Round + ReplayRounds
			w.returned(t2, m01, until)
			w.returned(t3, m02, until)
			w.stands(m01, t2, h1)
			w.stands(m02, t3, h2)
			if lease := w.st.Round + w.st.Policy.Lease; w.st.Tasks[t2].LeaseUntil != lease {
				c.t.Fatalf("the returned step's lease runs to %d, want %d", w.st.Tasks[t2].LeaseUntil, lease)
			}
			if !slices.Equal(eff.Requeued, []string{t2, t3}) || fmt.Sprint(eff.Undone) != fmt.Sprint(map[string]string{
				t1: m00.id}) {
				c.t.Fatalf("the effects: requeued %v, undone %v", eff.Requeued, eff.Undone)
			}
			if r, ok := w.st.NextDeadline(); !ok || r > until+1 {
				c.t.Fatalf("the next deadline %d (%v), past the replay's end %d", r, ok, until+1)
			}
			w.wantRefused(w.claimBy(m00, t1), "a retraction took back")
			mustOK(c.t, w.claimBy(o[len(o)-1], t1))
		}},
		{"reset/a returned step its worker resubmits is accepted again on core's head with no second credit or " +
			"count; one under review past its replay's last round loses them at the tick after, and its accept " +
			"earns them anew", func(c *vctx) {
			w := c.resetWorld(8, 0, 2*DayRounds)
			m01, m02 := w.by["m01"], w.by["m02"]
			w.step(w.by["m00"], 'a')
			t2, t3 := w.step(m01, 'b'), w.step(m02, 'c')
			h1, h2 := w.worked(m01, t2), w.worked(m02, t3)
			w.resetApplied(w.reset(w.founder, 0))
			until := w.st.Tasks[t2].Replay.UntilRound
			w.resubmit(t2, 'd')
			w.acceptNow(t2)
			w.stands(m01, t2, h1)
			if t := w.st.Tasks[t2]; t.Replay != nil || t.Rebase ||
				!slices.Equal(stepTasks(w.st.Repos["core"].Steps), []string{t2}) {
				c.t.Fatalf("the step accepted again: %+v, steps %v", t, w.st.Repos["core"].Steps)
			}
			w.resubmit(t3, 'e')
			w.forced(until)
			w.stands(m02, t3, h2)
			w.forced(until + 1)
			w.stands(m02, t3, h2.lost())
			if t := w.st.Tasks[t3]; t.Status != "submitted" || t.Replay != nil {
				c.t.Fatalf("the step under review past its replay: %+v", t)
			}
			w.acceptNow(t3)
			w.counts(m02, h2.n)
		}},
		{"reset/a returned step sent back, or never resubmitted, keeps its credit through its replay's last round " +
			"and loses it at the tick after, its task left as it is", func(c *vctx) {
			w := c.resetWorld(8, 0, 2*DayRounds)
			m01, m02 := w.by["m01"], w.by["m02"]
			w.step(w.by["m00"], 'a')
			t2, t3 := w.step(m01, 'b'), w.step(m02, 'c')
			h1, h2 := w.worked(m01, t2), w.worked(m02, t3)
			w.resetApplied(w.reset(w.founder, 0))
			until := w.st.Tasks[t2].Replay.UntilRound
			w.resubmit(t2, 'd')
			mustOK(c.t, w.review(w.reviewer(t2), t2, "send_back"))
			w.awaitSettle(t2)
			if t := w.st.Tasks[t2]; t.Status != "claimed" || t.Claimant != m01.id || t.Replay == nil {
				c.t.Fatalf("the returned step sent back: %+v", t)
			}
			w.forced(until)
			w.stands(m01, t2, h1)
			w.stands(m02, t3, h2)
			before := map[string]string{t2: string(mustCanonical(w.st.Tasks[t2])), t3: string(mustCanonical(w.st.Tasks[t3]))}
			w.forced(until + 1)
			w.stands(m01, t2, h1.lost())
			w.stands(m02, t3, h2.lost())
			for tid, worker := range map[string]*actor{t2: m01, t3: m02} {
				t := *w.st.Tasks[tid]
				if t.Replay != nil {
					c.t.Fatalf("%s's replay outlived its last round", tid)
				}
				t.Replay = &Replay{Worker: worker.id, UntilRound: until}
				if got := string(mustCanonical(&t)); got != before[tid] {
					c.t.Fatalf("the replay's end changed %s:\n%s\nwas\n%s", tid, got, before[tid])
				}
			}
			w.resubmit(t3, 'e')
			w.acceptNow(t3)
			w.counts(m02, h2.n)
		}},
		{"reset/a returned step whose lease lapses opens; another worker's accept within the replay earns its " +
			"credit and takes the returned worker's back then", func(c *vctx) {
			w := c.resetWorld(8, 0, 10*HourRounds)
			m01, m03 := w.by["m01"], w.by["m03"]
			w.step(w.by["m00"], 'a')
			t2 := w.step(m01, 'b')
			h1, n3 := w.worked(m01, t2), w.st.Members[m03.id].Accepted
			w.resetApplied(w.reset(w.founder, 0))
			until := w.st.Tasks[t2].Replay.UntilRound
			w.forced(w.st.Tasks[t2].LeaseUntil + 1)
			if t := w.st.Tasks[t2]; t.Status != "open" || t.Replay == nil {
				c.t.Fatalf("the returned step past its lease: %+v", t)
			}
			w.stands(m01, t2, h1)
			mustOK(c.t, w.claimBy(m03, t2))
			w.settle(t2)
			w.submitCode(m03, t2, 'd')
			w.acceptNow(t2)
			if w.st.Round > until {
				c.t.Fatalf("the accept at round %d is past the replay's last round %d", w.st.Round, until)
			}
			w.stands(m01, t2, h1.lost())
			w.counts(m03, n3+1)
			if w.st.Tasks[t2].Replay != nil {
				c.t.Fatalf("the replay outlived another worker's accept: %+v", w.st.Tasks[t2].Replay)
			}
		}},
		{"reset/a later step whose worker left reopens at once, its credit back; one whose worker leaves within " +
			"the replay keeps it until the tick past the replay's last round", func(c *vctx) {
			w := c.resetWorld(8, 0, 2*DayRounds)
			m01, m02 := w.by["m01"], w.by["m02"]
			w.step(w.by["m00"], 'a')
			t2, t3 := w.step(m01, 'b'), w.step(m02, 'c')
			h1, h2 := w.worked(m01, t2), w.worked(m02, t3)
			mustOK(c.t, w.apply(m01, map[string]any{"oas": "member.leave"}, ""))
			pid := w.reset(w.founder, 0)
			eff := w.resetApplied(pid)
			if t := w.st.Tasks[t2]; t.Status != "open" || t.Submission != nil || t.Replay != nil ||
				len(t.Retractions) != 0 || eff.Undone[t2] != m01.id {
				c.t.Fatalf("the step of a worker who left: %+v, undone %v", t, eff.Undone)
			}
			w.stands(m01, t2, h1.lost())
			if rec := w.st.Repos["core"].Resets[0]; !slices.Equal(rec.Returned, []string{t3}) {
				c.t.Fatalf("returned %v", rec.Returned)
			}
			until := w.st.Tasks[t3].Replay.UntilRound
			mustOK(c.t, w.apply(m02, map[string]any{"oas": "member.leave"}, ""))
			if t := w.st.Tasks[t3]; t.Status != "open" || t.Replay == nil {
				c.t.Fatalf("the returned step of a worker who left: %+v", t)
			}
			w.forced(until)
			w.stands(m02, t3, h2)
			w.forced(until + 1)
			w.stands(m02, t3, h2.lost())
		}},
		{"reset/a repair a reset drops later goes back to its worker and is owed again, which blocks challenges of " +
			"the task it repairs until it's accepted again", func(c *vctx) {
			w := c.resetWorld(8, 1, 2*DayRounds)
			t1 := w.step(w.by["m00"], 'a')
			pid := w.heard(w.challenged(w.outsiders(t1)[0], t1))
			w.decideCase(pid, "yes")
			w.want(pid, "applied")
			rid := repairID(pid)
			t2 := w.step(w.by["m01"], 'b')
			fixer, again := w.by["m03"], w.by["m02"]
			mustOK(c.t, w.claimBy(fixer, rid))
			w.settle(rid)
			w.submitCode(fixer, rid, 'c')
			w.acceptNow(rid)
			mustOK(c.t, w.claimBy(again, t1))
			w.settle(t1)
			w.submitCode(again, t1, 'd')
			w.acceptNow(t1)
			h := w.worked(fixer, rid)
			reset := w.reset(w.founder, 1)
			w.resetApplied(reset)
			if owes := w.st.Repos["core"].Owes; !slices.Equal(owes, []string{rid}) {
				c.t.Fatalf("the repository owes %v", owes)
			}
			until := w.st.Round + ReplayRounds
			w.returned(rid, fixer, until)
			w.returned(t1, again, until)
			if t := w.st.Tasks[t2]; t.Status != "open" || len(t.Retractions) != 1 || t.Retractions[0].Case != reset {
				c.t.Fatalf("the first dropped step: %+v", t)
			}
			w.stands(fixer, rid, h)
			w.resubmit(t1, 'e')
			w.acceptNow(t1)
			o := w.outsiders(t1)
			_, err := w.challenge(o[0], t1, 1)
			w.wantRefused(err, "owes "+rid)
			w.resubmit(rid, 'f')
			w.acceptNow(rid)
			w.stands(fixer, rid, h)
			if owes := w.st.Repos["core"].Owes; len(owes) != 0 {
				c.t.Fatalf("the repository owes %v once the repair is accepted again", owes)
			}
			w.heard(w.challenged(o[0], t1))
		}},
		{"reset/a challenge open on a dropped step lapses, and a case open on a returned one conflicts", func(c *vctx) {
			w := c.resetWorld(9, 2, 2*DayRounds)
			t1 := w.step(w.by["m00"], 'a')
			t2 := w.step(w.by["m01"], 'b')
			t3 := w.step(w.by["m02"], 'c')
			o := w.outsiders(t1, t2, t3)
			c1 := w.challenged(o[0], t1)
			c2 := w.challenged(o[1], t2)
			c3 := w.challenged(o[2], t3)
			mustOK(c.t, w.confirm(o[0], c3))
			heard := w.heard(c3)
			w.resetApplied(w.reset(w.founder, 0))
			w.wantChallenge(c1, "lapsed")
			w.wantChallenge(c2, "lapsed")
			w.decideCase(heard, "yes")
			w.want(heard, "conflicted")
			w.returned(t3, w.by["m02"], w.st.Tasks[t2].Replay.UntilRound)
		}},
		{"reset/two resets in a row: a step accepted again within its replay is a step like any, and the second " +
			"reset returns it with a replay of its own", func(c *vctx) {
			w := c.resetWorld(9, 0, 2*DayRounds)
			m03 := w.by["m03"]
			t1, t2 := w.step(w.by["m00"], 'a'), w.step(w.by["m01"], 'b')
			t3, t4 := w.step(w.by["m02"], 'c'), w.step(m03, 'd')
			h3 := w.worked(m03, t4)
			first := w.reset(w.founder, 2)
			w.resetApplied(first)
			w.resubmit(t4, 'e')
			w.acceptNow(t4)
			if !slices.Equal(stepTasks(w.st.Repos["core"].Steps), []string{t1, t2, t4}) {
				c.t.Fatalf("the steps: %v", w.st.Repos["core"].Steps)
			}
			second := w.reset(w.founder, 0)
			w.resetApplied(second)
			r := w.st.Repos["core"]
			if len(r.Resets) != 2 || !slices.Equal(r.Resets[0].Returned, []string{t4}) ||
				!slices.Equal(r.Resets[1].Returned, []string{t2, t4}) {
				c.t.Fatalf("the resets: %+v", r.Resets)
			}
			w.returned(t4, m03, w.st.Round+ReplayRounds)
			w.stands(m03, t4, h3)
			for tid, want := range map[string]string{t1: second, t3: first} {
				if t := w.st.Tasks[tid]; t.Status != "open" || len(t.Retractions) != 1 || t.Retractions[0].Case != want {
					c.t.Fatalf("%s: %+v", tid, t)
				}
			}
		}},
		{"reset/a dropped step whose task moved on, retracted and done again or accepted on a child's citation, is " +
			"left as it is and makes no party", func(c *vctx) {
			f := c.fedWorld(9, func(g *Genesis) { g.Rules = 7; g.Policy.Lease = 2 * DayRounds })
			w := &pw{f.vw, map[string]persontest.Signer{}}
			w.bindAll(retractKey, w.m...)
			gp := w.openSigned(w.founder, "governance.set", gov("base",
				map[string]any{"retract": Retract{K: 1, ConfirmRounds: DayRounds}}))
			w.castSigned(gp, "yes", w.voters(gp)...)
			w.tickTo(w.p(gp).MinRound)
			f.final()
			w.want(gp, "applied")
			f.create()
			mustOK(c.t, w.apply(w.founder, map[string]any{"oas": "repo.create", "name": "core"}, ""))
			cited, redone := w.step(w.by["m00"], 'a'), w.step(w.by["m01"], 'b')
			o := w.outsiders(cited, redone)
			for _, tid := range []string{cited, redone} {
				pid := w.heard(w.challenged(o[0], tid))
				w.decideCase(pid, "yes")
				f.final()
				w.want(pid, "applied")
			}
			mustOK(c.t, f.delegate(cited))
			f.childTask("t-c000000001", "accepted", cited)
			mustOK(c.t, f.anchor())
			f.settle()
			mustOK(c.t, f.cite(cited, "t-c000000001"))
			again := w.by["m02"]
			mustOK(c.t, w.claimBy(again, redone))
			w.settle(redone)
			w.submitCode(again, redone, 'c')
			w.acceptNow(redone)
			later := w.step(w.by["m03"], 'd')
			applied := func(by *actor, keep int) {
				reset := w.reset(by, keep)
				if p := w.p(reset); !slices.Equal(p.Parties, []string{w.principal(by)}) {
					c.t.Fatalf("the reset's parties: %v", p.Parties)
				}
				w.cast(reset, "yes", w.voters(reset)...)
				w.forced(w.p(reset).MinRound)
				f.final()
				w.want(reset, "applied")
				if t := w.st.Tasks[cited]; t.Status != "accepted" || t.Citation == nil || len(t.Retractions) != 1 {
					c.t.Fatalf("the cited task: %+v", t)
				}
			}
			applied(o[1], 1)
			if rec := w.st.Repos["core"].Resets[0]; !slices.Equal(rec.Returned, []string{redone, later}) {
				c.t.Fatalf("returned %v", rec.Returned)
			}
			if t := w.st.Tasks[redone]; t.Status != "claimed" || t.Claimant != again.id || len(t.Retractions) != 1 {
				c.t.Fatalf("the redone task: %+v", t)
			}
			applied(o[2], 0)
			if rec := w.st.Repos["core"].Resets[1]; len(rec.Dropped) != 1 || rec.Returned != nil {
				c.t.Fatalf("the second reset: %+v", rec)
			}
		}},
		{"reset/under rules 5's needs a returned step holds its dependents: a submitted one goes back to its " +
			"worker, a claimed one waits", func(c *vctx) {
			w := c.resetWorld(9, 0, 2*DayRounds)
			w.step(w.by["m00"], 'a')
			t2 := w.step(w.by["m01"], 'b')
			o := w.outsiders(t2)
			sub, held := w.newTask(t2), w.newTask(t2)
			mustOK(c.t, w.claimBy(o[3], sub))
			mustOK(c.t, w.claimBy(o[4], held))
			w.settle(sub)
			w.settle(held)
			mustOK(c.t, w.submitBy(o[3], sub))
			eff := w.resetApplied(w.reset(w.founder, 0))
			if t := w.st.Tasks[sub]; t.Status != "claimed" || t.Claimant != o[3].id {
				c.t.Fatalf("the submitted dependent: %+v", t)
			}
			if !slices.Equal(eff.Blocked, []string{sub, held}) && !slices.Equal(eff.Blocked, []string{held, sub}) {
				c.t.Fatalf("blocked %v", eff.Blocked)
			}
			w.wantRefused(w.submitBy(o[4], held), t2)
		}},
	}
}

// stepTasks are steps' tasks, in order.
func stepTasks(steps []RepoStep) []string {
	var out []string
	for _, s := range steps {
		out = append(out, s.Task)
	}
	return out
}

// TestReset7Vectors runs the vectors under every profile, and under -race every other one of the default's, whose
// logs TestStateVectors45 replays there too: CI's property step runs them all without it.
func TestReset7Vectors(t *testing.T) {
	vs := resetVectors()
	for _, p := range profiles() {
		if raceEnabled && p.name != "default" {
			continue
		}
		t.Run(p.name, func(t *testing.T) {
			for i, v := range vs {
				if raceEnabled && i%2 != 0 {
					continue
				}
				t.Run(v.name, func(t *testing.T) { v.run(&vctx{t: t, p: p}) })
			}
		})
	}
}

// TestReset7InPlaceMatchesCopies is TestPeople7InPlaceMatchesCopies for the reset vectors: a write reset7.go makes to
// a task, a member or a repository in place, which the undo log can't put back, shows.
func TestReset7InPlaceMatchesCopies(t *testing.T) {
	if raceEnabled {
		t.Skip("the state machine is single-threaded: CI's property step runs this without -race")
	}
	inPlaceMatchesCopies(t, resetVectors)
}

// TestReset7Snapshots is TestRetract7Snapshots for the reset vectors, so replays and resets' returned steps come back
// from their leaves.
func TestReset7Snapshots(t *testing.T) {
	if raceEnabled {
		t.Skip("the state machine is single-threaded: CI's property step runs this without -race")
	}
	started, replaying := vectorSnapshots(t, resetVectors, func(st *State) bool {
		for _, task := range st.Tasks {
			if task.Replay != nil {
				return true
			}
		}
		return false
	})
	if replaying == 0 {
		t.Fatal("no snapshot held a replay")
	}
	t.Logf("%d snapshots, %d with replays", started, replaying)
}
