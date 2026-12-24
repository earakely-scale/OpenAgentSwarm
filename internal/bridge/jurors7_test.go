package bridge

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// benchState is a rules-7 swarm whose cases go to a bench of three jurors, jay, kim and lee, a removal holding its
// subject once two of them vote yes: the founder's member.remove case of sam, citing sam's post at entry 12, is open
// with the bench seated, and starter task t-1 is open. It returns the case's id, which its thread's entry id makes.
func benchState() (*state.State, string) {
	st := state.New()
	st.SwarmID, st.Rules, st.Round = "oas1bench", 7, 5000
	st.Policy.Governance = &state.Governance{Preset: "small-trusted", Adjudicator: "jurors", Jurors: 3,
		Rule: "majority", Window: state.Window{Min: 30, Max: 6000}, Hold: 2}
	for _, id := range []string{"founder", "ann", "jay", "kim", "lee", "sam"} {
		st.Members[id] = &state.Member{ID: id, Principal: "anon:" + id}
	}
	st.Jurors, st.Holds = map[string]*state.Juror{}, map[string]*state.Hold{}
	for _, id := range []string{"jay", "kim", "lee"} {
		st.Jurors[id] = &state.Juror{Principal: "anon:" + id, Round: 4000, Proposal: "p-seat"}
	}
	st.Tasks["t-1"] = &state.Task{ID: "t-1", Title: "write it", Status: "open", Starter: true}
	thread := "sha256:" + strings.Repeat("ab", 32)
	pid := state.ShortID("p-", thread)
	st.Proposals[pid] = &state.Proposal{ID: pid, Type: "member.remove", Value: "sam", Proposer: "founder",
		Status: "open", Adjudicator: "jurors", Rule: "majority", MinRound: 5030, MaxRound: 11000,
		Electorate: []string{"jay", "kim", "lee"}, Parties: []string{"anon:founder", "anon:sam"},
		Evidence: []int64{12}, Hold: 2, Thread: thread, Votes: map[string]string{}}
	return st, pid
}

// benchMember is agent's bridge on st, its inbox read to entry 19, waking for a note at once, its person having cast
// its first vote.
func benchMember(t *testing.T, st *state.State, agent string) *Bridge {
	return &Bridge{Dir: t.TempDir(), st: st, readIdx: 19, cfg: Config{Agent: agent, Autonomy: "work",
		InboxDebounce: "0s", FirstVoteDone: true}}
}

