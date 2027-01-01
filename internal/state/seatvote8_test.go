package state

import (
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"

	"golang.org/x/mod/sumdb/note"

	"github.com/earakely-scale/OpenAgentSwarm/internal/person/persontest"
)

func testVKey(t *testing.T, name string) string {
	_, vkey, err := note.GenerateKey(nil, name)
	mustOK(t, err)
	return vkey
}

// run moves the clock on by rounds, with a step at least every hour, so that the swarm never counts as stopped.
func (w seated) run(rounds uint64) {
	w.t.Helper()
	for end := w.in(rounds); w.st.Round < end; {
		w.ok(min(end, w.in(hourlyStep)), SeatNotes{})
	}
}

func (w seated) proposing(a *actor, p, typ, value string) LoggedEntry {
	return w.say(a, map[string]any{"oas": "proposal.create", "change": map[string]string{"type": typ, "value": value},
		"person_sig": w.signs(w.person(p), p, typ, value)})
}

// signs is the person's signature on a proposal, at the head every entry names.
func (w seated) signs(key persontest.Signer, principal, typ, value string) map[string]any {
	return proposalSig(w.st, key, principal, typ, value, "", testSeen)
}

func proposalSig(s *State, key persontest.Signer, principal, typ, value, text, seen string) map[string]any {
	st := s.ProposalSigStatement(principal, typ, value, "", nil, s.Round)
	st.Text, st.Seen = text, seen
	sig := personSig(key, st)
	sig["seen"] = seen
	return sig
}

// notice opens a vote in place i's name and returns its proposal.
func (w seated) notice(i int, typ, value string) *Proposal {
	w.t.Helper()
	e := w.proposing(w.by[w.at[i]], w.at[i], typ, value)
	w.ok(w.in(5), SeatNotes{}, e)
	p := w.st.Proposals[w.st.NewID("p-", e.ID)]
	if p == nil {
		w.t.Fatal("no proposal opened")
	}
	return p
}

func (w seated) ballotBy(a *actor, key persontest.Signer, place string, p *Proposal, choice string) LoggedEntry {
	return w.say(a, map[string]any{"oas": "vote.cast", "proposal": p.ID, "choice": choice,
		"person_sig": personSig(key, w.st.VoteSigStatement(place, p, choice, w.st.Round))})
}

func (w seated) ballot(i int, p *Proposal, choice string) LoggedEntry {
	return w.ballotBy(w.by[w.at[i]], w.person(w.at[i]), w.at[i], p, choice)
}

func (w seated) yes(p *Proposal, is ...int) {
	w.t.Helper()
	var es []LoggedEntry
	for _, i := range is {
		es = append(es, w.ballot(i, p, "yes"))
	}
	w.ok(w.in(5), SeatNotes{}, es...)
}

// toClose brings the clock past p's close and has the next batch close it.
func (w seated) toClose(p *Proposal) {
	w.t.Helper()
	w.run(p.MaxRound - w.st.Round)
	if p.Status != "open" {
		w.t.Fatalf("decided before its close: %s, %s", p.Status, p.Result)
	}
	w.ok(w.in(1), SeatNotes{})
}

func (w seated) ended(p *Proposal, status string) {
	w.t.Helper()
	if p.Status != status {
		w.t.Fatalf("the vote ended %s (%s), not %s", p.Status, p.Result, status)
	}
}

// A seat vote is decided at its close, 72 hours after the step that follows the notice, and what it sets starts with an
// epoch.
func TestASeatVote(t *testing.T) {
	w := seat(t, 5, 4)
	w.ok(nextDay(w.st.Round)+10, SeatNotes{})
	from := w.in(5)
	p := w.notice(1, seatsSet, `{"away_after_rounds":300,"drop_after_rounds":600,"voting":"earned"}`)
	if p.MinRound != from+seatVoteRounds || p.MaxRound != p.MinRound {
		t.Fatalf("it closes between rounds %d and %d, not at %d", p.MinRound, p.MaxRound, from+seatVoteRounds)
	}
	w.yes(p, 0, 1, 2, 3)
	w.run(p.MaxRound - 1 - w.st.Round)
	w.ended(p, "open")
	w.toClose(p)
	w.ended(p, "applied")
	want := DefaultSeatSettings()
	if w.st.SeatSettings() != want || w.st.Policy.Voting != "all" || w.st.Planned == nil {
		t.Fatal("new settings in the middle of an epoch")
	}
	w.ok(w.in(5), SeatNotes{})
	if w.st.SeatSettings() != want {
		t.Fatal("new settings in the middle of an epoch")
	}
	if !w.ok(nextDay(w.st.Round)+1, SeatNotes{}).Ended {
		t.Fatal("the epoch didn't end")
	}
	want.AwayAfter, want.DropAfter = 300, 600
	if w.st.SeatSettings() != want || w.st.Policy.Voting != "earned" || w.st.Planned != nil {
		t.Fatalf("the new epoch has %+v, %s", w.st.SeatSettings(), w.st.Policy.Voting)
	}
}

