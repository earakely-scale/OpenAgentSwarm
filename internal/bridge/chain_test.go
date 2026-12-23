package bridge

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"iter"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// exitRig is a swarm on a host with a relay and a standby that takes it over by exit: the founder's membership folder,
// and the standby's own host, which serves the swarm once imported. While blind is set the standby's host serves no
// entries: it logs what it is sent, and the bridge can't see it.
type exitRig struct {
	t           *testing.T
	dir         string
	url, swarm  string
	handle      string
	founder     []byte
	old, next   *host.Host
	standby     state.Standby
	standbyKey  []byte
	blind       atomic.Bool
	blindOnSend atomic.Bool  // set blind once the standby's host is sent a message
	sentToNext  atomic.Int32 // messages sent to the standby's host
}

func newExitRig(t *testing.T) *exitRig {
	t.Helper()
	x := &exitRig{t: t, dir: t.TempDir(), founder: proto.NewKey(), standbyKey: proto.NewKey()}
	start := time.Now()
	drand := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		round := 1000 + uint64(time.Since(start)/(100*time.Millisecond))
		fmt.Fprintf(w, `{"round":%d,"randomness":"00","signature":"%x"}`, round, loadBeacon.Sign(round))
	}))
	t.Cleanup(drand.Close)
	rl, err := relay.Open(t.TempDir(), "relay-1", drand.URL)
	if err != nil {
		t.Fatal(err)
	}
	relaySrv := httptest.NewServer(rl.Handler())
	t.Cleanup(relaySrv.Close)

	// The standby's host is up before the swarm, so the genesis can name it.
	nextSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if x.blind.Load() && req.Method == http.MethodGet && strings.HasSuffix(req.URL.Path, "/entries") {
			http.Error(w, "blind", http.StatusServiceUnavailable)
			return
		}
		x.next.Handler().ServeHTTP(w, req)
		if req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/a2a") {
			x.sentToNext.Add(1)
			if x.blindOnSend.Load() {
				x.blind.Store(true)
			}
		}
	}))
	t.Cleanup(nextSrv.Close)
	x.next, err = host.New(host.Config{Dir: t.TempDir(), Name: "standby-b", URL: nextSrv.URL, Key: x.standbyKey,
		DrandURL: drand.URL, DisableTicks: true})
	if err != nil {
		t.Fatal(err)
	}
	nextKey, nextVKey := hostKeys(t, nextSrv.URL)
	x.standby = state.Standby{Name: "standby-b", URL: nextSrv.URL, Key: nextKey, VKey: nextVKey}

	oldSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		x.old.Handler().ServeHTTP(w, req)
	}))
	t.Cleanup(oldSrv.Close)
	x.old, err = host.New(host.Config{Dir: t.TempDir(), Name: "test-host", URL: oldSrv.URL, Key: proto.NewKey(),
		DrandURL: drand.URL, AllowCreate: true, DisableTicks: true})
	if err != nil {
		t.Fatal(err)
	}
	g := state.Genesis{Kind: "swarm.genesis", Name: "exits", Goal: "Survive an exit", Rules: 2, HostKey: x.old.HostKey(),
		Join: state.Join{Mode: "open"}, Policy: state.Policy{Listed: true, MinOpen: 1, MaxOpen: 6000,
			Standbys: []state.Standby{x.standby}, Relay: &state.Relay{Name: rl.Name(), URL: relaySrv.URL, VKey: rl.VKey()}}}
	m, _ := proto.NewMessage("", g, "")
	if err := proto.Sign(&m, proto.Meta{Author: "founder", N: 1}, x.founder); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"message": m})
	resp, err := http.Post(oldSrv.URL+"/api/swarms", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct{ Swarm, URL string }
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&out) != nil {
		t.Fatalf("create: %s", resp.Status)
	}
	x.url, x.swarm = out.URL, out.Swarm
	x.handle = out.URL[strings.LastIndex(out.URL, "/s/")+3:]
	oldKey, oldVKey := hostKeys(t, oldSrv.URL)
	if err := WriteConfig(x.dir, Config{SwarmURL: x.url, SwarmID: x.swarm, Agent: "founder", HostKey: oldKey,
		HostVKey: oldVKey, Harness: "none", Autonomy: "watch", Workspace: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	if err := writeKeyFile(filepath.Join(x.dir, "agent.key"), x.founder); err != nil {
		t.Fatal(err)
	}
	return x
}

func hostKeys(t *testing.T, url string) (key, vkey string) {
	t.Helper()
	resp, err := http.Get(url + "/.well-known/oas-host.json")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var info struct{ Key, VKey string }
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		t.Fatal(err)
	}
	return info.Key, info.VKey
}

// entriesOf reads a host's log of the swarm from entry from on.
func entriesOf(t *testing.T, swarmURL string, from int64) []host.Entry {
	t.Helper()
	resp, err := http.Get(fmt.Sprintf("%s/entries?from=%d", swarmURL, from))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var page []host.Entry
	if err := json.NewDecoder(resp.Body).Decode(&page); err != nil {
		t.Fatal(err)
	}
	return page
}

