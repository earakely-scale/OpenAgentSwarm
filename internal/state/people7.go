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
// already bound, whose agent logs a person.admit of it too, and every key bound stays in person_keys so it is never bound again. person.unbind takes a binding
// away by a constitutional proposal (constitutional7.go). The functions are named after formal/people/People.tla's
// operators: bind is Bind (bindOK's checks, then bindDo), newKeys is New, first is First, seatable is Seatable and
// unbind is Unbind.

// Person is a principal's binding under rules 7: its person key and recovery key, each a key's text or empty, the
// round the binding last changed, the principal that admitted its first key ("" for the root), and the round of that
// first key, which a change of binding keeps: the two name the binding an unbind takes away, whatever its keys are.
// Admits is whom its agents admitted and hasn't bound yet, each principal with the key it is admitted with
// (person.admit).
type Person struct {
	Key        string `json:"key,omitempty"`
	Recovery   string `json:"recovery,omitempty"`
	Round      uint64 `json:"round"`
	AdmittedBy string `json:"admitted_by,omitempty"`
	First      uint64 `json:"first,omitempty"`

	Admits map[string]string `json:"admits,omitempty"`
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
	return s.votingSeat(q) != ""
}

// votingSeat is the agent that would sit for q in a constitutional proposal opened now, or "" when q isn't seatable.
func (s *State) votingSeat(q string) string {
	if b := s.People[q]; b == nil || b.Key == "" || !s.principalVotes(q) {
		return ""
	}
	if agents, _, _ := s.seats("person.unbind", []string{q}); len(agents) == 1 {
		return agents[0]
	}
	return ""
}

// subjectSeat says whether a person.unbind of subject opened now counts its seat: it is seatable and not dormant by
// the people rule's dormancy. The seat votes nothing and stays in N, so an unbind needs the votes any other
// constitutional change needs, and a group short of two-thirds of the people can't unbind its way to it (People.tla's
// SubjectCounts).
func (s *State) subjectSeat(subject string) bool {
	a := s.votingSeat(subject)
	return a != "" && !s.dormantFor(s.Members[a], peopleDormancy)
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

// memberKey says whether pub is a member's key now: the key of a member, current or not, as the log last set it, or of a
// machine that speaks for it.
func (s *State) memberKey(pub []byte) bool {
	did := proto.DIDKey(pub)
	id, ok := s.Keys[did]
	m := s.Members[id]
	return ok && m != nil && (m.Key == did || slices.Contains(m.Machines, did))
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
// table asks for, each over the statement (person.Check); a strike only where a key is replaced, or bound where the
// binding had only its recovery key; no key bound anew that was ever bound in the swarm or is a member's key; and, for
// an admitted one, the admitter's person.admit of this principal with this key, standing now.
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
			if admitter != "" {
				if err := s.admitterOK(a.AdmittedBy); err != nil {
					return err
				}
			}
		}
	}
	if err := person.Check(s.SwarmID, p, prev, a, admitter); err != nil {
		return err
	}
	if a.Strike && (prev.Empty() || a.Key == prev.Key) {
		return errors.New("strike drops the votes a replaced key signed, and this binding replaces no key")
	}
	for _, text := range newKeys(prev, a.Next()) {
		if err := s.bindable(text); err != nil {
			return err
		}
	}
	if a.AdmittedBy != "" && s.People[a.AdmittedBy].Admits[p] != a.Key {
		return fmt.Errorf("no current admission of %s with this key by an agent of %s: a first binding needs its "+
			"admitter's person.admit beside its person's signature", p, a.AdmittedBy)
	}
	return nil
}

// bindable says why the swarm couldn't bind the key text anew, or nil: it was bound before, or is a member's key.
func (s *State) bindable(text string) error {
	k, err := person.ParseKey(text)
	switch {
	case err != nil:
		return err
	case s.PersonKeys[k.Fingerprint()] != nil:
		return fmt.Errorf("%s was bound in this swarm before; a key is bound once", k.Fingerprint())
	case s.memberKey(k.Pub):
		return fmt.Errorf("%s is a member's key; a key is never both a person's and a member's", k.Fingerprint())
	}
	return nil
}

