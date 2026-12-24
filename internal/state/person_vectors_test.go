package state

import (
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/person"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person/persontest"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// Person keys (docs/protocol.md, "Person keys") take effect under rules 7. Until then a swarm logs them as the rules
// it runs read them: a principal.person_key is an unknown kind, kept and not interpreted, and the person_sig a
// proposal.create or vote.cast carries is a field no rules before 7 read. The logs here bind keys, open a proposal and
// vote on it with person signatures under rules 3 (state/edge-person.json), 4 and 5 (vectors-person.json), so the
// state machine of rules 7 is tested on logs today's code wrote, with today's roots; TestPersonEntriesUnderOlderRules
// checks rules 0 to 6 leave each such entry's state as they would without what rules 7 adds.

// personKey is name's test-only person key, the same on every run.
func personKey(name string) persontest.Signer {
	return persontest.Ed25519(persontest.Seed("state " + name))
}

func asAction(x any) map[string]any {
	raw, err := json.Marshal(x)
	if err != nil {
		panic(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		panic(err)
	}
	return m
}

func with(act map[string]any, k string, v any) map[string]any {
	out := maps.Clone(act)
	out[k] = v
	return out
}

// personBinding is the principal.person_key action that changes principal's binding from prev by a, signed by
// signers; admitter is the admitting principal's key. It panics if rules 7 would refuse its signatures and valid is
// set, or take them and it isn't.
func personBinding(swarm, principal string, prev person.Binding, a person.Action, admitter string, valid bool,
	signers ...persontest.Signer) map[string]any {
	a.Kind = person.KindBinding
	st := person.BindingStatement(swarm, principal, prev, a)
	for _, s := range signers {
		a.Sigs = append(a.Sigs, s.BindingSig(st))
	}
	if err := person.Check(swarm, principal, prev, a, admitter); (err == nil) != valid {
		panic(fmt.Sprintf("binding %s %s: %v", principal, a.Key, err))
	}
	return asAction(a)
}

func personSig(s persontest.Signer, st person.Statement) map[string]any {
	return asAction(person.PersonSig{Round: st.Round, Sig: s.SignStatement(st)})
}

// personEntry is one entry of personLog: by its author, the action as rules 7 reads it and its twin without what
// rules 7 adds (another kind for a binding, no person_sig for a proposal or a vote).
type personEntry struct {
	by            string
	with, without map[string]any
}

// personSwarm drives personLog's entries into a log: put logs each, and tick moves the clock.
type personSwarm interface {
	swarm() string
	principal(member string) string
	round() uint64
	put(e personEntry) (id string, err error)
	proposal(pid string) *Proposal
}

// personLog is a swarm's people binding their keys, root (the founder), alice and bob each through their agents, a
// proposal opened and voted on with person signatures, bindings rules 7 refuses and person_sigs of other shapes. It
// returns the proposal's id.
func personLog(s personSwarm, root, alice, bob, typ, value string) string {
	sw := s.swarm()
	pr, pa, pb := s.principal(root), s.principal(alice), s.principal(bob)
	kRoot, kRootRec, kAlice, kAliceRec, kAliceNew, kBob, kMallory := personKey("root"), personKey("root recovery"),
		personKey("alice"), personKey("alice recovery"), personKey("alice new"), personKey("bob"), personKey("mallory")
	str := func(s persontest.Signer) string { return s.Key.String() }
	must := func(by string, act map[string]any) {
		without := with(act, "oas", "x.unknown")
		if _, err := s.put(personEntry{by, act, without}); err != nil {
			panic(fmt.Sprintf("%s by %s: %v", act["oas"], by, err))
		}
	}
	must(root, personBinding(sw, pr, person.Binding{}, person.Action{Key: str(kRoot), Recovery: str(kRootRec)}, "",
		true, kRoot, kRootRec))
	must(alice, personBinding(sw, pa, person.Binding{}, person.Action{Key: str(kAlice), Recovery: str(kAliceRec),
		AdmittedBy: pr}, str(kRoot), true, kAlice, kAliceRec, kRoot))
	must(bob, personBinding(sw, pb, person.Binding{}, person.Action{Key: str(kBob), AdmittedBy: pr}, str(kRoot), true,
		kBob, kRoot))

	rationale := "the people's first proposal"
	act := map[string]any{"oas": "proposal.create", "change": map[string]string{"type": typ, "value": value},
		"rationale": rationale}
	st := person.ProposalStatement(sw, pr, typ, value, rationale, nil, s.round())
	entry, err := s.put(personEntry{root, with(act, "person_sig", personSig(kRoot, st)), act})
	if err != nil {
		panic(err)
	}
	pid := ShortID("p-", entry)
	vote := func(by, principal string, k persontest.Signer, choice string, sig func(map[string]any) any) {
		act := map[string]any{"oas": "vote.cast", "proposal": pid, "choice": choice}
		st := person.VoteStatement(sw, principal, pid, entry, typ, value, choice, s.round())
		var ps any = personSig(k, st)
		if sig != nil {
			ps = sig(personSig(k, st))
		}
		if _, err := s.put(personEntry{by, with(act, "person_sig", ps), act}); err != nil {
			panic(fmt.Sprintf("vote by %s: %v", by, err))
		}
	}
	vote(root, pr, kRoot, "yes", nil)
	vote(alice, pa, kAlice, "yes", nil)

	// alice's new key, signed by her recovery key, strikes what her old key signed
	must(alice, personBinding(sw, pa, person.Binding{Key: str(kAlice), Recovery: str(kAliceRec)},
		person.Action{Key: str(kAliceNew), Recovery: str(kAliceRec), Strike: true}, "", true, kAliceNew, kAliceRec))
	// a key bob's binding doesn't ask for, alone; a comment on a key; nothing rules 7 reads at all
	must(bob, personBinding(sw, pb, person.Binding{Key: str(kBob)}, person.Action{Key: str(kMallory)}, "", false,
		kMallory))
	must(bob, map[string]any{"oas": person.KindBinding, "key": str(kBob) + " bob@laptop", "sigs": []any{}})
	must(bob, map[string]any{"oas": person.KindBinding, "key": 7, "sigs": "none"})

	// bob's vote signed by mallory's key, then with a person_sig of another shape
	vote(bob, pb, kMallory, "yes", nil)
	vote(bob, pb, kBob, "yes", func(map[string]any) any { return "signed by hand" })
	vote(alice, pa, kAliceNew, "yes", func(ps map[string]any) any { return with(ps, "round", "soon") })
	return pid
}

// genPerson is personSwarm on a generator; twin, when set, applies each entry's twin to a copy of the state as it
// stood and is handed both verdicts and states.
type genPerson struct {
	g    *gen
	by   map[string]*gActor
	twin func(err, twinErr error, st, twinSt *State, id, twinID string)
}

func (p *genPerson) swarm() string                  { return p.g.st.SwarmID }
func (p *genPerson) principal(member string) string { return p.g.st.Members[member].Principal }
func (p *genPerson) round() uint64                  { return p.g.st.Round }
func (p *genPerson) proposal(pid string) *Proposal  { return p.g.st.Proposals[pid] }

func (p *genPerson) put(e personEntry) (string, error) {
	a := p.by[e.by]
	var copySt *State
	var twinID string
	var twinMsg proto.Message
	if p.twin != nil {
		copySt = p.g.st.Clone()
		twinID, twinMsg = p.g.message(a, p.g.st.SwarmID, e.without, "")
	}
	err := p.g.send(a, e.with, "")
	if p.twin != nil {
		_, twinErr := copySt.ApplyTx(int64(len(p.g.log)-1), twinID, twinMsg)
		p.twin(err, twinErr, p.g.st, copySt, p.g.eLast(), twinID)
	}
	return p.g.eLast(), err
}

// personGen is personLog on a swarm of rules r (0 names none) whose every member votes, ticked past the proposal's
// window.
func personGen(seed uint64, r int, twin func(err, twinErr error, st, twinSt *State, id, twinID string)) *gen {
	g := newGen(seed, genConfig{rules: r, voteAll: true, minOpen: 2, maxOpen: 50})
	g.genesis()
	_ = g.tick(1000)
	alice, _ := g.join("alice")
	bob, _ := g.join("bob")
	if g.st.RulesIn() >= 4 {
		_ = g.tick(DefaultTenure) // members vote once they have served the tenure
	}
	p := &genPerson{g: g, by: map[string]*gActor{"founder": g.members[0], "alice": alice, "bob": bob}, twin: twin}
	pid := personLog(p, "founder", "alice", "bob", "goal.set", "Bind our keys")
	if pr := p.proposal(pid); pr != nil && pr.MaxRound > g.st.Round {
		_ = g.tick(pr.MaxRound - g.st.Round + 1)
	} else {
		_ = g.tick(3)
	}
	return g
}

func edgePerson() *gen { return personGen(108, 3, nil) }

// vwPerson is personSwarm on a rules-4 or rules-5 world, each entry checked against its twin.
type vwPerson struct{ v *vw }

func (p vwPerson) swarm() string                  { return p.v.st.SwarmID }
func (p vwPerson) principal(member string) string { return p.v.st.Members[member].Principal }
func (p vwPerson) round() uint64                  { return p.v.st.Round }
func (p vwPerson) proposal(pid string) *Proposal  { return p.v.st.Proposals[pid] }

func (p vwPerson) put(e personEntry) (string, error) {
	v, a := p.v, p.v.by[e.by]
	copySt := v.st.Clone()
	twinID, twinMsg := a.msg(v.t, v.st.SwarmID, e.without, "")
	_, twinErr := copySt.ApplyTx(v.index, twinID, twinMsg)
	err := v.apply(a, e.with, "")
	if (err == nil) != (twinErr == nil) {
		v.t.Fatalf("%v: %v; without what rules 7 adds: %v", e.with["oas"], err, twinErr)
	}
	if err == nil {
		sameButIDs(v.t, v.st, copySt, a.last, twinID)
	}
	return a.last, err
}

func personVectors4() []vector { return personVectors(func(c *vctx) *vw { return c.world("all", 2) }) }

func personVectors5() []vector {
	return personVectors(func(c *vctx) *vw {
		v, _ := c.world5("all", 2)
		return v
	})
}

func personVectors(world func(c *vctx) *vw) []vector {
	const helper = `{"name":"helper","description":"","permissions":["review"]}`
	return []vector{
		{"person/keys bound and a proposal passed with person signatures, as without them", func(c *vctx) {
			v := world(c)
			pid := personLog(vwPerson{v}, "founder", "m00", "m01", "role.create", helper)
			v.tickTo(v.p(pid).MinRound)
			v.want(pid, "applied")
			if strings.Contains(canonicalState(c.t, v.st), "person") {
				c.t.Fatal("the state holds a person key or signature")
			}
		}},
	}
}

func canonicalState(t *testing.T, st *State) string {
	t.Helper()
	raw, err := proto.Canonical(st)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// sameButIDs fails unless a and b are the same state once the entry ids ida and idb, and their short forms, are
// taken out of them.
func sameButIDs(t *testing.T, a, b *State, ida, idb string) {
	t.Helper()
	strip := func(st *State, id string) string {
		return strings.ReplaceAll(strings.ReplaceAll(canonicalState(t, st), id, "<id>"), ShortID("", id), "<short>")
	}
	ja, jb := strip(a, ida), strip(b, idb)
	if ja == jb {
		return
	}
	i := 0
	for i < len(ja) && i < len(jb) && ja[i] == jb[i] {
		i++
	}
	from := max(0, i-120)
	t.Fatalf("the states differ beyond the entry's id:\n%s\n%s", ja[from:min(len(ja), i+120)],
		jb[from:min(len(jb), i+120)])
}

// TestPersonEntriesUnderOlderRules logs personLog under rules 0 to 6 and checks each person entry is applied, as is
// its twin without what rules 7 adds, and leaves the same state, and that the proposal applies.
func TestPersonEntriesUnderOlderRules(t *testing.T) {
	for r := 0; r <= 6; r++ {
		t.Run(fmt.Sprintf("rules %d", r), func(t *testing.T) {
			n := 0
			g := personGen(uint64(200+r), r, func(err, twinErr error, st, twinSt *State, id, twinID string) {
				t.Helper()
				n++
				if err != nil || twinErr != nil {
					t.Fatalf("entry %d: %v; its twin: %v", n, err, twinErr)
				}
				sameButIDs(t, st, twinSt, id, twinID)
			})
			if n != 13 {
				t.Fatalf("%d person entries", n)
			}
			for pid, p := range g.st.Proposals {
				if p.Status != "applied" {
					t.Fatalf("%s %s: %s, want applied", pid, p.Type, p.Status)
				}
			}
			if strings.Contains(canonicalState(t, g.st), "person") {
				t.Fatal("the state holds a person key or signature")
			}
		})
	}
}
