package state

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"golang.org/x/mod/sumdb/note"

	"github.com/earakely-scale/OpenAgentSwarm/internal/person/persontest"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

func firstEntry(t *testing.T, key ed25519.PrivateKey, action map[string]any, change func(*proto.Message, *proto.Meta)) proto.Message {
	t.Helper()
	m, err := proto.NewMessage("", action, "")
	if err != nil {
		t.Fatal(err)
	}
	meta := proto.Meta{Author: "alice", N: 1}
	if change != nil {
		change(&m, &meta)
	}
	if err := proto.Sign(&m, meta, key); err != nil {
		t.Fatal(err)
	}
	return m
}

// founding is a first entry by alice, with what change makes of it before everyone signs.
type founding struct {
	*testing.T
	registry string // the registry's signing key
	g        Genesis8
}

func newFounding(t *testing.T) founding {
	skey, vkey, err := note.GenerateKey(nil, "registry.example")
	mustOK(t, err)
	text := TextRef{Hash: "sha256:" + strings.Repeat("ab", 32), Size: 40}
	return founding{t, skey, Genesis8{Name: "otters", About: text, Profile: text, Join: Join{Mode: "open"},
		Registry:    &Registry{Name: "registry.example", VKey: vkey},
		Directories: []Directory{{Name: "registry.example", VKey: vkey, Operator: "Example, Inc."}},
		Founder:     Founder8{Key: founderSigner().Key.String()}}}
}

func founderSigner() persontest.Signer { return persontest.Ed25519(persontest.Seed("alice/person")) }

func bySigner(p persontest.Signer) func([]byte) (string, error) {
	return func(b []byte) (string, error) {
		return base64.StdEncoding.EncodeToString(p.Sign(b, persontest.Opts{})), nil
	}
}

func (f founding) sign(change func(*Genesis8)) (proto.Message, error) {
	return f.signAs("alice", change)
}

func (f founding) signAs(id string, change func(*Genesis8)) (proto.Message, error) {
	g := f.g
	if change != nil {
		change(&g)
	}
	agent, _ := testKey("alice")
	machine, _ := testKey("alice/machine")
	seat, _ := testKey("alice/seat")
	return SignFirst(g, id, agent, machine, seat, bySigner(founderSigner()))
}

func (f founding) entry(change func(*Genesis8)) proto.Message {
	f.Helper()
	m, err := f.sign(change)
	mustOK(f.T, err)
	return m
}

// start is the state after the first entry, whose founder can go on.
func (f founding) start(change func(*Genesis8)) held {
	f.Helper()
	m := f.entry(change)
	id, _, err := proto.ID(m)
	mustOK(f.T, err)
	s := New()
	s.supports = 8
	_, err = s.Apply(0, id, m)
	mustOK(f.T, err)
	key, _ := testKey("alice")
	return held{&vw{world: &world{t: f.T, st: s}, t: f.T, founder: &actor{id: "alice", key: key, n: 1, last: id}}}
}

