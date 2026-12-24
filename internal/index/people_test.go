package index

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person/persontest"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// personKey is a test-only person key, the same on every run.
func personKey(name string) persontest.Signer {
	return persontest.Ed25519(persontest.Seed("index " + name))
}

// bindingRaw is the principal.person_key action that changes principal's binding from prev by a, signed by signers.
func bindingRaw(swarm, principal string, prev person.Binding, a person.Action, signers ...persontest.Signer) []byte {
	a.Kind = person.KindBinding
	st := person.BindingStatement(swarm, principal, prev, a)
	for _, s := range signers {
		a.Sigs = append(a.Sigs, s.BindingSig(st))
	}
	raw, _ := json.Marshal(a)
	return raw
}

// peopleWorld is a state of five current members, each its own principal and every one a voter, with the keys they
// joined with, for the replay's people to read entries against.
func peopleWorld() (*state.State, map[string]ed25519.PrivateKey) {
	st := state.New()
	st.SwarmID, st.Round, st.Founder = "oas1"+strings.Repeat("q", 52), 200_000, "founder"
	st.Policy.Voting = "all"
	keys := map[string]ed25519.PrivateKey{}
	for i, id := range []string{"founder", "alice", "bob", "carol", "dave", "erin"} {
		keys[id] = proto.NewKey()
		st.Members[id] = &state.Member{ID: id, Principal: fmt.Sprintf("anon:%016x", i+1), JoinedAt: int64(i),
			Key: proto.DIDKey(keys[id].Public().(ed25519.PublicKey))}
	}
	return st, keys
}

// TestPeoplePassByEachRule holds "decided by people" to each rule's thresholds over the people's seats alone.
func TestPeoplePassByEachRule(t *testing.T) {
	for _, c := range []struct {
		name                         string
		p                            state.Proposal
		yes, no, seats, vYes, vSeats int
		want                         bool
	}{
		{"rules 3 majority, all of three", state.Proposal{Type: "goal.set"}, 3, 0, 3, 3, 3, true},
		{"rules 3 majority, two of three", state.Proposal{Type: "goal.set"}, 2, 0, 3, 2, 3, true},
		{"rules 3 majority, one of four", state.Proposal{Type: "goal.set"}, 1, 0, 4, 1, 4, false},
		{"rules 3 majority, a tie", state.Proposal{Type: "goal.set"}, 2, 2, 4, 2, 4, false},
		{"rules 3 margin, two of six", state.Proposal{Type: "policy.set"}, 2, 0, 6, 2, 6, false},
		{"rules 3 margin, four of six against two", state.Proposal{Type: "policy.set"}, 4, 2, 6, 4, 6, true},
		{"rules 3 margin, four of six against three", state.Proposal{Type: "member.remove"}, 4, 3, 7, 4, 7, false},
		{"no seats", state.Proposal{Type: "goal.set"}, 0, 0, 0, 0, 0, false},
		{"rules 4 majority", state.Proposal{Rule: "majority"}, 3, 1, 5, 3, 5, true},
		{"rules 4 majority under quorum", state.Proposal{Rule: "majority"}, 2, 0, 9, 2, 9, false},
		{"rules 4 two-thirds", state.Proposal{Rule: "two-thirds"}, 4, 2, 6, 4, 6, true},
		{"rules 4 two-thirds short", state.Proposal{Rule: "two-thirds"}, 4, 3, 6, 4, 6, false},
		{"rules 5 third, vouched at quorum", state.Proposal{Rule: "majority", Third: []string{"x"}}, 3, 0, 4, 2, 3, true},
		{"rules 5 third, vouched short", state.Proposal{Rule: "majority", Third: []string{"x"}}, 3, 0, 4, 1, 3, false},
		{"voter grant", state.Proposal{Rule: "voter-grant"}, 1, 0, 3, 1, 3, true},
		{"voter grant objected", state.Proposal{Rule: "voter-grant"}, 1, 1, 3, 1, 3, false},
		{"lazy", state.Proposal{Rule: "lazy"}, 3, 0, 3, 3, 3, false},
	} {
		if got := peoplePass(&c.p, c.yes, c.no, c.seats, c.vYes, c.vSeats); got != c.want {
			t.Errorf("%s: %t, want %t", c.name, got, c.want)
		}
	}
}

