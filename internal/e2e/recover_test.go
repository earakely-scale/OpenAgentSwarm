package e2e

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestARecoveryOutlivesADeadRotation has a thief rotate the key of the founder's second agent at the chain position
// the agent's own rotation was signed at, which then can't be logged: the agent's bridge drops it, so the founder can
// recover the key into the agent's folder, as the KEY alarm says, and the agent takes it up.
func TestARecoveryOutlivesADeadRotation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: fakeDrand(t),
		AllowCreate: true, TickEvery: 200 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	founder := proto.NewKey()
	url, id := createSwarmRules(t, r, founder, state.Policy{Listed: true}, 4)
	parent := t.TempDir()
	hk, vk := hostVKey(t, r.url)
	open := func(agent string) *bridge.Bridge {
		b, err := bridge.Open(filepath.Join(parent, agent))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { b.Close() })
		return b
	}
	for agent, key := range map[string]ed25519.PrivateKey{"founder": founder} {
		dir := filepath.Join(parent, agent)
		os.MkdirAll(dir, 0o700)
		if err := bridge.WriteConfig(dir, bridge.Config{SwarmURL: url, SwarmID: id, Agent: agent, HostKey: hk,
			HostVKey: vk, Harness: "none", Autonomy: "watch", Workspace: t.TempDir()}); err != nil {
			t.Fatal(err)
		}
		writeKey(t, dir, key)
	}
	fb := open("founder")
	fc, _ := serve(t, ctx, fb)
	for i := 0; i < 100 && fb.State().Members["founder"] == nil; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	principal := fb.State().Members["founder"].Principal
	laptop := proto.NewKey()
	sig := ed25519.Sign(founder, []byte("oas-principal\n"+id+"\n"+principal+"\n"+
		proto.DIDKey(laptop.Public().(ed25519.PublicKey))+"\n"))
	m, _ := proto.NewMessage(id, map[string]any{"oas": "member.join", "harness": "none",
		"principal": map[string]any{"id": principal, "by": "founder", "sig": hex.EncodeToString(sig)}}, "")
	if err := proto.Sign(&m, proto.Meta{Swarm: id, Author: "founder-laptop", N: 1}, laptop); err != nil {
		t.Fatal(err)
	}
	if _, err := bridge.SendMessage(ctx, http.DefaultClient, url, m); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(parent, "founder-laptop")
	os.MkdirAll(dir, 0o700)
	if err := bridge.WriteConfig(dir, bridge.Config{SwarmURL: url, SwarmID: id, Agent: "founder-laptop", HostKey: hk,
		HostVKey: vk, Harness: "none", Autonomy: "watch", Workspace: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	writeKey(t, dir, laptop)
	lb, err := bridge.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	_, stop := serve(t, ctx, lb)
	for i := 0; i < 100 && lb.State().Members["founder-laptop"] == nil; i++ {
		time.Sleep(50 * time.Millisecond)
	}

	// The agent's own rotation was signed at its chain's next position and recorded, but the thief's took it.
	n := lb.State().Members["founder-laptop"].N
	thief := proto.NewKey()
	if err := signedBy(t, ctx, url, lb, "founder-laptop", laptop, rotationTo(lb, "founder-laptop", thief)); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 100 && lb.State().Members["founder-laptop"].N == n; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	stop()
	lb.Close()
	mine := proto.NewKey()
	os.WriteFile(filepath.Join(dir, "agent.key.next"), []byte(hex.EncodeToString(mine.Seed())), 0o600)
	cfg, _ := bridge.ReadConfig(dir)
	cfg.Rotation = &bridge.Rotation{Key: proto.DIDKey(mine.Public().(ed25519.PublicKey)), N: n + 1}
	bridge.WriteConfig(dir, cfg)
	lb = open("founder-laptop")
	lc, _ := serve(t, ctx, lb)
	waitAlarm(t, lb, "KEY:")
	for i := 0; i < 100 && lb.Config().Rotation != nil; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	var rec bridge.RecoverResult
	if err := fc.Call(ctx, "/rotate-key", map[string]any{"member": "founder-laptop"}, &rec); err != nil {
		t.Fatalf("recovering, as the KEY alarm says (the agent's rotation recorded: %+v): %v", lb.Config().Rotation, err)
	}
	for i := 0; i < 200 && keyIn(t, dir) != rec.Key; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if k := keyIn(t, dir); k != rec.Key {
		t.Fatalf("agent.key is %s, the recovery gave %s", k, rec.Key)
	}
	if err := lc.Call(ctx, "/post", map[string]any{"body": "back"}, nil); err != nil {
		t.Fatalf("posting with the recovered key: %v", err)
	}
}
