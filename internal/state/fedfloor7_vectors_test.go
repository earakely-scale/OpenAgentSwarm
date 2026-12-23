package state

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/fed"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person/persontest"
)

// ffWorld is a rules-7 parent with fedWorld's child, whose founder, m00 and m01 bind person keys, so that its people
// set its governance and its federation floor.
type ffWorld struct {
	*fedWorld
	people *pw
}

func (c *vctx) ffWorld() *ffWorld {
	c.t.Helper()
	f := c.fedWorld(2, func(g *Genesis) { g.Rules = 7 })
	w := &pw{vw: f.vw, keys: map[string]persontest.Signer{}}
	w.bindAll(func(name string) persontest.Signer { return personKey("ff " + name) }, w.by["m00"], w.by["m01"])
	return &ffWorld{f, w}
}

// govern passes a governance.set of value, opened by the founder's person with every seat's signed yes, applied at the
// checkpoint.final after its window opens.
func (f *ffWorld) govern(value string) {
	f.t.Helper()
	pid := f.people.openSigned(f.founder, "governance.set", value)
	f.people.castSigned(pid, "yes", f.voters(pid)...)
	f.tickTo(f.p(pid).MinRound)
	f.final()
	f.want(pid, "applied")
}

// floorGov is a governance.set of small-trusted with floor, none when nil.
func floorGov(floor map[string]any) string {
	if floor == nil {
		return gov("small-trusted", nil)
	}
	return gov("small-trusted", map[string]any{"floor": floor})
}

// theFloor is the floor most vectors set: three jurors, the default audit rate, auditors at 100 per mille and lib's
// RULES.md protected.
var theFloor = map[string]any{"jurors": 3, "audit_rate_permille": 200, "auditors_permille": 100,
	"protected": map[string][]string{"lib": {"RULES.md"}}}

// childGov is a child's policy.governance with these knobs, at the floor's fields.
func childGov(adj string, jurors int, auditors uint64, protected map[string][]string, since int64) map[string]any {
	g := map[string]any{"preset": "open-public", "adjudicator": adj, "jurors": jurors, "panel": 0,
		"auditors": map[string]any{"permille": auditors, "window_rounds": 1200}, "since": since}
	if protected != nil {
		g["protected"] = protected
	}
	return g
}

// atFloor is a child governance at theFloor, since entry since.
func atFloor(since int64) map[string]any {
	return childGov(adjJurors, 3, 100, map[string][]string{"lib": {"RULES.md", "scripts/**"}}, since)
}

// childPolicy writes the child's policy leaf with extra fields over its keys' and logs an entry, so the next anchor is a
// new checkpoint.
func (f *ffWorld) childPolicy(extra map[string]any) {
	laterPolicy(f.t, f.child, extra)
	f.child.Append("policy", 1)
}

// childTaskAt writes a child task done for tid with status, its submission at the child's entry; no submission when
// entry is negative.
func (f *ffWorld) childTaskAt(ctid, status, tid string, entry int64) {
	t := map[string]any{"id": ctid, "status": status, "origin": map[string]string{"swarm": f.st.SwarmID, "task": tid}}
	if entry >= 0 {
		t["submission"] = map[string]any{"by": "worker", "entry": entry, "summary": "done"}
	}
	f.child.State.Set("tasks/"+ctid, mustCanonical(t))
	f.child.Append("task", 1)
}

func (f *ffWorld) uncite(by *actor, tid string, leaf fed.Leaf) error {
	return f.apply(by, map[string]any{"oas": "task.uncite", "task": tid, "leaf": leaf}, "")
}

// held fails unless the child is held, in words that hold each of want, or, with no want, unless it isn't.
func (f *ffWorld) held(want ...string) {
	f.t.Helper()
	err := f.st.ChildHeld(f.child.Swarm)
	if len(want) == 0 {
		if err != nil {
			f.t.Fatalf("the child is held: %v", err)
		}
		return
	}
	if err == nil {
		f.t.Fatal("the child isn't held")
	}
	for _, w := range want {
		if !strings.Contains(err.Error(), w) {
			f.t.Fatalf("the hold says %q, without %q", err, w)
		}
	}
}