// TestPeopleBindingsAsRules7ReadsThem counts a binding only as rules 7 will: the founder's root while no key is bound,
// then admissions by a bound person who would sit in a policy.set, never by an unbound one, oneself or one who left;
// every signature the change needs; a current agent that isn't custodial; and no key bound twice in the swarm or shared
// with a member. A removed principal's binding ends with it.
func TestPeopleBindingsAsRules7ReadsThem(t *testing.T) {
	st, memberKeys := peopleWorld()
	a := newPeopleAcc()
	pr := func(id string) string { return st.Members[id].Principal }
	kF, kF2, kA, kA2, kB, kC, kD := personKey("founder"), personKey("founder 2"), personKey("alice"),
		personKey("alice 2"), personKey("bob"), personKey("carol"), personKey("dave")
	str := func(s persontest.Signer) string { return s.Key.String() }
	n := int64(10)
	bind := func(by string, prev person.Binding, act person.Action, signers ...persontest.Signer) {
		t.Helper()
		n++
		a.binding(st, n, by, bindingRaw(st.SwarmID, pr(by), prev, act, signers...))
	}
	bound := func(id string) string {
		if b := a.bound[pr(id)]; b != nil {
			return b.key
		}
		return ""
	}
	want := func(what, id, key string) {
		t.Helper()
		if got := bound(id); got != key {
			t.Fatalf("%s: %s's key %q, want %q", what, id, got, key)
		}
	}

	bind("alice", person.Binding{}, person.Action{Key: str(kA)}, kA)
	want("a root by another principal than the founder's", "alice", "")
	bind("founder", person.Binding{}, person.Action{Key: str(kF)}, kF)
	want("the founder's root", "founder", str(kF))
	if a.root != pr("founder") {
		t.Fatalf("root %q", a.root)
	}
	st.Members["alice"].Custodial = true
	bind("alice", person.Binding{}, person.Action{Key: str(kA), AdmittedBy: pr("founder")}, kA, kF)
	want("sent by a custodial agent", "alice", "")
	st.Members["alice"].Custodial = false
	bind("alice", person.Binding{}, person.Action{Key: str(kA), AdmittedBy: pr("founder")}, kA, kF)
	want("admitted by the founder", "alice", str(kA))

	bind("bob", person.Binding{}, person.Action{Key: str(kA), AdmittedBy: pr("founder")}, kA, kF)
	want("a key bound to another principal", "bob", "")
	daveAsPerson := persontest.Signer{Key: person.Key{Type: person.TypeEd25519,
		Pub: memberKeys["dave"].Public().(ed25519.PublicKey)}, Priv: memberKeys["dave"]}
	bind("bob", person.Binding{}, person.Action{Key: str(daveAsPerson), AdmittedBy: pr("founder")}, daveAsPerson, kF)
	want("a member's key", "bob", "")
	bind("bob", person.Binding{}, person.Action{Key: str(kB), AdmittedBy: pr("carol")}, kB)
	want("admitted by a principal with no key", "bob", "")
	bind("bob", person.Binding{}, person.Action{Key: str(kB), AdmittedBy: pr("bob")}, kB)
	want("admitted by itself", "bob", "")
	bind("bob", person.Binding{}, person.Action{Key: str(kB), AdmittedBy: pr("founder")}, kB)
	want("an admission without the admitter's signature", "bob", "")
	bind("bob", person.Binding{}, person.Action{Key: str(kB), AdmittedBy: pr("founder"), Strike: true}, kB, kF)
	want("a first binding that strikes, replacing no key", "bob", "")
	bind("bob", person.Binding{}, person.Action{Key: str(kB), AdmittedBy: pr("founder")}, kB, kF)
	want("admitted by the founder", "bob", str(kB))

	st.Members["bob"].Left = true
	bind("carol", person.Binding{}, person.Action{Key: str(kC), AdmittedBy: pr("bob")}, kC, kB)
	want("admitted by a person whose agent left, who sits in no vote", "carol", "")
	st.Members["bob"].Left = false
	bind("carol", person.Binding{}, person.Action{Key: str(kC), AdmittedBy: pr("alice")}, kC, kA)
	want("admitted by alice", "carol", str(kC))

	bind("founder", person.Binding{Key: str(kF)}, person.Action{}, kF)
	want("the founder unbinding", "founder", "")
	bind("founder", person.Binding{}, person.Action{Key: str(kF2)}, kF2)
	want("a second root, with keys bound", "founder", "")
	bind("founder", person.Binding{}, person.Action{Key: str(kF2), AdmittedBy: pr("alice")}, kF2, kA)
	want("the founder admitted again", "founder", str(kF2))

	bind("alice", person.Binding{Key: str(kA)}, person.Action{Key: str(kA2)}, kA2, kA)
	want("a new key", "alice", str(kA2))
	bind("alice", person.Binding{Key: str(kA2)}, person.Action{Key: str(kA)}, kA, kA2)
	want("a retired key bound again", "alice", str(kA2))
	kR := personKey("alice recovery")
	bind("alice", person.Binding{Key: str(kA2)}, person.Action{Key: str(kA2), Recovery: str(kR), Strike: true}, kA2, kR)
	if b := a.bound[pr("alice")]; b == nil || b.key != str(kA2) || b.recovery != "" {
		t.Fatalf("a strike that keeps its key: alice's binding %+v", b)
	}
	bind("dave", person.Binding{}, person.Action{Key: str(kD), AdmittedBy: pr("alice")}, kD, kA2)
	want("dave", "dave", str(kD))
	st.Members["dave"].Removed = true

	g := &govReplay{st: st, acc: &govAcc{people: a}}
	v := g.people()
	var order []string
	for _, p := range v.Persons {
		order = append(order, p.Principal)
	}
	if v.Root != pr("founder") || v.CheckedBy != "index" ||
		!slices.Equal(order, []string{pr("alice"), pr("bob"), pr("carol"), pr("founder")}) {
		t.Fatalf("people: root %q, persons %v", v.Root, order)
	}
	alice, founder := v.Persons[0], v.Persons[3]
	if alice.Key != kA2.Key.Fingerprint() || alice.KeyType != person.TypeEd25519 || alice.AdmittedBy != pr("founder") ||
		!slices.Equal(alice.Agents, []string{"alice"}) || alice.Recovery || founder.AdmittedBy != pr("alice") {
		t.Fatalf("persons: %+v", v.Persons)
	}
	lines := strings.Split(strings.TrimSpace(a.allowedSigners()), "\n")
	if len(lines) != 7 || lines[0] != pr("founder")+` namespaces="oas-person" `+str(kF) {
		t.Fatalf("allowed signers:\n%s", a.allowedSigners())
	}
	if len(a.changes) != 8 {
		t.Fatalf("%d binding changes counted, want 8", len(a.changes))
	}
}

