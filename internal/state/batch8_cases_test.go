package state

import (
	"fmt"
	"slices"
	"testing"
)

// held is a vector's swarm whose members hold its log.
type held struct{ *vw }

func hold(v *vw) held {
	v.st.Rules, v.st.supports = 8, 8
	v.st.holdByMembers(heldSeats(4))
	return held{v}
}

func defaultWorld(t *testing.T) *vctx { return &vctx{t: t, p: profiles()[0]} }

// say is a's next message, for a batch.
func (h held) say(a *actor, action any) LoggedEntry {
	a.seen = testSeen
	id, m := a.msg(h.t, h.st.SwarmID, inText(action, ""), "")
	a.n, a.last = a.n+1, id
	return LoggedEntry{ID: id, Message: m}
}

func (h held) on(a *actor, kind, tid string) LoggedEntry {
	act := map[string]any{"oas": kind}
	if tid != "" {
		act["task"] = tid
	}
	return h.say(a, act)
}

// batch logs es, each of which must have an effect, then brings the clock to now, or leaves it if it is there.
func (h held) batch(now uint64, es ...LoggedEntry) BatchResult {
	h.t.Helper()
	b := Batch{Entries: es, Roots: testRoots}
	if now > h.st.Round {
		_, err := h.st.ApplyBatch(h.st.Entries, b)
		mustOK(h.t, err)
		b.Steps = signedRounds(h.st, now)
		mustOK(h.t, h.st.UndoBatches(1))
	}
	res, err := h.st.ApplyBatch(h.st.Entries, b)
	mustOK(h.t, err)
	for i, o := range res.Entries {
		if o.Refused != nil {
			h.t.Fatalf("entry %d has no effect: %v", i, o.Refused)
		}
	}
	return res
}

func (h held) due(want uint64) {
	h.t.Helper()
	if got, ok := h.st.StepDue(); !ok || got != want {
		h.t.Fatalf("at round %d the next step is due at %d (%t), not %d", h.st.Round, got, ok, want)
	}
}

func (h held) task() (string, LoggedEntry) {
	e := h.say(h.founder, map[string]any{"oas": "task.create", "title": "work"})
	return h.st.NewID("t-", e.ID), e
}

// A claim's window starts at a step, a claim on its way at its end is still a bid, and the draw's round is set only
// after the bids are fixed.
func TestBatchClaims(t *testing.T) {
	h := hold(defaultWorld(t).allocWorld(4))
	s := h.st
	one, e1 := h.task()
	two, e2 := h.task()
	h.batch(0, e1, e2, h.on(h.m[0], "task.claim", one), h.on(h.m[1], "task.claim", two), h.on(h.m[2], "task.claim", two))
	h.due(s.Round)
	h.batch(s.Round + 7)
	end := s.Round + ClaimWindowRounds
	if w := s.Tasks[two].Window; w.Close != end || w.Draw != 0 {
		t.Fatalf("the window is %+v, not one that closes at %d", w, end)
	}
	h.due(end)
	h.batch(end + 3)
	if s.Tasks[one].Window == nil || !s.CloseDue() {
		t.Fatal("the step that reached the end closed the window")
	}
	h.batch(0, h.on(h.m[3], "task.claim", two)) // on its way when the end came
	if s.Tasks[one].Window != nil || s.Tasks[one].Claimant != h.m[0].id {
		t.Fatal("the only bid's claim doesn't stand")
	}
	w := s.Tasks[two].Window
	if len(w.Bids) != 3 || w.Draw != 0 {
		t.Fatalf("after the close the window is %+v", w)
	}
	late := h.on(h.m[0], "task.claim", two)
	res, err := s.ApplyBatch(s.Entries, Batch{Roots: testRoots, Entries: []LoggedEntry{late}})
	mustOK(t, err)
	if res.Entries[0].Refused == nil {
		t.Fatal("a claim after the close is a bid")
	}
	h.due(s.Round)
	h.batch(s.Round + 5)
	draw := s.Round + minDrawDelay
	if w := s.Tasks[two].Window; w.Draw != draw {
		t.Fatalf("the draw is at %d, not %d", w.Draw, draw)
	}
	h.due(draw)
	if res := h.batch(draw + 40); !slices.Equal(res.Stepped.Assigned, []string{two}) {
		t.Fatalf("the draw assigned %v", res.Stepped.Assigned)
	}
	if k := s.Tasks[two]; k.Window != nil || !slices.Contains([]string{"m01", "m02", "m03"}, k.Claimant) {
		t.Fatalf("after its draw the task is %+v", k)
	}
}