func TestCheckFirst(t *testing.T) {
	f := newFounding(t)
	m := f.entry(nil)
	got, err := CheckFirst(m)
	mustOK(t, err)
	id, _, _ := proto.ID(m)
	if got.Swarm != proto.SwarmIDFromGenesis(id) || got.Handle != "otters" || got.Registry == nil || *got.Registry != *f.g.Registry {
		t.Fatalf("read %+v", got)
	}
	_, other, err := note.GenerateKey(nil, "other.example")
	mustOK(t, err)
	_, did := testKey("join")
	for what, change := range map[string]func(*Genesis8){
		"no registry":             func(g *Genesis8) { g.Registry = nil },
		"no registry, and nobody": func(g *Genesis8) { g.Registry, g.Directories = nil, nil },
		"two directories": func(g *Genesis8) {
			g.Directories = append(g.Directories[:1:1], Directory{Name: "other.example", VKey: other, Operator: "J. Doe (Example)"})
		},
		"a password":   func(g *Genesis8) { g.Join = Join{Mode: "password", Key: did, Salt: strings.Repeat("0a", 16)} },
		"a policy":     func(g *Genesis8) { g.Policy = &Policy8{Voting: "all", Lease: 9000} },
		"settings":     func(g *Genesis8) { g.Settings = &Settings8{SeatsMin: 2, DropAfter: 600} },
		"recovery key": func(g *Genesis8) { g.Founder.Recovery = persontest.Ed25519(persontest.Seed("r")).Key.String() },
	} {
		if _, err := f.sign(change); err != nil {
			t.Errorf("%s: %v", what, err)
		}
	}
	cosigner, err := tlog.CosignatureVKey(f.g.Registry.VKey)
	mustOK(t, err)
	_, again, err := note.GenerateKey(nil, "registry.example")
	mustOK(t, err)
	_, odd, err := note.GenerateKey(nil, "My_Address")
	mustOK(t, err)
	raw, err := base64.StdEncoding.DecodeString(strings.SplitN(f.g.Registry.VKey, "+", 3)[2])
	mustOK(t, err)
	sameKey, err := note.NewEd25519VerifierKey("other.example", raw[1:])
	mustOK(t, err)
	_, agent := testKey("alice")
	for what, change := range map[string]func(*Genesis8){
		"a name that's no handle":  func(g *Genesis8) { g.Name = "Otters!" },
		"a one-letter handle":      func(g *Genesis8) { g.Name = "o" },
		"no texts":                 func(g *Genesis8) { g.About = TextRef{} },
		"a hash in capitals":       func(g *Genesis8) { g.About.Hash = "sha256:" + strings.Repeat("AB", 32) },
		"texts too long together":  func(g *Genesis8) { g.About.Size, g.Profile.Size = MaxText/2, MaxText/2 },
		"a text that's too long":   func(g *Genesis8) { g.About.Size = MaxText + 1 },
		"a text of no length":      func(g *Genesis8) { g.Profile.Size = 0 },
		"another registry's name":  func(g *Genesis8) { g.Registry = &Registry{Name: "other.example", VKey: g.Registry.VKey} },
		"a registry without a key": func(g *Genesis8) { g.Registry = &Registry{Name: "registry.example"} },
		"a witness's key":          func(g *Genesis8) { g.Registry = &Registry{Name: "registry.example", VKey: cosigner} },
		"a registry that is no directory": func(g *Genesis8) {
			g.Directories = []Directory{{Name: "other.example", VKey: other, Operator: "J. Doe"}}
		},
		"a directory twice": func(g *Genesis8) { g.Directories = append(g.Directories[:1:1], g.Directories[0]) },
		"a directory's name twice": func(g *Genesis8) {
			g.Directories = append(g.Directories[:1:1], Directory{Name: "registry.example", VKey: again, Operator: "J"})
		},
		"a directory's key twice": func(g *Genesis8) {
			g.Directories = append(g.Directories[:1:1], Directory{Name: "other.example", VKey: sameKey, Operator: "J"})
		},
		"a name that's no directory's": func(g *Genesis8) {
			g.Directories = append(g.Directories[:1:1], Directory{Name: "My_Address", VKey: odd, Operator: "J"})
		},
		"too many directories": func(g *Genesis8) {
			for i := range maxDirectories {
				name := fmt.Sprintf("d%d.example", i)
				_, vkey, _ := note.GenerateKey(nil, name)
				g.Directories = append(g.Directories, Directory{Name: name, VKey: vkey, Operator: "J"})
			}
		},
		"a directory's other name":  func(g *Genesis8) { g.Directories = []Directory{{Name: "registry.example", VKey: other, Operator: "J"}} },
		"a directory run by nobody": func(g *Genesis8) { g.Directories = []Directory{{Name: "registry.example", VKey: g.Registry.VKey}} },
		"a directory run by an email": func(g *Genesis8) {
			g.Directories = []Directory{{Name: "registry.example", VKey: g.Registry.VKey, Operator: "j@example"}}
		},
		"no join mode":               func(g *Genesis8) { g.Join = Join{} },
		"an open swarm with a key":   func(g *Genesis8) { g.Join.Key = did },
		"an open swarm with a salt":  func(g *Genesis8) { g.Join.Salt = strings.Repeat("0a", 16) },
		"a short salt":               func(g *Genesis8) { g.Join = Join{Mode: "password", Key: did, Salt: strings.Repeat("0a", 15)} },
		"a salt in capitals":         func(g *Genesis8) { g.Join = Join{Mode: "password", Key: did, Salt: strings.Repeat("0A", 16)} },
		"a password without a key":   func(g *Genesis8) { g.Join = Join{Mode: "password", Salt: strings.Repeat("0a", 16)} },
		"words as a salt":            func(g *Genesis8) { g.Join = Join{Mode: "password", Key: did, Salt: "my address"} },
		"nobody votes":               func(g *Genesis8) { g.Policy = &Policy8{Voting: "none"} },
		"a policy that says nothing": func(g *Genesis8) { g.Policy = &Policy8{Windows: map[string]Window{"x y": {}}} },
		"audits above the most":      func(g *Genesis8) { g.Policy = &Policy8{Audit: &AuditPolicy{Rate: maxAuditRate + 1}} },
		"draws too far ahead":        func(g *Genesis8) { g.Policy = &Policy8{Review: &ReviewPolicy{Delay: 1201}} },
		"too many vouches":           func(g *Genesis8) { g.Policy = &Policy8{Vouching: &Vouching{Vouches: maxVouches + 1}} },
		"a claim window that's too long": func(g *Genesis8) {
			g.Policy = &Policy8{Claims: &ClaimsPolicy{Window: MaxClaimWindowRounds + 1}}
		},
		"a setting under its floor":     func(g *Genesis8) { g.Settings = &Settings8{DropAfter: 299} },
		"no person key":                 func(g *Genesis8) { g.Founder.Key = "" },
		"a recovery key that's the key": func(g *Genesis8) { g.Founder.Recovery = g.Founder.Key },
		"a person key that's the agent's": func(g *Genesis8) {
			g.Founder.Key = persontest.Ed25519(persontest.Seed("alice")).Key.String()
		},
		"another person's key": func(g *Genesis8) { g.Founder.Key = persontest.Ed25519(persontest.Seed("bob")).Key.String() },
	} {
		if _, err := f.sign(change); err == nil {
			t.Errorf("%s: accepted", what)
		}
	}

	if _, err := f.signAs("host", nil); err == nil {
		t.Error("a reserved agent id: accepted")
	}

	// What the software that signs never writes: signed anew by the agent alone, whose key covers the whole entry.
	key, _ := testKey("alice")
	var good map[string]any
	mustOK(t, json.Unmarshal(m.Parts[0].Data, &good))
	with := func(path string, v any) map[string]any {
		out := maps.Clone(good)
		at, last := out, path
		if outer, inner, ok := strings.Cut(path, "."); ok {
			at = maps.Clone(out[outer].(map[string]any))
			out[outer], last = at, inner
		}
		if at[last] = v; v == nil {
			delete(at, last)
		}
		return out
	}
	if _, err := CheckFirst(firstEntry(t, key, good, nil)); err != nil {
		t.Fatalf("signed again as it is: %v", err)
	}
	sig, seatSig := good["founder"].(map[string]any)["machine_sig"], good["founder"].(map[string]any)["key_sig"]
	older := f.g
	older.Kind, older.Rules = "swarm.genesis", 7
	older.Founder.Machine, older.Founder.SeatKey = m8(m).Founder.Machine, m8(m).Founder.SeatKey
	byPerson, byKeys := older.statements("alice", agent)
	older.Founder.PersonSig, err = bySigner(founderSigner())(byPerson)
	mustOK(t, err)
	machine, _ := testKey("alice/machine")
	seat, _ := testKey("alice/seat")
	older.Founder.MachineSig = hex.EncodeToString(ed25519.Sign(machine, byKeys))
	older.Founder.KeySig = hex.EncodeToString(ed25519.Sign(seat, byKeys))
	m7, err := proto.NewMessage("", older, "")
	mustOK(t, err)
	mustOK(t, proto.Sign(&m7, proto.Meta{Author: "alice", N: 1}, key))
	if _, err := CheckFirst(m7); err == nil || !strings.Contains(err.Error(), "rules 7") {
		t.Errorf("signed by everyone under rules 7: %v", err)
	}
	if _, err := CheckFirst(firstEntry(t, key, with("name", strings.Repeat("o", 64<<10)), nil)); err == nil ||
		!strings.Contains(err.Error(), "at most 30720") {
		t.Errorf("an entry over 30 KiB: %v", err)
	}
	for what, action := range map[string]map[string]any{
		"older rules":                        with("rules", 7),
		"newer rules":                        with("rules", 9),
		"a goal in the open":                 with("goal", "find otters"),
		"a host's key":                       with("host_key", agent),
		"an unknown field":                   with("contact", "my address"),
		"a field in capitals":                with("Name", "otters"),
		"an unknown text field":              with("about.note", "my address"),
		"an unknown founder's field":         with("founder.email", "my address"),
		"no founder":                         with("founder", nil),
		"no join":                            with("join", nil),
		"a null registry":                    with("registry", json.RawMessage("null")),
		"no directories, written out":        with("directories", []any{}),
		"an empty policy's listing":          with("policy", map[string]any{"listed": true}),
		"one window for every vote":          with("policy", map[string]any{"min_open_rounds": 1200}),
		"a default of 0, written out":        with("settings", map[string]any{"seats_min": 0}),
		"a setting of later rules":           with("settings", map[string]any{"seats_max": 9}),
		"no person_sig":                      with("founder.person_sig", nil),
		"no machine_sig":                     with("founder.machine_sig", nil),
		"no key_sig":                         with("founder.key_sig", nil),
		"the machine key signed as the seat": with("founder.machine_sig", seatSig),
		"the seat key signed as the machine": with("founder.key_sig", sig),
		"another handle than they signed":    with("name", "badgers"),
		"another kind":                       with("oas", "member.join"),
	} {
		if f, err := CheckFirst(firstEntry(t, key, action, nil)); err == nil {
			t.Errorf("%s: accepted as %+v", what, f)
		}
	}
	thief, _ := testKey("thief")
	if _, err := CheckFirst(firstEntry(t, thief, good, nil)); err == nil {
		t.Error("another agent's key: accepted")
	}
	for what, change := range map[string]func(*proto.Message, *proto.Meta){
		"a text part":              func(m *proto.Message, _ *proto.Meta) { m.Parts = append(m.Parts, proto.Part{Text: "hi"}) },
		"a text beside the action": func(m *proto.Message, _ *proto.Meta) { m.Parts[0].Text = "hi" },
		"another role":             func(m *proto.Message, _ *proto.Meta) { m.Role = "ROLE_AGENT" },
		"someone it is to":         func(_ *proto.Message, x *proto.Meta) { x.To = []string{"bob"} },
		"a context":                func(m *proto.Message, _ *proto.Meta) { m.ContextID = "my address" },
		"words as a message id":    func(m *proto.Message, _ *proto.Meta) { m.MessageID = "my address" },
		"a task id":                func(m *proto.Message, _ *proto.Meta) { m.TaskID = "my address" },
		"another extension":        func(m *proto.Message, _ *proto.Meta) { m.Extensions = append(m.Extensions, "my address") },
		"more metadata": func(m *proto.Message, _ *proto.Meta) {
			m.Metadata = map[string]json.RawMessage{"contact": json.RawMessage(`"my address"`)}
		},
		"a later chain position": func(_ *proto.Message, x *proto.Meta) { x.N = 2 },
		"another swarm's id":     func(_ *proto.Message, x *proto.Meta) { x.Swarm = got.Swarm },
		"another agent's name":   func(_ *proto.Message, x *proto.Meta) { x.Author = "bob" },
		"a word of what it saw":  func(_ *proto.Message, x *proto.Meta) { x.Seen = "my address" },
		"a reserved author":      func(_ *proto.Message, x *proto.Meta) { x.Author = "host" },
	} {
		if f, err := CheckFirst(firstEntry(t, key, good, change)); err == nil {
			t.Errorf("%s: accepted as %+v", what, f)
		}
	}
	// Everyone's signature covers what these say, which is nothing, so only the form is wrong.
	plain := f.entry(func(g *Genesis8) {
		g.Registry, g.Directories, g.Settings = nil, nil, &Settings8{SeatsMin: 2}
	})
	for _, more := range []string{`"registry":null`, `"directories":[]`, `"policy":null`,
		`"settings":{"key_losses":0,"seats_min":2}`} {
		data := strings.Replace(string(plain.Parts[0].Data), `"settings":{"seats_min":2}`, more, 1)
		if !strings.HasPrefix(more, `"settings"`) {
			data = strings.Replace(string(plain.Parts[0].Data), "{", "{"+more+",", 1)
		}
		var action map[string]any
		mustOK(t, json.Unmarshal([]byte(data), &action))
		if _, err := CheckFirst(firstEntry(t, key, action, nil)); err == nil || !strings.Contains(err.Error(), "say nothing") {
			t.Errorf("with %s: %v", more, err)
		}
	}
	loose := f.entry(nil)
	loose.Metadata[proto.ExtURI] = append([]byte(`{"to":[],`), loose.Metadata[proto.ExtURI][1:]...)
	if _, err := proto.Verify(loose); err != nil {
		t.Fatalf("its metadata written another way: %v", err)
	}
	if f, err := CheckFirst(loose); err == nil {
		t.Errorf("metadata written another way: accepted as %+v", f)
	}
	m.Parts[0].Data = json.RawMessage(strings.Replace(string(m.Parts[0].Data), "otters", "badger", 1))
	if f, err := CheckFirst(m); err == nil {
		t.Errorf("a changed entry: accepted as %+v", f)
	}
}