// TestPeopleFollowTheRulesUnderRules7 holds the people to the rules' own once a swarm runs rules 7: the move starts
// with no key bound, so the founder's root binds again with a key the index counted before, which its own checks would
// refuse; every binding the rules took counts, and one they ended, as by person.unbind, ends in the view too.
func TestPeopleFollowTheRulesUnderRules7(t *testing.T) {
	st, _ := peopleWorld()
	st.Rules = 6
	a := newPeopleAcc()
	g := &govReplay{st: st, acc: &govAcc{people: a}}
	pr := func(id string) string { return st.Members[id].Principal }
	kF, kA := personKey("rules 7 founder"), personKey("rules 7 alice")
	str := func(s persontest.Signer) string { return s.Key.String() }
	n := int64(10)
	bind := func(by string, act person.Action, signers ...persontest.Signer) {
		t.Helper()
		n++
		if st.RulesIn() >= 7 {
			people := maps.Clone(st.People)
			if people == nil {
				people = map[string]*state.Person{}
			}
			people[pr(by)] = &state.Person{Key: act.Key, Round: st.Round, AdmittedBy: act.AdmittedBy}
			st.People = people
		}
		raw := bindingRaw(st.SwarmID, pr(by), person.Binding{}, act, signers...)
		a.note(st, n, "e", person.KindBinding, by, proto.Action{Raw: raw})
	}
	tick := func() {
		n++
		a.note(st, n, "e", "clock.tick", "host", proto.Action{})
	}
	persons := func() (string, string, []string) {
		v := g.people()
		var ps []string
		for _, p := range v.Persons {
			ps = append(ps, p.Principal)
		}
		return v.CheckedBy, v.Root, ps
	}

	bind("founder", person.Action{Key: str(kF)}, kF)
	bind("alice", person.Action{Key: str(kA), AdmittedBy: pr("founder")}, kA, kF)
	if by, root, ps := persons(); by != "index" || root != pr("founder") || !slices.Equal(ps, []string{pr("founder"), pr("alice")}) {
		t.Fatalf("rules 6: checked by %s, root %q, persons %v", by, root, ps)
	}

	st.Rules = 7
	tick()
	if by, root, ps := persons(); by != "rules" || root != "" || len(ps) != 0 {
		t.Fatalf("on the move to rules 7: checked by %s, root %q, persons %v; want none bound", by, root, ps)
	}
	bind("founder", person.Action{Key: str(kF)}, kF)
	bind("alice", person.Action{Key: str(kA), AdmittedBy: pr("founder")}, kA, kF)
	if by, root, ps := persons(); by != "rules" || root != pr("founder") || !slices.Equal(ps, []string{pr("founder"), pr("alice")}) {
		t.Fatalf("bound again under rules 7: checked by %s, root %q, persons %v", by, root, ps)
	}
	if v := g.people(); v.Persons[0].AdmittedBy != "" || v.Persons[1].AdmittedBy != pr("founder") {
		t.Fatalf("re-logged as first logged, the root admitted by no one and alice by the founder: %+v", v.Persons)
	}
	last := a.changes[len(a.changes)-1]
	if len(a.changes) != 4 || !last.prev.Empty() || last.admitterFP != kF.Key.Fingerprint() {
		t.Fatalf("%d changes, the last %+v", len(a.changes), last)
	}
	if lines := strings.Split(strings.TrimSpace(a.allowedSigners()), "\n"); len(lines) != 2 {
		t.Fatalf("allowed signers, each key once:\n%s", a.allowedSigners())
	}

	people := maps.Clone(st.People)
	delete(people, pr("alice"))
	st.People = people
	tick()
	if _, _, ps := persons(); !slices.Equal(ps, []string{pr("founder")}) {
		t.Fatalf("after alice's binding ended: persons %v", ps)
	}
}