// ready is an ffWorld whose child is created, at theFloor's governance since entry 1, anchored and settled, with a
// parent task delegated to it.
func (c *vctx) ready(floor map[string]any) (*ffWorld, string) {
	f := c.ffWorld()
	f.create()
	if floor != nil {
		f.govern(floorGov(floor))
	}
	f.childPolicy(map[string]any{"governance": atFloor(1)})
	mustOK(c.t, f.anchor())
	f.settle()
	tid := f.parentTask()
	mustOK(c.t, f.delegate(tid))
	return f, tid
}

func fedfloorVectors() []vector {
	return []vector{
		{"fedfloor/a governance.set sets policy.federation.floor, the people's, and nothing else does", func(c *vctx) {
			f := c.ffWorld()
			f.people.govRefused("jurors is 3 to 15",
				floorGov(map[string]any{"jurors": 2}), floorGov(map[string]any{"jurors": 16}), floorGov(map[string]any{}))
			f.people.govRefused("at most 1000", floorGov(map[string]any{"jurors": 3, "audit_rate_permille": 1001}),
				floorGov(map[string]any{"jurors": 3, "auditors_permille": 1001}))
			f.people.govRefused("protected", floorGov(map[string]any{"jurors": 3,
				"protected": map[string][]string{"lib": {"/RULES.md"}}}), floorGov(map[string]any{"jurors": 3,
				"protected": map[string][]string{"lib": {}}}))
			f.people.govRefused("only up to case", floorGov(map[string]any{"Jurors": 3}))
			f.people.govRefused("no field", floorGov(map[string]any{"jurors": 3, "adjudicator": "jurors"}))
			for _, value := range []string{
				`{"federation":{"floor":{"jurors":3}}}`,
				`{"federation":{"settle_rounds":200,"FLOOR":1}}`,
				`{"federation":{"floor":null}}`,
			} {
				_, err := f.propose(f.founder, "policy.set", value)
				mustFailWith(c.t, err, "set only by a governance.set")
			}
			mustFailWith(c.t, applyGenesis(c.t, map[string]any{"oas": "swarm.genesis", "name": "demo", "goal": "g",
				"rules": 7, "join": map[string]string{"mode": "open"}, "host_key": did(newKey()),
				"policy": map[string]any{"federation": map[string]any{"floor": map[string]any{"jurors": 3}}}}),
				"set only by a governance.set")
			if f.st.FederationFloor() != nil {
				c.t.Fatal("a floor before any governance.set")
			}
			pid := f.people.openSigned(f.founder, "governance.set", floorGov(theFloor))
			if _, ok := f.p(pid).Preconditions["policy/federation/floor"]; !ok {
				c.t.Fatalf("a governance.set's preconditions: %v", f.p(pid).Preconditions)
			}
			f.people.castSigned(pid, "yes", f.voters(pid)...)
			f.tickTo(f.p(pid).MinRound)
			f.final()
			f.want(pid, "applied")
			want := &FedFloor{Jurors: 3, AuditRate: 200, Auditors: 100, Protected: map[string][]string{"lib": {"RULES.md"}}}
			if jsonOf(f.st.FederationFloor()) != jsonOf(want) || jsonOf(f.st.Policy.Federation.Floor) != jsonOf(want) {
				c.t.Fatalf("the floor %s, want %s", jsonOf(f.st.Policy.Federation), jsonOf(want))
			}
			// The agents' federation policy changes around it, and keeps it.
			settle := f.st.federation().SettleRounds
			f.passFinal(f.founder, "policy.set", `{"federation":{"settle_rounds":300}}`)
			if fp := f.st.federation(); fp.SettleRounds != 300 || jsonOf(fp.Floor) != jsonOf(want) {
				c.t.Fatalf("after a policy.set: %s", jsonOf(fp))
			}
			f.passFinal(f.founder, "policy.set", `{"federation":{}}`)
			if fp := f.st.federation(); fp.SettleRounds != 0 || jsonOf(fp.Floor) != jsonOf(want) {
				c.t.Fatalf("after a policy.set of {}: %s", jsonOf(fp))
			}
			// A governance.set states the whole governance: one that names no floor removes it, and the federation
			// policy goes with it when nothing else is left.
			f.govern(floorGov(nil))
			if f.st.FederationFloor() != nil || f.st.Policy.Federation != nil {
				c.t.Fatalf("after a governance.set without a floor: %s", jsonOf(f.st.Policy.Federation))
			}
			_ = settle
		}},
		{"fedfloor/an anchor below the floor holds the child, and one at it lifts the hold", func(c *vctx) {
			f := c.ffWorld()
			f.create()
			f.govern(floorGov(map[string]any{"jurors": 3, "audit_rate_permille": 200, "auditors_permille": 100,
				"protected": map[string][]string{"lib": {"RULES.md", "scripts/**"}}}))
			tid := f.parentTask()
			f.held("no anchor under rules 7 has shown its policy yet")
			mustFailWith(c.t, f.delegate(tid), "held below this swarm's federation floor")
			// Anchored with no governance: below every part of the floor.
			mustOK(c.t, f.anchor())
			if g := f.st.Children[f.child.Swarm].Governance; g == nil || jsonOf(g) != `{"audit_rate_permille":200}` {
				c.t.Fatalf("the child's governance read %s", jsonOf(g))
			}
			f.held("at least 3 jurors", "no juror adjudicator", "auditors drawn for at least 100 per mille",
				`"lib": "RULES.md", "scripts/**"`)
			// Exactly at the floor: the hold lifts, and a delegation goes through.
			f.childPolicy(map[string]any{"governance": childGov(adjJurors, 3, 100,
				map[string][]string{"lib": {"scripts/**", "RULES.md"}, "app": {"x"}}, 4)})
			mustOK(c.t, f.anchor())
			f.held()
			mustOK(c.t, f.delegate(tid))
			// Each part one short holds it again; panel+jurors seats jurors too.
			for _, tc := range []struct {
				extra map[string]any
				want  string
			}{
				{map[string]any{"governance": childGov(adjPanel, 0, 100, map[string][]string{"lib": {"RULES.md",
					"scripts/**"}}, 4)}, `has adjudicator "panel"`},
				{map[string]any{"governance": childGov(adjElectorate, 3, 100, map[string][]string{"lib": {"RULES.md",
					"scripts/**"}}, 4)}, `adjudicator "electorate"`},
				{map[string]any{"governance": childGov(adjJurors, 2, 100, map[string][]string{"lib": {"RULES.md",
					"scripts/**"}}, 4)}, "its anchored policy has 2"},
				{map[string]any{"governance": childGov(adjPanelJurors, 3, 99, map[string][]string{"lib": {"RULES.md",
					"scripts/**"}}, 4)}, "and it has 99"},
				{map[string]any{"governance": atFloor(4), "audit": map[string]any{"rate_permille": 199}},
					"an audit rate of at least 200 per mille, and it has 199"},
				{map[string]any{"governance": childGov(adjJurors, 3, 100, map[string][]string{"lib": {"RULES.md"},
					"Lib": {"scripts/**"}}, 4)}, `"lib": "scripts/**", which it doesn't protect`},
				{map[string]any{"governance": map[string]any{"adjudicator": "jurors", "jurors": "3"}}, "no juror"},
				{map[string]any{"governance": atFloor(4), "audit": []int{1}}, "no juror"},
				{map[string]any{"governance": atFloor(4), "audit": map[string]any{"rate_permille": 200.5}}, "no juror"},
				{map[string]any{"governance": "jurors"}, "no juror"},
				{map[string]any{"governance": childGov(adjJurors, 3, 100, map[string][]string{"lib": nil}, 4)},
					"no juror"},
				{map[string]any{"governance": childGov(adjJurors, 3, 100, map[string][]string{"lib": {"RULES.md",
					"scripts/**"}}, -1)}, "no juror"},
				{map[string]any{"governance": map[string]any{"adjudicator": adjJurors, "jurors": 3,
					"auditors": map[string]any{"permille": 100}, "protected": map[string]any{"lib": []any{"RULES.md",
						"scripts/**", nil}}}}, "no juror"},
			} {
				f.childPolicy(tc.extra)
				mustOK(c.t, f.anchor())
				f.settle()
				f.held(tc.want)
				mustFailWith(c.t, f.delegate(f.parentTask()), "held below")
			}
			f.childPolicy(map[string]any{"governance": map[string]any{"adjudicator": adjJurors, "jurors": 3,
				"panel": nil, "since": nil, "auditors": map[string]any{"permille": 100, "window_rounds": nil},
				"protected": map[string]any{"lib": []string{"RULES.md", "scripts/**"}, "app": []string{}}},
				"audit": nil})
			mustOK(c.t, f.anchor())
			f.settle()
			f.held()
			if g := f.st.Children[f.child.Swarm].Governance; g.Since != 0 || len(g.Protected) != 1 || g.AuditRate != 200 {
				c.t.Fatalf("the child's governance read %s", jsonOf(g))
			}
			f.childPolicy(map[string]any{"governance": childGov(adjPanelJurors, 5, 1000,
				map[string][]string{"lib": {"RULES.md", "scripts/**"}}, 4), "audit": map[string]any{"rate_permille": 500}})
			mustOK(c.t, f.anchor())
			f.held()
			if g := f.st.Children[f.child.Swarm].Governance; g.Adjudicator != adjPanelJurors || g.Jurors != 5 ||
				g.AuditRate != 500 || g.Auditors != 1000 || g.Since != 4 {
				c.t.Fatalf("the child's governance read %s", jsonOf(g))
			}
		}},
		{"fedfloor/a floor raised holds a child below it at once, and a floor lowered or removed lifts the hold", func(c *vctx) {
			f, tid := c.ready(theFloor)
			f.childTaskAt("t-c000000001", "accepted", tid, f.child.Size())
			mustOK(c.t, f.anchor())
			f.settle()
			raised := map[string]any{"jurors": 5}
			f.govern(floorGov(raised))
			f.held("at least 5 jurors", "has 3")
			err := f.cite(tid, "t-c000000001")
			mustFailWith(c.t, err, "held below this swarm's federation floor")
			mustFailWith(c.t, err, "at least 5 jurors")
			mustFailWith(c.t, f.delegate(f.parentTask()), "held below")
			f.govern(floorGov(theFloor))
			f.held()
			mustOK(c.t, f.cite(tid, "t-c000000001"))
			// No floor holds no one, whatever the child's policy.
			f.govern(floorGov(raised))
			f.childPolicy(map[string]any{})
			mustOK(c.t, f.anchor())
			f.held("no juror adjudicator")
			f.govern(floorGov(nil))
			f.held()
			mustOK(c.t, f.delegate(f.parentTask()))
		}},
		{"fedfloor/under a floor a citation takes only work accepted after the child's governance stood", func(c *vctx) {
			f, tid := c.ready(nil)
			tids := []string{tid}
			for range 4 {
				t := f.parentTask()
				mustOK(c.t, f.delegate(t))
				tids = append(tids, t)
			}
			f.childPolicy(map[string]any{"governance": atFloor(10)})
			f.childTaskAt("t-c000000001", "accepted", tids[0], 10)
			f.childTaskAt("t-c000000002", "accepted", tids[1], 11)
			f.childTaskAt("t-c000000003", "accepted", tids[2], -1)
			f.child.State.Set("tasks/t-c000000004", mustCanonical(map[string]any{"id": "t-c000000004",
				"status": "accepted", "origin": map[string]string{"swarm": f.st.SwarmID, "task": tids[3]},
				"citation": map[string]any{"child": "oas1grandchild", "task": "t-g000000001", "entry": 12}}))
			f.child.State.Set("tasks/t-c000000005", mustCanonical(map[string]any{"id": "t-c000000005",
				"status": "accepted", "origin": map[string]string{"swarm": f.st.SwarmID, "task": tids[4]},
				"submission": map[string]any{"entry": "11"}}))
			f.child.Append("work", 1)
			mustOK(c.t, f.anchor())
			f.settle()
			f.govern(floorGov(theFloor))
			f.held()
			mustFailWith(c.t, f.cite(tids[0], "t-c000000001"), "has stood only since entry 10")
			mustFailWith(c.t, f.cite(tids[2], "t-c000000003"), "shows no submission or citation entry")
			mustFailWith(c.t, f.cite(tids[4], "t-c000000005"), "shows no submission or citation entry")
			mustOK(c.t, f.cite(tids[1], "t-c000000002"))
			mustOK(c.t, f.cite(tids[3], "t-c000000004"))
			// Without a floor the rules read no entry, as rules 6.
			f.govern(floorGov(nil))
			mustOK(c.t, f.cite(tids[0], "t-c000000001"))
			mustOK(c.t, f.cite(tids[2], "t-c000000003"))
		}},
		{"fedfloor/task.uncite reopens a cited task once the child's settled anchor shows it no longer accepted", func(c *vctx) {
			f, tid := c.ready(theFloor)
			mustOK(c.t, f.apply(f.founder, map[string]any{"oas": "task.create", "title": "After the seals",
				"needs": []string{tid}}, ""))
			after := ShortID("t-", f.founder.last)
			f.childTaskAt("t-c000000001", "accepted", tid, f.child.Size())
			mustOK(c.t, f.anchor())
			f.settle()
			cited := f.child.Leaves("tasks/t-c000000001")[0]
			mustFailWith(c.t, f.uncite(f.by["m01"], tid, cited), "isn't accepted on a citation")
			mustOK(c.t, f.cite(tid, "t-c000000001"))
			citation := *f.st.Tasks[tid].Citation
			// No challenge reaches a cited task.
			_, err := f.people.challenge(f.by["m00"], tid, citation.Entry)
			mustFailWith(c.t, err, "task.uncite reopens it here")
			// A task that needs it, claimed and submitted, before the child retracts its task.
			m01 := f.by["m01"]
			mustOK(c.t, f.apply(m01, map[string]any{"oas": "task.claim", "task": after}, ""))
			f.tickBy(1)
			f.tickTo(f.st.Tasks[after].Window.Close)
			mustOK(c.t, f.apply(m01, map[string]any{"oas": "task.submit", "task": after,
				"claim": f.st.Tasks[after].Claim, "summary": "done"}, ""))
			if f.st.Tasks[after].Status != "submitted" {
				c.t.Fatalf("the task that needs it is %s", f.st.Tasks[after].Status)
			}
			mustFailWith(c.t, f.uncite(m01, tid, cited), "is accepted in the state of")
			f.childTaskAt("t-c000000001", "open", tid, -1)
			mustOK(c.t, f.anchor())
			now := f.child.Leaves("tasks/t-c000000001")[0]
			mustFailWith(c.t, f.uncite(m01, tid, now), "leaf tasks/t-c000000001")
			f.settle()
			mustFailWith(c.t, f.uncite(m01, tid, f.child.Leaves("tasks/t-c000000002")[0]),
				"proves the cited child task's leaf, tasks/t-c000000001")
			bad := now
			bad.Value = mustCanonical(map[string]any{"id": "t-c000000001", "status": "accepted"})
			mustFailWith(c.t, f.uncite(m01, tid, bad), "leaf tasks/t-c000000001")
			mustOK(c.t, f.uncite(m01, tid, now))
			got := f.st.Tasks[tid]
			want := Uncite{Child: f.child.Swarm, Task: "t-c000000001", Cited: citation.Entry,
				Size: f.st.Children[f.child.Swarm].Settled.Size, Entry: f.index - 1, Round: f.st.Round}
			if got.Status != "delegated" || got.Citation != nil || got.Delegation == nil || len(got.Uncites) != 1 ||
				got.Uncites[0] != want {
				c.t.Fatalf("after the uncite: %s, want uncites [%s]", jsonOf(got), jsonOf(want))
			}
			if a := f.st.Tasks[after]; a.Status != "claimed" || a.Claimant != "m01" {
				c.t.Fatalf("the task that needs it is %s", jsonOf(a))
			}
			mustFailWith(c.t, f.uncite(m01, tid, now), "isn't accepted on a citation")
			// The child does it again, under the governance the floor saw; the parent cites it again.
			f.childTaskAt("t-c000000001", "accepted", tid, f.child.Size())
			mustOK(c.t, f.anchor())
			f.settle()
			mustOK(c.t, f.cite(tid, "t-c000000001"))
			if got := f.st.Tasks[tid]; got.Status != "accepted" || len(got.Uncites) != 1 {
				c.t.Fatalf("cited again: %s", jsonOf(got))
			}
		}},
		{"fedfloor/task.uncite takes a proof of the child task's absence, holds without a floor, and reopens a retired child's task", func(c *vctx) {
			f, tid := c.ready(nil)
			mustFailWith(c.t, f.uncite(f.founder, "t-0000000000", fed.Leaf{Key: "tasks/x"}), "no task")
			f.childTaskAt("t-c000000001", "accepted", tid, f.child.Size())
			mustOK(c.t, f.anchor())
			f.settle()
			mustOK(c.t, f.cite(tid, "t-c000000001"))
			// A later tenure's state that dropped the task proves it absent.
			f.child.State.Delete("tasks/t-c000000001")
			f.child.Append("drop", 1)
			mustOK(c.t, f.anchor())
			f.settle()
			absent := f.child.Leaves("tasks/t-c000000001")[0]
			if absent.Value != nil {
				c.t.Fatal("not an absence proof")
			}
			mustOK(c.t, f.uncite(f.by["m00"], tid, absent))
			if got := f.st.Tasks[tid]; got.Status != "delegated" {
				c.t.Fatalf("after the uncite: %s", jsonOf(got))
			}
			// Cited again, then the child is retired: an uncite reopens the task open, no longer delegated.
			f.childTaskAt("t-c000000001", "accepted", tid, f.child.Size())
			mustOK(c.t, f.anchor())
			f.settle()
			mustOK(c.t, f.cite(tid, "t-c000000001"))
			f.childTaskAt("t-c000000001", "open", tid, -1)
			mustOK(c.t, f.anchor())
			f.settle()
			f.passFinal(f.founder, "child.retire", f.child.Swarm)
			mustOK(c.t, f.uncite(f.by["m01"], tid, f.child.Leaves("tasks/t-c000000001")[0]))
			if got := f.st.Tasks[tid]; got.Status != "open" || got.Delegation != nil || len(got.Uncites) != 2 {
				c.t.Fatalf("after the uncite of a retired child's task: %s", jsonOf(got))
			}
		}},
		{"fedfloor/a task delegated before a hold waits for its lift to be cited", func(c *vctx) {
			f, tid := c.ready(theFloor)
			f.childTaskAt("t-c000000001", "accepted", tid, f.child.Size())
			f.childPolicy(map[string]any{"governance": childGov(adjElectorate, 0, 0, nil, 30)})
			mustOK(c.t, f.anchor())
			f.settle()
			if f.st.Tasks[tid].Status != "delegated" {
				c.t.Fatal("a hold took a delegation back")
			}
			mustFailWith(c.t, f.cite(tid, "t-c000000001"), "held below")
			if err := f.st.CanCite(tid); err == nil || !strings.Contains(err.Error(), "held below") {
				c.t.Fatalf("CanCite: %v", err)
			}
			// Restored by its people at entry 40: the hold lifts, and work accepted before then isn't cited.
			f.childPolicy(map[string]any{"governance": atFloor(f.child.Size())})
			mustOK(c.t, f.anchor())
			f.settle()
			f.held()
			mustFailWith(c.t, f.cite(tid, "t-c000000001"), "has stood only since entry")
			f.childTaskAt("t-c000000002", "accepted", tid, f.child.Size())
			mustOK(c.t, f.anchor())
			f.settle()
			mustOK(c.t, f.cite(tid, "t-c000000002"))
		}},
		{"fedfloor/parent.set is constitutional under rules 7: its people open it and decide it", func(c *vctx) {
			w := c.peopleWorld("all", 2)
			w.bindAll(func(name string) persontest.Signer { return personKey("ffp " + name) }, w.by["m00"], w.by["m01"])
			parent := "oas1" + strings.Repeat("b", 52)
			value := jsonOf(map[string]string{"parent": parent})
			_, err := w.propose(w.founder, "parent.set", value)
			mustFailWith(c.t, err, "a constitutional proposal opens only with its proposer's person signature")
			pid := w.openSigned(w.founder, "parent.set", value)
			p := w.p(pid)
			if p.Rule != rulePeople || p.MinRound != w.st.Round+constitutionalWindow.Min ||
				!slices.Equal(slices.Sorted(func(yield func(string) bool) {
					for k := range p.Preconditions {
						if !yield(k) {
							return
						}
					}
				}), []string{"parent"}) {
				c.t.Fatalf("parent.set opened as %s, window %d to %d, preconditions %v", p.Rule, p.MinRound,
					p.MaxRound, p.Preconditions)
			}
			mustFailWith(c.t, w.vote(w.by["m00"], pid, "yes"), "counts only with its person's signature")
			w.castSigned(pid, "yes", w.voters(pid)...)
			w.tickTo(p.MinRound)
			w.want(pid, "applied")
			if w.st.Parent != parent {
				c.t.Fatalf("parent %q", w.st.Parent)
			}
		}},
		{"fedfloor/the governance's since moves only when a knob the floor reads changes", func(c *vctx) {
			w := c.govWorld(func(name string) persontest.Signer { return personKey("ffs " + name) })
			since := func() int64 {
				if g := w.st.Policy.Governance; g != nil {
					return g.Since
				}
				return -1
			}
			w.govern(gov("small-trusted", nil))
			first := since()
			if first <= 0 || first >= w.index {
				c.t.Fatalf("since %d, entries %d", first, w.index)
			}
			for _, set := range []map[string]any{
				{"window": map[string]any{"min": 300, "max": DayRounds}},
				{"retract": map[string]any{"k": 2, "confirm_rounds": DayRounds}, "hold": 0},
				{"audit": map[string]any{}},
			} {
				w.govern(gov("small-trusted", set))
				if since() != first {
					c.t.Fatalf("%s moved since from %d to %d", jsonOf(set), first, since())
				}
			}
			last := first
			for _, set := range []map[string]any{
				{"jurors": 5, "hold": 1},
				{"jurors": 5, "hold": 1, "auditors": map[string]any{"permille": 100, "window_rounds": 1200}},
				{"jurors": 5, "hold": 1, "auditors": map[string]any{"permille": 100, "window_rounds": 1200},
					"audit": map[string]any{"rate_permille": 300}},
				{"jurors": 5, "hold": 1, "auditors": map[string]any{"permille": 100, "window_rounds": 1200},
					"audit": map[string]any{"rate_permille": 300}, "protected": map[string][]string{"lib": {"RULES.md"}}},
				{"jurors": 5, "hold": 1, "auditors": map[string]any{"permille": 100, "window_rounds": 1200},
					"audit": map[string]any{"rate_permille": 300}, "protected": map[string][]string{"lib": {"RULES.md"}},
					"adjudicator": adjPanelJurors, "panel": 7},
			} {
				w.govern(gov("small-trusted", set))
				if since() <= last {
					c.t.Fatalf("%s left since at %d", jsonOf(set), since())
				}
				last = since()
			}
			w.govern(gov("base", nil))
			if since() != -1 {
				c.t.Fatalf("the base with nothing set keeps a governance: %s", jsonOf(w.st.Policy.Governance))
			}
			w.govern(gov("research", nil))
			if since() <= last {
				c.t.Fatalf("since %d after the base", since())
			}
		}},
		{"fedfloor/child.hold is an unknown kind under rules 7 too, kept and not read", func(c *vctx) {
			f, _ := c.ready(theFloor)
			child := jsonOf(f.st.Children[f.child.Swarm])
			mustOK(c.t, f.apply(f.by["m00"], map[string]any{"oas": "child.hold", "child": f.child.Swarm}, ""))
			if jsonOf(f.st.Children[f.child.Swarm]) != child {
				c.t.Fatal("child.hold changed the child")
			}
			_, err := f.propose(f.founder, "child.hold", f.child.Swarm)
			mustFailWith(c.t, err, "not supported")
		}},
	}
}

