package host

import (
	"net/http"
	"net/http/httptest"
	"strconv"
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
