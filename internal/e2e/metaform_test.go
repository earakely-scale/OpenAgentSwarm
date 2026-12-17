package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// metaForm writes m's swarm metadata another way its signature still covers, one of three by k: with a key the
// metadata doesn't have, with a field named in another case, or with a field written twice, the later copy read.
func metaForm(k int, m proto.Message) proto.Message {
	raw := string(m.Metadata[proto.ExtURI])
	switch k % 3 {
	case 0:
		raw = `{"x":0,` + raw[1:]
	case 1:
		raw = strings.Replace(raw, `"author":`, `"Author":`, 1)
	default:
		raw = strings.Replace(raw, `"n":`, `"N":0,"n":`, 1)
	}
	c := m
	c.Metadata = maps.Clone(m.Metadata)
	c.Metadata[proto.ExtURI] = json.RawMessage(raw)
	return c
}

// postRelay posts m to the relay at relayURL for swarm id, with the swarm's genesis, as anyone holding a member's
// signed message can.
func postRelay(t *testing.T, relayURL, id string, m proto.Message, genesis *proto.Message) {
	t.Helper()
	body, _ := json.Marshal(relay.Submission{Message: m, Genesis: genesis})
	resp, err := http.Post(relayURL+"/relay/v1/"+id+"/messages", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	out, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("posting to the relay: %s %s", resp.Status, out)
	}
}

// relayEntries reads a swarm's mailbox on a relay, from entry from on.
func relayEntries(relayURL, id string, from int64) ([]relay.Entry, error) {
	resp, err := http.Get(fmt.Sprintf("%s/relay/v1/%s/messages?from=%d", relayURL, id, from))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var es []relay.Entry
	return es, json.NewDecoder(resp.Body).Decode(&es)
}

// loggedMessage is entry i of b's log.
func loggedMessage(t *testing.T, b *bridge.Bridge, i int64) proto.Message {
	t.Helper()
	for n := 0; n < 200 && b.State().Entries <= i; n++ {
		time.Sleep(50 * time.Millisecond)
	}
	es := b.Entries(i, 1)
	var m proto.Message
	if len(es) != 1 || json.Unmarshal(es[0].Raw, &m) != nil {
		t.Fatalf("%s holds no entry %d", b.Config().Agent, i)
	}
	return m
}

// settledAlarms fails the test on any alarm about the log's integrity, a disputed proposal or an omission b holds.
func settledAlarms(t *testing.T, b *bridge.Bridge) {
	t.Helper()
	for _, a := range alarms(b) {
		for _, bad := range []string{"DISPUTED", "CENSORED", "FORK", "another entry"} {
			if strings.Contains(a, bad) {
				t.Fatalf("%s raised %q", b.Config().Agent, a)
			}
		}
	}
	if d, o := b.Disputed(), b.Omissions(); len(d) != 0 || len(o) != 0 {
		t.Fatalf("%s holds disputes %v and omissions %v", b.Config().Agent, d, o)
	}
}

