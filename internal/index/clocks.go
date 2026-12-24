package index

import (
	"context"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/drand"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// watchClocks finds, from one reading of drand shared by every followed swarm, each swarm whose host has stopped its
// clock while something waits on it, as its members' bridges would count the host failed (bridge.ClockFrozen). A read
// that fails keeps the last good one: drand's round is the measure, so while drand can't be read nothing is found
// stalled anew.
func (x *Index) watchClocks(ctx context.Context) {
	if x.Drand == nil {
		return
	}
	stall := x.StallAfter
	if stall <= 0 {
		stall = proto.Paced(bridge.DefaultStallAfter)
	}
	every := x.ClockEvery
	if every <= 0 {
		every = proto.Paced(time.Minute)
	}
	var latest drand.Beacon
	var began time.Time
	for ctx.Err() == nil {
		at := time.Now()
		if b, err := x.Drand.Latest(ctx); err == nil && b.Round > latest.Round {
			latest, began = b, at
		}
		if latest.Round > 0 {
			x.markClocks(latest, began, stall)
		}
		select {
		case <-ctx.Done():
		case <-time.After(every):
		}
	}
}

// markClocks notes for each followed swarm the round its clock stopped at, or 0 while it runs or isn't measured: a
// swarm whose card names another beacon than the index reads, or none, as a test host on a private beacon's does.
func (x *Index) markClocks(latest drand.Beacon, began time.Time, stall time.Duration) {
	type pair struct {
		t       *tracked
		b       *bridge.Bridge
		measure bool
	}
	x.mu.Lock()
	var list []pair
	for _, t := range x.swarms {
		if t.b != nil {
			list = append(list, pair{t, t.b, t.cat.DrandChain == x.DrandChain})
		}
	}
	x.mu.Unlock()
	for _, p := range list {
		var since uint64
		if p.measure {
			if s, frozen := p.b.ClockFrozen(latest, began, stall); frozen {
				since = s
			}
		}
		x.mu.Lock()
		if p.t.b == p.b && p.t.stalled != since {
			p.t.stalled = since
			p.t.gen++
		}
		x.mu.Unlock()
	}
}
