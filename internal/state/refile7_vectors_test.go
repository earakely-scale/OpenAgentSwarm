package state

import (
	"fmt"
	"strings"
	"testing"
)

// Rules 7's refiling cap (panels7.go): the vectors here dismiss member.remove, task.retract and repo.reset cases and
// file them again: filings/<type>/<subject> as a dismissal writes it, a refiling that cites no entry logged after the
// dismissal, the refilings refile.max allows within refile.rounds and from every filer, a case filed after the span,
// the count a later dismissal keeps or drops, unheard and passed cases, which record nothing, a challenge the cap
// refuses before it waits for a case, a reset's evidence, and a record kept with no refile that a refile set later
// reads. vectors45_test.go writes their logs to conformance/state7/refile/.

// refileGov is a governance.set value of the base with a case's window caseWindow and refile's max and rounds, extra's
// knobs over those.
func refileGov(max int, rounds uint64, extra map[string]any) string {
	set := map[string]any{"window": caseWindow, "refile": map[string]any{"max": max, "rounds": rounds}}
	for k, v := range extra {
		set[k] = v
	}
	return gov("base", set)
}

// dismiss has every seat of case pid vote no and moves the clock to its min_round, where it is dismissed.
func (w *pw) dismiss(pid string) {
	w.t.Helper()
	w.cast(pid, "no", w.voters(pid)...)
	w.forced(max(w.p(pid).MinRound, w.st.Round+1))
	w.want(pid, "rejected")
	if w.p(pid).Unheard {
		w.t.Fatalf("case %s is unheard, not dismissed", pid)
	}
}

// filing fails unless filings/<key> is count, since round and closed by entry closed, and returns it.
func (w *pw) filing(key string, count int, round uint64, closed int64) {
	w.t.Helper()
	want := Filing{Count: count, SinceRound: round, ClosedEntry: closed}
	if f := w.st.Filings[key]; f == nil || *f != want {
		w.t.Fatalf("filings/%s: %+v, want %+v", key, f, want)
	}
}

