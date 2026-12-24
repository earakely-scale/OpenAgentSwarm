package state

import (
	"slices"
	"testing"
)

// TestJurors7ReadsSayWhatTheRulesRefuse checks SendRefusal and CanVote against a juror's and a held principal's entries
// and votes themselves, the kinds each refuses, and JurorOf.
func TestJurors7ReadsSayWhatTheRulesRefuse(t *testing.T) {
	c := &vctx{t: t, p: profiles()[0]}
	w := c.holdWorld(5, "small-trusted", map[string]any{"window": Window{Min: 200, Max: 8 * DayRounds}},
		"m00", "m01", "m02")
	j, m3, m4 := w.by["m00"], w.by["m03"], w.by["m04"]
	if a, rec := w.st.JurorOf(w.principal(j)); a != j.id || rec == nil || rec.Absent() {
		t.Fatalf("JurorOf the juror's principal: %q, %+v", a, rec)
	}
	if a, rec := w.st.JurorOf(w.principal(m3)); a != "" || rec != nil {
		t.Fatalf("JurorOf a principal with no seat: %q, %+v", a, rec)
	}
	if !(&Juror{Streak: AbsentStreak}).Absent() || (&Juror{Streak: AbsentStreak - 1}).Absent() {
		t.Fatal("Absent doesn't start at AbsentStreak")
	}
	kinds := JurorKinds()
	if len(kinds) != 8 || !slices.Contains(kinds, "member.vouch") || slices.Contains(kinds, "msg.post") {
		t.Fatalf("JurorKinds: %v", kinds)
	}
	for _, k := range kinds {
		sameRefusal(t, w.st.SendRefusal(j.id, k), w.apply(j, map[string]any{"oas": k}, ""))
		if err := w.st.SendRefusal(m3.id, k); err != nil {
			t.Fatalf("SendRefusal of %s from a member with no seat: %v", k, err)
		}
	}
	sameRefusal(t, w.st.SendRefusal(j.id, "msg.post"), w.apply(j, map[string]any{"oas": "msg.post"}, "still here"))

	goal := w.open(w.founder, "goal.set", "A goal the held don't vote on")
	pid := w.removal(w.founder, "m04")
	sameRefusal(t, w.st.CanVote(m3.id, pid), w.vote(m3, pid, "yes"))
	sameRefusal(t, w.st.CanVote(j.id, pid), nil)
	mustOK(t, w.vote(j, pid, "yes"))
	at := w.st.Round
	w.heldBy("m04", pid, at)
	held := HeldKinds()
	if len(held) != 13 || !slices.Contains(held, "principal.delegate") || slices.Contains(held, "vote.cast") {
		t.Fatalf("HeldKinds: %v", held)
	}
	for _, k := range held {
		sameRefusal(t, w.st.SendRefusal(m4.id, k), w.apply(m4, map[string]any{"oas": k}, ""))
	}
	sameRefusal(t, w.st.SendRefusal(m4.id, "msg.post"), w.apply(m4, map[string]any{"oas": "msg.post"}, "still here"))
	sameRefusal(t, w.st.CanVote(m4.id, goal), w.vote(m4, goal, "yes"))
	sameRefusal(t, w.st.CanVote(m3.id, goal), nil)
	mustOK(t, w.vote(m3, goal, "yes"))
	yes, no, abstain, out := w.st.CountedTally(goal)
	_, _, _, all := w.st.Proposals[goal].Tally()
	if yes != 1 || no != 0 || abstain != 0 || out != all-1 {
		t.Fatalf("CountedTally of the goal with m04 held: %d %d %d %d, want 1 0 0 %d", yes, no, abstain, out, all-1)
	}
	if y, n, a, o := w.st.CountedTally("p-none"); y+n+a+o != 0 {
		t.Fatalf("CountedTally of no proposal: %d %d %d %d", y, n, a, o)
	}
	w.dismissCase(pid)
	sameRefusal(t, w.st.CanVote(j.id, pid), w.vote(j, pid, "no"))
	if err := w.st.SendRefusal(m4.id, "task.claim"); err != nil {
		t.Fatalf("SendRefusal once the hold lifted: %v", err)
	}
}

