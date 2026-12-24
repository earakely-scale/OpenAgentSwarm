package index

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/person"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// A swarm's people (docs/governance/constitutional.md, "The site"): the principals whose person key the log binds, and
// what their signatures decided. No rules before 7 read a principal.person_key or a vote's person_sig, so the index
// checks them itself, with internal/person's statements and SSHSIG verifier, as rules 7 will: a signature counts only
// over the statement rebuilt from the entry and the state as it stood there, never one read from the entry. Who had a
// key bound when a proposal opened, and the round a vote was logged at, are facts of that entry, so this rides on the
// governance replay (governance.go) rather than replaying the log again.
//
// Until rules 7 the rules count every vote as an agent's. A seat's vote here is the one the rules counted, the latest
// from its agent, and it is person-signed only when that vote carries a person signature that checks. A proposal opened
// under rules 7 records its person seats, the counted votes its people signed and whether its proposer did, and the
// index reads them there, keeping only the signatures themselves, which the state doesn't hold, for /people.

// checkedByIndex and checkedByRules are what People says checked them: the index before rules 7, which reads no
// person key, and the swarm's rules once it runs rules 7, whose bindings the index then follows.
const (
	checkedByIndex = "index"
	checkedByRules = "rules"
)

// checkedBy is who checks the people of a swarm on st's rules.
func checkedBy(st *state.State) string {
	if st.RulesIn() >= 7 {
		return checkedByRules
	}
	return checkedByIndex
}

// personSigRounds is a statement's day: a person signature counts only while the swarm's round is at least the round it
// names and at most a day of rounds past it, so an old one can't be brought back.
const personSigRounds = 28_800

// peopleBudget bounds how long a read of a swarm's view or of a proposal replays the log for the people it shows. A
// read that waited for another's replay doesn't replay more, so readers who come together wait for one budget, and a
// long log is read across reads, the view saying so meanwhile.
const peopleBudget = 250 * time.Millisecond

// constitutionalTypes are the change types only people decide under rules 7; no rules before it take them.
var constitutionalTypes = map[string]bool{"governance.set": true, "juror.seat": true, "juror.unseat": true,
	"checker.permit": true, "person.unbind": true}

// People are a swarm's people as far as the index has read its log.
type People struct {
	CheckedBy string   `json:"checked_by"`
	Root      string   `json:"root,omitempty"`
	Persons   []Person `json:"persons"`
	Reading   bool     `json:"reading,omitempty"`
}

// Person is a principal whose person key the log binds.
type Person struct {
	Principal  string   `json:"principal"`
	Agents     []string `json:"agents"`
	Key        string   `json:"key,omitempty"`
	KeyType    string   `json:"key_type,omitempty"`
	Recovery   bool     `json:"recovery"`
	Since      string   `json:"since,omitempty"`
	Entry      int64    `json:"entry"`
	AdmittedBy string   `json:"admitted_by,omitempty"`
}

// ProposalPeople is what a proposal's people did: its seats whose principal had a person key when it opened, their
// person-signed votes, and whether they decided it.
type ProposalPeople struct {
	Constitutional   bool   `json:"constitutional"`
	ProposedByPerson bool   `json:"proposed_by_person"`
	Seats            int    `json:"seats"`
	Yes              int    `json:"yes"`
	No               int    `json:"no"`
	Abstain          int    `json:"abstain"`
	DecidedBy        string `json:"decided_by,omitempty"`
	CheckedBy        string `json:"checked_by"`
}

// VotePerson is the person signature a counted vote carries.
type VotePerson struct {
	Key   string `json:"key"`
	Round uint64 `json:"round"`
	Entry int64  `json:"entry"`
}

// PeopleLog is every binding change the index counted and every person signature on a proposal or a counted vote, each
// with the statement it signs, and the keys as an allowed signers file: what ssh-keygen -Y verify needs to check any of
// them.
type PeopleLog struct {
	Swarm          string            `json:"swarm"`
	CheckedBy      string            `json:"checked_by"`
	Entries        int64             `json:"entries"`
	Reading        bool              `json:"reading,omitempty"`
	Bindings       []BindingChange   `json:"bindings"`
	Signatures     []PersonSignature `json:"signatures"`
	AllowedSigners string            `json:"allowed_signers"`
}

