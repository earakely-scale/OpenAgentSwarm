//go:build faults

package e2e

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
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
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
	"github.com/earakely-scale/OpenAgentSwarm/internal/standby"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// The federation soak's faults (docs/rules-6/federation.md#the-soak) at test speed, beside those the federation e2e
// tests run already: a child's host killed (TestFederationChildExitKeepsTheAnchor), the parent's
// (TestFederationChildFollowsItsParentsExit), an anchor of another history (TestFederationChildPostsForkEvidence) and a
// lagging standby (TestChaosFederationStandbyLagsTheAnchor). Here: a child's host rolled back to an earlier copy of
// itself, and the witnesses of either swarm down. CI runs them all in one step, without the race detector.

// fedChaos is a rules-6 parent and a child on hosts of their own, each with three witnesses of its own and a quorum
// of two; the child has a relay, two standbys and three members, whose founder is a member of the parent too, on the
// same machine.
type fedChaos struct {
	t         *testing.T
	ctx       context.Context
	drandURL  string
	p, c      *hostRig
	pw, cw    *witnessRig
	killChild context.CancelFunc
	childKey  ed25519.PrivateKey
	cid, curl string
	handle    string // the child's handle on its host
	pb        *bridge.Bridge
	pc        *bridge.Client
	kids      map[string]*bridge.Bridge
	sbs       []state.Standby
	sbVKeys   []string
}

func newFedChaos(t *testing.T, stallAfter string) *fedChaos {
	t.Helper()
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	t.Setenv("OAS_HOME", t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	f := &fedChaos{t: t, ctx: ctx, drandURL: fakeDrand(t), childKey: proto.NewKey(), kids: map[string]*bridge.Bridge{}}
	f.pw, f.cw = startWitnessRig(t, 3), startWitnessRig(t, 3)
	f.p = startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "parent-host", Key: proto.NewKey(),
		DrandURL: f.drandURL, AllowCreate: true, TickEvery: 100 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { f.p.h.Run(ctx) })
	var childCtx context.Context
	childCtx, f.killChild = context.WithCancel(ctx)
	f.c = startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "child-host", Key: f.childKey, DrandURL: f.drandURL,
		AllowCreate: true, TickEvery: 200 * time.Millisecond})
	goWait(t, childCtx, func(ctx context.Context) { f.c.h.Run(ctx) })
	for _, w := range f.pw.ws {
		w.AddLogList(ctx, f.p.url+"/witness/logs")
	}
	for _, w := range f.cw.ws {
		w.AddLogList(ctx, f.c.url+"/witness/logs")
	}
	rl, err := relay.Open(t.TempDir(), "relay-1", f.drandURL)
	if err != nil {
		t.Fatal(err)
	}
	relaySrv := httptest.NewServer(rl.Handler())
	t.Cleanup(relaySrv.Close)
	var sbDirs []string
	for _, name := range []string{"standby-a", "standby-b"} {
		s, _, stop := startStandby(t, ctx, name, f.drandURL)
		t.Cleanup(stop)
		info := s.Info()
		f.sbs = append(f.sbs, state.Standby{Name: info.Name, URL: info.URL, Key: info.Key, VKey: info.VKey})
		f.sbVKeys, sbDirs = append(f.sbVKeys, info.VKey), append(sbDirs, s.Dir)
	}

	founder := proto.NewKey()
	pp := state.Policy{Listed: true, Voting: "all", Beacon: testBeacon(),
		Windows:    map[string]state.Window{"child.create": {Min: 1, Max: 200}},
		Federation: &state.Federation{SettleRounds: state.MinSettleRounds}}
	f.pw.policy(&pp, 2)
	_, purl, pid := postSignedGenesis(t, f.p, founder, state.Genesis{Kind: "swarm.genesis", Name: "parent",
		Goal: "One effort", Join: state.Join{Mode: "open"}, HostKey: f.p.h.HostKey(), Policy: pp, Rules: 6})
	cp := state.Policy{Listed: true, Voting: "all", Beacon: testBeacon(), Tenure: 1, MinOpen: 1, MaxOpen: 6000,
		Standbys: f.sbs, Relay: &state.Relay{Name: rl.Name(), URL: relaySrv.URL, VKey: rl.VKey()}}
	f.cw.policy(&cp, 2)
	genesis, curl, cid := postSignedGenesis(t, f.c, founder, state.Genesis{Kind: "swarm.genesis", Name: "child",
		Goal: "The parent's seals", Join: state.Join{Mode: "open"}, HostKey: f.c.h.HostKey(), Policy: cp, Rules: 6,
		Parent: pid})
	f.cid, f.curl, f.handle = cid, curl, curl[strings.LastIndex(curl, "/s/")+len("/s/"):]
	for _, dir := range sbDirs {
		if _, err := standby.Add(ctx, dir, curl+"#"+cid); err != nil {
			t.Fatal(err)
		}
	}

	pdir := filepath.Join(bridge.Home(), "swarms", "parent", "founder")
	if err := os.MkdirAll(pdir, 0o700); err != nil {
		t.Fatal(err)
	}
	f.pb = memberAt(t, pdir, purl, pid, "founder", founder, f.p.url, "")
	goWait(t, ctx, func(ctx context.Context) { f.pb.Serve(ctx) })
	f.pc = bridge.NewClient(f.pb.Dir)
	fast := func(b *bridge.Bridge) *bridge.Bridge {
		b = reconfigure(t, b, func(cfg *bridge.Config) { cfg.StallAfter, cfg.ParentURL = stallAfter, purl })
		b.RelayEvery, b.RelayAfter, b.CheckpointEvery = 300*time.Millisecond, 2*time.Second, 300*time.Millisecond
		b.UnwitnessedAfter = time.Second
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
		return b
	}
	f.kids["founder"] = fast(childMember(t, curl, cid, founder, f.c.url, purl))
	for _, name := range []string{"alice", "bob"} {
		f.kids[name] = fast(joined(t, ctx, curl, cid, name, f.c.url, t.TempDir()))
	}
	for name, b := range f.kids {
		waitFor(t, name+" a voter", func() bool { return b.State().IsVoter(name) })
	}

	value, _ := json.Marshal(map[string]any{"genesis": genesis})
	var res bridge.Result
	if err := f.pc.Call(ctx, "/propose", map[string]any{"type": "child.create", "value": string(value),
		"rationale": "a team of its own"}, &res); err != nil {
		t.Fatal(err)
	}
	if err := f.pc.Call(ctx, "/vote", map[string]any{"proposal": state.ShortID("p-", res.ID), "choice": "yes"},
		nil); err != nil {
		t.Fatal(err)
	}
	waitWindow(t, "the child voted in", func() bool {
		ch := f.pb.State().Children[cid]
		return ch != nil && ch.Status == "active"
	})
	return f
}