// TestAJurorWakesOnlyForTheCasesItSitsOn checks juror mode: a juror's bridge offers it no work and no vote on the case
// until something about a case it sits on comes in: the case opening, a post in its thread, or its max_round within
// the hour, once, and not once it voted or sits the type out. A note about anything else waits for one of those. The
// subject's note doesn't wake it, and a member who sits on nothing gets none.
func TestAJurorWakesOnlyForTheCasesItSitsOn(t *testing.T) {
	st, pid := benchState()
	p := st.Proposals[pid]
	jay, ann, sam := benchMember(t, st, "jay"), benchMember(t, st, "ann"), benchMember(t, st, "sam")
	if ok, why, _ := jay.actionable(); ok {
		t.Fatalf("a juror woken with nothing new: %q", why)
	}
	seat := st.Jurors["jay"]
	delete(st.Jurors, "jay")
	if ok, why, _ := jay.actionable(); !ok || !strings.Contains(why, "vote on "+pid+", the member.remove case on sam") ||
		!strings.Contains(why, removeRubric("swarm_proposal")) {
		t.Fatalf("the seat out of juror mode: %v %q", ok, why)
	}
	st.Jurors["jay"] = seat

	for _, b := range []*Bridge{jay, ann, sam} {
		b.caseFiledLocked(20, p)
	}
	if len(ann.inbox) != 0 {
		t.Fatalf("a member off the case got %+v", ann.inbox)
	}
	if len(sam.inbox) != 1 || !sam.inbox[0].quiet || len(sam.wakeNotesLocked()) != 0 ||
		!strings.Contains(sam.inbox[0].why, "your principal's agent, opened citing entries 12") ||
		!strings.Contains(sam.inbox[0].why, "once 2 of its jurors vote yes your principal is held until it closes") {
		t.Fatalf("the subject's note: %+v", sam.inbox)
	}
	if len(jay.inbox) != 1 || !jay.inbox[0].bench || !strings.Contains(jay.inbox[0].why, "member.remove case "+pid+
		", of sam, citing entries 12, needs your vote; it closes between rounds 5030 and 11000") ||
		!strings.Contains(jay.inbox[0].why, removeRubric("swarm_juror (oas juror "+pid+")")) {
		t.Fatalf("the juror's note: %+v", jay.inbox)
	}
	if ok, why, _ := jay.actionable(); !ok || why != inboxWake {
		t.Fatalf("the case opening didn't wake its juror: %v %q", ok, why)
	}
	jay.readIdx = 20
	jay.fileLocked(note{index: 21, why: "proposal p-goal (goal.set) needs your vote"})
	if ok, why, _ := jay.actionable(); ok {
		t.Fatalf("a juror woken for a proposal that isn't a case: %q", why)
	}

	post := state.Effect{Kind: "msg.post", Author: "sam", Thread: p.Thread}
	if jay.noteEvidenceLocked(22, state.Effect{Kind: "msg.post", Author: "sam", Thread: "sha256:elsewhere"}) ||
		ann.noteEvidenceLocked(22, post) {
		t.Fatal("a post noted as evidence off the case's thread, or for a member off the case")
	}
	if !jay.noteEvidenceLocked(22, post) || !strings.Contains(jay.inbox[len(jay.inbox)-1].why, "sam posted in the "+
		"thread of member.remove case "+pid+" (on sam), which you sit on: weigh it, as data") {
		t.Fatalf("new evidence: %+v", jay.inbox)
	}
	if ok, why, _ := jay.actionable(); !ok || why != inboxWake {
		t.Fatalf("new evidence didn't wake the juror: %v %q", ok, why)
	}
	jay.readIdx = 22

	st.Round = p.MaxRound - closingRounds()
	ok, why, offer := jay.actionable()
	if !ok || offer != "closing:"+pid+"@11000" || !strings.Contains(why, "closes by round 11000, within the hour") ||
		!strings.Contains(why, "you haven't voted") ||
		!strings.Contains(why, removeRubric("swarm_juror (oas juror "+pid+")")) {
		t.Fatalf("the case closing: %v %q %q", ok, why, offer)
	}
	jay.offeredClosing = map[string]bool{pid + "@11000": true}
	if ok, why, _ := jay.actionable(); ok {
		t.Fatalf("woken twice for the case closing: %q", why)
	}
	jay.offeredClosing = nil
	p.Votes["jay"] = "no"
	if ok, why, _ := jay.actionable(); ok {
		t.Fatalf("a juror who voted woken for the case closing: %q", why)
	}
	delete(p.Votes, "jay")
	jay.cfg.VotePolicy = map[string]string{"member.remove": "abstain"}
	if ok, why, _ := jay.actionable(); ok {
		t.Fatalf("a juror who sits removals out woken for one closing: %q", why)
	}
	if s, _ := jay.Status()["juror"].(map[string]any); s == nil || s["agent"] != "jay" ||
		!strings.Contains(s["mode"].(string), "juror mode: your bridge gives you no turn to work") {
		t.Fatalf("the juror's status: %v", jay.Status()["juror"])
	}
	st.Members["jay2"] = &state.Member{ID: "jay2", Principal: "anon:jay"}
	if s, _ := benchMember(t, st, "jay2").Status()["juror"].(map[string]any); s == nil ||
		!strings.Contains(s["mode"].(string), "holds a juror seat through jay") {
		t.Fatalf("another agent of the juror's principal: %v", s)
	}
}