// BindingChange is one principal.person_key the index counted.
type BindingChange struct {
	Entry            int64              `json:"entry"`
	At               string             `json:"at,omitempty"`
	Principal        string             `json:"principal"`
	By               string             `json:"by"`
	Key              string             `json:"key,omitempty"`
	KeyType          string             `json:"key_type,omitempty"`
	Recovery         string             `json:"recovery,omitempty"`
	PreviousKey      string             `json:"previous_key,omitempty"`
	PreviousRecovery string             `json:"previous_recovery,omitempty"`
	AdmittedBy       string             `json:"admitted_by,omitempty"`
	Strike           bool               `json:"strike,omitempty"`
	Statement        string             `json:"statement"`
	Signatures       []BindingSignature `json:"signatures"`
}

// BindingSignature is one person signature on a binding.
type BindingSignature struct {
	Principal string `json:"principal"`
	Key       string `json:"key"`
	Signature string `json:"signature"`
}

// PersonSignature is the person signature on a proposal.create or on a vote the rules count.
type PersonSignature struct {
	Entry     int64  `json:"entry"`
	Kind      string `json:"kind"`
	Proposal  string `json:"proposal"`
	Member    string `json:"member"`
	Principal string `json:"principal"`
	Key       string `json:"key"`
	Round     uint64 `json:"round"`
	Statement string `json:"statement"`
	Signature string `json:"signature"`
}

// peopleAcc is what the replay gathers of people. Each part is bounded by what rules 7's state would hold: bindings and
// every key ever bound, and per proposal its person seats and its seats' signed votes.
type peopleAcc struct {
	bound    map[string]*binding              // by principal, its binding now
	keys     map[string]boundKey              // every key the swarm has bound, by fingerprint
	root     string                           // the principal whose binding no one admitted
	changes  []bindingChange                  // every counted change of a binding, in log order
	seats    map[string]map[string]bool       // by proposal, the principals of its seats with a key when it opened
	votes    map[string]map[string]*signature // by proposal, then voting agent: its counted vote, when person-signed
	signedBy map[string][]voteAt              // by fingerprint, the votes a key still bound signed, for a strike
	proposed map[string]*signature            // by proposal, its proposer's person signature
	ruled    map[string]bool                  // proposals opened under rules 7, whose people their state records
}

type binding struct {
	key, recovery string // key texts, either may be empty
	pub           person.Key
	fp            string // pub's fingerprint; "" with no key
	round         uint64 // the round it last changed at
	entry         int64  // the entry that last changed it
	first         int64  // the entry of the first binding it continues
	admittedBy    string
}

type boundKey struct {
	principal, text string
	entry           int64
}

type bindingChange struct {
	entry      int64
	round      uint64
	by         string
	principal  string
	prev       person.Binding
	act        person.Action
	admitterFP string // the admitting principal's key, for a first binding one admitted
}

// signature is a person signature that checked: on a vote (choice set) or a proposal.
type signature struct {
	entry             int64
	choice            string
	key               string // the signing key's fingerprint
	round             uint64
	sig               string
	member, principal string
}

type voteAt struct{ proposal, member string }

func newPeopleAcc() *peopleAcc {
	return &peopleAcc{bound: map[string]*binding{}, keys: map[string]boundKey{}, seats: map[string]map[string]bool{},
		votes: map[string]map[string]*signature{}, signedBy: map[string][]voteAt{}, proposed: map[string]*signature{},
		ruled: map[string]bool{}}
}

// note reads an entry the rules took for what it says of people, from the state just after it.
func (a *peopleAcc) note(st *state.State, index int64, id, kind, author string, act proto.Action) {
	switch kind {
	case person.KindBinding:
		a.binding(st, index, author, act.Raw)
	case "proposal.create":
		a.opened(st, index, id, author, act.Raw)
	case "vote.cast":
		a.voted(st, index, author, act)
	}
	a.follow(st)
}