// TestPeopleSignaturesCountOverTheirStatement counts a vote's person signature only over the statement rebuilt from the
// vote as the rules counted it, by the key bound to its principal when it was logged, within a day of the round it
// names; a later vote replaces it, a strike drops it from an open proposal, and a seat bound after the proposal opened
// isn't one of its people's.
func TestPeopleSignaturesCountOverTheirStatement(t *testing.T) {
	st, _ := peopleWorld()
	a := newPeopleAcc()
	pr := func(id string) string { return st.Members[id].Principal }
	keys := map[string]persontest.Signer{"founder": personKey("founder"), "alice": personKey("alice"),
		"bob": personKey("bob"), "carol": personKey("carol"), "erin": personKey("erin")}
	n := int64(10)
	a.binding(st, n, "founder", bindingRaw(st.SwarmID, pr("founder"), person.Binding{},
		person.Action{Key: keys["founder"].Key.String()}, keys["founder"]))
	admit := func(id string) {
		n++
		a.binding(st, n, id, bindingRaw(st.SwarmID, pr(id), person.Binding{}, person.Action{Key: keys[id].Key.String(),
			AdmittedBy: pr("founder")}, keys[id], keys["founder"]))
	}
	for _, id := range []string{"alice", "bob", "carol"} {
		admit(id)
	}

	open := func(thread, value string, proposerSig bool) *state.Proposal {
		n++
		p := &state.Proposal{ID: state.ShortID("p-", thread), Type: "goal.set", Value: value, Rationale: "Why not.",
			Thread: thread, Proposer: "founder", Electorate: []string{"alice", "bob", "carol", "dave", "erin", "founder"},
			Votes: map[string]string{}, Status: "open"}
		st.Proposals[p.ID] = p
		act := map[string]any{"oas": "proposal.create", "change": map[string]string{"type": p.Type, "value": value},
			"rationale": p.Rationale}
		if proposerSig {
			stmt := person.ProposalStatement(st.SwarmID, pr("founder"), p.Type, value, p.Rationale, nil, st.Round)
			act["person_sig"] = map[string]any{"round": st.Round, "sig": keys["founder"].SignStatement(stmt)}
		}
		raw, _ := json.Marshal(act)
		a.opened(st, n, thread, "founder", raw)
		return p
	}
	p := open("sha256:"+strings.Repeat("1", 64), "Prove it", true)
	other := open("sha256:"+strings.Repeat("2", 64), "Prove more", false)
	n++
	admit("erin")

	sig := func(by string, k persontest.Signer, q *state.Proposal, choice string, round uint64) map[string]any {
		stmt := person.VoteStatement(st.SwarmID, pr(by), q.ID, q.Thread, q.Type, q.Value, choice, round)
		return map[string]any{"round": round, "sig": k.SignStatement(stmt)}
	}
	vote := func(q *state.Proposal, by, choice string, ps any) {
		t.Helper()
		n++
		q.Votes[by] = choice // as the rules counted it
		act := map[string]any{"oas": "vote.cast", "proposal": q.ID, "choice": choice}
		if ps != nil {
			act["person_sig"] = ps
		}
		raw, _ := json.Marshal(act)
		a.voted(st, n, by, proto.Action{Kind: "vote.cast", Raw: raw})
	}
	g := &govReplay{st: st, acc: &govAcc{people: a}}
	signed := func(q *state.Proposal, by string) bool { return g.votePerson(q.ID, by, q.Votes[by]) != nil }
	now := st.Round
	bobs := sig("bob", keys["bob"], p, "yes", now)

	for _, c := range []struct {
		name string
		by   string
		ps   any
		want bool
	}{
		{"fresh", "founder", sig("founder", keys["founder"], p, "yes", now), true},
		{"a day old, to the round", "alice", sig("alice", keys["alice"], p, "yes", now-personSigRounds), true},
		{"a round past its day", "bob", sig("bob", keys["bob"], p, "yes", now-personSigRounds-1), false},
		{"from a round to come", "bob", sig("bob", keys["bob"], p, "yes", now+1), false},
		{"for the other choice", "bob", sig("bob", keys["bob"], p, "no", now), false},
		{"for another proposal", "bob", sig("bob", keys["bob"], other, "yes", now), false},
		{"by another principal's key", "bob", sig("bob", keys["carol"], p, "yes", now), false},
		{"as another principal", "bob", sig("carol", keys["bob"], p, "yes", now), false},
		{"by hand", "bob", "signed by hand", false},
		{"a round that isn't one", "bob", map[string]any{"round": "soon", "sig": bobs["sig"]}, false},
		{"its names up to case", "bob", map[string]any{"Round": now, "Sig": bobs["sig"]}, false},
		{"bound after the proposal opened", "erin", sig("erin", keys["erin"], p, "yes", now), true},
		{"a principal with no key", "dave", sig("dave", keys["carol"], p, "yes", now), false},
	} {
		vote(p, c.by, "yes", c.ps)
		if got := signed(p, c.by); got != c.want {
			t.Errorf("%s: signed %t, want %t", c.name, got, c.want)
		}
	}

	// A proposal of six seats, four of them people's (erin's key came after it opened): founder's and alice's signed yes
	// alone don't pass it over four seats, bob's makes three, and an unsigned vote of alice's takes hers away.
	p.Status = "applied"
	tally := func() *ProposalPeople { t.Helper(); return a.tally(st, p) }
	if v := tally(); v.Seats != 4 || v.Yes != 2 || v.DecidedBy != "agents" || !v.ProposedByPerson || v.Constitutional {
		t.Fatalf("two signed: %+v", v)
	}
	vote(p, "bob", "yes", sig("bob", keys["bob"], p, "yes", now))
	if v := tally(); v.Yes != 3 || v.DecidedBy != "people" {
		t.Fatalf("three signed: %+v", v)
	}
	vote(p, "alice", "yes", nil)
	if v := tally(); v.Yes != 2 || v.DecidedBy != "agents" || signed(p, "alice") {
		t.Fatalf("alice's unsigned vote after her signed one: %+v", v)
	}
	if v := a.tally(st, other); v.ProposedByPerson || v.DecidedBy != "" {
		t.Fatalf("an open proposal no person proposed: %+v", v)
	}

	// alice signs on both; one closes; her new key, bound with strike, drops her signature from the open one alone, and
	// the key it replaced signs nothing more.
	p.Status = "open"
	vote(p, "alice", "yes", sig("alice", keys["alice"], p, "yes", now))
	vote(other, "alice", "no", sig("alice", keys["alice"], other, "no", now))
	other.Status = "rejected"
	alice2 := personKey("alice 2")
	n++
	a.binding(st, n, "alice", bindingRaw(st.SwarmID, pr("alice"), person.Binding{Key: keys["alice"].Key.String()},
		person.Action{Key: alice2.Key.String(), Strike: true}, alice2, keys["alice"]))
	if signed(p, "alice") || !signed(other, "alice") {
		t.Fatalf("after the strike: signed on the open one %t, on the closed one %t", signed(p, "alice"),
			signed(other, "alice"))
	}
	vote(p, "alice", "yes", sig("alice", keys["alice"], p, "yes", now))
	if signed(p, "alice") {
		t.Fatal("a vote signed by alice's retired key counted")
	}
	vote(p, "alice", "yes", sig("alice", alice2, p, "yes", now))
	if !signed(p, "alice") {
		t.Fatal("a vote signed by alice's new key didn't count")
	}
}

