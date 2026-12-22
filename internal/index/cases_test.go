package index

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// casesWorld is a rules-7 state with a challenge heard as a case, one open, one lapsed, and the case's retraction
// applied: what the governance and task pages read.
func casesWorld() *state.State {
	st := state.New()
	st.Rules, st.Round = 7, 500_000
	for i, id := range []string{"founder", "alice", "bob", "carol", "dave"} {
		st.Members[id] = &state.Member{ID: id, Principal: "anon:" + strings.Repeat(string(rune('a'+i)), 16)}
	}
	st.Members["dave2"] = &state.Member{ID: "dave2", Principal: st.Members["dave"].Principal}
	st.Tasks["t-1"] = &state.Task{ID: "t-1", Status: "open", Retractions: []state.Retraction{{Case: "p-case", Round: 400_100,
		Worker: "alice", Submission: 41}}}
	st.Tasks["t-2"] = &state.Task{ID: "t-2", Status: "accepted"}
	st.Tasks["t-3"] = &state.Task{ID: "t-3", Status: "open", Repairs: "t-1", Replay: &state.Replay{Worker: "bob",
		UntilRound: 401_000}}
	st.Challenges = map[string]*state.Challenge{
		"c-heard": {Task: "t-1", By: "bob", Evidence: []int64{40, 42}, Round: 400_000, CloseRound: 400_600,
			Confirmations: []state.Confirmation{{By: "carol", Round: 400_050}}, Status: "heard", Case: "p-case"},
		"c-open": {Task: "t-2", By: "carol", Evidence: []int64{50}, Round: 450_000, CloseRound: 450_600,
			Confirmations: []state.Confirmation{{By: "dave", Evidence: []int64{51}, Round: 450_010}, {By: "dave2",
				Round: 450_020}}, Status: "open"},
		"c-lapsed": {Task: "t-1", By: "dave", Evidence: []int64{30}, Round: 300_000, CloseRound: 300_600, Status: "lapsed"},
	}
	st.Proposals["p-case"] = &state.Proposal{ID: "p-case", Type: "task.retract", Value: "t-1", Status: "applied",
		Adjudicator: "panel+jurors", Parties: []string{st.Members["alice"].Principal, st.Members["bob"].Principal},
		Evidence: []int64{40, 42}, Recused: []string{"founder"}, Panel: &state.CasePanel{Candidates: []string{"dave"},
			Seats: 2, Round: 400_010, Window: 10, Drawn: []string{"dave", ""}, Passed: []string{"carol"}}}
	st.Proposals["p-goal"] = &state.Proposal{ID: "p-goal", Type: "goal.set", Value: "Next", Status: "open"}
	return st
}

// TestChallengesNewestFirst lists a swarm's challenges newest first, each with who stands behind it counted by
// principal, its confirmations and its case, and a task's own alone.
func TestChallengesNewestFirst(t *testing.T) {
	st := casesWorld()
	all := challengesOf(st, "", MaxChallenges)
	var ids []string
	for _, c := range all {
		ids = append(ids, c.ID)
	}
	if !reflect.DeepEqual(ids, []string{"c-open", "c-heard", "c-lapsed"}) {
		t.Fatalf("newest first: %v", ids)
	}
	open := all[0]
	if open.Task != "t-2" || open.By != "carol" || open.Status != "open" || open.Case != "" || open.Opened != roundTime(450_000) ||
		open.Closes != roundTime(450_600) || !reflect.DeepEqual(open.Evidence, []int64{50}) {
		t.Errorf("the open challenge: %+v", open)
	}
	if open.Behind != 2 {
		t.Errorf("carol, and dave twice under one principal, stand behind it as two principals: %d", open.Behind)
	}
	if want := []ChallengeConfirmation{{By: "dave", Evidence: []int64{51}, At: roundTime(450_010)},
		{By: "dave2", At: roundTime(450_020)}}; !reflect.DeepEqual(open.Confirmations, want) {
		t.Errorf("its confirmations: %+v", open.Confirmations)
	}
	if heard := all[1]; heard.Status != "heard" || heard.Case != "p-case" || heard.Behind != 2 {
		t.Errorf("the heard challenge: %+v", heard)
	}
	if lapsed := all[2]; lapsed.Behind != 1 || lapsed.Confirmations != nil {
		t.Errorf("the lapsed challenge, its challenger alone behind it: %+v", lapsed)
	}
	if one := challengesOf(st, "t-1", MaxChallenges); len(one) != 2 || one[0].ID != "c-heard" || one[1].ID != "c-lapsed" {
		t.Errorf("t-1's challenges: %+v", one)
	}
	if two := challengesOf(st, "", 2); len(two) != 2 || two[1].ID != "c-heard" {
		t.Errorf("the newest two: %+v", two)
	}
	if none := challengesOf(state.New(), "", MaxChallenges); none != nil {
		t.Errorf("a swarm with no challenges lists none, so the field is left out: %+v", none)
	}
}

// TestCaseOfAProposal reads a case's seating, parties, evidence and panel, and names the challenge that opened it; a
// proposal that isn't a case has none.
func TestCaseOfAProposal(t *testing.T) {
	st := casesWorld()
	c := caseOf(st.Proposals["p-case"], heardBy(st))
	want := &Case{Adjudicator: "panel+jurors", Parties: st.Proposals["p-case"].Parties, Evidence: []int64{40, 42},
		Challenge: "c-heard", Recused: []string{"founder"}, Panel: &CasePanel{Seats: 2, Drawn: []string{"dave", ""},
			Passed: []string{"carol"}, DrawnAt: roundTime(400_010), RedrawSeconds: 30}}
	if !reflect.DeepEqual(c, want) {
		t.Fatalf("the case:\n got %+v %+v\nwant %+v %+v", c, c.Panel, want, want.Panel)
	}
	raw, _ := json.Marshal(c)
	if strings.Contains(string(raw), "candidates") {
		t.Errorf("a panel's candidates stay in the state: %s", raw)
	}
	if c := caseOf(st.Proposals["p-goal"], heardBy(st)); c != nil {
		t.Errorf("a goal.set is no case: %+v", c)
	}
	short := &state.Proposal{ID: "p-short", Type: "member.remove", Adjudicator: "jurors", ShortBench: true, Unheard: true}
	if c := caseOf(short, nil); c == nil || !c.ShortBench || !c.Unheard || c.Challenge != "" || c.Panel != nil {
		t.Errorf("a short bench's unheard removal: %+v", c)
	}
}

// TestRetractionsOfATask lists the cases that retracted a task, oldest first, with the worker and submission each took
// back.
func TestRetractionsOfATask(t *testing.T) {
	st := casesWorld()
	if got := retractionsOf(st.Tasks["t-1"]); !reflect.DeepEqual(got, []Retraction{{Case: "p-case", At: roundTime(400_100),
		Worker: "alice", Submission: 41}}) {
		t.Errorf("t-1's retractions: %+v", got)
	}
	if got := retractionsOf(st.Tasks["t-2"]); got != nil {
		t.Errorf("a task never retracted has none: %+v", got)
	}
	if row := taskRow(st, &threadLog{}, st.Tasks["t-1"]); row.Retracted != 1 || row.Repairs != "" {
		t.Errorf("t-1's row: retracted %d, repairs %q", row.Retracted, row.Repairs)
	}
	if row := taskRow(st, &threadLog{}, st.Tasks["t-3"]); row.Retracted != 0 || row.Repairs != "t-1" {
		t.Errorf("the repair's row: retracted %d, repairs %q", row.Retracted, row.Repairs)
	}
}
