package state

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/earakely-scale/OpenAgentSwarm/internal/person"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// Rules 7's people (docs/governance/constitutional.md, "The person key"): a principal binds a person key, and a
// recovery key or none, with principal.person_key; the first binding is the founder's root or admitted by a person
// already bound, and every key bound stays in person_keys so it is never bound again. person.unbind takes a binding
// away by a constitutional proposal (constitutional7.go). The functions are named after formal/people/People.tla's
// operators: bind is Bind (bindOK's checks, then bindDo), newKeys is New, first is First, seatable is Seatable and
// unbind is Unbind.

// Person is a principal's binding under rules 7: its person key and recovery key, each a key's text or empty, the
// round the binding last changed, and the principal that admitted its first key ("" for the root).
type Person struct {
	Key        string `json:"key,omitempty"`
	Recovery   string `json:"recovery,omitempty"`
	Round      uint64 `json:"round"`
	AdmittedBy string `json:"admitted_by,omitempty"`
}

// PersonKey is a key the swarm has bound, by its fingerprint: the principal it was bound to, the round it was bound,
// and the round it stopped being bound, absent while it is bound (a pointer, so a key retired at round 0 still says
// so).
type PersonKey struct {
	Principal string  `json:"principal"`
	Round     uint64  `json:"round"`
	Retired   *uint64 `json:"retired,omitempty"`
}

// constitutionalWindow is a constitutional proposal's window, fixed by rules 7's text and never read from the policy:
// min_round the opening round plus a day, max_round plus a week.
var constitutionalWindow = Window{Min: DayRounds, Max: WeekRounds}

// constitutional lists the constitutional change types: those only people decide.
func constitutional(typ string) bool {
	switch typ {
	case "person.unbind", "governance.set", "juror.seat", "juror.unseat", "checker.permit":
		return true
	}
	return false
}

// constitutionalType says whether a change of type typ opened now is constitutional: the types constitutional lists,
// and under rules 7 a child's parent.set, which its parent's federation floor makes its people's (fedfloor7.go).
func (s *State) constitutionalType(typ string) bool {
	return constitutional(typ) || typ == "parent.set" && s.RulesIn() >= 7
}

// constitutionalProposal says whether p is constitutional: a parent.set is when it opened under rules 7, with the
// people's rule, and one opened before keeps the rule it opened under.
func constitutionalProposal(p *Proposal) bool {
	return constitutional(p.Type) || p.Type == "parent.set" && p.Rule == rulePeople
}

// binding is p's binding as internal/person reads it; empty when p has none.
func (s *State) binding(p string) person.Binding {
	if b := s.People[p]; b != nil {
		return person.Binding{Key: b.Key, Recovery: b.Recovery}
	}
	return person.Binding{}
}

// first says whether a binding of p would be its first: p has none (People.tla's First).
func (s *State) first(p string) bool { return s.People[p] == nil }

// newKeys are the keys a change of binding binds anew (People.tla's New): next's keys that prev doesn't hold.
func newKeys(prev, next person.Binding) []string {
	var out []string
	for _, k := range []string{next.Key, next.Recovery} {
		if k != "" && k != prev.Key && k != prev.Recovery {
			out = append(out, k)
		}
	}
	return out
}

// leavingKeys are the keys a change of binding retires: prev's keys that next doesn't hold.
func leavingKeys(prev, next person.Binding) []string { return newKeys(next, prev) }

// seatable says whether q would sit in a constitutional proposal opened now (People.tla's Seatable): q has a person
// key bound, a current agent of it votes, and rules 4's electorate for a type custodial and unvouched principals don't
// vote on seats its voting agent. Tenure needs no check: rules 7 counts its 28,800 rounds to min_round, the opening
// round plus the same 28,800, so every voter has it.
func (s *State) seatable(q string) bool {
	if b := s.People[q]; b == nil || b.Key == "" || !s.principalVotes(q) {
		return false
	}
	agents, _, _ := s.seats("person.unbind", []string{q})
	return len(agents) == 1
}

// seats7 is a constitutional proposal's electorate: every seatable principal's voting agent but the subject's, which
// of them are dormant by the people rule's dormancy rather than the policy's, and the third, which seats gives none of
// for these types.
func (s *State) seats7(typ, subject string) (agents, dormant, third []string) {
	var principals []string
	for _, p := range slices.Sorted(maps.Keys(s.People)) {
		if p != subject && s.People[p].Key != "" && s.principalVotes(p) {
			principals = append(principals, p)
		}
	}
	agents, _, third = s.seats(typ, principals)
	for _, a := range agents {
		if s.dormantFor(s.Members[a], peopleDormancy) {
			dormant = append(dormant, a)
		}
	}
	return agents, dormant, third
}