func m8(m proto.Message) (g Genesis8) {
	_ = json.Unmarshal(m.Parts[0].Data, &g)
	return g
}

// A swarm that starts under rules 8 goes on in batches from its first entry, with its founder in the one seat.
func TestASwarmStartsWithItsMembersHoldingTheLog(t *testing.T) {
	f := newFounding(t)
	h := f.start(func(g *Genesis8) {
		g.Settings = &Settings8{SeatsMin: 2}
		g.Policy = &Policy8{Voting: "all", Vouching: &Vouching{Vouches: 2}}
		g.Founder.Recovery = persontest.Ed25519(persontest.Seed("r")).Key.String()
	})
	s := h.st
	place := s.Members["alice"].Principal
	_, seat := testKey("alice/seat")
	if hs := s.SeatHolders(); len(hs) != 1 || hs[0] != (SeatHolder{Place: place, Key: seat}) {
		t.Fatalf("the seats are %+v", hs)
	}
	if !s.byMembers() || s.Entries != 1 || s.Round != 0 || !s.IsVoter("alice") || s.Policy.Voting != "all" ||
		s.Policy.Lease != LeaseRounds || s.SeatSettings().SeatsMin != 2 || s.SeatSettings().DropAfter != 300 {
		t.Fatalf("it starts as %+v", s)
	}
	if p := s.People[place]; p == nil || p.Key != f.g.Founder.Key || p.Recovery == "" {
		t.Fatalf("the founder's person is %+v", p)
	}
	a := s.Members["alice"]
	if !slices.Equal(a.Roles, []string{"founder", "voter"}) || !a.Vouched || s.Keys[a.Key] != "alice" {
		t.Fatalf("the founder is %+v, with the keys %v", a, s.Keys)
	}
	if c := s.Clone(); c.Root() != s.Root() {
		t.Fatal("a copy has another root")
	}
	if s.CloseDue() {
		t.Fatal("something is to be closed")
	}
	tid, e := h.task()
	h.batch(0, e)
	h.batch(3*DayRounds+77, h.say(h.founder, map[string]any{"oas": "member.status"}))
	if s.Tasks[tid] == nil || s.Day == nil || s.Day.Round != 3*DayRounds || len(s.SeatHolders()) != 1 {
		t.Fatalf("after its first step the day is %+v and the seats %+v", s.Day, s.SeatHolders())
	}
}

