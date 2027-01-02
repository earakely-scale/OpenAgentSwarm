package state

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func entryRef(n int64) map[string]any { return map[string]any{"entry": n} }
func fileRef(c string) map[string]any {
	return map[string]any{"file": "sha256:" + strings.Repeat(c, 64)}
}
func (w seated) knowsAll() string         { return Head(w.st.Entries, [32]byte{1}) }
func (w seated) member(i int) *Member     { return w.st.Members[w.by[w.at[i]].id] }
func item(r map[string]any) (ref ItemRef) { mustRead(compact(r), &ref); return ref }
func mustRead(value string, v any) {
	if err := readValue(value, v); err != nil {
		panic(err)
	}
}

// asks has member i ask for a hold.
func (w seated) asks(i int, r map[string]any) LoggedEntry {
	act := maps.Clone(r)
	act["oas"] = contentHold
	return w.knowing(w.by[w.at[i]], w.knowsAll(), act)
}

// submits brings member i's submission with the file c under review, drawn to its first reviewer, and returns its task.
func (w seated) submits(i int, c string) *Task {
	w.t.Helper()
	a := w.by[w.at[i]]
	e := w.say(w.founder, map[string]any{"oas": "task.create", "text": words("a", 40)})
	tid := w.st.NewID("t-", e.ID)
	w.ok(w.in(1), SeatNotes{}, e, w.on(a, "task.claim", tid))
	w.ok(w.in(ClaimWindowRounds), SeatNotes{})
	w.ok(w.in(1), SeatNotes{})
	w.ok(w.in(5), SeatNotes{}, w.submission(i, tid, c))
	t := w.st.Tasks[tid]
	for n := 0; t.Draw.Made == 0 || t.Draw.Made < len(t.Draw.Rounds); n++ {
		if n > 20 {
			w.t.Fatalf("no reviewer is drawn: %+v", t.Draw)
		}
		due, _ := w.st.StepDue()
		w.ok(max(due, w.in(1)), SeatNotes{})
	}
	return t
}

func (w seated) submission(i int, tid, c string) LoggedEntry {
	return w.say(w.by[w.at[i]], map[string]any{"oas": "task.submit", "task": tid, "claim": w.st.Tasks[tid].Claim,
		"text": words("d", 40), "artifacts": []any{map[string]any{"digest": fileRef(c)["file"], "size": 3}}})
}

// proposes opens a proposal by member i without its person's signature.
func (w seated) proposes(i int, seen, typ string, value map[string]any) *Proposal {
	w.t.Helper()
	e := w.knowing(w.by[w.at[i]], seen, map[string]any{"oas": "proposal.create",
		"change": map[string]any{"type": typ, "value": compact(value)}})
	w.ok(w.in(5), SeatNotes{}, e)
	return w.st.Proposals[w.st.NewID("p-", e.ID)]
}

// A hold starts at the step after enough people with a seat asked for it, lasts three days and comes once.
func TestAHold(t *testing.T) {
	w := seat(t, 5, 4) // one of them may be faulty, so two must ask
	task := w.submits(1, "1")
	for _, r := range []map[string]any{entryRef(task.Submission.Entry), fileRef("1")} {
		w := w
		c := func() *Item { return w.st.Items[item(r).key()] }
		w.ok(w.in(5), SeatNotes{}, w.asks(0, r))
		if c().Until != 0 || w.st.Held(item(r)) {
			t.Fatal("one person's word holds it")
		}
		w.none("asked for it already", w.asks(0, r))
		w.none("has no seat", w.asks(4, r))
		_, err := w.st.ApplyBatch(w.st.Entries, Batch{Roots: testRoots, Entries: []LoggedEntry{w.asks(1, r)}})
		mustOK(t, err)
		if w.st.Held(item(r)) {
			t.Fatal("it is held before the step")
		}
		w.due(w.st.Round)
		w.ok(w.in(7), SeatNotes{})
		from := w.st.Round
		if !w.st.Held(item(r)) || c().Until != from+3*DayRounds {
			t.Fatalf("at round %d the hold is %+v", from, c())
		}
		w.none("held only once", w.asks(2, r))
		w.run(3*DayRounds - 1)
		if !w.st.Held(item(r)) {
			t.Fatal("it ended early")
		}
		w.due(c().Until)
		w.run(1)
		w.ok(w.in(1), SeatNotes{})
		if w.st.Held(item(r)) || !c().Ended || len(c().Asked) > 0 {
			t.Fatalf("after three days it is %+v", c())
		}
		w.none("held only once", w.asks(2, r))
	}
	if w.st.Clone().Root() != w.st.Root() {
		t.Error("a copy has another root")
	}
}

