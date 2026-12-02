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

// TestTicksLagSeesATickTheHostFollowedAtOnce checks that a bridge following its host measures every tick that fixed
// review draws logged since it last held the host's whole log, not only the host's newest entry: a host that logs a
// lagging tick, sends no event and logs one more entry before the bridge's next checkpoint check would otherwise hide
// the tick behind that entry.
func TestTicksLagSeesATickTheHostFollowedAtOnce(t *testing.T) {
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
	latest := tick.Round + 1000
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
			"after it before the bridge looked: alarms %v", at, tick.Round, latest, at+1, b.alarms)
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
