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
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
	sumtlog "golang.org/x/mod/sumdb/tlog"
)

// drawTickLog writes a generated rules-4 log and returns it, its entries, the first tick in it that fixed review
// draws with an entry after it, and that tick's round.
func drawTickLog(t *testing.T) (string, *loadLog, []host.Entry, int64, uint64) {
	path := filepath.Join(t.TempDir(), "log.jsonl")
	g := newLoadLog(t, path, 5)
	g.rules = 4 // rules 5 holds a submission until its claim window closes
	g.genesis(4)
	g.grow(600, 0.2)
	var entries []host.Entry
	at, check := int64(-1), state.New()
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
		if eff, err := check.ApplyTx(e.Index, e.ID, m); err == nil && len(eff.Scheduled) > 0 && at < 0 {
			at = e.Index
		}
		entries = append(entries, e)
	}
	if at < 0 || at+2 > int64(len(entries)) {
		t.Fatal("no tick in the log fixed review draws with an entry after it")
	}
	var m proto.Message
	var tick struct {
		Round uint64 `json:"round"`
	}
	if json.Unmarshal(entries[at].Message, &m) != nil {
		t.Fatal("the tick doesn't decode")
	}
	if a, ok := m.Action(); !ok || a.Decode(&tick) != nil {
		t.Fatal("the tick's action doesn't decode")
	}
	return path, g, entries, at, tick.Round
}

// TestTicksLagSeesATickTheHostFollowedAtOnce checks that a bridge following its host measures every tick that fixed
// review draws logged since it last held the host's whole log, not only the host's newest entry: a host that logs a
// lagging tick, sends no event and logs one more entry before the bridge's next checkpoint check would otherwise hide
// the tick behind that entry.
func TestTicksLagSeesATickTheHostFollowedAtOnce(t *testing.T) {
	path, g, entries, at, round := drawTickLog(t)
	latest := round + 1000
	drandSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"round":%d,"randomness":"00","signature":"%s"}`, latest,
			hex.EncodeToString(g.chain.Sign(latest)))
	}))
	defer drandSrv.Close()
	signer, err := tlog.NewSigner("lag.example", g.host.key)
	if err != nil {
		t.Fatal(err)
	}
	size := at + 2 // the lagging tick and one entry after it, with no event for either
	hostSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/checkpoint"):
			cp, err := signer.Checkpoint("lag.example/s/"+g.st.SwarmID+"/0", size, sumtlog.Hash{})
			if err != nil {
				t.Error(err)
			}
			w.Write(cp)
		case strings.HasSuffix(r.URL.Path, "/entries"):
			from, _ := strconv.ParseInt(r.URL.Query().Get("from"), 10, 64)
			out := []host.Entry{}
			for i := from; i < size; i++ {
				out = append(out, entries[i])
			}
			json.NewEncoder(w).Encode(out)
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
	b.mu.Lock()
	b.hostSize = at // its last check of the host's checkpoint found it holding the whole log
	b.mu.Unlock()
	ctx := context.Background()
	if err := b.CheckCheckpoint(ctx); err != nil {
		t.Fatal(err)
	}
	if err := b.catchUp(ctx); err != nil {
		t.Fatal(err)
	}
	b.pollDrand(ctx)
	lag := false
	for _, a := range b.alarms {
		lag = lag || strings.Contains(a, fmt.Sprintf("TICKS LAG: the tick at entry %d", at))
	}
	if !lag {
		t.Fatalf("the tick at entry %d fixed draws from round %d with drand at %d, and the host logged entry %d "+
			"after it before the bridge looked: alarms %v", at, round, latest, at+1, b.alarms)
	}
}

// TestTicksLagFromTheDelay checks that a tick which fixed review draws while drand was already at its first draw
// round raises TICKS LAG, however little past the delay drand was: the host could see that round's randomness when it
// fixed the round. One within the delay doesn't.
func TestTicksLagFromTheDelay(t *testing.T) {
	st := state.New()
	st.Rules = 4
	delay, _, _ := st.ReviewPolicy()
	now := time.Now()
	for lag := delay - 1; lag <= delay+10; lag++ {
		b := &Bridge{st: st, cfg: Config{Agent: "alice"}}
		b.lagChecks = []lagCheck{{index: 7, round: 1000, at: now, tasks: []string{"t-1"},
			first: []uint64{1000 + delay}}}
		b.checkLagLocked(1000+lag, now)
		raised := len(b.alarms) == 1 && strings.Contains(b.alarms[0], "TICKS LAG")
		if raised != (lag >= delay) {
			t.Fatalf("drand %d rounds past a tick whose first draw is %d rounds after it: alarms %v", lag, delay,
				b.alarms)
		}
	}
}

// TestTicksLagNotForATickAnExitCarried checks that a bridge doesn't measure a tick it gets from another host than the
// one that logged it: the host logged it and a checkpoint covering it, then stopped answering before the bridge
// fetched it, and the bridge received it only from the standby an exit moves to, from its copy as the exit is
// signed or from the swarm it serves once the bridge follows it, long after the host could have logged it on time.
func TestTicksLagNotForATickAnExitCarried(t *testing.T) {
	path, g, entries, at, round := drawTickLog(t)
	latest := round + 1000
	drandSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"round":%d,"randomness":"00","signature":"%s"}`, latest,
			hex.EncodeToString(g.chain.Sign(latest)))
	}))
	defer drandSrv.Close()
	signer, err := tlog.NewSigner("standby.example", g.host.key)
	if err != nil {
		t.Fatal(err)
	}
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/checkpoint"):
			cp, err := signer.Checkpoint("standby.example/s/"+g.st.SwarmID+"/1", at+1, sumtlog.Hash{})
			if err != nil {
				t.Error(err)
			}
			w.Write(cp)
		case strings.HasSuffix(r.URL.Path, "/entries"):
			from, _ := strconv.ParseInt(r.URL.Query().Get("from"), 10, 64)
			out := []host.Entry{}
			for i := from; i <= at; i++ {
				out = append(out, entries[i])
			}
			json.NewEncoder(w).Encode(out)
		default:
			http.NotFound(w, r)
		}
	}))
	defer target.Close()
	for _, via := range []string{"the target's copy", "the swarm the target serves"} {
		dir := loadMembership(t, path, g, at)
		cfg, err := ReadConfig(dir)
		if err != nil {
			t.Fatal(err)
		}
		cfg.DrandURL, cfg.SwarmURL = drandSrv.URL, "http://stopped.example/s/lag"
		if err := WriteConfig(dir, cfg); err != nil {
			t.Fatal(err)
		}
		b, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		b.mu.Lock()
		b.hostSize, b.followFrom = at+1, at // the host's last checkpoint covered the tick, its newest entry
		b.mu.Unlock()
		ctx := context.Background()
		if via == "the target's copy" {
			b.fetchCarried(ctx, state.ExitStatement{BaseSize: at + 1, Target: state.Standby{Name: "standby",
				URL: target.URL}})
		} else {
			b.mu.Lock() // following the exit, as tryRepoint does
			b.cfg.SwarmURL, b.cfg.HostVKey = target.URL+"/s/lag", signer.VKey
			b.cp, b.cpRaw, b.hostSize, b.followFrom, b.tenureBase = nil, "", 0, 0, at+1
			b.mu.Unlock()
			if err := b.CheckCheckpoint(ctx); err != nil {
				t.Fatal(err)
			}
			if err := b.catchUp(ctx); err != nil {
				t.Fatal(err)
			}
		}
		if n := b.EntryCount(); n != at+1 {
			t.Fatalf("%s: the replica holds %d entries after the carried tick, want %d", via, n, at+1)
		}
		b.pollDrand(ctx)
		for _, a := range b.alarms {
			if strings.Contains(a, "TICKS LAG") {
				t.Fatalf("a tick from %s: %s", via, a)
			}
		}
		b.Close()
	}
}

