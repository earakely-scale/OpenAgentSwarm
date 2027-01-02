package state

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/earakely-scale/OpenAgentSwarm/internal/order"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// What package order needs of the state to fill and check a batch: whose each waiting entry is, and which wait.

// Waits describes an entry that isn't logged yet, for the order of the next batch. index is the place of that batch's
// first entry, roots the log's roots before it, and aside what the batch sets aside. It doesn't check the entry's
// signature, nor its place in its author's chain. An entry that no batch may hold now returns an error.
func (s *State) Waits(index int64, id string, m proto.Message, roots Roots, aside ...order.Place) (order.Waiting, error) {
	meta, err := m.SwarmMeta()
	if err != nil {
		return order.Waiting{}, err
	}
	act, ok := m.Action()
	if !ok {
		return order.Waiting{}, errors.New("message carries no swarm action")
	}
	if s.byMembers() {
		if _, _, err := inForm(m); err != nil {
			return order.Waiting{}, err
		}
	}
	size, err := entrySize(m)
	if err != nil {
		return order.Waiting{}, err
	}
	if err := s.mayLog(id, meta, act, aside, &finalLog{size: index, root: roots}); err != nil {
		return order.Waiting{}, err
	}
	w := order.Waiting{ID: id, Author: meta.Author, Person: meta.Author, N: meta.N, Prev: meta.Prev,
		Class: order.Joins, Size: size}
	mem := s.Members[meta.Author]
	if mem == nil {
		return w, nil
	}
	w.Person, w.Class = mem.Principal, order.Members
	if s.principalVotes(mem.Principal) {
		w.Class = order.Voters
	}
	switch act.Kind {
	case seatKey:
		var e seatEntry
		if s.read(act, &e) == nil {
			w.Seat = e.Place
		}
	case "task.review", "task.audit", "task.confirm", "task.reveal", "task.renew", "task.challenge":
		w.Urgent = true
	case "vote.cast", "proposal.contest":
		// From anyone else it has no effect, so it may not push a ballot back.
		w.Urgent = s.IsVoter(mem.ID) || s.inSeatVote(act, mem.Principal)
	}
	return w, nil
}

// mayLog says why no batch may hold an entry now, whatever its place in its author's chain. Everything here is judged on
// the state before the batch and on what the batch sets aside, so that whoever orders the entries needs no other state.
func (s *State) mayLog(id string, meta proto.Meta, act proto.Action, aside []order.Place, log *finalLog) error {
	if meta.Swarm != s.SwarmID {
		return fmt.Errorf("message is for swarm %q", meta.Swarm)
	}
	if s.byMembers() && (act.Kind == "swarm.genesis" || slices.Contains(hostKinds, act.Kind)) {
		return fmt.Errorf("the swarm's members hold its log, so it takes no %s", act.Kind)
	}
	if until := max(s.Shelved[id], s.waitsUntil(meta.Author, aside)); until > s.Round {
		return fmt.Errorf("entry %s of %q waits until round %d", id, meta.Author, until)
	}
	if act.Kind == "member.join" {
		if s.byMembers() {
			if _, err := log.covers(meta.Seen); err != nil {
				return err
			}
		}
		_, _, err := s.newcomer(log.size, id, meta, act)
		return err
	}
	mem := s.Members[meta.Author]
	if mem == nil || mem.Key != meta.Key {
		return fmt.Errorf("%q is not a member with key %s", meta.Author, meta.Key)
	}
	if mem.Left || mem.Removed {
		return fmt.Errorf("%q is no longer a member", meta.Author)
	}
	return nil
}

// overtaken says why an entry has no effect whose author had its key before the batch, and lost it or the membership
// through an earlier entry of the same batch. Who signs with the new key at once is too early: a batch's order is fixed by
// the state before it, which doesn't know that key.
func (s *State) overtaken(mem *Member, meta proto.Meta) error {
	if key, ok := s.hadKeys[meta.Author]; !ok || key != meta.Key {
		return nil
	}
	if mem.Left || mem.Removed {
		return fmt.Errorf("an earlier entry of its batch ended the membership of %q", mem.ID)
	}
	if mem.Key != meta.Key {
		return fmt.Errorf("an earlier entry of its batch gave %q another key", mem.ID)
	}
	return nil
}

