package state

import (
	"encoding/json"
	"fmt"
	"maps"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/order"
)

// signedRounds are the steps a batch that brings s to round now carries.
func signedRounds(s *State, now uint64) []SignedRound {
	var out []SignedRound
	for _, r := range s.StepRounds(now) {
		out = append(out, SignedRound{Round: r, Signature: testSig(r)})
	}
	return out
}

// drawsOf are the rounds set for each draw, by what it draws.
func drawsOf(s *State) map[string]uint64 {
	out := map[string]uint64{}
	for _, t := range s.Tasks {
		if t.Status == "submitted" && t.Draw != nil && !s.waits(t) {
			for i, r := range t.Draw.Rounds {
				out[fmt.Sprintf("review %s %d %d %d %d", t.ID, t.Submission.Entry, t.Draw.Stage, len(t.Draw.Withheld), i)] = r
			}
		}
		if t.Window != nil && t.Window.Draw != 0 {
			out[fmt.Sprintf("claim %s %d", t.ID, t.Window.Close)] = t.Window.Draw
		}
		if t.Audit.waits() && t.Audit.Round != 0 {
			out[fmt.Sprintf("audit %s %d", t.ID, t.Audit.Entry)] = t.Audit.Round
		}
	}
	for _, p := range s.Proposals {
		if r, ok := s.panelDue(p, 0); ok {
			out[fmt.Sprintf("panel %s %d", p.ID, len(p.Panel.Passed))] = r
		}
	}
	return out
}

// equip gives s, whose log a host still orders, cases that a drawn panel decides and auditors who check every accepted
// task, which random logs seldom vote in: three members of different principals with no work in flight, if s has them.
func equip(s *State) {
	s.Policy.Governance = &Governance{Preset: presetBase, Adjudicator: adjPanel, Panel: 5, Rule: ruleMajority,
		Window: Window{Min: 200, Max: 4000}, Auditors: Auditors{Permille: 1000, WindowRounds: 900}}
	pid := ""
	for _, p := range s.sortedProposals() {
		if p.Status == "applied" {
			pid = p.ID
		}
	}
	busy := map[string]bool{}
	for _, t := range s.Tasks {
		if t.Status == "claimed" || t.Status == "submitted" || t.Window != nil {
			for _, id := range []string{t.Claimant, t.Creator} {
				if m := s.Members[id]; m != nil {
					busy[m.Principal] = true
				}
			}
		}
	}
	role := &Role{Name: "checker", Permissions: []string{auditPermission}, Proposal: pid}
	for _, id := range sortedKeys(s.Members) {
		m := s.Members[id]
		if pid != "" && !m.Left && !m.Removed && !busy[m.Principal] && len(role.Holders) < 3 {
			busy[m.Principal] = true
			role.Holders = append(role.Holders, RoleHolder{Member: id, Since: s.Round, Proposal: pid})
		}
	}
	if len(role.Holders) > 0 {
		s.Roles = maps.Clone(s.Roles)
		if s.Roles == nil {
			s.Roles = map[string]*Role{}
		}
		s.Roles[role.Name] = role
	}
}

// randomDuty has a member file a case, a drawn panel's member vote on one, an auditor answer, or drawn reviewers accept.
func (g *gen) randomDuty() {
	switch g.r.IntN(4) {
	case 0:
		g.randomRemoval7(g.randomActor())
	case 1:
		for _, p := range g.st.sortedProposals() {
			for _, e := range p.Electorate {
				if p.Status == "open" && p.Panel != nil && p.Votes[e] == "" && g.chance(0.4) {
					_ = g.send(g.byID[e], map[string]any{"oas": "vote.cast", "proposal": p.ID,
						"choice": pick(g, []string{"yes", "no"})}, "")
				}
			}
		}
	case 2:
		for _, t := range g.st.SortedTasks() {
			if t.Audit.open() && g.chance(0.5) {
				act := auditAct(t.ID, "pass")
				if g.chance(0.4) {
					act = auditAct(t.ID, "fail", t.Submission.Entry)
				}
				_ = g.send(g.byID[t.Audit.Auditor], act, "")
			}
		}
	case 3:
		g.progress()
		for _, t := range g.st.SortedTasks() {
			if t.Status == "submitted" && t.Draw != nil {
				for _, a := range t.Draw.Drawn {
					_ = g.send(g.byID[a], map[string]any{"oas": "task.review", "task": t.ID, "decision": "accept"}, "")
				}
			}
		}
	}
}

