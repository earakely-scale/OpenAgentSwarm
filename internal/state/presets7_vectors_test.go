package state

import (
	"slices"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/person/persontest"
)

// Rules 7's presets end to end: the vectors here move a swarm onto each preset by governance.set, small-trusted,
// open-public, research and the base with knobs set otherwise, then decide a removal, retract work through a challenge
// and run an audit under it; and move a rules-6 swarm onto rules 7 and open-public as rules7.md's upgrade lays out,
// pinning what becomes of the proposals, cases, windows, claims, bindings and audit policy it had before.
// vectors45_test.go writes their logs to conformance/state7/presets/.

// challengers are tids' outsiders whose principals hold no juror seat: those who may challenge them.
func (w *pw) challengers(tids ...string) []*actor {
	return slices.DeleteFunc(w.outsiders(tids...), func(a *actor) bool { return w.st.juror(w.principal(a)) })
}

// retracted fails unless tid was taken back by one retraction and is open again.
func (w *pw) retracted(tid string) {
	w.t.Helper()
	if t := w.st.Tasks[tid]; t.Status != "open" || len(t.Retractions) != 1 {
		w.t.Fatalf("the retracted task: %+v", t)
	}
}

// sits fails unless case pid sits from window.min to window.max rounds after it opened, with hold hold.
func (w *pw) sits(pid string, win Window, hold int) {
	w.t.Helper()
	if p := w.p(pid); p.MinRound != p.OpenedAt+win.Min || p.MaxRound != p.OpenedAt+win.Max || p.Hold != hold {
		w.t.Fatalf("case %s opened at %d sits from %d to %d with hold %d; want %+v and hold %d", pid, p.OpenedAt,
			p.MinRound, p.MaxRound, p.Hold, win, hold)
	}
}

// panelDrawn ticks once to fix case pid's panel's first draw, then at its round, and fails unless each seat was drawn
// as the rules draw it; it returns the members drawn.
func (w *pw) panelDrawn(pid string) []string {
	w.t.Helper()
	d := w.schedule(pid)
	seats := make([]int, w.panelOf(pid).Seats)
	for i := range seats {
		seats[i] = i + 1
	}
	want, _ := w.expectDraw(pid, d, seats...)
	mustOK(w.t, w.tickSig(d))
	w.wantPanel(pid, want, nil)
	return want
}

// auditPassed has tid's accept, whose audit waits for its schedule, drawn at permille, and its auditor answer pass;
// it fails unless the audit was due window rounds after its draw and its auditor's record counts the answer.
func (w *pw) auditPassed(tid string, permille, window uint64) {
	w.t.Helper()
	a := w.scheduleBelow(tid, permille)
	w.tickTo(a.Round)
	got := w.st.Tasks[tid].Audit
	if !got.open() || got.CloseRound != a.Round+window {
		w.t.Fatalf("%s's audit drawn at %d: %+v, want it open %d rounds", tid, a.Round, got, window)
	}
	x := got.Auditor
	before := w.record(x).Audits
	mustOK(w.t, w.apply(w.by[x], auditAct(tid, "pass", w.st.Tasks[tid].Submission.Entry), ""))
	if got := w.st.Tasks[tid].Audit; got.Result != "pass" || w.record(x).Audits != before+1 {
		w.t.Fatalf("the passed audit: %+v, the auditor's audits %d", got, w.record(x).Audits)
	}
}

func upgradeKey(name string) persontest.Signer { return personKey("u7 " + name) }