// exitAt has the standby take the swarm over from the old host's first base entries, whose root is root, with the
// founder's signature, and returns the certificate the founder's bridge follows.
func (x *exitRig) exitAt(base int64, root [32]byte) ExitCert {
	x.t.Helper()
	t := x.t
	carried := entriesOf(t, x.url, 0)[:base]
	st := state.ExitStatement{Swarm: x.swarm, Tenure: 1, BaseSize: base,
		BaseRoot: base64.StdEncoding.EncodeToString(root[:]), Target: x.standby}
	sig, err := exitcert.Sign(st, "founder", x.founder)
	if err != nil {
		t.Fatal(err)
	}
	exit, err := proto.NewMessage(x.swarm, map[string]any{"oas": "host.exit", "swarm": st.Swarm, "tenure": st.Tenure,
		"base_size": st.BaseSize, "base_root": st.BaseRoot, "target": st.Target, "signatures": []proto.Message{sig}}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := proto.Sign(&exit, proto.Meta{Swarm: x.swarm, Author: x.standby.Name, N: 1}, x.standbyKey); err != nil {
		t.Fatal(err)
	}
	seq := iter.Seq2[host.Entry, error](func(yield func(host.Entry, error) bool) {
		for _, e := range carried {
			if !yield(e, nil) {
				return
			}
		}
	})
	if _, err := x.next.Import(x.handle, seq, exit); err != nil {
		t.Fatalf("the standby's import: %v", err)
	}
	return ExitCert{Statement: st, Signatures: []proto.Message{sig}}
}

func (x *exitRig) nextURL() string { return x.standby.URL + "/s/" + x.handle }

// TestAnExitSendsAgainEveryMessageFromAfterTheBase follows an exit to the standby's host with three posts of the
// founder's to send again there: posts the old host logged after the exit's base (the repoint sends them), or posts
// logged on a host a carry went back from (resendCarried sends them). The new host logs the first post sent but shows
// it late, so the bridge relays it. Every post must reach the new host's log, in the order sent: the later two wait
// behind the relayed one and follow it once it is logged. The bridge used to send them one at a time and stop at the
// first that went to the relay, and nothing ever sent the other two again.
func TestAnExitSendsAgainEveryMessageFromAfterTheBase(t *testing.T) {
	for _, carried := range []bool{false, true} {
		name := "after the base"
		if carried {
			name = "after a carried base"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			x := newExitRig(t)
			b, err := Open(x.dir)
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			b.RelayAfter = 300 * time.Millisecond
			if err := b.catchUp(ctx); err != nil {
				t.Fatal(err)
			}
			base := b.EntryCount()
			b.mu.Lock()
			root, err := b.tree.Root(base)
			b.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			var sent []string
			if !carried {
				for i := range 3 {
					res, err := b.Send(ctx, map[string]any{"oas": "msg.post"}, fmt.Sprintf("post %d", i), nil, "")
					if err != nil {
						t.Fatal(err)
					}
					sent = append(sent, res.ID)
				}
				x.blindOnSend.Store(true)
			}
			b.tryRepoint(ctx, x.exitAt(base, root))
			if b.Config().SwarmURL != x.nextURL() {
				t.Fatalf("the membership follows %s, not the standby's host", b.Config().SwarmURL)
			}
			if carried {
				// As a carry leaves them: the founder's posts from after a base it went back to, chained on from the
				// member's last entry here.
				b.mu.Lock()
				mem := b.st.Members["founder"]
				n, prev, swarm := mem.N, mem.Last, b.st.SwarmID
				b.mu.Unlock()
				var posts []proto.Message
				for i := range 3 {
					m, _ := proto.NewMessage(swarm, map[string]any{"oas": "msg.post"}, fmt.Sprintf("post %d", i))
					n++
					if err := proto.Sign(&m, proto.Meta{Swarm: swarm, Author: "founder", N: n, Prev: prev}, x.founder); err != nil {
						t.Fatal(err)
					}
					prev, _, _ = proto.ID(m)
					posts = append(posts, m)
					sent = append(sent, prev)
				}
				b.mu.Lock()
				b.carriedMine, b.carryCap = posts, 0
				b.mu.Unlock()
				x.blindOnSend.Store(true)
				b.resendCarried(ctx)
			}
			x.blindOnSend.Store(false)
			x.blind.Store(false)
			// As the relay loop does, until nothing is left to send.
			for i := 0; i < 20; i++ {
				b.sendMu.Lock()
				err = b.flushPending(ctx)
				b.sendMu.Unlock()
				if err == nil {
					break
				}
			}
			if err != nil {
				t.Fatalf("the posts never went: %v", err)
			}
			var logged []string
			for _, e := range entriesOf(t, x.nextURL(), base+1) {
				logged = append(logged, e.ID)
			}
			if strings.Join(logged, " ") != strings.Join(sent, " ") {
				t.Fatalf("the new host logged %d of the %d posts (%d sent to it): %v, want %v", len(logged), len(sent),
					x.sentToNext.Load(), logged, sent)
			}
		})
	}
}