// What a batch says it leaves unclosed stays open for the next one, and a lease's end is no different.
func TestBatchLeaves(t *testing.T) {
	h := hold(defaultWorld(t).allocWorld(2))
	s := h.st
	tid, e := h.task()
	h.batch(s.Round+1, e, h.on(h.m[0], "task.claim", tid))
	h.batch(s.Tasks[tid].Window.Close)
	h.batch(0)
	h.batch(s.Tasks[tid].LeaseUntil)
	closed := s.ClosedRound
	_, err := s.ApplyBatch(s.Entries, Batch{Unclosed: true})
	mustOK(t, err)
	if s.Tasks[tid].Status != "claimed" || s.ClosedRound != closed || !s.CloseDue() {
		t.Fatal("a batch that closes nothing ended the lease")
	}
	h.batch(0, h.on(h.m[0], "task.renew", tid))
	if s.Tasks[tid].Status != "claimed" || s.CloseDue() {
		t.Fatal("a renewal that was on its way doesn't count")
	}
	h.batch(s.Round + 9) // the renewed lease starts here
	h.batch(s.Tasks[tid].LeaseUntil)
	h.batch(0)
	if s.Tasks[tid].Status != "open" {
		t.Fatalf("after its lease the task is %s", s.Tasks[tid].Status)
	}
}

// A submission's reviewers are drawn one at a time: each next round is set only once the last one's time is up, and
// after the policy's draws the review opens to everyone.
func TestBatchReviews(t *testing.T) {
	v := defaultWorld(t).allocWorld(8)
	h, tid := held{v}, v.submitted(v.m[0])
	hold(v)
	s := h.st
	h.batch(0)
	_, window, draws := s.reviewPolicy()
	for k := 1; k <= int(draws); k++ {
		h.due(s.Round)
		h.batch(s.Round + 2)
		d := s.Tasks[tid].Draw
		if len(d.Rounds) != k || d.Rounds[k-1] != s.Round+minDrawDelay || d.Made != k-1 {
			t.Fatalf("draw %d is set as %+v at round %d", k, d, s.Round)
		}
		h.batch(d.Rounds[k-1] + 4)
		d = s.Tasks[tid].Draw
		if d.Made != k || len(d.Rounds) != k || d.OpenRound != s.Round+window {
			t.Fatalf("after draw %d at round %d it is %+v", k, s.Round, d)
		}
		h.batch(d.OpenRound)
		if s.Tasks[tid].Draw.Next {
			t.Fatal("the next draw came before the last reviewer's entries")
		}
		h.batch(0)
	}
	d := s.Tasks[tid].Draw
	if d.Next || d.Unscheduled() || len(slices.Compact(slices.Sorted(slices.Values(d.Drawn)))) != int(draws) {
		t.Fatalf("after the last draw it is %+v", d)
	}
}

