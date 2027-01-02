package state

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// Rules 5's rotating host committee (docs/rules-5/host-committee.md): the policy's standbys lead in turn, one drand
// epoch each, round robin. A host's term ends at the first boundary after its term's epoch that another member leads;
// no tick reaches it, and epoch.end there freezes the log for that member, whose host.exit takes it over without
// signatures, as a passed host.move's does.

// Committee makes the policy's standbys a committee that hosts in turn; each field 0 or absent for its default.
type Committee struct {
	EpochRounds   uint64 `json:"epoch_rounds,omitempty"`
	HandoffRounds uint64 `json:"handoff_rounds,omitempty"`
}

// Handoff is what an epoch.end froze the log for: the drand round it named and the key of the host whose term it
// ended. Moving names the member that takes over.
type Handoff struct {
	Round uint64 `json:"round"`
	From  string `json:"from"`
}

const (
	DefaultEpochRounds   = HourRounds
	DefaultHandoffRounds = 200
	minEpochRounds       = 20
	maxEpochRounds       = WeekRounds
	// MinCommittee is how many standbys a committee needs: with one, a single host would lead every epoch.
	MinCommittee = 2
)

func (c Committee) check() error {
	if c.EpochRounds != 0 && (c.EpochRounds < minEpochRounds || c.EpochRounds > maxEpochRounds) {
		return fmt.Errorf("a committee's epoch_rounds is %d to %d", minEpochRounds, maxEpochRounds)
	}
	if c.HandoffRounds > c.Epoch() {
		return errors.New("a committee's handoff_rounds is 1 to its epoch_rounds")
	}
	return nil
}

// Epoch is the committee's epoch length in rounds.
func (c Committee) Epoch() uint64 { return orDefault(c.EpochRounds, DefaultEpochRounds) }

// Handoff is how long, in rounds, a bridge waits on a term's end or a handoff before it counts the host failed: never
// more than an epoch.
func (c Committee) Handoff() uint64 {
	return orDefault(c.HandoffRounds, min(DefaultHandoffRounds, c.Epoch()))
}

// CommitteeOn is the swarm's committee while one hosts it: rules 5, a policy that sets one and at least two standbys.
func (s *State) CommitteeOn() *Committee {
	if s.RulesIn() < 5 || s.Policy.Committee == nil || len(s.Policy.Standbys) < MinCommittee {
		return nil
	}
	return s.Policy.Committee
}

// EpochOf is the committee epoch a round falls in.
func (s *State) EpochOf(round uint64) uint64 {
	if c := s.CommitteeOn(); c != nil {
		return round / c.Epoch()
	}
	return 0
}

// LeaderOf is the standby that leads epoch e.
func (s *State) LeaderOf(e uint64) Standby {
	return s.Policy.Standbys[e%uint64(len(s.Policy.Standbys))]
}

// TermEnd is the round the current host's term ends at: the first epoch boundary after its term's epoch whose epoch
// another member leads. No tick reaches it; an epoch.end may.
func (s *State) TermEnd() (uint64, bool) {
	c := s.CommitteeOn()
	if c == nil {
		return 0, false
	}
	e := s.EpochOf(s.TermRound) + 1
	if s.LeaderOf(e).Key == s.HostKey {
		e++
	}
	if e > math.MaxUint64/c.Epoch() {
		return math.MaxUint64, true
	}
	return e * c.Epoch(), true
}

// EndsTerm says whether a tick at round would reach the host's term's end, so that the host logs epoch.end instead. A
// swarm's first tick never does: it starts the term (a genesis host's first clock entry carries a state root, which
// relays and members prove against).
func (s *State) EndsTerm(round uint64) bool {
	end, ok := s.TermEnd()
	return ok && s.Round > 0 && round >= end
}

// EpochEndRound is the round an honest host ends its term at once drand's latest round reaches TermEnd: the latest
// round when another member leads its epoch, else TermEnd itself, whose epoch another leads.
func (s *State) EpochEndRound(latest uint64) (uint64, bool) {
	end, _ := s.TermEnd()
	if !s.EndsTerm(latest) || s.Moving != nil {
		return 0, false
	}
	if s.LeaderOf(s.EpochOf(latest)).Key != s.HostKey {
		return latest, true
	}
	return end, true
}

