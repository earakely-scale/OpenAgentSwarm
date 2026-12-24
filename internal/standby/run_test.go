package standby

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// syncBuffer is a log's output that a test reads while the standby writes it.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// TestRunOpensACopyOnceItsLockIsFree: a copy whose bridge another holds when Run first opens it (a Run that hasn't
// stopped yet, another process on the folder) is opened on a later pass once that bridge lets go, and the standby
// follows and cosigns it. Run tried each copy once, so a copy it found held served nothing until a restart.
func TestRunOpensACopyOnceItsLockIsFree(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	drand := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"round":1000,"randomness":"00","signature":"00"}`)
	}))
	defer drand.Close()
	srv := httptest.NewUnstartedServer(nil)
	url := "http://" + srv.Listener.Addr().String()
	h, err := host.New(host.Config{Dir: t.TempDir(), Name: "host.example", URL: url, Key: proto.NewKey(),
		DrandURL: drand.URL, AllowCreate: true, DisableTicks: true})
	if err != nil {
		t.Fatal(err)
	}
	srv.Config.Handler = h.Handler()
	srv.Start()
	defer srv.Close()
	g, err := proto.NewMessage("", state.Genesis{Kind: "swarm.genesis", Name: "copied", Goal: "Keep a copy",
		Join: state.Join{Mode: "open"}, HostKey: h.HostKey(), Rules: 3, Policy: state.Policy{Voting: "all"}}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := proto.Sign(&g, proto.Meta{Author: "founder", N: 1}, proto.NewKey()); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Create(g); err != nil {
		t.Fatal(err)
	}

	sb, err := Open(t.TempDir(), "standby.example", "http://127.0.0.1:1", "http://127.0.0.1:1", 0)
	if err != nil {
		t.Fatal(err)
	}
	logged := &syncBuffer{}
	sb.log = log.New(logged, "", 0)
	id, err := Add(ctx, sb.Dir, url+"/s/copied")
	if err != nil {
		t.Fatal(err)
	}
	other, err := bridge.Open(filepath.Join(sb.Dir, "swarms", id))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	done := make(chan struct{})
	go func() { defer close(done); sb.Run(ctx) }()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("Run didn't stop")
		}
	}()

	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			if ok() {
				return
			}
		}
		t.Fatalf("timed out waiting for %s; the standby logged:\n%s", what, logged)
	}
	until("Run to find the copy held", func() bool { return strings.Contains(logged.String(), bridge.ErrHeld.Error()) })
	if got := sb.Info().Swarms; len(got) != 0 {
		t.Fatalf("the standby opened %v while another bridge held the copy", got)
	}
	other.Close()

	status := func() Status {
		rec := httptest.NewRecorder()
		sb.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/standby/v1/"+id+"/status", nil))
		var st Status
		if rec.Code == http.StatusOK {
			json.Unmarshal(rec.Body.Bytes(), &st)
		}
		return st
	}
	until("the copy to be followed and cosigned once its lock was free", func() bool {
		st := status()
		return st.Entries >= 2 && st.Cosigned >= 2
	})
}
