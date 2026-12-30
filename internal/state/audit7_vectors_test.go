package state

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"math/big"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// Rules 7's auditors (auditors7.go): the vectors here take the audit permission under rules 6 and 7, an auditor's
// principal's claims and submissions refused, a grant or a role.update that would make a principal with work in flight
// an auditor's refused, and conflicted as it applies, at a checkpoint.final too, and as a grant becomes final, a role
// its holder gives up at once, a revoke objected to, the accepts drawn for and not, a review's accept with no draw, an audit
// dropped at its draw with no candidate left, the tick that fixes a draw's round and no tick past it, the coin at
// permille and one above, the candidates (one agent a principal, no party, no one held, no juror), task.audit's
// answers and refusals, the last round to answer and the lapse at close_round, a fail's challenge under retract.k 2 and
// 1 and a fail that stands alone, lapses that cost nothing, an accept taken back by a retraction and a fair reset, a
// revoked auditor still answering, and random audits while members work. vectors45_test.go writes their logs to
// conformance/state7/audit/.

// auditorRole is a role.create value whose holders audit.
const auditorRole = `{"name":"auditor","description":"audits accepted work","permissions":["audit"]}`

// longReview is designReview with a delay of two days, longer than a governance.set, a juror.seat or a role.grant
// takes, so one passes between a submission and its draw, or an accept and its audit's.
func longReview(g *Genesis) {
	g.Policy.Review = &ReviewPolicy{Delay: 2 * DayRounds, Window: DefaultReviewWindow}
}

// longLease is a claim's lease of two days, which outlasts a role.grant's window.
func longLease(g *Genesis) { g.Policy.Lease = 2 * DayRounds }

// auditWorld is jurorWorld(n) on designReview and each genesis edit, under preset with auditors at permille 1000 and a
// day's window_rounds and extra's knobs over them, everyone having posted since.
func (c *vctx) auditWorld(n int, preset string, extra map[string]any, mutate ...func(*Genesis)) *pw {
	c.t.Helper()
	w := c.jurorWorld(n, append([]func(*Genesis){designReview}, mutate...)...)
	set := map[string]any{"auditors": Auditors{Permille: 1000, WindowRounds: DayRounds}}
	maps.Copy(set, extra)
	w.govern(gov(preset, set))
	w.posted()
	return w
}

// grantOf is a role.grant or role.revoke value.
func grantOf(role, member string) string { return jsonOf(RoleGrant{Role: role, Member: member}) }

// appoint creates the role auditor unless it exists and grants it to each member named, the grants open together and
// each final; everyone posts after.
func (w *pw) appoint(ids ...string) {
	w.t.Helper()
	if w.st.Roles["auditor"] == nil {
		w.pass(w.founder, "role.create", auditorRole)
	}
	var grants []string
	for _, id := range ids {
		grants = append(grants, w.open(w.founder, "role.grant", grantOf("auditor", id)))
	}
	w.tickTo(w.p(grants[len(grants)-1]).MaxRound)
	for _, g := range grants {
		w.want(g, "applied")
	}
	w.posted()
}

// busySays is why a principal with work in flight on tid isn't made an auditor's.
func busySays(tid string) string {
	return fmt.Sprintf("holds a claim or a submission waiting for review (%s), and an auditor's principal holds none", tid)
}

// auditorSays is the refusal of kind from an agent of the principal whose agent through holds the role auditor.
func auditorSays(through, kind string) string {
	return fmt.Sprintf("holds role auditor, which audits, through %s, so its agents send no %s", through, kind)
}

// acceptLogged has the founder create a task, worker claim and submit it and its drawn reviewer accept it, the clock
// moving one tick at a time as the host moves it, and returns the task and the log index of the entry that accepted
// it: its audit's entry.
func (w *pw) acceptLogged(worker *actor) (string, int64) {
	w.t.Helper()
	w.posted() // the reviewers drawn, not dormant
	tid := w.newTask()
	mustOK(w.t, w.claimBy(worker, tid))
	w.settle(tid)
	mustOK(w.t, w.submitBy(worker, tid))
	mustOK(w.t, w.review(w.reviewer(tid), tid, "accept"))
	w.settleOneByOne(tid)
	if t := w.st.Tasks[tid]; t.Status != "accepted" {
		w.t.Fatalf("%s settled %s", tid, t.Status)
	}
	return tid, w.index - 1
}

// acceptTogether has the founder create a task for each worker, each worker claim and submit its own and the drawn
// reviewers accept them, side by side, the clock moving one tick at a time, and returns the tasks, all accepted.
func (w *pw) acceptTogether(workers ...*actor) []string {
	w.t.Helper()
	w.posted()
	tids := make([]string, len(workers))
	for i, worker := range workers {
		tids[i] = w.newTask()
		mustOK(w.t, w.claimBy(worker, tids[i]))
	}
	for _, tid := range tids {
		w.settle(tid)
	}
	for i, tid := range tids {
		mustOK(w.t, w.submitBy(workers[i], tid))
	}
	for _, tid := range tids {
		mustOK(w.t, w.review(w.reviewer(tid), tid, "accept"))
	}
	for _, tid := range tids {
		w.settleOneByOne(tid)
		if t := w.st.Tasks[tid]; t.Status != "accepted" {
			w.t.Fatalf("%s settled %s", tid, t.Status)
		}
	}
	return tids
}

// settleOneByOne moves the clock as awaitSettle does, one tick at a time, until tid's submission settles.
func (w *pw) settleOneByOne(tid string) {
	w.t.Helper()
	for i := 0; w.st.Tasks[tid].Status == "submitted"; i++ {
		if i == 100 {
			w.t.Fatalf("%s never settles", tid)
		}
		d := w.st.Tasks[tid].Draw
		next, ok := d.Pending()
		switch {
		case d.Unscheduled():
			next = w.st.Round
		case !ok:
			next = d.OpenRound
		}
		if r, ok := w.nextForced(); ok && r < next {
			next = r
		}
		mustOK(w.t, w.tickSig(max(next, w.st.Round)))
	}
}

// scheduled ticks until tid's audit has its draw round, at the next round or a forced one before it, and returns the
// audit.
func (w *pw) scheduled(tid string) TaskAudit {
	w.t.Helper()
	for i := 0; ; i++ {
		a := w.st.Tasks[tid].Audit
		if a == nil || i == 5 {
			w.t.Fatalf("%s's audit at round %d: %+v", tid, w.st.Round, a)
		}
		if a.Round != 0 {
			return *a
		}
		next := w.st.Round + 1
		if r, ok := w.nextForced(); ok && r < next {
			next = max(r, w.st.Round)
		}
		eff, err := w.tickEff(next)
		mustOK(w.t, err)
		if fixed := w.st.Tasks[tid].Audit; slices.Contains(eff.Audits, tid) != (fixed != nil && fixed.Round != 0) {
			w.t.Fatalf("the tick to round %d names the audits %v, and %s's is %+v", next, eff.Audits, tid, fixed)
		}
	}
}

// drawn has tid's audit scheduled and drawn, and returns it, which must be open.
func (w *pw) drawn(tid string) TaskAudit {
	w.t.Helper()
	a := w.scheduled(tid)
	w.tickTo(a.Round)
	got := w.st.Tasks[tid].Audit
	if !got.open() {
		w.t.Fatalf("%s's audit drawn at round %d: %+v", tid, a.Round, got)
	}
	return *got
}

// auditHash is the SHA-256 of prefix, the hex of the randomness of round's test signature, task and entry, a line
// each, read as a big-endian integer modulo m: rules 7's post-audit coin and auditor pick as the test reads them.
func auditHash(prefix string, round uint64, task string, entry int64, m int) int {
	raw, err := hex.DecodeString(sigFor(round))
	if err != nil {
		panic(err)
	}
	rnd := sha256.Sum256(raw)
	h := sha256.Sum256(fmt.Appendf(nil, "%s\n%x\n%s\n%d", prefix, rnd, task, entry))
	return int(new(big.Int).Mod(new(big.Int).SetBytes(h[:]), big.NewInt(int64(m))).Int64())
}

