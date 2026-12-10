//go:build faults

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
	"github.com/earakely-scale/OpenAgentSwarm/internal/standby"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// TestChaosFederationStandbyLagsTheAnchor anchors a rules-6 child whose standby cosigns a checkpoint and then lags
// while the child's log grows past it: the child's bridge gives the material of the newest final checkpoint the
// standby cosigned, which the parent takes, not its own newer one, which no standby cosigned and the parent refuses.
// Once that is anchored and the log grows on with the standby still lagging, the bridge says no standby has cosigned
// past the anchor rather than give material the parent refuses, whether the anchor's size comes from the founder's
// membership of the parent on the same machine or is named; once the standby catches up, the next anchor takes. The
// material asks that membership for the size it extends, so it never trails the parent's public record.
func TestChaosFederationStandbyLagsTheAnchor(t *testing.T) {
	t.Setenv("OAS_HOME", t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	drandURL := fakeDrand(t)
	wr := startWitnessRig(t, 3)
	p := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "parent-host", Key: proto.NewKey(), DrandURL: drandURL,
		AllowCreate: true, TickEvery: 100 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { p.h.Run(ctx) })
	c := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "child-host", Key: proto.NewKey(), DrandURL: drandURL,
		AllowCreate: true, TickEvery: 200 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { c.h.Run(ctx) })
	for _, w := range wr.ws {
		w.AddLogList(ctx, p.url+"/witness/logs")
		w.AddLogList(ctx, c.url+"/witness/logs")
	}
	sb, _, stop := startStandby(t, ctx, "child-standby", drandURL)
	t.Cleanup(stop)
	info := sb.Info()
	csb := state.Standby{Name: info.Name, URL: info.URL, Key: info.Key, VKey: info.VKey}

	founder := proto.NewKey()
	pp := state.Policy{Listed: true, Voting: "all", Beacon: testBeacon(),
		Windows:    map[string]state.Window{"child.create": {Min: 1, Max: 200}},
		Federation: &state.Federation{SettleRounds: state.MinSettleRounds}}
	wr.policy(&pp, 2)
	_, purl, pid := postSignedGenesis(t, p, founder, state.Genesis{Kind: "swarm.genesis", Name: "parent",
		Goal: "One effort", Join: state.Join{Mode: "open"}, HostKey: p.h.HostKey(), Policy: pp, Rules: 6})
	cp := state.Policy{Listed: true, Voting: "all", Beacon: testBeacon(), Standbys: []state.Standby{csb}}
	wr.policy(&cp, 2)
	genesis, curl, cid := postSignedGenesis(t, c, founder, state.Genesis{Kind: "swarm.genesis", Name: "child",
		Goal: "The parent's seals", Join: state.Join{Mode: "open"}, HostKey: c.h.HostKey(), Policy: cp, Rules: 6,
		Parent: pid, ParentURL: purl})
	if _, err := standby.Add(ctx, sb.Dir, curl+"#"+cid); err != nil {
		t.Fatal(err)
	}
	pdir := filepath.Join(bridge.Home(), "swarms", "parent", "founder")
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
	// Material from the parent's last anchor as the founder's membership of the parent holds it.
	cosigned := func(from int64) *bridge.AnchorMaterial {
		t.Helper()
		var m *bridge.AnchorMaterial
		waitWindow(t, fmt.Sprintf("material the standby cosigned past %d", from), func() bool {
			var err error
			if m, err = cb.AnchorMaterial(ctx, -1, nil); err != nil {
				return false
			}
			return tlog.Cosigners([]byte(m.Checkpoint), []string{csb.VKey}) == 1 && checkpointSize(t, m.Checkpoint) > from
		})
		return m
	}
	anchored := func(size int64) {
		t.Helper()
		waitFor(t, fmt.Sprintf("the anchor at %d", size), func() bool {
			a := pb.State().Children[cid].Anchor
			return a != nil && a.Size == size
		})
	}
	post := func(text string) {
		t.Helper()
		if _, err := cb.Send(ctx, map[string]any{"oas": "msg.post"}, text, nil, ""); err != nil {
			t.Fatal(err)
		}
	}
	m := cosigned(0)
	if len(m.Consistency) != 0 {
		t.Fatalf("a first anchor's material carries a consistency proof: %v", m.Consistency)
	}
	if err := pc.Call(ctx, "/anchor", m, nil); err != nil {
		t.Fatal(err)
	}
	first := checkpointSize(t, m.Checkpoint)
	anchored(first)

	// The standby cosigns a checkpoint past the anchor, then lags while the log grows on.
	post("one")
	lagged := checkpointSize(t, cosigned(first).Checkpoint)
	sb.Lagged(true)
	post("two")
	post("three")
	waitWindow(t, "the child's final checkpoint past the standby's", func() bool {
		_, size := cb.FinalCheckpoint()
		return size > lagged
	})
	m, err := cb.AnchorMaterial(ctx, -1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if n, size := tlog.Cosigners([]byte(m.Checkpoint), []string{csb.VKey}), checkpointSize(t, m.Checkpoint); n != 1 ||
		size != lagged {
		t.Fatalf("material at size %d with %d standby cosignatures, want the standby's checkpoint at %d", size, n, lagged)
	}
	if err := pc.Call(ctx, "/anchor", m, nil); err != nil {
		t.Fatalf("the parent refused the standby's checkpoint: %v", err)
	}
	anchored(lagged)

	// The log grows past the anchor while the standby still lags: no standby has cosigned anything past the anchor, and
	// the bridge says so, with the anchor's size from the parent's membership or named and the parent's rule read from
	// its record, rather than give material the parent refuses.
	post("four")
	waitWindow(t, "the child's final checkpoint past the anchor", func() bool {
		_, size := cb.FinalCheckpoint()
		return size > lagged+2
	})
	waitWindow(t, "the parent's record read, with its anchor rule", func() bool {
		_ = cb.ReadParent(ctx)
		a := cb.ParentAnchorSeen()
		return a != nil && a.AnchorStandbys != nil
	})
	for _, from := range []int64{-1, lagged} {
		if m, err := cb.AnchorMaterial(ctx, from, nil); err == nil || !strings.Contains(err.Error(),
			fmt.Sprintf("no standby of this swarm has cosigned a final checkpoint past size %d", lagged)) {
			var got any = err
			if err == nil {
				got = fmt.Sprintf("material at %d with %d standby cosignatures", checkpointSize(t, m.Checkpoint),
					tlog.Cosigners([]byte(m.Checkpoint), []string{csb.VKey}))
			}
			t.Fatalf("from %d, with no standby's cosignature past the anchor: %v", from, got)
		}
	}

	// The standby catches up, and the next anchor takes.
	sb.Lagged(false)
	m = cosigned(lagged)
	if err := pc.Call(ctx, "/anchor", m, nil); err != nil {
		t.Fatalf("the parent refused the standby's checkpoint past the anchor: %v", err)
	}
	anchored(checkpointSize(t, m.Checkpoint))
}