func TestFedFloor7Vectors(t *testing.T) {
	vs := fedfloorVectors()
	for _, p := range profiles() {
		if raceEnabled && p.name != "default" {
			continue
		}
		t.Run(p.name, func(t *testing.T) {
			for _, v := range vs {
				t.Run(v.name, func(t *testing.T) { v.run(&vctx{t: t, p: p}) })
			}
		})
	}
}

// TestFedFloor7InPlaceMatchesCopies is TestPeople7InPlaceMatchesCopies for the federation floor's vectors: a write
// fedfloor7.go makes to a child's governance, a task's uncites or the floor in place shows as a root that differs.
func TestFedFloor7InPlaceMatchesCopies(t *testing.T) {
	if raceEnabled {
		t.Skip("the state machine is single-threaded: CI's property step runs this without -race")
	}
	inPlaceMatchesCopies(t, fedfloorVectors)
}

// TestFedFloor7Snapshots is TestRetract7Snapshots for the federation floor's vectors, so a child's governance, the
// floor and a task's uncites come back from their leaves.
func TestFedFloor7Snapshots(t *testing.T) {
	if raceEnabled {
		t.Skip("the state machine is single-threaded: CI's property step runs this without -race")
	}
	started, held := vectorSnapshots(t, fedfloorVectors, func(st *State) bool {
		for _, task := range st.Tasks {
			if len(task.Uncites) > 0 {
				return true
			}
		}
		return false
	})
	if held == 0 {
		t.Fatal("no snapshot held an uncite")
	}
	t.Logf("%d snapshots, %d with an uncite", started, held)
}

