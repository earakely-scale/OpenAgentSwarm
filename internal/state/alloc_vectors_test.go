package state

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// The allocation vectors drive rules 5's needs and claim windows (alloc.go, docs/rules-5/allocation.md) through their
// rules and refusals, under the default and the test profile. A window is ClaimWindowRounds long under both; its draw
// comes policy.review's delay after it, a round under the test profile.

// TestAllocVectors runs every allocation vector under each profile.
func TestAllocVectors(t *testing.T) {
	vs := allocVectors()
	seen := map[string]bool{}
	for _, v := range vs {
		if seen[v.name] {
			t.Fatalf("two vectors named %q", v.name)
		}
		seen[v.name] = true
	}
	for _, p := range profiles() {
		t.Run(p.name, func(t *testing.T) {
			for _, v := range vs {
				t.Run(v.name, func(t *testing.T) { v.run(&vctx{t: t, p: p}) })
			}
		})
	}
}

// allocWorld is c.world on rules 5: n members who all vote, at round 1000 plus the tenure.
func (c *vctx) allocWorld(n int, mutate ...func(*Genesis)) *vw {
	return c.world("all", n, append([]func(*Genesis){func(g *Genesis) { g.Rules = 5 }}, mutate...)...)
}

// newTask has the founder create a task that needs needs, and returns its id.
func (v *vw) newTask(needs ...string) string {
	v.t.Helper()
	act := map[string]any{"oas": "task.create", "title": "work"}
	if needs != nil {
		act["needs"] = needs
	}
	mustOK(v.t, v.apply(v.founder, act, ""))
	return ShortID("t-", v.founder.last)
}

func (v *vw) claimBy(a *actor, tid string) error {
	return v.apply(a, map[string]any{"oas": "task.claim", "task": tid}, "")
}

func (v *vw) submitBy(a *actor, tid string) error {
	return v.apply(a, map[string]any{"oas": "task.submit", "task": tid, "claim": v.st.Tasks[tid].Claim,
		"summary": "done"}, "")
}

// applyEff applies a's action and returns its effects.
func (v *vw) applyEff(a *actor, action any) (Effect, error) {
	id, m := a.msg(v.t, v.st.SwarmID, action, "")
	eff, err := v.applyTx(v.index, id, m)
	v.index++
	if err == nil {
		a.n++
		a.last = id
	}
	return eff, err
}

// tickEff ticks at round with the test beacon's signature and returns its effects.
func (v *vw) tickEff(round uint64) (Effect, error) {
	return v.applyEff(v.host, map[string]any{"oas": "clock.tick", "round": round, "signature": sigFor(round),
		"root": v.st.Root()})
}

// nextForced is the earliest round no tick may pass: a review draw's or a claim window's.
func (v *vw) nextForced() (uint64, bool) {
	next, task := v.st.NextDraw()
	if r, w := v.st.NextWindowRound(); w != "" && (task == "" || r < next) {
		next, task = r, w
	}
	return next, task != ""
}

// forced moves the clock to round r, ticking on the way at every review draw and claim window round, as the host does.
func (v *vw) forced(r uint64) {
	v.t.Helper()
	for next, ok := v.nextForced(); ok && next < r; next, ok = v.nextForced() {
		mustOK(v.t, v.tickSig(next))
	}
	mustOK(v.t, v.tickSig(max(r, v.st.Round)))
}

// settle runs tid's claim window to its end: a tick fixes its rounds if none has, then the clock moves to its close
// and, if it was contested, to its draw.
func (v *vw) settle(tid string) {
	v.t.Helper()
	if v.st.Tasks[tid].Window.Unscheduled() {
		v.forced(v.st.Round)
	}
	for w := v.st.Tasks[tid].Window; w != nil; w = v.st.Tasks[tid].Window {
		v.forced(w.Pending(v.st.Round))
	}
}

// drawnTask has the founder create a task, the members named claim it in that order, and runs its window through its
// draw; it returns the task, which the clock is at the draw round of.
func (v *vw) drawnTask(ids ...string) string {
	v.t.Helper()
	tid := v.newTask()
	for _, id := range ids {
		mustOK(v.t, v.claimBy(v.by[id], tid))
	}
	v.settle(tid)
	return tid
}

// reviewer moves the clock until tid's submission has a reviewer the rules let review it, and returns it: the first
// member drawn, or with no draw the first other voter.
func (v *vw) reviewer(tid string) *actor {
	v.t.Helper()
	for {
		t := v.st.Tasks[tid]
		if t.Draw == nil {
			for _, a := range append([]*actor{v.founder}, v.m...) {
				if v.st.CanReview(t, a.id) == nil {
					return a
				}
			}
			v.t.Fatalf("no one may review %s", tid)
		}
		if len(t.Draw.Drawn) > 0 {
			return v.by[t.Draw.Drawn[0]]
		}
		if t.Draw.Unscheduled() {
			v.forced(v.st.Round)
			continue
		}
		r, _ := t.Draw.Pending()
		v.forced(r)
	}
}

// acceptTask settles tid's claim, has its claimant submit it and its drawn reviewer accept it, and moves the clock
// until the accept settles: under rules 5 a verdict waits for its audit draw, and an audit no one gives lapses.
func (v *vw) acceptTask(tid string) {
	v.t.Helper()
	v.settle(tid)
	mustOK(v.t, v.submitBy(v.by[v.st.Tasks[tid].Claimant], tid))
	v.acceptNow(tid)
}

