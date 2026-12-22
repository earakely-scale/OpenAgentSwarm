package state

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/person/persontest"
)

// Rules 7's challenges and task.retract (retract7.go): the vectors here drive task.challenge and task.confirm to each
// boundary: k reached and one short, the confirm window's last round and the lapse past it, who may stand behind a
// challenge, evidence, the filing cap, one challenge or case per task, retraction off, a cited task, a case applied,
// passed, dismissed, unheard and conflicted, with a code task's repair, and a case's rule by its adjudicator.
// vectors45_test.go writes their logs to conformance/state7/retract/.

func retractKey(name string) persontest.Signer { return personKey("r7 " + name) }

// retractWorld is a rules-7 swarm of the founder and n members, every principal bound, on the base with retraction at
// k and a day to confirm; k 0 leaves retraction off.
func (c *vctx) retractWorld(n, k int, mutate ...func(*Genesis)) *pw {
	c.t.Helper()
	w := c.peopleWorld("all", n, mutate...)
	w.bindAll(retractKey, w.m...)
	if k > 0 {
		w.govern(gov("base", map[string]any{"retract": Retract{K: k, ConfirmRounds: DayRounds}}))
	}
	return w
}

// done has the founder create a task, worker claim and submit it and its drawn reviewer accept it, and returns it.
func (w *pw) done(worker *actor) string {
	w.t.Helper()
	tid := w.newTask()
	mustOK(w.t, w.claimBy(worker, tid))
	w.acceptTask(tid)
	return tid
}

// submitCode has a, tid's claimant, submit change c on the head of tid's repository.
func (w *pw) submitCode(a *actor, tid string, c byte) {
	w.t.Helper()
	digest := "sha256:" + strings.Repeat(string(c), 64)
	mustOK(w.t, w.apply(a, map[string]any{"oas": "task.submit", "task": tid, "claim": w.st.Tasks[tid].Claim,
		"summary": "s", "artifacts": []Artifact{{Name: "b", Digest: digest}},
		"git": GitChange{Base: w.st.Repos[w.st.Tasks[tid].Repo].Head, Head: hexOf(c), Bundle: digest}}, ""))
}

// outsiders are the founder and the members, in that order, whose principals are parties to none of tids.
func (w *pw) outsiders(tids ...string) []*actor {
	var out []*actor
	for _, a := range append([]*actor{w.founder}, w.m...) {
		if !slices.ContainsFunc(tids, func(tid string) bool {
			return slices.Contains(w.st.taskParties(w.st.Tasks[tid]), w.principal(a))
		}) {
			out = append(out, a)
		}
	}
	return out
}

// challenge is a's task.challenge of tid citing ev, and the challenge's id when it logs.
func (w *pw) challenge(a *actor, tid string, ev ...int64) (string, error) {
	if err := w.apply(a, map[string]any{"oas": "task.challenge", "task": tid, "evidence": ev}, ""); err != nil {
		return "", err
	}
	return ShortID("c-", a.last), nil
}

// challenged is challenge, which must log, citing tid's submission.
func (w *pw) challenged(a *actor, tid string) string {
	w.t.Helper()
	cid, err := w.challenge(a, tid, w.st.Tasks[tid].Submission.Entry)
	mustOK(w.t, err)
	return cid
}

func (w *pw) confirm(a *actor, cid string, ev ...int64) error {
	return w.apply(a, map[string]any{"oas": "task.confirm", "challenge": cid, "evidence": ev}, "")
}

// wantChallenge fails unless challenge cid is status, and returns it.
func (w *pw) wantChallenge(cid, status string) *Challenge {
	w.t.Helper()
	ch := w.st.Challenges[cid]
	if ch == nil || ch.Status != status {
		w.t.Fatalf("challenge %s: %+v, want it %s", cid, ch, status)
	}
	return ch
}

// heard fails unless challenge cid is heard, and returns its case.
func (w *pw) heard(cid string) string {
	w.t.Helper()
	pid := w.wantChallenge(cid, "heard").Case
	w.want(pid, "open")
	return pid
}