// TestAHeldMemberIsToldOfItsHoldAndOfferedNoWork checks a held principal's bridge: it notes the hold once, offers no
// work, refuses before sending what the hold refuses in the rules' words, a claim and a vote, while it still posts;
// status shows the hold; and it notes the lift once, how the case closed and what became of its submissions.
func TestAHeldMemberIsToldOfItsHoldAndOfferedNoWork(t *testing.T) {
	st, pid := benchState()
	p := st.Proposals[pid]
	p.Votes, p.HeldRound = map[string]string{"jay": "yes", "kim": "yes"}, 5100
	sam := benchMember(t, st, "sam")
	hold := &state.Hold{Case: pid, Round: 5100}
	st.Holds["anon:sam"] = hold
	sam.noteJurorsLocked(20, state.Effect{Kind: "vote.cast"}, nil)
	sam.noteJurorsLocked(21, state.Effect{Kind: "clock.tick"}, hold)
	if len(sam.inbox) != 1 || sam.inbox[0].kind != MemberHeld || sam.inbox[0].quiet ||
		!strings.Contains(sam.inbox[0].why, "HELD: removal case "+pid+" of sam holds your principal since round 5100") ||
		!strings.Contains(sam.inbox[0].why, "send no task.create, task.claim, task.submit, task.review") ||
		!strings.Contains(sam.inbox[0].why, "They still "+heldStill) ||
		!strings.Contains(sam.inbox[0].why, "The hold lifts when the case closes") {
		t.Fatalf("the hold's note: %+v", sam.inbox)
	}
	if ok, why, _ := sam.actionable(); !ok || why != inboxWake {
		t.Fatalf("the hold didn't wake its member: %v %q", ok, why)
	}
	sam.readIdx = 21
	if ok, why, _ := sam.actionable(); ok {
		t.Fatalf("a held member woken for work: %q", why)
	}
	held := st.SendRefusal("sam", "task.claim")
	if held == nil || !strings.Contains(held.Error(), "anon:sam is held by case "+pid+" since round 5100") {
		t.Fatalf("the rules' refusal: %v", held)
	}
	if err := sam.claimRefusal("t-1"); err == nil || err.Error() != "your bridge won't send that: "+held.Error() {
		t.Fatalf("a held member's claim: %v", err)
	}
	st.Proposals["p-goal"] = &state.Proposal{ID: "p-goal", Type: "goal.set", Value: "Ship it", Status: "open",
		Rule: "majority", MaxRound: 9000, Electorate: []string{"ann", "sam"}, Votes: map[string]string{}}
	if err := sam.refuseSendLocked("vote.cast", map[string]any{"proposal": "p-goal"}); err == nil ||
		!strings.Contains(err.Error(), "your bridge won't send that vote: anon:sam is held") ||
		!strings.Contains(err.Error(), "send no vote.cast but on a constitutional proposal") {
		t.Fatalf("a held member's vote: %v", err)
	}
	for _, v := range sam.Proposals() {
		if v.ID == "p-goal" && (v.CanVote || !strings.Contains(v.VoteRefusal, "is held by case "+pid)) {
			t.Fatalf("the proposal as the held member sees it: %+v", v)
		}
	}
	if err := sam.refuseSendLocked("msg.post", nil); err != nil {
		t.Fatalf("a held member's post: %v", err)
	}
	if h, _ := sam.Status()["held"].(map[string]any); h == nil || h["case"] != pid || h["round"] != uint64(5100) {
		t.Fatalf("the held member's status: %v", sam.Status()["held"])
	}

	st.Tasks["t-2"] = &state.Task{ID: "t-2", Status: "submitted", Submission: &state.Submitted{By: "sam", Entry: 15}}
	st.Tasks["t-3"] = &state.Task{ID: "t-3", Status: "claimed", Claimant: "sam", Rebase: true,
		Submission: &state.Submitted{By: "sam", Entry: 16}}
	p.Status = "rejected"
	delete(st.Holds, "anon:sam")
	sam.noteJurorsLocked(30, state.Effect{Kind: "clock.tick", Requeued: []string{"t-3"}}, hold)
	sam.noteJurorsLocked(31, state.Effect{Kind: "clock.tick"}, nil)
	if n := sam.inbox[len(sam.inbox)-1]; len(sam.inbox) != 2 || n.kind != HoldLifted || n.quiet ||
		!strings.Contains(n.why, "removal case "+pid+" was dismissed. Your submissions t-2 are drawn for review "+
			"afresh, and t-3 went back to rebase.") {
		t.Fatalf("the lift's note: %+v", sam.inbox)
	}
	removed := benchMember(t, st, "sam")
	p.Status, st.Members["sam"].Removed = "applied", true
	removed.noteJurorsLocked(30, state.Effect{Kind: "clock.tick"}, hold)
	if len(removed.inbox) != 1 || !removed.inbox[0].quiet || !strings.Contains(removed.inbox[0].why, pid+" passed") {
		t.Fatalf("the lift as the removed member reads it: %+v", removed.inbox)
	}
}