// A panel's empty seats are drawn again once its members have had their time, and a vote on its way then still counts.
func TestBatchPanels(t *testing.T) {
	w := defaultWorld(t).panelWorld(11, map[string]any{"window": Window{Min: 2000, Max: 2 * DayRounds}})
	h := hold(w.vw)
	s := h.st
	e := h.say(h.founder, map[string]any{"oas": "proposal.create", "change": map[string]string{"type": "member.remove",
		"value": "m10"}, "rationale": "because", "evidence": []int64{0}})
	pid := s.NewID("p-", e.ID)
	h.batch(s.Round+2, e)
	c := s.Proposals[pid].Panel
	if c.Round != s.Round+minDrawDelay || c.Until != 0 {
		t.Fatalf("the panel is %+v at round %d", c, s.Round)
	}
	h.batch(c.Round + 3)
	c = s.Proposals[pid].Panel
	first := slices.Clone(c.Drawn)
	if len(first) != 5 || c.Until != s.Round+c.Window {
		t.Fatalf("the panel drawn is %+v at round %d", c, s.Round)
	}
	h.batch(c.Until)
	vote := h.say(h.by[first[0]], map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "no"})
	h.batch(0, vote)
	c = s.Proposals[pid].Panel
	if c.Round != 0 || c.Until != 0 || !slices.Equal(c.Drawn, first) {
		t.Fatalf("once the time is up the panel is %+v", c)
	}
	h.due(s.Round)
	h.batch(s.Round + 1)
	h.batch(s.Proposals[pid].Panel.Round)
	c = s.Proposals[pid].Panel
	if c.Drawn[0] != first[0] || !slices.Equal(slices.Sorted(slices.Values(c.Passed)), slices.Sorted(slices.Values(first[1:]))) {
		t.Fatalf("drawn again, %v is %v with %v passed over", first, c.Drawn, c.Passed)
	}
	for _, m := range c.Drawn[1:] {
		if slices.Contains(first, m) {
			t.Fatalf("%s is drawn again", m)
		}
	}
}

// A step is due within an hour while something is open, and at a day's end only if an entry was logged in it.
func TestBatchStepsDue(t *testing.T) {
	h := hold(defaultWorld(t).allocWorld(1))
	s := h.st
	h.batch(0)
	if at, ok := s.StepDue(); ok {
		t.Fatalf("with nothing open a step is due at %d", at)
	}
	_, e := h.task()
	h.batch(0, e)
	day := s.Round - s.Round%DayRounds + DayRounds
	h.due(day)
	h.batch(day + 30)
	if s.Day == nil || s.Day.Round != day {
		t.Fatalf("the day is %+v, not %d", s.Day, day)
	}
	if at, ok := s.StepDue(); ok {
		t.Fatalf("after an idle day's end a step is due at %d", at)
	}
	h.batch(s.Round + 3*DayRounds)
	if want := s.Round - s.Round%DayRounds; s.Day.Round != want {
		t.Fatalf("after three days the day is %d, not %d", s.Day.Round, want)
	}
	h.batch(s.Round+1, h.say(h.founder, map[string]any{"oas": "proposal.create",
		"change": map[string]string{"type": "goal.set", "value": "Another"}, "rationale": "because"}))
	for _, p := range s.Proposals {
		p.MinRound, p.MaxRound = s.Round+2*hourlyStep, s.Round+3*hourlyStep
	}
	h.due(s.Round + hourlyStep)
	h.batch(s.Round + hourlyStep)
	h.due(s.Round + hourlyStep)
}

// The first step that members make carries the newest daily boundary at or before it, even one the clock is past, so
// that the order of leaders never rests on a round its proposer picked.
func TestBatchFirstStepGivesTheDay(t *testing.T) {
	h := hold(defaultWorld(t).allocWorld(1))
	s := h.st
	start, day := s.Round, s.Round-s.Round%DayRounds
	if s.Day != nil || day == 0 || day == start {
		t.Fatalf("the clock is at %d with day %+v", start, s.Day)
	}
	_, e := h.task()
	h.batch(0, e)
	if _, err := s.ApplyBatch(s.Entries, Batch{Steps: []SignedRound{{start + 1, testSig(start + 1)}}}); err == nil {
		t.Fatal("the first step may leave the boundary out")
	}
	if got := s.StepRounds(start + 1); !slices.Equal(got, []uint64{day, start + 1}) {
		t.Fatalf("the first step carries %v, not %d and %d", got, day, start+1)
	}
	h.batch(start + 1)
	if s.Day == nil || s.Day.Round != day || s.Day.Randomness == "" || s.Round != start+1 {
		t.Fatalf("the clock is at %d with day %+v, not at %d with %d", s.Round, s.Day, start+1, day)
	}
	if !s.Ordered {
		t.Fatal("a boundary before the entry ends the entry's day")
	}
	h.due(day + DayRounds)
	if got := s.StepRounds(start + 2); !slices.Equal(got, []uint64{start + 2}) {
		t.Fatalf("the second step carries %v", got)
	}
	h.batch(day + DayRounds)
	if s.Day.Round != day+DayRounds || s.Ordered {
		t.Fatalf("at the boundary the day is %+v, ordered %t", s.Day, s.Ordered)
	}
}

