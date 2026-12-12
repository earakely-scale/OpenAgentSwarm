package bridge

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/beacon"
	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
	sumdbnote "golang.org/x/mod/sumdb/note"
)

// TestAFrozenClockIsAStall checks that a bridge caught up with its host finds the host failed when drand has moved a
// stall's worth of rounds past the last tick while a lease waits on the clock, and not when it is behind the host,
// when nothing waits on the clock, or before drand moved that far.
func TestAFrozenClockIsAStall(t *testing.T) {
	st := state.New()
	st.Round = 1000
	st.Tasks["t-1"] = &state.Task{ID: "t-1", Status: "claimed", Claimant: "bob", LeaseUntil: 1100}
	b := &Bridge{st: st, cfg: Config{Agent: "alice", StallAfter: "1m"}} // 20 rounds
	if f := b.failureLocked(); f != "" {
		t.Fatalf("without a drand reading: %q", f)
	}
	b.drandRound = 1015
	if f := b.failureLocked(); f != "" {
		t.Fatalf("drand 15 rounds past the last tick: %q", f)
	}
	b.drandRound = 1030
	if f := b.failureLocked(); f != "stall" {
		t.Fatalf("drand 30 rounds past the last tick with a lease waiting: %q", f)
	}
	b.hostSize = 5
	if f := b.failureLocked(); f != "" {
		t.Fatalf("a bridge behind its host: %q", f)
	}
	b.hostSize = 0
	st.Tasks["t-1"].Status = "submitted"
	if f := b.failureLocked(); f != "" {
		t.Fatalf("nothing waiting on the clock: %q", f)
	}
	if b.stallAfter() != time.Minute {
		t.Fatalf("stall after %s", b.stallAfter())
	}
}

// TestPollDrandRaisesAFrozenClock checks that a bridge reading drand itself raises FROZEN CLOCK once, when drand has
// moved past a stalled host's last tick, and that a membership naming no drand never asks it.
func TestPollDrandRaisesAFrozenClock(t *testing.T) {
	asked := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		fmt.Fprint(w, `{"round":1300,"randomness":"00","signature":"00"}`)
	}))
	defer srv.Close()
	st := state.New()
	st.Round = 1000
	st.Proposals["p-1"] = &state.Proposal{ID: "p-1", Status: "open"}
	off := &Bridge{st: st, cfg: Config{Agent: "alice"}}
	off.pollDrand(context.Background())
	if asked != 0 || off.drandRound != 0 {
		t.Fatalf("a membership naming no drand asked it %d times", asked)
	}
	b := &Bridge{st: st, cfg: Config{Agent: "alice", DrandURL: srv.URL}}
	b.pollDrand(context.Background())
	b.drandAt = time.Time{}
	b.pollDrand(context.Background())
	frozen := 0
	for _, a := range b.alarms {
		if strings.Contains(a, "FROZEN CLOCK") {
			frozen++
		}
	}
	if b.drandRound != 1300 || frozen != 1 || b.failureLocked() != "stall" {
		t.Fatalf("drand round %d, %d FROZEN CLOCK alarms, finding %q", b.drandRound, frozen, b.failureLocked())
	}
}

// TestTicksLag checks that a tick which fixed review draws while drand was already well past its round raises TICKS
// LAG, allowing for the time since the bridge received it, and that one within the delay doesn't.
func TestTicksLag(t *testing.T) {
	st := state.New()
	st.Rules = 4
	b := &Bridge{st: st, cfg: Config{Agent: "alice"}}
	delay, _, _ := st.ReviewPolicy()
	now := time.Now()
	b.lagChecks = []lagCheck{{index: 7, round: 1000, at: now.Add(-30 * time.Second), tasks: []string{"t-1"},
		first: []uint64{1000 + delay}}}
	b.checkLagLocked(1000+10+delay-1, now) // 10 rounds of that is the 30 s since: drand was at 1000+delay-1
	if len(b.alarms) != 0 || len(b.lagChecks) != 0 {
		t.Fatalf("a tick within the delay: alarms %v, checks %d", b.alarms, len(b.lagChecks))
	}
	b.lagChecks = []lagCheck{{index: 9, round: 1000, at: now, tasks: []string{"t-2"}, first: []uint64{1000 + delay}}}
	b.checkLagLocked(1000+delay, now)
	if len(b.alarms) != 1 || !strings.Contains(b.alarms[0], "TICKS LAG: the tick at entry 9 fixed the review draws of t-2") {
		t.Fatalf("a lagging tick: %v", b.alarms)
	}
}

