package state

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/mod/sumdb/note"

	"github.com/earakely-scale/OpenAgentSwarm/internal/agree"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// Where the network is cut between the only two seats, each may go on alone, and then the swarm has two logs. What the
// members' software does with two logs is in package agree. The state keeps what each log says of itself: when a seat went
// on alone, whether that can still be undone, and that the log was given up for another, after which nothing comes.

const (
	logSeen = "log.seen" // brings a directory's receipt for a start
	logDrop = "log.drop" // tells newcomers which other log the members dropped; the rules don't read it
	logEnd  = "log.end"  // gives this log up, as an entry or as the change of a seat vote

	// unseenStarts is how many starts may come one after the other without a receipt. After that no seat goes on alone until
	// the log has one. A receipt for a later start covers those before it.
	unseenStarts = 8
)

// LoneStart is a start of one of two seats that went on alone. It is replaced, never changed in place.
type LoneStart struct {
	Epoch uint64 `json:"epoch"` // the one that begins with it
	ID    string `json:"id"`
	Round uint64 `json:"round"` // the newest that the seat had then
	// Directories are those that count for it: the log's before it.
	Directories []Directory `json:"directories,omitempty"`
	// Seen is the round at which one of them first saw it.
	Seen uint64 `json:"seen,omitempty"`
}

// EpochStart is a start with which one of two seats went on alone, or that all seats signed since a record was lost. The log
// keeps them all: a log can be given up at any age.
type EpochStart struct {
	Epoch uint64 `json:"epoch"`
	// From is the epoch in which it was signed. That isn't always the one before: where a batch had ended that one already, the
	// next was left out.
	From uint64 `json:"from"`
	ID   string `json:"id"`
	// After is the batch that it goes on from, which another log that parted there has too.
	After string `json:"after"`
	// By is who went on alone, or nobody, and First which of the two seats there were had a vote before the other.
	By    string `json:"by,omitempty"`
	First string `json:"first,omitempty"`
}

// claim is how good the log's claim to stay is that began an epoch with a start by someone, or by nobody alone: less is
// better. It is the rule of package agree for two logs, as far as one of them can tell.
func (e EpochStart) claim(by string) int {
	switch by {
	case e.First:
		return 0
	case "":
		return 1
	}
	return 2
}

// LogEnd says for which log this one was given up. Since is the epoch after the one in which the two went different ways, and
// Before the newest start that both have. Own is the start that this log's seats signed then, and Start the kept one's, in full,
// if they signed one. Kept and Last are the newest batch of each, as of when this log's people
// decided. Until anything else is logged after the two parted, both logs could take the entry, and the one it isn't meant for
// has to refuse it.
type LogEnd struct {
	Since  uint64 `json:"since"`
	Before string `json:"before"`
	Own    string `json:"own"`
	Start  string `json:"start"`
	Kept   string `json:"kept"`
	Last   string `json:"last"`
}

// Went is a start that a log keeps: who went on alone, the newest round they had, and whether the other answered and did none
// of its work, rather than being silent. Without By everyone goes on, since a record was lost.
type Went struct {
	From      uint64 // the epoch in which they signed it
	ID, After string
	By        string
	Round     uint64
	Idle      bool
}

// startsWith notes the start of the next epoch.
func (s *State) startsWith(w Went) {
	e := EpochStart{Epoch: s.Epoch.Number + 1, From: w.From, ID: w.ID, After: w.After, By: w.By}
	if had := s.seatsIn(w.From); len(had) == 2 {
		e.First = s.VotedFirst(had)
	}
	s.Alone = append(slices.Clone(s.Alone), e)
	if w.By == "" {
		return
	}
	l := LoneStart{Epoch: e.Epoch, ID: w.ID, Round: w.Round}
	if s.Founding != nil {
		l.Directories = s.Founding.Directories
	}
	s.Starts = append(slices.Clone(s.Starts), l)
}

// seatsIn is who had a seat in the newest epoch in which anyone signed. Whoever got one in its last batch signs only in the next.
func (s *State) seatsIn(epoch uint64) (out []string) {
	if out = s.heldSince(epoch); len(out) > 0 {
		return out
	}
	for _, h := range s.SeatHolders() { // no batch came in it
		out = append(out, h.Place)
	}
	return out
}

// unseen is how many starts came after the newest that a directory saw.
func (s *State) unseen() (n int) {
	for _, l := range slices.Backward(s.Starts) {
		if l.Seen > 0 {
			break
		}
		n++
	}
	return n
}

