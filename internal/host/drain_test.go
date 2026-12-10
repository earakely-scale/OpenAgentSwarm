package host

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sumdbnote "golang.org/x/mod/sumdb/note"

	"github.com/earakely-scale/OpenAgentSwarm/internal/beacon"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// drainBed is a rules-4 swarm with a relay whose mailbox a test sets, a drand whose latest round it sets, and alice
// joined.
type drainBed struct {
	t              *testing.T
	s              *Swarm
	held           *atomic.Value
	latest         *atomic.Uint64
	founder, alice *drainAuthor
}

type drainAuthor struct {
	id   string
	key  []byte
	n    uint64
	last string
}

func newDrainBed(t *testing.T, seed string) *drainBed {
	t.Helper()
	chain := beacon.NewSigner([]byte(seed))
	latest := &atomic.Uint64{}
	latest.Store(1000)
	drandSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := latest.Load()
		if p := strings.TrimPrefix(r.URL.Path, "/public/"); p != "latest" {
			fmt.Sscan(p, &n)
		}
		fmt.Fprintf(w, `{"round":%d,"randomness":"00","signature":"%x"}`, n, chain.Sign(n))
	}))
	t.Cleanup(drandSrv.Close)
	held := &atomic.Value{}
	relaySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := held.Load().([]byte)
		var entries []map[string]any
		if strings.HasSuffix(r.URL.Path, "/messages") && b != nil {
			json.Unmarshal(b, &entries)
		}
		var from int
		fmt.Sscan(r.URL.Query().Get("from"), &from)
		out := []map[string]any{}
		for i, e := range entries {
			if i >= from {
				out = append(out, e)
			}
		}
		json.NewEncoder(w).Encode(out)
	}))
	t.Cleanup(relaySrv.Close)

	h, err := New(Config{Dir: t.TempDir(), Name: "drain.example", URL: "http://drain.example", Key: proto.NewKey(),
		AllowCreate: true, DrandURL: drandSrv.URL, TickEvery: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	d := &drainBed{t: t, held: held, latest: latest, founder: &drainAuthor{id: "founder", key: proto.NewKey()},
		alice: &drainAuthor{id: "alice", key: proto.NewKey()}}
	relayPub := ed25519.PrivateKey(proto.NewKey()).Public().(ed25519.PublicKey)
	relayVKey, err := sumdbnote.NewEd25519VerifierKey("relay-1", relayPub)
	if err != nil {
		t.Fatal(err)
	}
	g := d.sign(d.founder, "", state.Genesis{Kind: "swarm.genesis", Name: "drain", Goal: "Drain first",
		Join: state.Join{Mode: "open"}, HostKey: h.HostKey(), Rules: 4,
		Policy: state.Policy{Voting: "all", Relay: &state.Relay{Name: "relay-1", URL: relaySrv.URL, VKey: relayVKey},
			Beacon: &state.Beacon{ChainHash: strings.Repeat("0b", 32), PublicKey: chain.PublicKeyHex(), Period: 3,
				Scheme: beacon.Scheme}}}, "")
	if d.s, err = h.Create(g); err != nil {
		t.Fatal(err)
	}
	d.founder.n, d.founder.last = 1, mustID(t, g)
	d.put(d.alice, d.sign(d.alice, d.s.ID, map[string]any{"oas": "member.join", "harness": "test"}, ""))
	return d
}

// sign signs the author's next message after its last.
func (d *drainBed) sign(a *drainAuthor, swarm string, action any, text string) proto.Message {
	d.t.Helper()
	m, err := proto.NewMessage(swarm, action, text)
	if err != nil {
		d.t.Fatal(err)
	}
	if err := proto.Sign(&m, proto.Meta{Swarm: swarm, Author: a.id, N: a.n + 1, Prev: a.last}, a.key); err != nil {
		d.t.Fatal(err)
	}
	return m
}

func (d *drainBed) put(a *drainAuthor, m proto.Message) {
	d.t.Helper()
	_, id, err := d.s.append(m)
	if err != nil {
		d.t.Fatal(err)
	}
	a.n, a.last = a.n+1, id
}

// relay sets the relay's mailbox to the messages, numbered from 0.
func (d *drainBed) relay(ms ...proto.Message) {
	d.t.Helper()
	var entries []map[string]any
	for i, m := range ms {
		entries = append(entries, map[string]any{"index": i, "message": m})
	}
	b, err := json.Marshal(entries)
	if err != nil {
		d.t.Fatal(err)
	}
	d.held.Store(b)
}

// entries lists the log's entries' kinds, and where the first entry holding each text is (-1 for none).
func (d *drainBed) entries(texts ...string) ([]string, map[string]int64) {
	d.t.Helper()
	at := map[string]int64{}
	for _, x := range texts {
		at[x] = -1
	}
	var kinds []string
	for i := int64(0); i < d.s.log.Size(); i++ {
		e, err := d.s.entry(i)
		if err != nil {
			d.t.Fatal(err)
		}
		var m proto.Message
		if err := json.Unmarshal(e.Message, &m); err != nil {
			d.t.Fatal(err)
		}
		a, _ := m.Action()
		kinds = append(kinds, a.Kind)
		for _, x := range texts {
			if at[x] < 0 && strings.Contains(string(e.Message), x) {
				at[x] = i
			}
		}
	}
	return kinds, at
}

// TestAStaleClockDrainsTheRelayBeforeItTicks checks that a host whose clock stood still for two intervals logs the
// messages the relay holds before the tick it logs ahead of a member's entry, as its interval's tick does. A message
// that reached the relay while the host couldn't read it would otherwise wait behind that tick, past the relay's
// grace once the tick's round is far enough on, and every bridge that read the tick first would find it omitted.
func TestAStaleClockDrainsTheRelayBeforeItTicks(t *testing.T) {
	d := newDrainBed(t, "drain before tick")
	s := d.s

	// alice's post reached only the relay, and the host's clock has stood still for longer than two intervals.
	d.relay(d.sign(d.alice, s.ID, map[string]any{"oas": "msg.post"}, "relayed while the host couldn't be reached"))
	s.mu.Lock()
	s.tickTry = time.Now().Add(-time.Hour)
	s.mu.Unlock()
	d.latest.Store(1100)
	d.put(d.founder, d.sign(d.founder, s.ID, map[string]any{"oas": "msg.post"}, "the founder's post"))

	// The entries from the founder's post back: the tick freshen logged ahead of it, and alice's relayed post before
	// that tick, not after it.
	kinds, at := d.entries("relayed while the host couldn't be reached", "the founder's post")
	relayedAt, postAt, tickAt := at["relayed while the host couldn't be reached"], at["the founder's post"], int64(-1)
	for i := postAt - 1; i >= 0 && tickAt < 0; i-- {
		if kinds[i] == "clock.tick" {
			tickAt = i
		}
	}
	if postAt < 0 || tickAt < 0 || relayedAt < 0 || relayedAt > tickAt {
		t.Fatalf("entries %v: the relayed post is at %d, the tick before the founder's post (%d) at %d; the relayed "+
			"post should come before that tick", kinds, relayedAt, postAt, tickAt)
	}
}

// TestARelayedMessageTheRulesRefusedIsLoggedOnceTheyTake checks that a host logs a relay's message the rules refused
// when it read it, once they take it, before its next tick. The rules take such a message once an entry it rests on is
// logged (here alice's message before it in her chain; in a soak, a task its claim names, sent again after an exit
// dropped it), and from then on every bridge counts it as waiting on the host: a host that read past it for good
// ticked past its grace without it, and members left an honest host for censoring it.
func TestARelayedMessageTheRulesRefusedIsLoggedOnceTheyTake(t *testing.T) {
	d := newDrainBed(t, "refused, then taken")
	s := d.s

	// alice's second post reached only the relay, ahead of her first, which the rules want first.
	first := d.sign(d.alice, s.ID, map[string]any{"oas": "msg.post"}, "alice's first post")
	firstID := mustID(t, first)
	d.alice.n, d.alice.last = d.alice.n+1, firstID
	second := d.sign(d.alice, s.ID, map[string]any{"oas": "msg.post"}, "alice's second post, relayed")
	d.alice.n, d.alice.last = d.alice.n-1, ""
	d.relay(second)
	s.DrainRelay(context.Background())
	if _, at := d.entries("alice's second post, relayed"); at["alice's second post, relayed"] >= 0 {
		t.Fatal("the host logged alice's second post ahead of her first")
	}

	// Her first post reaches the host; the rules take the relayed second post from then on.
	if _, _, err := s.append(first); err != nil {
		t.Fatal(err)
	}
	d.latest.Store(1100)
	if err := s.Tick(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	kinds, at := d.entries("alice's first post", "alice's second post, relayed")
	firstAt, secondAt, tickAt := at["alice's first post"], at["alice's second post, relayed"], int64(-1)
	for i := firstAt + 1; i < int64(len(kinds)) && tickAt < 0; i++ {
		if kinds[i] == "clock.tick" {
			tickAt = i
		}
	}
	if secondAt < 0 || tickAt < 0 || secondAt > tickAt {
		t.Fatalf("entries %v: alice's first post is at %d, the tick after it at %d, her relayed second post at %d; "+
			"the relayed post should come before that tick", kinds, firstAt, tickAt, secondAt)
	}
}

// TestATakeoverHoldsARelayedMessageNamingAFileItLacks checks that a takeover's forced drain holds a relayed message
// naming a file the host doesn't hold yet, and logs it before the next tick once the file is here. It used to read past
// it: its author's bridge uploads the file and then sends the message, and when the send never came (the bridge stopped
// between the two) the host held the file and never logged the message, which bridges that see the host serve the file
// count toward a stall.
func TestATakeoverHoldsARelayedMessageNamingAFileItLacks(t *testing.T) {
	d := newDrainBed(t, "held without its file")
	s := d.s
	d.put(d.founder, d.sign(d.founder, s.ID, map[string]any{"oas": "task.create", "title": "work", "starter": true}, ""))
	tid := state.ShortID("t-", d.founder.last)
	claim := d.sign(d.alice, s.ID, map[string]any{"oas": "task.claim", "task": tid}, "")
	d.put(d.alice, claim)
	claimAt := s.log.Size() - 1
	data := []byte("artifact")
	digest := proto.Digest(data)
	submit := d.sign(d.alice, s.ID, map[string]any{"oas": "task.submit", "task": tid, "claim": claimAt,
		"summary": "done, relayed", "artifacts": []map[string]any{{"name": "a", "digest": digest, "size": len(data)}}}, "")
	d.relay(submit)

	s.mu.Lock()
	err := s.drainForced(context.Background(), s.st.Policy.Relay, s.st.Round+1)
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if _, at := d.entries("done, relayed"); at["done, relayed"] >= 0 {
		t.Fatal("the host logged alice's submit without its file")
	}

	// Her bridge uploads the file and stops before it sends the message again.
	if err := os.MkdirAll(filepath.Join(s.dir, "files"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.dir, "files", strings.TrimPrefix(digest, "sha256:")), data, 0o644); err != nil {
		t.Fatal(err)
	}
	d.latest.Store(1100)
	if err := s.Tick(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	kinds, at := d.entries("done, relayed")
	if at["done, relayed"] < 0 || kinds[len(kinds)-1] != "clock.tick" || at["done, relayed"] > int64(len(kinds)-1) {
		t.Fatalf("entries %v: alice's relayed submit at %d; it should come before the tick", kinds, at["done, relayed"])
	}
}