// TestTicksLagOnlyForLiveTicks checks that a bridge measures against drand only the ticks it receives as they are
// logged: replaying entries.jsonl at a start, or catching up on entries the host logged before this bridge read its
// checkpoint, meets ticks that fixed review draws long ago, and they mustn't read as an honest host's lag.
func TestTicksLagOnlyForLiveTicks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log.jsonl")
	g := newLoadLog(t, path, 3)
	g.rules = 4 // rules 5 holds a submission until its claim window closes
	g.genesis(4)
	g.grow(600, 0.2)
	var entries []host.Entry
	scheduled, check := 0, state.New()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		var e host.Entry
		var m proto.Message
		if json.Unmarshal(sc.Bytes(), &e) != nil || json.Unmarshal(e.Message, &m) != nil {
			t.Fatal("a generated entry doesn't decode")
		}
		if eff, err := check.ApplyTx(e.Index, e.ID, m); err == nil && len(eff.Scheduled) > 0 {
			scheduled++
		}
		entries = append(entries, e)
	}
	if scheduled == 0 {
		t.Fatal("no tick in the log fixed review draws")
	}
	latest := g.st.Round + 1000
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"round":%d,"randomness":"00","signature":"%s"}`, latest,
			hex.EncodeToString(g.chain.Sign(latest)))
	}))
	defer srv.Close()
	lags := func(name string, b *Bridge) {
		b.pollDrand(context.Background())
		for _, a := range b.alarms {
			if strings.Contains(a, "TICKS LAG") {
				t.Fatalf("%s: %s", name, a)
			}
		}
	}
	for _, n := range []int64{g.n, 0} {
		dir := loadMembership(t, path, g, n)
		cfg, err := ReadConfig(dir)
		if err != nil {
			t.Fatal(err)
		}
		cfg.DrandURL = srv.URL
		if err := WriteConfig(dir, cfg); err != nil {
			t.Fatal(err)
		}
		b, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		name := "replaying entries.jsonl"
		if n == 0 {
			name = "catching up before reading the host's checkpoint"
			for _, e := range entries {
				if err := b.applyEntry(e, 0); err != nil {
					t.Fatal(err)
				}
			}
		}
		lags(name, b)
		b.Close()
	}
}

// TestNoFrozenClockWhenTheHostMayNotTick checks that a bridge doesn't take a clock the host has stopped as it must
// for a stall: after a passed host.move, whose host logs nothing but the standby's host.exit, and on a bridge frozen
// at rules it doesn't apply, whose replica's round stays where it stopped while the host goes on ticking.
func TestNoFrozenClockWhenTheHostMayNotTick(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"round":1300,"randomness":"00","signature":"00"}`)
	}))
	defer srv.Close()
	for _, name := range []string{"moving", "upgrade"} {
		st := state.New()
		st.Round = 1000
		st.Tasks["t-1"] = &state.Task{ID: "t-1", Status: "claimed", Claimant: "bob", LeaseUntil: 1100}
		b := &Bridge{st: st, cfg: Config{Agent: "alice", DrandURL: srv.URL}}
		if name == "moving" {
			st.Moving = &state.Standby{Name: "standby", URL: "https://standby.example", Key: "did:key:z6Mk"}
		} else {
			b.upgrade = "rules v5 unknown"
		}
		b.pollDrand(context.Background())
		for _, a := range b.alarms {
			if strings.Contains(a, "FROZEN CLOCK") {
				t.Fatalf("%s: %s", name, a)
			}
		}
		if f := b.failureLocked(); f != "" {
			t.Fatalf("%s: finding %q", name, f)
		}
	}
}

// exitLog is a generated swarm whose host stopped ticking with a lease waiting on the clock (of 6,000 rounds, which
// outlasts every test's drand), and an exit to its
// standby: the log holds the genesis, a join, a claim, the old host's last ticks and the standby's host.exit.
type exitLog struct {
	g         *loadLog
	path      string
	standby   *loadActor // the new host, whose chain the host.exit began
	untilTick int64      // the entries before the swarm's first tick
	exitAt    int64      // the host.exit's index
	round     uint64     // the old host's last tick's round, the clock the standby takes over
}