// Settled says whether the start with which an epoch of this log began can't be undone any more by itself.
func (s *State) Settled(epoch uint64) bool { return epoch <= s.SettledTo }

// settleStarts settles what a directory saw a day ago, and all before it, which it covers.
func (s *State) settleStarts() {
	for _, l := range s.Starts {
		if l.Seen > 0 && s.Round >= satAdd(l.Seen, DayRounds) {
			s.SettledTo = max(s.SettledTo, l.Epoch)
		}
	}
	s.Starts = slices.DeleteFunc(slices.Clone(s.Starts), func(l LoneStart) bool { return s.Settled(l.Epoch) })
	if len(s.Starts) == 0 {
		s.Starts = nil
	}
}

// seen takes a directory's receipt for a start. Anyone may send one, and the earliest counts, so that nobody can put the day
// off with a receipt of a later round.
func (s *State) seen(act proto.Action) (string, error) {
	var e struct {
		Receipt string `json:"receipt"`
	}
	if err := s.read(act, &e); err != nil {
		return "", err
	}
	for i, l := range s.Starts {
		r, err := ReadSeen(l.Directories, s.SwarmID, e.Receipt)
		if err != nil || r.ID != l.ID {
			continue
		}
		if r.Round < l.Round {
			return "", errors.New("the receipt is older than the start that it names")
		}
		if l.Seen > 0 && r.Round >= l.Seen {
			return "", fmt.Errorf("the log has a receipt from round %d", l.Seen)
		}
		s.Starts = slices.Clone(s.Starts)
		s.Starts[i].Seen = r.Round
		return fmt.Sprintf("%s saw at round %d that the log went on with one seat", r.Directory, r.Round), nil
	}
	return "", errors.New("no start that can still be undone has this receipt from a directory that counts for it")
}

// SeenReceipt is a directory's word for when it first saw a start or a batch of a swarm.
type SeenReceipt struct {
	Directory, What, ID string
	Round               uint64
}

// SeenText is what a directory signs, as a signed note.
func SeenText(directory, swarm, what, id string, round uint64) string {
	return fmt.Sprintf("%s/seen receipt\nswarm %s\n%s %s\nround %d\n", directory, swarm, what, id, round)
}

// ReadSeen checks a receipt by one of the directories.
func ReadSeen(from []Directory, swarm, signed string) (SeenReceipt, error) {
	for _, d := range from {
		v, err := note.NewVerifier(d.VKey)
		if err != nil {
			return SeenReceipt{}, err
		}
		n, err := note.Open([]byte(signed), note.VerifierList(v))
		if err != nil {
			continue
		}
		rest, _ := strings.CutPrefix(n.Text, fmt.Sprintf("%s/seen receipt\nswarm %s\n", d.Name, swarm))
		named, at, _ := strings.Cut(rest, "\nround ")
		what, id, _ := strings.Cut(named, " ")
		round, err := strconv.ParseUint(strings.TrimSuffix(at, "\n"), 10, 64)
		if err != nil || what != "start" && what != "batch" || !aBareHash(id) || SeenText(d.Name, swarm, what, id, round) != n.Text {
			return SeenReceipt{}, errors.New("the receipt isn't one for this swarm")
		}
		return SeenReceipt{d.Name, what, id, round}, nil
	}
	return SeenReceipt{}, errors.New("no directory that counts signed the receipt")
}

// holdSeats notes who holds the seats as a batch is ordered, which takes their signatures. Whoever lost a seat before any
// batch of an epoch came never held one in it.
func (s *State) holdSeats() {
	var seats map[string]*Seat
	for _, h := range s.SeatHolders() {
		if c := *s.Seats[h.Place]; c.Held < s.Epoch.Number {
			if seats == nil {
				seats = maps.Clone(s.Seats)
			}
			c.Held = s.Epoch.Number
			seats[h.Place] = &c
		}
	}
	if seats != nil {
		s.Seats = seats
	}
}

// heldSince is who held a seat while anything was ordered since an epoch began, sorted.
func (s *State) heldSince(epoch uint64) (out []string) {
	for _, p := range slices.Sorted(maps.Keys(s.Seats)) {
		if s.Seats[p].Held >= epoch {
			out = append(out, p)
		}
	}
	return out
}

