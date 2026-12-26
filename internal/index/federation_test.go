package index

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/fed"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestFederationOf: a rules-7 parent with a floor lists its children active first, newest first, then forked and
// retired; an active child whose anchored governance meets the floor isn't held, one no anchor under rules 7 has read
// is, in the rules' words, and a forked one is never said to be; the policy's defaults are resolved; the delegated,
// cited and uncited tasks are listed newest first, a reopened task's delegation left out, each counted on its child;
// a forked child's newest anchor that never settled is dropped, with no settling round; links name a followed swarm,
// and say it is mutual only when its own state holds the link from its side and the parent hasn't retired the child.
func TestFederationOf(t *testing.T) {
	jurors := &state.ChildGovernance{Adjudicator: "jurors", Jurors: 7, AuditRate: 200}
	anchor := &state.ChildAnchor{Size: 40, Root: "r40", State: "s40", Entry: 30, Round: 300, Settles: 1500}
	st := &state.State{SwarmID: "oasparent", Rules: 7, Round: 2000, Entries: 120, Parent: "oasgrand",
		Policy: state.Policy{Federation: &state.Federation{MaxChildren: 10, Floor: &state.FedFloor{Jurors: 5}}},
		Children: map[string]*state.Child{
			"oasfit":    {ID: "oasfit", Name: "fit", Status: "active", CreatedRound: 100, Governance: jurors, Anchor: anchor, Settled: anchor},
			"oasunread": {ID: "oasunread", Name: "unread", Status: "active", CreatedRound: 200, Pending: []state.ChildAnchor{*anchor}},
			"oasforked": {ID: "oasforked", Name: "forked", Status: "forked", CreatedRound: 300, Fork: &state.ChildFork{Size: 9, Entry: 50},
				Anchor: &state.ChildAnchor{Size: 45, Entry: 45, Round: 450, Settles: 1650}, Settled: anchor},
			"oasretired": {ID: "oasretired", Name: "retired", Status: "retired", CreatedRound: 400},
		},
		Tasks: map[string]*state.Task{
			"t-del":   {ID: "t-del", Title: "Delegated", Status: "delegated", Delegation: &state.Delegation{Child: "oasfit", Entry: 60, Round: 600}},
			"t-del2":  {ID: "t-del2", Title: "Delegated later", Status: "delegated", Delegation: &state.Delegation{Child: "oasunread", Entry: 70, Round: 700}},
			"t-back":  {ID: "t-back", Title: "Taken back", Status: "open", Delegation: &state.Delegation{Child: "oasfit", Entry: 20}},
			"t-cited": {ID: "t-cited", Title: "Cited", Status: "accepted", Citation: &state.Citation{Child: "oasfit", Task: "t-c1", Size: 40, Entry: 80}},
			"t-uncited": {ID: "t-uncited", Title: "Uncited", Status: "delegated", Delegation: &state.Delegation{Child: "oasfit", Entry: 95, Round: 950},
				Uncites: []state.Uncite{{Child: "oasfit", Task: "t-c2", Cited: 85, Size: 40, Entry: 90, Round: 900},
					{Child: "oasfit", Task: "t-c3", Cited: 91, Size: 40, Entry: 93, Round: 930}}},
		},
	}
	st.Children["oasfit"].Keys = fed.Keys{Tenure: 2, WitnessQuorum: 2, Witnesses: []fed.Witness{{Name: "w1"}, {Name: "w2"}},
		Standbys: []fed.Standby{{Name: "sb"}}}
	followed := map[string]bool{"oasfit": true, "oasgrand": true}
	link := func(id string) FedSwarm { return FedSwarm{ID: id, Followed: followed[id]} }
	v := federationOf(st, &threadLog{}, link)

	var order []string
	for _, c := range v.Children {
		order = append(order, c.Swarm.ID)
	}
	if want := []string{"oasunread", "oasfit", "oasforked", "oasretired"}; !slices.Equal(order, want) {
		t.Fatalf("children in order %v; want %v", order, want)
	}
	byID := map[string]FedChild{}
	for _, c := range v.Children {
		byID[c.Swarm.ID] = c
	}
	if h := byID["oasfit"].Held; h != "" {
		t.Errorf("a child at the floor is held: %s", h)
	}
	if h := byID["oasunread"].Held; !strings.Contains(h, "no anchor under rules 7 has shown its policy yet") ||
		!strings.Contains(h, "unread") {
		t.Errorf("a child no anchor under rules 7 has read is held as %q", h)
	}
	if byID["oasforked"].Held != "" || byID["oasretired"].Held != "" {
		t.Errorf("a forked or retired child is said to be held: %q, %q", byID["oasforked"].Held, byID["oasretired"].Held)
	}
	fit := byID["oasfit"]
	if !fit.Swarm.Followed || byID["oasunread"].Swarm.Followed || fit.Tenure != 2 || fit.Quorum != 2 ||
		!slices.Equal(fit.Witnesses, []string{"w1", "w2"}) || !slices.Equal(fit.Standbys, []string{"sb"}) ||
		fit.Settled == nil || fit.Settled.Settles != 1500 || fit.Settled.SettlesAt == "" || fit.Delegated != 2 || fit.Cited != 1 {
		t.Errorf("the fit child reads %+v", fit)
	}
	if u := byID["oasunread"]; len(u.Pending) != 1 || u.Anchor != nil || u.Settled != nil || u.Delegated != 1 {
		t.Errorf("the unread child reads %+v", u)
	}
	if f := byID["oasforked"]; f.Fork == nil || f.Fork.Size != 9 || f.Fork.Entry != 50 {
		t.Errorf("the forked child's fork is %+v", f.Fork)
	}
	if a := byID["oasforked"].Anchor; a == nil || !a.Dropped || a.Settles != 0 || a.SettlesAt != "" || a.Size != 45 {
		t.Errorf("the forked child's unsettled newest anchor reads %+v; want dropped, never settling", a)
	}
	if a := fit.Anchor; a == nil || a.Dropped || a.Settles != 1500 {
		t.Errorf("the fit child's settled newest anchor reads %+v", a)
	}
	if p := v.Policy; p == nil || p.SettleRounds != state.DefaultSettleRounds || p.AnchorStandbys != 1 ||
		p.PendingAnchors != state.DefaultPendingAnchors || p.MaxChildren != 10 || p.Floor == nil || p.Floor.Jurors != 5 {
		t.Errorf("the policy reads %+v", v.Policy)
	}
	var del []string
	for _, d := range v.Delegated {
		del = append(del, d.Task)
	}
	if want := []string{"t-uncited", "t-del2", "t-del"}; !slices.Equal(del, want) || v.Delegated[2].At == "" {
		t.Errorf("delegated %v (the last at %q); want %v, timed", del, v.Delegated[2].At, want)
	}
	if len(v.Cited) != 1 || v.Cited[0].ChildTask != "t-c1" || v.Cited[0].Size != 40 {
		t.Errorf("cited %+v", v.Cited)
	}
	if len(v.Uncited) != 2 || v.Uncited[0].ChildTask != "t-c3" || v.Uncited[1].ChildTask != "t-c2" ||
		v.Uncited[0].Cited != 91 || v.Uncited[0].At == "" {
		t.Errorf("uncited %+v; want t-c3 then t-c2, timed", v.Uncited)
	}
	if v.Parent == nil || v.Parent.ID != "oasgrand" || !v.Parent.Followed || v.Parent.Mutual {
		t.Fatalf("the parent reads %+v before its state is read", v.Parent)
	}

	others := map[string]*state.State{
		"oasgrand":   {SwarmID: "oasgrand", Entries: 900, Children: map[string]*state.Child{"oasparent": {ID: "oasparent", Status: "active"}}},
		"oasfit":     {SwarmID: "oasfit", Entries: 55, Parent: "oasparent"},
		"oasretired": {SwarmID: "oasretired", Entries: 7, Parent: "oasparent"},
	}
	linkSides(&v, func(id string) *state.State { return others[id] })
	if !v.Parent.Mutual || v.Parent.Status != "active" || v.Parent.Entries != 900 {
		t.Errorf("the parent that lists this swarm reads %+v", v.Parent)
	}
	if c := v.Children[3]; c.Swarm.ID != "oasretired" || c.Swarm.Mutual || c.Swarm.Entries != 7 {
		t.Errorf("a retired child that still names this swarm reads %+v; want not mutual", c.Swarm)
	}
	if c := v.Children[1]; !c.Swarm.Mutual || c.Swarm.Entries != 55 {
		t.Errorf("the child that names this swarm reads %+v", c.Swarm)
	}
	others["oasgrand"].Children["oasparent"].Status = "retired"
	v = federationOf(st, &threadLog{}, link)
	linkSides(&v, func(id string) *state.State { return others[id] })
	if v.Parent.Mutual || v.Parent.Status != "retired" {
		t.Errorf("a parent that retired this swarm reads %+v; want not mutual, retired", v.Parent)
	}
	others["oasfit"].Parent = "oaselsewhere"
	delete(others["oasgrand"].Children, "oasparent")
	v = federationOf(st, &threadLog{}, link)
	linkSides(&v, func(id string) *state.State { return others[id] })
	if v.Parent.Mutual || v.Parent.Status != "" || v.Children[1].Swarm.Mutual {
		t.Errorf("one-sided links read as mutual: parent %+v, child %+v", v.Parent, v.Children[1].Swarm)
	}

	st.Rules = 5
	if v := federationOf(st, &threadLog{}, link); v.Policy != nil || len(v.Children) != 0 || len(v.Delegated) != 0 {
		t.Errorf("a swarm before rules 6 reads %+v", v)
	}
}

