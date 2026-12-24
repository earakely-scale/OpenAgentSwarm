package state

import (
	"fmt"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/person"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person/persontest"
)

// Rules 7's people (people7.go): the vectors here drive principal.person_key and person.unbind to each boundary of
// the binding table, admission, the root, rotation, strike, removal and unbind, and the refusals. vectors45_test.go
// writes their logs to conformance/state7/people/.

// pw is a rules-7 swarm a people vector drives, with the person key bind last bound to each principal, which its
// signed proposals and votes sign with.
type pw struct {
	*vw
	keys map[string]persontest.Signer
}

// peopleWorld is c.world on rules 7.
func (c *vctx) peopleWorld(voting string, n int, mutate ...func(*Genesis)) *pw {
	c.t.Helper()
	return &pw{c.world(voting, n, append([]func(*Genesis){func(g *Genesis) { g.Rules = 7 }}, mutate...)...),
		map[string]persontest.Signer{}}
}

func (w *pw) principal(a *actor) string { return w.st.Members[a.id].Principal }

// bind sends a's binding of its principal from the binding the state holds by act, signed by signers; admitter is the
// admitting principal's key. valid is whether its signatures check, as person.Check reads them.
func (w *pw) bind(a *actor, act person.Action, admitter string, valid bool, signers ...persontest.Signer) error {
	p := w.principal(a)
	if err := w.apply(a, personBinding(w.st.SwarmID, p, w.st.binding(p), act, admitter, valid, signers...),
		""); err != nil {
		return err
	}
	delete(w.keys, p)
	for _, s := range signers {
		if s.Key.String() == act.Key {
			w.keys[p] = s
		}
	}
	return nil
}

// root binds the founder's principal's first key k, and recovery key rec when given, with no admission.
func (w *pw) root(k persontest.Signer, rec ...persontest.Signer) {
	w.t.Helper()
	act, signers := person.Action{Key: k.Key.String()}, []persontest.Signer{k}
	if len(rec) > 0 {
		act.Recovery, signers = rec[0].Key.String(), append(signers, rec[0])
	}
	mustOK(w.t, w.bind(w.founder, act, "", true, signers...))
}

// admit binds a's principal's first key k, and recovery key rec when given, admitted by by's principal, whose bound
// key bk signs.
func (w *pw) admit(a *actor, k persontest.Signer, by *actor, bk persontest.Signer, rec ...persontest.Signer) error {
	act, signers := person.Action{Key: k.Key.String(), AdmittedBy: w.principal(by)}, []persontest.Signer{k}
	if len(rec) > 0 {
		act.Recovery, signers = rec[0].Key.String(), append(signers, rec[0])
	}
	return w.bind(a, act, bk.Key.String(), true, append(signers, bk)...)
}

// wantBinding fails unless a's principal is bound to key and rec ("" for none) and admitted by admittedBy.
func (w *pw) wantBinding(a *actor, key, rec persontest.Signer, admittedBy string) {
	w.t.Helper()
	b := w.st.People[w.principal(a)]
	str := func(s persontest.Signer) string {
		if s.Priv == nil {
			return ""
		}
		return s.Key.String()
	}
	if b == nil || b.Key != str(key) || b.Recovery != str(rec) || b.AdmittedBy != admittedBy {
		w.t.Fatalf("%s's binding %+v, want key %q, recovery %q, admitted by %q", a.id, b, str(key), str(rec),
			admittedBy)
	}
}

// wantRetired fails unless k is in person_keys, bound to a's principal, and retired as retired says.
func (w *pw) wantRetired(a *actor, k persontest.Signer, retired bool) {
	w.t.Helper()
	pk := w.st.PersonKeys[k.Key.Fingerprint()]
	if pk == nil || pk.Principal != w.principal(a) || (pk.Retired != nil) != retired {
		w.t.Fatalf("person key %s: %+v, want %s's, retired %v", k.Key.Fingerprint(), pk, a.id, retired)
	}
}

var none persontest.Signer

