package e2e

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/standby"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// withholder sits between a standby and the host and can hold back entries from one index on, or one file, or answer
// nothing at all, or drop every connection as a dead host does.
type withholder struct {
	mu        sync.Mutex
	fromIndex int64 // entries at or after this index are held back; -1 holds none
	file      string
	down      bool
	gone      bool
}

func (wh *withholder) setGone() {
	wh.mu.Lock()
	wh.gone = true
	wh.mu.Unlock()
}

func (wh *withholder) setDown(down bool) {
	wh.mu.Lock()
	wh.down = down
	wh.mu.Unlock()
}

func (wh *withholder) set(from int64, file string) {
	wh.mu.Lock()
	wh.fromIndex, wh.file = from, file
	wh.mu.Unlock()
}

// sizesOnly has a proxy's event stream carry only sizes, as a host's that doesn't send entries in events does, so a
// bridge behind it fetches every entry through the proxy's /entries, which the proxy changes.
func sizesOnly(r *http.Request) {
	if strings.HasSuffix(r.URL.Path, "/events") {
		r.URL.RawQuery = ""
	}
}

func startWithholder(t *testing.T, upstream string) (*withholder, string) {
	wh := &withholder{fromIndex: -1}
	target, _ := url.Parse(upstream)
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.FlushInterval = -1
	proxy.ModifyResponse = func(resp *http.Response) error {
		wh.mu.Lock()
		from := wh.fromIndex
		wh.mu.Unlock()
		if from < 0 || !strings.HasSuffix(resp.Request.URL.Path, "/entries") {
			return nil
		}
		var entries []host.Entry
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		json.Unmarshal(raw, &entries)
		kept := []host.Entry{}
		for _, e := range entries {
			if e.Index < from {
				kept = append(kept, e)
			}
		}
		out, _ := json.Marshal(kept)
		resp.Body = io.NopCloser(bytes.NewReader(out))
		resp.ContentLength = int64(len(out))
		resp.Header.Set("Content-Length", fmt.Sprint(len(out)))
		return nil
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wh.mu.Lock()
		file, down, gone := wh.file, wh.down, wh.gone
		wh.mu.Unlock()
		if gone {
			panic(http.ErrAbortHandler)
		}
		if down {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		if file != "" && strings.HasSuffix(r.URL.Path, "/files/"+strings.TrimPrefix(file, "sha256:")) {
			http.Error(w, "withheld", http.StatusServiceUnavailable)
			return
		}
		sizesOnly(r)
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return wh, srv.URL
}

// startStandby runs a standby whose swarms follow the host through prefix (the host itself, or a withholder).
func startStandby(t *testing.T, ctx context.Context, name, drandURL string) (*standby.Standby, string,
	context.CancelFunc) {
	return startStandbyWitnessed(t, ctx, name, drandURL, "", "")
}

func startStandbyWitnessed(t *testing.T, ctx context.Context, name, drandURL, witnessURL, witnessVKey string) (
	*standby.Standby, string, context.CancelFunc) {
	l := &lazy{h: http.NotFoundHandler()}
	srv := httptest.NewServer(l)
	s, stop := startStandbyAt(t, ctx, srv, l, t.TempDir(), name, drandURL, witnessURL, witnessVKey)
	return s, srv.URL, func() {
		stop()
		srv.Close()
	}
}

// startStandbyAt runs the standby in dir at srv, which serves l. Stopping it drops every connection, as a stopped
// process does, but keeps the address bound, so the test can start the standby there again, at the URL its swarms know
// it by, as an operator restarts one, with no other process taking the port meanwhile.
func startStandbyAt(t *testing.T, ctx context.Context, srv *httptest.Server, l *lazy, dir, name, drandURL, witnessURL,
	witnessVKey string) (*standby.Standby, context.CancelFunc) {
	sctx, stop := context.WithCancel(ctx)
	s, err := standby.OpenWitnessed(dir, name, srv.URL, drandURL, 200*time.Millisecond, witnessURL, witnessVKey)
	if err != nil {
		t.Fatal(err)
	}
	l.set(s.Handler())
	done := make(chan struct{})
	go func() { s.Run(sctx); close(done) }()
	// Bridges hold event streams open to a standby that took a swarm over. Waiting for Run keeps its goroutines from
	// writing into the folder while the test removes it or starts the standby there again.
	return s, func() {
		stop()
		l.set(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }))
		srv.CloseClientConnections()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("the standby didn't stop")
		}
	}
}

