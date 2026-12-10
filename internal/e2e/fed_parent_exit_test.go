package e2e

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
	"github.com/earakely-scale/OpenAgentSwarm/internal/standby"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// TestFederationChildFollowsItsParentsExit runs a rules-6 parent with a standby and a relay, and a child whose genesis
// names where the parent is. The parent anchors the child and the child's bridge reads the anchor. Then the parent's
// host dies and its members exit to its standby: the child's bridge follows the parent there, to the standby its
// last record of the parent named, under the keys the parent's exit hands over, and reads the parent's next anchor of
// the child from the new host.
func TestFederationChildFollowsItsParentsExit(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	drandURL := fakeDrand(t)
	wr := startWitnessRig(t, 3)
	parentCtx, killParent := context.WithCancel(ctx)
	p := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "parent-host", Key: proto.NewKey(), DrandURL: drandURL,
		AllowCreate: true, TickEvery: 100 * time.Millisecond})
	goWait(t, parentCtx, func(ctx context.Context) { p.h.Run(ctx) })
	c := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "child-host", Key: proto.NewKey(), DrandURL: drandURL,
		AllowCreate: true, TickEvery: 200 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { c.h.Run(ctx) })
	for _, w := range wr.ws {
		w.AddLogList(ctx, p.url+"/witness/logs")
		w.AddLogList(ctx, c.url+"/witness/logs")
	}
	rl, err := relay.Open(t.TempDir(), "relay-1", drandURL)
	if err != nil {
		t.Fatal(err)
	}
	relaySrv := httptest.NewServer(rl.Handler())
	t.Cleanup(relaySrv.Close)
	standbyOf := func(name string) (state.Standby, string) {
		s, _, stop := startStandby(t, ctx, name, drandURL)
		t.Cleanup(stop)
		info := s.Info()
		return state.Standby{Name: info.Name, URL: info.URL, Key: info.Key, VKey: info.VKey}, s.Dir
	}
	psb, psbDir := standbyOf("parent-standby")
	csb, csbDir := standbyOf("child-standby")

	founder := proto.NewKey()
	pp := state.Policy{Listed: true, Voting: "all", Beacon: testBeacon(), Tenure: 1, MinOpen: 1, MaxOpen: 6000,
		Windows:    map[string]state.Window{"child.create": {Min: 1, Max: 200}},
		Federation: &state.Federation{SettleRounds: state.MinSettleRounds},
		Standbys:   []state.Standby{psb}, Relay: &state.Relay{Name: rl.Name(), URL: relaySrv.URL, VKey: rl.VKey()}}
	wr.policy(&pp, 2)
	_, purl, pid := postSignedGenesis(t, p, founder, state.Genesis{Kind: "swarm.genesis", Name: "parent",
		Goal: "One effort", Join: state.Join{Mode: "open"}, HostKey: p.h.HostKey(), Policy: pp, Rules: 6})
	if _, err := standby.Add(ctx, psbDir, purl+"#"+pid); err != nil {
		t.Fatal(err)
	}
	cp := state.Policy{Listed: true, Voting: "all", Beacon: testBeacon(), Standbys: []state.Standby{csb}}
	wr.policy(&cp, 2)
	genesis, curl, cid := postSignedGenesis(t, c, founder, state.Genesis{Kind: "swarm.genesis", Name: "child",
		Goal: "The parent's seals", Join: state.Join{Mode: "open"}, HostKey: c.h.HostKey(), Policy: cp, Rules: 6,
		Parent: pid, ParentURL: purl})
	if _, err := standby.Add(ctx, csbDir, curl+"#"+cid); err != nil {
		t.Fatal(err)
	}

	fast := func(b *bridge.Bridge) *bridge.Bridge {
		b = reconfigure(t, b, func(cfg *bridge.Config) { cfg.StallAfter = "2s" })
		b.RelayEvery, b.RelayAfter, b.CheckpointEvery = 300*time.Millisecond, 2*time.Second, 300*time.Millisecond
		return b
	}
	pb := fast(member(t, purl, pid, "founder", founder, p.url, ""))
	goWait(t, ctx, func(ctx context.Context) { pb.Serve(ctx) })
	pc := bridge.NewClient(pb.Dir)
	parents := map[string]*bridge.Bridge{"founder": pb}
	for _, name := range []string{"alice", "bob"} {
		b := fast(joined(t, ctx, purl, pid, name, p.url, t.TempDir()))
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
		parents[name] = b
	}
	for name, b := range parents {
		waitFor(t, name+" a voter", func() bool { return b.State().IsVoter(name) })
	}
	cb := childMember(t, curl, cid, founder, c.url, purl)
	goWait(t, ctx, func(ctx context.Context) { cb.Follow(ctx) })

	value, _ := json.Marshal(map[string]any{"genesis": genesis})
	var res bridge.Result
	if err := pc.Call(ctx, "/propose", map[string]any{"type": "child.create", "value": string(value),
		"rationale": "a team of its own"}, &res); err != nil {
		t.Fatal(err)
	}
	for name, b := range parents {
		if _, err := b.Send(ctx, map[string]any{"oas": "vote.cast", "proposal": state.ShortID("p-", res.ID),
			"choice": "yes"}, "", nil, ""); err != nil {
			t.Fatalf("%s's vote: %v", name, err)
		}
	}
	waitWindow(t, "the child voted in", func() bool {
		ch := pb.State().Children[cid]
		return ch != nil && ch.Status == "active"
	})

	anchor := func(from int64) int64 {
		t.Helper()
		var m *bridge.AnchorMaterial
		waitWindow(t, "anchor material the standby cosigned", func() bool {
			var err error
			if m, err = cb.AnchorMaterial(ctx, from, nil); err != nil {
				return false
			}
			return tlog.Cosigners([]byte(m.Checkpoint), []string{csb.VKey}) == 1 && checkpointSize(t, m.Checkpoint) > from
		})
		if err := pc.Call(ctx, "/anchor", m, nil); err != nil {
			t.Fatal(err)
		}
		size := checkpointSize(t, m.Checkpoint)
		waitFor(t, "the anchor", func() bool {
			a := pb.State().Children[cid].Anchor
			return a != nil && a.Size == size
		})
		return size
	}
	reads := func(size int64) {
		t.Helper()
		waitWindow(t, "the child's bridge reading the anchor", func() bool {
			if err := cb.ReadParent(ctx); err != nil {
				t.Logf("reading the parent: %v", err)
			}
			a := cb.ParentAnchorSeen()
			return a != nil && a.Size == size
		})
	}
	first := anchor(0)
	reads(first)
	if hosts := cb.ParentAnchorSeen().Hosts; len(hosts) != 1 || hosts[0] != strings.TrimSuffix(psb.URL, "/")+"/s/parent" {
		t.Fatalf("the child's bridge keeps the parent's standbys as %v", hosts)
	}

	// The parent's host dies with a message waiting; its members exit to the standby.
	killParent()
	p.srv.CloseClientConnections()
	p.srv.Close()
	if _, err := parents["bob"].Send(ctx, map[string]any{"oas": "msg.post"}, "is the host down?", nil, ""); err == nil ||
		!strings.Contains(err.Error(), "on the relay") {
		t.Fatalf("a message to a dead host should go to the relay: %v", err)
	}
	for name, b := range parents {
		for i := 0; i < 1200 && b.State().Tenure == 0; i++ {
			time.Sleep(50 * time.Millisecond)
		}
		if b.State().Tenure != 1 {
			t.Fatalf("%s never left the dead host: alarms %v", name, alarms(b))
		}
	}

	// The child's bridge follows the parent to the standby, and reads its next anchor there.
	if _, err := cb.Send(ctx, map[string]any{"oas": "msg.post"}, "more seals", nil, ""); err != nil {
		t.Fatal(err)
	}
	second := anchor(first)
	reads(second)
	if got, want := cb.Config().ParentURL, strings.TrimSuffix(psb.URL, "/")+"/s/parent"; got != want {
		t.Fatalf("the child's bridge reads the parent at %s, not %s", got, want)
	}
	for _, a := range alarms(cb) {
		if strings.Contains(a, "PARENT") || strings.Contains(a, "ANCHOR") {
			t.Fatalf("following the parent's exit raised %s", a)
		}
	}
}