// TestBatchesOnRandomLogs has random rules-7 swarms go on in batches from a random entry, with steps at random times,
// and checks what every batch must keep to. At the end steps alone, each when it is due, must bring everything to its end.
func TestBatchesOnRandomLogs(t *testing.T) {
	logs := envInt("OAS_PROPERTY_LOGSG", 40)
	if raceEnabled {
		logs = 3
	}
	var mu sync.Mutex
	did := map[string]int{}
	t.Run("logs", func(t *testing.T) {
		for seed := range uint64(logs) {
			t.Run(fmt.Sprint(seed), func(t *testing.T) {
				t.Parallel()
				mine := batchesOn(t, seed)
				mu.Lock()
				defer mu.Unlock()
				for k, n := range mine {
					did[k] += n
				}
			})
		}
	})
	t.Log(did)
	for _, what := range slices.Sorted(maps.Keys(map[string]bool{"review": true, "claim": true, "panel": true, "audit": true,
		"assigned": true, "refused": true, "aside": true, "effective": true, "parts": true, "partly": true})) {
		if !raceEnabled && did[what] == 0 {
			t.Errorf("no log had %s", what)
		}
	}
}

// passable says whether an entry of author's can be set aside by a batch of es, and for the first time in a day, so that
// the generator, which doesn't know that its entries may have to wait, can go on.
func passable(s *State, author string, es []LoggedEntry) bool {
	m := s.Members[author]
	return m != nil && !m.Left && !m.Removed && s.Stalls[m.Principal] == nil && !slices.ContainsFunc(es, func(e LoggedEntry) bool {
		meta, err := e.Message.SwarmMeta()
		return err != nil || meta.Author == author
	})
}

