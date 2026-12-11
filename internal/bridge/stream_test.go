package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// TestAStreamFromAHostLeftEnds: an exit points a membership at the next host while its event stream from the host it
// left is still open. The old host's events must reach nothing: an entry past the base that the next host doesn't serve
// would join the new tenure's replica, and the old host's own entry below the replica's size would raise a FORK against
// the honest next host. The stream ends at its next event, and the replica holds what the next host serves.
func TestAStreamFromAHostLeftEnds(t *testing.T) {
	const base = 300
	path, g := genLog(t, 400, 0.5)
	log := readLog(t, path)
	b, err := Open(loadMembership(t, path, g, base))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	pushes := make(chan string, 4)
	subscribed := make(chan string, 4)
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/entries"):
			from, _ := strconv.Atoi(r.URL.Query().Get("from"))
			out := []host.Entry{}
			for i := from; i < base; i++ {
				out = append(out, log[i])
			}
			enc := json.NewEncoder(w)
			enc.SetEscapeHTML(false)
			enc.Encode(out)
		case strings.HasSuffix(r.URL.Path, "/events"):
			subscribed <- r.URL.RawQuery
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "event: size\ndata: %d\n\n", base)
			w.(http.Flusher).Flush()
			for {
				select {
				case ev := <-pushes:
					fmt.Fprint(w, ev)
					w.(http.Flusher).Flush()
				case <-r.Context().Done():
					return
				}
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer old.Close()
	next := &pageHost{}
	s := log[:320]
	next.log.Store(&s)
	nextSrv := httptest.NewServer(next)
	defer nextSrv.Close()

	b.SetSwarmURL(old.URL + "/s/load")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- b.followOnce(ctx) }()
	<-subscribed

	signer, err := tlog.NewSigner("next-host", proto.NewKey())
	if err != nil {
		t.Fatal(err)
	}
	cert := ExitCert{Statement: state.ExitStatement{Swarm: g.st.SwarmID, Tenure: 1, BaseSize: base}}
	b.sendMu.Lock()
	b.repointTo(cert, nextSrv.URL+"/s/load", "did:key:next-host", signer.VKey, "")
	b.sendMu.Unlock()
	if err := b.catchUp(ctx); err != nil {
		t.Fatal(err)
	}
	if n := b.EntryCount(); n != 320 {
		t.Fatalf("after the repoint the replica holds %d entries; the next host serves 320", n)
	}

	event := func(es ...host.Entry) string {
		var sb strings.Builder
		enc := json.NewEncoder(&sb)
		enc.SetEscapeHTML(false)
		enc.Encode(es)
		return "event: entries\ndata: " + strings.TrimSuffix(sb.String(), "\n") + "\n\n"
	}
	// The host left pushes the next index the replica lacks, which the next host doesn't serve, then its own entry
	// 305, another history past the base.
	pushes <- event(log[320])
	other := log[350]
	other.Index = 305
	pushes <- event(other)
	select {
	case err := <-done:
		if !errors.Is(err, errStaleStream) {
			t.Fatalf("the stream from the host left ended with %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Error("the stream from the host left didn't end")
	}
	b.mu.Lock()
	forked := b.forkSeen
	b.mu.Unlock()
	if b.EntryCount() != 320 || hasAlarm(b, "FORK") || forked {
		t.Fatalf("entries from the stream of the host the exit left reached the replica: holds %d, FORK alarm %v",
			b.EntryCount(), hasAlarm(b, "FORK"))
	}
}