// post has a child member post a message.
func (f *fedChaos) post(who, text string) {
	f.t.Helper()
	if _, err := f.kids[who].Send(f.ctx, map[string]any{"oas": "msg.post"}, text, nil, ""); err != nil {
		f.t.Fatal(err)
	}
}

// anchored is the size of the parent's newest anchor of the child, as the parent's member's replica holds it.
func (f *fedChaos) anchored() int64 {
	if a := f.pb.State().Children[f.cid].Anchor; a != nil {
		return a.Size
	}
	return 0
}

// anchor anchors the child in the parent, by the founder's material from the anchor its membership of the parent
// holds, once standbys whose keys are given cosigned it, and returns the size.
func (f *fedChaos) anchor(standbys []string) int64 {
	f.t.Helper()
	last := f.anchored()
	var m *bridge.AnchorMaterial
	waitWindow(f.t, fmt.Sprintf("anchor material past %d the standbys cosigned", last), func() bool {
		var err error
		if m, err = f.kids["founder"].AnchorMaterial(f.ctx, -1, nil); err != nil {
			return false
		}
		return tlog.Cosigners([]byte(m.Checkpoint), standbys) == len(standbys) && checkpointSize(f.t, m.Checkpoint) > last
	})
	if err := f.pc.Call(f.ctx, "/anchor", m, nil); err != nil {
		f.t.Fatal(err)
	}
	size := checkpointSize(f.t, m.Checkpoint)
	waitFor(f.t, fmt.Sprintf("the anchor at %d", size), func() bool { return f.anchored() == size })
	return size
}

