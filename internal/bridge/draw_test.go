package bridge

import (
	"io"
	"log"
	"path/filepath"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// drawSwarm is reviewSwarm's task under a rules-4 draw that drew a2 at round 100, with two draws to go and the review
// open to everyone from round 1900; the swarm is at round 150.
func drawSwarm(t *testing.T, me string) (*Bridge, *state.Task) {
	st, task := reviewSwarm(4)
	st.Round = 150
	task.Draw = &state.Draw{Candidates: []string{"a1", "a2", "a3"}, Rounds: []uint64{100, 700, 1300}, Made: 1,
		Drawn: []string{"a2"}, OpenRound: 1900}
	dir := t.TempDir()
	return &Bridge{Dir: dir, st: st, log: log.New(io.Discard, "", 0), changed: make(chan struct{}), readIdx: -1,
		cfg: Config{Agent: me, Harness: "claude-code", Autonomy: "work", Workspace: filepath.Join(dir, "ws"),
			MaxClaims: 1}}, task
}

// TestWorkerWakesOnlyTheDrawnReviewer: while a draw decides a review, the drawn member's worker is woken for it at
// once and no one else's is; once the draw opens, the review is anyone's again.
func TestWorkerWakesOnlyTheDrawnReviewer(t *testing.T) {
	drawn, _ := drawSwarm(t, "a2")
	if ok, why, _ := drawn.actionable(); !ok || why != "review t-1 (you were drawn to review it)" {
		t.Fatalf("the drawn reviewer: %v %q", ok, why)
	}
	for _, me := range []string{"a1", "a3"} {
		other, _ := drawSwarm(t, me)
		if ok, why, _ := other.actionable(); ok {
			t.Fatalf("%s, not drawn, was woken: %q", me, why)
		}
	}
	open, task := drawSwarm(t, "a1")
	open.st.Round = task.Draw.OpenRound
	if open.st.CanReview(task, "a1") != nil || drawnLocked(open.st, task) {
		t.Fatal("the draw didn't open at its open round")
	}
}

// TestTaskViewShowsTheDraw: a member reads whom the draw picked, when the next draw and the opening come, and why it
// may not review yet.
func TestTaskViewShowsTheDraw(t *testing.T) {
	b, _ := drawSwarm(t, "a1")
	v, ok := b.TaskView("t-1")
	if !ok || v.CanReview == nil || *v.CanReview || !strings.Contains(v.ReviewRefusal, "you weren't drawn") {
		t.Fatalf("view %+v", v)
	}
	d := v.ReviewDraw
	if d == nil || len(d.Drawn) != 1 || d.Drawn[0] != "a2" || d.NextDrawRound != 700 || d.OpenRound != 1900 ||
		d.Round != 150 || !strings.Contains(d.Note, "from round 1900 anyone eligible may review it") {
		t.Fatalf("draw view %+v", d)
	}
	mine, _ := drawSwarm(t, "a2")
	if v, _ := mine.TaskView("t-1"); v.CanReview == nil || !*v.CanReview || v.ReviewRefusal != "" {
		t.Fatalf("the drawn reviewer's view %+v", v)
	}
}

// TestClaimRefusalNamesTheDraw: a submitter at its claim limit is told who was drawn to review what it holds.
func TestClaimRefusalNamesTheDraw(t *testing.T) {
	b, _ := drawSwarm(t, "a0")
	b.st.Tasks["t-1"].Claimant = "a0"
	err := b.claimRefusal("t-2")
	if err == nil || !strings.Contains(err.Error(), "t-1: a2 was drawn to review it, and if no one drawn reviews it by "+
		"round 700 one more is drawn; from round 1900 anyone eligible may review it") {
		t.Fatalf("refusal %v", err)
	}
}

// TestDrawnReviewerGetsAnInboxItem: the tick that draws a member files an item for it, and for no one else.
func TestDrawnReviewerGetsAnInboxItem(t *testing.T) {
	for _, me := range []string{"a1", "a2"} {
		b, _ := drawSwarm(t, me)
		b.mu.Lock()
		b.noteEffect(7, proto.Message{}, state.Effect{Kind: "clock.tick", Author: "host", Drawn: []string{"t-1"}})
		n := len(b.inbox)
		b.mu.Unlock()
		if want := map[string]int{"a1": 0, "a2": 1}[me]; n != want {
			t.Fatalf("%s has %d inbox items, want %d", me, n, want)
		}
	}
	b, task := drawSwarm(t, "a1")
	task.Draw.Drawn = nil // a draw that found every candidate drawn already
	b.mu.Lock()
	b.noteEffect(7, proto.Message{}, state.Effect{Kind: "clock.tick", Author: "host", Drawn: []string{"t-1"}})
	n := len(b.inbox)
	b.mu.Unlock()
	if n != 0 {
		t.Fatalf("a draw of no one filed %d items", n)
	}
}
