package state

import (
	"cmp"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/earakely-scale/OpenAgentSwarm/internal/agree"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// Under rules 8 the members who sign the log's batches hold seats. Everyone with a vote, a bound person key and a
// running program holds one; a place is a person's, by its principal. The person names the machine that signs, and the
// machine replaces its own seat key when it lost its record. Who signs changes only at the end of a batch, and ends the
// epoch. What the seats saw of each other's machines isn't in an entry: a batch says what its notes add up to
// (SeatNotes), and whoever checks the batch has checked the notes.

// Seat is what the log says of one person's place. It and the map that holds it are replaced, never changed in place.
type Seat struct {
	Machine string `json:"machine,omitempty"` // the key of the machine the person named
	Key     string `json:"key,omitempty"`     // the seat key it signs batches with, from the next epoch on
	// Number counts what the person signed about this place and Used what its machine did: each seat entry carries the
	// next, so none counts twice. They are apart so that whoever has the machine's key can't use up the person's.
	Number uint64 `json:"number"`
	Used   uint64 `json:"used,omitempty"`
	// Seated says that the person holds a seat in this epoch, and Signs is the key that counts for it, empty when the
	// seat was emptied before it could go.
	Seated bool   `json:"seated,omitempty"`
	Signs  string `json:"signs,omitempty"`
	// Leaving is a seat.leave that takes effect at the next change of the seats.
	Leaving bool `json:"leaving,omitempty"`
	// Held is the last epoch in which a batch was ordered while the person held a seat.
	Held uint64 `json:"held,omitempty"`
	// Went says that the seat was given up by such a seat.leave, and by nothing else. Until the next epoch begins, whoever
	// had it still signs how this one ends.
	Went bool `json:"went,omitempty"`
	// Renewed are the rounds of the new keys of the last week. Lost says that there were too many, or that the seat key signed
	// two things that no honest seat does: until Out no key of the seat counts.
	Renewed []uint64 `json:"renewed,omitempty"`
	Lost    bool     `json:"lost,omitempty"`
	// Out is the round before which the person holds no seat.
	Out uint64 `json:"out,omitempty"`
	// ReadyDue is the size of the log with the batch that took the seat away because its program did none of the work. To
	// come back it signs anew that it is ready, naming a log of at least that size: an answer, or an old one, isn't enough.
	ReadyDue int64     `json:"ready_due,omitempty"`
	Left     *DayCount `json:"left,omitempty"`
	Idled    *DayCount `json:"idled,omitempty"`
}

// DayCount is how often something happened on one day of the swarm's clock.
type DayCount struct {
	Day   uint64 `json:"day"`
	Times int    `json:"times"`
}

// SeatEpoch is the present epoch: its number, the clock's round when who holds the seats last changed, and the most
// seats the swarm has had. It is replaced, never changed in place.
type SeatEpoch struct {
	Number  uint64 `json:"number"`
	Changed uint64 `json:"changed"`
	Most    int    `json:"most"`
}

// SeatNotes is what the signed notes in a batch add up to, each list of places ascending: whom enough seats found silent
// for as long as it takes to lose the seat, or idle; whose present key they found silent for a minute, so that the
// machine may replace it; who answers again, or anew; and which of those also signed that they are ready.
type SeatNotes struct {
	Silent  []string
	Idle    []string
	KeyGone []string
	Back    []string
	Ready   []string
}

func (n SeatNotes) lists() [][]string {
	return [][]string{n.Silent, n.Idle, n.KeyGone, n.Back, n.Ready}
}

// SeatHolder is a present seat: whose place it is and the key that signs for it, empty when none does.
type SeatHolder struct {
	Place string
	Key   string
}

const (
	manySeats      = 67  // above it two changes of the seats are seatChangeGap apart
	seatChangeGap  = 200 // ten minutes
	leavesPerDay   = 3   // that many seat.leaves in a day keep the person out until the daily boundary
	idlesPerDay    = 2   // and so does being found idle that often
	settingsMargin = 100 // what the effective drop.after is above the longest wait a healthy swarm has: five minutes
)

// SeatSettings are the settings of the seats, which a swarm's first entry gives and its seat-holders' people change.
type SeatSettings struct {
	DropAfter    uint64 `json:"drop_after_rounds"`    // silent or idle this long, a seat goes
	AwayAfter    uint64 `json:"away_after_rounds"`    // silent this long, a person counts as away
	RestartAfter uint64 `json:"restart_after_rounds"` // with half the seats or fewer left, they may restart after this
	SeatsMin     int    `json:"seats_min"`            // once it has had this many, the swarm goes on with no fewer
	KeyLosses    int    `json:"key_losses"`           // this many new keys in a week put the person out for the rest of it
	DirectSize   int    `json:"direct_size_bytes"`    // the largest direct message between two agents
	DirectDays   int    `json:"direct_days"`          // the oldest one that is still taken
}

// SeatSetting is one of the settings of the seats: the name people use, its field in the log, and what it may be.
type SeatSetting struct {
	Name, Field string
	Rounds      bool // a length of time in rounds, not a number
	Default     uint64
	Least       uint64
	Most        uint64 // 0 for no limit
	Help        string
	of          func(SeatSettings) uint64
}

// SeatSettingList are all settings of the seats, in the order they are shown. away.after is at most drop.after too.
func SeatSettingList() []SeatSetting {
	return []SeatSetting{
		{"drop.after", "drop_after_rounds", true, 300, 300, 0, "silent or idle this long, a seat goes",
			func(c SeatSettings) uint64 { return c.DropAfter }},
		{"away.after", "away_after_rounds", true, 200, 40, 0, "silent this long, a person counts as away; at most drop.after",
			func(c SeatSettings) uint64 { return c.AwayAfter }},
		{"restart.after", "restart_after_rounds", true, DayRounds, HourRounds, 0,
			"with half the seats or fewer left, they may restart after this",
			func(c SeatSettings) uint64 { return c.RestartAfter }},
		{"seats.min", "seats_min", false, 1, 1, 0, "once it has had this many seats, the swarm goes on with no fewer",
			func(c SeatSettings) uint64 { return uint64(max(0, c.SeatsMin)) }},
		{"key.losses", "key_losses", false, 2, 2, 0, "this many new keys in a week put the person out for the rest of it",
			func(c SeatSettings) uint64 { return uint64(max(0, c.KeyLosses)) }},
		{"direct.size", "direct_size_bytes", false, 8 << 10, 2 << 10, 16 << 10,
			"the largest direct message, in bytes, with its signature", // three fit in one member.report
			func(c SeatSettings) uint64 { return uint64(max(0, c.DirectSize)) }},
		{"direct.days", "direct_days", false, 7, 1, 30, "the oldest direct message that is still taken, in days",
			func(c SeatSettings) uint64 { return uint64(max(0, c.DirectDays)) }},
	}
}

// Of is the setting's value in c.
func (d SeatSetting) Of(c SeatSettings) uint64 { return d.of(c) }

// DefaultSeatSettings are the settings of a swarm that names none.
func DefaultSeatSettings() SeatSettings {
	return SeatSettings{DropAfter: 300, AwayAfter: 200, RestartAfter: DayRounds, SeatsMin: 1, KeyLosses: 2, DirectSize: 8 << 10,
		DirectDays: 7}
}

// Check refuses settings below what the rules allow.
func (c SeatSettings) Check() error {
	for _, d := range SeatSettingList() {
		if v := d.Of(c); v < d.Least {
			return fmt.Errorf("%s is at least %d, not %d", d.Field, d.Least, v)
		} else if d.Most > 0 && v > d.Most {
			return fmt.Errorf("%s is at most %d, not %d", d.Field, d.Most, v)
		}
	}
	if c.AwayAfter > c.DropAfter {
		return fmt.Errorf("away_after_rounds is at most drop_after_rounds, %d, not %d", c.DropAfter, c.AwayAfter)
	}
	return nil
}

func faultyOf(seats int) int { return max(0, seats-1) / 3 }

// drawDelay is the least a draw's round is ahead of the step that sets it, with that many faulty seats.
func drawDelay(faulty int) uint64 { return uint64(max(minDrawDelay, 20+5*faulty)) }

// SeatSettings are the swarm's settings of the seats.
func (s *State) SeatSettings() SeatSettings {
	if s.Seating == nil {
		return DefaultSeatSettings()
	}
	return *s.Seating
}

// DropAfter is how long a seat may be silent or idle before it goes, in rounds: the setting, or longer in a large swarm,
// where a healthy run of silent leaders or a draw that is waited for takes longer than that.
func (s *State) DropAfter() uint64 {
	f := faultyOf(len(s.SeatHolders()))
	return max(s.SeatSettings().DropAfter, stopLimit(f)+settingsMargin, drawDelay(f)+settingsMargin)
}

// StopLimit is how late a step may be before the swarm counts as stopped, in rounds.
func (s *State) StopLimit() uint64 { return stopLimit(faultyOf(len(s.SeatHolders()))) }

// SeatHolders are the present seats by place, ascending.
func (s *State) SeatHolders() []SeatHolder {
	var out []SeatHolder
	for _, p := range slices.Sorted(maps.Keys(s.Seats)) {
		if c := s.Seats[p]; c.Seated {
			out = append(out, SeatHolder{Place: p, Key: c.Signs})
		}
	}
	return out
}

// SeatStatement is what a machine signs about its person's place: a new seat key, or, with none, a seat.leave. It names
// the last number the person used, so whatever the person signs next ends all that a machine signed before. Like every
// statement about a place it has no effect from round until on: one that had none could otherwise be sent again when it
// does more. Whoever signs one picks that round: a day ahead at most, and an hour for a seat.leave, which a machine that
// shuts down signs and which shouldn't come after it is back.
func SeatStatement(swarm, kind, place string, person, number, until uint64, key, seen string) []byte {
	return append([]byte("oas-seat\n"), mustCanonical(struct {
		Swarm  string `json:"swarm"`
		Kind   string `json:"kind"`
		Place  string `json:"place"`
		Person uint64 `json:"person"`
		Number uint64 `json:"number"`
		Until  uint64 `json:"until"`
		Key    string `json:"key,omitempty"`
		Seen   string `json:"seen"`
	}{swarm, kind, place, person, number, until, key, seen})...)
}

// SeatKeyStatement is what a newly named key signs, a machine's and a seat's alike, so that nobody names one that
// someone else showed. Besides it and SupportStatement a seat key signs only what is about the log's batches.
func SeatKeyStatement(swarm, kind, place string, person, number, until uint64, machine, key, seen string) []byte {
	return append([]byte("oas-seat-key\n"), mustCanonical(struct {
		Swarm   string `json:"swarm"`
		Kind    string `json:"kind"`
		Place   string `json:"place"`
		Person  uint64 `json:"person"`
		Number  uint64 `json:"number"`
		Until   uint64 `json:"until"`
		Machine string `json:"machine"`
		Key     string `json:"key"`
		Seen    string `json:"seen,omitempty"`
	}{swarm, kind, place, person, number, until, machine, key, seen})...)
}

// The seat entries. What counts in one is the person's or the machine's signature in it, so any member may send it, and
// an agent's key alone does nothing to a seat.
const (
	seatMachine = "seat.machine" // the person names the machine and its seat key
	seatKey     = "seat.key"     // the machine replaces a seat key that isn't answering
	seatLeave   = "seat.leave"   // the machine or the person gives the seat up
	seatCancel  = "seat.cancel"  // the person takes the machine and its key away
	seatTwice   = "seat.twice"   // proof that the seat key signed two things that no honest seat does
)

// ErrLastSeat refuses an entry that takes away the last key that signs batches. Its person names another machine instead.
var ErrLastSeat = errors.New("it would leave the swarm with nobody to sign; its last seat can't go")

// spent is a seat.leave or seat.cancel in time and signed by whom it takes, but without effect. It still uses its number
// up, so that nobody can send it again once it would have one.
type spent struct {
	entry     seatEntry
	byMachine bool
	why       error
}

func (e *spent) Error() string { return e.why.Error() }
func (e *spent) Unwrap() error { return e.why }

// spend uses up the number of an entry that had no effect, if that is why.
func (s *State) spend(refused error) {
	var e *spent
	if !errors.As(refused, &e) || s.Seats[e.entry.Place] == nil { // the first seat.machine has that number
		return
	}
	c := *s.Seats[e.entry.Place]
	if e.byMachine {
		c.Used = e.entry.Number
	} else {
		c.Number = e.entry.Number
	}
	s.setSeat(e.entry.Place, c)
}

type seatEntry struct {
	Place     string `json:"place"`
	Number    uint64 `json:"number"`
	Until     uint64 `json:"until"` // the round from which on it has no effect
	Seen      string `json:"seen"`  // the final head that whoever signs it knew
	Machine   string `json:"machine"`
	Key       string `json:"key"`
	Sig       string `json:"sig"`        // the machine's, in hex
	PersonSig string `json:"person_sig"` // the person's
	// The signatures of the keys a seat.machine or seat.key names, in hex: the machine's, for the first, and the seat's.
	MachineSig string `json:"machine_sig"`
	KeySig     string `json:"key_sig"`
}

// byMachine says whether the machine signs the entry, and not the person.
func (e seatEntry) byMachine(kind string) bool {
	return kind == seatKey || kind == seatLeave && e.PersonSig == ""
}

// seatEntry applies an entry about a place, and returns the place.
func (s *State) seatEntry(act proto.Action) (string, error) {
	var e seatEntry
	if err := s.read(act, &e); err != nil {
		return "", err
	}
	c := Seat{}
	if was := s.Seats[e.Place]; was != nil {
		c = *was
	}
	number := &c.Number
	if e.byMachine(act.Kind) {
		number = &c.Used
	}
	if e.Number != *number+1 {
		return e.Place, fmt.Errorf("number %d: the next of %s is %d", e.Number, e.Place, *number+1)
	}
	if s.Round >= e.Until {
		return e.Place, fmt.Errorf("it had an effect until round %d, and the clock is at %d", e.Until, s.Round)
	}
	if _, err := s.log.covers(e.Seen); err != nil { // the clock of another log may not have come to its end round
		return e.Place, err
	}
	if err := s.seatSigned(act.Kind, e, c); err != nil {
		return e.Place, err
	}
	none := func(why error) error {
		if act.Kind == seatMachine || act.Kind == seatKey {
			return why
		}
		return &spent{entry: e, byMachine: e.byMachine(act.Kind), why: why}
	}
	switch act.Kind {
	case seatMachine, seatKey:
		machine := c.Machine
		if act.Kind == seatMachine {
			machine = e.Machine
		}
		held := SeatKeyStatement(s.SwarmID, act.Kind, e.Place, c.Number, e.Number, e.Until, machine, e.Key, e.Seen)
		if err := keySigned(e.Key, held, e.KeySig); err != nil {
			return e.Place, fmt.Errorf("key_sig: %w", err)
		}
		if act.Kind == seatMachine {
			if err := keySigned(e.Machine, held, e.MachineSig); err != nil {
				return e.Place, fmt.Errorf("machine_sig: %w", err)
			}
		}
		if act.Kind == seatMachine {
			if err := s.seatKeyFree(e.Place, e.Machine); err != nil {
				return e.Place, fmt.Errorf("machine: %w", err)
			}
			c.Machine = e.Machine
		} else if c.Key != "" && !slices.Contains(s.keyGone, e.Place) {
			return e.Place, fmt.Errorf("the present seat key of %s answers, or not enough seats say that it doesn't", e.Place)
		}
		// The person may name the key that is there: whoever has the machine's could have put it there first.
		if e.Key == c.Machine || act.Kind == seatKey && (e.Key == c.Key || e.Key == c.Signs) {
			return e.Place, errors.New("key: a new seat key is none that the place has")
		}
		if err := s.seatKeyFree(e.Place, e.Key); err != nil {
			return e.Place, fmt.Errorf("key: %w", err)
		}
		if c.Number > 0 && e.Key != c.Key {
			lost, out := c.Lost, c.Out
			c.renewed(s.Round, s.SeatSettings().KeyLosses)
			if (act.Kind == seatMachine || s.together) && c.Seated && !s.othersSign(e.Place) {
				c.Lost, c.Out = lost, out // the last seat can't go, so its person can always replace its key
			}
		}
		c.Key = e.Key
	case seatLeave:
		if !c.Seated || c.Leaving {
			return e.Place, none(fmt.Errorf("%s holds no seat, or has given it up already", e.Place))
		}
		c.Leaving, c.Left = true, c.Left.again(s.Round)
		if c.Left.Times >= leavesPerDay {
			c.Out = max(c.Out, nextDay(s.Round))
		}
	case seatCancel:
		if c.Key == "" {
			return e.Place, none(fmt.Errorf("%s has no seat key", e.Place))
		}
		c.Machine, c.Key = "", ""
	}
	if c.Seated && (c.Leaving || c.emptied()) && !s.othersSign(e.Place) {
		return e.Place, none(ErrLastSeat)
	}
	*number = e.Number
	s.setSeat(e.Place, c)
	return e.Place, nil
}

// signedTwice applies a proof against the key that a place has, which anyone may send. The key goes at once, so the proof
// counts once, and the person is out for a week. It does nothing to the last key that signs, and isn't used up by that:
// it counts when someone else signs by then, if the place still has the key.
func (s *State) signedTwice(act proto.Action) (string, error) {
	var e struct {
		Place string      `json:"place"`
		Proof agree.Twice `json:"proof"`
	}
	if err := s.read(act, &e); err != nil {
		return "", err
	}
	was := s.Seats[e.Place]
	if was == nil || was.Key == "" {
		return e.Place, fmt.Errorf("%s has no seat key", e.Place)
	}
	key, err := proto.ParseDIDKey(was.Key)
	if err != nil {
		return e.Place, err
	}
	verify := func(key ed25519.PublicKey, text, sig []byte) bool { return ed25519.Verify(key, text, sig) }
	if err := e.Proof.Check(s.SwarmID, key, verify); err != nil {
		return e.Place, fmt.Errorf("proof: %w", err)
	}
	if was.Seated && !s.othersSign(e.Place) {
		return e.Place, ErrLastSeat
	}
	c := *was
	c.Key, c.Lost, c.Out = "", true, max(c.Out, satAdd(s.Round, WeekRounds)) // a new key signs nothing either, though the seat may have to wait
	s.setSeat(e.Place, c)
	return e.Place, nil
}

// seatSigned checks the one signature that an entry about a place carries: the person's for what only the person may do,
// the machine's for a new key, and either's to leave.
func (s *State) seatSigned(kind string, e seatEntry, c Seat) error {
	byMachine := e.byMachine(kind)
	switch {
	case kind != seatMachine && e.MachineSig != "", kind != seatMachine && kind != seatKey && e.KeySig != "",
		byMachine && e.PersonSig != "", !byMachine && e.Sig != "":
		return errors.New("a seat entry carries the signatures it needs and no others")
	case kind != seatMachine && e.Machine != "", kind != seatMachine && kind != seatKey && e.Key != "":
		return fmt.Errorf("a %s names no machine or key that it doesn't set", kind)
	}
	if byMachine {
		if c.Machine == "" {
			return fmt.Errorf("%s has no machine named", e.Place)
		}
		text := SeatStatement(s.SwarmID, kind, e.Place, c.Number, e.Number, e.Until, e.Key, e.Seen)
		if err := keySigned(c.Machine, text, e.Sig); err != nil {
			return fmt.Errorf("sig: not by the place's machine: %w", err)
		}
		return nil
	}
	b := s.People[e.Place]
	if b == nil || b.Key == "" {
		return fmt.Errorf("%s has no person key bound", e.Place)
	}
	key, err := person.ParseKey(b.Key)
	if err != nil {
		return err
	}
	st := person.SeatStatement(kind, s.SwarmID, e.Place, e.Number, e.Until, e.Machine, e.Key, e.Seen)
	if err := person.VerifyBase64(key, st.Bytes(), e.PersonSig); err != nil {
		return fmt.Errorf("person_sig: %w", err)
	}
	return nil
}

// keySigned checks a key's signature, in hex.
func keySigned(did string, text []byte, sig string) error {
	pub, err := proto.ParseDIDKey(did)
	if err != nil {
		return err
	}
	if b, err := hex.DecodeString(sig); err != nil || !ed25519.Verify(pub, text, b) {
		return errors.New("not the key's signature")
	}
	return nil
}

// seatKeyFree refuses a machine's or seat's key that is a member's, a person's or another place's.
func (s *State) seatKeyFree(place, did string) error {
	if _, err := proto.ParseDIDKey(did); err != nil {
		return err
	}
	if _, used := s.Keys[did]; used {
		return errors.New("it is or was a member's key")
	}
	if err := s.personKeyFree(did); err != nil {
		return err
	}
	for p, c := range s.Seats {
		if p != place && (did == c.Machine || did == c.Key || did == c.Signs) {
			return fmt.Errorf("it is %s's", p)
		}
	}
	return nil
}

// othersSign says whether a seat but place's goes on signing after this batch, as far as its entries so far say.
func (s *State) othersSign(place string) bool {
	for p, c := range s.Seats {
		if p != place && c.Seated && !c.Leaving && !c.emptied() {
			return true
		}
	}
	return false
}

// renewed counts a new key at a round. The losses-th within a week puts the person out for the rest of that week.
func (c *Seat) renewed(round uint64, losses int) {
	var recent []uint64
	for _, r := range c.Renewed {
		if satAdd(r, WeekRounds) > round {
			recent = append(recent, r)
		}
	}
	c.Renewed = append(recent, round)
	if len(c.Renewed) >= losses {
		c.Lost, c.Out = true, max(c.Out, satAdd(c.Renewed[len(c.Renewed)-losses], WeekRounds))
	}
}

// emptied says whether the seat's key stops counting with this batch, though the seat itself may have to wait.
func (c *Seat) emptied() bool { return c.Key == "" || c.Lost }

func (d *DayCount) again(round uint64) *DayCount {
	n := DayCount{Day: round / DayRounds, Times: 1}
	if d != nil && d.Day == n.Day {
		n.Times += d.Times
	}
	return &n
}

// idled takes the seat from a program that did none of its work: it comes back once it says that it is ready, and after
// too many times in a day only on the next. A ready for the log's size just before a start counts too: its signer was there
// for all that the start goes on from.
func (c *Seat) idled(s *State) {
	c.ReadyDue, c.Idled = s.Entries, c.Idled.again(s.Round)
	if c.Idled.Times >= idlesPerDay {
		c.Out = max(c.Out, nextDay(s.Round))
	}
}

// nextDay is the first daily boundary after a round.
func nextDay(round uint64) uint64 { return satAdd(round-round%DayRounds, DayRounds) }

func (s *State) setSeat(place string, c Seat) {
	seats := maps.Clone(s.Seats)
	if seats == nil {
		seats = map[string]*Seat{}
	}
	seats[place] = &c
	s.Seats = seats
}

// maySit says whom a batch may seat now: a person with a vote and a bound person key, with a machine that has a seat key,
// who isn't out.
func (s *State) maySit() func(place string) bool {
	votes := s.votingPrincipals()
	return func(p string) bool {
		c, b := s.Seats[p], s.People[p]
		return c != nil && c.Key != "" && s.Round >= c.Out && b != nil && b.Key != "" && votes[p]
	}
}

// settleSeats makes the changes of the seats that the batch brings, after everything else in it, and says whether it
// changes them or a seat's key. With that its epoch ends, as it does where its steps passed a daily boundary (day). It
// refuses a batch whose notes say what they may not, or leave out a return that is due, and returns the notes.
func (s *State) settleSeats(b Batch, day bool) (n SeatNotes, moved bool, err error) {
	may, stepped := s.maySit(), len(b.Steps) > 0
	n = b.Notes
	before := s.SeatHolders()
	free := len(before) <= manySeats || stepped && s.Round >= satAdd(s.Epoch.Changed, seatChangeGap)
	if b.Draft {
		n = s.draftNotes(n, may, stepped, free)
	}
	if err := s.checkNotes(n, stepped, may); err != nil {
		return n, false, err
	}
	if !free && len(n.Silent)+len(n.Idle)+len(n.Back) > 0 {
		return n, false, fmt.Errorf("above %d seats two changes of them are %d rounds apart, and need a step", manySeats,
			seatChangeGap)
	}
	if free && stepped {
		for _, p := range b.Due.Back {
			if s.returns(p, may, b.Due.Ready) && !slices.Contains(n.Back, p) {
				return n, false, fmt.Errorf("the batch leaves out the return of %s, which was due", p)
			}
		}
	}
	var next map[string]bool
	fill := func() {
		next = map[string]bool{}
		for _, h := range before {
			gone := slices.Contains(n.Silent, h.Place) || slices.Contains(n.Idle, h.Place)
			if !free || may(h.Place) && !s.Seats[h.Place].Leaving && !gone {
				next[h.Place] = true
			}
		}
		for _, p := range n.Back {
			next[p] = true
		}
	}
	fill()
	least := s.Fewest()
	if len(next) < least && b.Draft {
		n.Silent, n.Idle = nil, nil
		fill()
	}
	if len(next) < least { // those who go by the log wait until others are there
		if len(n.Silent)+len(n.Idle) > 0 {
			return n, false, fmt.Errorf("the swarm goes on with no fewer than %d seats", s.fewestSeats())
		}
		for _, h := range before {
			next[h.Place] = true
		}
	}

	seats := maps.Clone(s.Seats)
	changed, rekeyed := len(next) != len(before), false
	for _, p := range slices.Sorted(maps.Keys(seats)) {
		c := *seats[p]
		was := c
		if c.Lost && s.Round >= c.Out {
			c.Lost = false
		}
		switch {
		case next[p]:
			c.Seated, c.Signs, c.Went = true, "", false
			if !c.emptied() {
				c.Signs = c.Key
			}
			if !was.Seated {
				c.ReadyDue = 0
			}
			rekeyed = rekeyed || c.Signs != was.Signs
		case was.Seated:
			c.Went = was.Leaving && may(p) && !slices.Contains(n.Silent, p) && !slices.Contains(n.Idle, p)
			c.Seated, c.Signs, c.Leaving = false, "", false
			if slices.Contains(n.Idle, p) {
				c.idled(s)
			}
		}
		changed = changed || c.Seated != was.Seated
		if !c.equal(was) {
			seats[p] = &c
		}
	}
	if !changed && !rekeyed && !day {
		s.Seats = seats
		return n, false, nil
	}
	e := *s.Epoch
	e.Number, e.Most = e.Number+1, max(e.Most, len(next))
	if changed {
		e.Changed = s.Round
	}
	s.Seats, s.Epoch = seats, &e
	return n, changed || rekeyed, nil
}

// CountNotes leaves of notes what would count in a batch with a step to round, and nothing else in it.
func (s *State) CountNotes(n SeatNotes, round uint64) SeatNotes {
	may, held := s.maySit(), s.SeatHolders()
	n = s.draftNotes(n, may, true, len(held) <= manySeats || round >= satAdd(s.Epoch.Changed, seatChangeGap))
	left := len(n.Back)
	for _, h := range held {
		if may(h.Place) && !s.Seats[h.Place].Leaving && !slices.Contains(n.Silent, h.Place) && !slices.Contains(n.Idle, h.Place) {
			left++
		}
	}
	if left < s.Fewest() {
		n.Silent, n.Idle = nil, nil
	}
	return n
}

// Fewest is how many of the present seats have to stay, or be replaced: with fewer the swarm pauses.
func (s *State) Fewest() int { return min(s.fewestSeats(), len(s.SeatHolders())) }

// fewestSeats is the number below which the swarm pauses, whatever it has now.
func (s *State) fewestSeats() int {
	if m := s.SeatSettings().SeatsMin; s.Epoch.Most >= m {
		return m
	}
	return 1
}

// VotedFirst is who of these people has had a vote for longest. Those who got it in one round are in the order in which they
// joined, and whoever has none comes last.
func (s *State) VotedFirst(people []string) string {
	type since struct {
		none   bool
		round  uint64
		joined int64
		place  string
	}
	earlier := func(a, b since) int {
		if a.none != b.none {
			if a.none {
				return 1
			}
			return -1
		}
		return cmp.Or(cmp.Compare(a.round, b.round), cmp.Compare(a.joined, b.joined), cmp.Compare(a.place, b.place))
	}
	votes := map[string]since{}
	for _, p := range people {
		votes[p] = since{none: true, place: p}
	}
	for id, m := range s.Members {
		had, asked := votes[m.Principal]
		if v := (since{round: s.voterSince(m), joined: m.JoinedAt, place: m.Principal}); asked && s.isVoter(id, m) && earlier(v, had) < 0 {
			votes[m.Principal] = v
		}
	}
	if len(votes) == 0 {
		return ""
	}
	return slices.MinFunc(slices.Collect(maps.Values(votes)), earlier).place
}

// MayBeAlone says whether the swarm goes on with one seat. The log keeps only so many starts that no directory has seen.
func (s *State) MayBeAlone() bool { return s.fewestSeats() <= 1 && s.unseen() < unseenStarts }

// returns says whether someone without a seat may have one now, if ready names those who signed that they are ready.
func (s *State) returns(p string, may func(string) bool, ready []string) bool {
	c := s.Seats[p]
	return c != nil && !c.Seated && may(p) && (c.ReadyDue == 0 || slices.Contains(ready, p))
}

// draftNotes leaves of notes what a batch may say. free says that it may change who holds a seat.
func (s *State) draftNotes(n SeatNotes, may func(string) bool, stepped, free bool) (out SeatNotes) {
	if !stepped {
		return out
	}
	keep := func(l []string, ok func(p string) bool) (kept []string) {
		for _, p := range l {
			if s.Seats[p] != nil && ok(p) {
				kept = append(kept, p)
			}
		}
		return kept
	}
	out.KeyGone = keep(n.KeyGone, func(string) bool { return true })
	if free {
		out.Silent = keep(n.Silent, func(p string) bool { return s.Seats[p].Seated })
		out.Idle = keep(n.Idle, func(p string) bool { return s.Seats[p].Seated && !slices.Contains(out.Silent, p) })
		out.Back = keep(n.Back, func(p string) bool { return s.returns(p, may, n.Ready) })
		out.Ready = keep(n.Ready, func(p string) bool { return slices.Contains(out.Back, p) })
	}
	return out
}

// Spot is a person's place as others see it: the machine and the seat key that its next statements are held against.
type Spot struct {
	Place, Machine, Key string
	Signs               string // the key that counts for its seat, or ""
	Seated, May, Went   bool   // it has a seat, may have one, or left the one it had by itself
	ReadyDue            int64
}

// Spots are all places with a machine, ascending.
func (s *State) Spots() (out []Spot) {
	may := s.maySit()
	for _, p := range slices.Sorted(maps.Keys(s.Seats)) {
		if c := s.Seats[p]; c.Machine != "" || c.Seated {
			out = append(out, Spot{p, c.Machine, c.Key, c.Signs, c.Seated, may(p), c.Went, c.ReadyDue})
		}
	}
	return out
}

// GoOn begins another epoch with these seats, where the members of the one before went on without the rest. Whoever calls
// it has checked that they may. The others can come back as anyone can. Where all of them go on though some lost their
// records, keys holds the seat.key entries of those, which name the keys they sign with from now on. Then, and where
// one of two seats goes on alone, start says how. They take effect as in a batch, and nothing is added to the log of index entries. Whom that puts out goes.
func (s *State) GoOn(seats []string, keys []proto.Action, start *Went, index int64, roots Roots) (err error) {
	if s.Epoch == nil || len(seats)+len(keys) == 0 {
		return errors.New("nobody goes on")
	}
	s.begin()
	defer func() {
		if err != nil {
			s.rollback()
		}
	}()
	alone := start != nil && start.By != ""
	if alone && !s.MayBeAlone() {
		return errors.New("one seat may not go on alone now")
	}
	if least := s.Fewest(); len(keys) == 0 && len(seats) < least {
		return fmt.Errorf("the swarm goes on with no fewer than %d seats", least)
	}
	s.log = &finalLog{size: index, root: roots}
	goes := map[string]bool{}
	for _, p := range seats {
		goes[p] = true
	}
	for _, act := range keys {
		p, err := s.newKey(act)
		if err != nil {
			return fmt.Errorf("the new key of %s: %w", p, err)
		}
		c := *s.Seats[p]
		c.Signs = ""
		if goes[p] = !c.emptied(); goes[p] {
			c.Signs = c.Key
		}
		s.setSeat(p, c)
	}
	if start != nil {
		s.startsWith(*start)
	}
	all := maps.Clone(s.Seats)
	for p, ok := range goes {
		if c := all[p]; ok && (c == nil || !c.Seated || c.Signs == "") {
			return fmt.Errorf("%s has no seat to go on with", p)
		}
	}
	for p, was := range all {
		if was.Seated && !goes[p] {
			c := *was
			c.Seated, c.Signs, c.Leaving = false, "", false
			if alone && start.Idle {
				c.idled(s)
			}
			all[p] = &c
		}
	}
	e := *s.Epoch
	e.Number, e.Changed = e.Number+1, s.Round
	s.log, s.Seats, s.Epoch = nil, all, &e
	s.countSeated()
	s.startPlan()
	s.commit()
	return nil
}

// newKey applies a seat.key entry as if the present key of its place had been found silent. The only seat's person may name
// its machine and key anew this way, since nobody else could log that.
func (s *State) newKey(act proto.Action) (place string, err error) {
	var e seatEntry
	if act.Kind != seatKey && act.Kind != seatMachine {
		return "", fmt.Errorf("a %s names no new seat key", act.Kind)
	}
	if err := s.read(act, &e); err != nil {
		return "", err
	}
	if c := s.Seats[e.Place]; c == nil || !c.Seated {
		return e.Place, errors.New("the place has no seat")
	}
	some := len(s.SeatHolders()) > 1
	if act.Kind == seatMachine && some {
		return e.Place, errors.New("others have seats, and can log what a person signs")
	}
	s.keyGone, s.together = []string{e.Place}, some
	defer func() { s.keyGone, s.together = nil, false }()
	return s.seatEntry(act)
}

// NewKey is the place and the seat key that a seat.key entry names, if it would have an effect after this log of index
// entries once the present key is silent.
func (s *State) NewKey(act proto.Action, index int64, roots Roots) (place, key string, err error) {
	c := *s // it changes only the map of seats, and that by another
	c.log = &finalLog{size: index, root: roots}
	if place, err = c.newKey(act); err != nil {
		return place, "", err
	}
	return place, c.Seats[place].Key, nil
}

func (c Seat) equal(o Seat) bool {
	return c.Seated == o.Seated && c.Signs == o.Signs && c.Leaving == o.Leaving && c.Went == o.Went && c.Lost == o.Lost && c.Out == o.Out &&
		c.ReadyDue == o.ReadyDue && c.Idled == o.Idled
}

// checkNotes refuses notes in a batch without a step, which has no time to hold them against, out of order, about someone
// they can't be about, or that seat someone who may have no seat.
func (s *State) checkNotes(n SeatNotes, stepped bool, may func(string) bool) error {
	for _, l := range n.lists() {
		if len(l) > 0 && !stepped {
			return errors.New("a batch whose notes change the seats has a step")
		}
		for i, p := range l {
			if s.Seats[p] == nil || i > 0 && l[i-1] >= p {
				return fmt.Errorf("the notes name %s, which has no machine or is out of order", p)
			}
		}
	}
	for _, p := range slices.Concat(n.Silent, n.Idle) {
		if !s.Seats[p].Seated || slices.Contains(n.Silent, p) && slices.Contains(n.Idle, p) {
			return fmt.Errorf("the notes put out %s, which holds no seat or is named twice", p)
		}
	}
	for _, p := range n.Back {
		switch c := s.Seats[p]; {
		case c.Seated || !may(p):
			return fmt.Errorf("the notes seat %s, which has a seat or may have none now", p)
		case c.ReadyDue > 0 && !slices.Contains(n.Ready, p):
			return fmt.Errorf("%s lost its seat for doing none of its work, and hasn't signed that it is ready", p)
		}
	}
	for _, p := range n.Ready {
		if !slices.Contains(n.Back, p) {
			return fmt.Errorf("the notes call %s ready, and don't seat it", p)
		}
	}
	return nil
}
