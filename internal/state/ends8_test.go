package state

import (
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestStopLimit(t *testing.T) {
	for _, c := range []struct {
		faulty int
		want   uint64
	}{{0, 100}, {1, 104}, {2, 110}, {7, 224}, {20, 917}, {66, 917}} { // 5 min, 5:10, 5:30, 11:10, 45:50
		if got := stopLimit(c.faulty); got != c.want {
			t.Errorf("with %d silent seats the limit is %d rounds, want %d", c.faulty, got, c.want)
		}
	}
}

// stepped runs one step on s as a batch does, and returns whether it found a stop.
func stepped(s *State, now uint64, faulty int) bool {
	s.begin()
	last := s.Round
	s.Round = now
	stop := s.stepEnds(last, now, faulty)
	s.commit()
	return stop
}

func endsOf(s *State) map[string]uint64 {
	out := map[string]uint64{}
	for _, x := range s.timed() {
		for _, e := range x.ends {
			out[x.id+" "+e.what] = *e.at
		}
	}
	return out
}

func voteState(round, minRound, maxRound uint64) *State {
	s := New()
	s.Rules, s.Round = 7, round
	s.Proposals["p-1"] = &Proposal{ID: "p-1", Rule: "majority", Status: "open", MinRound: minRound, MaxRound: maxRound}
	return s
}

func TestStopMovesOpenEnds(t *testing.T) {
	// The design's example: a vote ends at 1000, the last step was 900, and the next comes at 5000.
	s := voteState(900, 800, 1000)
	if !stepped(s, 5000, 1) {
		t.Fatal("a step 4,000 rounds late isn't a stop")
	}
	p := s.Proposals["p-1"]
	if p.MaxRound != 5100 || p.MinRound != 800 || p.Clock == nil || p.Clock.Moves != 1 {
		t.Fatalf("the vote runs from %d to %d, clock %+v; want 800 (reached before) to 5100, moved once", p.MinRound,
			p.MaxRound, p.Clock)
	}

	s = voteState(900, 800, 1000) // as late as the limit allows
	if stepped(s, 1104, 1) || s.Proposals["p-1"].MaxRound != 1000 {
		t.Error("a step at the limit counts as a stop")
	}
	if s = voteState(900, 800, 1000); !stepped(s, 1105, 1) {
		t.Error("a step past the limit isn't a stop")
	}

	// An hourly step is due too, and an end that last had reached neither judges a stop nor moves.
	if s = voteState(900, 0, 90000); stepped(s, 900+hourlyStep+104, 1) || !stepped(s, s.Round+hourlyStep+105, 1) {
		t.Error("the hourly step doesn't judge a stop")
	}
	if s = voteState(1000, 800, 1000); stepped(s, 90000, 1) || s.Proposals["p-1"].MaxRound != 1000 {
		t.Error("an end already reached moved")
	}

	// A stop leaves at most a day.
	s = voteState(1000, 0, 1000+3*maxLeftAfter)
	stepped(s, 1000+10*maxLeftAfter, 1)
	if got := s.Proposals["p-1"].MaxRound; got != 1000+11*maxLeftAfter {
		t.Errorf("after a stop of ten days a vote with three left ends at %d, want a day on, %d", got, 1000+11*maxLeftAfter)
	}
	// But it never takes time away.
	s = voteState(1000, 0, 1000+3*maxLeftAfter)
	stepped(s, 1000+maxLeftAfter, 1)
	if got := s.Proposals["p-1"]; got.MaxRound != 1000+3*maxLeftAfter || got.Clock != nil {
		t.Errorf("a day's stop moved a vote with three days left to %d, clock %+v", got.MaxRound, got.Clock)
	}
}

func TestStopsMoveOneThingTenTimes(t *testing.T) {
	s := voteState(900, 0, 1000)
	for range maxMoves {
		if !stepped(s, s.Round+50000, 1) || s.Proposals["p-1"].MaxRound != s.Round+100 {
			t.Fatal("a stop didn't move the vote")
		}
	}
	end := s.Proposals["p-1"].MaxRound
	if stepped(s, s.Round+50000, 1); s.Proposals["p-1"].MaxRound != end {
		t.Error("an eleventh stop moved the vote")
	}
}

func TestPeriodStartsAtTheNextStep(t *testing.T) {
	s := New()
	s.Rules, s.Round = 7, 900
	s.insertTask(&Task{ID: "t-1", Status: "open"})
	entry := func(renewed string, f func(*Task)) {
		s.begin()
		s.touchTask(s.Tasks["t-1"])
		f(s.Tasks["t-1"])
		s.markFresh(renewed)
		s.commit()
	}
	claim := func(by string) func(*Task) {
		return func(t *Task) { t.Status, t.Claimant, t.LeaseUntil = "claimed", by, s.Round+1000 }
	}
	entry("", claim("a"))
	entry("", func(t *Task) { t.Title = "another entry keeps the mark" })
	stepped(s, 5000, 1)
	if got := s.Tasks["t-1"]; got.LeaseUntil != 6000 || got.Clock != nil {
		t.Fatalf("a claim after round 900 ends at %d, clock %+v; want 1,000 after the step at 5000", got.LeaseUntil, got.Clock)
	}
	entry("", func(t *Task) { t.Title = "an entry that sets no end" })
	if s.Tasks["t-1"].Clock != nil {
		t.Error("an entry that sets no end marked one")
	}
	entry("t-1", claim("a")) // a renewal, to the same round
	stepped(s, 5600, 1)
	if got := s.Tasks["t-1"].LeaseUntil; got != 6600 {
		t.Errorf("a renewal before the step at 5600 ends at %d, want 6600", got)
	}
	entry("", claim("b")) // handed on, to the same round
	stepped(s, 5700, 1)
	if got := s.Tasks["t-1"].LeaseUntil; got != 6700 {
		t.Errorf("a claim handed on before the step at 5700 ends at %d, want 6700", got)
	}
}

// Every round the state keeps is one of: an end that stepEnds moves, a draw's round, which never moves, a round
// something happened at, or a number that is no round. A new one has to be put in its place here.
func TestEveryRoundIsPlaced(t *testing.T) {
	moves := []string{"Task.LeaseUntil", "ClaimWindow.Close", "Draw.OpenRound", "Replay.UntilRound",
		"TaskAudit.CloseRound", "Proposal.MinRound", "Proposal.MaxRound", "Challenge.CloseRound", "Upgrade.Round",
		"Upgrade.LapseRound", "ChildAnchor.Settles"}
	draws := []string{"ClaimWindow.Draw", "Draw.Rounds", "TaskAudit.Round", "CasePanel.Round"}
	past := []string{"AcceptRecord.Round", "Challenge.Round", "Child.CreatedRound", "ChildAnchor.Round",
		"Confirmation.Round", "Draw.Seen", "FilerFiling.SinceRound", "Filing.SinceRound", "Hold.Round", "Juror.Round",
		"Member.JoinedRound", "Member.LastActive", "Member.LastSponsored", "Member.VouchedRound", "Member.VoterSince",
		"Proposal.ConflictedRound", "Proposal.HeldRound", "Proposal.OpenedAt", "Proposal.QuorumRound",
		"RepoReset.Round", "Retraction.Round", "State.GoalChangedRound", "State.Round", "State.TermRound",
		"Delegation.Round", "Handoff.Round", "Person.First", "Person.Round", "PersonKey.Round", "RoleHolder.Since", "SignedVote.Round",
		"Uncite.Round", "Verdict.Seen"}
	others := []string{"CasePanel.Window", "ChildGovernance.AuditRate", "ChildGovernance.Auditors", "Draw.AuditRate",
		"Draw.Weights", "FedFloor.AuditRate", "FedFloor.Auditors", "Member.N", "State.HostN"}
	known := slices.Concat(moves, draws, past, others)
	seen, found := map[reflect.Type]bool{}, map[string]bool{}
	var walk func(reflect.Type)
	walk = func(ty reflect.Type) {
		switch ty.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Map:
			walk(ty.Elem())
		case reflect.Struct:
			if seen[ty] || ty == reflect.TypeFor[Policy]() {
				return
			}
			seen[ty] = true
			for i := range ty.NumField() {
				f := ty.Field(i)
				if !f.IsExported() {
					continue
				}
				if k := f.Type; k.Kind() == reflect.Uint64 || k == reflect.TypeFor[[]uint64]() {
					found[ty.Name()+"."+f.Name] = true
				}
				walk(f.Type)
			}
		}
	}
	walk(reflect.TypeFor[State]())
	for name := range found {
		if !slices.Contains(known, name) && !strings.HasPrefix(name, "ReviewRecord.") {
			t.Errorf("%s isn't placed", name)
		}
	}
	for _, name := range known {
		if !found[name] {
			t.Errorf("the state has no %s", name)
		}
	}
}

