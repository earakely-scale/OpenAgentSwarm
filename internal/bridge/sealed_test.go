package bridge

import (
	"encoding/json"
	"io"
	"log"
	"os"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// sealedSwarm is reviewSwarm's task, on rules 5, drawn for a1, which is me's bridge; the swarm is at round 150.
func sealedSwarm(t *testing.T, me string) (*Bridge, *state.Task) {
	st, task := reviewSwarm(5)
	if st.RulesIn() < 5 {
		t.Skipf("rules %d: no sealed verdicts", st.RulesIn())
	}
	st.Round = 150
	task.Draw = &state.Draw{Candidates: []string{"a1", "a2", "a3", "a4"}, Weights: []uint64{1000, 1000, 1000, 1000},
		Rounds: []uint64{100, 700, 1300}, Made: 1, Drawn: []string{"a1"}, OpenRound: 1900}
	return &Bridge{Dir: t.TempDir(), st: st, log: log.New(io.Discard, "", 0), changed: make(chan struct{}),
		readIdx: -1, cfg: Config{Agent: me, Harness: "none", Autonomy: "watch"}}, task
}

// TestBridgeSealsADrawnReview: a review of a drawn rules-5 submission leaves the bridge as a commitment alone, with no
// decision, note or text, while the bridge keeps what it committed to in its folder, readable only by it; a review of
// a submission with no draw goes as it is.
func TestBridgeSealsADrawnReview(t *testing.T) {
	b, task := sealedSwarm(t, "a1")
	act, text, seal, err := b.sealReview(map[string]any{"oas": "task.review", "task": "t-1", "decision": "accept",
		"note": "SECRET-NOTE"}, "SECRET-NOTE")
	if err != nil || seal == nil {
		t.Fatalf("sealed: %v %v", seal, err)
	}
	raw, _ := json.Marshal(act)
	if text != "" || act["decision"] != nil || act["note"] != nil || strings.Contains(string(raw), "SECRET") ||
		act["commitment"] != state.VerdictCommitment("t-1", 42, "a1", "accept", seal.Salt, "SECRET-NOTE") ||
		act["submission"] != int64(42) {
		t.Fatalf("the review sent: %s, text %q", raw, text)
	}
	if len(seal.Salt) != 64 {
		t.Fatalf("salt %q", seal.Salt)
	}
	kept := b.Seals()
	if len(kept) != 1 || kept[0] != *seal {
		t.Fatalf("kept %+v, want %+v", kept, *seal)
	}
	if fi, err := os.Stat(b.sealPath(seal.Commitment)); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("the seal's file: %v %v", fi, err)
	}
	// Two reviews of the same decision and note never commit alike: each has its own salt.
	_, _, again, _ := b.sealReview(map[string]any{"oas": "task.review", "task": "t-1", "decision": "accept"},
		"SECRET-NOTE")
	if again == nil || again.Commitment == seal.Commitment {
		t.Fatal("a second seal repeated the first's commitment")
	}
	task.Draw = nil
	plain := map[string]any{"oas": "task.review", "task": "t-1", "decision": "accept", "note": "n"}
	if out, text, s, err := b.sealReview(plain, "n"); err != nil || s != nil || out["decision"] != "accept" || text != "n" {
		t.Fatalf("a review with no draw: %v %q %v %v", out, text, s, err)
	}
}

