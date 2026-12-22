package state

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// A form is a way of writing a message that encoding/json reads as the message an honest writer makes, its signature
// still verifying, and that rules 6 refuses (exactMessage): a change made before the message is signed, or to its
// swarm metadata after.
type form struct {
	name   string
	signed func(m *proto.Message)
	after  func(t *testing.T, m *proto.Message)
}

const (
	exactRefusal    = "rules 6 reads an entry exactly"
	exactSigRefusal = "rules 6 reads each signature exactly"
	base64url       = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
)

// afterForms are the forms of a signed message that need no key: its swarm metadata or signature written another way.
func afterForms() []form {
	return []form{
		{name: "an unknown swarm metadata key", after: func(t *testing.T, m *proto.Message) {
			editMeta(t, m, func(meta map[string]json.RawMessage) { meta["note"] = json.RawMessage(`"x"`) })
		}},
		{name: "a swarm metadata key in another case", after: func(t *testing.T, m *proto.Message) {
			editMeta(t, m, func(meta map[string]json.RawMessage) {
				meta["Author"] = meta["author"]
				delete(meta, "author")
			})
		}},
		{name: "an empty optional field written out", after: func(t *testing.T, m *proto.Message) {
			editMeta(t, m, func(meta map[string]json.RawMessage) {
				for _, f := range []struct{ key, empty string }{{"to", `[]`}, {"seen", `""`}, {"prev", `""`}} {
					if _, ok := meta[f.key]; !ok {
						meta[f.key] = json.RawMessage(f.empty)
						return
					}
				}
				t.Fatal("the metadata holds every optional field")
			})
		}},
		{name: "the signature's base64url in another spelling", after: respell},
	}
}

// signedForms are the forms of a message its author signs as they are.
func signedForms() []form {
	return []form{
		{name: "extensions null", signed: func(m *proto.Message) { m.Extensions = nil }},
		{name: "a data part null", signed: func(m *proto.Message) {
			m.Parts = append(slices.Clone(m.Parts), proto.Part{Data: json.RawMessage("null")})
		}},
		{name: "another data part naming OAS", signed: func(m *proto.Message) {
			m.Parts = append(slices.Clone(m.Parts), proto.Part{Data: json.RawMessage(`{"OAS":"msg.post"}`)})
		}},
	}
}

func inexactForms() []form { return append(afterForms(), signedForms()...) }

// A sigForm is a way of writing a message an action holds, its message or its first part, that encoding/json reads as
// the message signed: a key that names no field (unknown), or one that names a field only up to case.
type sigForm struct {
	name    string
	unknown bool
	edit    func(t *testing.T, raw json.RawMessage) json.RawMessage
}

func sigForms() []sigForm {
	top := func(t *testing.T, raw json.RawMessage, edit func(map[string]json.RawMessage)) json.RawMessage {
		t.Helper()
		var m map[string]json.RawMessage
		mustOK(t, json.Unmarshal(raw, &m))
		edit(m)
		out, err := json.Marshal(m)
		mustOK(t, err)
		return out
	}
	part := func(t *testing.T, raw json.RawMessage, edit func(map[string]json.RawMessage)) json.RawMessage {
		return top(t, raw, func(m map[string]json.RawMessage) {
			var parts []map[string]json.RawMessage
			mustOK(t, json.Unmarshal(m["parts"], &parts))
			edit(parts[0])
			var err error
			m["parts"], err = json.Marshal(parts)
			mustOK(t, err)
		})
	}
	return []sigForm{
		{"an unknown message key", true, func(t *testing.T, raw json.RawMessage) json.RawMessage {
			return top(t, raw, func(m map[string]json.RawMessage) { m["note"] = json.RawMessage(`"x"`) })
		}},
		{"an unknown part key", true, func(t *testing.T, raw json.RawMessage) json.RawMessage {
			return part(t, raw, func(p map[string]json.RawMessage) { p["note"] = json.RawMessage(`"x"`) })
		}},
		{"a message key in another case", false, func(t *testing.T, raw json.RawMessage) json.RawMessage {
			return top(t, raw, func(m map[string]json.RawMessage) {
				m["MessageId"] = m["messageId"]
				delete(m, "messageId")
			})
		}},
		{"a part key in another case", false, func(t *testing.T, raw json.RawMessage) json.RawMessage {
			return part(t, raw, func(p map[string]json.RawMessage) { p["Data"] = p["data"]; delete(p, "data") })
		}},
	}
}

