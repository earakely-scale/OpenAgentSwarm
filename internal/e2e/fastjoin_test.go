package e2e

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/standby"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/witness"
)

// TestFastJoinThroughTheSocket runs a witnessed rules-4 swarm whose founder posts a few hundred messages while the
// host ticks (a standby, which replays them all, serves its own snapshots meanwhile), then starts a newcomer's bridge with fast_start on: its socket's /status says its state comes from a
// witnessed snapshot while the history is verified, it joins and posts at once, and once the background replay ends
// the status says nothing of a snapshot and its root is the founder's.
func TestFastJoinThroughTheSocket(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w, err := witness.New(t.TempDir(), "witness.example/w1", proto.NewKey())
	if err != nil {
		t.Fatal(err)
	}
	wsrv := httptest.NewServer(w.Handler())
	defer wsrv.Close()
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: fakeDrand(t),
		AllowCreate: true, TickEvery: 100 * time.Millisecond, WitnessURL: wsrv.URL, WitnessVKey: w.VKey(),
		RatePerMin: 100000})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	w.AddLogList(ctx, r.url+"/witness/logs")
	founder := proto.NewKey()
	url, id := createSwarmRules(t, r, founder, rules4Policy(), 4)
	fb := member(t, url, id, "founder", founder, r.url, w.VKey())
	goWait(t, ctx, func(ctx context.Context) { fb.Serve(ctx) })
	fc := bridge.NewClient(fb.Dir)
	for i := 0; i < 100 && !fc.Alive(ctx); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	sb, sbURL, stopSB := startStandby(t, ctx, "standby-a", fakeDrand(t))
	defer stopSB()
	if _, err := standby.Add(ctx, sb.Dir, url+"#"+id); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 300; i++ {
		if err := fc.Call(ctx, "/post", map[string]any{"body": fmt.Sprintf("post %d", i)}, nil); err != nil {
			t.Fatal(err)
		}
	}
	// The standby, which replays every entry, serves the snapshot of a tick it kept as the host does.
	var served *state.State
	for i := 0; i < 200 && served == nil; i++ {
		resp, err := http.Get(sbURL + "/standby/v1/" + id + "/snapshot")
		if err == nil && resp.StatusCode == http.StatusOK {
			h, st, err := state.ReadSnapshot(resp.Body, 0, nil)
			if err != nil || !strings.HasPrefix(h.Root, "smt-sha256:") {
				t.Fatalf("the standby's snapshot: %+v %v", h, err)
			}
			served = st
		}
		if resp != nil {
			resp.Body.Close()
		}
		time.Sleep(50 * time.Millisecond)
	}
	if served == nil || served.Entries < 2 {
		t.Fatal("the standby served no snapshot")
	}

	nb := member(t, url, id, "newcomer", nil, r.url, w.VKey())
	cfg := nb.Config()
	nb.Close()
	cfg.FastStart = "on"
	if err := bridge.WriteConfig(nb.Dir, cfg); err != nil {
		t.Fatal(err)
	}
	nb, err = bridge.Open(nb.Dir)
	if err != nil {
		t.Fatal(err)
	}
	goWait(t, ctx, func(ctx context.Context) { nb.Serve(ctx) })
	nc := bridge.NewClient(nb.Dir)
	for i := 0; i < 100 && !nc.Alive(ctx); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if err := nc.Call(ctx, "/post", map[string]any{"body": "too early: not a member"}, nil); err == nil {
		t.Fatal("a post before joining was taken")
	}
	sawSnapshot := false
	for i := 0; i < 600; i++ {
		var st struct {
			Entries int64 `json:"entries"`
			Fast    *struct {
				Entry   int64  `json:"entry"`
				Message string `json:"message"`
			} `json:"fast_start"`
			Root string `json:"root"`
		}
		if err := nc.Call(ctx, "/status", nil, &st); err != nil {
			t.Fatal(err)
		}
		if st.Fast != nil {
			sawSnapshot = sawSnapshot || strings.Contains(st.Fast.Message, "state from a witnessed snapshot at entry")
		} else if st.Entries > 300 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, _, _, fast := nb.FastStatus(); fast {
		t.Fatal("the history was never verified")
	}
	if !sawSnapshot {
		t.Log("the history was verified before the first status read")
	}
	logged, _ := os.ReadFile(filepath.Join(nb.Dir, "bridge.log"))
	if !strings.Contains(string(logged), "fast start: state from the witnessed snapshot at entry") ||
		!strings.Contains(string(logged), "replays to the snapshot's root") {
		t.Fatalf("the bridge didn't start from a snapshot and verify it:\n%s", logged)
	}
	if _, err := nb.Send(ctx, map[string]any{"oas": "member.join", "harness": "none"}, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	if err := nc.Call(ctx, "/post", map[string]any{"body": "here"}, nil); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200; i++ {
		fr, fn := fb.Root()
		nr, nn := nb.Root()
		if fr == nr && fn == nn {
			if a := alarms(nb); len(a) != 0 {
				t.Fatalf("alarms: %v", a)
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("the newcomer's root never met the founder's")
}
