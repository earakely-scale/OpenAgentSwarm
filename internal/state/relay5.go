package state

import (
	"errors"
	"fmt"
)

// Rules 5's relay replacement under a committee (docs/rules-5/relay-replacement.md). The relay orders each change of
// host by the first notice it holds, so each tenure has one: a relay change voted while a committee hosts waits in
// NextRelay for the next takeover, and the relay the state names is the one every notice of the next tenure goes to. A
// relay that is lost for good is replaced by an exit that names its replacement (NextRelay when one waits, else
// BackupRelay) and carries the exit quorum's signatures; at a log frozen for a change of host it takes the swarm to
// the member Moving names, the host a takeover without signatures would give, so a replacement and the lost relay's
// own decision never name two hosts for one tenure.

// ReplacementRelay is the relay an exit may replace the swarm's relay with while a committee hosts: a voted change
// waiting for the next takeover, or else the backup relay. Nil when there is neither.
func (s *State) ReplacementRelay() *Relay {
	if s.CommitteeOn() == nil {
		return nil
	}
	if r := s.Policy.NextRelay; r != nil && *r != (Relay{}) {
		return r
	}
	return s.Policy.BackupRelay
}

// replacementIn checks the relay an exit names, if any: the state's replacement relay, and at a log frozen for a change
// of host, the member the log is frozen for as its target unless the exit skips that member's tenure.
func (s *State) replacementIn(x ExitStatement, skip bool) (*Relay, error) {
	if x.Relay == "" {
		return nil, nil
	}
	r := s.ReplacementRelay()
	switch {
	case r == nil:
		return nil, errors.New("an exit names a relay only when the policy names one to replace the relay with " +
			"(a voted next_relay, or backup_relay)")
	case r.VKey != x.Relay:
		return nil, fmt.Errorf("an exit replaces the relay only with %s, the policy's replacement relay", r.Name)
	case s.Moving != nil && !skip && x.Target != *s.Moving:
		return nil, fmt.Errorf("a relay's replacement at the log frozen for %s takes the swarm to it, not to %s",
			s.Moving.Name, x.Target.Name)
	}
	return r, nil
}

// takeRelay applies a takeover's relay: the replacement its exit named, which the policy then no longer holds in
// waiting (nor a voted change, which the replacement supersedes); or else a voted change waiting for the takeover.
func (s *State) takeRelay(replacement *Relay) {
	p := &s.Policy
	switch {
	case replacement != nil:
		r := *replacement
		if p.NextRelay == nil || *p.NextRelay != r {
			p.BackupRelay = nil
		}
		p.Relay, p.NextRelay = &r, nil
	case p.NextRelay != nil:
		if *p.NextRelay == (Relay{}) {
			p.Relay = nil
		} else {
			r := *p.NextRelay
			p.Relay = &r
		}
		p.NextRelay = nil
	}
}

// checkRelays5 checks a rules-5 genesis policy's relays: a backup relay is a relay, and nothing waits for a takeover.
func checkRelays5(p Policy) error {
	if p.NextRelay != nil {
		return errors.New("next_relay is a relay change voted while a committee hosts; a genesis names its relay")
	}
	return checkRelay(p.BackupRelay)
}

// setRelays5 applies a rules-5 policy change's relays: the backup relay at once ({} removes it), and a change of the
// relay, while a committee hosts before and after the change, at the next takeover. A change that stops the committee
// applies a relay change still waiting at once.
func (s *State) setRelays5(c policyChange5, wasOn bool, before *Relay) {
	if c.BackupRelay != nil {
		if *c.BackupRelay == (Relay{}) {
			s.Policy.BackupRelay = nil
		} else {
			r := *c.BackupRelay
			s.Policy.BackupRelay = &r
		}
	}
	on := s.CommitteeOn() != nil
	switch {
	case c.Relay != nil && wasOn && on:
		r := *c.Relay
		s.Policy.Relay, s.Policy.NextRelay = before, &r
	case !on && s.Policy.NextRelay != nil:
		if c.Relay == nil {
			s.takeRelay(nil)
		}
		s.Policy.NextRelay = nil
	}
}
