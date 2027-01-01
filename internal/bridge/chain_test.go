package bridge

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"iter"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/beacon"
	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// exitRig is a swarm on a host with a relay and a standby that takes it over by exit: the founder's membership folder,
// and the standby's own host, which serves the swarm once imported. While blind is set the standby's host serves no
// entries: it logs what it is sent, and the bridge can't see it. oldBlind does the same to the old host, and while
// oldDown or relayDown is set the old host or the relay answers nothing but an error. While fakeAck is positive, the
// old host acknowledges each message sent to it at that index without logging it. oldSwarm is the swarm on the old
// host, whose relay a test drains as the host would before a tick.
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
	oldBlind    atomic.Bool
	oldDown     atomic.Bool
	relayDown   atomic.Bool
	fakeAck     atomic.Int64
	oldSwarm    *host.Swarm
}

func newExitRig(t *testing.T) *exitRig { return newExitRigOn(t, 2) }

func newExitRigOn(t *testing.T, rules int) *exitRig {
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
	relays := rl.Handler()
	relaySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if x.relayDown.Load() {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		relays.ServeHTTP(w, req)
	}))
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
		if x.oldDown.Load() || x.oldBlind.Load() && req.Method == http.MethodGet && strings.HasSuffix(req.URL.Path,
			"/entries") {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		if at := x.fakeAck.Load(); at > 0 && req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/a2a") {
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":1,"result":{"logIndex":%d,"messageId":"unlogged"}}`, at)
			return
		}
		x.old.Handler().ServeHTTP(w, req)
	}))
	t.Cleanup(oldSrv.Close)
	x.old, err = host.New(host.Config{Dir: t.TempDir(), Name: "test-host", URL: oldSrv.URL, Key: proto.NewKey(),
		DrandURL: drand.URL, AllowCreate: true, DisableTicks: true})
	if err != nil {
		t.Fatal(err)
	}
	g := state.Genesis{Kind: "swarm.genesis", Name: "exits", Goal: "Survive an exit", Rules: rules, HostKey: x.old.HostKey(),
		Join: state.Join{Mode: "open"}, Policy: state.Policy{Listed: true, MinOpen: 1, MaxOpen: 6000,
			Standbys: []state.Standby{x.standby}, Relay: &state.Relay{Name: rl.Name(), URL: relaySrv.URL, VKey: rl.VKey()}}}
	if rules >= 4 {
		g.Policy.Beacon = &state.Beacon{ChainHash: strings.Repeat("0b", 32), PublicKey: loadBeacon.PublicKeyHex(), Period: 3,
			Scheme: beacon.Scheme}
	}
	m, _ := proto.NewMessage("", g, "")
	if err := proto.Sign(&m, proto.Meta{Author: "founder", N: 1}, x.founder); err != nil {
		t.Fatal(err)
	}
	if x.oldSwarm, err = x.old.Create(m); err != nil {
		t.Fatalf("create: %v", err)
	}
	x.handle, x.swarm = x.oldSwarm.Handle, x.oldSwarm.ID
	x.url = oldSrv.URL + "/s/" + x.handle
	// The host ticks a new swarm once, right after creating it, whatever DisableTicks says. Wait for that tick, so it
	// lands before any test counts the entries after a point.
	deadline := time.Now().Add(10 * time.Second)
	for len(entriesOf(t, x.url, 0)) < 2 {
		if time.Now().After(deadline) {
			t.Fatal("the host never ticked the new swarm")
		}
		time.Sleep(10 * time.Millisecond)
	}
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

// describe names a host's entries for a test's failure: each one's index, kind, author, chain place and id.
func describe(es []host.Entry) string {
	var out []string
	for _, e := range es {
		var m proto.Message
		kind, author, n := "?", "?", uint64(0)
		if json.Unmarshal(e.Message, &m) == nil {
			if a, ok := m.Action(); ok {
				kind = a.Kind
			}
			if meta, err := proto.Verify(m); err == nil {
				author, n = meta.Author, meta.N
			}
		}
		out = append(out, fmt.Sprintf("%d %s by %s n=%d %s", e.Index, kind, author, n, e.ID))
	}
	return "[" + strings.Join(out, "; ") + "]"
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
	if _, err := x.next.Import(context.Background(), x.handle, seq, 0, exit); err != nil {
		t.Fatalf("the standby's import: %v", err)
	}
	return ExitCert{Statement: st, Signatures: []proto.Message{sig}}
}

func (x *exitRig) nextURL() string { return x.standby.URL + "/s/" + x.handle }