func refileVectors() []vector {
	return []vector{
		{"refile/a dismissed removal writes filings/member.remove/<principal>; a refiling within refile.rounds " +
			"cites an entry logged after the dismissal and opens while refile.max allows, from any filer; a later " +
			"dismissal within the span keeps the count, and after it a case opens as any does and a dismissal " +
			"starts the count again", func(c *vctx) {
			w := c.jurorWorld(5)
			w.govern(refileGov(1, DayRounds, nil))
			key := "member.remove/" + w.principal(w.by["m04"])
			first := w.removal(w.founder, "m04")
			w.dismiss(first)
			since, closed := w.st.Round, w.index-1
			w.filing(key, 0, since, closed)
			_, err := w.fileRemoval(w.by["m00"], "m04", closed)
			w.wantRefused(err, fmt.Sprintf("dismissed at entry %d, round %d: a refiling within %d rounds cites an "+
				"entry logged after it", closed, since, DayRounds))
			w.post(w.by["m01"])
			second := w.refiled(w.by["m00"], "m04")
			w.filing(key, 1, since, closed)
			w.dismiss(second)
			since, closed = w.st.Round, w.index-1
			w.filing(key, 1, since, closed)
			w.post(w.by["m01"])
			for _, a := range []*actor{w.by["m01"], w.founder} {
				_, err = w.fileRemoval(a, "m04", w.index-1)
				w.wantRefused(err, fmt.Sprintf("1 refiling(s) within %d rounds of a dismissal is the most refile "+
					"allows: one opens again from round %d", DayRounds, since+DayRounds))
			}
			other := w.removal(w.founder, "m03") // another subject's record is its own
			w.tickTo(since + DayRounds)
			w.want(other, "open")
			third := w.removal(w.by["m01"], "m04")
			w.filing(key, 1, since, closed)
			w.dismiss(third)
			w.filing(key, 0, w.st.Round, w.index-1)
		}},
		{"refile/an unheard case and a passed one write no filing, so a case after either cites no new entry",
			func(c *vctx) {
				w := c.jurorWorld(5)
				w.govern(refileGov(1, DayRounds, nil))
				unheard := w.removal(w.founder, "m04")
				w.tickTo(w.p(unheard).MaxRound)
				w.want(unheard, "rejected")
				if !w.p(unheard).Unheard || w.st.Filings != nil {
					c.t.Fatalf("the unheard case: unheard %v, filings %v", w.p(unheard).Unheard, w.st.Filings)
				}
				again := w.removal(w.by["m00"], "m04")
				w.cast(again, "yes", w.voters(again)...)
				w.tickTo(w.p(again).MinRound)
				w.want(again, "applied")
				if w.st.Filings != nil {
					c.t.Fatalf("filings after a removal applied: %v", w.st.Filings)
				}
			}},
		{"refile/a dismissed retraction writes filings/task.retract/<task>: the case a later challenge opens cites " +
			"its challenge's entries and its confirmations', one logged after the dismissal, and with refile.max " +
			"reached a challenge of the task is refused at once", func(c *vctx) {
			w := c.retractWorld(8, 0)
			w.govern(refileGov(1, DayRounds, map[string]any{"retract": Retract{K: 2, ConfirmRounds: DayRounds}}))
			tid := w.done(w.by["m00"])
			key := "task.retract/" + tid
			o := w.outsiders(tid)
			c1 := w.challenged(o[0], tid)
			mustOK(c.t, w.confirm(o[1], c1))
			first := w.heard(c1)
			w.forced(w.p(first).MinRound)
			w.decideCase(first, "no")
			w.want(first, "rejected")
			f := *w.st.Filings[key]
			w.filing(key, 0, f.SinceRound, f.ClosedEntry)
			c2 := w.challenged(o[2], tid) // a challenge opens no case until k stand behind it
			w.wantRefused(w.confirm(o[3], c2), fmt.Sprintf("dismissed at entry %d", f.ClosedEntry))
			w.wantChallenge(c2, "open")
			w.post(o[4])
			mustOK(c.t, w.confirm(o[3], c2, w.index-1))
			second := w.heard(c2)
			w.filing(key, 1, f.SinceRound, f.ClosedEntry)
			w.decideCase(second, "no")
			w.want(second, "rejected")
			f = *w.st.Filings[key]
			w.filing(key, 1, f.SinceRound, f.ClosedEntry)
			_, err := w.challenge(o[4], tid, w.index-1)
			w.wantRefused(err, "is the most refile allows")
		}},
		{"refile/a repo.reset under rules 7 names evidence, as a removal does, but may name none; a reset of the " +
			"same repository after a dismissal, to any step, is a refiling and cites an entry logged after it",
			func(c *vctx) {
				w := c.resetWorld(5, 0, 2*DayRounds)
				w.govern(refileGov(1, DayRounds, nil))
				w.step(w.by["m00"], 'a')
				w.step(w.by["m01"], 'b')
				w.wantRefused(w.proposeErr(w.founder, "repo.reset", "core@1", map[string]any{"evidence": []int64{
					w.index}}), "isn't logged before this one")
				ev := []int64{w.index - 1, 1}
				first := w.open(w.founder, "repo.reset", "core@1", map[string]any{"evidence": ev})
				if fmt.Sprint(w.p(first).Evidence) != fmt.Sprint(ev) {
					c.t.Fatalf("the reset's evidence: %v, want %v", w.p(first).Evidence, ev)
				}
				w.dismiss(first)
				since, closed := w.st.Round, w.index-1
				w.filing("repo.reset/core", 0, since, closed)
				_, err := w.propose(w.by["m02"], "repo.reset", "core@0")
				w.wantRefused(err, "a refiling within")
				_, err = w.propose(w.by["m02"], "repo.reset", "core@0", map[string]any{"evidence": ev})
				w.wantRefused(err, "a refiling within")
				w.post(w.by["m03"])
				second := w.open(w.by["m02"], "repo.reset", "core@0", map[string]any{"evidence": []int64{w.index - 1}})
				w.filing("repo.reset/core", 1, since, closed)
				w.want(second, "open")
			}},
		{"refile/with no refile a dismissal still writes its record, at a count of 0, and a case opens after it " +
			"without new evidence; a refile set later reads the record", func(c *vctx) {
			w := c.jurorWorld(5)
			w.govern(gov("base", map[string]any{"window": caseWindow}))
			key := "member.remove/" + w.principal(w.by["m04"])
			first := w.removal(w.founder, "m04")
			w.dismiss(first)
			w.filing(key, 0, w.st.Round, w.index-1)
			second := w.removal(w.by["m00"], "m04")
			w.dismiss(second)
			since, closed := w.st.Round, w.index-1
			w.filing(key, 0, since, closed)
			w.govern(refileGov(1, WeekRounds, nil))
			_, err := w.fileRemoval(w.by["m01"], "m04")
			w.wantRefused(err, fmt.Sprintf("dismissed at entry %d, round %d", closed, since))
			w.refiled(w.by["m01"], "m04")
			w.filing(key, 1, since, closed)
		}},
	}
}

// TestRefile7Vectors runs the vectors under every profile, and under -race one in four of the default's, whose logs
// TestStateVectors45 replays there too: CI's property step runs them all without it.
func TestRefile7Vectors(t *testing.T) {
	vs := refileVectors()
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

// TestRefile7InPlaceMatchesCopies is TestPeople7InPlaceMatchesCopies for the refiling vectors: a write panels7.go makes
// to filings in place, which the undo log can't put back, shows.
func TestRefile7InPlaceMatchesCopies(t *testing.T) {
	if raceEnabled {
		t.Skip("the state machine is single-threaded: CI's property step runs this without -race")
	}
	inPlaceMatchesCopies(t, refileVectors)
}

// TestRefile7Snapshots is TestRetract7Snapshots for the refiling vectors, so filings come back from their leaves.
func TestRefile7Snapshots(t *testing.T) {
	if raceEnabled {
		t.Skip("the state machine is single-threaded: CI's property step runs this without -race")
	}
	started, filed := vectorSnapshots(t, refileVectors, func(st *State) bool { return len(st.Filings) > 0 })
	if filed == 0 {
		t.Fatal("no snapshot held a filing")
	}
	t.Logf("%d snapshots, %d with filings", started, filed)
}