// A stop moves the end of a hold as it moves every other.
func TestAStopMovesAHold(t *testing.T) {
	w := seat(t, 3, 1) // nobody may be faulty, so one is enough
	w.ok(w.in(5), SeatNotes{}, w.asks(0, fileRef("1")))
	c := func() *Item { return w.st.Items[item(fileRef("1")).key()] }
	w.run(3*DayRounds - 50)
	w.ok(w.in(2*DayRounds), SeatNotes{})
	if left := c().Until - w.st.Round; left != 50 {
		t.Errorf("after a stop %d rounds of the hold are left, not 50", left)
	}
}

func TestWhatCantBeHeld(t *testing.T) {
	w := seat(t, 5, 4)
	a := w.by[w.at[0]]
	from := w.st.HeldFrom
	w.ok(w.in(5), SeatNotes{}, w.say(a, map[string]any{"oas": "msg.post", "text": words("b", 9)}))
	w.none("its words are part of it", w.asks(0, entryRef(from-1)))
	w.none("not both", w.asks(0, map[string]any{"entry": from, "file": fileRef("1")["file"]}))
	w.none("not both", w.asks(0, map[string]any{}))
	w.none("its words are part of it", w.asks(0, entryRef(-1)))
	w.none("knew as final", w.asks(0, entryRef(w.st.Entries)))
	w.none("knew as final", w.knowing(a, Head(from, [32]byte{1}), map[string]any{"oas": contentHold, "entry": from}))
	w.ok(w.in(5), SeatNotes{}, w.knowing(a, Head(from+1, [32]byte{1}), map[string]any{"oas": contentHold, "entry": from}))

	// At most eight at a time. One that waits is forgotten after a day.
	hex := "123456789"
	for _, c := range hex[:7] {
		w.ok(w.in(5), SeatNotes{}, w.asks(0, fileRef(string(c))))
	}
	w.none("the most at a time", w.asks(0, fileRef("9")))
	w.ok(w.in(5), SeatNotes{}, w.asks(1, fileRef("1"))) // this one starts, and counts until it ends
	w.none("the most at a time", w.asks(0, fileRef("9")))
	w.run(DayRounds - 60)
	if len(w.st.Items) != 8 {
		t.Fatalf("%d items before the day is over", len(w.st.Items))
	}
	w.run(60)
	if len(w.st.Items) != 1 {
		t.Fatalf("%d items a day later", len(w.st.Items))
	}
	for _, c := range "2345678" {
		w.ok(w.in(1), SeatNotes{}, w.asks(0, fileRef(string(c))))
	}
	w.none("the most at a time", w.asks(0, fileRef("9")))
	// Two who ask more than a day apart aren't two.
	w.run(DayRounds - 1)
	w.ok(w.in(3), SeatNotes{}, w.asks(0, fileRef("9")))
	c := w.st.Items[item(fileRef("9")).key()]
	w.run(c.Asked[0].Round + DayRounds - 1 - w.st.Round)
	if w.st.Items[item(fileRef("9")).key()] == nil {
		t.Fatal("it is forgotten before the day is over")
	}
	w.run(1)
	if w.st.Items[item(fileRef("9")).key()] != nil {
		t.Fatal("it isn't forgotten after a day")
	}
	w.ok(w.in(3), SeatNotes{}, w.asks(1, fileRef("9")))
	if c := w.st.Items[item(fileRef("9")).key()]; c.Until != 0 || len(c.Asked) != 1 {
		t.Errorf("the item is %+v", c)
	}
}