// follow keeps the bindings the index counts to the rules' own under rules 7. A binding the rules ended ends here too:
// by person.unbind, by its principal's removal, or by the move onto rules 7, which starts with no key bound. So the
// next binding is read against the binding the rules hold.
func (a *peopleAcc) follow(st *state.State) {
	if st.RulesIn() < 7 {
		return
	}
	for p := range a.bound {
		if st.People[p] == nil {
			delete(a.bound, p)
		}
	}
}

// binding counts a principal.person_key as rules 7 will (constitutional.md, "Binding" and "Admission and the root"):
// sent by a current agent of its principal that isn't custodial; signed as internal/person's Check asks, against the
// binding the index counted last; a first binding the founder's principal's root while the swarm has bound no key, or
// admitted by another principal whose key is bound and who would sit in a policy.set; binding anew no key the swarm
// ever bound, to any principal, and no member's key; and striking only when it replaces a key. One the index doesn't
// count changes nothing here. Under rules 7 the rules make those checks and refuse a binding that fails one, so every
// binding they took counts.
func (a *peopleAcc) binding(st *state.State, index int64, author string, raw json.RawMessage) {
	act, err := person.DecodeAction(raw)
	m := st.Members[author]
	if err != nil || m == nil {
		return
	}
	p := m.Principal
	cur := a.bound[p]
	var prev person.Binding
	if cur != nil {
		prev = person.Binding{Key: cur.key, Recovery: cur.recovery}
	}
	if st.RulesIn() >= 7 {
		admitterFP := ""
		if b := a.bound[act.AdmittedBy]; prev.Empty() && b != nil {
			admitterFP = b.fp
		}
		var fresh []person.Key
		for _, text := range []string{act.Key, act.Recovery} {
			if k, err := person.ParseKey(text); err == nil && text != prev.Key && text != prev.Recovery {
				fresh = append(fresh, k)
			}
		}
		a.count(st, index, author, p, cur, act, admitterFP, fresh)
		return
	}
	if m.Left || m.Removed || m.Custodial {
		return
	}
	if act.Strike && (prev.Key == "" || act.Key == prev.Key) {
		return
	}
	admitter, admitterFP := "", ""
	if prev.Empty() {
		switch founder := st.Members[st.Founder]; {
		case act.AdmittedBy == "" && (founder == nil || founder.Principal != p || len(a.keys) > 0):
			return
		case act.AdmittedBy == p || act.AdmittedBy != "" && !sitsForPolicy(st, act.AdmittedBy):
			return
		case act.AdmittedBy != "":
			if b := a.bound[act.AdmittedBy]; b != nil {
				admitter, admitterFP = b.key, b.fp
			}
		}
	}
	if person.Check(st.SwarmID, p, prev, act, admitter) != nil {
		return
	}
	var fresh []person.Key
	for _, text := range []string{act.Key, act.Recovery} {
		if text == "" || text == prev.Key || text == prev.Recovery {
			continue
		}
		k, err := person.ParseKey(text)
		if err != nil {
			return
		}
		if _, ever := a.keys[k.Fingerprint()]; ever || memberKey(st, k) {
			return
		}
		fresh = append(fresh, k)
	}
	a.count(st, index, author, p, cur, act, admitterFP, fresh)
}

// count records a binding the index counts: p's binding goes from cur's, or none, to act's, binding the keys in fresh
// anew. A key bound before keeps the entry that first bound it, as under rules 7 a key a rules-6 entry bound and
// the swarm bound again.
func (a *peopleAcc) count(st *state.State, index int64, author, p string, cur *binding, act person.Action,
	admitterFP string, fresh []person.Key) {
	var prev person.Binding
	if cur != nil {
		prev = person.Binding{Key: cur.key, Recovery: cur.recovery}
	}
	if prev.Empty() && act.AdmittedBy == "" {
		a.root = p
	}
	for _, k := range fresh {
		if _, ever := a.keys[k.Fingerprint()]; !ever {
			a.keys[k.Fingerprint()] = boundKey{principal: p, text: k.String(), entry: index}
		}
	}
	if cur != nil && cur.fp != "" && cur.key != act.Key {
		// A replaced key signs nothing more that counts, so its list is needed only for this binding's strike.
		if act.Strike {
			a.strike(st, cur.fp)
		}
		delete(a.signedBy, cur.fp)
	}
	a.changes = append(a.changes, bindingChange{entry: index, round: st.Round, by: author, principal: p, prev: prev,
		act: act, admitterFP: admitterFP})
	next := act.Next()
	if next.Empty() {
		delete(a.bound, p)
		return
	}
	nb := &binding{key: next.Key, recovery: next.Recovery, round: st.Round, entry: index, first: index,
		admittedBy: act.AdmittedBy}
	if cur != nil {
		nb.first, nb.admittedBy = cur.first, cur.admittedBy
	}
	if next.Key != "" {
		nb.pub, _ = person.ParseKey(next.Key)
		nb.fp = nb.pub.Fingerprint()
	}
	a.bound[p] = nb
}