// admitterOK says why q, a principal with a person key bound, admits no one now, or nil: it would hold no seat in a
// constitutional proposal opened now, or a case holds it.
func (s *State) admitterOK(q string) error {
	if !s.seatable(q) {
		return fmt.Errorf("%s would hold no seat in a constitutional proposal opened now, so it admits no one", q)
	}
	if h := s.Holds[q]; h != nil {
		return fmt.Errorf("%s is held by case %s since round %d, so it admits no one until the case closes", q, h.Case,
			h.Round)
	}
	return nil
}

// admit applies a person.admit entry under rules 7 (People.tla's Admit): an agent of the admitting principal names the
// principal it admits and the key of its first binding, which that binding needs beside the admitting person's
// signature, so neither a stolen person key nor an agent alone admits anyone. It returns the principal admitted.
func (s *State) admit(mem *Member, act proto.Action) (string, error) {
	var a struct {
		Principal string `json:"principal"`
		Key       string `json:"key"`
	}
	if err := s.read(act, &a); err != nil {
		return "", err
	}
	if err := s.admitOK(mem, a.Principal, a.Key); err != nil {
		return a.Principal, err
	}
	people := maps.Clone(s.People)
	b := *people[mem.Principal]
	b.Admits = maps.Clone(b.Admits)
	if b.Admits == nil {
		b.Admits = map[string]string{}
	}
	b.Admits[a.Principal] = a.Key
	people[mem.Principal] = &b
	s.People = people
	return a.Principal, nil
}

// CanAdmit says why the state wouldn't apply a person.admit of principal with key that agent sends now, or nil: what a
// bridge asks before it logs one.
func (s *State) CanAdmit(agent, principal, key string) error {
	if s.RulesIn() < 7 {
		return fmt.Errorf("rules %d keeps person.admit unread; rules 7 reads it", s.RulesIn())
	}
	mem := s.Members[agent]
	if mem == nil || mem.Left || mem.Removed {
		return fmt.Errorf("%s isn't a current member", agent)
	}
	return s.admitOK(mem, principal, key)
}

// admitOK checks a person.admit mem sends: by an agent that isn't custodial, whose principal may admit (admitterOK); of
// another principal, a current member's, with no binding; with a key the swarm could bind; and not one it holds
// already. An admission of the same principal with another key replaces the one before.
func (s *State) admitOK(mem *Member, principal, key string) error {
	q := mem.Principal
	b := s.People[q]
	switch {
	case mem.Custodial:
		return errors.New("a custodial agent admits no one: an admission is by an agent of the admitting person")
	case b == nil || b.Key == "":
		return fmt.Errorf("the admitting principal %s has no person key bound", q)
	case principal == q:
		return errors.New("a principal doesn't admit itself")
	}
	if err := s.admitterOK(q); err != nil {
		return err
	}
	current := false
	for _, m := range s.Members { // a set: the order doesn't matter
		current = current || m.Principal == principal && !m.Left && !m.Removed
	}
	switch {
	case !current:
		return fmt.Errorf("%q isn't a current member's principal", principal)
	case s.People[principal] != nil:
		return fmt.Errorf("%s has a binding, so no admission is due", principal)
	case b.Admits[principal] == key && key != "":
		return fmt.Errorf("%s admits %s with this key already", q, principal)
	}
	return s.bindable(key)
}

// dropAdmits takes every admission of p out of people, a copy the caller owns: p is bound, or was removed.
func dropAdmits(people map[string]*Person, p string) {
	for q, b := range people { // a set: the order doesn't matter
		if _, ok := b.Admits[p]; !ok {
			continue
		}
		c := *b
		if c.Admits = maps.Clone(b.Admits); len(c.Admits) == 1 {
			c.Admits = nil
		} else {
			delete(c.Admits, p)
		}
		people[q] = &c
	}
}