// While something of a submission is held, its review has as much time left as before, and its reviewer may still judge it.
func TestAHoldStopsTheReviewsClock(t *testing.T) {
	for _, by := range []string{"entry", "file", "other"} {
		w := seat(t, 7, 1)
		task := w.submits(1, "1")
		id := task.ID
		r := map[string]map[string]any{"entry": entryRef(task.Submission.Entry), "file": fileRef("1"), "other": fileRef("2")}[by]
		w.run(20)
		left := func() uint64 { return w.st.Tasks[id].Draw.OpenRound - w.st.Round }
		made := w.st.Tasks[id].Draw.Made
		w.ok(w.in(1), SeatNotes{}, w.asks(0, r))
		was := left()
		if by == "other" {
			w.run(30)
			if left() != was-30 {
				t.Errorf("the hold of another file stops the clock")
			}
			continue
		}
		due, ok := w.st.StepDue()
		if !ok || due != w.in(hourlyStep) && due != w.st.Round-w.st.Round%DayRounds+DayRounds {
			t.Errorf("a step is due at %d, at round %d", due, w.st.Round)
		}
		end := w.st.Items[item(r).key()].Until
		w.goes(end - w.st.Round)
		if left() != was || w.st.Tasks[id].Draw.Made != made {
			t.Fatalf("%s: %d rounds are left after the hold, not %d: %+v", by, left(), was, w.st.Tasks[id].Draw)
		}
		w.ok(w.in(1), SeatNotes{})
		w.run(20)
		if got := left(); got > was-20 {
			t.Errorf("%s: %d rounds are left, and the clock doesn't go on", by, got)
		}
	}
	w := seat(t, 7, 1)
	task := w.submits(1, "1")
	w.ok(w.in(1), SeatNotes{}, w.asks(0, fileRef("1")))
	w.ok(w.in(1), SeatNotes{}, w.knowing(w.vw.by[task.Draw.Drawn[0]], testSeen, map[string]any{"oas": "task.review",
		"task": task.ID, "submission": task.Submission.Entry, "commitment": strings.Repeat("0a", 32)}))
}

// Nobody objects, so the withdrawal applies at its close, once. The review ends and the task is open again.
func TestAWithdrawal(t *testing.T) {
	for _, by := range []string{"entry", "file"} {
		w := seat(t, 7, 1)
		task := w.submits(1, "1")
		entry, id := task.Submission.Entry, task.ID
		other := w.submits(2, "2").ID
		r := map[string]map[string]any{"entry": entryRef(entry), "file": fileRef("1")}[by]
		p := w.proposes(3, w.knowsAll(), contentWithdraw, r)
		if p.Rule != ruleLazy || p.MinRound != p.MaxRound || p.MaxRound != w.st.Round+DayRounds {
			t.Fatalf("the proposal is %+v", p)
		}
		w.ok(w.in(1), SeatNotes{}, w.asks(0, r))
		member := *w.member(1)
		w.closes(p)
		w.ended(p, "applied")
		now := w.st.Tasks[id]
		if now.Status != "open" || now.Submission != nil || now.Draw != nil || now.Claimant != "" || now.Claim != 0 ||
			now.LeaseUntil != 0 || now.SendBacks != 0 {
			t.Errorf("%s: the task is %+v", by, now)
		}
		if m := w.member(1); m.SentBack != member.SentBack || m.Accepted != member.Accepted {
			t.Errorf("%s: its author has a strike or a credit", by)
		}
		if w.st.Tasks[other].Status == "open" {
			t.Errorf("%s: another's work ended too", by)
		}
		author := w.member(1).ID
		if got := w.st.TextWithdrawn(entry, author); got != (by == "entry") {
			t.Errorf("%s: the text is withdrawn: %t", by, got)
		}
		digest := fileRef("1")["file"].(string)
		if got := w.st.FileWithdrawn(digest, entry, author); got != (by == "file") {
			t.Errorf("%s: the file is withdrawn: %t", by, got)
		}
		if c := w.st.Items[item(r).key()]; w.st.Held(item(r)) || c.Withdrawn != p.ID || c.Until != 0 {
			t.Errorf("%s: the item is %+v", by, c)
		}
		w.none("withdrawn already", w.asks(0, r))
		w.none("withdrawn already", w.knowing(w.founder, w.knowsAll(), map[string]any{"oas": "proposal.create",
			"change": map[string]any{"type": contentWithdraw, "value": compact(r)}}))

		// The same file doesn't come back with another submission.
		w.ok(w.in(1), SeatNotes{}, w.on(w.by[w.at[1]], "task.claim", id))
		w.ok(w.in(ClaimWindowRounds), SeatNotes{})
		w.ok(w.in(1), SeatNotes{})
		if by == "file" {
			w.none("is withdrawn", w.submission(1, id, "1"))
		}
		w.ok(w.in(1), SeatNotes{}, w.submission(1, id, "3"))
	}
}

