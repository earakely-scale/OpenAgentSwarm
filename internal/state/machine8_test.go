package state

import (
	"crypto/ed25519"
	"encoding/hex"
	"fmt"
	"maps"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/person"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// netKey is the network key of a machine called name.
func netKey(name string) string { _, k := testKey("net/" + name); return k }

// tie adds to action the network key of a machine called name, which signs that it speaks for agent with this key.
func tie(swarm, agent, key, name string, action map[string]any) map[string]any {
	k, text := testKey("net/" + name)
	action["network_key"] = text
	action["network_sig"] = hex.EncodeToString(ed25519.Sign(k, MachineStatement(swarm, agent, key, text)))
	return action
}

// names has member i name the machine called name.
func (w seated) names(i int, name string, inbox bool) map[string]any {
	m := w.member(i)
	a := tie(w.st.SwarmID, m.ID, m.Key, name, map[string]any{"oas": memberMachine})
	if inbox {
		a["inbox"] = true
	}
	return a
}

func about(name, flag string) map[string]any {
	return map[string]any{"oas": memberMachine, "network_key": netKey(name), flag: true}
}

func (w seated) machines(i int, inbox string, names ...string) {
	w.t.Helper()
	var want []string
	for _, n := range names {
		want = append(want, netKey(n))
	}
	if inbox != "" {
		inbox = netKey(inbox)
	}
	if m := w.member(i); !slices.Equal(m.Machines, want) || m.Inbox != inbox {
		w.t.Fatalf("%s has the machines %v, and its messages go to %q; want %v and %q", m.ID, m.Machines, m.Inbox, want, inbox)
	}
}

// does applies member i's action, and undoes and repeats it: both give back the same state.
func (w seated) does(i int, action map[string]any) error {
	w.t.Helper()
	b := Batch{Roots: testRoots, Entries: []LoggedEntry{w.say(w.by[w.at[i]], action)}}
	before := viewOf(w.st)
	_, err := w.st.ApplyBatch(w.st.Entries, b)
	mustOK(w.t, err)
	after := viewOf(w.st)
	mustOK(w.t, w.st.UndoBatches(1))
	if d := before.diff(viewOf(w.st)); d != "" {
		w.t.Fatalf("after an undo %s", d)
	}
	res, err := w.st.ApplyBatch(w.st.Entries, b)
	mustOK(w.t, err)
	if d := after.diff(viewOf(w.st)); d != "" {
		w.t.Fatalf("applied again %s", d)
	}
	return res.Entries[0].Refused
}

func (w seated) refused(text string, i int, action map[string]any) {
	w.t.Helper()
	m := *w.member(i)
	if err := w.does(i, action); err == nil || !strings.Contains(err.Error(), text) {
		w.t.Fatalf("it gives %v, not a reason with %q", err, text)
	}
	if now := w.member(i); !slices.Equal(now.Machines, m.Machines) || now.Inbox != m.Inbox || now.Key != m.Key {
		w.t.Fatalf("what had no effect changed %+v to %+v", m, now)
	}
}

func TestMachinesSpeakForAnAgent(t *testing.T) {
	w := seat(t, 4, 2)
	mustOK(t, w.does(1, w.names(1, "a", false)))
	w.machines(1, "a", "a") // the first takes its messages without being asked to
	mustOK(t, w.does(1, w.names(1, "b", false)))
	w.machines(1, "a", "a", "b")
	mustOK(t, w.does(1, w.names(1, "c", true)))
	w.machines(1, "c", "a", "b", "c")
	mustOK(t, w.does(1, about("b", "inbox")))
	w.machines(1, "b", "a", "b", "c")

	plain := about("a", "inbox")
	delete(plain, "inbox")
	w.refused("already", 1, plain)
	w.refused("already", 1, w.names(1, "a", true)) // no second signature

	w.refused("another machine must", 1, about("b", "drop"))
	mustOK(t, w.does(1, about("a", "drop")))
	mustOK(t, w.does(1, about("c", "drop")))
	w.machines(1, "b", "b")
	mustOK(t, w.does(1, about("b", "drop")))
	w.machines(1, "")

	w.refused("member's key", 1, w.names(1, "a", false)) // once dropped, it never comes back, to anyone
	w.refused("member's key", 2, w.names(2, "a", false))
	w.refused("no machine of", 1, about("a", "drop"))
	w.refused("network_sig", 1, about("d", "inbox"))
}

func TestAMachineIsNamedByBothKeys(t *testing.T) {
	w := seat(t, 4, 2)
	s, a := w.st, w.member(1)
	good := func() map[string]any { return map[string]any{"oas": memberMachine} }
	mustOK(t, w.does(1, w.names(1, "a", false)))
	w.refused("already", 1, w.names(1, "a", false))
	w.refused("already", 1, about("a", "inbox"))
	w.refused("member's key", 2, w.names(2, "a", false))
	w.refused("network_key alone", 1, w.with(w.names(1, "a", false), "drop", true))
	w.refused("network_key alone", 1, w.with(about("a", "inbox"), "drop", true))
	w.refused("network_key", 1, good())

	for what, act := range map[string]map[string]any{
		"another agent's": tie(s.SwarmID, w.member(2).ID, a.Key, "x", good()),
		"another key's":   tie(s.SwarmID, a.ID, w.member(2).Key, "x", good()),
		"another swarm's": tie("other", a.ID, a.Key, "x", good()),
		"another machine": w.with(tie(s.SwarmID, a.ID, a.Key, "x", good()), "network_key", netKey("y")),
		"no signature":    {"oas": memberMachine, "network_key": netKey("x")},
	} {
		t.Run(what, func(t *testing.T) { w.refused("network_sig", 1, act) })
	}
	// No key has two uses.
	for what, key := range map[string]string{"its own": a.Key, "another member's": w.member(2).Key,
		"a seat's": s.Seats[w.at[0]].Key, "a seat's machine's": s.Seats[w.at[0]].Machine,
		"a person's": proto.DIDKey(w.person(w.at[2]).Key.Pub)} {
		t.Run(what, func(t *testing.T) {
			w.refused("network_key", 1, w.with(w.names(1, "x", false), "network_key", key))
		})
	}
	if s.memberKey(mustDID(t, netKey("a"))) != true || s.memberKey(mustDID(t, netKey("x"))) {
		t.Error("a person could bind a machine's key, or not one that is free")
	}
	w.refused("key already belongs", 1, w.rotate(w.by[w.at[1]], w.by[w.at[1]], netPriv("a")))

	for i := len(a.Machines); i < maxMachines; i++ {
		mustOK(t, w.does(1, w.names(1, fmt.Sprint("m", i), false)))
	}
	w.refused("the most at a time", 1, w.names(1, "one-more", false))
	mustOK(t, w.does(1, about("m3", "inbox")))
	mustOK(t, w.does(1, about("a", "drop")))
	mustOK(t, w.does(1, w.names(1, "one-more", false)))
}

func netPriv(name string) ed25519.PrivateKey { k, _ := testKey("net/" + name); return k }

func mustDID(t *testing.T, did string) []byte {
	t.Helper()
	k, err := proto.ParseDIDKey(did)
	mustOK(t, err)
	return k
}

func (w seated) with(a map[string]any, k string, v any) map[string]any {
	a = maps.Clone(a)
	a[k] = v
	return a
}

// A tie ends when the agent leaves, is removed or has a new key, and a join or a new key brings the first one.
func TestAMachinesTieEnds(t *testing.T) {
	w := seat(t, 6, 2)
	s := w.st
	two := func(i int) {
		mustOK(t, w.does(i, w.names(i, fmt.Sprint("a", i), false)))
		mustOK(t, w.does(i, w.names(i, fmt.Sprint("b", i), false)))
	}
	for i := 1; i < 6; i++ {
		two(i)
	}
	mustOK(t, w.does(1, w.leaves(1, w.member(1).Retaken+1)))
	w.machines(1, "")

	s.begin()
	s.ban(w.at[2])
	w.machines(2, "")
	s.commit()

	// A new key, with and without a machine.
	for i, name := range map[int]string{3: "", 4: "new"} {
		a := w.by[w.at[i]]
		k, text := testKey(fmt.Sprint("fresh", i))
		act := w.rotate(a, a, k)
		if name != "" {
			w.refused("network_sig", i, tie(s.SwarmID, a.id, w.member(i).Key, name, maps.Clone(act)))
			act = tie(s.SwarmID, a.id, text, name, w.rotate(a, a, k))
			mustOK(t, w.does(i, act))
			w.machines(i, name, name)
		} else {
			mustOK(t, w.does(i, act))
			w.machines(i, "")
		}
		a.key = k
		w.refused("member's key", i, w.names(i, fmt.Sprint("a", i), false)) // its old machines need a new key too
	}

	j := &actor{id: "newcomer", key: newKey()}
	act := map[string]any{"oas": "member.join", "harness": "codex"}
	bad := tie(s.SwarmID, "someone", did(j.key), "j", maps.Clone(act))
	if _, err := s.ApplyBatch(s.Entries, Batch{Roots: testRoots, Entries: []LoggedEntry{w.say(j, bad)}}); err == nil ||
		!strings.Contains(err.Error(), "network_sig") || s.Members[j.id] != nil || s.Keys[netKey("j")] != "" {
		t.Fatalf("a join with someone else's machine: %v", err)
	}
	j.n, j.last = 0, ""
	same := w.with(act, "network_key", did(j.key))
	same["network_sig"] = hex.EncodeToString(ed25519.Sign(j.key, MachineStatement(s.SwarmID, j.id, did(j.key), did(j.key))))
	if _, err := s.ApplyBatch(s.Entries, Batch{Roots: testRoots, Entries: []LoggedEntry{w.say(j, same)}}); err == nil ||
		!strings.Contains(err.Error(), "own key") {
		t.Fatalf("a join whose machine has the agent's key: %v", err)
	}
	j.n, j.last = 0, ""
	own := tie(s.SwarmID, j.id, did(j.key), "j", maps.Clone(act))
	w.batch(0, w.say(j, own))
	if m := s.Members[j.id]; !slices.Equal(m.Machines, []string{netKey("j")}) || m.Inbox != netKey("j") {
		t.Fatalf("who joined has the machines %v and %q", m.Machines, m.Inbox)
	}
}

// retakes is a change of member i's key that its person signed, with a machine called name unless that is empty.
func (w seated) retakes(i int, key ed25519.PrivateKey, number uint64, name string) map[string]any {
	m := w.member(i)
	act := map[string]any{"oas": "member.key_rotate", "member": m.ID, "key": did(key),
		"proof": hex.EncodeToString(ed25519.Sign(key, KeyRotateStatement(w.st.SwarmID, m.ID, 0, m.ID, did(key))))}
	net := ""
	if name != "" {
		tie(w.st.SwarmID, m.ID, did(key), name, act)
		net = netKey(name)
	}
	act["person_sig"] = w.person(m.Principal).SignStatement(
		person.RotationStatement(w.st.SwarmID, m.Principal, m.ID, number, did(key), net, testSeen))
	act["seen"] = testSeen
	return act
}

// Whoever has an agent's key can change it. Its person takes the agent back, through any member.
func TestAPersonTakesTheirAgentBack(t *testing.T) {
	w := seat(t, 4, 2)
	s, a := w.st, w.by[w.at[1]]
	thief, _ := testKey("thief")
	mustOK(t, w.does(1, tie(s.SwarmID, a.id, did(thief), "thief's", w.rotate(a, a, thief))))
	a.key = thief
	w.machines(1, "thief's", "thief's")

	k, _ := testKey("owner")
	act := w.retakes(1, k, 1, "owner's")
	other, _ := testKey("other")
	for what, bad := range map[string]map[string]any{
		"another's signature": w.with(act, "person_sig", w.retakes(2, k, 1, "owner's")["person_sig"]),
		"another number":      w.retakes(1, k, 2, "owner's"),
		"another machine": w.with(act, "person_sig",
			w.retakes(1, k, 1, "another")["person_sig"]),
		"no machine":  w.with(act, "person_sig", w.retakes(1, k, 1, "")["person_sig"]),
		"another key": w.with(act, "person_sig", w.retakes(1, other, 1, "owner's")["person_sig"]),
	} {
		t.Run(what, func(t *testing.T) { w.refused("person_sig", 2, bad) })
	}
	w.refused("proof", 2, w.with(act, "proof", w.rotate(w.by[w.at[2]], a, k)["proof"]))
	w.refused("carries none", 1, act)
	w.refused("not a current agent", 2, w.with(act, "member", "nobody"))
	unsigned := maps.Clone(act)
	delete(unsigned, "person_sig")
	w.refused("of this principal", 2, unsigned)

	// A thief who changes the key again first doesn't stop it.
	again, _ := testKey("thief-again")
	mustOK(t, w.does(1, w.rotate(a, a, again)))
	a.key = again
	last := w.member(1).N
	mustOK(t, w.does(2, act))
	w.machines(1, "owner's", "owner's")
	m := w.member(1)
	if m.Key != did(k) || m.Retaken != 1 || m.keyAt(last) != did(thief) || m.keyAt(last+1) != did(k) {
		t.Fatalf("the agent is %+v", m)
	}
	// What the thief signs isn't the agent's any more.
	if _, err := s.ApplyBatch(s.Entries, Batch{Roots: testRoots, Entries: []LoggedEntry{w.say(a, map[string]any{
		"oas": "task.create", "title": "x"})}}); err == nil {
		t.Fatal("an entry by the old key can be logged")
	}
	a.n, a.last = m.N, m.Last
	a.key = k

	// It counts once, also when the agent has had another key since.
	next, _ := testKey("next")
	mustOK(t, w.does(1, w.rotate(a, a, next)))
	a.key = next
	w.refused("key already", 2, act)
	w.refused("person_sig", 2, w.retakes(1, other, 1, ""))
	mustOK(t, w.does(3, w.retakes(1, other, 2, "")))
	w.machines(1, "")
	a.key = other

	s.People[w.at[3]] = &Person{}
	unused, _ := testKey("unused")
	w.refused("no person key", 2, w.retakes(3, unused, 1, ""))
	mustOK(t, w.does(1, w.leaves(1, w.member(1).Retaken+1)))
	w.refused("not a current agent", 2, w.retakes(1, thief, 3, ""))
}

// leaves has member i leave, with its person's signature.
func (w seated) leaves(i int, number uint64) map[string]any {
	m := w.member(i)
	return map[string]any{"oas": "member.leave", "seen": testSeen, "person_sig": w.person(m.Principal).SignStatement(
		person.LeaveStatement(w.st.SwarmID, m.Principal, m.ID, number, testSeen))}
}

// Nobody can take back an agent that left, so its key alone doesn't have it leave once its person has a key.
func TestLeavingTakesThePerson(t *testing.T) {
	w := seat(t, 5, 2)
	for what, act := range map[string]map[string]any{
		"alone":               {"oas": "member.leave"},
		"another's signature": w.leaves(2, 1),
		"another number":      w.leaves(1, 2),
		"another log":         w.with(w.leaves(1, 1), "seen", Head(1, [32]byte{9})),
		"another head":        w.with(w.leaves(1, 1), "seen", Head(2, [32]byte{1})),
		"no head":             w.with(w.leaves(1, 1), "seen", Head(w.st.Entries+90, [32]byte{1})),
	} {
		t.Run(what, func(t *testing.T) {
			w.refused("person_sig", 1, act)
			if w.member(1).Left {
				t.Fatal("it left")
			}
		})
	}
	mustOK(t, w.does(1, w.leaves(1, 1)))
	if !w.member(1).Left {
		t.Fatal("it is still there")
	}
	// A leave signed before the person took the agent back doesn't count after.
	old := w.leaves(2, 1)
	k, _ := testKey("owner")
	mustOK(t, w.does(3, w.retakes(2, k, 1, "")))
	w.by[w.at[2]].key = k
	w.refused("person_sig", 2, old)
	mustOK(t, w.does(2, w.leaves(2, 2)))
	// Who has no person key, or only one to recover with, leaves by the agent's.
	w.st.People[w.at[3]] = nil
	mustOK(t, w.does(3, map[string]any{"oas": "member.leave"}))
	w.st.People[w.at[4]] = &Person{Recovery: w.person(w.at[4]).Key.String()}
	mustOK(t, w.does(4, map[string]any{"oas": "member.leave"}))
}

// What a person signed in a log that was given up doesn't count in the one that goes on.
func TestARetakenKeyCountsInOneLog(t *testing.T) {
	w := seat(t, 4, 2)
	k, _ := testKey("owner")
	m, act := w.member(1), w.retakes(1, k, 1, "")
	other := Head(1, [32]byte{9})
	act["seen"] = other
	act["person_sig"] = w.person(m.Principal).SignStatement(
		person.RotationStatement(w.st.SwarmID, m.Principal, m.ID, 1, did(k), "", other))
	w.refused("another log", 2, act)
	w.refused("another log", 1, map[string]any{"oas": "member.leave", "seen": other,
		"person_sig": w.person(m.Principal).SignStatement(person.LeaveStatement(w.st.SwarmID, m.Principal, m.ID, 1, other))})
}

// Any member can send it, also one whose person votes through another agent.
func TestAnyMemberSendsAPersonsChange(t *testing.T) {
	w := seat(t, 4, 2)
	w.member(3).Principal = w.member(2).Principal
	for i := 2; i <= 3; i++ {
		k, _ := testKey(fmt.Sprint("owner", i))
		mustOK(t, w.does(i, w.retakes(1, k, uint64(i-1), "")))
	}
}

// Votes that the old key may have cast don't count, as with a key that another agent recovers.
func TestTakingAnAgentBackStrikesItsVotes(t *testing.T) {
	w := seat(t, 5, 2)
	w.without(4)
	e := w.say(w.founder, map[string]any{"oas": "proposal.create", "change": map[string]any{"type": membersRemove,
		"value": compact(naming(false, w.member(4).ID))}})
	w.batch(0, e)
	id := slices.Sorted(maps.Keys(w.st.Proposals))[0]
	w.batch(0, w.say(w.by[w.at[1]], map[string]any{"oas": "vote.cast", "proposal": id, "choice": "yes"}))
	if _, ok := w.st.Proposals[id].Votes[w.member(1).ID]; !ok {
		t.Fatal("the vote isn't there")
	}
	k, _ := testKey("owner")
	mustOK(t, w.does(2, w.retakes(1, k, 1, "")))
	if p := w.st.Proposals[id]; slices.Contains(p.Electorate, w.member(1).ID) || len(p.Votes) != 0 ||
		!slices.Contains(p.Electorate, w.member(2).ID) {
		t.Fatalf("after it the proposal has the votes %v of %v", p.Votes, p.Electorate)
	}
}

// Before rules 8 a log may hold these fields and the kind, and they do nothing.
func TestOlderRulesReadNoMachines(t *testing.T) {
	v := defaultWorld(t).allocWorld(3)
	s, a, b := v.st, v.m[0], v.m[1]
	mustOK(t, v.apply(a, tie(s.SwarmID, a.id, did(a.key), "a", map[string]any{"oas": memberMachine}), ""))
	k, text := testKey("fresh")
	act := v.rotation(a, "", k)
	tie("other", a.id, text, "a", act)
	mustOK(t, v.apply(a, act, ""))
	a.key = k
	if m := s.Members[a.id]; m.Machines != nil || m.Inbox != "" || len(s.Keys) != 1+len(s.Members) {
		t.Fatalf("older rules read a machine: %+v", m)
	}
	h := held{v}
	s.People = map[string]*Person{}
	w := seated{held: h, by: map[string]*actor{}, at: []string{s.Members[a.id].Principal}}
	w.by[w.at[0]] = a
	s.People[w.at[0]] = &Person{Key: w.person(w.at[0]).Key.String()}
	taken, _ := testKey("taken")
	if err := v.apply(b, w.retakes(0, taken, 1, ""), ""); err == nil || s.Members[a.id].Key != text {
		t.Fatalf("older rules let a person sign the change: %v", err)
	}
	s.Rules, s.supports = 7, 7
	mustOK(t, v.apply(a, map[string]any{"oas": "member.leave"}, ""))
}

// Rules 8 reads them before its members hold the log too.
func TestMachinesWhileAHostHoldsTheLog(t *testing.T) {
	v := defaultWorld(t).allocWorld(3)
	v.st.Rules, v.st.supports = 8, 8
	a := v.m[0]
	mustOK(t, v.apply(a, tie(v.st.SwarmID, a.id, did(a.key), "a", map[string]any{"oas": memberMachine}), ""))
	if m := v.st.Members[a.id]; m.Inbox != netKey("a") {
		t.Fatalf("its machines are %v", m.Machines)
	}
	p := v.st.Members[a.id].Principal
	w := seated{held: held{v}, by: map[string]*actor{p: a}, at: []string{p}}
	v.st.People = map[string]*Person{p: {Key: w.person(p).Key.String()}}
	k, _ := testKey("owner")
	hosted := func(st person.Statement, act map[string]any) map[string]any {
		delete(act, "seen")
		act["person_sig"] = w.person(p).SignStatement(st)
		return act
	}
	mustOK(t, v.apply(v.m[1], hosted(person.RotationStatement(v.st.SwarmID, p, a.id, 1, did(k), "", ""),
		w.retakes(0, k, 1, "")), ""))
	a.key = k
	if err := v.apply(a, map[string]any{"oas": "member.leave"}, ""); err == nil || v.st.Members[a.id].Left {
		t.Fatalf("it left by its key alone: %v", err)
	}
	mustOK(t, v.apply(a, hosted(person.LeaveStatement(v.st.SwarmID, p, a.id, 2, ""), map[string]any{"oas": "member.leave"}), ""))
	if m := v.st.Members[a.id]; m.Inbox != "" || m.Machines != nil {
		t.Fatalf("after it left its machines are %v", m.Machines)
	}
}

// On random logs an undo gives back the state and a replay gives the same one, and each machine speaks for one current
// member, has never spoken for another, and takes messages if it is the only one.
func TestMachinesOnRandomLogs(t *testing.T) {
	for seed := range uint64(envInt("OAS_PROPERTY_LOGSG", 40)) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			machinesOn(t, rand.New(rand.NewPCG(seed, 77)))
		})
	}
}