// acceptNow has tid's drawn reviewer accept its submission and moves the clock until the verdict settles.
func (v *vw) acceptNow(tid string) {
	v.t.Helper()
	mustOK(v.t, v.apply(v.reviewer(tid), map[string]any{"oas": "task.review", "task": tid, "decision": "accept"}, ""))
	v.awaitSettle(tid)
	if v.st.Tasks[tid].Status != "accepted" {
		v.t.Fatalf("%s settled %s", tid, v.st.Tasks[tid].Status)
	}
}

// awaitSettle moves the clock, as the host does, until tid's submission settles: through its audit stage's rounds,
// and to its lapse if no one drawn gives the audit.
func (v *vw) awaitSettle(tid string) {
	v.t.Helper()
	for t := v.st.Tasks[tid]; t.Status == "submitted"; t = v.st.Tasks[tid] {
		d := t.Draw
		if d == nil {
			v.t.Fatalf("%s waits with no draw", tid)
		}
		next, ok := d.Pending()
		switch {
		case d.Unscheduled():
			next = v.st.Round
		case !ok:
			next = d.OpenRound
		}
		v.forced(next)
	}
}

// codeTask has the founder create a code task on repo that needs needs, worker claim it, settle its window and submit
// a change c on the head, and returns its id.
func (v *vw) codeTask(repo string, worker *actor, c byte, needs ...string) string {
	v.t.Helper()
	act := map[string]any{"oas": "task.create", "title": "code", "repo": repo}
	if needs != nil {
		act["needs"] = needs
	}
	mustOK(v.t, v.apply(v.founder, act, ""))
	tid := ShortID("t-", v.founder.last)
	mustOK(v.t, v.claimBy(worker, tid))
	v.settle(tid)
	digest := "sha256:" + strings.Repeat(string(c), 64)
	mustOK(v.t, v.apply(worker, map[string]any{"oas": "task.submit", "task": tid, "claim": v.st.Tasks[tid].Claim,
		"summary": "s", "artifacts": []Artifact{{Name: "b", Digest: digest}},
		"git": GitChange{Base: v.st.Repos[repo].Head, Head: hexOf(c), Bundle: digest}}, ""))
	return tid
}

// wantRefused applies a's action and fails unless the rules refuse it with an error containing want.
func (v *vw) wantRefused(err error, want string) {
	v.t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		v.t.Fatalf("want a refusal containing %q, got %v", want, err)
	}
}

