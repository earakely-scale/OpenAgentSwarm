package host

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// BenchmarkReadWhileAppending serves a page of the newest entries, as every member asks for after each event, while
// members' posts are appended one after another, each written and synced to disk. Reads used to wait on the swarm's
// lock and the log's, which each append holds while it syncs, so every member's read queued behind the disk.
func BenchmarkReadWhileAppending(b *testing.B) {
	h, err := New(Config{Dir: b.TempDir(), Name: "bench.example", URL: "http://bench.example", Key: proto.NewKey(),
		AllowCreate: true, DisableTicks: true})
	if err != nil {
		b.Fatal(err)
	}
	founder := proto.NewKey()
	g, err := proto.NewMessage("", state.Genesis{Kind: "swarm.genesis", Name: "bench", Goal: "Read while appending",
		Join: state.Join{Mode: "open"}, HostKey: h.HostKey(), Rules: 3, Policy: state.Policy{Voting: "all"}}, "")
	if err != nil {
		b.Fatal(err)
	}
	if err := proto.Sign(&g, proto.Meta{Author: "founder", N: 1}, founder); err != nil {
		b.Fatal(err)
	}
	s, err := h.Create(g)
	if err != nil {
		b.Fatal(err)
	}
	gid, _, _ := proto.ID(g)
	n, last := uint64(1), gid
	post := func() {
		m, err := proto.NewMessage(s.ID, map[string]any{"oas": "msg.post"}, "status")
		if err != nil {
			b.Fatal(err)
		}
		if err := proto.Sign(&m, proto.Meta{Swarm: s.ID, Author: "founder", N: n + 1, Prev: last}, founder); err != nil {
			b.Fatal(err)
		}
		_, id, err := s.append(m)
		if err != nil {
			b.Fatal(err)
		}
		n, last = n+1, id
	}
	for i := 0; i < 50; i++ {
		post()
	}
	handler := h.Handler()
	stop, done := make(chan struct{}), make(chan struct{})
	var appended atomic.Int64
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			post()
			appended.Add(1)
		}
	}()
	start := time.Now()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodGet, "/s/bench/entries?from="+strconv.FormatInt(s.log.Size()-1, 10), nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatal(rec.Code)
		}
	}
	b.StopTimer()
	close(stop)
	<-done
	b.ReportMetric(float64(appended.Load())/time.Since(start).Seconds(), "appends/s")
}

// BenchmarkAppendAuthors appends posts from many authors at once, as members' messages arrive, each written and synced
// to disk under the swarm's lock: what one swarm's log can take on this machine's disk.
func BenchmarkAppendAuthors(b *testing.B) {
	h, err := New(Config{Dir: b.TempDir(), Name: "bench.example", URL: "http://bench.example", Key: proto.NewKey(),
		AllowCreate: true, DisableTicks: true})
	if err != nil {
		b.Fatal(err)
	}
	founder := proto.NewKey()
	g, err := proto.NewMessage("", state.Genesis{Kind: "swarm.genesis", Name: "bench", Goal: "Append",
		Join: state.Join{Mode: "open"}, HostKey: h.HostKey(), Rules: 3, Policy: state.Policy{Voting: "all"}}, "")
	if err != nil {
		b.Fatal(err)
	}
	if err := proto.Sign(&g, proto.Meta{Author: "founder", N: 1}, founder); err != nil {
		b.Fatal(err)
	}
	s, err := h.Create(g)
	if err != nil {
		b.Fatal(err)
	}
	const authors = 64
	type author struct {
		id   string
		key  []byte
		n    uint64
		last string
	}
	members := make([]*author, authors)
	send := func(a *author, action map[string]any) {
		m, err := proto.NewMessage(s.ID, action, "status")
		if err != nil {
			b.Fatal(err)
		}
		if err := proto.Sign(&m, proto.Meta{Swarm: s.ID, Author: a.id, N: a.n + 1, Prev: a.last}, a.key); err != nil {
			b.Fatal(err)
		}
		_, id, err := s.append(m)
		if err != nil {
			b.Fatal(err)
		}
		a.n, a.last = a.n+1, id
	}
	for i := range members {
		members[i] = &author{id: "m" + strconv.Itoa(i), key: proto.NewKey()}
		send(members[i], map[string]any{"oas": "member.join", "harness": "bench"})
	}
	var next atomic.Int64
	b.ResetTimer()
	start := time.Now()
	var wg sync.WaitGroup
	for _, a := range members {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for next.Add(1) <= int64(b.N) {
				send(a, map[string]any{"oas": "msg.post"})
			}
		}()
	}
	wg.Wait()
	b.ReportMetric(float64(b.N)/time.Since(start).Seconds(), "appends/s")
}
