//go:build faults

package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestChaosFederationNoFinalHandsNothingOver: a rules-6 host whose keys no checkpoint of its own can hand over from
// the last handover's (as after an exit to a standby those keys don't name) logs no checkpoint.final for it. It used to
// log one every tick, none of them a handover.
func TestChaosFederationNoFinalHandsNothingOver(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	drandURL := fakeDrand(t)
	wr := startWitnessRig(t, 3)
	p := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "parent-host", Key: proto.NewKey(), DrandURL: drandURL,
		AllowCreate: true, TickEvery: 100 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { p.h.Run(ctx) })
	for _, w := range wr.ws {
		w.AddLogList(ctx, p.url+"/witness/logs")
	}
	pp := state.Policy{Listed: true, Voting: "all", Beacon: testBeacon(), Tenure: 1, MinOpen: 1, MaxOpen: 6000}
	wr.policy(&pp, 2)
	_, purl, _ := postSignedGenesis(t, p, proto.NewKey(), state.Genesis{Kind: "swarm.genesis", Name: "parent",
		Goal: "One effort", Join: state.Join{Mode: "open"}, HostKey: p.h.HostKey(), Policy: pp, Rules: 6})
	time.Sleep(time.Second) // the host reads its handovers in the background
	p.h.FaultSwarm("parent").ForgetHandovers()
	before := len(finals(t, purl))
	time.Sleep(2 * time.Second) // twenty ticks
	if after := len(finals(t, purl)); after != before {
		t.Fatalf("the host logged %d checkpoint.final entries that hand nothing over", after-before)
	}
}

// finals are the indexes of a swarm's checkpoint.final entries.
func finals(t *testing.T, swarmURL string) []int64 {
	t.Helper()
	var out []int64
	resp, err := http.Get(swarmURL + "/entries?from=0")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var entries []host.Entry
	if err := json.NewDecoder(resp.Body).Decode(&entries); err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		var m proto.Message
		if json.Unmarshal(e.Message, &m) == nil {
			if a, ok := m.Action(); ok && a.Kind == "checkpoint.final" {
				out = append(out, e.Index)
			}
		}
	}
	return out
}