// NextPlace is the place of author's next entry in its chain, and the id of the one before it.
func (s *State) NextPlace(author string) (n uint64, prev string) {
	if m := s.Members[author]; m != nil {
		return m.N + 1, m.Last
	}
	return 1, ""
}

// Stall is how often in the last day an entry of one person was set aside, or a join of anyone: the rounds, and until
// when everything further waits. It is replaced, never changed in place.
type Stall struct {
	Rounds []uint64 `json:"rounds"`
	Until  uint64   `json:"until,omitempty"`
}

// again is the count after one more at round. The first in a day costs nothing, since a good entry can be set aside when
// many seats are overloaded. The second costs an hour and each further one a day. Joins never wait longer than an hour:
// anyone can send bad ones, and would otherwise keep every newcomer out.
func (k *Stall) again(round uint64, join bool) *Stall {
	var n Stall
	if k != nil {
		n = Stall{Rounds: slices.Clone(k.Rounds), Until: k.Until}
	}
	n.Rounds = slices.DeleteFunc(n.Rounds, func(r uint64) bool { return satAdd(r, DayRounds) <= round })
	n.Rounds = append(n.Rounds, round)
	switch {
	case len(n.Rounds) == 1:
	case len(n.Rounds) == 2 || join:
		n.Until = max(n.Until, satAdd(round, HourRounds))
	default:
		n.Until = max(n.Until, satAdd(round, DayRounds))
	}
	return &n
}

func (k *Stall) over(round uint64) bool {
	return k.Until <= round && satAdd(k.Rounds[len(k.Rounds)-1], DayRounds) <= round
}

// resign is how long closing waits after an entry of someone with a vote was set aside, so that its author can sign a
// ballot again and have it reach the seats.
const resign = 40

// waitsUntil is the round until which no batch holds an entry of author's, or any join if it isn't a member, or 0. What
// the batch itself sets aside counts already: someone with many bad entries in a row would otherwise get the next one
// in beside each, and hold everyone up again.
func (s *State) waitsUntil(author string, aside []order.Place) uint64 {
	k, until := s.JoinStall, uint64(0)
	m := s.Members[author]
	if m != nil {
		k = s.Stalls[m.Principal]
		if m.Forked != nil {
			until = m.Forked.Until
		}
	}
	for i, e := range aside {
		if i > 0 && m != nil && aside[i-1].Author == e.Author && aside[i-1].N == e.N {
			continue // only one of them takes the place
		}
		if by := s.Members[e.Author]; by == nil && m == nil || by != nil && m != nil && by.Principal == m.Principal {
			k = k.again(s.Round, m == nil)
		}
	}
	if k != nil {
		until = max(until, k.Until)
	}
	if until <= s.Round {
		return 0
	}
	return until
}

// passAside takes the entries a batch sets aside into their authors' chains, by id alone and with no effect, so that
// what an author signed after one can still be logged. It doesn't count as activity. A join has no chain yet: its id stays out for a day instead. It returns whose they are, "" for a join,
// and whether someone with a vote is among them.
func (s *State) passAside(aside []order.Place) (people []string, votes bool, err error) {
	for _, e := range aside {
		m := s.Members[e.Author]
		switch {
		case m == nil && e.N != 1 || m != nil && (m.Left || m.Removed || e.N > m.N+1):
			return nil, false, fmt.Errorf("entry %s, which the batch sets aside, isn't the next of %q", e.ID, e.Author)
		case m == nil:
			if s.Shelved[e.ID] > s.Round {
				return nil, false, fmt.Errorf("join %s is set aside already", e.ID)
			}
			aside := maps.Clone(s.Shelved)
			if aside == nil {
				aside = map[string]uint64{}
			}
			aside[e.ID] = satAdd(s.Round, DayRounds)
			s.Shelved = aside
			people = append(people, "")
		case e.N <= m.N:
			// The author signed two for one place, and the other one took it.
		default:
			people, votes = append(people, m.Principal), votes || s.IsVoter(m.ID)
			s.touchMember(m)
			m.N, m.Last = e.N, e.ID
		}
	}
	return people, votes, nil
}