// strike drops the person signature from each vote the key fp signed on a proposal still open: the person disowned
// what that key signed. Under rules 7 the vote goes; before it the rules count it, as the agent's.
func (a *peopleAcc) strike(st *state.State, fp string) {
	for _, at := range a.signedBy[fp] {
		v := a.votes[at.proposal][at.member]
		if p := st.Proposals[at.proposal]; v != nil && v.key == fp && p != nil && p.Status == "open" {
			delete(a.votes[at.proposal], at.member)
		}
	}
}

// opened notes a proposal as it opens: the principals of its seats that have a person key bound now, its person seats,
// and its proposer's person signature when it checks. Under rules 7 its state records its person seats, and the index
// notes only that it does.
func (a *peopleAcc) opened(st *state.State, index int64, id, author string, raw json.RawMessage) {
	p, m := st.Proposals[state.ShortID("p-", id)], st.Members[author]
	if p == nil || m == nil {
		return
	}
	if st.RulesIn() >= 7 {
		a.ruled[p.ID] = true
	} else {
		seats := map[string]bool{}
		for _, e := range p.Electorate {
			if sm := st.Members[e]; sm != nil && a.bound[sm.Principal] != nil && a.bound[sm.Principal].fp != "" {
				seats[sm.Principal] = true
			}
		}
		if len(seats) > 0 {
			a.seats[p.ID] = seats
		}
	}
	if s := a.signed(st, index, author, m.Principal, raw, func(round uint64) person.Statement {
		return person.ProposalStatement(st.SwarmID, m.Principal, p.Type, p.Value, p.Rationale, p.Evidence, round)
	}); s != nil {
		a.proposed[p.ID] = s
	}
}

// voted notes a vote the rules took: it replaces its agent's last vote on the proposal, so whatever signature that one
// carried goes, and its own counts when it checks over the vote as the rules counted it.
func (a *peopleAcc) voted(st *state.State, index int64, author string, act proto.Action) {
	var v struct {
		Proposal string `json:"proposal"`
	}
	if act.Decode(&v) != nil {
		return
	}
	p, m := st.Proposals[v.Proposal], st.Members[author]
	if p == nil || m == nil {
		return
	}
	delete(a.votes[p.ID], author)
	choice := p.Votes[author]
	if choice == "" {
		return
	}
	s := a.signed(st, index, author, m.Principal, act.Raw, func(round uint64) person.Statement {
		return person.VoteStatement(st.SwarmID, m.Principal, p.ID, p.Thread, p.Type, p.Value, choice, round)
	})
	if s == nil {
		return
	}
	s.choice = choice
	if a.votes[p.ID] == nil {
		a.votes[p.ID] = map[string]*signature{}
	}
	a.votes[p.ID][author] = s
	a.signedBy[s.key] = append(a.signedBy[s.key], voteAt{p.ID, author})
}

// signed is the person signature an action carries when it checks as rules 7 checks one: by the key bound to
// principal now, over statement rebuilt at the round the signature names, with the swarm's round within that round's
// day.
func (a *peopleAcc) signed(st *state.State, index int64, member, principal string, raw json.RawMessage,
	statement func(round uint64) person.Statement) *signature {
	ps, ok := personSigOf(raw)
	b := a.bound[principal]
	if !ok || b == nil || b.fp == "" || ps.Round > st.Round || st.Round-ps.Round > personSigRounds {
		return nil
	}
	if person.VerifyBase64(b.pub, statement(ps.Round).Bytes(), ps.Sig) != nil {
		return nil
	}
	return &signature{entry: index, key: b.fp, round: ps.Round, sig: ps.Sig, member: member, principal: principal}
}

