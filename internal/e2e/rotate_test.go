package e2e

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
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
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

func keyIn(t *testing.T, dir string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "agent.key"))
	if err != nil {
		t.Fatal(err)
	}
	seed, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(seed) != ed25519.SeedSize {
		t.Fatalf("agent.key: %v", err)
	}
	return proto.DIDKey(ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey))
}

func serve(t *testing.T, ctx context.Context, b *bridge.Bridge) (*bridge.Client, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); b.Serve(ctx) }()
	stop := func() { cancel(); <-done }
	t.Cleanup(stop)
	c := bridge.NewClient(b.Dir)
	for i := 0; i < 100 && !c.Alive(ctx); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	return c, stop
}

// signedBy sends action as agent, next in its author chain as replica r sees it, signed with key.
func signedBy(t *testing.T, ctx context.Context, url string, r *bridge.Bridge, agent string, key ed25519.PrivateKey,
	action map[string]any) error {
	t.Helper()
	st := r.State()
	mem := st.Members[agent]
	m, _ := proto.NewMessage(st.SwarmID, action, "")
	if err := proto.Sign(&m, proto.Meta{Swarm: st.SwarmID, Author: agent, N: mem.N + 1, Prev: mem.Last}, key); err != nil {
		t.Fatal(err)
	}
	_, err := bridge.SendMessage(ctx, http.DefaultClient, url, m)
	return err
}

// rotationTo is agent's member.key_rotate of its own key to k, with k's proof at the position signedBy signs it at.
func rotationTo(r *bridge.Bridge, agent string, k ed25519.PrivateKey) map[string]any {
	st := r.State()
	key := proto.DIDKey(k.Public().(ed25519.PublicKey))
	return map[string]any{"oas": "member.key_rotate", "key": key, "proof": hex.EncodeToString(ed25519.Sign(k,
		state.KeyRotateStatement(st.SwarmID, agent, st.Members[agent].N+1, agent, key)))}
}

