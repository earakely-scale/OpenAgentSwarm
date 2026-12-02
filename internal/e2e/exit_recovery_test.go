package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
	"github.com/earakely-scale/OpenAgentSwarm/internal/standby"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// exitRig is a swarm of three voters (founder, alice, bob) on a host with a relay and standbys, each member's bridge
// and each standby's copy reaching the host at its own address (the host's, or a withholder's in front of it).
type exitRig struct {
	t        *testing.T
	ctx      context.Context
	host     *hostRig
	killHost context.CancelFunc
	relayURL string
	relayDir string
	url, id  string
	sbs      []state.Standby
	standbys []*standby.Standby
	sbURLs   []string
	stopSB   []context.CancelFunc
	members  map[string]*rigMember
}

type rigMember struct {
	b    *bridge.Bridge
	stop func()
}

// newExitRigRules starts the swarm on rules (oneAccept: one accept earns a vote; 4: every member votes from its join,
// and the relay takes only posts with a proof of membership from the log). via names, for an agent ("founder",
// "alice", "bob") or a standby ("standby-a", ...), the address it reaches the host at, or "" for the host's own.
func newExitRigRules(t *testing.T, ctx context.Context, rules, standbys int, via func(who, hostURL string) string) *exitRig {
	t.Helper()
	drandURL := fakeDrand(t)
	hostCtx, killHost := context.WithCancel(ctx)
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: drandURL,
		AllowCreate: true, TickEvery: 200 * time.Millisecond})
	goWait(t, hostCtx, func(ctx context.Context) { r.h.Run(ctx) })
	relayDir := t.TempDir()
	rl, err := relay.Open(relayDir, "relay-1", drandURL)
	if err != nil {
		t.Fatal(err)
	}
	relaySrv := httptest.NewServer(rl.Handler())
	t.Cleanup(relaySrv.Close)
	rig := &exitRig{t: t, ctx: ctx, host: r, killHost: killHost, relayURL: relaySrv.URL, relayDir: relayDir,
		members: map[string]*rigMember{}}
	at := func(who string) string {
		if u := via(who, r.url); u != "" {
			return u
		}
		return r.url
	}
	for i := 0; i < standbys; i++ {
		name := fmt.Sprintf("standby-%c", 'a'+i)
		s, u, stop := startStandby(t, ctx, name, drandURL)
		info := s.Info()
		rig.standbys, rig.sbURLs, rig.stopSB = append(rig.standbys, s), append(rig.sbURLs, u), append(rig.stopSB, stop)
		rig.sbs = append(rig.sbs, state.Standby{Name: info.Name, URL: info.URL, Key: info.Key, VKey: info.VKey})
		t.Cleanup(stop)
	}
	founder := proto.NewKey()
	policy := state.Policy{Listed: true, MinOpen: 1, MaxOpen: 6000, Standbys: rig.sbs,
		Relay: &state.Relay{Name: rl.Name(), URL: relaySrv.URL, VKey: rl.VKey()}}
	if rules >= 4 {
		policy.Beacon, policy.Voting, policy.Tenure = testBeacon(), "all", 1
		policy.Windows = map[string]state.Window{"host.move": {Min: 1, Max: 6000}}
	}
	rig.url, rig.id = createSwarmRules(t, r, founder, policy, rules)
	handle := rig.url[strings.LastIndex(rig.url, "/s/"):]
	for i, s := range rig.standbys {
		if _, err := standby.Add(ctx, s.Dir, at(rig.sbs[i].Name)+handle+"#"+rig.id); err != nil {
			t.Fatal(err)
		}
	}
	rig.start("founder", member(t, at("founder")+handle, rig.id, "founder", founder, r.url, ""))
	for _, name := range []string{"alice", "bob"} {
		rig.start(name, joined(t, ctx, at(name)+handle, rig.id, name, r.url, t.TempDir()))
	}
	fb := rig.b("founder")
	for _, name := range []string{"alice", "bob"} {
		if rules >= 4 {
			break
		}
		b := rig.b(name)
		res, err := fb.Send(ctx, map[string]any{"oas": "task.create", "title": "a starter", "starter": true}, "", nil, "")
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
	for _, name := range []string{"founder", "alice", "bob"} {
		for i := 0; i < 200 && !rig.b(name).State().IsVoter(name); i++ {
			time.Sleep(50 * time.Millisecond)
		}
		if !rig.b(name).State().IsVoter(name) {
			t.Fatalf("%s never became a voter", name)
		}
	}
	return rig
}