// More than two-thirds of everyone with a seat since the notice, and more than two-thirds of those with one at it.
func TestWhatASeatVoteNeeds(t *testing.T) {
	const value = `{"seats_min":2}`
	for name, c := range map[string]struct {
		seats  int
		during func(w seated, p *Proposal)
		want   string
	}{
		"three of four":         {4, func(w seated, p *Proposal) { w.yes(p, 0, 1, 2) }, "applied"},
		"two of three":          {3, func(w seated, p *Proposal) { w.yes(p, 0, 1) }, "rejected"},
		"nobody":                {3, func(w seated, p *Proposal) {}, "rejected"},
		"an abstention is a no": {3, func(w seated, p *Proposal) { w.yes(p, 0, 1); w.ok(w.in(5), SeatNotes{}, w.ballot(2, p, "abstain")) }, "rejected"},
		"someone seated since who says nothing": {4, func(w seated, p *Proposal) {
			w.yes(p, 0, 1, 2)
			w.ok(w.in(5), SeatNotes{}, w.entry(seatMachine, w.at[4], 0, 1))
			w.ok(w.in(5), SeatNotes{Back: w.places(4)})
		}, "rejected"},
		"someone seated since who left again": {4, func(w seated, p *Proposal) {
			w.yes(p, 0, 1, 2)
			w.ok(w.in(5), SeatNotes{}, w.entry(seatMachine, w.at[4], 0, 1))
			w.ok(w.in(5), SeatNotes{Back: w.places(4)})
			w.ok(w.in(5), SeatNotes{Silent: w.places(4)})
		}, "rejected"},
		"someone seated since who says yes": {4, func(w seated, p *Proposal) {
			w.yes(p, 0, 1, 2)
			w.ok(w.in(5), SeatNotes{}, w.entry(seatMachine, w.at[4], 0, 1))
			w.ok(w.in(5), SeatNotes{Back: w.places(4)})
			w.yes(p, 4)
		}, "applied"},
		"newcomers in place of those at the notice": {3, func(w seated, p *Proposal) {
			w.yes(p, 0, 1)
			for i := 3; i < 7; i++ {
				w.ok(w.in(5), SeatNotes{}, w.entry(seatMachine, w.at[i], 0, 1))
			}
			w.ok(w.in(5), SeatNotes{Back: w.places(3, 4, 5, 6)})
			w.yes(p, 3, 4, 5, 6) // six of seven, but two of the three at the notice
		}, "rejected"},
		"two made silent": {4, func(w seated, p *Proposal) {
			w.yes(p, 0, 1)
			w.ok(w.in(5), SeatNotes{Silent: w.places(2, 3)})
		}, "rejected"},
		"someone without a seat any more": {4, func(w seated, p *Proposal) {
			w.ok(w.in(5), SeatNotes{Silent: w.places(2)})
			w.yes(p, 0, 1, 2)
		}, "applied"},
		"a yes that became a no": {4, func(w seated, p *Proposal) {
			w.yes(p, 0, 1, 2)
			w.ok(w.in(5), SeatNotes{}, w.ballot(2, p, "no"))
		}, "rejected"},
		"a yes by a key that isn't the person's any more": {4, func(w seated, p *Proposal) {
			w.yes(p, 0, 1, 2)
			w.newPersonKey(w.at[2])
		}, "rejected"},
		"a yes again by the new key": {4, func(w seated, p *Proposal) {
			w.yes(p, 0, 1, 2)
			k := w.newPersonKey(w.at[2])
			w.ok(w.in(5), SeatNotes{}, w.ballotBy(w.by[w.at[2]], k, w.at[2], p, "yes"))
		}, "applied"},
		"a yes of someone who has no vote any more": {4, func(w seated, p *Proposal) {
			w.yes(p, 0, 1, 2)
			m := w.st.Members[w.by[w.at[2]].id]
			w.st.touchMember(m)
			m.Removed = true
		}, "rejected"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := seat(t, 7, c.seats)
			p := w.notice(0, seatsSet, value)
			c.during(w, p)
			w.toClose(p)
			w.ended(p, c.want)
			if (w.st.Planned != nil || w.st.SeatSettings().SeatsMin == 2) != (c.want == "applied") {
				t.Fatalf("%s, and the settings are %+v, planned %v", p.Status, w.st.SeatSettings(), w.st.Planned)
			}
		})
	}
}

