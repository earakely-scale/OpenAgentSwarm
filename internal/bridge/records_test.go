package bridge

import (
	"math"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

func TestWilsonLowerBound(t *testing.T) {
	for _, c := range []struct {
		k, n int
		want float64
	}{{0, 0, 0}, {1, 1, 0.2065}, {9, 10, 0.5958}, {0, 5, 0}, {50, 100, 0.4038}, {95, 100, 0.8883}} {
		if got := wilsonLower(c.k, c.n); math.Abs(got-c.want) > 5e-4 {
			t.Errorf("wilsonLower(%d, %d) = %.4f, want %.4f", c.k, c.n, got, c.want)
		}
	}
}

// TestTrackRecords counts reviews into records as the bridge replays them: under rules 4 a non-voter's review counts
// for no one, an accept and a send-back count for the worker and the reviewer, and the ranking puts nine accepts of
// ten above a single accept.
func TestTrackRecords(t *testing.T) {
	st, _ := reviewSwarm(4)
	st.Members["a1"].Voter = true
	b := &Bridge{st: st}
	review := func(id, by, worker, status string) {
		tk := &state.Task{ID: id, Status: status, Submission: &state.Submitted{By: worker}}
		if status == "accepted" {
			tk.Reviewer = by
		}
		st.Tasks[id] = tk
		b.noteRecordLocked(state.Effect{Kind: "task.review", Author: by, Task: id})
	}
	for i := 0; i < 9; i++ {
		review("t-a"+string(rune('0'+i)), "a1", "a0", "accepted")
	}
	review("t-b", "founder", "a0", "claimed") // sent back
	review("t-c", "a1", "a3", "accepted")
	review("t-d", "a2", "a3", "needs-human") // a non-voter's send-back counts for no one under rules 4
	st.Tasks["t-f"] = &state.Task{ID: "t-f", Status: "accepted", Reviewer: "a1", Submission: &state.Submitted{By: "a3"},
		Draw: &state.Draw{Drawn: []string{"a2", "a1"}, Made: 2}}
	b.noteRecordLocked(state.Effect{Kind: "task.review", Author: "a1", Task: "t-f"})
	recs := b.recordsLocked()
	if r := recs["a2"]; r.DrawnSkipped != 1 {
		t.Fatalf("a2 was drawn and didn't review: %+v", r)
	}
	if r := recs["a0"]; r.Accepted != 9 || r.SentBack != 1 || r.Rank != 1 || math.Abs(r.Score-0.5958) > 5e-4 {
		t.Fatalf("a0 %+v", r)
	}
	if r := recs["a3"]; r.Accepted != 2 || r.SentBack != 0 || r.Rank != 2 {
		t.Fatalf("a3 %+v", r)
	}
	if r := recs["a1"]; r.Reviews != 11 || r.AcceptsGiven != 11 || r.DrawnSkipped != 0 {
		t.Fatalf("a1 %+v", r)
	}
	if r := recs["a2"]; r.Reviews != 0 {
		t.Fatalf("a non-voter's review counted under rules 4: %+v", r)
	}
	if r := recs["founder"]; r.Reviews != 1 || r.AcceptsGiven != 0 {
		t.Fatalf("founder %+v", r)
	}
	st.Rules = 3
	review("t-e", "a2", "a3", "claimed")
	if r := b.recordsLocked()["a3"]; r.SentBack != 1 {
		t.Fatalf("under rules 3 every review counts: %+v", r)
	}
}

// TestTrackRecordsRules5 counts a rules-5 submission into records once its verdicts settle it: the reviewer's review
// at its verdict, the outcome and the accepting verdict's member at the settling entry, and every member drawn in any
// stage who gave no verdict as a draw it let pass.
func TestTrackRecordsRules5(t *testing.T) {
	st, _ := reviewSwarm(5)
	for _, id := range []string{"a1", "a2", "a3"} {
		st.Members[id].Voter = true
	}
	b := &Bridge{st: st}
	tk := &state.Task{ID: "t-x", Status: "submitted", Submission: &state.Submitted{By: "a0"},
		Draw: &state.Draw{Drawn: []string{"a2", "a1"}, Made: 2}}
	st.Tasks["t-x"] = tk
	b.noteRecordLocked(state.Effect{Kind: "clock.tick", Drawn: []string{"t-x"}})
	// a1, drawn second, gives the first verdict, and the draw moves to its audit, where a3 is drawn.
	tk.Draw = &state.Draw{Stage: 1, Verdicts: []state.Verdict{{By: "a1", Decision: "accept", Late: true}}}
	b.noteRecordLocked(state.Effect{Kind: "task.review", Author: "a1", Task: "t-x"})
	tk.Draw = &state.Draw{Stage: 1, Drawn: []string{"a3"}, Made: 1, Verdicts: tk.Draw.Verdicts}
	b.noteRecordLocked(state.Effect{Kind: "clock.tick", Drawn: []string{"t-x"}})
	if r := b.recordsLocked(); r["a0"].Accepted != 0 || r["a0"].SentBack != 0 || r["a1"].Reviews != 1 {
		t.Fatalf("before the outcome: %+v", r)
	}
	// a3 agrees, which settles it.
	tk.Status, tk.Reviewer = "accepted", "a1"
	tk.Draw = &state.Draw{Stage: 1, Drawn: []string{"a3"}, Made: 1, Verdicts: append(tk.Draw.Verdicts,
		state.Verdict{By: "a3", Decision: "accept"})}
	b.noteRecordLocked(state.Effect{Kind: "task.review", Author: "a3", Task: "t-x", Settled: []string{"t-x"}})
	r := b.recordsLocked()
	if r["a0"].Accepted != 1 || r["a1"].AcceptsGiven != 1 || r["a1"].Reviews != 1 || r["a3"].Reviews != 1 ||
		r["a2"].DrawnSkipped != 1 || r["a1"].DrawnSkipped != 0 || r["a3"].DrawnSkipped != 0 {
		t.Fatalf("after the outcome: a0 %+v a1 %+v a2 %+v a3 %+v", r["a0"], r["a1"], r["a2"], r["a3"])
	}
	if len(b.asked) != 0 {
		t.Fatalf("asked kept %v", b.asked)
	}
}
