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
