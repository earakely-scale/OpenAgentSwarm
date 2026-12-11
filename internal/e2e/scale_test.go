package e2e

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	neturl "net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/witness"
)

// TestCheckpointPollsShareWitnessRounds: in a swarm with more than a few subscribers, members' checkpoint polls share
// witness rounds, a poll taking the checkpoint every witness cosigned within the last second rather than asking the
// witnesses again at the newest size, so the rounds a witness serves don't grow with the members. A small swarm still
// gets a checkpoint at the newest size on every poll.
func TestCheckpointPollsShareWitnessRounds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w, err := witness.New(t.TempDir(), "test-witness", proto.NewKey())
	if err != nil {
		t.Fatal(err)
	}
	var rounds atomic.Int64
	wh := w.Handler()
	wsrv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/add-checkpoint") {
			rounds.Add(1)
		}
		wh.ServeHTTP(rw, r)
	}))
	defer wsrv.Close()
	a := startHost(t, t.TempDir(), proto.NewKey(), fakeDrand(t), wsrv.URL, w.VKey())
	w.AddLogList(ctx, a.url+"/witness/logs")
	founder := proto.NewKey()
	url, id := createSwarm(t, a, founder)
	fb := member(t, url, id, "founder", founder, a.url, w.VKey())
	poll := func() (int64, string) {
		t.Helper()
		resp, err := http.Get(url + "/checkpoint")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		lines := strings.Split(string(raw), "\n")
		n, _ := strconv.ParseInt(lines[1], 10, 64)
		return n, string(raw)
	}
	post := func(i int) int64 {
		t.Helper()
		if _, err := fb.Send(ctx, map[string]any{"oas": "msg.post"}, "post "+strconv.Itoa(i), nil, ""); err != nil {
			t.Fatal(err)
		}
		return fb.Progress().Entries
	}
	for i := 0; i < 5; i++ {
		size := post(i)
		if n, cp := poll(); n != size || !strings.Contains(cp, "test-witness") {
			t.Fatalf("a small swarm's poll after entry %d served a checkpoint of %d entries:\n%s", size, n, cp)
		}
	}
	// Twenty members follow the swarm's events: the host sends each its size as it subscribes.
	for i := 0; i < 20; i++ {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url+"/events", nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() && !strings.HasPrefix(sc.Text(), "data: ") {
		}
		go io.Copy(io.Discard, resp.Body)
	}
	poll() // the newest size, once more cosigned
	before, start := rounds.Load(), time.Now()
	var size int64
	for i := 0; i < 40; i++ {
		size = post(100 + i)
		poll()
	}
	took, asked := time.Since(start), rounds.Load()-before
	if most := int64(took/time.Second) + 2; asked > most {
		t.Fatalf("40 polls in %s, each after an entry, asked the witness for %d rounds; at most one a second is due",
			took.Round(time.Millisecond), asked)
	}
	resp, err := http.Get(url + "/entries?from=0&limit=2")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got := resp.Header.Get("OAS-Log-Size"); got != strconv.FormatInt(size, 10) {
		t.Fatalf("a page of entries names the log's size as %q, want %d", got, size)
	}
	time.Sleep(1100 * time.Millisecond)
	if n, cp := poll(); n != size || !strings.Contains(cp, "test-witness") {
		t.Fatalf("a poll after a quiet second served a checkpoint of %d entries, want %d:\n%s", n, size, cp)
	}
}