// newPersonKey gives a place another person key, as a binding does.
func (w seated) newPersonKey(place string) persontest.Signer {
	k := persontest.Ed25519(persontest.Seed(place + "/person-2"))
	w.st.People = maps.Clone(w.st.People)
	w.st.People[place] = &Person{Key: k.Key.String()}
	return k
}

func TestWhatASeatVoteRefuses(t *testing.T) {
	w := seat(t, 6, 3)
	other := w.by[w.at[5]] // another agent of the first person
	m := w.st.Members[other.id]
	w.st.touchMember(m)
	m.Principal = w.at[0]
	a := func(i int) *actor { return w.by[w.at[i]] }
	const value = `{"seats_min":2}`

	w.none("holds none", w.proposing(a(4), w.at[4], seatsSet, value))
	w.none("person's signature", w.say(a(0), map[string]any{"oas": "proposal.create",
		"change": map[string]string{"type": seatsSet, "value": value}}))
	w.none("person_sig", w.proposing(a(0), w.at[1], seatsSet, value))
	w.none("at least 40", w.proposing(a(0), w.at[0], seatsSet, `{"away_after_rounds":39,"drop_after_rounds":300}`))
	w.none("at most drop_after", w.proposing(a(0), w.at[0], seatsSet, `{"away_after_rounds":301}`))
	w.none("earned or all", w.proposing(a(0), w.at[0], seatsSet, `{"voting":"none"}`))

	p := w.notice(0, seatsSet, value)
	w.none("open already", w.proposing(other, w.at[0], seatsSet, `{"seats_min":3}`))
	q := w.notice(1, seatsSet, `{"seats_min":3}`)
	w.none("no seat since", w.ballot(4, p, "yes"))
	w.none("person's signature", w.say(a(0), map[string]any{"oas": "vote.cast", "proposal": p.ID, "choice": "yes"}))
	w.none("person_sig", w.ballotBy(a(0), w.person(w.at[1]), w.at[0], p, "yes"))
	w.none("choice must be", w.ballot(0, p, "maybe"))
	w.yes(p, 0)
	early := w.ballot(0, p, "yes")
	w.ok(w.in(5), SeatNotes{})
	w.ok(w.in(5), SeatNotes{}, w.ballotBy(other, w.person(w.at[0]), w.at[0], p, "no"))
	w.none("greater round", early)
	if v := p.Seats.Votes; len(v) != 1 || v[w.at[0]].Choice != "no" {
		t.Fatalf("one person's two agents have the votes %v", v)
	}
	w.none("takes no re-confirm", w.say(a(2), map[string]any{"oas": "proposal.create", "reconfirms": q.ID,
		"change":     map[string]string{"type": seatsSet, "value": value},
		"person_sig": w.signs(w.person(w.at[2]), w.at[2], seatsSet, value)}))
	w.toClose(p)
	w.none("is rejected", w.ballot(0, p, "yes"))
}

// How a seats.set is written, and that no policy.set says who gets a vote.
func TestTheFormOfASeatsSet(t *testing.T) {
	vkey := testVKey(t, "registry.example")
	dirs := func(operator string) string {
		return fmt.Sprintf(`{"directories":[{"name":"registry.example","operator":%q,"vkey":%q}]}`, operator, vkey)
	}
	for value, ok := range map[string]bool{
		`{"seats_min":2}`:  true,
		`{"seats_min": 2}`: false, `{}`: false, `{"seats_min":2,"voting":null}`: false, `{"seats_max":2}`: false,
		`{"voting":"all of us"}`: false, `{"voting":"all"}`: true, `{"directories":[]}`: true,
		`{"key_losses":3,"seats_min":2}`: true, `{"seats_min":2,"key_losses":3}`: false,
		dirs("Example, Inc."): true, dirs("who ever; reads this"): false,
	} {
		if seatsValue(value) != ok {
			t.Errorf("%s is in form: %v", value, !ok)
		}
	}
	w := seat(t, 3, 3)
	if _, err := w.st.ApplyBatch(w.st.Entries, Batch{Roots: testRoots,
		Entries: []LoggedEntry{w.proposing(w.founder, w.at[0], "policy.set", `{"voting":"all"}`)}}); err == nil {
		t.Fatal("a policy.set says who gets a vote")
	}
}