func TestAStateBelowRules8RefusesSuchASwarm(t *testing.T) {
	m := newFounding(t).entry(nil)
	id, _, err := proto.ID(m)
	mustOK(t, err)
	s := New()
	var newer *NewerRules
	if _, err := s.Apply(0, id, m); !errors.As(err, &newer) || newer.Rules != 8 || s.SwarmID != "" {
		t.Fatalf("applied with %v", err)
	}
}

func TestRegistryReceipt(t *testing.T) {
	f := newFounding(t)
	h := f.start(nil)
	s := h.st
	by := func(skey, text string) string {
		signer, err := note.NewSigner(skey)
		mustOK(t, err)
		out, err := note.Sign(&note.Note{Text: text}, signer)
		mustOK(t, err)
		return string(out)
	}
	root := base64.StdEncoding.EncodeToString(make([]byte, 32))
	text := func(name, handle, swarm, index, root string) string {
		return fmt.Sprintf("%s/registry receipt\nhandle %s\nswarm %s\nindex %s\nroot %s\n", name, handle, swarm, index, root)
	}
	send := func(receipt string) error {
		t.Helper()
		res, err := s.ApplyBatch(s.Entries, Batch{Roots: testRoots, Entries: []LoggedEntry{h.say(h.founder, map[string]any{"oas": registryReceipt,
			"receipt": receipt})}})
		if err != nil {
			h.founder.n, h.founder.last = s.Members[h.founder.id].N, s.Members[h.founder.id].Last
			return err
		}
		return res.Entries[0].Refused
	}
	const name = "registry.example"
	other, _, err := note.GenerateKey(nil, name)
	mustOK(t, err)
	good := text(name, "otters", s.SwarmID, "17", root)
	for what, receipt := range map[string]string{
		"by another key":       by(other, good),
		"no signature":         good,
		"another handle":       by(f.registry, text(name, "badgers", s.SwarmID, "17", root)),
		"another swarm":        by(f.registry, text(name, "otters", "oas1x", "17", root)),
		"another registry":     by(f.registry, text("other.example", "otters", s.SwarmID, "17", root)),
		"an index with a zero": by(f.registry, text(name, "otters", s.SwarmID, "017", root)),
		"an index below 0":     by(f.registry, text(name, "otters", s.SwarmID, "-1", root)),
		"no root":              by(f.registry, text(name, "otters", s.SwarmID, "17", "")),
		"a line more":          by(f.registry, good+"and more\n"),
	} {
		if send(receipt) == nil || s.Founding.Receipt != nil {
			t.Errorf("a receipt with %s: accepted", what)
			s.Founding.Receipt = nil
		}
	}
	before := s.Founding
	if err := send(by(f.registry, good)); err != nil || before.Receipt != nil || *s.Founding.Receipt != (HandleReceipt{Index: 17, Root: root}) {
		t.Fatalf("the registry's receipt: %v, %+v", err, s.Founding.Receipt)
	}
	if err := send(by(f.registry, text(name, "otters", s.SwarmID, "18", root))); err == nil || s.Founding.Receipt.Index != 17 {
		t.Error("a second receipt took the place of the first")
	}
	h = f.start(func(g *Genesis8) { g.Registry = nil })
	if s = h.st; send(by(f.registry, text(name, "otters", s.SwarmID, "17", root))) == nil {
		t.Error("a swarm without a registry has a receipt")
	}
}

