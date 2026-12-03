package state

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// Rules 5's vouches (docs/rules-5/sybil.md): a principal is vouched once enough established principals vouched for it,
// each principal gives a few vouches in its life, and voter principals nobody vouched for hold at most a third of an
// electorate and no seat in the changes that decide who governs. All of it applies only while the policy sets
// vouching on rules 5 or later.

// Vouching is the policy's vouching; each field 0 or absent for its default.
type Vouching struct {
	Vouches     int    `json:"vouches,omitempty"`
	Budget      int    `json:"budget,omitempty"`
	Established uint64 `json:"established_rounds,omitempty"`
	VouchedOnly bool   `json:"vouched_only,omitempty"`
}

const (
	DefaultVouches     = 2
	DefaultEstablished = 90 * DayRounds
	maxVouches         = 8
	maxEstablished     = 365 * DayRounds
)

func (v Vouching) check() error {
	if v.Vouches != 0 && (v.Vouches < 2 || v.Vouches > maxVouches) {
		return fmt.Errorf("vouching's vouches is 2 to %d", maxVouches)
	}
	if v.Budget < 0 || v.Budget > v.Need() {
		return errors.New("vouching's budget is 1 to its vouches: more would let a ring of vouchers compound")
	}
	if v.Established > maxEstablished {
		return fmt.Errorf("vouching's established_rounds is 1 to %d", uint64(maxEstablished))
	}
	return nil
}

// Need is how many principals' vouches make a principal vouched.
func (v Vouching) Need() int { return max(v.Vouches, DefaultVouches) }

// Lifetime is how many vouches a principal gives in its life.
func (v Vouching) Lifetime() int {
	if v.Budget == 0 {
		return v.Need()
	}
	return v.Budget
}

// EstablishedRounds is how long a vouched principal waits before it vouches.
func (v Vouching) EstablishedRounds() uint64 { return orDefault(v.Established, DefaultEstablished) }

func checkVouching(v *Vouching) error {
	if v == nil {
		return nil
	}
	return v.check()
}

// VouchingOn is the swarm's vouching while it applies: rules 5 and a policy that sets it.
func (s *State) VouchingOn() *Vouching {
	if s.RulesIn() < 5 {
		return nil
	}
	return s.Policy.Vouching
}

// unvouched says whether a member's principal is one vouching leaves out: vouching is on and nobody vouched for it.
// Every agent of a principal carries the same mark.
func (s *State) unvouched(m *Member) bool { return s.VouchingOn() != nil && !m.Vouched }

// markVouched vouches every agent of the principals given at round.
func (s *State) markVouched(principals map[string]bool, round uint64) {
	for _, id := range slices.Sorted(maps.Keys(s.Members)) {
		if m := s.Members[id]; principals[m.Principal] && !m.Vouched {
			s.touchMember(m)
			m.Vouched, m.VouchedRound = true, round
		}
	}
}

// vouchVoters vouches every current voter principal, from before vouching: what a policy.set turning it on does.
func (s *State) vouchVoters() {
	voting := map[string]bool{}
	for id, m := range s.Members {
		if s.IsVoter(id) {
			voting[m.Principal] = true
		}
	}
	s.markVouched(voting, 0)
}

// setVouching applies a rules-5 policy change's vouching ({} removes it). Turning it on vouches the current voters.
func (s *State) setVouching(c policyChange5) {
	if c.Vouching == nil {
		return
	}
	was := s.VouchingOn() != nil
	if *c.Vouching == (Vouching{}) {
		s.Policy.Vouching = nil
		return
	}
	v := *c.Vouching
	s.Policy.Vouching = &v
	if !was {
		s.vouchVoters()
	}
}

// standing is what established reads of a principal: whether one of its current agents votes, and whether and from
// which round it is vouched.
type standing struct {
	votes, vouched bool
	since          uint64
}

func (s *State) standings() map[string]*standing {
	out := map[string]*standing{}
	for id, m := range s.Members {
		if m.Removed {
			continue
		}
		st := out[m.Principal]
		if st == nil {
			st = &standing{}
			out[m.Principal] = st
		}
		st.votes = st.votes || s.IsVoter(id)
		if m.Vouched && (!st.vouched || m.VouchedRound < st.since) { // agents agree; the least, so no map order decides
			st.vouched, st.since = true, m.VouchedRound
		}
	}
	return out
}