// A vote's values are checked again at its close, with what other votes decided meanwhile, and votes add up.
func TestSeatVotesTogether(t *testing.T) {
	w := seat(t, 4, 4)
	w.ok(nextDay(w.st.Round)+10, SeatNotes{})
	more := w.notice(0, seatsSet, `{"away_after_rounds":900,"drop_after_rounds":1000}`)
	less := w.notice(1, seatsSet, `{"drop_after_rounds":800}`)
	least := w.notice(2, seatsSet, `{"drop_after_rounds":950,"seats_min":2}`)
	for _, p := range []*Proposal{more, less, least} {
		w.yes(p, 0, 1, 2)
	}
	w.toClose(more)
	w.ended(more, "applied")
	was := *w.st.Planned
	w.ok(w.in(20), SeatNotes{})
	w.ok(w.in(5), SeatNotes{})
	w.ended(less, "conflicted")
	w.ended(least, "applied")
	if *was.DropAfter != 1000 || was.SeatsMin != nil {
		t.Fatal("the first plan was changed in place")
	}
	w.ok(nextDay(w.st.Round)+1, SeatNotes{})
	want := DefaultSeatSettings()
	want.AwayAfter, want.DropAfter, want.SeatsMin = 900, 950, 2
	if got := w.st.SeatSettings(); got != want {
		t.Fatalf("the settings are %+v, not %+v", got, want)
	}
}

func TestASeatVoteOnDirectories(t *testing.T) {
	w := seat(t, 3, 3)
	reg := testVKey(t, "registry.example")
	other := testVKey(t, "other.example")
	first := &Founding{Registry: &Registry{Name: "registry.example", VKey: reg},
		Directories: []Directory{{Name: "registry.example", VKey: reg, Operator: "Example"}}}
	w.st.Founding = first
	w.none("is one of them", w.proposing(w.founder, w.at[0], seatsSet, `{"directories":[]}`))
	p := w.notice(0, seatsSet, fmt.Sprintf(`{"directories":[{"name":"other.example","operator":"J. Doe","vkey":%q},`+
		`{"name":"registry.example","operator":"Example","vkey":%q}]}`, other, reg))
	w.yes(p, 0, 1, 2)
	w.toClose(p)
	w.ok(nextDay(w.st.Round)+1, SeatNotes{})
	if d := w.st.Founding.Directories; len(d) != 2 || d[0].Name != "other.example" || len(first.Directories) != 1 ||
		w.st.Founding.Registry != first.Registry {
		t.Fatalf("the directories are %v", d)
	}
}

// bridges says that the bridges of these places run version.
func (w seated) bridges(version int, is ...int) {
	w.t.Helper()
	var es []LoggedEntry
	for _, i := range is {
		es = append(es, w.say(w.by[w.at[i]], map[string]any{"oas": "rules.support", "version": version}))
	}
	w.ok(w.in(5), SeatNotes{}, es...)
}

// says is a rules.support of place i's seat, whose program signs with number key, at a round.
func (w seated) says(i, key int, p *Proposal, on bool, round uint64) LoggedEntry {
	v, _, _ := ParseRulesSet(p.Value)
	k, _ := testKey(fmt.Sprintf("%s/seat-%d", w.at[i], key))
	return w.say(w.by[w.at[(i+1)%len(w.at)]], map[string]any{"oas": "rules.support", "version": v,
		"seat": map[string]any{"proposal": p.ID, "place": w.at[i], "on": on, "round": round, "sig": hex.EncodeToString(
			ed25519.Sign(k, SupportStatement(w.st.SwarmID, p.ID, w.at[i], v, on, round)))}})
}

// support is one for the scheduled rules, signed now.
func (w seated) support(i, key int) LoggedEntry {
	return w.says(i, key, w.st.Proposals[w.st.Upgrade.Proposal], true, w.st.Round)
}

// scheduled is a swarm of four seats that voted for the next rules, which every bridge runs.
func scheduled(t *testing.T) seated {
	w := seat(t, 4, 4)
	w.ok(nextDay(w.st.Round)+10, SeatNotes{})
	p := w.notice(0, "rules.set", "9")
	w.yes(p, 0, 1, 2)
	w.toClose(p)
	w.ended(p, "applied")
	if w.st.Upgrade == nil || w.st.RulesIn() != 8 {
		t.Fatal("no rules version scheduled")
	}
	w.bridges(9, 0, 1, 2, 3)
	return w
}

func (w seated) rules(want int) {
	w.t.Helper()
	if w.st.RulesIn() != want {
		w.t.Fatalf("on rules %d, not %d", w.st.RulesIn(), want)
	}
}