// TestARelayCopyOfALoggedVoteIsTheLoggedVote has a vote logged, and then a copy of it with its swarm metadata written
// another way posted to the relay before the proposal closes. The relay keeps the copy as the rules read it, which is
// the logged vote, and every bridge matches it to the log by that form: the proposal closes undisputed, no bridge holds
// an omission, and no exit notice reaches the relay.
func TestARelayCopyOfALoggedVoteIsTheLoggedVote(t *testing.T) {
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
		Voting: "all", Relay: &state.Relay{Name: rl.Name(), URL: relaySrv.URL, VKey: rl.VKey()}})
	fb := member(t, swarmURL, id, "founder", founder, r.url, "")
	alice := joined(t, ctx, swarmURL, id, "alice", r.url, t.TempDir())
	bob := joined(t, ctx, swarmURL, id, "bob", r.url, t.TempDir())
	all := []*bridge.Bridge{fb, alice, bob}
	for _, b := range all {
		b.RelayEvery, b.RelayAfter = 300*time.Millisecond, 3*time.Second
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
	}
	res, err := fb.Send(ctx, map[string]any{"oas": "proposal.create", "change": map[string]string{"type": "goal.set",
		"value": "A goal alice votes against"}}, "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	pid := state.ShortID("p-", res.ID)
	for i := 0; i < 100 && alice.State().Proposals[pid] == nil; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	vote, err := alice.Send(ctx, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "no"}, "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	copied := metaForm(0, loggedMessage(t, fb, vote.Index))
	if cid, _, _ := proto.ID(copied); cid == vote.ID {
		t.Fatal("the copy has the vote's id")
	}
	postRelay(t, relaySrv.URL, id, copied, swarmGenesis(t, swarmURL))
	held := latestRound(t, drandURL)
	for i := 0; i < 100 && fb.State().Round < held; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if fb.State().Round < held {
		t.Fatalf("the log never ticked to round %d, where the relay held the copy", held)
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
	if p := fb.State().Proposals[pid]; p.Status == "open" || p.Votes["alice"] != "no" {
		t.Fatalf("the proposal: %+v", p)
	}
	// Each bridge reads the relay every 300 ms: a few seconds is many reads past the close.
	for end := time.Now().Add(4 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		for _, b := range all {
			settledAlarms(t, b)
		}
	}
	if fb.State().Tenure != 0 {
		t.Fatalf("the members left the host: %v", alarms(fb))
	}
	es, err := rl.Entries(id, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range es {
		var m proto.Message
		json.Unmarshal(e.Message, &m)
		if a, _ := m.Action(); a.Kind == "host.failure" || a.Kind == "exit.sign" {
			t.Fatalf("relay entry %d is a %s", e.Index, a.Kind)
		}
		if eid, _, _ := proto.ID(m); eid != vote.ID {
			t.Fatalf("relay entry %d is %s, not the vote as the rules read it, %s", e.Index, eid, vote.ID)
		}
	}
	if len(es) != 1 {
		t.Fatalf("the relay holds %d entries, want the one copy", len(es))
	}
}

// TestACopyThatReachesTheHostFirstIsLoggedAsItsAuthorSignedIt has a copy of each of alice's task.create and
// proposal.create, its swarm metadata written another way, reach the host just before her own. The host logs the copy
// as the rules read it, which is her message, and refuses hers as already in its chain; her bridge finds hers logged.
// The ids she gets back are her messages' own, and the task and proposal they name are the ones the log made: bob
// claims the task, and the proposal closes on everyone's votes.
func TestACopyThatReachesTheHostFirstIsLoggedAsItsAuthorSignedIt(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	drandURL := fakeDrand(t)
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: drandURL,
		AllowCreate: true, TickEvery: 200 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	founder := proto.NewKey()
	swarmURL, id := createSwarmPolicy(t, r, founder, state.Policy{Listed: true, MinOpen: 1, MaxOpen: 6000,
		Voting: "all"})
	target, _ := url.Parse(r.url)
	proxy := httputil.NewSingleHostReverseProxy(target)
	var mu sync.Mutex
	var own, copies []string
	race := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/a2a") {
			body, _ := io.ReadAll(req.Body)
			req.Body, req.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
			var rpc struct {
				Params struct{ Message proto.Message }
			}
			if json.Unmarshal(body, &rpc) == nil {
				m := rpc.Params.Message
				if a, ok := m.Action(); ok && (a.Kind == "task.create" || a.Kind == "proposal.create") {
					mu.Lock()
					c := metaForm(len(copies), m)
					oid, _, _ := proto.ID(m)
					cid, _, _ := proto.ID(c)
					own, copies = append(own, oid), append(copies, cid)
					mu.Unlock()
					if _, err := bridge.SendMessage(req.Context(), http.DefaultClient, swarmURL, c); err != nil {
						t.Errorf("the copy: %v", err)
					}
				}
			}
		}
		proxy.ServeHTTP(w, req)
	}))
	t.Cleanup(race.Close)
	fb := member(t, swarmURL, id, "founder", founder, r.url, "")
	alice := joined(t, ctx, race.URL+"/s/integrity", id, "alice", r.url, t.TempDir())
	bob := joined(t, ctx, swarmURL, id, "bob", r.url, t.TempDir())
	all := []*bridge.Bridge{fb, alice, bob}
	for _, b := range all {
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
	}
	task, err := alice.Send(ctx, map[string]any{"oas": "task.create", "title": "say hello", "starter": true}, "", nil,
		"")
	if err != nil {
		t.Fatalf("alice's task.create: %v", err)
	}
	prop, err := alice.Send(ctx, map[string]any{"oas": "proposal.create", "change": map[string]string{
		"type": "goal.set", "value": "A goal alice proposes"}}, "", nil, "")
	if err != nil {
		t.Fatalf("alice's proposal.create: %v", err)
	}
	mu.Lock()
	if len(own) != 2 || task.ID != own[0] || prop.ID != own[1] || copies[0] == own[0] || copies[1] == own[1] {
		t.Fatalf("alice got %s and %s back for her own %v, the copies being %v", task.ID, prop.ID, own, copies)
	}
	mu.Unlock()
	for _, res := range []bridge.Result{task, prop} {
		if gid, _, _ := proto.ID(loggedMessage(t, fb, res.Index)); gid != res.ID {
			t.Fatalf("entry %d is %s, not alice's message %s", res.Index, gid, res.ID)
		}
	}
	tid, pid := state.ShortID("t-", task.ID), state.ShortID("p-", prop.ID)
	waitTask(t, bob, tid, "open")
	if _, err := bob.Send(ctx, map[string]any{"oas": "task.claim", "task": tid}, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	waitTask(t, alice, tid, "claimed")
	for _, b := range all {
		for i := 0; i < 100 && b.State().Proposals[pid] == nil; i++ {
			time.Sleep(50 * time.Millisecond)
		}
		if _, err := b.Send(ctx, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "yes"}, "", nil,
			""); err != nil && !strings.Contains(err.Error(), "proposal "+pid+" is ") {
			t.Fatalf("%s: %v", b.Config().Agent, err)
		}
	}
	for i := 0; i < 200 && fb.State().Proposals[pid].Status == "open"; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if p := fb.State().Proposals[pid]; p.Status == "open" {
		t.Fatalf("alice's proposal didn't close: %+v", p)
	}
	for _, b := range all {
		settledAlarms(t, b)
	}
}