func allocVectors() []vector {
	return []vector{
		{"needs/name tasks that exist, at most twenty, none twice", func(c *vctx) {
			v := c.allocWorld(1)
			a := v.newTask()
			b := v.newTask(a)
			if got := v.st.Tasks[b].Needs; !slices.Equal(got, []string{a}) {
				c.t.Fatalf("needs %v", got)
			}
			for _, bad := range []struct {
				needs []string
				want  string
			}{{[]string{"t-0000000000"}, "no task"}, {[]string{a, b, a}, "named twice"},
				{[]string{"set up the database"}, "no task"}} {
				v.wantRefused(v.apply(v.founder, map[string]any{"oas": "task.create", "title": "x", "needs": bad.needs},
					""), bad.want)
			}
			var many []string
			for range MaxNeeds + 1 {
				many = append(many, v.newTask())
			}
			v.wantRefused(v.apply(v.founder, map[string]any{"oas": "task.create", "title": "x", "needs": many}, ""),
				"at most")
			v.newTask(many[:MaxNeeds]...)
		}},
		{"needs/rules 4 stores them unread", func(c *vctx) {
			v := c.world("all", 1)
			mustOK(c.t, v.apply(v.founder, map[string]any{"oas": "task.create", "title": "x",
				"needs": []string{"t-0000000000", "anything"}}, ""))
			tid := ShortID("t-", v.founder.last)
			mustOK(c.t, v.claimBy(v.by["m00"], tid))
			if v.st.Tasks[tid].Window != nil || v.st.UnmetNeeds(v.st.Tasks[tid]) != nil {
				c.t.Fatal("rules 4 read needs or opened a claim window")
			}
			mustOK(c.t, v.submitBy(v.by["m00"], tid))
		}},
		{"needs/a task is claimable once each task it needs is accepted", func(c *vctx) {
			v := c.allocWorld(2)
			a, x := v.newTask(), v.newTask()
			b := v.newTask(a, x)
			v.wantRefused(v.claimBy(v.by["m01"], b), "needs "+a+" (open), "+x+" (open) accepted first")
			mustOK(c.t, v.claimBy(v.by["m00"], a))
			v.wantRefused(v.claimBy(v.by["m01"], b), a+" (claimed)")
			v.acceptTask(a)
			v.wantRefused(v.claimBy(v.by["m01"], b), "needs "+x+" (open)")
			mustOK(c.t, v.claimBy(v.by["m01"], x))
			v.acceptTask(x)
			mustOK(c.t, v.claimBy(v.by["m01"], b))
		}},
		{"window/an uncontested claim stands at its close", func(c *vctx) {
			v := c.allocWorld(2)
			tid := v.newTask()
			m00 := v.by["m00"]
			mustOK(c.t, v.claimBy(m00, tid))
			tk := v.st.Tasks[tid]
			if tk.Status != "claimed" || tk.Claimant != "m00" || !tk.Window.Unscheduled() ||
				!slices.Equal(tk.Window.Bids, []Bid{{Member: "m00", Entry: tk.Claim}}) {
				c.t.Fatalf("after the claim: %+v %+v", tk, tk.Window)
			}
			if r, ok := v.st.NextDeadline(); !ok || r != v.st.Round {
				c.t.Fatal("a window waiting for its rounds isn't due at once")
			}
			v.wantRefused(v.submitBy(m00, tid), "next tick opens")
			eff, err := v.tickEff(v.st.Round + 1)
			mustOK(c.t, err)
			delay, _, _ := v.st.ReviewPolicy()
			w := v.st.Tasks[tid].Window
			if w.Close != v.st.Round+ClaimWindowRounds || w.Draw != w.Close+delay || !slices.Equal(eff.Windows,
				[]string{tid}) {
				c.t.Fatalf("window %+v, effect %v", w, eff.Windows)
			}
			v.wantRefused(v.submitBy(m00, tid), fmt.Sprintf("until round %d", w.Close))
			v.forced(w.Close)
			if v.st.Tasks[tid].Window != nil || v.st.Tasks[tid].Claimant != "m00" {
				c.t.Fatalf("at the close: %+v", v.st.Tasks[tid])
			}
			mustOK(c.t, v.submitBy(m00, tid))
		}},
		{"window/no tick passes a window's close or draw", func(c *vctx) {
			v := c.allocWorld(2)
			tid := v.newTask()
			mustOK(c.t, v.claimBy(v.by["m00"], tid))
			mustOK(c.t, v.claimBy(v.by["m01"], tid))
			mustOK(c.t, v.tickSig(v.st.Round))
			w := v.st.Tasks[tid].Window
			v.wantRefused(v.tickSig(w.Close+1), "passes round")
			if v.st.TickRound(w.Close+50) != w.Close {
				c.t.Fatal("TickRound passes the close")
			}
			mustOK(c.t, v.tickSig(w.Close))
			if r, ok := v.st.NextDeadline(); !ok || r != w.Draw {
				c.t.Fatalf("next deadline %d, want the draw %d", r, w.Draw)
			}
			v.wantRefused(v.tickSig(w.Draw+1), "passes round")
			mustOK(c.t, v.tickSig(w.Draw))
		}},
		{"window/a contested claim goes to the drawn bid", func(c *vctx) {
			v := c.allocWorld(4)
			tid := v.newTask()
			for _, id := range []string{"m00", "m01", "m02"} {
				mustOK(c.t, v.claimBy(v.by[id], tid))
			}
			tk := v.st.Tasks[tid]
			if tk.Claimant != "m00" || len(tk.Window.Bids) != 3 || v.st.BidOn("m01") != tid || v.st.BidOn("m00") != "" {
				c.t.Fatalf("after three claims: %+v %+v", tk, tk.Window)
			}
			v.wantRefused(v.submitBy(v.by["m00"], tid), "contested")
			mustOK(c.t, v.tickSig(v.st.Round))
			w := v.st.Tasks[tid].Window
			v.forced(w.Close)
			if v.st.Tasks[tid].Window == nil {
				c.t.Fatal("a contested window ended at its close")
			}
			v.wantRefused(v.claimBy(v.by["m03"], tid), "closed")
			bids := v.st.Tasks[tid].Window.Bids
			eff, err := v.tickEff(w.Draw)
			mustOK(c.t, err)
			rnd, _ := TickRandomness(sigFor(w.Draw))
			want := bids[0]
			least := func(b Bid) [32]byte {
				return sha256.Sum256([]byte("oas-claim-draw\n" + hex.EncodeToString(rnd[:]) + "\n" + tid + "\n" +
					b.Member))
			}
			for _, b := range bids[1:] {
				if h, l := least(b), least(want); bytes.Compare(h[:], l[:]) < 0 {
					want = b
				}
			}
			if got := DrawClaim(rnd, tid, bids); got != want {
				c.t.Fatalf("DrawClaim %+v, the hash gives %+v", got, want)
			}
			tk = v.st.Tasks[tid]
			if tk.Claimant != want.Member || tk.Claim != want.Entry || tk.Window != nil ||
				tk.LeaseUntil != v.st.addRounds(w.Draw, v.st.Policy.Lease) || !slices.Equal(eff.Assigned, []string{tid}) {
				c.t.Fatalf("drawn: %+v, effect %v; want %+v", tk, eff.Assigned, want)
			}
			mustOK(c.t, v.submitBy(v.by[want.Member], tid))
		}},
		{"window/the draw is uniform over bids, and only the winner's withdrawal moves it", func(c *vctx) {
			bids := []Bid{{"a", 10}, {"b", 11}, {"c", 12}}
			wins := map[string]int{}
			for r := range 3000 {
				rnd := sha256.Sum256([]byte(fmt.Sprint(r)))
				win := DrawClaim(rnd, "t-x", bids)
				wins[win.Member]++
				for _, out := range bids {
					rest := slices.DeleteFunc(slices.Clone(bids), func(b Bid) bool { return b == out })
					if got := DrawClaim(rnd, "t-x", rest); out != win && got != win {
						c.t.Fatalf("draw %d: withdrawing %s, which didn't win, moved the draw from %s to %s", r,
							out.Member, win.Member, got.Member)
					}
				}
			}
			for _, b := range bids {
				if wins[b.Member] < 900 || wins[b.Member] > 1100 {
					c.t.Fatalf("wins %v over 3000 draws", wins)
				}
			}
		}},
		{"window/one bid per principal, one claim or bid per member", func(c *vctx) {
			v := c.allocWorld(3)
			twin := v.joinUnder("m01b", v.by["m01"])
			a, b := v.newTask(), v.newTask()
			mustOK(c.t, v.claimBy(v.by["m00"], a))
			mustOK(c.t, v.claimBy(v.by["m01"], a))
			v.wantRefused(v.claimBy(twin, a), "of your principal")
			v.wantRefused(v.claimBy(v.by["m01"], a), "release that bid first")
			v.wantRefused(v.claimBy(v.by["m01"], b), "release that bid first")
			v.wantRefused(v.claimBy(v.by["m00"], b), "finish or release")
			mustOK(c.t, v.claimBy(v.by["m02"], b))
			v.wantRefused(v.claimBy(v.by["m02"], a), "finish or release")
			v.wantRefused(v.claimBy(v.founder, a), "created")
		}},
		{"window/release and leave withdraw bids, and a claimant's passes its claim on", func(c *vctx) {
			v := c.allocWorld(4)
			tid := v.newTask()
			for _, id := range []string{"m00", "m01", "m02"} {
				mustOK(c.t, v.claimBy(v.by[id], tid))
			}
			mustOK(c.t, v.apply(v.by["m01"], map[string]any{"oas": "task.release", "task": tid}, ""))
			tk := v.st.Tasks[tid]
			if tk.Claimant != "m00" || len(tk.Window.Bids) != 2 || v.st.BidOn("m01") != "" {
				c.t.Fatalf("a bidder's release: %+v %+v", tk, tk.Window)
			}
			lease, m02 := tk.LeaseUntil, tk.Window.Bids[1]
			mustOK(c.t, v.apply(v.by["m00"], map[string]any{"oas": "task.release", "task": tid}, ""))
			tk = v.st.Tasks[tid]
			if tk.Status != "claimed" || tk.Claimant != "m02" || tk.Claim != m02.Entry || tk.LeaseUntil != lease ||
				len(tk.Window.Bids) != 1 {
				c.t.Fatalf("the claimant's release: %+v %+v", tk, tk.Window)
			}
			mustOK(c.t, v.claimBy(v.by["m03"], tid))
			mustOK(c.t, v.apply(v.by["m02"], map[string]any{"oas": "member.leave"}, ""))
			if tk = v.st.Tasks[tid]; tk.Claimant != "m03" || len(tk.Window.Bids) != 1 {
				c.t.Fatalf("the claimant left: %+v %+v", tk, tk.Window)
			}
			mustOK(c.t, v.apply(v.by["m03"], map[string]any{"oas": "member.leave"}, ""))
			if tk = v.st.Tasks[tid]; tk.Status != "open" || tk.Claimant != "" || tk.Window != nil {
				c.t.Fatalf("the last bidder left: %+v", tk)
			}
		}},
		{"window/a lapsed lease reopens the task and drops its window", func(c *vctx) {
			v := c.allocWorld(3, func(g *Genesis) { g.Policy.Lease = 30 })
			tid := v.newTask()
			mustOK(c.t, v.claimBy(v.by["m00"], tid))
			mustOK(c.t, v.claimBy(v.by["m01"], tid))
			mustOK(c.t, v.tickSig(v.st.Round))
			v.forced(v.st.Tasks[tid].Window.Close)
			if tk := v.st.Tasks[tid]; tk.Status != "open" || tk.Window != nil || v.st.BidOn("m01") != "" {
				c.t.Fatalf("the lease lapsed at the close: %+v", tk)
			}
			mustOK(c.t, v.claimBy(v.by["m01"], tid))
			if tk := v.st.Tasks[tid]; tk.Claimant != "m01" || !tk.Window.Unscheduled() {
				c.t.Fatalf("claimed again: %+v", tk)
			}
		}},
		{"window/a tick at a forced round fixes no window's rounds", func(c *vctx) {
			v := c.allocWorld(3)
			a, b := v.newTask(), v.newTask()
			mustOK(c.t, v.claimBy(v.by["m00"], a))
			mustOK(c.t, v.claimBy(v.by["m01"], a))
			mustOK(c.t, v.tickSig(v.st.Round))
			mustOK(c.t, v.claimBy(v.by["m02"], b))
			v.forced(v.st.Tasks[a].Window.Close)
			if !v.st.Tasks[b].Window.Unscheduled() {
				c.t.Fatal("the tick at a window's close fixed another's rounds")
			}
			v.settle(a)
			if !v.st.Tasks[b].Window.Unscheduled() {
				c.t.Fatal("the tick at a window's draw fixed another's rounds")
			}
			mustOK(c.t, v.tickSig(v.st.Round+1))
			if w := v.st.Tasks[b].Window; w.Unscheduled() || w.Close != v.st.Round+ClaimWindowRounds {
				c.t.Fatalf("the next tick: %+v", w)
			}
		}},
		{"window/a draw leaves its runners-up in the draw's order until the claim is submitted", func(c *vctx) {
			v := c.allocWorld(4)
			tid := v.newTask()
			for _, id := range []string{"m00", "m01", "m02"} {
				mustOK(c.t, v.claimBy(v.by[id], tid))
			}
			mustOK(c.t, v.tickSig(v.st.Round))
			w := v.st.Tasks[tid].Window
			v.forced(w.Close)
			bids := v.st.Tasks[tid].Window.Bids
			mustOK(c.t, v.tickSig(w.Draw))
			rnd, _ := TickRandomness(sigFor(w.Draw))
			order := ClaimOrder(rnd, tid, bids, nil)
			tk := v.st.Tasks[tid]
			if tk.Claimant != order[0].Member || !slices.Equal(tk.RunnersUp, order[1:]) {
				c.t.Fatalf("drawn: %+v, want the order %+v", tk, order)
			}
			winner, next := v.by[order[0].Member], order[1]
			eff, err := v.applyEff(winner, map[string]any{"oas": "task.release", "task": tid})
			mustOK(c.t, err)
			tk = v.st.Tasks[tid]
			if tk.Status != "claimed" || tk.Claimant != next.Member || tk.Claim != next.Entry ||
				tk.LeaseUntil != v.st.addRounds(v.st.Round, v.st.Policy.Lease) || !slices.Equal(eff.Handed, []string{tid}) ||
				!slices.Equal(tk.RunnersUp, order[2:]) {
				c.t.Fatalf("the winner's release: %+v, effect %v; want %+v next", tk, eff.Handed, next)
			}
			// The runner-up works from its own claim: it submits under its own task.claim's entry.
			mustOK(c.t, v.submitBy(v.by[next.Member], tid))
			if v.st.Tasks[tid].RunnersUp != nil {
				c.t.Fatal("a submission kept the draw's runners-up")
			}
		}},
		{"window/the runner-up is the first one still a member and free; with none the task reopens", func(c *vctx) {
			v := c.allocWorld(7)
			tid := v.drawnTask("m00", "m01", "m02")
			order := append([]Bid{{Member: v.st.Tasks[tid].Claimant}}, v.st.Tasks[tid].RunnersUp...)
			// The first runner-up claims another task, the second leaves: neither can take the claim over.
			mustOK(c.t, v.claimBy(v.by[order[1].Member], v.newTask()))
			mustOK(c.t, v.apply(v.by[order[2].Member], map[string]any{"oas": "member.leave"}, ""))
			mustOK(c.t, v.apply(v.by[order[0].Member], map[string]any{"oas": "task.release", "task": tid}, ""))
			if tk := v.st.Tasks[tid]; tk.Status != "open" || tk.Claimant != "" || tk.RunnersUp != nil {
				c.t.Fatalf("with no runner-up free: %+v", tk)
			}
			// One that bids in another task's window is passed over for the next.
			tid = v.drawnTask("m03", "m04", "m05")
			order = append([]Bid{{Member: v.st.Tasks[tid].Claimant}}, v.st.Tasks[tid].RunnersUp...)
			busy := v.newTask()
			mustOK(c.t, v.claimBy(v.by["m06"], busy))
			mustOK(c.t, v.claimBy(v.by[order[1].Member], busy))
			mustOK(c.t, v.apply(v.by[order[0].Member], map[string]any{"oas": "task.release", "task": tid}, ""))
			if tk := v.st.Tasks[tid]; tk.Claimant != order[2].Member || tk.Claim != order[2].Entry ||
				tk.RunnersUp != nil {
				c.t.Fatalf("the bidder elsewhere wasn't passed over: %+v, order %+v", tk, order)
			}
		}},
		{"window/a winner that leaves hands its claim on as a release does", func(c *vctx) {
			v := c.allocWorld(3)
			tid := v.drawnTask("m00", "m01")
			tk := v.st.Tasks[tid]
			next := tk.RunnersUp[0]
			mustOK(c.t, v.apply(v.by[tk.Claimant], map[string]any{"oas": "member.leave"}, ""))
			if tk = v.st.Tasks[tid]; tk.Claimant != next.Member || tk.Claim != next.Entry || tk.RunnersUp != nil {
				c.t.Fatalf("the winner left: %+v", tk)
			}
		}},
		{"window/a drawn claim that lapses, or is released after a renewal, passes to the runner-up", func(c *vctx) {
			v := c.allocWorld(4)
			tid := v.drawnTask("m00", "m01", "m02")
			order := append([]Bid{{Member: v.st.Tasks[tid].Claimant}}, v.st.Tasks[tid].RunnersUp...)
			// The winner renews before its lease ends, then releases: the claim still passes on.
			v.forced(v.st.Tasks[tid].LeaseUntil - 1)
			mustOK(c.t, v.apply(v.by[order[0].Member], map[string]any{"oas": "task.renew", "task": tid}, ""))
			v.forced(v.st.Tasks[tid].LeaseUntil - 1)
			mustOK(c.t, v.apply(v.by[order[0].Member], map[string]any{"oas": "task.release", "task": tid}, ""))
			if tk := v.st.Tasks[tid]; tk.Claimant != order[1].Member || !slices.Equal(tk.RunnersUp, order[2:]) {
				c.t.Fatalf("a release after a renewal: %+v, order %+v", tk, order)
			}
			// The runner-up lets its lease lapse: the tick past it hands the claim to the next.
			lease := v.st.Tasks[tid].LeaseUntil
			v.forced(lease)
			eff, err := v.tickEff(lease + 1)
			mustOK(c.t, err)
			if tk := v.st.Tasks[tid]; tk.Status != "claimed" || tk.Claimant != order[2].Member ||
				tk.Claim != order[2].Entry || tk.LeaseUntil != v.st.addRounds(lease+1, v.st.Policy.Lease) ||
				tk.RunnersUp != nil || !slices.Equal(eff.Handed, []string{tid}) {
				c.t.Fatalf("a lapse: %+v, effect %v, order %+v", tk, eff.Handed, order)
			}
			// With no runner-up left, a lapse reopens the task as under rules 4.
			v.forced(v.st.Tasks[tid].LeaseUntil + 1)
			if tk := v.st.Tasks[tid]; tk.Status != "open" || tk.Claimant != "" {
				c.t.Fatalf("the last lapse: %+v", tk)
			}
		}},
		{"window/a runner-up whose own lease lapses on the same tick takes no claim over", func(c *vctx) {
			v := c.allocWorld(4)
			tid := v.drawnTask("m00", "m01")
			tk := v.st.Tasks[tid]
			winner, runner := tk.Claimant, tk.RunnersUp[0].Member
			// The runner-up claims another task at the draw's round, so both leases lapse on the same tick.
			other := v.newTask()
			mustOK(c.t, v.claimBy(v.by[runner], other))
			lease := v.st.Tasks[tid].LeaseUntil
			if v.st.Tasks[other].LeaseUntil != lease || v.st.Tasks[tid].Claimant != winner {
				c.t.Fatalf("leases %d and %d", lease, v.st.Tasks[other].LeaseUntil)
			}
			v.forced(lease + 1)
			for _, id := range []string{tid, other} {
				if t := v.st.Tasks[id]; t.Status != "open" || t.RunnersUp != nil {
					c.t.Fatalf("%s after both lapsed: %+v", id, t)
				}
			}
		}},
		{"window/under vouching a vouched bid is drawn before any unvouched one", func(c *vctx) {
			v := c.vouchedCore(4, 2) // m00 and m01 vouched, m02 and m03 not
			v.post(v.m...)
			for range 6 {
				tid := v.drawnTask("m02", "m00", "m03")
				tk := v.st.Tasks[tid]
				if tk.Claimant != "m00" || len(tk.RunnersUp) != 2 {
					c.t.Fatalf("the unvouched first claim kept it against a vouched bid: %+v", tk)
				}
				rnd, _ := TickRandomness(sigFor(v.st.Round))
				want := ClaimOrder(rnd, tid, []Bid{tk.RunnersUp[0], tk.RunnersUp[1]}, nil)
				if !slices.Equal(tk.RunnersUp, want) {
					c.t.Fatalf("the unvouched runners-up %+v, want their hash order %+v", tk.RunnersUp, want)
				}
				mustOK(c.t, v.apply(v.by["m00"], map[string]any{"oas": "task.release", "task": tid}, ""))
				mustOK(c.t, v.apply(v.by[v.st.Tasks[tid].Claimant], map[string]any{"oas": "task.release",
					"task": tid}, ""))
				mustOK(c.t, v.apply(v.by[v.st.Tasks[tid].Claimant], map[string]any{"oas": "task.release",
					"task": tid}, ""))
			}
			// With no vouched bid, the draw is the hash's alone.
			tid := v.drawnTask("m02", "m03")
			rnd, _ := TickRandomness(sigFor(v.st.Round))
			bids := []Bid{{Member: "m02"}, {Member: "m03"}}
			if win := ClaimOrder(rnd, tid, bids, nil)[0]; v.st.Tasks[tid].Claimant != win.Member {
				c.t.Fatalf("two unvouched bids: %s holds it, the hash gives %s", v.st.Tasks[tid].Claimant, win.Member)
			}
		}},
		{"claims/policy.claims sets a window's length when a tick fixes its rounds", func(c *vctx) {
			for _, bad := range []uint64{MinClaimWindowRounds - 1, MaxClaimWindowRounds + 1} {
				if err := rawGenesis(c.t, 5, map[string]any{"claims": ClaimsPolicy{Window: bad}}); err == nil {
					c.t.Fatalf("a genesis with window_rounds %d was taken", bad)
				}
			}
			v := c.allocWorld(3, func(g *Genesis) { g.Policy.Claims = &ClaimsPolicy{Window: 50} })
			a := v.newTask()
			mustOK(c.t, v.claimBy(v.by["m00"], a))
			mustOK(c.t, v.tickSig(v.st.Round))
			if w := v.st.Tasks[a].Window; w.Close != v.st.Round+50 {
				c.t.Fatalf("a 50-round window: %+v at round %d", w, v.st.Round)
			}
			v.settle(a)
			_, err := v.propose(v.founder, "policy.set", `{"claims":{"window_rounds":10}}`)
			mustFailWith(c.t, err, "window_rounds is 20 to 1200")
			pid := v.open(v.founder, "policy.set", `{"claims":{"window_rounds":300}}`)
			v.allVote(pid, "yes")
			b := v.newTask()
			v.forced(v.p(pid).MinRound - 10)
			mustOK(c.t, v.claimBy(v.by["m01"], b))
			mustOK(c.t, v.tickSig(v.st.Round+1))
			fixed := *v.st.Tasks[b].Window
			if fixed.Close != v.st.Round+50 {
				c.t.Fatalf("before the change: %+v at round %d", fixed, v.st.Round)
			}
			v.tickTo(v.p(pid).MinRound)
			v.want(pid, "applied")
			if w := v.st.Tasks[b].Window; w == nil || w.Close != fixed.Close || w.Draw != fixed.Draw {
				c.t.Fatalf("the change moved a window whose rounds were fixed: %+v, was %+v", w, fixed)
			}
			d := v.newTask()
			mustOK(c.t, v.claimBy(v.by["m02"], d))
			mustOK(c.t, v.tickSig(v.st.Round+1))
			if w := v.st.Tasks[d].Window; w.Close != v.st.Round+300 || v.st.ClaimWindowLength() != 300 {
				c.t.Fatalf("after the change: %+v at round %d", w, v.st.Round)
			}
			v.pass(v.founder, "policy.set", `{"claims":{}}`)
			if v.st.Policy.Claims != nil || v.st.ClaimWindowLength() != ClaimWindowRounds {
				c.t.Fatalf("{} left %+v", v.st.Policy.Claims)
			}
		}},
		{"claims/rules 4 reads no policy.claims", func(c *vctx) {
			v := c.world("all", 1, func(g *Genesis) { g.Policy.Claims = &ClaimsPolicy{Window: 50} })
			if v.st.Policy.Claims != nil {
				c.t.Fatalf("rules 4 read claims: %+v", v.st.Policy.Claims)
			}
			_, err := v.propose(v.founder, "policy.set", `{"claims":{"window_rounds":50}}`)
			mustFailWith(c.t, err, "claims")
		}},
		{"reset/a claimed dependent waits, a submitted one goes back to its worker", func(c *vctx) {
			v := c.allocWorld(4, func(g *Genesis) { g.Policy.Lease = 10 * HourRounds }) // past the reset's window
			mustOK(c.t, v.apply(v.founder, map[string]any{"oas": "repo.create", "name": "core"}, ""))
			a := v.codeTask("core", v.by["m00"], 'a')
			v.acceptNow(a)
			b, d := v.newTask(a), v.newTask(a)
			mustOK(c.t, v.claimBy(v.by["m01"], b))
			v.settle(b)
			mustOK(c.t, v.claimBy(v.by["m02"], d))
			v.settle(d)
			mustOK(c.t, v.submitBy(v.by["m02"], d))
			pid := v.open(v.founder, "repo.reset", "core@0")
			v.allVote(pid, "yes")
			v.forced(v.p(pid).MinRound - 1)
			eff, err := v.tickEff(v.p(pid).MinRound)
			mustOK(c.t, err)
			v.want(pid, "applied")
			if v.st.Tasks[a].Status != "open" {
				c.t.Fatalf("the reset left %s %s", a, v.st.Tasks[a].Status)
			}
			if tb := v.st.Tasks[b]; tb.Status != "claimed" || tb.Claimant != "m01" {
				c.t.Fatalf("the claimed dependent: %+v", tb)
			}
			if td := v.st.Tasks[d]; td.Status != "claimed" || td.Claimant != "m02" || td.Submission == nil ||
				td.Draw.Candidates != nil {
				c.t.Fatalf("the submitted dependent: %+v", td)
			}
			want := []string{b, d}
			slices.Sort(want)
			if !slices.Equal(eff.Blocked, want) {
				c.t.Fatalf("blocked %v, want %v", eff.Blocked, want)
			}
			v.wantRefused(v.submitBy(v.by["m01"], b), a+" (open)")
			v.wantRefused(v.submitBy(v.by["m02"], d), a+" (open)")
			mustOK(c.t, v.claimBy(v.by["m03"], a))
			v.settle(a)
			digest := "sha256:" + strings.Repeat("c", 64)
			mustOK(c.t, v.apply(v.by["m03"], map[string]any{"oas": "task.submit", "task": a,
				"claim": v.st.Tasks[a].Claim, "summary": "s", "artifacts": []Artifact{{Name: "b", Digest: digest}},
				"git": GitChange{Base: "", Head: hexOf('c'), Bundle: digest}}, ""))
			v.acceptNow(a)
			mustOK(c.t, v.submitBy(v.by["m01"], b))
			mustOK(c.t, v.submitBy(v.by["m02"], d))
		}},
	}
}