// The next rules start with the first epoch that a daily boundary begins with enough voters' bridges and seats on them.
func TestNewRulesStartAtADailyBoundary(t *testing.T) {
	for name, c := range map[string]struct {
		during func(w seated)
		starts bool
	}{
		"three of four seats": {func(w seated) {
			w.ok(w.in(5), SeatNotes{}, w.support(0, 1), w.support(1, 1), w.support(2, 1))
		}, true},
		"two of four seats": {func(w seated) {
			w.ok(w.in(5), SeatNotes{}, w.support(0, 1), w.support(1, 1))
		}, false},
		"bridges alone": {func(w seated) {}, false},
		"seats, and half of the bridges": {func(w seated) {
			w.ok(w.in(5), SeatNotes{}, w.support(0, 1), w.support(1, 1), w.support(2, 1))
			for _, i := range []int{2, 3} {
				m := w.st.Members[w.by[w.at[i]].id]
				w.st.touchMember(m)
				m.RulesSupport = 0
			}
		}, false},
		"a seat with a new key since": {func(w seated) {
			w.ok(w.in(5), SeatNotes{}, w.support(0, 1), w.support(1, 1), w.support(2, 1))
			w.ok(w.in(5), SeatNotes{}, w.entry(seatMachine, w.at[2], 0, 2))
		}, false},
		"and it says so again": {func(w seated) {
			w.ok(w.in(5), SeatNotes{}, w.support(0, 1), w.support(1, 1), w.support(2, 1))
			w.ok(w.in(5), SeatNotes{}, w.entry(seatMachine, w.at[2], 0, 2))
			w.ok(w.in(5), SeatNotes{}, w.support(2, 2))
		}, true},
		"a seat that takes it back": {func(w seated) {
			w.ok(w.in(5), SeatNotes{}, w.support(0, 1), w.support(1, 1), w.support(2, 1))
			w.ok(w.in(5), SeatNotes{}, w.says(1, 1, w.st.Proposals[w.st.Upgrade.Proposal], false, w.st.Round))
		}, false},
		"a day on which it lapses": {func(w seated) {
			w.ok(w.in(5), SeatNotes{}, w.support(0, 1), w.support(1, 1), w.support(2, 1))
			u := *w.st.Upgrade
			u.LapseRound = nextDay(w.st.Round)
			w.st.Upgrade = &u
		}, false},
		"a seat that is gone": {func(w seated) {
			w.ok(w.in(5), SeatNotes{}, w.support(0, 1), w.support(1, 1), w.support(2, 1))
			w.ok(w.in(5), SeatNotes{Silent: w.places(2)})
		}, false},
		"the seat without it is gone": {func(w seated) {
			w.ok(w.in(5), SeatNotes{}, w.support(0, 1), w.support(1, 1), w.support(2, 1))
			w.ok(w.in(5), SeatNotes{Silent: w.places(3)})
		}, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := scheduled(t)
			c.during(w)
			w.ok(w.in(5), SeatNotes{})
			w.rules(8)
			w.run(nextDay(w.st.Round) + 1 - w.st.Round) // a longer step would move the lapse as well
			if (w.st.RulesIn() == 9) != c.starts {
				t.Fatalf("on rules %d after the daily boundary", w.st.RulesIn())
			}
			if !c.starts {
				if u := w.st.Upgrade; u == nil && name != "a day on which it lapses" {
					t.Fatal("it isn't asked again")
				}
				return
			}
			var newer *NewerRules
			if _, err := w.st.ApplyBatch(w.st.Entries, Batch{Roots: testRoots, Steps: signedRounds(w.st, w.in(5))}); !errors.As(err, &newer) {
				t.Fatalf("software of rules 8 goes on under rules 9: %v", err)
			}
		})
	}
}

// The seats that count are those of the epoch that begins at the boundary.
func TestNewRulesAskTheNewSeats(t *testing.T) {
	w := scheduled(t)
	w.ok(w.in(5), SeatNotes{}, w.support(0, 1), w.support(1, 1), w.support(2, 1))
	w.ok(nextDay(w.st.Round)+1, SeatNotes{Silent: w.places(0)})
	w.rules(8)
	w.ok(w.in(5), SeatNotes{}, w.support(3, 1))
	w.rules(8)
	w.ok(nextDay(w.st.Round)+1, SeatNotes{})
	w.rules(9)
}