// peopleRig is a swarm where every member votes, its founder, alice, bob, carol and dave each with a bridge, followed
// by an index, its proposals open for 10 s at least so that every vote of a test lands before one closes.
func peopleRig(t *testing.T) (*httpRig, map[string]*bridge.Bridge, context.Context) {
	dirs := map[string]string{}
	for _, k := range []string{"founder", "alice", "bob", "carol", "dave", "work", "index"} {
		dirs[k] = t.TempDir()
	}
	r := &httpRig{}
	h, ctx, wg, err := rigHost(t, r)
	if err != nil {
		t.Fatal(err)
	}
	founderKey := proto.NewKey()
	if err := r.createSwarm(state.Genesis{Kind: "swarm.genesis", Name: "people", Goal: "Be decided by people",
		Join: state.Join{Mode: "open"}, HostKey: h.HostKey(), Rules: 3,
		Policy: state.Policy{Listed: true, Voting: "all", MinOpen: 100, MaxOpen: 6000}}, founderKey); err != nil {
		t.Fatal(err)
	}
	bs := map[string]*bridge.Bridge{}
	if bs["founder"], err = r.member(dirs["founder"], "founder", founderKey, dirs["work"]); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"alice", "bob", "carol", "dave"} {
		key := proto.NewKey()
		jm, _ := proto.NewMessage(r.id, map[string]any{"oas": "member.join", "harness": "none"}, "")
		if err := proto.Sign(&jm, proto.Meta{Swarm: r.id, Author: name, N: 1}, key); err != nil {
			t.Fatal(err)
		}
		if _, err := bridge.SendMessage(ctx, http.DefaultClient, r.swarmURL, jm); err != nil {
			t.Fatal(err)
		}
		if bs[name], err = r.member(dirs[name], name, key, dirs["work"]); err != nil {
			t.Fatal(err)
		}
	}
	for _, b := range bs {
		wg.Go(func() { b.Follow(ctx) })
	}
	x := New(dirs["index"], func() ([]string, error) { return []string{r.hostURL}, nil })
	x.Refresh, x.CheckpointEvery, x.Log = 300*time.Millisecond, 300*time.Millisecond, log.New(io.Discard, "", 0)
	x.Clock = func() uint64 { return 0 }
	wg.Go(func() { x.Run(ctx) })
	r.x, r.h = x, x.Handler()
	if err := waitFor(60*time.Second, func() bool {
		for _, b := range bs {
			if len(b.Shared().Members) != 5 {
				return false
			}
		}
		d, ok := x.Detail(r.id)
		return ok && d.Members == 5
	}); err != nil {
		t.Fatalf("the bridges and the index never read the swarm's members: %v", err)
	}
	return r, bs, ctx
}

