package bridge

import (
	"bufio"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/beacon"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
	sumtlog "golang.org/x/mod/sumdb/tlog"
)

func (g *loadLog) tickAt(round uint64) {
	if !g.send(g.host, map[string]any{"oas": "clock.tick", "round": round,
		"signature": hex.EncodeToString(g.chain.Sign(round)), "root": g.st.Root()}, "", nil) {
		g.tb.Fatalf("tick at %d refused", round)
	}
}

// lagAfterSubmit writes a rules-4 log in which load-1 submits a task, naming seen_round base+seen (none for 0), and
// the host then logs a tick at base+tick that fixes its draws; a bridge following the host receives that tick as the
// host's newest entry with drand at base+latest. It returns the bridge's TICKS LAG alarms and the submission's first
// draw round, less base.
func lagAfterSubmit(t *testing.T, seen, tick, latest uint64) ([]string, uint64) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "log.jsonl")
	g := newLoadLog(t, path, 11)
	g.rules = 4
	g.genesis(4)
	g.tickAt(1000)
	g.tickAt(1000 + state.DefaultTenure + 1)
	base := g.st.Round
	founder, worker := g.byID["founder"], g.byID["load-1"]
	if !g.send(founder, map[string]any{"oas": "task.create", "title": "Drawn"}, "", nil) {
		t.Fatal("task.create refused")
	}
	tid := state.ShortID("t-", founder.last)
	if !g.send(worker, map[string]any{"oas": "task.claim", "task": tid}, "", nil) {
		t.Fatal("task.claim refused")
	}
	sub := map[string]any{"oas": "task.submit", "task": tid, "claim": g.st.Tasks[tid].Claim, "summary": "done"}
	if seen > 0 {
		sub["seen_round"], sub["seen_signature"] = base+seen, hex.EncodeToString(g.chain.Sign(base+seen))
	}
	if !g.send(worker, sub, "", nil) {
		t.Fatal("task.submit refused")
	}
	if d := g.st.Tasks[tid].Draw; d == nil || len(d.Candidates) == 0 {
		t.Fatalf("the submission has no one to draw: %+v", d)
	}
	g.tickAt(base + tick)
	d := g.st.Tasks[tid].Draw
	if d.Unscheduled() {
		t.Fatal("the tick didn't fix the draw's rounds")
	}
	if err := g.w.Flush(); err != nil {
		t.Fatal(err)
	}
	var entries []host.Entry
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		var e host.Entry
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			t.Fatal("a generated entry doesn't decode")
		}
		entries = append(entries, e)
	}
	at := int64(len(entries)) - 1 // the tick, the host's newest entry
	drandSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"round":%d,"randomness":"00","signature":"%s"}`, base+latest,
			hex.EncodeToString(g.chain.Sign(base+latest)))
	}))
	defer drandSrv.Close()
	signer, err := tlog.NewSigner("seen.example", g.host.key)
	if err != nil {
		t.Fatal(err)
	}
	hostSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/checkpoint"):
			cp, err := signer.Checkpoint("seen.example/s/"+g.st.SwarmID+"/0", at+1, sumtlog.Hash{})
			if err != nil {
				t.Error(err)
			}
			w.Write(cp)
		case strings.HasSuffix(r.URL.Path, "/entries"):
			from, _ := strconv.ParseInt(r.URL.Query().Get("from"), 10, 64)
			json.NewEncoder(w).Encode(entries[min(from, at+1):])
		default:
			http.NotFound(w, r)
		}
	}))
	defer hostSrv.Close()
	dir := loadMembership(t, path, g, at)
	cfg, err := ReadConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg.DrandURL, cfg.SwarmURL, cfg.HostVKey = drandSrv.URL, hostSrv.URL, signer.VKey
	if err := WriteConfig(dir, cfg); err != nil {
		t.Fatal(err)
	}
	b, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	ctx := context.Background()
	b.mu.Lock()
	b.hostSize = at // its last check of the host's checkpoint found it holding the whole log
	b.mu.Unlock()
	if err := b.CheckCheckpoint(ctx); err != nil {
		t.Fatal(err)
	}
	if err := b.catchUp(ctx); err != nil {
		t.Fatal(err)
	}
	b.pollDrand(ctx)
	var lag []string
	for _, a := range b.alarms {
		if strings.Contains(a, "TICKS LAG") {
			lag = append(lag, a)
		}
	}
	return lag, d.Rounds[0] - base
}

// TestTicksLagFromTheSubmissionsFirstDraw checks the TICKS LAG measure under rules 4's seen_round: a bridge raises it
// for a tick that fixed a submission's first draw round once drand had reached it, as a host does that holds a
// submission until drand reaches its first draw and then ticks short of it, and not for an honest host, nor for a
// tick that lags drand while the author's seen_round keeps the draw ahead of it.
func TestTicksLagFromTheSubmissionsFirstDraw(t *testing.T) {
	delay := uint64(state.DefaultReviewDelay)
	for _, c := range []struct {
		name               string
		seen, tick, latest uint64
		first              uint64
		lag                bool
	}{
		{"the host held the submission until drand reached its first draw", 100, 0, 100 + delay, 100 + delay, true},
		{"the host held it one round less", 100, 0, 100 + delay - 1, 100 + delay, false},
		{"an honest host ticks at drand's latest as it logs the submission", 100, 100, 101, 100 + delay, false},
		{"a lagging tick gains nothing against a fresh seen_round", 100, 1, 100 + 1, 100 + delay, false},
		{"without a seen_round a lagging tick is measured from its round", 0, 1, 1 + delay, 1 + delay, true},
		{"without a seen_round an honest host raises nothing", 0, 100, 101, 100 + delay, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			lag, first := lagAfterSubmit(t, c.seen, c.tick, c.latest)
			if first != c.first {
				t.Fatalf("the first draw is %d rounds on, want %d", first, c.first)
			}
			if (len(lag) > 0) != c.lag {
				t.Fatalf("seen %d, tick %d, drand %d at receipt, first draw %d: TICKS LAG %v, want %v", c.seen,
					c.tick, c.latest, first, lag, c.lag)
			}
		})
	}
}

// TestSubmitNamesTheRoundItsBridgeRead checks that a rules-4 bridge's own task.submit names drand's latest round as it
// reads and verifies it, with that round's signature, and that the host's rules take it.
func TestSubmitNamesTheRoundItsBridgeRead(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	r := newRotateRig(t, false)
	cfg, err := ReadConfig(r.dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg.DrandURL = r.drandURL
	if err := WriteConfig(r.dir, cfg); err != nil {
		t.Fatal(err)
	}
	b := r.open()
	defer b.Close()
	if _, err := b.Send(ctx, map[string]any{"oas": "task.create", "title": "Seen"}, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	tid := ""
	for id := range b.State().Tasks {
		tid = id
	}
	if _, err := b.Send(ctx, map[string]any{"oas": "task.claim", "task": tid}, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	action := map[string]any{"oas": "task.submit", "task": tid, "claim": b.State().Tasks[tid].Claim, "summary": "s"}
	res, err := b.Send(ctx, action, "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, named := action["seen_round"]; named {
		t.Fatal("Send changed its caller's action")
	}
	resp, err := http.Get(fmt.Sprintf("%s/entries?from=%d", r.url, res.Index))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var entries []host.Entry
	if err := json.NewDecoder(resp.Body).Decode(&entries); err != nil || len(entries) == 0 {
		t.Fatalf("entries: %v", err)
	}
	var m proto.Message
	var sub struct {
		Round uint64 `json:"seen_round"`
		Sig   string `json:"seen_signature"`
	}
	if json.Unmarshal(entries[0].Message, &m) != nil {
		t.Fatal("the submission doesn't decode")
	}
	if a, ok := m.Action(); !ok || a.Kind != "task.submit" || a.Decode(&sub) != nil {
		t.Fatalf("entry %d isn't the submission", res.Index)
	}
	if sub.Round < 1000 || beacon.VerifyHex(loadBeacon.PublicKeyHex(), sub.Round, sub.Sig) != nil {
		t.Fatalf("the submission names round %d with signature %q", sub.Round, sub.Sig)
	}
	if got := b.State().Tasks[tid]; got.Status != "submitted" {
		t.Fatalf("the task is %s", got.Status)
	}
}

// TestSeenRoundNeedsTheSwarmsBeacon checks that a bridge names no seen_round from a drand reading that doesn't verify
// under the swarm's beacon, nor under rules before 4, and that a reading it verified earlier serves when drand can't
// be read now.
func TestSeenRoundNeedsTheSwarmsBeacon(t *testing.T) {
	ctx := context.Background()
	signer := beacon.NewSigner([]byte("seen tests"))
	other := beacon.NewSigner([]byte("another chain"))
	var sign atomic.Pointer[beacon.Signer]
	var down atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down.Load() {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		fmt.Fprintf(w, `{"round":1300,"randomness":"00","signature":"%s"}`,
			hex.EncodeToString(sign.Load().Sign(1300)))
	}))
	defer srv.Close()
	st := state.New()
	st.Rules, st.Round = 4, 1000
	st.Policy.Beacon = &state.Beacon{ChainHash: strings.Repeat("ab", 32), PublicKey: signer.PublicKeyHex(), Period: 3,
		Scheme: beacon.Scheme}
	submit := map[string]any{"oas": "task.submit", "task": "t-1"}
	b := &Bridge{st: st, cfg: Config{Agent: "alice", DrandURL: srv.URL}}
	sign.Store(other)
	if out := b.seenRound(ctx, "task.submit", submit); out["seen_round"] != nil {
		t.Fatalf("named a round another chain signed: %v", out)
	}
	sign.Store(signer)
	b.drand = nil
	out := b.seenRound(ctx, "task.submit", submit)
	if out["seen_round"] != uint64(1300) || out["seen_signature"] != hex.EncodeToString(signer.Sign(1300)) {
		t.Fatalf("a verified reading: %v", out)
	}
	down.Store(true)
	b.drand = nil
	if out := b.seenRound(ctx, "task.submit", submit); out["seen_round"] != uint64(1300) {
		t.Fatalf("with drand down the last verified reading serves: %v", out)
	}
	st.Rules = 3
	if out := b.seenRound(ctx, "task.submit", submit); out["seen_round"] != nil {
		t.Fatalf("rules 3 named a round: %v", out)
	}
}