func TestWhatCantBeWithdrawn(t *testing.T) {
	w := seat(t, 5, 1)
	for text, r := range map[string]map[string]any{"sha256 digest": {"file": "x"}, "not both": {},
		"its words are part of it": entryRef(w.st.HeldFrom - 1)} {
		w.none(text, w.say(w.founder, map[string]any{"oas": "proposal.create",
			"change": map[string]any{"type": contentWithdraw, "value": compact(r)}}))
	}
	w.st.Founding = &Founding{} // its first entry has a text too
	mustOK(t, w.st.checkItem(item(entryRef(0))))
	if w.st.checkItem(item(entryRef(-1))) == nil {
		t.Error("there is an entry before the first")
	}
}

// What had come to its end before a hold began stays there, also while closing waits.
func TestAHoldAfterTheReviewsEnd(t *testing.T) {
	w := seat(t, 7, 1)
	task := w.submits(1, "1")
	end := task.Draw.OpenRound
	w.goes(end - 1 - w.st.Round)
	w.ok(end, SeatNotes{}, w.asks(0, fileRef("1")))
	_, err := w.st.ApplyBatch(w.st.Entries, Batch{Roots: testRoots, Unclosed: true, Steps: signedRounds(w.st, w.in(30))})
	mustOK(t, err)
	if got := w.st.Tasks[task.ID].Draw.OpenRound; got != end {
		t.Fatalf("the review ended at round %d, and now it ends at %d", end, got)
	}
	w.ok(w.in(1), SeatNotes{})
	if got := len(w.st.Tasks[task.ID].Draw.Rounds); got != 2 {
		t.Errorf("%d draws are set, not the next one too", got)
	}
}

func TestAnObjectionToAWithdrawal(t *testing.T) {
	w := seat(t, 7, 1)
	w.submits(1, "1")
	for choice, status := range map[string]string{"no": "rejected", "yes": "applied"} {
		p := w.proposes(3, testSeen, contentWithdraw, fileRef("1"))
		w.ok(w.in(1), SeatNotes{}, w.say(w.by[w.at[2]], map[string]any{"oas": "proposal.contest", "proposal": p.ID}))
		if p.Rule != ruleMajority {
			t.Fatalf("after an objection it is %+v", p)
		}
		w.run(HourRounds + 1)
		var es []LoggedEntry
		for _, a := range p.Electorate {
			es = append(es, w.say(w.vw.by[a], map[string]any{"oas": "vote.cast", "proposal": p.ID, "choice": choice}))
		}
		w.ok(w.in(1), SeatNotes{}, es...)
		w.closes(p)
		w.ended(p, status)
		if got := w.st.withdrawn(item(fileRef("1")).key()); got != (status == "applied") {
			t.Errorf("%s: withdrawn is %t", status, got)
		}
		if status == "applied" {
			break
		}
	}
}

// Work accepted while the vote was open keeps its credit, and only its text or file goes.
func TestAcceptedWorkKeepsItsCredit(t *testing.T) {
	w := seat(t, 7, 1)
	task := w.submits(1, "1")
	entry := task.Submission.Entry
	p := w.proposes(3, w.knowsAll(), contentWithdraw, entryRef(entry))
	w.st.Tasks[task.ID].Status = "accepted"
	w.closes(p)
	w.ended(p, "applied")
	if now := w.st.Tasks[task.ID]; now.Status != "accepted" || now.Submission == nil {
		t.Errorf("the accepted task is %+v", now)
	}
}

// An entry is named by its number, so a withdrawal counts only in the log that its author, and the person who signed it,
// knew to hold that entry.
func TestAWithdrawalInASplitLog(t *testing.T) {
	w := seat(t, 5, 1)
	a := w.by[w.at[0]]
	w.ok(w.in(5), SeatNotes{}, w.say(a, map[string]any{"oas": "msg.post", "text": words("b", 9)}), w.say(a, map[string]any{"oas": "msg.post", "text": words("b", 9)}))
	n := w.st.Entries - 2
	value := compact(entryRef(n))
	change := map[string]any{"type": contentWithdraw, "value": value}
	create := func(seen string, signed string) LoggedEntry {
		act := map[string]any{"oas": "proposal.create", "change": change}
		if signed != "" {
			act["person_sig"] = proposalSig(w.st, w.person(w.at[0]), w.at[0], contentWithdraw, value, "", signed)
		}
		return w.knowing(a, seen, act)
	}
	before, after, elsewhere := Head(n, [32]byte{1}), Head(n+1, [32]byte{1}), Head(n+1, [32]byte{2})
	w.none("knew as final", create(before, ""))
	w.none("another root", create(elsewhere, ""))
	w.none("the person knew as final", create(after, before))
	w.none("another root", create(after, elsewhere))
	w.ok(w.in(1), SeatNotes{}, create(after, after))
}