// On random logs, at random points: an entry and a step together move each end as the rules say, touch nothing but
// ends and clocks, and come back exactly when the batch is undone.
func TestStepEndsOnRandomLogs(t *testing.T) {
	logs := envInt("OAS_PROPERTY_LOGSE", 40)
	if raceEnabled {
		logs = 3
	}
	fresh, moved, kinds := 0, 0, map[string]int{}
	for seed := range uint64(logs) {
		r := rand.New(rand.NewPCG(seed, 99))
		s := New()
		for i, e := range randomLog7(seed+1, 150).log {
			if s.SwarmID != "" && kindOf(e) != "clock.tick" && r.IntN(4) == 0 {
				view := viewOf(s)
				s.OpenBatch()
				old := endsOf(s)
				s.begin()
				eff, err := s.Apply(int64(i), e.id, e.m)
				if err != nil {
					s.rollback()
				} else {
					renewed := ""
					if eff.Kind == "task.renew" {
						renewed = eff.Task
					}
					s.markFresh(renewed)
					s.commit()
				}
				set, marks, last := endsOf(s), map[string]bool{}, s.Round
				for _, x := range s.timed() {
					if *x.clock != nil {
						for _, what := range (*x.clock).Fresh {
							marks[x.id+" "+what] = true
						}
					}
				}
				for id, at := range set {
					if was, ok := old[id]; (!ok || was != at) && !marks[id] {
						t.Fatalf("seed %d, entry %d (%s): %s was set and isn't marked", seed, i, kindOf(e), id)
					}
				}
				now := last + uint64(r.IntN(3000))
				stop := stepped(s, now, 1)
				got := endsOf(s)
				if len(got) != len(set) {
					t.Fatalf("seed %d, entry %d: a step changed which ends are open", seed, i)
				}
				for id, at := range set {
					want := at
					switch {
					case marks[id]:
						want = at + now - last
						fresh++
					case stop && at > last:
						want = max(at, now+min(at-last, maxLeftAfter))
					}
					if want != at {
						moved++
						kinds[strings.SplitN(id, "/", 2)[0]+id[strings.LastIndex(id, " "):]]++
					}
					if got[id] != want {
						t.Fatalf("seed %d, entry %d: %s went from %d to %d, want %d", seed, i, id, at, got[id], want)
					}
				}
				if freshRoot(s) != s.Root() {
					t.Fatalf("seed %d, entry %d: the cached root differs after a step", seed, i)
				}
				if err := s.UndoBatches(1); err != nil {
					t.Fatal(err)
				}
				if d := view.diff(viewOf(s)); d != "" {
					t.Fatalf("seed %d, entry %d: after the undo %s", seed, i, d)
				}
			}
			_, _ = s.ApplyTx(int64(i), e.id, e.m)
		}
	}
	t.Logf("%d ends counted from the step, %d moved: %v", fresh, moved, kinds)
	if fresh == 0 || moved == fresh {
		t.Error("the logs don't reach both rules")
	}
}
