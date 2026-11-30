package e2e

import (
	"bytes"
	"context"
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

// withholder sits between a standby and the host and can hold back entries from one index on, or one file.
type withholder struct {
	mu        sync.Mutex
	fromIndex int64 // entries at or after this index are held back; -1 holds none
	file      string
}

func (wh *withholder) set(from int64, file string) {
	wh.mu.Lock()
	wh.fromIndex, wh.file = from, file
	wh.mu.Unlock()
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
		file := wh.file
		wh.mu.Unlock()
		if file != "" && strings.HasSuffix(r.URL.Path, "/files/"+strings.TrimPrefix(file, "sha256:")) {
			http.Error(w, "withheld", http.StatusServiceUnavailable)
			return
		}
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
	sctx, stop := context.WithCancel(ctx)
	s, err := standby.OpenWitnessed(t.TempDir(), name, srv.URL, drandURL, 200*time.Millisecond, witnessURL, witnessVKey)
	if err != nil {
		t.Fatal(err)
	}
	l.mu.Lock()
	l.h = s.Handler()
	l.mu.Unlock()
	done := make(chan struct{})
	go func() { s.Run(sctx); close(done) }()
	// Bridges hold event streams open to a standby that took a swarm over, and Close waits for them. Waiting for Run
	// keeps its goroutines from writing into the folder while the test removes it.
	return s, srv.URL, func() {
		stop()
		srv.CloseClientConnections()
		srv.Close()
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
