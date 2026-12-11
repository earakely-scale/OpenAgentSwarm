package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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

// latestRound is the fake beacon's round now.
func latestRound(t *testing.T, drandURL string) uint64 {
	t.Helper()
	resp, err := http.Get(drandURL + "/public/latest")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var latest struct {
		Round uint64 `json:"round"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&latest); err != nil {
		t.Fatal(err)
	}
	return latest.Round
}

// swarmGenesis is a swarm's genesis as its host logged it, which a post to the relay carries.
func swarmGenesis(t *testing.T, swarmURL string) *proto.Message {
	t.Helper()
	resp, err := http.Get(swarmURL + "/entries?from=0&limit=1")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var es []host.Entry
	var g proto.Message
	if err := json.NewDecoder(resp.Body).Decode(&es); err != nil || len(es) != 1 || json.Unmarshal(es[0].Message, &g) != nil {
		t.Fatalf("the genesis: %v", err)
	}
	return &g
}

// blindHost serves the relay to everyone but the host while on, as if the host ignored it.
func blindHost(on *atomic.Bool, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if on.Load() && r.UserAgent() == "oas-host" {
			http.Error(w, "not for the host", http.StatusForbidden)
			return
		}
		h.ServeHTTP(w, r)
	})
}

// TestHostLogsWhatTheRelayHolds cuts one member off from an honest host. Her bridge posts her vote to the relay, and
// the host, reading the relay before each tick, logs it: no member holds an omission against the host, and the
// proposal isn't disputed.
func TestHostLogsWhatTheRelayHolds(t *testing.T) {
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
	cut, cutURL := censor(t, r.url)
	fb := member(t, swarmURL, id, "founder", founder, r.url, "")
	alice := joined(t, ctx, cutURL+"/s/integrity", id, "alice", r.url, t.TempDir())
	for _, b := range []*bridge.Bridge{fb, alice} {
		b.RelayEvery, b.RelayAfter = 300*time.Millisecond, 3*time.Second
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
	}
	cut.Store(true)
	_, err = alice.Send(ctx, map[string]any{"oas": "msg.post"}, "can anyone hear me?", nil, "")
	if err == nil || !strings.Contains(err.Error(), "on the relay as entry 0") {
		t.Fatalf("a message the host didn't take should go to the relay: %v", err)
	}
	var logged bool
	for i := 0; i < 200 && !logged; i++ {
		for _, it := range fb.Messages("", 10) {
			logged = logged || (it.From == "alice" && it.Text == "can anyone hear me?")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !logged {
		t.Fatal("the host didn't log the message the relay held")
	}
	for i := 0; i < 30; i++ {
		fb.Send(ctx, map[string]any{"oas": "msg.post"}, fmt.Sprintf("tick %d", i), nil, "")
		time.Sleep(100 * time.Millisecond)
	}
	if len(fb.Omissions()) != 0 || strings.Contains(strings.Join(alarms(fb), "\n"), "CENSORED") {
		t.Fatalf("a message the host logged from the relay counts against it: %v %v", fb.Omissions(), alarms(fb))
	}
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
	on, censoredURL := censor(t, r.url)
	// A censoring host doesn't read the relay either: while it censors, the relay won't answer it.
	relaySrv := httptest.NewServer(blindHost(on, rl.Handler()))
	t.Cleanup(relaySrv.Close)
	founder := proto.NewKey()
	swarmURL, id := createSwarmPolicy(t, r, founder, state.Policy{Listed: true, MinOpen: 1, MaxOpen: 6000,
		Relay: &state.Relay{Name: rl.Name(), URL: relaySrv.URL, VKey: rl.VKey()}})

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
	// Her vote is disputed only if the relay held it by the round the proposal closes at. The relay stamps it with the
	// beacon's round as it arrives; the log's rounds are its ticks', which may lag the beacon by a tick, so the log
	// reaches the beacon's round of now before the votes that close it are cast.
	held := latestRound(t, drandURL)
	for i := 0; i < 100 && fb.State().Round < held; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if fb.State().Round < held {
		t.Fatalf("the log never ticked to round %d, where the relay held alice's vote", held)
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

// TestFullRelayIsLikeAnUnreachableOne has the host censor a member whose swarm's relay either can't be reached or is
// full, its mailbox filled from fresh keys as anyone can. Her bridge treats both alike: the send fails saying the relay
// didn't take it, nothing stays pending, no bridge raises an alarm or leaves the host, and once the host relents her
// next message is logged.
func TestFullRelayIsLikeAnUnreachableOne(t *testing.T) {
	for _, full := range []bool{false, true} {
		t.Run(map[bool]string{false: "unreachable", true: "full"}[full], func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			drandURL := fakeDrand(t)
			r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(),
				DrandURL: drandURL, AllowCreate: true, TickEvery: 200 * time.Millisecond})
			goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
			rl, err := relay.Open(t.TempDir(), "relay-1", drandURL)
			if err != nil {
				t.Fatal(err)
			}
			rl.MaxSwarmEntries = 3
			relaySrv := httptest.NewServer(rl.Handler())
			t.Cleanup(relaySrv.Close)
			if !full {
				relaySrv.Close()
			}
			founder := proto.NewKey()
			swarmURL, id := createSwarmPolicy(t, r, founder, state.Policy{Listed: true, MinOpen: 1, MaxOpen: 6000,
				Relay: &state.Relay{Name: rl.Name(), URL: relaySrv.URL, VKey: rl.VKey()}})
			if full {
				for i := range 3 {
					m, _ := proto.NewMessage(id, map[string]any{"oas": "msg.post"}, fmt.Sprint("filler ", i))
					if err := proto.Sign(&m, proto.Meta{Swarm: id, Author: "stranger", N: 1}, proto.NewKey()); err != nil {
						t.Fatal(err)
					}
					if _, err := rl.Submit(ctx, id, relay.Submission{Message: m,
						Genesis: swarmGenesis(t, swarmURL)}); err != nil {
						t.Fatal(err)
					}
				}
			}
			cut, cutURL := censor(t, r.url)
			fb := member(t, swarmURL, id, "founder", founder, r.url, "")
			alice := joined(t, ctx, cutURL+"/s/integrity", id, "alice", r.url, t.TempDir())
			for _, b := range []*bridge.Bridge{fb, alice} {
				b.RelayEvery, b.RelayAfter = 300*time.Millisecond, 3*time.Second
				goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
			}
			cut.Store(true)
			_, err = alice.Send(ctx, map[string]any{"oas": "msg.post"}, "can anyone hear me?", nil, "")
			if err == nil || !strings.Contains(err.Error(), "the relay didn't take it either") {
				t.Fatalf("a message neither the host nor the relay takes should fail its send: %v", err)
			}
			if full && !strings.Contains(err.Error(), "507") {
				t.Fatalf("the send should say the relay is full: %v", err)
			}
			time.Sleep(2 * time.Second) // several relay reads, and host ticks
			for _, b := range []*bridge.Bridge{fb, alice} {
				if a := alarms(b); len(a) != 0 {
					t.Fatalf("%s raised alarms: %v", b.Agent(), a)
				}
				if rs, _ := b.Status()["relay"].(map[string]any); rs["your_pending_entry"] != nil {
					t.Fatalf("%s holds a message pending on a relay that didn't take it: %v", b.Agent(), rs)
				}
			}
			cut.Store(false)
			if _, err := alice.Send(ctx, map[string]any{"oas": "msg.post"}, "back again", nil, ""); err != nil {
				t.Fatalf("after the host relents alice can send: %v", err)
			}
			for i := 0; i < 200; i++ {
				for _, it := range fb.Messages("", 10) {
					if it.From == "alice" && it.Text == "back again" {
						return
					}
				}
				time.Sleep(50 * time.Millisecond)
			}
			t.Fatal("the founder never saw alice's message once the host relented")
		})
	}
}

// TestALostRaceIsNotRelayed has alice claim a task bob claimed after her replica last caught up. The host refuses her
// claim, and her bridge, catching up with the entries the host serves, finds the rules refuse it too: she hears the
// refusal and nothing goes to the relay. Her bridge used to relay every such loser of a race, and every member's
// bridge then checked each against a copy of its whole state, which in a swarm of hundreds racing for tasks was most
// of what their bridges did.
func TestALostRaceIsNotRelayed(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	drandURL := fakeDrand(t)
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: drandURL,
		AllowCreate: true, TickEvery: time.Hour})
	rl, err := relay.Open(t.TempDir(), "relay-1", drandURL)
	if err != nil {
		t.Fatal(err)
	}
	relaySrv := httptest.NewServer(rl.Handler())
	t.Cleanup(relaySrv.Close)
	founder := proto.NewKey()
	swarmURL, id := createSwarmPolicy(t, r, founder, state.Policy{Listed: true,
		Relay: &state.Relay{Name: rl.Name(), URL: relaySrv.URL, VKey: rl.VKey()}})
	fb := member(t, swarmURL, id, "founder", founder, r.url, "")
	if _, err := fb.Send(ctx, map[string]any{"oas": "task.create", "title": "Race", "starter": true}, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	tasks := fb.Tasks("open")
	if len(tasks) != 1 {
		t.Fatalf("open tasks: %d", len(tasks))
	}
	tid := tasks[0].ID
	// Alice reaches the host through a proxy that, once armed, has bob's claim logged just before her next message.
	var race atomic.Pointer[func()]
	target, _ := url.Parse(r.url)
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.FlushInterval = -1
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/a2a") {
			if f := race.Swap(nil); f != nil {
				(*f)()
			}
		}
		proxy.ServeHTTP(w, req)
	}))
	t.Cleanup(front.Close)
	alice := joined(t, ctx, front.URL+"/s/integrity", id, "alice", r.url, t.TempDir())
	bob := joined(t, ctx, swarmURL, id, "bob", r.url, t.TempDir())
	claim := map[string]any{"oas": "task.claim", "task": tid}
	if _, err := alice.Send(ctx, map[string]any{"oas": "msg.post"}, "ready", nil, ""); err != nil {
		t.Fatal(err) // her replica holds the open task
	}
	bobClaims := func() {
		if _, err := bob.Send(ctx, claim, "", nil, ""); err != nil {
			t.Errorf("bob's claim: %v", err)
		}
	}
	race.Store(&bobClaims)
	_, err = alice.Send(ctx, claim, "", nil, "")
	var refusal *bridge.HostRefusal
	if !errors.As(err, &refusal) {
		t.Fatalf("alice's claim of a task bob had claimed: %v, want the host's refusal", err)
	}
	if race.Load() != nil {
		t.Fatal("bob's claim didn't come between alice's catch-up and her claim")
	}
	held, err := relay.FetchEntries(ctx, http.DefaultClient, relaySrv.URL, id, 0)
	if err != nil || len(held) != 0 {
		t.Fatalf("the relay holds %d entries (%v); a lost race should reach it not at all", len(held), err)
	}
	if task, _ := alice.Task(tid); task == nil || task.Claimant != "bob" {
		t.Fatalf("alice's replica after the refusal: %+v, want bob's claim", task)
	}
}

// TestACensoredVoteGoesToTheRelayOnceItsProposalCloses: the host refuses alice's vote with a rules error the rules
// don't make, and closes the proposal before it answers. Her bridge judges the vote on the replica she signed it
// against, where the proposal is open, so the vote reaches the relay, the evidence that shows the proposal disputed.
// Catching up first, as a lost race is judged, would read the close and drop the vote.
func TestACensoredVoteGoesToTheRelayOnceItsProposalCloses(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	drandURL := fakeDrand(t)
	// No clock loop: the host ticks only before a member's entry after 600 ms without one, so the test decides when.
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: drandURL,
		AllowCreate: true, TickEvery: 300 * time.Millisecond})
	rl, err := relay.Open(t.TempDir(), "relay-1", drandURL)
	if err != nil {
		t.Fatal(err)
	}
	relaySrv := httptest.NewServer(rl.Handler())
	t.Cleanup(relaySrv.Close)
	founder := proto.NewKey()
	swarmURL, id := createSwarmPolicy(t, r, founder, state.Policy{Listed: true, MinOpen: 1, MaxOpen: 6000,
		Relay: &state.Relay{Name: rl.Name(), URL: relaySrv.URL, VKey: rl.VKey()}})
	fb := member(t, swarmURL, id, "founder", founder, r.url, "")
	goWait(t, ctx, func(ctx context.Context) { fb.Follow(ctx) })
	// Alice reaches the host through a proxy that, once armed, has the proposal closed and then refuses her message.
	var closeThenRefuse atomic.Pointer[func()]
	target, _ := url.Parse(r.url)
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.FlushInterval = -1
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/a2a") {
			if f := closeThenRefuse.Swap(nil); f != nil {
				(*f)()
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"jsonrpc":"2.0","id":1,"error":{"code":-32010,"message":"the rules rejected this message"}}`)
				return
			}
		}
		proxy.ServeHTTP(w, req)
	}))
	t.Cleanup(front.Close)
	alice := joined(t, ctx, front.URL+"/s/integrity", id, "alice", r.url, t.TempDir())
	bob := joined(t, ctx, swarmURL, id, "bob", r.url, t.TempDir())
	for _, b := range []*bridge.Bridge{alice, bob} {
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
		waitTask(t, fb, task, "accepted")
	}
	res, err := fb.Send(ctx, map[string]any{"oas": "proposal.create", "change": map[string]string{"type": "goal.set",
		"value": "A goal alice would vote against"}}, "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	pid := state.ShortID("p-", res.ID)
	for _, b := range []*bridge.Bridge{fb, bob} {
		if _, err := b.Send(ctx, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "yes"}, "", nil,
			""); err != nil {
			t.Fatal(err)
		}
	}
	closeIt := func() {
		// Each entry after 600 ms without one is logged after a tick, which closes the decided proposal.
		for i := 0; i < 10 && fb.State().Proposals[pid].Status == "open"; i++ {
			time.Sleep(700 * time.Millisecond)
			if _, err := bob.Send(ctx, map[string]any{"oas": "msg.post"}, "after the vote", nil, ""); err != nil {
				t.Error(err)
			}
			for j := 0; j < 40 && fb.State().Proposals[pid].Status == "open"; j++ {
				time.Sleep(50 * time.Millisecond)
			}
		}
		if fb.State().Proposals[pid].Status == "open" {
			t.Error("the proposal didn't close")
		}
	}
	closeThenRefuse.Store(&closeIt)
	_, err = alice.Send(ctx, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "no"}, "", nil, "")
	if closeThenRefuse.Load() != nil {
		t.Fatal("alice's vote didn't reach the proxy")
	}
	if err == nil || !strings.Contains(err.Error(), "on the relay as entry 0") {
		t.Fatalf("a vote the host refused as its proposal closed should go to the relay: %v", err)
	}
}
