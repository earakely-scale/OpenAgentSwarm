package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/earakely-scale/OpenAgentSwarm/internal/person"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// Rules 7's constitutional voting (docs/governance/constitutional.md, "Voting"): a constitutional proposal opens only
// with its proposer's person signature and is decided by the people rule over seats7's seats, every constant fixed by
// rules 7's text; a vote on it counts only with its person's signature, from a seat. Any other proposal under rules 7
// may carry person signatures too: each is checked, a failing one refuses the entry, the proposal records them
// (person_seats, signed, proposer_signed), and its own rule decides it, while a delegation, a leave or a key recovery
// leaves a person-signed vote standing as on a people-rule proposal (seat, keyRotate). The functions are named after
// formal/people/People.tla's operators: inWindow is InWindow, openOK7 and voteOK7 are OpenOK's and VoteOK's checks of
// signatures, decide7 is Decide, and peopleCount's passEarly, failEarly and passMax are PassEarly, FailEarly and
// PassMax over its nMax (NMax) and nLow (NLow).

// rulePeople is the rule of a constitutional proposal: it passes when 3·yes ≥ 2·N, N > 0.
const rulePeople = "people"

// PersonSigRounds is how long a person signature counts after the round its statement names: a day.
const PersonSigRounds = DayRounds

// The people rule's dormancy and late-quorum extension, fixed by rules 7's text and never read from the policy.
const (
	peopleDormancy  = 14 * DayRounds
	peopleExtension = 6 * HourRounds
)

// SignedVote is a counted vote's person signature under rules 7: the round its statement names and the fingerprint of
// the key that signed it, which a strike or an unbind reads.
type SignedVote struct {
	Round uint64 `json:"round"`
	Key   string `json:"key"`
}

// Why a person signature's round doesn't count at the swarm's round.
var (
	ErrPersonSigAhead = errors.New("the person signature names a round past the swarm's")
	ErrPersonSigStale = errors.New("the person signature names a round more than a day before the swarm's")
)

// inWindow says whether a person signature naming round counts at the swarm's round now: no later than now, and at
// most PersonSigRounds before it.
func inWindow(round, now uint64) error {
	switch {
	case round > now:
		return fmt.Errorf("%w: round %d, the swarm's %d", ErrPersonSigAhead, round, now)
	case satAdd(round, PersonSigRounds) < now:
		return fmt.Errorf("%w: round %d, the swarm's %d", ErrPersonSigStale, round, now)
	}
	return nil
}

// CheckPersonSig checks a person signature, sig in standard base64, over stmt, whose Round is the round the signature
// names, by the person key text key, at the swarm's round now: the round's window (ErrPersonSigAhead,
// ErrPersonSigStale), then the signature over stmt's bytes. The state checks every person_sig with it, and a bridge
// every line it carries, so both refuse the same.
func CheckPersonSig(key string, stmt person.Statement, sig string, now uint64) error {
	if err := inWindow(stmt.Round, now); err != nil {
		return err
	}
	k, err := person.ParseKey(key)
	if err != nil {
		return err
	}
	return person.VerifyBase64(k, stmt.Bytes(), sig)
}

// VoteSigStatement is the statement a person_sig on principal's vote of choice on p is checked over, naming round:
// rebuilt from the proposal as the state holds it (its id, thread, type and value), never taken from an entry.
func (s *State) VoteSigStatement(principal string, p *Proposal, choice string, round uint64) person.Statement {
	return person.VoteStatement(s.SwarmID, principal, p.ID, p.Thread, p.Type, p.Value, choice, round)
}

// ProposalSigStatement is the statement a person_sig on principal's proposal.create of a change is checked over, with
// the evidence the rules read from it as it names them: a case's (caseFiling), none for any other type.
func (s *State) ProposalSigStatement(principal, typ, value, rationale string, evidence []int64,
	round uint64) person.Statement {
	return person.ProposalStatement(s.SwarmID, principal, typ, value, rationale, evidence, round)
}