// TestSealsComeDueAtTheReveal: a kept seal waits while its review is on its way and while the audit draws, is due
// once the submission's verdicts are being revealed, and is forgotten once revealed, struck or settled.
func TestSealsComeDueAtTheReveal(t *testing.T) {
	b, task := sealedSwarm(t, "a1")
	b.st.Entries = 60
	_, _, s, err := b.sealReview(map[string]any{"oas": "task.review", "task": "t-1", "decision": "send_back"}, "no")
	if err != nil {
		t.Fatal(err)
	}
	due := func() (bool, bool) {
		b.mu.Lock()
		defer b.mu.Unlock()
		r, f, _ := b.sealDueLocked(*s)
		return r, f
	}
	if r, f := due(); r || f {
		t.Fatalf("not logged yet: reveal %v forget %v", r, f)
	}
	task.Draw.Verdicts = []state.Verdict{{By: "a1", Commitment: s.Commitment}}
	task.Draw.Stage, task.Draw.Rounds, task.Draw.Made, task.Draw.Drawn = 1, []uint64{200, 800, 1400}, 1,
		[]string{"a2", "a3"}
	if r, f := due(); r || f {
		t.Fatalf("while audited: reveal %v forget %v", r, f)
	}
	task.Draw.Stage, task.Draw.Rounds, task.Draw.Made, task.Draw.Drawn, task.Draw.OpenRound = 2, []uint64{}, 0, nil, 900
	if r, f := due(); !r || f {
		t.Fatalf("in the reveal: reveal %v forget %v", r, f)
	}
	task.Draw.Verdicts[0].Decision = "send_back"
	if r, f := due(); r || !f {
		t.Fatalf("revealed: reveal %v forget %v", r, f)
	}
	task.Draw.Verdicts[0].Decision, task.Draw.Verdicts[0].Disclosed = "", true
	if r, f := due(); r || !f {
		t.Fatalf("struck: reveal %v forget %v", r, f)
	}
	task.Draw.Verdicts[0].Disclosed, task.Status = false, "claimed"
	if r, f := due(); r || !f {
		t.Fatalf("settled: reveal %v forget %v", r, f)
	}
	b.revealDue(t.Context()) // settled: dropped, nothing sent
	if len(b.Seals()) != 0 {
		t.Fatalf("a settled seal kept: %+v", b.Seals())
	}
}

// TestASealOutlivesARebuild: while the replica's state is behind the submission's entry, a kept seal stays, whatever
// that state says of the task: it is the only copy of the salt, and a verdict never revealed is struck.
func TestASealOutlivesARebuild(t *testing.T) {
	b, task := sealedSwarm(t, "a1")
	b.st.Entries = 60
	_, _, s, err := b.sealReview(map[string]any{"oas": "task.review", "task": "t-1", "decision": "accept"}, "yes")
	if err != nil {
		t.Fatal(err)
	}
	task.Draw.Verdicts = []state.Verdict{{By: "a1", Commitment: s.Commitment}}
	task.Draw.Stage, task.Draw.Rounds, task.Draw.Made, task.Draw.Drawn, task.Draw.OpenRound = 2, []uint64{}, 0, nil, 900
	full := b.st
	at := func(entries int64, tk *state.Task) *state.State {
		st := state.New()
		st.Entries = entries
		if tk != nil {
			st.Tasks[tk.ID] = tk
		}
		return st
	}
	for name, st := range map[string]*state.State{
		"empty":                      at(0, nil),
		"before the task":            at(10, nil),
		"before the submission":      at(42, &state.Task{ID: "t-1", Status: "claimed"}),
		"at an earlier submission's": at(30, &state.Task{ID: "t-1", Status: "submitted", Submission: &state.Submitted{Entry: 20}}),
	} {
		b.st = st
		b.revealDue(t.Context())
		if len(b.Seals()) != 1 {
			t.Fatalf("%s: the seal is gone", name)
		}
	}
	b.st = full
	if r, f, _ := b.sealDueLocked(*s); !r || f {
		t.Fatalf("caught up: reveal %v forget %v", r, f)
	}
	b.st = at(43, nil) // the submission's entry isn't in this log
	b.revealDue(t.Context())
	if len(b.Seals()) != 0 {
		t.Fatal("past the submission's entry, a seal on none is kept")
	}
}

// TestASealOutlivesTheCutOfAnExit: the same through a real cut below the submission's entry and the catch-up after it.
func TestASealOutlivesTheCutOfAnExit(t *testing.T) {
	path, g := genLog(t, 400, 0.5)
	b, err := Open(loadMembership(t, path, g, 400))
	if err != nil {
		t.Fatal(err)
	}
	if err := b.keepSeal(Seal{Task: "none", Entry: 300, Commitment: "c"}); err != nil {
		t.Fatal(err)
	}
	b.truncate(250, nil)
	for _, e := range readLog(t, path)[250:] {
		b.revealDue(t.Context())
		if kept := len(b.Seals()) == 1; kept != (e.Index <= 300) {
			t.Fatalf("with %d entries applied: kept %v", e.Index, kept)
		}
		if err := b.applyEntry(e, 0); err != nil {
			t.Fatal(err)
		}
	}
}

