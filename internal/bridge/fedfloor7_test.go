package bridge

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/fed"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// floorState is a rules-7 parent whose floor asks a juror adjudicator of 3 jurors and the protected path RULES.md of
// lib, with child kid, whose newest anchor read only its audit rate, task t-1 delegated to it and task t-2 open.
func floorState() *state.State {
	st := state.New()
	st.SwarmID, st.Rules, st.Round = "oas1parent", 7, 5000
	st.Policy.Federation = &state.Federation{Floor: &state.FedFloor{Jurors: 3,
		Protected: map[string][]string{"lib": {"RULES.md"}}}}
	st.Members["ann"] = &state.Member{ID: "ann", Principal: "anon:ann"}
	st.Children = map[string]*state.Child{"oas1kid": {ID: "oas1kid", Name: "kid", Status: "active",
		Anchor:     &state.ChildAnchor{Size: 40},
		Settled:    &state.ChildAnchor{Size: 40},
		Governance: &state.ChildGovernance{Adjudicator: "electorate", AuditRate: 200}}}
	st.Tasks["t-1"] = &state.Task{ID: "t-1", Status: "delegated", Delegation: &state.Delegation{Child: "oas1kid"}}
	st.Tasks["t-2"] = &state.Task{ID: "t-2", Status: "open"}
	return st
}

// TestAParentsBridgeRefusesWhatTheFloorHolds checks the parent's side of rules 7's federation floor: its bridge
// refuses before sending a citation or delegation of a child the floor holds, and an uncite the rules would refuse,
// in the rules' words, and its governance view lists the child with what its anchored policy lacks, quoting the
// child's own words. Once the child's newest anchor reads its policy at the floor, both go through.
func TestAParentsBridgeRefusesWhatTheFloorHolds(t *testing.T) {
	st := floorState()
	ann := &Bridge{Dir: t.TempDir(), st: st, cfg: Config{Agent: "ann"}}
	for _, tc := range []struct {
		kind   string
		action map[string]any
		want   string
	}{
		{"task.cite", map[string]any{"task": "t-1"}, "oas1kid is held below this swarm's federation floor"},
		{"task.delegate", map[string]any{"task": "t-2", "child": "oas1kid"}, `has adjudicator "electorate"`},
		{"task.uncite", map[string]any{"task": "t-1"}, "task t-1 isn't accepted on a citation"},
	} {
		err := ann.refuseSendLocked(tc.kind, tc.action)
		if err == nil || !strings.HasPrefix(err.Error(), "your bridge won't send that: ") ||
			!strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: %v", tc.kind, err)
		}
	}
	v := ann.Governance().Federation
	if v == nil || v.Floor == nil || len(v.Held) != 1 || v.Held[0].Child != "oas1kid" || v.Held[0].Anchored != 40 ||
		!strings.Contains(v.Held[0].Lacks, `the protected paths "lib": "RULES.md"`) {
		t.Fatalf("the governance view's federation: %+v", v)
	}
	raw, _ := json.Marshal(ann.Governance())
	if !strings.Contains(string(raw), `"anchored_policy":{"adjudicator":"electorate"`) {
		t.Fatalf("the view shows the child's policy as %s", raw)
	}

	st.Children["oas1kid"].Governance = &state.ChildGovernance{Adjudicator: "jurors", Jurors: 3, AuditRate: 200,
		Protected: map[string][]string{"lib": {"RULES.md"}}}
	if err := ann.refuseSendLocked("task.delegate", map[string]any{"task": "t-2", "child": "oas1kid"}); err != nil {
		t.Fatal(err)
	}
	if err := ann.refuseSendLocked("task.cite", map[string]any{"task": "t-1"}); err != nil {
		t.Fatal(err)
	}
	if v := ann.Governance().Federation; v == nil || len(v.Held) != 0 {
		t.Fatalf("a child at the floor is listed held: %+v", v)
	}
	st.Policy.Federation = nil
	if v := ann.Governance().Federation; v != nil {
		t.Fatalf("no floor and no parent, yet %+v", v)
	}
}

