package index

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// memoEntries is how many memoized answers the code views' cache holds.
func memoEntries(x *Index) int {
	c := &x.code().cache
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, e := range c.items {
		if _, ok := e.Value.(*lruEntry).val.(*memoEntry); ok {
			n++
		}
	}
	return n
}

// unzipped is an answer's body as its reader takes it: gunzipped when it says it is gzipped.
func unzipped(t *testing.T, rec *httptest.ResponseRecorder) []byte {
	t.Helper()
	body := rec.Body.Bytes()
	if rec.Header().Get("Content-Encoding") != "gzip" {
		return body
	}
	zr, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestMemoBuildsOncePerChange reads each memoized route of a followed swarm many times, gzipped and not, and builds
// each answer once while nothing it is built from changes: then once more after a message is logged, the owners
// count moves or the index's own additions change, however many read at once. Reads the index can't answer keep
// nothing.
func TestMemoBuildsOncePerChange(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a swarm")
	}
	r, err := buildHTTPRig(t)
	if err != nil {
		t.Fatal(err)
	}
	x, m := r.x, r.x.memos()
	get := func(path string, gz bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		if gz {
			req.Header.Set("Accept-Encoding", "gzip, br")
		}
		rec := httptest.NewRecorder()
		r.h.ServeHTTP(rec, req)
		return rec
	}
	sw := "/v1/swarms/" + r.id
	u, _ := url.Parse(r.swarmURL)
	lookup := "/v1/lookup?host=" + url.QueryEscape(u.Host) + "&handle=" + url.QueryEscape(strings.TrimPrefix(u.Path, "/s/"))
	holds := sw + "/members/alice/holds"
	// The owners count and the code index of the rig's one change are done before a holdings answer stands still.
	if err := waitFor(30*time.Second, func() bool {
		var h Holds
		return json.Unmarshal(get(holds, false).Body.Bytes(), &h) == nil && len(h.Repos) == 1 && !h.Repos[0].Building &&
			h.Repos[0].Decls == "counted"
	}); err != nil {
		t.Fatalf("alice's holdings never settled: %v", err)
	}
	// read reads path 16 times at once, half of them gzipped: a gzipped answer with its gzipped length, each saying it
	// varies with Accept-Encoding. It says whether every answer is the same JSON: a tick the host logs among the
	// reads parts them, which only its caller, reading the swarm's version around them, can tell from a fault.
	read := func(path string) ([]byte, bool) {
		t.Helper()
		var recs [16]*httptest.ResponseRecorder
		var wg sync.WaitGroup
		for i := range recs {
			wg.Go(func() { recs[i] = get(path, i%2 == 1) })
		}
		wg.Wait()
		var body []byte
		same := true
		for i, rec := range recs {
			if rec.Code != http.StatusOK {
				t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
			}
			h := rec.Header()
			zipped := h.Get("Content-Encoding") == "gzip"
			if h.Get("Content-Length") != strconv.Itoa(rec.Body.Len()) || !slices.Contains(h.Values("Vary"), "Accept-Encoding") ||
				zipped && i%2 == 0 || !zipped && i%2 == 1 && rec.Body.Len() >= GzipMin {
				t.Fatalf("%s, read %d: headers %v for %d bytes", path, i, h, rec.Body.Len())
			}
			if got := unzipped(t, rec); body == nil {
				body = got
			} else if !bytes.Equal(got, body) {
				same = false
			}
		}
		return body, same
	}
	// readAll reads path twice over as read does, within one version of the swarm so that a tick the host logs
	// meanwhile doesn't count as a change: the first readers build the answer once at most, the second none. It says
	// how many builds all of it took, every try included.
	readAll := func(path string) (int64, []byte) {
		t.Helper()
		start := m.builds.Load()
		for range 50 {
			before, _, _ := x.swarmVersion(r.id)
			b0 := m.builds.Load()
			_, same1 := read(path)
			b1 := m.builds.Load()
			body, same2 := read(path)
			b2 := m.builds.Load()
			if after, _, _ := x.swarmVersion(r.id); before != after {
				continue
			}
			if !same1 || !same2 {
				t.Fatalf("%s: two answers differ, with nothing changed", path)
			}
			if b1-b0 > 1 || b2 != b1 {
				t.Fatalf("%s: %d builds for 16 readers at once, then %d for 16 more, with nothing changed", path, b1-b0, b2-b1)
			}
			return b2 - start, body
		}
		t.Fatal("the swarm never stood still")
		return 0, nil
	}

	for _, path := range []string{sw, holds, sw + "/timeline", sw + "/governance", sw + "/people", sw + "/federation",
		sw + "/repos/lib/map", sw + "/repos/lib/map?slim=1&ref=" + r.head} {
		readAll(path)
	}
	for range 50 {
		before, _, _ := x.swarmVersion(r.id)
		b := m.builds.Load()
		_, same1 := read(sw)
		_, same2 := read(lookup)
		if after, _, _ := x.swarmVersion(r.id); before == after {
			if !same1 || !same2 {
				t.Errorf("the swarm's view by its id and by its address: two answers differ, with nothing changed")
			}
			if n := m.builds.Load() - b; n > 1 {
				t.Errorf("the swarm's view by its id and by its address: %d builds", n)
			}
			break
		}
	}

	// A message logged: the swarm's view, timeline and governance are built again, holdings and maps not.
	var d, d2 Detail
	_, body := readAll(sw)
	json.Unmarshal(body, &d)
	timelineBuilt := func() int64 { n, _ := readAll(sw + "/timeline"); return n }
	timelineBuilt()
	var g, g2 Governance
	_, body = readAll(sw + "/governance")
	json.Unmarshal(body, &g)
	before, _, _ := x.swarmVersion(r.id)
	if _, err := r.founder.Send(context.Background(), map[string]any{"oas": "msg.post"}, "Kept answers move on.", nil, ""); err != nil {
		t.Fatal(err)
	}
	if err := waitFor(10*time.Second, func() bool {
		after, _, _ := x.swarmVersion(r.id)
		return after.scanned > before.scanned
	}); err != nil {
		t.Fatalf("the index never read the message: %v", err)
	}
	n, body := readAll(sw)
	json.Unmarshal(body, &d2)
	if n < 1 || d2.Messages <= d.Messages {
		t.Errorf("after a message: %d builds, %d messages then %d", n, d.Messages, d2.Messages)
	}
	if n := timelineBuilt(); n < 1 {
		t.Errorf("the timeline after a message: %d builds", n)
	}
	if n, body := readAll(sw + "/governance"); n < 1 || json.Unmarshal(body, &g2) != nil || g2.Entries <= g.Entries {
		t.Errorf("governance after a message: %d builds, %d entries read then %d", n, g.Entries, g2.Entries)
	}
	if n, _ := readAll(sw + "/people"); n < 1 {
		t.Errorf("people after a message: %d builds", n)
	}
	for _, path := range []string{sw + "/repos/lib/map", sw + "/repos/lib/map?slim=1&ref=" + r.head} {
		if n, _ := readAll(path); n != 0 {
			t.Errorf("%s after a message: %d builds, though its commit didn't change", path, n)
		}
	}

	// The owners count moves on: holdings are built again.
	readAll(holds)
	run := x.ownersRun(r.id, "lib")
	run.mu.Lock()
	run.gen++
	run.mu.Unlock()
	if n, _ := readAll(holds); n < 1 {
		t.Errorf("holdings after the owners count moved: %d builds", n)
	}

	// What the index adds to the replica changes, as a catalog entry or recent commits do.
	readAll(sw)
	x.mu.Lock()
	x.swarms[r.id].gen++
	x.mu.Unlock()
	if n, _ := readAll(sw); n < 1 {
		t.Errorf("the swarm's view after the index's own additions changed: %d builds", n)
	}

	// Reads of what the index doesn't have keep nothing, however many.
	kept, built := memoEntries(x), m.builds.Load()
	for i := range 50 {
		for _, p := range []string{fmt.Sprintf("/v1/swarms/oas1%052d", i), fmt.Sprintf("/v1/lookup?host=a&handle=h%d", i),
			fmt.Sprintf("%s/members/nobody%d/holds", sw, i), fmt.Sprintf("%s/repos/lib/map?ref=%040x", sw, i),
			fmt.Sprintf("%s/repos/nope%d/map", sw, i), fmt.Sprintf("/v1/swarms/oas1%052d/timeline", i),
			fmt.Sprintf("/v1/swarms/oas1%052d/governance", i), fmt.Sprintf("/v1/swarms/oas1%052d/people", i),
			fmt.Sprintf("/v1/swarms/oas1%052d/federation", i)} {
			if rec := get(p, true); rec.Code == http.StatusOK {
				t.Fatalf("%s: %d", p, rec.Code)
			}
		}
	}
	if memoEntries(x) != kept || m.builds.Load() != built {
		t.Errorf("made-up reads kept %d answers and built %d", memoEntries(x)-kept, m.builds.Load()-built)
	}
}