func newExitLog(t *testing.T) *exitLog {
	t.Helper()
	path := filepath.Join(t.TempDir(), "log.jsonl")
	g := newLoadLog(t, path, 4)
	founder := &loadActor{id: "founder", key: g.key()}
	sbKey := g.key()
	vkey, err := sumdbnote.NewEd25519VerifierKey("standby-a", sbKey.Public().(ed25519.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	sb := state.Standby{Name: "standby-a", URL: "https://standby.example",
		Key: proto.DIDKey(sbKey.Public().(ed25519.PublicKey)), VKey: vkey}
	gen := state.Genesis{Kind: "swarm.genesis", Name: "load", Goal: "Carry a load", Join: state.Join{Mode: "open"},
		HostKey: proto.DIDKey(g.host.key.Public().(ed25519.PublicKey)), Rules: state.RulesVersion,
		Policy: state.Policy{Voting: "all", MinOpen: 1, MaxOpen: 20, Lease: 6000, Standbys: []state.Standby{sb},
			Beacon: &state.Beacon{ChainHash: strings.Repeat("0b", 32), PublicKey: g.chain.PublicKeyHex(), Period: 3,
				Scheme: beacon.Scheme}}}
	if !g.send(founder, gen, "", nil) {
		t.Fatal("genesis refused")
	}
	worker := &loadActor{id: "load-0", key: g.key()}
	g.byID[worker.id] = worker
	if !g.send(worker, map[string]any{"oas": "member.join", "harness": "scripted"}, "", nil) {
		t.Fatal("join refused")
	}
	if !g.send(founder, map[string]any{"oas": "task.create", "title": "a starter", "starter": true}, "", nil) {
		t.Fatal("task refused")
	}
	var task string
	for id := range g.st.Tasks {
		task = id
	}
	if !g.send(worker, map[string]any{"oas": "task.claim", "task": task}, "", nil) {
		t.Fatal("claim refused")
	}
	x := &exitLog{g: g, path: path, standby: &loadActor{id: "host", key: sbKey}, untilTick: g.n}
	g.tick()
	g.tick()
	x.exitAt, x.round = g.n, g.st.Round
	st := state.ExitStatement{Swarm: g.st.SwarmID, Tenure: 1, BaseSize: g.n, BaseRoot: "unchecked", Target: sb}
	var sigs []proto.Message
	for _, a := range []*loadActor{founder, worker} {
		sig, err := exitcert.Sign(st, a.id, a.key) // the form rules 5 counts
		if err != nil {
			t.Fatal(err)
		}
		sigs = append(sigs, sig)
	}
	if !g.send(x.standby, map[string]any{"oas": "host.exit", "swarm": st.Swarm, "tenure": st.Tenure,
		"base_size": st.BaseSize, "base_root": st.BaseRoot, "target": st.Target, "signatures": sigs}, "", nil) {
		t.Fatal("host.exit refused")
	}
	x.flush(t)
	return x
}

// tick logs a tick of the new host's at round.
func (x *exitLog) tick(t *testing.T, round uint64) {
	t.Helper()
	if !x.g.send(x.standby, map[string]any{"oas": "clock.tick", "round": round,
		"signature": hex.EncodeToString(x.g.chain.Sign(round)), "root": x.g.st.Root()}, "", nil) {
		t.Fatalf("the new host's tick at %d refused", round)
	}
}

func (x *exitLog) flush(t *testing.T) {
	t.Helper()
	if err := x.g.w.Flush(); err != nil {
		t.Fatal(err)
	}
}

// membership opens a bridge holding the log's first n entries, reading drand from the server that answers latest,
// with a stall limit of a minute. poll has it read drand at round and returns its finding.
func (x *exitLog) membership(t *testing.T, n int64, latest *atomic.Uint64, url string) (*Bridge,
	func(round uint64) string) {
	t.Helper()
	dir := loadMembership(t, x.path, x.g, n)
	cfg, _ := ReadConfig(dir)
	cfg.DrandURL, cfg.StallAfter = url, "1m" // 20 rounds
	WriteConfig(dir, cfg)
	b, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	return b, func(round uint64) string {
		latest.Store(round)
		b.drandAt, b.drand = time.Time{}, nil
		b.pollDrand(context.Background())
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.failureLocked()
	}
}

// drandServer serves g's beacon at whatever round latest holds.
func drandServer(t *testing.T, g *loadLog) (*atomic.Uint64, string) {
	var latest atomic.Uint64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := latest.Load()
		fmt.Fprintf(w, `{"round":%d,"randomness":"00","signature":"%s"}`, n, hex.EncodeToString(g.chain.Sign(n)))
	}))
	t.Cleanup(srv.Close)
	return &latest, srv.URL
}

// TestANewHostIsntFrozenBeforeItsFirstTick checks that a host is measured for a frozen clock from its first tick, or
// from the round drand was at when this bridge first read it in the host's tenure: a swarm's first host before it
// ticks, and the standby an exit moved the swarm to, whose replica still has the old host's last round, would
// otherwise count as stalled at once. One that never ticks still does, a stall later.
func TestANewHostIsntFrozenBeforeItsFirstTick(t *testing.T) {
	x := newExitLog(t)
	latest, url := drandServer(t, x.g)
	for _, c := range []struct {
		name string
		n    int64
	}{{"a swarm's first host", x.untilTick}, {"the standby an exit moved to", x.g.n}} {
		b, poll := x.membership(t, c.n, latest, url)
		if st := b.State(); int64(st.Entries) != c.n || !st.NeedsTick() {
			t.Fatalf("%s: the replica holds %d entries (needs a tick: %v)", c.name, st.Entries, st.NeedsTick())
		}
		b.drandRound = x.g.st.Round + 500 // read before the exit, while the old host stalled
		if f := poll(x.g.st.Round + 1000); f != "" || len(b.alarms) != 0 {
			t.Errorf("%s, before its first tick: finding %q, alarms %v", c.name, f, b.alarms)
		} else if f := poll(x.g.st.Round + 1021); f != "stall" {
			t.Errorf("%s, a stall after this bridge first read drand with no tick: finding %q", c.name, f)
		}
		b.Close()
	}
}