func presetsVectors() []vector {
	return []vector{
		{"presets/small-trusted end to end: three jurors decide a removal by majority, the first juror's yes " +
			"holding its subject until the case closes; one member's challenge reaches the bench at once, which " +
			"retracts the work by majority; and with auditors off no accept is audited", func(c *vctx) {
			w := c.knobWorld(8, designReview)
			w.govern(gov("small-trusted", nil))
			w.wantGovernance(&govSmallTrusted, nil)
			w.seatAll("m02", "m03", "m04")
			w.posted()
			pid := w.removal(w.founder, "m07")
			w.wantCase(pid, adjJurors, ruleMajority, false)
			w.seats(pid, 3)
			w.sits(pid, govSmallTrusted.Window, 1)
			mustOK(c.t, w.vote(w.by["m02"], pid, "yes"))
			w.heldBy("m07", pid, w.st.Round)
			mustOK(c.t, w.vote(w.by["m03"], pid, "no"))
			mustOK(c.t, w.vote(w.by["m04"], pid, "yes"))
			w.forced(w.p(pid).MinRound)
			w.want(pid, "applied")
			w.noHolds()

			tid := w.done(w.by["m05"])
			if a := w.st.Tasks[tid].Audit; a != nil {
				c.t.Fatalf("an accept audited with auditors off: %+v", a)
			}
			rid := w.heard(w.challenged(w.challengers(tid)[0], tid))
			w.wantCase(rid, adjJurors, ruleMajority, false)
			w.seats(rid, 3)
			w.sits(rid, govSmallTrusted.Window, 0)
			w.splitAs(rid, 2, 1)
			w.forced(w.p(rid).MinRound)
			w.want(rid, "applied")
			w.retracted(tid)
		}},
		{"presets/open-public end to end: five jurors decide a removal by majority, two jurors' yes holding its " +
			"subject; a challenge reaches the bench once a second principal stands behind it, and the bench retracts " +
			"the work by majority; and an auditor drawn at 100 per mille audits an accept, due 72 hours on",
			func(c *vctx) {
				w := c.knobWorld(10, designReview)
				w.govern(gov("open-public", nil))
				w.wantGovernance(&govOpenPublic, nil)
				w.seatAll("m02", "m03", "m04", "m05", "m06")
				w.posted()
				pid := w.removal(w.founder, "m09")
				w.wantCase(pid, adjJurors, ruleMajority, false)
				w.seats(pid, 5)
				w.sits(pid, govOpenPublic.Window, 2)
				mustOK(c.t, w.vote(w.by["m02"], pid, "yes"))
				w.noHolds()
				mustOK(c.t, w.vote(w.by["m03"], pid, "yes"))
				w.heldBy("m09", pid, w.st.Round)
				w.cast(pid, "no", w.by["m04"], w.by["m05"])
				mustOK(c.t, w.vote(w.by["m06"], pid, "yes"))
				w.forced(w.p(pid).MinRound)
				w.want(pid, "applied")
				w.noHolds()

				tid := w.done(w.by["m07"])
				o := w.challengers(tid)
				cid := w.challenged(o[0], tid)
				w.wantChallenge(cid, "open")
				mustOK(c.t, w.confirm(o[1], cid))
				rid := w.heard(cid)
				w.wantCase(rid, adjJurors, ruleMajority, false)
				w.seats(rid, 5)
				w.splitAs(rid, 3, 2)
				w.forced(w.p(rid).MinRound)
				w.want(rid, "applied")
				w.retracted(tid)

				w.appoint("m00", "m01")
				audited, _ := w.acceptLogged(w.by["m08"])
				w.auditPassed(audited, govOpenPublic.Auditors.Permille, govOpenPublic.Auditors.WindowRounds)
			}},
		{"presets/research end to end: three jurors and a panel of seven drawn from the members decide a removal by " +
			"two-thirds of the ten, two jurors' yes holding its subject; a challenge reaches them once three " +
			"principals stand behind it, and they retract the work; and an auditor drawn at 200 per mille audits an " +
			"accept, due 24 hours on", func(c *vctx) {
			w := c.knobWorld(15, designReview)
			w.govern(gov("research", nil))
			w.wantGovernance(&govResearch, nil)
			w.seatAll("m02", "m03", "m04")
			w.posted()
			pid := w.removal(w.founder, "m14")
			w.wantCase(pid, adjPanelJurors, ruleMargin, false)
			w.sits(pid, govResearch.Window, 2)
			if p := w.panelOf(pid); p.Seats != 7 || len(p.Candidates) != 11 {
				c.t.Fatalf("the panel as the case opens: %+v", p)
			}
			drawn := w.panelDrawn(pid)
			if full, _ := w.st.caseN(w.p(pid)); full != 10 {
				c.t.Fatalf("N %d, want the bench's 3 and the panel's 7", full)
			}
			mustOK(c.t, w.vote(w.by["m02"], pid, "yes"))
			w.noHolds()
			mustOK(c.t, w.vote(w.by["m03"], pid, "yes"))
			w.heldBy("m14", pid, w.st.Round)
			mustOK(c.t, w.vote(w.by["m04"], pid, "no"))
			w.cast(pid, "yes", w.actors(drawn[:5]...)...)
			w.cast(pid, "no", w.actors(drawn[5:]...)...) // yes 7 of 10, twice the no and more
			w.forced(max(w.p(pid).MinRound, w.st.Round+1))
			w.want(pid, "applied")
			w.noHolds()

			w.posted()
			tid := w.done(w.by["m05"])
			o := w.challengers(tid)
			cid := w.challenged(o[0], tid)
			mustOK(c.t, w.confirm(o[1], cid))
			w.wantChallenge(cid, "open")
			w.posted() // the panel's candidates, not dormant
			mustOK(c.t, w.confirm(o[2], cid))
			rid := w.heard(cid)
			w.wantCase(rid, adjPanelJurors, ruleMargin, false)
			drawn = w.panelDrawn(rid)
			w.cast(rid, "yes", w.actors(append([]string{"m02", "m03", "m04"}, drawn...)...)...)
			w.forced(max(w.p(rid).MinRound, w.st.Round+1))
			w.want(rid, "applied")
			w.retracted(tid)

			w.appoint("m00", "m01")
			audited, _ := w.acceptLogged(w.by["m06"])
			w.auditPassed(audited, govResearch.Auditors.Permille, govResearch.Auditors.WindowRounds)
		}},
		{"presets/the base with knobs set otherwise end to end: members decide a removal by majority, four yes to " +
			"three, which two-thirds would fail; an auditor drawn at 1000 per mille fails an accept, opening a " +
			"challenge it stands behind as the first of retract.k 2; and a second principal's confirmation takes it " +
			"to the members, who retract the work by majority", func(c *vctx) {
			w := c.knobWorld(8, designReview)
			retract, auditors := Retract{K: 2, ConfirmRounds: HourRounds}, Auditors{Permille: maxPermille,
				WindowRounds: HourRounds}
			w.govern(gov("base", map[string]any{"rule": ruleMajority, "recusal": true, "retract": retract,
				"refile": Refile{Max: 1, Rounds: DayRounds}, "auditors": auditors}))
			w.wantGovernance(&Governance{Preset: presetBase, Overrides: []string{"rule", "recusal", "retract", "refile",
				"auditors"}, Adjudicator: adjElectorate, Rule: ruleMajority, Window: w.win("member.remove"),
				Recusal: true, Retract: retract, Refile: &Refile{Max: 1, Rounds: DayRounds}, Auditors: auditors}, nil)
			w.posted()
			pid := w.removal(w.founder, "m07")
			w.wantCase(pid, adjElectorate, ruleMajority, false)
			w.seats(pid, 7)
			w.sits(pid, w.win("member.remove"), 0)
			w.splitAs(pid, 4, 3)
			w.forced(w.p(pid).MinRound)
			w.want(pid, "applied")

			w.appoint("m05", "m06")
			tid, _ := w.acceptLogged(w.by["m00"])
			a := w.drawn(tid)
			x := w.by[a.Auditor]
			sub := w.st.Tasks[tid].Submission.Entry
			mustOK(c.t, w.apply(x, auditAct(tid, "fail", sub), ""))
			cid := ShortID("c-", x.last)
			if ch := w.wantChallenge(cid, "open"); ch.By != x.id || ch.CloseRound != w.st.Round+HourRounds {
				c.t.Fatalf("the auditor's challenge: %+v", ch)
			}
			var by *actor
			for _, o := range w.challengers(tid) {
				if w.principal(o) != w.principal(x) {
					by = o
					break
				}
			}
			mustOK(c.t, w.confirm(by, cid, sub))
			rid := w.heard(cid)
			w.wantCase(rid, adjElectorate, ruleMajority, false)
			seats := len(w.p(rid).Electorate)
			w.splitAs(rid, seats/2+1, (seats-1)/2)
			w.forced(w.p(rid).MinRound)
			w.want(rid, "applied")
			w.retracted(tid)
		}},
		{"presets/a rules-6 swarm upgraded to rules 7 and open-public: at rules 7's activation it is on the base, " +
			"policy.audit and the case windows kept; a removal and a reset open then close by the rules they opened " +
			"under, the reset applied as a fair one, and a claim stands; a binding logged before is read once logged " +
			"again; a removal filed on the base keeps the base's seats and window when open-public and five " +
			"juror.seats apply together; and the next removal sits on the bench, holding its subject, whose claim " +
			"from rules 6 is released", func(c *vctx) {
			k := upgradeKey
			w := &pw{c.world("all", 9, func(g *Genesis) { g.Rules = 6; g.Policy.Lease = WeekRounds }),
				map[string]persontest.Signer{}}
			// The windows set under rules 6 outlast the upgrade: the reset closes once rules 7 has activated, the
			// removal once a governance.set opened at the activation has applied too.
			removeWin, resetWin := Window{Min: 3 * DayRounds, Max: 4 * DayRounds}, Window{Min: 2 * DayRounds,
				Max: 3 * DayRounds}
			w.pass(w.founder, "policy.set", jsonOf(map[string]any{"audit": map[string]any{"rate_permille": 300},
				"windows": map[string]Window{"member.remove": removeWin, "repo.reset": resetWin}}))
			audit := w.st.Policy.Audit
			mustOK(c.t, w.apply(w.founder, map[string]any{"oas": "repo.create", "name": "core"}, ""))
			t1, t2 := w.step(w.by["m00"], 'a'), w.step(w.by["m01"], 'b')
			claimed := w.newTask()
			mustOK(c.t, w.claimBy(w.by["m08"], claimed))
			w.settle(claimed)
			w.root(k("root")) // rules 6 logs it and reads nothing
			removal := w.open(w.by["m02"], "member.remove", "m07")
			reset := w.reset(w.founder, 0)
			w.allVote(removal, "yes")
			w.allVote(reset, "yes")
			if p := w.p(removal); p.Adjudicator != "" || !slices.Contains(p.Electorate, "m02") {
				c.t.Fatalf("the removal opened under rules 6: %+v", p)
			}
			up := w.open(w.founder, "rules.set", "7")
			w.allVote(up, "yes")
			w.tickTo(w.p(up).MinRound)
			w.want(up, "applied")
			for _, a := range append([]*actor{w.founder}, w.m...) {
				if w.st.RulesIn() < 7 { // more than half the voter principals' support activates it
					mustOK(c.t, w.support(a, 7))
				}
			}
			if w.st.RulesIn() != 7 || w.st.Policy.Governance != nil || jsonOf(w.st.Policy.Audit) != jsonOf(audit) ||
				w.win("member.remove") != removeWin || w.win("repo.reset") != resetWin || len(w.st.People) != 0 {
				c.t.Fatalf("at rules 7's activation: rules %d, policy %s, people %v", w.st.RulesIn(),
					jsonOf(w.st.Policy), w.st.People)
			}
			w.want(removal, "open")
			w.want(reset, "open")
			if t := w.st.Tasks[claimed]; t.Status != "claimed" || t.Claimant != "m08" {
				c.t.Fatalf("the claim from rules 6: %+v", t)
			}

			base := w.removal(w.by["m03"], "m06")
			w.wantCase(base, adjElectorate, ruleMargin, false)
			w.sits(base, removeWin, 0)
			w.allVote(base, "yes")
			seated := slices.Clone(w.p(base).Electorate)

			w.root(k("root"))
			for _, id := range []string{"m00", "m01"} {
				mustOK(c.t, w.admit(w.by[id], k(id), w.founder, k("root")))
			}
			w.wantRefused(w.proposeSigned(w.founder, "juror.seat", seatValue("m08", "")),
				"holds a claim or a submission waiting for review")
			pids := []string{w.openSigned(w.founder, "governance.set", gov("open-public", map[string]any{
				"protected": map[string][]string{"core": {"scripts/**"}}}))}
			for _, id := range []string{"m00", "m02", "m03", "m04", "m05"} {
				pids = append(pids, w.openSigned(w.founder, "juror.seat", seatValue(id, "")))
			}
			for _, pid := range pids {
				w.castSigned(pid, "yes", w.voters(pid)...)
			}
			w.tickTo(max(w.p(pids[len(pids)-1]).MinRound, w.p(reset).MinRound))
			for _, pid := range append(pids, reset) {
				w.want(pid, "applied")
			}
			w.wantGovernance(govOpenPublic.with(nil, func(g *Governance) {
				g.Protected = map[string][]string{"core": {"scripts/**"}}
			}), nil)
			if len(w.st.Jurors) != 5 {
				c.t.Fatalf("the bench: %v", w.st.Jurors)
			}
			if r := w.st.Repos["core"]; len(r.Resets) != 1 || !slices.Equal(r.Resets[0].Returned, []string{t2}) {
				c.t.Fatalf("core after the reset: %+v", r)
			}
			w.retracted(t1)
			if t := w.st.Tasks[t2]; t.Claimant != "m01" || !t.Rebase || t.Replay == nil {
				c.t.Fatalf("the reset's later step: %+v", t)
			}
			w.want(removal, "open")
			if p := w.p(base); p.Status != "open" || p.Adjudicator != adjElectorate || p.Rule != ruleMargin ||
				p.Hold != 0 || !slices.Equal(p.Electorate, seated) {
				c.t.Fatalf("the base's case after open-public: %+v", p)
			}
			w.sits(base, removeWin, 0)
			w.tickTo(w.p(removal).MinRound)
			w.want(removal, "applied")
			w.tickTo(w.p(base).MinRound)
			w.want(base, "applied")

			w.posted()
			bench := w.removal(w.founder, "m08")
			w.wantCase(bench, adjJurors, ruleMajority, false)
			w.seats(bench, 5)
			w.sits(bench, govOpenPublic.Window, 2)
			w.cast(bench, "yes", w.by["m00"], w.by["m02"])
			w.heldBy("m08", bench, w.st.Round)
			if t := w.st.Tasks[claimed]; t.Status == "claimed" {
				c.t.Fatalf("the held member's claim: %+v", t)
			}
			mustOK(c.t, w.vote(w.by["m03"], bench, "yes"))
			w.forced(w.p(bench).MinRound)
			w.want(bench, "applied")
			w.noHolds()
		}},
	}
}

// TestPresets7Vectors runs the vectors under every profile, and under -race the default's alone: CI's property step
// runs the rest without it.
func TestPresets7Vectors(t *testing.T) {
	vs := presetsVectors()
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

// TestPresets7InPlaceMatchesCopies is TestPeople7InPlaceMatchesCopies for the preset vectors: a write any rules-7 piece
// makes in place under a preset, or across the upgrade, which the undo log can't put back, shows.
func TestPresets7InPlaceMatchesCopies(t *testing.T) {
	if raceEnabled {
		t.Skip("the state machine is single-threaded: CI's property step runs this without -race")
	}
	inPlaceMatchesCopies(t, presetsVectors)
}