// seen waits for every child member's bridge to read the parent's anchor of size from the parent's public record.
func (f *fedChaos) seen(size int64) {
	f.t.Helper()
	for name, b := range f.kids {
		waitWindow(f.t, fmt.Sprintf("%s reading the anchor at %d", name, size), func() bool {
			_ = b.ReadParent(f.ctx)
			a := b.ParentAnchorSeen()
			return a != nil && a.Size == size
		})
	}
}

// noAnchorAlarm fails the test if a child member raised ANCHOR: every fault here keeps what the parent anchored.
func (f *fedChaos) noAnchorAlarm() {
	f.t.Helper()
	for name, b := range f.kids {
		for _, a := range alarms(b) {
			if strings.Contains(a, "ANCHOR") {
				f.t.Fatalf("%s raised %s", name, a)
			}
		}
	}
}

// TestChaosFederationChildHostRollsBack restores the child's host from a copy of itself taken before the parent's
// anchor, as the soak's rollback-b does: the host serves its older checkpoint (every member raises ROLLBACK), then
// signs another history of the same tenure (FORK), and the members leave it for a standby from a base that keeps the
// anchor. The parent anchors the new tenure across the exit, from the anchor, under the standby's key.
func TestChaosFederationChildHostRollsBack(t *testing.T) {
	f := newFedChaos(t, "8s")
	f.post("founder", "before the copy")
	sw := f.c.h.FaultSwarm(f.handle)
	if sw == nil {
		t.Fatalf("no swarm %s on the child's host", f.handle)
	}
	snap := t.TempDir()
	sw.Stall(true) // a consistent copy: nothing is appended while it's taken
	copyDir(t, f.c.dir, snap)
	sw.Stall(false)
	f.post("alice", "after the copy")
	f.post("bob", "after the copy too")
	first := f.anchor(f.sbVKeys)
	f.seen(first)
	f.post("founder", "past the anchor")
	for name, b := range f.kids { // whoever hasn't read a checkpoint past the copy's sees nothing go back
		if err := b.CheckCheckpoint(f.ctx); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}

	// The host is killed and comes back from the copy, at its address, under its key: its log ends where the copy's
	// did. It takes nothing at first, so every member sees its older checkpoint; then it goes on from there.
	f.killChild()
	old := host.Config{Dir: snap, Name: "child-host", Key: f.childKey, DrandURL: f.drandURL, AllowCreate: true,
		TickEvery: 200 * time.Millisecond, URL: f.c.url}
	back, err := host.New(old)
	if err != nil {
		t.Fatal(err)
	}
	bsw := back.FaultSwarm(f.handle)
	if bsw == nil {
		t.Fatalf("no swarm %s on the rolled-back host", f.handle)
	}
	bsw.Stall(true)
	f.c.lazy.set(back.Handler())
	goWait(t, f.ctx, func(ctx context.Context) { back.Run(ctx) })
	start := time.Now()
	for _, b := range f.kids {
		waitAlarm(t, b, "ROLLBACK")
	}
	t.Logf("ROLLBACK at every member %s after the host came back", time.Since(start).Round(time.Millisecond))
	// It takes a newcomer's join, which its older state allows: another entry at an index the members hold.
	bsw.Stall(false)
	join, _ := proto.NewMessage(f.cid, map[string]any{"oas": "member.join", "harness": "none"}, "")
	if err := proto.Sign(&join, proto.Meta{Swarm: f.cid, Author: "eve", N: 1}, proto.NewKey()); err != nil {
		t.Fatal(err)
	}
	if _, err := bridge.SendMessage(f.ctx, http.DefaultClient, f.curl, join); err != nil {
		t.Fatalf("the rolled-back host refused a newcomer's join: %v", err)
	}
	for _, b := range f.kids {
		waitAlarm(t, b, "FORK")
	}
	t.Logf("FORK at every member %s after the host came back", time.Since(start).Round(time.Millisecond))
	for name, b := range f.kids {
		for i := 0; i < 1200 && b.State().Tenure == 0; i++ {
			time.Sleep(50 * time.Millisecond)
		}
		if b.State().Tenure != 1 {
			t.Fatalf("%s never left the rolled-back host: alarms %v, status %v", name, alarms(b), b.Status()["relay"])
		}
	}
	t.Logf("every member left the host %s after it came back", time.Since(start).Round(time.Millisecond))
	f.noAnchorAlarm()

	// The new host's checkpoint is anchored from the anchor before the rollback, cosigned by the other standby.
	st := f.kids["founder"].State()
	var target, other state.Standby
	for _, sb := range f.sbs {
		if sb.Key == st.HostKey {
			target = sb
		} else {
			other = sb
		}
	}
	if target.Key == "" {
		t.Fatalf("the child's host after the exit is no standby: %s", st.HostKey)
	}
	second := f.anchor([]string{other.VKey})
	ch := f.pb.State().Children[f.cid]
	if ch.Tenure != 1 || ch.HostKey != target.Key || second <= first {
		t.Fatalf("the parent's child after the exit: tenure %d, host %s, anchors %d then %d", ch.Tenure, ch.HostKey,
			first, second)
	}
	f.seen(second)
	f.noAnchorAlarm()
}

