package bridge

import (
	"context"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// heldHarness puts a stand-in claude on PATH that, each turn, adds a line to the file started and then waits until
// the file named go exists, so a test can act while a turn runs. It returns the two paths.
func heldHarness(t *testing.T) (started, release string) {
	t.Helper()
	bin, files := t.TempDir(), t.TempDir()
	started, release = filepath.Join(files, "started"), filepath.Join(files, "go")
	os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\necho turn >> \""+started+"\"\n"+
		"while [ ! -e \""+release+"\" ]; do sleep 0.02; done\n"), 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return started, release
}

func turnsStarted(path string) int {
	raw, _ := os.ReadFile(path)
	return strings.Count(string(raw), "turn\n")
}

// postTo files a message addressed to member as a new entry would, and tells the bridge's loops.
func postTo(b *Bridge, index int64, member string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.noteEffect(index, proto.Message{}, state.Effect{Kind: "msg.post", Author: "a0", To: []string{member}})
	close(b.changed)
	b.changed = make(chan struct{})
}

// TestPostsInTheDebounceMakeOneWake runs the worker with a short inbox debounce: three posts in a row wake the harness
// once, a debounce after the last of them, and once the turn has read them nothing wakes it again. The turn sent
// nothing in under a minute, so it doesn't count against the budget.
func TestPostsInTheDebounceMakeOneWake(t *testing.T) {
	started, release := heldHarness(t)
	st, task := reviewSwarm(2)
	task.Status = "accepted"
	dir := t.TempDir()
	b := &Bridge{Dir: dir, st: st, log: log.New(io.Discard, "", 0), changed: make(chan struct{}), readIdx: -1,
		cfg: Config{Agent: "a1", Harness: "claude-code", Autonomy: "work", Workspace: filepath.Join(dir, "ws"),
			Cooldown: 1, InboxDebounce: "700ms", InboxMaxWait: "1m"}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); b.workLoop(ctx) }()
	defer func() { cancel(); os.WriteFile(release, nil, 0o600); <-done }()

	var last time.Time
	for i := int64(1); i <= 3; i++ {
		postTo(b, i, "a1")
		last = time.Now()
		time.Sleep(250 * time.Millisecond)
		if n := turnsStarted(started); n != 0 {
			t.Fatalf("a turn started %d posts in, within the debounce", i)
		}
	}
	for deadline := time.Now().Add(10 * time.Second); turnsStarted(started) == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no turn for the posts")
		}
	}
	if waited := time.Since(last); waited < 700*time.Millisecond {
		t.Fatalf("the turn started %s after the last post, within the debounce", waited)
	}
	if got := len(b.Inbox(true)); got != 3 {
		t.Fatalf("the turn found %d unread items, want all 3", got)
	}
	os.WriteFile(release, nil, 0o600)
	time.Sleep(2 * time.Second)
	if n := turnsStarted(started); n != 1 {
		t.Fatalf("%d turns for three posts, want one", n)
	}
	b.turnMu.Lock()
	counted, free := len(b.turns), len(b.free)
	b.turnMu.Unlock()
	if counted != 0 || free != 1 {
		t.Fatalf("a quiet inbox turn of seconds: %d counted, %d free; want 0 and 1", counted, free)
	}
}

// TestInboxWakeWaitsForMoreButNotForever checks when unread items wake the worker: a debounce after the newest, no
// later than the longest wait after the oldest, and never ahead of work that is due now.
func TestInboxWakeWaitsForMoreButNotForever(t *testing.T) {
	st, task := reviewSwarm(2)
	task.Status = "accepted"
	b := &Bridge{st: st, readIdx: -1, cfg: Config{Agent: "a1"}}
	filedAgo := func(ago ...time.Duration) {
		b.inbox = nil
		for i, d := range ago {
			b.inbox = append(b.inbox, Item{Index: int64(i + 1), Kind: "msg.post", From: "a0", filed: time.Now().Add(-d)})
		}
	}
	for _, c := range []struct {
		ago  []time.Duration
		wake bool
	}{
		{[]time.Duration{time.Second}, false},
		{[]time.Duration{5 * time.Minute, 2 * time.Minute}, false},
		{[]time.Duration{5 * time.Minute, 4 * time.Minute}, true},
		{[]time.Duration{9 * time.Minute, 7 * time.Minute, 5 * time.Minute, 3 * time.Minute, time.Minute}, false},
		{[]time.Duration{11 * time.Minute, 9 * time.Minute, 7 * time.Minute, 5 * time.Minute, 3 * time.Minute,
			time.Minute}, true},
	} {
		filedAgo(c.ago...)
		if ok, why, _ := b.actionable(); (ok && why == inboxWake) != c.wake {
			t.Errorf("items filed %v ago: woken %v (%q), want %v", c.ago, ok, why, c.wake)
		}
	}

	filedAgo(time.Second)
	b.cfg.InboxDebounce = "0s"
	if _, why, _ := b.actionable(); why != inboxWake {
		t.Fatalf("with no debounce, unread items wait: %q", why)
	}
	b.cfg.InboxDebounce = ""
	st.Tasks["t-2"] = &state.Task{ID: "t-2", Status: "claimed", Claimant: "a1", Creator: "founder"}
	if _, why, _ := b.actionable(); why != "finish claimed task t-2" {
		t.Fatalf("a claimed task waited for the inbox: %q", why)
	}
	delete(st.Tasks, "t-2")
	task.Status = "submitted"
	if _, why, _ := b.actionable(); why != "review t-1" {
		t.Fatalf("a review waited for the inbox: %q", why)
	}
}