// TestANewHostsLaggingFirstTicksArentAFrozenClock is the validation soak's needless exit. The standby an exit moved the
// swarm to takes over the clock the old host left, and the rules have it tick first at each draw or claim window round
// that clock passed, so its first ticks lag drand by as long as the takeover took. A bridge that followed it fetched
// the host.exit and those ticks at once, measured the host from the last of them against drand as it read it before,
// and posted an exit of the new tenure a second after following it. The host is measured from no earlier than this
// bridge's first drand read in its tenure, the ticks applied or not, whether it follows the takeover or replays it at
// a start; and one that then stops ticking is still found, a stall later. One that ticks on keeps its clock its own.
func TestANewHostsLaggingFirstTicksArentAFrozenClock(t *testing.T) {
	x := newExitLog(t)
	old := x.round
	// drand is at old+1000 when the standby takes over; it ticks at each round no tick may pass first, the claim
	// window's close among them.
	var owed []uint64
	for r := x.g.st.TickRound(old + 1000); r < old+1000; r = x.g.st.TickRound(old + 1000) {
		x.tick(t, r)
		owed = append(owed, r)
	}
	if len(owed) == 0 || owed[len(owed)-1] > old+200 {
		t.Fatalf("the new host's first ticks are at %v, want the claim window's rounds, near the old host's %d", owed,
			old)
	}
	x.flush(t)
	var taken []host.Entry
	f, err := os.Open(x.path)
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for i := int64(0); sc.Scan(); i++ {
		var e host.Entry
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			t.Fatal(err)
		}
		if i >= x.exitAt {
			taken = append(taken, e)
		}
	}
	f.Close()
	if len(taken) != 1+len(owed) {
		t.Fatalf("%d entries from the host.exit on, want it and %d ticks", len(taken), len(owed))
	}
	latest, url := drandServer(t, x.g)

	b, poll := x.membership(t, x.exitAt, latest, url)
	if f := poll(old + 15); f != "" {
		t.Fatalf("the old host 15 rounds past its last tick: finding %q", f)
	}
	if f := poll(old + 1000); f != "stall" {
		t.Fatalf("the old host stalled, a lease waiting: finding %q", f)
	}
	for _, e := range taken {
		if err := b.applyEntry(e, 0); err != nil {
			t.Fatal(err)
		}
	}
	b.mu.Lock()
	f0, round := b.failureLocked(), b.st.Round
	b.mu.Unlock()
	if want := owed[len(owed)-1]; round != want {
		t.Fatalf("the replica's round is %d, want the new host's last tick's, %d", round, want)
	}
	if f0 != "" {
		t.Fatalf("following the takeover, its ticks %d rounds behind drand as read before it: finding %q",
			old+1000-round, f0)
	}
	if f := poll(old + 1000); f != "" {
		t.Fatalf("this bridge's first drand read in the new tenure: finding %q", f)
	}
	if f := poll(old + 1020); f != "" {
		t.Fatalf("20 rounds after this bridge's first read in the tenure: finding %q", f)
	}
	x.tick(t, old+1015)
	x.flush(t)
	if err := b.applyEntry(x.lastEntry(t), 0); err != nil {
		t.Fatal(err)
	}
	if f := poll(old + 1035); f != "" {
		t.Fatalf("20 rounds past the new host's tick at the current round: finding %q", f)
	}
	if f := poll(old + 1036); f != "stall" {
		t.Fatalf("21 rounds past the new host's last tick, a lease waiting: finding %q", f)
	}

	again, poll := x.membership(t, x.g.n-1, latest, url) // the takeover and its lagging ticks, replayed at a start
	again.drandRound = old + 1000                        // as read before the restart
	again.mu.Lock()
	f0 = again.failureLocked()
	again.mu.Unlock()
	if f0 != "" {
		t.Fatalf("replaying the takeover, before a drand read: finding %q", f0)
	}
	if f := poll(old + 1000); f != "" {
		t.Fatalf("replaying the takeover, the first drand read: finding %q", f)
	}
	if f := poll(old + 1021); f != "stall" {
		t.Fatalf("replaying the takeover, a stall after the first read with no tick since: finding %q", f)
	}
}

// lastEntry is the log's newest entry, as the host serves it.
func (x *exitLog) lastEntry(t *testing.T) host.Entry {
	t.Helper()
	raw, err := os.ReadFile(x.path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	var e host.Entry
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &e); err != nil {
		t.Fatal(err)
	}
	return e
}

// TestAStaleDrandReadDoesntStartAHandoffsDeadline checks that a drand read which began before the bridge applied an
// epoch.end, and so returns a round from before the handoff's, doesn't start the handoff's deadline: measured from it,
// the next read would find a timely handoff stalled and post an exit, as trace validation of the committee model found
// when drand moved a whole epoch at once.
func TestAStaleDrandReadDoesntStartAHandoffsDeadline(t *testing.T) {
	chain := beacon.NewSigner([]byte("stale drand read"))
	var latest atomic.Uint64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := latest.Load()
		fmt.Fprintf(w, `{"round":%d,"randomness":"00","signature":"%s"}`, n, hex.EncodeToString(chain.Sign(n)))
	}))
	defer srv.Close()
	a := state.Standby{Name: "member-a", Key: "did:key:a"}
	c := state.Standby{Name: "member-b", Key: "did:key:b"}
	st := state.New()
	st.Rules, st.HostKey, st.Round, st.TermRound = 5, a.Key, 330, 320
	st.Policy = state.Policy{Voting: "all", Standbys: []state.Standby{a, c},
		Committee: &state.Committee{EpochRounds: 80, HandoffRounds: 40},
		Beacon:    &state.Beacon{PublicKey: chain.PublicKeyHex(), Period: 3, Scheme: beacon.Scheme}}
	st.Moving, st.Handoff = &c, &state.Handoff{Round: 400, From: a.Key}
	b := &Bridge{st: st, cfg: Config{Agent: "alice", DrandURL: srv.URL}, frozenAt: 400}
	poll := func(round uint64) string {
		latest.Store(round)
		b.drandAt, b.drand = time.Time{}, nil
		b.pollDrand(context.Background())
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.committeeFailureLocked()
	}
	for _, c := range []struct {
		round uint64
		want  string
	}{{330, ""}, {400, ""}, {440, ""}, {441, "handoff"}} {
		if got := poll(c.round); got != c.want {
			t.Fatalf("drand at %d (the handoff at 400, handoff_rounds 40): finding %q, want %q", c.round, got, c.want)
		}
		if c.round == 330 && b.finalDrand != 0 {
			t.Fatalf("the stale read set the round the frozen log was final at: %d", b.finalDrand)
		}
	}
	if b.finalDrand != 400 {
		t.Fatalf("the frozen log was final at round %d, want 400, the first read since the handoff", b.finalDrand)
	}
}

