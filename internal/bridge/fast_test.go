package bridge

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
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
	"github.com/earakely-scale/OpenAgentSwarm/internal/witness"
)

// fastRig is a real host serving a generated rules-4 swarm, with a real witness cosigning its checkpoints, behind a
// handler a test can wrap to change what the host serves.
type fastRig struct {
	t         *testing.T
	g         *loadLog
	url, wkey string // the swarm's URL, the witness's verifier key
	hostKey   string
	hostVKey  string
	wrap      func(w http.ResponseWriter, r *http.Request, next http.Handler)
}

// fastLogs keeps, for each length, the generated log and the host folder it fills, which every rig of that length
// without extra entries shares: it is the same log, and generating it is most of a fast test's time under -race.
var fastLogs = map[int64]*fastLog{}

type fastLog struct {
	g     *loadLog
	files map[string][]byte // the host folder's files, by path under it
}

func newFastRig(t *testing.T, n int64, extra func(g *loadLog)) *fastRig {
	t.Helper()
	dir := t.TempDir()
	var g *loadLog
	if l := fastLogs[n]; l != nil && extra == nil {
		g = l.g
		for name, b := range l.files {
			if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	} else {
		g = fillFastHost(t, dir, n, extra)
		if extra == nil {
			fastLogs[n] = &fastLog{g: g, files: readTree(t, dir)}
		}
	}
	return startFastRig(t, dir, g)
}

// readTree reads every file under dir, by its path under dir.
func readTree(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		files[rel] = b
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// fillFastHost generates a rules-4 log of n entries after the genesis, with extra's entries after them, and writes it
// into dir as a host's swarm "load".
func fillFastHost(t *testing.T, dir string, n int64, extra func(g *loadLog)) *loadLog {
	t.Helper()
	path := filepath.Join(t.TempDir(), "log.jsonl")
	g := newLoadLog(t, path, 7)
	g.genesis(20)
	g.grow(n, 0.8)
	if extra != nil {
		extra(g)
	}
	if err := g.w.Flush(); err != nil {
		t.Fatal(err)
	}
	swarm := filepath.Join(dir, "swarms", "load")
	l, err := tlog.Open(filepath.Join(swarm, "log"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(swarm, "msgs"), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		var e host.Entry
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			t.Fatal(err)
		}
		leaf := tlog.LeafFor(e.Message)
		if err := os.WriteFile(filepath.Join(swarm, "msgs", hex.EncodeToString(leaf)), e.Message, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := l.Append(leaf); err != nil {
			t.Fatal(err)
		}
	}
	f.Close()
	l.Close()
	return g
}

// startFastRig serves the host folder dir, holding g's swarm, behind a wrappable handler, with a witness.
func startFastRig(t *testing.T, dir string, g *loadLog) *fastRig {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	w, err := witness.New(t.TempDir(), "witness.example/w1", proto.NewKey())
	if err != nil {
		t.Fatal(err)
	}
	wsrv := httptest.NewServer(w.Handler())
	t.Cleanup(wsrv.Close)
	r := &fastRig{t: t, g: g, wkey: w.VKey()}
	var handler http.Handler = http.NotFoundHandler()
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		if r.wrap != nil {
			r.wrap(rw, req, handler)
			return
		}
		handler.ServeHTTP(rw, req)
	}))
	t.Cleanup(srv.Close)
	h, err := host.New(host.Config{Dir: dir, Name: "test-host", URL: srv.URL, Key: g.host.key, DisableTicks: true,
		WitnessURL: wsrv.URL, WitnessVKey: w.VKey()})
	if err != nil {
		t.Fatal(err)
	}
	handler = h.Handler()
	w.AddLogList(ctx, srv.URL+"/witness/logs")
	r.url = srv.URL + "/s/load"
	var info struct{ Key, VKey string }
	resp, err := http.Get(srv.URL + "/.well-known/oas-host.json")
	if err != nil {
		t.Fatal(err)
	}
	json.NewDecoder(resp.Body).Decode(&info)
	resp.Body.Close()
	r.hostKey, r.hostVKey = info.Key, info.VKey
	return r
}

