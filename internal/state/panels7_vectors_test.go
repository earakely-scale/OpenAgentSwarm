package state

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"math/big"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// Rules 7's panels (panels7.go): the vectors here open panel cases under panel and panel+jurors, the candidates fixed
// as a case opens, the tick that fixes its first draw, the draw at that round and no tick past it, each seat by
// drand's randomness, seats redrawn when their members don't vote within window_rounds and kept when no candidate is
// left, a panel drawn from fewer candidates than its seats and one that can't pass refused, a seat struck by a removal
// and drawn again with its place in N kept, a drawn member seated as a juror and unseated, a candidate seated as one
// before the draw, a panel+jurors case with no panel and one too small to open, recusal and a delegation on a panel
// case, a first draw after a long delay, none at or after max_round, and random panel cases.
// vectors45_test.go writes their logs to conformance/state7/panels/.

// panelGov is a governance.set value of the base with a panel of five deciding alone, by majority, a case's window
// caseWindow and one refiling a day, extra's knobs over those.
func panelGov(extra map[string]any) string {
	set := map[string]any{"adjudicator": adjPanel, "panel": 5, "rule": ruleMajority, "window": caseWindow,
		"refile": map[string]any{"max": 1, "rounds": DayRounds}}
	maps.Copy(set, extra)
	return gov("base", set)
}

// panelWorld is jurorWorld(n) under panelGov(extra), everyone having posted since, so that no one is dormant.
func (c *vctx) panelWorld(n int, extra map[string]any, mutate ...func(*Genesis)) *pw {
	c.t.Helper()
	w := c.jurorWorld(n, mutate...)
	w.govern(panelGov(extra))
	w.posted()
	return w
}

// designReview fixes policy.review at the design's delay and window under every profile, for a vector whose cases
// must outlast a panel's window.
func designReview(g *Genesis) {
	g.Policy.Review = &ReviewPolicy{Delay: DefaultReviewDelay, Window: DefaultReviewWindow}
}

// posted has the founder and every current member post.
func (w *pw) posted() {
	w.t.Helper()
	for _, a := range append([]*actor{w.founder}, w.m...) {
		if m := w.st.Members[a.id]; !m.Left && !m.Removed {
			w.post(a)
		}
	}
}

// panelOf is case pid's panel, which it must have.
func (w *pw) panelOf(pid string) *CasePanel {
	w.t.Helper()
	c := w.p(pid).Panel
	if c == nil {
		w.t.Fatalf("case %s has no panel", pid)
	}
	return c
}

// schedule ticks once, the tick that fixes case pid's panel's first draw, and returns its round.
func (w *pw) schedule(pid string) uint64 {
	w.t.Helper()
	mustOK(w.t, w.tick(w.st.Round+1))
	return w.panelOf(pid).Round
}

// expectDraw is case pid's panel's members and those passed over after a draw at round of the seats waiting, apart
// from the rules: each seat in order, from the candidates left, sorted (not drawn, not passed over, current and of no
// juror's principal), its member, if it had one, passed over.
func (w *pw) expectDraw(pid string, round uint64, waiting ...int) (drawn, passed []string) {
	w.t.Helper()
	c := w.panelOf(pid)
	drawn, passed = slices.Clone(c.Drawn), slices.Clone(c.Passed)
	if drawn == nil {
		drawn = make([]string, c.Seats)
	}
	rnd, err := TickRandomness(sigFor(round))
	mustOK(w.t, err)
	for _, k := range waiting {
		var left []string
		for _, a := range c.Candidates {
			m := w.st.Members[a]
			if !slices.Contains(drawn, a) && !slices.Contains(passed, a) && !m.Left && !m.Removed &&
				!w.st.juror(m.Principal) {
				left = append(left, a)
			}
		}
		if len(left) == 0 {
			break
		}
		if old := drawn[k-1]; old != "" {
			passed = append(passed, old)
		}
		drawn[k-1] = DrawPanelSeat(rnd, pid, k, left)
	}
	return drawn, passed
}