// TestUnciteTakesTheCitedChildTasksLeaf checks the material an uncite is made from: its bridge takes the cited child
// task's leaf from it, refusing material of another child or without that leaf, naming how to make it, and a leaf that
// doesn't check against the child's settled anchor, in the rules' words, before anything is sent.
func TestUnciteTakesTheCitedChildTasksLeaf(t *testing.T) {
	st := floorState()
	st.Policy.Federation = nil
	t1 := st.Tasks["t-1"]
	t1.Status, t1.Citation = "accepted", &state.Citation{Child: "oas1kid", Task: "t-c1", Size: 40, Entry: 77}
	st.Children["oas1kid"].Settled.State = strings.Repeat("A", 43) + "="
	ann := &Bridge{Dir: t.TempDir(), st: st, cfg: Config{Agent: "ann"}}
	for _, tc := range []struct {
		task string
		m    *AnchorMaterial
		want string
	}{
		{"t-2", &AnchorMaterial{Child: "oas1kid"}, "task t-2 isn't accepted on a citation"},
		{"t-1", nil, "needs the anchor material"},
		{"t-1", &AnchorMaterial{Child: "oas1other"}, "the material is of oas1other, and t-1 was cited from oas1kid"},
		{"t-1", &AnchorMaterial{Child: "oas1kid", Tasks: []fed.Leaf{{Key: "tasks/t-c2"}}},
			"holds no leaf of the child task t-c1, which t-1 was cited on: make it in the child with oas " +
				"anchor-material t-c1"},
		{"t-1", &AnchorMaterial{Child: "oas1kid", Tasks: []fed.Leaf{{Key: "tasks/t-c1"}}},
			"your bridge won't send that: "},
	} {
		if _, _, err := ann.UnciteAction(tc.task, tc.m, ""); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s %+v: %v", tc.task, tc.m, err)
		}
	}
	if _, _, err := ann.UnciteAction("t-1", nil, "../material.json"); err == nil {
		t.Fatal("material read from outside the workspace")
	}
	st.Rules = 6
	if _, _, err := ann.UnciteAction("t-1", &AnchorMaterial{Child: "oas1kid"}, ""); err == nil ||
		!strings.Contains(err.Error(), "task.uncite is rules 7's") {
		t.Fatalf("rules 6: %v", err)
	}
}

// TestAChildsBridgeSaysWhatItsParentsFloorAsks checks the child's side: its bridge raises FLOOR while the parent's
// record of it shows its newest anchor below the parent's floor, saying what the floor asks, shows the parent's floor
// in its governance view, rules 6 included, and resolves the alarm once the record shows it at the floor, or the
// parent has no floor.
func TestAChildsBridgeSaysWhatItsParentsFloorAsks(t *testing.T) {
	st := state.New()
	st.SwarmID, st.Rules, st.Parent = "oas1kid", 6, "oas1parent"
	kid := &Bridge{Dir: t.TempDir(), st: st, cfg: Config{Agent: "ann"}}
	policy := json.RawMessage(`{"federation":{"floor":{"jurors":3,"auditors_permille":100}}}`)
	c := &state.Child{ID: "oas1kid", Status: "active", Governance: &state.ChildGovernance{AuditRate: 200}}
	kid.parentFloorLocked("oas1parent", policy, c, 812)
	open := strings.Join(kid.openAlarmsLocked(), "\n")
	if !strings.Contains(open, "FLOOR: the parent oas1parent holds this swarm below its federation floor") ||
		!strings.Contains(open, "at its checkpoint of size 812") ||
		!strings.Contains(open, "the floor asks for a juror adjudicator (jurors or panel+jurors) of at least 3 jurors") ||
		!strings.Contains(open, "auditors drawn for at least 100 per mille of accepted tasks, and it has 0") {
		t.Fatalf("the alarms: %s", open)
	}
	if v := kid.Governance().Federation; v == nil || v.Parent == nil || !v.Parent.Held || v.Parent.Size != 812 {
		t.Fatalf("the child's governance view: %+v", v)
	}
	kid.parentFloorLocked("oas1parent", policy, c, 812)
	if n := len(kid.openAlarmsLocked()); n != 1 {
		t.Fatalf("the alarm raised again: %d open", n)
	}
	c.Governance = &state.ChildGovernance{Adjudicator: "panel+jurors", Jurors: 5, AuditRate: 200, Auditors: 100}
	kid.parentFloorLocked("oas1parent", policy, c, 900)
	if open := kid.openAlarmsLocked(); len(open) != 0 {
		t.Fatalf("at the floor, yet %v", open)
	}
	if v := kid.Governance().Federation; v == nil || v.Parent == nil || v.Parent.Held || v.Parent.Lacks != "" {
		t.Fatalf("at the floor, the view: %+v", v.Parent)
	}
	c.Governance = nil
	kid.parentFloorLocked("oas1parent", policy, c, 950)
	if open := strings.Join(kid.openAlarmsLocked(), "\n"); !strings.Contains(open,
		"no anchor under rules 7 has shown its policy yet") {
		t.Fatalf("no reading: %s", open)
	}
	kid.parentFloorLocked("oas1parent", json.RawMessage(`{"federation":{"settle_rounds":30}}`), c, 990)
	if open := kid.openAlarmsLocked(); len(open) != 0 || kid.Governance().Federation != nil {
		t.Fatalf("no floor, yet %v", open)
	}
	kid.parentFloorLocked("oas1parent", policy, c, 1000)
	st.Parent = ""
	if err := kid.ReadParent(context.Background()); err != nil {
		t.Fatal(err)
	}
	if open := kid.openAlarmsLocked(); len(open) != 0 || kid.Governance().Federation != nil {
		t.Fatalf("out of the federation, yet %v", open)
	}
}