// TestFedFloor7ReadsSayWhatTheRulesRefuse checks CanCite, CanUncite and ChildHeld against what task.cite, task.uncite
// and task.delegate refuse.
func TestFedFloor7ReadsSayWhatTheRulesRefuse(t *testing.T) {
	c := &vctx{t: t, p: profiles()[0]}
	f, tid := c.ready(theFloor)
	other := f.parentTask()
	leaf := func(ctid string) fed.Leaf { return f.child.Leaves("tasks/" + ctid)[0] }
	check := func() {
		t.Helper()
		for _, task := range []string{tid, other, "t-0000000000"} {
			if err := f.st.CanCite(task); err != nil {
				sameRefusal(t, err, f.apply(f.founder, map[string]any{"oas": "task.cite", "task": task,
					"child_task": "t-c000000001", "leaf": leaf("t-c000000001")}, ""))
			}
			if err := f.st.CanUncite(task); err != nil {
				sameRefusal(t, err, f.uncite(f.by["m00"], task, leaf("t-c000000001")))
			}
			for _, l := range []fed.Leaf{leaf("t-c000000001"), leaf("t-c000000002")} {
				if err := f.st.CheckUncite(task, l); err != nil {
					sameRefusal(t, err, f.uncite(f.by["m00"], task, l))
				}
			}
		}
		if err := f.st.ChildHeld(f.child.Swarm); err != nil {
			sameRefusal(t, err, f.delegate(other))
		}
	}
	check()
	f.childTaskAt("t-c000000001", "accepted", tid, f.child.Size())
	mustOK(t, f.anchor())
	f.settle()
	f.govern(floorGov(map[string]any{"jurors": 7}))
	check()
	f.govern(floorGov(theFloor))
	check()
	if f.st.CanCite(tid) != nil {
		t.Fatal(f.st.CanCite(tid))
	}
	mustOK(t, f.cite(tid, "t-c000000001"))
	check()
	if f.st.CanUncite(tid) != nil {
		t.Fatal(f.st.CanUncite(tid))
	}
	f.childTaskAt("t-c000000001", "open", tid, -1)
	check()
	mustOK(t, f.anchor())
	check()
	f.settle()
	check()
	if err := f.st.CheckUncite(tid, leaf("t-c000000001")); err != nil {
		t.Fatal(err)
	}
	mustOK(t, f.uncite(f.by["m00"], tid, leaf("t-c000000001")))
	check()
	for _, rules := range []int{6} {
		g := c.fedWorld(2, func(gen *Genesis) { gen.Rules = rules })
		if err := g.st.CanUncite("t-0000000000"); err == nil {
			t.Fatalf("rules %d: CanUncite", rules)
		}
		if g.st.FederationFloor() != nil {
			t.Fatalf("rules %d has a floor", rules)
		}
	}
	_ = fmt.Sprint
}
