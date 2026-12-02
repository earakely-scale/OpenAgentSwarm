package state

import (
	"fmt"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

func mustOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func sponsor(w *world, by, member *actor) error {
	return w.apply(by, map[string]any{"oas": "member.sponsor", "member": member.id}, "")
}

// rules3Voters starts a rules-3 swarm at round 1000 and earns alice and bob votes the way the rules allow: alice
// through the founder alone, while it is the only voter, and bob through accepts from both. The founder sponsors both.
func rules3Voters(t *testing.T) (w *world, founder, alice, bob *actor) {
	t.Helper()
	w, founder = newWorldRules(t, "open", 3)
	mustOK(t, w.tick(1000))
	alice, bob = join(t, w, "alice", ""), join(t, w, "bob", "")
	for i := 0; i < EarnAccepts; i++ {
		mustOK(t, accepted(t, w, founder, alice, founder))
	}
	if w.st.IsVoter("alice") {
		t.Fatal("alice votes without a sponsor")
	}
	mustOK(t, sponsor(w, founder, alice))
	if !w.st.IsVoter("alice") {
		t.Fatalf("three accepts from the only voter and its sponsorship should earn alice a vote: %+v",
			w.st.Members["alice"])
	}
	mustOK(t, accepted(t, w, founder, bob, alice))
	mustOK(t, accepted(t, w, alice, bob, founder))
	mustOK(t, accepted(t, w, founder, bob, alice))
	mustOK(t, sponsor(w, founder, bob))
	if !w.st.IsVoter("bob") {
		t.Fatalf("bob met the bar and has a sponsor: %+v", w.st.Members["bob"])
	}
	return w, founder, alice, bob
}

func TestRules3EarnedVote(t *testing.T) {
	w, founder := newWorldRules(t, "open", 3)
	mustOK(t, w.tick(1000))
	alice, bob := join(t, w, "alice", ""), join(t, w, "bob", "")
	// While the founder is the only voter, its accepts count even on tasks it created: no one else could give any.
	for i := 0; i < EarnAccepts; i++ {
		mustOK(t, accepted(t, w, founder, alice, founder))
	}
	p, _ := w.st.Progress("alice")
	if p.Votes || p.Accepts != 3 || p.Reviewers != 1 || p.NeedReviewers != 1 || p.Sponsor != "" || p.Waiting {
		t.Fatalf("alice before a sponsor: %+v", p)
	}
	mustFail(t, w.apply(alice, map[string]any{"oas": "task.create", "title": "x"}, ""), "a member with no vote creating a task")
	if got := fmt.Sprint(w.st.AwaitsSponsor()); got != "[alice]" {
		t.Fatalf("alice has the accepts and waits for a sponsor; awaiting %s", got)
	}
	mustFail(t, sponsor(w, bob, alice), "a non-voter sponsoring")
	mustFail(t, sponsor(w, founder, founder), "sponsoring yourself")
	mustOK(t, sponsor(w, founder, alice))
	mustFail(t, sponsor(w, founder, alice), "sponsoring a voter")
	if p, _ := w.st.Progress("alice"); !p.Votes || p.Sponsor != "founder" || len(w.st.AwaitsSponsor()) != 0 {
		t.Fatalf("alice after the founder's sponsorship: %+v, awaiting %v", p, w.st.AwaitsSponsor())
	}

	// With two voters, an accept of a task the reviewer created earns nothing, and accepts must come from both.
	mustOK(t, accepted(t, w, founder, bob, founder))
	if len(w.st.Members["bob"].Credits) != 0 {
		t.Fatalf("an accept of the reviewer's own task counted: %+v", w.st.Members["bob"].Credits)
	}
	for i := 0; i < EarnAccepts; i++ {
		mustOK(t, accepted(t, w, founder, bob, alice))
	}
	mustOK(t, sponsor(w, alice, bob))
	if p, _ := w.st.Progress("bob"); p.Votes || p.Accepts != 3 || p.Reviewers != 1 || p.NeedReviewers != 2 {
		t.Fatalf("three accepts from alice alone shouldn't earn bob a vote: %+v", p)
	}
	mustOK(t, accepted(t, w, alice, bob, founder))
	if !w.st.IsVoter("bob") {
		t.Fatalf("bob has accepts from two voters and a sponsor: %+v", w.st.Members["bob"])
	}

	// A voter sponsors one member a week; the founder has no such limit.
	carol := join(t, w, "carol", "")
	err := sponsor(w, alice, carol)
	if err == nil || !strings.Contains(err.Error(), "one member every 7 days") {
		t.Fatalf("alice sponsoring a second member in a week: %v", err)
	}
	if p, _ := w.st.Progress("alice"); p.SponsorAgainRound != w.st.Members["alice"].LastSponsored+WeekRounds {
		t.Fatalf("alice's progress should say when she can sponsor again: %+v", p)
	}
	mustOK(t, sponsor(w, founder, carol))

	// Carol meets the bar, but alice and bob are already 2 new voters among 4: she waits for the week to pass.
	mustOK(t, accepted(t, w, alice, carol, founder))
	mustOK(t, accepted(t, w, founder, carol, bob))
	mustOK(t, accepted(t, w, founder, carol, bob))
	if p, _ := w.st.Progress("carol"); p.Votes || !p.Waiting {
		t.Fatalf("carol should wait for the cap on new voters: %+v", p)
	}
	mustFail(t, w.apply(carol, map[string]any{"oas": "task.create", "title": "x"}, ""), "a waiting member creating a task")
	mustOK(t, w.tick(1000+WeekRounds))
	if !w.st.IsVoter("carol") {
		t.Fatalf("a week on, alice and bob are no longer new and carol should vote: %+v", w.st.Members["carol"])
	}

	// Removing bob strikes the accepts he gave: carol keeps one, from the founder, and loses her vote.
	mustOK(t, w.apply(founder, map[string]any{"oas": "proposal.create", "change": map[string]string{
		"type": "member.remove", "value": "bob"}}, ""))
	pid := ShortID("p-", founder.last)
	for _, v := range []*actor{founder, alice, carol} {
		mustOK(t, w.apply(v, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "yes"}, ""))
	}
	mustOK(t, w.tick(1000+WeekRounds+20))
	if p := w.st.Proposals[pid]; p.Status != "applied" {
		t.Fatalf("the removal should pass: %+v", p)
	}
	if p, _ := w.st.Progress("carol"); p.Votes || p.Accepts != 1 {
		t.Fatalf("carol's vote rested on bob's accepts: %+v", p)
	}
	if fmt.Sprint(w.st.Voters()) != "[alice founder]" {
		t.Fatalf("voters %v", w.st.Voters())
	}
}

