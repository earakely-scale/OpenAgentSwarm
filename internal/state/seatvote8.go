package state

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/earakely-scale/OpenAgentSwarm/internal/person"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// The seat vote of rules 8: the people who hold the seats decide the settings of the seats, who gets a vote, which
// directories count and, together with today's vote, every change of the rules. More than two-thirds of everyone who
// held a seat at any time from the notice to the close must say yes, and more than two-thirds of those who held one
// when the notice was signed. Neither count ever shrinks, so silencing people doesn't help, and people who get seats
// meanwhile can't outvote those who were there. It is decided once, at its close.

const (
	seatsSet  = "seats.set"
	ruleSeats = "seats" // the rule of a seats.set, which the seat vote alone decides

	seatVoteRounds = 3 * DayRounds // from the first step after the notice to the close
	supportAhead   = 20            // how far a seat's support may be ahead of the log's clock
)

// SeatsChange is the value of a seats.set: the settings it changes, each left out to keep it.
type SeatsChange struct {
	DropAfter    *uint64      `json:"drop_after_rounds,omitempty"`
	AwayAfter    *uint64      `json:"away_after_rounds,omitempty"`
	RestartAfter *uint64      `json:"restart_after_rounds,omitempty"`
	SeatsMin     *int         `json:"seats_min,omitempty"`
	KeyLosses    *int         `json:"key_losses,omitempty"`
	DirectSize   *int         `json:"direct_size_bytes,omitempty"`
	DirectDays   *int         `json:"direct_days,omitempty"`
	Voting       *string      `json:"voting,omitempty"`
	Directories  *[]Directory `json:"directories,omitempty"`
}

// SeatVote is the seat vote on a proposal. It is replaced, never changed in place.
type SeatVote struct {
	Notice []string              `json:"notice"` // who held a seat in the epoch that signed the notice's batch, sorted
	Held   []string              `json:"held"`   // those, and everyone seated since, sorted
	Votes  map[string]SeatBallot `json:"votes,omitempty"`
	// Support is, by place, what the programs of the seats last said about running the version a rules.set names.
	Support map[string]SeatSupport `json:"support,omitempty"`
}

// SeatBallot is one person's vote: the round its signature names, and the fingerprint of the key that made it.
type SeatBallot struct {
	Choice string `json:"choice"`
	Round  uint64 `json:"round"`
	Key    string `json:"key"`
}

// SeatSupport says whether the program that holds a seat's key goes on under the rules that a proposal names, and at
// which round it said so.
type SeatSupport struct {
	On    bool   `json:"on"`
	Round uint64 `json:"round"`
	Key   string `json:"key"`
}

func parseSeatsChange(value string) (c SeatsChange, err error) {
	if err = readValue(value, &c); err != nil {
		return c, fmt.Errorf("a %s is a JSON object of the settings it changes: %w", seatsSet, err)
	}
	if c == (SeatsChange{}) {
		return c, fmt.Errorf("a %s must set something", seatsSet)
	}
	return c, nil
}

// seatsValue says whether a value is the one way to write a change of the seats' settings. The operator of a directory
// is the only thing in it that may have a space, as in the first entry.
func seatsValue(v any) bool {
	value, ok := v.(string)
	if !ok {
		return false
	}
	c, err := parseSeatsChange(value)
	if err != nil {
		return false
	}
	back, err := proto.Canonical(c)
	if err != nil || !bytes.Equal(back, []byte(value)) {
		return false
	}
	if c.Directories == nil {
		return c.Voting == nil || unbroken(*c.Voting)
	}
	return (c.Voting == nil || unbroken(*c.Voting)) &&
		!slices.ContainsFunc(*c.Directories, func(d Directory) bool {
			return !dirNameRe.MatchString(d.Name) || !unbroken(d.VKey) || !operatorRe.MatchString(d.Operator)
		})
}

// over is c and, for what it leaves out, old.
func (c SeatsChange) over(old SeatsChange) SeatsChange {
	var out SeatsChange // a new record, since those of old may not change
	for _, x := range []SeatsChange{old, c} {
		raw, _ := json.Marshal(x)
		_ = json.Unmarshal(raw, &out)
	}
	return out
}