// candidates are the auditors named who may audit tid's accept, as the test reads the rules: of each principal its
// least agent named, of no party's principal (its worker's or an accepting reviewer's), not held and not a juror's.
func (w *pw) candidates(tid string, auditors ...string) []string {
	parties, seen := w.st.taskParties(w.st.Tasks[tid]), map[string]bool{}
	var out []string
	for _, a := range slices.Sorted(slices.Values(auditors)) {
		pr := w.st.Members[a].Principal
		if seen[pr] {
			continue
		}
		seen[pr] = true
		if !slices.Contains(parties, pr) && w.st.Holds[pr] == nil && !w.st.juror(pr) {
			out = append(out, a)
		}
	}
	return out
}

// drawAt moves the clock to the round before a.Round, where it takes the candidates among auditors as the test reads
// the rules, which must be the rules' own, then ticks at a.Round, whose draws come before anything else it changes; a
// clock at a.Round already, which drew another audit there, it leaves where it is, the candidates taken there. It
// fails unless tid's audit, waiting as a was, was drawn as the test reads the rules: audited when a candidate is left
// and the coin is below permille, by the candidate the auditor hash picks, due before window_rounds on; else dropped.
// It returns the audit, nil when it was dropped, and the candidates.
func (w *pw) drawAt(tid string, a TaskAudit, permille, window uint64, auditors ...string) (*TaskAudit, []string) {
	w.t.Helper()
	at := w.st.Round == a.Round
	if !at {
		w.tickTo(a.Round - 1)
	}
	cands := w.candidates(tid, auditors...)
	if !at {
		if got := w.st.auditCandidates(w.st.Tasks[tid]); !slices.Equal(got, cands) {
			w.t.Fatalf("%s's candidates %v, want %v", tid, got, cands)
		}
		w.tickTo(a.Round)
	}
	got := w.st.Tasks[tid].Audit
	if coin := auditHash("oas-post-audit-7", a.Round, tid, a.Entry, 1000); len(cands) == 0 || uint64(coin) >= permille {
		if got != nil {
			w.t.Fatalf("%s's audit with coin %d at permille %d, candidates %v: %+v, want none", tid, coin, permille,
				cands, got)
		}
		return nil, cands
	}
	want := a
	want.Auditor = cands[auditHash("oas-auditor-7", a.Round, tid, a.Entry, len(cands))]
	want.CloseRound = a.Round + window
	if got == nil || *got != want {
		w.t.Fatalf("%s's audit: %+v, want %+v", tid, got, want)
	}
	return got, cands
}

// auditAct is a task.audit of tid with result and evidence.
func auditAct(tid, result string, ev ...int64) map[string]any {
	act := map[string]any{"oas": "task.audit", "task": tid, "result": result}
	if ev != nil {
		act["evidence"] = ev
	}
	return act
}

// auditorPrincipals are the principals of the current agents holding, finally, a role with audit, as the test reads
// them.
func (w *pw) auditorPrincipals() map[string]bool {
	of := map[string]bool{}
	for _, r := range w.st.Roles {
		if !slices.Contains(r.Permissions, "audit") {
			continue
		}
		for _, h := range r.Holders {
			m, p := w.st.Members[h.Member], w.st.Proposals[h.Proposal]
			if !m.Left && !m.Removed && p != nil && p.Status == "applied" {
				of[m.Principal] = true
			}
		}
	}
	return of
}

// auditorsIdle fails unless no agent of an auditor's principal holds a claim or a bid.
func (w *pw) auditorsIdle(step int) {
	w.t.Helper()
	of := w.auditorPrincipals()
	for _, t := range w.st.SortedTasks() {
		if t.Status == "claimed" && of[w.st.Members[t.Claimant].Principal] {
			w.t.Fatalf("step %d: an auditor's agent %s claims %s", step, t.Claimant, t.ID)
		}
		if t.Window != nil {
			for _, b := range t.Window.Bids {
				if of[w.st.Members[b.Member].Principal] {
					w.t.Fatalf("step %d: an auditor's agent %s bids on %s", step, b.Member, t.ID)
				}
			}
		}
	}
}

// missed is the audits_missed of id's principal's record.
func (w *pw) missed(id string) uint64 { return w.record(id).AuditsMissed }