// TestMemoCoalescesMisses has sixteen readers miss one answer at once: one builds it, the rest wait for that build,
// and all send what it made. A reader at another version builds its own, and a failed build is kept by no one.
func TestMemoCoalescesMisses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		x := New(t.TempDir(), nil)
		release := make(chan struct{})
		var builds atomic.Int32
		answer := map[string]string{"text": strings.Repeat("an answer ", GzipMin)}
		got := make([]*memoEntry, 16)
		var wg sync.WaitGroup
		for i := range got {
			wg.Go(func() {
				e, err := x.memo("k", memoVersion{scanned: 7}, 0, func() (any, int, error) {
					builds.Add(1)
					<-release
					return answer, 5, nil
				})
				if err != nil {
					t.Error(err)
				}
				got[i] = e
			})
		}
		synctest.Wait()
		if n := builds.Load(); n != 1 {
			t.Fatalf("%d builds for readers who missed together", n)
		}
		close(release)
		wg.Wait()
		for _, e := range got {
			if e != got[0] {
				t.Fatal("readers of one build got different answers")
			}
		}
		raw, _ := json.Marshal(answer)
		if e := got[0]; !bytes.Equal(e.body, append(raw, '\n')) || e.gz == nil || e.age != 5 {
			t.Fatalf("the answer kept: %d bytes, gzipped %d, age %d", len(e.body), len(e.gz), e.age)
		}
		if e, _ := x.memo("k", memoVersion{scanned: 7}, 0, nil); e != got[0] {
			t.Fatal("a later read at the same version built again")
		}
		if e, _ := x.memo("k", memoVersion{scanned: 8}, 0, func() (any, int, error) { return answer, 5, nil }); e == got[0] {
			t.Fatal("a read after a change took the answer from before it")
		}
		bad := errors.New("no")
		for range 2 {
			if _, err := x.memo("f", memoVersion{}, 0, func() (any, int, error) { return nil, 0, bad }); err != bad {
				t.Fatalf("a failed build gave %v", err)
			}
		}
		if n := x.memos().builds.Load(); n != 4 {
			t.Fatalf("%d builds, not 4: a failed build was kept", n)
		}
	})
}