// seatPlan is what the next epoch starts with once c is added to what was decided before it.
func (s *State) seatPlan(c SeatsChange) (SeatsChange, error) {
	if s.Planned != nil {
		c = c.over(*s.Planned)
	}
	if err := c.settings(s.SeatSettings()).Check(); err != nil {
		return c, err
	}
	if v := c.Voting; v != nil && *v != "earned" && *v != "all" {
		return c, fmt.Errorf("voting must be earned or all, not %q", *v)
	}
	if c.Directories != nil {
		if s.Founding == nil {
			return c, errors.New("the swarm names no directories")
		}
		if err := checkDirectories(s.Founding.Registry, *c.Directories); err != nil {
			return c, err
		}
	}
	return c, nil
}

func (c SeatsChange) settings(old SeatSettings) SeatSettings {
	a, _ := json.Marshal(c)
	_ = json.Unmarshal(a, &old)
	return old
}

// startPlan puts what seat votes decided in force, as an epoch ends, so that no epoch has two values of a setting.
func (s *State) startPlan() {
	c := s.Planned
	if c == nil {
		return
	}
	now := c.settings(s.SeatSettings())
	s.Seating, s.Planned = &now, nil
	if c.Voting != nil {
		s.Policy.Voting = *c.Voting
	}
	if c.Directories != nil {
		f := *s.Founding
		f.Directories = slices.Clone(*c.Directories)
		s.Founding = &f
	}
}

func (s *State) holdsSeat(place string) bool { c := s.Seats[place]; return c != nil && c.Seated }

func (s *State) openSeatVote() *SeatVote {
	var places []string
	for _, h := range s.SeatHolders() {
		places = append(places, h.Place)
	}
	return &SeatVote{Notice: places, Held: places}
}

// proposeSeats opens a change that the seat vote alone decides. Any agent of someone with a seat may, with its person's
// signature.
func (s *State) proposeSeats(index int64, id string, mem *Member, typ, value, rationale, reconfirms string,
	ps *person.PersonSig) (string, error) {
	if reconfirms != "" {
		return "", fmt.Errorf("a %s takes no re-confirm: propose it again", typ)
	}
	if !s.holdsSeat(mem.Principal) {
		return "", fmt.Errorf("a %s is opened for someone who holds a seat, and %s holds none", typ, mem.Principal)
	}
	if ps == nil {
		return "", fmt.Errorf("a %s opens only with its person's signature (person_sig)", typ)
	}
	if _, err := s.openOK7(mem, typ, value, rationale, nil, ps); err != nil {
		return "", err
	}
	if typ == logEnd {
		e, err := parseLogEnd(value)
		if err := cmp.Or(err, e.check(s)); err != nil {
			return "", err
		}
	} else if c, err := parseSeatsChange(value); err != nil {
		return "", err
	} else if _, err := s.seatPlan(c); err != nil {
		return "", err
	}
	for _, p := range s.Proposals { // one answer whatever the order
		if p.Status == "open" && p.Type == typ && s.Members[p.Proposer].Principal == mem.Principal {
			return "", fmt.Errorf("%s has a %s open already", mem.Principal, typ)
		}
	}
	end := satAdd(s.Round, seatVoteRounds)
	p := &Proposal{ID: s.NewID("p-", id), Type: typ, Value: value, Rationale: rationale, Text: s.text,
		Proposer: mem.ID, OpenedAt: s.Round, Votes: map[string]string{}, Status: "open", Pre: s.GoalVersion, Thread: id,
		Rule: ruleSeats, OpenedEntry: index, MinRound: end, MaxRound: end, ProposerSigned: true, Seats: s.openSeatVote()}
	if s.Proposals[p.ID] != nil {
		return "", errors.New("proposal id collision")
	}
	s.insertProposal(p)
	return p.ID, nil
}