// epochEnd applies an epoch.end: the host's term is over, so the log freezes for the member that leads the epoch of
// round. The clock doesn't move, so messages the host held back land, at the takeover, at the clock its term left.
func (s *State) epochEnd(id string, meta proto.Meta, act proto.Action) error {
	if s.CommitteeOn() == nil {
		return errors.New("epoch.end needs a committee (rules 5, at least two standbys)")
	}
	if s.Moving != nil {
		return fmt.Errorf("the swarm is moving to %s; only its host.exit may follow", s.Moving.Name)
	}
	if meta.Key != s.HostKey {
		return errors.New("epoch.end must be signed by the host key")
	}
	if meta.N != s.HostN+1 || meta.Prev != s.HostLast {
		return errors.New("host chain broken")
	}
	var e struct {
		Round uint64 `json:"round"`
		Sig   string `json:"signature"`
	}
	if err := s.read(act, &e); err != nil {
		return err
	}
	if end, _ := s.TermEnd(); !s.EndsTerm(e.Round) {
		return fmt.Errorf("the host's term runs until round %d, not %d", end, e.Round)
	}
	if _, err := s.VerifyBeacon(e.Round, e.Sig); err != nil {
		return err
	}
	next := s.LeaderOf(s.EpochOf(e.Round))
	if next.Key == s.HostKey {
		return fmt.Errorf("round %d's epoch is the host's own: end the term at another member's", e.Round)
	}
	s.HostN, s.HostLast = meta.N, id
	s.Moving, s.Handoff = &next, &Handoff{Round: e.Round, From: s.HostKey}
	return nil
}

// committeeTick refuses a tick at or past the host's term's end, but a swarm's first, which starts the term.
func (s *State) committeeTick(round uint64) error {
	if s.EndsTerm(round) {
		end, _ := s.TermEnd()
		return fmt.Errorf("the host's term ends at round %d: it logs epoch.end, not a tick at %d", end, round)
	}
	return nil
}

// committeeExit is hostExit under a committee: the target stays a standby, and isn't the host it leaves but during a
// handoff, when the electorate may hand the frozen log back to it (with two members, the only one up). A handoff's
// incoming member takes over without signatures, for the handoff's epoch; any other target needs the exit quorum (or,
// for a voted move, the vote) and names the drand round it takes over at, which starts its term. During a handoff an
// exit may skip the incoming member's tenure (tenure + 2), for one that won the relay and never served.
func (s *State) committeeExit(x ExitStatement, act proto.Action, sigs []proto.Message) error {
	if x.Target.Key == s.HostKey && s.Handoff == nil {
		return errors.New("an exit can't move to the host it leaves")
	}
	skip := s.Handoff != nil && x.Tenure == s.Tenure+2
	if x.Tenure != s.Tenure+1 && !skip {
		return fmt.Errorf("an exit from tenure %d must start tenure %d", s.Tenure, s.Tenure+1)
	}
	replacement, err := s.replacementIn(x, skip)
	if err != nil {
		return err
	}
	incoming := s.Handoff != nil && !skip && x.Target == *s.Moving
	switch {
	case s.Moving != nil && s.Handoff == nil && x.Target != *s.Moving:
		return fmt.Errorf("the swarm is moving to %s, not %s", s.Moving.Name, x.Target.Name)
	case (s.Moving != nil && s.Handoff == nil || incoming) && replacement == nil:
		// The log names the next host: a voted move, or a handoff's incoming member.
	default:
		if signed, of, ok := s.ExitQuorum(x, sigs); !ok {
			return fmt.Errorf("an exit needs two-thirds of %d voting principals; it has %d", of, signed)
		}
	}
	term := s.TermRound
	if incoming {
		term = s.Handoff.Round
	} else {
		var at struct {
			Round uint64 `json:"round"`
			Sig   string `json:"signature"`
		}
		if err := s.read(act, &at); err != nil {
			return err
		}
		if at.Round < s.Round {
			return fmt.Errorf("a takeover's round %d goes back from %d", at.Round, s.Round)
		}
		if _, err := s.VerifyBeacon(at.Round, at.Sig); err != nil {
			return err
		}
		term = at.Round
	}
	s.Moving, s.Handoff, s.TermRound, s.Tenure = nil, nil, term, x.Tenure
	s.takeRelay(replacement)
	return nil
}

// checkCommittee checks a rules-5 policy's committee against the standbys it would govern.
func checkCommittee(c *Committee, standbys []Standby) error {
	if c == nil {
		return nil
	}
	if err := c.check(); err != nil {
		return err
	}
	if len(standbys) < MinCommittee {
		return fmt.Errorf("a committee needs at least %d standbys", MinCommittee)
	}
	return nil
}

