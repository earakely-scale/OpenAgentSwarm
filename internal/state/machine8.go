package state

import (
	"errors"
	"fmt"
	"slices"

	"github.com/earakely-scale/OpenAgentSwarm/internal/person"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// Under rules 8 the log says which machines speak for an agent. Each has a network key of its own, which ties it to one
// agent for good: one that was tied, to any agent, is never tied again. What an agent signs can tie a machine, so the
// program that holds its key asks the owner first. A machine no longer speaks for an agent that left, was removed or has a
// new key.
const memberMachine = "member.machine"

const maxMachines = 8 // of one agent at a time

// MachineStatement is what a machine's network key signs to speak for an agent, so that nobody can name another's. It
// counts for the agent's present key only.
func MachineStatement(swarm, agent, key, networkKey string) []byte {
	return append([]byte("oas8/member.machine\n"), mustCanonical(struct {
		Swarm      string `json:"swarm"`
		Agent      string `json:"agent"`
		Key        string `json:"key"`
		NetworkKey string `json:"network_key"`
	}{swarm, agent, key, networkKey})...)
}

// newMachine is the machine that a member.machine names, or the first one of a member.join or a member.key_rotate.
type newMachine struct {
	Key string `json:"network_key"`
	Sig string `json:"network_sig"` // the network key's, in hex
}

// checkMachine refuses a machine that can't be tied to an agent with this key.
func (s *State) checkMachine(agent, key string, m newMachine) error {
	if m.Key == key {
		return errors.New("network_key: it is the agent's own key")
	}
	if err := s.seatKeyFree("", m.Key); err != nil {
		return fmt.Errorf("network_key: %w", err)
	}
	if err := keySigned(m.Key, MachineStatement(s.SwarmID, agent, key, m.Key), m.Sig); err != nil {
		return fmt.Errorf("network_sig: %w", err)
	}
	return nil
}

// firstMachine is the machine that a member.join or member.key_rotate carries for an agent with this key, checked, or
// one without a key.
func (s *State) firstMachine(act proto.Action, agent, key string) (m newMachine, err error) {
	if s.RulesIn() < 8 {
		return m, nil
	}
	if err := s.read(act, &m); err != nil || m == (newMachine{}) {
		return m, err
	}
	return m, s.checkMachine(agent, key, m)
}

// onlyMachine makes m the one machine of mem, which has been touched, or leaves it without any.
func (s *State) onlyMachine(mem *Member, m newMachine) {
	mem.Machines, mem.Inbox = nil, m.Key
	if m.Key != "" {
		mem.Machines = []string{m.Key}
		s.insertKey(m.Key, mem.ID)
	}
}

// machine applies a member.machine: its author gets another machine, drops one, or has another take its messages.
func (s *State) machine(mem *Member, act proto.Action) (string, error) {
	var r struct {
		newMachine
		Inbox bool `json:"inbox"`
		Drop  bool `json:"drop"`
	}
	if err := s.read(act, &r); err != nil {
		return "", err
	}
	has := slices.Contains(mem.Machines, r.Key)
	switch {
	case r.Drop && (r.Inbox || r.Sig != ""):
		return r.Key, errors.New("a machine is dropped with its network_key alone")
	case r.Drop && !has:
		return r.Key, fmt.Errorf("it is no machine of %s", mem.ID)
	case r.Drop && r.Key == mem.Inbox && len(mem.Machines) > 1:
		return r.Key, errors.New("it takes the agent's messages: another machine must do so first")
	case r.Drop:
		s.touchMember(mem)
		mem.Machines = slices.DeleteFunc(slices.Clone(mem.Machines), func(k string) bool { return k == r.Key })
		if len(mem.Machines) == 0 {
			mem.Machines, mem.Inbox = nil, ""
		}
		return r.Key, nil
	case has && (!r.Inbox || r.Key == mem.Inbox || r.Sig != ""):
		return r.Key, fmt.Errorf("it is a machine of %s already", mem.ID)
	case !has && len(mem.Machines) >= maxMachines:
		return r.Key, fmt.Errorf("%s has %d machines, the most at a time", mem.ID, maxMachines)
	case !has:
		if err := s.checkMachine(mem.ID, mem.Key, r.newMachine); err != nil {
			return r.Key, err
		}
	}
	s.touchMember(mem)
	if !has {
		mem.Machines = append(slices.Clip(mem.Machines), r.Key)
		s.insertKey(r.Key, mem.ID)
	}
	if r.Inbox || mem.Inbox == "" {
		mem.Inbox = r.Key
	}
	return r.Key, nil
}

// personSigned8 is the signature of an agent's person in an entry, and the final head that the person knew, where members
// hold the log: what a person signed for one log doesn't count in another that grew apart from it.
type personSigned8 struct {
	Sig  string `json:"person_sig"`
	Seen string `json:"seen"`
}

// signedFor refuses a statement about m that its person didn't sign, or signed for another log.
func (s *State) signedFor(m *Member, st person.Statement, sig string) error {
	b := s.People[m.Principal]
	if b == nil || b.Key == "" {
		return fmt.Errorf("person_sig: %s has no person key bound", m.Principal)
	}
	if s.byMembers() {
		if _, err := s.log.covers(st.Seen); err != nil {
			return fmt.Errorf("person_sig: %w", err)
		}
	}
	k, err := person.ParseKey(b.Key)
	if err != nil {
		return err
	}
	if err := person.VerifyBase64(k, st.Bytes(), sig); err != nil {
		return fmt.Errorf("person_sig: %w", err)
	}
	return nil
}

// checkRetake refuses a member.key_rotate that another member sends for target unless target's person signed it. Whoever
// has an agent's key can change it, so this is how its person takes the agent back. It counts once by a number of its own,
// and not by the key that it replaces, which a thief could change each time before it is logged.
func (s *State) checkRetake(target *Member, key, networkKey string, by personSigned8) error {
	return s.signedFor(target, person.RotationStatement(s.SwarmID, target.Principal, target.ID, target.Retaken+1, key,
		networkKey, by.Seen), by.Sig)
}

// checkLeave refuses a member.leave under rules 8 without the signature of the agent's person, if that has a key. Nobody
// can take back an agent that left, so a thief with its key mustn't be able to.
func (s *State) checkLeave(mem *Member, act proto.Action) error {
	b := s.People[mem.Principal]
	if s.RulesIn() < 8 || b == nil || b.Key == "" {
		return nil
	}
	var by personSigned8
	if err := s.read(act, &by); err != nil {
		return err
	}
	return s.signedFor(mem, person.LeaveStatement(s.SwarmID, mem.Principal, mem.ID, mem.Retaken+1, by.Seen), by.Sig)
}
