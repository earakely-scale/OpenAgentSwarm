package state

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/earakely-scale/OpenAgentSwarm/internal/order"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// What package order needs of the state to fill and check a batch: whose each waiting entry is, and which are set aside.

// Waits describes an entry that isn't logged yet, for the order of the next batch. It doesn't check its signature, and
// the caller adds its size. An entry whose author couldn't log it now returns an error.
func (s *State) Waits(id string, m proto.Message) (order.Waiting, error) {
	meta, err := m.SwarmMeta()
	if err != nil {
		return order.Waiting{}, err
	}
	act, ok := m.Action()
	if !ok {
		return order.Waiting{}, errors.New("message carries no swarm action")
	}
	w := order.Waiting{ID: id, Author: meta.Author, Person: meta.Author, N: meta.N, Class: order.Joins}
	mem := s.Members[meta.Author]
	if mem == nil {
		if act.Kind != "member.join" && meta.N == 1 {
			return order.Waiting{}, fmt.Errorf("%q is not a member", meta.Author)
		}
		return w, nil
	}
	if mem.Left || mem.Removed {
		return order.Waiting{}, fmt.Errorf("%q is no longer a member", meta.Author)
	}
	w.Person, w.Class = mem.Principal, order.Members
	if s.principalVotes(mem.Principal) {
		w.Class = order.Voters
	}
	switch act.Kind {
	case "task.review", "task.audit", "task.confirm", "task.reveal", "task.renew", "task.challenge":
		w.Urgent = true
	case "vote.cast", "proposal.contest":
		// From anyone else it has no effect, so it may not push a ballot back.
		w.Urgent = s.IsVoter(mem.ID)
	}
	return w, nil
}

// NextN is the place of author's next entry in its chain.
func (s *State) NextN(author string) uint64 {
	if m := s.Members[author]; m != nil {
		return m.N + 1
	}
	return 1
}

// shelve keeps ids out of batches for a day from the clock's round now.
func (s *State) shelve(ids []string) {
	if len(ids) == 0 {
		return
	}
	aside := maps.Clone(s.Shelved)
	if aside == nil {
		aside = map[string]uint64{}
	}
	for _, id := range ids {
		aside[id] = satAdd(s.Round, DayRounds)
	}
	s.Shelved = aside
}

// unshelve lets entries back in whose day is over.
func (s *State) unshelve() {
	over := func(_ string, until uint64) bool { return s.Round >= until }
	for id, until := range s.Shelved {
		if over(id, until) {
			aside := maps.Clone(s.Shelved)
			maps.DeleteFunc(aside, over)
			if len(aside) == 0 {
				aside = nil
			}
			s.Shelved = aside
			return
		}
	}
}

// checkAside refuses a batch that holds an entry set aside, before it or by it.
func (s *State) checkAside(b Batch) error {
	if !slices.IsSorted(b.Aside) || len(slices.Compact(slices.Clone(b.Aside))) != len(b.Aside) {
		return errors.New("the entries a batch sets aside aren't in order")
	}
	for _, id := range b.Aside {
		if s.Shelved[id] != 0 {
			return fmt.Errorf("entry %s is set aside already", id)
		}
	}
	for _, e := range b.Entries {
		if s.Shelved[e.ID] != 0 || slices.Contains(b.Aside, e.ID) {
			return fmt.Errorf("the batch holds entry %s, which is set aside", e.ID)
		}
	}
	return nil
}