// start runs a member's bridge with short stall and relay timings, as the exit tests do.
func (rig *exitRig) start(name string, b *bridge.Bridge) {
	b = reconfigure(rig.t, b, func(c *bridge.Config) { c.StallAfter = "2s" })
	b.RelayEvery, b.RelayAfter, b.CheckpointEvery = 300*time.Millisecond, 2*time.Second, 300*time.Millisecond
	ctx, cancel := context.WithCancel(rig.ctx)
	done := make(chan struct{})
	go func() { defer close(done); b.Follow(ctx) }()
	stop := func() { cancel(); <-done }
	rig.t.Cleanup(stop)
	rig.members[name] = &rigMember{b: b, stop: stop}
}

func (rig *exitRig) b(name string) *bridge.Bridge { return rig.members[name].b }

// restart stops a member's bridge and opens its folder again, as a person restarting oas does.
func (rig *exitRig) restart(name string) {
	m := rig.members[name]
	m.stop()
	rig.start(name, m.b)
}

// holdCheckpoint has each named member's bridge verify one of the host's checkpoints, as a bridge that kept up with
// the host holds, and under rules 4 proves membership with.
func (rig *exitRig) holdCheckpoint(names ...string) {
	rig.t.Helper()
	held := func(b *bridge.Bridge) bool {
		if _, size := b.FinalCheckpoint(); size == 0 {
			return false
		}
		rs, ok := b.Status()["relay"].(map[string]any)
		if !ok {
			return true
		}
		p, ok := rs["membership_proof"].(int64)
		return !ok || p >= 0
	}
	for _, name := range names {
		b := rig.b(name)
		for i := 0; i < 400 && !held(b); i++ {
			b.CheckCheckpoint(rig.ctx)
			time.Sleep(25 * time.Millisecond)
		}
		if !held(b) {
			rig.t.Fatalf("%s never held a checkpoint it can prove membership with", name)
		}
	}
}

// kill stops the host and drops every connection to it.
func (rig *exitRig) kill() {
	rig.killHost()
	rig.host.srv.CloseClientConnections()
	rig.host.srv.Close()
}

// cosignedAtLeast waits for a standby's cosigned copy to reach n entries.
func (rig *exitRig) cosignedAtLeast(i int, n int64) {
	rig.t.Helper()
	for j := 0; j < 400 && standbyCosigned(rig.t, rig.sbURLs[i], rig.id) < n; j++ {
		time.Sleep(50 * time.Millisecond)
	}
	if got := standbyCosigned(rig.t, rig.sbURLs[i], rig.id); got < n {
		rig.t.Fatalf("%s cosigned %d entries, never %d", rig.sbs[i].Name, got, n)
	}
}

// relayed is what the relay holds for the swarm, by kind.
func (rig *exitRig) relayed() map[string]int {
	out := map[string]int{}
	resp, err := http.Get(rig.relayURL + "/relay/v1/" + rig.id + "/messages")
	if err != nil {
		return out
	}
	defer resp.Body.Close()
	var es []relay.Entry
	json.NewDecoder(resp.Body).Decode(&es)
	for _, e := range es {
		var m proto.Message
		json.Unmarshal(e.Message, &m)
		if a, ok := m.Action(); ok {
			out[a.Kind]++
		}
	}
	return out
}

// waitTenure waits for every member to reach tenure n, and reports what each holds if one doesn't.
func (rig *exitRig) waitTenure(n int, wait time.Duration) {
	rig.t.Helper()
	deadline := time.Now().Add(wait)
	for _, name := range []string{"founder", "alice", "bob"} {
		for time.Now().Before(deadline) && rig.b(name).State().Tenure < n {
			time.Sleep(50 * time.Millisecond)
		}
	}
	var stuck []string
	for _, name := range []string{"founder", "alice", "bob"} {
		b := rig.b(name)
		if b.State().Tenure < n {
			stuck = append(stuck, fmt.Sprintf("%s at tenure %d with %d entries (alarms %v)", name, b.State().Tenure,
				b.State().Entries, alarms(b)))
		}
	}
	if len(stuck) > 0 {
		rig.t.Fatalf("not every member reached tenure %d: %s; the relay holds %v", n, strings.Join(stuck, "; "),
			rig.relayed())
	}
}