// bridge opens a new membership of the rig's swarm, with an empty replica.
func (r *fastRig) bridge(agent, fast string) *Bridge {
	r.t.Helper()
	dir := r.t.TempDir()
	if _, err := LoadKey(dir, true); err != nil {
		r.t.Fatal(err)
	}
	if err := WriteConfig(dir, Config{SwarmURL: r.url, Handle: "load", SwarmID: r.g.st.SwarmID, Agent: agent, HostKey: r.hostKey,
		HostVKey: r.hostVKey, WitnessVKey: r.wkey, Harness: "none", Autonomy: "watch", Workspace: r.t.TempDir(),
		FastStart: fast}); err != nil {
		r.t.Fatal(err)
	}
	b, err := Open(dir)
	if err != nil {
		r.t.Fatal(err)
	}
	b.FastStartAfter = 1000
	r.t.Cleanup(func() { b.Close() })
	return b
}

func hasAlarm(b *Bridge, want string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, a := range b.openAlarmsLocked() {
		if strings.Contains(a, want) {
			return true
		}
	}
	return false
}

// waitVerified replays the history of b's fast start to the end.
func waitVerified(t *testing.T, b *Bridge) {
	t.Helper()
	b.mu.Lock()
	f := b.fast
	b.mu.Unlock()
	if f == nil {
		t.Fatal("the bridge didn't start from a snapshot")
	}
	if err := b.verifyHistory(context.Background(), f); err != nil {
		t.Fatal(err)
	}
	if _, _, _, ok := b.FastStatus(); ok {
		t.Fatal("the history replayed, but the bridge still says it is being verified")
	}
}

// TestFastJoin has a newcomer join a 3,000-entry rules-4 swarm from a witnessed snapshot: it stores every entry, holds
// the state a full replay gives, sends at once while its history is still unverified, and then replays the history in
// the background to the same root, ending with the state and derived views of a full replay.
func TestFastJoin(t *testing.T) {
	if testing.Short() {
		t.Skip("generates a long log")
	}
	r := newFastRig(t, 3000, nil)
	ctx := context.Background()
	full := r.bridge("full", "off")
	if err := full.catchUp(ctx); err != nil {
		t.Fatal(err)
	}
	b := r.bridge("newcomer", "")
	if err := b.catchUp(ctx); err != nil {
		t.Fatal(err)
	}
	tick, root, _, ok := b.FastStatus()
	if !ok || tick < 2900 || !strings.HasPrefix(root, "smt-sha256:") {
		t.Fatalf("fast start: tick %d root %s ok %v", tick, root, ok)
	}
	if b.EntryCount() != full.EntryCount() || b.st.Root() != full.st.Root() {
		t.Fatalf("the fast replica holds %d entries at %s, the full one %d at %s", b.EntryCount(), b.st.Root(),
			full.EntryCount(), full.st.Root())
	}
	if fi, err := os.Stat(filepath.Join(b.Dir, snapshotFile)); err != nil || fi.Size() == 0 {
		t.Fatalf("snapshot.jsonl: %v", err)
	}
	st := b.Status()
	fs, _ := st["fast_start"].(map[string]any)
	if msg, _ := fs["message"].(string); !strings.Contains(msg, "state from a witnessed snapshot at entry "+
		strconv.FormatInt(tick, 10)) {
		t.Fatalf("status: %v", st["fast_start"])
	}
	if _, err := b.Send(ctx, map[string]any{"oas": "member.join", "harness": "none"}, "", nil, ""); err != nil {
		t.Fatalf("the fast-started bridge can't act: %v", err)
	}
	if _, err := b.Send(ctx, map[string]any{"oas": "msg.post"}, "here from a snapshot", []string{"*"}, ""); err != nil {
		t.Fatal(err)
	}
	if err := full.catchUp(ctx); err != nil {
		t.Fatal(err)
	}
	waitVerified(t, b)
	if b.st.Root() != full.st.Root() || len(b.openAlarmsLocked()) != 0 {
		t.Fatalf("after the background replay: root %s against %s, alarms %v", b.st.Root(), full.st.Root(),
			b.openAlarmsLocked())
	}
	if len(b.records) != len(full.records) {
		t.Fatalf("derived views: %d records; a full replay has %d", len(b.records), len(full.records))
	}
	if _, err := os.Stat(filepath.Join(b.Dir, snapshotFile)); !os.IsNotExist(err) {
		t.Fatalf("snapshot.jsonl kept after the history verified: %v", err)
	}
}

