package index

import (
	"reflect"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestCharterNamesWitnessKeys gives each witness's verifier key beside its name, in the same order, so a reader can
// check the host's checkpoints against the swarm's own witness rule; a swarm naming none gives none.
func TestCharterNamesWitnessKeys(t *testing.T) {
	st := &state.State{Founder: "founder", Policy: state.Policy{Voting: "earned", WitnessQuorum: 1, Witnesses: []state.Witness{
		{Name: "w1", URL: "https://w1.example", VKey: "w1+12345678+AQ"},
		{Name: "w2", URL: "https://w2.example", VKey: "w2+9abcdef0+BA"},
	}}}
	c := charterOf(st, "2026-12-01T00:00:00Z")
	if !reflect.DeepEqual(c.Witnesses, []string{"w1", "w2"}) || !reflect.DeepEqual(c.WitnessKeys, []string{"w1+12345678+AQ", "w2+9abcdef0+BA"}) || c.WitnessQuorum != 1 {
		t.Fatalf("charter witnesses: %+v", c)
	}
	if c := charterOf(&state.State{Founder: "founder"}, ""); c.WitnessKeys != nil || c.Witnesses != nil {
		t.Fatalf("a swarm naming no witnesses: %+v", c)
	}
}

// TestCharterGivesTheGovernancePolicy serves rules 7's policy.governance with its rounds as seconds, its own copy of
// the protected paths, and none for a swarm whose policy has none.
func TestCharterGivesTheGovernancePolicy(t *testing.T) {
	g := &state.Governance{Preset: "open-public", Overrides: []string{"jurors"}, Adjudicator: "jurors", Jurors: 7,
		Rule: "majority", Window: state.Window{Min: 1200, Max: 57_600}, Hold: 2, Recusal: true,
		Retract: state.Retract{K: 2, ConfirmRounds: 57_600}, Refile: &state.Refile{Max: 1, Rounds: 201_600},
		Auditors: state.Auditors{Permille: 100, WindowRounds: 86_400}, Protected: map[string][]string{"lib": {".oas/**"}}}
	c := charterOf(&state.State{Founder: "founder", Policy: state.Policy{Governance: g}}, "")
	want := &GovernancePolicy{Preset: "open-public", Overrides: []string{"jurors"}, Adjudicator: "jurors", Jurors: 7,
		Rule: "majority", Window: PolicyWindow{MinSeconds: 3600, MaxSeconds: 172_800}, Hold: 2, Recusal: true,
		Retract: PolicyRetract{K: 2, ConfirmSeconds: 172_800}, Refile: &PolicyRefile{Max: 1, Seconds: 604_800},
		Auditors: PolicyAuditors{Permille: 100, WindowSeconds: 259_200}, Protected: map[string][]string{"lib": {".oas/**"}}}
	if !reflect.DeepEqual(c.Governance, want) {
		t.Fatalf("the charter's governance is %+v, want %+v", c.Governance, want)
	}
	g.Protected["lib"][0], g.Overrides[0] = "changed", "changed"
	if c.Governance.Protected["lib"][0] != ".oas/**" || c.Governance.Overrides[0] != "jurors" {
		t.Fatalf("the charter shares the state's slices: %+v", c.Governance)
	}
	g.Refile = nil
	if c := charterOf(&state.State{Founder: "founder", Policy: state.Policy{Governance: g}}, ""); c.Governance.Refile != nil {
		t.Fatalf("a policy without a refiling cap gives %+v", c.Governance.Refile)
	}
	if c := charterOf(&state.State{Founder: "founder"}, ""); c.Governance != nil {
		t.Fatalf("a swarm on the base gives %+v", c.Governance)
	}
}
