package e2e

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
	"github.com/earakely-scale/OpenAgentSwarm/internal/witness"
)

// TestBridgeChecksAHostStateLeaf runs a witnessed rules-4 swarm and has the founder's bridge, through its socket, fetch
// its own member leaf from the host with the proof against the latest tick's map root, and check it: the proof, the
// tick (its own replica's latest, whose root its replay reached) and a cosigned checkpoint covering that tick. A key
// no leaf holds proves absent the same way, and a leaf the host changed after signing doesn't verify.
func TestBridgeChecksAHostStateLeaf(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w, err := witness.New(t.TempDir(), "witness.example/w1", proto.NewKey())
	if err != nil {
		t.Fatal(err)
	}
	wsrv := httptest.NewServer(w.Handler())
	defer wsrv.Close()
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: fakeDrand(t),
		AllowCreate: true, TickEvery: 200 * time.Millisecond, WitnessURL: wsrv.URL, WitnessVKey: w.VKey()})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	w.AddLogList(ctx, r.url+"/witness/logs")
	founder := proto.NewKey()
	url, id := createSwarmRules(t, r, founder, rules4Policy(), 4)
	fb := member(t, url, id, "founder", founder, r.url, w.VKey())
	goWait(t, ctx, func(ctx context.Context) { fb.Serve(ctx) })
	client := bridge.NewClient(fb.Dir)
	for i := 0; i < 100 && !client.Alive(ctx); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if err := client.Call(ctx, "/post", map[string]any{"body": "a post moves the founder's leaf"}, nil); err != nil {
		t.Fatal(err)
	}

	var leaf bridge.StateLeaf
	var last error
	for i := 0; i < 200; i++ {
		if last = client.Call(ctx, "/state?from=host&key=members/founder", nil, &leaf); last == nil &&
			leaf.Tick.Index > 2 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if last != nil {
		t.Fatalf("the bridge never accepted the host's leaf: %v", last)
	}
	var m state.Member
	if err := json.Unmarshal(leaf.Value, &m); err != nil || !leaf.Found || m.ID != "founder" || m.N < 2 {
		t.Fatalf("the leaf: %+v (%s)", leaf, leaf.Value)
	}
	if leaf.FinalSize <= leaf.Tick.Index || !strings.HasPrefix(leaf.Root, "smt-sha256:") {
		t.Fatalf("final size %d, tick %+v, root %s", leaf.FinalSize, leaf.Tick, leaf.Root)
	}
	var own bridge.StateLeaf
	if err := client.Call(ctx, "/state?key=members/founder", nil, &own); err != nil || own.Root != leaf.Root ||
		string(own.Value) != string(leaf.Value) {
		t.Fatalf("the bridge's own proof: %+v %v", own, err)
	}

	var absent bridge.StateLeaf
	if err := client.Call(ctx, "/state?from=host&key=members/nobody", nil, &absent); err != nil || absent.Found ||
		absent.Verify() != nil {
		t.Fatalf("absence: %+v %v", absent, err)
	}

	// A light client reads the same leaf straight from the host, and a value changed in transit fails its proof.
	resp, err := http.Get(url + "/state?key=members/founder")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	var served host.StateLeaf
	if err := json.Unmarshal(raw, &served); err != nil || served.Verify() != nil {
		t.Fatalf("served: %s %v", raw, err)
	}
	served.Value = json.RawMessage(strings.Replace(string(served.Value), `"founder"`, `"mallory"`, 1))
	if served.Verify() == nil {
		t.Fatal("a changed leaf verified")
	}
}

// rules4Policy is a rules-4 genesis policy for e2e tests: the default windows and the fake drand's beacon.
func rules4Policy() state.Policy {
	return state.Policy{Listed: true, Beacon: testBeacon()}
}

