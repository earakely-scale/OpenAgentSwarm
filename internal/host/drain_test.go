package host

import (
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sumdbnote "golang.org/x/mod/sumdb/note"

	"github.com/earakely-scale/OpenAgentSwarm/internal/beacon"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestAStaleClockDrainsTheRelayBeforeItTicks checks that a host whose clock stood still for two intervals logs the
// messages the relay holds before the tick it logs ahead of a member's entry, as its interval's tick does. A message
// that reached the relay while the host couldn't read it would otherwise wait behind that tick, past the relay's
// grace once the tick's round is far enough on, and every bridge that read the tick first would find it omitted.
func TestAStaleClockDrainsTheRelayBeforeItTicks(t *testing.T) {
	chain := beacon.NewSigner([]byte("drain before tick"))
	var latest atomic.Uint64
	latest.Store(1000)
	drandSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := latest.Load()
		if p := strings.TrimPrefix(r.URL.Path, "/public/"); p != "latest" {
			fmt.Sscan(p, &n)
		}
		fmt.Fprintf(w, `{"round":%d,"randomness":"00","signature":"%x"}`, n, chain.Sign(n))
	}))
	defer drandSrv.Close()
	var held atomic.Value
	relaySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := held.Load().([]byte)
		if !strings.HasSuffix(r.URL.Path, "/messages") || b == nil {
			w.Write([]byte("[]"))
			return
		}
		w.Write(b)
	}))
	defer relaySrv.Close()

	h, err := New(Config{Dir: t.TempDir(), Name: "drain.example", URL: "http://drain.example", Key: proto.NewKey(),
		AllowCreate: true, DrandURL: drandSrv.URL, TickEvery: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	type author struct {
		id   string
		key  []byte
		n    uint64
		last string
	}
	sign := func(a *author, swarm string, action any, text string) proto.Message {
		t.Helper()
		m, err := proto.NewMessage(swarm, action, text)
		if err != nil {
			t.Fatal(err)
		}
		if err := proto.Sign(&m, proto.Meta{Swarm: swarm, Author: a.id, N: a.n + 1, Prev: a.last}, a.key); err != nil {
			t.Fatal(err)
		}
		return m
	}
	founder, alice := &author{id: "founder", key: proto.NewKey()}, &author{id: "alice", key: proto.NewKey()}
	relayPub := ed25519.PrivateKey(proto.NewKey()).Public().(ed25519.PublicKey)
	relayVKey, err := sumdbnote.NewEd25519VerifierKey("relay-1", relayPub)
	if err != nil {
		t.Fatal(err)
	}
	g := sign(founder, "", state.Genesis{Kind: "swarm.genesis", Name: "drain", Goal: "Drain first",
		Join: state.Join{Mode: "open"}, HostKey: h.HostKey(), Rules: 4,
		Policy: state.Policy{Voting: "all", Relay: &state.Relay{Name: "relay-1", URL: relaySrv.URL, VKey: relayVKey},
			Beacon: &state.Beacon{ChainHash: strings.Repeat("0b", 32), PublicKey: chain.PublicKeyHex(), Period: 3,
				Scheme: beacon.Scheme}}}, "")
	s, err := h.Create(g)
	if err != nil {
		t.Fatal(err)
	}
	founder.n, founder.last = 1, mustID(t, g)
	put := func(a *author, m proto.Message) {
		t.Helper()
		_, id, err := s.append(m)
		if err != nil {
			t.Fatal(err)
		}
		a.n, a.last = a.n+1, id
	}
	put(alice, sign(alice, s.ID, map[string]any{"oas": "member.join", "harness": "test"}, ""))

	// alice's post reached only the relay, and the host's clock has stood still for longer than two intervals.
	post := sign(alice, s.ID, map[string]any{"oas": "msg.post"}, "relayed while the host couldn't be reached")
	b, err := json.Marshal([]map[string]any{{"index": 0, "message": post}})
	if err != nil {
		t.Fatal(err)
	}
	held.Store(b)
	s.mu.Lock()
	s.tickTry = time.Now().Add(-time.Hour)
	s.mu.Unlock()
	latest.Store(1100)
	put(founder, sign(founder, s.ID, map[string]any{"oas": "msg.post"}, "the founder's post"))

	// The entries from the founder's post back: the tick freshen logged ahead of it, and alice's relayed post before
	// that tick, not after it.
	relayedAt, tickAt, postAt := int64(-1), int64(-1), int64(-1)
	var kinds []string
	for i := int64(0); i < s.log.Size(); i++ {
		e, err := s.entry(i)
		if err != nil {
			t.Fatal(err)
		}
		var m proto.Message
		if err := json.Unmarshal(e.Message, &m); err != nil {
			t.Fatal(err)
		}
		a, _ := m.Action()
		kinds = append(kinds, a.Kind)
		switch {
		case strings.Contains(string(e.Message), "relayed while the host couldn't be reached"):
			relayedAt = i
		case strings.Contains(string(e.Message), "the founder's post"):
			postAt = i
		case a.Kind == "clock.tick" && postAt < 0:
			tickAt = i
		}
	}
	if postAt < 0 || tickAt < 0 || relayedAt < 0 || relayedAt > tickAt {
		t.Fatalf("entries %v: the relayed post is at %d, the tick before the founder's post (%d) at %d; the relayed "+
			"post should come before that tick", kinds, relayedAt, postAt, tickAt)
	}
}