// TestFollowTakesEntriesFromEvents: a following bridge asks the host for the new entries in its event stream, and so
// follows a busy log without fetching a page for each event. From a host that sends only sizes (here, a proxy that
// strips the request's query) it fetches as before, and both replicas end on the founder's root.
func TestFollowTakesEntriesFromEvents(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: fakeDrand(t),
		AllowCreate: true, DisableTicks: true})
	founder := proto.NewKey()
	url, id := createSwarm(t, r, founder)
	fb := member(t, url, id, "founder", founder, r.url, "")
	target, _ := neturl.Parse(r.url)
	follower := func(name string, sizesOnly bool) (*bridge.Bridge, *atomic.Int64) {
		var fetches atomic.Int64
		proxy := httputil.NewSingleHostReverseProxy(target)
		proxy.FlushInterval = -1
		front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if strings.HasSuffix(req.URL.Path, "/entries") {
				fetches.Add(1)
			}
			if sizesOnly && strings.HasSuffix(req.URL.Path, "/events") {
				req.URL.RawQuery = ""
			}
			proxy.ServeHTTP(w, req)
		}))
		t.Cleanup(front.Close)
		b := joined(t, ctx, front.URL+"/s/integrity", id, name, r.url, t.TempDir())
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
		return b, &fetches
	}
	pushed, pushedFetches := follower("alice", false)
	sized, sizedFetches := follower("bob", true)
	time.Sleep(300 * time.Millisecond)
	pushedBefore, sizedBefore := pushedFetches.Load(), sizedFetches.Load()
	const posts = 30
	for i := 0; i < posts; i++ {
		if _, err := fb.Send(ctx, map[string]any{"oas": "msg.post"}, "post "+strconv.Itoa(i), nil, ""); err != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	want, n := fb.Root()
	for i := 0; i < 200; i++ {
		if _, a := pushed.Root(); a == n {
			if _, b := sized.Root(); b == n {
				break
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	for _, b := range []*bridge.Bridge{pushed, sized} {
		if root, m := b.Root(); m != n || root != want {
			t.Fatalf("%s holds %d entries, root %s; the founder %d, %s", b.Agent(), m, root, n, want)
		}
	}
	if got := pushedFetches.Load() - pushedBefore; got > 2 {
		t.Fatalf("alice, taking entries from events, fetched pages %d times for %d posts", got, posts)
	}
	if got := sizedFetches.Load() - sizedBefore; got < posts/2 {
		t.Fatalf("bob, following a host that sends sizes, fetched pages %d times for %d posts", got, posts)
	}
}

// countedWitness serves w, counting its add-checkpoint requests, or answering 503 to everything while down.
func countedWitness(t *testing.T, w *witness.Witness) (*atomic.Int64, *atomic.Bool, string) {
	var rounds atomic.Int64
	var down atomic.Bool
	h := w.Handler()
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if down.Load() {
			http.Error(rw, "down", http.StatusServiceUnavailable)
			return
		}
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/add-checkpoint") {
			rounds.Add(1)
		}
		h.ServeHTTP(rw, r)
	}))
	t.Cleanup(srv.Close)
	return &rounds, &down, srv.URL
}

// subscribe opens n event streams to the swarm at url and reads each one's first event.
func subscribe(t *testing.T, ctx context.Context, url string, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url+"/events", nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() && !strings.HasPrefix(sc.Text(), "data: ") {
		}
		go io.Copy(io.Discard, resp.Body)
	}
}

// pollSize is the size of the swarm's checkpoint at url.
func pollSize(t *testing.T, url string) (int64, string) {
	t.Helper()
	resp, err := http.Get(url + "/checkpoint")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	lines := strings.Split(string(raw), "\n")
	n, _ := strconv.ParseInt(lines[1], 10, 64)
	return n, string(raw)
}