// batchesOn is TestBatchesOnRandomLogs for one log. It counts what happened.
func batchesOn(t *testing.T, seed uint64) map[string]int {
	did := map[string]int{}
	r := rand.New(rand.NewPCG(seed, 123))
	g := randomLog7(seed+1, 20+r.IntN(180))
	s := g.st
	if s.SwarmID == "" || s.RulesIn() != 7 || s.Moving != nil {
		return did
	}
	if seed%2 == 0 {
		equip(s)
	}
	s.Rules, s.supports = 8, 8
	n := 1 + r.IntN(40)
	s.holdByMembers(heldSeats(n))
	twin := New()
	for i, e := range g.log {
		_, _ = twin.ApplyTx(int64(i), e.id, e.m)
	}
	if seed%2 == 0 {
		equip(twin)
	}
	twin.Rules, twin.supports = 8, 8
	twin.holdByMembers(heldSeats(n))

	fail := func(format string, a ...any) {
		t.Helper()
		t.Fatalf("seed %d, entry %d, round %d: %s", seed, s.Entries, s.Round, fmt.Sprintf(format, a...))
	}
	apply := func(b Batch) BatchResult {
		t.Helper()
		before, draws, last, closed := viewOf(s), drawsOf(s), s.Round, s.ClosedRound
		waits := b.Unclosed || s.Round < s.CloseFrom || len(b.Aside) > 0 && s.IsVoter(b.Aside[0].Author)
		if len(b.Steps) > 1 { // a batch that leaves a signature out isn't valid, nor is one with another
			bad := b
			i := r.IntN(len(b.Steps) - 1)
			bad.Steps = slices.Delete(slices.Clone(b.Steps), i, i+1)
			if _, err := s.ApplyBatch(s.Entries, bad); err == nil {
				fail("a batch without the signature of round %d was applied", b.Steps[i].Round)
			}
			if d := before.diff(viewOf(s)); d != "" || s.OpenBatches() != 0 {
				fail("after a refused batch %s", d)
			}
		}
		if _, err := s.ApplyBatch(s.Entries, Batch{Roots: testRoots, Entries: b.Entries}); err != nil {
			fail("%v", err)
		}
		if s.CloseDue() {
			fail("fewer than %d ends weren't closed at once", maxEnds)
		}
		whole := viewOf(s)
		if err := s.UndoBatches(1); err != nil {
			fail("%v", err)
		}
		parts := 0
		for es := b.Entries; parts == 0 || s.CloseDue(); parts++ {
			if _, err := s.ApplyBatch(s.Entries, Batch{Roots: testRoots, Entries: es, Ends: 1}); err != nil {
				fail("%v", err)
			}
			es = nil
		}
		if d := whole.diff(viewOf(s)); d != "" {
			fail("closed in %d parts, %s", parts, d)
		}
		if err := s.UndoBatches(parts); err != nil {
			fail("%v", err)
		}
		if parts > 1 {
			did["parts"]++
		}
		res, err := s.ApplyBatch(s.Entries, b)
		if err != nil {
			fail("%v", err)
		}
		if len(res.Entries) != len(b.Entries) {
			fail("%d outcomes for %d entries", len(res.Entries), len(b.Entries))
		}
		after := viewOf(s)
		if s.Root() != after.root {
			fail("the cached root differs")
		}
		for what, round := range drawsOf(s) {
			if was, ok := draws[what]; ok && was != round {
				fail("the round of %s moved from %d to %d", what, was, round)
			} else if !ok && round < s.Round+minDrawDelay {
				fail("%s is set to round %d, too near", what, round)
			}
			did[strings.Fields(what)[0]]++
		}
		for _, round := range s.drawRounds() {
			if round <= s.Round {
				fail("a draw at round %d was passed", round)
			}
		}
		switch {
		case waits && s.ClosedRound != closed:
			fail("it closed what it must leave")
		case !waits && b.Ends != 0 && s.ClosedRound < last:
			if !s.CloseDue() || s.ClosedRound == closed {
				fail("it closed up to round %d of %d and says that it finished", s.ClosedRound, last)
			}
			did["partly"]++
		case waits && s.CloseDue() != (s.Round >= s.CloseFrom):
			fail("it leaves closing out, and says that it finished")
		case !waits && s.ClosedRound != last:
			fail("it closed up to round %d, not %d", s.ClosedRound, last)
		}
		if err := s.UndoBatches(1); err != nil {
			fail("%v", err)
		}
		if d := before.diff(viewOf(s)); d != "" {
			fail("after an undo %s", d)
		}
		again, err := s.ApplyBatch(s.Entries, b)
		if err != nil || !reflect.DeepEqual(again, res) {
			fail("applied again it does something else (%v)", err)
		}
		if _, err := twin.ApplyBatch(twin.Entries, b); err != nil {
			fail("a replay refuses it: %v", err)
		}
		if d := viewOf(twin).diff(viewOf(s)); d != "" {
			fail("in a replay %s", d)
		}
		for _, x := range []*State{s, twin} {
			if err := x.SettleBatches(1); err != nil {
				fail("%v", err)
			}
		}
		did["batches"]++
		for _, o := range res.Entries {
			if o.Refused != nil {
				did["refused"]++
			} else {
				did["effective"]++
			}
		}
		did["steps"] += len(b.Steps)
		did["assigned"] += len(res.Stepped.Assigned)
		return res
	}
	g.step = func(now uint64) {
		if err := s.UndoBatches(1); err != nil { // the entries so far, which the generator tried one by one
			fail("%v", err)
		}
		b := Batch{Roots: testRoots, Entries: g.batch, Unclosed: r.IntN(10) == 0}
		if !b.Unclosed && r.IntN(4) == 0 {
			b.Ends = 1 + r.IntN(2)
		}
		if id := fmt.Sprintf("sha256:%064x", s.Entries); r.IntN(8) == 0 && s.JoinStall == nil {
			b.Aside = []order.Place{{ID: id, Author: "nobody", N: 1}}
		} else if a := g.members[r.IntN(len(g.members))]; r.IntN(8) == 0 && passable(s, a.id, b.Entries) {
			a.n, a.last = a.n+1, id
			b.Aside = []order.Place{{ID: id, Author: a.id, N: a.n}}
			did["aside"]++
		}
		g.batch = nil
		if _, err := s.ApplyBatch(s.Entries, b); err != nil { // steps go by what the entries and the close leave
			fail("%v", err)
		}
		due, ok := s.StepDue()
		switch {
		case ok && r.IntN(2) == 0:
			now = max(due, s.Round+1)
		case r.IntN(3) == 0:
			now = s.Round + uint64(r.IntN([]int{20, 300, 4000, 40000}[r.IntN(4)]))
		}
		if now > s.Round {
			b.Steps = signedRounds(s, now)
		}
		if err := s.UndoBatches(1); err != nil {
			fail("%v", err)
		}
		apply(b)
		s.OpenBatch()
	}
	s.OpenBatch()
	for range 300 {
		if seed%2 == 0 && r.IntN(5) == 0 {
			g.randomDuty()
		} else {
			g.randomStep()
		}
		if len(g.batch) >= 1+r.IntN(12) {
			_ = g.tick(0)
		}
	}
	if err := s.UndoBatches(1); err != nil {
		fail("%v", err)
	}
	for n := 0; ; n++ {
		due, ok := s.StepDue()
		if !ok && !s.CloseDue() {
			break
		}
		if n > 3000 {
			fail("steps never bring it to rest: the next is due at %d", due)
		}
		b := Batch{}
		if ok && !s.CloseDue() {
			b.Steps = signedRounds(s, max(due, s.Round+1))
		}
		if _, err := s.ApplyBatch(s.Entries, b); err != nil {
			fail("%v", err)
		}
		if err := s.SettleBatches(1); err != nil {
			fail("%v", err)
		}
	}
	for _, p := range s.Proposals {
		if p.Rule != "" && (p.Status == "open" || p.Status == "provisional" || p.Status == "passed") {
			fail("at rest proposal %s (%s) is %s", p.ID, p.Type, p.Status)
		}
	}
	for _, x := range s.timed() {
		for _, e := range x.ends {
			if *e.at > s.ClosedRound {
				fail("at rest the %s of %s is open until %d", e.what, x.id, *e.at)
			}
		}
	}
	for _, k := range s.Tasks {
		if k.Status == "claimed" || k.Window != nil {
			fail("at rest task %s is %s", k.ID, k.Status)
		}
	}
	return did
}