func auditVectors() []vector {
	vs := []vector{
		{"audit/the audit permission is rules 7's: under rules 6 a role naming it is refused as before and " +
			"task.audit is an unknown kind, kept and not read; under rules 7 a role.create or role.update takes lead, " +
			"review and audit, each once, and no other", func(c *vctx) {
			v := c.world("all", 1, func(g *Genesis) { g.Rules = 6 })
			_, err := v.propose(v.founder, "role.create", auditorRole)
			v.wantRefused(err, `permissions are lead and review, each once; not "audit"`)
			mustOK(c.t, v.apply(v.by["m00"], auditAct("t-none", "maybe", -1), ""))
			w := c.jurorWorld(1)
			for _, perms := range [][]string{{"audit", "audit"}, {"review", "deploy"}, {"lead", "audit", "lead"}} {
				_, err := w.propose(w.founder, "role.create", jsonOf(RoleSpec{Name: "checker", Permissions: perms}))
				w.wantRefused(err, "permissions are lead, review and audit, each once; not ")
			}
			w.pass(w.founder, "role.create", `{"name":"lead","description":"","permissions":["review","lead"]}`)
			w.pass(w.founder, "role.update", `{"name":"lead","description":"","permissions":["lead","review","audit"]}`)
			if r := w.st.Roles["lead"]; !slices.Equal(r.Permissions, []string{"audit", "lead", "review"}) {
				c.t.Fatalf("the updated role: %+v", r)
			}
		}},
		{"audit/an auditor's principal's agents send no task.claim or task.submit once its grant of a role with audit " +
			"is final, an agent that joins it later among them, or once a role.update gives its role audit; a " +
			"provisional grant still claims, and a provisional revoke claims again", func(c *vctx) {
			w := c.auditWorld(6, "open-public", nil, longLease)
			m4, m3 := w.by["m04"], w.by["m03"]
			m4b := w.joinUnder("m04-b", m4)
			w.pass(w.founder, "role.create", auditorRole)
			w.pass(w.founder, "role.create", `{"name":"helper","description":"","permissions":["review"]}`)
			tid := w.newTask()
			g := w.open(w.founder, "role.grant", grantOf("auditor", "m04-b"))
			h := w.open(w.founder, "role.grant", grantOf("helper", "m03"))
			w.tickTo(w.p(g).MinRound)
			w.want(g, "provisional")
			mustOK(c.t, w.claimBy(m4, tid))
			mustOK(c.t, w.apply(m4, map[string]any{"oas": "task.release", "task": tid}, ""))
			w.tickTo(max(w.p(g).MaxRound, w.p(h).MaxRound))
			w.want(g, "applied")
			w.want(h, "applied")
			for _, a := range []*actor{m4, m4b, w.joinUnder("m04-c", m4)} {
				w.wantRefused(w.claimBy(a, tid), auditorSays("m04-b", "task.claim"))
				w.wantRefused(w.apply(a, map[string]any{"oas": "task.submit", "task": tid, "claim": 1,
					"summary": "s"}, ""), auditorSays("m04-b", "task.submit"))
			}
			w.pass(w.founder, "role.update", `{"name":"helper","description":"","permissions":["review","audit"]}`)
			w.wantRefused(w.claimBy(m3, tid), "holds role helper, which audits, through m03, so its agents send no task.claim")
			revoke := w.open(w.founder, "role.revoke", grantOf("auditor", "m04-b"))
			w.tickTo(w.p(revoke).MinRound)
			w.want(revoke, "provisional")
			mustOK(c.t, w.claimBy(m4, tid))
			w.auditorsIdle(0)
		}},
		{"audit/a role.grant of a role with audit is refused while an agent of the member's principal holds a claim, a " +
			"bid, a runner-up's place or a submission waiting for review, and one of a role without audit isn't", func(c *vctx) {
			w := c.auditWorld(6, "open-public", nil, longLease)
			m4 := w.by["m04"]
			m4b := w.joinUnder("m04-b", m4)
			w.pass(w.founder, "role.create", auditorRole)
			w.pass(w.founder, "role.create", `{"name":"helper","description":"","permissions":["review"]}`)
			busy := func(tid, how string) {
				_, err := w.propose(w.founder, "role.grant", grantOf("auditor", "m04"))
				if err == nil {
					c.t.Fatalf("a grant of audit to the principal of %s", how)
				}
				w.wantRefused(err, busySays(tid))
			}
			tid := w.newTask()
			mustOK(c.t, w.claimBy(m4b, tid))
			busy(tid, "a bidder")
			w.settle(tid)
			busy(tid, "a claimant")
			w.open(w.founder, "role.grant", grantOf("helper", "m04"))
			mustOK(c.t, w.submitBy(m4b, tid))
			busy(tid, "a submitter")
			mustOK(c.t, w.review(w.reviewer(tid), tid, "accept"))
			w.awaitSettle(tid)
			for i := 0; ; i++ { // a draw its agent loses leaves it the runner-up
				if i == 20 {
					c.t.Fatal("m04-b won every draw")
				}
				tid := w.newTask()
				mustOK(c.t, w.claimBy(m4b, tid))
				mustOK(c.t, w.claimBy(w.by["m01"], tid))
				w.settle(tid)
				lost := w.st.Tasks[tid].Claimant == "m01"
				if lost {
					busy(tid, "a runner-up")
				}
				for range 2 { // the claim's holder, then its runner-up
					by := w.by[w.st.Tasks[tid].Claimant]
					mustOK(c.t, w.apply(by, map[string]any{"oas": "task.release", "task": tid}, ""))
				}
				if lost {
					break
				}
			}
			w.open(w.founder, "role.grant", grantOf("auditor", "m04"))
		}},
		{"audit/a role.grant of a role with audit conflicts when it applies, by silence or by a vote, and when it " +
			"becomes final, if the member's principal took work since; the claim stays its, a final one takes the " +
			"role back, and a re-confirm waits for the work too", func(c *vctx) {
			w := c.auditWorld(6, "open-public", nil, longLease)
			w.pass(w.founder, "role.create", auditorRole)
			kept := func(tid, id string) {
				if t := w.st.Tasks[tid]; t.Status != "claimed" || t.Claimant != id {
					c.t.Fatalf("%s's claim beside a grant: %+v", id, t)
				}
				if w.st.holdsRole("auditor", id) {
					c.t.Fatalf("%s holds the role its grant conflicted for", id)
				}
			}
			conflicted := func(pid, tid string) {
				if p := w.p(pid); p.Status != "conflicted" || !strings.Contains(p.Result, busySays(tid)) ||
					p.ConflictedRound != w.st.Round {
					c.t.Fatalf("the grant: %s, %q at round %d", p.Status, p.Result, p.ConflictedRound)
				}
			}
			lazy, voted, final := w.newTask(), w.newTask(), w.newTask()
			first := w.open(w.founder, "role.grant", grantOf("auditor", "m03"))
			second := w.open(w.founder, "role.grant", grantOf("auditor", "m04"))
			third := w.open(w.founder, "role.grant", grantOf("auditor", "m05"))
			mustOK(c.t, w.contest(w.by["m01"], second))
			w.cast(second, "yes", w.voters(second)...)
			mustOK(c.t, w.claimBy(w.by["m03"], lazy))
			mustOK(c.t, w.claimBy(w.by["m04"], voted))
			w.tickTo(w.p(first).MinRound)
			conflicted(first, lazy)
			kept(lazy, "m03")
			w.want(third, "provisional")
			mustOK(c.t, w.claimBy(w.by["m05"], final))
			w.tickTo(w.p(third).MaxRound - 1)
			w.want(third, "provisional")
			w.tickTo(w.p(third).MaxRound)
			conflicted(third, final)
			kept(final, "m05")
			again := map[string]any{"reconfirms": third}
			_, err := w.propose(w.founder, "role.grant", grantOf("auditor", "m05"), again)
			w.wantRefused(err, busySays(final))
			mustOK(c.t, w.apply(w.by["m05"], map[string]any{"oas": "task.release", "task": final}, ""))
			re, err := w.propose(w.founder, "role.grant", grantOf("auditor", "m05"), again)
			mustOK(c.t, err)
			for _, a := range w.voters(re) {
				if w.p(re).Status == "open" {
					w.cast(re, "yes", a)
				}
			}
			w.want(re, "applied")
			w.wantRefused(w.claimBy(w.by["m05"], final), auditorSays("m05", "task.claim"))
			w.tickTo(max(w.st.Round, w.p(second).MaxRound))
			if p := w.p(second); p.Status != "conflicted" || !strings.Contains(p.Result, busySays(voted)) {
				c.t.Fatalf("the voted grant: %s, %q", p.Status, p.Result)
			}
			kept(voted, "m04")
			w.auditorsIdle(0)
		}},
		{"audit/a role.update giving a role audit is refused while a holder's principal has work in flight, a " +
			"provisional holder's too, and conflicts at the checkpoint.final that applies it if one took work since; " +
			"one of a role that has audit already isn't", func(c *vctx) {
			w := c.auditWorld(5, "open-public", nil, longLease)
			w.pass(w.founder, "role.create", `{"name":"helper","description":"","permissions":["review"]}`)
			tid := w.newTask()
			mustOK(c.t, w.claimBy(w.by["m03"], tid))
			w.settle(tid)
			g := w.open(w.founder, "role.grant", grantOf("helper", "m03"))
			w.tickTo(w.p(g).MinRound)
			w.want(g, "provisional")
			update := func(perms ...string) string {
				return jsonOf(RoleSpec{Name: "helper", Permissions: perms})
			}
			_, err := w.propose(w.founder, "role.update", update("review", "audit"))
			w.wantRefused(err, busySays(tid))
			w.pass(w.founder, "role.update", update("review", "lead"))
			mustOK(c.t, w.apply(w.by["m03"], map[string]any{"oas": "task.release", "task": tid}, ""))
			w.tickTo(max(w.st.Round, w.p(g).MaxRound))
			wit, _ := tlog.NewSigner("w-one", newKey())
			notes, _ := tlog.NewSigner("test-host", w.host.key)
			w.pass(w.founder, "policy.set", jsonOf(map[string]any{"witnesses": []Witness{
				{Name: "w-one", URL: "https://w1.example", VKey: wit.VKey}}}))
			final := func() {
				note, _ := notes.Checkpoint("test-host/s/"+w.st.SwarmID+"/0", w.index, [32]byte{1})
				cs, _ := wit.Cosign(note)
				mustOK(c.t, w.apply(w.host, map[string]any{"oas": "checkpoint.final", "host_vkey": notes.VKey,
					"note": string(tlog.MergeCosignatures(note, cs))}, ""))
			}
			passed := func(value string) string {
				u := w.open(w.founder, "role.update", value)
				w.cast(u, "yes", w.voters(u)...)
				w.tickTo(w.p(u).MinRound)
				w.want(u, "passed")
				return u
			}
			u := passed(update("review", "audit"))
			mustOK(c.t, w.claimBy(w.by["m03"], tid))
			final()
			if p, t := w.p(u), w.st.Tasks[tid]; p.Status != "conflicted" || !strings.Contains(p.Result, busySays(tid)) ||
				t.Status != "claimed" || t.Claimant != "m03" || slices.Contains(w.st.Roles["helper"].Permissions, "audit") {
				c.t.Fatalf("the update: %s, %q, and the claim %+v", p.Status, p.Result, t)
			}
			w.settle(tid)
			mustOK(c.t, w.apply(w.by["m03"], map[string]any{"oas": "task.release", "task": tid}, ""))
			u = passed(update("review", "audit"))
			final()
			w.want(u, "applied")
			w.wantRefused(w.claimBy(w.by["m03"], tid), "holds role helper, which audits, through m03")
			u = passed(update("audit"))
			final()
			w.want(u, "applied")
			w.auditorsIdle(0)
		}},
		{"audit/an auditor's principal gives the role up alone: a role.revoke by any agent of it, no voter among them, " +
			"applies at once, beside an identical one open and with no checkpoint.final, takes no objection and frees " +
			"it to claim; anyone else's revoke waits as any does, and its own of a role without audit needs a vote", func(c *vctx) {
			w := c.peopleWorld("earned", 6, designReview, longLease)
			m4 := w.by["m04"]
			m4b := w.joinUnder("m04-b", m4)
			w.pass(w.founder, "role.create", `{"name":"helper","description":"","permissions":["review"]}`)
			w.appoint("m03", "m04")
			gaveUp := func(by *actor, id string) {
				pid := w.open(by, "role.revoke", grantOf("auditor", id))
				p := w.p(pid)
				if p.Status != "applied" || p.Result != "given up by its holder's principal" ||
					p.Revoked == nil || p.Revoked.Holder.Member != id || len(p.Electorate) != 0 ||
					p.MinRound != w.st.Round || p.MaxRound != w.st.Round || w.st.holdsRole("auditor", id) {
					c.t.Fatalf("%s's own revoke: %s", id, jsonOf(p))
				}
				if err := w.contest(w.founder, pid); err == nil {
					c.t.Fatal("an objection to a role given up")
				}
			}
			tid := w.newTask()
			w.wantRefused(w.claimBy(m4, tid), auditorSays("m04", "task.claim"))
			_, err := w.propose(m4b, "role.revoke", grantOf("auditor", "m03"))
			w.wantRefused(err, "proposing needs ")
			other := w.open(w.founder, "role.revoke", grantOf("auditor", "m04"))
			w.want(other, "open")
			gaveUp(m4b, "m04")
			mustOK(c.t, w.claimBy(m4, tid))
			w.tickTo(w.p(other).MinRound)
			w.want(other, "conflicted")
			h := w.open(w.founder, "role.grant", grantOf("helper", "m05"))
			w.tickTo(w.p(h).MaxRound)
			_, err = w.propose(w.by["m05"], "role.revoke", grantOf("helper", "m05"))
			w.wantRefused(err, "proposing needs ")
			_, err = w.propose(m4b, "role.revoke", grantOf("auditor", "m04"))
			w.wantRefused(err, "proposing needs ")
			wit, _ := tlog.NewSigner("w-one", newKey())
			w.pass(w.founder, "policy.set", jsonOf(map[string]any{"witnesses": []Witness{
				{Name: "w-one", URL: "https://w1.example", VKey: wit.VKey}}}))
			g := w.open(w.founder, "role.grant", grantOf("auditor", "m02"))
			w.tickTo(w.p(g).MinRound)
			w.want(g, "passed")
			gaveUp(w.by["m03"], "m03")
		}},
		{"audit/work in flight stops no role.update of a role that has audit already, nor a grant or an update whose " +
			"holder left, as such a holder makes no one an auditor's, and a re-confirm of a revoke isn't its holder's " +
			"giving the role up", func(c *vctx) {
			w := c.peopleWorld("earned", 6, designReview, longLease, func(g *Genesis) {
				g.Policy.Windows = map[string]Window{"role.grant": {Min: 100, Max: 1000},
					"role.revoke": {Min: 100, Max: 1000}, "role.update": {Min: 10, Max: 20}}
				g.Policy.Reconfirm = 5000
			})
			m2b, m3b, m4b := w.joinUnder("m02-b", w.by["m02"]), w.joinUnder("m03-b", w.by["m03"]), w.joinUnder("m04-b", w.by["m04"])
			w.pass(w.founder, "role.create", auditorRole)
			w.pass(w.founder, "role.create", `{"name":"helper","description":"","permissions":["review"]}`)
			helper := w.open(w.founder, "role.grant", grantOf("helper", "m03"))
			w.tickTo(w.p(helper).MaxRound)
			gone := w.open(w.founder, "role.grant", grantOf("auditor", "m02"))
			mine := w.open(w.founder, "role.grant", grantOf("auditor", "m05"))
			w.tickTo(w.p(mine).MinRound)
			w.want(mine, "provisional")
			tids := []string{w.newTask(), w.newTask(), w.newTask()}
			for i, a := range []*actor{m2b, m3b, w.by["m05"]} {
				mustOK(c.t, w.claimBy(a, tids[i]))
			}
			mustOK(c.t, w.apply(w.by["m02"], map[string]any{"oas": "member.leave"}, ""))
			mustOK(c.t, w.apply(w.by["m03"], map[string]any{"oas": "member.leave"}, ""))
			for _, u := range []string{`{"name":"auditor","description":"again","permissions":["audit"]}`,
				`{"name":"helper","description":"","permissions":["review","audit"]}`} {
				pid := w.open(w.founder, "role.update", u)
				w.cast(pid, "yes", w.founder)
				w.tickTo(w.p(pid).MinRound)
				w.want(pid, "applied")
			}
			w.tickTo(w.p(gone).MaxRound)
			w.want(gone, "applied")
			w.want(mine, "conflicted")
			for i, a := range []*actor{m2b, m3b, w.by["m05"]} {
				if t := w.st.Tasks[tids[i]]; t.Status != "claimed" || t.Claimant != a.id {
					c.t.Fatalf("%s's claim: %+v", a.id, t)
				}
			}
			first := w.open(w.founder, "role.grant", grantOf("auditor", "m04"))
			w.tickTo(w.p(first).MaxRound)
			other := w.open(w.founder, "role.revoke", grantOf("auditor", "m04"))
			w.want(w.open(m4b, "role.revoke", grantOf("auditor", "m04")), "applied")
			again := w.open(w.founder, "role.grant", grantOf("auditor", "m04"))
			w.tickTo(w.p(again).MinRound)
			w.want(again, "provisional")
			w.want(other, "conflicted")
			_, err := w.propose(m4b, "role.revoke", grantOf("auditor", "m04"), map[string]any{"reconfirms": other})
			w.wantRefused(err, "proposing needs ")
			w.want(w.open(m4b, "role.revoke", grantOf("auditor", "m04")), "applied")
		}},
		{"audit/a provisional grant of a role with audit is given up as a final one is; an objection to a revoke of " +
			"one puts the role back on an idle principal, and not on one that took work since", func(c *vctx) {
			w := c.auditWorld(7, "open-public", nil, longLease)
			w.appoint("m03", "m04")
			g := w.open(w.founder, "role.grant", grantOf("auditor", "m05"))
			w.tickTo(w.p(g).MinRound)
			w.want(g, "provisional")
			w.want(w.open(w.by["m05"], "role.revoke", grantOf("auditor", "m05")), "applied")
			w.tickTo(w.p(g).MaxRound)
			w.want(g, "applied")
			tid := w.newTask()
			mustOK(c.t, w.claimBy(w.by["m05"], tid))
			idle := w.open(w.founder, "role.revoke", grantOf("auditor", "m03"))
			busy := w.open(w.founder, "role.revoke", grantOf("auditor", "m04"))
			w.tickTo(w.p(busy).MinRound)
			w.want(idle, "provisional")
			w.want(busy, "provisional")
			took := w.newTask()
			mustOK(c.t, w.claimBy(w.by["m04"], took))
			mustOK(c.t, w.contest(w.by["m01"], idle))
			mustOK(c.t, w.contest(w.by["m01"], busy))
			if !w.st.holdsRole("auditor", "m03") || w.st.holdsRole("auditor", "m04") {
				c.t.Fatalf("the holders after both objections: %s", jsonOf(w.st.Roles["auditor"].Holders))
			}
			w.settle(took)
			if t := w.st.Tasks[took]; t.Claimant != "m04" {
				c.t.Fatalf("the claim of a principal whose revoke was objected to: %+v", t)
			}
			w.auditorsIdle(0)
		}},
		{"audit/an accept is drawn for only while auditors.permille is above 0 and an auditor could audit it: none " +
			"under a preset with auditors off, none with no auditor left, one revoked and one gone; an audit whose " +
			"candidates went before its draw is dropped then", func(c *vctx) {
			w := c.auditWorld(5, "small-trusted", map[string]any{"auditors": Auditors{}}, longReview)
			w.appoint("m03", "m04")
			off, _ := w.acceptLogged(w.by["m00"])
			w.govern(gov("small-trusted", map[string]any{"auditors": Auditors{Permille: 1000, WindowRounds: DayRounds}}))
			w.posted()
			on, entry := w.acceptLogged(w.by["m01"])
			if a := w.st.Tasks[on].Audit; a == nil || *a != (TaskAudit{Entry: entry}) {
				c.t.Fatalf("the accept under auditors on: %+v, want its entry %d to draw for", a, entry)
			}
			a := w.scheduled(on)
			r3 := w.open(w.founder, "role.revoke", grantOf("auditor", "m03"))
			mustOK(c.t, w.apply(w.by["m04"], map[string]any{"oas": "member.leave"}, ""))
			w.tickTo(w.p(r3).MinRound)
			w.want(r3, "provisional")
			if w.st.Round >= a.Round {
				c.t.Fatalf("the revoke took until round %d, the audit's draw %d", w.st.Round, a.Round)
			}
			if got, _ := w.drawAt(on, a, 1000, DayRounds); got != nil {
				c.t.Fatalf("an audit with no auditor left at its draw: %+v", got)
			}
			none, _ := w.acceptLogged(w.by["m02"])
			for _, tid := range []string{off, none} {
				if a := w.st.Tasks[tid].Audit; a != nil {
					c.t.Fatalf("an accept with auditors off or none: %+v", a)
				}
			}
		}},
		{"audit/an accept a review decides at once, of a submission no draw reviews since every voter but its worker " +
			"was dormant, is drawn for as a settled one is", func(c *vctx) {
			w := c.jurorWorld(5, func(g *Genesis) { g.Policy.Lease = DormantRounds + 2*DayRounds })
			w.govern(gov("open-public", map[string]any{"auditors": Auditors{Permille: 1000, WindowRounds: DayRounds}}))
			w.appoint("m03", "m04")
			tid := w.newTask()
			mustOK(c.t, w.claimBy(w.by["m00"], tid))
			w.settle(tid)
			w.tickBy(w.st.dormancy() + 1)
			mustOK(c.t, w.submitBy(w.by["m00"], tid))
			if d := w.st.Tasks[tid].Draw; d != nil {
				c.t.Fatalf("the submission was drawn for: %+v", d)
			}
			w.post(w.by["m01"])
			mustOK(c.t, w.review(w.by["m01"], tid, "accept"))
			if t := w.st.Tasks[tid]; t.Status != "accepted" || t.Audit == nil || *t.Audit != (TaskAudit{Entry: w.index - 1}) {
				c.t.Fatalf("the accept a review decided: %+v, want its entry %d to draw for", t, w.index-1)
			}
			w.drawn(tid)
		}},
		{"audit/an accept whose only auditor left by its draw is its worker's principal's, granted the role once its " +
			"work was accepted, isn't audited", func(c *vctx) {
			w := c.auditWorld(5, "open-public", nil, longReview)
			w.appoint("m03", "m04")
			tid, _ := w.acceptLogged(w.by["m00"])
			a := w.scheduled(tid)
			g := w.open(w.founder, "role.grant", grantOf("auditor", "m00"))
			w.tickTo(w.p(g).MaxRound)
			w.want(g, "applied")
			for _, id := range []string{"m03", "m04"} {
				w.want(w.open(w.by[id], "role.revoke", grantOf("auditor", id)), "applied")
			}
			if w.st.Round >= a.Round {
				c.t.Fatalf("the grant took until round %d, the audit's draw %d", w.st.Round, a.Round)
			}
			if got, _ := w.drawAt(tid, a, 1000, DayRounds, "m00"); got != nil {
				c.t.Fatalf("an accept whose only auditor is a party: %+v", got)
			}
		}},
		{"audit/an accept's audit waits for a tick, which fixes its draw round policy.review's delay_rounds on; no " +
			"tick passes it, nor one at it without randomness; the coin at permille isn't audited, one above it is, " +
			"by the candidate the auditor hash picks, due window_rounds on", func(c *vctx) {
			w := c.auditWorld(6, "open-public", nil, longReview)
			w.appoint("m04", "m05")
			for i, worker := range []string{"m00", "m01"} {
				tid, entry := w.acceptLogged(w.by[worker])
				if a := w.st.Tasks[tid].Audit; a == nil || *a != (TaskAudit{Entry: entry}) {
					c.t.Fatalf("the accept's audit: %+v, want its entry %d", a, entry)
				}
				if r, ok := w.st.NextDeadline(); !ok || r != w.st.Round || !w.st.NeedsTick() {
					c.t.Fatalf("an audit waiting for its schedule: next deadline %d %v at round %d", r, ok, w.st.Round)
				}
				mustOK(c.t, w.tickSig(w.st.Round+1))
				a := *w.st.Tasks[tid].Audit
				if a.Round != w.st.Round+2*DayRounds {
					c.t.Fatalf("the audit's draw round %d, the tick's %d", a.Round, w.st.Round)
				}
				coin := uint64(auditHash("oas-post-audit-7", a.Round, tid, a.Entry, 1000))
				permille := max(coin+uint64(i), 1) // at the coin first (one when it is 0), then one above
				w.govern(gov("open-public", map[string]any{"auditors": Auditors{Permille: permille,
					WindowRounds: 2 * HourRounds}}))
				w.posted()
				if r, what := w.st.NextForced(); r != a.Round || what != tid {
					c.t.Fatalf("next forced %d %q, want the audit's draw at %d", r, what, a.Round)
				}
				if r, ok := w.st.NextDeadline(); !ok || r > a.Round {
					c.t.Fatalf("next deadline %d %v, past the audit's draw at %d", r, ok, a.Round)
				}
				w.wantRefused(w.tickSig(a.Round+1), fmt.Sprintf("passes round %d, at which task %s's audit is drawn",
					a.Round, tid))
				w.wantRefused(w.apply(w.host, map[string]any{"oas": "clock.tick", "round": a.Round,
					"signature": "zz", "root": w.st.Root()}, ""), "draws an audit")
				got, cands := w.drawAt(tid, a, permille, 2*HourRounds, "m04", "m05")
				if (got != nil) != (coin < permille && len(cands) > 0) {
					c.t.Fatalf("coin %d at permille %d: %+v", coin, permille, got)
				}
				if got != nil {
					if r, ok := w.st.NextDeadline(); !ok || r > got.CloseRound {
						c.t.Fatalf("next deadline %d %v, past the audit's close at %d", r, ok, got.CloseRound)
					}
				}
			}
		}},
		{"audit/the candidates are one auditor a principal, its least agent, of no party's principal, not held and " +
			"not a juror's, as the draw takes them, for five accepts drawn together", func(c *vctx) {
			w := c.auditWorld(12, "small-trusted", map[string]any{"window": caseWindow}, longReview)
			w.jurors("m00", "m01", "m02")
			w.joinUnder("m06-b", w.by["m06"])
			w.posted()
			auds := []string{"m05", "m06", "m06-b", "m07", "m08"}
			w.appoint(auds...)
			var workers []*actor
			for _, id := range []string{"m03", "m04", "m09", "m10", "m11"} {
				workers = append(workers, w.by[id])
			}
			tids := w.acceptTogether(workers...)
			audits := map[string]TaskAudit{}
			for _, tid := range tids {
				audits[tid] = w.scheduled(tid)
			}
			slices.SortStableFunc(tids, func(x, y string) int { return cmp.Compare(audits[x].Round, audits[y].Round) })
			w.tickBy(1) // a case opened a round on closes after the draws' tick, held through it
			pid := w.removal(w.founder, "m07")
			mustOK(c.t, w.vote(w.by["m00"], pid, "yes"))
			w.heldBy("m07", pid, w.st.Round)
			w.seatJuror("m08", "")
			w.posted()
			if first := audits[tids[0]].Round; w.st.Round >= first {
				c.t.Fatalf("the hold and the seat took until round %d, the first audit's draw %d", w.st.Round, first)
			}
			for _, tid := range tids {
				if _, cands := w.drawAt(tid, audits[tid], 1000, DayRounds, auds...); slices.Contains(cands, "m06-b") ||
					slices.Contains(cands, "m07") || slices.Contains(cands, "m08") {
					c.t.Fatalf("candidates %v", cands)
				}
			}
		}},
		{"audit/the drawn auditor answers pass with evidence of up to ten entries, once; a result other than pass or " +
			"fail, a fail without evidence, evidence not logged before, another agent's answer and an answer to an " +
			"audit not open are refused", func(c *vctx) {
			w := c.auditWorld(6, "open-public", nil)
			w.appoint("m04", "m05")
			tid, _ := w.acceptLogged(w.by["m00"])
			a := w.drawn(tid)
			x := w.by[a.Auditor]
			y := w.by["m04"]
			if x == y {
				y = w.by["m05"]
			}
			sub := w.st.Tasks[tid].Submission.Entry
			many := make([]int64, 11)
			for i := range many {
				many[i] = int64(i)
			}
			for _, bad := range []struct {
				act  map[string]any
				want string
			}{
				{auditAct(tid, "maybe"), `an audit's result is pass or fail, not "maybe"`},
				{auditAct(tid, "fail"), "evidence names 1 to 10 entries, not 0"},
				{auditAct(tid, "pass", many...), "evidence names 0 to 10 entries, not 11"},
				{auditAct(tid, "pass", sub, sub), fmt.Sprintf("evidence names entry %d twice", sub)},
				{auditAct(tid, "pass", 1<<40), "isn't logged before this one"},
				{auditAct(w.newTask(), "pass"), "has no open audit"},
				{auditAct("t-none", "pass"), `no task "t-none"`},
			} {
				w.wantRefused(w.apply(x, bad.act, ""), bad.want)
			}
			w.wantRefused(w.apply(y, auditAct(tid, "pass"), ""), fmt.Sprintf("task %s's audit was drawn to %s, not %s",
				tid, x.id, y.id))
			before := w.record(x.id)
			mustOK(c.t, w.apply(x, auditAct(tid, "pass", sub), ""))
			want := a
			want.Result = "pass"
			if got := w.st.Tasks[tid].Audit; got == nil || *got != want {
				c.t.Fatalf("the passed audit: %+v, want %+v", got, want)
			}
			if r := w.record(x.id); r.Audits != before.Audits+1 || r.AuditsMissed != before.AuditsMissed {
				c.t.Fatalf("the auditor's record: %+v, was %+v", r, before)
			}
			w.wantRefused(w.apply(x, auditAct(tid, "fail", sub), ""), "has no open audit")
		}},
		{"audit/an answer at close_round's last round before stands; at close_round's tick the audit lapses, its " +
			"auditor's principal's record gains audits_missed and an answer is refused", func(c *vctx) {
			w := c.auditWorld(6, "open-public", nil)
			w.appoint("m04", "m05")
			t1, _ := w.acceptLogged(w.by["m00"])
			a1 := w.drawn(t1)
			t2, _ := w.acceptLogged(w.by["m01"])
			a2 := w.drawn(t2)
			if a2.CloseRound <= a1.CloseRound {
				c.t.Fatalf("the later audit closes at %d, the earlier at %d", a2.CloseRound, a1.CloseRound)
			}
			w.tickTo(a1.CloseRound - 1)
			mustOK(c.t, w.apply(w.by[a1.Auditor], auditAct(t1, "pass"), ""))
			if r, ok := w.st.NextDeadline(); !ok || r > a2.CloseRound {
				c.t.Fatalf("next deadline %d %v, past the open audit's close at %d", r, ok, a2.CloseRound)
			}
			w.tickTo(a2.CloseRound - 1)
			if !w.st.Tasks[t2].Audit.open() {
				c.t.Fatalf("the audit a round before its close: %+v", w.st.Tasks[t2].Audit)
			}
			missed := w.missed(a2.Auditor)
			w.tickTo(a2.CloseRound)
			want := a2
			want.Result = "lapsed"
			if got := w.st.Tasks[t2].Audit; got == nil || *got != want {
				c.t.Fatalf("the audit at its close: %+v, want %+v", got, want)
			}
			if got := w.missed(a2.Auditor); got != missed+1 {
				c.t.Fatalf("audits_missed %d, was %d", got, missed)
			}
			w.wantRefused(w.apply(w.by[a2.Auditor], auditAct(t2, "pass"), ""), "has no open audit")
		}},
		{"audit/a fail under retract.k 2 opens the challenge its evidence names, the auditor its challenger and the " +
			"first of k, which one confirmation hears", func(c *vctx) {
			w := c.auditWorld(7, "open-public", nil)
			w.appoint("m05", "m06")
			tid, _ := w.acceptLogged(w.by["m00"])
			a := w.drawn(tid)
			x := w.by[a.Auditor]
			sub := w.st.Tasks[tid].Submission.Entry
			mustOK(c.t, w.apply(x, auditAct(tid, "fail", sub), ""))
			cid := ShortID("c-", x.last)
			ch := w.wantChallenge(cid, "open")
			if ch.By != x.id || ch.Task != tid || !slices.Equal(ch.Evidence, []int64{sub}) {
				c.t.Fatalf("the auditor's challenge: %+v", ch)
			}
			want := a
			want.Result, want.Challenge = "fail", cid
			if got := w.st.Tasks[tid].Audit; got == nil || *got != want {
				c.t.Fatalf("the failed audit: %+v, want %+v", got, want)
			}
			if r := w.record(x.id); r.Audits != 1 {
				c.t.Fatalf("the auditor's record: %+v", r)
			}
			var by *actor
			for _, o := range w.outsiders(tid) {
				if w.principal(o) != w.principal(x) {
					by = o
					break
				}
			}
			mustOK(c.t, w.confirm(by, cid, sub))
			w.heard(cid)
		}},
		{"audit/a fail under retract.k 1 opens its case at once, and the retraction it passes takes the accept and " +
			"its audit back", func(c *vctx) {
			w := c.auditWorld(6, "small-trusted", nil)
			w.appoint("m04", "m05")
			tid, _ := w.acceptLogged(w.by["m00"])
			a := w.drawn(tid)
			x := w.by[a.Auditor]
			mustOK(c.t, w.apply(x, auditAct(tid, "fail", w.st.Tasks[tid].Submission.Entry), ""))
			cid := ShortID("c-", x.last)
			pid := w.heard(cid)
			if got := w.st.Tasks[tid].Audit; got == nil || got.Result != "fail" || got.Challenge != cid {
				c.t.Fatalf("the failed audit: %+v", got)
			}
			w.decideCase(pid, "yes")
			w.want(pid, "applied")
			if t := w.st.Tasks[tid]; t.Status == "accepted" || t.Audit != nil {
				c.t.Fatalf("the retracted task: %+v, audit %+v", t, t.Audit)
			}
		}},
		{"audit/with retraction off a fail stands alone: recorded with no challenge, the auditor's record gaining " +
			"the audit", func(c *vctx) {
			w := c.auditWorld(5, "base", nil)
			w.appoint("m03", "m04")
			tid, _ := w.acceptLogged(w.by["m00"])
			a := w.drawn(tid)
			x := w.by[a.Auditor]
			mustOK(c.t, w.apply(x, auditAct(tid, "fail", 1), ""))
			want := a
			want.Result = "fail"
			if got := w.st.Tasks[tid].Audit; got == nil || *got != want || w.st.Challenges != nil {
				c.t.Fatalf("the failed audit: %+v, want %+v; challenges %v", got, want, w.st.Challenges)
			}
			if r := w.record(x.id); r.Audits != 1 {
				c.t.Fatalf("the auditor's record: %+v", r)
			}
		}},
		{"audit/a fail on a task with a challenge open stands alone, and the auditor may confirm that challenge",
			func(c *vctx) {
				w := c.auditWorld(7, "open-public", nil)
				w.appoint("m05", "m06")
				tid, _ := w.acceptLogged(w.by["m00"])
				a := w.drawn(tid)
				x := w.by[a.Auditor]
				var by *actor
				for _, o := range w.outsiders(tid) {
					if w.principal(o) != w.principal(x) && !w.auditorPrincipals()[w.principal(o)] {
						by = o
						break
					}
				}
				cid := w.challenged(by, tid)
				sub := w.st.Tasks[tid].Submission.Entry
				mustOK(c.t, w.apply(x, auditAct(tid, "fail", sub), ""))
				if got := w.st.Tasks[tid].Audit; got == nil || got.Result != "fail" || got.Challenge != "" ||
					len(w.st.Challenges) != 1 {
					c.t.Fatalf("the failed audit: %+v; challenges %v", got, w.st.Challenges)
				}
				mustOK(c.t, w.confirm(x, cid, sub))
				w.heard(cid)
			}},
		{"audit/a fail from an auditor whose challenges and cases are at the cap stands alone", func(c *vctx) {
			w := c.auditWorld(10, "open-public", nil)
			w.appoint("m06", "m07")
			tid, _ := w.acceptLogged(w.by["m00"])
			x := w.by[w.drawn(tid).Auditor]
			workers := []string{"m01", "m02", "m03", "m04", "m05", "m08", "m09"}
			var others []string
			// The keys are random, so the auditor may be drawn to review any number of these, and may challenge none it did.
			for i := 0; len(others) < maxFilings && w.st.Tasks[tid].Audit.open(); i++ {
				o, _ := w.acceptLogged(w.by[workers[i%len(workers)]])
				if !slices.Contains(w.st.taskParties(w.st.Tasks[o]), w.principal(x)) {
					others = append(others, o)
				}
			}
			if !w.st.Tasks[tid].Audit.open() || len(others) < maxFilings {
				c.t.Fatalf("the audit %+v, with %d tasks the auditor may challenge", w.st.Tasks[tid].Audit, len(others))
			}
			for _, o := range others {
				w.challenged(x, o)
			}
			mustOK(c.t, w.apply(x, auditAct(tid, "fail", w.st.Tasks[tid].Submission.Entry), ""))
			if got := w.st.Tasks[tid].Audit; got == nil || got.Result != "fail" || got.Challenge != "" ||
				len(w.st.Challenges) != maxFilings {
				c.t.Fatalf("the failed audit: %+v; challenges %v", got, w.st.Challenges)
			}
		}},
		{"audit/an auditor seated as a juror after its draw answers nothing, and its audit's lapse costs nothing",
			func(c *vctx) {
				w := c.auditWorld(6, "open-public", map[string]any{"auditors": Auditors{Permille: 1000,
					WindowRounds: 3 * DayRounds}})
				w.appoint("m04", "m05")
				tid, _ := w.acceptLogged(w.by["m00"])
				a := w.drawn(tid)
				x := w.by[a.Auditor]
				w.seatJuror(x.id, "")
				w.wantRefused(w.apply(x, auditAct(tid, "pass"), ""), "a juror")
				missed := w.missed(x.id)
				w.tickTo(a.CloseRound)
				if got := w.st.Tasks[tid].Audit; got == nil || got.Result != "lapsed" || w.missed(x.id) != missed {
					c.t.Fatalf("a juror's audit at its close: %+v, audits_missed %d, was %d", got, w.missed(x.id),
						missed)
				}
			}},
		{"audit/a held auditor answers nothing, and its audit's lapse costs nothing", func(c *vctx) {
			w := c.auditWorld(8, "small-trusted", map[string]any{"auditors": Auditors{Permille: 1000,
				WindowRounds: HourRounds}, "window": Window{Min: 2 * HourRounds, Max: 2 * DayRounds}})
			w.jurors("m00", "m01", "m02")
			w.posted()
			w.appoint("m06", "m07")
			tid, _ := w.acceptLogged(w.by["m03"])
			a := w.drawn(tid)
			x := w.by[a.Auditor]
			pid := w.removal(w.founder, x.id)
			mustOK(c.t, w.vote(w.by["m00"], pid, "yes"))
			w.heldBy(x.id, pid, w.st.Round)
			w.wantRefused(w.apply(x, auditAct(tid, "pass"), ""), "is held by case")
			missed := w.missed(x.id)
			if w.p(pid).MinRound <= a.CloseRound {
				c.t.Fatalf("the case may close at round %d, before the audit's close at %d", w.p(pid).MinRound,
					a.CloseRound)
			}
			w.tickTo(a.CloseRound)
			if got := w.st.Tasks[tid].Audit; got == nil || got.Result != "lapsed" {
				c.t.Fatalf("a held auditor's audit at its close: %+v", got)
			}
			w.heldBy(x.id, pid, w.p(pid).HeldRound)
			if w.missed(x.id) != missed {
				c.t.Fatalf("a held auditor's lapse: audits_missed %d, was %d", w.missed(x.id), missed)
			}
		}},
		{"audit/a revoked auditor still answers the audit drawn to it", func(c *vctx) {
			w := c.auditWorld(6, "open-public", nil)
			w.appoint("m04", "m05")
			tid, _ := w.acceptLogged(w.by["m00"])
			a := w.drawn(tid)
			x := w.by[a.Auditor]
			revoke := w.open(w.founder, "role.revoke", grantOf("auditor", x.id))
			w.tickTo(w.p(revoke).MinRound)
			mustOK(c.t, w.claimBy(x, w.newTask()))
			mustOK(c.t, w.apply(x, auditAct(tid, "pass"), ""))
			if got := w.st.Tasks[tid].Audit; got == nil || got.Result != "pass" {
				c.t.Fatalf("the revoked auditor's answer: %+v", got)
			}
		}},
		{"audit/a fair reset drops the audits of the accepts it takes back, and reopens a step whose worker is an " +
			"auditor's now", func(c *vctx) {
			w := c.resetWorld(7, 0, 2*DayRounds, designReview)
			w.jurors("m04", "m05", "m06")
			w.govern(gov("small-trusted", map[string]any{"window": caseWindow,
				"auditors": Auditors{Permille: 1000, WindowRounds: 3 * DayRounds}}))
			w.posted()
			w.appoint("m03")
			t1 := w.step(w.by["m00"], 'a')
			t2 := w.step(w.by["m01"], 'b')
			t3 := w.step(w.by["m02"], 'c')
			w.appoint("m01")
			for _, tid := range []string{t1, t2, t3} {
				if w.st.Tasks[tid].Audit == nil && !slices.Contains(w.st.taskParties(w.st.Tasks[tid]),
					w.principal(w.by["m03"])) {
					c.t.Fatalf("%s's accept has no audit", tid)
				}
			}
			w.resetApplied(w.reset(w.founder, 0))
			for _, tid := range []string{t1, t2, t3} {
				if a := w.st.Tasks[tid].Audit; a != nil {
					c.t.Fatalf("%s's audit after the reset: %+v", tid, a)
				}
			}
			if t := w.st.Tasks[t2]; t.Status != "open" || t.Claimant != "" || t.Replay != nil {
				c.t.Fatalf("the auditor worker's step: %+v", t)
			}
			if t := w.st.Tasks[t3]; t.Status != "claimed" || t.Claimant != "m02" || !t.Rebase {
				c.t.Fatalf("the step returned to its worker: %+v", t)
			}
		}},
	}
	for _, seed := range []uint64{1, 2} { // open-public's retract.k 2, then small-trusted's 1
		vs = append(vs, vector{fmt.Sprintf("audit/random audits while members work, seed %d", seed),
			randomAudit(seed)})
	}
	return vs
}