// A log whose clock hasn't started begins at its first step, which gives the day too.
func TestBatchFirstStepOfALog(t *testing.T) {
	h := hold(defaultWorld(t).allocWorld(1))
	s := h.st
	now := s.Round
	s.Round, s.ClosedRound = 0, 0
	day := now - now%DayRounds
	h.batch(now)
	if s.Round != now || s.Day == nil || s.Day.Round != day {
		t.Fatalf("the clock is at %d with day %+v, not at %d with %d", s.Round, s.Day, now, day)
	}
}

// An accepted task's auditor is drawn like a reviewer, and has its whole time from the step that drew it.
func TestBatchAudits(t *testing.T) {
	w := defaultWorld(t).auditWorld(12, "open-public", nil)
	w.appoint("m09", "m10", "m11")
	tid, _ := w.acceptLogged(w.m[0])
	h := hold(w.vw)
	s := h.st
	if a := s.Tasks[tid].Audit; !a.waits() || a.Round != 0 {
		t.Fatalf("the audit is %+v", a)
	}
	h.batch(0)
	h.due(s.Round)
	h.batch(s.Round + 3)
	draw := s.Round + minDrawDelay
	if a := s.Tasks[tid].Audit; a.Round != draw {
		t.Fatalf("the audit is %+v, not drawn at %d", a, draw)
	}
	h.due(draw)
	h.batch(draw + 9)
	a := s.Tasks[tid].Audit
	if !slices.Contains([]string{"m09", "m10", "m11"}, a.Auditor) || a.CloseRound != s.Round+DayRounds {
		t.Fatalf("drawn at round %d the audit is %+v", s.Round, a)
	}
	for s.Round < a.CloseRound {
		h.batch(min(s.Round+hourlyStep, a.CloseRound))
	}
	if s.Tasks[tid].Audit.Result != "" {
		t.Fatal("the step that reached the audit's end closed it")
	}
	h.batch(0)
	if got := s.Tasks[tid].Audit.Result; got != "lapsed" {
		t.Fatalf("after its end the audit is %q", got)
	}
}

// A review the host had scheduled keeps its next draw's round, which may be public soon, and no later one.
func TestBatchesKeepTheHostsNextDraw(t *testing.T) {
	v := defaultWorld(t).allocWorld(8)
	tid := v.submitted(v.m[0])
	s := v.st
	for s.Tasks[tid].Draw.Unscheduled() {
		v.tickBy(1)
	}
	set := slices.Clone(s.Tasks[tid].Draw.Rounds)
	if len(set) < 2 {
		t.Fatalf("the host set the draws %v", set)
	}
	h := hold(v)
	if d := s.Tasks[tid].Draw; !slices.Equal(d.Rounds, set[:1]) || d.OpenRound != 0 {
		t.Fatalf("of the host's draws %v it keeps %v, opening at %d", set, d.Rounds, d.OpenRound)
	}
	h.batch(0)
	h.due(set[0])
	h.batch(set[0] + 2)
	if d := s.Tasks[tid].Draw; d.Made != 1 || len(d.Rounds) != 1 {
		t.Fatalf("after its first draw it is %+v", d)
	}
}