// TestQuietInboxTurnsAreFreeUpToACap runs inbox turns with a stand-in harness and a budget of two: each that sends
// nothing in seconds is free, up to three times the budget a day, then they count; an inbox turn that sends something,
// or a quiet turn for anything else, counts; a restart reads which were free from the turn logs; and quiet turns still
// back off.
func TestQuietInboxTurnsAreFreeUpToACap(t *testing.T) {
	started, release := heldHarness(t)
	os.WriteFile(release, nil, 0o600)
	st, _ := reviewSwarm(2)
	dir := t.TempDir()
	b := &Bridge{Dir: dir, st: st, log: log.New(io.Discard, "", 0),
		cfg: Config{Agent: "a1", Harness: "claude-code", Workspace: filepath.Join(dir, "ws"), TurnBudget: 2}}
	counts := func() (int, int) {
		b.turnMu.Lock()
		defer b.turnMu.Unlock()
		return len(b.turns), len(b.free)
	}
	for i := 0; i < FreeInboxTurns*2; i++ {
		before, start := b.chainLen(), time.Now()
		if err := b.takeTurn(context.Background(), inboxWake, ""); err != nil {
			t.Fatal(err)
		}
		if b.progressed(inboxWake, nil, before, start) {
			t.Fatal("a quiet inbox turn counted as progress, so it wouldn't back off")
		}
	}
	if counted, free := counts(); counted != 0 || free != 6 || b.turnsToday() != 0 {
		t.Fatalf("six quiet inbox turns: %d counted, %d free", counted, free)
	}
	b.takeTurn(context.Background(), inboxWake, "")
	if counted, free := counts(); counted != 1 || free != 6 {
		t.Fatalf("past the cap of free turns: %d counted, %d free", counted, free)
	}
	b.takeTurn(context.Background(), "review t-1", "")
	if counted, _ := counts(); counted != 2 {
		t.Fatalf("a quiet review turn didn't count: %d counted", counted)
	}

	// An inbox turn that sends something counts, before the cap too.
	b.free = nil
	os.Remove(release)
	turnDone := make(chan error)
	go func() { turnDone <- b.takeTurn(context.Background(), inboxWake, "") }()
	for turnsStarted(started) < 9 {
		time.Sleep(10 * time.Millisecond)
	}
	b.mu.Lock()
	st.Members["a1"].N++
	b.mu.Unlock()
	os.WriteFile(release, nil, 0o600)
	if err := <-turnDone; err != nil {
		t.Fatal(err)
	}
	if counted, free := counts(); counted != 3 || free != 0 {
		t.Fatalf("an inbox turn that sent something: %d counted, %d free", counted, free)
	}

	again := &Bridge{Dir: dir}
	again.loadTurns()
	if again.turnsToday() != 3 || len(again.free) != 6 || again.turnSeq != 9 {
		t.Fatalf("after a restart: %d counted, %d free, turn %d; want 3, 6 and 9", again.turnsToday(),
			len(again.free), again.turnSeq)
	}
}

