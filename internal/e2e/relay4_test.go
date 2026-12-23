package e2e

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"io"
	"net/http"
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
	"github.com/earakely-scale/OpenAgentSwarm/internal/witness"
)

// TestRelayTakesOnlyMembersOfARules4Swarm runs a witnessed rules-4 swarm whose host refuses one member. Her bridge
// relays her post with a proof of membership from its own replica, and the other bridges see it logged. A stranger's
// key is refused, with or without a member's proof. Once the swarm removes her by vote and a final checkpoint covers a
// tick showing it, her old proof and the relay's cache of her key no longer admit her, and her own current proof says
// she was removed. With the host serving nothing at all, a member the relay never saw is admitted on his proof alone.
func TestRelayTakesOnlyMembersOfARules4Swarm(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	drandURL := fakeDrand(t)
	w, err := witness.New(t.TempDir(), "witness.example/w1", proto.NewKey())
	if err != nil {
		t.Fatal(err)
	}
	wsrv := httptest.NewServer(w.Handler())
	defer wsrv.Close()
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: drandURL,
		AllowCreate: true, TickEvery: 200 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	w.AddLogList(ctx, r.url+"/witness/logs")
	rl, err := relay.Open(t.TempDir(), "relay-1", drandURL)
	if err != nil {
		t.Fatal(err)
	}
	rl.MaxProofLag = 5
	relaySrv := httptest.NewServer(rl.Handler())
	t.Cleanup(relaySrv.Close)
	founder := proto.NewKey()
	policy := rules4Policy()
	policy.Relay = &state.Relay{Name: rl.Name(), URL: relaySrv.URL, VKey: rl.VKey()}
	policy.Witnesses = []state.Witness{{Name: "witness.example/w1", URL: wsrv.URL, VKey: w.VKey()}}
	policy.Windows = map[string]state.Window{"member.remove": {Min: 1, Max: 6000}}
	url, id := createSwarmRules(t, r, founder, policy, 4)
	cut, cutURL := censor(t, r.url)
	fb := member(t, url, id, "founder", founder, r.url, "")
	alice := joined(t, ctx, cutURL+"/s/integrity", id, "alice", r.url, t.TempDir())
	bob := joined(t, ctx, url, id, "bob", r.url, t.TempDir())
	carol := joined(t, ctx, cutURL+"/s/integrity", id, "carol", r.url, t.TempDir())
	for _, b := range []*bridge.Bridge{fb, alice, bob, carol} {
		b.RelayEvery, b.RelayAfter, b.CheckpointEvery = 300*time.Millisecond, 3*time.Second, 200*time.Millisecond
	}
	goWait(t, ctx, func(ctx context.Context) { fb.Serve(ctx) })
	for _, b := range []*bridge.Bridge{alice, bob} {
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
	}
	carolCtx, stopCarol := context.WithCancel(ctx)
	carolDone := make(chan struct{})
	go func() { defer close(carolDone); carol.Follow(carolCtx) }()
	defer func() { stopCarol(); <-carolDone }()
	proven := func(b *bridge.Bridge, after int64) *relay.Proof {
		t.Helper()
		for i := 0; i < 1200; i++ {
			if p := b.RelayProof(); p != nil && p.Tick.Index > after {
				return p
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("%s's bridge never had a membership proof past entry %d", b.Config().Agent, after)
		return nil
	}
	genesis := swarmGenesis(t, url)
	post := func(author string, key ed25519.PrivateKey, p *relay.Proof) (int, string) {
		t.Helper()
		m, _ := proto.NewMessage(id, map[string]any{"oas": "msg.post"}, "out of chain")
		if err := proto.Sign(&m, proto.Meta{Swarm: id, Author: author}, key); err != nil {
			t.Fatal(err)
		}
		body, _ := json.Marshal(relay.Submission{Message: m, Genesis: genesis, Proof: p})
		resp, err := http.Post(relaySrv.URL+"/relay/v1/"+id+"/messages", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return resp.StatusCode, string(raw)
	}
	keyOf := func(b *bridge.Bridge) ed25519.PrivateKey {
		key, err := bridge.LoadKey(b.Dir, false)
		if err != nil {
			t.Fatal(err)
		}
		return key
	}

	// The host refuses alice; her bridge relays her post with her proof, and the honest host logs it from the relay.
	for _, n := range []string{"alice", "bob", "carol"} {
		for i := 0; i < 100 && fb.State().Members[n] == nil; i++ {
			time.Sleep(50 * time.Millisecond)
		}
	}
	old := proven(alice, fb.State().Members["carol"].JoinedAt)
	proven(carol, fb.State().Members["carol"].JoinedAt)
	stopCarol() // her bridge stops checking checkpoints, so its proof falls behind the relay's
	<-carolDone
	cut.Store(true)
	if _, err := alice.Send(ctx, map[string]any{"oas": "msg.post"}, "can anyone hear me?", nil,
		""); err == nil || !strings.Contains(err.Error(), "on the relay as entry 0") {
		t.Fatalf("a censored member's message should go to the relay with her proof: %v", err)
	}
	for _, b := range []*bridge.Bridge{fb, bob} {
		var seen bool
		for i := 0; i < 200 && !seen; i++ {
			for _, it := range b.Messages("", 10) {
				seen = seen || (it.From == "alice" && it.Text == "can anyone hear me?")
			}
			time.Sleep(50 * time.Millisecond)
		}
		if !seen {
			t.Fatalf("%s never saw the message the relay held", b.Config().Agent)
		}
	}
	cut.Store(false)

	// A stranger's key gets nothing in: no proof, a proof of no leaf, or a member's proof under its own key.
	stranger := proto.NewKey()
	if code, why := post("mallory", stranger, nil); code != http.StatusUnauthorized {
		t.Fatalf("a stranger without a proof: %d %s", code, why)
	}
	if code, why := post("bob", stranger, proven(bob, 0)); code != http.StatusForbidden ||
		!strings.Contains(why, "signed with") {
		t.Fatalf("a stranger with bob's proof: %d %s", code, why)
	}

	// The founder removes alice by vote. Once a final checkpoint covers a tick showing it, and the relay verifies a
	// proof that recent, neither her old proof nor the relay's cache of her key admits her.
	client := bridge.NewClient(fb.Dir)
	for i := 0; i < 100 && !client.Alive(ctx); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	var out struct {
		Proposal string `json:"proposal"`
	}
	if err := client.Call(ctx, "/propose", map[string]any{"type": "member.remove", "value": "alice",
		"rationale": "alice keeps posting off topic"}, &out); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 100 && fb.State().Proposals[out.Proposal] == nil; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if err := client.Call(ctx, "/vote", map[string]any{"proposal": out.Proposal, "choice": "yes",
		"reason": "off topic", "person": true}, nil); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 400 && !fb.State().Members["alice"].Removed; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if !fb.State().Members["alice"].Removed {
		t.Fatalf("the removal never applied: %+v", fb.State().Proposals[out.Proposal])
	}
	removedAt := fb.State().Entries - 1 // the entry that applied it: a tick after it shows alice removed
	// A host ticks only after new entries or for a deadline, and the removal leaves neither: the founder's post makes
	// the next interval tick.
	if err := client.Call(ctx, "/post", map[string]any{"body": "alice is out"}, nil); err != nil {
		t.Fatal(err)
	}
	fp := proven(fb, removedAt)
	if code, why := post("founder", founder, fp); code != http.StatusOK {
		t.Fatalf("the founder's proof after the removal: %d %s", code, why)
	}
	if code, why := post("alice", keyOf(alice), nil); code != http.StatusUnauthorized {
		t.Fatalf("a removed member's cached key: %d %s", code, why)
	}
	if code, why := post("alice", keyOf(alice), old); code != http.StatusUnauthorized ||
		!strings.Contains(why, "send one against a tick") {
		t.Fatalf("a removed member's old proof: %d %s", code, why)
	}
	if code, why := post("alice", keyOf(alice), proven(alice, removedAt)); code != http.StatusForbidden ||
		!strings.Contains(why, "was removed") {
		t.Fatalf("a removed member's current proof: %d %s", code, why)
	}

	// Carol's proof is now older than the relay takes. Censored, her bridge relays her post, is asked for a newer proof,
	// catches up and proves again.
	stale := carol.RelayProof()
	if code, why := post("carol", keyOf(carol), stale); code != http.StatusUnauthorized {
		t.Fatalf("carol's stale proof: %d %s", code, why)
	}
	cut.Store(true)
	if _, err := carol.Send(ctx, map[string]any{"oas": "msg.post"}, "my proof was stale", nil,
		""); err == nil || !strings.Contains(err.Error(), "on the relay as entry") {
		t.Fatalf("a stale proof should be renewed and the message relayed: %v", err)
	}
	if renewed := carol.RelayProof(); renewed.Tick.Index <= stale.Tick.Index {
		t.Fatalf("carol's bridge relayed on its stale proof at entry %d", stale.Tick.Index)
	}
	cut.Store(false)

	// With the host gone, bob, whose key the relay never saw, gets in on the proof his own replica built before it went.
	bp := proven(bob, removedAt)
	r.lazy.set(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "down", http.StatusServiceUnavailable)
	}))
	if code, why := post("bob", keyOf(bob), bp); code != http.StatusOK {
		t.Fatalf("a member's proof while the host serves nothing: %d %s", code, why)
	}
}

