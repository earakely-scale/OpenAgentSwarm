package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

func fetched(t *testing.T, url string) (int, string, http.Header) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(raw), resp.Header
}

// caught has b take the whole log from where it reads, and the final checkpoint over it.
func caught(t *testing.T, b *Bridge) {
	t.Helper()
	if err := b.catchUp(context.Background()); err != nil {
		t.Fatal(err)
	}
	for try := 0; try < 200; try++ {
		if err := b.CheckCheckpoint(context.Background()); err != nil {
			t.Fatal(err)
		}
		if size, _ := b.finalCheckpoint(); size == b.EntryCount() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("no final checkpoint covers the whole log")
}

// copyOf serves member's copy and points new bridges of the rig at it. The host answers nothing from then on.
func (r *fastRig) copyOf(member *Bridge, wrap func(http.ResponseWriter, *http.Request, http.Handler)) {
	r.t.Helper()
	h := member.LogHandler()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if wrap != nil {
			wrap(w, req, h)
			return
		}
		h.ServeHTTP(w, req)
	}))
	r.t.Cleanup(srv.Close)
	r.wrap = func(w http.ResponseWriter, _ *http.Request, _ http.Handler) {
		http.Error(w, "switched off", http.StatusServiceUnavailable)
	}
	r.url = srv.URL + "/s/load"
}

// A member serves its copy in the host's own bytes, and with the host switched off a new bridge builds the same state
// from it, by a full replay and from a snapshot, and can serve it on in its turn.
func TestReadingFromAMember(t *testing.T) {
	if testing.Short() {
		t.Skip("generates a long log")
	}
	r := newFastRig(t, 3000, nil)
	member := r.bridge("member", "")
	caught(t, member)
	if _, _, _, ok := member.FastStatus(); !ok {
		t.Fatal("the member didn't start from a snapshot")
	}
	copied := httptest.NewServer(member.LogHandler())
	defer copied.Close()
	if code, body, _ := fetched(t, copied.URL+"/s/load/snapshot"); code != http.StatusNotFound {
		t.Fatalf("a member that hasn't checked the history serves a snapshot: %d %.80s", code, body)
	}
	waitVerified(t, member)
	size, _ := member.finalCheckpoint()
	for _, path := range []string{"/checkpoint", "/entries", "/entries?from=2990", "/entries?from=17&limit=3", "/entries?limit=2000",
		"/entries?from=9000000", "/proof?from=5&to=2000", "/tile/0/000", "/tile/0/003", "/tile/1/000.p/11",
		"/tile/entries/002", fmt.Sprintf("/tile/entries/%03d.p/%d", size/256, size%256), "/snapshot"} {
		hc, hb, hh := fetched(t, r.url+path)
		cc, cb, ch := fetched(t, copied.URL+"/s/load"+path)
		if path == "/entries?from=9000000" {
			hb, cb = strings.Replace(hb, "null", "[]", 1), strings.Replace(cb, "null", "[]", 1)
		}
		if hc != http.StatusOK || cc != hc || cb != hb || ch.Get("Content-Type") != hh.Get("Content-Type") ||
			ch.Get("OAS-Log-Size") != hh.Get("OAS-Log-Size") {
			t.Errorf("%s: the host says %d %.120q, the member %d %.120q", path, hc, hb, cc, cb)
		}
	}
	if n := len(member.TickMaps()); n != 1 {
		t.Fatalf("a member that serves nothing keeps %d snapshots", n)
	}
	for _, path := range []string{"/tile/0/900", "/tile/2/000", "/tile/0/x072/x057/x594/x037/x927/936", "/tile/x", "/proof?from=0&to=5",
		"/proof?from=5&to=90000", "/snapshot?tick=1", "/events", "/files/00"} {
		if code, body, _ := fetched(t, copied.URL+"/s/load"+path); code == http.StatusOK {
			t.Errorf("%s: %.80q", path, body)
		}
	}
	if code, _, _ := fetched(t, copied.URL+"/s/other/checkpoint"); code != http.StatusNotFound {
		t.Errorf("another swarm's checkpoint: %d", code)
	}
	if resp, err := http.Post(copied.URL+"/s/load/entries", "", nil); err != nil || resp.StatusCode == http.StatusOK {
		t.Errorf("a copy takes a write: %v %v", resp, err)
	}

	r.copyOf(member, nil)
	want := member.st.Root()
	for _, fast := range []string{"off", ""} {
		b := r.bridge("newcomer", fast)
		caught(t, b)
		if _, _, _, ok := b.FastStatus(); ok != (fast == "") {
			t.Fatalf("fast %q: from a snapshot: %t", fast, ok)
		} else if ok {
			waitVerified(t, b)
		}
		if b.EntryCount() != member.EntryCount() || b.st.Root() != want || len(b.openAlarmsLocked()) != 0 {
			t.Fatalf("fast %q: %d entries at %s, not %d at %s; alarms %v", fast, b.EntryCount(), b.st.Root(),
				member.EntryCount(), want, b.openAlarmsLocked())
		}
		r.copyOf(b, nil)
	}
}