// TestASealedVerdictShowsToItsAuthorAlone: while a submission's verdicts wait, the task view shows a member its own
// sealed verdict and no one else's, the draw's note says where they stand without saying what they are, and a reveal
// stage, whose rounds hold no draw, reads as one.
func TestASealedVerdictShowsToItsAuthorAlone(t *testing.T) {
	mine, task := sealedSwarm(t, "a1")
	_, _, s, err := mine.sealReview(map[string]any{"oas": "task.review", "task": "t-1", "decision": "accept"},
		"SECRET-NOTE")
	if err != nil {
		t.Fatal(err)
	}
	task.Draw.Verdicts = []state.Verdict{{By: "a1", Commitment: s.Commitment}, {By: "a2", Commitment: "c2",
		Decision: "accept"}}
	task.Draw.Stage, task.Draw.Rounds, task.Draw.Made, task.Draw.Drawn, task.Draw.OpenRound = 2, []uint64{}, 0, nil, 900
	v, _ := mine.TaskView("t-1")
	if y := v.YourVerdict; y == nil || y.Decision != "accept" || y.Note != "SECRET-NOTE" || !y.Sealed {
		t.Fatalf("my own verdict: %+v", v.YourVerdict)
	}
	if v.Draw.Verdicts[1].Decision != "" {
		t.Fatalf("another's revealed verdict shows before the submission settles: %+v", v.Draw.Verdicts)
	}
	other, _ := sealedSwarm(t, "a3")
	other.st = mine.st
	ov, _ := other.TaskView("t-1")
	raw, _ := json.Marshal(ov)
	if ov.YourVerdict != nil || strings.Contains(string(raw), "SECRET") || strings.Contains(string(raw), `"accept"`) {
		t.Fatalf("another member's view shows a verdict: %s", raw)
	}
	note := stageNote(task, false)
	if !strings.Contains(note, "reveal") || !strings.Contains(note, "by round 900") || strings.Contains(note, "accept") {
		t.Fatalf("the reveal's note: %q", note)
	}
	task.Draw.Rounds = nil
	if note := stageNote(task, false); !strings.Contains(note, "next tick") {
		t.Fatalf("an unscheduled reveal's note: %q", note)
	}
}

// TestAnAuditPanelIsWokenWhole: the tick that draws an audit's panel draws two members at once, and both are woken.
func TestAnAuditPanelIsWokenWhole(t *testing.T) {
	d := &state.Draw{Stage: 1, Made: 1, Drawn: []string{"a2", "a3"}}
	if got := newlyDrawn(d); len(got) != 2 {
		t.Fatalf("the panel's first round drew %v", got)
	}
	d.Made, d.Drawn = 2, []string{"a2", "a3", "a4"}
	if got := newlyDrawn(d); len(got) != 1 || got[0] != "a4" {
		t.Fatalf("a later round drew %v", got)
	}
	d = &state.Draw{Made: 2, Drawn: []string{"a1", "a2"}}
	if got := newlyDrawn(d); len(got) != 1 || got[0] != "a2" {
		t.Fatalf("a first stage's second draw: %v", got)
	}
}

// TestARevealIsNoLaggedDraw: a tick that fixes a rules-5 reveal's round, which holds no draw, adds no TICKS LAG check
// for it, beside a draw it fixed, which it checks.
func TestARevealIsNoLaggedDraw(t *testing.T) {
	b, task := sealedSwarm(t, "a1")
	task.Draw.Stage, task.Draw.Rounds, task.Draw.Made, task.Draw.Drawn, task.Draw.OpenRound = 2, []uint64{}, 0, nil, 900
	if c, ok := drawLagCheck(b.st, 7, []string{"t-1"}); ok {
		t.Fatalf("a reveal checked as a draw: %+v", c)
	}
	b.st.Tasks["t-2"] = &state.Task{ID: "t-2", Status: "submitted", Draw: &state.Draw{Rounds: []uint64{400, 1000}}}
	if c, ok := drawLagCheck(b.st, 7, []string{"t-1", "t-2"}); !ok || len(c.tasks) != 1 || c.tasks[0] != "t-2" ||
		c.first[0] != 400 {
		t.Fatalf("the draw beside it: %+v %v", c, ok)
	}
}
