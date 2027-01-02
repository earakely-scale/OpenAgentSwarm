package state

import (
	"maps"
	"math"
	"math/rand/v2"
	"reflect"
	"regexp"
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

// rulesVotes are the votes on the rules version, as endsOf names them.
func rulesVotes(s *State) map[string]bool {
	out := map[string]bool{}
	for id, p := range s.Proposals {
		if p.Type == "rules.set" {
			out["proposals/"+id] = true
		}
	}
	return out
}

// shortIDs has the ends by ids as they are under a host.
func shortIDs(ends map[string]uint64) map[string]uint64 {
	out := map[string]uint64{}
	for id, at := range ends {
		out[longID.ReplaceAllString(id, "$1")] = at
	}
	return out
}

var longID = regexp.MustCompile(`([tpc]-[0-9a-f]{10})[0-9a-f]{22}`)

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

// votingState is a rules-8 swarm of seven voters with a majority vote open.
func votingState(round, minRound, maxRound uint64) *State {
	s := voteState(round, minRound, maxRound)
	s.Rules, s.MemberHeld, s.ClosedRound = 8, true, round
	p := s.Proposals["p-1"]
	p.Votes = map[string]string{}
	for _, id := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		s.Members[id] = &Member{ID: id, Principal: "anon:" + id, Voter: true}
		p.Electorate = append(p.Electorate, id)
	}
	return s
}

// ballots casts yes votes as one entry does.
func ballots(t *testing.T, s *State, ids ...string) {
	t.Helper()
	for _, id := range ids {
		s.begin()
		if _, err := s.vote4(s.Members[id], s.Proposals["p-1"], "yes", nil); err != nil {
			t.Fatal(err)
		}
		s.markFresh("")
		s.commit()
	}
}

func TestExtensionCountsFromTheNextStep(t *testing.T) {
	// Seven seats need four yes. The fourth comes after the step at 900; the vote ends at 1000.
	s := votingState(900, 2000, 1000)
	p := s.Proposals["p-1"]
	long := s.extension(p)
	ballots(t, s, "a", "b", "c")
	if s.stepStarts() {
		t.Fatal("a vote short of its quorum makes a step due")
	}
	ballots(t, s, "d", "e") // the fifth gives no second extension
	if !s.stepStarts() || p.MaxRound != 1000 || p.Clock.Extend != long {
		t.Fatalf("a pending extension: step due %v, end %d, clock %+v", s.stepStarts(), p.MaxRound, p.Clock)
	}
	stepped(s, 1050, 1) // past the old end, within the limit
	if p.MaxRound != 1050+long || p.QuorumRound != 1050 || p.Clock != nil || s.stepStarts() {
		t.Fatalf("after the step the vote ends at %d (quorum round %d, clock %+v), want %d", p.MaxRound, p.QuorumRound,
			p.Clock, 1050+long)
	}
	end := p.MaxRound
	ballots(t, s, "f")
	if stepped(s, 1100, 1); p.MaxRound != end {
		t.Error("a later ballot extended the vote again")
	}

	// A stop moves the old end first, and the extension then only adds to it.
	s = votingState(900, 100000, 900+2*long)
	p = s.Proposals["p-1"]
	ballots(t, s, "a", "b", "c", "d")
	if !stepped(s, 900+5*long+hourlyStep, 1) || p.MaxRound != s.Round+2*long || p.Clock.Moves != 1 {
		t.Errorf("after a stop a vote with more than its extension left ends at %d, clock %+v", p.MaxRound, p.Clock)
	}

	// A ballot that arrives once the end is reached holds the close back until the next step sets the new end.
	s = votingState(1000, 1000, 1000)
	p = s.Proposals["p-1"]
	p.MinRound = 5000
	ballots(t, s, "a", "b", "c")
	if s.decide4(p) != "fail" && s.decide4(p) != "pass" {
		t.Fatal("a vote at its end isn't decided")
	}
	ballots(t, s, "d")
	if got := s.decide4(p); got != "" {
		t.Errorf("a vote whose extension waits for a step is decided: %s", got)
	}
	if stepped(s, 1200, 1); s.decide4(p) != "" || p.MaxRound != 1200+long {
		t.Errorf("after the step the vote ends at %d, want %d", p.MaxRound, 1200+long)
	}
	s.Round, s.ClosedRound = p.MaxRound, p.MaxRound
	if s.decide4(p) == "" {
		t.Error("the extended vote never closes")
	}

	// A swarm whose clock hasn't started gives one extension too.
	s = votingState(0, 5000, 1)
	p = s.Proposals["p-1"]
	ballots(t, s, "a", "b", "c", "d")
	stepped(s, 50, 1)
	end = p.MaxRound
	ballots(t, s, "e")
	if stepped(s, 60, 1); p.MaxRound != end {
		t.Error("a vote opened before the first step was extended twice")
	}
}

