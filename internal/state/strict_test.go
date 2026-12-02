package state

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// strictVectors: rules 4 reads an action and a change's JSON value by exact names, a policy.set value as one JSON
// value, a profile description up to a whole character, and a standby's vkey as its key's. edge-reading.json pins
// what rules 3 reads instead.
func strictVectors() []vector {
	created := func(v *vw) string {
		mustOK(v.t, v.apply(v.founder, map[string]any{"oas": "task.create", "title": "Strict"}, ""))
		return ShortID("t-", v.founder.last)
	}
	vs := []vector{}
	for name, c := range map[string]struct {
		key, field string
	}{
		"with an upper first letter": {"Task", "task"},
		"in upper case":              {"TASK", "task"},
		"in mixed case":              {"tAsK", "task"},
		"with a Kelvin sign":         {"tas\u212a", "task"},
	} {
		vs = append(vs, vector{"reading/a claim keyed " + name + " is refused", func(cx *vctx) {
			v := cx.world("all", 1)
			tid := created(v)
			mustFailWith(cx.t, v.apply(v.by["m00"], map[string]any{"oas": "task.claim", c.key: tid}, ""),
				fmt.Sprintf("task.claim: the key %q names the field %q only up to case", c.key, c.field))
			mustFailWith(cx.t, v.apply(v.by["m00"], map[string]any{"oas": "task.claim", "task": tid, c.key: tid}, ""),
				"only up to case")
			if v.st.Tasks[tid].Status != "open" {
				cx.t.Fatalf("task %s", v.st.Tasks[tid].Status)
			}
		}})
	}
	return append(vs,
		vector{"reading/a kind keyed OAS is refused, whatever the kind", func(c *vctx) {
			v := c.world("all", 1)
			for _, act := range []map[string]any{{"OAS": "msg.post"}, {"Oas": "member.leave"},
				{"OAS": "x.future", "note": "a kind these rules don't know"}, {"oAs": "vote.cast"}} {
				err := v.apply(v.by["m00"], act, "a post")
				mustFailWith(c.t, err, "names the field \"oas\" only up to case")
			}
			if v.st.Members["m00"].Left || v.st.Messages != 0 {
				c.t.Fatal("a refused entry changed the state")
			}
		}},
		vector{"reading/a long s or a case variant nested in an action is refused", func(c *vctx) {
			v := c.world("all", 1)
			mustFailWith(c.t, v.apply(v.founder, map[string]any{"oas": "task.create", "title": "x",
				"\u017ftarter": true}, ""), "task.create: the key \"\u017ftarter\" names the field \"starter\"")
			mustFailWith(c.t, v.apply(v.by["m00"], map[string]any{"oas": "member.update",
				"profile": map[string]any{"Description": "x"}}, ""),
				`member.update: in "profile", the key "Description" names the field "description" only up to case`)
			_, err := v.propose(v.founder, "goal.set", "Nested", map[string]any{"change": map[string]any{
				"type": "goal.set", "Value": "Nested"}})
			mustFailWith(c.t, err, "in \"change\", the key \"Value\" names the field \"value\"")
			mustFailWith(c.t, v.apply(&actor{id: "joiner", key: newKey()}, map[string]any{"oas": "member.join",
				"Custodial": true}, ""), "member.join: the key \"Custodial\" names the field \"custodial\"")
		}},
		vector{"reading/a genesis keyed in case is refused", func(c *vctx) {
			fields := map[string]string{"Goal": "goal", "NAME": "name", "Rules": "rules"}
			for _, key := range slices.Sorted(maps.Keys(fields)) { // in order, so the vector's logs are the same each run
				field := fields[key]
				act := map[string]any{"oas": "swarm.genesis", "name": "demo", "goal": "g", "rules": 4,
					"join": map[string]string{"mode": "open"}, "host_key": did(newKey())}
				act[key] = act[field]
				mustFailWith(c.t, applyGenesis(c.t, act), fmt.Sprintf("swarm.genesis: the key %q names the field %q",
					key, field))
				delete(act, field)
				mustFailWith(c.t, applyGenesis(c.t, act), "only up to case")
			}
			act := map[string]any{"oas": "swarm.genesis", "name": "demo", "goal": "g", "rules": 4,
				"join": map[string]string{"mode": "open", "Salt": "00"}, "host_key": did(newKey())}
			mustFailWith(c.t, applyGenesis(c.t, act), "in \"join\", the key \"Salt\" names the field \"salt\"")
			act["RULES"] = 4
			delete(act, "rules")
			delete(act["join"].(map[string]string), "Salt")
			mustFailWith(c.t, applyGenesis(c.t, act), "the key \"RULES\" names the field \"rules\"")
		}},
		vector{"reading/unknown keys are still ignored", func(c *vctx) {
			v := c.world("all", 1)
			tid := created(v)
			mustOK(c.t, v.apply(v.by["m00"], map[string]any{"oas": "task.claim", "task": tid, "tasks": "x",
				"task_id": "y", "future": map[string]any{"Task": 1, "TASK": []int{1}}}, ""))
			if v.st.Tasks[tid].Claimant != "m00" {
				c.t.Fatalf("claimant %q", v.st.Tasks[tid].Claimant)
			}
			mustOK(c.t, v.apply(v.by["m00"], map[string]any{"oas": "msg.post", "Text": "not a field"}, "a post"))
			mustOK(c.t, v.apply(v.by["m00"], map[string]any{"oas": "x.future", "anything": 1}, ""))
			mustOK(c.t, applyGenesis(c.t, map[string]any{"oas": "swarm.genesis", "name": "demo", "goal": "g",
				"rules": 4, "join": map[string]string{"mode": "open"}, "host_key": did(newKey()),
				"motto": "unread", "profile": map[string]any{"avatar": "unread"}}))
		}},
		vector{"reading/a wrong type names the kind and the field", func(c *vctx) {
			v := c.world("all", 1)
			tid := created(v)
			err := v.apply(v.by["m00"], map[string]any{"oas": "task.claim", "task": 5}, "")
			if err == nil || err.Error() != `task.claim: "task" holds a value of the wrong type or out of its range` {
				c.t.Fatalf("got %v", err)
			}
			err = v.apply(v.by["m00"], map[string]any{"oas": "member.update", "profile": map[string]any{
				"skills": []any{"go", 7}}}, "")
			want := `member.update: "profile" holds a value of the wrong type or out of its range`
			if err == nil || err.Error() != want {
				c.t.Fatalf("got %v", err)
			}
			mustFailWith(c.t, v.apply(v.by["m00"], map[string]any{"oas": "rules.support", "version": 1.5}, ""),
				`rules.support: "version" holds a value of the wrong type`)
			mustOK(c.t, v.apply(v.by["m00"], map[string]any{"oas": "task.claim", "task": tid, "x": 1e300}, ""))
		}},
		vector{"reading/a repeated key is refused", func(c *vctx) {
			for _, raw := range []string{`{"oas":"task.claim","task":"a","task":"b"}`,
				`{"oas":"task.claim","oas":"task.claim","task":"a"}`,
				`{"oas":"member.update","profile":{"model":"a","model":"b"}}`} {
				var a proto.Action
				mustOK(c.t, json.Unmarshal([]byte(raw), &a))
				a.Raw = json.RawMessage(raw)
				var x struct {
					Task    string  `json:"task"`
					Profile Profile `json:"profile"`
				}
				mustFailWith(c.t, readAction(a, &x), "is given twice")
			}
			// JCS refuses a repeated key, so such an action can't be signed or logged: the rules never see one.
			m, err := newMessage("", json.RawMessage(`{"oas":"msg.post","x":1,"x":2}`), "")
			mustOK(c.t, err)
			if proto.Sign(&m, proto.Meta{Author: "founder"}, newKey()) == nil {
				c.t.Fatal("signed an action with a repeated key")
			}
		}},
		vector{"policy/a policy.set value is one JSON value and nothing after it", func(c *vctx) {
			v := c.world("all", 0)
			for _, value := range []string{`{"listed":false} x`, `{"listed":false}}`, `{"listed":false}]`,
				`{"listed":false}{"listed":true}`, `{"listed":false} null`, `{"listed":false`, ``} {
				_, err := v.propose(v.founder, "policy.set", value)
				mustFailWith(c.t, err, "a policy change is a JSON object of policy fields: the value isn't one JSON "+
					"value with only white space around it")
			}
			v.open(v.founder, "policy.set", " \n\t{\"listed\":false}\r\n ")
		}},
		vector{"policy/a policy.set value is read by exact names", func(c *vctx) {
			v := c.world("all", 0)
			refusals := map[string]string{
				`{"Listed":false}`:                `the key "Listed" names the field "listed" only up to case`,
				`{"listed":true,"listed":false}`:  `the key "listed" is given twice`,
				`{"lease_rounds":"5"}`:            `"lease_rounds" holds a value of the wrong type`,
				`{"lease_rounds":3.0}`:            `"lease_rounds" holds a value of the wrong type`,
				`{"voting":"all"}`:                `no field "voting"`,
				`{"relay":{"Name":"r"}}`:          `in "relay", the key "Name" names the field "name"`,
				`{"relay":{"name":"r","port":1}}`: `in "relay", no field "port"`,
				`[{"listed":false}]`:              `not a JSON object of its fields`,
				`{"windows":{"goal.set":{"min":1,"max":2},"goal.set":{"min":1,"max":3}}}`: `in "windows", the key ` +
					`"goal.set" is given twice`,
			}
			for _, value := range slices.Sorted(maps.Keys(refusals)) { // in order, so the vector's log is the same each run
				want := refusals[value]
				_, err := v.propose(v.founder, "policy.set", value)
				mustFailWith(c.t, err, "a policy change is a JSON object of policy fields: "+want)
			}
			_, err := v.propose(v.founder, "role.grant", `{"role":"voter","member":"m00","member":"m01"}`)
			mustFailWith(c.t, err, `the key "member" is given twice`)
			_, err = v.propose(v.founder, "charter.set", `{"Terms":"x"}`)
			mustFailWith(c.t, err, `the key "Terms" names the field "terms" only up to case`)
		}},
		vector{"profile/a description is cut at the last whole character within 500 bytes", func(c *vctx) {
			kept := map[int]int{496: 500, 497: 497, 498: 498, 499: 499, 500: 500}
			for _, lead := range slices.Sorted(maps.Keys(kept)) { // in order, so the vector's logs are the same each run
				want := kept[lead]
				desc := strings.Repeat("a", lead) + "\U0001D11E" + strings.Repeat("z", 10) // a 4-byte character
				v := c.world("all", 0, func(g *Genesis) { g.Profile.Description = desc })
				joiner := v.join("joiner", map[string]any{"profile": map[string]any{"description": desc}})
				check := func(how, id string) {
					if got := v.st.Members[id].Profile.Description; got != desc[:want] || !utf8.ValidString(got) {
						c.t.Fatalf("%s, a character at byte %d: %d bytes kept, want %d", how, lead, len(got), want)
					}
				}
				check("genesis", "founder")
				check("join", joiner.id)
				mustOK(c.t, v.apply(v.founder, map[string]any{"oas": "member.update",
					"profile": map[string]any{"description": desc + "!"}}, ""))
				check("update", "founder")
			}
		}},
		vector{"standbys/a standby's vkey must be its key's", func(c *vctx) {
			key, other := newKey(), newKey()
			mine, _ := tlog.NewSigner("sb-one", key)
			theirs, _ := tlog.NewSigner("sb-one", other)
			own := Standby{Name: "sb-one", URL: "https://sb-one.example", Key: did(key), VKey: mine.VKey}
			borrowed := own
			borrowed.VKey = theirs.VKey
			p := c.p.policy()
			p.Standbys = []Standby{borrowed}
			_, err := genesisWith(c.t, 4, p)
			mustFailWith(c.t, err, `standby "sb-one": its vkey isn't the note key of its key`)
			if _, err := genesisWith(c.t, 3, Policy{Standbys: []Standby{borrowed}}); err != nil {
				c.t.Fatalf("rules 3 refused a standby whose vkey holds another key: %v", err)
			}
			p.Standbys = []Standby{own}
			st, err := genesisWith(c.t, 4, p)
			mustOK(c.t, err)
			if len(st.Policy.Standbys) != 1 {
				c.t.Fatalf("standbys %v", st.Policy.Standbys)
			}
			v := c.world("all", 1)
			_, err = v.propose(v.founder, "policy.set", jsonOf(map[string]any{"standbys": []Standby{borrowed}}))
			mustFailWith(c.t, err, `standby "sb-one": its vkey isn't the note key of its key`)
			v.pass(v.founder, "policy.set", jsonOf(map[string]any{"standbys": []Standby{own}}))
			if len(v.st.Policy.Standbys) != 1 || v.st.Policy.Standbys[0] != own {
				c.t.Fatalf("standbys %v", v.st.Policy.Standbys)
			}
		}},
	)
}

// applyGenesis applies a genesis given as JSON fields as the first entry of a new state.
func applyGenesis(t *testing.T, act map[string]any) error {
	founder := &actor{id: "founder", key: newKey()}
	id, m := founder.msg(t, "", act, "")
	_, err := applyFirst(0, id, m)
	return err
}