// TestRules4ExitPostsThroughTheRelayWithProofs leaves a dead host on a witnessed rules-4 swarm whose relay takes only
// proven members: the founder's notice and exit signature, and the member's waiting message, all reach the relay with
// proofs from the bridges' replicas, and the swarm moves to the standby.
func TestRules4ExitPostsThroughTheRelayWithProofs(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	drandURL := fakeDrand(t)
	hostCtx, killHost := context.WithCancel(ctx)
	w, err := witness.New(t.TempDir(), "test-witness", proto.NewKey())
	if err != nil {
		t.Fatal(err)
	}
	w.FollowLists = true
	wsrv := httptest.NewServer(w.Handler())
	t.Cleanup(wsrv.Close)
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: drandURL,
		AllowCreate: true, TickEvery: 200 * time.Millisecond})
	w.AddLogList(ctx, r.url+"/witness/logs")
	goWait(t, hostCtx, func(ctx context.Context) { r.h.Run(ctx) })
	rl, err := relay.Open(t.TempDir(), "relay-1", drandURL)
	if err != nil {
		t.Fatal(err)
	}
	relaySrv := httptest.NewServer(rl.Handler())
	t.Cleanup(relaySrv.Close)
	sa, saURL, stopA := startStandbyWitnessed(t, ctx, "standby-a", drandURL, wsrv.URL, w.VKey())
	defer stopA()
	info := sa.Info()
	sb := state.Standby{Name: info.Name, URL: info.URL, Key: info.Key, VKey: info.VKey}
	policy := rules4Policy()
	policy.Standbys = []state.Standby{sb}
	policy.Relay = &state.Relay{Name: rl.Name(), URL: relaySrv.URL, VKey: rl.VKey()}
	policy.Witnesses = []state.Witness{{Name: "test-witness", URL: wsrv.URL, VKey: w.VKey()}}
	founder := proto.NewKey()
	url, id := createSwarmRules(t, r, founder, policy, 4)
	if _, err := standby.Add(ctx, sa.Dir, url+"#"+id); err != nil {
		t.Fatal(err)
	}
	quick := func(b *bridge.Bridge) *bridge.Bridge {
		b = reconfigure(t, b, func(c *bridge.Config) { c.StallAfter = "2s" })
		b.RelayEvery, b.RelayAfter, b.CheckpointEvery = 300*time.Millisecond, 2*time.Second, 300*time.Millisecond
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
		return b
	}
	fb := quick(member(t, url, id, "founder", founder, r.url, ""))
	bob := quick(joined(t, ctx, url, id, "bob", r.url, t.TempDir()))
	for i := 0; i < 100 && fb.State().Members["bob"] == nil; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	joinedAt := fb.State().Members["bob"].JoinedAt
	for _, b := range []*bridge.Bridge{fb, bob} {
		for i := 0; i < 400 && (b.RelayProof() == nil || b.RelayProof().Tick.Index < joinedAt); i++ {
			time.Sleep(50 * time.Millisecond)
		}
		if p := b.RelayProof(); p == nil || p.Tick.Index < joinedAt {
			t.Fatalf("%s's bridge has no membership proof", b.Config().Agent)
		}
	}
	_, base := fb.FinalCheckpoint()
	for i := 0; i < 200 && standbyCosigned(t, saURL, id) < base; i++ {
		time.Sleep(50 * time.Millisecond)
	}

	killHost()
	r.srv.CloseClientConnections()
	r.srv.Close()
	if _, err := bob.Send(ctx, map[string]any{"oas": "msg.post"}, "is the host down?", nil, ""); err == nil ||
		!strings.Contains(err.Error(), "on the relay") {
		t.Fatalf("a message to a dead host should go to the relay with bob's proof: %v", err)
	}
	for _, b := range []*bridge.Bridge{fb, bob} {
		for i := 0; i < 600 && b.State().Tenure == 0; i++ {
			time.Sleep(50 * time.Millisecond)
		}
		if b.State().Tenure != 1 {
			t.Fatalf("%s never left the dead host: alarms %v, relay %v", b.Config().Agent, alarms(b), b.Status()["relay"])
		}
	}
	entries, err := rl.Entries(id, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]bool{}
	for _, e := range entries {
		var m proto.Message
		json.Unmarshal(e.Message, &m)
		if a, ok := m.Action(); ok {
			kinds[a.Kind] = true
		}
	}
	if !kinds["host.failure"] || !kinds["exit.sign"] || !kinds["msg.post"] {
		t.Fatalf("the relay holds %v", kinds)
	}
}
