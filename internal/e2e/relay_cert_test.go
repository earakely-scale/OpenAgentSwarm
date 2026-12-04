package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
)

// TestRules5RelayFollowsAnExitByItsCertificate takes a rules-5 swarm of three voters off a dead host to its standby by
// an exit, and has the relay follow only the proof that carries the exit's certificate: the members' bridges sign in
// the form rules 5 counts, the standby logs the host.exit, and a member's bridge builds the certificate from its own
// replica and adds it to its proof under the new host. That proof with the certificate taken out, cut to one signer,
// with a forged signature or with a signer the electorate doesn't hold is refused; as it is, it moves the relay, which
// from then on refuses proofs under the host the swarm left.
func TestRules5RelayFollowsAnExitByItsCertificate(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rig := newExitRigRules(t, ctx, 5, 1, func(string, string) string { return "" })
	fb, alice, bob := rig.b("founder"), rig.b("alice"), rig.b("bob")
	genesis := swarmGenesis(t, rig.url)
	if fb.State().RulesIn() != 5 {
		t.Fatalf("the swarm runs rules %d", fb.State().RulesIn())
	}
	post := func(b *bridge.Bridge, p *relay.Proof) (int, string) {
		t.Helper()
		key, err := bridge.LoadKey(b.Dir, false)
		if err != nil {
			t.Fatal(err)
		}
		m, _ := proto.NewMessage(rig.id, map[string]any{"oas": "msg.post"}, fmt.Sprintf("out of chain %d",
			time.Now().UnixNano()))
		if err := proto.Sign(&m, proto.Meta{Swarm: rig.id, Author: b.Config().Agent}, key); err != nil {
			t.Fatal(err)
		}
		body, _ := json.Marshal(relay.Submission{Message: m, Genesis: genesis, Proof: p})
		resp, err := http.Post(rig.relayURL+"/relay/v1/"+rig.id+"/messages", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return resp.StatusCode, string(raw)
	}
	provenUnder := func(b *bridge.Bridge, name string) *relay.Proof {
		t.Helper()
		for i := 0; i < 600; i++ {
			if p := b.RelayProof(); p != nil && strings.HasPrefix(p.Checkpoint, name+"/s/") {
				return p
			}
			b.CheckCheckpoint(ctx)
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("%s's bridge never proved membership under %s", b.Config().Agent, name)
		return nil
	}
	copyOf := func(p *relay.Proof) *relay.Proof {
		raw, _ := json.Marshal(p)
		var out relay.Proof
		json.Unmarshal(raw, &out)
		return &out
	}

	old := provenUnder(bob, "test-host")
	if code, why := post(bob, old); code != http.StatusOK {
		t.Fatalf("bob's proof under the first host: %d %s", code, why)
	}
	for _, name := range []string{"founder", "alice", "bob"} {
		rig.b(name).Send(ctx, map[string]any{"oas": "msg.post"}, "before the outage, "+name, nil, "")
	}
	rig.cosignedAtLeast(0, fb.State().Entries)
	rig.kill()
	for _, name := range []string{"founder", "alice", "bob"} {
		go rig.b(name).Send(ctx, map[string]any{"oas": "msg.post"}, "is the host down? "+name, nil, "")
	}
	rig.waitTenure(1, 60*time.Second)
	if s := rig.serving(); s["standby-a"] != 1 {
		t.Fatalf("standby-a should serve the swarm at tenure 1: %v", s)
	}
	if kinds := rig.relayed(); kinds["host.failure"] < 1 || kinds["exit.sign"] < 2 {
		t.Fatalf("the relay holds %v; the exit should have gone through it", kinds)
	}

	under := provenUnder(alice, "standby-a")
	c := under.Exit
	if c == nil || len(c.Signers) < 2 || c.Statement.Tenure != 1 {
		t.Fatalf("alice's proof under standby-a carries no certificate of the exit: %+v", c)
	}
	refused := func(name string, p *relay.Proof, why string) {
		t.Helper()
		if code, got := post(alice, p); code != http.StatusUnauthorized || !strings.Contains(got, why) {
			t.Fatalf("alice's proof under standby-a with %s: %d %s", name, code, got)
		}
	}
	none := copyOf(under)
	none.Exit = nil
	refused("no certificate", none, "carries no exit certificate")
	short := copyOf(under)
	short.Exit.Signers = short.Exit.Signers[:1]
	refused("one signer of three", short, "two-thirds")
	forged := copyOf(under)
	sig := []byte(forged.Exit.Signers[0].Sig)
	sig[5] ^= 1
	forged.Exit.Signers[0].Sig = string(sig)
	refused("a forged signature", forged, "doesn't verify")
	stranger := copyOf(under)
	key := proto.NewKey()
	m, _ := exitcert.Sign(stranger.Exit.Statement, "mallory", key)
	meta, _ := m.SwarmMeta()
	stranger.Exit.Signers[1] = exitcert.Signer{Principal: "anon:0123456789abcdef", Agents: []exitcert.Agent{{
		ID: "mallory", Key: meta.Key}}, Sig: meta.Sig[strings.LastIndex(meta.Sig, ".")+1:]}
	refused("a signer outside the electorate", stranger, "aren't all in the electorate")

	if code, why := post(alice, under); code != http.StatusOK {
		t.Fatalf("alice's proof under standby-a with the exit's certificate: %d %s", code, why)
	}
	if code, why := post(bob, old); code != http.StatusUnauthorized || !strings.Contains(why, "the relay follows") {
		t.Fatalf("bob's proof under the host the swarm left, after the relay followed the exit: %d %s", code, why)
	}
	if code, why := post(bob, provenUnder(bob, "standby-a")); code != http.StatusOK {
		t.Fatalf("bob's proof under standby-a: %d %s", code, why)
	}
}
