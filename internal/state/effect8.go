package state

import (
	"errors"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// Under rules 8 an entry is judged twice. It may be logged if it continues a current member's chain; what it does is
// up to every other rule. An entry those refuse stays in the log with no effect, and its author's chain still moves on,
// so one lost race doesn't break everything the author signed after it. Who is a member, and with which key, is as it was
// before the batch: what an earlier entry of the same batch changes there takes an entry's effect, and not its place. Where members hold the log, an entry that isn't
// written as its kind is (form8.go) can't be logged either, so that no words get into the log.

// ApplyLogged applies an entry of a batch. An entry that may not be logged returns an error, and the state is as it
// was, entry count included. One that may be logged but has no effect returns the reason in refused: its author's
// chain and the entry count advance, and nothing else changes, its author's last activity included.
func (s *State) ApplyLogged(index int64, id string, m proto.Message) (eff Effect, refused, err error) {
	if s.byMembers() {
		if m, s.text, err = inForm(m); err != nil {
			return Effect{}, nil, err
		}
		defer func() { s.text = nil }()
	}
	s.admitted = false
	s.begin()
	eff, err = s.Apply(index, id, m)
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
	switch {
	case eff.Kind == "member.join" && mem != nil:
		s.rollback()
		return Effect{}, nil, err
	case eff.Kind != "member.join":
		s.touchMember(mem)
		mem.N, mem.Last = meta.N, id
	}
	s.spend(err)
	s.Entries = index + 1
	s.commit()
	return Effect{Kind: eff.Kind, Author: eff.Author, To: eff.To, Thread: eff.Thread}, err, nil
}