// wantPanel fails unless case pid's panel drew drawn and passed over passed.
func (w *pw) wantPanel(pid string, drawn, passed []string) {
	w.t.Helper()
	if c := w.panelOf(pid); !slices.Equal(c.Drawn, drawn) || !slices.Equal(c.Passed, passed) {
		w.t.Fatalf("case %s's panel: drawn %q, passed %v; want %q, %v", pid, c.Drawn, c.Passed, drawn, passed)
	}
}

func panelsVectors() []vector {
	vs := []vector{
		{"panels/a panel case opens with its candidates, the voters a case would seat less the dormant, and no " +
			"member; the tick after fixes its first draw at policy.review's delay on and its window, no tick passes " +
			"that round, and at it each seat is drawn with drand's randomness, each candidate weighing the same",
			func(c *vctx) {
				w := c.panelWorld(8, nil)
				pid := w.removal(w.founder, "m07")
				w.wantCase(pid, adjPanel, ruleMajority, false)
				cands := []string{"m00", "m01", "m02", "m03", "m04", "m05", "m06"}
				if p := w.p(pid); p.Electorate != nil || p.Dormant != nil || !slices.Equal(p.Panel.Candidates, cands) ||
					p.Panel.Seats != 5 || p.Panel.Round != 0 || p.Panel.Window != 0 || p.Panel.Drawn != nil {
					c.t.Fatalf("the case as it opens: electorate %v, panel %+v", p.Electorate, p.Panel)
				}
				w.wantRefused(w.vote(w.by["m00"], pid, "yes"), "at rounds the swarm's next tick fixes")
				w.wantRefused(w.vote(w.by["m07"], pid, "no"), "is a party to this case")
				if r, ok := w.st.NextDeadline(); !ok || r != w.st.Round {
					c.t.Fatalf("the next deadline %d (%v), not at once (%d)", r, ok, w.st.Round)
				}
				d := w.schedule(pid)
				delay, window, _ := w.st.reviewPolicy()
				if p := w.panelOf(pid); d != w.st.Round+delay || p.Window != window || p.Drawn != nil {
					c.t.Fatalf("the panel after the tick at %d: %+v", w.st.Round, p)
				}
				if r, p := w.st.NextPanelDraw(); r != d || p != pid {
					c.t.Fatalf("the next panel draw: %s at %d, want %s at %d", p, r, pid, d)
				}
				if r := w.st.TickRound(d + 500); r != d {
					c.t.Fatalf("TickRound past the draw: %d, want %d", r, d)
				}
				w.wantRefused(w.tickSig(d+1), fmt.Sprintf("passes round %d, at which a seat of case %s's panel", d, pid))
				w.wantRefused(w.apply(w.host, map[string]any{"oas": "clock.tick", "round": d, "signature": "not hex",
					"root": w.st.Root()}, ""), "draws a panel seat")
				w.wantRefused(w.vote(w.by["m00"], pid, "yes"), fmt.Sprintf("is drawn at drand round %d", d))
				want, _ := w.expectDraw(pid, d, 1, 2, 3, 4, 5)
				rnd, _ := TickRandomness(sigFor(d))
				h := sha256.Sum256([]byte("oas-case-draw-7\n" + hex.EncodeToString(rnd[:]) + "\n" + pid + "\n1"))
				if i := new(big.Int).Mod(new(big.Int).SetBytes(h[:]), big.NewInt(int64(len(cands)))); want[0] !=
					cands[i.Int64()] {
					c.t.Fatalf("seat 1 is %s, not the candidate the hash names, %s", want[0], cands[i.Int64()])
				}
				mustOK(c.t, w.tickSig(d))
				w.wantPanel(pid, want, nil)
				w.electorateIs(pid, want...)
				for _, a := range cands {
					if !slices.Contains(want, a) {
						w.wantRefused(w.vote(w.by[a], pid, "yes"), "wasn't drawn")
					}
				}
				if full, _ := w.st.caseN(w.p(pid)); full != 5 {
					c.t.Fatalf("N %d, want the panel's 5", full)
				}
				w.cast(pid, "yes", w.voters(pid)...)
				w.tickTo(w.p(pid).MinRound)
				w.want(pid, "applied")
				if p := w.panelOf(pid); p.Candidates != nil || !slices.Equal(p.Drawn, want) {
					c.t.Fatalf("the closed case's panel: %+v", p)
				}
			}},
		{"panels/a seat whose member hasn't voted within window_rounds of its draw is drawn again at the next " +
			"window's round from the candidates left, its member passed over for good and its late vote refused; a " +
			"seat no candidate is left for keeps its member, whose vote still counts, and N stays the panel's",
			func(c *vctx) {
				w := c.panelWorld(8, nil)
				pid := w.removal(w.founder, "m07")
				d := w.schedule(pid)
				first, _ := w.expectDraw(pid, d, 1, 2, 3, 4, 5)
				w.tickTo(d)
				w.wantPanel(pid, first, nil)
				w.cast(pid, "yes", w.by[first[0]], w.by[first[1]]) // seats 3 to 5 don't answer
				win := w.panelOf(pid).Window
				if r, p := w.st.NextPanelDraw(); r != d+win || p != pid {
					c.t.Fatalf("the next panel draw: %s at %d, want %s at %d", p, r, pid, d+win)
				}
				drawn, passed := w.expectDraw(pid, d+win, 3, 4, 5)
				if !slices.Equal(passed, first[2:4]) || drawn[4] != first[4] { // two candidates for three seats
					c.t.Fatalf("the redraw expected: drawn %v, passed %v", drawn, passed)
				}
				w.tickTo(d + win)
				w.wantPanel(pid, drawn, passed)
				w.electorateIs(pid, drawn...)
				if full, _ := w.st.caseN(w.p(pid)); full != 5 {
					c.t.Fatalf("N %d after the redraw, want 5", full)
				}
				for _, a := range passed {
					w.wantRefused(w.vote(w.by[a], pid, "yes"), "didn't vote within")
				}
				if r, p := w.st.NextPanelDraw(); p != "" {
					c.t.Fatalf("a draw at %d of %s with no candidate left", r, p)
				}
				mustOK(c.t, w.vote(w.by[first[4]], pid, "yes"))
				w.tickTo(max(w.p(pid).MinRound, w.st.Round+1))
				w.want(pid, "applied")
			}},
		{"panels/a panel drawn from fewer candidates than its seats seats them all, one alone too, a dormant voter " +
			"isn't one, and a case with no candidate doesn't open", func(c *vctx) {
			w := c.panelWorld(5, nil)
			w.tickBy(w.st.dormancy() + 1)
			w.post(w.founder, w.by["m00"], w.by["m01"], w.by["m02"]) // m03 is dormant
			pid := w.removal(w.founder, "m04")
			if p := w.panelOf(pid); p.Seats != 3 || !slices.Equal(p.Candidates, []string{"m00", "m01", "m02"}) {
				c.t.Fatalf("the panel: %+v", p)
			}
			w.wantRefused(w.vote(w.by["m03"], pid, "yes"), "not in this proposal's electorate")
			w.tickTo(w.schedule(pid))
			w.electorateIs(pid, "m00", "m01", "m02")
			w.cast(pid, "yes", w.voters(pid)...)
			w.tickTo(w.p(pid).MinRound)
			w.want(pid, "applied")
			w.leaveNow(w.by["m00"])
			w.leaveNow(w.by["m01"])
			_, err := w.fileRemoval(w.founder, "m02")
			w.wantRefused(err, "would have no candidate to draw its panel from")
			w.post(w.by["m03"])
			one := w.removal(w.founder, "m02")
			if p := w.panelOf(one); p.Seats != 1 || !slices.Equal(p.Candidates, []string{"m03"}) {
				c.t.Fatalf("the panel of one: %+v", p)
			}
		}},
		{"panels/a drawn member struck by its removal leaves its seat empty, still counted in N, and it is drawn " +
			"again at the next window's round, the member passed over", func(c *vctx) {
			w := c.panelWorld(8, nil, designReview)
			a := w.removal(w.founder, "m07")
			d := w.schedule(a)
			w.tickTo(d)
			drawn := w.panelOf(a).Drawn
			x := drawn[0]
			w.cast(a, "yes", w.by[drawn[1]], w.by[drawn[2]])
			w.cast(a, "abstain", w.by[drawn[3]], w.by[drawn[4]])
			b := w.removal(w.founder, x)
			w.tickTo(w.schedule(b))
			w.cast(b, "yes", w.voters(b)...)
			w.tickTo(w.p(b).MinRound)
			w.want(b, "applied")
			w.want(a, "open")
			p := w.p(a)
			if slices.Contains(p.Electorate, x) || p.Votes[x] != "" || p.emptySeats() != 1 {
				c.t.Fatalf("case %s after %s's removal: electorate %v, empty seats %d", a, x, p.Electorate, p.emptySeats())
			}
			if full, _ := w.st.caseN(p); full != 5 {
				c.t.Fatalf("N %d with a seat struck, want 5", full)
			}
			next, passed := w.expectDraw(a, d+p.Panel.Window, 1)
			w.tickTo(d + p.Panel.Window)
			w.wantPanel(a, next, passed)
			if !slices.Equal(passed, []string{x}) {
				c.t.Fatalf("passed over %v, want [%s]", passed, x)
			}
			mustOK(c.t, w.vote(w.by[next[0]], a, "yes"))
			w.tickBy(1)
			w.want(a, "applied")
		}},
		{"panels/under panel+jurors a case sits on the bench and a panel drawn from the voters who aren't jurors' " +
			"principals, as one body: the bench votes before the draw; a drawn member seated as a juror since sits " +
			"on the panel, its record untouched as the case closes, and keeps its seat when unseated; absent jurors " +
			"that didn't vote leave N at max_round, but not a drawn member seated since", func(c *vctx) {
			w := c.jurorWorld(10)
			w.jurors("m00", "m01", "m02")
			w.govern(gov("research", map[string]any{"panel": 5, "window": Window{Min: 200, Max: 3 * DayRounds}}))
			w.posted()
			a := w.removal(w.founder, "m09")
			b := w.removal(w.founder, "m08")
			w.wantCase(a, adjPanelJurors, ruleMargin, false)
			w.electorateIs(a, "m00", "m01", "m02")
			if p := w.panelOf(b); p.Seats != 5 || !slices.Equal(p.Candidates, []string{"m03", "m04", "m05", "m06",
				"m07", "m09"}) {
				c.t.Fatalf("case %s's panel: %+v", b, p)
			}
			mustOK(c.t, w.vote(w.by["m00"], a, "no")) // the bench votes before the draw
			w.wantRefused(w.vote(w.by["m03"], a, "yes"), "until then no panel member votes")
			w.tickTo(w.schedule(a))
			pa, pb := w.panelOf(a).Drawn, w.panelOf(b).Drawn
			x := pa[slices.IndexFunc(pa, func(m string) bool { return slices.Contains(pb, m) })]
			for _, pid := range []string{a, b} {
				w.cast(pid, "yes", w.voters(pid)[3:]...) // the panel, after the bench
			}
			if full, _ := w.st.caseN(w.p(a)); full != 8 {
				c.t.Fatalf("N %d, want the bench's 3 and the panel's 5", full)
			}
			w.seatJuror(x, "")
			w.want(a, "open")
			mustOK(c.t, w.vote(w.by["m00"], a, "yes")) // six of eight say yes, two-thirds with the two left saying no
			w.want(a, "applied")
			w.answers("m00", 1, 0, 0)
			w.answers("m01", 0, 1, 1)
			w.answers(x, 0, 0, 0)
			if p := w.panelOf(a); p.Candidates != nil {
				c.t.Fatalf("the closed case keeps its candidates: %+v", p)
			}
			w.unseatJuror(x)
			if p := w.p(b); !slices.Contains(p.Electorate, x) || p.Votes[x] != "yes" {
				c.t.Fatalf("case %s after %s's unseat: electorate %v, votes %v", b, x, p.Electorate, p.Votes)
			}
			mustOK(c.t, w.vote(w.by["m00"], b, "yes"))
			for _, m := range w.panelOf(b).Drawn { // the panel's other members, while it is open
				if p := w.p(b); p.Status == "open" && p.Votes[m] == "" && slices.Contains(p.Electorate, m) {
					mustOK(c.t, w.vote(w.by[m], b, "yes"))
				}
			}
			w.want(b, "applied")
			w.answers("m01", 0, 2, 2) // absent: two cases closed without its vote
			w.answers("m02", 0, 2, 2)
			w.posted()
			third := w.removal(w.founder, "m07")
			w.tickTo(w.schedule(third))
			drawn := w.panelOf(third).Drawn
			w.cast(third, "yes", w.by[drawn[0]], w.by[drawn[1]])
			mustOK(c.t, w.vote(w.by[drawn[2]], third, "no"))
			if full, closing := w.st.caseN(w.p(third)); len(drawn) != 4 || full != 7 || closing != 5 {
				c.t.Fatalf("case %s: a panel of %d, N %d and %d at max_round; want 4, 7 and 5 without the absent "+
					"jurors", third, len(drawn), full, closing)
			}
			y := drawn[3]
			w.seatJuror(y, "")
			for _, subject := range drawn[:2] { // two cases whose bench, m00 and y among it, doesn't answer
				w.posted()
				pid := w.removal(w.founder, subject)
				w.tickTo(w.schedule(pid))
				var panel []*actor
				for _, m := range w.panelOf(pid).Drawn {
					panel = append(panel, w.by[m])
				}
				w.cast(pid, "no", panel...)
				w.tickTo(w.p(pid).MinRound)
				w.want(pid, "rejected")
			}
			if !w.st.Jurors["m00"].absent() || !w.st.Jurors[y].absent() {
				c.t.Fatalf("jurors m00 %+v and %s %+v, not absent", w.st.Jurors["m00"], y, w.st.Jurors[y])
			}
			if _, closing := w.st.caseN(w.p(third)); closing != 4 {
				c.t.Fatalf("case %s: N %d at max_round, want 4: %s keeps its panel seat", third, closing, y)
			}
			w.tickTo(w.p(third).MaxRound)
			w.want(third, "rejected") // two yes short of Q(4)
		}},
		{"panels/a candidate seated as a juror before the draw isn't drawn, and its seat is left empty when no " +
			"other candidate is left; the tick that draws a panel fixes no other case's first draw, and the next " +
			"tick, which draws nothing, does", func(c *vctx) {
			w := c.panelWorld(5, nil)
			seat := w.openSigned(w.founder, "juror.seat", seatValue("m03", ""))
			w.castSigned(seat, "yes", w.voters(seat)...)
			w.tickTo(w.p(seat).MinRound - 1)
			w.posted()
			a := w.removal(w.founder, "m04")
			if p := w.panelOf(a); p.Seats != 4 || !slices.Equal(p.Candidates, []string{"m00", "m01", "m02", "m03"}) {
				c.t.Fatalf("case %s's panel: %+v", a, p)
			}
			w.tickBy(1) // seats m03 as a juror and fixes a's first draw
			w.want(seat, "applied")
			d := w.panelOf(a).Round
			b := w.removal(w.founder, "m02")
			if p := w.panelOf(b); !slices.Equal(p.Candidates, []string{"m00", "m01", "m04"}) {
				c.t.Fatalf("case %s's panel: %+v", b, p)
			}
			drawn, _ := w.expectDraw(a, d, 1, 2, 3, 4)
			if slices.Contains(drawn, "m03") || drawn[3] != "" {
				c.t.Fatalf("the draw expected: %q", drawn)
			}
			mustOK(c.t, w.tick(d)) // tickTo would tick first to fix b's
			w.wantPanel(a, drawn, nil)
			if r := w.panelOf(b).Round; r != 0 {
				c.t.Fatalf("the tick that drew case %s's panel fixed case %s's first draw at %d", a, b, r)
			}
			if r, ok := w.st.NextDeadline(); !ok || r != w.st.Round {
				c.t.Fatalf("the next deadline %d (%v), not at once (%d)", r, ok, w.st.Round)
			}
			w.tickBy(1)
			delay, _, _ := w.st.reviewPolicy()
			if r := w.panelOf(b).Round; r != w.st.Round+delay {
				c.t.Fatalf("case %s's first draw at %d, want %d", b, r, w.st.Round+delay)
			}
			w.cast(a, "yes", w.voters(a)...)
			if full, _ := w.st.caseN(w.p(a)); full != 4 {
				c.t.Fatalf("N %d, want the panel's 4, its empty seat too", full)
			}
			w.tickTo(max(w.p(a).MinRound, w.st.Round+1))
			w.want(a, "applied")
		}},
		{"panels/under panel+jurors a case with no candidate for its panel sits on its bench alone, two jurors " +
			"with N three, so one yes leaves it unheard, and one whose bench and panel would be one seat doesn't " +
			"open", func(c *vctx) {
			w := c.vouchJurorWorld()
			w.jurors("m00", "m01", "m04")
			w.govern(gov("research", map[string]any{"panel": 5, "recusal": true,
				"window": Window{Min: 200, Max: 3 * DayRounds}}))
			w.tickBy(w.st.dormancy() + 1)
			w.post(w.by["m00"], w.by["m01"], w.by["m02"], w.by["m03"], w.by["m04"]) // the founder and m05 are dormant
			bench := w.removal(w.by["m02"], "m03")
			if p := w.p(bench); p.Adjudicator != adjPanelJurors || p.Panel != nil || !slices.Equal(p.Recused,
				slices.Sorted(slices.Values([]string{w.principal(w.founder), w.principal(w.by["m01"])}))) {
				c.t.Fatalf("case %s: adjudicator %q, panel %+v, recused %v", bench, p.Adjudicator, p.Panel, p.Recused)
			}
			w.electorateIs(bench, "m00", "m04")
			_, err := w.fileRemoval(w.by["m03"], "m05") // its jurors vouched for m05 or are its ties; m02 is left
			w.wantRefused(err, "would sit on 0 of the bench's 3 jurors and a panel of 1")
			mustOK(c.t, w.vote(w.by["m00"], bench, "yes"))
			w.tickTo(w.p(bench).MaxRound)
			w.want(bench, "rejected")
			if !w.p(bench).Unheard {
				c.t.Fatalf("case %s: %q, not unheard", bench, w.p(bench).Result)
			}
		}},
	}
	vs = append(vs, vector{"panels/with recusal on a panel case leaves its subject's ties out of its candidates, " +
		"recorded in recused, and a delegation leaves a drawn member's seat where it is", func(c *vctx) {
		w := c.vouchJurorWorld()
		w.govern(panelGov(map[string]any{"recusal": true}))
		w.posted()
		pid := w.removal(w.by["m02"], "m05")
		w.wantCase(pid, adjPanel, ruleMajority, false, "m00", "m01", "m04")
		if p := w.panelOf(pid); p.Seats != 2 || !slices.Equal(p.Candidates, []string{"founder", "m03"}) {
			c.t.Fatalf("case %s's panel: %+v", pid, p)
		}
		w.tickTo(w.schedule(pid))
		w.electorateIs(pid, "founder", "m03")
		guard := w.joinUnder("m03-b", w.by["m03"])
		mustOK(c.t, w.apply(w.by["m03"], map[string]any{"oas": "principal.delegate", "agent": guard.id}, ""))
		w.electorateIs(pid, "founder", "m03")
		mustOK(c.t, w.vote(w.by["m03"], pid, "yes"))
	}})
	vs = append(vs, vector{"panels/a panel's first draw waits for its round however long delay_rounds is against " +
		"window_rounds, and no seat is drawn at or after max_round: a tick past it closes the case though a seat " +
		"waits and a candidate is left", func(c *vctx) {
		w := c.panelWorld(8, map[string]any{"window": Window{Min: 200, Max: 1500}}, func(g *Genesis) {
			g.Policy.Review = &ReviewPolicy{Delay: 700, Window: 600}
		})
		pid := w.removal(w.founder, "m07")
		d := w.schedule(pid)
		if r, p := w.st.NextPanelDraw(); r != d || p != pid {
			c.t.Fatalf("the next panel draw: %s at %d, want %s at %d", p, r, pid, d)
		}
		w.tickTo(d)
		first := w.panelOf(pid).Drawn
		w.cast(pid, "yes", w.by[first[0]], w.by[first[1]])
		w.cast(pid, "no", w.by[first[2]], w.by[first[3]]) // short of a quorum, so max_round stays
		drawn, passed := w.expectDraw(pid, d+600, 5)
		w.tickTo(d + 600)
		w.wantPanel(pid, drawn, passed)
		if r, p := w.st.NextPanelDraw(); p != "" || len(w.st.panelCandidates(w.panelOf(pid))) == 0 {
			c.t.Fatalf("the next panel draw: %s at %d, past max_round %d", p, r, w.p(pid).MaxRound)
		}
		if d+1200 < w.p(pid).MaxRound {
			c.t.Fatalf("the next window's round %d is before max_round %d", d+1200, w.p(pid).MaxRound)
		}
		w.tickTo(d + 1300)
		w.want(pid, "rejected")
		if !w.p(pid).Unheard {
			c.t.Fatalf("case %s: %q, not unheard", pid, w.p(pid).Result)
		}
	}})
	for _, seed := range []uint64{1, 2, 3, 4} { // odd seeds a panel alone, even ones panel+jurors
		vs = append(vs, vector{fmt.Sprintf("panels/random panel cases, seed %d", seed), randomPanels(seed)})
	}
	return vs
}