// TestACopyOfAVoteRefusedAsItsProposalClosesIsTheSameRelayEntry has alice's vote reach the host just after the tick that
// closes its proposal, so her bridge posts it to the relay. A copy of her vote with its metadata written another way,
// posted to the relay after it, is the same relay entry: the log never holds her vote, and each bridge's findings on
// the relay's entries name it once, not once per copy.
func TestACopyOfAVoteRefusedAsItsProposalClosesIsTheSameRelayEntry(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var round atomic.Uint64
	round.Store(1000)
	drand := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serveDrand(w, r, round.Load())
	}))
	t.Cleanup(drand.Close)
	// No clock loop: the host ticks only before a member's entry after 600 ms without one.
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: drand.URL,
		AllowCreate: true, TickEvery: 300 * time.Millisecond})
	rl, err := relay.Open(t.TempDir(), "relay-1", drand.URL)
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
	// Alice reaches the host through a proxy that, once armed, keeps her message and has the proposal closed before
	// passing it on.
	var closeFirst atomic.Pointer[func()]
	var held atomic.Pointer[proto.Message]
	target, _ := url.Parse(r.url)
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.FlushInterval = -1
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/a2a") {
			if f := closeFirst.Swap(nil); f != nil {
				body, _ := io.ReadAll(req.Body)
				var rpc struct {
					Params struct{ Message proto.Message }
				}
				if json.Unmarshal(body, &rpc) == nil {
					held.Store(&rpc.Params.Message)
				}
				(*f)()
				req.Body, req.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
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
		"value": "A goal"}}, "", nil, "")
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
		round.Store(1005)
		for i := 0; i < 10 && fb.State().Proposals[pid].Status == "open"; i++ {
			time.Sleep(700 * time.Millisecond)
			if _, err := bob.Send(ctx, map[string]any{"oas": "msg.post"}, "after the votes", nil, ""); err != nil {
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
	closeFirst.Store(&closeIt)
	_, err = alice.Send(ctx, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "yes"}, "", nil, "")
	if err == nil || !strings.Contains(err.Error(), "on the relay as entry 0") {
		t.Fatalf("alice's vote, refused as its proposal closed, should be on the relay: %v", err)
	}
	postRelay(t, relaySrv.URL, id, metaForm(1, *held.Load()), swarmGenesis(t, swarmURL))
	es, err := relayEntries(relaySrv.URL, id, 0)
	if err != nil || len(es) != 1 {
		t.Fatalf("the relay holds %d entries (%v), want her vote once", len(es), err)
	}

	for i := 0; i < 100 && len(fb.Disputed()) == 0; i++ {
		time.Sleep(100 * time.Millisecond)
	}
	if d := fb.Disputed(); len(d) != 1 || d[pid] == "" {
		t.Fatalf("founder's disputes: %v, want %s", d, pid)
	}
	round.Store(1005 + state.RelayGrace + 5)
	time.Sleep(700 * time.Millisecond)
	if _, err := bob.Send(ctx, map[string]any{"oas": "msg.post"}, "a minute on", nil, ""); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 100 && len(fb.Omissions()) == 0; i++ {
		time.Sleep(100 * time.Millisecond)
	}
	time.Sleep(time.Second)
	if o := fb.Omissions(); len(o) != 1 {
		t.Fatalf("founder holds %d omissions, want one: %v", len(o), alarms(fb))
	}
	for i := int64(0); i < fb.State().Entries; i++ {
		m := loggedMessage(t, fb, i)
		if a, ok := m.Action(); ok && a.Kind == "vote.cast" {
			if meta, err := m.SwarmMeta(); err == nil && meta.Author == "alice" {
				t.Fatalf("entry %d is alice's vote", i)
			}
		}
	}
}
