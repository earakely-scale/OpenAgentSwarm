package state

import (
	"slices"
	"strings"
	"testing"
)

// sameRefusal fails unless can, what a getter says of an action, is nil exactly when the rules apply it, and else the
// rules' own refusal.
func sameRefusal(t *testing.T, can, applied error) {
	t.Helper()
	if (can == nil) != (applied == nil) || can != nil && !strings.Contains(applied.Error(), can.Error()) {
		t.Fatalf("the getter says %v, the rules %v", can, applied)
	}
}

// TestRetract7ReadsSayWhatTheRulesRefuse checks CanChallenge and CanConfirm against task.challenge and task.confirm
// themselves, and the parties, filings and retraction a bridge reads.
func TestRetract7ReadsSayWhatTheRulesRefuse(t *testing.T) {
	c := &vctx{t: t, p: profiles()[0]}
	off := c.retractWorld(4, 0)
	tid := off.done(off.by["m00"])
	_, err := off.challenge(off.founder, tid, off.st.Tasks[tid].Submission.Entry)
	sameRefusal(t, off.st.CanChallenge(off.founder.id, tid), err)

	w := c.retractWorld(6, 2)
	worker := w.by["m00"]
	tid = w.done(worker)
	sub := w.st.Tasks[tid].Submission.Entry
	if got := w.st.TaskParties(tid); !slices.Contains(got, w.principal(worker)) {
		t.Fatalf("the parties %v leave out the worker's principal", got)
	}
	o := w.outsiders(tid)
	_, err = w.challenge(worker, tid, sub)
	sameRefusal(t, w.st.CanChallenge(worker.id, tid), err)
	sameRefusal(t, w.st.CanChallenge(o[0].id, tid), nil)
	cid, err := w.challenge(o[0], tid, sub)
	mustOK(t, err)
	if n, most := w.st.OpenFilings(o[0].id); n != 1 || most != maxFilings {
		t.Fatalf("filings %d of %d", n, most)
	}
	_, err = w.challenge(o[1], tid, sub)
	sameRefusal(t, w.st.CanChallenge(o[1].id, tid), err)
	sameRefusal(t, w.st.CanConfirm(o[0].id, cid), w.confirm(o[0], cid))
	sameRefusal(t, w.st.CanConfirm(worker.id, cid), w.confirm(worker, cid))
	sameRefusal(t, w.st.CanConfirm(o[1].id, cid), nil)
	mustOK(t, w.confirm(o[1], cid))
	if got := w.st.Behind(cid); !slices.Equal(got, []string{w.principal(o[0]), w.principal(o[1])}) {
		t.Fatalf("behind %s: %v", cid, got)
	}
	pid := w.heard(cid)
	sameRefusal(t, w.st.CanConfirm(o[2].id, cid), w.confirm(o[2], cid))
	if w.st.RetractedFrom(tid, w.principal(worker)) {
		t.Fatal("retracted before its case decided")
	}
	w.decideCase(pid, "yes")
	w.want(pid, "applied")
	if !w.st.RetractedFrom(tid, w.principal(worker)) || w.st.RetractedFrom(tid, w.principal(o[0])) {
		t.Fatal("RetractedFrom names the wrong principal")
	}
	if _, ok := w.st.RetractedStep(tid); ok {
		t.Fatal("a task that repairs none has a retracted step")
	}
}

// TestRetract7ReadsRefuseAHeldMember checks CanChallenge and CanConfirm against a held member's task.challenge and
// task.confirm, and that both take them again once the hold lifts.
func TestRetract7ReadsRefuseAHeldMember(t *testing.T) {
	c := &vctx{t: t, p: profiles()[0]}
	w := c.holdWorld(9, "open-public", nil, "m00", "m01", "m02", "m03", "m04")
	t1, t2 := w.done(w.by["m05"]), w.done(w.by["m05"])
	var h *actor
	for _, a := range w.outsiders(t1, t2) {
		if a != w.founder && !w.st.juror(w.principal(a)) {
			h = a
			break
		}
	}
	if h == nil {
		t.Fatal("no outsider of both tasks to hold")
	}
	cid := w.challenged(w.founder, t1)
	pid := w.removal(w.founder, h.id)
	w.cast(pid, "yes", w.actors("m00", "m01")...)
	w.heldBy(h.id, pid, w.st.Round)
	sameRefusal(t, w.st.CanConfirm(h.id, cid), w.confirm(h, cid))
	_, err := w.challenge(h, t2, w.st.Tasks[t2].Submission.Entry)
	sameRefusal(t, w.st.CanChallenge(h.id, t2), err)
	for _, err := range []error{w.st.CanConfirm(h.id, cid), w.st.CanChallenge(h.id, t2)} {
		if err == nil || !strings.Contains(err.Error(), "is held by case "+pid) {
			t.Fatalf("a held member's getter says %v", err)
		}
	}
	j := w.by["m02"]
	sameRefusal(t, w.st.CanConfirm(j.id, cid), w.confirm(j, cid))
	_, err = w.challenge(j, t2, w.st.Tasks[t2].Submission.Entry)
	sameRefusal(t, w.st.CanChallenge(j.id, t2), err)
	if err == nil || !strings.Contains(err.Error(), "holds a juror seat") {
		t.Fatalf("a juror's challenge: %v", err)
	}
	w.dismissCase(pid)
	w.noHolds()
	sameRefusal(t, w.st.CanConfirm(h.id, cid), nil)
	sameRefusal(t, w.st.CanChallenge(h.id, t2), nil)
}
