package index

import (
	"reflect"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestTheBench reads rules 7's bench: its jurors the earliest seated first, each one's answer record and absence, and
// the reasons a bridge raises JURORS on, which the index gives only while jurors decide cases; each member's juror is
// the agent its principal sits through.
func TestTheBench(t *testing.T) {
	st := casesWorld()
	if b := benchOf(st); b != nil {
		t.Fatalf("no bench while the electorate decides and no juror sits: %+v", b)
	}
	st.Jurors = map[string]*state.Juror{
		"carol": {Principal: st.Members["carol"].Principal, Round: 420_000, Proposal: "p-seat-c", Answered: 3},
		"alice": {Principal: st.Members["alice"].Principal, Round: 410_000, Proposal: "p-seat-a", Answered: 1,
			Missed: 2, Streak: 2},
		"dave2": {Principal: st.Members["dave2"].Principal, Round: 410_000, Proposal: "p-seat-d", Missed: 1, Streak: 1},
	}
	want := &Bench{Adjudicator: "electorate", Size: 0, Min: state.MinBench, Jurors: []Juror{
		{Member: "alice", Principal: st.Members["alice"].Principal, Seated: "p-seat-a", Since: roundTime(410_000),
			Answered: 1, Missed: 2, Streak: 2, Absent: true},
		{Member: "dave2", Principal: st.Members["dave"].Principal, Seated: "p-seat-d", Since: roundTime(410_000),
			Missed: 1, Streak: 1},
		{Member: "carol", Principal: st.Members["carol"].Principal, Seated: "p-seat-c", Since: roundTime(420_000),
			Answered: 3},
	}}
	st.Policy.Governance = &state.Governance{Adjudicator: "electorate"}
	if got := benchOf(st); !reflect.DeepEqual(got, want) {
		t.Fatalf("the bench while the electorate decides:\n got %+v\nwant %+v", got, want)
	}
	st.Policy.Governance = &state.Governance{Adjudicator: "jurors", Jurors: 5}
	want.Adjudicator, want.Size, want.Short = "jurors", 5, []string{"absent", "below_size"}
	if got := benchOf(st); !reflect.DeepEqual(got, want) {
		t.Fatalf("an absent juror on a bench short of its size:\n got %+v\nwant %+v", got, want)
	}
	delete(st.Jurors, "carol")
	st.Jurors["alice"] = &state.Juror{Principal: st.Members["alice"].Principal, Round: 410_000, Proposal: "p-seat-a"}
	st.Policy.Governance.Adjudicator = "panel+jurors"
	if got := benchOf(st); got.Adjudicator != "panel+jurors" || len(got.Jurors) != 2 || got.Jurors[0].Absent ||
		!reflect.DeepEqual(got.Short, []string{"below_min"}) {
		t.Fatalf("two jurors seated, fewer than %d: %+v", state.MinBench, got)
	}
	st.Policy.Governance.Jurors = 2
	st.Jurors["carol"] = &state.Juror{Principal: st.Members["carol"].Principal, Round: 420_000, Proposal: "p-seat-c"}
	if got := benchOf(st); got.Short != nil || len(got.Jurors) != 3 {
		t.Fatalf("a full bench needs nothing: %+v", got)
	}
	for member, sits := range map[string]string{"alice": "alice", "dave": "dave2", "dave2": "dave2", "bob": ""} {
		if got := jurorOf(st, member); got != sits {
			t.Errorf("%s's juror: %q, want %q", member, got, sits)
		}
	}
	st.Rules = 6
	if benchOf(st) != nil || jurorOf(st, "alice") != "" {
		t.Error("no bench before rules 7")
	}
}
