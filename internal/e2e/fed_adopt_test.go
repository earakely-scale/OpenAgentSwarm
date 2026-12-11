package e2e

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/standby"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// TestFederationAdoptsALiveSwarmAndItMovesOn runs a live rules-6 swarm with no parent and two rules-6 swarms that
// could be its parent. The live swarm votes the first its parent (parent.set), and the first adopts it (child.adopt)
// on a checkpoint of its own; the swarm's bridge reads that first anchor, pending like any other. Then the swarm votes
// the second its parent instead: its bridge reads the second from its genesis at the URL the vote named, keeps the
// first's anchor as the floor of its exits and raises it past the move, past a checkpoint from before the move that the
// first anchors after it, and reads the second's adoption; the first's anchor of a checkpoint past the move is refused,
// its state naming another parent.
func TestFederationAdoptsALiveSwarmAndItMovesOn(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	drandURL := fakeDrand(t)
	wr, wq := startWitnessRig(t, 3), startWitnessRig(t, 3)
	p := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "parent-host", Key: proto.NewKey(), DrandURL: drandURL,
		AllowCreate: true, TickEvery: 100 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { p.h.Run(ctx) })
	c := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "live-host", Key: proto.NewKey(), DrandURL: drandURL,
		AllowCreate: true, TickEvery: 200 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { c.h.Run(ctx) })
	for _, w := range append(wr.ws, wq.ws...) {
		w.AddLogList(ctx, p.url+"/witness/logs")
		w.AddLogList(ctx, c.url+"/witness/logs")
	}
	s, _, stop := startStandby(t, ctx, "live-standby", drandURL)
	t.Cleanup(stop)
	info := s.Info()
	sb := state.Standby{Name: info.Name, URL: info.URL, Key: info.Key, VKey: info.VKey}

	founder := proto.NewKey()
	parentOf := func(name string, wr *witnessRig) (string, string, *bridge.Bridge) {
		pp := state.Policy{Listed: true, Voting: "all", Beacon: testBeacon(), Tenure: 1, MinOpen: 1, MaxOpen: 6000,
			Windows:    map[string]state.Window{"child.adopt": {Min: 1, Max: 200}, "child.retire": {Min: 1, Max: 200}},
			Federation: &state.Federation{SettleRounds: state.MinSettleRounds}}
		wr.policy(&pp, 2)
		_, url, id := postSignedGenesis(t, p, founder, state.Genesis{Kind: "swarm.genesis", Name: name,
			Goal: "One effort", Join: state.Join{Mode: "open"}, HostKey: p.h.HostKey(), Policy: pp, Rules: 6})
		b := member(t, url, id, "founder", founder, p.url, "")
		b.RelayEvery, b.CheckpointEvery = 300*time.Millisecond, 300*time.Millisecond
		goWait(t, ctx, func(ctx context.Context) { b.Serve(ctx) })
		return url, id, b
	}
	purl, pid, pb := parentOf("first", wr)
	qurl, qid, qb := parentOf("second", wq) // witnessed by others: the first's keys don't check its records

	lp := state.Policy{Listed: true, Voting: "all", Beacon: testBeacon(), Tenure: 1, MinOpen: 1, MaxOpen: 6000,
		Windows: map[string]state.Window{"policy.set": {Min: 1, Max: 200}}, Standbys: []state.Standby{sb}}
	wr.policy(&lp, 2)
	_, lurl, lid := postSignedGenesis(t, c, founder, state.Genesis{Kind: "swarm.genesis", Name: "live",
		Goal: "A swarm of its own", Join: state.Join{Mode: "open"}, HostKey: c.h.HostKey(), Policy: lp, Rules: 6})
	if _, err := standby.Add(ctx, s.Dir, lurl+"#"+lid); err != nil {
		t.Fatal(err)
	}
	lb := member(t, lurl, lid, "founder", founder, c.url, "")
	lb.RelayEvery, lb.CheckpointEvery = 300*time.Millisecond, 300*time.Millisecond
	goWait(t, ctx, func(ctx context.Context) { lb.Serve(ctx) })

	pass := func(b *bridge.Bridge, kind string, value any) {
		t.Helper()
		raw, _ := json.Marshal(value)
		if v, ok := value.(string); ok { // a value that is no JSON, as child.retire's child id
			raw = []byte(v)
		}
		client := bridge.NewClient(b.Dir)
		waitFor(t, "the bridge's socket", func() bool { return client.Alive(ctx) })
		var res bridge.Result
		if err := client.Call(ctx, "/propose", map[string]any{"type": kind, "value": string(raw),
			"rationale": "a test", "force": true}, &res); err != nil {
			t.Fatalf("proposing %s: %v", kind, err)
		}
		if _, err := b.Send(ctx, map[string]any{"oas": "vote.cast", "proposal": state.ShortID("p-", res.ID),
			"choice": "yes"}, "", nil, ""); err != nil {
			t.Fatal(err)
		}
	}
	// material is the live swarm's anchor material past size from, once its state names parent and the standby has
	// cosigned it.
	material := func(from int64, parent string) *bridge.AnchorMaterial {
		t.Helper()
		var m *bridge.AnchorMaterial
		waitWindow(t, "anchor material naming "+parent, func() bool {
			var err error
			if m, err = lb.AnchorMaterial(ctx, from, nil); err != nil {
				return false
			}
			var named string
			json.Unmarshal(m.Leaves[3].Value, &named)
			return named == parent && tlog.Cosigners([]byte(m.Checkpoint), []string{sb.VKey}) == 1 &&
				checkpointSize(t, m.Checkpoint) > from
		})
		return m
	}
	adopt := func(b *bridge.Bridge, m *bridge.AnchorMaterial) int64 {
		t.Helper()
		pass(b, "child.adopt", map[string]any{"child": lid, "name": "live", "checkpoint": m.Checkpoint,
			"leaves": m.Leaves})
		waitWindow(t, "the adoption", func() bool {
			ch := b.State().Children[lid]
			return ch != nil && ch.Status == "active"
		})
		ch := b.State().Children[lid]
		if ch.Settled != nil || len(ch.Pending) != 1 || ch.Anchor.Size != checkpointSize(t, m.Checkpoint) {
			t.Fatalf("the adopted child %+v", ch)
		}
		return ch.Anchor.Size
	}
	reads := func(parent string, size int64) {
		t.Helper()
		var last error
		for end := time.Now().Add(60 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
			last = lb.ReadParent(ctx)
			if a := lb.ParentAnchorSeen(); a != nil && a.Parent == parent && a.Status == "active" && a.Size >= size {
				return
			}
		}
		t.Fatalf("the live swarm's bridge never read %s's anchor at %d: %v (holds %+v)", parent, size, last,
			lb.ParentAnchorSeen())
	}

	// The live swarm names the first its parent, and the first adopts it.
	pass(lb, "parent.set", map[string]string{"parent": pid, "parent_url": purl})
	waitWindow(t, "parent.set applied", func() bool { return lb.State().Parent == pid })
	first := adopt(pb, material(0, pid))
	reads(pid, first)
	if got := lb.Config().ParentURL; got != purl {
		t.Fatalf("the bridge reads its parent at %q, not %q", got, purl)
	}

	// It moves to the second: its bridge reads the second from its genesis, keeps the first's anchor as its floor, and
	// raises the floor past the move, past every checkpoint whose state still names the first.
	if _, err := lb.Send(ctx, map[string]any{"oas": "msg.post"}, "more of our own", nil, ""); err != nil {
		t.Fatal(err)
	}
	pre := material(first, pid) // a checkpoint from before the move, which the first can still anchor after it
	pass(lb, "parent.set", map[string]string{"parent": qid, "parent_url": qurl})
	waitWindow(t, "the second parent.set applied", func() bool { return lb.State().Parent == qid })
	moved := lb.State().Entries
	var held *bridge.ParentAnchor
	waitWindow(t, "the bridge reading the second parent", func() bool {
		lb.ReadParent(ctx)
		held = lb.ParentAnchorSeen()
		return held != nil && held.Parent == qid
	})
	if held.Size < first || lb.Config().ParentURL != qurl || held.Keys.Witnesses[0].VKey != wq.vkeys[0] ||
		held.Old == nil || held.Old.Parent != pid {
		t.Fatalf("after the move the bridge holds %+v at %s", held, lb.Config().ParentURL)
	}
	if err := bridge.NewClient(pb.Dir).Call(ctx, "/anchor", pre, nil); err != nil {
		t.Fatalf("the first parent's anchor of a checkpoint from before the move: %v", err)
	}
	waitWindow(t, "the exit floor past the move", func() bool {
		lb.ReadParent(ctx)
		a := lb.ParentAnchorSeen()
		return a.MovedAt == 0 && a.Size >= moved && a.Size >= checkpointSize(t, pre.Checkpoint)
	})
	m := material(checkpointSize(t, pre.Checkpoint), qid)
	second := adopt(qb, m)
	reads(qid, second)
	if err := bridge.NewClient(pb.Dir).Call(ctx, "/anchor", m, nil); err == nil ||
		!strings.Contains(err.Error(), "no longer names this swarm as its parent") {
		t.Fatalf("the first parent's anchor of a checkpoint past the move: %v", err)
	}

	// The first parent retires the swarm, and its bridge stops reading the first.
	pass(pb, "child.retire", lid)
	waitWindow(t, "the first parent retiring the swarm", func() bool {
		ch := pb.State().Children[lid]
		return ch != nil && ch.Status == "retired"
	})
	waitWindow(t, "the bridge done with the first parent", func() bool {
		lb.ReadParent(ctx)
		return lb.ParentAnchorSeen().Old == nil
	})
	for _, a := range alarms(lb) {
		if strings.Contains(a, "PARENT") || strings.Contains(a, "ANCHOR") {
			t.Fatalf("adoption and moving on raised %s", a)
		}
	}
}