// TestPeopleFromALog builds a swarm whose people bind their keys and vote as a person's tool would sign: a proposal
// its people's signed yes votes pass alone, carol bound after it opened and signing too; and one its agents pass, its
// people's votes unsigned, signed by a key not the voter's, or signed for another proposal or another choice. The
// swarm's view, each proposal's page and /people say so, match their schemas, and every signature /people serves
// checks over its statement with the keys of its allowed signers file, through ssh-keygen too where it is installed.
func TestPeopleFromALog(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a swarm")
	}
	r, bs, ctx := peopleRig(t)
	pr := func(name string) string { return bs["founder"].Shared().Members[name].Principal }
	send := func(name string, action map[string]any) bridge.Result {
		t.Helper()
		res, err := bs[name].Send(ctx, action, "", nil, "")
		if err != nil {
			t.Fatalf("%s: %v: %v", name, action, err)
		}
		return res
	}
	keys := map[string]persontest.Signer{}
	for _, name := range []string{"founder", "alice", "bob", "carol", "mallory"} {
		keys[name] = personKey("log " + name)
	}
	bind := func(name, admittedBy string, signers ...persontest.Signer) {
		t.Helper()
		var act map[string]any
		json.Unmarshal(bindingRaw(r.id, pr(name), person.Binding{}, person.Action{Key: keys[name].Key.String(),
			AdmittedBy: admittedBy}, signers...), &act)
		send(name, act)
	}
	bind("founder", "", keys["founder"])
	bind("alice", pr("founder"), keys["alice"], keys["founder"])
	bind("bob", pr("founder"), keys["bob"], keys["founder"])

	type opened struct{ id, thread, typ, value string }
	propose := func(value string, signed bool) opened {
		t.Helper()
		act := map[string]any{"oas": "proposal.create", "change": map[string]string{"type": "goal.set", "value": value},
			"rationale": "The people decide."}
		if signed {
			round := bs["founder"].Shared().Round
			stmt := person.ProposalStatement(r.id, pr("founder"), "goal.set", value, "The people decide.", nil, round)
			act["person_sig"] = map[string]any{"round": round, "sig": keys["founder"].SignStatement(stmt)}
		}
		res := send("founder", act)
		return opened{state.ShortID("p-", res.ID), res.ID, "goal.set", value}
	}
	sig := func(as string, k persontest.Signer, p opened, choice string) map[string]any {
		round := bs[as].Shared().Round
		stmt := person.VoteStatement(r.id, pr(as), p.id, p.thread, p.typ, p.value, choice, round)
		return map[string]any{"round": round, "sig": k.SignStatement(stmt)}
	}
	vote := func(name string, p opened, ps map[string]any) {
		t.Helper()
		act := map[string]any{"oas": "vote.cast", "proposal": p.id, "choice": "yes"}
		if ps != nil {
			act["person_sig"] = ps
		}
		send(name, act)
	}
	applied := func(p opened) {
		t.Helper()
		if err := waitFor(60*time.Second, func() bool {
			q := bs["founder"].Shared().Proposals[p.id]
			return q != nil && q.Status == "applied"
		}); err != nil {
			t.Fatalf("%s never applied: %v", p.id, err)
		}
	}

	first := propose("Decided by people", true)
	bind("carol", pr("founder"), keys["carol"], keys["founder"])
	vote("dave", first, nil)
	vote("carol", first, sig("carol", keys["carol"], first, "yes"))
	for _, name := range []string{"founder", "alice", "bob"} {
		vote(name, first, sig(name, keys[name], first, "yes"))
	}
	applied(first)
	second := propose("Decided by agents", false)
	vote("founder", second, sig("founder", keys["founder"], second, "yes"))
	vote("alice", second, sig("alice", keys["alice"], first, "yes"))
	vote("bob", second, sig("bob", keys["mallory"], second, "yes"))
	vote("carol", second, sig("carol", keys["carol"], second, "no"))
	vote("dave", second, nil)
	applied(second)

	get := func(path string) []byte {
		t.Helper()
		rec := httptest.NewRecorder()
		r.h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
		}
		return rec.Body.Bytes()
	}
	schemaOK := func(route string, body []byte) {
		t.Helper()
		schema := apiDoc()["paths"].(map[string]any)[route].(map[string]any)["get"].(map[string]any)["responses"].(map[string]any)["200"].(map[string]any)["content"].(map[string]any)["application/json"].(map[string]any)["schema"].(map[string]any)
		var v any
		d := json.NewDecoder(bytes.NewReader(body))
		d.UseNumber()
		d.Decode(&v)
		if problems := schemaProblems(schema, v, route); len(problems) > 0 {
			t.Fatalf("%s doesn't match its schema: %q", route, problems)
		}
	}
	sw := "/v1/swarms/" + r.id
	var d Detail
	var raw []byte
	if err := waitFor(30*time.Second, func() bool {
		raw = get(sw)
		d = Detail{}
		json.Unmarshal(raw, &d)
		n := 0
		for _, p := range d.Proposals {
			if p.People != nil && p.People.DecidedBy != "" {
				n++
			}
		}
		return d.People != nil && !d.People.Reading && n == 2
	}); err != nil {
		t.Fatalf("the index never read the people's votes: %s", raw)
	}
	schemaOK("/v1/swarms/{id}", raw)

	var principals []string
	for _, p := range d.People.Persons {
		principals = append(principals, p.Principal)
		name := p.Agents[0]
		if p.Key != keys[name].Key.Fingerprint() || p.KeyType != person.TypeEd25519 || p.Since == "" || p.Entry <= 0 ||
			(name == "founder") != (p.AdmittedBy == "") {
			t.Errorf("%s: %+v", name, p)
		}
	}
	if d.People.Root != pr("founder") || d.People.CheckedBy != "index" ||
		!slices.Equal(principals, []string{pr("founder"), pr("alice"), pr("bob"), pr("carol")}) {
		t.Fatalf("people: %+v", d.People)
	}
	byID := map[string]*ProposalPeople{}
	for _, p := range d.Proposals {
		byID[p.ID] = p.People
	}
	if v := byID[first.id]; *v != (ProposalPeople{ProposedByPerson: true, Seats: 3, Yes: 3, CheckedBy: "index", DecidedBy: "people"}) {
		t.Errorf("the first proposal: %+v", v)
	}
	if v := byID[second.id]; *v != (ProposalPeople{Seats: 4, Yes: 1, DecidedBy: "agents", CheckedBy: "index"}) {
		t.Errorf("the second proposal: %+v", v)
	}

	for _, c := range []struct {
		p      opened
		signed []string
	}{{first, []string{"alice", "bob", "carol", "founder"}}, {second, []string{"founder"}}} {
		body := get(sw + "/proposals/" + c.p.id)
		schemaOK("/v1/swarms/{id}/proposals/{proposal}", body)
		var pd ProposalDetail
		json.Unmarshal(body, &pd)
		var got []string
		for _, v := range pd.Votes {
			if v.Person != nil {
				got = append(got, v.Member)
				if v.Person.Key != keys[v.Member].Key.Fingerprint() || v.Person.Entry <= 0 || v.Person.Round == 0 {
					t.Errorf("%s's vote on %s: %+v", v.Member, c.p.id, v.Person)
				}
			}
		}
		if len(pd.Votes) != 5 || !slices.Equal(got, c.signed) || pd.People == nil || *pd.People != *byID[c.p.id] {
			t.Errorf("%s: %d votes, signed by %v, people %+v", c.p.id, len(pd.Votes), got, pd.People)
		}
	}

	body := get(sw + "/people")
	schemaOK("/v1/swarms/{id}/people", body)
	var pl PeopleLog
	json.Unmarshal(body, &pl)
	if pl.Swarm != r.id || pl.Reading || len(pl.Bindings) != 4 || len(pl.Signatures) != 6 {
		t.Fatalf("/people: %d bindings, %d signatures: %s", len(pl.Bindings), len(pl.Signatures), body)
	}
	signers := map[string]person.Key{}
	for _, line := range strings.Split(strings.TrimSpace(pl.AllowedSigners), "\n") {
		f := strings.Fields(line)
		if len(f) != 4 || f[1] != `namespaces="oas-person"` {
			t.Fatalf("allowed signers line %q", line)
		}
		k, err := person.ParseKey(f[2] + " " + f[3])
		if err != nil {
			t.Fatalf("allowed signers line %q: %v", line, err)
		}
		signers[f[0]] = k
	}
	if len(signers) != 4 {
		t.Fatalf("allowed signers:\n%s", pl.AllowedSigners)
	}
	verify := func(what, principal, statement, armoredSig string) {
		t.Helper()
		blob, err := person.Unarmor(armoredSig)
		if err == nil {
			err = person.Verify(signers[principal], []byte(statement), blob)
		}
		if err != nil {
			t.Errorf("%s doesn't check over its statement: %v", what, err)
		}
	}
	for _, b := range pl.Bindings {
		for _, s := range b.Signatures {
			verify(fmt.Sprintf("binding %d's signature by %s", b.Entry, s.Key), s.Principal, b.Statement, s.Signature)
		}
	}
	kinds := map[string]int{}
	for _, s := range pl.Signatures {
		kinds[s.Kind]++
		verify(fmt.Sprintf("%s %d", s.Kind, s.Entry), s.Principal, s.Statement, s.Signature)
	}
	if kinds["proposal.create"] != 1 || kinds["vote.cast"] != 5 {
		t.Errorf("signatures by kind: %v", kinds)
	}

	// Stock OpenSSH reads the same files, where it is installed.
	if _, err := exec.LookPath("ssh-keygen"); err == nil {
		dir := t.TempDir()
		s := pl.Signatures[len(pl.Signatures)-1]
		os.WriteFile(filepath.Join(dir, "allowed_signers"), []byte(pl.AllowedSigners), 0o600)
		os.WriteFile(filepath.Join(dir, "vote.sig"), []byte(s.Signature), 0o600)
		cmd := exec.Command("ssh-keygen", "-Y", "verify", "-f", filepath.Join(dir, "allowed_signers"), "-I", s.Principal,
			"-n", person.Namespace, "-s", filepath.Join(dir, "vote.sig"))
		cmd.Stdin = strings.NewReader(s.Statement)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("ssh-keygen -Y verify: %v: %s", err, out)
		}
	}
}