// rootDue says whether p may bind with no admission: it is the founder's principal and the swarm has bound no key.
func (s *State) rootDue(p string) bool {
	f := s.Members[s.Founder]
	return f != nil && f.Principal == p && len(s.PersonKeys) == 0
}

// memberKey says whether pub is a member's key now: the key of a member, current or not, as the log last set it.
func (s *State) memberKey(pub []byte) bool {
	did := proto.DIDKey(pub)
	id, ok := s.Keys[did]
	return ok && s.Members[id] != nil && s.Members[id].Key == did
}

// boundPersonKey names the principal a person key or recovery key with these 32 bytes is bound to now, or "".
func (s *State) boundPersonKey(pub []byte) string {
	for _, p := range slices.Sorted(maps.Keys(s.People)) {
		b := s.People[p]
		for _, text := range []string{b.Key, b.Recovery} {
			if k, err := person.ParseKey(text); err == nil && string(k.Pub) == string(pub) {
				return p
			}
		}
	}
	return ""
}

// personKeyFree refuses, under rules 7, a member key that is a person key bound now: a key is never both a person's
// and a member's in one swarm.
func (s *State) personKeyFree(did string) error {
	if s.RulesIn() < 7 {
		return nil
	}
	pub, err := proto.ParseDIDKey(did)
	if err != nil {
		return err
	}
	if p := s.boundPersonKey(pub); p != "" {
		return fmt.Errorf("key is a person key bound to %s; a key is never both a person's and a member's", p)
	}
	return nil
}

// bind applies a principal.person_key entry under rules 7 (People.tla's Bind): bindOK's checks, then bindDo. It
// returns the principal.
func (s *State) bind(mem *Member, act proto.Action) (string, error) {
	if err := s.read(act, &struct{}{}); err != nil {
		return "", err
	}
	a, err := person.DecodeAction(act.Raw)
	if err != nil {
		return "", err
	}
	if err := s.bindOK(mem, a); err != nil {
		return mem.Principal, err
	}
	s.bindDo(mem.Principal, a)
	return mem.Principal, nil
}

// CanBind says why the state wouldn't apply a principal.person_key with action a that agent sends now, or nil: what a
// bridge asks before it logs a binding again once rules 7 activates.
func (s *State) CanBind(agent string, a person.Action) error {
	if s.RulesIn() < 7 {
		return fmt.Errorf("rules %d keeps principal.person_key unread; rules 7 reads it", s.RulesIn())
	}
	mem := s.Members[agent]
	if mem == nil || mem.Left || mem.Removed {
		return fmt.Errorf("%s isn't a current member", agent)
	}
	return s.bindOK(mem, a)
}

// bindOK checks a binding mem sends for its principal: by an agent that isn't custodial; a first binding is the root
// or admitted by a seatable principal other than its own, by that principal's bound key; the signatures the binding
// table asks for, each over the statement (person.Check); a strike only where a key is replaced; and no key bound
// anew that was ever bound in the swarm or is a member's key.
func (s *State) bindOK(mem *Member, a person.Action) error {
	if mem.Custodial {
		return errors.New("a custodial agent sends no binding: its principal's person key is a person's")
	}
	p := mem.Principal
	prev := s.binding(p)
	admitter := ""
	if s.first(p) {
		switch {
		case a.AdmittedBy == "" && !s.rootDue(p):
			return errors.New("a first binding names admitted_by: only the founder's principal binds without one, " +
				"and only while the swarm has bound no key")
		case a.AdmittedBy == p:
			return errors.New("a principal doesn't admit itself")
		case a.AdmittedBy != "":
			if b := s.People[a.AdmittedBy]; b != nil {
				admitter = b.Key
			}
			if admitter != "" && !s.seatable(a.AdmittedBy) {
				return fmt.Errorf("%s would hold no seat in a constitutional proposal opened now, so it admits no one",
					a.AdmittedBy)
			}
		}
	}
	if err := person.Check(s.SwarmID, p, prev, a, admitter); err != nil {
		return err
	}
	if a.Strike && (prev.Key == "" || a.Key == prev.Key) {
		return errors.New("strike drops the votes a replaced key signed, and this binding replaces no key")
	}
	for _, text := range newKeys(prev, a.Next()) {
		k, err := person.ParseKey(text)
		if err != nil {
			return err
		}
		if s.PersonKeys[k.Fingerprint()] != nil {
			return fmt.Errorf("%s was bound in this swarm before; a key is bound once", k.Fingerprint())
		}
		if s.memberKey(k.Pub) {
			return fmt.Errorf("%s is a member's key; a key is never both a person's and a member's", k.Fingerprint())
		}
	}
	return nil
}