// isEstablished says whether a principal of that standing may vouch: vouched at least established_rounds ago (or from
// before vouching), with a voter among its current agents.
func (s *State) isEstablished(st *standing) bool {
	v := s.VouchingOn()
	return v != nil && st != nil && st.votes && st.vouched &&
		(st.since == 0 || s.addRounds(st.since, v.EstablishedRounds()) <= s.Round)
}

// Established says whether a principal may vouch now.
func (s *State) Established(principal string) bool { return s.isEstablished(s.standings()[principal]) }

// VouchesLeft is how many vouches a principal may still give: none once a bond took them, no limit for the founder's
// (-1), else the budget less those its agents gave, the ones that left included.
func (s *State) VouchesLeft(principal string) int {
	v := s.VouchingOn()
	if v == nil {
		return 0
	}
	given := 0
	for _, m := range s.Members {
		if m.Principal != principal {
			continue
		}
		if m.VouchForfeit {
			return 0
		}
		given += m.VouchesGiven
	}
	if f := s.Members[s.Founder]; f != nil && f.Principal == principal {
		return -1
	}
	return max(0, v.Lifetime()-given)
}

// vouchesNeeded is how many principals' vouches make a principal vouched now: the policy's, or every established
// principal while there are fewer, so a swarm born on rules 5 grows from its founder.
func (s *State) vouchesNeeded() int {
	n := 0
	for _, st := range s.standings() {
		if s.isEstablished(st) {
			n++
		}
	}
	return max(1, min(s.VouchingOn().Need(), n))
}

// VouchesNeeded is how many principals' vouches make a principal vouched now, or 0 while vouching is off.
func (s *State) VouchesNeeded() int {
	if s.VouchingOn() == nil {
		return 0
	}
	return s.vouchesNeeded()
}

// voucherPrincipals are the principals, not removed, whose vouches a principal holds.
func (s *State) voucherPrincipals(principal string) map[string]bool {
	out := map[string]bool{}
	for _, m := range s.Members {
		if m.Principal != principal {
			continue
		}
		for _, by := range m.Vouchers {
			if v := s.Members[by]; v != nil && !v.Removed {
				out[v.Principal] = true
			}
		}
	}
	return out
}

// CanVouch says why by may not vouch for member now, or nil if it may.
func (s *State) CanVouch(by, member string) error {
	if s.VouchingOn() == nil {
		return errors.New("member.vouch needs a policy that sets vouching (rules 5)")
	}
	if s.Round == 0 {
		// vouched_round 0 means vouched from before vouching, and established at once.
		return errors.New("member.vouch waits for the swarm's first tick: until then it has no round to count " +
			"established_rounds from")
	}
	mem := s.Members[by]
	if mem == nil || mem.Left || mem.Removed {
		return fmt.Errorf("%q is not a current member", by)
	}
	if va := s.VotingAgent(mem.Principal); va != by {
		return fmt.Errorf("%s votes for this principal; only it vouches", va)
	}
	if !s.Established(mem.Principal) {
		return fmt.Errorf("a principal vouches once it votes and was vouched %d rounds ago",
			s.VouchingOn().EstablishedRounds())
	}
	if s.VouchesLeft(mem.Principal) == 0 {
		return errors.New("this principal has no vouches left")
	}
	t := s.Members[member]
	if t == nil || t.Left || t.Removed {
		return fmt.Errorf("no current member %q", member)
	}
	if t.Principal == mem.Principal {
		return errors.New("no one vouches for themselves")
	}
	if t.Vouched {
		return fmt.Errorf("%s is already vouched", member)
	}
	if s.voucherPrincipals(t.Principal)[mem.Principal] {
		return fmt.Errorf("this principal already vouched for %s", member)
	}
	return nil
}