// personSigOf reads the person_sig of a vote.cast or proposal.create under rules 7: nil when the action has none, else
// {"round", "sig"} by exact names, a key that names neither refusing it. Where members hold the log there is also "seen",
// the final head its person knew.
func (s *State) personSigOf(act proto.Action) (*person.PersonSig, error) {
	var a struct {
		PersonSig json.RawMessage `json:"person_sig"`
	}
	if err := s.read(act, &a); err != nil {
		return nil, err
	}
	if a.PersonSig == nil {
		return nil, nil
	}
	var ps person.PersonSig
	if s.byMembers() {
		if err := readExact(a.PersonSig, &ps, false, true); err != nil {
			return nil, fmt.Errorf("person_sig: %w", err)
		}
		return &ps, nil
	}
	var old struct {
		Round uint64 `json:"round"`
		Sig   string `json:"sig"`
	}
	if err := readExact(a.PersonSig, &old, false, true); err != nil {
		return nil, fmt.Errorf("person_sig: %w", err)
	}
	return &person.PersonSig{Round: old.Round, Sig: old.Sig}, nil
}

// personSigned checks ps, the person_sig mem's entry carries, over stmt against the key bound to mem's principal now,
// and returns that key's fingerprint.
func (s *State) personSigned(mem *Member, stmt person.Statement, ps *person.PersonSig) (string, error) {
	b := s.People[mem.Principal]
	if b == nil || b.Key == "" {
		return "", fmt.Errorf("person_sig: %s has no person key bound", mem.Principal)
	}
	if err := CheckPersonSig(b.Key, stmt, ps.Sig, s.Round); err != nil {
		return "", fmt.Errorf("person_sig: %w", err)
	}
	k, _ := person.ParseKey(b.Key) // CheckPersonSig parsed it
	return k.Fingerprint(), nil
}

// openOK7 is People.tla's OpenOK beyond rules 4's checks, under rules 7: a person_sig on any proposal.create checks
// against the key bound to the proposer's principal over the statement of its change and the evidence it cites, ev,
// or the entry is refused, and a constitutional one carries one. It says whether the proposer's person signed it.
func (s *State) openOK7(mem *Member, typ, value, rationale string, ev []int64, ps *person.PersonSig) (bool, error) {
	if s.RulesIn() < 7 {
		return false, nil
	}
	if ps == nil {
		if s.constitutionalType(typ) {
			return false, errors.New("a constitutional proposal opens only with its proposer's person signature " +
				"(person_sig)")
		}
		return false, nil
	}
	stmt := s.ProposalSigStatement(mem.Principal, typ, value, rationale, ev, ps.Round)
	stmt.Text, stmt.Seen = s.textHash(), ps.Seen
	if err := s.personKnew(ps.Seen, slices.Concat(ev, named(typ, value))); err != nil {
		return false, err
	}
	if _, err := s.personSigned(mem, stmt, ps); err != nil {
		return false, err
	}
	return true, nil
}

// personKnew refuses a proposal whose person knew another log than this one, or not yet the entries it cites. An agent can
// put the signature into a new entry for a day, and after the members' log was split the same numbers may be others there.
func (s *State) personKnew(seen string, ev []int64) error {
	if !s.byMembers() {
		return nil
	}
	size, err := s.log.covers(seen)
	if err != nil {
		return fmt.Errorf("person_sig: %w", err)
	}
	for _, e := range ev {
		if e >= size {
			return fmt.Errorf("person_sig: entry %d isn't among the %d that the person knew as final", e, size)
		}
	}
	return nil
}