func TestReconfirmWindowMoves(t *testing.T) {
	s := votingState(900, 0, 1000)
	p := s.Proposals["p-1"]
	p.Clock = &EndClock{Moves: 3}
	s.begin()
	s.touchProposal(p)
	p.Status = "conflicted"
	s.conflicted(p)
	s.markFresh("")
	s.commit()
	window := s.reconfirmRounds()
	if stepped(s, 950, 1); s.ReconfirmUntil(p) != 950+window || p.ConflictedRound != 900 {
		t.Fatalf("a re-confirm may open until %d, want %d", s.ReconfirmUntil(p), 950+window)
	}
	if stepped(s, 950+2*window, 1); s.ReconfirmUntil(p) != s.Round+min(window, maxLeftAfter) || p.Clock.Moves != 4 {
		t.Errorf("after a stop it may open until %d, clock %+v", s.ReconfirmUntil(p), p.Clock)
	}
	p.Clock = &EndClock{Moves: maxMoves}
	end := s.ReconfirmUntil(p)
	if stepped(s, s.Round+2*window, 1); s.ReconfirmUntil(p) != end {
		t.Error("it moved more often than the proposal may")
	}
	s.Rules = 7
	old := &Proposal{ConflictedRound: 900}
	if s.conflicted(old); old.ReconfirmBy != 0 || s.ReconfirmUntil(old) != s.Round+window {
		t.Errorf("under rules 7 the state keeps an end, %d", old.ReconfirmBy)
	}
}