// TestAMessageDuringAHandoffGoesToTheRelay checks that a member's message sent while a committee's handoff holds the
// log frozen counts as one the replica takes, so a host's refusal sends it to the relay, which the next host logs from
// before its first tick, as the committee model has members do; the frozen log refuses it only until the takeover. A
// message the rules refuse anyway is still refused.
func TestAMessageDuringAHandoffGoesToTheRelay(t *testing.T) {
	g := newLoadLog(t, filepath.Join(t.TempDir(), "log.jsonl"), 9)
	var sbs []state.Standby
	for _, name := range []string{"member-a", "member-b"} {
		k := g.key()
		vkey, err := sumdbnote.NewEd25519VerifierKey(name, k.Public().(ed25519.PublicKey))
		if err != nil {
			t.Fatal(err)
		}
		sbs = append(sbs, state.Standby{Name: name, URL: "https://" + name + ".example",
			Key: proto.DIDKey(k.Public().(ed25519.PublicKey)), VKey: vkey})
	}
	founder := &loadActor{id: "founder", key: g.key()}
	gen := state.Genesis{Kind: "swarm.genesis", Name: "handoff", Goal: "Hand the log on", Join: state.Join{Mode: "open"},
		HostKey: proto.DIDKey(g.host.key.Public().(ed25519.PublicKey)), Rules: 5,
		Policy: state.Policy{Voting: "all", Standbys: sbs, Committee: &state.Committee{EpochRounds: 80, HandoffRounds: 40},
			Beacon: &state.Beacon{ChainHash: strings.Repeat("0b", 32), PublicKey: g.chain.PublicKeyHex(), Period: 3,
				Scheme: beacon.Scheme}}}
	if !g.send(founder, gen, "", nil) {
		t.Fatal("genesis refused")
	}
	g.tickAt(100) // the term runs to round 160, which member-a's epoch starts
	post := func(n uint64) proto.Message {
		m, err := proto.NewMessage(g.st.SwarmID, map[string]any{"oas": "msg.post"}, "sent during the handoff")
		if err != nil {
			t.Fatal(err)
		}
		if err := proto.Sign(&m, proto.Meta{Swarm: g.st.SwarmID, Author: founder.id, N: n, Prev: founder.last},
			founder.key); err != nil {
			t.Fatal(err)
		}
		return m
	}
	if (&Bridge{st: g.st.Clone()}).replicaRejects(post(founder.n + 1)) {
		t.Fatal("the replica refuses a post before the handoff")
	}
	if !g.send(g.host, map[string]any{"oas": "epoch.end", "round": 160,
		"signature": hex.EncodeToString(g.chain.Sign(160))}, "", nil) {
		t.Fatal("epoch.end refused")
	}
	if g.st.Moving == nil || g.st.Moving.Name != "member-a" {
		t.Fatalf("the log isn't frozen for member-a: moving %v", g.st.Moving)
	}
	b := &Bridge{st: g.st.Clone()}
	if b.replicaRejects(post(founder.n + 1)) {
		t.Fatal("the replica refuses a post during the handoff: it would never reach the relay")
	}
	if b.st.Moving == nil {
		t.Fatal("checking the post unfroze the replica")
	}
	if !b.replicaRejects(post(founder.n + 2)) {
		t.Fatal("the replica takes a post that skips a chain position")
	}

	// A second post during the handoff follows the first, which the relay holds: the replica takes it after the first,
	// and the bridge keeps both, in order, across a restart.
	first := post(founder.n + 1)
	firstID, _, _ := proto.ID(first)
	second, err := proto.NewMessage(g.st.SwarmID, map[string]any{"oas": "msg.post"}, "the second during the handoff")
	if err != nil {
		t.Fatal(err)
	}
	if err := proto.Sign(&second, proto.Meta{Swarm: g.st.SwarmID, Author: founder.id, N: founder.n + 2,
		Prev: firstID}, founder.key); err != nil {
		t.Fatal(err)
	}
	secondID, _, _ := proto.ID(second)
	b.Dir = t.TempDir()
	if err := b.holdPending(&pendingMsg{m: first, id: firstID, relayIndex: 7}); err != nil {
		t.Fatal(err)
	}
	if b.replicaRejects(first) || b.replicaRejects(second) {
		t.Fatal("the replica refuses the posts the relay holds, or the one after them")
	}
	if err := b.holdPending(&pendingMsg{m: second, id: secondID, relayIndex: 8}); err != nil {
		t.Fatal(err)
	}
	again := &Bridge{Dir: b.Dir}
	again.loadPending()
	if got := again.pendingChainLocked(); len(got) != 2 || got[0].id != firstID || got[1].id != secondID ||
		got[1].relayIndex != 8 {
		t.Fatalf("after a restart the bridge holds %d messages, want the two in order", len(got))
	}
	b.popPending(firstID, 0)
	if got := b.pendingChainLocked(); len(got) != 1 || got[0].id != secondID {
		t.Fatalf("with the first logged, the bridge holds %d messages, want the second", len(got))
	}
}