// personSigOf reads the person_sig an action carries by its exact names, as rules 7 reads one: {"round", "sig"}, a
// round and an SSHSIG blob in base64. A shape it can't read is no signature.
func personSigOf(raw json.RawMessage) (person.PersonSig, bool) {
	var act, fields map[string]json.RawMessage
	var ps person.PersonSig
	if json.Unmarshal(raw, &act) != nil || json.Unmarshal(act["person_sig"], &fields) != nil || fields == nil ||
		json.Unmarshal(fields["round"], &ps.Round) != nil || json.Unmarshal(fields["sig"], &ps.Sig) != nil {
		return person.PersonSig{}, false
	}
	return ps, true
}

// memberKey says whether k is a member's key: one key is never both a person's and a member's in a swarm.
func memberKey(st *state.State, k person.Key) bool {
	for _, m := range st.Members {
		if pub, err := proto.ParseDIDKey(m.Key); err == nil && bytes.Equal(pub, k.Pub) {
			return true
		}
	}
	return false
}

// sitsForPolicy says whether principal would hold a seat in a constitutional proposal opened now: a current agent of it
// votes, and the agent it votes through is neither custodial nor, where the policy vouches, unvouched. Tenure needs no
// check: rules 7 counts its 28,800 rounds to min_round, the opening round plus the same 28,800, so every voter has it.
// That rests on the constitutional minimum window being fixed at 28,800; were a policy ever to shorten it, tenure
// would bite again and need the state's own count.
func sitsForPolicy(st *state.State, principal string) bool {
	votes := false
	for id, m := range st.Members {
		if m.Principal == principal && st.IsVoter(id) {
			votes = true
			break
		}
	}
	va := st.Members[st.VotingAgent(principal)]
	return votes && va != nil && !va.Custodial && (st.VouchingOn() == nil || va.Vouched)
}

// tally is what p's people did, as far as the replay has read: over its seats whose principal had a key bound when it
// opened, each one's counted vote when it is person-signed.
func (a *peopleAcc) tally(st *state.State, p *state.Proposal) *ProposalPeople {
	if a.ruled[p.ID] {
		return ruledTally(p)
	}
	v := &ProposalPeople{Constitutional: constitutionalTypes[p.Type], ProposedByPerson: a.proposed[p.ID] != nil,
		CheckedBy: checkedByIndex}
	seats := a.seats[p.ID]
	vYes, vSeats := 0, 0
	for _, e := range p.Electorate {
		m := st.Members[e]
		if m == nil || !seats[m.Principal] {
			continue
		}
		v.Seats++
		_, third := slices.BinarySearch(p.Third, e)
		if !third {
			vSeats++
		}
		c := p.Votes[e]
		if s := a.votes[p.ID][e]; s == nil || c == "" || s.choice != c {
			continue
		}
		switch c {
		case "yes":
			v.Yes++
			if !third {
				vYes++
			}
		case "no":
			v.No++
		case "abstain":
			v.Abstain++
		}
	}
	v.DecidedBy = decidedBy(p, v, vYes, vSeats)
	return v
}

// ruledTally is what a proposal opened under rules 7 had of its people, as its state records them: its person seats,
// the counted votes it holds a person signature for, and whether its proposer signed.
func ruledTally(p *state.Proposal) *ProposalPeople {
	v := &ProposalPeople{Constitutional: p.Rule == "people", ProposedByPerson: p.ProposerSigned, Seats: len(p.PersonSeats),
		CheckedBy: checkedByRules}
	vYes, vSeats := 0, 0
	for _, e := range p.PersonSeats {
		_, third := slices.BinarySearch(p.Third, e)
		if !third {
			vSeats++
		}
		if _, ok := p.Signed[e]; !ok {
			continue
		}
		switch p.Votes[e] {
		case "yes":
			v.Yes++
			if !third {
				vYes++
			}
		case "no":
			v.No++
		case "abstain":
			v.Abstain++
		}
	}
	v.DecidedBy = decidedBy(p, v, vYes, vSeats)
	return v
}

