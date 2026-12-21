package state

import (
	"crypto/ed25519"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/person"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person/persontest"
)

// genPeople is what a rules-7 generator keeps of its people: every person key it minted, by its text, in order.
type genPeople struct {
	signers map[string]persontest.Signer
	minted  []persontest.Signer
}

// randomLog7 is randomLog6 for a swarm born on rules 7, whose principals also bind person keys: the root, admissions
// by bound principals and by others, rotations by the key and by the recovery key, recovery keys added and changed,
// keys removed, bindings emptied and strikes, with keys bound before, members' keys and signatures missing or by keys
// no one asked; person.unbind proposed and voted on; and members joining or rotating to person keys.
func randomLog7(seed uint64, n int) *gen { return randomLogRules(seed, n, 7) }

// mint is a new person key, an ssh-ed25519 key or one time in five a security key's.
func (g *gen) mint() persontest.Signer {
	if g.people == nil {
		g.people = &genPeople{signers: map[string]persontest.Signer{}}
	}
	var seed [32]byte
	for i := 0; i < 32; i += 8 {
		v := g.r.Uint64()
		for j := 0; j < 8; j++ {
			seed[i+j] = byte(v >> (8 * j))
		}
	}
	s := persontest.Ed25519(seed[:])
	if g.chance(0.2) {
		s = persontest.SK(seed[:], "ssh:")
	}
	g.people.signers[s.Key.String()] = s
	g.people.minted = append(g.people.minted, s)
	return s
}

// randomPeople sends one of rules 7's people actions, valid or not.
func (g *gen) randomPeople(a *gActor) {
	switch k := g.r.IntN(12); {
	case k < 6:
		if vs := g.voters(); len(vs) > 0 && g.chance(0.5) {
			a = pick(g, vs) // so that more of the bound can admit, open an unbind and sit in it
		}
		g.randomBind(a)
	case k < 8:
		g.randomUnbind(a)
	case k == 8:
		g.agreeingVote()
	case k == 9:
		g.closeUnbind()
	default:
		g.randomPersonMemberKey()
	}
}

// closeUnbind has most of an open person.unbind's seats vote, mostly yes, and moves the clock to its min_round, whose
// day a log's ticks don't reach on their own.
func (g *gen) closeUnbind() {
	var open []*Proposal
	for _, id := range sortedKeys(g.st.Proposals) {
		if p := g.st.Proposals[id]; p.Status == "open" && p.Type == "person.unbind" {
			open = append(open, p)
		}
	}
	if len(open) == 0 {
		return
	}
	p := pick(g, open)
	for _, e := range p.Electorate {
		if v := g.byID[e]; v != nil && g.chance(0.85) {
			_ = g.send(v, map[string]any{"oas": "vote.cast", "proposal": p.ID, "choice": pick(g,
				[]string{"yes", "yes", "yes", "no"})}, "")
		}
	}
	if p.MinRound > g.st.Round {
		_ = g.tick(p.MinRound - g.st.Round)
	}
	for i := 0; i < 3 && g.st.Proposals[p.ID].Status == "passed"; i++ { // the final checkpoint it waits for
		g.randomFinal()
	}
}

// signerOf is the generator's signer of a person key's text; every key bound in its swarm is one it minted.
func (g *gen) signerOf(text string) persontest.Signer { return g.people.signers[text] }