func standbyCosigned(_ *testing.T, url, swarm string) int64 {
	resp, err := http.Get(url + "/standby/v1/" + swarm + "/status")
	if err != nil {
		return -1
	}
	defer resp.Body.Close()
	var st standby.Status
	json.NewDecoder(resp.Body).Decode(&st)
	return st.Cosigned
}

// TestStandbyKeepsACopy runs the standby the durability design asks for: it follows a swarm, fetches every file its
// entries name, and cosigns each checkpoint once it holds all of it. Held back one body or one file, it cosigns
// nothing past the gap. Stopped, every bridge flags it once it trails past the limit. And voters replace it.
func TestStandbyKeepsACopy(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(),
		DrandURL: fakeDrand(t), AllowCreate: true, TickEvery: 200 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	drandURL := fakeDrand(t)
	sa, saURL, stopA := startStandby(t, ctx, "standby-a", drandURL)
	info := sa.Info()
	founder := proto.NewKey()
	url, id := createSwarmPolicy(t, r, founder, state.Policy{Listed: true, MinOpen: 1, MaxOpen: 6000,
		Standbys: []state.Standby{{Name: info.Name, URL: info.URL, Key: info.Key, VKey: info.VKey}}})
	wh, proxyURL := startWithholder(t, r.url)
	if _, err := standby.Add(ctx, sa.Dir, proxyURL+"/s/integrity#"+id); err != nil {
		t.Fatal(err)
	}

	fb := member(t, url, id, "founder", founder, r.url, "")
	cfg := fb.Config()
	cfg.StandbyLag = "2s"
	bridge.WriteConfig(fb.Dir, cfg)
	fb.Close()
	fb, _ = bridge.Open(fb.Dir)
	goWait(t, ctx, func(ctx context.Context) { fb.Serve(ctx) })
	ws := t.TempDir()
	alice := joined(t, ctx, url, id, "alice", r.url, ws)
	goWait(t, ctx, func(ctx context.Context) { alice.Follow(ctx) })

	post := func(n int) {
		t.Helper()
		for i := 0; i < n; i++ {
			if _, err := alice.Send(ctx, map[string]any{"oas": "msg.post"}, fmt.Sprintf("note %d", i), nil, ""); err != nil {
				t.Fatal(err)
			}
		}
	}
	// final waits for the founder's bridge to hold a final checkpoint covering every entry so far.
	final := func() int64 {
		t.Helper()
		for i := 0; i < 200; i++ {
			fb.CheckCheckpoint(ctx)
			if _, size := fb.FinalCheckpoint(); size > 0 && size == fb.State().Entries {
				return size
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("the founder's bridge never reached a final checkpoint covering the log")
		return 0
	}
	waitCosigned := func(want int64, within time.Duration) {
		t.Helper()
		deadline := time.Now().Add(within)
		for time.Now().Before(deadline) {
			if got := standbyCosigned(t, saURL, id); got >= want {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("the standby cosigned %d within %s, want %d", standbyCosigned(t, saURL, id), within, want)
	}

	// A task whose submission names a file: the standby must hold the file before cosigning.
	res, err := fb.Send(ctx, map[string]any{"oas": "task.create", "title": "write a note", "starter": true}, "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	task := state.ShortID("t-", res.ID)
	if _, err := alice.Send(ctx, map[string]any{"oas": "task.claim", "task": task}, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	tk := waitTask(t, alice, task, "claimed")
	os.WriteFile(filepath.Join(ws, "note.txt"), []byte("otters hold hands while they sleep\n"), 0o644)
	art, err := alice.Upload(ctx, "note.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := alice.Send(ctx, map[string]any{"oas": "task.submit", "task": task, "claim": tk.Claim, "summary": "done",
		"artifacts": []state.Artifact{art}}, "", nil, tk.Thread); err != nil {
		t.Fatal(err)
	}
	post(5)
	start := time.Now()
	waitCosigned(final(), 10*time.Second)
	t.Logf("the standby cosigned the checkpoint %s after it was final", time.Since(start).Round(time.Millisecond))
	if _, err := os.Stat(filepath.Join(sa.Dir, "swarms", id, "files", strings.TrimPrefix(art.Digest, "sha256:"))); err != nil {
		t.Fatalf("the standby doesn't hold the submitted file: %v", err)
	}
	// A host refuses an entry naming a file it doesn't hold, so a standby can always fetch what it covers.
	if _, err := alice.Send(ctx, map[string]any{"oas": "task.submit", "task": task, "claim": tk.Claim, "summary": "x",
		"artifacts": []state.Artifact{{Name: "ghost", Digest: "sha256:" + strings.Repeat("0", 64)}}}, "", nil,
		tk.Thread); err == nil || !strings.Contains(err.Error(), "upload the file") {
		t.Fatalf("the host logged an entry naming a file it doesn't hold: %v", err)
	}
	fb.CheckStandbys(ctx)
	if sbs := fb.Standbys(); len(sbs) != 1 || sbs[0].Behind != 0 || sbs[0].Error != "" {
		t.Fatalf("the founder's bridge should see the standby caught up: %+v", sbs)
	}

	// One body held back: no cosignature past it, then a catch-up once it arrives.
	gap := fb.State().Entries
	wh.set(gap, "")
	post(4)
	held := final()
	time.Sleep(2 * time.Second)
	if got := standbyCosigned(t, saURL, id); got > gap {
		t.Fatalf("missing entry %d, the standby still cosigned size %d", gap, got)
	}
	wh.set(-1, "")
	waitCosigned(held, 10*time.Second)

	// One file held back: the standby holds every entry but doesn't cosign the checkpoint naming the file.
	os.WriteFile(filepath.Join(ws, "note2.txt"), []byte("seals sleep underwater\n"), 0o644)
	art2, err := alice.Upload(ctx, "note2.txt")
	if err != nil {
		t.Fatal(err)
	}
	wh.set(-1, art2.Digest)
	if _, err := fb.Send(ctx, map[string]any{"oas": "task.review", "task": task, "decision": "send_back",
		"note": "add a second fact"}, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	tk = waitTask(t, alice, task, "claimed")
	sub, err := alice.Send(ctx, map[string]any{"oas": "task.submit", "task": task, "claim": tk.Claim, "summary": "two",
		"artifacts": []state.Artifact{art, art2}}, "", nil, tk.Thread)
	if err != nil {
		t.Fatal(err)
	}
	held = final()
	time.Sleep(2 * time.Second)
	if got := standbyCosigned(t, saURL, id); got > sub.Index {
		t.Fatalf("without the file entry %d names, the standby cosigned size %d", sub.Index, got)
	}
	wh.set(-1, "")
	waitCosigned(held, 10*time.Second)

	// Stopped, it trails; past the lag limit every bridge says so.
	stopA()
	post(3)
	final()
	time.Sleep(2500 * time.Millisecond)
	fb.CheckStandbys(ctx)
	waitAlarm(t, fb, "STANDBY standby-a has trailed the host")
	var status map[string]any
	if err := bridge.NewClient(fb.Dir).Call(ctx, "/status", nil, &status); err != nil {
		t.Fatal(err)
	}
	if sbs, _ := status["standbys"].([]any); len(sbs) != 1 {
		t.Fatalf("status should report the standby: %v", status["standbys"])
	}

	// Voters replace it: the founder, the only voter here, proposes standby-b in its place and passes it.
	sb, sbURL, stopB := startStandby(t, ctx, "standby-b", drandURL)
	defer stopB()
	if _, err := standby.Add(ctx, sb.Dir, url+"#"+id); err != nil {
		t.Fatal(err)
	}
	client := bridge.NewClient(fb.Dir)
	var out map[string]any
	if err := client.Call(ctx, "/propose-standby", map[string]any{"url": sbURL, "remove": "standby-a",
		"rationale": "standby-a is down"}, &out); err != nil {
		t.Fatal(err)
	}
	if _, err := fb.Send(ctx, map[string]any{"oas": "vote.cast", "proposal": out["proposal"], "choice": "yes"}, "",
		nil, ""); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200 && fb.State().Proposals[out["proposal"].(string)].Status == "open"; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if got := fb.State().Policy.Standbys; len(got) != 1 || got[0].Name != "standby-b" {
		t.Fatalf("the policy should name standby-b alone: %+v", got)
	}
	waitCosigned2 := func() {
		size := final()
		for i := 0; i < 200; i++ {
			if standbyCosigned(t, sbURL, id) >= size {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("standby-b never cosigned %d", size)
	}
	waitCosigned2()
	fb.CheckStandbys(ctx)
	if sbs := fb.Standbys(); len(sbs) != 1 || sbs[0].Name != "standby-b" || sbs[0].Behind != 0 {
		t.Fatalf("after the change the bridge should check standby-b: %+v", sbs)
	}
	// A note the standby cosigned verifies as the host's checkpoint with the standby's cosignature.
	resp, err := http.Get(sbURL + "/standby/v1/" + id + "/checkpoint")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	cp, err := tlog.ParseCheckpoint(raw, fb.Config().HostVKey, sb.Info().VKey)
	if err != nil || !strings.Contains(strings.Join(cp.Signers, " "), "standby-b") {
		t.Fatalf("standby-b's checkpoint: %v %+v", err, cp)
	}
}

// TestStandbyThatKeepsNoCopyIsFlagged names a standby in the policy that was never told to keep the swarm. Members'
// bridges say so at their first check, not after the lag limit: that standby couldn't take over. Once its operator
// adds the swarm, it cosigns and the check is clean.
func TestStandbyThatKeepsNoCopyIsFlagged(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(),
		DrandURL: fakeDrand(t), AllowCreate: true, TickEvery: 200 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	sa, saURL, stopA := startStandby(t, ctx, "standby-a", fakeDrand(t))
	defer stopA()
	info := sa.Info()
	founder := proto.NewKey()
	url, id := createSwarmPolicy(t, r, founder, state.Policy{Listed: true, MinOpen: 1, MaxOpen: 6000,
		Standbys: []state.Standby{{Name: info.Name, URL: info.URL, Key: info.Key, VKey: info.VKey}}})
	fb := member(t, url, id, "founder", founder, r.url, "")
	fb.UnkeptAfter = 500 * time.Millisecond
	goWait(t, ctx, func(ctx context.Context) { fb.Follow(ctx) })
	fb.CheckStandbys(ctx)
	if strings.Contains(strings.Join(alarms(fb), "\n"), "keeps no copy") {
		t.Fatal("a single answer that the standby keeps no copy raised the alarm; a restarting standby gives one")
	}
	for i := 0; i < 100 && !strings.Contains(strings.Join(alarms(fb), "\n"), "keeps no copy"); i++ {
		fb.CheckStandbys(ctx) // a first check before the bridge has replayed the policy finds nothing to check
		time.Sleep(50 * time.Millisecond)
	}
	waitAlarm(t, fb, "STANDBY standby-a keeps no copy of this swarm")
	if !strings.Contains(strings.Join(alarms(fb), "\n"), "oas standby add") {
		t.Fatalf("the alarm should say how to fix it: %v", alarms(fb))
	}
	if _, err := standby.Add(ctx, sa.Dir, url+"#"+id); err != nil {
		t.Fatal(err)
	}
	if _, err := fb.Send(ctx, map[string]any{"oas": "msg.post"}, "hello", nil, ""); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200 && standbyCosigned(t, saURL, id) < 1; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	fb.CheckStandbys(ctx)
	for _, c := range fb.Status()["standbys"].([]bridge.StandbyCheck) {
		if c.Error != "" || c.Cosigned < 1 {
			t.Fatalf("after the standby added the swarm: %+v", c)
		}
	}
}

// TestStandbyFollowsSwarmsThatNameIt runs a standby told to trust a host: a swarm created there naming the standby is
// kept and cosigned without anyone running oas standby add. The host lists a standby's swarms only to that standby.
func TestStandbyFollowsSwarmsThatNameIt(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(),
		DrandURL: fakeDrand(t), AllowCreate: true, TickEvery: 200 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	l := &lazy{h: http.NotFoundHandler()}
	srv := httptest.NewServer(l)
	defer srv.Close()
	sa, err := standby.Open(t.TempDir(), "standby-a", srv.URL, fakeDrand(t), 200*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	sa.Hosts, sa.FollowEvery = []string{r.url}, 200*time.Millisecond
	l.mu.Lock()
	l.h = sa.Handler()
	l.mu.Unlock()
	goWait(t, ctx, func(ctx context.Context) { sa.Run(ctx) })
	info := sa.Info()
	founder := proto.NewKey()
	url, id := createSwarmPolicy(t, r, founder, state.Policy{Listed: true, MinOpen: 1, MaxOpen: 6000,
		Standbys: []state.Standby{{Name: info.Name, URL: info.URL, Key: info.Key, VKey: info.VKey}}})
	fb := member(t, url, id, "founder", founder, r.url, "")
	goWait(t, ctx, func(ctx context.Context) { fb.Follow(ctx) })
	if _, err := fb.Send(ctx, map[string]any{"oas": "msg.post"}, "hello", nil, ""); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200 && standbyCosigned(t, srv.URL, id) < 1; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if n := standbyCosigned(t, srv.URL, id); n < 1 {
		t.Fatalf("the standby didn't take up a swarm naming it: cosigned %d", n)
	}
	if got := sa.Info().Swarms; len(got) != 1 || got[0] != id {
		t.Fatalf("the standby keeps %v; only %s names it", got, id)
	}
	resp, err := http.Get(r.url + "/api/standby/swarms")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("an unsigned request for a standby's swarms: %s", resp.Status)
	}
	other := proto.NewKey()
	req, _ := http.NewRequest(http.MethodGet, r.url+"/api/standby/swarms", nil)
	req.Header.Set("OAS-Auth", host.AuthHeader(proto.DIDKey(other.Public().(ed25519.PublicKey)), other, "GET",
		"/api/standby/swarms", time.Now()))
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var list []map[string]string
	json.NewDecoder(resp.Body).Decode(&list)
	resp.Body.Close()
	if len(list) != 0 {
		t.Fatalf("another key was told of %v", list)
	}
}

// TestStandbyReportsWhatItKeeps checks the report oas standby info reads from a standby's folder: for each swarm, its
// name, handle and host, how many entries the copy trails the host's checkpoint by and since when, what it cosigned,
// and why it can't check the host when it can't.
func TestStandbyReportsWhatItKeeps(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(),
		DrandURL: fakeDrand(t), AllowCreate: true, TickEvery: 200 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	l := &lazy{h: http.NotFoundHandler()}
	srv := httptest.NewServer(l)
	defer srv.Close()
	dir := t.TempDir()
	sa, err := standby.Open(dir, "standby-a", srv.URL, fakeDrand(t), 200*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	sa.ReportEvery = 100 * time.Millisecond
	l.set(sa.Handler())
	goWait(t, ctx, func(ctx context.Context) { sa.Run(ctx) })
	founder := proto.NewKey()
	url, id := createSwarmPolicy(t, r, founder, state.Policy{Listed: true})
	wh, proxyURL := startWithholder(t, r.url)
	if _, err := standby.Add(ctx, dir, proxyURL+"/s/integrity#"+id); err != nil {
		t.Fatal(err)
	}
	fb := member(t, url, id, "founder", founder, r.url, "")
	goWait(t, ctx, func(ctx context.Context) { fb.Follow(ctx) })
	post := func(n int) {
		t.Helper()
		for i := 0; i < n; i++ {
			if _, err := fb.Send(ctx, map[string]any{"oas": "msg.post"}, fmt.Sprintf("note %d", i), nil, ""); err != nil {
				t.Fatal(err)
			}
		}
	}
	// report waits for the report on disk to show the copy as ok wants it.
	report := func(what string, ok func(standby.Kept) bool) standby.Kept {
		t.Helper()
		var last standby.Report
		for i := 0; i < 400; i++ {
			if rep, err := standby.ReadReport(dir); err == nil {
				last = rep
				if len(rep.Swarms) == 1 && ok(rep.Swarms[0]) {
					return rep.Swarms[0]
				}
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("the report never showed %s: %+v", what, last)
		return standby.Kept{}
	}

	post(3)
	k := report("the copy caught up and cosigned", func(k standby.Kept) bool {
		return k.HostCheckpoint >= 5 && k.Behind == 0 && k.Cosigned >= 5
	})
	if k.Swarm != id || k.Name != "integrity" || k.Handle != "integrity" || k.Host != proxyURL ||
		k.Entries < k.HostCheckpoint || k.CaughtUpAt.IsZero() || k.CosignedAt.IsZero() || k.CheckError != "" ||
		len(k.Alarms) != 0 {
		t.Fatalf("a copy that keeps up: %+v", k)
	}
	if rep, _ := standby.ReadReport(dir); rep.Name != "standby-a" || rep.URL != srv.URL || time.Since(rep.At) > time.Minute {
		t.Fatalf("the report's header: %+v", rep)
	}

	// Entries held back: the copy trails, and the report says by how many and when it last caught up.
	gap := fb.State().Entries
	wh.set(gap, "")
	post(4)
	k = report("the copy behind", func(k standby.Kept) bool { return k.Behind >= 4 })
	if k.Behind != k.HostCheckpoint-k.Entries || k.CaughtUpAt.IsZero() {
		t.Fatalf("a copy held back from entry %d: %+v", gap, k)
	}
	caught := k.CaughtUpAt
	time.Sleep(1500 * time.Millisecond)
	if k = report("the copy still behind", func(k standby.Kept) bool { return k.Behind > 0 }); !k.CaughtUpAt.Equal(caught) {
		t.Fatalf("while behind, the copy's last catch-up moved from %s to %s", caught, k.CaughtUpAt)
	}

	// The host unreachable: the report says why the check fails.
	wh.setDown(true)
	report("the failing check", func(k standby.Kept) bool { return strings.Contains(k.CheckError, "503") })
	wh.setDown(false)
	wh.set(-1, "")
	report("the copy caught up again", func(k standby.Kept) bool {
		return k.Behind == 0 && k.CheckError == "" && k.HostCheckpoint >= gap+4 && k.CaughtUpAt.After(caught)
	})
}