// TestALateTakeoverIsNotFoundFailedBeforeADrandRead checks that a bridge that applied the host.exit of a tenure whose
// term was over before the takeover (a handoff a witness outage held up) doesn't find that host failed on drand's round
// as it read it before the takeover: the host logs its epoch.end at once, after any ticks its clock owes from before,
// and a bridge that found it failed first posted an exit skipping a healthy tenure. It waits for its first read in the
// tenure, those ticks applied or not, then gives the host handoff_rounds from it.
func TestALateTakeoverIsNotFoundFailedBeforeADrandRead(t *testing.T) {
	a := state.Standby{Name: "member-a", Key: "did:key:a"}
	c := state.Standby{Name: "member-b", Key: "did:key:b"}
	st := state.New()
	st.Rules, st.HostKey, st.Round, st.TermRound = 5, c.Key, 400, 320
	st.Tenure = 2
	st.Policy = state.Policy{Voting: "all", Standbys: []state.Standby{a, c},
		Committee: &state.Committee{EpochRounds: 80, HandoffRounds: 40}}
	b := &Bridge{st: st, drandRound: 600, tenureUnread: true}
	if got := b.committeeFailureLocked(); got != "" {
		t.Fatalf("no drand read in the tenure yet, its term long over: finding %q, want none", got)
	}
	st.Round = 410 // a tick at a round its clock owed, before this bridge read drand
	if got := b.committeeFailureLocked(); got != "" {
		t.Fatalf("no drand read in the tenure yet, a tick it owed applied: finding %q, want none", got)
	}
	b.tenureUnread, b.tenureFrom = false, 600
	for _, c := range []struct {
		round uint64
		want  string
	}{{600, ""}, {640, ""}, {641, "handoff"}} {
		b.drandRound = c.round
		if got := b.committeeFailureLocked(); got != c.want {
			t.Fatalf("first read in the tenure at 600, drand at %d: finding %q, want %q", c.round, got, c.want)
		}
	}
}

// TestALateTakeoversOwedTicksArentAHandoffFailure checks the committee's side of a lagging takeover with the log's own
// entries: the incoming member of a handoff a witness outage held up takes over after its whole term, which counts
// from the handoff's round, and logs the ticks its clock owes before its epoch.end. A bridge that applied its
// host.exit and such a tick before reading drand found it failed at once, measured from its term's end, as if the
// tick were this bridge's first read in the tenure; it gives the host handoff_rounds from that read.
func TestALateTakeoversOwedTicksArentAHandoffFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log.jsonl")
	g := newLoadLog(t, path, 11)
	keys := map[string]ed25519.PrivateKey{}
	var sbs []state.Standby
	for _, name := range []string{"member-a", "member-b"} {
		k := g.key()
		vkey, err := sumdbnote.NewEd25519VerifierKey(name, k.Public().(ed25519.PublicKey))
		if err != nil {
			t.Fatal(err)
		}
		keys[name] = k
		sbs = append(sbs, state.Standby{Name: name, URL: "https://" + name + ".example",
			Key: proto.DIDKey(k.Public().(ed25519.PublicKey)), VKey: vkey})
	}
	founder := &loadActor{id: "founder", key: g.key()}
	gen := state.Genesis{Kind: "swarm.genesis", Name: "late", Goal: "Take a late turn", Join: state.Join{Mode: "open"},
		HostKey: proto.DIDKey(g.host.key.Public().(ed25519.PublicKey)), Rules: 5,
		Policy: state.Policy{Voting: "all", Standbys: sbs, Committee: &state.Committee{EpochRounds: 80, HandoffRounds: 40},
			Beacon: &state.Beacon{ChainHash: strings.Repeat("0b", 32), PublicKey: g.chain.PublicKeyHex(), Period: 3,
				Scheme: beacon.Scheme}}}
	if !g.send(founder, gen, "", nil) {
		t.Fatal("genesis refused")
	}
	worker := &loadActor{id: "load-0", key: g.key()}
	g.byID[worker.id] = worker
	if !g.send(worker, map[string]any{"oas": "member.join", "harness": "scripted"}, "", nil) {
		t.Fatal("join refused")
	}
	g.tickAt(100)
	end, _ := g.st.TermEnd()
	if !g.send(g.host, map[string]any{"oas": "epoch.end", "round": end,
		"signature": hex.EncodeToString(g.chain.Sign(end))}, "", nil) {
		t.Fatal("epoch.end refused")
	}
	in := *g.st.Moving
	base := g.n
	incoming := &loadActor{id: "host", key: keys[in.Name]}
	if !g.send(incoming, map[string]any{"oas": "host.exit", "swarm": g.st.SwarmID, "tenure": g.st.Tenure + 1,
		"base_size": base, "base_root": "unchecked", "target": in, "signatures": []any{}}, "", nil) {
		t.Fatal("the incoming member's host.exit refused")
	}
	termEnd, _ := g.st.TermEnd()
	owed := end + 5
	if !g.send(incoming, map[string]any{"oas": "clock.tick", "round": owed,
		"signature": hex.EncodeToString(g.chain.Sign(owed)), "root": g.st.Root()}, "", nil) {
		t.Fatal("the owed tick refused")
	}
	if err := g.w.Flush(); err != nil {
		t.Fatal(err)
	}
	var taken []host.Entry
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for i := int64(0); sc.Scan(); i++ {
		var e host.Entry
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			t.Fatal(err)
		}
		if i >= base {
			taken = append(taken, e)
		}
	}
	f.Close()
	dir := loadMembership(t, path, g, base)
	b, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	late := termEnd + 300 // drand when the incoming member took over, its whole term and handoff_rounds since
	b.mu.Lock()
	b.tenureUnread, b.tenureFrom, b.drandRound = false, end, late // read during the handoff, before the takeover
	b.mu.Unlock()
	for _, e := range taken {
		if err := b.applyEntry(e, 0); err != nil {
			t.Fatal(err)
		}
	}
	finding := func(round uint64, read bool) string {
		b.mu.Lock()
		defer b.mu.Unlock()
		if read && b.tenureUnread {
			b.tenureUnread, b.tenureFrom = false, round // as pollDrand records its first read in the tenure
		}
		b.drandRound = round
		return b.committeeFailureLocked()
	}
	if st := b.State(); st.HostKey != in.Key || st.Round != owed || st.Moving != nil {
		t.Fatalf("the replica's host %s at round %d (moving %v), want %s at the owed tick's %d", st.HostKey, st.Round,
			st.Moving, in.Key, owed)
	}
	if got := finding(late, false); got != "" {
		t.Fatalf("its host.exit and owed tick applied, drand as read before the takeover: finding %q", got)
	}
	if got := finding(late, true); got != "" {
		t.Fatalf("this bridge's first read in the tenure: finding %q", got)
	}
	if got := finding(late+40, false); got != "" {
		t.Fatalf("handoff_rounds after this bridge's first read in the tenure: finding %q", got)
	}
	if got := finding(late+41, false); got != "handoff" {
		t.Fatalf("past handoff_rounds after this bridge's first read, the term long over: finding %q", got)
	}
}

