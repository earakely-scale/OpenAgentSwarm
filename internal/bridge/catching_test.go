package bridge

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// hold keeps the first host request a test picks waiting until the test lets it go, so the test can read the bridge
// while it waits.
type hold struct {
	reached, release chan struct{}
	held, let        sync.Once
}

func newHold() *hold { return &hold{reached: make(chan struct{}), release: make(chan struct{})} }

func (h *hold) wait() {
	h.held.Do(func() {
		close(h.reached)
		<-h.release
	})
}

func (h *hold) letGo() { h.let.Do(func() { close(h.release) }) }

// catchUpBehind runs b's catch-up while the test reads b; however the test ends, it lets every hold go and waits for
// the catch-up before the bridge closes.
func catchUpBehind(t *testing.T, b *Bridge, holds ...*hold) <-chan error {
	done, ended := make(chan error, 1), make(chan struct{})
	go func() {
		done <- b.catchUp(context.Background())
		close(ended)
	}()
	t.Cleanup(func() {
		for _, h := range holds {
			h.letGo()
		}
		<-ended
	})
	return done
}

func (h *hold) reachedBy(t *testing.T, what string) {
	t.Helper()
	select {
	case <-h.reached:
	case <-time.After(30 * time.Second):
		t.Fatalf("the bridge never asked for %s", what)
	}
}

// socketStatus is the status the bridge's socket serves.
func socketStatus(t *testing.T, b *Bridge) map[string]any {
	t.Helper()
	rec := httptest.NewRecorder()
	b.api().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/status", nil))
	var st map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatalf("status: %v: %s", err, rec.Body.Bytes())
	}
	return st
}

// wantCatchingUp checks that a status read during a catch-up is in the phase given, says so in a message holding want,
// and shows nothing from the replica's state, which is still the log's beginning.
func wantCatchingUp(t *testing.T, st map[string]any, phase, want string) map[string]any {
	t.Helper()
	c, _ := st["catching_up"].(map[string]any)
	if c == nil || c["phase"] != phase || !strings.Contains(c["message"].(string), want) {
		t.Fatalf("catching up (%s, %q): %v", phase, want, st["catching_up"])
	}
	for _, k := range []string{"goal", "rules", "member", "members", "voters", "tasks", "root", "unread",
		"checkpoint", "standbys", "relay", "fast_start"} {
		if v, ok := st[k]; ok {
			t.Errorf("%s: shows %s = %v, read from a state that isn't the swarm's yet", phase, k, v)
		}
	}
	if st["name"] != "load" || st["agent"] != "newcomer" {
		t.Errorf("%s: the membership's own name and agent: %v, %v", phase, st["name"], st["agent"])
	}
	return c
}

// TestStatusWhileAFastStartDownloads reads a newcomer's status while its fast start downloads the log and fetches the
// snapshot: it says how far the bridge is, and nothing of the genesis state the replica holds until the snapshot.
// Once the state is the snapshot's, status is whole again, and once the background replay ends it says how it ended.
func TestStatusWhileAFastStartDownloads(t *testing.T) {
	r := newFastRig(t, 1500, nil)
	page, snap := newHold(), newHold()
	r.wrap = func(w http.ResponseWriter, req *http.Request, next http.Handler) {
		switch {
		case strings.HasSuffix(req.URL.Path, "/entries") && req.URL.Query().Get("from") == "1001":
			page.wait()
		case strings.HasSuffix(req.URL.Path, "/snapshot"):
			snap.wait()
		}
		next.ServeHTTP(w, req)
	}
	b := r.bridge("newcomer", "on")
	wantCatchingUp(t, socketStatus(t, b), "start", "asking the host for the swarm's log")
	done := catchUpBehind(t, b, page, snap)
	page.reachedBy(t, "the log's second page")
	c := wantCatchingUp(t, socketStatus(t, b), "download", "downloading the swarm's log: 1001 of ")
	if of, _ := c["of"].(float64); int64(of) < r.g.n-1 || c["percent"] == nil {
		t.Fatalf("the download's progress: %v (the log holds %d)", c, r.g.n)
	}
	if b.Status()["goal"] == nil {
		t.Fatal("Status itself left out the state, which the index reads") // only the socket's view is reduced
	}
	page.letGo()
	snap.reachedBy(t, "the snapshot")
	wantCatchingUp(t, socketStatus(t, b), "snapshot", "fetching the witnessed snapshot of its state at entry ")
	snap.letGo()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	st := socketStatus(t, b)
	if st["catching_up"] != nil || st["goal"] == nil || st["fast_start"] == nil || st["history_verified"] != nil {
		t.Fatalf("after the fast start: catching_up %v, goal %v, fast_start %v, history_verified %v",
			st["catching_up"], st["goal"], st["fast_start"], st["history_verified"])
	}
	waitVerified(t, b)
	v, _ := socketStatus(t, b)["history_verified"].(map[string]any)
	if v == nil || v["held"] != true || !strings.HasPrefix(v["message"].(string), "history verified") {
		t.Fatalf("after the background replay: %v", v)
	}
}