// TestAnExitSendsAgainEveryMessageFromAfterTheBase follows an exit to the standby's host with three posts of the
// founder's to send again there: posts the old host logged after the exit's base (the repoint sends them), or posts
// logged on a host a carry went back from (resendCarried sends them). The new host logs the first post sent but doesn't
// show it at first. Every post must reach the new host's log, in the order sent: the later two wait behind the first
// and follow it once a later pass finds it logged. The bridge used to send them one at a time and stop at the first
// the host didn't show in time, which went to the relay, and nothing ever sent the other two again.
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

// signAs signs action as author's message at chain position n after prev, in swarm's thread.
func signAs(t *testing.T, swarm, author string, key []byte, n uint64, prev string, action map[string]any) (proto.Message,
	string) {
	t.Helper()
	return signText(t, swarm, author, key, n, prev, action, "")
}

// signText is signAs for a message with text.
func signText(t *testing.T, swarm, author string, key []byte, n uint64, prev string, action map[string]any,
	text string) (proto.Message, string) {
	t.Helper()
	m, err := proto.NewMessage(swarm, action, text)
	if err != nil {
		t.Fatal(err)
	}
	if err := proto.Sign(&m, proto.Meta{Swarm: swarm, Author: author, N: n, Prev: prev}, key); err != nil {
		t.Fatal(err)
	}
	id, _, err := proto.ID(m)
	if err != nil {
		t.Fatal(err)
	}
	return m, id
}

// nextOwn signs action as the bridge's member's next message, chained after its last entry, as Send would.
func nextOwn(t *testing.T, b *Bridge, key []byte, action map[string]any) (proto.Message, string) {
	t.Helper()
	b.mu.Lock()
	mem := b.st.Members[b.cfg.Agent]
	n, prev, swarm := mem.N+1, mem.Last, b.st.SwarmID
	b.mu.Unlock()
	return signAs(t, swarm, b.cfg.Agent, key, n, prev, action)
}

// nextOwnPost signs a post of text as the bridge's member's next message, chained after its last entry.
func nextOwnPost(t *testing.T, b *Bridge, key []byte, text string) (proto.Message, string) {
	t.Helper()
	b.mu.Lock()
	mem := b.st.Members[b.cfg.Agent]
	n, prev, swarm := mem.N+1, mem.Last, b.st.SwarmID
	b.mu.Unlock()
	return signText(t, swarm, b.cfg.Agent, key, n, prev, map[string]any{"oas": "msg.post"}, text)
}

// member is another member of the rig's swarm, which sends to the old host itself.
type member struct {
	t    *testing.T
	x    *exitRig
	name string
	key  []byte
	n    uint64
	last string
}

// join has name join the rig's swarm.
func (x *exitRig) join(ctx context.Context, t *testing.T, name string) *member {
	t.Helper()
	mb := &member{t: t, x: x, name: name, key: proto.NewKey()}
	mb.send(ctx, map[string]any{"oas": "member.join", "harness": "test"})
	return mb
}

// send signs action as the member's next message and has the old host log it.
func (mb *member) send(ctx context.Context, action map[string]any) {
	mb.t.Helper()
	m, id := signAs(mb.t, mb.x.swarm, mb.name, mb.key, mb.n+1, mb.last, action)
	if _, err := SendMessage(ctx, http.DefaultClient, mb.x.url, m); err != nil {
		mb.t.Fatalf("%s's %s: %v", mb.name, action["oas"], err)
	}
	mb.n, mb.last = mb.n+1, id
}

// queue holds m as an exit holds a message it sends again: pending, off the relay, queued now.
func queue(t *testing.T, b *Bridge, m proto.Message, id string) {
	t.Helper()
	p := newPending(m, id, -1)
	p.queued = time.Now()
	if err := b.holdPending(p); err != nil {
		t.Fatal(err)
	}
}

// held says which message the bridge sends next, for a test's failure.
func held(b *Bridge) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.pending == nil {
		return "nothing"
	}
	return fmt.Sprintf("%s (relay entry %d, queued %v)", b.pending.id, b.pending.relayIndex, !b.pending.queued.IsZero())
}

// flush sends the bridge's pending messages once, as the relay loop does.
func flush(ctx context.Context, b *Bridge) error {
	b.sendMu.Lock()
	defer b.sendMu.Unlock()
	return b.flushPending(ctx)
}