// editMeta rewrites m's swarm metadata as a map, in a metadata map of m's own.
func editMeta(t *testing.T, m *proto.Message, edit func(map[string]json.RawMessage)) {
	t.Helper()
	var meta map[string]json.RawMessage
	if err := json.Unmarshal(m.Metadata[proto.ExtURI], &meta); err != nil {
		t.Fatal(err)
	}
	edit(meta)
	raw, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	m.Metadata = maps.Clone(m.Metadata)
	m.Metadata[proto.ExtURI] = raw
}

// respell sets a bit the signature's last base64url character leaves unused, which encoding/base64 decodes to the same
// signature.
func respell(t *testing.T, m *proto.Message) {
	t.Helper()
	editMeta(t, m, func(meta map[string]json.RawMessage) {
		var sig string
		if err := json.Unmarshal(meta["sig"], &sig); err != nil || sig == "" {
			t.Fatalf("no signature to respell: %s", meta["sig"])
		}
		i := strings.IndexByte(base64url, sig[len(sig)-1])
		meta["sig"], _ = json.Marshal(sig[:len(sig)-1] + string(base64url[i^1]))
	})
}

// twin is m in form f, which needs no key, and its id.
func twin(t *testing.T, m proto.Message, f form) (string, proto.Message) {
	t.Helper()
	f.after(t, &m)
	id, _, err := proto.ID(m)
	if err != nil {
		t.Fatal(err)
	}
	return id, m
}

// inForm is a's next message with action and text, written in form f.
func (w *world) inForm(a *actor, action any, text string, f form) (string, proto.Message) {
	w.t.Helper()
	m, err := newMessage(w.st.SwarmID, action, text)
	if err != nil {
		w.t.Fatal(err)
	}
	if f.signed != nil {
		f.signed(&m)
	}
	if err := proto.Sign(&m, proto.Meta{Swarm: w.st.SwarmID, Author: a.id, N: a.n + 1, Prev: a.last}, a.key); err != nil {
		w.t.Fatal(err)
	}
	if f.after != nil {
		f.after(w.t, &m)
	}
	id, _, err := proto.ID(m)
	if err != nil {
		w.t.Fatal(err)
	}
	return id, m
}

// applyForm applies a's action written in form f, moving a's chain on if it applies.
func (w *world) applyForm(a *actor, action any, text string, f form) error {
	w.t.Helper()
	id, m := w.inForm(a, action, text, f)
	_, err := w.applyTx(w.index, id, m)
	w.index++
	if err == nil {
		a.n, a.last = a.n+1, id
	}
	return err
}

func (w *world) tickAction(round uint64) map[string]any {
	return map[string]any{"oas": "clock.tick", "round": round, "signature": testSig(round), "root": w.st.Root()}
}

// exitWorld is world5's swarm on the rules given, with the standby it returns.
func (c *vctx) exitWorld(rules int) (*vw, *actor) {
	v, sb := c.world5("all", 2)
	if rules == 5 {
		return v, sb
	}
	signer, err := tlog.NewSigner("standby-a", sb.key)
	if err != nil {
		c.t.Fatal(err)
	}
	s := Standby{Name: "standby-a", URL: "https://standby-a.example", Key: did(sb.key), VKey: signer.VKey}
	v = c.world("all", 2, func(g *Genesis) {
		g.Rules = rules
		g.Policy.Standbys = []Standby{s}
	})
	return v, sb
}

// exitSigs are the certificate's exit.sign of x by each signer, the one at bad in form f.
func exitSigs(t *testing.T, x ExitStatement, bad int, f form, signers ...*actor) []json.RawMessage {
	t.Helper()
	var out []json.RawMessage
	for i, a := range signers {
		m, err := exitcert.Sign(x, a.id, a.key)
		mustOK(t, err)
		if i == bad {
			f.after(t, &m)
		}
		raw, err := json.Marshal(m)
		mustOK(t, err)
		out = append(out, raw)
	}
	return out
}

