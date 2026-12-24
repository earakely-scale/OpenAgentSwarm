package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/drand"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/index"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestIndexShowsAStalledClock runs a rules-4 swarm whose host stops ticking, its tick loop ended while it still serves
// and logs. While nothing waits on the clock the index shows nothing, however long the clock stands; once a claim
// waits on it, the index shows the swarm stalled from the round its clock stopped at, and once the host ticks again,
// it shows nothing again. An index reading another beacon than the host's card names shows nothing throughout.
func TestIndexShowsAStalledClock(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	drandURL := fakeDrand(t)
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: drandURL,
		AllowCreate: true, TickEvery: 100 * time.Millisecond})
	ticking, stopTicks := context.WithCancel(ctx)
	ticked := make(chan struct{})
	go func() { defer close(ticked); r.h.Run(ticking) }()
	t.Cleanup(func() { stopTicks(); <-ticked })
	founder := proto.NewKey()
	url, id := createSwarmRules(t, r, founder, state.Policy{Listed: true}, 4)
	fb := member(t, url, id, "founder", founder, r.url, "")
	goWait(t, ctx, func(ctx context.Context) { fb.Follow(ctx) })

	x := index.New(filepath.Join(t.TempDir(), "index"), func() ([]string, error) { return []string{r.url}, nil })
	x.Refresh, x.CheckpointEvery = 300*time.Millisecond, 300*time.Millisecond
	// The fake beacon moves a round every 100 ms, so a stall of ten rounds takes a second. Its chain is the one the
	// host's card names: none, as a host on a private beacon names.
	x.Drand, x.ClockEvery, x.StallAfter = drand.New(drandURL), 200*time.Millisecond, 10*proto.RoundDuration
	goWait(t, ctx, func(ctx context.Context) { x.Run(ctx) })
	other := index.New(filepath.Join(t.TempDir(), "other"), func() ([]string, error) { return []string{r.url}, nil })
	other.Refresh, other.CheckpointEvery = x.Refresh, x.CheckpointEvery
	other.Drand, other.DrandChain, other.ClockEvery, other.StallAfter = x.Drand, proto.DrandChain, x.ClockEvery, x.StallAfter
	goWait(t, ctx, func(ctx context.Context) { other.Run(ctx) })
	summaryOf := func(x *index.Index) func() index.Summary {
		api := httptest.NewServer(x.Handler())
		t.Cleanup(api.Close)
		return func() (s index.Summary) {
			resp, err := http.Get(api.URL + "/v1/swarms/" + id)
			if err != nil {
				return s
			}
			defer resp.Body.Close()
			json.NewDecoder(resp.Body).Decode(&s)
			return s
		}
	}
	summary, otherSummary := summaryOf(x), summaryOf(other)
	waitFor(t, "the indexes to follow the swarm", func() bool { return summary().Followed && otherSummary().Followed })

	stopTicks()
	<-ticked
	time.Sleep(3 * time.Second) // thirty of the fake's rounds, three stalls
	if s := summary(); s.ClockStalledSince != "" {
		t.Fatalf("nothing waits on the clock, yet the index shows it stalled since %s", s.ClockStalledSince)
	}

	res, err := fb.Send(ctx, map[string]any{"oas": "task.create", "title": "Hold the clock", "starter": true}, "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	task := state.ShortID("t-", res.ID)
	if _, err := fb.Send(ctx, map[string]any{"oas": "task.claim", "task": task}, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	waitTask(t, fb, task, "claimed")
	stopped := fb.State().Round
	waitForWithin(t, "the index to show the clock stalled", 30*time.Second, func() bool {
		return summary().ClockStalledSince != ""
	})
	time.Sleep(time.Second) // five of the other index's looks
	if s := otherSummary(); s.Followed && s.ClockStalledSince != "" {
		t.Fatalf("an index reading quicknet shows a host on another beacon stalled since %s", s.ClockStalledSince)
	}
	// It counts from the host's last tick, or from the index's first look at the host's tenure if that came later.
	since, err := time.Parse(time.RFC3339, summary().ClockStalledSince)
	if err != nil || since.Before(proto.RoundTime(stopped)) || since.After(proto.RoundTime(fb.State().Round+100)) {
		t.Fatalf("stalled since %v (%v), but the clock stopped at round %d (%s)", since, err, stopped,
			proto.RoundTime(stopped).Format(time.RFC3339))
	}

	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	waitForWithin(t, "the index to show the clock running again", 30*time.Second, func() bool {
		return summary().ClockStalledSince == ""
	})
	if fb.State().Round <= stopped {
		t.Fatalf("the clock still stands at round %d", stopped)
	}
}
