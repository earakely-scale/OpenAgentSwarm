package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// TestFederationChildPostsForkEvidence has the child's host and two of its three witnesses sign a checkpoint of
// another history than the one the host serves its members, and the parent anchor it. The child's bridge, reading the
// parent's record, finds the anchored root isn't its history's, raises ANCHOR, builds the fork evidence from the
// anchored checkpoint and its own final one, and posts it through its founder's membership of the parent on the same
// machine: the parent freezes the child.
func TestFederationChildPostsForkEvidence(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	home := t.TempDir()
	t.Setenv("OAS_HOME", home)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	drandURL := fakeDrand(t)
	wr := startWitnessRig(t, 3)
	p := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "parent-host", Key: proto.NewKey(), DrandURL: drandURL,
		AllowCreate: true, TickEvery: 100 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { p.h.Run(ctx) })
	childKey := proto.NewKey()
	c := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "child-host", Key: childKey, DrandURL: drandURL,
		AllowCreate: true, TickEvery: 200 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { c.h.Run(ctx) })
	for _, w := range wr.ws {
		w.AddLogList(ctx, p.url+"/witness/logs")
		w.AddLogList(ctx, c.url+"/witness/logs")
	}

	founder := proto.NewKey()
	none := 0
	pp := state.Policy{Listed: true, Voting: "all", Beacon: testBeacon(),
		Windows:    map[string]state.Window{"child.create": {Min: 1, Max: 200}},
		Federation: &state.Federation{SettleRounds: state.MinSettleRounds, AnchorStandbys: &none}}
	wr.policy(&pp, 2)
	_, purl, pid := postSignedGenesis(t, p, founder, state.Genesis{Kind: "swarm.genesis", Name: "parent",
		Goal: "One effort", Join: state.Join{Mode: "open"}, HostKey: p.h.HostKey(), Policy: pp, Rules: 6})
	cp := state.Policy{Listed: true, Voting: "all", Beacon: testBeacon()}
	wr.policy(&cp, 2)
	genesis, curl, cid := postSignedGenesis(t, c, founder, state.Genesis{Kind: "swarm.genesis", Name: "child",
		Goal: "The parent's seals", Join: state.Join{Mode: "open"}, HostKey: c.h.HostKey(), Policy: cp, Rules: 6,
		Parent: pid, ParentURL: purl})

	// The founder's membership of the parent is on this machine, where the child's bridge finds it, in its own folder:
	// a bridge's socket under /tmp is named by the folder's path, so a link to it elsewhere wouldn't reach it.
	pdir := filepath.Join(home, "swarms", "parent", "founder")
	if err := os.MkdirAll(pdir, 0o700); err != nil {
		t.Fatal(err)
	}
	pb := memberAt(t, pdir, purl, pid, "founder", founder, p.url, "")
	goWait(t, ctx, func(ctx context.Context) { pb.Serve(ctx) })
	pc := bridge.NewClient(pb.Dir)
	cb := childMember(t, curl, cid, founder, c.url, purl)
	cb.CheckpointEvery = 300 * time.Millisecond
	goWait(t, ctx, func(ctx context.Context) { cb.Follow(ctx) })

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

	// The child's log grows past a few entries, every one of them final.
	for _, text := range []string{"one", "two", "three"} {
		if _, err := cb.Send(ctx, map[string]any{"oas": "msg.post"}, text, nil, ""); err != nil {
			t.Fatal(err)
		}
	}
	var m *bridge.AnchorMaterial
	waitWindow(t, "a final checkpoint of the child past its posts", func() bool {
		var err error
		m, err = cb.AnchorMaterial(ctx, 0, nil)
		return err == nil && checkpointSize(t, m.Checkpoint) >= 5
	})

	// The host and two witnesses sign another history one entry short of it, with the state the members hold.
	real, err := tlog.ParseCheckpointText(strings.SplitN(m.Checkpoint, "\n\n", 2)[0] + "\n")
	if err != nil {
		t.Fatal(err)
	}
	stateRoot, _ := real.StateRoot()
	signer, err := tlog.NewSigner("child-host", childKey)
	if err != nil {
		t.Fatal(err)
	}
	forged, err := signer.CheckpointWith(real.Origin, real.Size-1, [32]byte{0xf0, 0x4c}, []string{tlog.StateLine(stateRoot)})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		w, err := tlog.NewCosigner(fmt.Sprintf("witness.example/w%d", i), wr.keys[i])
		if err != nil {
			t.Fatal(err)
		}
		if forged, err = w.Cosign(forged); err != nil {
			t.Fatal(err)
		}
	}
	if err := pc.Call(ctx, "/anchor", bridge.AnchorMaterial{Child: cid, Checkpoint: string(forged), Leaves: m.Leaves},
		nil); err != nil {
		t.Fatalf("the parent refused the forged anchor: %v", err)
	}
	waitFor(t, "the forged anchor", func() bool {
		a := pb.State().Children[cid].Anchor
		return a != nil && a.Size == real.Size-1
	})

	// The child's bridge reads it, makes the evidence and posts it; the parent freezes the child.
	waitWindow(t, "the parent freezing the child", func() bool {
		cb.ReadParent(ctx)
		return pb.State().Children[cid].Status == "forked"
	})
	if _, err := os.Stat(filepath.Join(cb.Dir, "fork-evidence.json")); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, a := range alarms(cb) {
		found = found || strings.Contains(a, "ANCHOR") && strings.Contains(a, "fork-evidence.json")
	}
	if !found {
		t.Fatalf("no ANCHOR alarm naming the evidence: %v", alarms(cb))
	}
}