// TestAQueuedMessageWaitsForWhatItNames holds claims of the founder's as an exit holds the messages it sends again,
// each of a task another member holds. A message an exit sends again may name what another member's bridge has yet to
// send again, so the rules' refusal doesn't drop it for a while: each claim waits for the holder's release and goes
// once that is in, the one the host refused as the one that went to the relay while the host didn't answer. A claim
// the rules still refuse once that while is past is dropped.
func TestAQueuedMessageWaitsForWhatItNames(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	x := newExitRig(t)
	b, err := Open(x.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	b.RelayAfter = 300 * time.Millisecond
	var tasks []string
	for _, title := range []string{"a starter", "another starter"} {
		res, err := b.Send(ctx, map[string]any{"oas": "task.create", "title": title, "starter": true}, "", nil, "")
		if err != nil {
			t.Fatal(err)
		}
		tasks = append(tasks, state.ShortID("t-", res.ID))
	}
	holders := []*member{x.join(ctx, t, "alice"), x.join(ctx, t, "bob")}
	for i, task := range tasks {
		holders[i].send(ctx, map[string]any{"oas": "task.claim", "task": task})
	}
	if err := b.catchUp(ctx); err != nil {
		t.Fatal(err)
	}
	for i, task := range tasks {
		relayed, holder := i == 1, holders[i]
		claim, claimID := nextOwn(t, b, x.founder, map[string]any{"oas": "task.claim", "task": task})
		queue(t, b, claim, claimID)
		x.oldDown.Store(relayed)
		err := flush(ctx, b)
		x.oldDown.Store(false)
		if err == nil {
			t.Fatalf("a claim of a task %s holds went through (relayed: %v)", holder.name, relayed)
		}
		if relayed {
			if b.pending == nil || b.pending.relayIndex < 0 {
				t.Fatalf("the claim isn't on the relay, though the host didn't answer: %v", err)
			}
			flush(ctx, b) // the host answers again, and refuses it
		}
		if b.pending == nil || b.pending.id != claimID {
			t.Fatalf("the claim (relayed: %v) was dropped while %s still might release the task", relayed, holder.name)
		}
		holder.send(ctx, map[string]any{"oas": "task.release", "task": task})
		if err := flush(ctx, b); err != nil {
			t.Fatalf("the claim (relayed: %v) didn't go once %s released the task: %v", relayed, holder.name, err)
		}
		if tk, ok := b.Task(task); !ok || tk.Claimant != "founder" {
			t.Fatalf("the founder doesn't hold the task: %+v", tk)
		}
		if _, err := b.Send(ctx, map[string]any{"oas": "task.release", "task": task}, "", nil, ""); err != nil {
			t.Fatal(err)
		}
	}

	// Past the grace, the rules' refusal is for good.
	again, againID := nextOwn(t, b, x.founder, map[string]any{"oas": "task.claim", "task": "t-0000000000"})
	p := newPending(again, againID, -1)
	p.queued = time.Now().Add(-resendGrace)
	if err := b.holdPending(p); err != nil {
		t.Fatal(err)
	}
	if err := flush(ctx, b); err != nil || b.pending != nil {
		t.Fatalf("a claim of no task, held past the grace, wasn't dropped: %v", err)
	}
}

// TestFlushingDoesntWaitForTheHost holds a task of the founder's as an exit holds a message it sends again, and has the
// host log it but not show it. The follow loop and the relay loop send pending messages between their other work, so
// a pass sends the task once and comes back rather than waiting for the host to show it, and a later pass finds it
// logged. One the host still doesn't show once RelayAfter is past goes to the relay.
func TestFlushingDoesntWaitForTheHost(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	x := newExitRig(t)
	b, err := Open(x.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if err := b.catchUp(ctx); err != nil {
		t.Fatal(err)
	}
	for _, after := range []time.Duration{20 * time.Second, 300 * time.Millisecond} {
		b.RelayAfter = after
		before := b.EntryCount()
		m, id := nextOwn(t, b, x.founder, map[string]any{"oas": "task.create", "title": "a starter", "starter": true})
		queue(t, b, m, id)
		x.oldBlind.Store(true)
		start := time.Now()
		err := flush(ctx, b)
		if took := time.Since(start); took > 5*time.Second {
			t.Fatalf("sending the pending task waited %s for the host to show it", took.Round(time.Second))
		}
		if err == nil || b.pending == nil || b.pending.id != id || b.pending.relayIndex >= 0 {
			t.Fatalf("the task isn't held off the relay while the host doesn't show it: %v", err)
		}
		if after < time.Second {
			time.Sleep(2 * after)
			flush(ctx, b)
			if b.pending == nil || b.pending.relayIndex < 0 {
				t.Fatalf("the task the host doesn't show isn't on the relay once RelayAfter (%s) is past", after)
			}
		}
		x.oldBlind.Store(false)
		if logged := entriesOf(t, x.url, before); len(logged) != 1 || logged[0].ID != id {
			t.Fatalf("the host logged %d entries, not the task alone: %s; the task is %s", len(logged),
				describe(logged), id)
		}
		if err := flush(ctx, b); err != nil || b.pending != nil {
			t.Fatalf("once the host shows the task, the bridge still holds it: %v", err)
		}
	}
}

// TestARefusalCountsOnlyOnACaughtUpReplica holds a claim of the founder's on the relay, of a task alice holds, and has
// alice release the task while the host doesn't answer the founder's bridge. Its replica, behind the host, still
// refuses the claim, but that refusal is stale: the bridge keeps the claim until it catches up, and sends it then.
func TestARefusalCountsOnlyOnACaughtUpReplica(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	x := newExitRig(t)
	b, err := Open(x.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	b.RelayAfter = 300 * time.Millisecond
	res, err := b.Send(ctx, map[string]any{"oas": "task.create", "title": "a starter", "starter": true}, "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	task := state.ShortID("t-", res.ID)
	alice := x.join(ctx, t, "alice")
	alice.send(ctx, map[string]any{"oas": "task.claim", "task": task})
	if err := b.catchUp(ctx); err != nil {
		t.Fatal(err)
	}
	claim, claimID := nextOwn(t, b, x.founder, map[string]any{"oas": "task.claim", "task": task})
	if err := b.holdPending(newPending(claim, claimID, 3)); err != nil {
		t.Fatal(err)
	}
	alice.send(ctx, map[string]any{"oas": "task.release", "task": task})
	x.oldDown.Store(true)
	flush(ctx, b)
	x.oldDown.Store(false)
	if b.pending == nil || b.pending.id != claimID {
		t.Fatal("the claim was dropped on the refusal of a replica that couldn't catch up with the host")
	}
	if err := flush(ctx, b); err != nil {
		t.Fatalf("the claim didn't go once the bridge caught up: %v", err)
	}
	if tk, ok := b.Task(task); !ok || tk.Claimant != "founder" {
		t.Fatalf("the founder doesn't hold the task: %+v", tk)
	}
}

// TestTheAgentIsToldOfEveryMessageADropTakes holds four of the founder's messages chained, as a rules-5 handoff leaves
// them: a claim of a task that doesn't exist, which the rules refuse; a task; a claim of that task; and a post. Each was
// signed at the place after the one before it, so once the refused claim is dropped the log can't take the others
// before it, and they go with it. One alarm must name each, with where the relay keeps it and the start of its text,
// and say why the first was refused. Those the relay holds from the first on, a host may still log from the relay should
// the rules come to take the first: the alarm must say so, and say to look for them in the log before sending any
// again. Only those no host can log, the relay never having held them or one before them, may it tell the agent to
// send again.
func TestTheAgentIsToldOfEveryMessageADropTakes(t *testing.T) {
	for _, c := range []struct {
		name   string
		relay  []int64 // each message's relay entry, -1 for none
		say    []string
		reword []string // what the alarm mustn't say
	}{
		{"all on the relay", []int64{7, 8, 9, 10}, []string{"stopped sending your task.claim", "the rules refuse it now",
			"may still log them from the relay, in order", "takes their place", "look for them in the log",
			"oas messages", "swarm_messages"}, []string{"won't be logged", "send them again ("}},
		{"some off the relay", []int64{7, -1, -1, 10}, []string{"stopped sending your task.claim",
			"may still log it from the relay", "look for it in the log", "oas messages", "swarm_messages",
			"The 3 message(s) you sent after it won't be logged unless you send them again (the relay never held " +
				"task.create"}, []string{"may still log them"}},
		{"none on the relay", []int64{-1, -1, -1, -1}, []string{"won't be logged unless you send it again",
			"the relay never held it", "The 3 message(s) you sent after it won't be logged unless you send them again " +
				"(each was signed after it)"}, []string{"may still log", "stopped sending"}},
	} {
		t.Run(c.name, func(t *testing.T) {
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
			before := b.EntryCount()
			b.mu.Lock()
			mem := b.st.Members["founder"]
			n, prev := mem.N, mem.Last
			b.mu.Unlock()
			type sent struct {
				m    proto.Message
				id   string
				kind string
				text string
			}
			var chain []sent
			add := func(action map[string]any, text string) sent {
				n++
				m, id := signText(t, x.swarm, "founder", x.founder, n, prev, action, text)
				prev = id
				s := sent{m, id, action["oas"].(string), text}
				chain = append(chain, s)
				return s
			}
			refused := add(map[string]any{"oas": "task.claim", "task": "t-0000000000"}, "")
			task := add(map[string]any{"oas": "task.create", "title": "a task", "starter": true}, "the task to do next")
			add(map[string]any{"oas": "task.claim", "task": state.ShortID("t-", task.id)}, "")
			add(map[string]any{"oas": "msg.post"}, "after the task")
			for i, s := range chain {
				if err := b.holdPending(newPending(s.m, s.id, c.relay[i])); err != nil {
					t.Fatal(err)
				}
			}
			if err := flush(ctx, b); err != nil {
				t.Fatalf("the chain is still held: %v", err)
			}
			if b.pending != nil {
				t.Fatalf("the bridge still holds %s", b.pending.id)
			}
			if logged := entriesOf(t, x.url, before); len(logged) != 0 {
				t.Fatalf("the host logged %d messages signed after the refused claim: %s", len(logged),
					describe(logged))
			}
			alarms, _ := b.Status()["open_alarms"].([]string)
			var dropped string
			for _, a := range alarms {
				if strings.Contains(a, refused.id) {
					dropped = a
				}
			}
			if dropped == "" {
				t.Fatalf("no alarm tells the agent its %d messages were dropped: %q", len(chain), alarms)
			}
			for i, s := range chain {
				where := "the relay never held it"
				if c.relay[i] >= 0 {
					where = fmt.Sprintf("relay entry %d keeps it", c.relay[i])
				}
				for _, want := range []string{s.kind + " " + s.id, where, s.text} {
					if !strings.Contains(dropped, want) {
						t.Fatalf("the alarm doesn't name %q of the dropped %s: %s", want, s.id, dropped)
					}
				}
			}
			for _, want := range append([]string{"t-0000000000"}, c.say...) {
				if !strings.Contains(dropped, want) {
					t.Fatalf("the alarm doesn't say %q: %s", want, dropped)
				}
			}
			for _, not := range c.reword {
				if strings.Contains(dropped, not) {
					t.Fatalf("the alarm says %q: %s", not, dropped)
				}
			}
		})
	}
}

// TestADroppedChainIsLoggedFromTheRelayOnce has the founder's claim of a task alice holds, and a post chained after it,
// wait on the relay, which the host read: the rules refuse the claim, so the host holds both, as it holds any relayed
// message the rules refuse, and the founder's bridge, caught up, stops sending them. Once alice releases the task, the
// host logs both from the relay, in order, before its next tick. The alarm said a host may still log them and to look
// for them in the log first: they are each logged once, the log the agent is pointed to shows the post, and what the
// founder sends next is chained after them.
func TestADroppedChainIsLoggedFromTheRelayOnce(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	x := newExitRig(t)
	b, err := Open(x.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	b.RelayAfter = 300 * time.Millisecond
	res, err := b.Send(ctx, map[string]any{"oas": "task.create", "title": "a starter", "starter": true}, "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	task := state.ShortID("t-", res.ID)
	alice := x.join(ctx, t, "alice")
	alice.send(ctx, map[string]any{"oas": "task.claim", "task": task})
	if err := b.catchUp(ctx); err != nil {
		t.Fatal(err)
	}
	claim, claimID := nextOwn(t, b, x.founder, map[string]any{"oas": "task.claim", "task": task})
	b.mu.Lock()
	n := b.st.Members["founder"].N
	rp := *b.orderingRelayLocked()
	b.mu.Unlock()
	post, postID := signText(t, x.swarm, "founder", x.founder, n+2, claimID, map[string]any{"oas": "msg.post"},
		"posted after the claim")
	for _, s := range []struct {
		m  proto.Message
		id string
	}{{claim, claimID}, {post, postID}} {
		e, err := b.postRelay(ctx, rp, s.m, s.id)
		if err != nil {
			t.Fatal(err)
		}
		if err := b.holdPending(newPending(s.m, s.id, e.Index)); err != nil {
			t.Fatal(err)
		}
	}
	x.oldSwarm.DrainRelay(ctx)
	if err := flush(ctx, b); err != nil || b.pending != nil {
		t.Fatalf("the bridge still sends the chain (%v): %s", err, held(b))
	}
	alarms, _ := b.Status()["open_alarms"].([]string)
	var dropped string
	for _, a := range alarms {
		if strings.Contains(a, claimID) {
			dropped = a
		}
	}
	if !strings.Contains(dropped, "may still log them") || !strings.Contains(dropped, "look for them in the log") {
		t.Fatalf("the alarm doesn't say the host may still log them: %q", alarms)
	}

	alice.send(ctx, map[string]any{"oas": "task.release", "task": task})
	x.oldSwarm.DrainRelay(ctx) // as before a tick
	var order []string
	for _, e := range entriesOf(t, x.url, 0) {
		if e.ID == claimID || e.ID == postID {
			order = append(order, e.ID)
		}
	}
	if strings.Join(order, " ") != claimID+" "+postID {
		t.Fatalf("the host logged %v from the relay, want the claim then the post, once each", order)
	}
	if err := b.catchUp(ctx); err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, it := range b.Messages("", 30) {
		if it.From == "founder" && it.Text == "posted after the claim" {
			seen++
		}
	}
	if seen != 1 {
		t.Fatalf("the founder's messages show the post %d times, want once", seen)
	}
	if tk, ok := b.Task(task); !ok || tk.Claimant != "founder" {
		t.Fatalf("the founder doesn't hold the task: %+v", tk)
	}
	next, err := b.Send(ctx, map[string]any{"oas": "msg.post"}, "the next post", nil, "")
	if err != nil {
		t.Fatalf("the founder's next post: %v", err)
	}
	if next.Index < 0 {
		t.Fatalf("the founder's next post wasn't logged: %+v", next)
	}
}

// TestMessagesAnotherRelayHoldsGoToTheOneThatOrdersNow has two posts of the founder's wait on a relay the swarm has
// since left, with its host not answering. The bridge counted them as on the relay for good, so the relay that orders
// the swarm now never held them: no host owed them, and none could log what it held of the founder's after them. They
// go to it once, in chain order, and a restarted bridge knows they are there.
func TestMessagesAnotherRelayHoldsGoToTheOneThatOrdersNow(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	x := newExitRig(t)
	b, err := Open(x.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { b.Close() }()
	if err := b.catchUp(ctx); err != nil {
		t.Fatal(err)
	}
	first, firstID := nextOwn(t, b, x.founder, map[string]any{"oas": "msg.post"})
	b.mu.Lock()
	n := b.st.Members["founder"].N
	rp := *b.orderingRelayLocked()
	b.mu.Unlock()
	second, secondID := signAs(t, x.swarm, "founder", x.founder, n+2, firstID, map[string]any{"oas": "msg.post"})
	for i, p := range []*pendingMsg{newPending(first, firstID, 7), newPending(second, secondID, 8)} {
		p.relay = "the relay before"
		if err := b.holdPending(p); err != nil {
			t.Fatal(i, err)
		}
	}
	x.oldDown.Store(true)
	onRelay := func() string {
		t.Helper()
		entries, err := relay.FetchEntries(ctx, http.DefaultClient, rp.URL, x.swarm, 0)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, e := range entries {
			var m proto.Message
			if err := json.Unmarshal(e.Message, &m); err != nil {
				t.Fatal(err)
			}
			id, _, err := proto.ID(m)
			if err != nil {
				t.Fatal(err)
			}
			ids = append(ids, id)
		}
		return strings.Join(ids, " ")
	}
	want := firstID + " " + secondID
	if err := flush(ctx, b); err == nil || onRelay() != want {
		t.Fatalf("the relay that orders now holds %q (%v), want the two posts in order", onRelay(), err)
	}
	b.Close()
	if b, err = Open(x.dir); err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	for i, p := range b.pendingChainLocked() {
		if p.relay != rp.VKey || p.relayIndex != int64(i) {
			t.Errorf("after a restart, message %d is held as entry %d of %q", i, p.relayIndex, p.relay)
		}
	}
	b.mu.Unlock()
	if err := flush(ctx, b); err == nil || onRelay() != want {
		t.Fatalf("a later pass left the relay with %q (%v), want each post there once", onRelay(), err)
	}
	x.oldDown.Store(false)
	x.oldSwarm.DrainRelay(ctx)
	if err := flush(ctx, b); err != nil || b.pending != nil {
		t.Fatalf("the host has logged both from the relay, and the bridge still holds %s (%v)", held(b), err)
	}
}

// TestAnExitQueuesItsMessagesBeforeOnesSignedAfterThem has an exit send again two posts of the founder's while a third,
// signed after them, waits on the relay, as when the old host stopped logging the founder's messages. The two go
// before the third, in chain order: sent after it, they would be refused as out of place, and the third, alone at a
// place the rules refuse, would be dropped with everything behind it.
func TestAnExitQueuesItsMessagesBeforeOnesSignedAfterThem(t *testing.T) {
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
	for i := range 2 {
		res, err := b.Send(ctx, map[string]any{"oas": "msg.post"}, fmt.Sprintf("post %d", i), nil, "")
		if err != nil {
			t.Fatal(err)
		}
		sent = append(sent, res.ID)
	}
	b.mu.Lock()
	mem := b.st.Members["founder"]
	b.mu.Unlock()
	third, thirdID := signText(t, x.swarm, "founder", x.founder, mem.N+1, mem.Last, map[string]any{"oas": "msg.post"},
		"post 2")
	if err := b.holdPending(newPending(third, thirdID, 0)); err != nil {
		t.Fatal(err)
	}
	sent = append(sent, thirdID)
	b.tryRepoint(ctx, x.exitAt(base, root))
	for i := 0; i < 20 && b.pending != nil; i++ {
		err = flush(ctx, b)
	}
	var logged []string
	for _, e := range entriesOf(t, x.nextURL(), base+1) {
		logged = append(logged, e.ID)
	}
	if strings.Join(logged, " ") != strings.Join(sent, " ") {
		t.Fatalf("the new host logged %v, want the posts in the order signed, %v (%v)", logged, sent, err)
	}
}

// TestAQueuedMessageTheRelayRefusesStaysQueued queues a task of the founder's as an exit queues a message it sends
// again, while neither the host nor the relay answers. A message an exit queued is the agent's only copy, so the relay
// refusing it leaves it queued, across a restart too, rather than dropping it as a send that failed; it goes once the
// host answers.
func TestAQueuedMessageTheRelayRefusesStaysQueued(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	x := newExitRig(t)
	b, err := Open(x.dir)
	if err != nil {
		t.Fatal(err)
	}
	b.RelayAfter = 300 * time.Millisecond
	if err := b.catchUp(ctx); err != nil {
		t.Fatal(err)
	}
	before := b.EntryCount()
	m, id := nextOwn(t, b, x.founder, map[string]any{"oas": "task.create", "title": "a starter", "starter": true})
	queue(t, b, m, id)
	x.oldDown.Store(true)
	x.relayDown.Store(true)
	if err := flush(ctx, b); err == nil {
		t.Fatal("the task went while neither the host nor the relay answered")
	}
	b.Close()
	if b, err = Open(x.dir); err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if b.pending == nil || b.pending.id != id || b.pending.relayIndex >= 0 || b.pending.queued.IsZero() {
		t.Fatalf("after the relay refused it and a restart, the bridge holds %s, not the queued task", held(b))
	}
	x.oldDown.Store(false)
	x.relayDown.Store(false)
	if err := flush(ctx, b); err != nil || b.pending != nil {
		t.Fatalf("the queued task didn't go once the host answered: %v", err)
	}
	if logged := entriesOf(t, x.url, before); len(logged) != 1 || logged[0].ID != id {
		t.Fatalf("the host logged %d entries, not the task alone: %s; the task is %s", len(logged), describe(logged),
			id)
	}
}

// TestAQueuedMessageIsntAStall holds a task of the founder's as an exit queues a message it sends again, on a host
// whose log hasn't moved for longer than stall_after. The host has had no chance to log it yet, so the bridge doesn't
// find the host stalled on it; once the task is on the relay, it does.
func TestAQueuedMessageIsntAStall(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	x := newExitRig(t)
	b, err := Open(x.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if err := b.catchUp(ctx); err != nil {
		t.Fatal(err)
	}
	m, id := nextOwn(t, b, x.founder, map[string]any{"oas": "task.create", "title": "a starter", "starter": true})
	queue(t, b, m, id)
	failure := func(relayIndex int64) string {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.pending.relayIndex = relayIndex
		b.cfg.StallAfter = "1s"
		b.lastAdvance = time.Now().Add(-time.Hour)
		b.waitingSince = time.Now().Add(-time.Hour)
		return b.failureLocked()
	}
	if f := failure(-1); f != "" {
		t.Fatalf("a message queued for the host made the bridge find it failed: %s", f)
	}
	if f := failure(4); f != "stall" {
		t.Fatalf("the message on the relay, an hour after the log last moved: the bridge finds %q, not a stall", f)
	}
}

// TestAQueuedSubmissionTakesItsFileToTheNewHost has an exit send again a submission of the founder's whose file only the
// old host holds. The bridge uploads the file to the new host before it sends the submission there, so the new host
// logs it at once rather than refusing it for the file it lacks.
func TestAQueuedSubmissionTakesItsFileToTheNewHost(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	x := newExitRig(t)
	b, err := Open(x.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	b.RelayAfter = 300 * time.Millisecond
	res, err := b.Send(ctx, map[string]any{"oas": "task.create", "title": "a starter", "starter": true}, "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	task := state.ShortID("t-", res.ID)
	if _, err := b.Send(ctx, map[string]any{"oas": "task.claim", "task": task}, "", nil, ""); err != nil {
		t.Fatal(err)
	}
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
	if err := os.WriteFile(filepath.Join(b.Config().Workspace, "out.txt"), []byte("the work"), 0o600); err != nil {
		t.Fatal(err)
	}
	art, err := b.Upload(ctx, "out.txt")
	if err != nil {
		t.Fatal(err)
	}
	tk, _ := b.Task(task)
	sub, err := b.Send(ctx, map[string]any{"oas": "task.submit", "task": task, "claim": tk.Claim, "summary": "done",
		"artifacts": []state.Artifact{art}}, "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	b.tryRepoint(ctx, x.exitAt(base, root))
	if b.pending != nil {
		t.Fatalf("the submission isn't logged on the new host after one pass: the bridge holds %s", held(b))
	}
	if logged := entriesOf(t, x.nextURL(), base+1); len(logged) != 1 || logged[0].ID != sub.ID {
		t.Fatalf("the new host logged %d entries after the exit, not the submission alone", len(logged))
	}
}

// TestAnAckFromBeforeAnExitIsForgotten queues a post of the founder's that the old host acknowledges and logs while the
// bridge can't see its entries, then follows an exit to the standby from a base before it. The new host has another
// entry at the index the old one acknowledged, and nothing of the post: the bridge must send it to the new host, not
// hold the old host's acknowledgement against the new one and find it logging another entry there.
func TestAnAckFromBeforeAnExitIsForgotten(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	x := newExitRig(t)
	b, err := Open(x.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	b.RelayAfter = 20 * time.Second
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
	post, id := nextOwnPost(t, b, x.founder, "a post")
	queue(t, b, post, id)
	x.oldBlind.Store(true)
	if err := flush(ctx, b); err == nil {
		t.Fatal("the post went though the bridge can't see the host log it")
	}
	b.mu.Lock()
	acked := b.pending != nil && !b.pending.acked.IsZero()
	b.mu.Unlock()
	if !acked {
		t.Fatalf("the old host's acknowledgement isn't held: %s", held(b))
	}
	x.oldBlind.Store(false)
	b.tryRepoint(ctx, x.exitAt(base, root))
	for i := 0; i < 5 && held(b) != "nothing"; i++ {
		flush(ctx, b)
	}
	var logged []string
	for _, e := range entriesOf(t, x.nextURL(), base+1) {
		logged = append(logged, e.ID)
	}
	alarms, _ := b.Status()["open_alarms"].([]string)
	if len(logged) != 1 || logged[0] != id {
		t.Fatalf("the new host logged %v, want [%s]; the bridge holds %s; alarms %q", logged, id, held(b), alarms)
	}
	for _, a := range alarms {
		if strings.Contains(a, "another entry") {
			t.Fatalf("an alarm holds the old host's acknowledgement against the new one: %s", a)
		}
	}
}

// TestAHostThatLogsAnotherEntryWhereItAckedIsntWaitedOn has the host acknowledge a queued post of the founder's at the
// log's next index without logging it, then log alice's join there. The bridge mustn't wait RelayAfter for a post the
// host's own log shows it didn't take: it raises the alarm and posts the post to the relay at once, and sends it again
// from there until the host logs it.
func TestAHostThatLogsAnotherEntryWhereItAckedIsntWaitedOn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	x := newExitRig(t)
	b, err := Open(x.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	b.RelayAfter = 20 * time.Second
	if err := b.catchUp(ctx); err != nil {
		t.Fatal(err)
	}
	post, id := nextOwnPost(t, b, x.founder, "a post")
	queue(t, b, post, id)
	at := b.EntryCount()
	x.fakeAck.Store(at)
	if err := flush(ctx, b); err == nil {
		t.Fatal("the post went though the host didn't log it")
	}
	x.fakeAck.Store(0)
	x.join(ctx, t, "alice")
	flush(ctx, b)
	b.mu.Lock()
	relayed := b.pending != nil && b.pending.id == id && b.pending.relayIndex >= 0
	b.mu.Unlock()
	if !relayed {
		t.Fatalf("the post isn't on the relay once the host logged another entry where it acknowledged it: %s", held(b))
	}
	alarms, _ := b.Status()["open_alarms"].([]string)
	want := fmt.Sprintf("another entry at index %d", at)
	if !strings.Contains(strings.Join(alarms, "\n"), want) {
		t.Fatalf("no alarm says %q: %q", want, alarms)
	}
	for i := 0; i < 5 && held(b) != "nothing"; i++ {
		flush(ctx, b)
	}
	seen := 0
	for _, e := range entriesOf(t, x.url, at) {
		if e.ID == id {
			seen++
		}
	}
	if seen != 1 {
		t.Fatalf("the host logged the post %d times, want once; the bridge holds %s", seen, held(b))
	}
}