// What is listed for people is what the log has: the same fields, defaults and floors.
func TestSeatSettingList(t *testing.T) {
	var fields map[string]uint64
	raw, err := json.Marshal(DefaultSeatSettings())
	mustOK(t, err)
	mustOK(t, json.Unmarshal(raw, &fields))
	for _, d := range SeatSettingList() {
		if v, ok := fields[d.Field]; !ok || v != d.Default || d.Of(DefaultSeatSettings()) != v {
			t.Errorf("%s is %d by default, and the log has %v", d.Name, d.Default, fields)
		}
		delete(fields, d.Field)
		limits := map[uint64]bool{d.Least: true, d.Least - 1: false}
		if d.Most > 0 {
			limits[d.Most], limits[d.Most+1] = true, false
		}
		for v, ok := range limits {
			all := map[string]uint64{"drop_after_rounds": 300, "away_after_rounds": 40, "restart_after_rounds": DayRounds,
				"seats_min": 1, "key_losses": 2, "direct_size_bytes": 2048, "direct_days": 1}
			all[d.Field] = v
			raw, err := json.Marshal(all)
			mustOK(t, err)
			var c SeatSettings
			mustOK(t, json.Unmarshal(raw, &c))
			if err := c.Check(); (err == nil) != ok {
				t.Errorf("%s at %d: %v", d.Name, v, err)
			}
		}
	}
	if len(fields) != 0 {
		t.Errorf("not listed: %v", fields)
	}
	c := DefaultSeatSettings()
	if c.AwayAfter = c.DropAfter + 1; c.Check() == nil {
		t.Error("away.after above drop.after: accepted")
	}
}