func exitOf(x ExitStatement, sigs []json.RawMessage) map[string]any {
	return map[string]any{"oas": "host.exit", "swarm": x.Swarm, "tenure": x.Tenure, "base_size": x.BaseSize,
		"base_root": x.BaseRoot, "target": x.Target, "signatures": sigs}
}

// exactSeed is the rules-6 log written with every entry it applies first refused in another form: the one of
// vectorSeeds6 whose log applies the most kinds.
const exactSeed = 71

func exactVectors() []vector {
	post := map[string]any{"oas": "msg.post"}
	return []vector{
		{"exact/rules 5 reads every form as it always has", func(c *vctx) {
			v := c.world("all", 1, func(g *Genesis) { g.Rules = 5 })
			for _, f := range inexactForms() {
				if err := v.applyForm(v.founder, post, f.name, f); err != nil {
					c.t.Fatalf("a post with %s: %v", f.name, err)
				}
				if err := v.applyForm(v.host, v.tickAction(v.st.Round+1), "", f); err != nil {
					c.t.Fatalf("a tick with %s: %v", f.name, err)
				}
			}
			if a := v.join("late"); a.n != 1 {
				c.t.Fatal("the join didn't apply")
			}
		}},
		{"exact/rules 6 refuses every form, and reads the exact one", func(c *vctx) {
			v := c.world("all", 1, func(g *Genesis) { g.Rules = 6 })
			for _, f := range inexactForms() {
				mustFailWith(c.t, v.applyForm(v.founder, post, f.name, f), "msg.post: "+exactRefusal)
				mustFailWith(c.t, v.applyForm(v.host, v.tickAction(v.st.Round+1), "", f), "clock.tick: "+exactRefusal)
				newcomer := &actor{id: "newcomer", key: newKey()}
				mustFailWith(c.t, v.applyForm(newcomer, map[string]any{"oas": "member.join", "harness": "test"}, "", f),
					"member.join: "+exactRefusal)
				mustFailWith(c.t, v.applyForm(v.founder, map[string]any{"oas": "later.kind"}, "", f),
					"later.kind: "+exactRefusal)
			}
			v.post(v.founder)
			mustOK(c.t, v.tick(v.st.Round+1))
			mustOK(c.t, v.apply(v.founder, map[string]any{"oas": "later.kind"}, ""))
			skipped := &actor{id: v.host.id, key: v.host.key, n: v.host.n + 1, last: v.host.last}
			mustFailWith(c.t, v.applyForm(skipped, v.tickAction(v.st.Round+1), "", afterForms()[0]),
				"host chain broken")
			noAction := &actor{id: v.founder.id, key: v.founder.key, n: v.founder.n, last: v.founder.last}
			mustFailWith(c.t, v.applyForm(noAction, nil, "no action", afterForms()[0]), "carries no swarm action")
		}},
		{"exact/a swarm moving onto rules 6 reads exactly from the activation", func(c *vctx) {
			v := c.world("all", 2, func(g *Genesis) { g.Rules = 5 })
			for _, f := range inexactForms() {
				mustOK(c.t, v.applyForm(v.founder, post, f.name, f))
			}
			v.pass(v.founder, "rules.set", "6")
			for _, a := range append([]*actor{v.founder}, v.m...) {
				if v.st.RulesIn() < 6 {
					mustOK(c.t, v.applyForm(a, map[string]any{"oas": "rules.support", "version": 6}, "",
						inexactForms()[0]))
				}
			}
			if v.st.RulesIn() != 6 {
				c.t.Fatalf("rules %d", v.st.RulesIn())
			}
			for _, f := range inexactForms() {
				mustFailWith(c.t, v.applyForm(v.founder, post, f.name, f), "msg.post: "+exactRefusal)
			}
			v.post(v.founder)
		}},
		{"exact/a genesis on rules 6 is read exactly, and one on rules 5 as it always was", func(c *vctx) {
			genesis := func(rules int) Genesis {
				return Genesis{Kind: "swarm.genesis", Name: "exact", Goal: "Read it", Join: Join{Mode: "open"},
					Rules: rules, HostKey: did(newKey()), Policy: c.p.policy()}
			}
			w := &world{t: c.t, st: New()}
			founder := &actor{id: "founder", key: newKey()}
			for _, f := range inexactForms() {
				w.index = 0
				mustFailWith(c.t, w.applyForm(founder, genesis(6), "", f), "swarm.genesis: "+exactRefusal)
			}
			w.index = 0
			mustOK(c.t, w.apply(founder, genesis(6), ""))
			for _, f := range inexactForms() {
				w5 := &world{t: c.t, st: New()}
				if err := w5.applyForm(&actor{id: "founder", key: newKey()}, genesis(5), "", f); err != nil {
					c.t.Fatalf("a rules-5 genesis with %s: %v", f.name, err)
				}
			}
		}},
		{"exact/rules 6 reads every signature a host.exit holds exactly", func(c *vctx) {
			for _, f := range afterForms() {
				v, sb := c.exitWorld(6)
				x := v.statement()
				mustFailWith(c.t, v.apply(sb, exitOf(x, exitSigs(c.t, x, 1, f, v.founder, v.by["m00"], v.by["m01"])),
					""), "host.exit: "+exactSigRefusal)
				v.index-- // the base the statement names
				mustOK(c.t, v.apply(sb, exitOf(x, exitSigs(c.t, x, -1, f, v.founder, v.by["m01"])), ""))
				if v.st.Tenure != 1 {
					c.t.Fatal("the exact exit didn't take the swarm over")
				}
				v5, sb5 := c.exitWorld(5)
				x5 := v5.statement()
				mustOK(c.t, v5.apply(sb5, exitOf(x5, exitSigs(c.t, x5, 1, f, v5.founder, v5.by["m00"],
					v5.by["m01"])), ""))
			}
		}},
		{"exact/rules 6 reads every signature a beacon.switch holds exactly", func(c *vctx) {
			for _, rules := range []int{5, 6} {
				for _, f := range afterForms() {
					v := c.world("all", 3, func(g *Genesis) { g.Rules = rules })
					sigs := []proto.Message{v.beaconSig(v.founder, testBeacon, v.st.Round),
						v.beaconSig(v.by["m00"], testBeacon, v.st.Round), v.beaconSig(v.by["m01"], testBeacon, v.st.Round)}
					f.after(c.t, &sigs[1])
					err := v.apply(v.founder, map[string]any{"oas": "beacon.switch", "swarm": v.st.SwarmID,
						"round": v.st.Round, "beacon": testBeacon, "signatures": sigs}, "")
					if rules == 5 {
						mustOK(c.t, err)
						continue
					}
					mustFailWith(c.t, err, "beacon.switch: "+exactSigRefusal)
					mustOK(c.t, v.beaconSwitch(v.founder, testBeacon, v.st.Round, v.founder, v.by["m00"], v.by["m01"]))
				}
			}
		}},
		{"exact/an action's signatures: rules 1 to 3 read them as encoding/json does, rules 4 and 5 by exact names, " +
			"rules 6 exactly", func(c *vctx) {
			for _, f := range sigForms() {
				for _, rules := range []int{3, 5, 6} {
					v, sb := c.exitWorld(rules)
					x := v.statement()
					sigs := exitSigs(c.t, x, -1, form{}, v.founder, v.by["m00"])
					sigs[1] = f.edit(c.t, sigs[1])
					err := v.apply(sb, exitOf(x, sigs), "")
					switch {
					case rules == 3 || (rules == 5 && f.unknown):
						mustOK(c.t, err)
					case rules == 5 || !f.unknown:
						mustFailWith(c.t, err, "host.exit: in \"signatures\", the key ")
					default:
						mustFailWith(c.t, err, "host.exit: "+exactSigRefusal)
					}
				}
				for _, rules := range []int{4, 6} {
					v := c.world("all", 3, func(g *Genesis) { g.Rules = rules })
					var sigs []json.RawMessage
					for _, a := range []*actor{v.founder, v.by["m00"], v.by["m01"]} {
						raw, err := json.Marshal(v.beaconSig(a, testBeacon, v.st.Round))
						mustOK(c.t, err)
						sigs = append(sigs, raw)
					}
					sigs[1] = f.edit(c.t, sigs[1])
					err := v.apply(v.founder, map[string]any{"oas": "beacon.switch", "swarm": v.st.SwarmID,
						"round": v.st.Round, "beacon": testBeacon, "signatures": sigs}, "")
					switch {
					case rules == 4 && f.unknown:
						mustOK(c.t, err)
					case rules == 4 || !f.unknown:
						mustFailWith(c.t, err, "beacon.switch: in \"signatures\", the key ")
					default:
						mustFailWith(c.t, err, "beacon.switch: "+exactSigRefusal)
					}
				}
			}
		}},
		{"exact/a child genesis takes its signature's canonical spelling and no other oas key", func(c *vctx) {
			f := c.fedWorld(2)
			_, g := f.newChild("spelling", f.founder, f.st.SwarmID, 2)
			var m proto.Message
			mustOK(c.t, json.Unmarshal(g, &m))
			respelled := m
			respell(c.t, &respelled)
			raw, err := json.Marshal(respelled)
			mustOK(c.t, err)
			_, err = f.propose(f.founder, "child.create", createValue(raw))
			mustFailWith(c.t, err, "child genesis: its signature's base64url isn't in its canonical spelling")
			folded := m
			signedForms()[2].signed(&folded)
			meta, err := folded.SwarmMeta()
			mustOK(c.t, err)
			mustOK(c.t, proto.Sign(&folded, meta, f.founder.key))
			raw, err = json.Marshal(folded)
			mustOK(c.t, err)
			_, err = f.propose(f.founder, "child.create", createValue(raw))
			mustFailWith(c.t, err, `child genesis: a data part's key "OAS" names "oas" only up to case`)
			f.create()
		}},
		{"exact/every entry a rules-6 log applies is refused in another form", func(c *vctx) {
			g := randomLogRules(exactSeed, logLength45, 6)
			w := &world{t: c.t, st: New()}
			forms := afterForms()
			for i, e := range g.log {
				_, was := w.st.Tentative(int64(i), e.id, e.m)
				if was == nil {
					w.st.Undo()
					id, m := twin(c.t, e.m, forms[i%len(forms)])
					// At the index before, which a refusal leaves the replica at, as the next entry's tick reads it.
					_, err := w.applyTx(int64(max(i-1, 0)), id, m)
					mustFailWith(c.t, err, exactRefusal)
				}
				if _, err := w.applyTx(int64(i), e.id, e.m); (err == nil) != (was == nil) {
					c.t.Fatalf("entry %d after its refused form: %v, before: %v", i, err, was)
				}
			}
		}},
	}
}