// TestTicksLagNotForATickAnotherHostLogged checks that a bridge doesn't measure a tick that the host it follows serves
// but another host logged. A member stranded on a host that left the swarm keeps following it; when the swarm comes
// back to that host turns later, the host serves the tenures in between at once, all logged after the replica last
// held its whole log, and their ticks read as long late against drand then. A tick the host itself logged is still
// measured.
func TestTicksLagNotForATickAnotherHostLogged(t *testing.T) {
	path, g, entries, at, round := drawTickLog(t)
	latest := round + 1000
	drandSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"round":%d,"randomness":"00","signature":"%s"}`, latest,
			hex.EncodeToString(g.chain.Sign(latest)))
	}))
	defer drandSrv.Close()
	full, err := Open(loadMembership(t, path, g, at+2))
	if err != nil {
		t.Fatal(err)
	}
	root, err := full.tree.Root(at + 2)
	full.Close()
	if err != nil {
		t.Fatal(err)
	}
	signer, err := tlog.NewSigner("back.example", g.host.key)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/checkpoint"):
			cp, err := signer.Checkpoint("back.example/s/"+g.st.SwarmID+"/0", at+2, root)
			if err != nil {
				t.Error(err)
			}
			w.Write(cp)
		case strings.HasSuffix(r.URL.Path, "/entries"):
			from, _ := strconv.ParseInt(r.URL.Query().Get("from"), 10, 64)
			out := []host.Entry{}
			for i := from; i < at+2; i++ {
				out = append(out, entries[i])
			}
			json.NewEncoder(w).Encode(out)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	for _, c := range []struct {
		name    string
		hostKey func(logged string) string
		lag     bool
	}{
		{"the host that logged it", func(logged string) string { return logged }, true},
		{"a host that took the swarm over since", func(string) string { return "another host's key" }, false},
	} {
		dir := loadMembership(t, path, g, at)
		b, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		b.mu.Lock()
		b.cfg.DrandURL, b.cfg.SwarmURL, b.cfg.HostVKey = drandSrv.URL, srv.URL+"/s/lag", signer.VKey
		b.cfg.HostKey = c.hostKey(b.st.HostKey)
		b.hostSize, b.followFrom = at, at // the replica held the host's whole log, and the tick came after it
		b.mu.Unlock()
		ctx := context.Background()
		if err := b.CheckCheckpoint(ctx); err != nil {
			t.Fatal(err)
		}
		if err := b.catchUp(ctx); err != nil {
			t.Fatal(err)
		}
		if n := b.EntryCount(); n != at+2 {
			t.Fatalf("%s: the replica holds %d entries, want %d", c.name, n, at+2)
		}
		b.pollDrand(ctx)
		lag := false
		for _, a := range b.alarms {
			lag = lag || strings.Contains(a, "TICKS LAG")
		}
		if lag != c.lag {
			t.Fatalf("a tick from %s: TICKS LAG raised %v, want %v (alarms %v)", c.name, lag, c.lag, b.alarms)
		}
		b.Close()
	}
}