// TestMemoKeepsAnAnswerFreshAtMost builds an answer kept only so long once more after that long, with no change.
func TestMemoKeepsAnAnswerFreshAtMost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		x := New(t.TempDir(), nil)
		n := 0
		build := func() (any, int, error) { n++; return n, 5, nil }
		x.memo("k", memoVersion{}, memoFresh, build)
		time.Sleep(memoFresh - time.Millisecond)
		x.memo("k", memoVersion{}, memoFresh, build)
		if n != 1 {
			t.Fatalf("%d builds within memoFresh", n)
		}
		time.Sleep(time.Millisecond)
		if e, _ := x.memo("k", memoVersion{}, memoFresh, build); n != 2 || string(e.body) != "2\n" {
			t.Fatalf("%d builds after memoFresh, the answer %q", n, e.body)
		}
	})
}

// TestMemoCountsWithinTheCodeCachesBound fills the code views' cache with memoized answers and the code views' own:
// what it holds never passes codeCacheMax, and an answer past maxMemoEntry goes to its readers but stays nowhere.
func TestMemoCountsWithinTheCodeCachesBound(t *testing.T) {
	x := New(t.TempDir(), nil)
	c := x.code()
	for i := range 60 {
		big := strings.Repeat(strconv.Itoa(i), 3<<20)
		if _, err := x.memo("k"+strconv.Itoa(i), memoVersion{}, 0, func() (any, int, error) { return big, 5, nil }); err != nil {
			t.Fatal(err)
		}
		c.put("code"+strconv.Itoa(i), strings.Repeat("y", 1<<20))
		if held := c.cache.held(); held > codeCacheMax {
			t.Fatalf("after %d answers, the cache holds %d bytes, past %d", i+1, held, codeCacheMax)
		}
	}
	if n := memoEntries(x); n == 0 || n >= 60 {
		t.Fatalf("%d answers kept of 60, at most %d bytes", n, codeCacheMax)
	}
	huge := strings.Repeat("z", maxMemoEntry)
	e, err := x.memo("huge", memoVersion{}, 0, func() (any, int, error) { return huge, 5, nil })
	if err != nil || len(e.body) < maxMemoEntry {
		t.Fatalf("the huge answer: %v", err)
	}
	if _, ok := c.cache.get("memo\x00huge"); ok {
		t.Fatal("an answer past maxMemoEntry was kept")
	}
}