// TestStatusWhileTheLogReplays reads a newcomer's status while it replays the log page by page, as a bridge without a
// fast start does: it says how far the replay is against the host's size.
func TestStatusWhileTheLogReplays(t *testing.T) {
	r := newFastRig(t, 1500, nil)
	page := newHold()
	r.wrap = func(w http.ResponseWriter, req *http.Request, next http.Handler) {
		if strings.HasSuffix(req.URL.Path, "/entries") && req.URL.Query().Get("from") == "1000" {
			page.wait()
		}
		next.ServeHTTP(w, req)
	}
	b := r.bridge("newcomer", "off")
	done := catchUpBehind(t, b, page)
	page.reachedBy(t, "the log's second page")
	c := wantCatchingUp(t, socketStatus(t, b), "replay", "replaying the swarm's log: 1000 of ")
	if of, _ := c["of"].(float64); int64(of) != r.g.n {
		t.Fatalf("the replay's progress: %v (the log holds %d)", c, r.g.n)
	}
	page.letGo()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if st := socketStatus(t, b); st["catching_up"] != nil || st["goal"] == nil {
		t.Fatalf("caught up: catching_up %v, goal %v", st["catching_up"], st["goal"])
	}
}

// TestARebuildShowsNoHalfBuiltReplica reads a bridge while an exit's cut rebuilds its replica from its first 500
// entries: status says it is rebuilding or is whole, no other answer of the socket nor the copy the index reads comes
// from a replica holding fewer entries, and what waits on a change is woken by a whole one. A bridge that served the
// replay as it went showed its member, its agent and its own loops the swarm as it stood hundreds of entries before.
func TestARebuildShowsNoHalfBuiltReplica(t *testing.T) {
	const base = 500
	path, g := genLog(t, 700, 0.5)
	b, err := Open(loadMembership(t, path, g, 700))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	if n := b.Shared().Entries; n != 700 {
		t.Fatalf("the shared copy holds %d entries, want 700", n)
	}
	entries := func(path string) int64 {
		rec := httptest.NewRecorder()
		b.api().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		var v struct {
			Entries  int64           `json:"entries"`
			Catching json.RawMessage `json:"catching_up"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || rec.Code != http.StatusOK {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
			return base
		}
		if v.Catching != nil {
			return base
		}
		return v.Entries
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	watch := func(what string, read func() int64) {
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				if n := read(); n < base {
					t.Errorf("%s: read from a replica of %d entries, during the rebuild from %d", what, n, base)
					return
				}
			}
		})
	}
	watch("status", func() int64 { return entries("/status") })
	watch("root", func() int64 { return entries("/root") })
	watch("the shared copy", func() int64 { return b.Shared().Entries })
	watch("a change", func() int64 {
		select {
		case <-b.changes():
			return b.EntryCount()
		case <-stop:
			return base
		}
	})
	b.truncate(base, nil)
	close(stop)
	wg.Wait()
	if st := socketStatus(t, b); st["catching_up"] != nil || st["goal"] == nil || entries("/root") != base ||
		b.Shared().Entries != base {
		t.Fatalf("after the rebuild: catching_up %v, goal %v, %d entries", st["catching_up"], st["goal"], b.EntryCount())
	}
}

// TestAReadIsRepeatedWhenARebuildBegins begins a rebuild after a read's wait and before its look at the replica: the
// answer given is the one read again once the replica is whole.
func TestAReadIsRepeatedWhenARebuildBegins(t *testing.T) {
	path, g := genLog(t, 100, 0.5)
	b, err := Open(loadMembership(t, path, g, 100))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	reads := 0
	rec := httptest.NewRecorder()
	err = b.readWhole(rec, httptest.NewRequest(http.MethodGet, "/root", nil),
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if reads++; reads == 1 {
				b.mu.Lock()
				b.rebuildingLocked(100)
				b.mu.Unlock()
				w.Header().Set("X-Half", "1")
				w.WriteHeader(http.StatusTeapot)
				io.WriteString(w, "half")
				b.mu.Lock()
				b.rebuiltLocked()
				b.mu.Unlock()
				return
			}
			w.Header().Set("X-Whole", "1")
			w.WriteHeader(http.StatusAccepted)
			io.WriteString(w, "whole")
		}))
	if err != nil || reads != 2 || rec.Code != http.StatusAccepted || rec.Body.String() != "whole" ||
		rec.Header().Get("X-Whole") != "1" || rec.Header().Get("X-Half") != "" {
		t.Fatalf("after %d reads: %d %q %v, %v", reads, rec.Code, rec.Body, rec.Header(), err)
	}
}

// TestTheSocketWaitsForARebuild holds a rebuild open: status says how far it is and leaves the state out, a read that
// waited its time says to try again, and a read and a send still waiting as the rebuild ends are answered.
func TestTheSocketWaitsForARebuild(t *testing.T) {
	path, g := genLog(t, 400, 0.5)
	b, err := Open(loadMembership(t, path, g, 400))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	call := func(ctx context.Context, method, path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		b.api().ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader("{}")).WithContext(ctx))
		return rec
	}
	was := rebuildWait
	t.Cleanup(func() { rebuildWait = was })
	rebuildWait = 10 * time.Millisecond
	b.mu.Lock()
	b.rebuildingLocked(800)
	b.mu.Unlock()
	c, _ := socketStatus(t, b)["catching_up"].(map[string]any)
	if c == nil || c["phase"] != "rebuild" || c["percent"] != 50.0 ||
		!strings.Contains(c["message"].(string), "400 of 800 entries") || socketStatus(t, b)["goal"] != nil {
		t.Fatalf("status during a rebuild: %v", c)
	}
	if rec := call(t.Context(), http.MethodGet, "/proposals"); rec.Code != http.StatusServiceUnavailable ||
		!strings.Contains(rec.Body.String(), "try again shortly") {
		t.Fatalf("a read past its wait: %d %s", rec.Code, rec.Body)
	}
	gone, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if rec := call(gone, http.MethodPost, "/vote-policy"); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("a send whose caller left: %d %s", rec.Code, rec.Body)
	}
	rebuildWait = time.Minute
	codes := make(chan int, 2)
	go func() { codes <- call(t.Context(), http.MethodGet, "/proposals").Code }()
	go func() { codes <- call(t.Context(), http.MethodPost, "/vote-policy").Code }()
	select {
	case code := <-codes:
		t.Fatalf("answered %d during the rebuild", code)
	case <-time.After(50 * time.Millisecond):
	}
	b.mu.Lock()
	b.rebuiltLocked()
	b.mu.Unlock()
	for range 2 {
		if code := <-codes; code == http.StatusServiceUnavailable {
			t.Fatal("a call waiting as the rebuild ended was refused")
		}
	}
	if st := socketStatus(t, b); st["catching_up"] != nil || st["goal"] == nil {
		t.Fatalf("after the rebuild: catching_up %v, goal %v", st["catching_up"], st["goal"])
	}
}
