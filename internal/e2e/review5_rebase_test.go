package e2e

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestReview5AuditOutlivesAMovedHead runs a rules-5 swarm over a host and real bridges, every verdict audited, with
// two changes on one head. The first's accept is under audit when the second lands and moves the head. The first stays
// up for its audit panel, whose bridges check it on the head it built on and let the accept through; the sealed
// verdicts are revealed, the accept settles, can't land on the old head, and goes back to its worker, whose bridge
// merges it onto the new head and submits it again. All three verdicts on it are scored as upheld
// (docs/rules-5/red-team-review.md).
func TestReview5AuditOutlivesAMovedHead(t *testing.T) {
	if raceEnabled {
		t.Skip("runs two audited code changes through six bridges: CI runs it without the race detector")
	}
	s := newCodeSwarm5(t)
	w1, w2 := s.join("w1", "work", nil), s.join("w2", "work", nil)
	reviewers := map[string]*bridge.Bridge{"w1": w1, "w2": w2}
	for _, r := range []string{"r1", "r2", "r3"} {
		reviewers[r] = s.join(r, "watch", nil)
	}
	waitFor(t, "every member", func() bool { return len(s.fb.State().Members) == 6 })
	first, second := s.task("first"), s.task("second")
	s.claim5(w1, first)
	s.claim5(w2, second) // both claim windows run at once
	s.submit5(w1, first, "a.py", "A = 1\n", "add a")
	s.submit5(w2, second, "b.py", "B = 2\n", "add b")
	// review has the members drawn for task at stage accept it: the first member drawn, or the audit's panel of two.
	review := func(task string, stage int) []string {
		t.Helper()
		need := 1
		if stage == 1 {
			need = 2
		}
		var who []string
		waitFor(t, "the reviewers drawn for "+task, func() bool {
			if d := s.fb.State().Tasks[task].Draw; d != nil && d.Stage == stage && len(d.Drawn) >= need {
				who = d.Drawn[:need]
			}
			return who != nil
		})
		for _, w := range who {
			b := reviewers[w]
			waitFor(t, w+" sees its draw", func() bool {
				d := b.State().Tasks[task].Draw
				return d != nil && d.Stage == stage && len(d.Drawn) >= need
			})
			if err := bridge.NewClient(b.Dir).Call(s.ctx, "/review", map[string]any{"task": task, "decision": "accept",
				"note": "checked"}, nil); err != nil {
				t.Fatalf("%s accepting %s at stage %d: %v", w, task, stage, err)
			}
		}
		return who
	}
	firstReviewer := review(first, 0)[0]
	auditors := s.waitAuditors(first)
	review(second, 0)
	review(second, 1)
	head := waitTask(t, s.fb, second, "accepted").Submission.Git.Head
	if tk := s.fb.State().Tasks[first]; tk.Status != "submitted" || tk.Rebase || tk.Draw.Stage != 1 {
		t.Fatalf("the audited change went back when the other landed: %+v %+v", tk, tk.Draw)
	}
	for _, auditor := range auditors {
		b := reviewers[auditor]
		waitFor(t, auditor+" sees the head move", func() bool { return b.State().Repos["lib"].Head == head })
		var rev bridge.CodeReview
		if err := bridge.NewClient(b.Dir).Call(s.ctx, "/fetch-submission", map[string]any{"task": first}, &rev); err != nil {
			t.Fatal(err)
		}
		if !rev.OK || rev.Note == "" {
			t.Fatalf("the auditor's bridge on a change under audit whose head moved: %+v", rev)
		}
		if err := bridge.NewClient(b.Dir).Call(s.ctx, "/review", map[string]any{"task": first, "decision": "accept",
			"note": "checked on its base"}, nil); err != nil {
			t.Fatalf("the auditor's accept: %v", err)
		}
	}
	again := s.resubmitted(first, head)
	if again.Draw == nil || len(again.Draw.Verdicts) != 0 {
		t.Fatalf("the resubmission is drawn afresh: %+v", again.Draw)
	}
	st := s.fb.State()
	for _, id := range append([]string{firstReviewer}, auditors...) {
		if r := st.Record(st.Members[id].Principal); r.Upheld < 1 {
			t.Fatalf("%s's verdict on the change wasn't scored: %+v", id, r)
		}
	}
	if r := st.Record(st.Members["w1"].Principal); r.Work != 0 {
		t.Fatalf("w1's work record moved for an accept that didn't land: %+v", r)
	}
}

// newCodeSwarm5 is newCodeSwarm on rules 5, every member voting and every verdict audited, with draws a few rounds
// apart and windows long enough that no stage lapses while the test runs.
func newCodeSwarm5(t *testing.T) *codeSwarm {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: fakeDrand(t),
		AllowCreate: true, TickEvery: 100 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	founder := proto.NewKey()
	policy := state.Policy{Listed: true, Voting: "all", Lease: 6000,
		Review: &state.ReviewPolicy{Delay: 3, Window: 2000, Draws: 3}, Audit: &state.AuditPolicy{Rate: 1000}}
	url, id := createSwarmRules(t, r, founder, policy, 5)
	fb := member(t, url, id, "founder", founder, r.url, "")
	goWait(t, ctx, func(ctx context.Context) { fb.Serve(ctx) })
	if _, err := fb.Send(ctx, map[string]any{"oas": "repo.create", "name": "lib"}, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	return &codeSwarm{t: t, ctx: ctx, url: url, id: id, host: r.url, fb: fb}
}

// claim5 has b claim task.
func (s *codeSwarm) claim5(b *bridge.Bridge, task string) {
	s.t.Helper()
	if _, err := b.Send(s.ctx, map[string]any{"oas": "task.claim", "task": task}, "", nil, ""); err != nil {
		s.t.Fatal(err)
	}
}

// submit5 has b, once its claim window on task has closed (rules 5 takes no submission before), submit a change that
// writes file.
func (s *codeSwarm) submit5(b *bridge.Bridge, task, file, body, summary string) *state.Task {
	s.t.Helper()
	waitWindow(s.t, task+"'s claim, its window closed", func() bool {
		tk := b.State().Tasks[task]
		return tk.Status == "claimed" && tk.Window == nil
	})
	os.WriteFile(filepath.Join(synced(s.t, s.ctx, b, task).Dir, file), []byte(body), 0o644)
	if _, err := b.SubmitCode(s.ctx, task, summary); err != nil {
		s.t.Fatal(err)
	}
	return waitTask(s.t, s.fb, task, "submitted")
}

// waitAuditors waits for task's audit to draw its panel of two, and returns it.
func (s *codeSwarm) waitAuditors(task string) []string {
	s.t.Helper()
	var who []string
	waitFor(s.t, "the audit panel of "+task, func() bool {
		if d := s.fb.State().Tasks[task].Draw; d != nil && d.Stage == 1 && len(d.Drawn) >= 2 {
			who = d.Drawn[:2]
		}
		return who != nil
	})
	return who
}