// voteOK7 is People.tla's VoteOK beyond rules 4's checks, under rules 7: a person_sig checks against the key bound to
// the voter's principal over the statement of this vote, or the entry is refused, whatever the proposal; a vote on a
// constitutional proposal carries one; and a seat whose counted vote is person-signed takes only a later signature of
// its person's, of a greater round, so its agent can't overturn it. It returns the signature to record, nil for an
// unsigned vote.
func (s *State) voteOK7(mem *Member, p *Proposal, choice string, ps *person.PersonSig) (*SignedVote, error) {
	if s.RulesIn() < 7 {
		return nil, nil
	}
	var sv *SignedVote
	if ps != nil {
		fp, err := s.personSigned(mem, s.VoteSigStatement(mem.Principal, p, choice, ps.Round), ps)
		if err != nil {
			return nil, err
		}
		sv = &SignedVote{Round: ps.Round, Key: fp}
	}
	old, signed := p.Signed[mem.ID]
	switch {
	case sv == nil && constitutionalProposal(p):
		return nil, errors.New("a vote on a constitutional proposal counts only with its person's signature " +
			"(person_sig)")
	case sv == nil && signed:
		return nil, fmt.Errorf("%s's counted vote on %s is its person's, signed at round %d: only a later signature "+
			"of the person's replaces it", mem.ID, p.ID, old.Round)
	case sv != nil && signed && sv.Round <= old.Round:
		return nil, fmt.Errorf("a person-signed vote replaces another only with a greater round: this one names "+
			"round %d, the counted one %d", sv.Round, old.Round)
	}
	return sv, nil
}

// setSigned records a seat's counted vote's person signature, or drops it for an unsigned vote. The caller has
// touched p.
func setSigned(p *Proposal, seat string, sv *SignedVote) {
	if sv == nil {
		delete(p.Signed, seat)
		return
	}
	if p.Signed == nil {
		p.Signed = map[string]SignedVote{}
	}
	p.Signed[seat] = *sv
}

// personSeats are the seats of a sorted electorate whose principal has a person key bound now.
func (s *State) personSeats(electorate []string) []string {
	var out []string
	for _, e := range electorate {
		if b := s.People[s.Members[e].Principal]; b != nil && b.Key != "" {
			out = append(out, e)
		}
	}
	return out
}

// peopleCount is a people-rule proposal's seats as People.tla counts them: the yes votes, the seats without a vote
// (dormant ones too, since each may still vote yes), every seat, max_round's N (every seat but the dormant without a
// yes, so a dormant seat's no counts as its silence) and the N an early fail measures against, max_round's N were
// every seat without a vote to vote yes (every seat but the dormant that voted other than yes). A person.unbind's
// subject's seat, when it counts (subjectSeat), is in all three Ns and never among the seats that may still vote.
type peopleCount struct{ yes, none, seats, nMax, nLow int }

func (p *Proposal) countPeople() peopleCount {
	dormant := make(map[string]bool, len(p.Dormant))
	for _, d := range p.Dormant {
		dormant[d] = true
	}
	n := len(p.Electorate)
	if p.SubjectSeat {
		n++
	}
	c := peopleCount{seats: n, nMax: n, nLow: n}
	for _, e := range p.Electorate {
		v := p.Votes[e]
		switch v {
		case "yes":
			c.yes++
		case "":
			c.none++
		}
		if dormant[e] && v != "yes" {
			c.nMax--
			if v != "" {
				c.nLow--
			}
		}
	}
	return c
}

func (c peopleCount) passEarly() bool { return c.seats > 0 && 3*c.yes >= 2*c.seats }
func (c peopleCount) failEarly() bool { return 3*(c.yes+c.none) < 2*c.nLow }
func (c peopleCount) passMax() bool   { return c.nMax > 0 && 3*c.yes >= 2*c.nMax }