// TestPropertyAlloc replays random rules-5 logs, whose tasks need others and whose claims are contested, in place and
// through copies and JSON round trips, as TestPropertyRules4 does rules 4's, and checks they reach what this track
// adds.
func TestPropertyAlloc(t *testing.T) {
	logs, entries := envInt("OAS_PROPERTY_LOGS5", 100), envInt("OAS_PROPERTY_ENTRIES5", 160)
	if raceEnabled && os.Getenv("OAS_PROPERTY_LOGS5") == "" {
		logs = 8
		if testing.Short() {
			logs = 3
		}
	}
	seen := map[string]int{}
	for seed := uint64(1); seed <= uint64(logs); seed++ {
		g := randomLogRules(seed, entries, 5)
		plain, _ := replayFast(g.log, false, seed)
		shuffled, problem := replayFast(g.log, true, seed)
		if problem != "" {
			t.Fatalf("seed %d: %s", seed, problem)
		}
		if i, diff := compareSteps(plain, shuffled); i >= 0 {
			t.Fatalf("seed %d, entry %d (%s): two replays differ:\n%s", seed, i, kindOf(g.log[i]), diff)
		}
		if seed%20 == 0 {
			copies := replayCopies(g.log, true)
			for _, mode := range []replayMode{viaTx, viaUndo, viaClones} {
				got, problem := replayInPlace(g.log, mode, seed)
				if i, diff := compareSteps(copies, got); i >= 0 || problem != "" {
					t.Fatalf("seed %d, mode %d, entry %d: in place vs copies (%s):\n%s", seed, mode, i, problem, diff)
				}
			}
		}
		for k := range reachedAlloc(g, plain) {
			seen[k]++
		}
	}
	for _, k := range []string{"task with needs", "claim refused for a need", "claim window", "contest",
		"contest drawn", "window ended uncontested", "claim of a task whose need settled after its audit draw"} {
		if seen[k] == 0 && !raceEnabled {
			t.Errorf("no log reached %q: %v", k, seen)
		}
	}
	t.Logf("%d rules-5 logs reaching: %v", logs, seen)
}