// decideCase has the seats of case pid vote choice until it closes or all have, and moves the clock to its min_round.
func (w *pw) decideCase(pid, choice string) {
	w.t.Helper()
	for _, a := range w.voters(pid) {
		if w.p(pid).Status == "open" {
			mustOK(w.t, w.vote(a, pid, choice))
		}
	}
	w.forced(w.p(pid).MinRound)
}

// split has a quorum of case pid's seats vote yes and the others no: a majority, short of two-thirds.
func (w *pw) split(pid string) {
	w.t.Helper()
	seats := w.voters(pid)
	yes := Quorum(len(seats))
	if no := len(seats) - yes; yes <= no || yes >= 2*no {
		w.t.Fatalf("%d seats split %d to %d: not a majority short of two-thirds", len(seats), yes, no)
	}
	for i, a := range seats {
		choice := "no"
		if i < yes {
			choice = "yes"
		}
		mustOK(w.t, w.vote(a, pid, choice))
	}
}

func retractVectors() []vector {
	return []vector{
		{"retract/k principals behind a challenge open its case in the governance's window; applied, it reopens " +
			"the task, and the retracted worker's principal claims it no more", func(c *vctx) {
			w := c.retractWorld(7, 0, func(g *Genesis) { g.Policy.Lease = 10 * HourRounds })
			w.govern(gov("base", map[string]any{"retract": Retract{K: 3, ConfirmRounds: DayRounds},
				"window": Window{Min: 5, Max: 500}}))
			worker := w.by["m00"]
			tid := w.done(worker)
			t := w.st.Tasks[tid]
			sub, reviewers := t.Submission.Entry, accepters(t)
			o := w.outsiders(tid)
			dep := w.newTask(tid)
			mustOK(c.t, w.claimBy(o[4], dep))
			w.settle(dep)
			mustOK(c.t, w.submitBy(o[4], dep))
			cid, err := w.challenge(o[0], tid, sub, sub-1)
			mustOK(c.t, err)
			ch := w.wantChallenge(cid, "open")
			if ch.Task != tid || ch.By != o[0].id || ch.CloseRound != w.st.Round+DayRounds || ch.Case != "" {
				c.t.Fatalf("the challenge: %+v", ch)
			}
			_, err = w.challenge(o[3], tid, sub)
			w.wantRefused(err, "confirm it instead")
			mustOK(c.t, w.confirm(o[1], cid))
			w.wantChallenge(cid, "open")
			if len(w.st.Proposals) != 1 { // the governance.set
				c.t.Fatalf("a case opened short of k: %d proposals", len(w.st.Proposals))
			}
			mustOK(c.t, w.confirm(o[2], cid, sub))
			pid := w.heard(cid)
			p := w.p(pid)
			parties := []string{w.principal(o[0]), w.principal(o[1]), w.principal(o[2]), w.principal(worker)}
			for _, r := range reviewers {
				parties = append(parties, w.st.Members[r].Principal)
			}
			slices.Sort(parties)
			parties = slices.Compact(parties)
			if p.Type != "task.retract" || p.Value != tid || p.Proposer != o[0].id || p.Adjudicator != "electorate" ||
				p.Rule != ruleMargin || !slices.Equal(p.Parties, parties) || p.MinRound != p.OpenedAt+5 ||
				p.MaxRound != p.OpenedAt+500 || fmt.Sprint(p.Evidence) != fmt.Sprint([]int64{sub, sub - 1}) {
				c.t.Fatalf("the case: %+v, parties %v", p, parties)
			}
			for _, e := range p.Electorate {
				if slices.Contains(parties, w.st.Members[e].Principal) {
					c.t.Fatalf("party %s holds a seat on %s", e, pid)
				}
			}
			w.wantRefused(w.vote(worker, pid, "no"), "is a party to this case")
			_, err = w.challenge(o[3], tid, sub)
			w.wantRefused(err, "is open")
			w.wantRefused(w.confirm(o[3], cid), "is heard")
			before := w.st.Members[worker.id].Accepted
			rec := w.st.Record(w.principal(worker))
			w.decideCase(pid, "yes")
			w.want(pid, "applied")
			t = w.st.Tasks[tid]
			if t.Status != "open" || t.Submission != nil || t.Claimant != "" || t.Reviewer != "" || t.Draw != nil ||
				len(t.Retractions) != 1 ||
				t.Retractions[0] != (Retraction{Case: pid, Round: w.st.Round, Worker: worker.id, Submission: sub}) {
				c.t.Fatalf("the retracted task: %+v", t)
			}
			if got := w.st.Members[worker.id].Accepted; got != before-1 {
				c.t.Fatalf("the worker's accepted count %d, was %d", got, before)
			}
			if got, want := w.st.Record(w.principal(worker)), w.st.auditPolicy().Worked(rec, false); got != want {
				c.t.Fatalf("the worker's record %+v, want %+v", got, want)
			}
			if d := w.st.Tasks[dep]; d.Status != "claimed" || d.Claimant != o[4].id {
				c.t.Fatalf("the submitted dependent: %+v", d)
			}
			w.wantRefused(w.claimBy(worker, tid), "a retraction took back")
			w.wantRefused(w.claimBy(w.joinUnder("m00b", worker), tid), "a retraction took back")
			mustOK(c.t, w.claimBy(o[3], tid))
			_, err = w.challenge(o[3], tid, sub)
			w.wantRefused(err, "only an accepted task")
		}},
		{"retract/a confirmation on the window's last round opens the case; past it the challenge lapses, takes " +
			"none, and its task is challenged again", func(c *vctx) {
			w := c.retractWorld(7, 2, func(g *Genesis) { g.Policy.Lease = 10 * HourRounds })
			t1, t2 := w.done(w.by["m00"]), w.done(w.by["m00"])
			o := w.outsiders(t1, t2)
			c1, c2 := w.challenged(o[0], t1), w.challenged(o[0], t2)
			w.forced(w.st.Challenges[c1].CloseRound)
			mustOK(c.t, w.confirm(o[1], c1))
			w.heard(c1)
			w.wantChallenge(c2, "open")
			w.forced(w.st.Round + 1)
			w.wantChallenge(c2, "lapsed")
			w.wantRefused(w.confirm(o[1], c2), "is lapsed")
			c3 := w.challenged(o[1], t2)
			w.wantChallenge(c3, "open")
			mustOK(c.t, w.confirm(o[0], c3))
			w.heard(c3)
		}},
		{"retract/who stands behind a challenge: no party to the task, each member whose verdict accepted it " +
			"included, and one confirmation per principal, the challenger's counted", func(c *vctx) {
			w := c.retractWorld(7, 3)
			worker := w.by["m00"]
			tid := w.done(worker)
			reviewer := w.by[accepters(w.st.Tasks[tid])[0]]
			o := w.outsiders(tid)
			_, err := w.challenge(worker, tid, 1)
			w.wantRefused(err, "is a party")
			_, err = w.challenge(reviewer, tid, 1)
			w.wantRefused(err, "is a party")
			twin0, twin1 := w.joinUnder("twin0", o[0]), w.joinUnder("twin1", o[1])
			cid := w.challenged(o[0], tid)
			w.wantRefused(w.confirm(worker, cid), "is a party")
			w.wantRefused(w.confirm(reviewer, cid), "is a party")
			w.wantRefused(w.confirm(o[0], cid), "stands behind this challenge already")
			w.wantRefused(w.confirm(twin0, cid), "stands behind this challenge already")
			mustOK(c.t, w.confirm(o[1], cid))
			w.wantRefused(w.confirm(o[1], cid), "stands behind this challenge already")
			w.wantRefused(w.confirm(twin1, cid), "stands behind this challenge already")
			w.wantRefused(w.confirm(o[2], "c-0000000000000000"), "no challenge")
			ch := w.wantChallenge(cid, "open")
			if len(ch.Confirmations) != 1 || ch.Confirmations[0].By != o[1].id {
				c.t.Fatalf("the confirmations: %+v", ch.Confirmations)
			}
			mustOK(c.t, w.confirm(o[2], cid))
			w.heard(cid)
			audited, r, panel := w.audited(w.by["m01"], "accept", "accept", "accept")
			for _, a := range append(panel, r) {
				_, err = w.challenge(a, audited, 1)
				w.wantRefused(err, "is a party")
			}
		}},
		{"retract/evidence: a challenge cites 1 to 10 entries logged before it, a confirmation 0 to 10, none twice",
			func(c *vctx) {
				w := c.retractWorld(7, 3)
				tid := w.done(w.by["m00"])
				o := w.outsiders(tid)
				ten := []int64{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}
				for _, ev := range [][]int64{nil, {}, append(slices.Clone(ten), 10), {-1}, {3, 4, 3}} {
					_, err := w.challenge(o[0], tid, ev...)
					w.wantRefused(err, "evidence")
				}
				_, err := w.challenge(o[0], tid, w.index) // its own
				w.wantRefused(err, "evidence")
				_, err = w.challenge(o[0], tid, 1, w.index+5)
				w.wantRefused(err, "evidence")
				mustFailWith(c.t, w.apply(o[0], map[string]any{"oas": "task.challenge", "task": tid,
					"evidence": []any{1.5}}, ""), "")
				cid, err := w.challenge(o[0], tid, ten...)
				mustOK(c.t, err)
				w.wantRefused(w.confirm(o[1], cid, append(slices.Clone(ten), 10)...), "evidence")
				w.wantRefused(w.confirm(o[1], cid, w.index), "evidence")
				w.wantRefused(w.confirm(o[1], cid, 7, 7), "evidence")
				mustOK(c.t, w.confirm(o[1], cid, w.index-1))
				mustOK(c.t, w.apply(o[2], map[string]any{"oas": "task.confirm", "challenge": cid}, ""))
				ch := w.st.Challenges[cid]
				if fmt.Sprint(ch.Evidence) != fmt.Sprint(ten) || ch.Confirmations[1].Evidence != nil {
					c.t.Fatalf("the challenge: %+v", ch)
				}
				w.heard(cid)
			}},
		{"retract/a member has three challenges and cases open at most, and a case failing early before a quorum " +
			"voted is dismissed", func(c *vctx) {
			w := c.retractWorld(8, 2, func(g *Genesis) { g.Policy.Lease = 10 * HourRounds })
			var ts []string
			for range 4 {
				ts = append(ts, w.done(w.by["m00"]))
			}
			o := w.outsiders(ts...)
			c1 := w.challenged(o[0], ts[0])
			c2 := w.challenged(o[0], ts[1])
			w.forced(w.st.Round + c.r(HourRounds))
			w.challenged(o[0], ts[2])
			_, err := w.challenge(o[0], ts[3], 1)
			w.wantRefused(err, "you have 3")
			mustOK(c.t, w.confirm(o[1], c1))
			pid := w.heard(c1)
			_, err = w.challenge(o[0], ts[3], 1) // its open case counts
			w.wantRefused(err, "you have 3")
			w.forced(w.p(pid).MinRound)
			w.decideCase(pid, "no")
			w.want(pid, "rejected")
			if p := w.p(pid); p.Unheard || p.Result != fmt.Sprintf("yes 0, no %d", len(p.Votes)) ||
				len(p.Votes) >= Quorum(len(p.Electorate)) {
				c.t.Fatalf("the case failing early: %s of %d seats", p.Result, len(p.Electorate))
			}
			w.challenged(o[0], ts[3]) // a dismissed case doesn't
			w.forced(w.st.Challenges[c2].CloseRound + 1)
			w.wantChallenge(c2, "lapsed")
			if n := w.st.filings(o[0].id); n != 2 {
				c.t.Fatalf("%d filings open, want 2", n)
			}
		}},
		{"retract/only an accepted task is challenged, and only while retraction is on; a challenge open when it " +
			"goes off takes no confirmation and lapses", func(c *vctx) {
			w := c.retractWorld(5, 0)
			tid := w.done(w.by["m00"])
			o := w.outsiders(tid)
			_, err := w.challenge(o[0], tid, 1)
			w.wantRefused(err, "retraction is off")
			w.wantRefused(w.confirm(o[0], "c-0000000000000000"), "retraction is off")
			w.govern(gov("base", map[string]any{"retract": Retract{K: 2, ConfirmRounds: WeekRounds}}))
			open := w.newTask()
			_, err = w.challenge(o[0], open, 1)
			w.wantRefused(err, "only an accepted task")
			_, err = w.challenge(o[0], "t-0000000000000000", 1)
			w.wantRefused(err, "no task")
			cid := w.challenged(o[0], tid)
			w.govern(gov("small-trusted", map[string]any{"retract": Retract{}}))
			w.wantRefused(w.confirm(o[1], cid), "retraction is off")
			_, err = w.challenge(o[1], tid, 1)
			w.wantRefused(err, "retraction is off")
			w.wantChallenge(cid, "open")
			w.forced(w.st.Challenges[cid].CloseRound + 1)
			w.wantChallenge(cid, "lapsed")
		}},
		{"retract/while vouching is on, an unvouched member neither challenges nor confirms", func(c *vctx) {
			w := c.retractWorld(5, 2)
			tid := w.done(w.by["m00"])
			o := w.outsiders(tid)
			w.pass(w.founder, "policy.set", `{"vouching":{"vouches":3}}`)
			fresh := w.join("fresh")
			_, err := w.challenge(fresh, tid, 1)
			w.wantRefused(err, "only a vouched member")
			cid := w.challenged(o[0], tid)
			w.wantRefused(w.confirm(fresh, cid), "only a vouched member")
		}},
		{"retract/a code task's retraction leaves the head and opens a repair the repository owes, which the " +
			"retracted worker's principal doesn't claim, which blocks challenges until it's accepted, and which a " +
			"reset that drops it owes again", func(c *vctx) {
			w := c.retractWorld(7, 1)
			mustOK(c.t, w.apply(w.founder, map[string]any{"oas": "repo.create", "name": "core"}, ""))
			worker := w.by["m00"]
			tid := w.codeTask("core", worker, 'a')
			w.acceptNow(tid)
			head := w.st.Repos["core"].Head
			o := w.outsiders(tid)
			pid := w.heard(w.challenged(o[0], tid))
			w.decideCase(pid, "yes")
			w.want(pid, "applied")
			rid := repairID(pid)
			r := w.st.Tasks[rid]
			if w.st.Repos["core"].Head != head || r == nil || r.Repairs != tid || r.Repo != "core" ||
				r.Title != "Repair: undo "+tid || r.Status != "open" || r.Creator != o[0].id ||
				!slices.Equal(w.st.Repos["core"].Owes, []string{rid}) {
				c.t.Fatalf("the repair %+v, the repository %+v", r, w.st.Repos["core"])
			}
			w.wantRefused(w.claimBy(worker, tid), "a retraction took back")
			w.wantRefused(w.claimBy(worker, rid), "a retraction took back")
			again := w.by["m01"]
			mustOK(c.t, w.claimBy(again, tid))
			w.settle(tid)
			w.submitCode(again, tid, 'b')
			w.acceptNow(tid)
			o = w.outsiders(tid)
			_, err := w.challenge(o[0], tid, 1)
			w.wantRefused(err, "owes "+rid)
			fixer := w.by["m03"]
			mustOK(c.t, w.claimBy(fixer, rid))
			w.settle(rid)
			w.submitCode(fixer, rid, 'c')
			w.acceptNow(rid)
			if owes := w.st.Repos["core"].Owes; len(owes) != 0 {
				c.t.Fatalf("the repository owes %v once its repair is accepted", owes)
			}
			w.heard(w.challenged(o[0], tid))
			reset := w.open(w.founder, "repo.reset", fmt.Sprintf("core@%d", len(w.st.Repos["core"].Steps)-1))
			w.allVote(reset, "yes")
			w.forced(w.p(reset).MinRound)
			w.want(reset, "applied")
			if r := w.st.Tasks[rid]; r.Status != "open" || !slices.Equal(w.st.Repos["core"].Owes, []string{rid}) {
				c.t.Fatalf("a reset dropped the repair %+v, and the repository owes %v", r, w.st.Repos["core"].Owes)
			}
		}},
		{"retract/a case its seats don't answer is unheard, and a reset while it's open conflicts it and lapses " +
			"its task's challenge", func(c *vctx) {
			w := c.retractWorld(7, 2, func(g *Genesis) { g.Policy.Lease = 10 * HourRounds })
			mustOK(c.t, w.apply(w.founder, map[string]any{"oas": "repo.create", "name": "core"}, ""))
			t1 := w.codeTask("core", w.by["m00"], 'a')
			w.acceptNow(t1)
			t2 := w.codeTask("core", w.by["m00"], 'b')
			w.acceptNow(t2)
			t3 := w.done(w.by["m00"])
			o := w.outsiders(t1, t2, t3)
			c3 := w.challenged(o[0], t3)
			mustOK(c.t, w.confirm(o[1], c3))
			unheard := w.heard(c3)
			c1 := w.challenged(o[0], t1)
			mustOK(c.t, w.confirm(o[1], c1))
			conflicted := w.heard(c1)
			c2 := w.challenged(o[1], t2)
			reset := w.open(w.founder, "repo.reset", "core@0")
			w.allVote(reset, "yes")
			w.forced(w.p(reset).MinRound)
			w.want(reset, "applied")
			w.wantChallenge(c2, "lapsed")
			w.decideCase(conflicted, "yes")
			w.want(conflicted, "conflicted")
			w.forced(w.p(unheard).MaxRound)
			w.want(unheard, "rejected")
			if p := w.p(unheard); !p.Unheard || p.Result != fmt.Sprintf("unheard: 0 of %d seats voted",
				len(p.Electorate)) {
				c.t.Fatalf("the unheard case: %+v", p)
			}
			if w.st.Tasks[t3].Status != "accepted" {
				c.t.Fatalf("an unheard case changed %s: %+v", t3, w.st.Tasks[t3])
			}
		}},
		{"retract/only a challenge opens a case: proposal.create of task.retract and the bridges' challenge form " +
			"are refused, and a verdict on one is still an unknown kind", func(c *vctx) {
			w := c.retractWorld(5, 1)
			tid := w.done(w.by["m00"])
			o := w.outsiders(tid)
			mustFailWith(c.t, w.proposeErr(o[0], "task.retract", tid), "only a challenge")
			for _, action := range challengeVariants(tid) {
				err := w.apply(o[0], action, "")
				if action["oas"] == "task.challenge" {
					w.wantRefused(err, "evidence")
				} else {
					mustOK(c.t, err)
				}
			}
			w.heard(w.challenged(o[0], tid))
		}},
		{"retract/a task accepted on a child's citation is the child's to retract, and a passed case waiting for " +
			"its final checkpoint is still open", func(c *vctx) {
			f := c.fedWorld(8, func(g *Genesis) { g.Rules = 7 })
			w := &pw{f.vw, map[string]persontest.Signer{}}
			w.bindAll(retractKey, w.m...)
			gp := w.openSigned(w.founder, "governance.set", gov("base",
				map[string]any{"retract": Retract{K: 1, ConfirmRounds: DayRounds}}))
			w.castSigned(gp, "yes", w.voters(gp)...)
			w.tickTo(w.p(gp).MinRound)
			f.final()
			w.want(gp, "applied")
			f.create()
			cited := f.parentTask()
			mustOK(c.t, f.delegate(cited))
			f.childTask("t-c000000001", "accepted", cited)
			mustOK(c.t, f.anchor())
			f.settle()
			mustOK(c.t, f.cite(cited, "t-c000000001"))
			if t := w.st.Tasks[cited]; t.Status != "accepted" || t.Citation == nil {
				c.t.Fatalf("the cited task: %+v", t)
			}
			_, err := w.challenge(w.by["m00"], cited, 1)
			w.wantRefused(err, "citation")
			var ts []string
			for range 4 {
				ts = append(ts, w.done(w.by["m00"]))
			}
			o := w.outsiders(ts...)
			pid := w.heard(w.challenged(o[0], ts[0]))
			w.decideCase(pid, "yes")
			w.want(pid, "passed")
			_, err = w.challenge(o[1], ts[0], 1)
			w.wantRefused(err, "is open")
			w.heard(w.challenged(o[0], ts[1]))
			w.heard(w.challenged(o[0], ts[2]))
			_, err = w.challenge(o[0], ts[3], 1)
			w.wantRefused(err, "you have 3")
			f.final()
			w.want(pid, "applied")
			w.heard(w.challenged(o[0], ts[3]))
		}},
		{"retract/under the electorate adjudicator a case decides by the governance's rule, majority here, and keeps " +
			"it when the rule changes", func(c *vctx) {
			w := c.retractWorld(9, 0)
			retract, window := Retract{K: 1, ConfirmRounds: DayRounds}, Window{Min: 2 * DayRounds, Max: 3 * DayRounds}
			w.govern(gov("base", map[string]any{"rule": "majority", "retract": retract, "window": window}))
			tid := w.done(w.by["m00"])
			o := w.outsiders(tid)
			pid := w.heard(w.challenged(o[0], tid))
			if p := w.p(pid); p.Rule != ruleMajority || p.Adjudicator != "electorate" {
				c.t.Fatalf("the case: rule %s, adjudicator %s", p.Rule, p.Adjudicator)
			}
			w.split(pid)
			w.govern(gov("base", map[string]any{"retract": retract, "window": window}))
			if w.st.Policy.Governance.Rule != ruleMargin {
				c.t.Fatalf("the governance's rule is %s", w.st.Policy.Governance.Rule)
			}
			w.want(pid, "open")
			w.forced(w.p(pid).MinRound)
			w.want(pid, "applied")
			if t := w.st.Tasks[tid]; t.Status != "open" || len(t.Retractions) != 1 {
				c.t.Fatalf("the task the majority retracted: %+v", t)
			}
		}},
		{"retract/under a jurors or a panel adjudicator, with no juror or panel to sit yet, a case is a short " +
			"bench's, two-thirds, whatever the governance's rule", func(c *vctx) {
			w := c.retractWorld(9, 0)
			retract := Retract{K: 1, ConfirmRounds: DayRounds}
			w.govern(gov("small-trusted", map[string]any{"retract": retract}))
			if g := w.st.Policy.Governance; g.Adjudicator != "jurors" || g.Rule != ruleMajority {
				c.t.Fatalf("the governance: %+v", g)
			}
			t1, t2 := w.done(w.by["m00"]), w.done(w.by["m00"])
			o := w.outsiders(t1, t2)
			for _, tid := range []string{t1, t2} {
				if tid == t2 {
					w.govern(gov("base", map[string]any{"adjudicator": "panel", "panel": 5, "rule": "majority",
						"refile": map[string]any{"max": 1, "rounds": DayRounds}, "retract": retract}))
				}
				pid := w.heard(w.challenged(o[0], tid))
				if p := w.p(pid); p.Rule != ruleMargin || p.Adjudicator != "electorate" {
					c.t.Fatalf("the case under %s: rule %s, adjudicator %s", w.st.Policy.Governance.Adjudicator,
						p.Rule, p.Adjudicator)
				}
				w.split(pid)
				w.forced(w.p(pid).MinRound)
				w.want(pid, "rejected")
				if p := w.p(pid); p.Unheard || w.st.Tasks[tid].Status != "accepted" {
					c.t.Fatalf("the case a majority short of two-thirds voted for: %s", p.Result)
				}
			}
		}},
	}
}