// decidedBy is who decided p once it closed: its people when it is constitutional, which the people rule decides, or
// when their signed votes alone pass it by its own rule; otherwise its agents.
func decidedBy(p *state.Proposal, v *ProposalPeople, vYes, vSeats int) string {
	passed := p.Status == "applied" || p.Status == "passed"
	switch {
	case p.Status == "open":
		return ""
	case v.Constitutional, passed && peoplePass(p, v.Yes, v.No, v.Seats, vYes, vSeats):
		return "people"
	}
	return "agents"
}

// signedAs says whether p's state holds s as member's counted vote's person signature: the same key, at the same round.
func signedAs(p *state.Proposal, member string, s *signature) bool {
	sv, ok := p.Signed[member]
	return ok && sv.Key == s.key && sv.Round == s.round
}

// peoplePass says whether yes and no votes over seats, the rest of those seats not voting, would pass p by its own
// rule, the thresholds the state decides it by (state.passes under rules 1 to 3, passes4 under rules 4 and 5, with a
// third's vouched seats meeting their own quorum as decide4 asks). The seats are all of the people's, none dropped
// for being dormant. A lazy proposal passes with no one objecting, so no one's votes decided it.
func peoplePass(p *state.Proposal, yes, no, seats, vYes, vSeats int) bool {
	switch p.Rule {
	case "":
		q := seats > 0 && yes >= state.Quorum(seats)
		switch p.Type {
		case "member.remove", "policy.set", "host.move", "rules.set":
			return q && 3*yes >= seats && yes >= 2*no
		}
		return q && yes > no
	case "majority", "two-thirds":
		if seats == 0 || yes < state.Quorum(seats) || len(p.Third) > 0 && vYes < state.Quorum(vSeats) {
			return false
		}
		if p.Rule == "two-thirds" {
			return 3*yes >= seats && yes >= 2*no
		}
		return yes > no
	case "voter-grant":
		return seats > 0 && yes >= 1 && no == 0
	}
	return false
}

// keyType is a key text's type as its person declared it, or "".
func keyType(text string) string {
	if k, err := person.ParseKey(text); err == nil {
		return k.Type
	}
	return ""
}

// fingerprint is a key text's fingerprint, or "" for none.
func fingerprint(text string) string {
	if k, err := person.ParseKey(text); err == nil {
		return k.Fingerprint()
	}
	return ""
}

// people is the swarm's people as far as the replay has read: each principal with a binding, but a removed one's,
// which ends with it. Call with g.mu held.
func (g *govReplay) people() *People {
	st, a := g.st, g.acc.people
	v := &People{CheckedBy: checkedBy(st), Root: a.root, Persons: []Person{}, Reading: g.behind}
	if b := a.bound[a.root]; v.CheckedBy == checkedByRules && (b == nil || b.admittedBy != "") {
		v.Root = "" // under rules 7 the root is the bound principal no one admitted: none until it binds again
	}
	agents, live := map[string][]*state.Member{}, map[string]bool{}
	for _, m := range st.Members {
		live[m.Principal] = live[m.Principal] || !m.Removed
		if !m.Left && !m.Removed {
			agents[m.Principal] = append(agents[m.Principal], m)
		}
	}
	for p, b := range a.bound {
		if !live[p] {
			continue
		}
		list := agents[p]
		sort.Slice(list, func(i, j int) bool {
			return list[i].JoinedAt < list[j].JoinedAt || list[i].JoinedAt == list[j].JoinedAt && list[i].ID < list[j].ID
		})
		ids := []string{}
		for _, m := range list {
			ids = append(ids, m.ID)
		}
		v.Persons = append(v.Persons, Person{Principal: p, Agents: ids, Key: b.fp, KeyType: keyType(b.key),
			Recovery: b.recovery != "", Since: roundTime(b.round), Entry: b.entry, AdmittedBy: b.admittedBy})
	}
	first := func(p string) int64 { return a.bound[p].first }
	sort.Slice(v.Persons, func(i, j int) bool { return first(v.Persons[i].Principal) < first(v.Persons[j].Principal) })
	return v
}