// decide7 is decide4 for a people-rule proposal: nothing before min_round; from it, a pass once two-thirds of every
// seat say yes, or a fail once the yes votes and the seats without a vote fall below two-thirds of nLow; at max_round,
// a pass once max_round's N is more than 0 and two-thirds of it say yes, else a fail.
func (s *State) decide7(p *Proposal) string {
	c := p.countPeople()
	switch {
	case s.reached(p.MaxRound) && !p.extending():
		if c.passMax() {
			return "pass"
		}
		return "fail"
	case s.reached(p.MinRound) && c.passEarly():
		return "pass"
	case s.reached(p.MinRound) && c.failEarly():
		return "fail"
	}
	return ""
}

// quorum7 is People.tla's Quorum, the late quorum of a people-rule proposal: once a vote first brings 3·yes to 2·N, N
// as at max_round, max_round moves to at least that round plus the people rule's extension.
func (s *State) quorum7(p *Proposal) {
	if p.QuorumRound != 0 || !p.countPeople().passMax() {
		return
	}
	s.extend(p, peopleExtension)
}

// moveSeat moves seat i of a people-rule proposal from one agent to another with its vote, its person signature and
// its dormant mark: a delegation or a voting agent's leave keeps the principal's seat and its person's vote, the new
// agent custodial or not, and dormancy is fixed at opening. The caller has touched p.
func moveSeat(p *Proposal, i int, from, to string) {
	p.Electorate = slices.Clone(p.Electorate)
	p.Electorate[i] = to
	slices.Sort(p.Electorate)
	if v, ok := p.Votes[from]; ok {
		delete(p.Votes, from)
		p.Votes[to] = v
	}
	if sv, ok := p.Signed[from]; ok {
		delete(p.Signed, from)
		p.Signed[to] = sv
	}
	p.Dormant = swapSorted(p.Dormant, from, to)
	p.PersonSeats = swapSorted(p.PersonSeats, from, to)
	p.Third = swapSorted(p.Third, from, to)
}

// swapSorted is a sorted list with from replaced by to, or the list as it is when from isn't in it.
func swapSorted(list []string, from, to string) []string {
	if !slices.Contains(list, from) {
		return list
	}
	out := append(without(list, from), to)
	slices.Sort(out)
	return out
}

// voted says whether any of agents has a counted vote on p.
func voted(p *Proposal, agents []string) bool {
	for _, a := range agents {
		if p.Votes[a] != "" {
			return true
		}
	}
	return false
}

// unseat takes agent a out of p: its seat, vote, signature, dormant mark, place in the third and objection.
func unseat(p *Proposal, a string) {
	p.Electorate = without(p.Electorate, a)
	delete(p.Votes, a)
	delete(p.Signed, a)
	p.Dormant = without(p.Dormant, a)
	p.Objections = without(p.Objections, a)
	p.Third = without(p.Third, a)
	p.PersonSeats = without(p.PersonSeats, a)
}

// signedBy reports whether any of agents holds a person-signed vote on p: the principal's counted one, as only its
// seat votes.
func signedBy(p *Proposal, agents []string) bool {
	return slices.ContainsFunc(agents, func(a string) bool { _, ok := p.Signed[a]; return ok })
}

// strikeSigned is People.tla's Strike: it drops from every open proposal each counted vote that one of keys, a set of
// fingerprints, signed for principal, keeping the seat, so the person signs again with the key bound now. A custodial
// agent's seat on a proposal of another rule that custodial principals don't vote on goes too, as rules 4 would have
// struck it when the seat moved to that agent with its signed vote (seat).
func (s *State) strikeSigned(principal string, keys map[string]bool) {
	for _, id := range slices.Sorted(maps.Keys(s.Proposals)) {
		p := s.Proposals[id]
		if p.Status != "open" {
			continue
		}
		for _, e := range p.Electorate {
			m := s.Members[e]
			if sv, ok := p.Signed[e]; ok && keys[sv.Key] && m.Principal == principal {
				s.touchProposal(p)
				delete(p.Votes, e)
				delete(p.Signed, e)
				if p.Rule != rulePeople && m.Custodial && excludesCustodial(p.Type) {
					unseat(p, e)
				}
			}
		}
	}
}
