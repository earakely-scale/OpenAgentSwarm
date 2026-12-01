package bridge

import (
	"encoding/json"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestTallyHiddenWhileYoung checks that a member sees only their own vote, and none of the reasons others gave,
// until a proposal has been open its minimum time, and every vote after.
func TestTallyHiddenWhileYoung(t *testing.T) {
	st := state.New()
	st.Policy.MinOpen = 100
	st.Round = 1050
	st.Proposals["p-1"] = &state.Proposal{ID: "p-1", Type: "goal.set", Status: "open", OpenedAt: 1000,
		Votes: map[string]string{"alice": "yes", "bob": "no"}}
	st.Proposals["p-2"] = &state.Proposal{ID: "p-2", Type: "goal.set", Status: "open", OpenedAt: 900,
		Votes: map[string]string{"alice": "yes", "bob": "no"}}
	b := &Bridge{st: st, cfg: Config{Agent: "alice"}}
	vote := func(author, pid, reason string) {
		m, err := proto.NewMessage("", map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "no"}, reason)
		if err != nil {
			t.Fatal(err)
		}
		if err := proto.Sign(&m, proto.Meta{Author: author}, proto.NewKey()); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(m)
		b.entries.add(host.Entry{Index: b.entries.len(), Message: raw}, 0)
	}
	vote("bob", "p-1", "bob's reason")
	vote("alice", "p-1", "alice's reason")
	vote("bob", "p-2", "bob's old reason")

	ps := b.Proposals()
	if young := ps[0]; young.TallyHiddenUntil != 1100 || len(young.Votes) != 1 || young.Votes["alice"] != "yes" {
		t.Fatalf("a young proposal shows %v, hidden until %d", young.Votes, young.TallyHiddenUntil)
	}
	if old := ps[1]; old.TallyHiddenUntil != 0 || len(old.Votes) != 2 {
		t.Fatalf("a proposal past its minimum time shows %v, hidden until %d", old.Votes, old.TallyHiddenUntil)
	}
	if st.Proposals["p-1"].Votes["bob"] != "no" {
		t.Fatal("hiding the tally changed the live state")
	}
	raw, _ := json.Marshal(ps[0])
	var view map[string]any
	json.Unmarshal(raw, &view)
	if view["id"] != "p-1" || view["tally_hidden_until_round"] != float64(1100) {
		t.Fatalf("the view's JSON should keep the proposal's fields beside the hiding round: %s", raw)
	}

	texts := map[string]string{}
	for _, it := range b.Messages("", 10) {
		texts[it.From+" "+it.Text] = it.Kind
	}
	for _, want := range []string{"alice alice's reason", "bob bob's old reason",
		"bob (the reason shows with the tally, once the proposal has been open its minimum time)"} {
		if texts[want] != "vote.cast" {
			t.Errorf("messages lack %q: %v", want, texts)
		}
	}

	st.Round = 1100
	if ps := b.Proposals(); ps[0].TallyHiddenUntil != 0 || len(ps[0].Votes) != 2 {
		t.Fatalf("at its minimum time the tally should show: %+v", ps[0])
	}
	for _, it := range b.Messages("", 10) {
		if it.From == "bob" && it.Text != "bob's reason" && it.Text != "bob's old reason" {
			t.Errorf("bob's reason still hidden: %q", it.Text)
		}
	}
}
