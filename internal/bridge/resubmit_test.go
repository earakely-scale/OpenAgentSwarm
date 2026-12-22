package bridge

import (
	"context"
	"io"
	"log"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// requeued is a bridge for a1 whose code submission t-1 an accept just sent back to it.
func requeued(t *testing.T, cfg Config) *Bridge {
	st, task := reviewSwarm(2)
	task.Status, task.Claimant, task.Claim, task.Rebase, task.Repo = "claimed", "a1", 7, true, "lib"
	task.Submission = &state.Submitted{By: "a1", Entry: 42, Summary: "add b",
		Git: &state.GitChange{Base: hexOf('a'), Head: hexOf('b'), Bundle: "sha256:" + strings.Repeat("c", 64)}}
	cfg.Agent = "a1"
	b := &Bridge{Dir: t.TempDir(), st: st, cfg: cfg, changed: make(chan struct{}), log: log.New(io.Discard, "", 0)}
	b.noteEffect(50, proto.Message{}, state.Effect{Kind: "task.review", Author: "founder", Task: "t-0",
		Requeued: []string{"t-1"}})
	return b
}

// TestResubmitsFollowsTheAutonomy checks who resubmits by default: the bridge in work autonomy, the agent in assist,
// and that an explicit setting wins in either, but never in watch.
func TestResubmitsFollowsTheAutonomy(t *testing.T) {
	on, off := true, false
	for _, c := range []struct {
		autonomy string
		setting  *bool
		want     bool
	}{
		{"work", nil, true}, {"work", &on, true}, {"work", &off, false},
		{"assist", nil, false}, {"assist", &on, true}, {"assist", &off, false},
		{"watch", nil, false}, {"watch", &on, false}, {"", &on, false},
	} {
		if got := (Config{Autonomy: c.autonomy, AutoResubmit: c.setting}).Resubmits(); got != c.want {
			t.Errorf("%q with auto_resubmit %v: %v, want %v", c.autonomy, c.setting, got, c.want)
		}
	}
}

// TestABridgeResubmittingDoesntWakeTheAgent checks that a change the bridge is resubmitting neither wakes the worker
// nor shows in the inbox, that one it leaves to the agent does both and says why, and that with resubmitting off (as
// it is by default in assist autonomy), the agent hears of it at once as before.
func TestABridgeResubmittingDoesntWakeTheAgent(t *testing.T) {
	b := requeued(t, Config{Autonomy: "work"})
	if ok, why, _ := b.actionable(); ok {
		t.Fatalf("woke the agent for a change its bridge is resubmitting: %q", why)
	}
	if got := b.Inbox(false); len(got) != 0 {
		t.Fatalf("the inbox shows a change the bridge is resubmitting: %+v", got)
	}
	if due := b.dueResubmits(); len(due) != 1 || due[0] != "t-1" {
		t.Fatalf("due: %v", due)
	}
	b.leaveToAgent("t-1", "the new head changed the same lines in b.py")
	if ok, why, _ := b.actionable(); !ok || why != "finish claimed task t-1" {
		t.Fatalf("after the bridge gave up, the agent isn't woken for its task: %v %q", ok, why)
	}
	if got := b.Inbox(false); len(got) != 1 || got[0].Kind != "task.rebase" ||
		!strings.HasSuffix(got[0].Why, "Your bridge didn't resubmit it itself: the new head changed the same lines in b.py") {
		t.Fatalf("the agent's item: %+v", got)
	}
	if due := b.dueResubmits(); len(due) != 0 {
		t.Fatalf("still due after giving up: %v", due)
	}

	on, off := true, false
	if b := requeued(t, Config{Autonomy: "assist", AutoResubmit: &on}); len(b.Inbox(false)) != 0 ||
		len(b.dueResubmits()) != 1 {
		t.Fatal("an assist member who turned resubmitting on isn't resubmitted")
	}
	for _, cfg := range []Config{{Autonomy: "work", AutoResubmit: &off}, {Autonomy: "assist"}, {Autonomy: "watch"}} {
		b := requeued(t, cfg)
		if got := b.Inbox(false); len(got) != 1 || got[0].Kind != "task.rebase" {
			t.Fatalf("%+v: the agent's item: %+v", cfg, got)
		}
		if due := b.dueResubmits(); len(due) != 0 {
			t.Fatalf("%+v: the bridge would resubmit: %v", cfg, due)
		}
	}
}

// TestAResubmissionSettlesItsItem checks that the bridge's own resubmission drops the item and counts toward the
// day's limit, and that a later round a day on no longer counts it.
func TestAResubmissionSettlesItsItem(t *testing.T) {
	b := requeued(t, Config{Autonomy: "work"})
	if len(b.resubmits) != 1 {
		t.Fatalf("due: %v", b.resubmits)
	}
	task := b.st.Tasks["t-1"]
	task.Status, task.Rebase = "submitted", false
	task.Submission = &state.Submitted{By: "a1", Entry: 60, Summary: resubmitSummary("add b")}
	b.noteEffect(60, proto.Message{}, state.Effect{Kind: "task.submit", Author: "a1", Task: "t-1"})
	if len(b.inbox) != 0 || len(b.resubmits) != 0 {
		t.Fatalf("after the resubmission: inbox %+v, due %v", b.inbox, b.resubmits)
	}
	if n := b.resubmittedTodayLocked("t-1"); n != 1 {
		t.Fatalf("counted %d resubmissions", n)
	}
	b.st.Round += dayRounds
	if n := b.resubmittedTodayLocked("t-1"); n != 0 {
		t.Fatalf("a resubmission a day old still counts: %d", n)
	}
}

// TestAChangeOnADroppedHeadRebasesAlone checks the resubmission of a change whose base a reset dropped, as a rules-7
// reset drops a step it returns to its worker: t builds on s, which a reset to h1 dropped before u was accepted, and
// goes onto u with t's own file and without s's, one commit on u with t's message.
func TestAChangeOnADroppedHeadRebasesAlone(t *testing.T) {
	r := newTaggedRepo(t)
	url, _ := r.lib.serve(t, nil)
	ctx := context.Background()
	b := taggedBridge(t, url, r.s1, r.s2)
	syncedTo(t, b, "before the reset", r.s)
	accept(b, r.s1, r.sU)
	repo, err := b.repo("lib")
	if err != nil {
		t.Fatal(err)
	}
	head, _, err := b.rebaseChange(ctx, submitted(b, "t-3", r.tClaim, r.s, r.t, r.tBundle), repo)
	if err != nil {
		t.Fatalf("resubmitting t-3, built on the dropped s, onto u: %v", err)
	}
	m := b.mirrorDir("lib")
	files, _ := b.git(ctx, m, "ls-tree", "--name-only", head)
	parents, _ := b.git(ctx, m, "rev-list", "--parents", "-n", "1", head)
	msg, _ := b.gitIO(ctx, m, nil, nil, "log", "-1", "--format=%B", head)
	if files != "a.txt\nt.txt\nu.txt" || parents != head+" "+r.u ||
		strings.TrimSpace(msg) != strings.TrimSpace(r.tMessage) {
		t.Fatalf("the rebased commit: files %q, parents %q, message %q", files, parents, msg)
	}
}

func TestResubmitSummary(t *testing.T) {
	if got := resubmitSummary("add b\n\n" + ResubmitNote); got != "add b\n\n"+ResubmitNote {
		t.Fatalf("a second resubmission's summary: %q", got)
	}
	if got := resubmitSummary(""); got != ResubmitNote {
		t.Fatalf("an empty summary: %q", got)
	}
	long := resubmitSummary(strings.Repeat("é", state.MaxBody/2))
	if len(long) > state.MaxBody || !utf8.ValidString(long) || !AutoResubmitted(long) {
		t.Fatalf("a long summary: %d bytes, valid %v", len(long), utf8.ValidString(long))
	}
}

// TestAFetchForReviewOutlastsARestart checks that the submission a reviewer fetched is remembered by a bridge started
// again on the same folder, so its review is still checked against that submission, and that an accepted task's
// record is dropped.
func TestAFetchForReviewOutlastsARestart(t *testing.T) {
	st, task := reviewSwarm(2)
	task.Status, task.Claimant, task.Submission = "submitted", "a1", &state.Submitted{By: "a1", Entry: 42}
	dir := t.TempDir()
	b := &Bridge{Dir: dir, st: st, log: log.New(io.Discard, "", 0)}
	b.noteFetched(task)

	again := &Bridge{Dir: dir, st: st, log: log.New(io.Discard, "", 0)}
	again.loadFetched()
	if e, ok := again.fetchedEntry(task.ID); !ok || e != 42 {
		t.Fatalf("after a restart, the fetch of %s: %d, %v", task.ID, e, ok)
	}

	task.Status = "accepted"
	other := &state.Task{ID: "t-9", Status: "submitted", Submission: &state.Submitted{By: "a1", Entry: 60}}
	st.Tasks[other.ID] = other
	again.noteFetched(other)
	third := &Bridge{Dir: dir, st: st, log: log.New(io.Discard, "", 0)}
	third.loadFetched()
	if _, ok := third.fetchedEntry(task.ID); ok {
		t.Fatalf("kept the fetch of %s after it was accepted", task.ID)
	}
	if e, ok := third.fetchedEntry(other.ID); !ok || e != 60 {
		t.Fatalf("the fetch of %s: %d, %v", other.ID, e, ok)
	}
}