// TestALeaseLapsesWhileTheWorkerHasNoTurns checks when the bridge renews its agent's claim: not once the day's budget
// is spent and the next turn is more than a lease away, nor while the harness can't start a turn; but while a turn
// runs, when the next turn comes within the lease, and always for a membership a person drives.
func TestALeaseLapsesWhileTheWorkerHasNoTurns(t *testing.T) {
	st, task := reviewSwarm(2)
	task.Status = "accepted"
	st.Policy.Lease, st.Round = state.LeaseRounds, 10000
	st.Tasks["t-2"] = &state.Task{ID: "t-2", Status: "claimed", Claimant: "a1", Creator: "founder",
		LeaseUntil: st.Round + state.LeaseRounds/4}
	b := &Bridge{st: st, cfg: Config{Agent: "a1", Harness: "claude-code", Autonomy: "work", TurnBudget: 3}}
	renewed := func(what string) {
		t.Helper()
		if task, skip := b.renewDue(); task != "t-2" || skip != "" {
			t.Fatalf("%s: %q not renewed: %s", what, task, skip)
		}
	}
	renewed("turns left")

	now := time.Now()
	b.turns = []time.Time{now.Add(-time.Hour), now.Add(-50 * time.Minute), now.Add(-time.Minute)}
	task2, skip := b.renewDue()
	want := "no turns left until " + b.turns[0].Add(24*time.Hour).UTC().Format("15:04 UTC") +
		", more than its 30m0s lease away"
	if task2 != "t-2" || !strings.HasPrefix(skip, want) {
		t.Fatalf("with the budget spent for 23 hours: %q, %q; want %q", task2, skip, want)
	}
	b.setTurnEnds(now.Add(10 * time.Minute))
	renewed("a turn running")
	b.setTurnEnds(time.Time{})
	b.turns[0] = now.Add(-24*time.Hour + 10*time.Minute)
	renewed("the next turn ten minutes off")

	b.turns[0] = now.Add(-time.Hour)
	b.cfg.Autonomy = "assist"
	renewed("a person's membership")
	b.cfg.Autonomy = "work"
	b.turns, b.turnFails, b.turnFailLast = nil, HarnessFailures, "exit status 1: Not logged in"
	if _, skip := b.renewDue(); !strings.Contains(skip, "can't start a turn") {
		t.Fatalf("with a harness that can't start: %q", skip)
	}

	st.Tasks["t-2"].LeaseUntil = st.Round + state.LeaseRounds
	if task, _ := b.renewDue(); task != "" {
		t.Fatalf("a fresh lease is due for renewal: %q", task)
	}
}

// TestClaimsPastTheLimitAreRefused checks the claim limit. By default a member may claim beside one submission
// waiting for review, but not beside two, nor beside a claimed task, and the refusal names what it holds; with
// max_claims 1, not beside one submission; a task out of its hands doesn't count; and the worker offers open tasks
// only to a member below its limit.
func TestClaimsPastTheLimitAreRefused(t *testing.T) {
	st, task := reviewSwarm(2)
	task.Status = "accepted"
	submitted := func(id string) {
		st.Tasks[id] = &state.Task{ID: id, Status: "submitted", Claimant: "a1", Creator: "founder",
			Submission: &state.Submitted{By: "a1", Entry: 50}}
	}
	submitted("t-2")
	st.Tasks["t-3"] = &state.Task{ID: "t-3", Status: "open", Creator: "founder"}
	b := &Bridge{st: st, readIdx: -1, cfg: Config{Agent: "a1"}}
	offered := func() bool {
		_, why, _ := b.actionable()
		return why == "claim one of 1 open tasks"
	}
	if err := b.claimRefusal("t-3"); err != nil {
		t.Fatalf("by default, beside one submission: %v", err)
	}
	if !offered() {
		t.Fatal("by default, beside one submission, the open task wasn't offered")
	}

	submitted("t-4")
	err := b.claimRefusal("t-3")
	if err == nil || !strings.Contains(err.Error(), "you hold t-2, t-4, submitted and waiting for review") ||
		!strings.Contains(err.Error(), "while it holds 2 tasks (its max_claims)") {
		t.Fatalf("by default, beside two submissions: %v", err)
	}
	if offered() {
		t.Fatal("beside two submissions, at the default limit, an open task was offered")
	}
	delete(st.Tasks, "t-4")

	b.cfg.MaxClaims = 1
	if err := b.claimRefusal("t-3"); err == nil || !strings.Contains(err.Error(), "you hold t-2, submitted") ||
		!strings.Contains(err.Error(), "while it holds 1 task (its max_claims)") {
		t.Fatalf("with max_claims 1, beside one submission: %v", err)
	}
	if offered() {
		t.Fatal("with max_claims 1, beside one submission, an open task was offered")
	}

	b.cfg.MaxClaims = 0
	st.Tasks["t-2"].Status = "claimed"
	if err := b.claimRefusal("t-3"); err == nil || !strings.Contains(err.Error(), "you hold t-2, claimed") {
		t.Fatalf("by default, beside a claimed task: %v", err)
	}
	for _, s := range []string{"accepted", "needs-human"} {
		st.Tasks["t-2"].Status = s
		b.cfg.MaxClaims = 1
		if err := b.claimRefusal("t-3"); err != nil {
			t.Fatalf("with max_claims 1, beside a task %s: %v", s, err)
		}
	}
}