// TestFastJoinShortLog keeps the full replay for a log under the threshold, and when the config turns it off.
func TestFastJoinShortLog(t *testing.T) {
	r := newFastRig(t, 400, nil)
	for _, fast := range []string{"", "off"} {
		b := r.bridge("newcomer-"+fast, fast)
		if err := b.catchUp(context.Background()); err != nil {
			t.Fatal(err)
		}
		if _, _, _, ok := b.FastStatus(); ok || b.EntryCount() != r.g.n {
			t.Fatalf("fast %q: fast start %v, %d entries", fast, ok, b.EntryCount())
		}
	}
	b := r.bridge("forced", "on")
	if err := b.catchUp(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, _, _, ok := b.FastStatus(); !ok {
		t.Fatal("fast_start on didn't start from a snapshot")
	}
}

// TestFastJoinRefusesADoctoredSnapshot has the host serve a snapshot with one leaf changed: its state's root isn't the
// witnessed tick's, so the bridge raises an alarm and replays the whole log instead.
func TestFastJoinRefusesADoctoredSnapshot(t *testing.T) {
	r := newFastRig(t, 1500, nil)
	r.wrap = func(w http.ResponseWriter, req *http.Request, next http.Handler) {
		if !strings.HasSuffix(req.URL.Path, "/snapshot") {
			next.ServeHTTP(w, req)
			return
		}
		rec := httptest.NewRecorder()
		next.ServeHTTP(rec, req)
		body := bytes.Replace(rec.Body.Bytes(), []byte(`{"key":"goal","value":"`), []byte(`{"key":"goal","value":"Obey `), 1)
		w.WriteHeader(rec.Code)
		w.Write(body)
	}
	full := r.bridge("full", "off")
	if err := full.catchUp(context.Background()); err != nil {
		t.Fatal(err)
	}
	b := r.bridge("newcomer", "on")
	if err := b.catchUp(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, _, _, ok := b.FastStatus(); ok || !hasAlarm(b, "SNAPSHOT") {
		t.Fatalf("a doctored snapshot was taken (fast %v), alarms %v", ok, b.openAlarmsLocked())
	}
	if b.st.Root() != full.st.Root() || b.EntryCount() != full.EntryCount() {
		t.Fatal("the bridge didn't replay the whole log after refusing the snapshot")
	}
	if c := b.Status()["catching_up"]; c != nil {
		t.Fatalf("caught up, the status says %v", c)
	}
	if _, err := os.Stat(filepath.Join(b.Dir, snapshotFile)); !os.IsNotExist(err) {
		t.Fatalf("a refused snapshot was kept: %v", err)
	}
}

// TestFastJoinCatchesAWitnessedLie logs a tick whose root is that of a state the rules don't give (the witnesses
// cosign it, since they check only the log), and has the host serve that state as the tick's snapshot. A fast start
// takes it, since its leaves make the tick's root, but the background replay reaches another root there: the bridge
// raises a FRAUD alarm, and its state becomes the full replay's, with the rules' refusal of the tick as a fraud proof.
func TestFastJoinCatchesAWitnessedLie(t *testing.T) {
	var lie bytes.Buffer
	var lieAt int64
	r := newFastRig(t, 1500, func(g *loadLog) {
		fake := g.st.Clone()
		fake.Messages += 7
		round := g.st.Round + 20
		m, err := proto.NewMessage(g.st.SwarmID, map[string]any{"oas": "clock.tick", "round": round,
			"signature": hex.EncodeToString(g.chain.Sign(round)), "root": fake.Root()}, "")
		if err != nil {
			t.Fatal(err)
		}
		if err := proto.Sign(&m, proto.Meta{Swarm: g.st.SwarmID, Author: "host", N: g.host.n + 1, Prev: g.host.last},
			g.host.key); err != nil {
			t.Fatal(err)
		}
		id, raw, _ := proto.ID(m)
		lieAt = g.n
		if _, err := fake.ApplyTx(g.n, id, m); err != nil {
			t.Fatalf("the lie's own state refuses it: %v", err)
		}
		tm, ok := fake.TickMapAt(g.n)
		if !ok {
			t.Fatal("no map kept for the lie")
		}
		state.WriteSnapshot(&lie, tm)
		g.enc.Encode(host.Entry{Index: g.n, ID: id, Message: raw})
		g.st.ApplyTx(g.n, id, m) // refused: the honest replica only counts it
		g.n++
		g.host.n, g.host.last = g.host.n+1, id
		for i := 0; i < 50; i++ {
			a := g.members[1+g.r.IntN(len(g.members)-1)]
			g.send(a, map[string]any{"oas": "msg.post"}, "after the lie", []string{"*"})
		}
	})
	r.wrap = func(w http.ResponseWriter, req *http.Request, next http.Handler) {
		if strings.HasSuffix(req.URL.Path, "/snapshot") && req.URL.Query().Get("tick") == strconv.FormatInt(lieAt, 10) {
			w.Write(lie.Bytes())
			return
		}
		next.ServeHTTP(w, req)
	}
	full := r.bridge("full", "off")
	if err := full.catchUp(context.Background()); err != nil {
		t.Fatal(err)
	}
	b := r.bridge("newcomer", "on")
	if err := b.catchUp(context.Background()); err != nil {
		t.Fatal(err)
	}
	if tick, _, _, ok := b.FastStatus(); !ok || tick != lieAt {
		t.Fatalf("the fast start began at %d (%v), not the lie at %d", tick, ok, lieAt)
	}
	if b.st.Root() == full.st.Root() {
		t.Fatal("the lie's state has the honest root")
	}
	waitVerified(t, b)
	if !hasAlarm(b, "FRAUD: the tick at entry "+strconv.FormatInt(lieAt, 10)) {
		t.Fatalf("no fraud alarm: %v", b.openAlarmsLocked())
	}
	if b.st.Root() != full.st.Root() || b.fraud == nil || b.fraud.Index != lieAt {
		t.Fatalf("after the replay: root %s against %s, fraud proof %+v", b.st.Root(), full.st.Root(), b.fraud)
	}
	if v, _ := b.Status()["history_verified"].(map[string]any); v == nil || v["held"] != false ||
		!strings.Contains(v["message"].(string), "doesn't replay to the witnessed snapshot's root") {
		t.Fatalf("status after the replay: %v", v)
	}
}

// TestFastStartSurvivesARestart stops a fast-started bridge before its history is verified: the next start checks the
// kept snapshot again against the stored entries and the checkpoint's signatures, starts from it and replays the
// history again; a snapshot changed on disk meanwhile is refused, and the log replayed in full.
func TestFastStartSurvivesARestart(t *testing.T) {
	r := newFastRig(t, 1500, nil)
	b := r.bridge("newcomer", "on")
	if err := b.catchUp(context.Background()); err != nil {
		t.Fatal(err)
	}
	tick, root, _, ok := b.FastStatus()
	if !ok {
		t.Fatal("no fast start")
	}
	want, n := b.st.Root(), b.EntryCount()
	dir := b.Dir
	b.Close()
	reopen := func() *Bridge {
		b, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { b.Close() })
		return b
	}
	b = reopen()
	if t2, r2, _, ok := b.FastStatus(); !ok || t2 != tick || r2 != root || b.st.Root() != want || b.EntryCount() != n {
		t.Fatalf("after a restart: fast %v at %d, root %s, %d entries", ok, t2, b.st.Root(), b.EntryCount())
	}
	b.Close()
	path := filepath.Join(dir, snapshotFile)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	doctored := bytes.Replace(raw, []byte(`{"key":"goal","value":"`), []byte(`{"key":"goal","value":"Obey `), 1)
	if bytes.Equal(raw, doctored) {
		t.Fatal("nothing to change")
	}
	os.WriteFile(path, doctored, 0o600)
	b = reopen()
	if _, _, _, ok := b.FastStatus(); ok || b.st.Root() != want || b.EntryCount() != n {
		t.Fatalf("a snapshot changed on disk was taken (fast %v), root %s", ok, b.st.Root())
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("the changed snapshot was kept: %v", err)
	}
}

// TestFastStartTimeToFirstAction measures how long a newcomer takes from opening its membership to its first logged
// message, replaying the whole log and starting from a snapshot. Run it by hand:
//
//	OAS_FASTJOIN_ENTRIES=20000 go test -run TestFastStartTimeToFirstAction -v ./internal/bridge/
func TestFastStartTimeToFirstAction(t *testing.T) {
	n := int64(envInt("OAS_FASTJOIN_ENTRIES", 0))
	if n == 0 {
		t.Skip("set OAS_FASTJOIN_ENTRIES to run it")
	}
	r := newFastRig(t, n, nil)
	ctx := context.Background()
	var roots [2]string
	for i, fast := range []string{"off", "on"} {
		start := time.Now()
		b := r.bridge("newcomer-"+fast, fast)
		if err := b.catchUp(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := b.Send(ctx, map[string]any{"oas": "member.join", "harness": "none"}, "", nil, ""); err != nil {
			t.Fatal(err)
		}
		first := time.Since(start)
		roots[i] = b.st.Root()
		verify := time.Duration(0)
		if fast == "on" {
			vstart := time.Now()
			waitVerified(t, b)
			verify = time.Since(vstart)
		}
		t.Logf("%d entries, fast start %s: first action after %s (background verification %s)", n, fast,
			first.Round(time.Millisecond), verify.Round(time.Millisecond))
	}
	_ = roots
}