// TestAnExitNoticeKeepsAStalledHandoffFound checks that a bridge that finds a committee's handoff stalled still finds it
// once the relay's first notice of the next tenure is the members' exit: it signs only on its own finding, so a bridge
// whose first try to sign failed (its replica short of the base, the relay unreachable) would never sign again, and
// with every voter needed the exit would never complete, as trace validation of the committee model found. A host.move
// first decides the handoff.
func TestAnExitNoticeKeepsAStalledHandoffFound(t *testing.T) {
	a := state.Standby{Name: "member-a", Key: "did:key:a"}
	c := state.Standby{Name: "member-b", Key: "did:key:b"}
	st := state.New()
	st.Rules, st.HostKey, st.Round, st.TermRound = 5, a.Key, 330, 320
	st.Policy = state.Policy{Voting: "all", Standbys: []state.Standby{a, c},
		Committee: &state.Committee{EpochRounds: 80, HandoffRounds: 40}}
	st.Moving, st.Handoff = &c, &state.Handoff{Round: 400, From: a.Key}
	b := &Bridge{st: st, frozenAt: 400, handoffDrand: 400, drandRound: 441}
	for _, n := range []struct {
		first *exitNotice
		want  string
	}{{nil, "handoff"}, {&exitNotice{Kind: "handoff"}, "handoff"}, {&exitNotice{Move: true}, ""}} {
		b.firstNotice = n.first
		if got := b.committeeFailureLocked(); got != n.want {
			t.Fatalf("first notice %+v: finding %q, want %q", n.first, got, n.want)
		}
	}
}

// TestAHostMoveCountsInThePassThatFirstSeesIt checks that a pass of progressExit checks a stalled handoff against the
// relay's notices as that pass read them: in the pass that first sees the incoming member's host.move, a bridge that
// finds the handoff past handoff_rounds names no one, since the member did its part, and holds the move as the first
// notice. Checked before the pass read the notices, the move counted only from the next pass, and the STANDBY alarm the
// first one raised against the member stayed open for the rest of the tenure.
func TestAHostMoveCountsInThePassThatFirstSeesIt(t *testing.T) {
	serves := httptest.NewServer(http.NotFoundHandler()) // the committee's hosts and the relay, serving nothing yet
	defer serves.Close()
	path := filepath.Join(t.TempDir(), "log.jsonl")
	g := newLoadLog(t, path, 13)
	var sbs []state.Standby
	var keys []ed25519.PrivateKey
	for _, name := range []string{"member-a", "member-b"} {
		k := g.key()
		vkey, err := sumdbnote.NewEd25519VerifierKey(name, k.Public().(ed25519.PublicKey))
		if err != nil {
			t.Fatal(err)
		}
		sbs = append(sbs, state.Standby{Name: name, URL: serves.URL, Key: proto.DIDKey(k.Public().(ed25519.PublicKey)),
			VKey: vkey})
		keys = append(keys, k)
	}
	relayNotes, err := tlog.NewSigner("relay.example", g.key())
	if err != nil {
		t.Fatal(err)
	}
	founder := &loadActor{id: "founder", key: g.key()}
	gen := state.Genesis{Kind: "swarm.genesis", Name: "handoff", Goal: "Hand the log on", Join: state.Join{Mode: "open"},
		HostKey: proto.DIDKey(g.host.key.Public().(ed25519.PublicKey)), Rules: 5,
		Policy: state.Policy{Voting: "all", Standbys: sbs, Committee: &state.Committee{EpochRounds: 80, HandoffRounds: 40},
			Relay: &state.Relay{Name: "relay.example", URL: serves.URL, VKey: relayNotes.VKey},
			Beacon: &state.Beacon{ChainHash: strings.Repeat("0b", 32), PublicKey: g.chain.PublicKeyHex(), Period: 3,
				Scheme: beacon.Scheme}}}
	if !g.send(founder, gen, "", nil) {
		t.Fatal("genesis refused")
	}
	g.byID["load-0"] = &loadActor{id: "load-0", key: g.key()}
	if !g.send(g.byID["load-0"], map[string]any{"oas": "member.join", "harness": "scripted"}, "", nil) {
		t.Fatal("join refused")
	}
	g.tickAt(100) // the term runs to round 160, which member-a's epoch starts
	if !g.send(g.host, map[string]any{"oas": "epoch.end", "round": 160,
		"signature": hex.EncodeToString(g.chain.Sign(160))}, "", nil) || g.st.Moving == nil ||
		g.st.Moving.Name != "member-a" {
		t.Fatal("the log isn't frozen for member-a")
	}
	if err := g.w.Flush(); err != nil {
		t.Fatal(err)
	}
	hostNotes, err := tlog.NewSigner("host.example", g.host.key)
	if err != nil {
		t.Fatal(err)
	}
	dir := loadMembership(t, path, g, g.n)
	cfg, _ := ReadConfig(dir)
	cfg.SwarmURL, cfg.HostVKey = serves.URL+"/s/handoff", hostNotes.VKey
	if err := WriteConfig(dir, cfg); err != nil {
		t.Fatal(err)
	}
	b, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	// member-a's host.move, of the whole frozen log under the host's final checkpoint, as the relay holds it.
	b.mu.Lock()
	size := b.tree.Size()
	root, err := b.tree.Root(size)
	if err != nil {
		t.Fatal(err)
	}
	x := state.ExitStatement{Swarm: b.cfg.SwarmID, Tenure: b.st.Tenure + 1, BaseSize: size,
		BaseRoot: base64.StdEncoding.EncodeToString(root[:]), Target: sbs[0]}
	note, err := hostNotes.CheckpointWith("host.example/s/handoff", size, root, []string{tlog.StateLine(b.st.Root())})
	b.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	m, err := proto.NewMessage(x.Swarm, map[string]any{"oas": "host.move", "statement": x, "base_note": string(note)},
		"")
	if err != nil {
		t.Fatal(err)
	}
	if err := proto.Sign(&m, proto.Meta{Swarm: x.Swarm, Author: "member-a"}, keys[0]); err != nil {
		t.Fatal(err)
	}

	// The handoff stalled: drand is past handoff_rounds since this bridge first read it after the freeze, the frozen log
	// final from then; the relay's first notice of the next tenure is member-a's move, received at round 190.
	b.mu.Lock()
	b.drandRound, b.handoffDrand, b.finalDrand = 202, 161, 161
	b.exitMsgs = []*RelayedEntry{{Author: "member-a", Kind: "host.move", Round: 190, m: m, key: sbs[0].Key}}
	b.mu.Unlock()
	b.progressExit(context.Background())
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.firstNotice == nil || !b.firstNotice.Move || b.firstNotice.Statement != x {
		t.Fatalf("the pass holds %+v as the first notice, not member-a's move", b.firstNotice)
	}
	if open := b.openAlarmsLocked(); len(open) != 0 {
		t.Fatalf("the pass that first saw member-a's move raised %q", open)
	}
	// Checked with the notices as they stood before the pass read them, the alarm names the member that moved.
	b.firstNotice, b.winnerRound = nil, 0
	b.handoffAlarmLocked()
	if open := b.openAlarmsLocked(); len(open) != 1 || !strings.Contains(open[0], "STANDBY member-a hasn't taken") {
		t.Fatalf("before the pass read the notices: %q", open)
	}
}