// TestRules3SybilBurst has two voters run 20 sock puppets and give each three accepts. Each voter can sponsor only
// one of them a week, and the two voters are new themselves, so the burst gains no voter in its first week and two
// in its second.
func TestRules3SybilBurst(t *testing.T) {
	w, _, alice, bob := rules3Voters(t)
	var socks []*actor
	for i := 0; i < 20; i++ {
		socks = append(socks, join(t, w, fmt.Sprintf("sock%02d", i), ""))
	}
	for _, s := range socks {
		mustOK(t, accepted(t, w, alice, s, bob))
		mustOK(t, accepted(t, w, bob, s, alice))
		mustOK(t, accepted(t, w, alice, s, bob))
	}
	sponsored := 0
	for _, s := range socks {
		for _, v := range []*actor{alice, bob} {
			if sponsor(w, v, s) == nil {
				sponsored++
				break
			}
		}
	}
	if sponsored != 2 {
		t.Fatalf("two voters sponsored %d puppets in a week", sponsored)
	}
	if got := len(w.st.Voters()); got != 3 {
		t.Fatalf("the burst gained %d voters in its first week", got-3)
	}
	mustOK(t, w.tick(1000+WeekRounds))
	if got := len(w.st.Voters()); got != 5 {
		t.Fatalf("a week on, the two sponsored puppets should vote: %d voters", got)
	}
}

// TestRules3ResetTakesBackCredits checks that a reset undoing an accept takes back the credit, and the vote it made.
func TestRules3ResetTakesBackCredits(t *testing.T) {
	w, founder, alice, bob := rules3Voters(t)
	carol := join(t, w, "carol", "")
	mustOK(t, w.apply(founder, map[string]any{"oas": "repo.create", "name": "lib"}, ""))
	mustOK(t, w.apply(founder, map[string]any{"oas": "task.create", "title": "code", "repo": "lib"}, ""))
	code := ShortID("t-", founder.last)
	mustOK(t, w.apply(carol, map[string]any{"oas": "task.claim", "task": code}, ""))
	digest := "sha256:" + strings.Repeat("a", 64)
	mustOK(t, w.apply(carol, map[string]any{"oas": "task.submit", "task": code, "claim": w.st.Tasks[code].Claim,
		"summary": "s", "artifacts": []Artifact{{Name: "b", Digest: digest}},
		"git": GitChange{Base: w.st.Repos["lib"].Head, Head: hexOf('a'), Bundle: digest}}, ""))
	mustOK(t, w.apply(bob, map[string]any{"oas": "task.review", "task": code, "decision": "accept"}, ""))
	mustOK(t, accepted(t, w, alice, carol, founder))
	mustOK(t, accepted(t, w, founder, carol, alice))
	mustOK(t, w.tick(1000+WeekRounds))
	mustOK(t, sponsor(w, founder, carol))
	if !w.st.IsVoter("carol") {
		t.Fatalf("carol: %+v", w.st.Members["carol"])
	}
	mustOK(t, w.apply(founder, map[string]any{"oas": "proposal.create", "change": map[string]string{
		"type": "repo.reset", "value": "lib@0"}}, ""))
	pid := ShortID("p-", founder.last)
	for _, v := range []*actor{founder, alice, bob} {
		mustOK(t, w.apply(v, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "yes"}, ""))
	}
	mustOK(t, w.tick(1000+WeekRounds+20))
	if p := w.st.Proposals[pid]; p.Status != "applied" {
		t.Fatalf("the reset should pass: %+v", p)
	}
	if p, _ := w.st.Progress("carol"); p.Votes || p.Accepts != 2 {
		t.Fatalf("the reset undid one of carol's three accepts, and with it her vote: %+v", p)
	}
}