// TestRotateKeyThenKeepWorking rotates a member's key through its bridge's socket, as oas rotate-key does: the log
// and every replica take the new key, agent.key holds it, the member keeps posting and claiming across a restart of
// its bridge, and the host refuses what the old key signs.
func TestRotateKeyThenKeepWorking(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: fakeDrand(t),
		AllowCreate: true, TickEvery: 200 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	founder := proto.NewKey()
	url, id := createSwarmRules(t, r, founder, state.Policy{Listed: true}, 4)
	fb := member(t, url, id, "founder", founder, r.url, "")
	goWait(t, ctx, func(ctx context.Context) { fb.Follow(ctx) })
	bob := joined(t, ctx, url, id, "bob", r.url, t.TempDir())
	dir := bob.Dir
	old := keyIn(t, dir)
	raw, _ := os.ReadFile(filepath.Join(dir, "agent.key"))
	seed, _ := hex.DecodeString(strings.TrimSpace(string(raw)))
	oldKey := ed25519.NewKeyFromSeed(seed)
	c, stop := serve(t, ctx, bob)
	if err := c.Call(ctx, "/post", map[string]any{"body": "before"}, nil); err != nil {
		t.Fatal(err)
	}

	var res bridge.RotateResult
	if err := c.Call(ctx, "/rotate-key", map[string]any{}, &res); err != nil {
		t.Fatal(err)
	}
	if !res.Done || res.Key == old || keyIn(t, dir) != res.Key {
		t.Fatalf("rotated: %+v; agent.key %s, was %s", res, keyIn(t, dir), old)
	}
	if _, err := os.Stat(filepath.Join(dir, "agent.key.next")); !os.IsNotExist(err) {
		t.Fatalf("agent.key.next is still there: %v", err)
	}
	if cfg, _ := bridge.ReadConfig(dir); cfg.Rotation != nil {
		t.Fatalf("the rotation is still recorded: %+v", cfg.Rotation)
	}
	var st map[string]any
	if err := c.Call(ctx, "/status", nil, &st); err != nil || st["key"] != res.Key || st["key_rotation"] != nil {
		t.Fatalf("status after the rotation: %v %v", err, st)
	}
	for i := 0; i < 100 && fb.State().Members["bob"].Key != res.Key; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if k := fb.State().Members["bob"].Key; k != res.Key {
		t.Fatalf("the founder's replica has bob's key as %s", k)
	}

	if err := c.Call(ctx, "/post", map[string]any{"body": "after"}, nil); err != nil {
		t.Fatalf("posting with the new key: %v", err)
	}
	created, err := fb.Send(ctx, map[string]any{"oas": "task.create", "title": "Say hello", "body": "Post hello.",
		"criteria": "A post says hello."}, "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	task := state.ShortID("t-", created.ID)
	for i := 0; i < 100; i++ {
		if _, ok := bob.Task(task); ok {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err := c.Call(ctx, "/claim", map[string]any{"task": task}, nil); err != nil {
		t.Fatalf("claiming with the new key: %v", err)
	}
	if err := signedBy(t, ctx, url, bob, "bob", oldKey, map[string]any{"oas": "msg.post"}); err == nil {
		t.Fatal("the host took a message signed with bob's old key")
	}

	stop()
	bob.Close()
	bob, err = bridge.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer bob.Close()
	c, _ = serve(t, ctx, bob)
	if err := c.Call(ctx, "/post", map[string]any{"body": "after a restart"}, nil); err != nil {
		t.Fatalf("posting after a restart: %v", err)
	}
	// Each replica is read once a round: the host goes on logging (its ticks), so two reads of one can be an entry
	// apart, and the replicas are compared where both hold the same entries.
	var a, b *state.State
	for i := 0; i < 100; i++ {
		a, b = fb.State(), bob.State()
		if a.Entries == b.Entries && a.Members["bob"].N == b.Members["bob"].N {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if a.Entries != b.Entries || a.Members["bob"].N != b.Members["bob"].N {
		t.Fatalf("the replicas never held the same entries: %d and %d, bob's %d and %d", a.Entries, b.Entries, a.Members["bob"].N, b.Members["bob"].N)
	}
	if ra, rb := a.Root(), b.Root(); ra != rb {
		t.Fatalf("the replicas disagree at %d entries: %s and %s", a.Entries, ra, rb)
	}
	waitTask(t, fb, task, "claimed")
}

// TestARecoveredKeyIsTakenUp has a thief rotate the key of the founder's second agent: that agent's bridge raises a
// KEY alarm and sends nothing. The founder, its principal's voting agent, recovers the key into the agent's
// membership folder beside its own, and the agent's bridge takes it up and works again. The second agent can't
// recover the founder's key, since only the voting agent recovers.
func TestARecoveredKeyIsTakenUp(t *testing.T) { recoveredKeyIsTakenUp(t, false) }

// TestARecoveredKeyIsTakenUpBehindAPassword recovers the key in a password swarm, where every read needs the member's
// key: the running bridge, whose old key the host no longer takes, reads with the recovered one to learn of it.
func TestARecoveredKeyIsTakenUpBehindAPassword(t *testing.T) { recoveredKeyIsTakenUp(t, true) }

func recoveredKeyIsTakenUp(t *testing.T, password bool) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: fakeDrand(t),
		AllowCreate: true, TickEvery: 200 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	founder := proto.NewKey()
	var url, id string
	var joinKey ed25519.PrivateKey
	if password {
		joinKey = proto.NewKey()
		url, id = createPasswordSwarm(t, r, founder, joinKey)
	} else {
		url, id = createSwarmRules(t, r, founder, state.Policy{Listed: true}, 4)
	}
	parent, err := os.MkdirTemp("", "oas-k")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(parent) })
	hk, vk := hostVKey(t, r.url)
	open := func(agent string, key ed25519.PrivateKey) *bridge.Bridge {
		dir := filepath.Join(parent, agent)
		os.MkdirAll(dir, 0o700)
		if err := bridge.WriteConfig(dir, bridge.Config{SwarmURL: url, SwarmID: id, Agent: agent, HostKey: hk,
			HostVKey: vk, Harness: "none", Autonomy: "watch", Workspace: t.TempDir()}); err != nil {
			t.Fatal(err)
		}
		writeKey(t, dir, key)
		b, err := bridge.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { b.Close() })
		return b
	}
	fb := open("founder", founder)
	fc, _ := serve(t, ctx, fb)
	for i := 0; i < 100 && fb.State().Members["founder"] == nil; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	principal := fb.State().Members["founder"].Principal
	laptop := proto.NewKey()
	sig := ed25519.Sign(founder, []byte("oas-principal\n"+id+"\n"+principal+"\n"+
		proto.DIDKey(laptop.Public().(ed25519.PublicKey))+"\n"))
	join := map[string]any{"oas": "member.join", "harness": "none",
		"principal": map[string]any{"id": principal, "by": "founder", "sig": hex.EncodeToString(sig)}}
	if password {
		join["proof"] = hex.EncodeToString(ed25519.Sign(joinKey, state.JoinStatement(id,
			proto.DIDKey(laptop.Public().(ed25519.PublicKey)))))
	}
	m, _ := proto.NewMessage(id, join, "")
	if err := proto.Sign(&m, proto.Meta{Swarm: id, Author: "founder-laptop", N: 1}, laptop); err != nil {
		t.Fatal(err)
	}
	if _, err := bridge.SendMessage(ctx, http.DefaultClient, url, m); err != nil {
		t.Fatal(err)
	}
	lb := open("founder-laptop", laptop)
	lc, _ := serve(t, ctx, lb)
	for i := 0; i < 100 && fb.State().Members["founder-laptop"] == nil; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if p := fb.State().Members["founder-laptop"].Principal; p != principal {
		t.Fatalf("the second agent joined principal %s, not %s", p, principal)
	}
	if err := lc.Call(ctx, "/post", map[string]any{"body": "hello from the laptop"}, nil); err != nil {
		t.Fatal(err)
	}

	thief := proto.NewKey()
	if err := signedBy(t, ctx, url, lb, "founder-laptop", laptop, rotationTo(lb, "founder-laptop", thief)); err != nil {
		t.Fatal(err)
	}
	var st map[string]any
	if !password { // behind a password the host serves the old key nothing, so the bridge can't read of the theft
		waitAlarm(t, lb, "KEY:")
		if err := lc.Call(ctx, "/post", map[string]any{"body": "still me?"}, nil); err == nil ||
			!strings.Contains(err.Error(), "KEY:") {
			t.Fatalf("a post with a key the swarm no longer holds: %v", err)
		}
		if err := lc.Call(ctx, "/status", nil, &st); err != nil || st["key_lost"] == nil {
			t.Fatalf("status doesn't say the key is lost: %v %v", err, st)
		}
	}

	var rec bridge.RecoverResult
	if err := fc.Call(ctx, "/rotate-key", map[string]any{"member": "founder-laptop"}, &rec); err != nil {
		t.Fatal(err)
	}
	if !rec.Done || rec.Path != filepath.Join(parent, "founder-laptop", "agent.key.next") {
		t.Fatalf("recovered: %+v", rec)
	}
	for i := 0; i < 200 && keyIn(t, lb.Dir) != rec.Key; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if k := keyIn(t, lb.Dir); k != rec.Key {
		t.Fatalf("the second agent's agent.key is %s, the recovery gave %s", k, rec.Key)
	}
	if err := lc.Call(ctx, "/post", map[string]any{"body": "back"}, nil); err != nil {
		t.Fatalf("posting with the recovered key: %v", err)
	}
	st = nil
	if err := lc.Call(ctx, "/status", nil, &st); err != nil || st["key_lost"] != nil {
		t.Fatalf("the KEY alarm stays open: %v %v", err, st)
	}
	if _, err := os.Stat(filepath.Join(lb.Dir, "agent.key.next")); !os.IsNotExist(err) {
		t.Fatalf("agent.key.next is still there: %v", err)
	}
	if err := lc.Call(ctx, "/rotate-key", map[string]any{"member": "founder"}, nil); err == nil ||
		!strings.Contains(err.Error(), "only it recovers") {
		t.Fatalf("a recovery from an agent that doesn't vote: %v", err)
	}
	if err := signedBy(t, ctx, url, lb, "founder-laptop", thief, map[string]any{"oas": "msg.post"}); err == nil {
		t.Fatal("the host took a message signed with the thief's key after the recovery")
	}
}

// createPasswordSwarm creates a rules-4 swarm whose join needs a proof from joinKey, so every read needs a member's key.
func createPasswordSwarm(t *testing.T, r *hostRig, founder, joinKey ed25519.PrivateKey) (swarmURL, swarmID string) {
	t.Helper()
	g := state.Genesis{Kind: "swarm.genesis", Name: "keys", Goal: "Keep keys", Rules: 4, HostKey: r.h.HostKey(),
		Join:   state.Join{Mode: "password", Salt: "00", Key: proto.DIDKey(joinKey.Public().(ed25519.PublicKey))},
		Policy: state.Policy{Listed: true, Beacon: testBeacon()}}
	m, _ := proto.NewMessage("", g, "")
	if err := proto.Sign(&m, proto.Meta{Author: "founder", N: 1}, founder); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"message": m})
	resp, err := http.Post(r.url+"/api/swarms", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct{ Swarm, URL string }
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&out) != nil {
		t.Fatalf("create: %s", resp.Status)
	}
	return out.URL, out.Swarm
}
