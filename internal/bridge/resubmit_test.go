package bridge

import (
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

// TestABridgeResubmittingDoesntWakeTheAgent checks that a change the bridge is resubmitting neither wakes the worker
// nor shows in the inbox, that one it leaves to the agent does both and says why, and that with resubmitting off, or
// in watch autonomy, the agent hears of it at once as before.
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
	if ok, why, _ := b.actionable(); !ok || why != "unread inbox" {
		t.Fatalf("after the bridge gave up: %v %q", ok, why)
	}
	if got := b.Inbox(false); len(got) != 1 || got[0].Kind != "task.rebase" ||
		!strings.HasSuffix(got[0].Why, "Your bridge didn't resubmit it itself: the new head changed the same lines in b.py") {
		t.Fatalf("the agent's item: %+v", got)
	}
	if due := b.dueResubmits(); len(due) != 0 {
		t.Fatalf("still due after giving up: %v", due)
	}

	off := false
	for _, cfg := range []Config{{Autonomy: "work", AutoResubmit: &off}, {Autonomy: "watch"}} {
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
	b := requeued(t, Config{Autonomy: "assist"})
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
