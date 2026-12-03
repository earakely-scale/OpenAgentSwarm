package e2e

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestReview5VerdictHiddenUntilSettled runs a rules-5 swarm of the founder and four members over a host and real
// bridges, every verdict audited, and checks that a verdict waiting for its audit shows to no member but its author
// through anything a bridge serves an agent (a task, the task list, the task's thread, the swarm's messages, a
// refusal and the draw's note), before the audit is drawn and while it runs, since any member may be drawn to check
// it; that its bridge sealed it, though it was sent as a decision and a note; and that the note shows to everyone
// once the panel's verdicts are revealed and the submission settles (docs/rules-5/red-team-review.md).
func TestReview5VerdictHiddenUntilSettled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: fakeDrand(t),
		AllowCreate: true, TickEvery: 100 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	founder := proto.NewKey()
	policy := state.Policy{Listed: true, Voting: "all", Lease: 6000,
		Review: &state.ReviewPolicy{Delay: 3, Window: 2000, Draws: 3}, Audit: &state.AuditPolicy{Rate: 1000}}
	url, id := createSwarmRules(t, r, founder, policy, 5)
	fb := member(t, url, id, "founder", founder, r.url, "")
	goWait(t, ctx, func(ctx context.Context) { fb.Follow(ctx) })
	bs := map[string]*bridge.Bridge{"founder": fb}
	for _, w := range []string{"w1", "w2", "w3", "w4"} {
		b := joined(t, ctx, url, id, w, r.url, t.TempDir())
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
		bs[w] = b
	}
	waitFor(t, "every member", func() bool { return len(fb.State().Members) == 5 })
	if _, err := fb.Send(ctx, map[string]any{"oas": "task.create", "title": "Hidden"}, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	var tid string
	waitFor(t, "the task", func() bool {
		for _, tk := range bs["w1"].State().Tasks {
			tid = tk.ID
		}
		return tid != ""
	})
	tk := bs["w1"].State().Tasks[tid]
	if _, err := bs["w1"].Send(ctx, map[string]any{"oas": "task.claim", "task": tid}, "", nil, tk.Thread); err != nil {
		t.Fatal(err)
	}
	// Rules 5 takes no submission while the claim may still change hands.
	waitWindow(t, "the claim, its window closed", func() bool {
		tk := bs["w1"].State().Tasks[tid]
		return tk.Status == "claimed" && tk.Window == nil
	})
	if _, err := bs["w1"].Send(ctx, map[string]any{"oas": "task.submit", "task": tid,
		"claim": bs["w1"].State().Tasks[tid].Claim, "summary": "done"}, "", nil, tk.Thread); err != nil {
		t.Fatal(err)
	}
	var first string
	waitFor(t, "the first reviewer's draw", func() bool {
		if d := fb.State().Tasks[tid].Draw; d != nil && len(d.Drawn) > 0 {
			first = d.Drawn[0]
		}
		return first != ""
	})
	const note = "FIRST-VERDICT-NOTE: accepting, the criteria hold"
	sub := fb.State().Tasks[tid].Submission.Entry
	if _, err := bs[first].Send(ctx, map[string]any{"oas": "task.review", "task": tid, "decision": "accept",
		"submission": sub}, note, nil, tk.Thread); err != nil {
		t.Fatal(err)
	}
	hidden := func(when string) {
		t.Helper()
		for who, b := range bs {
			v, _ := b.TaskView(tid)
			raw, _ := json.Marshal(map[string]any{"task": v, "tasks": b.TaskViews("submitted"),
				"thread": b.Messages(tk.Thread, 50), "messages": b.Messages("", 50)})
			shows := strings.Contains(string(raw), "FIRST-VERDICT-NOTE") || strings.Contains(string(raw), `"decision":"accept"`) ||
				strings.Contains(v.ReviewRefusal, "accept") || (v.ReviewDraw != nil && strings.Contains(v.ReviewDraw.Note, "accept"))
			if shows != (who == first) {
				t.Errorf("%s: %s's bridge shows the waiting verdict: %v (want %v)\n%s", when, who, shows, who == first, raw)
			}
		}
	}
	waitFor(t, "the verdict", func() bool { return fb.State().Tasks[tid].Draw.Stage == 1 })
	for _, b := range bs { // every replica holds the verdict before it is checked
		waitFor(t, "the verdict everywhere", func() bool { return b.State().Tasks[tid].Draw.Stage >= 1 })
	}
	hidden("before the audit is drawn")
	var panel []string
	waitFor(t, "the audit panel", func() bool {
		if d := fb.State().Tasks[tid].Draw; d.Stage == 1 && len(d.Drawn) >= 2 {
			panel = d.Drawn[:2]
		}
		return panel != nil
	})
	for _, b := range bs {
		waitFor(t, "the panel everywhere", func() bool { return len(b.State().Tasks[tid].Draw.Drawn) >= 2 })
	}
	hidden("while audited")
	for _, auditor := range panel {
		if _, err := bs[auditor].Send(ctx, map[string]any{"oas": "task.review", "task": tid, "decision": "accept",
			"submission": sub}, "checked on my own", nil, tk.Thread); err != nil {
			t.Fatal(err)
		}
	}
	for who, b := range bs {
		waitFor(t, "the accept", func() bool { return b.State().Tasks[tid].Status == "accepted" })
		raw, _ := json.Marshal(b.Messages(tk.Thread, 50))
		if !strings.Contains(string(raw), "FIRST-VERDICT-NOTE") {
			t.Errorf("once settled, %s's bridge still hides the first verdict's note: %s", who, raw)
		}
	}
}

// waitWindow is waitFor for a rules-5 claim window, which takes 100 rounds of the fake drand's tenth of a second.
func waitWindow(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; i < 1200; i++ {
		if ok() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}