// A fast-started bridge that serves its copy keeps as many snapshots as a host once it has checked the history.
func TestKeptTicksSurviveTheCheckOfTheHistory(t *testing.T) {
	if testing.Short() {
		t.Skip("generates a long log")
	}
	r := newFastRig(t, 3000, nil)
	b := r.bridge("member", "")
	b.KeepTicks(state.KeptTicks)
	caught(t, b)
	waitVerified(t, b)
	if n := len(b.TickMaps()); n != state.KeptTicks {
		t.Fatalf("it keeps %d", n)
	}
}

// Entries the witnesses haven't vouched for stay with the member, and a reader that isn't one of a password swarm's
// members gets nothing but the checkpoint and its proofs.
func TestWhatAMemberServes(t *testing.T) {
	r := newFastRig(t, 400, nil)
	b := r.bridge("member", "off")
	caught(t, b)
	size, _ := b.finalCheckpoint()
	r.wrap = func(w http.ResponseWriter, req *http.Request, next http.Handler) {
		if strings.HasSuffix(req.URL.Path, "/checkpoint") {
			http.Error(w, "none", http.StatusServiceUnavailable)
			return
		}
		next.ServeHTTP(w, req)
	}
	if _, err := b.Send(context.Background(), map[string]any{"oas": "member.join", "harness": "none"}, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	if err := b.catchUp(context.Background()); err != nil {
		t.Fatal(err)
	}
	if b.EntryCount() != size+1 {
		t.Fatalf("%d entries, not %d", b.EntryCount(), size+1)
	}
	srv := httptest.NewServer(b.LogHandler())
	defer srv.Close()
	_, body, h := fetched(t, srv.URL+"/s/load/entries?from=390")
	var page []host.Entry
	if err := json.Unmarshal([]byte(body), &page); err != nil {
		t.Fatal(err)
	}
	if int64(len(page)) != size-390 || h.Get("OAS-Log-Size") != fmt.Sprint(size) {
		t.Errorf("%d entries from 390 on, of a log of %s; the checkpoint covers %d", len(page), h.Get("OAS-Log-Size"), size)
	}
	for _, path := range []string{fmt.Sprintf("/proof?from=5&to=%d", size+1),
		fmt.Sprintf("/tile/0/%03d.p/%d", size/256, size%256+1), fmt.Sprintf("/tile/entries/%03d.p/%d", size/256, size%256+1)} {
		if code, _, _ := fetched(t, srv.URL+"/s/load"+path); code == http.StatusOK {
			t.Errorf("%s is past the checkpoint", path)
		}
	}
	b.mu.Lock()
	b.st.Join.Mode = "password"
	b.mu.Unlock()
	for path, want := range map[string]int{"/entries": 401, "/snapshot": 401, "/checkpoint": 200, "/proof?from=5&to=9": 200} {
		if code, _, _ := fetched(t, srv.URL+"/s/load"+path); code != want {
			t.Errorf("%s: %d, not %d", path, code, want)
		}
	}
	b.mu.Lock()
	b.st.Join.Mode = "open"
	cp := *b.cp
	cp.Size += 5 // an exit cut the replica back after the size was read
	b.cp = &cp
	b.mu.Unlock()
	for path, want := range map[string]int{"/entries?from=390": 500, "/proof?from=0&to=5": 400} {
		if code, body, _ := fetched(t, srv.URL+"/s/load"+path); code != want {
			t.Errorf("%s: %d %.80q, not %d", path, code, body, want)
		}
	}
	b.mu.Lock()
	b.cp, b.cpRaw = nil, ""
	b.mu.Unlock()
	if code, _, _ := fetched(t, srv.URL+"/s/load/checkpoint"); code != http.StatusNotFound {
		t.Errorf("no checkpoint yet: %d", code)
	}
}

// Nothing in a copy is taken on trust: a changed, left out or added entry, or a checkpoint of fewer witnesses, never
// gets a reader to a state the log doesn't give.
func TestACopyThatLies(t *testing.T) {
	r := newFastRig(t, 400, nil)
	member := r.bridge("member", "off")
	caught(t, member)
	n, want := member.EntryCount(), member.st.Root()
	change := func(f func([]host.Entry) []host.Entry) func(http.ResponseWriter, *http.Request, http.Handler) {
		return func(w http.ResponseWriter, req *http.Request, next http.Handler) {
			rec := httptest.NewRecorder()
			next.ServeHTTP(rec, req)
			var page []host.Entry
			if !strings.HasSuffix(req.URL.Path, "/entries") || json.Unmarshal(rec.Body.Bytes(), &page) != nil {
				w.WriteHeader(rec.Code)
				w.Write(rec.Body.Bytes())
				return
			}
			host.WriteEntries(w, f(page))
		}
	}
	for name, f := range map[string]func([]host.Entry) []host.Entry{
		"changed": func(p []host.Entry) []host.Entry {
			if len(p) > 100 {
				p[100].Message = json.RawMessage(strings.Replace(string(p[100].Message), `"role":"ROLE_USER"`, `"role":"ROLE_AGENT"`, 1))
			}
			return p
		},
		"left out": func(p []host.Entry) []host.Entry {
			if len(p) > 100 {
				return append(p[:100:100], p[101:]...)
			}
			return p
		},
		"repeated": func(p []host.Entry) []host.Entry {
			if len(p) > 100 {
				p[100].ID, p[100].Message = p[99].ID, p[99].Message
			}
			return p
		},
	} {
		r.copyOf(member, change(f))
		b := r.bridge("reader", "off")
		err := b.catchUp(context.Background())
		if err == nil {
			err = b.CheckCheckpoint(context.Background())
		}
		if size, _ := b.finalCheckpoint(); err == nil || size != 0 {
			t.Errorf("%s: the reader took it: %d entries, final up to %d, %v", name, b.EntryCount(), size, err)
		}
	}
	r.copyOf(member, func(w http.ResponseWriter, req *http.Request, next http.Handler) {
		rec := httptest.NewRecorder()
		next.ServeHTTP(rec, req)
		body := rec.Body.String()
		if strings.HasSuffix(req.URL.Path, "/checkpoint") {
			var kept []string
			for _, l := range strings.Split(body, "\n") {
				if !strings.Contains(l, "witness.example") {
					kept = append(kept, l)
				}
			}
			body = strings.Join(kept, "\n")
		}
		io.WriteString(w, body)
	})
	b := r.bridge("reader", "off")
	if err := b.catchUp(context.Background()); err != nil {
		t.Fatal(err)
	}
	b.CheckCheckpoint(context.Background())
	if size, _ := b.finalCheckpoint(); size != 0 || b.EntryCount() != n || b.st.Root() != want {
		t.Errorf("without the witness: final up to %d, %d entries", size, b.EntryCount())
	}
}

// A member killed in the middle of writing entries starts again, with the host switched off, from every whole entry on
// its disk, at the root the log has there, and takes the rest from another member's copy.
func TestAMemberKilledWhileItWrites(t *testing.T) {
	r := newFastRig(t, 400, nil)
	whole := r.bridge("whole", "off")
	caught(t, whole)
	raw, err := os.ReadFile(filepath.Join(whole.Dir, "entries.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	r.copyOf(whole, nil)
	lines := strings.SplitAfter(strings.TrimSuffix(string(raw), "\n"), "\n")
	before := len(strings.Join(lines[:390], ""))
	for _, cut := range []int{0, 1, len(lines[0]) - 1, before, before + 1, before + len(lines[390]) - 1,
		before + len(lines[390]), len(raw) - 1, len(raw)} {
		b := r.bridge("killed", "off")
		dir := b.Dir
		b.Close()
		if err := os.WriteFile(filepath.Join(dir, "entries.jsonl"), raw[:cut], 0o600); err != nil {
			t.Fatal(err)
		}
		b, err := Open(dir)
		if err != nil {
			t.Fatalf("cut at %d: %v", cut, err)
		}
		if got, want := b.EntryCount(), int64(strings.Count(string(raw[:cut]), "\n")); got != want {
			t.Errorf("cut at %d: %d entries are left of %d whole ones", cut, got, want)
		}
		if n := b.EntryCount(); n > 0 {
			got, _ := b.tree.Root(n)
			if want, _ := whole.tree.Root(n); got != want {
				t.Errorf("cut at %d: another root at %d entries", cut, n)
			}
		}
		caught(t, b)
		if b.st.Root() != whole.st.Root() {
			t.Errorf("cut at %d: %s, not %s", cut, b.st.Root(), whole.st.Root())
		}
		if now, _ := os.ReadFile(filepath.Join(dir, "entries.jsonl")); string(now) != string(raw) {
			t.Errorf("cut at %d: its file differs from the other's", cut)
		}
		b.Close()
	}
}

func TestWhereACopyIsServed(t *testing.T) {
	b := &Bridge{}
	if ln, err := b.listenLog(); ln != nil || err != nil {
		t.Fatalf("unasked: %v %v", ln, err)
	}
	for _, addr := range []string{"127.0.0.1", ":7070", "0.0.0.0:0", "localhost:0", "[::]:0"} {
		b.cfg.ServeLog = addr
		if ln, err := b.listenLog(); err == nil {
			ln.Close()
			t.Errorf("%s is taken", addr)
		}
	}
	b.cfg.ServeLog = "127.0.0.1:0"
	ln, err := b.listenLog()
	if err != nil {
		t.Fatal(err)
	}
	ln.Close()
}

// A copy is at its swarm's address, whatever the config calls the swarm, and nowhere else.
func TestACopyIsAtItsSwarmsAddress(t *testing.T) {
	b := &Bridge{}
	srv := httptest.NewServer(b.LogHandler())
	defer srv.Close()
	for _, handle := range []string{"", "another name", "{"} {
		b.cfg.Handle = handle
		b.LogHandler()
	}
	for _, at := range []string{"load", "moved"} {
		b.SetSwarmURL("https://host.example/s/" + at)
		for path, want := range map[string]string{"/s/" + at + "/checkpoint": "no final checkpoint", "/s/other/checkpoint": "404 page",
			"/s//checkpoint": "404 page", "/checkpoint": "404 page"} {
			if _, body, _ := fetched(t, srv.URL+path); !strings.Contains(body, want) {
				t.Errorf("%s at %s: %q", path, at, body)
			}
		}
	}
}

// A running bridge serves its copy where its config says, and one whose address is taken goes on without.
func TestABridgeServesItsCopy(t *testing.T) {
	r := newFastRig(t, 400, nil)
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := free.Addr().String()
	free.Close()
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	defer wg.Wait()
	defer cancel()
	start := func() *Bridge {
		b := r.bridge("member", "off")
		b.cfg.ServeLog, b.CheckpointEvery = addr, 50*time.Millisecond
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := b.Serve(ctx); err != nil {
				t.Errorf("serve: %v", err)
			}
		}()
		for try := 0; try < 200; try++ {
			if size, _ := b.finalCheckpoint(); size > 0 {
				return b
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("the bridge doesn't follow its host")
		return nil
	}
	first := start()
	_, want := first.finalCheckpoint()
	if code, got, _ := fetched(t, "http://"+addr+"/s/load/checkpoint"); code != http.StatusOK || got != want {
		t.Fatalf("%d %q", code, got)
	}
	start()
	cancel()
	wg.Wait()
	if resp, err := http.Get("http://" + addr + "/s/load/checkpoint"); err == nil {
		resp.Body.Close()
		t.Error("the copy is still served after the bridge stopped")
	}
}
