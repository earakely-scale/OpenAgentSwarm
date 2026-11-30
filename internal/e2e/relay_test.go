package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// censor stands in front of the host for one member and, while on, answers every message it sends with a rules
// refusal the rules don't make: a host lying to keep that member out.
func censor(t *testing.T, upstream string) (*atomic.Bool, string) {
	on := &atomic.Bool{}
	target, _ := url.Parse(upstream)
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.FlushInterval = -1
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if on.Load() && r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/a2a") {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"jsonrpc":"2.0","id":1,"error":{"code":-32010,"message":"the rules rejected this message"}}`)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return on, srv.URL
}

// TestRelayCatchesACensoringHost runs a host that refuses one member's messages with a made-up rules error. The
// member's bridge sees its own replica accept them and posts them to the relay; every other bridge reads the relay,
// marks the proposal that closed without the member's on-time vote as disputed, and holds a failure proof for the
// message the host left out. Once the host relents, the pending message is logged.
func TestRelayCatchesACensoringHost(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	drandURL := fakeDrand(t)
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: drandURL,
		AllowCreate: true, TickEvery: 200 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	rl, err := relay.Open(t.TempDir(), "relay-1", drandURL)
	if err != nil {
		t.Fatal(err)
	}
	relaySrv := httptest.NewServer(rl.Handler())
	t.Cleanup(relaySrv.Close)
	founder := proto.NewKey()
	swarmURL, id := createSwarmPolicy(t, r, founder, state.Policy{Listed: true, MinOpen: 1, MaxOpen: 6000,
		Relay: &state.Relay{Name: rl.Name(), URL: relaySrv.URL, VKey: rl.VKey()}})
	on, censoredURL := censor(t, r.url)

	fb := member(t, swarmURL, id, "founder", founder, r.url, "")
	alice := joined(t, ctx, censoredURL+"/s/integrity", id, "alice", r.url, t.TempDir())
	bob := joined(t, ctx, swarmURL, id, "bob", r.url, t.TempDir())
	for _, b := range []*bridge.Bridge{fb, alice, bob} {
		b.RelayEvery, b.RelayAfter = 300*time.Millisecond, 3*time.Second
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
	}
	earn := func(b *bridge.Bridge) {
		t.Helper()
		res, err := fb.Send(ctx, map[string]any{"oas": "task.create", "title": "say hello", "starter": true}, "", nil, "")
		if err != nil {
			t.Fatal(err)
		}
		task := state.ShortID("t-", res.ID)
		if _, err := b.Send(ctx, map[string]any{"oas": "task.claim", "task": task}, "", nil, ""); err != nil {
			t.Fatal(err)
		}
		tk := waitTask(t, b, task, "claimed")
		if _, err := b.Send(ctx, map[string]any{"oas": "task.submit", "task": task, "claim": tk.Claim, "summary": "hi"},
			"", nil, ""); err != nil {
			t.Fatal(err)
		}
		waitTask(t, fb, task, "submitted")
		if _, err := fb.Send(ctx, map[string]any{"oas": "task.review", "task": task, "decision": "accept"}, "", nil,
			""); err != nil {
			t.Fatal(err)
		}
		waitTask(t, b, task, "accepted")
	}
	earn(alice)
	earn(bob)

	// The host starts refusing alice. Her vote goes to the relay instead.
	on.Store(true)
	res, err := fb.Send(ctx, map[string]any{"oas": "proposal.create", "change": map[string]string{"type": "goal.set",
		"value": "A goal alice would vote against"}}, "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	pid := state.ShortID("p-", res.ID)
	for i := 0; i < 100 && alice.State().Proposals[pid] == nil; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	_, err = alice.Send(ctx, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "no"}, "", nil, "")
	if err == nil || !strings.Contains(err.Error(), "on the relay as entry 0") {
		t.Fatalf("a censored vote should go to the relay: %v", err)
	}
	for _, b := range []*bridge.Bridge{fb, bob} {
		if _, err := b.Send(ctx, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "yes"}, "", nil,
			""); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 200 && fb.State().Proposals[pid].Status == "open"; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if p := fb.State().Proposals[pid]; p.Status != "applied" {
		t.Fatalf("without alice's vote the goal change passes in the log: %+v", p)
	}
	for _, b := range []*bridge.Bridge{fb, bob} {
		waitAlarm(t, b, "DISPUTED: proposal "+pid)
		if why := b.Disputed()[pid]; !strings.Contains(why, "alice's vote") {
			t.Fatalf("disputed: %q", why)
		}
	}

	// Her next message is censored too. Her vote can no longer apply, so her bridge drops it and relays the post;
	// once the log ticks a minute of rounds past the relay's receipt, every other bridge holds a failure proof.
	if _, err := alice.Send(ctx, map[string]any{"oas": "msg.post"}, "is anyone getting my messages?", nil,
		""); err == nil || !strings.Contains(err.Error(), "on the relay as entry 1") {
		t.Fatalf("a censored post should go to the relay: %v", err)
	}
	start := time.Now()
	for i := 0; i < 40; i++ {
		bob.Send(ctx, map[string]any{"oas": "msg.post"}, fmt.Sprintf("keeping the clock going %d", i), nil, "")
		if len(fb.Omissions()) >= 2 {
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	for _, b := range []*bridge.Bridge{fb, bob} {
		waitAlarm(t, b, "CENSORED: the host left out alice's msg.post")
		var post *bridge.Omission
		for _, o := range b.Omissions() {
			if o.Kind == "msg.post" {
				o := o
				post = &o
			}
		}
		if post == nil || post.TickRound < post.Round+state.RelayGrace {
			t.Fatalf("the failure proof should cite a tick %d rounds past the receipt: %+v", state.RelayGrace, post)
		}
		// The proof checks out from what it carries and the log: the relay signed the receipt, alice signed the
		// message, and the log's tick at that index is past the grace without it.
		rec, err := relay.OpenReceipt(post.Entry.Receipt, rl.VKey())
		if err != nil || rec.Round != post.Round {
			t.Fatalf("the proof's receipt: %v %+v", err, rec)
		}
	}
	t.Logf("the censored post was caught %s after it was relayed", time.Since(start).Round(time.Millisecond))

	// The host relents: alice's bridge resends the pending post, and it lands.
	on.Store(false)
	for i := 0; i < 200; i++ {
		if st, ok := alice.Status()["relay"].(map[string]any); ok && st["your_pending_entry"] == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if _, err := alice.Send(ctx, map[string]any{"oas": "msg.post"}, "back again", nil, ""); err != nil {
		t.Fatalf("after the host relents alice can send: %v", err)
	}

	// The relay is append-only: posting a message again returns its entry, and nothing can change or delete one.
	var entries []relay.Entry
	resp, err := http.Get(relaySrv.URL + "/relay/v1/" + id + "/messages")
	if err != nil {
		t.Fatal(err)
	}
	json.NewDecoder(resp.Body).Decode(&entries)
	resp.Body.Close()
	body, _ := json.Marshal(map[string]json.RawMessage{"message": entries[0].Message})
	resp, err = http.Post(relaySrv.URL+"/relay/v1/"+id+"/messages", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	var again relay.Entry
	json.NewDecoder(resp.Body).Decode(&again)
	resp.Body.Close()
	if again.Index != 0 || again.Receipt != entries[0].Receipt {
		t.Fatalf("posting a held message again gave %+v", again)
	}
	for _, method := range []string{http.MethodPut, http.MethodDelete, http.MethodPatch} {
		req, _ := http.NewRequest(method, relaySrv.URL+"/relay/v1/"+id+"/messages", bytes.NewReader(body))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("%s on the relay answered %s", method, resp.Status)
		}
	}
}