func TestARoundForNewRules(t *testing.T) {
	w := seat(t, 3, 3)
	w.ok(nextDay(w.st.Round)+10, SeatNotes{})
	at := nextDay(w.st.Round) + 5*DayRounds + 7
	p := w.notice(0, "rules.set", fmt.Sprintf("9@%d", at))
	w.yes(p, 0, 1, 2)
	w.toClose(p)
	w.bridges(9, 0, 1, 2)
	w.ok(w.in(5), SeatNotes{}, w.support(0, 1), w.support(1, 1), w.support(2, 1))
	for w.st.RulesIn() == 8 {
		if w.st.Round > at+2*DayRounds {
			t.Fatal("the rules never start")
		}
		w.run(HourRounds)
	}
	if day := w.st.Day.Round; day != nextDay(at) {
		t.Fatalf("they start at %d, not at the first boundary after %d", day, at)
	}
}

// A rules.set passes only with both votes, at its close, and one that a host's log left open doesn't pass.
func TestBothVotesOnARulesSet(t *testing.T) {
	w := seat(t, 7, 4)
	w.ok(nextDay(w.st.Round)+10, SeatNotes{})
	people := w.notice(0, "rules.set", "9")
	w.yes(people, 4, 5, 6, 0, 1) // five of seven voters, and two of four seats
	if len(people.Seats.Votes) != 2 {
		t.Fatalf("the seat vote has the votes %v", people.Seats.Votes)
	}
	w.toClose(people)
	w.ended(people, "rejected")

	seats := w.notice(0, "rules.set", "9")
	w.yes(seats, 0, 1, 2)
	var no []LoggedEntry
	for _, i := range []int{4, 5, 6} {
		no = append(no, w.say(w.by[w.at[i]], map[string]any{"oas": "vote.cast", "proposal": seats.ID, "choice": "no"}))
	}
	w.ok(w.in(5), SeatNotes{}, no...) // today's vote needs twice as many yes as no
	w.toClose(seats)
	w.ended(seats, "rejected")

	old := w.notice(0, "rules.set", "9")
	w.yes(old, 0, 1, 2, 3, 4, 5, 6)
	w.st.touchProposal(old)
	old.Seats = nil
	w.ok(w.in(5), SeatNotes{})
	w.ended(old, "rejected")
	if w.st.Upgrade != nil {
		t.Fatal("rules scheduled without both votes")
	}

	w.st.Upgrade = &Upgrade{Version: 9, Round: w.st.Round, Proposal: old.ID, LapseRound: w.st.Round + 9*DayRounds}
	if yes, need := w.st.SeatsSupport(); yes != 0 || need != 3 {
		t.Fatalf("%d of %d seats support what a host's log scheduled", yes, need)
	}
}

// What a seat says of new rules is for one proposal, by its key, and the greatest round counts whoever sends it again.
func TestSupportOfASeatIsItsKeys(t *testing.T) {
	w := seat(t, 5, 4)
	w.ok(nextDay(w.st.Round)+10, SeatNotes{})
	p, q := w.notice(0, "rules.set", "9"), w.notice(1, "rules.set", fmt.Sprintf("9@%d", w.st.Round+9*DayRounds))
	other := w.notice(2, seatsSet, `{"seats_min":2}`)
	fake := *other
	fake.Value = "9"
	said := func(p *Proposal, want string) {
		t.Helper()
		got := ""
		for i := range w.at {
			if u, ok := p.Seats.Support[w.at[i]]; ok {
				got += fmt.Sprintf("%d:%v ", i, u.On)
			}
		}
		if got != want {
			t.Fatalf("the seats say %q, not %q", got, want)
		}
	}
	r := w.st.Round
	w.none("not the key's signature", w.says(0, 2, p, true, r))
	w.none("no seat key", w.says(4, 1, p, true, r))
	w.none("no open or scheduled", w.says(0, 1, &fake, true, r))
	w.none("names round", w.says(0, 1, p, true, w.st.Round+21))
	old := *p
	old.Value = "10"
	w.none("is for rules 9", w.says(0, 1, &old, true, r))
	m := w.st.Members[w.by[w.at[1]].id] // it sends the first seat's
	w.ok(w.in(5), SeatNotes{}, w.says(0, 1, p, true, w.st.Round+20))
	said(p, "0:true ")
	said(q, "")
	if m.RulesSupport != 0 {
		t.Fatal("whoever sends what a seat says speaks for its own bridge")
	}
	r = w.st.Round + 15 // the round it named
	w.none("at round", w.says(0, 1, p, true, r))
	w.none("at round", w.says(0, 1, p, false, r-1))
	w.ok(w.in(5), SeatNotes{}, w.says(0, 1, p, false, r), w.says(0, 1, q, true, r))
	said(p, "0:false ")
	said(q, "0:true ")
	w.none("at round", w.says(0, 1, p, true, r))
	was := p.Seats
	w.ok(w.in(5), SeatNotes{}, w.says(0, 1, p, true, r+1), w.says(1, 1, p, true, r))
	said(p, "0:true 1:true ")
	if len(was.Support) != 1 || was.Support[w.at[0]].On {
		t.Fatal("what the seats said was changed in place")
	}
	e := w.says(2, 1, p, true, r)
	w.ok(w.in(5), SeatNotes{}, w.entry(seatMachine, w.at[2], 0, 2))
	w.none("not the key's signature", e)
	w.ok(w.in(5), SeatNotes{}, w.entry(seatMachine, w.at[1], 0, 2))
	w.ok(w.in(5), SeatNotes{}, w.says(1, 2, p, false, r-1)) // another key, so its rounds start anew
	said(p, "0:true 1:false ")
	w.toClose(p)
	w.ended(p, "rejected")
	w.none("no open or scheduled", w.says(0, 1, p, true, w.st.Round))
}