// However long the log stood still, and whatever rounds the authors of what waits name, the draws that wait at one time fit
// in one step. Or no batch could carry their signatures, and the clock would stand still for good.
func TestTheDrawsThatWaitFitInAStep(t *testing.T) {
	h := newFounding(t).start(func(g *Genesis8) { g.Policy = &Policy8{Review: &ReviewPolicy{Delay: maxDrawDelay8}} })
	s := h.st
	s.Round = 1000
	for i := range uint64(6000) {
		id := fmt.Sprintf("t-%d", i)
		s.Tasks[id] = &Task{ID: id, Status: "submitted", Submission: &Submitted{}, Draw: &Draw{Candidates: []string{"alice"}, Seen: i * 100}}
	}
	for _, set := range s.setRounds(60) {
		set()
	}
	rounds := s.StepRounds(1_000_000)
	size := 0
	for _, r := range rounds {
		raw, err := json.Marshal(SignedRound{Round: r, Signature: strings.Repeat("a", 96)})
		mustOK(t, err)
		size += len(raw) + 1
	}
	if last := rounds[len(rounds)-3]; last != 1000+2*maxDrawDelay8 || len(s.drawRounds()) < 10 {
		t.Errorf("the last draw is at round %d, and there are %d", last, len(rounds))
	}
	// The most that can wait: every round from the clock's own to the last that a draw can have.
	if most := (size/len(rounds) + 8) * 2 * maxDrawDelay8; most > order.MaxStepBytes {
		t.Errorf("%d bytes of signatures don't fit", most)
	}
}

func TestDrawDelayOfAMemberHeldLog(t *testing.T) {
	s := newFounding(t).start(nil).st
	for delay, ok := range map[uint64]bool{maxDrawDelay8: true, maxDrawDelay8 + 1: false} {
		if _, err := s.parsePolicy(fmt.Sprintf(`{"review":{"delay_rounds":%d}}`, delay)); (err == nil) != ok {
			t.Errorf("policy.set to %d rounds: %v", delay, err)
		}
	}
	older := New()
	older.Rules = 7
	if _, err := older.parsePolicy(fmt.Sprintf(`{"review":{"delay_rounds":%d}}`, maxDrawDelay8+1)); err != nil {
		t.Errorf("a host's log: %v", err)
	}
}