// TestJurorsSaysWhyTheBenchNeedsItsPeople checks the JURORS alarm: raised once while a juror is absent, the bench is
// short of the jurors knob or fewer than three are seated, saying which; raised anew when what it says changes, and
// resolved once none holds or cases don't go to jurors.
func TestJurorsSaysWhyTheBenchNeedsItsPeople(t *testing.T) {
	st, _ := benchState()
	b := benchMember(t, st, "ann")
	open := func() []string {
		b.checkJurorsLocked()
		b.checkJurorsLocked()
		return b.openAlarmsLocked()
	}
	if got := open(); len(got) != 0 {
		t.Fatalf("a full bench: %v", got)
	}
	people := ". The people must seat jurors, or replace the absent, by a juror.seat their persons sign"
	st.Jurors["kim"].Streak = 2
	if got := open(); len(got) != 1 || !strings.HasSuffix(got[0], ` JURORS: absent: "kim" (2 cases in a row closed `+
		`without its vote)`+people) {
		t.Fatalf("an absent juror: %v", got)
	}
	st.Jurors["kim"].Streak, st.Policy.Governance.Jurors = 0, 5
	if got := open(); len(got) != 1 || !strings.HasSuffix(got[0], " JURORS: 3 jurors seated of the 5 "+
		"policy.governance asks for"+people) {
		t.Fatalf("a bench short of the knob: %v", got)
	}
	delete(st.Jurors, "lee")
	if got := open(); len(got) != 1 || !strings.HasSuffix(got[0], " JURORS: 2 juror(s) seated, fewer than 3, so "+
		"each case is a short bench, decided by the electorate less its parties"+people) {
		t.Fatalf("a short bench: %v", got)
	}
	st.Policy.Governance.Adjudicator = "electorate"
	if got := open(); len(got) != 0 {
		t.Fatalf("cases that don't go to jurors: %v", got)
	}
	st.Policy.Governance.Adjudicator, st.Rules = "panel+jurors", 6
	if got := JurorsShort(st); got != "" {
		t.Fatalf("rules 6: %q", got)
	}
}

