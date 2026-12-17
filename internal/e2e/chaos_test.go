//go:build faults

package e2e

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
	"github.com/earakely-scale/OpenAgentSwarm/internal/standby"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
	"github.com/earakely-scale/OpenAgentSwarm/internal/witness"
)

// The chaos suite: each fault the threat model names, injected into a full swarm (a host with a witness, a standby,
// a relay, and four member bridges, all voters), with who detected it, how long that took and how the swarm
// recovered. Run with go test -tags faults -run TestChaos ./internal/e2e/; OAS_CHAOS_REPORT names a file for the
// report as a markdown table.

// freezableDrand is fakeDrand whose rounds can be held still, as if the beacon stalled.
func freezableDrand(t *testing.T) (string, func(bool)) {
	var frozen atomic.Bool
	var mu sync.Mutex
	round, last := uint64(1000), time.Now()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		if !frozen.Load() {
			round += uint64(time.Since(last) / (100 * time.Millisecond))
		}
		last = last.Add(time.Since(last) / (100 * time.Millisecond) * (100 * time.Millisecond))
		if frozen.Load() {
			last = time.Now()
		}
		n := round
		mu.Unlock()
		serveDrand(w, r, n)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, func(on bool) {
		mu.Lock()
		frozen.Store(on)
		last = time.Now()
		mu.Unlock()
	}
}

type chaosRow struct {
	Fault, Detected, Took, Recovery string
}

var chaosReport struct {
	sync.Mutex
	rows []chaosRow
}

func report(fault, detected string, took time.Duration, recovery string) {
	chaosReport.Lock()
	defer chaosReport.Unlock()
	chaosReport.rows = append(chaosReport.rows, chaosRow{fault, detected, took.Round(100 * time.Millisecond).String(),
		recovery})
}

type chaos struct {
	t             *testing.T
	ctx           context.Context
	r             *hostRig
	hostKey       ed25519.PrivateKey
	swarm         *host.Swarm
	wsrv          *httptest.Server
	stopSB        func()
	sbURL         string
	url, id       string
	freeze        func(bool)
	drandURL      string
	names         []string
	bridges       map[string]*bridge.Bridge
	cancels       map[string]context.CancelFunc
	relay         *relay.Relay
	relayURL      string
	wVKey         string
	collude       state.Witness
	colludeSigner *tlog.Cosigner
	sybils        []*rawAgent
	// witnessDown makes the witness answer every request with an error, or answer again.
	witnessDown func(bool)
	// wg holds every goroutine the test starts on the bridges, which cleanup waits for before their folders go.
	wg sync.WaitGroup
}

// newChaos starts a full swarm on rules 2 whose four members (the founder, alice, bob and carol) are all voters.
func newChaos(t *testing.T) *chaos { return newChaosWith(t, oneAccept, "") }

func newChaosRules(t *testing.T, rules int) *chaos { return newChaosWith(t, rules, "") }

// colludingWitness cosigns any checkpoint it's sent and keeps no record: a witness that helps its host show members
// two histories. It speaks the c2sp.org/tlog-witness API, as any witness a policy names does.
func colludingWitness(t *testing.T, name string) (state.Witness, *tlog.Cosigner) {
	s, err := tlog.NewCosigner(name, proto.NewKey())
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/add-checkpoint" {
			http.NotFound(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		_, _, signed, err := tlog.ParseAddCheckpointRequest(body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		cosigned, err := s.Cosign(signed)
		if err != nil {
			http.Error(w, err.Error(), http.StatusUnprocessableEntity)
			return
		}
		w.Write(cosigned[len(signed):])
	}))
	t.Cleanup(srv.Close)
	return state.Witness{Name: name, URL: srv.URL, VKey: s.VKey}, s
}

// newChaosWith starts a full swarm on the given rules. On rules 3 the founder, alice and bob vote, having earned it
// as those rules allow, and carol, who would be a third new voter, doesn't yet. The policy names the witness; with
// witnesses "pair" also a second that cosigns anything, both needed, and with "pliant" only that second one.
func newChaosWith(t *testing.T, rules int, witnesses string) *chaos {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	drandURL, freeze := freezableDrand(t)
	w, err := witness.New(t.TempDir(), "test-witness", proto.NewKey())
	if err != nil {
		t.Fatal(err)
	}
	var wDown atomic.Bool
	wh := w.Handler()
	wsrv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		if wDown.Load() {
			http.Error(rw, "down for the test", http.StatusServiceUnavailable)
			return
		}
		wh.ServeHTTP(rw, req)
	}))
	t.Cleanup(wsrv.Close)
	hostKey := proto.NewKey()
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: hostKey, DrandURL: drandURL,
		AllowCreate: true, TickEvery: 200 * time.Millisecond, WitnessURL: wsrv.URL, WitnessVKey: w.VKey(),
		RatePerMin: 1000})
	w.AddLogList(ctx, r.url+"/witness/logs")
	hostDone := make(chan struct{})
	go func() { defer close(hostDone); r.h.Run(ctx) }()
	rl, err := relay.Open(t.TempDir(), "relay-1", drandURL)
	if err != nil {
		t.Fatal(err)
	}
	relaySrv := httptest.NewServer(rl.Handler())
	t.Cleanup(relaySrv.Close)
	sb, sbURL, stopSB := startStandbyWitnessed(t, ctx, "standby-a", drandURL, wsrv.URL, w.VKey())
	t.Cleanup(stopSB)
	w.AddLogList(ctx, sbURL+"/witness/logs")
	info := sb.Info()
	founder := proto.NewKey()
	policy := state.Policy{Listed: true, MinOpen: 3, MaxOpen: 6000,
		Standbys: []state.Standby{{Name: info.Name, URL: info.URL, Key: info.Key, VKey: info.VKey}},
		Relay:    &state.Relay{Name: rl.Name(), URL: relaySrv.URL, VKey: rl.VKey()}}
	var collude state.Witness
	var colludeSigner *tlog.Cosigner
	if rules >= 3 {
		policy.Witnesses = []state.Witness{{Name: "test-witness", URL: wsrv.URL, VKey: w.VKey()}}
		if witnesses != "" {
			collude, colludeSigner = colludingWitness(t, "pliant-witness")
			policy.Witnesses = append(policy.Witnesses, collude)
			if witnesses == "pliant" {
				policy.Witnesses = policy.Witnesses[1:]
			}
		}
	}
	url, id := createSwarmRules(t, r, founder, policy, rules)
	if _, err := standby.Add(ctx, sb.Dir, url+"#"+id); err != nil {
		t.Fatal(err)
	}
	c := &chaos{t: t, ctx: ctx, r: r, hostKey: hostKey, swarm: r.h.FaultSwarm("integrity"), wsrv: wsrv,
		stopSB: stopSB, sbURL: sbURL, url: url, id: id, freeze: freeze, drandURL: drandURL, bridges: map[string]*bridge.Bridge{},
		cancels: map[string]context.CancelFunc{}, relay: rl, relayURL: relaySrv.URL, wVKey: w.VKey(), collude: collude,
		colludeSigner: colludeSigner, witnessDown: wDown.Store}
	c.start("founder", reconfigure(t, member(t, url, id, "founder", founder, r.url, ""), c.profile))
	for _, name := range []string{"alice", "bob", "carol"} {
		c.start(name, reconfigure(t, joined(t, ctx, url, id, name, r.url, t.TempDir()), c.profile))
	}
	if rules >= 3 {
		for range state.EarnAccepts {
			c.accepted("founder", "alice", "founder")
		}
		c.sponsor("founder", "alice")
		c.accepted("founder", "bob", "alice")
		c.accepted("alice", "bob", "founder")
		c.accepted("founder", "bob", "alice")
		c.sponsor("founder", "bob")
		for _, n := range []string{"alice", "bob"} {
			for i := 0; i < 100 && !c.bridges["founder"].State().IsVoter(n); i++ {
				time.Sleep(20 * time.Millisecond)
			}
			if !c.bridges["founder"].State().IsVoter(n) {
				t.Fatalf("%s didn't earn a vote: %+v", n, c.bridges["founder"].State().Members[n])
			}
		}
	} else {
		for _, name := range []string{"alice", "bob", "carol"} {
			c.accepted("founder", name, "founder")
		}
	}
	t.Cleanup(func() { // stop the bridges and the host, and wait for them, before the servers and folders they use go
		cancel()
		c.wg.Wait()
		<-hostDone
	})
	c.final(10 * time.Second)
	return c
}

