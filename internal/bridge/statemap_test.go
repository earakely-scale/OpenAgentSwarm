package bridge

import (
	"context"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/beacon"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestPollDrandVerifiesUnderRules4 checks that a rules-4 bridge takes drand's round for its frozen-clock check only
// from a beacon that verifies under the key the swarm pins, so whoever answers for drand can't make an honest host
// look stalled.
func TestPollDrandVerifiesUnderRules4(t *testing.T) {
	chain := beacon.NewSigner([]byte("bridge tests"))
	sig := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"round":1300,"randomness":"00","signature":"%s"}`, sig)
	}))
	defer srv.Close()
	st := state.New()
	st.Rules, st.Round = 4, 1000
	st.Policy.Beacon = &state.Beacon{ChainHash: strings.Repeat("ab", 32), PublicKey: chain.PublicKeyHex(), Period: 3,
		Scheme: beacon.Scheme}
	st.Proposals["p-1"] = &state.Proposal{ID: "p-1", Status: "open"}
	b := &Bridge{st: st, cfg: Config{Agent: "alice", DrandURL: srv.URL}}
	for _, s := range []string{"00", hex.EncodeToString(beacon.NewSigner([]byte("another chain")).Sign(1300)),
		hex.EncodeToString(chain.Sign(1299))} {
		sig = s
		b.drandAt, b.drand = b.drandAt.AddDate(-1, 0, 0), nil // a new client: drand's caches its answer for a second
		b.pollDrand(context.Background())
		if b.drandRound != 0 || len(b.alarms) != 0 {
			t.Fatalf("a beacon that isn't the chain's moved drand to %d: %v", b.drandRound, b.alarms)
		}
	}
	sig = hex.EncodeToString(chain.Sign(1300))
	b.drandAt, b.drand = b.drandAt.AddDate(-1, 0, 0), nil
	b.pollDrand(context.Background())
	if b.drandRound != 1300 || b.failureLocked() != "stall" {
		t.Fatalf("the chain's beacon: drand round %d, finding %q", b.drandRound, b.failureLocked())
	}
}

// TestPrefetchedTicksReplayTheSame opens a bridge on a rules-4 log of mostly ticks with the prefetch of their
// signatures and without it, with no signature verified beforehand, and requires the same replica from both. It logs
// how long each took.
func TestPrefetchedTicksReplayTheSame(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("signs and verifies a thousand ticks twice")
	}
	n := int64(envInt("OAS_PREFETCH_TICKS", 1000))
	open := func(name string, on bool) (string, time.Duration) {
		path := filepath.Join(t.TempDir(), "log.jsonl")
		g := newLoadLog(t, path, 1)
		g.chain = beacon.NewSigner([]byte(name))
		g.genesis(2)
		for g.n < n {
			g.tick()
		}
		if err := g.w.Flush(); err != nil {
			t.Fatal(err)
		}
		dir := loadMembership(t, path, g, n)
		beacon.Forget() // the log's own replica verified every tick
		prefetchTicksOn = on
		defer func() { prefetchTicksOn = true }()
		start := time.Now()
		b, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		took := time.Since(start)
		root, entries := b.Root()
		b.Close()
		if int64(entries) != n || root != g.st.Root() {
			t.Fatalf("%s: the replica holds %d entries with root %s, the log %d with %s", name, entries, root, n,
				g.st.Root())
		}
		return root, took
	}
	_, plain := open("without", false)
	_, fetched := open("with", true)
	t.Logf("%d ticks replayed in %s, %s with the prefetch on %d cores", n, plain.Round(time.Millisecond),
		fetched.Round(time.Millisecond), runtime.GOMAXPROCS(0))
}

// TestLagChecksNeedTheChainsBeacon checks that ticks waiting to be measured against drand don't pile up when the drand
// this bridge reads isn't the swarm's beacon (after a beacon.switch, say): no reading could ever measure them, and
// each would keep the bridge asking drand every pass of its relay loop.
func TestLagChecksNeedTheChainsBeacon(t *testing.T) {
	other := beacon.NewSigner([]byte("another chain"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"round":1300,"randomness":"00","signature":"%s"}`, hex.EncodeToString(other.Sign(1300)))
	}))
	defer srv.Close()
	st := state.New()
	st.Rules, st.Round = 4, 1000
	st.Policy.Beacon = &state.Beacon{ChainHash: strings.Repeat("ab", 32),
		PublicKey: beacon.NewSigner([]byte("bridge tests")).PublicKeyHex(), Period: 3, Scheme: beacon.Scheme}
	b := &Bridge{st: st, cfg: Config{Agent: "alice", DrandURL: srv.URL}}
	for i := int64(0); i < 3; i++ {
		b.lagChecks = append(b.lagChecks, lagCheck{index: i, round: 1000, at: time.Now(), tasks: []string{"t-1"},
			first: []uint64{1020}})
		b.drand = nil
		b.pollDrand(context.Background())
	}
	if len(b.lagChecks) != 0 || len(b.alarms) != 0 {
		t.Fatalf("%d checks still wait, alarms %v", len(b.lagChecks), b.alarms)
	}
}
