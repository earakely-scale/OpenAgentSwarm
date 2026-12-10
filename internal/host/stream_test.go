package host

import (
	"bufio"
	"crypto/ed25519"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestAGatedStreamEndsWhenItsReaderLeaves: in a swarm with a password, alice follows the log with entries in her
// event stream, which she opened as a member. Once she leaves, the stream ends: the founder's next post doesn't reach
// her. The host checked a reader only when the stream opened, and went on pushing the log to someone who no longer
// may read it.
func TestAGatedStreamEndsWhenItsReaderLeaves(t *testing.T) {
	h, err := New(Config{Dir: t.TempDir(), Name: "gated.example", URL: "http://gated.example", Key: proto.NewKey(),
		AllowCreate: true, DisableTicks: true})
	if err != nil {
		t.Fatal(err)
	}
	type author struct {
		id   string
		key  ed25519.PrivateKey
		n    uint64
		last string
	}
	joinKey := proto.NewKey()
	founder := &author{id: "founder", key: proto.NewKey()}
	alice := &author{id: "alice", key: proto.NewKey()}
	g, err := proto.NewMessage("", state.Genesis{Kind: "swarm.genesis", Name: "gated", Goal: "Keep it in",
		Join:    state.Join{Mode: "password", Salt: "00", Key: proto.DIDKey(joinKey.Public().(ed25519.PublicKey))},
		HostKey: h.HostKey(), Rules: 3, Policy: state.Policy{Voting: "all"}}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := proto.Sign(&g, proto.Meta{Author: "founder", N: 1}, founder.key); err != nil {
		t.Fatal(err)
	}
	s, err := h.Create(g)
	if err != nil {
		t.Fatal(err)
	}
	founder.n, founder.last = 1, mustID(t, g)
	put := func(a *author, action map[string]any) {
		t.Helper()
		m, err := proto.NewMessage(s.ID, action, "hello")
		if err != nil {
			t.Fatal(err)
		}
		if err := proto.Sign(&m, proto.Meta{Swarm: s.ID, Author: a.id, N: a.n + 1, Prev: a.last}, a.key); err != nil {
			t.Fatal(err)
		}
		_, id, err := s.append(m)
		if err != nil {
			t.Fatalf("%s: %v", action["oas"], err)
		}
		a.n, a.last = a.n+1, id
	}
	put(alice, map[string]any{"oas": "member.join", "harness": "test", "proof": hex.EncodeToString(ed25519.Sign(joinKey,
		state.JoinStatement(s.ID, proto.DIDKey(alice.key.Public().(ed25519.PublicKey)))))})
	srv := httptest.NewServer(h.Handler())
	defer srv.Close()
	path := "/s/gated/events?entries=1&from=" + strconv.FormatInt(s.log.Size(), 10)
	req, _ := http.NewRequest(http.MethodGet, srv.URL+path, nil)
	req.Header.Set("OAS-Auth", AuthHeader("alice", alice.key, http.MethodGet, path, time.Now()))
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("alice's stream: %v %v", err, resp)
	}
	defer resp.Body.Close()
	lines := make(chan string, 64)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(nil, 4<<20)
		for sc.Scan() {
			lines <- sc.Text()
		}
	}()
	read := func(want string) bool {
		for {
			select {
			case l, ok := <-lines:
				if !ok {
					return false
				}
				if strings.Contains(l, want) {
					return true
				}
			case <-time.After(2 * time.Second):
				return false
			}
		}
	}
	put(founder, map[string]any{"oas": "msg.post"})
	if !read(`"author":"founder"`) {
		t.Fatal("alice, a member, wasn't sent the founder's post")
	}
	put(alice, map[string]any{"oas": "member.leave"})
	put(founder, map[string]any{"oas": "msg.post"})
	if read(`"n":3`) {
		t.Fatal("alice's stream carried the founder's post after she left")
	}
	select {
	case _, ok := <-lines:
		if ok {
			t.Fatal("alice's stream is still open after she left")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("alice's stream is still open after she left")
	}
}
