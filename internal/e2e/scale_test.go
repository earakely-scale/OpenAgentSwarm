package e2e

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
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