// TestExact6Vectors runs every exactness vector under the default and the test profile.
func TestExact6Vectors(t *testing.T) {
	for _, p := range profiles() {
		t.Run(p.name, func(t *testing.T) {
			for _, v := range exactVectors() {
				t.Run(v.name, func(t *testing.T) { v.run(&vctx{t: t, p: p}) })
			}
		})
	}
}

// TestExact6EveryKind replays rules-6 logs with every entry they apply first tried in every form that needs no key:
// whatever its kind, a host's, a member's, a newcomer's or the genesis, rules 6 refuses it for its form. Logs of
// earlier rules apply every such form as they apply the entry.
func TestExact6EveryKind(t *testing.T) {
	if raceEnabled {
		t.Skip("the state machine is single-threaded: CI's property step runs this without -race")
	}
	kinds := map[int]map[string]int{4: {}, 5: {}, 6: {}}
	for rules, seeds := range map[int][]uint64{6: vectorSeeds6, 5: vectorSeeds5, 4: vectorSeeds4} {
		for _, seed := range seeds {
			g := randomLogRules(seed, logLength45, rules)
			st := New()
			for i, e := range g.log {
				in := st.RulesIn()
				if i == 0 {
					in = rules
				}
				if _, err := st.Tentative(int64(i), e.id, e.m); err == nil {
					st.Undo()
					a, _ := e.m.Action()
					kinds[min(in, 6)][a.Kind]++
					for _, f := range afterForms() {
						id, m := twin(t, e.m, f)
						_, err := st.Tentative(int64(i), id, m)
						if in < 6 && err != nil || in >= 6 && (err == nil || !strings.Contains(err.Error(), exactRefusal)) {
							t.Fatalf("born on rules %d, seed %d, entry %d (%s, rules %d) with %s: %v", rules, seed, i, a.Kind,
								in, f.name, err)
						}
						if err == nil {
							st.Undo()
						}
					}
				}
				_, _ = st.ApplyTx(int64(i), e.id, e.m)
			}
		}
	}
	for _, k := range []string{"swarm.genesis", "clock.tick", "member.join", "msg.post", "member.update",
		"member.leave", "member.key_rotate", "member.vouch", "task.create", "task.claim", "task.submit", "task.review",
		"task.delegate", "proposal.create", "vote.cast", "rules.support", "checkpoint.final", "child.anchor",
		"x.future"} {
		if kinds[6][k] == 0 {
			t.Errorf("no rules-6 log applied a %s", k)
		}
	}
	t.Logf("rules-6 kinds refused in every form: %v", kinds[6])
}