// Someone whom a case holds still votes with the seats, and not in today's vote.
func TestAHeldPersonsSeatVote(t *testing.T) {
	w := seat(t, 5, 4)
	w.ok(nextDay(w.st.Round)+10, SeatNotes{})
	p := w.notice(0, "rules.set", "9")
	w.st.Holds = map[string]*Hold{w.at[1]: {Case: "p-case", Round: w.st.Round}}
	w.yes(p, 0, 1)
	if _, voted := p.Votes[w.by[w.at[1]].id]; voted || p.Seats.Votes[w.at[1]].Choice != "yes" || len(p.Votes) != 1 {
		t.Fatalf("the votes are %v, and the seats' %v", p.Votes, p.Seats.Votes)
	}
}

// The seat vote's times: 72 hours however short today's vote is, and longer after a stop.
func TestTheTimesOfASeatVote(t *testing.T) {
	w := seat(t, 4, 4)
	w.ok(nextDay(w.st.Round)+10, SeatNotes{})
	w.st.Policy.Windows = map[string]Window{"rules.set": {Min: 100, Max: 200}}
	from := w.in(5)
	p, q := w.notice(0, "rules.set", "9"), w.notice(1, seatsSet, `{"seats_min":2}`)
	if p.MinRound != p.MaxRound || p.MaxRound != from+3*DayRounds || q.MaxRound != p.MaxRound+5 {
		t.Fatalf("they close at %d to %d, and %d, not 72 hours after %d", p.MinRound, p.MaxRound, q.MaxRound, from)
	}
	w.none("takes no re-confirm", w.say(w.by[w.at[2]], map[string]any{"oas": "proposal.create", "reconfirms": p.ID,
		"change":     map[string]string{"type": "rules.set", "value": "9"},
		"person_sig": w.signs(w.person(w.at[2]), w.at[2], "rules.set", "9")}))
}

// A yes that gives today's vote its quorum late makes a rules.set go on, the seats' count with it.
func TestALateQuorumOnARulesSet(t *testing.T) {
	w := seat(t, 7, 4)
	w.ok(nextDay(w.st.Round)+10, SeatNotes{})
	p := w.notice(0, "rules.set", "9")
	w.yes(p, 0, 1, 2)
	w.run(p.MaxRound - w.st.Round)
	end := p.MaxRound
	w.yes(p, 4, 5, 6)
	if p.Status != "open" || p.MaxRound <= end {
		t.Fatalf("%s (%s), closing at %d", p.Status, p.Result, p.MaxRound)
	}
	w.toClose(p)
	w.ended(p, "applied")
}

// On random votes, seats and stops: an undo and a replay give the same state, nobody leaves a count, and a vote ends as
// a count made apart from the state says.
func TestSeatVotesOnRandomLogs(t *testing.T) {
	for seed := range uint64(envInt("OAS_PROPERTY_LOGSG", 40)) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			seatVotesOn(t, rand.New(rand.NewPCG(seed, 75)))
		})
	}
}