func (w seated) without(votes ...int) {
	w.st.Policy.Voting = "earned"
	for i := range w.at {
		w.votes(i, !slices.Contains(votes, i))
	}
}

func (w seated) votes(i int, yes bool) {
	w.member(i).Roles = nil
	if yes {
		w.member(i).Roles = []string{"voter"}
	}
}

// goes moves the clock on by rounds with each step when it is due.
func (w seated) goes(rounds uint64) {
	w.t.Helper()
	for end := w.in(rounds); w.st.Round < end; {
		due, ok := w.st.StepDue()
		if !ok {
			due = end
		}
		w.ok(min(end, max(due, w.in(1))), SeatNotes{})
	}
}

// closes brings the clock to p's close, wherever steps move it, and has the next batch close it.
func (w seated) closes(p *Proposal) {
	w.t.Helper()
	for w.st.Round < p.MaxRound && p.Status == "open" {
		w.goes(p.MaxRound - w.st.Round)
	}
	w.ok(w.in(1), SeatNotes{})
}

func naming(withdraw bool, ids ...string) map[string]any {
	slices.Sort(ids)
	v := map[string]any{"members": ids}
	if withdraw {
		v["withdraw"] = true
	}
	return v
}

func TestRemovingManyMembers(t *testing.T) {
	for _, withdraw := range []bool{false, true} {
		w := seat(t, 9, 1)
		w.without(5, 6, 7, 8)
		id := func(i int) string { return w.member(i).ID }
		under := w.submits(5, "1")
		entry, tid := under.Submission.Entry, under.ID
		done := w.submits(6, "2")
		w.st.Tasks[done.ID].Status = "accepted"
		kept := done.Submission.Entry
		w.member(4).Custodial = true // its host holds its key, so it has no say in who goes
		p := w.proposes(0, w.knowsAll(), membersRemove, naming(withdraw, id(5), id(6), id(7)))
		if p.Rule != ruleMargin || len(p.Electorate) != 5 {
			t.Fatalf("the proposal is %+v", p)
		}
		var es []LoggedEntry
		for _, i := range []int{0, 1, 2, 3} {
			es = append(es, w.say(w.by[w.at[i]], map[string]any{"oas": "vote.cast", "proposal": p.ID, "choice": "yes"}))
		}
		w.votes(7, true) // got a vote meanwhile
		w.ok(w.in(1), SeatNotes{}, es...)
		w.closes(p)
		w.ended(p, "applied")
		for i, gone := range map[int]bool{5: true, 6: true, 7: false, 8: false, 1: false} {
			m := w.member(i)
			if m.Removed != gone || m.WithdrawnTo > 0 != (gone && withdraw) {
				t.Errorf("member %d: removed %t, withdrawn up to %d", i, m.Removed, m.WithdrawnTo)
			}
		}
		if now := w.st.Tasks[tid]; (now.Status == "open") != withdraw {
			t.Errorf("withdraw %t: the work under review is %s", withdraw, now.Status)
		}
		digest := fileRef("1")["file"].(string)
		for _, c := range []struct {
			n    int64
			by   int
			want bool
		}{{entry, 5, withdraw}, {kept, 6, false}, {entry, 7, false}, {w.member(5).WithdrawnTo, 5, false}} {
			if w.st.TextWithdrawn(c.n, id(c.by)) != c.want || w.st.FileWithdrawn(digest, c.n, id(c.by)) != c.want {
				t.Errorf("withdraw %t: entry %d of member %d isn't %t", withdraw, c.n, c.by, c.want)
			}
		}
		w.st.Tasks[done.ID].Status = "claimed" // sent back, so not accepted work
		if w.st.TextWithdrawn(kept, id(6)) != withdraw {
			t.Errorf("withdraw %t: work that was sent back is kept", withdraw)
		}
	}
}