// randomAudit drives a swarm of twelve with three auditors, auditors.permille 600 and an hour to answer, under
// open-public for an odd seed and small-trusted for an even one, through 160 steps a seed picks: tasks created,
// claimed, submitted and reviewed, auditors' agents claiming and submitting, open audits answered pass or fail, the
// role granted and revoked, and the clock moving. After each step no auditor's principal holds a claim or a bid, every
// audit is an accepted task's, one waiting has its draw round ahead of the clock, one open its close_round ahead of it
// and its auditor of no party's principal, and the records count at least the answers and lapses left.
func randomAudit(seed uint64) func(*vctx) {
	return func(c *vctx) {
		r := rand.New(rand.NewPCG(seed, 77))
		preset := "open-public"
		if seed%2 == 0 {
			preset = "small-trusted"
		}
		w := c.auditWorld(12, preset, map[string]any{"auditors": Auditors{Permille: 600, WindowRounds: HourRounds}})
		w.appoint("m09", "m10", "m11")
		pick := func(as []*actor) *actor { return as[r.IntN(len(as))] }
		current := func() []*actor {
			var out []*actor
			for _, a := range append([]*actor{w.founder}, w.m...) {
				if m := w.st.Members[a.id]; !m.Left && !m.Removed {
					out = append(out, a)
				}
			}
			return out
		}
		work := func() {
			var free, claimed, drawn []*Task
			for _, t := range w.st.SortedTasks() {
				switch {
				case t.Status == "open":
					free = append(free, t)
				case t.Status == "claimed" && t.Window == nil:
					claimed = append(claimed, t)
				case t.Status == "submitted" && t.Draw != nil && len(t.Draw.Drawn) > 0:
					drawn = append(drawn, t)
				}
			}
			switch {
			case len(claimed) > 0 && r.IntN(3) > 0:
				t := claimed[r.IntN(len(claimed))]
				_ = w.submitBy(w.by[t.Claimant], t.ID)
			case len(drawn) > 0 && r.IntN(3) > 0:
				t := drawn[r.IntN(len(drawn))]
				by := t.Draw.Drawn[r.IntN(len(t.Draw.Drawn))]
				_ = w.review(w.by[by], t.ID, []string{"accept", "accept", "accept", "send_back"}[r.IntN(4)])
			case len(free) > 0 && r.IntN(4) > 0:
				_ = w.claimBy(pick(current()), free[r.IntN(len(free))].ID)
			default:
				_ = w.apply(w.founder, map[string]any{"oas": "task.create", "title": "work"}, "")
			}
		}
		answer := func() {
			var open []*Task
			for _, t := range w.st.SortedTasks() {
				if t.Audit.open() {
					open = append(open, t)
				}
			}
			if len(open) == 0 {
				return
			}
			t := open[r.IntN(len(open))]
			act := auditAct(t.ID, "pass")
			if r.IntN(3) == 0 {
				act = auditAct(t.ID, "fail", t.Submission.Entry)
			}
			mustOK(c.t, w.apply(w.by[t.Audit.Auditor], act, ""))
		}
		for i := 0; i < 160; i++ {
			switch k := r.IntN(16); {
			case k < 8:
				work()
				work()
			case k < 10:
				answer()
			case k < 11:
				typ := []string{"role.grant", "role.revoke"}[r.IntN(2)]
				id := fmt.Sprintf("m%02d", r.IntN(12))
				by := w.founder
				if typ == "role.revoke" && r.IntN(2) == 0 {
					by = w.by[id]
				}
				_, _ = w.propose(by, typ, grantOf("auditor", id))
			case k < 15:
				w.tickBy(uint64(1 + r.IntN(300)))
			default:
				of := w.auditorPrincipals()
				for _, a := range current() {
					if !of[w.principal(a)] {
						continue
					}
					if err := w.claimBy(a, w.newTask()); err == nil {
						c.t.Fatalf("step %d: an auditor's agent %s claimed", i, a.id)
					}
					break
				}
			}
			w.auditsKept(i)
		}
	}
}