// bindDo applies a binding bindOK passed: the keys it replaces are retired, the keys it binds anew enter person_keys,
// and the binding is set, keeping who admitted its first key, or goes when the entry leaves it empty. With strike, the
// replaced key's votes go (strikeSigned). The maps are copied, never changed in place, so the undo log's copy of the
// state's fields keeps the old ones.
func (s *State) bindDo(p string, a person.Action) {
	prev, next := s.binding(p), a.Next()
	people, keys := maps.Clone(s.People), maps.Clone(s.PersonKeys)
	if people == nil {
		people = map[string]*Person{}
	}
	if keys == nil {
		keys = map[string]*PersonKey{}
	}
	retire(keys, leavingKeys(prev, next), s.Round)
	for _, text := range newKeys(prev, next) {
		k, _ := person.ParseKey(text) // bindOK parsed it
		keys[k.Fingerprint()] = &PersonKey{Principal: p, Round: s.Round}
	}
	if next.Empty() {
		delete(people, p)
	} else {
		admittedBy := a.AdmittedBy
		if old := people[p]; old != nil {
			admittedBy = old.AdmittedBy
		}
		people[p] = &Person{Key: next.Key, Recovery: next.Recovery, Round: s.Round, AdmittedBy: admittedBy}
	}
	s.People, s.PersonKeys = people, keys
	if a.Strike {
		s.strikeSigned(p, prev.Key)
	}
}

// retire marks each of texts retired at round in keys, a copy the caller owns.
func retire(keys map[string]*PersonKey, texts []string, round uint64) {
	for _, text := range texts {
		k, err := person.ParseKey(text)
		if err != nil {
			continue
		}
		fp := k.Fingerprint()
		if old := keys[fp]; old != nil {
			c := *old
			r := round
			c.Retired = &r
			keys[fp] = &c
		}
	}
}

// endBinding takes a principal's binding away, retiring its keys: at its removal, and when person.unbind applies.
func (s *State) endBinding(p string) {
	if s.People[p] == nil {
		return
	}
	prev := s.binding(p)
	people, keys := maps.Clone(s.People), maps.Clone(s.PersonKeys)
	delete(people, p)
	retire(keys, leavingKeys(prev, person.Binding{}), s.Round)
	s.People, s.PersonKeys = people, keys
}

// checkUnbind checks a person.unbind proposal's value: a principal with a person key bound, which is its subject. The
// people rule decides it, over seats7's electorate.
func (s *State) checkUnbind(value string) (rule, window, subject string, err error) {
	if b := s.People[value]; b == nil || b.Key == "" {
		return "", "", "", fmt.Errorf("%q has no person key bound", value)
	}
	return rulePeople, "person.unbind", value, nil
}

// canOpen7 checks what a constitutional proposal asks of its proposer beyond rules 4's: a principal with a person key,
// and no re-confirm, since a conflicted one is proposed again. A held principal's agents propose nothing, which Apply
// refuses (hold7.go).
func (s *State) canOpen7(mem *Member, reconfirms string) error {
	if reconfirms != "" {
		return errors.New("a constitutional proposal takes no re-confirm: propose it again")
	}
	if b := s.People[mem.Principal]; b == nil || b.Key == "" {
		return errors.New("a constitutional proposal is opened by a lead whose principal has a person key bound")
	}
	return nil
}

// personLeaf is the person/<principal> leaf a person.unbind changes: the key bound to the principal, "" for none.
func (s *State) personLeaf(p string) string {
	if b := s.People[p]; b != nil {
		return b.Key
	}
	return ""
}

// unbind applies a passed person.unbind (People.tla's Unbind): the binding goes and its keys are retired, the key's
// votes are struck, and the principal's seat leaves every open constitutional proposal.
func (s *State) unbind(q string) {
	key := s.People[q].Key
	s.endBinding(q)
	s.strikeSigned(q, key)
	var agents []string
	for _, id := range slices.Sorted(maps.Keys(s.Members)) {
		if s.Members[id].Principal == q {
			agents = append(agents, id)
		}
	}
	s.strikeWhere(agents, constitutionalProposal)
}