// policyChange5 is a rules-5 policy.set's value: rules 4's fields, the committee and vouching ({} removes either),
// and the audit policy (review5.go) and claims policy (alloc.go), each of which replaces the swarm's whole ({} goes
// back to its defaults).
type policyChange5 struct {
	policyChange4
	Committee   *Committee    `json:"committee,omitempty"`
	Vouching    *Vouching     `json:"vouching,omitempty"`
	Audit       *AuditPolicy  `json:"audit,omitempty"`
	Claims      *ClaimsPolicy `json:"claims,omitempty"`
	BackupRelay *Relay        `json:"backup_relay,omitempty"`
}

// policyChange6 is a rules-6 policy.set's value: rules 5's fields and the federation policy, which replaces the
// swarm's whole ({} goes back to its defaults, open question 21); its windows may also name rules 6's change types.
type policyChange6 struct {
	policyChange5
	Federation *federation6 `json:"federation,omitempty"`
}

// parsePolicy reads a rules-4 or later policy.set value, with rules 5's committee and audit policy from rules 5 on, and
// rules 6's federation policy and change types' windows from rules 6 on.
func (s *State) parsePolicy(v string) (policyChange6, error) {
	if s.RulesIn() < 5 {
		c, err := parsePolicyChange4(v)
		return policyChange6{policyChange5: policyChange5{policyChange4: c}}, err
	}
	var c policyChange6
	var err error
	if s.RulesIn() >= 6 {
		if err := checkReservedFederation([]byte(v), s.RulesIn()); err != nil {
			return c, err
		}
		err = readValue(v, &c)
	} else {
		err = readValue(v, &c.policyChange5)
	}
	if err != nil {
		return c, fmt.Errorf("a policy change is a JSON object of policy fields: %w", err)
	}
	if c.Committee != nil && *c.Committee != (Committee{}) {
		if err := c.Committee.check(); err != nil {
			return c, err
		}
	}
	if err := checkVouching(c.Vouching); err != nil {
		return c, err
	}
	if c.Audit != nil {
		if err := checkAuditPolicy(*c.Audit); err != nil {
			return c, err
		}
	}
	if err := checkClaimsPolicy(c.Claims); err != nil {
		return c, err
	}
	if s.byMembers() {
		if err := checkDrawDelay8(c.Review); err != nil {
			return c, err
		}
	}
	if c.BackupRelay != nil && *c.BackupRelay != (Relay{}) {
		if err := checkRelay(c.BackupRelay); err != nil {
			return c, err
		}
	}
	fw := map[string]Window{}
	if s.RulesIn() >= 6 {
		for k, w := range c.Windows {
			if _, ok := fedWindows[k]; ok {
				fw[k] = w
				delete(c.Windows, k)
			}
		}
	}
	if err := c.policyChange4.check(c.Committee != nil || c.Vouching != nil || c.Audit != nil || c.Claims != nil ||
		c.BackupRelay != nil || len(fw) > 0 || c.Federation != nil); err != nil {
		return c, err
	}
	for _, k := range slices.Sorted(maps.Keys(fw)) {
		if w := fw[k]; w != (Window{}) && (w.Min == 0 || w.Min > w.Max || w.Max > maxWindowRounds) {
			return c, fmt.Errorf("window %q: 1 ≤ min ≤ max ≤ %d rounds", k, maxWindowRounds)
		}
		c.Windows[k] = fw[k]
	}
	if c.Federation != nil {
		return c, checkFederation(Policy{Federation: c.Federation.full()})
	}
	return c, nil
}

// checkPolicy5 checks a rules-5 policy change against the standbys it leaves a committee with.
func (s *State) checkPolicy5(c policyChange5) error {
	committee, standbys := s.Policy.Committee, s.Policy.Standbys
	if c.Committee != nil {
		committee = c.Committee
		if *c.Committee == (Committee{}) {
			committee = nil
		}
	}
	if c.Standbys != nil {
		standbys = *c.Standbys
	}
	if c.Committee == nil && c.Standbys == nil {
		return nil
	}
	return checkCommittee(committee, standbys)
}

// setCommittee applies a rules-5 policy change's committee. A committee that starts hosting starts the current host's
// term at the clock's round, so it hands off at the next boundary another member leads, not at one long past; so does
// one whose epochs or members change while it hosts, since under the new schedule the term's epoch may lie long past,
// and an epoch.end could then go back below the clock and name any member as the next host.
func (s *State) setCommittee(c policyChange5, wasOn bool) {
	if c.Committee != nil {
		if *c.Committee == (Committee{}) {
			s.Policy.Committee = nil
		} else {
			v := *c.Committee
			s.Policy.Committee = &v
		}
	}
	if s.CommitteeOn() != nil && (!wasOn || c.Committee != nil || c.Standbys != nil) {
		s.TermRound = s.Round
	}
}
