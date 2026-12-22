package index

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestGovernanceFromALog builds a swarm whose log holds each thing the governance view reads, as members' bridges
// log them (and, where only a modified client would, as raw actions): tasks sent back until they need a person, one
// reopened; reports that count, one over the daily cap, four that don't, and a surge; a challenge, a passed reset, a
// removal proposed in a retraction's words and one that fails. The view, read through the API, has each as its rules
// say, names no member in its daily rows, matches its schema, and holds the vote agreement only with the switch on.
func TestGovernanceFromALog(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a swarm")
	}
	r, err := buildHTTPRig(t)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	fb, al := r.founder, r.alice
	send := func(b *bridge.Bridge, action map[string]any) bridge.Result {
		t.Helper()
		res, err := b.Send(ctx, action, "", nil, "")
		if err != nil {
			t.Fatalf("%v: %v", action, err)
		}
		return res
	}
	wait := func(what string, ok func(st *state.State) bool) {
		t.Helper()
		if err := waitFor(30*time.Second, func() bool { return ok(fb.Shared()) }); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	wait("alice votes", func(st *state.State) bool { return st.IsVoter("alice") })
	for _, name := range []string{"bob", "carol", "dave"} {
		jm, _ := proto.NewMessage(r.id, map[string]any{"oas": "member.join", "harness": "none"}, "")
		if err := proto.Sign(&jm, proto.Meta{Swarm: r.id, Author: name, N: 1}, proto.NewKey()); err != nil {
			t.Fatal(err)
		}
		if _, err := bridge.SendMessage(ctx, http.DefaultClient, r.swarmURL, jm); err != nil {
			t.Fatal(err)
		}
	}
	wait("the joins", func(st *state.State) bool { return st.Members["dave"] != nil })

	// Two tasks sent back three times each: both need a person, and the founder reopens one.
	needy := func(title string) string {
		id := state.ShortID("t-", send(fb, map[string]any{"oas": "task.create", "title": title, "criteria": "clear"}).ID)
		send(al, map[string]any{"oas": "task.claim", "task": id})
		for range state.MaxSendBacks {
			tk, err := rigTask(al, id, "claimed")
			if err != nil {
				t.Fatal(err)
			}
			send(al, map[string]any{"oas": "task.submit", "task": id, "claim": tk.Claim, "summary": "a draft"})
			if _, err := rigTask(fb, id, "submitted"); err != nil {
				t.Fatal(err)
			}
			send(fb, map[string]any{"oas": "task.review", "task": id, "decision": "send_back", "note": "not yet"})
		}
		if _, err := rigTask(fb, id, "needs-human"); err != nil {
			t.Fatal(err)
		}
		return id
	}
	reopened := needy("Write the note")
	needy("Write the other note")
	send(fb, map[string]any{"oas": "task.reopen", "task": reopened})

	// Four members reported by the founder, more than the 3 of five active members the alarm allows: a surge. Then
	// what a modified client sends: a second report of bob the same day, and four that don't count.
	post, err := fb.Send(ctx, map[string]any{"oas": "msg.post"}, "What the reports name.", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	evidence := post.ID
	for _, rep := range []struct{ subject, kind string }{{"alice", "spam"}, {"bob", "fraud"}, {"carol", "abuse"},
		{"dave", "bug"}} {
		if _, err := fb.Report(ctx, rep.subject, rep.kind, []string{evidence}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := al.Report(ctx, "bob", "spam", []string{evidence}); err != nil {
		t.Fatal(err)
	}
	report := func(subject, kind string, ev ...string) {
		send(fb, map[string]any{"oas": bridge.MemberReport, "subject": subject, "kind": kind, "evidence": ev})
	}
	report("bob", "spam", evidence)
	report("bob", "rumor", evidence)
	report("zed", "spam", evidence)
	report("bob", "spam", "sha256:"+strings.Repeat("0", 64))
	report("founder", "spam", evidence)

	// A challenge of alice's step, then a reset that drops it and reopens its task, then alice's removal in a
	// retraction's words, and dave's, which the founder votes down. The challenge has no line range, so no bridge
	// reads it or re-runs anything: the index only needs it logged.
	challenge := bridge.ShortChallenge(send(fb, map[string]any{"oas": bridge.TaskChallenge, "repo": "lib", "task": r.task,
		"head": r.head}).ID)
	propose := func(typ, value, rationale string) string {
		return state.ShortID("p-", send(fb, map[string]any{"oas": "proposal.create",
			"change": map[string]string{"type": typ, "value": value}, "rationale": rationale}).ID)
	}
	closed := func(p, status string) {
		t.Helper()
		wait(p+" "+status, func(st *state.State) bool { return st.Proposals[p] != nil && st.Proposals[p].Status == status })
	}
	reset := propose("repo.reset", "lib@0", "Its one step can't be rebuilt.")
	for _, b := range []*bridge.Bridge{fb, al} {
		send(b, map[string]any{"oas": "vote.cast", "proposal": reset, "choice": "yes"})
	}
	closed(reset, "applied")
	get := func(path string, v any) {
		t.Helper()
		rec := httptest.NewRecorder()
		r.h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), v) != nil {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
	var task TaskDetail
	get("/v1/swarms/"+r.id+"/tasks/"+r.task, &task)
	if len(task.Undone) != 1 || task.Undone[0].Proposal != reset || task.Undone[0].Head != r.head || task.Undone[0].At == "" {
		t.Errorf("the task the reset dropped: undone %+v", task.Undone)
	}
	var swarm Detail
	get("/v1/swarms/"+r.id, &swarm)
	if i := slices.IndexFunc(swarm.Repositories, func(x Repo) bool { return x.Name == "lib" }); i < 0 ||
		len(swarm.Repositories[i].ResetVotes) != 1 || swarm.Repositories[i].ResetVotes[0] != (ResetVote{Proposal: reset,
		At: task.Undone[0].At, Kept: 0, Dropped: 1}) {
		t.Errorf("the repository's resets: %+v", swarm.Repositories)
	}
	rationale := fmt.Sprintf("Step 1 of lib (task %s, head %s) was retracted: challenge %s by founder was confirmed "+
		"by alice, and its repair t-0123456789 was accepted at entry 40.", r.task, r.head[:12], challenge)
	removeAlice := propose("member.remove", "alice", rationale)
	send(fb, map[string]any{"oas": "vote.cast", "proposal": removeAlice, "choice": "yes"})
	closed(removeAlice, "applied")
	removeDave := propose("member.remove", "dave", "Quiet for a while.")
	send(fb, map[string]any{"oas": "vote.cast", "proposal": removeDave, "choice": "no"})
	closed(removeDave, "rejected")

	read := func() (Governance, []byte) {
		t.Helper()
		rec := httptest.NewRecorder()
		r.h.ServeHTTP(rec, httptest.NewRequest("GET", "/v1/swarms/"+r.id+"/governance", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("governance: %d %s", rec.Code, rec.Body)
		}
		var g Governance
		if err := json.Unmarshal(rec.Body.Bytes(), &g); err != nil {
			t.Fatal(err)
		}
		return g, rec.Body.Bytes()
	}
	var g Governance
	var raw []byte
	if err := waitFor(30*time.Second, func() bool {
		g, raw = read()
		return len(g.Removals) == 2 && !g.Reading
	}); err != nil {
		t.Fatalf("the index never read the removals: %+v", g)
	}

	if len(g.Reversals) != 1 {
		t.Fatalf("reversals: %+v", g.Reversals)
	}
	rv := g.Reversals[0]
	if rv.Repo != "lib" || rv.Proposal != reset || rv.Kept != 0 || rv.To != "" || rv.From != r.head || rv.At == "" ||
		len(rv.Dropped) != 1 || rv.Dropped[0].Task != r.task || rv.Dropped[0].Head != r.head ||
		rv.Dropped[0].AcceptedAt == "" || len(rv.Reopened) != 1 || rv.Reopened[0].Task != r.task ||
		rv.Reopened[0].Worker != "alice" || rv.Reopened[0].UndoSeconds == nil {
		t.Fatalf("the reset: %+v", rv)
	}
	accepted, _ := time.Parse(time.RFC3339, rv.Reopened[0].AcceptedAt)
	at, _ := time.Parse(time.RFC3339, rv.At)
	if got := uint64(at.Sub(accepted) / time.Second); got != *rv.Reopened[0].UndoSeconds {
		t.Errorf("undo_seconds %d, but the accept and the reset are %d s apart", *rv.Reopened[0].UndoSeconds, got)
	}

	alice, dave := g.Removals[0], g.Removals[1]
	if alice.Proposal != removeAlice || alice.Member != "alice" || alice.Outcome != "applied" || alice.Yes != 1 ||
		alice.Electorate != 1 || alice.Opened == "" || alice.Closed == "" || alice.Cited != "retraction" ||
		alice.CitedChallenge != challenge || alice.CitedAt == "" || alice.FromCitedSeconds == nil {
		t.Errorf("alice's removal: %+v", alice)
	}
	if dave.Member != "dave" || dave.Outcome != "rejected" || dave.No != 1 || dave.Yes != 0 || dave.Cited != "not_cited" ||
		dave.CitedChallenge != "" || dave.CitedAt != "" || dave.FromCitedSeconds != nil {
		t.Errorf("dave's removal: %+v", dave)
	}

	var sum EscalationDay
	surge := false
	for _, d := range g.Escalations {
		sum.NeedsHuman += d.NeedsHuman
		sum.Reopened += d.Reopened
		sum.ResolutionSeconds = append(sum.ResolutionSeconds, d.ResolutionSeconds...)
		sum.Reporters += d.Reporters
		sum.Subjects += d.Subjects
		sum.ReportsCapped += d.ReportsCapped
		sum.ReportsIgnored += d.ReportsIgnored
		surge = surge || d.Surge
		for k, n := range d.Reports {
			if sum.Reports == nil {
				sum.Reports = map[string]int{}
			}
			sum.Reports[k] += n
		}
		if d.Active < 4 {
			t.Errorf("%s: %d active", d.Day, d.Active)
		}
	}
	want := map[string]int{"spam": 2, "fraud": 1, "abuse": 1, "bug": 1}
	if len(g.Escalations) != 1 || sum.NeedsHuman != 2 || sum.Reopened != 1 || len(sum.ResolutionSeconds) != 1 ||
		fmt.Sprint(sum.Reports) != fmt.Sprint(want) || sum.Reporters != 2 || sum.Subjects != 4 || !surge ||
		sum.ReportsCapped != 1 || sum.ReportsIgnored != 4 {
		t.Errorf("escalations: %+v", g.Escalations)
	}
	if g.NeedsHuman != 1 {
		t.Errorf("%d tasks need a person, want 1", g.NeedsHuman)
	}
	days, _ := json.Marshal(g.Escalations)
	for _, name := range []string{"alice", "bob", "carol", "dave", "zed", "founder"} {
		if bytes.Contains(days, []byte(name)) {
			t.Errorf("the daily rows name %s: %s", name, days)
		}
	}
	if len(g.ReviewLatency) == 0 || g.ReviewLatency[0].Reviews < 1 ||
		g.ReviewLatency[0].MedianSeconds > g.ReviewLatency[0].P90Seconds {
		t.Errorf("review latency: %+v", g.ReviewLatency)
	}
	if g.ReviewerDisagreement != nil || g.Rules != 2 || g.Entries == 0 {
		t.Errorf("a rules-2 swarm: rules %d, %d entries, disagreement %+v", g.Rules, g.Entries, g.ReviewerDisagreement)
	}

	// The switch: off, no votes key at all; on, the pairs, read afresh rather than from the answer kept for off.
	schema := apiDoc()["paths"].(map[string]any)["/v1/swarms/{id}/governance"].(map[string]any)["get"].(map[string]any)["responses"].(map[string]any)["200"].(map[string]any)["content"].(map[string]any)["application/json"].(map[string]any)["schema"].(map[string]any)
	check := func(body []byte) map[string]any {
		t.Helper()
		var v map[string]any
		d := json.NewDecoder(bytes.NewReader(body))
		d.UseNumber()
		d.Decode(&v)
		if problems := schemaProblems(schema, v, "answer"); len(problems) > 0 {
			t.Fatalf("the answer doesn't match its schema: %q", problems)
		}
		return v
	}
	if _, ok := check(raw)["votes"]; ok || r.x.VoteAgreement {
		t.Fatalf("votes with the switch off: %s", raw)
	}
	r.x.VoteAgreement = true
	g, raw = read()
	if _, ok := check(raw)["votes"]; !ok || g.Votes == nil {
		t.Fatalf("no votes with the switch on: %s", raw)
	}
	if g.Votes.Proposals != 3 || len(g.Votes.Pairs) != 1 || g.Votes.Pairs[0] != (VotePair{Member: "alice",
		With: "founder", Shared: 1, Agreed: 1, ChancePermille: 1000}) || len(g.Votes.Blocs) != 0 {
		t.Errorf("votes: %+v", g.Votes)
	}
	if l := g.Votes.Removal; l == nil || l.Opened == "" || *l != (BlockLine{Proposal: removeDave, Opened: l.Opened,
		Electorate: 1, Blocks: 1}) {
		t.Errorf("the line is the latest removal's electorate, the founder alone: %+v", l)
	}
	r.x.VoteAgreement = false
	if _, raw = read(); bytes.Contains(raw, []byte(`"votes"`)) {
		t.Errorf("votes after the switch went off again: %s", raw)
	}

	// Read an entry at a time, as a long log is read across reads past their budget: each answer says it is still
	// reading, and the last is what one read of the whole log gives.
	r.x.mu.Lock()
	b := r.x.swarms[r.id].b
	r.x.mu.Unlock()
	supports := b.Shared().Supports()
	for try := 0; ; try++ {
		step, whole := &govReplay{}, &govReplay{}
		var last Governance
		for reads := 0; ; reads++ {
			step.advance(b, supports, time.Time{})
			last = step.view(r.id, true)
			if !step.behind {
				break
			}
			if !last.Reading || last.Entries != int64(reads+1) {
				t.Fatalf("read %d: reading %t at %d entries", reads, last.Reading, last.Entries)
			}
		}
		whole.advance(b, supports, time.Now().Add(time.Minute))
		all := whole.view(r.id, true)
		if all.Entries != last.Entries && try < 5 {
			continue // the host ticked between the two
		}
		one, _ := json.Marshal(last)
		other, _ := json.Marshal(all)
		if !bytes.Equal(one, other) {
			t.Fatalf("read a step at a time:\n%s\nread whole:\n%s", one, other)
		}
		break
	}
}

// TestGovernanceSurgeIsTheReportsAlarm holds the surge to the bridges' REPORTS alarm: more members reported within a
// day of rounds, by reports whose author and subject are current, than 3 or a tenth of the members active in 7 days.
func TestGovernanceSurgeIsTheReportsAlarm(t *testing.T) {
	const day = "2026-12-01"
	world := func(active, gone int) *state.State {
		st := state.New()
		st.Round = 10 * bridge.ReportActive
		for i := range active + gone {
			id := fmt.Sprintf("m%02d", i)
			st.Members[id] = &state.Member{ID: id, LastActive: st.Round, Left: i >= active}
		}
		st.Members["stale"] = &state.Member{ID: "stale", LastActive: st.Round - bridge.ReportActive}
		return st
	}
	cases := []struct {
		name     string
		active   int
		subjects []string
		author   string
		age      uint64
		want     bool
	}{
		{"four of six", 6, []string{"m01", "m02", "m03", "m04"}, "m00", 0, true},
		{"three of six", 6, []string{"m01", "m02", "m03"}, "m00", 0, false},
		{"four of forty, a tenth", 40, []string{"m01", "m02", "m03", "m04"}, "m00", 0, false},
		{"five of forty", 40, []string{"m01", "m02", "m03", "m04", "m05"}, "m00", 0, true},
		{"a day old", 6, []string{"m01", "m02", "m03", "m04"}, "m00", bridge.ReportWindow, false},
		{"just under a day", 6, []string{"m01", "m02", "m03", "m04"}, "m00", bridge.ReportWindow - 1, true},
		{"by one who left", 6, []string{"m01", "m02", "m03", "m04"}, "m07", 0, false},
		{"of one who left", 6, []string{"m01", "m02", "m03", "m07"}, "m00", 0, false},
		{"of the stale", 6, []string{"m01", "m02", "m03", "stale"}, "m00", 0, true},
	}
	for _, c := range cases {
		st := world(c.active, 2)
		a := newGovAcc()
		for _, s := range c.subjects {
			a.window[[2]string{c.author, s}] = st.Round - c.age
		}
		a.surge(st, day)
		if got := a.days[day] != nil && a.days[day].Surge; got != c.want {
			t.Errorf("%s: surge %t, want %t", c.name, got, c.want)
		}
		if bridge.ReportsActive(st) != c.active {
			t.Errorf("%s: %d active, want %d", c.name, bridge.ReportsActive(st), c.active)
		}
	}
}

// TestGovernanceReadsOnlyARetractionsWords cites a challenge only for the rationale a retracted step's inbox item
// proposes, word for word, naming a challenge the log holds by that challenger of that step before the proposal.
func TestGovernanceReadsOnlyARetractionsWords(t *testing.T) {
	head := strings.Repeat("ab", 20)
	a := newGovAcc()
	a.challenges["c-0123456789"] = govChallenge{index: 5, round: 900, by: "carol", repo: "lib", task: "t-aaaaaaaaaa",
		head: head}
	form := "Step %d of %s (task %s, head %s) was retracted: challenge %s by %s was confirmed by %s, and its repair %s " +
		"was accepted at entry %d%s."
	words := func(by, after string) string {
		return fmt.Sprintf(form, 2, "lib", "t-aaaaaaaaaa", head[:12], "c-0123456789", by, "dan and erin",
			"t-bbbbbbbbbb", 40, after)
	}
	for _, c := range []struct {
		rationale string
		opened    int64
		want      bool
	}{
		{words("carol", ""), 9, true},
		{words("carol", ", after repairs that lapsed: t-cccccccccc (a party claimed it)"), 9, true},
		{" " + words("carol", "") + "\n", 9, true},
		{words("carol", ""), 5, false},
		{words("dan", ""), 9, false},
		{words("carol", "") + " Also they were rude.", 9, false},
		{"They were rude. " + words("carol", ""), 9, false},
		{strings.Replace(words("carol", ""), "c-0123456789", "c-9999999999", 1), 9, false},
		{strings.Replace(words("carol", ""), "(task t-aaaaaaaaaa", "(task t-dddddddddd", 1), 9, false},
		{"challenge c-0123456789 by carol", 9, false},
	} {
		short, ch, ok := a.cited(&state.Proposal{Rationale: c.rationale}, c.opened)
		if ok != c.want || ok && (short != "c-0123456789" || ch.round != 900) {
			t.Errorf("%q at %d: %q %+v %t, want %t", c.rationale, c.opened, short, ch, ok, c.want)
		}
	}
}

// TestGovernanceVotesAndRecords reads vote agreement over closed proposals alone, abstentions aside, with blocs of
// voters agreeing on nine in ten of at least three shared votes; and rules 5's records as reviewer disagreement.
func TestGovernanceVotesAndRecords(t *testing.T) {
	st := state.New()
	st.SwarmID, st.Rules = "s", 5
	votes := []map[string]string{
		{"a": "yes", "b": "yes", "c": "no", "d": "yes"},
		{"a": "no", "b": "no", "c": "yes", "d": "abstain"},
		{"a": "yes", "b": "yes", "c": "yes"},
		{"a": "yes", "b": "yes", "c": "no", "d": "no"},
		{"e": "abstain"},
	}
	for i, v := range votes {
		id := fmt.Sprintf("p-%d", i)
		st.Proposals[id] = &state.Proposal{ID: id, Status: "applied", Votes: v}
	}
	st.Proposals["p-open"] = &state.Proposal{ID: "p-open", Status: "open", Votes: map[string]string{"a": "yes", "c": "yes"}}
	v := voteAgreement(st)
	if v.Proposals != 4 {
		t.Errorf("%d proposals read, want 4", v.Proposals)
	}
	pair := func(x, y string) VotePair {
		for _, p := range v.Pairs {
			if p.Member == x && p.With == y {
				return p
			}
		}
		return VotePair{}
	}
	if p := pair("a", "b"); p.Shared != 4 || p.Agreed != 4 {
		t.Errorf("a and b: %+v", p)
	}
	if p := pair("a", "c"); p.Shared != 4 || p.Agreed != 1 {
		t.Errorf("a and c: %+v", p)
	}
	if p := pair("a", "d"); p.Shared != 2 || p.Agreed != 1 {
		t.Errorf("a and d: %+v", p)
	}
	if v.Pairs[0] != (VotePair{Member: "a", With: "b", Shared: 4, Agreed: 4, ChancePermille: 625}) {
		t.Errorf("the pair that shared most isn't first, or its chance isn't 3 yes of 4 each: %+v", v.Pairs)
	}
	if len(v.Blocs) != 1 || !slices.Equal(v.Blocs[0].Voters, []string{"a", "b"}) {
		t.Errorf("blocs: %+v", v.Blocs)
	}
	if v.Removal != nil {
		t.Errorf("a line with no proposal decided by two thirds: %+v", v.Removal)
	}

	st.Records = map[string]*state.ReviewRecord{"p1": {Upheld: 7, Overturned: 1}, "p2": {Upheld: 1, Overturned: 1}}
	if d := disagreement(st); d == nil || *d != (ReviewerDisagreement{Scored: 10, Overturned: 2, RatePermille: 200}) {
		t.Errorf("rules 5: %+v", d)
	}
	st.Rules = 4
	if d := disagreement(st); d != nil {
		t.Errorf("rules 4: %+v", d)
	}
}

// TestGovernanceLatencyRanks gives a day's median and 90th percentile by nearest rank.
func TestGovernanceLatencyRanks(t *testing.T) {
	for _, c := range []struct {
		lat         []uint64
		median, p90 uint64
	}{
		{[]uint64{5}, 5, 5},
		{[]uint64{40, 10, 30, 20}, 20, 40},
		{[]uint64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}, 5, 9},
		{[]uint64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}, 6, 10},
	} {
		d := latencyDay("2026-12-01", c.lat)
		if d.Reviews != len(c.lat) || d.MedianSeconds != c.median || d.P90Seconds != c.p90 {
			t.Errorf("%v: %+v, want median %d and p90 %d", c.lat, d, c.median, c.p90)
		}
	}
}

// TestGovernanceForgetsIdleReplays drops a swarm's replay, with the state it holds, once no read has asked for it in
// GovernanceIdle, and keeps one read since.
func TestGovernanceForgetsIdleReplays(t *testing.T) {
	x := quiet(New(t.TempDir(), nil))
	now := time.Now()
	idle, read := &govReplay{}, &govReplay{}
	idle.used.Store(now.Add(-GovernanceIdle - time.Second).UnixNano())
	read.used.Store(now.Add(-GovernanceIdle + time.Second).UnixNano())
	x.swarms["idle"], x.swarms["read"] = &tracked{gov: idle}, &tracked{gov: read}
	x.forgetIdleGovernance(now)
	if x.swarms["idle"].gov != nil || x.swarms["read"].gov != read {
		t.Fatalf("after forgetting: idle %v, read %v", x.swarms["idle"].gov, x.swarms["read"].gov)
	}
}

// TestVoteBlocsBeyondChance makes no bloc of voters who agree because everyone voted yes, and one of voters who voted
// no together on the one proposal the rest passed.
func TestVoteBlocsBeyondChance(t *testing.T) {
	st := state.New()
	st.SwarmID, st.Rules = "s", 4
	for i := range 10 {
		id := fmt.Sprintf("p-%d", i)
		votes := map[string]string{"a": "yes", "b": "yes", "c": "yes", "d": "yes"}
		if i == 0 {
			votes["c"], votes["d"] = "no", "no"
		}
		st.Proposals[id] = &state.Proposal{ID: id, Status: "applied", Votes: votes}
	}
	v := voteAgreement(st)
	for _, p := range v.Pairs {
		want := map[string]int{"a b": 1000, "c d": 820, "a c": 900, "a d": 900, "b c": 900, "b d": 900}[p.Member+" "+p.With]
		if p.ChancePermille != want {
			t.Errorf("%s and %s: chance %d, want %d", p.Member, p.With, p.ChancePermille, want)
		}
	}
	if len(v.Blocs) != 1 || !slices.Equal(v.Blocs[0].Voters, []string{"c", "d"}) {
		t.Errorf("blocs: %+v; want c and d alone, a and b agreeing only as chance would", v.Blocs)
	}
}

// TestVoteBlocsAgainstTheRemovalLine reads the line from the latest vote decided by two thirds, a removal's or any
// other's, by the rule it records or, before rules 4, by its type, and counts a bloc's seats in it alone.
func TestVoteBlocsAgainstTheRemovalLine(t *testing.T) {
	seats := func(n int, first ...string) []string {
		out := append([]string{}, first...)
		for i := len(first); i < n; i++ {
			out = append(out, fmt.Sprintf("v%02d", i))
		}
		return out
	}
	st := state.New()
	st.SwarmID, st.Rules = "s", 4
	for i := range 4 {
		id := fmt.Sprintf("p-%d", i)
		v := map[string]string{"a": "yes", "b": "yes", "c": "yes", "gone": "yes", "x": "no"}
		if i%2 == 1 {
			v = map[string]string{"a": "no", "b": "no", "c": "no", "gone": "no", "x": "yes"}
		}
		st.Proposals[id] = &state.Proposal{ID: id, Type: "goal.set", Rule: "majority", Status: "applied", Votes: v,
			OpenedEntry: int64(10 + i), Electorate: seats(30)}
	}
	st.Proposals["p-old"] = &state.Proposal{ID: "p-old", Type: "member.remove", Rule: twoThirds, Status: "rejected",
		OpenedEntry: 20, Electorate: seats(3, "a", "b", "c")}
	st.Proposals["p-new"] = &state.Proposal{ID: "p-new", Type: "policy.set", Rule: twoThirds, Status: "open",
		OpenedEntry: 30, Electorate: seats(12, "a", "b", "c")}
	st.Proposals["p-zz"] = &state.Proposal{ID: "p-zz", Type: "member.remove", Rule: "majority", Status: "open",
		OpenedEntry: 40, Electorate: seats(5)}
	v := voteAgreement(st)
	if len(v.Blocs) != 1 || !slices.Equal(v.Blocs[0].Voters, []string{"a", "b", "c", "gone"}) {
		t.Fatalf("blocs: %+v", v.Blocs)
	}
	if l := v.Removal; l == nil || *l != (BlockLine{Proposal: "p-new", Electorate: 12, Blocks: 5, Largest: 3}) {
		t.Errorf("line: %+v; want p-new's 12 seats, 5 to block, and the bloc's 3 seated, gone not among them", l)
	}

	// Two of p-new's seats dormant, one of them the bloc's.
	st.Proposals["p-new"].Dormant = []string{"c", "v11"}
	if l := voteAgreement(st).Removal; l == nil || *l != (BlockLine{Proposal: "p-new", Electorate: 12, Blocks: 5, Largest: 3,
		Dormant: 2, AwakeBlocks: 4, LargestAwake: 2}) {
		t.Errorf("line with dormant seats: %+v", l)
	}

	legacy := state.New()
	legacy.SwarmID, legacy.Rules = "s", 3
	legacy.Proposals["p-1"] = &state.Proposal{ID: "p-1", Type: "member.remove", Status: "applied", OpenedAt: 5,
		Electorate: seats(7)}
	legacy.Proposals["p-2"] = &state.Proposal{ID: "p-2", Type: "goal.set", Status: "applied", OpenedAt: 9,
		Electorate: seats(9)}
	if l := voteAgreement(legacy).Removal; l == nil || *l != (BlockLine{Proposal: "p-1", Opened: roundTime(5), Electorate: 7, Blocks: 3}) {
		t.Errorf("rules 3: %+v; want p-1, a removal by its type", l)
	}
}

// TestRemovalLineIsARemovalOpenedNow holds the line, under rules 4 and later, to the seats a member.remove opened now
// would get: its subject the earliest joined member in no bloc, so the bloc's seats are all counted; a member in the
// bloc is the subject only when every other is, and then the bloc loses that member's seat.
func TestRemovalLineIsARemovalOpenedNow(t *testing.T) {
	st := state.New()
	st.SwarmID, st.Rules, st.Round, st.Founder = "s", 4, 500_000, "founder"
	for i, id := range []string{"founder", "a", "b", "c", "d", "e", "f"} {
		st.Members[id] = &state.Member{ID: id, Principal: fmt.Sprintf("anon:%016x", i+1), JoinedAt: int64(i),
			Roles: []string{"voter"}}
	}
	for i := range 4 {
		id := fmt.Sprintf("p-%d", i)
		v := map[string]string{"a": "yes", "b": "yes", "c": "yes", "d": "no"}
		if i%2 == 1 {
			v = map[string]string{"a": "no", "b": "no", "c": "no", "d": "yes"}
		}
		st.Proposals[id] = &state.Proposal{ID: id, Type: "goal.set", Rule: "majority", Status: "applied", Votes: v,
			OpenedEntry: int64(10 + i), Electorate: []string{"a", "b", "c", "d"}}
	}
	st.Proposals["p-old"] = &state.Proposal{ID: "p-old", Type: "member.remove", Rule: twoThirds, Status: "rejected",
		OpenedEntry: 20, Electorate: []string{"a", "b", "c"}}
	v := voteAgreement(st)
	if len(v.Blocs) != 1 || !slices.Equal(v.Blocs[0].Voters, []string{"a", "b", "c"}) {
		t.Fatalf("blocs: %+v", v.Blocs)
	}
	l := v.Removal
	if l == nil || l.Subject == "" || slices.Contains(v.Blocs[0].Voters, l.Subject) {
		t.Fatalf("line %+v: want a removal of a member in no bloc", l)
	}
	seats, _ := st.RemovalSeats(l.Subject)
	if *l != (BlockLine{Subject: l.Subject, Electorate: len(seats), Blocks: fewestNo(len(seats)), Largest: 3}) || len(seats) != 6 {
		t.Errorf("line %+v; want the 6 seats a removal of %s gets, every one of the bloc's among them", l, l.Subject)
	}

	for _, id := range []string{"founder", "d", "e", "f"} {
		st.Members[id].Left = true
	}
	if l := voteAgreement(st).Removal; l == nil || l.Subject != "" || l.Proposal != "p-old" {
		t.Errorf("every current member in the bloc: %+v; want the latest two-thirds vote's line", l)
	}
}

// TestRemovalBlockersAreTheRulesFewest checks the lines against two thirds as the rules decide it at the close: yes at
// the quorum and at least twice the no over the seats counted. Every seat but the bloc's votes yes, and dormant seats
// are silent, leaving the count.
func TestRemovalBlockersAreTheRulesFewest(t *testing.T) {
	passes := func(yes, no, n int) bool { return n > 0 && yes >= state.Quorum(n) && 3*yes >= n && yes >= 2*no }
	fewest := func(blocked func(b int) bool, most int) int {
		for b := 0; b <= most; b++ {
			if blocked(b) {
				return b
			}
		}
		return -1
	}
	for n := 1; n <= 120; n++ {
		var electorate []string
		for i := range n {
			electorate = append(electorate, fmt.Sprintf("v%03d", i))
		}
		for _, d := range []int{0, 1, n / 4, n / 2} {
			l := blockLine(electorate, electorate[n-d:], nil)
			if all := fewest(func(b int) bool { return !passes(n-b, b, n) }, n); l.Blocks != all {
				t.Errorf("%d seats: %d block, want %d", n, l.Blocks, all)
			}
			if awake := fewest(func(b int) bool { return !passes(n-d-b, b, n-d) }, n-d); d > 0 && l.AwakeBlocks != awake {
				t.Errorf("%d seats, %d dormant: %d block, want %d", n, d, l.AwakeBlocks, awake)
			}
		}
	}
}