// TestExact6HonestWriters builds messages as every Go writer does, proto.NewMessage and proto.Sign or exitcert, with
// each shape of action, text, thread and metadata they give, and checks rules 6 reads each exactly. A message with no
// action, the one shape that writes its parts null or a data part null, carries no swarm action, which every rules
// refuses before reading anything else.
func TestExact6HonestWriters(t *testing.T) {
	key := newKey()
	swarm := "oas1" + strings.Repeat("a", 52)
	var nilMap map[string]any
	actions := []any{
		map[string]any{"oas": "msg.post"},
		map[string]any{"oas": "clock.tick", "round": uint64(1 << 40), "signature": strings.Repeat("ab", 48),
			"root": strings.Repeat("cd", 32)},
		map[string]any{"oas": "member.join", "harness": "scripted"},
		map[string]any{"oas": "proposal.vote", "proposal": "p-0123456789", "choice": "yes", "note": ""},
		map[string]any{"oas": "task.claim", "task": "t-0123456789", "nested": map[string]any{"a": []any{nil, 1.5}}},
		Genesis{Kind: "swarm.genesis", Name: "g", Goal: "Go", Join: Join{Mode: "open"}, Rules: 6, HostKey: did(key)},
	}
	metas := []proto.Meta{
		{Swarm: swarm, Author: "founder", N: 1},
		{Author: "founder", N: 1},
		{Swarm: swarm, Author: "host", N: 7, Prev: "sha256:" + strings.Repeat("e", 64)},
		{Swarm: swarm, Author: "alice", N: 3, Prev: "sha256:" + strings.Repeat("f", 64), To: []string{"bob"},
			Seen: "12 cm9vdA== 0"},
		{Swarm: swarm, Author: "alice", N: 4, To: []string{}},
		{Swarm: swarm, Author: "standby-a", N: 1},
	}
	n := 0
	for _, thread := range []string{"", swarm} {
		for _, text := range []string{"", "hello"} {
			for _, action := range append(actions, nil, nilMap) {
				for _, meta := range metas {
					m, err := proto.NewMessage(thread, action, text)
					mustOK(t, err)
					mustOK(t, proto.Sign(&m, meta, key))
					c, err := proto.Canonical(m)
					mustOK(t, err)
					if _, ok := m.Action(); !ok {
						if _, err := New().Apply(0, "x", m); err == nil || !strings.Contains(err.Error(),
							"carries no swarm action") {
							t.Fatalf("a message with no action: %v", err)
						}
						continue
					}
					if _, err := exactMessage(c); err != nil {
						t.Fatalf("%s: %v", c, err)
					}
					n++
				}
			}
		}
	}
	x := exitcert.Statement{Swarm: swarm, Tenure: 2, BaseSize: 40, BaseRoot: "cm9vdA==",
		Target: exitcert.Standby{Name: "standby-a", URL: "https://standby-a.example", Key: did(key), VKey: "vkey"}}
	signed, err := exitcert.Sign(x, "alice", key)
	mustOK(t, err)
	meta, err := signed.SwarmMeta()
	mustOK(t, err)
	for _, m := range []proto.Message{signed, exitcert.Message(x, "alice", meta.Key,
		strings.TrimPrefix(meta.Sig, strings.Split(meta.Sig, ".")[0]+".."))} {
		c, err := proto.Canonical(m)
		mustOK(t, err)
		if _, err := exactMessage(c); err != nil {
			t.Fatalf("exit.sign %s: %v", c, err)
		}
	}
	t.Logf("%d messages with an action, every one exact", n)
}