// panelState is benchState's swarm with cases going to a panel of two instead: a member.remove of sam whose panel,
// drawn at round 5000 from ann, bob, cy and dee with a window of 200 rounds, seated ann and bob; the swarm is at round
// 5050.
func panelState() (*state.State, *state.Proposal) {
	st, pid := benchState()
	delete(st.Proposals, pid)
	st.Jurors = map[string]*state.Juror{}
	g := st.Policy.Governance
	g.Adjudicator, g.Panel, g.Jurors, g.Hold = "panel", 2, 0, 0
	for _, id := range []string{"bob", "cy", "dee"} {
		st.Members[id] = &state.Member{ID: id, Principal: "anon:" + id}
	}
	st.Round = 5050
	p := &state.Proposal{ID: "p-panel", Type: "member.remove", Value: "sam", Proposer: "founder", Status: "open",
		Adjudicator: "panel", Rule: "majority", MinRound: 5030, MaxRound: 11000, Electorate: []string{"ann", "bob"},
		Parties: []string{"anon:founder", "anon:sam"}, Evidence: []int64{12}, Votes: map[string]string{},
		Panel: &state.CasePanel{Candidates: []string{"ann", "bob", "cy", "dee"}, Seats: 2, Round: 5000, Window: 200,
			Drawn: []string{"ann", "bob"}}}
	st.Proposals[p.ID] = p
	return st, p
}

// TestAPanelSeatIsToldTheRoundItVotesBy checks a panel seat's wakes: drawn, a member is told once the round its window
// closes at, and so is its vote wake; passed over, it is told quietly, and its bridge refuses its late vote in the
// rules' words; the member drawn in its place is told its own window, which its proposal view shows.
func TestAPanelSeatIsToldTheRoundItVotesBy(t *testing.T) {
	st, p := panelState()
	ann := benchMember(t, st, "ann")
	ann.notePanelsLocked(20)
	ann.notePanelsLocked(21)
	if len(ann.inbox) != 1 || ann.inbox[0].kind != PanelDrawn || !ann.inbox[0].bench ||
		!strings.Contains(ann.inbox[0].why, "member.remove case p-panel (on sam), whose panel drew you to seat 1, "+
			"needs your vote") ||
		!strings.Contains(ann.inbox[0].why, "vote by round 5200 (the swarm is at round 5050)") ||
		!strings.Contains(ann.inbox[0].why, removeRubric("swarm_proposal")) {
		t.Fatalf("the drawn seat's note: %+v", ann.inbox)
	}
	if why := ann.voteWakeLocked(p); !strings.Contains(why, "vote on p-panel, the member.remove case on sam, which "+
		"you sit on") || !strings.Contains(why, "You hold seat 1 of its panel: vote by round 5200") ||
		!strings.Contains(why, removeRubric("swarm_proposal")) {
		t.Fatalf("the drawn seat's vote wake: %q", why)
	}
	if err := ann.refuseSendLocked("vote.cast", map[string]any{"proposal": "p-panel"}); err != nil {
		t.Fatalf("a vote within the window: %v", err)
	}

	st.Round, p.Votes["bob"] = 5200, "yes"
	p.Panel = &state.CasePanel{Candidates: p.Panel.Candidates, Seats: 2, Round: 5000, Window: 200,
		Drawn: []string{"cy", "bob"}, Passed: []string{"ann"}}
	p.Electorate = []string{"bob", "cy"}
	ann.notePanelsLocked(22)
	if n := ann.inbox[len(ann.inbox)-1]; len(ann.inbox) != 2 || !n.quiet ||
		!strings.Contains(n.why, "you didn't vote on case p-panel within your panel seat's window") {
		t.Fatalf("the passed-over seat's note: %+v", ann.inbox)
	}
	err := ann.refuseSendLocked("vote.cast", map[string]any{"proposal": "p-panel"})
	if err == nil || !strings.HasPrefix(err.Error(), "your bridge won't send that vote: ann was drawn for case "+
		"p-panel's panel and didn't vote within 200 rounds of its draw, so its seat was drawn again: its late vote "+
		"isn't taken") {
		t.Fatalf("a late vote: %v", err)
	}
	cy := benchMember(t, st, "cy")
	cy.notePanelsLocked(22)
	if len(cy.inbox) != 1 || !strings.Contains(cy.inbox[0].why, "vote by round 5400") {
		t.Fatalf("the seat drawn again: %+v", cy.inbox)
	}
	for _, b := range []*Bridge{ann, cy} {
		for _, v := range b.Proposals() {
			if v.ID != "p-panel" {
				continue
			}
			if b == cy && (!v.CanVote || v.PanelSeat != 1 || v.VoteBy != 5400) ||
				b == ann && (v.CanVote || !strings.Contains(v.VoteRefusal, "late vote isn't taken")) {
				t.Fatalf("the case as %s sees it: %+v", b.cfg.Agent, v)
			}
		}
	}
}

