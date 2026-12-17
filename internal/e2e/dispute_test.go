package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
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

// steppedDrand serves drand rounds the test sets, from 1000.
func steppedDrand(t *testing.T) (*atomic.Uint64, string) {
	round := &atomic.Uint64{}
	round.Store(1000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serveDrand(w, r, round.Load())
	}))
	t.Cleanup(srv.Close)
	return round, srv.URL
}

// tickTo sets the beacon to round n and waits until each bridge's replica holds a tick at it, poke posting a message
// every 700 ms meanwhile: a quiet host ticks only after an entry, at the round its drand client last read, which it
// keeps for a second, and a host with no clock loop only before an entry 600 ms after the last.
func tickTo(t *testing.T, ctx context.Context, round *atomic.Uint64, n uint64, poke *bridge.Bridge,
	bs ...*bridge.Bridge) {
	t.Helper()
	round.Store(n)
	for i := 0; ; i++ {
		behind := false
		for _, b := range bs {
			behind = behind || b.State().Round < n
		}
		if !behind {
			return
		}
		if i == 20 {
			t.Fatalf("the replicas never ticked to round %d", n)
		}
		if _, err := poke.Send(ctx, map[string]any{"oas": "msg.post"}, fmt.Sprintf("at round %d", n), nil, ""); err != nil {
			t.Fatal(err)
		}
		time.Sleep(700 * time.Millisecond)
	}
}