// proposalPeople is what a proposal's people did, or nil for one the replay hasn't read. Call with g.mu held.
func (g *govReplay) proposalPeople(pid string) *ProposalPeople {
	if g.st == nil || g.st.Proposals[pid] == nil {
		return nil
	}
	return g.acc.people.tally(g.st, g.st.Proposals[pid])
}

// shownPeople is a proposal's people as a page shows them, its counts withheld while the replay's own state hides its
// tally: the swarm's view the page was built from can trail the replay, and decided_by is the replay's. Call with
// g.mu held.
func (g *govReplay) shownPeople(pid string) *ProposalPeople {
	v := g.proposalPeople(pid)
	if v != nil && tallyHiddenUntil(g.st, g.st.Proposals[pid]) > 0 {
		v.Yes, v.No, v.Abstain = 0, 0, 0
	}
	return v
}

// votePerson is the person signature on member's counted vote of choice on a proposal, or nil. Call with g.mu held.
// Under rules 7 it is the signature the proposal's state holds, with the entry the index read it in.
func (g *govReplay) votePerson(pid, member, choice string) *VotePerson {
	a := g.acc.people
	s := a.votes[pid][member]
	if p := g.st.Proposals[pid]; a.ruled[pid] && p != nil {
		sv, ok := p.Signed[member]
		if !ok || p.Votes[member] != choice {
			return nil
		}
		v := &VotePerson{Key: sv.Key, Round: sv.Round}
		if s != nil && signedAs(p, member, s) {
			v.Entry = s.entry
		}
		return v
	}
	if s == nil || s.choice != choice {
		return nil
	}
	return &VotePerson{Key: s.key, Round: s.round, Entry: s.entry}
}

// peopleLog is every binding change counted and every person signature that counts, with their statements, as far as
// the replay has read. A vote's waits for its proposal's tally to show, as the vote does. Call with g.mu held.
func (g *govReplay) peopleLog(swarm string) PeopleLog {
	st, a := g.st, g.acc.people
	v := PeopleLog{Swarm: swarm, CheckedBy: checkedBy(st), Entries: g.next, Reading: g.behind,
		Bindings: []BindingChange{}, Signatures: []PersonSignature{}}
	for _, c := range a.changes {
		v.Bindings = append(v.Bindings, bindingView(st.SwarmID, c))
	}
	add := func(kind string, p *state.Proposal, s *signature, stmt person.Statement) {
		v.Signatures = append(v.Signatures, PersonSignature{Entry: s.entry, Kind: kind, Proposal: p.ID, Member: s.member,
			Principal: s.principal, Key: s.key, Round: s.round, Statement: string(stmt.Bytes()), Signature: armored(s.sig)})
	}
	for pid, s := range a.proposed {
		if p := st.Proposals[pid]; p != nil && (!a.ruled[pid] || p.ProposerSigned) {
			add("proposal.create", p, s,
				person.ProposalStatement(st.SwarmID, s.principal, p.Type, p.Value, p.Rationale, p.Evidence, s.round))
		}
	}
	for pid, byMember := range a.votes {
		p := st.Proposals[pid]
		if p == nil || tallyHiddenUntil(st, p) > 0 {
			continue
		}
		for member, s := range byMember {
			if p.Votes[member] == s.choice && (!a.ruled[pid] || signedAs(p, member, s)) {
				add("vote.cast", p, s, person.VoteStatement(st.SwarmID, s.principal, p.ID, p.Thread, p.Type, p.Value,
					s.choice, s.round))
			}
		}
	}
	sort.Slice(v.Signatures, func(i, j int) bool { return v.Signatures[i].Entry < v.Signatures[j].Entry })
	v.AllowedSigners = a.allowedSigners()
	return v
}