// auditsKept fails unless no auditor's principal holds a claim or a bid, every audit is an accepted task's, one
// waiting has its draw round ahead of the clock, one open its close_round ahead of it and its auditor of no party's
// principal, and the records count at least the answers and lapses left.
func (w *pw) auditsKept(step int) {
	w.t.Helper()
	w.auditorsIdle(step)
	var answered, lapsed uint64
	for _, t := range w.st.SortedTasks() {
		a := t.Audit
		if a == nil {
			continue
		}
		if t.Status != "accepted" {
			w.t.Fatalf("step %d: %s is %s with an audit %+v", step, t.ID, t.Status, a)
		}
		switch {
		case a.waits():
			if a.Round != 0 && a.Round <= w.st.Round {
				w.t.Fatalf("step %d: %s's audit waits past its draw at round %d: %+v", step, t.ID, w.st.Round, a)
			}
		case a.open():
			if a.CloseRound <= w.st.Round || slices.Contains(w.st.taskParties(t), w.st.Members[a.Auditor].Principal) {
				w.t.Fatalf("step %d: %s's open audit at round %d: %+v", step, t.ID, w.st.Round, a)
			}
		case a.Result == "lapsed":
			lapsed++
		default:
			answered++
		}
	}
	var audits, missed uint64
	for _, rec := range w.st.Records {
		audits, missed = audits+rec.Audits, missed+rec.AuditsMissed
	}
	if audits < answered || missed < lapsed {
		w.t.Fatalf("step %d: the records count %d audits and %d missed; %d answered and %d lapsed are left", step,
			audits, missed, answered, lapsed)
	}
}