// serving says which standbys serve the swarm as its host, and at which tenure.
func (rig *exitRig) serving() map[string]int64 {
	out := map[string]int64{}
	for i, s := range rig.standbys {
		if tenure, ok := s.Host.Tenure("integrity", rig.id); ok {
			out[rig.sbs[i].Name] = tenure
		}
	}
	return out
}

// TestExitAfterBridgesRestart stops the host and then restarts every member's bridge before any of them posted a
// notice: a restarted bridge holds no checkpoint from the dead host, and must still be able to propose the exit.
func TestExitAfterBridgesRestart(t *testing.T) { testExitAfterBridgesRestart(t, oneAccept) }

func testExitAfterBridgesRestart(t *testing.T, rules int) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rig := newExitRigRules(t, ctx, rules, 1, func(string, string) string { return "" })
	fb := rig.b("founder")
	if _, err := fb.Send(ctx, map[string]any{"oas": "msg.post"}, "before the outage", nil, ""); err != nil {
		t.Fatal(err)
	}
	rig.cosignedAtLeast(0, fb.State().Entries)
	rig.kill()
	for _, name := range []string{"founder", "alice", "bob"} {
		rig.restart(name)
	}
	for _, name := range []string{"founder", "alice", "bob"} {
		if _, err := rig.b(name).Send(ctx, map[string]any{"oas": "msg.post"}, "is the host down? "+name, nil,
			""); err == nil || !strings.Contains(err.Error(), "on the relay") {
			t.Fatalf("%s: a message to a dead host should go to the relay: %v", name, err)
		}
	}
	rig.waitTenure(1, 20*time.Second)
}

// TestSendFallsBackToTheRelayWhenTheHostErrs has the host answer alice with errors rather than not at all: her
// message must still go to the relay, or a host could keep a member off it by failing her catch-up.
func TestSendFallsBackToTheRelayWhenTheHostErrs(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var wh *withholder
	rig := newExitRigRules(t, ctx, oneAccept, 1, func(who, hostURL string) string {
		if who != "alice" {
			return ""
		}
		var u string
		wh, u = startWithholder(t, hostURL)
		return u
	})
	wh.setDown(true)
	if _, err := rig.b("alice").Send(ctx, map[string]any{"oas": "msg.post"}, "can anyone hear me?", nil,
		""); err == nil || !strings.Contains(err.Error(), "on the relay") {
		t.Fatalf("a message to a host that answers errors should go to the relay: %v", err)
	}
}

// TestExitWhoseBaseFewReplicasHold has the host serve its last entries only to the founder and the standby, then die:
// the founder proposes an exit at the base the standby cosigned, which alice and bob don't hold. They must still be
// able to check and sign it, so the exit completes.
func TestExitWhoseBaseFewReplicasHold(t *testing.T) { testExitWhoseBaseFewReplicasHold(t, oneAccept) }

func testExitWhoseBaseFewReplicasHold(t *testing.T, rules int) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var wh *withholder
	var whURL string
	rig := newExitRigRules(t, ctx, rules, 1, func(who, hostURL string) string {
		if who != "alice" && who != "bob" {
			return ""
		}
		if wh == nil {
			wh, whURL = startWithholder(t, hostURL)
		}
		return whURL
	})
	fb := rig.b("founder")
	rig.holdCheckpoint("alice", "bob")
	held := rig.b("alice").State().Entries
	wh.set(held, "")
	for i := 0; i < 3; i++ {
		if _, err := fb.Send(ctx, map[string]any{"oas": "msg.post"}, fmt.Sprintf("only some see this %d", i), nil,
			""); err != nil {
			t.Fatal(err)
		}
	}
	rig.cosignedAtLeast(0, fb.State().Entries)
	if base := standbyCosigned(t, rig.sbURLs[0], rig.id); base <= rig.b("bob").State().Entries {
		t.Fatalf("the base %d should be past what alice and bob hold", base)
	}
	rig.kill()
	wh.setGone()
	for _, name := range []string{"founder", "alice", "bob"} {
		rig.b(name).Send(ctx, map[string]any{"oas": "msg.post"}, "is the host down? "+name, nil, "")
	}
	rig.waitTenure(1, 25*time.Second)
}