// TestChaosFederationWitnessOutages takes down the witnesses of each swarm in turn, as the soak's witness faults do.
// With the child's down, its log grows but nothing past the last anchor is witnessed: the child's bridge raises
// UNWITNESSED and says there is nothing to anchor rather than give material the parent refuses, and once they are
// back the next anchor takes. With the parent's down, its public record stays at its last witnessed checkpoint, but
// anchors go on, each from the one before as the founder's membership of the parent holds it; once they are back,
// every child member reads the newest.
func TestChaosFederationWitnessOutages(t *testing.T) {
	f := newFedChaos(t, "1m")
	f.post("founder", "one")
	f.seen(f.anchor(f.sbVKeys))

	// The child's witnesses: two of three down, under a quorum of two.
	f.cw.down[0].Store(true)
	f.cw.down[1].Store(true)
	f.post("alice", "during the child's witness outage")
	waitAlarm(t, f.kids["founder"], "UNWITNESSED")
	var refused error
	for i := 0; i < 20 && refused == nil; i++ {
		// What was witnessed before the outage may not be anchored yet: anchor it, until nothing past is left.
		m, err := f.kids["founder"].AnchorMaterial(f.ctx, -1, nil)
		switch {
		case err != nil && strings.Contains(err.Error(), "no final checkpoint of this swarm past size"):
			refused = err
		case err != nil:
			time.Sleep(200 * time.Millisecond)
		default:
			if err := f.pc.Call(f.ctx, "/anchor", m, nil); err != nil {
				t.Fatalf("material from before the outage refused: %v", err)
			}
			size := checkpointSize(t, m.Checkpoint)
			waitFor(t, fmt.Sprintf("the anchor at %d", size), func() bool { return f.anchored() == size })
		}
	}
	if refused == nil {
		t.Fatal("the child's bridge never said there was nothing witnessed to anchor")
	}
	held := f.anchored()
	if _, final := f.kids["founder"].FinalCheckpoint(); final > held {
		t.Fatalf("the founder holds a final checkpoint at %d past the anchor at %d, yet refused: %v", final, held, refused)
	}
	f.cw.down[0].Store(false)
	f.cw.down[1].Store(false)
	f.post("bob", "after the child's witness outage")
	f.seen(f.anchor(f.sbVKeys))

	// The parent's witnesses: its public record of the child stays at the anchor it last witnessed, while anchors go
	// on from the parent membership's replica.
	f.pw.down[0].Store(true)
	f.pw.down[1].Store(true)
	before := f.anchored()
	var sizes []int64
	for _, text := range []string{"during the parent's outage", "and again"} {
		f.post("founder", text)
		sizes = append(sizes, f.anchor(f.sbVKeys))
	}
	for name, b := range f.kids {
		_ = b.ReadParent(f.ctx)
		if a := b.ParentAnchorSeen(); a == nil || a.Size > before {
			t.Fatalf("%s read an anchor the parent's witnesses never saw: %+v (anchors %v)", name, a, sizes)
		}
	}
	f.pw.down[0].Store(false)
	f.pw.down[1].Store(false)
	f.seen(sizes[len(sizes)-1])
	f.noAnchorAlarm()
	for name, b := range f.kids {
		for _, a := range alarms(b) {
			if strings.Contains(a, "PARENT") {
				t.Fatalf("%s raised %s", name, a)
			}
		}
	}
}