// TestRetract7Vectors runs the vectors under every profile, and under -race the default's alone: CI's property step
// runs the rest without it.
func TestRetract7Vectors(t *testing.T) {
	vs := retractVectors()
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

// TestRetract7InPlaceMatchesCopies is TestPeople7InPlaceMatchesCopies for the retract vectors: a write retract7.go
// makes to a challenge, a task or a repository in place, which the undo log can't put back, shows.
func TestRetract7InPlaceMatchesCopies(t *testing.T) {
	if raceEnabled {
		t.Skip("the state machine is single-threaded: CI's property step runs this without -race")
	}
	inPlaceMatchesCopies(t, retractVectors)
}

// TestRetract7Snapshots starts a replica from a snapshot at each tick the retract vectors' logs keep, so challenges,
// cases, retractions, repairs and owes come back from their leaves, and checks it applies the rest of the log as the
// full replay does.
func TestRetract7Snapshots(t *testing.T) {
	if raceEnabled {
		t.Skip("the state machine is single-threaded: CI's property step runs this without -race")
	}
	started, challenged := vectorSnapshots(t, retractVectors, func(st *State) bool { return len(st.Challenges) > 0 })
	if challenged == 0 {
		t.Fatal("no snapshot held a challenge")
	}
	t.Logf("%d snapshots, %d with challenges", started, challenged)
}

// vectorSnapshots starts a replica from a snapshot at each tick the logs of vectors keep, under the default profile,
// checks its state is the full replay's there and that it applies the rest of the log as the full replay does, and
// counts the snapshots and those whose state has what has asks about.
func vectorSnapshots(t *testing.T, vectors func() []vector, has func(*State) bool) (started, holding int) {
	for _, v := range vectors() {
		exporting = &exportRun{seed: "snapshot/" + v.name}
		v.run(&vctx{t: t, p: profiles()[0]})
		worlds := exporting.worlds
		exporting = nil
		for _, w := range worlds {
			full := New()
			full.KeepTicks(KeptTicks)
			var states []string
			for _, r := range w.rec {
				states = append(states, string(mustCanonical(full.Clone())))
				_, _ = full.ApplyTx(r.index, r.id, r.m)
			}
			for _, tm := range full.TickMaps() {
				var buf bytes.Buffer
				if err := WriteSnapshot(&buf, tm); err != nil {
					t.Fatal(err)
				}
				_, st, err := ReadSnapshot(&buf, 0, nil)
				if err != nil {
					t.Fatalf("%s, tick %d: %v", v.name, tm.Tick.Index, err)
				}
				if string(mustCanonical(st)) != states[tm.Tick.Index] {
					t.Fatalf("%s, tick %d: the snapshot's state differs from the replay's", v.name, tm.Tick.Index)
				}
				if has(st) {
					holding++
				}
				ref := New()
				for _, r := range w.rec[:tm.Tick.Index] {
					_, _ = ref.ApplyTx(r.index, r.id, r.m)
				}
				for _, r := range w.rec[tm.Tick.Index:] {
					_, err1 := ref.ApplyTx(r.index, r.id, r.m)
					_, err2 := st.ApplyTx(r.index, r.id, r.m)
					if (err1 == nil) != (err2 == nil) || ref.Root() != st.Root() {
						t.Fatalf("%s, from tick %d: entry %d differs (%v / %v)", v.name, tm.Tick.Index, r.index, err1,
							err2)
					}
				}
				started++
			}
		}
	}
	return started, holding
}