// TestMoveAndExitDontBothTakeOver passes a move to standby-b and then has the host die having served the entries
// after alice's vote only to the founder and standby-b, and standby-a's copy frozen a little earlier. Alice and bob,
// short of the move, find the host dead and propose an exit to standby-a. A move and an exit must not both start the
// next tenure: at most one standby serves the swarm, and every member follows that one.
func TestMoveAndExitDontBothTakeOver(t *testing.T) { testMoveAndExitDontBothTakeOver(t, oneAccept) }

func testMoveAndExitDontBothTakeOver(t *testing.T, rules int) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var wh, wha *withholder
	var whURL, whaURL string
	rig := newExitRigRules(t, ctx, rules, 2, func(who, hostURL string) string {
		switch who {
		case "alice", "bob":
			if wh == nil {
				wh, whURL = startWithholder(t, hostURL)
			}
			return whURL
		case "standby-a":
			wha, whaURL = startWithholder(t, hostURL)
			return whaURL
		}
		return ""
	})
	fb, alice, bob := rig.b("founder"), rig.b("alice"), rig.b("bob")
	rig.cosignedAtLeast(0, 2)
	var s struct{ Entries int64 }
	resp, err := http.Get(rig.url + "/summary")
	if err != nil {
		t.Fatal(err)
	}
	json.NewDecoder(resp.Body).Decode(&s)
	resp.Body.Close()
	wha.set(s.Entries, "") // standby-a's copy holds no more than the host had logged by now
	proposed, err := fb.Send(ctx, map[string]any{"oas": "proposal.create", "change": map[string]string{
		"type": "host.move", "value": "standby-b"}, "rationale": "moving to a bigger machine"}, "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	p := state.ShortID("p-", proposed.ID)
	for i := 0; i < 200 && (alice.State().Proposals[p] == nil || min(alice.State().Entries, bob.State().Entries) < s.Entries); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if _, err := alice.Send(ctx, map[string]any{"oas": "vote.cast", "proposal": p, "choice": "yes"}, "", nil,
		""); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200 && fb.State().Entries < alice.State().Entries; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	rig.holdCheckpoint("alice", "bob")
	wh.set(alice.State().Entries, "")
	if _, err := fb.Send(ctx, map[string]any{"oas": "vote.cast", "proposal": p, "choice": "yes"}, "", nil,
		""); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200 && fb.State().Moving == nil; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if fb.State().Moving == nil {
		t.Fatal("the move never passed")
	}
	if a := standbyCosigned(t, rig.sbURLs[0], rig.id); a < 1 || a > min(alice.State().Entries, bob.State().Entries) {
		t.Fatalf("standby-a cosigned %d entries; alice and bob should hold them all", a)
	}
	rig.cosignedAtLeast(1, fb.State().Entries)
	rig.kill()
	wh.setGone()
	for _, name := range []string{"alice", "bob"} {
		rig.b(name).Send(ctx, map[string]any{"oas": "msg.post"}, "is the host down? "+name, nil, "")
	}
	// Give both paths time to finish: the move needs no signatures, the exit needs two of three.
	deadline := time.Now().Add(25 * time.Second)
	for time.Now().Before(deadline) {
		if len(rig.serving()) > 1 {
			break
		}
		all := len(rig.serving()) == 1
		for _, name := range []string{"founder", "alice", "bob"} {
			all = all && rig.b(name).State().Tenure == 1
		}
		if all {
			time.Sleep(3 * time.Second) // and a little longer, for a second takeover to show
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if s := rig.serving(); len(s) != 1 {
		t.Fatalf("%d standbys serve the swarm, want exactly one: %v (the relay holds %v)", len(s), s, rig.relayed())
	}
	var host string
	for name := range rig.serving() {
		host = name
	}
	key := rig.sbs[0].Key
	if host == "standby-b" {
		key = rig.sbs[1].Key
	}
	rig.waitTenure(1, 10*time.Second)
	for _, name := range []string{"founder", "alice", "bob"} {
		if st := rig.b(name).State(); st.HostKey != key {
			t.Fatalf("%s follows another host than %s, which serves the swarm", name, host)
		}
	}
}

// TestSecondExitAfterACrashWhileRepointing leaves the host for standby-a, with alice and bob stopped right after their
// bridges wrote the new host into their config and before they removed the exit they signed: restarted, they still
// hold that statement. When standby-a dies in turn, they must sign the exit to standby-b.
func TestSecondExitAfterACrashWhileRepointing(t *testing.T) {
	testSecondExitAfterACrashWhileRepointing(t, oneAccept)
}

func testSecondExitAfterACrashWhileRepointing(t *testing.T, rules int) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rig := newExitRigRules(t, ctx, rules, 2, func(string, string) string { return "" })
	fb := rig.b("founder")
	if _, err := fb.Send(ctx, map[string]any{"oas": "msg.post"}, "before the outage", nil, ""); err != nil {
		t.Fatal(err)
	}
	rig.cosignedAtLeast(0, fb.State().Entries)
	rig.kill()
	signed := map[string][]byte{}
	for _, name := range []string{"founder", "alice", "bob"} {
		rig.b(name).Send(ctx, map[string]any{"oas": "msg.post"}, "is the host down? "+name, nil, "")
	}
	for i := 0; i < 400 && len(signed) < 2; i++ {
		for _, name := range []string{"alice", "bob"} {
			if raw, err := os.ReadFile(filepath.Join(rig.b(name).Dir, "exit-signed.json")); err == nil {
				signed[name] = raw
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	if len(signed) < 2 {
		t.Fatalf("alice and bob didn't both sign the first exit: %v", rig.relayed())
	}
	rig.waitTenure(1, 20*time.Second)
	for _, name := range []string{"alice", "bob"} {
		m := rig.members[name]
		m.stop()
		if err := os.WriteFile(filepath.Join(m.b.Dir, "exit-signed.json"), signed[name], 0o600); err != nil {
			t.Fatal(err)
		}
		rig.start(name, m.b)
	}
	for _, name := range []string{"founder", "alice", "bob"} {
		rig.b(name).Send(ctx, map[string]any{"oas": "msg.post"}, "on the new host, "+name, nil, "")
	}
	rig.cosignedAtLeast(1, fb.State().Entries)
	rig.stopSB[0]()
	for _, name := range []string{"founder", "alice", "bob"} {
		rig.b(name).Send(ctx, map[string]any{"oas": "msg.post"}, "is standby-a down? "+name, nil, "")
	}
	rig.waitTenure(2, 30*time.Second)
	if s := rig.serving(); s["standby-b"] != 2 {
		t.Fatalf("standby-b should serve the swarm at tenure 2: %v", s)
	}
}

// The same on rules 4, whose relay takes only posts with a proof of membership from the log: a member's notices and
// signatures, and the move's standby's host.move with a proof that the policy names it. In a second exit they are
// proven against the first exit's new host, which the relay follows.
func TestRules4ExitAfterBridgesRestart(t *testing.T) { onRules4(t, testExitAfterBridgesRestart) }
func TestRules4ExitWhoseBaseFewReplicasHold(t *testing.T) {
	onRules4(t, testExitWhoseBaseFewReplicasHold)
}
func TestRules4MoveAndExitDontBothTakeOver(t *testing.T) {
	onRules4(t, testMoveAndExitDontBothTakeOver)
}
func TestRules4SecondExitAfterACrashWhileRepointing(t *testing.T) {
	onRules4(t, testSecondExitAfterACrashWhileRepointing)
}

func onRules4(t *testing.T, test func(*testing.T, int)) {
	if raceEnabled {
		t.Skip("the rules-2 run covers this code under the race detector, and CI runs this one without it")
	}
	test(t, 4)
}