// readRelay has each bridge read the relay now, as it does every RelayEvery. A read that begins with its own loop's
// fails when that one takes the same entries first, so it reads again.
func readRelay(t *testing.T, ctx context.Context, bs ...*bridge.Bridge) {
	t.Helper()
	for _, b := range bs {
		var err error
		for i := 0; i < 20; i++ {
			if err = b.ReadRelay(ctx); err == nil {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if err != nil {
			t.Fatalf("%s reading the relay: %v", b.Agent(), err)
		}
	}
}

// relayRound is the round the relay's receipt for entry i of swarm id names.
func relayRound(t *testing.T, relayURL, id string, i int64, vkey string) uint64 {
	t.Helper()
	es, err := relayEntries(relayURL, id, i)
	if err != nil || len(es) == 0 {
		t.Fatalf("relay entry %d: %v", i, err)
	}
	rec, err := relay.OpenReceipt(es[0].Receipt, vkey)
	if err != nil {
		t.Fatal(err)
	}
	return rec.Round
}

// voteRig is a rules-2 swarm whose three members (the founder, alice and bob) all vote, on a host ticking every 200 ms
// at the drand round the test sets, with a relay.
type voteRig struct {
	ctx            context.Context
	round          *atomic.Uint64
	url, id        string
	relayURL, vkey string
	fb, alice, bob *bridge.Bridge
}

// newVoteRig starts a voteRig in which alice reaches the host at the URL front gives for the host's, and the relay
// won't answer the host while blind is on. Alice's bridge doesn't follow the log: her replica catches up only as she
// sends, as a member's who checks in now and then.
func newVoteRig(t *testing.T, front func(hostURL string) string, blind *atomic.Bool) *voteRig {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	v := &voteRig{ctx: ctx}
	round, drandURL := steppedDrand(t)
	v.round = round
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: drandURL,
		AllowCreate: true, TickEvery: 200 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	rl, err := relay.Open(t.TempDir(), "relay-1", drandURL)
	if err != nil {
		t.Fatal(err)
	}
	relaySrv := httptest.NewServer(blindHost(blind, rl.Handler()))
	t.Cleanup(relaySrv.Close)
	v.relayURL, v.vkey = relaySrv.URL, rl.VKey()
	founder := proto.NewKey()
	v.url, v.id = createSwarmPolicy(t, r, founder, state.Policy{Listed: true, Voting: "all", MinOpen: 1, MaxOpen: 6000,
		Relay: &state.Relay{Name: rl.Name(), URL: relaySrv.URL, VKey: rl.VKey()}})
	v.fb = member(t, v.url, v.id, "founder", founder, r.url, "")
	v.alice = joined(t, ctx, front(r.url)+"/s/integrity", v.id, "alice", r.url, t.TempDir())
	v.bob = joined(t, ctx, v.url, v.id, "bob", r.url, t.TempDir())
	for _, b := range []*bridge.Bridge{v.fb, v.alice, v.bob} {
		b.RelayEvery, b.RelayAfter = 300*time.Millisecond, 3*time.Second
	}
	for _, b := range []*bridge.Bridge{v.fb, v.bob} {
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
	}
	waitFor(t, "alice and bob to join", func() bool { return len(v.fb.State().Members) == 3 })
	return v
}

func (v *voteRig) send(t *testing.T, b *bridge.Bridge, action map[string]any) string {
	t.Helper()
	res, err := b.Send(v.ctx, action, "", nil, "")
	if err != nil {
		t.Fatalf("%s: %v", b.Agent(), err)
	}
	return res.ID
}

func (v *voteRig) propose(t *testing.T) string {
	t.Helper()
	pid := state.ShortID("p-", v.send(t, v.fb, map[string]any{"oas": "proposal.create",
		"change": map[string]string{"type": "goal.set", "value": "A goal alice would vote against"}}))
	waitFor(t, "bob's replica to hold the proposal", func() bool { return v.bob.State().Proposals[pid] != nil })
	return pid
}

func (v *voteRig) yes(t *testing.T, b *bridge.Bridge, pid string) {
	t.Helper()
	v.send(t, b, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "yes"})
}

// TestAVoteDisputesItsProposalOnlyIfTheHostOwedIt has alice's vote on an open proposal reach the relay, and the
// proposal close without it. Late: her vote reaches an honest host just after the vote that closes the proposal, and
// her bridge posts it to the relay in the closing round. The host couldn't have logged it, so a minute of rounds on no
// bridge disputes the proposal or holds an omission. Owed: a host that refuses alice and doesn't read the relay
// leaves her vote out of a tick a minute of rounds past the relay's receipt, with the proposal still open, and the
// proposal then closes without it. Every bridge disputes the proposal, naming her vote, and holds the omission.
func TestAVoteDisputesItsProposalOnlyIfTheHostOwedIt(t *testing.T) {
	t.Run("late", func(t *testing.T) {
		t.Parallel()
		var closeFirst atomic.Pointer[func()]
		v := newVoteRig(t, func(hostURL string) string {
			target, _ := url.Parse(hostURL)
			proxy := httputil.NewSingleHostReverseProxy(target)
			proxy.FlushInterval = -1
			front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/a2a") {
					if f := closeFirst.Swap(nil); f != nil {
						body, _ := io.ReadAll(req.Body)
						(*f)()
						req.Body, req.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
					}
				}
				proxy.ServeHTTP(w, req)
			}))
			t.Cleanup(front.Close)
			return front.URL
		}, &atomic.Bool{})
		pid := v.propose(t)
		v.yes(t, v.fb, pid)
		tickTo(t, v.ctx, v.round, 1002, v.bob, v.fb, v.bob)
		closeIt := func() {
			if _, err := v.bob.Send(v.ctx, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "yes"}, "", nil,
				""); err != nil {
				t.Error(err)
			}
			for i := 0; i < 200 && v.fb.State().Proposals[pid].Status == "open"; i++ {
				time.Sleep(25 * time.Millisecond)
			}
			if v.fb.State().Proposals[pid].Status == "open" {
				t.Error("bob's vote didn't close the proposal")
			}
		}
		closeFirst.Store(&closeIt)
		_, err := v.alice.Send(v.ctx, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "no"}, "", nil, "")
		if err == nil || !strings.Contains(err.Error(), "on the relay as entry 0") {
			t.Fatalf("alice's vote, refused as its proposal closed, should be on the relay: %v", err)
		}
		held := relayRound(t, v.relayURL, v.id, 0, v.vkey)
		if closed := v.fb.State().Round; held > closed {
			t.Fatalf("the relay held alice's vote from round %d, after the proposal closed at round %d", held, closed)
		}
		readRelay(t, v.ctx, v.fb, v.bob)
		tickTo(t, v.ctx, v.round, held+state.RelayGrace+5, v.bob, v.fb, v.bob)
		readRelay(t, v.ctx, v.fb, v.bob)
		tickTo(t, v.ctx, v.round, held+state.RelayGrace+10, v.bob, v.fb, v.bob)
		readRelay(t, v.ctx, v.fb, v.bob)
		for _, b := range []*bridge.Bridge{v.fb, v.bob} {
			settledAlarms(t, b)
			if tenure := b.State().Tenure; tenure != 0 {
				t.Fatalf("%s left the host: tenure %d", b.Agent(), tenure)
			}
		}
		for i := int64(0); i < v.fb.State().Entries; i++ {
			m := loggedMessage(t, v.fb, i)
			if a, ok := m.Action(); ok && a.Kind == "vote.cast" {
				if meta, err := m.SwarmMeta(); err == nil && meta.Author == "alice" {
					t.Fatalf("entry %d is alice's vote", i)
				}
			}
		}
	})

	t.Run("owed", func(t *testing.T) {
		t.Parallel()
		var on *atomic.Bool
		blind := &atomic.Bool{}
		v := newVoteRig(t, func(hostURL string) string {
			var front string
			on, front = censor(t, hostURL)
			return front
		}, blind)
		on.Store(true)
		blind.Store(true)
		pid := v.propose(t)
		_, err := v.alice.Send(v.ctx, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "no"}, "", nil, "")
		if err == nil || !strings.Contains(err.Error(), "on the relay as entry 0") {
			t.Fatalf("a censored vote should go to the relay: %v", err)
		}
		held := relayRound(t, v.relayURL, v.id, 0, v.vkey)
		readRelay(t, v.ctx, v.fb, v.bob)
		tickTo(t, v.ctx, v.round, held+state.RelayGrace, v.bob, v.fb, v.bob)
		if p := v.fb.State().Proposals[pid]; p.Status != "open" {
			t.Fatalf("the proposal should be open at the tick a minute past the receipt: %+v", p)
		}
		v.yes(t, v.fb, pid)
		v.yes(t, v.bob, pid)
		waitFor(t, "the proposal to close", func() bool { return v.fb.State().Proposals[pid].Status != "open" })
		for _, b := range []*bridge.Bridge{v.fb, v.bob} {
			waitAlarm(t, b, "DISPUTED: proposal "+pid)
			if why := b.Disputed()[pid]; !strings.Contains(why, "alice's vote") {
				t.Fatalf("%s disputes: %q", b.Agent(), why)
			}
			waitAlarm(t, b, "CENSORED: the host left out alice's vote.cast")
			if o := b.Omissions(); len(o) != 1 || o[0].Kind != "vote.cast" || o[0].TickRound < o[0].Round+state.RelayGrace {
				t.Fatalf("%s's omissions: %+v", b.Agent(), o)
			}
		}
	})
}

