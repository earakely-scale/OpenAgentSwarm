package e2e

import (
	"context"
	"encoding/json"
	"net/http"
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
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// TestFederationChildFollowsItsParentsNewWitnesses runs a rules-6 parent witnessed by three of six witnesses and a
// child whose bridge reads the parent. The parent's voters replace all three witnesses with the other three: no record
// the child's bridge reads after that carries a cosignature of the witnesses it holds, so it follows the parent only
// along the handover the parent's host logs, the first checkpoint naming the new witnesses that the old ones cosigned
// too. The child's founder's bridge, holding the old keys, reads the parent's next anchor of the child; so does a
// member who joins the child afterwards, starting from the keys of the parent's genesis.
func TestFederationChildFollowsItsParentsNewWitnesses(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	drandURL := fakeDrand(t)
	pw, cw := startWitnessRig(t, 6), startWitnessRig(t, 3)
	parentKey := proto.NewKey()
	p := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "parent-host", Key: parentKey, DrandURL: drandURL,
		AllowCreate: true, TickEvery: 100 * time.Millisecond})
	// stopParent returns once the parent's host has stopped appending, so its folder can then be copied as it is.
	parentCtx, cancelParent := context.WithCancel(ctx)
	parentDone := make(chan struct{})
	go func() { defer close(parentDone); p.h.Run(parentCtx) }()
	stopParent := func() { cancelParent(); <-parentDone }
	t.Cleanup(stopParent)
	c := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "child-host", Key: proto.NewKey(), DrandURL: drandURL,
		AllowCreate: true, TickEvery: 200 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { c.h.Run(ctx) })
	for _, w := range pw.ws {
		w.AddLogList(ctx, p.url+"/witness/logs")
	}
	for _, w := range cw.ws {
		w.AddLogList(ctx, c.url+"/witness/logs")
	}
	csb, csbDir := func() (state.Standby, string) {
		s, _, stop := startStandby(t, ctx, "child-standby", drandURL)
		t.Cleanup(stop)
		info := s.Info()
		return state.Standby{Name: info.Name, URL: info.URL, Key: info.Key, VKey: info.VKey}, s.Dir
	}()
	witnesses := func(from int) []state.Witness {
		var all state.Policy
		pw.policy(&all, 2)
		return all.Witnesses[from : from+3]
	}

	founder := proto.NewKey()
	pp := state.Policy{Listed: true, Voting: "all", Beacon: testBeacon(), Tenure: 1, MinOpen: 1, MaxOpen: 6000,
		Windows:    map[string]state.Window{"child.create": {Min: 1, Max: 200}, "policy.set": {Min: 1, Max: 200}},
		Federation: &state.Federation{SettleRounds: state.MinSettleRounds}, Witnesses: witnesses(0), WitnessQuorum: 2}
	_, purl, pid := postSignedGenesis(t, p, founder, state.Genesis{Kind: "swarm.genesis", Name: "parent",
		Goal: "One effort", Join: state.Join{Mode: "open"}, HostKey: p.h.HostKey(), Policy: pp, Rules: 6})
	cp := state.Policy{Listed: true, Voting: "all", Beacon: testBeacon(), Standbys: []state.Standby{csb}}
	cw.policy(&cp, 2)
	genesis, curl, cid := postSignedGenesis(t, c, founder, state.Genesis{Kind: "swarm.genesis", Name: "child",
		Goal: "The parent's seals", Join: state.Join{Mode: "open"}, HostKey: c.h.HostKey(), Policy: cp, Rules: 6,
		Parent: pid, ParentURL: purl})
	if _, err := standby.Add(ctx, csbDir, curl+"#"+cid); err != nil {
		t.Fatal(err)
	}

	pb := member(t, purl, pid, "founder", founder, p.url, "")
	pb.RelayEvery, pb.CheckpointEvery = 300*time.Millisecond, 300*time.Millisecond
	goWait(t, ctx, func(ctx context.Context) { pb.Serve(ctx) })
	pc := bridge.NewClient(pb.Dir)
	parents := map[string]*bridge.Bridge{"founder": pb}
	for _, name := range []string{"alice", "bob"} {
		b := joined(t, ctx, purl, pid, name, p.url, t.TempDir())
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
		parents[name] = b
	}
	for name, b := range parents {
		waitFor(t, name+" a voter", func() bool { return b.State().IsVoter(name) })
	}
	cb := childMember(t, curl, cid, founder, c.url, purl)
	goWait(t, ctx, func(ctx context.Context) { cb.Follow(ctx) })

	pass := func(kind, value string) {
		t.Helper()
		var res bridge.Result
		if err := pc.Call(ctx, "/propose", map[string]any{"type": kind, "value": value, "rationale": "a test",
			"force": true}, &res); err != nil {
			t.Fatal(err)
		}
		for name, b := range parents {
			if _, err := b.Send(ctx, map[string]any{"oas": "vote.cast", "proposal": state.ShortID("p-", res.ID),
				"choice": "yes"}, "", nil, ""); err != nil {
				t.Fatalf("%s's vote: %v", name, err)
			}
		}
	}
	value, _ := json.Marshal(map[string]any{"genesis": genesis})
	pass("child.create", string(value))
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
	reads := func(who string, b *bridge.Bridge, size int64) {
		t.Helper()
		var last error
		for end := time.Now().Add(60 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
			last = b.ReadParent(ctx)
			if a := b.ParentAnchorSeen(); a != nil && a.Size == size {
				return
			}
		}
		t.Fatalf("%s's bridge never read the anchor at %d: %v", who, size, last)
	}
	first := anchor(0)
	reads("the founder", cb, first)

	// The parent replaces its three witnesses with the other three.
	next := witnesses(3)
	value, _ = json.Marshal(map[string]any{"witnesses": next, "witness_quorum": 2})
	pass("policy.set", string(value))
	for name, b := range parents {
		waitWindow(t, name+" on the new witnesses", func() bool {
			w := b.State().Policy.Witnesses
			return len(w) == 3 && w[0].VKey == next[0].VKey
		})
	}
	// Records cosigned by the new witnesses only, for a while, before the child is anchored again.
	waitWindow(t, "the parent's checkpoints past the change", func() bool { return pb.State().Entries > first+20 })

	if _, err := cb.Send(ctx, map[string]any{"oas": "msg.post"}, "more seals", nil, ""); err != nil {
		t.Fatal(err)
	}
	second := anchor(first)
	reads("the founder", cb, second)
	if got := cb.ParentAnchorSeen().Keys.Witnesses; len(got) != 3 || got[0].VKey != next[0].VKey {
		t.Fatalf("the child's bridge holds the parent's witnesses as %v", got)
	}

	// A member who joins the child now starts from the parent's genesis.
	carol := reconfigure(t, joined(t, ctx, curl, cid, "carol", c.url, t.TempDir()), func(cfg *bridge.Config) {
		cfg.ParentURL = purl
	})
	goWait(t, ctx, func(ctx context.Context) { carol.Follow(ctx) })
	waitFor(t, "carol's replica of the child", func() bool { return carol.State().Parent == pid })
	reads("carol", carol, second)

	// The parent's host restarts without the handovers it kept, and the old witnesses are gone: it finds the handover
	// again in its log, and a member who joins the child after that follows the parent from its genesis too.
	p.lazy.set(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "the host is restarting", http.StatusServiceUnavailable)
	}))
	stopParent()
	for i := 0; i < 3; i++ {
		pw.down[i].Store(true)
	}
	again := t.TempDir()
	copyDir(t, p.dir, again)
	if err := os.Remove(filepath.Join(again, "swarms", "parent", "handovers.json")); err != nil {
		t.Fatal(err)
	}
	back, err := host.New(host.Config{Dir: again, Name: "parent-host", Key: parentKey, DrandURL: drandURL,
		AllowCreate: true, TickEvery: 100 * time.Millisecond, URL: p.url})
	if err != nil {
		t.Fatal(err)
	}
	p.lazy.set(back.Handler())
	goWait(t, ctx, func(ctx context.Context) { back.Run(ctx) })
	dave := reconfigure(t, joined(t, ctx, curl, cid, "dave", c.url, t.TempDir()), func(cfg *bridge.Config) {
		cfg.ParentURL = purl
	})
	goWait(t, ctx, func(ctx context.Context) { dave.Follow(ctx) })
	waitFor(t, "dave's replica of the child", func() bool { return dave.State().Parent == pid })
	reads("dave", dave, second)
	for _, b := range []*bridge.Bridge{cb, carol, dave} {
		for _, a := range alarms(b) {
			if strings.Contains(a, "PARENT") || strings.Contains(a, "ANCHOR") {
				t.Fatalf("following the parent's new witnesses raised %s", a)
			}
		}
	}
}