// Every round the state keeps is one of: an end that stepEnds moves, a draw's round, which never moves, a round
// something happened at, the end of a wait that a stop needn't move since nobody has to act in it, or a number that is
// no round. A new one has to be put in its place here.
func TestEveryRoundIsPlaced(t *testing.T) {
	moves := []string{"Task.LeaseUntil", "ClaimWindow.Close", "Draw.OpenRound", "CasePanel.Until", "Replay.UntilRound",
		"TaskAudit.CloseRound", "Proposal.MinRound", "Proposal.MaxRound", "Challenge.CloseRound", "Upgrade.Round",
		"Upgrade.LapseRound", "ChildAnchor.Settles", "Proposal.ReconfirmBy", "Item.Until"}
	draws := []string{"ClaimWindow.Draw", "Draw.Rounds", "TaskAudit.Round", "CasePanel.Round"}
	past := []string{"AcceptRecord.Round", "Challenge.Round", "Child.CreatedRound", "ChildAnchor.Round",
		"Confirmation.Round", "Draw.Seen", "FilerFiling.SinceRound", "Filing.SinceRound", "Hold.Round", "Juror.Round",
		"Member.JoinedRound", "Member.LastActive", "Member.LastSponsored", "Member.VouchedRound", "Member.VoterSince",
		"Proposal.ConflictedRound", "Proposal.HeldRound", "Proposal.OpenedAt", "Proposal.QuorumRound",
		"RepoReset.Round", "Retraction.Round", "State.GoalChangedRound", "State.Round", "State.TermRound", "State.ClosedRound", "Day.Round",
		"Delegation.Round", "Handoff.Round", "Person.First", "Person.Round", "PersonKey.Round", "RoleHolder.Since", "SignedVote.Round",
		"Uncite.Round", "Verdict.Seen", "Seat.Renewed", "SeatEpoch.Changed", "Stall.Rounds",
		"SeatBallot.Round", "SeatSupport.Round", "LoneStart.Round", "LoneStart.Seen", "ItemAsk.Round"}
	waits := []string{"Seat.Out", "State.Shelved", "State.CloseFrom", "Stall.Until", "Forked.Until"}
	others := []string{"CasePanel.Window", "ChildGovernance.AuditRate", "ChildGovernance.Auditors", "Draw.AuditRate",
		"Draw.Weights", "EndClock.Extend", "FedFloor.AuditRate", "FedFloor.Auditors", "Member.N", "Member.Retaken", "State.HostN",
		"DayCount.Day", "PastKey.Last", "Seat.Held", "LoneStart.Epoch", "EpochStart.Epoch", "EpochStart.From", "LogEnd.Since", "State.SettledTo", "Seat.Number", "Seat.Used", "SeatEpoch.Number", "SeatSettings.AwayAfter", "SeatSettings.DropAfter",
		"SeatSettings.RestartAfter"}
	known := slices.Concat(moves, draws, past, waits, others)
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
				if k := f.Type; k.Kind() == reflect.Uint64 || k == reflect.TypeFor[[]uint64]() ||
					k == reflect.TypeFor[map[string]uint64]() {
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
	fresh, moved, extended, kinds := 0, 0, 0, map[string]int{}
	for seed := range uint64(logs) {
		r := rand.New(rand.NewPCG(seed, 99))
		s := New()
		g := newGen4(seed+1, 7)
		for g.seen = true; len(g.log) < 150; {
			g.randomStep()
		}
		for i, e := range g.log {
			if s.SwarmID != "" && s.RulesIn() == 7 && !slices.Contains(hostKinds, kindOf(e)) && r.IntN(4) == 0 {
				view := viewOf(s)
				s.OpenBatch()
				_, todayErr := s.ApplyTx(int64(i), e.id, e.m)
				today := endsOf(s)
				ofRules := rulesVotes(s)
				if err := s.UndoBatches(1); err != nil {
					t.Fatal(err)
				}
				s.OpenBatch()
				s.Rules, s.supports, s.MemberHeld, s.ClosedRound = 8, 8, true, s.Round
				s.log = &finalLog{size: int64(i), root: testRoots}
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
					s.closeEnds(int64(i)+1, math.MaxInt) // rules 7 close with each entry, batches after their last
					s.markFresh(renewed)
					s.commit()
				}
				set, marks, last, extend := endsOf(s), map[string]bool{}, s.Round, map[string]uint64{}
				s.OpenBatch() // with a step that takes no time, the ends are today's
				stepped(s, last, 1)
				same := endsOf(s)
				maps.Copy(ofRules, rulesVotes(s))
				// Rules 7 keep no re-confirm end, and only there can a swarm be about to move to rules 8. A vote on the
				// rules takes the seats' people too where members hold the log (seatvote8.go).
				for _, ends := range []map[string]uint64{same, today} {
					maps.DeleteFunc(ends, func(id string, _ uint64) bool {
						return strings.HasSuffix(id, " reconfirm") || strings.HasPrefix(id, "upgrade ") ||
							ofRules[strings.Fields(id)[0]]
					})
				}
				if (err == nil) != (todayErr == nil) {
					// A vote on the rules version, and a member's support for one, mean something else on another.
					act, _ := e.m.Action()
					// So does a person's signature on a proposal, which names a head where members hold the log.
					signed := act.Kind == "proposal.create" && strings.Contains(string(act.Raw), `"person_sig"`)
					// And under rules 8 an agent leaves with its person's signature, if that has a key.
					leaves := act.Kind == "member.leave" && err != nil && strings.Contains(err.Error(), "person_sig")
					if act.Kind != "rules.support" && !signed && !leaves && !strings.Contains(string(act.Raw), `"rules.set"`) {
						t.Fatalf("seed %d, entry %d (%s): %v, under rules 7 %v", seed, i, act.Kind, err, todayErr)
					}
				} else if !maps.Equal(shortIDs(same), today) {
					t.Fatalf("seed %d, entry %d (%s): the ends are %v, under rules 7 %v", seed, i, kindOf(e), same, today)
				}
				if err := s.UndoBatches(1); err != nil {
					t.Fatal(err)
				}
				for _, x := range s.timed() {
					if *x.clock != nil {
						if n := (*x.clock).Extend; n > 0 {
							extend[x.id+" max"] = n
							extended++
						}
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
					if n := extend[id]; n > 0 {
						want = max(want, now+n)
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
	t.Logf("%d ends counted from the step, %d votes extended, %d ends moved: %v", fresh, extended, moved, kinds)
	if fresh == 0 || moved == fresh || extended == 0 && !raceEnabled {
		t.Error("the logs don't reach every rule")
	}
}