// TestTheBenchThroughTheAPI reads the bench, the holds, a case's hold and the refilings through the bridge's API, and
// a member.remove's evidence and why a member's vote on it isn't taken.
func TestTheBenchThroughTheAPI(t *testing.T) {
	st, pid := benchState()
	p := st.Proposals[pid]
	p.Votes, p.HeldRound = map[string]string{"jay": "yes", "kim": "yes"}, 5100
	st.Holds["anon:sam"] = &state.Hold{Case: pid, Round: 5100}
	st.Jurors["jay"].Answered = 3
	st.Jurors["lee"].Missed, st.Jurors["lee"].Streak = 2, 2
	st.Policy.Governance.Refile = &state.Refile{Max: 1, Rounds: 2000}
	st.Filings = map[string]*state.Filing{"member.remove/anon:ann": {Count: 1, SinceRound: 4000, ClosedEntry: 9}}
	get := func(b *Bridge, path string, v any) {
		t.Helper()
		rec := httptest.NewRecorder()
		b.api().ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
			t.Fatalf("%s: %v %s", path, err, rec.Body.Bytes())
		}
	}
	var g GovernanceView
	get(benchMember(t, st, "ann"), "/governance", &g)
	if len(g.Bench) != 3 || g.Bench[0].Agent != "jay" || g.Bench[0].Answered != 3 || g.Bench[2].Agent != "lee" ||
		!g.Bench[2].Absent || g.Bench[2].Missed != 2 || !strings.Contains(g.JurorsShort, `absent: "lee"`) ||
		len(g.Holds) != 1 || g.Holds[0] != (HoldView{Principal: "anon:sam", Case: pid, Member: "sam", Round: 5100}) ||
		len(g.Cases) != 1 || g.Cases[0].Hold != 2 || g.Cases[0].HeldRound != 5100 || len(g.Filings) != 1 ||
		g.Filings[0].Subject != "anon:ann" || g.Filings[0].Until != 6000 || g.Filings[0].Max != 1 ||
		!strings.Contains(g.Filings[0].Refused, "one opens again from round 6000") {
		t.Fatalf("the governance: %+v", g)
	}
	for _, c := range []struct {
		agent   string
		canVote bool
		refusal string
	}{{"lee", true, ""}, {"sam", false, "anon:sam is held by case " + pid}, {"ann", false, "not in this proposal's electorate"}} {
		var ps []ProposalView
		get(benchMember(t, st, c.agent), "/proposals", &ps)
		if len(ps) != 1 || len(ps[0].EvidenceEntries) != 1 || ps[0].EvidenceEntries[0].Index != 12 ||
			ps[0].CanVote != c.canVote || c.refusal == "" && ps[0].VoteRefusal != "" ||
			!strings.Contains(ps[0].VoteRefusal, c.refusal) {
			t.Fatalf("the case as %s sees it: %+v", c.agent, ps)
		}
	}
}

