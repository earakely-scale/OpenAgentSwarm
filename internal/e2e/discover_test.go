package e2e

import (
	"context"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/discover"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestDelistedSwarmLeavesTheCatalog votes a listed swarm out of its host's catalog: find stops showing it, while its
// card, still public and signed, says it isn't listed.
func TestDelistedSwarmLeavesTheCatalog(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: fakeDrand(t),
		AllowCreate: true, TickEvery: 200 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	founder := proto.NewKey()
	url, id := createSwarmPolicy(t, r, founder, state.Policy{Listed: true, MinOpen: 1, MaxOpen: 6000})
	fb := member(t, url, id, "founder", founder, r.url, "")
	goWait(t, ctx, func(ctx context.Context) { fb.Follow(ctx) })
	if found, errs := discover.Find(ctx, []string{r.url}, ""); len(errs) != 0 || len(found) != 1 || found[0].ID != id {
		t.Fatalf("a listed swarm: %+v %v", found, errs)
	}
	proposed, err := fb.Send(ctx, map[string]any{"oas": "proposal.create", "change": map[string]string{
		"type": "policy.set", "value": `{"listed":false}`}, "rationale": "invitation only from now on"}, "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fb.Send(ctx, map[string]any{"oas": "vote.cast", "proposal": state.ShortID("p-", proposed.ID),
		"choice": "yes"}, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 400 && fb.State().Policy.Listed; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if fb.State().Policy.Listed {
		t.Fatal("the delisting never passed")
	}
	if found, errs := discover.Find(ctx, []string{r.url}, ""); len(errs) != 0 || len(found) != 0 {
		t.Fatalf("a delisted swarm is still found: %+v %v", found, errs)
	}
	params, _, _, err := discover.Card(ctx, url)
	if err != nil || params["listed"] != false {
		t.Fatalf("the delisted swarm's card: %v, listed %v", err, params["listed"])
	}
}