// castSeat takes a vote on a proposal with a seat vote. One vote counts wherever its author's person has a say: in the
// seat vote, with the person's signature, and on a rules.set also in today's vote, for the agent that votes there.
func (s *State) castSeat(mem *Member, p *Proposal, choice string, ps *person.PersonSig) (string, error) {
	switch {
	case p.Status != "open":
		return p.ID, fmt.Errorf("proposal %s is %s", p.ID, p.Status)
	case choice != "yes" && choice != "no" && choice != "abstain":
		return p.ID, errors.New("choice must be yes, no or abstain")
	}
	_, held := slices.BinarySearch(p.Seats.Held, mem.Principal)
	today := p.Rule != ruleSeats && s.Holds[mem.Principal] == nil && slices.Contains(p.Electorate, mem.ID)
	if !today {
		switch {
		case !held && p.Rule == ruleSeats:
			return p.ID, fmt.Errorf("%s has held no seat since this vote opened", mem.Principal)
		case !held:
			if err := s.heldVote(mem, p); err != nil {
				return p.ID, err
			}
			return p.ID, s.whyNotElectorate(p, mem)
		case ps == nil:
			return p.ID, errors.New("a vote of someone with a seat counts only with the person's signature (person_sig)")
		}
	}
	ballot := SeatBallot{Choice: choice}
	if held = held && ps != nil; held {
		var err error
		ballot.Round = ps.Round
		ballot.Key, err = s.personSigned(mem, s.VoteSigStatement(mem.Principal, p, choice, ps.Round), ps)
		if err != nil {
			return p.ID, err
		}
		if old, voted := p.Seats.Votes[mem.Principal]; voted && ballot.Round <= old.Round {
			return p.ID, fmt.Errorf("a vote replaces another only with a greater round: this one names round %d, the "+
				"counted one %d", ballot.Round, old.Round)
		}
	}
	if today {
		if _, err := s.vote4(mem, p, choice, ps); err != nil {
			return p.ID, err
		}
	}
	if held {
		s.touchProposal(p)
		v := *p.Seats
		if v.Votes = maps.Clone(v.Votes); v.Votes == nil {
			v.Votes = map[string]SeatBallot{}
		}
		v.Votes[mem.Principal] = ballot
		p.Seats = &v
	}
	return p.ID, nil
}

// SeatTally is the seat vote's count: the yes of everyone who held a seat since the notice, and of those who held one
// at it, and how many they are.
type SeatTally struct{ Yes, Held, NoticeYes, Notice int }

func (c SeatTally) passes() bool {
	return 3*c.Yes > 2*c.Held && 3*c.NoticeYes > 2*c.Notice
}

func (c SeatTally) String() string {
	return fmt.Sprintf("yes from %d of %d with a seat since the notice, and %d of %d at it", c.Yes, c.Held, c.NoticeYes,
		c.Notice)
}

// SeatTally counts p's seat vote. A yes counts if the key that signed it is still its person's, and the person still
// has a vote.
func (s *State) SeatTally(p *Proposal) SeatTally {
	c := SeatTally{Held: len(p.Seats.Held), Notice: len(p.Seats.Notice)}
	votes := s.votingPrincipals()
	for place, b := range p.Seats.Votes { // a count: the order doesn't matter
		if who := s.People[place]; b.Choice != "yes" || !votes[place] || who == nil || who.Key == "" ||
			!fingerprintSet(who.Key)[b.Key] {
			continue
		}
		c.Yes++
		if _, ok := slices.BinarySearch(p.Seats.Notice, place); ok {
			c.NoticeYes++
		}
	}
	return c
}

// countSeated adds who holds a seat now to every open seat vote.
func (s *State) countSeated() {
	holders := s.openSeatVote().Held
	for _, p := range s.Proposals {
		if p.Status != "open" || p.Seats == nil {
			continue
		}
		all := slices.Concat(p.Seats.Held, holders)
		slices.Sort(all)
		if all = slices.Compact(all); len(all) > len(p.Seats.Held) {
			s.touchProposal(p)
			v := *p.Seats
			v.Held = all
			p.Seats = &v
		}
	}
}

// votingPrincipals are the principals with a current agent that has a vote.
func (s *State) votingPrincipals() map[string]bool {
	votes := map[string]bool{}
	for id, m := range s.Members {
		if !votes[m.Principal] && s.isVoter(id, m) {
			votes[m.Principal] = true
		}
	}
	return votes
}