func (e LogEnd) check(s *State) error {
	if e.Since < 2 || e.Since > s.Epoch.Number+1 {
		return fmt.Errorf("the log never had an epoch %d to go its own way from", e.Since-1)
	}
	var start agree.Onward
	id := ""
	if e.Start != "" {
		var err error
		if start, err = agree.ReadOnward(e.Start); err != nil {
			return err
		}
		if start.Swarm != s.SwarmID || start.Number+1 != e.Since {
			return fmt.Errorf("the other log's start isn't one of this swarm's epoch %d", e.Since)
		}
		id = start.ID().String()
	}
	var own, before, last EpochStart
	for _, x := range s.Alone {
		switch {
		case x.ID == id:
			return errors.New("this is the log that is kept, and another one is given up for it")
		case x.From+1 == e.Since:
			own = x
		case x.From+1 < e.Since:
			before = x
		}
		if x.Epoch+1 == e.Since {
			last = x
		}
	}
	if own.ID != e.Own {
		return fmt.Errorf("another log is given up: after epoch %d this one went on with %q", e.Since-1, own.ID)
	}
	if before.ID != e.Before || e.Start != "" && last.ID != "" && last.ID != start.Start.String() {
		return fmt.Errorf("another log is given up: this one parted from the other before epoch %d", e.Since-1)
	}
	if e.Own == "" && e.Start == "" {
		return errors.New("nothing says which of the two logs is given up, since neither went on with a start")
	}
	if e.Kept == e.Last || e.Kept == own.After || e.Start != "" && e.Kept == start.Batch.String() {
		return errors.New("the kept log has no batch yet since the two parted: this log has the one named as its newest too")
	}
	// Of its own release a log knows nothing, and of another's it takes the entry's word. So members' software looks at both.
	if own.First != "" && own.claim(own.By) < own.claim(soleOf(start)) {
		return errors.New("this is the log that is kept: the other one's claim to stay isn't as good")
	}
	return nil
}

// soleOf is who went on alone with a start, or nobody.
func soleOf(o agree.Onward) string {
	if o.Alone == nil {
		return ""
	}
	return o.Seats[0].Person
}

func parseLogEnd(value string) (e LogEnd, err error) {
	if err = readValue(value, &e); err != nil {
		return e, fmt.Errorf("a %s names where the logs parted and the newest batch of each: %w", logEnd, err)
	}
	return e, nil
}

// endValue says whether a value is the one way to write a LogEnd.
func endValue(v any) bool {
	value, ok := v.(string)
	if !ok {
		return false
	}
	o, err := once([]byte(value))
	return err == nil && len(o) == len(endForm) && endForm.misfit(o) == ""
}

var endForm = fields{"since": aNumber, "before": anOwnStart, "own": anOwnStart, "start": aStart, "kept": aBareHash, "last": aBareHash}

// aStart is none, or the one way to write a start of one seat alone or of everyone.
func aStart(v any) bool {
	text, ok := v.(string)
	if !ok || text == "" {
		return ok
	}
	_, err := agree.ReadOnward(text)
	return err == nil
}

func (e LogEnd) value() string { return string(mustCanonical(e)) }

// EndSigStatement is what the only person who held a seat since the logs parted signs to give this log up.
func (s *State) EndSigStatement(principal string, e LogEnd, seen string, round uint64) person.Statement {
	return person.Statement{Kind: logEnd, Swarm: s.SwarmID, Rules: person.StatementRules, Principal: principal, Value: e.value(), Seen: seen, Round: round}
}

// endsLog gives the log up at once, if nobody but the author's person held a seat since it went its own way. Otherwise one
// stolen key could give up a log that many rely on, so that takes their vote.
func (s *State) endsLog(mem *Member, act proto.Action) (string, error) {
	var e LogEnd
	if err := s.read(act, &e); err != nil {
		return "", err
	}
	if err := e.check(s); err != nil {
		return "", err
	}
	ps, err := s.personSigOf(act)
	if err != nil {
		return "", err
	}
	if ps == nil {
		return "", errors.New("a log is given up only with a person's signature (person_sig)")
	}
	if held := s.heldSince(min(e.Since, s.Epoch.Number)); !slices.Equal(held, []string{mem.Principal}) {
		return "", fmt.Errorf("%d people held a seat since the log went its own way, so those who did decide with a proposal of a %s", len(held), logEnd)
	}
	if err := s.personKnew(ps.Seen, nil); err != nil {
		return "", err
	}
	if _, err := s.personSigned(mem, s.EndSigStatement(mem.Principal, e, ps.Seen, ps.Round), ps); err != nil {
		return "", err
	}
	s.GivenUp = &e
	return "the log is given up for the one that is kept", nil
}

var errGivenUp = errors.New("the log was given up for another, and nothing comes after that")