// An objection turns a lazy proposal into a vote whose window opens at the next step, and a late quorum in the same batch
// extends that window only if it would end sooner.
func TestBatchObjectionAndQuorum(t *testing.T) {
	for _, longer := range []bool{false, true} {
		v := lazyWorld(defaultWorld(t))
		pid := v.open(v.founder, "role.grant", grantM00)
		if longer {
			v.st.Policy.Extension = 90000
		}
		h := hold(v)
		s := h.st
		vote := func(a *actor) LoggedEntry {
			return h.say(a, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "yes"})
		}
		contest := h.say(h.by["m01"], map[string]any{"oas": "proposal.contest", "proposal": pid})
		h.batch(s.Round+7, contest, vote(h.founder), vote(h.by["m02"]), vote(h.by["m03"]))
		p, w := s.Proposals[pid], s.window("objected")
		if p.Rule != ruleMajority || p.QuorumRound != s.Round {
			t.Fatalf("after an objection and a quorum the proposal is %+v", p)
		}
		if want := s.Round + max(w.Max, s.extension(p)); p.MinRound != s.Round+w.Min || p.MaxRound != want {
			t.Fatalf("its window is %d to %d at round %d, not to %d", p.MinRound, p.MaxRound, s.Round, want)
		}
	}
}

// A batch closes at most 64 different ends, the earliest first, or fewer if it says so. What comes only after the last of
// them waits, and however the ends are split the state they leave is the same.
func TestBatchClosesInParts(t *testing.T) {
	h := hold(defaultWorld(t).allocWorld(1))
	s := h.st
	id, e := h.task()
	h.batch(s.Round+1, e)
	h.batch(s.Round + 1)
	first, n := s.Round+1000, maxEnds+6
	s.begin()
	for i := range n {
		for _, half := range []string{"a", "b"} { // two at each end
			c := *s.Tasks[id]
			c.ID, c.Status, c.Claimant = fmt.Sprintf("t-%03d%s", i, half), "claimed", h.m[0].id
			c.LeaseUntil, c.Clock = first+uint64(i), &EndClock{Moves: maxMoves}
			s.insertTask(&c)
		}
	}
	s.commit()
	h.batch(first + 200)
	claimed := func() (out int) {
		for _, k := range s.Tasks {
			if k.Status == "claimed" {
				out++
			}
		}
		return out
	}
	for _, bad := range []Batch{{Ends: maxEnds + 1}, {Ends: -1}} {
		if _, err := s.ApplyBatch(s.Entries, bad); err == nil {
			t.Fatalf("a batch that closes %d ends is taken", bad.Ends)
		}
	}
	// It may close that many, but a ballot owed to it didn't fit.
	if _, err := s.ApplyBatch(s.Entries, Batch{Ends: maxEnds, Unclosed: true}); err != nil || claimed() != 2*n || !s.CloseDue() {
		t.Fatalf("a batch that leaves closing out leaves %d claims: %v", claimed(), err)
	}
	h.batch(0)
	if got := claimed(); got != 2*(n-maxEnds) || !s.CloseDue() || s.ClosedRound != first+maxEnds-1 {
		t.Fatalf("one batch leaves %d claims and closed up to %d", got, s.ClosedRound)
	}
	h.batch(0)
	if claimed() != 0 || s.CloseDue() || s.ClosedRound != s.Round {
		t.Fatalf("the next leaves %d claims and closed up to %d of %d", claimed(), s.ClosedRound, s.Round)
	}
	want := viewOf(s)
	_, err := s.ApplyBatch(s.Entries, Batch{Unclosed: true})
	if mustOK(t, err); !s.CloseDue() {
		t.Fatal("a batch that leaves closing out says that it finished")
	}
	mustOK(t, s.UndoBatches(1))
	if d := want.diff(viewOf(s)); d != "" {
		t.Fatalf("with that undone %s", d)
	}
	mustOK(t, s.UndoBatches(2))
	for i := range n {
		_, err := s.ApplyBatch(s.Entries, Batch{Ends: 1})
		mustOK(t, err)
		if got := claimed(); got != 2*(n-i-1) {
			t.Fatalf("after %d batches of one end %d claims are left", i+1, got)
		}
	}
	if d := want.diff(viewOf(s)); d != "" {
		t.Fatalf("closed one by one, %s", d)
	}
}