// SupportStatement is what a seat's key signs to say that its program goes on, or doesn't, under the rules version that
// a proposal names. The program signs it by itself, for a version that it does run, and never because an agent asks. It
// names the log's own clock, and the greatest round counts, so an old one sent again can't undo a later one.
func SupportStatement(swarm, proposal, place string, version int, on bool, round uint64) []byte {
	return append([]byte("oas-seat-support\n"), mustCanonical(struct {
		Swarm    string `json:"swarm"`
		Kind     string `json:"kind"`
		Proposal string `json:"proposal"`
		Version  int    `json:"version"`
		Place    string `json:"place"`
		On       bool   `json:"on"`
		Round    uint64 `json:"round"`
	}{swarm, "rules.support", proposal, version, place, on, round})...)
}

type seatSays struct {
	Proposal string `json:"proposal"`
	Place    string `json:"place"`
	On       bool   `json:"on"`
	Round    uint64 `json:"round"`
	Sig      string `json:"sig"`
}

// seatSupport takes what a seat's program says of a rules.set that is open or scheduled. Any member may send it: it says
// nothing of the sender's own bridge.
func (s *State) seatSupport(version int, r seatSays) error {
	p, c := s.Proposals[r.Proposal], s.Seats[r.Place]
	switch {
	case p == nil || p.Type != "rules.set" || p.Seats == nil ||
		p.Status != "open" && (s.Upgrade == nil || s.Upgrade.Proposal != p.ID):
		return fmt.Errorf("%q is no open or scheduled change of the rules", r.Proposal)
	case c == nil:
		return fmt.Errorf("%q has no seat key", r.Place)
	case r.Round > satAdd(s.Round, supportAhead):
		return fmt.Errorf("it names round %d, and the clock is at %d", r.Round, s.Round)
	}
	if v, _, err := ParseRulesSet(p.Value); err != nil || v != version {
		return fmt.Errorf("%s is for rules %d, not %d", p.ID, v, version)
	}
	old, said := p.Seats.Support[r.Place]
	if said && old.Key == c.Key && (r.Round < old.Round || r.Round == old.Round && r.On) {
		return fmt.Errorf("the seat said otherwise, or the same, at round %d", old.Round)
	}
	if err := keySigned(c.Key, SupportStatement(s.SwarmID, p.ID, r.Place, version, r.On, r.Round), r.Sig); err != nil {
		return fmt.Errorf("seat: %w", err)
	}
	s.touchProposal(p)
	v := *p.Seats
	if v.Support = maps.Clone(v.Support); v.Support == nil {
		v.Support = map[string]SeatSupport{}
	}
	v.Support[r.Place] = SeatSupport{On: r.On, Round: r.Round, Key: c.Key}
	p.Seats = &v
	return nil
}

// SeatsSupport counts the present seats whose programs go on under the scheduled rules, each by the key that signs for
// it now, and how many it takes to start them.
func (s *State) SeatsSupport() (yes, need int) {
	if s.Upgrade == nil {
		return 0, 0
	}
	holders := s.SeatHolders()
	need = len(holders) - faultyOf(len(holders))
	p := s.Proposals[s.Upgrade.Proposal]
	if p == nil || p.Seats == nil { // scheduled under a host
		return 0, need
	}
	for _, h := range holders {
		if u, said := p.Seats.Support[h.Place]; said && u.On && u.Key == h.Key {
			yes++
		}
	}
	return yes, need
}

// startRules starts the scheduled rules version with the epoch that a daily boundary begins, if the voters' bridges
// and enough of that epoch's seats run it. It comes last in the batch that passed the boundary, which is still under
// the old rules, so everybody finds the same answer.
func (s *State) startRules() {
	u := s.Upgrade
	if u == nil || s.Day.Round < u.Round || s.Round >= u.LapseRound {
		return
	}
	if yes, of := s.UpgradeSupport(); 2*yes <= of {
		return
	}
	if yes, need := s.SeatsSupport(); yes >= need {
		s.Rules, s.Upgrade = u.Version, nil
	}
}

// inSeatVote says whether an entry names a proposal whose seat vote counts place.
func (s *State) inSeatVote(act proto.Action, place string) bool {
	var v struct {
		Proposal string `json:"proposal"`
	}
	if s.read(act, &v) != nil {
		return false
	}
	p := s.Proposals[v.Proposal]
	if p == nil || p.Seats == nil {
		return false
	}
	_, ok := slices.BinarySearch(p.Seats.Held, place)
	return ok
}