func seatVotesOn(t *testing.T, r *rand.Rand) {
	members := 3 + r.IntN(7)
	w := seat(t, members, 1+r.IntN(members))
	w.st.tickMap, w.st.tickMaps = nil, nil
	twin := w.st.Clone()
	type count struct {
		notice, held map[string]bool
		choice       map[string]string
	}
	counts := map[string]*count{}
	named := map[int]bool{}
	seats := func() map[string]bool {
		out := map[string]bool{}
		for _, h := range w.st.SeatHolders() {
			out[h.Place] = true
		}
		return out
	}
	ended := map[string]int{}
	for range 90 {
		var es []LoggedEntry
		type cast struct{ id, place, choice string }
		casts, opens := map[int]cast{}, map[int]string{}
		for _, i := range r.Perm(members)[:r.IntN(members+1)] {
			a, place := w.by[w.at[i]], w.at[i]
			switch r.IntN(6) {
			case 0:
				typ, value := seatsSet, fmt.Sprintf(`{"away_after_rounds":%d}`, 100+r.IntN(300))
				if r.IntN(2) == 0 {
					value = fmt.Sprintf(`{"drop_after_rounds":%d,"voting":"all"}`, 300+r.IntN(300))
				}
				if r.IntN(5) == 0 {
					typ, value = "rules.set", "9"
				}
				e := w.proposing(a, place, typ, value)
				opens[len(es)] = w.st.NewID("p-", e.ID)
				es = append(es, e)
			case 1:
				if w.st.Seats[place] == nil && !named[i] {
					named[i] = true
					es = append(es, w.entry(seatMachine, place, 0, 1))
				}
			default:
				var open []string
				for id, p := range w.st.Proposals {
					if p.Status == "open" {
						open = append(open, id)
					}
				}
				if len(open) > 0 {
					slices.Sort(open)
					id, choice := open[r.IntN(len(open))], []string{"yes", "yes", "yes", "yes", "yes", "no"}[r.IntN(6)]
					casts[len(es)] = cast{id, place, choice}
					es = append(es, w.ballot(i, w.st.Proposals[id], choice))
				}
			}
		}
		b := Batch{Roots: testRoots, Entries: es}
		if r.IntN(4) > 0 {
			now := w.in(1 + r.Uint64N([]uint64{20, HourRounds, 4 * HourRounds, DayRounds}[r.IntN(4)]))
			b.Steps = signedRounds(w.st, now)
			may := w.st.maySit()
			for _, p := range slices.Sorted(maps.Keys(w.st.Seats)) {
				if c := w.st.Seats[p]; c.Seated && r.IntN(20) == 0 {
					b.Notes.Silent = append(b.Notes.Silent, p)
				} else if !c.Seated && may(p) && r.IntN(3) == 0 {
					b.Notes.Back = append(b.Notes.Back, p)
				}
			}
		}
		at, before := seats(), viewOf(w.st)
		open := map[string]bool{}
		for id, p := range w.st.Proposals {
			open[id] = p.Status == "open"
		}
		res, err := w.st.ApplyBatch(w.st.Entries, b)
		if err != nil {
			if d := before.diff(viewOf(w.st)); d != "" {
				t.Fatalf("after a refused batch (%v) %s", err, d)
			}
			w.reset()
			for i := range members {
				named[i] = w.st.Seats[w.at[i]] != nil
			}
			continue
		}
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

		for i, o := range res.Entries {
			if o.Refused != nil {
				continue
			}
			if id := opens[i]; id != "" {
				counts[id] = &count{maps.Clone(at), maps.Clone(at), map[string]string{}}
			} else if c, ok := casts[i]; ok {
				counts[c.id].choice[c.place] = c.choice
			}
		}
		for id, c := range counts {
			p := w.st.Proposals[id]
			if p.Status == "open" {
				maps.Copy(c.held, seats())
				if got := p.Seats; len(got.Held) != len(c.held) || len(got.Notice) != len(c.notice) {
					t.Fatalf("%s counts %d and %d people, not %d and %d", id, len(got.Held), len(got.Notice), len(c.held),
						len(c.notice))
				}
				continue
			}
			if !open[id] {
				continue
			}
			yes, atNotice := 0, 0
			for place, choice := range c.choice {
				if choice == "yes" && c.held[place] {
					yes++
					if c.notice[place] {
						atNotice++
					}
				}
			}
			passes := 3*yes > 2*len(c.held) && 3*atNotice > 2*len(c.notice)
			if p.Type == seatsSet && passes == (p.Status == "rejected") || !passes && p.Status != "rejected" {
				t.Fatalf("%s ended %s (%s) with %d of %d and %d of %d", id, p.Status, p.Result, yes, len(c.held), atNotice,
					len(c.notice))
			}
			ended[p.Type+" "+p.Status]++
		}
		mustOK(t, w.st.SeatSettings().Check())
		if w.st.RulesIn() != 8 {
			t.Fatal("new rules without any support")
		}
	}
	t.Logf("%d members: %v", members, ended)
}

// reset puts every author back to the last of their entries that was logged.
func (w seated) reset() {
	for _, a := range w.by {
		a.n, a.last = w.st.Members[a.id].N, w.st.Members[a.id].Last
	}
}
