package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/index"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestIndexRunReturnsWithItsReplicasClosed stops an index following a live swarm, again and again on one folder: each
// time its Run returns, no bridge holds the swarm's replica any more, so nothing it started still writes there.
func TestIndexRunReturnsWithItsReplicasClosed(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(),
		DrandURL: fakeDrand(t), AllowCreate: true, TickEvery: 100 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	founder := proto.NewKey()
	url, id := createSwarmPolicy(t, r, founder, state.Policy{Listed: true})
	fb := member(t, url, id, "founder", founder, r.url, "")
	goWait(t, ctx, func(ctx context.Context) { fb.Follow(ctx) })

	dir := t.TempDir()
	for round := range 10 {
		x := index.New(dir, func() ([]string, error) { return []string{r.url}, nil })
		// Checkpoints back to back, so Run is stopped while one is being written.
		x.Refresh, x.CheckpointEvery = 100*time.Millisecond, time.Millisecond
		api := httptest.NewServer(x.Handler())
		rctx, stop := context.WithCancel(ctx)
		ran := make(chan struct{})
		go func() { defer close(ran); x.Run(rctx) }()
		waitFor(t, "the index to follow the swarm", func() bool {
			resp, err := http.Get(api.URL + "/v1/swarms/" + id)
			if err != nil {
				return false
			}
			defer resp.Body.Close()
			var s index.Summary
			return json.NewDecoder(resp.Body).Decode(&s) == nil && s.Followed
		})
		if _, err := fb.Send(ctx, map[string]any{"oas": "task.create", "title": "Round", "starter": true}, "", nil, ""); err != nil {
			t.Fatal(err)
		}
		time.Sleep(50 * time.Millisecond)
		folders, err := os.ReadDir(filepath.Join(dir, "swarms"))
		if err != nil || len(folders) != 1 {
			t.Fatalf("round %d: the index's swarms folder holds %d folders (%v), not the one swarm's", round, len(folders), err)
		}
		replica := filepath.Join(dir, "swarms", folders[0].Name())
		stop()
		<-ran
		held := bridge.Held(replica)
		api.Close()
		if held {
			t.Fatalf("round %d: the index's Run has returned, yet a bridge still holds its replica of the swarm", round)
		}
	}
}