// TestPanels7ReadsSayWhatTheRulesRefuse checks CanVote against panel votes before the draw, from a candidate not drawn
// and from a member passed over, and the seats and draw rounds PanelSeat and PanelDraw read.
func TestPanels7ReadsSayWhatTheRulesRefuse(t *testing.T) {
	c := &vctx{t: t, p: profiles()[0]}
	w := c.panelWorld(8, nil)
	pid := w.removal(w.founder, "m07")
	d := w.schedule(pid)
	if r, ok := w.st.PanelDraw(pid); !ok || r != d {
		t.Fatalf("PanelDraw %d (%v), want %d", r, ok, d)
	}
	sameRefusal(t, w.st.CanVote("m00", pid), w.vote(w.by["m00"], pid, "yes"))
	w.tickTo(d)
	first := slices.Clone(w.panelOf(pid).Drawn)
	win := w.panelOf(pid).Window
	for k, a := range first {
		if seat, by := w.st.PanelSeat(pid, a); seat != k+1 || by != d+win {
			t.Fatalf("PanelSeat of %s: seat %d by %d, want %d by %d", a, seat, by, k+1, d+win)
		}
	}
	for _, a := range w.panelOf(pid).Candidates {
		if !slices.Contains(first, a) {
			if seat, _ := w.st.PanelSeat(pid, a); seat != 0 {
				t.Fatalf("PanelSeat of %s, not drawn: %d", a, seat)
			}
			sameRefusal(t, w.st.CanVote(a, pid), w.vote(w.by[a], pid, "yes"))
		}
	}
	w.cast(pid, "yes", w.by[first[0]], w.by[first[1]])
	if seat, by := w.st.PanelSeat(pid, first[0]); seat != 1 || by != 0 {
		t.Fatalf("PanelSeat of a seat that voted: %d by %d", seat, by)
	}
	w.tickTo(d + win)
	c2 := w.panelOf(pid)
	if len(c2.Passed) == 0 {
		t.Fatal("no one passed over")
	}
	for _, a := range c2.Passed {
		if seat, by := w.st.PanelSeat(pid, a); seat != 0 || by != 0 {
			t.Fatalf("PanelSeat of %s, passed over: %d by %d", a, seat, by)
		}
		sameRefusal(t, w.st.CanVote(a, pid), w.vote(w.by[a], pid, "yes"))
	}
	if _, ok := w.st.PanelDraw(pid); ok {
		t.Fatal("a draw due with no candidate left")
	}
	for k, a := range c2.Drawn {
		if seat, by := w.st.PanelSeat(pid, a); seat != k+1 || by != 0 {
			t.Fatalf("PanelSeat of %s with no draw due: %d by %d", a, seat, by)
		}
	}
	sameRefusal(t, w.st.CanVote(first[4], pid), nil)
	mustOK(t, w.vote(w.by[first[4]], pid, "yes"))
}

// TestRefile7ReadSaysWhatTheRulesRefuse checks Refiling against a refiling the cap refuses, and that it reads no window
// once refile.rounds pass.
func TestRefile7ReadSaysWhatTheRulesRefuse(t *testing.T) {
	c := &vctx{t: t, p: profiles()[0]}
	w := c.jurorWorld(5)
	w.govern(refileGov(1, DayRounds, nil))
	key := "member.remove/" + w.principal(w.by["m04"])
	if _, _, ok := w.st.Refiling(key); ok {
		t.Fatal("a refiling window before any dismissal")
	}
	w.dismiss(w.removal(w.founder, "m04"))
	since := w.st.Round
	until, refused, ok := w.st.Refiling(key)
	if !ok || until != since+DayRounds || refused != nil {
		t.Fatalf("Refiling after a dismissal: until %d, %v, %v", until, refused, ok)
	}
	w.post(w.founder)
	w.dismiss(w.refiled(w.by["m00"], "m04"))
	since = w.st.Round
	until, refused, ok = w.st.Refiling(key)
	_, err := w.fileRemoval(w.by["m01"], "m04", w.index-1)
	if !ok || until != since+DayRounds {
		t.Fatalf("Refiling at the cap: until %d, %v", until, ok)
	}
	sameRefusal(t, refused, err)
	w.tickTo(until)
	if _, _, ok := w.st.Refiling(key); ok {
		t.Fatal("a refiling window after refile.rounds")
	}
}