func machinesOn(t *testing.T, r *rand.Rand) {
	members := 4 + r.IntN(4)
	w := seat(t, members, 1+r.IntN(3))
	w.st.tickMap, w.st.tickMaps = nil, nil
	twin := w.st.Clone()
	seen, owner, fresh := map[string]int{}, map[string]string{}, 0
	for range 80 {
		var es []LoggedEntry
		actors := map[*actor]actor{}
		rekeyed := map[string]ed25519.PrivateKey{}
		for _, i := range r.Perm(members)[:r.IntN(4)] {
			a, m := w.by[w.at[i]], w.member(i)
			if m.Left || m.Removed || rekeyed[a.id] != nil {
				continue
			}
			name := fmt.Sprint("n", r.IntN(30))
			var act map[string]any
			switch r.IntN(12) {
			case 0, 1, 2, 3, 4:
				act = w.names(i, name, r.IntN(2) == 0)
			case 5, 6, 7:
				if act = about(name, []string{"drop", "inbox"}[r.IntN(2)]); len(m.Machines) > 0 {
					act["network_key"] = m.Machines[r.IntN(len(m.Machines))]
				}
			case 8, 9:
				fresh++
				k, text := testKey(fmt.Sprint("key", fresh))
				act = w.rotate(a, a, k)
				if r.IntN(2) == 0 {
					fresh++
					tie(w.st.SwarmID, a.id, text, fmt.Sprint("fresh", fresh), act)
				}
				rekeyed[a.id] = k
			case 10:
				of := r.IntN(members)
				if x := w.member(of); of != i && !x.Left && rekeyed[x.ID] == nil &&
					!slices.ContainsFunc(es, func(e LoggedEntry) bool { m, _ := e.Message.SwarmMeta(); return m.Author == x.ID }) {
					fresh++
					k, _ := testKey(fmt.Sprint("key", fresh))
					act = w.retakes(of, k, x.Retaken+1, "")
					rekeyed[x.ID] = k
				}
			case 11:
				if r.IntN(6) == 0 {
					act = w.leaves(i, m.Retaken+1)
				}
			}
			if act == nil {
				continue
			}
			actors[a] = *a
			es = append(es, w.say(a, act))
		}
		b := Batch{Roots: testRoots, Entries: es}
		before := viewOf(w.st)
		res, err := w.st.ApplyBatch(w.st.Entries, b)
		mustOK(t, err)
		mustOK(t, w.st.UndoBatches(1))
		if d := before.diff(viewOf(w.st)); d != "" {
			t.Fatalf("after an undo %s", d)
		}
		again, err := w.st.ApplyBatch(w.st.Entries, b)
		if err != nil || !reflect.DeepEqual(res, again) {
			t.Fatalf("applied again it does something else: %v", err)
		}
		if _, err := twin.ApplyBatch(twin.Entries, b); err != nil {
			t.Fatalf("a replay refuses it: %v", err)
		}
		if d := viewOf(twin).diff(viewOf(w.st)); d != "" {
			t.Fatalf("in a replay %s", d)
		}
		mustOK(t, w.st.SettleBatches(1))
		mustOK(t, twin.SettleBatches(1))
		for _, a := range w.by {
			m := w.st.Members[a.id]
			if k := rekeyed[a.id]; k != nil && m.Key == did(k) {
				a.key = k
			}
			a.n, a.last = m.N, m.Last
			if m.Left && (m.Machines != nil || m.Inbox != "") || len(m.Machines) > maxMachines ||
				(m.Inbox == "") != (len(m.Machines) == 0) || m.Inbox != "" && !slices.Contains(m.Machines, m.Inbox) {
				t.Fatalf("the machines of %s are %v and %q", m.ID, m.Machines, m.Inbox)
			}
			for _, k := range m.Machines {
				if was := owner[k]; was != "" && was != m.ID || w.st.Keys[k] != m.ID {
					t.Fatalf("%s is a machine of %s, and was of %q", k, m.ID, was)
				}
				owner[k] = m.ID
			}
			if len(m.Machines) > 1 {
				seen["several"]++
			}
		}
		for _, o := range res.Entries {
			if o.Refused == nil {
				seen[o.Effect.Kind]++
			} else {
				seen["refused"]++
			}
		}
	}
	t.Logf("%d members: %v", members, seen)
}