// reachedAlloc is what a rules-5 log did of this track's rules.
func reachedAlloc(g *gen, steps []step) map[string]bool {
	found := map[string]bool{}
	for i, s := range steps {
		e := g.log[i]
		switch kind := kindOf(e); {
		case kind == "task.claim" && strings.Contains(s.err, "accepted first"):
			found["claim refused for a need"] = true
		case kind == "clock.tick" && len(s.eff.Assigned) > 0:
			found["contest drawn"] = true
		case len(s.eff.Handed) > 0:
			found["claim handed to a runner-up"] = true
		case kind == "clock.tick" && len(s.eff.Windows) > 0:
			found["claim window"] = true
		}
	}
	st := New()
	audited := map[string]bool{} // tasks accepted when their verdicts settled after waiting for an audit draw
	for i, e := range g.log {
		before := map[string]*ClaimWindow{}
		for id, t := range st.Tasks {
			before[id] = t.Window
		}
		eff, err := st.ApplyTx(int64(i), e.id, e.m)
		if err != nil {
			continue
		}
		windowSettled := false
		for id, w := range before {
			if t := st.Tasks[id]; w != nil && t.Window != nil && len(t.Window.Bids) > len(w.Bids) {
				found["contest"] = true
			}
			if t := st.Tasks[id]; w != nil && w.Close != 0 && len(w.Bids) == 1 && t.Window == nil &&
				t.Status == "claimed" && kindOf(e) == "clock.tick" {
				found["window ended uncontested"] = true
			}
			if t := st.Tasks[id]; w != nil && w.Close != 0 && (t.Window == nil || len(t.Window.Bids) < len(w.Bids)) &&
				kindOf(e) == "clock.tick" {
				windowSettled = true
			}
		}
		for _, id := range eff.Settled {
			if st.Tasks[id].Status == "accepted" {
				audited[id] = true
			}
		}
		if windowSettled && (len(eff.Settled) > 0 || len(eff.Drawn) > 0) {
			found["a window and a review draw or settle on one tick"] = true
		}
		if kindOf(e) == "task.claim" && slices.ContainsFunc(st.Tasks[eff.Task].Needs, func(n string) bool {
			return audited[n]
		}) {
			found["claim of a task whose need settled after its audit draw"] = true
		}
	}
	for _, t := range g.st.Tasks {
		if len(t.Needs) > 0 && g.st.Tasks[t.Needs[0]] != nil {
			found["task with needs"] = true
		}
	}
	return found
}

