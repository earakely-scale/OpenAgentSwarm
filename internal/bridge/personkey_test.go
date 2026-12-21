package bridge

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person/persontest"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestPersonKeyRefusals checks what the bridge refuses before it sends a principal.person_key: a line that isn't one,
// one for another swarm or principal, from an agent that left or is custodial, a root binding by another principal
// than the founder's, or missing a signature or carrying one that doesn't check.
func TestPersonKeyRefusals(t *testing.T) {
	st := state.New()
	st.SwarmID = "oas1personbridge"
	st.Founder = "alice"
	st.Members["alice"] = &state.Member{ID: "alice", Principal: "anon:aa", JoinedAt: 1}
	st.Members["alice-2"] = &state.Member{ID: "alice-2", Principal: "anon:aa", JoinedAt: 2, Custodial: true}
	st.Members["alice-3"] = &state.Member{ID: "alice-3", Principal: "anon:aa", JoinedAt: 3, Left: true}
	st.Members["bob"] = &state.Member{ID: "bob", Principal: "anon:bb", JoinedAt: 1}
	key := persontest.Ed25519(persontest.Seed("bridge alice"))
	admitter := persontest.Ed25519(persontest.Seed("bridge admitter"))
	line := func(swarm, principal string, admittedBy string, signers ...persontest.Signer) string {
		l := person.Line{Swarm: swarm, Principal: principal, Action: person.Action{Key: key.Key.String(),
			AdmittedBy: admittedBy}}
		if admittedBy != "" {
			l.Admitter = admitter.Key.String()
		}
		for _, s := range signers {
			l.Action.Sigs = append(l.Action.Sigs, s.BindingSig(l.Statement()))
		}
		return l.String()
	}
	good := line(st.SwarmID, "anon:aa", "", key)
	for _, c := range []struct {
		agent, line, want string
	}{
		{"alice", "a binding, I promise", "a binding line starts with " + person.LinePrefix},
		{"alice", line("oas1another", "anon:aa", "", key), "this binding is for swarm oas1another"},
		{"bob", good, "this binding is for principal anon:aa, and this agent's is anon:bb"},
		{"alice-2", good, "a custodial agent"},
		{"alice-3", good, "isn't a current member"},
		{"carol", good, "isn't a current member"},
		{"alice", line(st.SwarmID, "anon:aa", ""), "still needs a signature by " + key.Key.Fingerprint()},
		{"alice", line(st.SwarmID, "anon:aa", "anon:bb", key), "still needs a signature by " +
			admitter.Key.Fingerprint()},
		{"alice", line(st.SwarmID, "anon:aa", "", admitter), "which this binding doesn't ask for"},
		{"alice", good + "*", "unpadded base64url and nothing else"},
		{"bob", line(st.SwarmID, "anon:bb", "", key), "a root binding, which no one admits, is the founder's " +
			"principal's (anon:aa)"},
	} {
		b := &Bridge{st: st, cfg: Config{Agent: c.agent}}
		if code, msg := apiCall(t, b, "POST", "/person-key", map[string]any{"line": c.line}); code !=
			http.StatusBadRequest || !strings.Contains(msg, c.want) {
			t.Errorf("%s attaching %.40s…: %d %q, want %q", c.agent, c.line, code, msg, c.want)
		}
	}
	l, err := person.ParseLine(good)
	if err != nil {
		t.Fatal(err)
	}
	b := &Bridge{st: st, cfg: Config{Agent: "alice"}}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.personKeyRefusalLocked(l); err != nil {
		t.Fatalf("alice's own root binding: %v", err)
	}
	if got := personKeyAction(l.Action); got["oas"] != person.KindBinding || got["key"] != key.Key.String() ||
		len(got["sigs"].([]any)) != 1 || got["recovery"] != nil {
		t.Fatalf("the action sent: %v", got)
	}
}