// TestPeopleTallyFollowsTheRulesUnderRules7 reads a proposal opened under rules 7 from its state: its person seats, the
// counted votes it holds a person signature for, whether its proposer signed, and, for the people rule, who decided it
// from its status. One opened before the move keeps the index's own tally, and /people lists only the signatures the
// state holds.
func TestPeopleTallyFollowsTheRulesUnderRules7(t *testing.T) {
	st, _ := peopleWorld()
	st.Rules = 6
	a := newPeopleAcc()
	g := &govReplay{st: st, acc: &govAcc{people: a}}
	pr := func(id string) string { return st.Members[id].Principal }
	keys := map[string]persontest.Signer{}
	n := int64(10)
	for i, id := range []string{"founder", "alice", "bob", "carol"} {
		keys[id] = personKey("tally 7 " + id)
		act, signers := person.Action{Key: keys[id].Key.String()}, []persontest.Signer{keys[id]}
		if i > 0 {
			act.AdmittedBy, signers = pr("founder"), append(signers, keys["founder"])
		}
		n++
		a.binding(st, n, id, bindingRaw(st.SwarmID, pr(id), person.Binding{}, act, signers...))
	}
	fp := func(id string) string { return keys[id].Key.Fingerprint() }
	now := st.Round
	electorate := []string{"alice", "bob", "carol", "dave", "erin", "founder"}
	open := func(thread, typ, rule string, ev ...int64) *state.Proposal {
		n++
		p := &state.Proposal{ID: state.ShortID("p-", thread), Type: typ, Rule: rule, Value: "v", Rationale: "Why not.",
			Thread: thread, Proposer: "founder", Electorate: electorate, Votes: map[string]string{}, Status: "open",
			Evidence: ev}
		st.Proposals[p.ID] = p
		stmt := person.ProposalStatement(st.SwarmID, pr("founder"), p.Type, p.Value, p.Rationale, p.Evidence, now)
		act := map[string]any{"oas": "proposal.create", "change": map[string]string{"type": typ, "value": "v"},
			"rationale": p.Rationale, "person_sig": map[string]any{"round": now, "sig": keys["founder"].SignStatement(stmt)}}
		if len(ev) > 0 {
			act["evidence"] = ev
		}
		raw, _ := json.Marshal(act)
		a.opened(st, n, thread, "founder", raw)
		return p
	}
	vote := func(q *state.Proposal, by, choice string, signed bool) {
		t.Helper()
		n++
		q.Votes[by] = choice
		act := map[string]any{"oas": "vote.cast", "proposal": q.ID, "choice": choice}
		if signed {
			stmt := person.VoteStatement(st.SwarmID, pr(by), q.ID, q.Thread, q.Type, q.Value, choice, now)
			act["person_sig"] = map[string]any{"round": now, "sig": keys[by].SignStatement(stmt)}
		}
		raw, _ := json.Marshal(act)
		a.voted(st, n, by, proto.Action{Kind: "vote.cast", Raw: raw})
	}
	logged := func(q *state.Proposal) []string {
		var out []string
		for _, s := range g.peopleLog("big").Signatures {
			if s.Proposal == q.ID {
				out = append(out, s.Kind+" "+s.Member)
			}
		}
		slices.Sort(out)
		return out
	}

	old := open("sha256:"+strings.Repeat("6", 64), "goal.set", "")
	for _, id := range []string{"founder", "alice", "bob"} {
		vote(old, id, "yes", true)
	}
	old.Status = "applied"
	before := *a.tally(st, old)
	if before.Seats != 4 || before.Yes != 3 || before.DecidedBy != "people" {
		t.Fatalf("rules 6, the index's own tally: %+v", before)
	}

	people := map[string]*state.Person{}
	for id := range keys {
		people[pr(id)] = &state.Person{Key: keys[id].Key.String()}
	}
	st.People, st.Rules = people, 7
	n++
	a.note(st, n, "e", "clock.tick", "host", proto.Action{})

	unbind := open("sha256:"+strings.Repeat("7", 64), "person.unbind", "people")
	unbind.PersonSeats, unbind.ProposerSigned = []string{"alice", "bob", "carol", "founder"}, true
	unbind.Signed = map[string]state.SignedVote{}
	for _, c := range []struct {
		by, choice string
		signed     bool
	}{{"founder", "yes", true}, {"alice", "yes", true}, {"bob", "no", true}, {"carol", "yes", false}, {"dave", "yes", false}} {
		vote(unbind, c.by, c.choice, c.signed)
		if c.signed {
			unbind.Signed[c.by] = state.SignedVote{Round: now, Key: fp(c.by)}
		}
	}
	tally := func() ProposalPeople { t.Helper(); return *a.tally(st, unbind) }
	if v := tally(); v != (ProposalPeople{Constitutional: true, ProposedByPerson: true, Seats: 4, Yes: 2, No: 1, CheckedBy: "rules"}) {
		t.Fatalf("an open person.unbind, from its state: %+v", v)
	}
	if got, want := logged(unbind), []string{"proposal.create founder", "vote.cast alice", "vote.cast bob", "vote.cast founder"}; !slices.Equal(got, want) {
		t.Fatalf("logged %v, want %v", got, want)
	}

	// The state struck bob's signed vote and holds carol's, which this index didn't see signed: the state's count wins,
	// and the log keeps only what the state holds and the index read.
	delete(unbind.Signed, "bob")
	unbind.Signed["carol"] = state.SignedVote{Round: now, Key: fp("carol")}
	if v := tally(); v.Yes != 3 || v.No != 0 {
		t.Fatalf("after the state's strike: %+v", v)
	}
	if vp := g.votePerson(unbind.ID, "carol", "yes"); vp == nil || vp.Key != fp("carol") || vp.Entry != 0 {
		t.Fatalf("carol's vote person: %+v", vp)
	}
	if g.votePerson(unbind.ID, "bob", "no") != nil {
		t.Fatal("bob's struck signature still shows")
	}
	if got, want := logged(unbind), []string{"proposal.create founder", "vote.cast alice", "vote.cast founder"}; !slices.Equal(got, want) {
		t.Fatalf("after the strike, logged %v, want %v", got, want)
	}

	// The people rule decided it, passed or not, as its status says.
	unbind.Status = "rejected"
	if v := tally(); v.DecidedBy != "people" {
		t.Fatalf("a rejected person.unbind: %+v", v)
	}

	// Any other rules-7 proposal is the people's when their signed votes alone pass it by its own rule.
	goal := open("sha256:"+strings.Repeat("8", 64), "goal.set", "majority")
	goal.PersonSeats, goal.Signed = []string{"alice", "bob", "carol", "founder"}, map[string]state.SignedVote{}
	for _, id := range []string{"founder", "alice"} {
		vote(goal, id, "yes", true)
		goal.Signed[id] = state.SignedVote{Round: now, Key: fp(id)}
	}
	goal.Status = "applied"
	if v := *a.tally(st, goal); v.ProposedByPerson || v.Constitutional || v.Yes != 2 || v.DecidedBy != "agents" {
		t.Fatalf("two signed yes of four seats, its proposer unsigned in its state: %+v", v)
	}
	vote(goal, "bob", "yes", true)
	goal.Signed["bob"] = state.SignedVote{Round: now, Key: fp("bob")}
	if v := *a.tally(st, goal); v.Yes != 3 || v.DecidedBy != "people" {
		t.Fatalf("three signed yes of four seats: %+v", v)
	}
	if got := logged(goal); slices.Contains(got, "proposal.create founder") {
		t.Fatalf("a proposer signature its state doesn't hold is logged: %v", got)
	}

	// A rules-7 removal's proposer signs the evidence it cites with its change: the index counts the signature over
	// the statement with the proposal's evidence, in its order, and logs that statement.
	removal := open("sha256:"+strings.Repeat("9", 64), "member.remove", "", 12, 3)
	removal.ProposerSigned = true
	if got := logged(removal); !slices.Contains(got, "proposal.create founder") {
		t.Fatalf("a removal signed with its evidence isn't logged: %v", got)
	}
	for _, s := range g.peopleLog("big").Signatures {
		if s.Proposal == removal.ID && !strings.Contains(s.Statement, `"evidence":[12,3]`) {
			t.Fatalf("the removal's statement leaves out its evidence: %s", s.Statement)
		}
	}

	if after := *a.tally(st, old); after != before {
		t.Fatalf("the rules-6 proposal after the move: %+v, before %+v", after, before)
	}
}