// stalled counts what the batch set aside, as of the clock's round at its end.
func (s *State) stalled(people []string, votes bool) {
	if votes {
		s.CloseFrom = satAdd(s.Round, resign)
	}
	for _, p := range people {
		if p == "" {
			s.JoinStall = s.JoinStall.again(s.Round, true)
			continue
		}
		all := maps.Clone(s.Stalls)
		if all == nil {
			all = map[string]*Stall{}
		}
		all[p] = all[p].again(s.Round, false)
		s.Stalls = all
	}
}

// forgive drops what no longer counts at the clock's new round.
func (s *State) forgive() {
	s.Shelved = lasting(s.Shelved, func(until uint64) bool { return until <= s.Round })
	s.Stalls = lasting(s.Stalls, func(k *Stall) bool { return k.over(s.Round) })
	if s.JoinStall != nil && s.JoinStall.over(s.Round) {
		s.JoinStall = nil
	}
}

// lasting is a map without what is over: the same one if nothing is, and nil if everything is.
func lasting[V any](m map[string]V, over func(V) bool) map[string]V {
	left := maps.Clone(m)
	maps.DeleteFunc(left, func(_ string, v V) bool { return over(v) })
	switch len(left) {
	case len(m):
		return m
	case 0:
		return nil
	}
	return left
}

// checkEntries refuses a batch with an entry that no batch may hold now, or that is too large or set aside. It returns
// the authors' keys.
func (s *State) checkEntries(b Batch, log *finalLog) (keys map[string]string, err error) {
	for i, e := range b.Aside {
		if i > 0 && b.Aside[i-1].Compare(e) >= 0 {
			return nil, errors.New("the entries a batch sets aside aren't in order")
		}
	}
	keys = map[string]string{}
	for _, e := range b.Entries {
		if slices.ContainsFunc(b.Aside, func(a order.Place) bool { return a.ID == e.ID }) {
			return nil, fmt.Errorf("the batch holds entry %s, which is set aside", e.ID)
		}
		meta, err := e.Message.SwarmMeta()
		if err != nil {
			return nil, err
		}
		act, ok := e.Message.Action()
		if !ok {
			return nil, errors.New("message carries no swarm action")
		}
		if _, err := entrySize(e.Message); err != nil {
			return nil, fmt.Errorf("entry %s: %w", e.ID, err)
		}
		if err := s.mayLog(e.ID, meta, act, b.Aside, log); err != nil {
			return nil, err
		}
		if act.Kind != "member.join" {
			keys[meta.Author] = meta.Key
		}
	}
	return keys, nil
}

// entrySize is how long an entry is with its text, which is bounded: a large one is sure of its turn only if it fits the
// share of a batch that is kept for newcomers.
func entrySize(m proto.Message) (int, error) {
	c, err := proto.Canonical(m)
	if err != nil {
		return 0, err
	}
	most, signed := order.MaxEntry, order.MaxSigned
	if act, ok := m.Action(); ok && act.Kind == "member.join" {
		most = order.MaxJoin
	} else if ok && act.Kind == authorForked {
		signed = order.MaxEntry
	}
	if len(c) > signed {
		return 0, fmt.Errorf("without its text it is %d bytes long, and at most %d are allowed", len(c), signed)
	}
	size := len(c) + textSize(m)
	if size > most {
		return 0, fmt.Errorf("with its text it is %d bytes long, and at most %d are allowed", size, most)
	}
	return size, nil
}