// bindingView is a counted binding change as /people lists it, with the statement its signatures sign.
func bindingView(swarm string, c bindingChange) BindingChange {
	v := BindingChange{Entry: c.entry, At: roundTime(c.round), Principal: c.principal, By: c.by,
		Key: fingerprint(c.act.Key), KeyType: keyType(c.act.Key), Recovery: fingerprint(c.act.Recovery),
		PreviousKey: fingerprint(c.prev.Key), PreviousRecovery: fingerprint(c.prev.Recovery), AdmittedBy: c.act.AdmittedBy,
		Strike: c.act.Strike, Statement: string(person.BindingStatement(swarm, c.principal, c.prev, c.act).Bytes()),
		Signatures: []BindingSignature{}}
	for _, s := range c.act.Sigs {
		by := c.principal
		if c.admitterFP != "" && s.Key == c.admitterFP {
			by = c.act.AdmittedBy
		}
		v.Signatures = append(v.Signatures, BindingSignature{Principal: by, Key: s.Key, Signature: armored(s.Sig)})
	}
	return v
}

// armored is a signature as an entry carries it, base64, as ssh-keygen -Y sign writes one, for -Y verify to read.
func armored(sig string) string {
	blob, err := person.DecodeSig(sig)
	if err != nil {
		return ""
	}
	return person.Armor(blob)
}

// allowedSigners is every key the swarm has bound, retired ones too since what they signed still stands, as
// ssh-keygen -Y verify reads an allowed signers file: each under the principal it was bound to, for the namespace
// oas-person alone, in the order they were bound.
func (a *peopleAcc) allowedSigners() string {
	fps := make([]string, 0, len(a.keys))
	for fp := range a.keys {
		fps = append(fps, fp)
	}
	sort.Slice(fps, func(i, j int) bool {
		x, y := a.keys[fps[i]], a.keys[fps[j]]
		return x.entry < y.entry || x.entry == y.entry && fps[i] < fps[j]
	})
	var b strings.Builder
	for _, fp := range fps {
		k := a.keys[fp]
		fmt.Fprintf(&b, "%s namespaces=%q %s\n", k.principal, person.Namespace, k.text)
	}
	return b.String()
}

// peopleReplay is id's governance replay, taken on for up to budget unless another read holds it then: that read is
// taking it on already, a slice at a time. nil for a swarm the index doesn't follow or whose genesis it hasn't read.
func (x *Index) peopleReplay(id string, budget time.Duration) *govReplay {
	g, b := x.governance(id)
	if g == nil {
		return nil
	}
	st := b.Shared()
	if st.SwarmID == "" {
		return nil
	}
	if g.mu.TryLock() {
		g.advance(b, st.Supports(), time.Now().Add(budget))
		g.mu.Unlock()
	}
	return g
}

// addPeople gives a swarm's view its people and each proposal's, from the replay. A proposal's people follow its
// tally, hidden while it is.
func (x *Index) addPeople(id string, d *Detail) {
	g := x.peopleReplay(id, peopleBudget)
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.st == nil || g.st.SwarmID == "" {
		return
	}
	d.People = g.people()
	for i := range d.Proposals {
		d.Proposals[i].People = g.shownPeople(d.Proposals[i].ID)
	}
}

// addProposalPeople gives a proposal's page its people and each shown vote's person signature, from the replay.
func (x *Index) addProposalPeople(id string, d *ProposalDetail) {
	g := x.peopleReplay(id, peopleBudget)
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.st == nil || g.st.SwarmID == "" {
		return
	}
	d.People = g.shownPeople(d.ID)
	for i := range d.Votes {
		d.Votes[i].Person = g.votePerson(d.ID, d.Votes[i].Member, d.Votes[i].Choice)
	}
}

// servePeople answers GET /v1/swarms/{id}/people as serveGovernance answers its route: the replay taken on first, then
// the answer kept for what it was built from, the replay's progress included.
func (x *Index) servePeople(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var e *memoEntry
	if g, b := x.governance(id); g != nil {
		ver, st, ok := x.swarmVersion(id)
		if ok && st != nil && st.SwarmID != "" {
			g.advanceInSlices(b, st.Supports(), governanceBudget)
			g.mu.Lock()
			ver.extra = g.version()
			g.mu.Unlock()
			e, _ = x.memo("people\x00"+id, ver, 0, func() (any, int, error) {
				g.mu.Lock()
				defer g.mu.Unlock()
				return g.peopleLog(id), 5, nil
			})
		}
	}
	if e == nil {
		http.Error(w, "not in this index", http.StatusNotFound)
		return
	}
	writeMemo(w, r, e)
}