// TestAudit7Vectors runs the vectors under every profile, and under -race one in four of the default's hand-written
// ones, TestStateVectors45 replaying another one in four of their logs there: CI's property step runs them all without
// it.
func TestAudit7Vectors(t *testing.T) {
	vs := auditVectors()
	for _, p := range profiles() {
		if raceEnabled && p.name != "default" {
			continue
		}
		t.Run(p.name, func(t *testing.T) {
			for i, v := range vs {
				if raceEnabled && (i%4 != 0 || strings.Contains(v.name, "/random ")) {
					continue
				}
				t.Run(v.name, func(t *testing.T) { v.run(&vctx{t: t, p: p}) })
			}
		})
	}
}

// TestAudit7InPlaceMatchesCopies is TestPeople7InPlaceMatchesCopies for the audit vectors: a write auditors7.go makes
// to a task or a record in place, which the undo log can't put back, shows.
func TestAudit7InPlaceMatchesCopies(t *testing.T) {
	if raceEnabled {
		t.Skip("the state machine is single-threaded: CI's property step runs this without -race")
	}
	inPlaceMatchesCopies(t, auditVectors)
}

// TestAudit7Snapshots is TestRetract7Snapshots for the audit vectors, so audits come back from their leaves.
func TestAudit7Snapshots(t *testing.T) {
	if raceEnabled {
		t.Skip("the state machine is single-threaded: CI's property step runs this without -race")
	}
	started, open := vectorSnapshots(t, auditVectors, func(st *State) bool {
		return slices.ContainsFunc(slices.Collect(maps.Values(st.Tasks)), func(t *Task) bool { return t.Audit.open() })
	})
	if open == 0 {
		t.Fatal("no snapshot held an open audit")
	}
	t.Logf("%d snapshots, %d with an open audit", started, open)
}