// TestATenureTakenOverEndsItsExit checks that a bridge drops the exit it worked on (the notice it posted, its host.move,
// the certificate) once its replica has taken the next tenure over, even when it caught up with that tenure on its own
// rather than moving to a new host (tryRepoint): a committee's hand-back serves the next tenure at the address the
// membership follows, and a kept certificate held every later exit up, as trace validation of the committee model
// found when a two-member committee's down member had its turn twice.
func TestATenureTakenOverEndsItsExit(t *testing.T) {
	st := state.New()
	st.Tenure = 1
	b := &Bridge{st: st}
	b.exitForTenureLocked()
	b.noticePosted, b.moveClaimed = true, true
	b.exitCert = &ExitCert{Statement: state.ExitStatement{Tenure: 2}}
	b.exitForTenureLocked()
	if !b.noticePosted || !b.moveClaimed || b.exitCert == nil {
		t.Fatal("the exit for the next tenure was dropped before the replica took it over")
	}
	st.Tenure = 2 // the replica applied the hand-back's host.exit, caught up from the host it follows
	b.exitForTenureLocked()
	if b.noticePosted || b.moveClaimed || b.exitCert != nil {
		t.Fatalf("tenure 2 holds tenure 2's exit: notice posted %v, move claimed %v, certificate %v", b.noticePosted,
			b.moveClaimed, b.exitCert)
	}
}

// TestAStallCountsFromTheWait checks that a bridge counts the host stalled only once a message has waited stall_after
// with no new final checkpoint, not as soon as one waits in a swarm whose checkpoint is older than that: a quiet swarm's
// host that a member couldn't reach for a moment would otherwise be exited before its next relay read, as a probe of
// the committee model's mapping found (the model gives the host until the next epoch).
func TestAStallCountsFromTheWait(t *testing.T) {
	b := &Bridge{st: state.New(), cfg: Config{Agent: "alice", StallAfter: "300ms"}}
	b.lastAdvance = time.Now().Add(-time.Minute)
	if f := b.failureLocked(); f != "" {
		t.Fatalf("nothing waits: finding %q", f)
	}
	b.relayed = []*RelayedEntry{{Status: "waiting"}}
	if f := b.failureLocked(); f != "" {
		t.Fatalf("a message that just began to wait, the last checkpoint a minute old: finding %q", f)
	}
	time.Sleep(400 * time.Millisecond)
	if f := b.failureLocked(); f != "stall" {
		t.Fatalf("a message that waited past stall_after: finding %q", f)
	}
	b.relayed[0].Status = "logged"
	if f := b.failureLocked(); f != "" || !b.waitingSince.IsZero() {
		t.Fatalf("the message logged: finding %q, waiting since %v", f, b.waitingSince)
	}
}