// randomBind sends a principal.person_key for a's principal: a first binding, as the root or admitted, or a change of
// the binding it has, signed as the binding table asks, mostly.
func (g *gen) randomBind(a *gActor) {
	m := g.st.Members[a.id]
	if m == nil {
		return
	}
	p := m.Principal
	prev := g.st.binding(p)
	str := func(s persontest.Signer) string { return s.Key.String() }
	var act person.Action
	var signers []persontest.Signer
	what := ""
	if prev.Empty() {
		k := g.mint()
		act.Key, signers = str(k), append(signers, k)
		if g.chance(0.5) {
			r := g.mint()
			act.Recovery, signers = str(r), append(signers, r)
		}
		what = "root"
		if !g.st.rootDue(p) || g.chance(0.1) {
			what = "admission"
			q := "anon:0000000000000000"
			if bound := sortedKeys(g.st.People); len(bound) > 0 && g.chance(0.95) {
				q = pick(g, bound)
			}
			if g.chance(0.05) {
				q = p
			}
			act.AdmittedBy = q
			if b := g.st.People[q]; b != nil && b.Key != "" && g.chance(0.95) {
				signers = append(signers, g.signerOf(b.Key))
			}
		}
	} else {
		next := prev
		switch g.r.IntN(7) {
		case 0, 1:
			next.Key, what = str(g.mint()), "rotation"
		case 2:
			next.Recovery, what = str(g.mint()), "recovery key"
		case 3:
			next.Key, next.Recovery, what = str(g.mint()), str(g.mint()), "both keys"
		case 4:
			next.Key, what = "", "key removed"
		case 5:
			next, what = person.Binding{}, "binding emptied"
		case 6: // a key bound before, or a member's
			what = "reuse"
			if len(g.people.minted) > 0 && g.chance(0.6) {
				next.Key = str(pick(g, g.people.minted))
			} else if len(g.members) > 0 {
				s := persontest.Ed25519(pick(g, g.members).key.Seed())
				g.people.signers[str(s)] = s
				next.Key = str(s)
			}
		}
		act.Key, act.Recovery = next.Key, next.Recovery
		for _, text := range newKeys(prev, next) {
			signers = append(signers, g.signerOf(text))
		}
		switch {
		case prev.Key != "" && next.Key == "" && next.Recovery == prev.Recovery && prev.Recovery != "":
			signers = append(signers, g.signerOf(pick(g, []string{prev.Key, prev.Recovery})))
		case prev.Recovery != "":
			signers = append(signers, g.signerOf(prev.Recovery))
		default:
			signers = append(signers, g.signerOf(prev.Key))
		}
		act.Strike = g.chance(0.25)
		if g.chance(0.04) {
			act.AdmittedBy = pick(g, append(sortedKeys(g.st.People), p))
		}
	}
	switch {
	case g.chance(0.06) && len(signers) > 0:
		signers = signers[1:]
	case g.chance(0.05):
		signers = append(signers, g.mint())
	}
	act.Kind = person.KindBinding
	st := person.BindingStatement(g.st.SwarmID, p, prev, act)
	for _, s := range signers {
		if s.Priv != nil {
			act.Sigs = append(act.Sigs, s.BindingSig(st))
		}
	}
	if err := g.send(a, asAction(act), ""); err == nil {
		g.reached["binding: "+what] = true
		if act.Strike {
			g.reached["binding: strike"] = true
		}
	}
}

// randomUnbind proposes person.unbind, mostly of a bound principal by a voter whose principal has a person key.
func (g *gen) randomUnbind(a *gActor) {
	var leads []*gActor
	for _, v := range g.voters() {
		if b := g.st.People[g.st.Members[v.id].Principal]; b != nil && b.Key != "" {
			leads = append(leads, v)
		}
	}
	if len(leads) > 0 && g.chance(0.85) {
		a = pick(g, leads)
	}
	q := "anon:0000000000000000"
	if bound := sortedKeys(g.st.People); len(bound) > 0 && g.chance(0.9) {
		q = pick(g, bound)
		if m := g.st.Members[a.id]; m != nil && q == m.Principal && len(bound) > 1 && g.chance(0.8) {
			q = pick(g, bound) // mostly another's: an unbind of one's own principal seats one fewer
		}
	}
	if g.send(a, map[string]any{"oas": "proposal.create", "change": map[string]string{"type": "person.unbind",
		"value": q}, "rationale": "their keys are lost"}, "") == nil {
		g.reached["person.unbind opened"] = true
	}
}