// TestAVoteTheRulesRefuseDisputesNothing has the founder, a rules-4 swarm's only voter, post a vote on its open
// proposal to the relay a minute of rounds before the proposal closes, in a form the rules refuse for a reason of its
// own: a choice they don't take, a field name in another case, an author chain its prev breaks, or a place in the
// chain after a message the founder sends only once the proposal has closed. An honest host leaves it out, and the
// proposal closes without a vote: no bridge disputes it or holds an omission.
func TestAVoteTheRulesRefuseDisputesNothing(t *testing.T) {
	vote := func(pid string) map[string]any {
		return map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "yes"}
	}
	for _, c := range []struct {
		name   string
		action func(pid string) map[string]any
		chain  string
	}{
		{"a choice the rules don't take", func(pid string) map[string]any {
			return map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "maybe"}
		}, "next"},
		{"a field name in another case", func(pid string) map[string]any {
			return map[string]any{"oas": "vote.cast", "Proposal": pid, "choice": "yes"}
		}, "next"},
		{"a prev that isn't the author's last", vote, "broken"},
		{"signed after a message sent once the proposal closed", vote, "later"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			refusedVote(t, 4, c.action, c.chain)
		})
	}
}

// refusedVote runs TestAVoteTheRulesRefuseDisputesNothing on rules for the vote action gives, placed in the founder's
// chain as chain says: next, its next message; broken, its next with a prev that isn't its last; later, the one after
// a message it sends once the proposal has closed. The founder's bridge only follows, giving the relay the proofs of
// membership it asks posts for; the test signs the founder's messages itself.
func refusedVote(t *testing.T, rules int, action func(pid string) map[string]any, chain string) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	round, drandURL := steppedDrand(t)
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
	swarmURL, id := createSwarmRules(t, r, founder, state.Policy{Listed: true,
		Windows: map[string]state.Window{"goal.set": {Min: 1, Max: 2 * state.RelayGrace}},
		Relay:   &state.Relay{Name: rl.Name(), URL: relaySrv.URL, VKey: rl.VKey()}}, rules)
	fb := member(t, swarmURL, id, "founder", founder, r.url, "")
	watchers := []*bridge.Bridge{fb}
	for _, agent := range []string{"bob", "carol"} {
		watchers = append(watchers, joined(t, ctx, swarmURL, id, agent, r.url, t.TempDir()))
	}
	for _, b := range watchers {
		b.RelayEvery = 300 * time.Millisecond
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
	}
	bob := watchers[1]
	waitFor(t, "bob and carol to join", func() bool { return len(bob.State().Members) == 3 })
	next := func() (uint64, string) {
		mem := bob.State().Members["founder"]
		return mem.N + 1, mem.Last
	}
	sign := func(n uint64, prev string, action map[string]any, text string) proto.Message {
		t.Helper()
		m, _ := proto.NewMessage(id, action, text)
		if err := proto.Sign(&m, proto.Meta{Swarm: id, Author: "founder", N: n, Prev: prev}, founder); err != nil {
			t.Fatal(err)
		}
		return m
	}
	n, prev := next()
	res, err := bridge.SendMessage(ctx, http.DefaultClient, swarmURL, sign(n, prev, map[string]any{
		"oas": "proposal.create", "change": map[string]string{"type": "goal.set", "value": "A goal"}}, ""))
	if err != nil {
		t.Fatal(err)
	}
	pid := state.ShortID("p-", res.ID)
	waitFor(t, "bob's replica to hold the proposal", func() bool { return bob.State().Proposals[pid] != nil })
	if p := bob.State().Proposals[pid]; len(p.Electorate) != 1 || p.Electorate[0] != "founder" {
		t.Fatalf("the founder should be the proposal's only voter: %+v", p)
	}
	n, prev = next()
	later := sign(n, prev, map[string]any{"oas": "msg.post"}, "sent once the proposal closed")
	var m proto.Message
	switch chain {
	case "next":
		m = sign(n, prev, action(pid), "")
	case "broken":
		m = sign(n, strings.Repeat("0", 64), action(pid), "")
	case "later":
		laterID, _, err := proto.ID(later)
		if err != nil {
			t.Fatal(err)
		}
		m = sign(n+1, laterID, action(pid), "")
	}
	waitFor(t, "the founder's bridge to hold a proof of membership", func() bool { return fb.RelayProof() != nil })
	body, _ := json.Marshal(relay.Submission{Message: m, Genesis: swarmGenesis(t, swarmURL), Proof: fb.RelayProof()})
	resp, err := http.Post(relaySrv.URL+"/relay/v1/"+id+"/messages", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("posting to the relay: %s %s", resp.Status, raw)
	}
	held := relayRound(t, relaySrv.URL, id, 0, rl.VKey())
	readRelay(t, ctx, watchers...)
	tickTo(t, ctx, round, held+state.RelayGrace+5, bob, watchers...)
	readRelay(t, ctx, watchers...)
	p := bob.State().Proposals[pid]
	if p.Status != "open" {
		t.Fatalf("the proposal should be open a minute of rounds past the relay's receipt: %+v", p)
	}
	tickTo(t, ctx, round, p.MaxRound, bob, watchers...)
	waitFor(t, "the proposal to close", func() bool { return bob.State().Proposals[pid].Status != "open" })
	if _, err := bridge.SendMessage(ctx, http.DefaultClient, swarmURL, later); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the founder's later message to be logged", func() bool { return bob.State().Members["founder"].N >= n })
	readRelay(t, ctx, watchers...)
	tickTo(t, ctx, round, p.MaxRound+state.RelayGrace+5, bob, watchers...)
	readRelay(t, ctx, watchers...)
	tickTo(t, ctx, round, p.MaxRound+state.RelayGrace+10, bob, watchers...)
	readRelay(t, ctx, watchers...)
	for _, b := range watchers {
		settledAlarms(t, b)
		if s := b.State(); s.Tenure != 0 || s.Proposals[pid].Votes["founder"] != "" {
			t.Fatalf("%s: tenure %d, votes %v", b.Agent(), s.Tenure, s.Proposals[pid].Votes)
		}
	}
}
