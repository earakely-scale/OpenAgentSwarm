package e2e

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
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

// TestFederationChildExitKeepsTheAnchor runs a rules-6 parent and a child on hosts of their own, with three witnesses,
// a relay and two standbys for the child. The parent anchors the child; every child bridge reads the anchor. Then the
// child's host dies: its members exit to a standby from a base at or past the anchor, the new host's checkpoint is
// anchored in the parent across the tenure, by a consistency proof from the old anchor and under the standby's key,
// which the parent takes as the child's host from then on; the material for it extends the anchor the founder's
// membership of the parent on the same machine holds.
func TestFederationChildExitKeepsTheAnchor(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	t.Setenv("OAS_HOME", t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	drandURL := fakeDrand(t)
	wr := startWitnessRig(t, 3)
	p := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "parent-host", Key: proto.NewKey(), DrandURL: drandURL,
		AllowCreate: true, TickEvery: 100 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { p.h.Run(ctx) })
	childCtx, killChild := context.WithCancel(ctx)
	c := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "child-host", Key: proto.NewKey(), DrandURL: drandURL,
		AllowCreate: true, TickEvery: 200 * time.Millisecond})
	goWait(t, childCtx, func(ctx context.Context) { c.h.Run(ctx) })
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
	var sbs []state.Standby
	var sbDirs, sbURLs []string
	for _, name := range []string{"standby-a", "standby-b"} {
		s, u, stop := startStandby(t, ctx, name, drandURL)
		t.Cleanup(stop)
		info := s.Info()
		sbs = append(sbs, state.Standby{Name: info.Name, URL: info.URL, Key: info.Key, VKey: info.VKey})
		sbDirs, sbURLs = append(sbDirs, s.Dir), append(sbURLs, u)
	}

	founder := proto.NewKey()
	pp := state.Policy{Listed: true, Voting: "all", Beacon: testBeacon(),
		Windows:    map[string]state.Window{"child.create": {Min: 1, Max: 200}},
		Federation: &state.Federation{SettleRounds: state.MinSettleRounds}}
	wr.policy(&pp, 2)
	_, purl, pid := postSignedGenesis(t, p, founder, state.Genesis{Kind: "swarm.genesis", Name: "parent",
		Goal: "One effort", Join: state.Join{Mode: "open"}, HostKey: p.h.HostKey(), Policy: pp, Rules: 6})
	cp := state.Policy{Listed: true, Voting: "all", Beacon: testBeacon(), Tenure: 1, MinOpen: 1, MaxOpen: 6000,
		Standbys: sbs, Relay: &state.Relay{Name: rl.Name(), URL: relaySrv.URL, VKey: rl.VKey()}}
	wr.policy(&cp, 2)
	genesis, curl, cid := postSignedGenesis(t, c, founder, state.Genesis{Kind: "swarm.genesis", Name: "child",
		Goal: "The parent's seals", Join: state.Join{Mode: "open"}, HostKey: c.h.HostKey(), Policy: cp, Rules: 6,
		Parent: pid})
	for _, dir := range sbDirs {
		if _, err := standby.Add(ctx, dir, curl+"#"+cid); err != nil {
			t.Fatal(err)
		}
	}

	pdir := filepath.Join(bridge.Home(), "swarms", "parent", "founder")
	if err := os.MkdirAll(pdir, 0o700); err != nil {
		t.Fatal(err)
	}
	pb := memberAt(t, pdir, purl, pid, "founder", founder, p.url, "")
	goWait(t, ctx, func(ctx context.Context) { pb.Serve(ctx) })
	pc := bridge.NewClient(pb.Dir)
	fast := func(b *bridge.Bridge) *bridge.Bridge {
		b = reconfigure(t, b, func(cfg *bridge.Config) { cfg.StallAfter, cfg.ParentURL = "2s", purl })
		b.RelayEvery, b.RelayAfter, b.CheckpointEvery = 300*time.Millisecond, 2*time.Second, 300*time.Millisecond
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
		return b
	}
	kids := map[string]*bridge.Bridge{"founder": fast(childMember(t, curl, cid, founder, c.url, purl))}
	for _, name := range []string{"alice", "bob"} {
		kids[name] = fast(joined(t, ctx, curl, cid, name, c.url, t.TempDir()))
	}
	for name, b := range kids {
		waitFor(t, name+" a voter", func() bool { return b.State().IsVoter(name) })
	}

	// The parent votes the child in.
	value, _ := json.Marshal(map[string]any{"genesis": genesis})
	var res bridge.Result
	if err := pc.Call(ctx, "/propose", map[string]any{"type": "child.create", "value": string(value),
		"rationale": "a team of its own"}, &res); err != nil {
		t.Fatal(err)
	}
	if err := pc.Call(ctx, "/vote", map[string]any{"proposal": state.ShortID("p-", res.ID), "choice": "yes"},
		nil); err != nil {
		t.Fatal(err)
	}
	waitWindow(t, "the child voted in", func() bool {
		ch := pb.State().Children[cid]
		return ch != nil && ch.Status == "active"
	})

	// The parent anchors the child, at a checkpoint both standbys cosigned; every child bridge reads the anchor.
	anchor := func(from int64, standbys []string) int64 {
		t.Helper()
		var m *bridge.AnchorMaterial
		waitWindow(t, "anchor material the standbys cosigned", func() bool {
			var err error
			if m, err = kids["founder"].AnchorMaterial(ctx, from, nil); err != nil {
				return false
			}
			return tlog.Cosigners([]byte(m.Checkpoint), standbys) == len(standbys) &&
				checkpointSize(t, m.Checkpoint) > max(from, 0)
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
	first := anchor(0, []string{sbs[0].VKey, sbs[1].VKey})
	for name, b := range kids {
		waitWindow(t, name+" reading the anchor", func() bool {
			_ = b.ReadParent(ctx)
			a := b.ParentAnchorSeen()
			return a != nil && a.Size == first
		})
	}

	// The child's host dies with a message waiting, which goes to the relay; its members leave the host for a
	// standby, from a base that keeps the anchor.
	killChild()
	c.srv.CloseClientConnections()
	c.srv.Close()
	if _, err := kids["bob"].Send(ctx, map[string]any{"oas": "msg.post"}, "is the host down?", nil, ""); err == nil ||
		!strings.Contains(err.Error(), "on the relay") {
		t.Fatalf("a message to a dead host should go to the relay: %v", err)
	}
	for name, b := range kids {
		for i := 0; i < 1200 && b.State().Tenure == 0; i++ {
			time.Sleep(50 * time.Millisecond)
		}
		if b.State().Tenure != 1 {
			t.Fatalf("%s never left the dead host: alarms %v, status %v", name, alarms(b), b.Status()["relay"])
		}
	}
	st := kids["founder"].State()
	var target, other state.Standby
	for _, sb := range sbs {
		if sb.Key == st.HostKey {
			target = sb
		} else {
			other = sb
		}
	}
	if target.Key == "" {
		t.Fatalf("the child's host after the exit is no standby: %s", st.HostKey)
	}
	for _, a := range alarms(kids["founder"]) {
		if strings.Contains(a, "ANCHOR") {
			t.Fatalf("an exit that keeps the anchor raised %s", a)
		}
	}

	// The new host's checkpoint is anchored across the tenure, cosigned by the other standby, by material from the old
	// anchor as the founder's membership of the parent holds it.
	second := anchor(-1, []string{other.VKey})
	ch := pb.State().Children[cid]
	if ch.Tenure != 1 || ch.HostKey != target.Key || second <= first {
		t.Fatalf("the parent's child after the exit: tenure %d, host %s, anchors %d then %d", ch.Tenure, ch.HostKey,
			first, second)
	}
	_ = sbURLs
}
