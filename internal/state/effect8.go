package state

import (
	"errors"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// Under rules 8 an entry is judged twice. It may be logged if it continues a current member's chain; what it does is
// up to every other rule. An entry those refuse stays in the log with no effect, and its author's chain still moves on,
// so one lost race doesn't break everything the author signed after it.

// ApplyLogged applies an entry of a batch. An entry that may not be logged returns an error, and the state is as it
// was, entry count included. One that may be logged but has no effect returns the reason in refused: its author's
// chain and the entry count advance, and nothing else changes, its author's last activity included.
func (s *State) ApplyLogged(index int64, id string, m proto.Message) (eff Effect, refused, err error) {
	s.admitted = false
	s.begin()
	var words error
	if s.byMembers() {
		s.text, words = inForm(m)
		defer func() { s.text = nil }()
	}
	eff, err = s.Apply(index, id, m)
	if words != nil {
		err = words
	}
	if err == nil {
		if s.byMembers() {
			renewed := ""
			if eff.Kind == "task.renew" {
				renewed = eff.Task
			}
			s.markFresh(renewed)
		}
		s.commit()
		return eff, nil, nil
	}
	admitted := s.admitted && !errors.Is(err, ErrNewerRules)
	s.rollback()
	if !admitted {
		return Effect{}, nil, err
	}
	meta, merr := m.SwarmMeta()
	if merr != nil {
		return Effect{}, nil, merr
	}
	s.begin()
	mem := s.Members[meta.Author]
	s.touchMember(mem)
	mem.N, mem.Last = meta.N, id
	s.Entries = index + 1
	s.commit()
	return Effect{Kind: eff.Kind, Author: eff.Author, To: eff.To, Thread: eff.Thread}, err, nil
}
