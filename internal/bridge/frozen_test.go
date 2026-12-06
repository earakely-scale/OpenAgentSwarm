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

// TestANewHostIsntFrozenBeforeItsFirstTick checks that a host is measured for a frozen clock from its first tick, or
// from the round drand was at when this bridge first read it in the host's tenure: a swarm's first host before it
// ticks, and the standby an exit moved the swarm to, whose replica still has the old host's last round, would
// otherwise count as stalled at once. One that never ticks still does, a stall later.
func TestANewHostIsntFrozenBeforeItsFirstTick(t *testing.T) {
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
		Policy: state.Policy{Voting: "all", MinOpen: 1, MaxOpen: 20, Standbys: []state.Standby{sb},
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
	untilTick := g.n
	g.tick()
	g.tick()
	x := state.ExitStatement{Swarm: g.st.SwarmID, Tenure: 1, BaseSize: g.n, BaseRoot: "unchecked", Target: sb}
	var sigs []proto.Message
	for _, a := range []*loadActor{founder, worker} {
		sig, err := exitcert.Sign(x, a.id, a.key) // the form rules 5 counts
		if err != nil {
			t.Fatal(err)
		}
		sigs = append(sigs, sig)
	}
	if !g.send(&loadActor{id: "host", key: sbKey}, map[string]any{"oas": "host.exit", "swarm": x.Swarm,
		"tenure": x.Tenure, "base_size": x.BaseSize, "base_root": x.BaseRoot, "target": x.Target,
		"signatures": sigs}, "", nil) {
		t.Fatal("host.exit refused")
	}
	if err := g.w.Flush(); err != nil {
		t.Fatal(err)
	}
	var latest atomic.Uint64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := latest.Load()
		fmt.Fprintf(w, `{"round":%d,"randomness":"00","signature":"%s"}`, n, hex.EncodeToString(g.chain.Sign(n)))
	}))
	defer srv.Close()
	for _, c := range []struct {
		name string
		n    int64
	}{{"a swarm's first host", untilTick}, {"the standby an exit moved to", g.n}} {
		dir := loadMembership(t, path, g, c.n)
		cfg, _ := ReadConfig(dir)
		cfg.DrandURL, cfg.StallAfter = srv.URL, "1m" // 20 rounds
		WriteConfig(dir, cfg)
		b, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		if st := b.State(); int64(st.Entries) != c.n || !st.NeedsTick() {
			t.Fatalf("%s: the replica holds %d entries (needs a tick: %v)", c.name, st.Entries, st.NeedsTick())
		}
		b.drandRound = g.st.Round + 500 // read before the exit, while the old host stalled
		poll := func(round uint64) string {
			latest.Store(round)
			b.drandAt, b.drand = time.Time{}, nil
			b.pollDrand(context.Background())
			b.mu.Lock()
			defer b.mu.Unlock()
			return b.failureLocked()
		}
		if f := poll(g.st.Round + 1000); f != "" || len(b.alarms) != 0 {
			t.Errorf("%s, before its first tick: finding %q, alarms %v", c.name, f, b.alarms)
		} else if f := poll(g.st.Round + 1021); f != "stall" {
			t.Errorf("%s, a stall after this bridge first read drand with no tick: finding %q", c.name, f)
		}
		b.Close()
	}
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
	b.popPending(firstID)
	if got := b.pendingChainLocked(); len(got) != 1 || got[0].id != secondID {
		t.Fatalf("with the first logged, the bridge holds %d messages, want the second", len(got))
	}
}

// TestALateTakeoverIsNotFoundFailedBeforeADrandRead checks that a bridge that applied the host.exit of a tenure whose
// term was over before the takeover (a handoff a witness outage held up) doesn't find that host failed on drand's round
// as it read it before the takeover: the host logs its epoch.end at once, and a bridge that found it failed first
// posted an exit skipping a healthy tenure. It waits for its first read in the tenure, then gives the host
// handoff_rounds from it.
func TestALateTakeoverIsNotFoundFailedBeforeADrandRead(t *testing.T) {
	a := state.Standby{Name: "member-a", Key: "did:key:a"}
	c := state.Standby{Name: "member-b", Key: "did:key:b"}
	st := state.New()
	st.Rules, st.HostKey, st.Round, st.TermRound = 5, c.Key, 400, 320
	st.Tenure = 2
	st.Policy = state.Policy{Voting: "all", Standbys: []state.Standby{a, c},
		Committee: &state.Committee{EpochRounds: 80, HandoffRounds: 40}}
	b := &Bridge{st: st, drandRound: 600, untickedTenure: true}
	if got := b.committeeFailureLocked(); got != "" {
		t.Fatalf("no drand read in the tenure yet, its term long over: finding %q, want none", got)
	}
	b.tenureDrand = 600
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