func peopleVectors() []vector {
	k := func(name string) persontest.Signer { return personKey("p7 " + name) }
	str := func(s persontest.Signer) string { return s.Key.String() }
	return []vector{
		{"people/the root: the founder's principal binds the first key, with no admission", func(c *vctx) {
			w := c.peopleWorld("all", 2)
			w.root(k("root"), k("root rec"))
			w.wantBinding(w.founder, k("root"), k("root rec"), "")
			w.wantRetired(w.founder, k("root"), false)
			w.wantRetired(w.founder, k("root rec"), false)
			if b := w.st.People[w.principal(w.founder)]; b.Round != w.st.Round || len(w.st.PersonKeys) != 2 {
				c.t.Fatalf("root %+v, %d keys", b, len(w.st.PersonKeys))
			}
		}},
		{"people/the root is the founder's alone, and only while the swarm has bound no key", func(c *vctx) {
			w := c.peopleWorld("all", 2)
			m0, m1 := w.by["m00"], w.by["m01"]
			mustFailWith(c.t, w.bind(m0, person.Action{Key: str(k("m00"))}, "", true, k("m00")), "names admitted_by")
			w.root(k("root"))
			mustOK(c.t, w.admit(m0, k("m00"), w.founder, k("root")))
			// the founder's principal gives up its binding; it now needs an admission like anyone
			mustOK(c.t, w.bind(w.founder, person.Action{}, "", true, k("root")))
			if w.st.People[w.principal(w.founder)] != nil {
				c.t.Fatal("an emptied binding stays")
			}
			w.wantRetired(w.founder, k("root"), true)
			mustFailWith(c.t, w.bind(w.founder, person.Action{Key: str(k("root 2"))}, "", true, k("root 2")),
				"names admitted_by")
			mustFailWith(c.t, w.bind(m1, person.Action{Key: str(k("m01"))}, "", true, k("m01")), "names admitted_by")
			mustOK(c.t, w.admit(w.founder, k("root 2"), m0, k("m00")))
			w.wantBinding(w.founder, k("root 2"), none, w.principal(m0))
		}},
		{"people/an admission is signed by the admitter's bound key", func(c *vctx) {
			w := c.peopleWorld("all", 3)
			m0, m1, m2 := w.by["m00"], w.by["m01"], w.by["m02"]
			w.root(k("root"))
			pf := w.principal(w.founder)
			// the admitter's signature missing, or by a key that isn't the admitter's
			mustFailWith(c.t, w.bind(m0, person.Action{Key: str(k("m00")), AdmittedBy: pf}, str(k("root")), false,
				k("m00")), "needs a signature by")
			mustFailWith(c.t, w.bind(m0, person.Action{Key: str(k("m00")), AdmittedBy: pf}, str(k("root")), false,
				k("m00"), k("mallory")), "doesn't ask for")
			// the new key's own signature missing
			mustFailWith(c.t, w.bind(m0, person.Action{Key: str(k("m00")), AdmittedBy: pf}, str(k("root")), false,
				k("root")), "needs a signature by")
			mustOK(c.t, w.admit(m0, k("m00"), w.founder, k("root"), k("m00 rec")))
			w.wantBinding(m0, k("m00"), k("m00 rec"), pf)
			// an admitter with no key, the principal itself, a principal that isn't one
			mustFailWith(c.t, w.bind(m1, person.Action{Key: str(k("m01")), AdmittedBy: w.principal(m2)}, "", false,
				k("m01"), k("m02")), "has no person key bound")
			mustFailWith(c.t, w.bind(m1, person.Action{Key: str(k("m01")), AdmittedBy: w.principal(m1)}, "", false,
				k("m01")), "doesn't admit itself")
			mustFailWith(c.t, w.bind(m1, person.Action{Key: str(k("m01")), AdmittedBy: "anon:0000000000000000"}, "",
				false, k("m01")), "has no person key bound")
			// a recovery key doesn't admit: only the admitter's key does
			mustFailWith(c.t, w.bind(m1, person.Action{Key: str(k("m01")), AdmittedBy: w.principal(m0)},
				str(k("m00")), false, k("m01"), k("m00 rec")), "doesn't ask for")
			mustOK(c.t, w.admit(m1, k("m01"), m0, k("m00")))
			w.wantBinding(m1, k("m01"), none, w.principal(m0))
		}},
		{"people/an admitter is a principal that would sit in a constitutional proposal", func(c *vctx) {
			w := c.peopleWorld("", 2) // votes are earned: m00 and m01 don't vote
			m0, m1 := w.by["m00"], w.by["m01"]
			w.root(k("root"))
			mustOK(c.t, w.admit(m0, k("m00"), w.founder, k("root"))) // the admitted needn't vote
			mustFailWith(c.t, w.admit(m1, k("m01"), m0, k("m00")), "would hold no seat")
			mustOK(c.t, w.admit(m1, k("m01"), w.founder, k("root")))
		}},
		{"people/an admitter whose voting agent is custodial admits no one", func(c *vctx) {
			w := c.peopleWorld("all", 2)
			m0, m1 := w.by["m00"], w.by["m01"]
			w.root(k("root"))
			mustOK(c.t, w.admit(m0, k("m00"), w.founder, k("root")))
			guard := w.joinCustodialUnder("guard", m0)
			mustOK(c.t, w.apply(m0, map[string]any{"oas": "principal.delegate", "agent": guard.id}, ""))
			mustFailWith(c.t, w.admit(m1, k("m01"), m0, k("m00")), "would hold no seat")
			// and a custodial agent sends no binding of its own principal's
			mustFailWith(c.t, w.bind(guard, person.Action{Key: str(k("m00 2"))}, "", true, k("m00 2"), k("m00")),
				"custodial")
		}},
		{"people/a key bound anew is one the swarm never bound", func(c *vctx) {
			w := c.peopleWorld("all", 3)
			m0, m1 := w.by["m00"], w.by["m01"]
			w.root(k("root"))
			mustOK(c.t, w.admit(m0, k("m00"), w.founder, k("root")))
			// another principal's bound key, as a key or a recovery key
			mustFailWith(c.t, w.admit(m1, k("m00"), w.founder, k("root")), "bound in this swarm before")
			mustFailWith(c.t, w.admit(m1, k("m01"), w.founder, k("root"), k("m00")), "bound in this swarm before")
			// m00 rotates; its old key is retired and stays unbindable, by anyone
			mustOK(c.t, w.bind(m0, person.Action{Key: str(k("m00 2"))}, "", true, k("m00 2"), k("m00")))
			w.wantRetired(m0, k("m00"), true)
			w.wantRetired(m0, k("m00 2"), false)
			mustFailWith(c.t, w.admit(m1, k("m00"), w.founder, k("root")), "bound in this swarm before")
			mustFailWith(c.t, w.bind(m0, person.Action{Key: str(k("m00"))}, "", true, k("m00"), k("m00 2")),
				"bound in this swarm before")
		}},
		{"people/an old binding logged again is refused", func(c *vctx) {
			w := c.peopleWorld("all", 2)
			m0 := w.by["m00"]
			w.root(k("root"))
			pf, pm := w.principal(w.founder), w.principal(m0)
			first := personBinding(w.st.SwarmID, pm, person.Binding{}, person.Action{Key: str(k("m00")),
				AdmittedBy: pf}, str(k("root")), true, k("m00"), k("root"))
			mustOK(c.t, w.apply(m0, first, ""))
			mustFailWith(c.t, w.apply(m0, first, ""), "admitted_by names an admission where none is due")
			mustOK(c.t, w.bind(m0, person.Action{Key: str(k("m00 2"))}, "", true, k("m00 2"), k("m00")))
			back := personBinding(w.st.SwarmID, pm, person.Binding{Key: str(k("m00"))},
				person.Action{Key: str(k("m00 2"))}, "", true, k("m00 2"), k("m00"))
			mustFailWith(c.t, w.apply(m0, back, ""), "changes nothing")
		}},
		{"people/a member's key is never bound, and a member never takes a person key", func(c *vctx) {
			w := c.peopleWorld("all", 3)
			m0, m1, m2 := w.by["m00"], w.by["m01"], w.by["m02"]
			w.root(k("root"))
			asPerson := persontest.Ed25519(m1.key.Seed())
			mustFailWith(c.t, w.admit(m0, asPerson, w.founder, k("root")), "a member's key")
			mustOK(c.t, w.admit(m0, k("m00"), w.founder, k("root"), k("m00 rec")))
			// a join, or a rotation, to a person key bound now, its key or its recovery key
			for _, pk := range []persontest.Signer{k("m00"), k("m00 rec"), k("root")} {
				a := &actor{id: "joiner", key: pk.Priv}
				mustFailWith(c.t, w.apply(a, map[string]any{"oas": "member.join", "harness": "test"}, ""),
					"a person key bound to")
				mustFailWith(c.t, w.apply(m2, w.rotation(m2, "", pk.Priv), ""), "a person key bound to")
			}
			// once m00's key is replaced it is no person's key now, and a member may take it
			mustOK(c.t, w.bind(m0, person.Action{Key: str(k("m00 2")), Recovery: str(k("m00 rec"))}, "", true,
				k("m00 2"), k("m00 rec")))
			old := m2.key
			mustOK(c.t, w.apply(m2, w.rotation(m2, "", k("m00").Priv), ""))
			m2.key = k("m00").Priv
			// and m02's key before is no member's key now, so it may be bound
			mustOK(c.t, w.admit(m1, persontest.Ed25519(old.Seed()), w.founder, k("root")))
		}},
		{"people/a binding without a recovery key changes by its key", func(c *vctx) {
			w := c.peopleWorld("all", 2)
			w.root(k("root"))
			f := w.founder
			mustFailWith(c.t, w.bind(f, person.Action{Key: str(k("root 2"))}, "", false, k("root 2")),
				"needs a signature by")
			mustFailWith(c.t, w.bind(f, person.Action{Key: str(k("root 2"))}, "", false, k("root 2"), k("root rec")),
				"doesn't ask for")
			mustOK(c.t, w.bind(f, person.Action{Key: str(k("root 2"))}, "", true, k("root 2"), k("root")))
			// adding a recovery key: signed by it and by the key
			mustOK(c.t, w.bind(f, person.Action{Key: str(k("root 2")), Recovery: str(k("root rec"))}, "", true,
				k("root rec"), k("root 2")))
			w.wantBinding(f, k("root 2"), k("root rec"), "")
			w.wantRetired(f, k("root"), true)
		}},
		{"people/a binding with a recovery key changes by the recovery key", func(c *vctx) {
			w := c.peopleWorld("all", 2)
			w.root(k("root"), k("root rec"))
			f := w.founder
			// the key alone can't replace itself, or the recovery key
			mustFailWith(c.t, w.bind(f, person.Action{Key: str(k("root 2")), Recovery: str(k("root rec"))}, "", false,
				k("root 2"), k("root")), "doesn't ask for")
			mustFailWith(c.t, w.bind(f, person.Action{Key: str(k("root")), Recovery: str(k("root rec 2"))}, "", false,
				k("root rec 2"), k("root")), "doesn't ask for")
			// the key lost: a new one with the recovery key
			mustOK(c.t, w.bind(f, person.Action{Key: str(k("root 2")), Recovery: str(k("root rec"))}, "", true,
				k("root 2"), k("root rec")))
			// a new recovery key, by the old one
			mustOK(c.t, w.bind(f, person.Action{Key: str(k("root 2")), Recovery: str(k("root rec 2"))}, "", true,
				k("root rec 2"), k("root rec")))
			// the key and the recovery key swapped: each takes a slot it didn't hold and signs for it, and the recovery
			// key signs for the binding as it stands too, so the swap can't be signed: no key signs twice
			mustFailWith(c.t, w.bind(f, person.Action{Key: str(k("root rec 2")), Recovery: str(k("root 2"))}, "", false,
				k("root rec 2"), k("root 2")), "needs a signature by")
			// a new key, the old one kept as the recovery key: it signs for its new slot, and stays bound
			mustOK(c.t, w.bind(f, person.Action{Key: str(k("root 3")), Recovery: str(k("root 2"))}, "", true,
				k("root 3"), k("root 2"), k("root rec 2")))
			w.wantBinding(f, k("root 3"), k("root 2"), "")
			w.wantRetired(f, k("root rec"), true)
			w.wantRetired(f, k("root rec 2"), true)
			w.wantRetired(f, k("root 2"), false)
		}},
		{"people/a key that may be stolen is removed by itself or by the recovery key", func(c *vctx) {
			for _, by := range []string{"root", "root rec"} {
				w := c.peopleWorld("all", 2)
				w.root(k("root"), k("root rec"))
				f := w.founder
				mustOK(c.t, w.bind(f, person.Action{Recovery: str(k("root rec"))}, "", true, k(by)))
				w.wantBinding(f, none, k("root rec"), "")
				w.wantRetired(f, k("root"), true)
				// the binding now has no key: the recovery key binds a new one
				mustFailWith(c.t, w.bind(f, person.Action{Key: str(k("root 2")), Recovery: str(k("root rec"))}, "", false,
					k("root 2"), k("root")), "doesn't ask for")
				mustOK(c.t, w.bind(f, person.Action{Key: str(k("root 2")), Recovery: str(k("root rec"))}, "", true,
					k("root 2"), k("root rec")))
			}
		}},
		{"people/the binding table's refusals whatever the state", func(c *vctx) {
			w := c.peopleWorld("all", 2)
			m0 := w.by["m00"]
			pf := w.principal(w.founder)
			// a first binding without a key, or with a key that is its own recovery key
			mustFailWith(c.t, w.bind(w.founder, person.Action{Recovery: str(k("root rec"))}, "", false, k("root rec")),
				"binds a key")
			mustFailWith(c.t, w.bind(w.founder, person.Action{Key: str(k("root")), Recovery: str(k("root"))}, "", false,
				k("root")), "two keys")
			w.root(k("root"))
			mustFailWith(c.t, w.bind(w.founder, person.Action{Key: str(k("root"))}, "", false, k("root")),
				"changes nothing")
			// two signatures by one key; none at all; four
			mustFailWith(c.t, w.bind(m0, person.Action{Key: str(k("m00")), AdmittedBy: pf}, str(k("root")), false,
				k("m00"), k("m00"), k("root")), "two signatures by")
			mustFailWith(c.t, w.bind(m0, person.Action{Key: str(k("m00")), AdmittedBy: pf}, str(k("root")), false),
				"1 to 3")
			mustFailWith(c.t, w.bind(m0, person.Action{Key: str(k("m00")), Recovery: str(k("m00 rec")), AdmittedBy: pf},
				str(k("root")), false, k("m00"), k("m00 rec"), k("root"), k("mallory")), "1 to 3")
			// a key with a comment, a key of another type, a signature over another swarm
			mustFailWith(c.t, w.apply(m0, map[string]any{"oas": person.KindBinding, "key": str(k("m00")) + " me@laptop",
				"admitted_by": pf, "sigs": []any{map[string]any{"key": "x", "sig": "y"}}}, ""), "")
			other := personBinding("oas1"+fmt.Sprintf("%052d", 0)[:52], w.principal(m0), person.Binding{},
				person.Action{Key: str(k("m00")), AdmittedBy: pf}, str(k("root")), true, k("m00"), k("root"))
			mustFailWith(c.t, w.apply(m0, other, ""), "the signature by")
			// admitted_by on a later binding
			mustOK(c.t, w.admit(m0, k("m00"), w.founder, k("root")))
			mustFailWith(c.t, w.bind(m0, person.Action{Key: str(k("m00 2")), AdmittedBy: pf}, str(k("root")), false,
				k("m00 2"), k("m00")), "none is due")
			// a key that names a field only up to case
			mustFailWith(c.t, w.apply(m0, map[string]any{"oas": person.KindBinding, "key": str(k("m00 3")),
				"sigs": []any{}, "Key": "x"}, ""), "")
		}},
		{"people/strike replaces a key, and drops what it signed", func(c *vctx) {
			w := c.peopleWorld("all", 2)
			w.root(k("root"), k("root rec"))
			f := w.founder
			// a strike that replaces no key: the key kept, or no key before
			mustFailWith(c.t, w.bind(f, person.Action{Key: str(k("root")), Recovery: str(k("root rec 2")), Strike: true},
				"", true, k("root rec 2"), k("root rec")), "replaces no key")
			mustFailWith(c.t, w.bind(w.by["m00"], person.Action{Key: str(k("m00")), AdmittedBy: w.principal(f),
				Strike: true}, str(k("root")), true, k("m00"), k("root")), "replaces no key")
			mustOK(c.t, w.bind(f, person.Action{Key: str(k("root 2")), Recovery: str(k("root rec")), Strike: true}, "",
				true, k("root 2"), k("root rec")))
			// removing the key with a strike, by the key itself
			mustOK(c.t, w.bind(f, person.Action{Recovery: str(k("root rec")), Strike: true}, "", true, k("root 2")))
			w.wantBinding(f, none, k("root rec"), "")
			mustFailWith(c.t, w.bind(f, person.Action{Key: str(k("root 3")), Recovery: str(k("root rec")),
				Strike: true}, "", true, k("root 3"), k("root rec")), "replaces no key")
		}},
		{"people/an emptied binding takes a new admission, and admitted_by follows the new one", func(c *vctx) {
			w := c.peopleWorld("all", 3)
			m0, m1 := w.by["m00"], w.by["m01"]
			w.root(k("root"))
			mustOK(c.t, w.admit(m0, k("m00"), w.founder, k("root")))
			mustOK(c.t, w.admit(m1, k("m01"), w.founder, k("root")))
			mustOK(c.t, w.bind(m0, person.Action{Key: str(k("m00 2"))}, "", true, k("m00 2"), k("m00")))
			w.wantBinding(m0, k("m00 2"), none, w.principal(w.founder))
			mustOK(c.t, w.bind(m0, person.Action{}, "", true, k("m00 2")))
			mustFailWith(c.t, w.bind(m0, person.Action{Key: str(k("m00 3"))}, "", true, k("m00 3")), "names admitted_by")
			mustOK(c.t, w.admit(m0, k("m00 3"), m1, k("m01")))
			w.wantBinding(m0, k("m00 3"), none, w.principal(m1))
		}},
		{"people/a second agent of the principal binds for it, and its binding is the principal's", func(c *vctx) {
			w := c.peopleWorld("all", 2)
			m0 := w.by["m00"]
			w.root(k("root"))
			twin := w.joinUnder("m00-b", m0)
			mustOK(c.t, w.admit(twin, k("m00"), w.founder, k("root")))
			w.wantBinding(m0, k("m00"), none, w.principal(w.founder))
			mustOK(c.t, w.bind(m0, person.Action{Key: str(k("m00 2"))}, "", true, k("m00 2"), k("m00")))
		}},
		{"people/a removal ends the principal's binding, and its keys stay bound once", func(c *vctx) {
			w := c.peopleWorld("all", 3)
			m0, m1 := w.by["m00"], w.by["m01"]
			w.root(k("root"))
			mustOK(c.t, w.admit(m0, k("m00"), w.founder, k("root"), k("m00 rec")))
			w.pass(w.founder, "member.remove", "m00")
			if w.st.People[w.principal(m0)] != nil {
				c.t.Fatal("a removed principal keeps its binding")
			}
			w.wantRetired(m0, k("m00"), true)
			w.wantRetired(m0, k("m00 rec"), true)
			mustFailWith(c.t, w.admit(m1, k("m00"), w.founder, k("root")), "bound in this swarm before")
			// and a key a removed principal held is no person's key now, so a member may take it
			a := &actor{id: "joiner", key: k("m00").Priv}
			mustOK(c.t, w.apply(a, map[string]any{"oas": "member.join", "harness": "test"}, ""))
		}},
		{"people/person.unbind: the people take a binding away", func(c *vctx) {
			w := c.peopleWorld("all", 3)
			m0, m1, m2 := w.by["m00"], w.by["m01"], w.by["m02"]
			w.root(k("root"))
			mustOK(c.t, w.admit(m0, k("m00"), w.founder, k("root")))
			mustOK(c.t, w.admit(m1, k("m01"), w.founder, k("root"), k("m01 rec")))
			pid := w.openSigned(w.founder, "person.unbind", w.principal(m1))
			p := w.p(pid)
			// seats: the principals with a person key, less the subject's; m02 has none
			if fmt.Sprint(p.Electorate) != fmt.Sprint([]string{"founder", "m00"}) || p.Rule != rulePeople ||
				p.MinRound != w.st.Round+DayRounds || p.MaxRound != w.st.Round+WeekRounds ||
				fmt.Sprint(p.PersonSeats) != fmt.Sprint(p.Electorate) || !p.ProposerSigned {
				c.t.Fatalf("person.unbind %+v", p)
			}
			mustFailWith(c.t, w.vote(m1, pid, "no"), "not in this proposal's electorate")
			mustFailWith(c.t, w.vote(m2, pid, "no"), "not in this proposal's electorate")
			w.castSigned(pid, "yes", w.founder, m0)
			w.tickTo(p.MinRound)
			w.want(pid, "applied")
			if w.st.People[w.principal(m1)] != nil {
				c.t.Fatal("an unbound principal keeps its binding")
			}
			w.wantRetired(m1, k("m01"), true)
			w.wantRetired(m1, k("m01 rec"), true)
			// the person comes back with new keys and a new admission
			mustFailWith(c.t, w.bind(m1, person.Action{Key: str(k("m01 2"))}, "", true, k("m01 2")), "names admitted_by")
			mustOK(c.t, w.admit(m1, k("m01 2"), m0, k("m00")))
		}},
		{"people/person.unbind: who opens it, of whom, and how", func(c *vctx) {
			w := c.peopleWorld("all", 3)
			m0, m1, m2 := w.by["m00"], w.by["m01"], w.by["m02"]
			mustFailWith(c.t, w.proposeErr(w.founder, "person.unbind", w.principal(m1)), "has no person key bound")
			w.root(k("root"))
			mustOK(c.t, w.admit(m0, k("m00"), w.founder, k("root")))
			// a proposer whose principal has no person key; a subject with none, or no principal at all
			mustFailWith(c.t, w.proposeErr(m2, "person.unbind", w.principal(m0)), "whose principal has a person key")
			mustFailWith(c.t, w.proposeErr(w.founder, "person.unbind", w.principal(m2)), "has no person key bound")
			mustFailWith(c.t, w.proposeErr(w.founder, "person.unbind", "m00"), "has no person key bound")
			// a binding with no key, only a recovery key, isn't unbound: its recovery key binds a key when it can
			mustOK(c.t, w.admit(m1, k("m01"), w.founder, k("root"), k("m01 rec")))
			mustOK(c.t, w.bind(m1, person.Action{Recovery: str(k("m01 rec"))}, "", true, k("m01")))
			mustFailWith(c.t, w.proposeErr(w.founder, "person.unbind", w.principal(m1)), "has no person key bound")
			// the window is the constitution's: no policy sets it
			mustFailWith(c.t, w.proposeErr(w.founder, "policy.set",
				`{"windows":{"person.unbind":{"min":1,"max":2}}}`), `no window "person.unbind"`)
			pid := w.openSigned(w.founder, "person.unbind", w.principal(m0))
			mustFailWith(c.t, w.proposeSigned(w.founder, "person.unbind", w.principal(m0)), "identical proposal")
			w.tickTo(w.p(pid).MaxRound)
			w.want(pid, "rejected")
		}},
		{"people/person.unbind takes no re-confirm, and conflicts once its subject's key changed", func(c *vctx) {
			w := c.peopleWorld("all", 3)
			m0, m1 := w.by["m00"], w.by["m01"]
			w.root(k("root"))
			mustOK(c.t, w.admit(m0, k("m00"), w.founder, k("root")))
			mustOK(c.t, w.admit(m1, k("m01"), w.founder, k("root"), k("m01 rec")))
			pid := w.openSigned(w.founder, "person.unbind", w.principal(m1))
			w.castSigned(pid, "yes", w.founder, m0)
			// a new recovery key leaves the key the people vote on as it was
			mustOK(c.t, w.bind(m1, person.Action{Key: str(k("m01")), Recovery: str(k("m01 rec 2"))}, "", true,
				k("m01 rec 2"), k("m01 rec")))
			w.tickTo(w.p(pid).MinRound)
			w.want(pid, "applied")
			mustOK(c.t, w.admit(m1, k("m01 2"), m0, k("m00"), k("m01 rec 3")))
			pid = w.openSigned(w.founder, "person.unbind", w.principal(m1))
			w.castSigned(pid, "yes", w.founder, m0)
			mustOK(c.t, w.bind(m1, person.Action{Key: str(k("m01 3")), Recovery: str(k("m01 rec 3"))}, "", true,
				k("m01 3"), k("m01 rec 3")))
			w.tickTo(w.p(pid).MinRound)
			w.want(pid, "conflicted")
			w.wantBinding(m1, k("m01 3"), k("m01 rec 3"), w.principal(m0))
			mustFailWith(c.t, w.proposeErr(w.founder, "person.unbind", w.principal(m1),
				map[string]any{"reconfirms": pid}), "no re-confirm")
		}},
		{"people/an unbind applied takes its subject's seat out of the open constitutional proposals", func(c *vctx) {
			w := c.peopleWorld("all", 4)
			m0, m1, m2 := w.by["m00"], w.by["m01"], w.by["m02"]
			w.root(k("root"))
			for _, a := range []*actor{m0, m1, m2} {
				mustOK(c.t, w.admit(a, k(a.id), w.founder, k("root")))
			}
			first := w.openSigned(w.founder, "person.unbind", w.principal(m2))
			w.tickBy(1)
			second := w.openSigned(w.founder, "person.unbind", w.principal(m1))
			goal := w.open(w.founder, "goal.set", "A goal the unbound may still vote on")
			w.castSigned(second, "yes", m2)
			w.cast(goal, "yes", m2)
			w.castSigned(first, "yes", w.founder, m0, m1)
			w.tickTo(w.p(first).MinRound)
			w.want(first, "applied")
			if p := w.p(second); fmt.Sprint(p.Electorate) != fmt.Sprint([]string{"founder", "m00"}) ||
				p.Votes["m02"] != "" {
				c.t.Fatalf("the other unbind after the first: %+v", p)
			}
			if p := w.p(goal); p.Votes["m02"] != "yes" {
				c.t.Fatalf("a proposal of another type lost the unbound principal's vote: %+v", p)
			}
		}},
		{"people/rules 6 reads no binding, and rules 7 starts with none, until each is logged again", func(c *vctx) {
			w := &pw{c.world("all", 2, func(g *Genesis) { g.Rules = 6 }), nil}
			m0 := w.by["m00"]
			pf, pm := w.principal(w.founder), w.principal(m0)
			root := personBinding(w.st.SwarmID, pf, person.Binding{}, person.Action{Key: str(k("root"))}, "", true,
				k("root"))
			admit := personBinding(w.st.SwarmID, pm, person.Binding{}, person.Action{Key: str(k("m00")),
				AdmittedBy: pf}, str(k("root")), true, k("m00"), k("root"))
			mustOK(c.t, w.apply(m0, admit, ""))
			mustOK(c.t, w.apply(w.founder, root, ""))
			w.pass(w.founder, "rules.set", "7")
			mustOK(c.t, w.support(w.founder, 7))
			mustOK(c.t, w.support(m0, 7))
			if w.st.RulesIn() != 7 || len(w.st.People) != 0 {
				c.t.Fatalf("rules %d, people %v", w.st.RulesIn(), w.st.People)
			}
			// logged again in an order whose admitter isn't bound yet: refused, then taken after the root
			mustFailWith(c.t, w.apply(m0, admit, ""), "has no person key bound")
			mustOK(c.t, w.apply(w.founder, root, ""))
			mustOK(c.t, w.apply(m0, admit, ""))
			w.wantBinding(m0, k("m00"), none, pf)
		}},
	}
}