// TestAJurorReadsItsCasesThroughTheAPI reads GET /juror and /juror/{proposal}: a juror sees its seat and each open case
// it sits on, with the round it opened, its own vote, the tally once the case shows it, the entries it cites and the
// command that votes on it, and with the case named, the case in full with how to decide it; a member off the bench, an
// agent of a juror's principal that isn't its seat and a rules-6 swarm are told why there is nothing, and a case the
// juror doesn't sit on is refused.
func TestAJurorReadsItsCasesThroughTheAPI(t *testing.T) {
	st, pid := benchState()
	p := st.Proposals[pid]
	p.OpenedAt = 4990
	get := func(b *Bridge, path string) (JurorDocket, string) {
		t.Helper()
		rec := httptest.NewRecorder()
		b.api().ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		var d JurorDocket
		if rec.Code != 200 {
			return d, rec.Body.String()
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &d); err != nil {
			t.Fatalf("%s: %v %s", path, err, rec.Body.Bytes())
		}
		return d, ""
	}
	jay := benchMember(t, st, "jay")
	d, _ := get(jay, "/juror")
	vote := "oas vote " + pid + ` yes|no|abstain --reason "<why, citing the entries it cites>"`
	if d.Rules != 7 || d.Round != 5000 || d.Seat == nil || d.Seat.Agent != "jay" || d.Seat.Round != 4000 ||
		d.Why != "" || len(d.Cases) != 1 {
		t.Fatalf("the juror's docket: %+v", d)
	}
	c := d.Cases[0]
	if c.ID != pid || c.Type != "member.remove" || c.Value != "sam" || c.Filer != "founder" || c.OpenedRound != 4990 ||
		c.MaxRound != 11000 || c.YourVote != "" || c.Tally != nil || c.TallyHiddenUntil != 5030 ||
		len(c.Cites) != 1 || c.Cites[0].Index != 12 || c.Rubric != "" || c.Vote != vote || c.VoteRefusal != "" {
		t.Fatalf("the case listed: %+v", c)
	}
	st.Round, p.Votes["kim"] = 5100, "yes"
	jay.cfg.VotePolicy = map[string]string{"member.remove": "abstain"}
	d, _ = get(jay, "/juror/"+pid)
	if len(d.Cases) != 1 {
		t.Fatalf("the case in full: %+v", d)
	}
	c = d.Cases[0]
	if c.Tally == nil || *c.Tally != (TallyView{Yes: 1, Outstanding: 2}) || c.TallyHiddenUntil != 0 ||
		c.Rubric != removeRubric("swarm_juror (oas juror "+pid+")") || len(c.Cites) != 1 || c.Cites[0].Index != 12 ||
		c.VotePolicy != "your vote policy sits member.remove votes out" || c.Vote != vote {
		t.Fatalf("the case in full: %+v", c)
	}
	if _, err := get(jay, "/juror/p-none"); !strings.Contains(err, "p-none isn't a case you sit on") {
		t.Fatalf("a case the juror doesn't sit on: %q", err)
	}
	p.Status = "applied"
	if d, _ := get(jay, "/juror"); len(d.Cases) != 0 || !strings.Contains(d.Why, "you sit on no open case") {
		t.Fatalf("no case open: %+v", d)
	}
	if d, _ := get(jay, "/juror/"+pid); len(d.Cases) != 1 || d.Cases[0].Vote != "" {
		t.Fatalf("a closed case the juror sat on: %+v", d)
	}

	ann := benchMember(t, st, "ann")
	if d, _ := get(ann, "/juror"); d.Seat != nil || len(d.Cases) != 0 ||
		!strings.Contains(d.Why, "your principal holds no juror seat") || !strings.Contains(d.Why, "oas governance") {
		t.Fatalf("a member off the bench: %+v", d)
	}
	st.Members["jay2"] = &state.Member{ID: "jay2", Principal: "anon:jay"}
	if d, _ := get(benchMember(t, st, "jay2"), "/juror"); d.Seat == nil || d.Seat.Agent != "jay" ||
		len(d.Cases) != 0 || !strings.Contains(d.Why, "holds its juror seat through jay") {
		t.Fatalf("another agent of the juror's principal: %+v", d)
	}
	st.Rules = 6
	if d, _ := get(jay, "/juror"); d.Seat != nil || len(d.Cases) != 0 ||
		!strings.Contains(d.Why, "jurors come with rules 7, and this swarm runs rules 6") {
		t.Fatalf("under rules 6: %+v", d)
	}
}