// randomPanels drives panel cases through 60 steps a seed picks, under a panel of five deciding alone for an odd seed
// and under research's panel+jurors with a bench of three and a panel of five for an even one: removals filed by
// members citing entries logged before them, most of a case's seats voting, mostly alike, members posting and leaving,
// and the clock moving to a case's next draw or its window; then every open case closes. After each step every open
// panel case seats no party, only its bench and the members its panel drew, each drawn from its candidates, none
// passed over, and its N counts every seat.
func randomPanels(seed uint64) func(*vctx) {
	return func(c *vctx) {
		r := rand.New(rand.NewPCG(seed, 7))
		w := c.jurorWorld(11)
		bench := seed%2 == 0
		if bench {
			w.jurors("m00", "m01", "m02")
			w.govern(gov("research", map[string]any{"panel": 5, "window": caseWindow}))
		} else {
			w.govern(panelGov(nil))
		}
		w.posted()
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
		open := func() []*Proposal {
			var out []*Proposal
			for _, id := range sortedKeys(w.st.Proposals) {
				if p := w.st.Proposals[id]; p.Status == "open" && p.Adjudicator != "" {
					out = append(out, p)
				}
			}
			return out
		}
		check := func(step int) {
			for _, p := range open() {
				pc := p.Panel
				if pc == nil {
					continue
				}
				if pc.Drawn != nil && len(pc.Drawn) != pc.Seats {
					c.t.Fatalf("step %d: case %s's panel drew %d seats of %d", step, p.ID, len(pc.Drawn), pc.Seats)
				}
				onPanel := 0
				for _, e := range p.Electorate {
					m := w.st.Members[e]
					switch {
					case slices.Contains(p.Parties, m.Principal):
						c.t.Fatalf("step %d: case %s seats %s, a party", step, p.ID, e)
					case slices.Contains(pc.Passed, e):
						c.t.Fatalf("step %d: case %s seats %s, passed over", step, p.ID, e)
					case slices.Contains(pc.Drawn, e):
						onPanel++
					case !bench || w.st.Jurors[e] == nil:
						c.t.Fatalf("step %d: case %s seats %s, neither drawn nor a juror", step, p.ID, e)
					}
				}
				for _, m := range append(slices.Clone(pc.Passed), pc.Drawn...) {
					if m != "" && !slices.Contains(pc.Candidates, m) {
						c.t.Fatalf("step %d: case %s drew %s, not a candidate", step, p.ID, m)
					}
				}
				empty := p.emptySeats()
				if pc.Drawn != nil && onPanel+empty != pc.Seats {
					c.t.Fatalf("step %d: case %s's panel: %d seated and %d empty of %d", step, p.ID, onPanel, empty,
						pc.Seats)
				}
				least := 0
				if bench {
					least = minBench
				}
				aside := len(w.st.aside(p))
				if full, _ := w.st.caseN(p); full != max(len(p.Electorate)-aside+empty, least) {
					c.t.Fatalf("step %d: case %s's N %d with %d seated, %d set aside and %d empty", step, p.ID,
						full, len(p.Electorate), aside, empty)
				}
			}
		}
		for i := 0; i < 60; i++ {
			cases := open()
			switch k := r.IntN(10); {
			case k < 2 || len(cases) == 0:
				by, subject := pick(current()), pick(w.m).id
				_, _ = w.fileRemoval(by, subject, int64(r.IntN(int(w.index))))
			case k < 6:
				p := cases[r.IntN(len(cases))]
				lean := []string{"yes", "no"}[r.IntN(2)]
				for _, e := range p.Electorate {
					if r.IntN(10) < 8 {
						choice := lean
						if r.IntN(5) == 0 {
							choice = []string{"yes", "no", "abstain"}[r.IntN(3)]
						}
						_ = w.vote(w.by[e], p.ID, choice)
					}
				}
			case k < 8:
				p := cases[r.IntN(len(cases))]
				to := []uint64{p.MinRound, p.MaxRound, w.st.Round + 1}[r.IntN(3)]
				if next, pid := w.st.NextPanelDraw(); pid != "" && r.IntN(2) == 0 {
					to = next
				}
				w.tickTo(max(w.st.Round+1, to))
			case k < 9:
				w.post(pick(current()))
			default:
				if cur := current(); len(cur) > 8 {
					if a := pick(cur); a != w.founder {
						w.leaveNow(a)
					}
				}
			}
			check(i)
		}
		for _, p := range open() {
			w.tickTo(max(w.st.Round, p.MaxRound))
		}
		if len(open()) != 0 {
			c.t.Fatal("a case outlived its window")
		}
	}
}

