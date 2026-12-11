package bridge

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// pageHost serves a log's entries and a checkpoint, as a host does, and counts the pages asked for that would bring
// entries from past on.
type pageHost struct {
	log   atomic.Pointer[[]host.Entry]
	past  int64
	asked atomic.Int64
	note  atomic.Pointer[[]byte]
}

func (h *pageHost) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case strings.HasSuffix(r.URL.Path, "/entries"):
		from, _ := strconv.ParseInt(r.URL.Query().Get("from"), 10, 64)
		out, entries := []host.Entry{}, *h.log.Load()
		if from < int64(len(entries)) {
			out = entries[from:]
			if from >= h.past {
				h.asked.Add(1)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		enc := json.NewEncoder(w)
		enc.SetEscapeHTML(false) // entries carry exact bytes
		enc.Encode(out)
	case strings.HasSuffix(r.URL.Path, "/checkpoint") && h.note.Load() != nil:
		w.Write(*h.note.Load())
	default:
		http.NotFound(w, r)
	}
}

// TestAnExitsCutTakesOnlyTheNewHostsLog has an exit take a replica back to its base and the bridge lose the CPU right
// after (faultCutPause), while a catch-up starts, as the follow loop's does on an event or the checkpoint loop's on a
// checkpoint, and the host left still serves its log past the base, as a committee member whose term froze does until
// its copy follows on. The catch-up used to run before the membership followed the new host, read the old host's
// address and put its log back past the base: in a soak the copy of the host whose term froze then found every
// checkpoint of the exit's host a FORK and its entries against the rules, followed no later tenure and never took its
// turn again. A host that signs two checkpoints of one size is still a fork.
func TestAnExitsCutTakesOnlyTheNewHostsLog(t *testing.T) {
	const base = 250
	path, g := genLog(t, 400, 0.5)
	log := readLog(t, path)
	b, err := Open(loadMembership(t, path, g, 400))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	left, next := &pageHost{past: base}, &pageHost{}
	served := func(h *pageHost, n int) { s := log[:n]; h.log.Store(&s) }
	served(left, len(log))
	served(next, base)
	leftSrv, nextSrv := httptest.NewServer(left), httptest.NewServer(next)
	defer leftSrv.Close()
	defer nextSrv.Close()
	b.SetSwarmURL(leftSrv.URL + "/s/load")
	signer, err := tlog.NewSigner("next-host", proto.NewKey())
	if err != nil {
		t.Fatal(err)
	}
	cert := ExitCert{Statement: state.ExitStatement{Swarm: g.st.SwarmID, Tenure: 1, BaseSize: base}}

	// The bridge loses the CPU once the replica is cut back, and a catch-up starts meanwhile.
	paused, resume := make(chan struct{}), make(chan struct{})
	saved := faultCutPause
	faultCutPause = func(string) { close(paused); <-resume }
	defer func() { faultCutPause = saved }()
	cut, caught := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(cut)
		b.sendMu.Lock()
		defer b.sendMu.Unlock()
		b.repointTo(cert, nextSrv.URL+"/s/load", "did:key:next-host", signer.VKey, "")
	}()
	<-paused
	go func() { defer close(caught); b.catchUp(context.Background()) }()
	select {
	case <-caught: // it ran during the pause: from the host left, which still served the replica's address
	case <-time.After(300 * time.Millisecond): // it waits for the cut to follow the new host
	}
	close(resume)
	<-cut
	<-caught
	if n, asked := b.EntryCount(), left.asked.Load(); n != base || asked != 0 {
		t.Fatalf("after the cut the replica holds %d entries, want %d; the host left was asked for its log past the "+
			"base %d times", n, base, asked)
	}

	// The new host logs on and signs its log; a second checkpoint of the same size with another root is a fork.
	served(next, 300)
	if err := b.catchUp(context.Background()); err != nil || b.EntryCount() != 300 {
		t.Fatalf("caught up with the new host to %d entries: %v", b.EntryCount(), err)
	}
	var honest, other tlog.Tree
	for i, e := range log[:300] {
		honest.Add(tlog.LeafFor(e.Message))
		if i == 280 {
			other.Add(tlog.LeafFor([]byte("another entry 280")))
		} else {
			other.Add(tlog.LeafFor(e.Message))
		}
	}
	sign := func(tree *tlog.Tree) {
		t.Helper()
		root, err := tree.Root(300)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := signer.Checkpoint("next-host/s/"+g.st.SwarmID+"/1", 300, root)
		if err != nil {
			t.Fatal(err)
		}
		next.note.Store(&raw)
	}
	sign(&honest)
	if err := b.CheckCheckpoint(context.Background()); err != nil || hasAlarm(b, "FORK") {
		t.Fatalf("the new host's checkpoint of its log: %v; alarms %v", err, b.alarms)
	}
	sign(&other)
	if err := b.CheckCheckpoint(context.Background()); err == nil || !hasAlarm(b, "FORK: the host signed size 300") {
		t.Fatalf("a second checkpoint of size 300 with another root: %v; alarms %v", err, b.alarms)
	}
}
