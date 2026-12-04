package e2e

import (
	"context"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestAClaimAfterAQuietStretchKeepsItsLease leaves a swarm with nothing waiting on the clock for longer than a lease,
// then claims a task: the host ticks only while something waits on it, so the swarm's round stood still, and a lease
// counted from that round would end before the claim was made and lapse at the very next tick.
func TestAClaimAfterAQuietStretchKeepsItsLease(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: fakeDrand(t),
		AllowCreate: true, TickEvery: 100 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	founder := proto.NewKey()
	url, id := createSwarmRules(t, r, founder, state.Policy{Listed: true, Lease: 10}, 3)
	fb := member(t, url, id, "founder", founder, r.url, "")
	goWait(t, ctx, func(ctx context.Context) { fb.Follow(ctx) })
	res, err := fb.Send(ctx, map[string]any{"oas": "task.create", "title": "a task for a quiet swarm"}, "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	task := state.ShortID("t-", res.ID)
	time.Sleep(2500 * time.Millisecond) // 25 of the fake drand's rounds, more than the lease, with nothing waiting
	if _, err := fb.Send(ctx, map[string]any{"oas": "task.claim", "task": task}, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond) // several ticks, each a round of the fake drand
	if tk, _ := fb.Task(task); tk == nil || tk.Status != "claimed" {
		t.Fatalf("a claim made after a quiet stretch lapsed at once: %+v (the swarm is at round %d)", tk,
			fb.State().Round)
	}
}