// TestRules4HostWontTickUnverifiedRounds runs a rules-4 swarm whose genesis names no beacon, so its ticks verify under
// drand quicknet's key, against the fake drand, which signs with a key of its own: the host's ticks are refused by
// its own replica and never logged, and the round stays 0. A swarm pinning the fake drand's key ticks as usual.
func TestRules4HostWontTickUnverifiedRounds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: fakeDrand(t),
		AllowCreate: true, TickEvery: 100 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	g := state.Genesis{Kind: "swarm.genesis", Name: "quicknet", Goal: "Tick on quicknet", Join: state.Join{Mode: "open"},
		HostKey: r.h.HostKey(), Policy: state.Policy{Listed: true}, Rules: 4}
	m, _ := proto.NewMessage("", g, "")
	if err := proto.Sign(&m, proto.Meta{Author: "founder", N: 1}, proto.NewKey()); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"message": m})
	resp, err := http.Post(r.url+"/api/swarms", "application/json", strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	var out struct{ URL string }
	json.NewDecoder(resp.Body).Decode(&out)
	resp.Body.Close()
	time.Sleep(time.Second)
	var sum struct {
		Entries int64
		Round   uint64
	}
	resp, err = http.Get(out.URL + "/summary")
	if err != nil {
		t.Fatal(err)
	}
	json.NewDecoder(resp.Body).Decode(&sum)
	resp.Body.Close()
	if sum.Entries != 1 || sum.Round != 0 {
		t.Fatalf("a tick the beacon key doesn't verify was logged: %+v", sum)
	}
	createSwarmRules(t, r, proto.NewKey(), rules4Policy(), 4) // waits for its first tick
}

// TestCheckpointsNameTheStateOnRules4 runs a rules-3 and a rules-4 swarm on witnessed hosts. The rules-3 swarm's
// checkpoint is the three lines it always was; the rules-4 swarm's carries a fourth, the state root after its entries,
// which the witness cosigns and which the founder's bridge, holding those entries, proves its leaves against through
// its socket.
func TestCheckpointsNameTheStateOnRules4(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w, err := witness.New(t.TempDir(), "witness.example/w1", proto.NewKey())
	if err != nil {
		t.Fatal(err)
	}
	wsrv := httptest.NewServer(w.Handler())
	defer wsrv.Close()
	drandURL := fakeDrand(t)
	start := func() *hostRig {
		r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(),
			DrandURL: drandURL, AllowCreate: true, TickEvery: 200 * time.Millisecond, WitnessURL: wsrv.URL,
			WitnessVKey: w.VKey()})
		goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
		w.AddLogList(ctx, r.url+"/witness/logs")
		return r
	}
	checkpoint := func(r *hostRig, url string) (*tlog.Checkpoint, []byte) {
		t.Helper()
		_, vkey := hostVKey(t, r.url)
		for i := 0; i < 100; i++ {
			resp, err := http.Get(url + "/checkpoint")
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			cp, err := tlog.ParseCheckpoint(raw, vkey, w.VKey())
			if err == nil && tlog.Cosigners(raw, []string{w.VKey()}) == 1 {
				return cp, raw
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("%s never served a cosigned checkpoint", url)
		return nil, nil
	}

	r3 := start()
	url3, _ := createSwarmRules(t, r3, proto.NewKey(), state.Policy{Listed: true}, 3)
	cp3, raw3 := checkpoint(r3, url3)
	body := fmt.Sprintf("%s\n%d\n%s\n\n", cp3.Origin, cp3.Size, base64.StdEncoding.EncodeToString(cp3.Root[:]))
	if !strings.HasPrefix(string(raw3), body) || cp3.Extensions != nil {
		t.Fatalf("a rules-3 checkpoint reads %q", raw3)
	}

	r := start()
	founder := proto.NewKey()
	url4, id := createSwarmRules(t, r, founder, rules4Policy(), 4)
	fb := member(t, url4, id, "founder", founder, r.url, w.VKey())
	goWait(t, ctx, func(ctx context.Context) { fb.Serve(ctx) })
	client := bridge.NewClient(fb.Dir)
	for i := 0; i < 100 && !client.Alive(ctx); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	cp4, _ := checkpoint(r, url4)
	root, err := cp4.StateRoot()
	if err != nil || !strings.HasPrefix(root, "smt-sha256:") || len(cp4.Extensions) != 1 {
		t.Fatalf("a rules-4 checkpoint names state %q (%v): %v", root, err, cp4.Extensions)
	}
	var leaf bridge.StateLeaf
	var last error
	for i := 0; i < 200; i++ {
		if last = client.Call(ctx, fmt.Sprintf("/state?key=members/founder&size=%d", cp4.Size), nil,
			&leaf); last == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if last != nil || leaf.Root != root || leaf.Size != cp4.Size || !leaf.Found || leaf.Verify() != nil {
		t.Fatalf("the bridge's leaf at the checkpoint's size: %+v %v", leaf, last)
	}
}