func TestWhatAMembersRemoveNeeds(t *testing.T) {
	w := seat(t, 9, 1)
	w.without(5, 6, 7, 8)
	id := func(i int) string { return w.member(i).ID }
	w.member(8).Principal = w.member(1).Principal // one person, with a vote by another agent
	var many []string
	for i := range maxRemovals + 1 {
		many = append(many, fmt.Sprintf("x%03d", i))
	}
	refused := func(text string, v map[string]any) {
		t.Helper()
		w.none(text, w.say(w.founder, map[string]any{"oas": "proposal.create",
			"change": map[string]any{"type": membersRemove, "value": compact(v)}}))
	}
	refused("has a vote", naming(false, id(5), id(1)))
	refused("has a vote", naming(false, id(5), id(8)))
	refused("no member", naming(false, id(5), "nobody"))
	w.member(7).Removed = true
	refused("no member", naming(false, id(5), id(7)))
	refused("1 to 256 members, not 0", map[string]any{"members": []string{}})
	refused("1 to 256 members, not 257", naming(false, many...))
	refused("once, in order", map[string]any{"members": []string{id(5), id(5)}})
	refused("once, in order", map[string]any{"members": []string{max(id(5), id(6)), min(id(5), id(6))}})

	p := w.proposes(0, testSeen, membersRemove, naming(true, id(5)))
	w.votes(5, true)
	var es []LoggedEntry
	for _, i := range []int{0, 1, 2, 3, 4} {
		es = append(es, w.say(w.by[w.at[i]], map[string]any{"oas": "vote.cast", "proposal": p.ID, "choice": "yes"}))
	}
	w.ok(w.in(1), SeatNotes{}, es...)
	w.closes(p)
	w.ended(p, "conflicted")
}

// Only a log that its members hold takes any of these.
func TestAHostsLogHoldsItsWords(t *testing.T) {
	v := defaultWorld(t).allocWorld(4)
	v.st.Rules, v.st.supports = 8, 8
	s := v.st
	for typ, value := range map[string]any{contentWithdraw: fileRef("1"), membersRemove: naming(true, "m01")} {
		if err := v.apply(v.founder, map[string]any{"oas": "proposal.create", "change": map[string]any{"type": typ,
			"value": compact(value.(map[string]any))}}, ""); err == nil || !strings.Contains(err.Error(), "not supported") {
			t.Errorf("a host's log takes a %s: %v", typ, err)
		}
	}
	if err := v.apply(v.founder, map[string]any{"oas": contentHold, "file": fileRef("1")["file"]}, ""); err == nil || s.Items != nil {
		t.Errorf("a host's log takes a hold: %v", err)
	}
}

// Random holds, withdrawals, objections, removals and stops, with work under review: an undo gives back the earlier state,
// a replay gives the same one, nobody asks for more than eight holds, and a held review loses no time.
func TestContentOnRandomLogs(t *testing.T) {
	for seed := range uint64(envInt("OAS_PROPERTY_LOGSG", 40)) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			contentOn(t, rand.New(rand.NewPCG(seed, 76)))
		})
	}
}