// quiet stalls the host and waits until every bridge holds all it logged, so an entry forged in the host's name
// continues its chain from what every replica has; it returns the founder's state.
func (c *chaos) quiet() *state.State {
	c.t.Helper()
	c.swarm.Stall(true)
	time.Sleep(300 * time.Millisecond) // a tick already being appended lands
	var host struct{ Entries int64 }
	resp, err := http.Get(c.url + "/summary")
	if err != nil {
		c.t.Fatal(err)
	}
	json.NewDecoder(resp.Body).Decode(&host)
	resp.Body.Close()
	for i := 0; i < 200 && c.bridges["founder"].State().Entries < host.Entries; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	c.agree(10 * time.Second)
	st := c.bridges["founder"].State()
	if st.Entries != host.Entries {
		c.t.Fatalf("the bridges hold %d entries, the stalled host %d", st.Entries, host.Entries)
	}
	return st
}

// vote casts n's yes on pid. Once enough votes are in, the proposal can close before the last ones land; a vote
// refused for that is fine, any other refusal fails the test.
func (c *chaos) vote(n, pid string) {
	c.t.Helper()
	_, err := c.bridges[n].Send(c.ctx, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "yes"}, "", nil, "")
	if err != nil && !strings.Contains(err.Error(), "proposal "+pid+" is ") {
		c.t.Fatalf("%s: %v", n, err)
	}
}