// bindDo applies a binding bindOK passed: the keys it replaces are retired, the keys it binds anew enter person_keys,
// and the binding is set, keeping who admitted its first key and when, or goes when the entry leaves it empty. With
// strike, the replaced key's votes go; when the recovery key signs it, those of every key the principal retired go, so
// a thief that replaced or removed the key it stole keeps none (strikeSigned); and the principal's admissions not bound
// yet end. The maps are copied, never changed in place, so the undo log's copy of the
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
		b := &Person{Key: next.Key, Recovery: next.Recovery, Round: s.Round, AdmittedBy: a.AdmittedBy, First: s.Round}
		if old := people[p]; old != nil {
			b.AdmittedBy, b.First = old.AdmittedBy, old.First
			if !a.Strike { // a strike says the key was stolen, and what its thief's agent admitted with it goes
				b.Admits = old.Admits
			}
		}
		people[p] = b
		dropAdmits(people, p)
	}
	s.People, s.PersonKeys = people, keys
	if a.Strike {
		if signedByKey(a, prev.Recovery) {
			s.strikeSigned(p, s.retiredKeys(p))
		} else {
			s.strikeSigned(p, fingerprintSet(prev.Key))
		}
	}
}

// signedByKey says whether a carries a signature by key, a key text or "".
func signedByKey(a person.Action, key string) bool {
	k, err := person.ParseKey(key)
	return err == nil && slices.ContainsFunc(a.Sigs, func(sig person.Sig) bool { return sig.Key == k.Fingerprint() })
}

// fingerprintSet is the set of key's fingerprint, key being a bound key's text.
func fingerprintSet(key string) map[string]bool {
	k, err := person.ParseKey(key)
	if err != nil {
		return nil
	}
	return map[string]bool{k.Fingerprint(): true}
}

// retiredKeys are the fingerprints of every key p had bound and has no more.
func (s *State) retiredKeys(p string) map[string]bool {
	out := map[string]bool{}
	for fp, k := range s.PersonKeys { // a set: the order doesn't matter
		if k.Principal == p && k.Retired != nil {
			out[fp] = true
		}
	}
	return out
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

// endBinding takes a principal's binding away, retiring its keys, and the admissions it made and those of it: at its
// removal, and when person.unbind applies.
func (s *State) endBinding(p string) {
	people, keys := maps.Clone(s.People), maps.Clone(s.PersonKeys)
	dropAdmits(people, p)
	if s.People[p] == nil {
		s.People = people
		return
	}
	prev := s.binding(p)
	delete(people, p)
	retire(keys, leavingKeys(prev, person.Binding{}), s.Round)
	s.People, s.PersonKeys = people, keys
}

// checkUnbind checks a person.unbind proposal's value: a principal with a binding, a recovery key alone included, which
// is its subject. The people rule decides it, over seats7's electorate and the subject's silent seat (subjectSeat).
func (s *State) checkUnbind(value string) (rule, window, subject string, err error) {
	if s.People[value] == nil {
		return "", "", "", fmt.Errorf("%q has no person key bound, nor a recovery key", value)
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

// personLeaf is the person/<principal> leaf a person.unbind changes: the principal's binding, named by who admitted it
// and the round of its first key, or nil for none. The keys aren't in it, so a change of key while an unbind is open
// doesn't end the unbind; a binding emptied, or one admitted anew, does.
func (s *State) personLeaf(p string) any {
	b := s.People[p]
	if b == nil {
		return nil
	}
	return map[string]any{"admitted_by": b.AdmittedBy, "first": b.First}
}

// unbind applies a passed person.unbind (People.tla's Unbind): the binding goes and its keys are retired, the votes any
// of the principal's keys signed are struck, and its seat leaves every open constitutional proposal.
func (s *State) unbind(q string) {
	s.endBinding(q)
	s.strikeSigned(q, s.retiredKeys(q))
	var agents []string
	for _, id := range slices.Sorted(maps.Keys(s.Members)) {
		if s.Members[id].Principal == q {
			agents = append(agents, id)
		}
	}
	s.strikeWhere(agents, constitutionalProposal)
}