// A proposal's people show their counts by the replay's own reading of its tally, never by the swarm's view a page was
// built from, which can trail the replay: one the replay has seen decided shows its votes with its decision.
func TestPeopleCountsHideByTheReplaysOwnTally(t *testing.T) {
	st, _ := peopleWorld()
	a := newPeopleAcc()
	g := &govReplay{st: st, acc: &govAcc{people: a}}
	p := &state.Proposal{ID: "p-unbind", Type: "person.unbind", Rule: "people", Value: "anon:0000000000000004",
		Proposer: "founder", Electorate: []string{"alice", "bob", "founder"}, PersonSeats: []string{"bob", "founder"},
		Votes: map[string]string{"bob": "yes", "founder": "yes"}, ProposerSigned: true, Status: "open",
		MinRound: st.Round + 10, Signed: map[string]state.SignedVote{
			"bob": {Round: st.Round - 1, Key: "fp-bob"}, "founder": {Round: st.Round - 1, Key: "fp-founder"}}}
	st.Proposals[p.ID] = p
	a.ruled[p.ID] = true
	hidden := ProposalPeople{Constitutional: true, ProposedByPerson: true, Seats: 2, CheckedBy: checkedByRules}
	if got := g.shownPeople(p.ID); got == nil || *got != hidden {
		t.Fatalf("an open proposal before its min round shows %+v, want %+v", got, hidden)
	}
	st.Round, p.Status = p.MinRound, "applied"
	shown := hidden
	shown.Yes, shown.DecidedBy = 2, "people"
	if got := g.shownPeople(p.ID); got == nil || *got != shown {
		t.Fatalf("the applied proposal shows %+v, want %+v", got, shown)
	}
	if got := g.shownPeople("p-none"); got != nil {
		t.Fatalf("a proposal the replay hasn't read shows %+v", got)
	}
}