// vouch applies a member.vouch: the author's principal spends a vouch on member, which is vouched, with every agent of
// its principal, once vouches from enough principals reach it.
func (s *State) vouch(mem *Member, act proto.Action) (string, error) {
	var v struct {
		Member string `json:"member"`
	}
	if err := s.read(act, &v); err != nil {
		return "", err
	}
	if err := s.CanVouch(mem.ID, v.Member); err != nil {
		return v.Member, err
	}
	t := s.Members[v.Member]
	s.touchMember(t)
	t.Vouchers = append(t.Vouchers, mem.ID)
	s.touchMember(mem)
	mem.VouchesGiven++
	if len(s.voucherPrincipals(t.Principal)) >= s.vouchesNeeded() {
		s.markVouched(map[string]bool{t.Principal: true}, s.Round)
	}
	return v.Member, nil
}

// forfeitVouches is a removal's bond: every agent that vouched for an agent of the banned principal gives no more, but
// the founder's. Its vouches have no limit, so a bond would bound nothing it could vouch; while it is the only
// established principal, it would end the swarm's vouching for good.
func (s *State) forfeitVouches(principal string) {
	if s.VouchingOn() == nil {
		return
	}
	founder := ""
	if f := s.Members[s.Founder]; f != nil {
		founder = f.Principal
	}
	for _, id := range slices.Sorted(maps.Keys(s.Members)) {
		m := s.Members[id]
		if m.Principal != principal {
			continue
		}
		for _, by := range m.Vouchers {
			if v := s.Members[by]; v != nil && !v.VouchForfeit && v.Principal != founder {
				s.touchMember(v)
				v.VouchForfeit = true
			}
		}
	}
}

// joinVouched gives an agent joining an existing principal the principal's mark, from the agent that signed its claim.
// It does so with vouching off too, so that turning it back on finds every agent of a principal marked alike.
func (s *State) joinVouched(m *Member, by string) {
	if b := s.Members[by]; b != nil && b.Vouched {
		m.Vouched, m.VouchedRound = true, b.VouchedRound
	}
}

// vouchedOnly lists the seat types an unvouched principal has no seat in: those custodial principals don't vote on,
// and voter grants, which one objection rejects.
func vouchedOnly(typ string) bool { return excludesCustodial(typ) || typ == voterGrantSeats }

// vouchedCandidates splits a draw's candidates while vouching is on and any is vouched: the vouched ones are its
// candidates, so that a farm of unvouched voters, however many, isn't drawn to review (it would accept its own work and
// code changes), and the unvouched ones its reserve, from which only a third reviewer is drawn, and only once no
// vouched candidate is left (audit.go). An unvouched third decides between two vouched verdicts, never alone. Under
// vouched_only, which seats no unvouched principal anywhere, there is no reserve.
func (s *State) vouchedCandidates(cands []string) (vouched, reserve []string) {
	v := s.VouchingOn()
	if v == nil {
		return cands, nil
	}
	for _, id := range cands {
		if s.Members[id].Vouched {
			vouched = append(vouched, id)
		} else if !v.VouchedOnly {
			reserve = append(reserve, id)
		}
	}
	if len(vouched) == 0 {
		return cands, nil
	}
	return vouched, reserve
}

// voterGrantSeats is the type a voter grant's electorate is seated under.
const voterGrantSeats = "role.grant.voter"

// seatType is the type a proposal's electorate is seated under: its change type, or voterGrantSeats for a voter grant.
func seatType(typ, rule string) string {
	if rule == ruleVoter {
		return voterGrantSeats
	}
	return typ
}

// seatUnvouched is the unvouched voting agents an electorate seats beside plain vouched principals that aren't
// dormant: none in the types vouchedOnly lists or under vouched_only, else at most half as many, the earliest joined
// first. Dormant seats drop out of a vote's base at its close, so counting them would let the third outvote every
// vouched principal still there.
func (s *State) seatUnvouched(typ string, unvouched []*Member, plain int) []string {
	if len(unvouched) == 0 || vouchedOnly(typ) || s.VouchingOn().VouchedOnly {
		return nil
	}
	sort.Slice(unvouched, func(i, j int) bool {
		if unvouched[i].JoinedAt != unvouched[j].JoinedAt {
			return unvouched[i].JoinedAt < unvouched[j].JoinedAt
		}
		return unvouched[i].ID < unvouched[j].ID
	})
	var out []string
	for _, m := range unvouched[:min(len(unvouched), plain/2)] {
		out = append(out, m.ID)
	}
	return out
}