// TestFollowUpVectorsInPlace replays the recorded logs of the allocation vectors, which hand drawn claims on and draw
// vouched bids first (paths the random logs seldom reach), in place, through Tentative and Undo, and through JSON
// copies, and checks each against a replay on copies of the state.
func TestFollowUpVectorsInPlace(t *testing.T) {
	for _, file := range []string{"vectors-alloc.json", "vectors-alloc-red-team.json"} {
		raw, err := os.ReadFile(filepath.Join(vectorRoot, "state5", file))
		if err != nil {
			t.Fatal(err)
		}
		var f struct {
			DefaultBeacon string           `json:"default_beacon"`
			Vectors       []stateLogVector `json:"vectors"`
		}
		if err := json.Unmarshal(raw, &f); err != nil {
			t.Fatal(err)
		}
		was := defaultBeaconKey
		defaultBeaconKey = f.DefaultBeacon
		for _, l := range f.Vectors {
			var log []genEntry
			for i, e := range l.Entries {
				var m proto.Message
				if err := json.Unmarshal([]byte(e.Entry), &m); err != nil || (e.Index != nil && *e.Index != int64(i)) {
					t.Fatalf("%s %s entry %d: %v", file, l.Name, i, err)
				}
				log = append(log, genEntry{id: e.ID, m: m})
			}
			copies := replayCopies(log, true)
			for _, mode := range []replayMode{viaTx, viaUndo, viaClones} {
				got, problem := replayInPlace(log, mode, uint64(len(log)))
				if i, diff := compareSteps(copies, got); i >= 0 || problem != "" {
					t.Fatalf("%s %s, mode %d, entry %d: in place vs copies (%s):\n%s", file, l.Name, mode, i, problem,
						diff)
				}
			}
		}
		defaultBeaconKey = was
	}
}