// TestFederationBounds: past MaxFedTasks the newest are kept and the rest counted.
func TestFederationBounds(t *testing.T) {
	st := &state.State{SwarmID: "oasp", Rules: 6, Tasks: map[string]*state.Task{}}
	for i := range MaxFedTasks + 3 {
		id := "t-" + strconv.Itoa(i)
		st.Tasks[id] = &state.Task{ID: id, Status: "delegated", Delegation: &state.Delegation{Child: "oasc", Entry: int64(i)}}
	}
	v := federationOf(st, &threadLog{}, func(id string) FedSwarm { return FedSwarm{ID: id} })
	if len(v.Delegated) != MaxFedTasks || v.More != 3 || v.Delegated[0].Entry != int64(MaxFedTasks+2) {
		t.Fatalf("%d delegated, %d more, the first at entry %d", len(v.Delegated), v.More, v.Delegated[0].Entry)
	}
}

func TestCheckAnchors(t *testing.T) {
	anchor := func(size int64, root string) *FedAnchor { return &FedAnchor{Size: size, Root: root} }
	v := FederationView{Children: []FedChild{
		{Swarm: FedSwarm{ID: "oasfollowed"}, Anchor: anchor(30, "r30"), Settled: anchor(20, "other"),
			Pending: []FedAnchor{*anchor(30, "r30"), *anchor(90, "r90")}},
		{Swarm: FedSwarm{ID: "oasforked"}, Anchor: &FedAnchor{Size: 25, Root: "r25", Dropped: true}, Settled: anchor(10, "r10")},
		{Swarm: FedSwarm{ID: "oasunfollowed"}, Anchor: anchor(30, "r30")},
	}}
	held := func(size int64) (string, bool) {
		if size > 50 {
			return "", false
		}
		return "r" + strconv.FormatInt(size, 10), true
	}
	checkAnchors(&v, func(id string) func(int64) (string, bool) {
		if id == "oasunfollowed" {
			return nil
		}
		return held
	})
	c := v.Children
	for _, x := range []struct {
		name string
		a    *FedAnchor
		want string
	}{
		{"a newest anchor the child's log holds", c[0].Anchor, "matches"},
		{"a settled anchor whose root differs", c[0].Settled, "differs"},
		{"a pending anchor the log holds", &c[0].Pending[0], "matches"},
		{"a pending anchor past what the index holds", &c[0].Pending[1], "unchecked"},
		{"a dropped anchor", c[1].Anchor, ""},
		{"a forked child's settled anchor", c[1].Settled, "matches"},
		{"an anchor of a child the index doesn't follow", c[2].Anchor, ""},
	} {
		if x.a.Log != x.want {
			t.Errorf("%s: log %q, want %q", x.name, x.a.Log, x.want)
		}
	}
}