// joinCustodialUnder joins a custodial agent under of's principal.
func (w *pw) joinCustodialUnder(id string, of *actor) *actor {
	w.t.Helper()
	a := &actor{id: id, key: newKey()}
	mustOK(w.t, w.apply(a, map[string]any{"oas": "member.join", "harness": "test", "custodial": true,
		"principal": w.claim(of, a.key)}, ""))
	w.m = append(w.m, a)
	w.by[id] = a
	return a
}

// proposeErr is propose's error.
func (w *pw) proposeErr(a *actor, typ, value string, extra ...map[string]any) error {
	_, err := w.propose(a, typ, value, extra...)
	return err
}

// proposeSigned is proposeErr with a person_sig by the key bound to a's principal, over the statement of the change at
// the swarm's round.
func (w *pw) proposeSigned(a *actor, typ, value string) error {
	st := person.ProposalStatement(w.st.SwarmID, w.principal(a), typ, value, "because", nil, w.st.Round)
	return w.proposeErr(a, typ, value, map[string]any{"person_sig": personSig(w.keys[w.principal(a)], st)})
}

// openSigned is open with proposeSigned's person_sig.
func (w *pw) openSigned(a *actor, typ, value string) string {
	w.t.Helper()
	mustOK(w.t, w.proposeSigned(a, typ, value))
	return ShortID("p-", a.last)
}