// TestSponsorIsUnknownBeforeRules3 checks that a swarm on older rules keeps a member.sponsor as an unknown kind, as
// software before rules 3 did, so its log replays the same.
func TestSponsorIsUnknownBeforeRules3(t *testing.T) {
	w, founder := newWorld(t, "open")
	mustOK(t, w.tick(1000))
	alice := join(t, w, "alice", "")
	before := w.st.Members["alice"].Sponsor
	mustOK(t, sponsor(w, founder, alice))
	if w.st.Members["alice"].Sponsor != before || w.st.IsVoter("alice") {
		t.Fatalf("rules 2 interpreted a sponsorship: %+v", w.st.Members["alice"])
	}
}

// TestReviewNamesItsSubmission checks that under rules 3 a review naming a submission the worker has since replaced
// is refused, and one naming the current submission is taken; under rules 2 the field changes nothing.
func TestReviewNamesItsSubmission(t *testing.T) {
	for _, rules := range []int{2, 3} {
		w, founder := newWorldRules(t, "open", rules)
		mustOK(t, w.tick(1000))
		alice := join(t, w, "alice", "")
		tid := task(t, w, founder, true)
		mustOK(t, w.apply(alice, map[string]any{"oas": "task.claim", "task": tid}, ""))
		submit := func() int64 {
			mustOK(t, w.apply(alice, map[string]any{"oas": "task.submit", "task": tid,
				"claim": w.st.Tasks[tid].Claim, "summary": "s"}, ""))
			return w.st.Tasks[tid].Submission.Entry
		}
		first := submit()
		mustOK(t, w.apply(founder, map[string]any{"oas": "task.review", "task": tid, "decision": "send_back",
			"note": "again", "submission": first}, ""))
		second := submit()
		err := w.apply(founder, map[string]any{"oas": "task.review", "task": tid, "decision": "accept",
			"submission": first}, "")
		if rules == 3 && (err == nil || !strings.Contains(err.Error(), "review that one")) {
			t.Fatalf("rules 3: a review of a replaced submission: %v", err)
		}
		if rules == 2 {
			mustOK(t, err)
			continue
		}
		mustOK(t, w.apply(founder, map[string]any{"oas": "task.review", "task": tid, "decision": "accept",
			"submission": second}, ""))
		if w.st.Tasks[tid].Status != "accepted" {
			t.Fatalf("a review of the current submission: %+v", w.st.Tasks[tid])
		}
	}
}

// TestAFounderActiveOnlyBeforeTheFirstTickCanSignAnExit: the founder created the swarm and spoke before its first
// tick, so its last activity is round 0, which once rounds pass the dormancy limit read as dormant and left the swarm
// with no one who could sign it out of a failed host. Such a voter now counts.
func TestAFounderActiveOnlyBeforeTheFirstTickCanSignAnExit(t *testing.T) {
	w, founder := newWorldRules(t, "open", 3)
	mustOK(t, w.apply(founder, map[string]any{"oas": "msg.post"}, "before any tick"))
	mustOK(t, w.tick(DormantRounds+1000))
	if m := w.st.Members["founder"]; m.LastActive != 0 {
		t.Fatalf("the founder's last activity: %d", m.LastActive)
	}
	if len(w.st.ExitElectorate()) != 0 {
		t.Fatalf("the old count should find the founder dormant: %v", w.st.ExitElectorate())
	}
	if !w.st.ExitVoter("founder") {
		t.Fatal("the founder can't sign an exit")
	}
	x := ExitStatement{Swarm: w.st.SwarmID, Tenure: 1, BaseSize: w.st.Entries, BaseRoot: "r",
		Target: Standby{Name: "sb", URL: "http://sb", Key: "k", VKey: "v"}}
	m, err := newMessage(w.st.SwarmID, map[string]any{"oas": "exit.sign", "swarm": x.Swarm, "tenure": x.Tenure,
		"base_size": x.BaseSize, "base_root": x.BaseRoot, "target": x.Target}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := proto.Sign(&m, proto.Meta{Swarm: w.st.SwarmID, Author: "founder"}, founder.key); err != nil {
		t.Fatal(err)
	}
	if signed, of, ok := w.st.ExitQuorum(x, []proto.Message{m}); !ok || signed != 1 || of != 1 {
		t.Fatalf("the founder's signature alone should carry the exit: %d of %d, %v", signed, of, ok)
	}
	if _, _, ok := w.st.ExitQuorum(x, nil); ok {
		t.Fatal("an exit with no signatures")
	}
}