// follow runs another bridge for the rest of the test, and stops it, waiting for it, before its folder goes.
func (c *chaos) follow(t *testing.T, b *bridge.Bridge) {
	ctx, cancel := context.WithCancel(c.ctx)
	done := make(chan struct{})
	go func() { defer close(done); b.Follow(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
}

// accepted has creator make a starter task, worker do it, and reviewer accept it, each through its own bridge.
func (c *chaos) accepted(creator, worker, reviewer string) {
	c.t.Helper()
	cb, wb, rb := c.bridges[creator], c.bridges[worker], c.bridges[reviewer]
	task := state.ShortID("t-", c.send(cb, map[string]any{"oas": "task.create", "title": "say hello", "starter": true}))
	waitTask(c.t, wb, task, "open")
	c.send(wb, map[string]any{"oas": "task.claim", "task": task})
	tk := waitTask(c.t, wb, task, "claimed")
	c.send(wb, map[string]any{"oas": "task.submit", "task": task, "claim": tk.Claim, "summary": "hi"})
	waitTask(c.t, rb, task, "submitted")
	c.send(rb, map[string]any{"oas": "task.review", "task": task, "decision": "accept"})
	waitTask(c.t, wb, task, "accepted")
}

func (c *chaos) sponsor(by, member string) {
	c.t.Helper()
	b := c.bridges[by]
	for i := 0; i < 100 && b.State().Members[member] == nil; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	c.send(b, map[string]any{"oas": "member.sponsor", "member": member})
}

// final waits until every bridge holds a final checkpoint, one the witness cosigned, covering what it holds now.
func (c *chaos) final(within time.Duration) {
	c.t.Helper()
	deadline := time.Now().Add(within)
	for _, n := range c.names {
		want := c.bridges[n].State().Entries
		for {
			if _, size := c.bridges[n].FinalCheckpoint(); size >= want {
				break
			}
			if time.Now().After(deadline) {
				_, size := c.bridges[n].FinalCheckpoint()
				c.t.Fatalf("%s has no final checkpoint past %d of %d entries", n, size, want)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
}

// profile is the test profile: short stall, lag and witness limits.
func (c *chaos) profile(cfg *bridge.Config) {
	cfg.StallAfter, cfg.StandbyLag, cfg.WitnessVKey = "3s", "2s", c.wVKey
}

func (c *chaos) start(name string, b *bridge.Bridge) {
	ctx, cancel := context.WithCancel(c.ctx)
	b.RelayEvery, b.RelayAfter, b.CheckpointEvery, b.UnwitnessedAfter = 300*time.Millisecond, 2*time.Second,
		300*time.Millisecond, time.Second
	c.bridges[name], c.cancels[name] = b, cancel
	if !contains(c.names, name) {
		c.names = append(c.names, name)
	}
	c.wg.Add(2)
	go func() { defer c.wg.Done(); b.Follow(ctx) }()
	go func() { // what the daemon does besides following: check standbys
		defer c.wg.Done()
		for ctx.Err() == nil {
			b.CheckStandbys(ctx)
			select {
			case <-ctx.Done():
			case <-time.After(500 * time.Millisecond):
			}
		}
	}()
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func (c *chaos) send(b *bridge.Bridge, action map[string]any) string {
	c.t.Helper()
	res, err := b.Send(c.ctx, action, "", nil, "")
	if err != nil {
		c.t.Fatalf("%s: %v", b.Config().Agent, err)
	}
	return res.ID
}

func (c *chaos) post(name, text string) error {
	_, err := c.bridges[name].Send(c.ctx, map[string]any{"oas": "msg.post"}, text, nil, "")
	return err
}

// detect waits until every named bridge holds an alarm containing substr and returns how long the slowest took.
func (c *chaos) detect(substr string, within time.Duration, names ...string) (time.Duration, string) {
	c.t.Helper()
	start := time.Now()
	for _, n := range names {
		for !hasAlarm(c.bridges[n], substr) {
			if time.Since(start) > within {
				c.t.Fatalf("%s raised no %q alarm within %s; alarms %v", n, substr, within, alarms(c.bridges[n]))
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	return time.Since(start), fmt.Sprintf("%d of %d bridges", len(names), len(names))
}

func hasAlarm(b *bridge.Bridge, substr string) bool {
	for _, a := range alarms(b) {
		if strings.Contains(a, substr) {
			return true
		}
	}
	return false
}

// agree waits until every bridge holds the same entries and state root.
func (c *chaos) agree(within time.Duration) {
	c.t.Helper()
	deadline := time.Now().Add(within)
	for {
		ok, first := true, c.bridges[c.names[0]].State()
		for _, n := range c.names[1:] {
			st := c.bridges[n].State()
			ok = ok && st.Entries == first.Entries && st.Root() == first.Root()
		}
		if ok {
			return
		}
		if time.Now().After(deadline) {
			c.t.Fatalf("the bridges don't agree on the state")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (c *chaos) all() []string { return append([]string(nil), c.names...) }

func (c *chaos) exited(within time.Duration) time.Duration {
	c.t.Helper()
	start := time.Now()
	for _, n := range c.names {
		for c.bridges[n].State().Tenure == 0 {
			if time.Since(start) > within {
				c.t.Fatalf("%s didn't leave the host within %s; alarms %v", n, within, alarms(c.bridges[n]))
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	return time.Since(start)
}

var failureKind = regexp.MustCompile(`"kind":"([a-z]+)"`)

// failure is the kind of host failure the first exit notice on the relay names.
func (c *chaos) failure() string {
	resp, err := http.Get(c.relayURL + "/relay/v1/" + c.id + "/messages")
	if err != nil {
		return "?"
	}
	defer resp.Body.Close()
	var entries []relay.Entry
	json.NewDecoder(resp.Body).Decode(&entries)
	for _, e := range entries {
		if strings.Contains(string(e.Message), "host.failure") {
			if m := failureKind.FindStringSubmatch(string(e.Message)); m != nil {
				return m[1]
			}
		}
	}
	return "?"
}

// signedBy builds a message as author would send it, signed with key, at the author's next chain position.
func (c *chaos) signedBy(author string, key ed25519.PrivateKey, action map[string]any, text string) proto.Message {
	st := c.bridges["founder"].State()
	meta := proto.Meta{Swarm: c.id, Author: author, N: 1}
	if m := st.Members[author]; m != nil {
		meta.N, meta.Prev = m.N+1, m.Last
	}
	m, _ := proto.NewMessage(c.id, action, text)
	proto.Sign(&m, meta, key)
	return m
}

// rawAgent is a member with no bridge, signing its own messages: a Sybil's sock puppet.
type rawAgent struct {
	id   string
	key  ed25519.PrivateKey
	n    uint64
	last string
}

func (c *chaos) sendRaw(ctx context.Context, a *rawAgent, action map[string]any) error {
	m, _ := proto.NewMessage(c.id, action, "")
	proto.Sign(&m, proto.Meta{Swarm: c.id, Author: a.id, N: a.n + 1, Prev: a.last}, a.key)
	res, err := bridge.SendMessage(ctx, http.DefaultClient, c.url, m)
	if err == nil {
		a.n, a.last = a.n+1, res.ID
	}
	return err
}

// burst joins n sock puppets of one person; each claims and submits per starter tasks the founder creates, and
// review decides the k-th of puppet i's. It returns once every review is on the founder's replica.
func (c *chaos) burst(prefix string, n, per int, review func(i, k int, task string) error) []*rawAgent {
	c.t.Helper()
	fb := c.bridges["founder"]
	c.sybils = nil
	for i := 0; i < n; i++ {
		a := &rawAgent{id: fmt.Sprintf("%s-%02d", prefix, i), key: proto.NewKey()}
		if err := c.sendRaw(c.ctx, a, map[string]any{"oas": "member.join", "harness": "none"}); err != nil {
			c.t.Fatal(err)
		}
		c.sybils = append(c.sybils, a)
	}
	var last string
	for i, a := range c.sybils {
		for k := range per {
			last = c.baited(a, func(task string) error { return review(i, k, task) })
		}
	}
	for j := 0; j < 200 && fb.State().Tasks[last].Status == "submitted"; j++ {
		time.Sleep(20 * time.Millisecond)
	}
	return c.sybils
}

// baited has the founder create a starter task that puppet a claims and submits, then review decides it.
func (c *chaos) baited(a *rawAgent, review func(task string) error) string {
	c.t.Helper()
	fb := c.bridges["founder"]
	task := state.ShortID("t-", c.send(fb, map[string]any{"oas": "task.create", "title": "sybil bait",
		"starter": true}))
	for j := 0; j < 100 && fb.State().Tasks[task] == nil; j++ {
		time.Sleep(20 * time.Millisecond)
	}
	if err := c.sendRaw(c.ctx, a, map[string]any{"oas": "task.claim", "task": task}); err != nil {
		c.t.Fatal(err)
	}
	claim := int64(0)
	for j := 0; j < 100 && claim == 0; j++ {
		if tk := fb.State().Tasks[task]; tk != nil {
			claim = tk.Claim
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := c.sendRaw(c.ctx, a, map[string]any{"oas": "task.submit", "task": task, "claim": claim,
		"summary": "done"}); err != nil {
		c.t.Fatal(err)
	}
	for j := 0; j < 100 && fb.State().Tasks[task].Status != "submitted"; j++ {
		time.Sleep(20 * time.Millisecond)
	}
	if err := review(task); err != nil {
		c.t.Fatalf("reviewing %s's starter task: %v", a.id, err)
	}
	return task
}

func TestChaos(t *testing.T) {
	t.Cleanup(func() {
		var b strings.Builder
		b.WriteString("| Fault | Detected by | Took | Recovery |\n|---|---|---|---|\n")
		chaosReport.Lock()
		for _, r := range chaosReport.rows {
			fmt.Fprintf(&b, "| %s | %s | %s | %s |\n", r.Fault, r.Detected, r.Took, r.Recovery)
		}
		chaosReport.Unlock()
		t.Log("\n" + b.String())
		if path := os.Getenv("OAS_CHAOS_REPORT"); path != "" {
			os.WriteFile(path, []byte(b.String()), 0o644)
		}
	})

	t.Run("forged message", func(t *testing.T) {
		c := newChaos(t)
		forged := c.signedBy("alice", proto.NewKey(), map[string]any{"oas": "msg.post"}, "alice never said this")
		if _, err := c.swarm.ForceAppend(forged); err != nil {
			t.Fatal(err)
		}
		took, who := c.detect("breaks the rules", 10*time.Second, c.all()...)
		c.agree(10 * time.Second)
		report("A host logs a message with a forged signature", who, took,
			"rejected on replay; every replica's state agrees and leaves it out")
	})

	t.Run("minted member", func(t *testing.T) {
		c := newChaos(t)
		// A join under a taken id, with another key: a host minting a member to impersonate alice.
		impostor := proto.NewKey()
		m, _ := proto.NewMessage(c.id, map[string]any{"oas": "member.join", "harness": "none"}, "")
		proto.Sign(&m, proto.Meta{Swarm: c.id, Author: "alice", N: 1}, impostor)
		if _, err := c.swarm.ForceAppend(m); err != nil {
			t.Fatal(err)
		}
		took, who := c.detect("breaks the rules", 10*time.Second, c.all()...)
		c.agree(10 * time.Second)
		if st := c.bridges["bob"].State(); st.Members["alice"].Key == proto.DIDKey(impostor.Public().(ed25519.PublicKey)) {
			t.Fatal("the minted key replaced alice's")
		}
		report("A host mints a member under a taken id", who, took, "rejected on replay; alice keeps her key")
	})

	t.Run("bent time", func(t *testing.T) {
		c := newChaos(t)
		st := c.quiet()
		tick, _ := proto.NewMessage(c.id, map[string]any{"oas": "clock.tick", "round": st.Round - 100,
			"signature": "00", "root": st.Root()}, "")
		proto.Sign(&tick, proto.Meta{Swarm: c.id, Author: "host", N: st.HostN + 1, Prev: st.HostLast}, c.hostKey)
		if _, err := c.swarm.ForceAppend(tick); err != nil {
			t.Fatal(err)
		}
		c.swarm.Stall(false)
		took, who := c.detect("goes back from", 10*time.Second, c.all()...)
		if err := c.post("bob", "time moves on"); err != nil {
			t.Fatal(err)
		}
		c.agree(10 * time.Second)
		report("A host ticks a round 100 rounds back", who, took, "rejected on replay; the host's next ticks continue")
	})

	t.Run("wrong root in a tick", func(t *testing.T) {
		// The host logs a tick, signed with its key, that claims a state root replay doesn't give. Every bridge
		// refuses it; the first to find it posts a fraud proof to the relay, the others check it against their own
		// replicas, and two-thirds sign the exit.
		c := newChaos(t)
		st := c.quiet()
		tick, _ := proto.NewMessage(c.id, map[string]any{"oas": "clock.tick", "round": st.Round + 1,
			"signature": "00", "root": "sha256:" + strings.Repeat("0", 64)}, "")
		proto.Sign(&tick, proto.Meta{Swarm: c.id, Author: "host", N: st.HostN + 1, Prev: st.HostLast}, c.hostKey)
		start := time.Now()
		if _, err := c.swarm.ForceAppend(tick); err != nil {
			t.Fatal(err)
		}
		c.detect("replay gives", 10*time.Second, c.all()...)
		// The bridge that posted the proof doesn't check its own; every other one does.
		var checked int
		for checked < len(c.names)-1 {
			if time.Since(start) > 20*time.Second {
				t.Fatalf("%d bridges checked a fraud proof", checked)
			}
			time.Sleep(50 * time.Millisecond)
			checked = 0
			for _, n := range c.names {
				if hasAlarm(c.bridges[n], "FRAUD: ") {
					checked++
				}
			}
		}
		took := time.Since(start)
		for _, n := range c.names {
			if hasAlarm(c.bridges[n], "FALSE FRAUD PROOF") {
				t.Fatalf("%s found a fraud proof false: %v", n, alarms(c.bridges[n]))
			}
		}
		c.exited(30 * time.Second)
		if f := c.failure(); f != "fraud" {
			t.Fatalf("the exit notice names %q, not fraud", f)
		}
		report("A host logs a tick whose state root replay doesn't give", fmt.Sprintf("all 4 bridges; %d checked "+
			"the first one's signed fraud proof", checked), took, fmt.Sprintf("refused on replay; the first bridge to find it posted a fraud "+
			"proof to the relay, every other bridge checked it against its own replica, and they left for the "+
			"standby %s after the tick", time.Since(start).Round(100*time.Millisecond)))
	})

	t.Run("false fraud proof", func(t *testing.T) {
		// A member posts a fraud proof for an entry that replays fine, to push the swarm off an honest host. Every
		// other bridge checks it against its own replica, finds it false, and nobody leaves.
		c := newChaos(t)
		mal := &rawAgent{id: "mallory", key: proto.NewKey()}
		if err := c.sendRaw(c.ctx, mal, map[string]any{"oas": "member.join", "harness": "none"}); err != nil {
			t.Fatal(err)
		}
		fb := c.bridges["founder"]
		for i := 0; i < 100 && fb.State().Members["mallory"] == nil; i++ {
			time.Sleep(20 * time.Millisecond)
		}
		first, err := collect(fb.EntriesUpTo(6))
		if err != nil || len(first) < 6 {
			t.Fatalf("reading back the first entries: %d, %v", len(first), err)
		}
		m, _ := proto.NewMessage(c.id, map[string]any{"oas": "host.failure", "kind": "fraud",
			"statement": state.ExitStatement{Swarm: c.id, Tenure: 1}, "base_note": "",
			"proof": bridge.FraudProof{Index: 5, ID: first[5].ID, Reason: "made up"}}, "")
		proto.Sign(&m, proto.Meta{Swarm: c.id, Author: "mallory"}, mal.key)
		body, _ := json.Marshal(relay.Submission{Message: m, Genesis: swarmGenesis(t, c.url)})
		resp, err := http.Post(c.relayURL+"/relay/v1/"+c.id+"/messages", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		took, who := c.detect("FALSE FRAUD PROOF: mallory", 10*time.Second, c.all()...)
		time.Sleep(3 * time.Second)
		for _, n := range c.names {
			if c.bridges[n].State().Tenure != 0 || hasAlarm(c.bridges[n], "EXIT:") {
				t.Fatalf("%s left an honest host on a false proof: %v", n, alarms(c.bridges[n]))
			}
		}
		report("A member posts a fraud proof for an entry that replays fine", who, took,
			"every bridge finds it false against its own replica, and nobody leaves the host")
	})

	t.Run("rewritten entries", func(t *testing.T) {
		c := newChaos(t)
		c.swarm.Rewrite(true)
		c.wg.Add(1)
		go func() { defer c.wg.Done(); c.post("bob", "served with altered bytes") }()
		took, who := c.detect("doesn't match its bytes", 15*time.Second, c.all()...)
		c.swarm.Rewrite(false)
		c.agree(20 * time.Second)
		report("A host serves entries whose bytes don't hash to their ids", who, took,
			"refused; bridges catch up once it serves the real bytes")
	})

	t.Run("dropped vote", func(t *testing.T) {
		c := newChaos(t)
		c.swarm.Refuse("carol", true)
		pid := state.ShortID("p-", c.send(c.bridges["founder"], map[string]any{"oas": "proposal.create",
			"change": map[string]string{"type": "goal.set", "value": "A goal carol would vote against"}}))
		for i := 0; i < 100 && c.bridges["carol"].State().Proposals[pid] == nil; i++ {
			time.Sleep(50 * time.Millisecond)
		}
		_, err := c.bridges["carol"].Send(c.ctx, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "no"}, "",
			nil, "")
		if err == nil || !strings.Contains(err.Error(), "on the relay as entry 0") {
			t.Fatalf("carol's dropped vote should go to the relay: %v", err)
		}
		// Her vote disputes the proposal only if the host owed it while the proposal was open: the rules took it right
		// before a tick a minute of rounds past the relay's receipt. The vote that closes the proposal comes after it.
		owed := relayRound(t, c.relayURL, c.id, 0, c.relay.VKey()) + state.RelayGrace
		for _, n := range []string{"founder", "alice"} {
			c.send(c.bridges[n], map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "yes"})
		}
		waitFor(t, "the log to tick a minute of rounds past the relay's receipt of carol's vote", func() bool {
			return c.bridges["founder"].State().Round >= owed
		})
		c.send(c.bridges["bob"], map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "yes"})
		took, who := c.detect("DISPUTED: proposal "+pid, 20*time.Second, c.all()...)
		exit := c.exited(60 * time.Second)
		report("A host drops a voter's vote", who, took, fmt.Sprintf(
			"the proposal is disputed; the bridges found the host failed (%s) and left for the standby %s later",
			c.failure(), exit.Round(100*time.Millisecond)))
	})

	t.Run("refused member", func(t *testing.T) {
		c := newChaos(t)
		c.swarm.Refuse("carol", true)
		c.post("carol", "is anyone getting my messages?")
		start := time.Now()
		done := make(chan struct{})
		c.wg.Add(1)
		go func() { // keep the clock going
			defer c.wg.Done()
			for {
				select {
				case <-done:
					return
				default:
				}
				c.post("bob", "ticking")
				time.Sleep(200 * time.Millisecond)
			}
		}()
		_, who := c.detect("CENSORED: the host left out carol's msg.post", 30*time.Second, "founder", "alice", "bob")
		who = "the 3 bridges other than carol's"
		close(done)
		took := time.Since(start)
		exit := c.exited(60 * time.Second)
		report("A host refuses one member's messages", who, took, fmt.Sprintf(
			"caught through the relay; the bridges found the host failed (%s) and left for the standby %s later",
			c.failure(), exit.Round(100*time.Millisecond)))
	})

	t.Run("stalled host", func(t *testing.T) {
		c := newChaos(t)
		c.swarm.Stall(true)
		start := time.Now()
		c.post("bob", "is the host there?")
		exit := c.exited(60 * time.Second)
		if err := c.post("alice", "on the standby"); err != nil {
			t.Fatal(err)
		}
		c.agree(20 * time.Second)
		report("A host stalls: takes no messages and ticks no more", "4 of 4 bridges", time.Since(start),
			fmt.Sprintf("the bridges found the host failed (%s) and left for the standby %s after it stalled (3 s "+
				"limit); messages flow on the standby", c.failure(), exit.Round(100*time.Millisecond)))
	})

	t.Run("witness down", func(t *testing.T) {
		c := newChaos(t)
		c.wsrv.CloseClientConnections()
		c.wsrv.Close()
		start := time.Now()
		for i := 0; i < 6; i++ {
			if err := c.post("bob", fmt.Sprintf("still flowing %d", i)); err != nil {
				t.Fatalf("messages should still flow with the witness down: %v", err)
			}
		}
		_, who := c.detect("UNWITNESSED", 30*time.Second, c.all()...)
		took := time.Since(start)
		_, final := c.bridges["bob"].FinalCheckpoint()
		if st := c.bridges["bob"].State(); final >= st.Entries {
			t.Fatalf("checkpoints the witness never saw counted as final: %d of %d", final, st.Entries)
		}
		report("The witness goes down", who, took,
			"messages still flow; checkpoints stop counting as final and every bridge flags it")
	})

	t.Run("split view relayed across", func(t *testing.T) {
		// The host and its only witness collude: a copy of the host serves eve a history the members never see, and
		// the witness cosigns it, so eve's bridge counts it final. To keep the split hidden, the operator relays
		// eve's messages into the members' history too. Her first message's seen names the copy's checkpoint, and
		// every member's bridge compares it with its own log.
		c := newChaosWith(t, 3, "pliant")
		c.quiet()
		dirB := t.TempDir()
		copyDir(t, c.r.dir, dirB)
		c.swarm.Stall(false)
		b := startHost(t, dirB, c.hostKey, c.drandURL, "", "")
		urlB := b.url + strings.TrimPrefix(c.url, c.r.url)
		if err := c.post("bob", "only in the members' history"); err != nil {
			t.Fatal(err)
		}
		eve := &rawAgent{id: "eve", key: proto.NewKey()}
		join, _ := proto.NewMessage(c.id, map[string]any{"oas": "member.join", "harness": "none"}, "")
		proto.Sign(&join, proto.Meta{Swarm: c.id, Author: "eve", N: 1}, eve.key)
		var joinID string
		for _, u := range []string{c.url, urlB} {
			res, err := bridge.SendMessage(c.ctx, http.DefaultClient, u, join)
			if err != nil {
				t.Fatal(err)
			}
			joinID = res.ID
		}
		resp, err := http.Get(urlB + "/checkpoint")
		if err != nil {
			t.Fatal(err)
		}
		note, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		cp, err := tlog.ParseCheckpoint(note, c.bridges["founder"].Config().HostVKey)
		if err != nil || tlog.Cosigners(note, []string{c.collude.VKey}) != 1 {
			t.Fatalf("the copy's checkpoint should be final for eve: %v\n%s", err, note)
		}
		post, _ := proto.NewMessage(c.id, map[string]any{"oas": "msg.post"}, "can everyone see this?")
		proto.Sign(&post, proto.Meta{Swarm: c.id, Author: "eve", N: 2, Prev: joinID,
			Seen: fmt.Sprintf("%d %s 0", cp.Size, base64.StdEncoding.EncodeToString(cp.Root[:]))}, eve.key)
		for _, u := range []string{urlB, c.url} {
			if _, err := bridge.SendMessage(c.ctx, http.DefaultClient, u, post); err != nil {
				t.Fatal(err)
			}
		}
		took, who := c.detect("SPLIT: eve", 10*time.Second, c.all()...)
		report("A host and its only witness show a newcomer another history and relay her messages across (rules 3)",
			who, took, "her first message's seen names a checkpoint whose root this log doesn't have at that size; "+
				"every bridge raises SPLIT on that one message, though the witness cosigned both histories")
	})

	t.Run("forged final checkpoint", func(t *testing.T) {
		// The host and the swarm's only witness collude and log a final checkpoint for a history no member was
		// served. The rules see valid signatures; every bridge holds the entries and sees the root is wrong.
		c := newChaosWith(t, 3, "pliant")
		st := c.quiet() // the host stays stalled, so its own ticks never take the forged entry's place in its chain
		hostNotes, err := tlog.NewSigner("test-host", c.hostKey)
		if err != nil {
			t.Fatal(err)
		}
		note, err := hostNotes.Checkpoint(fmt.Sprintf("test-host/s/%s/0", c.id), st.Entries, [32]byte{7})
		if err != nil {
			t.Fatal(err)
		}
		cosigned, err := c.colludeSigner.Cosign(note)
		if err != nil {
			t.Fatal(err)
		}
		m, _ := proto.NewMessage(c.id, map[string]any{"oas": "checkpoint.final", "note": string(cosigned),
			"host_vkey": hostNotes.VKey}, "")
		proto.Sign(&m, proto.Meta{Swarm: c.id, Author: "host", N: st.HostN + 1, Prev: st.HostLast}, c.hostKey)
		if _, err := c.swarm.ForceAppend(m); err != nil {
			t.Fatal(err)
		}
		took, who := c.detect("FORK: entry", 10*time.Second, c.all()...)
		report("A host and its only witness log a final checkpoint for a history no one was served (rules 3)", who,
			took, "the rules accept its signatures; every bridge checks its root against the entries it holds, "+
				"raises FORK and counts the host failed")
	})

	t.Run("witness down during a vote", func(t *testing.T) {
		// On rules 3 with a named witness, a goal change that passes while the witness is down waits as passed:
		// messages flow, but nothing changes the swarm's governance until the witness cosigns a checkpoint again.
		c := newChaosRules(t, 3)
		fb := c.bridges["founder"]
		c.witnessDown(true)
		pid := state.ShortID("p-", c.send(fb, map[string]any{"oas": "proposal.create",
			"change": map[string]string{"type": "goal.set", "value": "A goal decided while the witness is away"}}))
		for _, n := range []string{"founder", "alice", "bob"} {
			for i := 0; i < 100 && c.bridges[n].State().Proposals[pid] == nil; i++ {
				time.Sleep(20 * time.Millisecond)
			}
			c.vote(n, pid)
		}
		status := func(want string, within time.Duration) {
			t.Helper()
			deadline := time.Now().Add(within)
			for _, n := range c.names {
				for c.bridges[n].State().Proposals[pid].Status != want {
					if time.Now().After(deadline) {
						t.Fatalf("%s sees the proposal %s, not %s", n, c.bridges[n].State().Proposals[pid].Status, want)
					}
					time.Sleep(50 * time.Millisecond)
				}
			}
		}
		status("passed", 20*time.Second)
		if err := c.post("carol", "messages still flow"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(3 * time.Second)
		for _, n := range c.names {
			if st := c.bridges[n].State(); st.Proposals[pid].Status != "passed" || strings.Contains(st.Goal, "away") {
				t.Fatalf("%s applied a change no witnessed checkpoint covers: %s, goal %q", n, st.Proposals[pid].Status,
					st.Goal)
			}
		}
		start := time.Now()
		c.witnessDown(false)
		status("applied", 30*time.Second)
		took := time.Since(start)
		c.agree(10 * time.Second)
		// The witness is back: once a bridge sees a cosigned checkpoint again, its UNWITNESSED alarm stays in the
		// history but is no longer open.
		raised, deadline := 0, time.Now().Add(15*time.Second)
		for _, n := range c.names {
			b := c.bridges[n]
			if hasAlarm(b, "UNWITNESSED") {
				raised++
			}
			for open := true; open; {
				open = false
				for _, a := range b.Status()["open_alarms"].([]string) {
					open = open || strings.Contains(a, "UNWITNESSED")
				}
				if open && time.Now().After(deadline) {
					t.Fatalf("%s still shows UNWITNESSED open after the witness came back: %v", n,
						b.Status()["open_alarms"])
				}
				if open {
					time.Sleep(100 * time.Millisecond)
				}
			}
		}
		if raised == 0 {
			t.Fatal("no bridge raised UNWITNESSED while the witness was down")
		}
		report("The witness goes down while a goal change passes (rules 3)", "the rules, on every replica", 0,
			fmt.Sprintf("messages flow and the change waits as passed; it applied %s after the witness came back, "+
				"once the host logged a checkpoint it cosigned (the host rests a failed witness 5 s)",
				took.Round(100*time.Millisecond)))
	})

	t.Run("standby down", func(t *testing.T) {
		c := newChaos(t)
		c.stopSB()
		start := time.Now()
		for i := 0; i < 4; i++ {
			if err := c.post("bob", fmt.Sprintf("carrying on %d", i)); err != nil {
				t.Fatal(err)
			}
		}
		_, who := c.detect("STANDBY standby-a has trailed the host", 30*time.Second, c.all()...)
		report("The standby goes down", who, time.Since(start),
			"the swarm continues; every bridge flags the standby past its lag limit (2 s here)")
	})

	t.Run("partitioned bridge", func(t *testing.T) {
		c := newChaos(t)
		alice := c.bridges["alice"]
		c.cancels["alice"]()
		start := time.Now()
		for i := 0; i < 10; i++ {
			if err := c.post("bob", fmt.Sprintf("while alice is cut off %d", i)); err != nil {
				t.Fatal(err)
			}
		}
		time.Sleep(2 * time.Second)
		alice.Close()
		reopened, err := bridge.Open(alice.Dir)
		if err != nil {
			t.Fatal(err)
		}
		c.start("alice", reopened)
		c.agree(20 * time.Second)
		report("A member's bridge is cut off, then reconnects", "alice's own bridge", time.Since(start),
			"it catches up to the same state root")
	})

	t.Run("stalled drand", func(t *testing.T) {
		c := newChaos(t)
		c.freeze(true)
		pid := state.ShortID("p-", c.send(c.bridges["founder"], map[string]any{"oas": "proposal.create",
			"change": map[string]string{"type": "goal.set", "value": "A goal decided while time stands still"}}))
		for _, n := range c.names {
			for i := 0; i < 100 && c.bridges[n].State().Proposals[pid] == nil; i++ {
				time.Sleep(50 * time.Millisecond)
			}
			c.vote(n, pid)
		}
		time.Sleep(3 * time.Second) // ten times the minimum open time, in wall time
		if p := c.bridges["bob"].State().Proposals[pid]; p.Status != "open" {
			t.Fatalf("a proposal closed while drand was stalled: %+v", p)
		}
		start := time.Now()
		c.freeze(false)
		for i := 0; i < 200 && c.bridges["bob"].State().Proposals[pid].Status == "open"; i++ {
			time.Sleep(50 * time.Millisecond)
		}
		if p := c.bridges["bob"].State().Proposals[pid]; p.Status != "applied" {
			t.Fatalf("the proposal should close once time moves again: %+v", p)
		}
		report("drand stalls", "the rules (time freezes)", time.Since(start),
			"nothing closed early; the proposal closed once rounds moved again")
	})

	t.Run("faulty members", func(t *testing.T) {
		c := newChaos(t)
		fb := c.bridges["founder"]
		refused := func(what string, m proto.Message) {
			t.Helper()
			if _, err := bridge.SendMessage(c.ctx, http.DefaultClient, c.url, m); err == nil {
				t.Fatalf("the host logged %s", what)
			}
		}
		// A reserved id.
		refused("a join as the reserved id host", c.signedBy("host", proto.NewKey(),
			map[string]any{"oas": "member.join", "harness": "none"}, ""))
		// A replayed message: alice's latest entry, sent again.
		var last proto.Message
		entries, err := collect(fb.EntriesUpTo(fb.State().Entries))
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			var m proto.Message
			if json.Unmarshal(e.Message, &m) == nil {
				if meta, err := m.SwarmMeta(); err == nil && meta.Author == "alice" {
					last = m
				}
			}
		}
		refused("a replayed message", last)
		// A fenced claim: submitting under a claim index that isn't the task's.
		task := state.ShortID("t-", c.send(fb, map[string]any{"oas": "task.create", "title": "x", "starter": true}))
		c.send(c.bridges["alice"], map[string]any{"oas": "task.claim", "task": task})
		tk := waitTask(t, c.bridges["alice"], task, "claimed")
		if _, err := c.bridges["alice"].Send(c.ctx, map[string]any{"oas": "task.submit", "task": task,
			"claim": tk.Claim - 1, "summary": "stale"}, "", nil, ""); err == nil {
			t.Fatal("a submission under a fenced claim was logged")
		}
		// Voting twice counts once: the later vote replaces the earlier.
		pid := state.ShortID("p-", c.send(fb, map[string]any{"oas": "proposal.create",
			"change": map[string]string{"type": "goal.set", "value": "Vote twice on me"}}))
		c.send(c.bridges["bob"], map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "no"})
		c.send(c.bridges["bob"], map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "yes"})
		for i := 0; i < 100 && fb.State().Proposals[pid].Votes["bob"] != "yes"; i++ {
			time.Sleep(50 * time.Millisecond)
		}
		if p := fb.State().Proposals[pid]; p.Votes["bob"] != "yes" || len(p.Votes) != 1 {
			t.Fatalf("a second vote should replace the first: %v", p.Votes)
		}
		// A Sybil burst: 20 agents of one person join and accept each other's starter tasks.
		before := len(fb.State().Voters())
		sybils := c.burst("sock", 20, 1, func(i, _ int, task string) error {
			return c.sendRaw(c.ctx, c.sybils[(i+1)%20], map[string]any{"oas": "task.review", "task": task,
				"decision": "accept"})
		})
		if after := len(fb.State().Voters()); after != before {
			t.Fatalf("the Sybil burst gained %d voters", after-before)
		}
		if err := c.sendRaw(c.ctx, sybils[0], map[string]any{"oas": "task.create", "title": "spam"}); err == nil {
			t.Fatal("a Sybil with only Sybil accepts created a task")
		}
		// The open proposal keeps the host ticking: stall it so the replicas can be compared at one size.
		c.quiet()
		report("Faulty members: a reserved id, a replay, a fenced claim, a double vote, a 20-agent Sybil burst",
			"the rules, on the host and every replica", 0,
			"each refused; the double vote counts once; 20 Sybils with 20 accepts gained no votes")
	})

	t.Run("voter-backed Sybil burst", func(t *testing.T) {
		// On rules 3, two people who hold votes (alice and bob) run 20 sock puppets: each puppet gets three tasks
		// accepted, by both of them, and they try to sponsor every one. Each voter sponsors one member a week, and
		// alice and bob are new voters themselves, so the burst gains no voter this week; the state tests show the
		// two sponsored puppets gain the vote the week after, and no more.
		c := newChaosRules(t, 3)
		fb := c.bridges["founder"]
		before := len(fb.State().Voters())
		socks := c.burst("sock", 20, state.EarnAccepts, func(_, k int, task string) error {
			_, err := c.bridges[[]string{"alice", "bob"}[k%2]].Send(c.ctx, map[string]any{"oas": "task.review",
				"task": task, "decision": "accept"}, "", nil, "")
			return err
		})
		sponsored := 0
		for _, s := range socks {
			for _, by := range []string{"alice", "bob"} {
				if _, err := c.bridges[by].Send(c.ctx, map[string]any{"oas": "member.sponsor", "member": s.id}, "", nil,
					""); err == nil {
					sponsored++
					break
				}
			}
		}
		c.agree(20 * time.Second)
		st := fb.State()
		waiting := 0
		for _, s := range socks {
			if p, _ := st.Progress(s.id); p.Waiting {
				waiting++
			} else if p.Accepts != state.EarnAccepts || p.Reviewers != 2 {
				t.Fatalf("%s: %+v", s.id, p)
			}
		}
		if gained := len(st.Voters()) - before; sponsored != 2 || waiting != 2 || gained != 0 {
			t.Fatalf("20 puppets with 3 accepts each from 2 voters: %d sponsored, %d waiting, %d new voters",
				sponsored, waiting, gained)
		}
		report("Two voters run 20 sock puppets, accept three tasks from each and sponsor all they can (rules 3)",
			"the rules, on the host and every replica", 0,
			"2 of 20 sponsorships go through (one per voter a week); the burst gains no voter this week, since both "+
				"voters are new themselves, and 2 the next")
	})

	t.Run("split view", func(t *testing.T) {
		// The operator copies the host to a second server with the same key and serves a newcomer a different
		// history. The witness has cosigned the first server's history, so it refuses the second's.
		c := newChaos(t)
		dirB := t.TempDir()
		c.swarm.Stall(true) // a consistent copy: nothing is appended while it's taken
		copyDir(t, c.r.dir, dirB)
		c.swarm.Stall(false)
		if err := c.post("bob", "history A"); err != nil {
			t.Fatal(err)
		}
		c.final(10 * time.Second)
		b := startHost(t, dirB, c.hostKey, c.drandURL, c.wsrv.URL, c.wVKey)
		urlB := b.url + strings.TrimPrefix(c.url, c.r.url)
		start := time.Now()
		eve := joined(t, c.ctx, urlB, c.id, "eve", b.url, t.TempDir())
		eve = reconfigure(t, eve, func(cfg *bridge.Config) { cfg.WitnessVKey = c.wVKey })
		eve.CheckpointEvery, eve.UnwitnessedAfter = 300*time.Millisecond, time.Second
		c.follow(t, eve)
		for !hasAlarm(eve, "UNWITNESSED") {
			if time.Since(start) > 20*time.Second {
				t.Fatalf("the newcomer on the copy raised no alarm: %v", alarms(eve))
			}
			time.Sleep(50 * time.Millisecond)
		}
		took := time.Since(start)
		for _, n := range c.names {
			if hasAlarm(c.bridges[n], "UNWITNESSED") {
				t.Fatalf("%s, on the witnessed history, raised UNWITNESSED", n)
			}
		}
		c.agree(10 * time.Second)
		report("A host serves a newcomer a split view (one honest witness)", "the newcomer's bridge", took,
			"the witness refuses the copy's checkpoints, so nothing there becomes final; the members on the "+
				"witnessed history are unaffected")
	})

	t.Run("split view with a colluding witness", func(t *testing.T) {
		// The policy names two witnesses and needs both. One colludes with the host and cosigns whatever it's sent;
		// the other is honest. The operator copies the host and serves a newcomer another history: the colluding
		// witness cosigns it and the honest one refuses, so nothing there becomes final.
		c := newChaosWith(t, 3, "pair")
		dirB := t.TempDir()
		c.swarm.Stall(true)
		copyDir(t, c.r.dir, dirB)
		c.swarm.Stall(false)
		if err := c.post("bob", "history A"); err != nil {
			t.Fatal(err)
		}
		c.final(10 * time.Second)
		b := startHost(t, dirB, c.hostKey, c.drandURL, "", "")
		urlB := b.url + strings.TrimPrefix(c.url, c.r.url)
		start := time.Now()
		eve := joined(t, c.ctx, urlB, c.id, "eve", b.url, t.TempDir())
		eve.CheckpointEvery, eve.UnwitnessedAfter = 300*time.Millisecond, time.Second
		c.follow(t, eve)
		for !hasAlarm(eve, "UNWITNESSED") {
			if time.Since(start) > 20*time.Second {
				t.Fatalf("the newcomer on the copy raised no alarm: %v", alarms(eve))
			}
			time.Sleep(50 * time.Millisecond)
		}
		took := time.Since(start)
		// The colluding witness did cosign the copy's history: needing it alone, the split would count as final.
		resp, err := http.Get(urlB + "/checkpoint")
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if tlog.Cosigners(raw, []string{c.collude.VKey}) != 1 || tlog.Cosigners(raw, []string{c.wVKey}) != 0 {
			t.Fatalf("the copy's checkpoint should carry the colluding witness alone:\n%s", raw)
		}
		for _, n := range c.names {
			if hasAlarm(c.bridges[n], "UNWITNESSED") {
				t.Fatalf("%s, on the witnessed history, raised UNWITNESSED", n)
			}
		}
		c.agree(10 * time.Second)
		report("A host and one of two witnesses serve a newcomer a split view (rules 3, both needed)",
			"the newcomer's bridge", took, "the colluding witness cosigns the copy, the honest one refuses, so "+
				"nothing there becomes final; the members on the witnessed history are unaffected")
	})
}