// voteSig is k's person_sig on a's vote of choice on pid, its statement naming round, changed by each of edit.
func (w *pw) voteSig(a *actor, k persontest.Signer, pid, choice string, round uint64,
	edit ...func(*person.Statement)) map[string]any {
	p := w.p(pid)
	st := person.VoteStatement(w.st.SwarmID, w.principal(a), pid, p.Thread, p.Type, p.Value, choice, round)
	for _, e := range edit {
		e(&st)
	}
	return personSig(k, st)
}

// voteWith is a's vote of choice on pid carrying person_sig ps.
func (w *pw) voteWith(a *actor, pid, choice string, ps any) error {
	return w.apply(a, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": choice, "person_sig": ps}, "")
}

// voteSigned is a's vote of choice on pid signed by the key bound to its principal at the swarm's round.
func (w *pw) voteSigned(a *actor, pid, choice string) error {
	return w.voteWith(a, pid, choice, w.voteSig(a, w.keys[w.principal(a)], pid, choice, w.st.Round))
}

// castSigned has each actor vote choice on pid with voteSigned.
func (w *pw) castSigned(pid, choice string, as ...*actor) {
	w.t.Helper()
	for _, a := range as {
		mustOK(w.t, w.voteSigned(a, pid, choice))
	}
}

func TestPeople7Vectors(t *testing.T) {
	vs := peopleVectors()
	for _, p := range profiles() {
		t.Run(p.name, func(t *testing.T) {
			for _, v := range vs {
				t.Run(v.name, func(t *testing.T) { v.run(&vctx{t: t, p: p}) })
			}
		})
	}
}

// TestPeople7InPlaceMatchesCopies replays every people vector's log in place, through ApplyTx, Tentative and Undo,
// clones and Apply, and through a copy of the state per entry, and checks every verdict, effect and root, so a write
// people7.go makes to a map in place, which the undo log can't put back, shows.
func TestPeople7InPlaceMatchesCopies(t *testing.T) { inPlaceMatchesCopies(t, peopleVectors) }

// inPlaceMatchesCopies replays the log of every vector vectors gives under every profile in place and through copies.
// Under the race detector it replays one vector in four, under the default profile, as copying the state per entry is
// slow there: the vector tests still run every one under it, and the job without it replays them all.
func inPlaceMatchesCopies(t *testing.T, vectors func() []vector) {
	entries := 0
	defer func() { t.Logf("%d entries replayed", entries) }()
	for _, p := range profiles() {
		for i, v := range vectors() {
			if raceEnabled && (p.name != "default" || i%4 != 0) {
				continue
			}
			exporting = &exportRun{seed: p.name + "/" + v.name}
			v.run(&vctx{t: t, p: p})
			worlds := exporting.worlds
			exporting = nil
			for _, w := range worlds {
				var log []genEntry
				for _, r := range w.rec {
					log = append(log, genEntry{r.id, r.m})
				}
				entries += len(log)
				copies := replayCopies(log, true)
				for _, mode := range []replayMode{viaTx, viaUndo, viaClones} {
					got, problem := replayInPlace(log, mode, 1)
					if i, diff := compareSteps(copies, got); i >= 0 {
						t.Fatalf("%s/%s, mode %d, entry %d (%s), in place vs copies:\n%s", p.name, v.name, mode, i,
							kindOf(log[i]), diff)
					}
					if problem != "" {
						t.Fatalf("%s/%s, mode %d: %s", p.name, v.name, mode, problem)
					}
				}
			}
		}
	}
}