// TestPanels7Vectors runs the vectors under every profile, and under -race one in four of the default's, whose logs
// TestStateVectors45 replays there too, the random ones aside: CI's property step runs them all without it.
func TestPanels7Vectors(t *testing.T) {
	vs := panelsVectors()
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

// TestPanels7InPlaceMatchesCopies is TestPeople7InPlaceMatchesCopies for the panel vectors: a write panels7.go makes
// to a case's panel or seats in place, which the undo log can't put back, shows.
func TestPanels7InPlaceMatchesCopies(t *testing.T) {
	if raceEnabled {
		t.Skip("the state machine is single-threaded: CI's property step runs this without -race")
	}
	inPlaceMatchesCopies(t, panelsVectors)
}

// TestPanels7Snapshots is TestRetract7Snapshots for the panel vectors, so a case's panel comes back from its leaf.
func TestPanels7Snapshots(t *testing.T) {
	if raceEnabled {
		t.Skip("the state machine is single-threaded: CI's property step runs this without -race")
	}
	started, drawn := vectorSnapshots(t, panelsVectors, func(st *State) bool {
		for _, p := range st.Proposals {
			if p.Panel != nil && p.Panel.Drawn != nil && p.Status == "open" {
				return true
			}
		}
		return false
	})
	if drawn == 0 {
		t.Fatal("no snapshot held a drawn panel")
	}
	t.Logf("%d snapshots, %d with a drawn panel", started, drawn)
}