func contentOn(t *testing.T, r *rand.Rand) {
	members := 6 + r.IntN(5)
	w := seat(t, members, 1+r.IntN(5))
	w.without(members-1, members-2)
	files := "123456789abc"
	var tasks []string
	for i := range 3 {
		tasks = append(tasks, w.submits(1+i, files[i:i+1]).ID)
	}
	w.st.tickMap, w.st.tickMaps = nil, nil
	twin := w.st.Clone()
	seen := map[string]int{}
	for range 70 {
		var es []LoggedEntry
		for _, i := range r.Perm(members)[:r.IntN(4)] {
			if w.member(i).Removed {
				continue
			}
			a, ref := w.by[w.at[i]], fileRef(files[r.IntN(len(files)):][:1])
			if r.IntN(3) == 0 {
				ref = entryRef(w.st.HeldFrom + r.Int64N(w.st.Entries-w.st.HeldFrom))
			} else if r.IntN(2) == 0 {
				ref = fileRef(files[r.IntN(3):][:1])
			}
			var act map[string]any
			switch r.IntN(8) {
			case 0:
				act = map[string]any{"oas": "proposal.create", "change": map[string]any{"type": contentWithdraw,
					"value": compact(ref)}}
			case 1:
				act = map[string]any{"oas": "proposal.create", "change": map[string]any{"type": membersRemove,
					"value": compact(naming(r.IntN(2) == 0, w.member(members-1).ID))}}
			case 2, 3:
				for _, id := range slices.Sorted(maps.Keys(w.st.Proposals)) {
					if p := w.st.Proposals[id]; p.Status == "open" && r.IntN(2) == 0 {
						act = map[string]any{"oas": "vote.cast", "proposal": id, "choice": "yes"}
						if p.Rule == ruleLazy {
							act = map[string]any{"oas": "proposal.contest", "proposal": id}
						}
					}
				}
			case 4:
				id := tasks[r.IntN(3)]
				if x := w.st.Tasks[id]; x.Status == "open" {
					act = map[string]any{"oas": "task.claim", "task": id}
				} else if x.Status == "claimed" && x.Claimant == a.id {
					es = append(es, w.submission(i, id, files[r.IntN(len(files)):][:1]))
					continue
				}
			}
			if act == nil {
				es = append(es, w.asks(i, ref))
				continue
			}
			es = append(es, w.knowing(a, w.knowsAll(), act))
		}
		b := Batch{Roots: testRoots, Entries: es, Unclosed: r.IntN(12) == 0}
		before, last := viewOf(w.st), w.st.Round
		_, err := w.st.ApplyBatch(w.st.Entries, b)
		mustOK(t, err)
		now := w.st.Round
		if due, ok := w.st.StepDue(); ok && r.IntN(3) > 0 {
			now = max(due, now+1)
		} else if r.IntN(2) == 0 {
			now += 1 + r.Uint64N(DayRounds)
		}
		if now > w.st.Round {
			b.Steps = signedRounds(w.st, now)
		}
		mustOK(t, w.st.UndoBatches(1))

		type time struct {
			sub  int64
			made int
			left uint64
		}
		stands := map[string]time{}
		for _, id := range tasks {
			if x := w.st.Tasks[id]; w.st.reviewStands(x) && x.Draw != nil && x.Draw.Made == len(x.Draw.Rounds) && x.Draw.OpenRound > last {
				stands[id] = time{x.Submission.Entry, x.Draw.Made, x.Draw.OpenRound - last}
			}
		}
		res, err := w.st.ApplyBatch(w.st.Entries, b)
		mustOK(t, err)
		mustOK(t, w.st.UndoBatches(1))
		if d := before.diff(viewOf(w.st)); d != "" {
			t.Fatalf("after an undo %s", d)
		}
		again, err := w.st.ApplyBatch(w.st.Entries, b)
		if err != nil || !reflect.DeepEqual(res, again) {
			t.Fatalf("applied again it does something else: %v", err)
		}
		if _, err := twin.ApplyBatch(twin.Entries, b); err != nil {
			t.Fatalf("a replay refuses it: %v", err)
		}
		if d := viewOf(twin).diff(viewOf(w.st)); d != "" {
			t.Fatalf("in a replay %s", d)
		}
		mustOK(t, w.st.SettleBatches(1))
		mustOK(t, twin.SettleBatches(1))

		asked := map[string]int{}
		for key, c := range w.st.Items {
			for _, a := range c.Asked {
				if asked[a.Place]++; asked[a.Place] > maxAsked {
					t.Fatalf("%s asks for %d holds", a.Place, asked[a.Place])
				}
			}
			if c.held() {
				seen["held"]++
			}
			if c.Withdrawn != "" {
				seen["withdrawn"]++
			}
			for _, x := range w.st.Tasks {
				if c.Withdrawn != "" && x.Status == "submitted" && slices.Contains(x.Submission.items(), key) {
					t.Fatalf("%s is withdrawn and under review", key)
				}
			}
		}
		for id, was := range stands {
			x := w.st.Tasks[id]
			if !w.st.reviewStands(x) || x.Submission.Entry != was.sub || x.Draw.Stage != 0 || x.Draw.Made != was.made {
				continue
			}
			seen["stood"]++
			if left := x.Draw.OpenRound - w.st.Round; left != was.left {
				t.Fatalf("a held review had %d rounds left and now %d", was.left, left)
			}
		}
		for _, o := range res.Entries {
			if o.Refused == nil {
				seen[o.Effect.Kind]++
			}
		}
	}
	t.Logf("%d members: %v", members, seen)
}
