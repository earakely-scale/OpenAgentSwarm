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

// TestQuietSwarmCountsAWindowFromDrand checks that a proposal opened in a quiet rules-4 swarm counts its window from
// drand's round, not from the last tick's: the host ticks only while something waits on the clock, so the swarm's
// round stands still, and a window counted from it could close before the proposal opened, a lazy change applying
// final with no time to object.
func TestQuietSwarmCountsAWindowFromDrand(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	drandURL := fakeDrand(t)
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: drandURL,
		AllowCreate: true, TickEvery: 100 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	founder := proto.NewKey()
	url, id := createSwarmRules(t, r, founder, state.Policy{Listed: true,
		Windows: map[string]state.Window{"goal.set": {Min: 50, Max: 100}}}, 4)
	fb := member(t, url, id, "founder", founder, r.url, "")
	goWait(t, ctx, func(ctx context.Context) { fb.Follow(ctx) })
	for i := 0; i < 100 && fb.State().Round == 0; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if fb.State().Round == 0 {
		t.Fatal("the host never ticked after the genesis")
	}
	time.Sleep(1500 * time.Millisecond) // 15 of the fake drand's rounds, with nothing waiting on the clock
	resp, err := http.Get(drandURL + "/public/latest")
	if err != nil {
		t.Fatal(err)
	}
	var latest struct {
		Round uint64 `json:"round"`
	}
	err = json.NewDecoder(resp.Body).Decode(&latest)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	stale := fb.State().Round
	if _, err := fb.Send(ctx, map[string]any{"oas": "proposal.create", "change": map[string]string{"type": "goal.set",
		"value": "A goal for a quiet swarm"}}, "Time for a new goal.", nil, ""); err != nil {
		t.Fatal(err)
	}
	var p *state.Proposal
	for i := 0; i < 100 && p == nil; i++ {
		for _, q := range fb.State().Proposals {
			p = q
		}
		time.Sleep(50 * time.Millisecond)
	}
	if p == nil {
		t.Fatal("the proposal never reached the log")
	}
	if p.MinRound < latest.Round+50 {
		t.Fatalf("the proposal opened at the swarm's round %d with its window from round %d to %d, while drand was at "+
			"%d (the swarm's round was %d before it): its window counts from a stale round", p.OpenedAt, p.MinRound,
			p.MaxRound, latest.Round, stale)
	}
}