// TestPersonKeyFollowsTheLog checks a line against the log's bindings as PersonBindings reads them: a line goes when
// the binding it replaces is its principal's in the log and it binds no key a binding of the principal replaced. A
// removed key bound again, in either slot, neither counts in the log nor goes; a new key in its place does. A line the
// log holds already, a root for a principal the log binds, and an admission whose admitting key isn't the admitting
// principal's in the log don't go.
func TestPersonKeyFollowsTheLog(t *testing.T) {
	st := state.New()
	st.SwarmID = "oas1personlog"
	st.Founder = "alice"
	st.Members["alice"] = &state.Member{ID: "alice", Principal: "anon:aa", JoinedAt: 1}
	st.Members["bob"] = &state.Member{ID: "bob", Principal: "anon:bb", JoinedAt: 2}
	k, r := persontest.Ed25519(persontest.Seed("log k")), persontest.Ed25519(persontest.Seed("log r"))
	other, bobKey := persontest.Ed25519(persontest.Seed("log other")), persontest.Ed25519(persontest.Seed("log bob"))
	K, R := k.Key.String(), r.Key.String()
	full, removed := person.Binding{Key: K, Recovery: R}, person.Binding{Recovery: R}
	line := func(principal string, prev person.Binding, a person.Action, admitter string,
		signers ...persontest.Signer) person.Line {
		l := person.Line{Swarm: st.SwarmID, Principal: principal, Previous: prev, Action: a, Admitter: admitter}
		for _, s := range signers {
			l.Action.Sigs = append(l.Action.Sigs, s.BindingSig(l.Statement()))
		}
		return l
	}
	root := line("anon:aa", person.Binding{}, person.Action{Key: K, Recovery: R}, "", k, r)
	remove := line("anon:aa", full, person.Action{Recovery: R, Strike: true}, "", r)
	rebind := line("anon:aa", removed, person.Action{Key: K, Recovery: R}, "", k, r)
	n := persontest.Ed25519(persontest.Seed("log new"))
	N := n.Key.String()
	fresh := line("anon:aa", removed, person.Action{Key: N, Recovery: R}, "", n, r)
	entry := func(i int64, l person.Line) host.Entry {
		data, _ := json.Marshal(personKeyAction(l.Action))
		meta, _ := json.Marshal(proto.Meta{Swarm: st.SwarmID, Author: "alice"})
		raw, err := json.Marshal(proto.Message{MessageID: "m", Role: "user", Parts: []proto.Part{{Data: data}},
			Metadata: map[string]json.RawMessage{proto.ExtURI: meta}})
		if err != nil {
			t.Fatal(err)
		}
		return host.Entry{Index: i, ID: "sha256:entry-" + string(rune('a'+i)), Message: raw}
	}
	b := &Bridge{st: st, cfg: Config{Agent: "alice"}}
	b.entries.unsaved = []host.Entry{entry(0, root), entry(1, remove), entry(2, rebind)}
	bound, err := b.PersonBindings()
	if err != nil {
		t.Fatal(err)
	}
	if got := bound["anon:aa"]; got.Key != "" || got.Recovery != R || got.Entry != "sha256:entry-b" {
		t.Fatalf("the log's binding of anon:aa, the removed key bound again: %+v", got)
	}
	retired := "a replaced key is never bound again"
	if err := b.personKeyStale(rebind); err == nil || !strings.Contains(err.Error(), retired) {
		t.Errorf("binding the key again after the removal: %v", err)
	}
	if err := b.personKeyStale(fresh); err != nil {
		t.Errorf("binding a new key after the removal: %v", err)
	}
	b.entries.unsaved = append(b.entries.unsaved, entry(3, fresh))
	if bound, _ := b.PersonBindings(); bound["anon:aa"].Key != N || bound["anon:aa"].Entry != "sha256:entry-d" {
		t.Fatalf("the log's binding of anon:aa, a new key bound: %+v", bound["anon:aa"])
	}
	now := person.Binding{Key: N, Recovery: R}
	for _, c := range []struct {
		name string
		l    person.Line
		want string
	}{
		{"the removal again, which the log holds", remove, "it is logged already, or another binding came first"},
		{"the removed key in place of the new", line("anon:aa", now, person.Action{Key: K, Recovery: R}, "", k, r),
			retired},
		{"the removed key as the recovery key", line("anon:aa", now, person.Action{Key: N, Recovery: K}, "", k, r),
			retired},
		{"a root for a principal the log binds", line("anon:aa", person.Binding{}, person.Action{Key: other.Key.String()},
			"", other), "replaces no binding as anon:aa's binding, and the log's is key " + n.Key.Fingerprint()},
		{"an admission by a key the log doesn't bind", line("anon:bb", person.Binding{},
			person.Action{Key: bobKey.Key.String(), AdmittedBy: "anon:aa"}, K, bobKey, k),
			"the admitting key on this binding isn't anon:aa's person key in the log"},
		{"an admission by a principal the log doesn't bind", line("anon:bb", person.Binding{},
			person.Action{Key: bobKey.Key.String(), AdmittedBy: "anon:cc"}, other.Key.String(), bobKey, other),
			"the admitting key on this binding isn't anon:cc's person key in the log"},
	} {
		if err := b.personKeyStale(c.l); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
	if err := b.personKeyStale(line("anon:bb", person.Binding{}, person.Action{Key: bobKey.Key.String(),
		AdmittedBy: "anon:aa"}, N, bobKey, n)); err != nil {
		t.Errorf("an admission by the key the log binds: %v", err)
	}
	b.entries.unsaved = append(b.entries.unsaved, entry(4, line("anon:aa", now, person.Action{Key: K, Recovery: R}, "",
		k, r)))
	if bound, _ := b.PersonBindings(); bound["anon:aa"].Entry != "sha256:entry-d" {
		t.Errorf("an entry binding the removed key in place of the new counted: %+v", bound["anon:aa"])
	}
}

// TestRelogged checks how far rules 7's state holds a principal's bindings logged before it, as the bridge reads it to
// log them again: from none, through a key removed and a new one, to a binding emptied and a fresh admission, and a
// binding of the principal's that none of them leaves, which ends the logging again.
func TestRelogged(t *testing.T) {
	k := func(seed string) string { return persontest.Ed25519(persontest.Seed(seed)).Key.String() }
	key, rec, key2, key3 := k("relog key"), k("relog recovery"), k("relog key 2"), k("relog key 3")
	steps := []loggedAction{
		{person.Action{Key: key, Recovery: rec}, "entry-1"},
		{person.Action{Recovery: rec}, "entry-2"},
		{person.Action{Key: key2, Recovery: rec}, "entry-3"},
		{person.Action{}, "entry-4"},
		{person.Action{Key: key3, AdmittedBy: "anon:bb"}, "entry-5"},
	}
	fp := func(text string) string {
		pk, err := person.ParseKey(text)
		if err != nil {
			t.Fatal(err)
		}
		return pk.Fingerprint()
	}
	for _, c := range []struct {
		name  string
		owner string
		bound []string
		now   *state.Person
		n     int
		moved bool
	}{
		{"none logged again", "anon:aa", nil, nil, 0, false},
		{"the root", "anon:aa", []string{key, rec}, &state.Person{Key: key, Recovery: rec}, 1, false},
		{"its key removed", "anon:aa", []string{key, rec}, &state.Person{Recovery: rec}, 2, false},
		{"a new key", "anon:aa", []string{key, rec, key2}, &state.Person{Key: key2, Recovery: rec}, 3, false},
		{"emptied", "anon:aa", []string{key, rec, key2}, nil, 4, false},
		{"admitted again", "anon:aa", []string{key, rec, key2, key3}, &state.Person{Key: key3}, 5, false},
		{"another key since", "anon:aa", []string{key, rec, k("relog other")}, &state.Person{Key: k("relog other")},
			0, true},
		{"another principal holds the root's keys", "anon:cc", []string{key, rec}, nil, 0, false},
	} {
		st := state.New()
		st.PersonKeys = map[string]*state.PersonKey{}
		for _, text := range c.bound {
			st.PersonKeys[fp(text)] = &state.PersonKey{Principal: c.owner}
		}
		if c.now != nil {
			st.People = map[string]*state.Person{"anon:aa": c.now}
		}
		if n, moved := relogged(st, "anon:aa", steps); n != c.n || moved != c.moved {
			t.Errorf("%s: %d held, moved %v; want %d, %v", c.name, n, moved, c.n, c.moved)
		}
	}
}

// TestBindingCarrier checks which of a principal's agents logs its bindings again: the first current one, by when it
// joined, that isn't custodial.
func TestBindingCarrier(t *testing.T) {
	st := state.New()
	st.Members["a-left"] = &state.Member{ID: "a-left", Principal: "anon:aa", JoinedAt: 1, Left: true}
	st.Members["a-custodial"] = &state.Member{ID: "a-custodial", Principal: "anon:aa", JoinedAt: 2, Custodial: true}
	st.Members["a-first"] = &state.Member{ID: "a-first", Principal: "anon:aa", JoinedAt: 3}
	st.Members["a-second"] = &state.Member{ID: "a-second", Principal: "anon:aa", JoinedAt: 4}
	st.Members["b"] = &state.Member{ID: "b", Principal: "anon:bb", JoinedAt: 5}
	for agent, want := range map[string]bool{"a-left": false, "a-custodial": false, "a-first": true,
		"a-second": false, "b": true, "nobody": false} {
		b := &Bridge{st: st, cfg: Config{Agent: agent}}
		if got := b.bindingCarrierLocked(); got != want {
			t.Errorf("%s carries its principal's bindings: %v, want %v", agent, got, want)
		}
	}
}