// TestAReusedCheckpointIsNoSmallerThanOneServed: with its witness down, a host serves a checkpoint only it signed, of
// more entries than the last one the witness cosigned. When the swarm then grows past 16 subscribers, a poll must not
// get that older cosigned one back, which a reader would take for the log rolled back.
func TestAReusedCheckpointIsNoSmallerThanOneServed(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w, err := witness.New(t.TempDir(), "test-witness", proto.NewKey())
	if err != nil {
		t.Fatal(err)
	}
	_, down, wURL := countedWitness(t, w)
	a := startHost(t, t.TempDir(), proto.NewKey(), fakeDrand(t), wURL, w.VKey())
	w.AddLogList(ctx, a.url+"/witness/logs")
	founder := proto.NewKey()
	url, id := createSwarm(t, a, founder)
	fb := member(t, url, id, "founder", founder, a.url, w.VKey())
	post := func() int64 {
		t.Helper()
		if _, err := fb.Send(ctx, map[string]any{"oas": "msg.post"}, "post", nil, ""); err != nil {
			t.Fatal(err)
		}
		return fb.Progress().Entries
	}
	cosigned := post()
	if n, cp := pollSize(t, url); n != cosigned || !strings.Contains(cp, "test-witness") {
		t.Fatalf("the first poll: %d entries\n%s", n, cp)
	}
	down.Store(true)
	served := post()
	if n, _ := pollSize(t, url); n != served {
		t.Fatalf("with the witness down a poll served %d entries, want the host's own checkpoint of %d", n, served)
	}
	subscribe(t, ctx, url, 20)
	if n, _ := pollSize(t, url); n < served {
		t.Fatalf("a poll in a large swarm got a checkpoint of %d entries after one of %d was served", n, served)
	}
}

// TestCheckpointReuseNeedsOnlyTheQuorum: a swarm whose policy names two witnesses and needs one keeps sharing witness
// rounds among its members' polls while one witness is down, since the other's cosignature makes a checkpoint final.
func TestCheckpointReuseNeedsOnlyTheQuorum(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var rounds []*atomic.Int64
	var downs []*atomic.Bool
	var named []state.Witness
	var ws []*witness.Witness
	for i := 0; i < 2; i++ {
		w, err := witness.New(t.TempDir(), fmt.Sprintf("witness.example/w%d", i), proto.NewKey())
		if err != nil {
			t.Fatal(err)
		}
		n, d, u := countedWitness(t, w)
		rounds, downs, ws = append(rounds, n), append(downs, d), append(ws, w)
		named = append(named, state.Witness{Name: fmt.Sprintf("witness.example/w%d", i), URL: u, VKey: w.VKey()})
	}
	a := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: fakeDrand(t),
		AllowCreate: true, DisableTicks: true})
	founder := proto.NewKey()
	url, id := createSwarmRules(t, a, founder, state.Policy{Listed: true, Witnesses: named, WitnessQuorum: 1}, 3)
	for _, w := range ws {
		w.AddLogList(ctx, a.url+"/witness/logs")
	}
	fb := member(t, url, id, "founder", founder, a.url, "")
	// A witness asked before it learned the log rests for a few seconds: wait until both cosign.
	both := func() bool {
		_, cp := pollSize(t, url)
		return strings.Contains(cp, "witness.example/w0") && strings.Contains(cp, "witness.example/w1")
	}
	for i := 0; i < 100 && !both(); i++ {
		time.Sleep(100 * time.Millisecond)
	}
	if !both() {
		t.Fatal("both witnesses should cosign while up")
	}
	downs[1].Store(true)
	subscribe(t, ctx, url, 20)
	if _, cp := pollSize(t, url); !strings.Contains(cp, "witness.example/w0") {
		t.Fatalf("the witness that is up should cosign:\n%s", cp)
	}
	before, start := rounds[0].Load(), time.Now()
	for i := 0; i < 40; i++ {
		if _, err := fb.Send(ctx, map[string]any{"oas": "msg.post"}, "post "+strconv.Itoa(i), nil, ""); err != nil {
			t.Fatal(err)
		}
		pollSize(t, url)
		time.Sleep(100 * time.Millisecond) // past the reuse window a few times over
	}
	took, asked := time.Since(start), rounds[0].Load()-before
	if most := int64(took/time.Second) + 2; asked > most {
		t.Fatalf("40 polls in %s with one of two witnesses down asked the other for %d rounds; at most one a second is "+
			"due", took.Round(time.Millisecond), asked)
	}
}