// randomPersonMemberKey has a new member join, or a member rotate, to a person key the generator minted, bound now or
// not.
func (g *gen) randomPersonMemberKey() {
	if g.people == nil || len(g.people.minted) == 0 {
		return
	}
	key := pick(g, g.people.minted).Priv
	if cur := g.current(); len(cur) > 0 && g.chance(0.5) {
		a := pick(g, cur)
		if g.send(a, map[string]any{"oas": "member.key_rotate", "key": did(key), "proof": rotateProof(g, a, key)},
			"") == nil {
			a.key = key
			g.reached["member rotated to a person key"] = true
		}
		return
	}
	a := &gActor{id: g.newName(), key: key}
	act := map[string]any{"oas": "member.join", "harness": "gen"}
	if g.joinKey != nil {
		act["proof"] = fmt.Sprintf("%x", ed25519.Sign(g.joinKey, JoinStatement(g.st.SwarmID, did(a.key))))
	}
	if g.send(a, act, "") == nil {
		g.members = append(g.members, a)
		g.byID[a.id] = a
		g.reached["member joined with a person key"] = true
	}
}

func rotateProof(g *gen, a *gActor, key ed25519.PrivateKey) string {
	return fmt.Sprintf("%x", ed25519.Sign(key, KeyRotateStatement(g.st.SwarmID, a.id, a.n+1, a.id, did(key))))
}

// reached7 is reached6 and the people situations a rules-7 log reached.
func reached7(g *gen) map[string]bool {
	found := reached6(g)
	for k := range g.reached {
		if strings.HasPrefix(k, "binding: ") || strings.Contains(k, "person") {
			found[k] = true
		}
	}
	for _, b := range g.st.People {
		found["people bound"] = true
		if b.Key == "" {
			found["a recovery key alone"] = true
		}
	}
	for _, k := range g.st.PersonKeys {
		if k.Retired != nil {
			found["person key retired"] = true
		}
	}
	for _, p := range g.st.Proposals {
		if p.Type == "person.unbind" {
			found["person.unbind "+p.Status] = true
		}
	}
	return found
}

// TestPropertyRules7 is TestPropertyRules6 over logs of swarms born on rules 7 whose principals bind person keys:
// every log replayed twice in place, a log in 100 also through copies. OAS_PROPERTY_LOGS7 and OAS_PROPERTY_ENTRIES7
// set how many logs and how long.
func TestPropertyRules7(t *testing.T) { propertyLogs(t, 7, "7", randomLog7, reached7) }

// TestProperty7InPlaceMatchesCopies replays rules-7 logs in place, through ApplyTx, Tentative and Undo, clones and
// Apply, and through a copy of the state per entry, more of them than TestPropertyRules7 does, so a binding written
// in place, which the undo log can't put back, shows. Under the race detector it replays two: the property job runs
// all of them without it.
func TestProperty7InPlaceMatchesCopies(t *testing.T) {
	logs, bindings := envInt("OAS_PROPERTY_COPIES7", 16), 0
	if raceEnabled && os.Getenv("OAS_PROPERTY_COPIES7") == "" {
		logs = 2
	}
	for seed := uint64(1); seed <= uint64(logs); seed++ {
		g := randomLog7(seed, 160)
		copies := replayCopies(g.log, true)
		for i, s := range copies {
			if s.err == "" && kindOf(g.log[i]) == person.KindBinding {
				bindings++
			}
		}
		for _, mode := range []replayMode{viaTx, viaUndo, viaClones} {
			got, problem := replayInPlace(g.log, mode, seed)
			if i, diff := compareSteps(copies, got); i >= 0 {
				t.Fatalf("seed %d, mode %d, entry %d (%s), in place vs copies:\n%s", seed, mode, i, kindOf(g.log[i]),
					diff)
			}
			if problem != "" {
				t.Fatalf("seed %d, mode %d: %s", seed, mode, problem)
			}
		}
	}
	if bindings == 0 {
		t.Fatal("no log applied a binding")
	}
	t.Logf("%d logs, %d bindings applied", logs, bindings)
}
