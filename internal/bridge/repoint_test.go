package bridge

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/beacon"
	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
	sumtlog "golang.org/x/mod/sumdb/tlog"
)

// pageHost serves a log's entries, a checkpoint, consistency proofs and a card, as a host does, and counts the pages
// asked for that would bring entries from past on. With push, an event stream sends those of its entries from the
// reader's size on in one event, then ends.
type pageHost struct {
	log   atomic.Pointer[[]host.Entry]
	past  int64
	asked atomic.Int64
	note  atomic.Pointer[[]byte]
	card  atomic.Pointer[[]byte]
	push  atomic.Pointer[[]host.Entry]
	open  func() // run as an event stream opens
}

func (h *pageHost) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case strings.HasSuffix(r.URL.Path, "/entries"):
		from, _ := strconv.ParseInt(r.URL.Query().Get("from"), 10, 64)
		out, entries := []host.Entry{}, *h.log.Load()
		if from < int64(len(entries)) {
			out = entries[from:]
			if limit, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && limit > 0 && limit < len(out) {
				out = out[:limit]
			}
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
	case strings.HasSuffix(r.URL.Path, "/proof"):
		from, _ := strconv.ParseInt(r.URL.Query().Get("from"), 10, 64)
		to, _ := strconv.ParseInt(r.URL.Query().Get("to"), 10, 64)
		entries := *h.log.Load()
		if from <= 0 || to < from || to > int64(len(entries)) {
			http.Error(w, "bad range", http.StatusBadRequest)
			return
		}
		var tree tlog.Tree
		for _, e := range entries[:to] {
			tree.Add(tlog.LeafFor(e.Message))
		}
		p, err := tree.ConsistencyProof(to, from)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		json.NewEncoder(w).Encode(p)
	case strings.HasSuffix(r.URL.Path, "/agent-card.json") && h.card.Load() != nil:
		w.Write(*h.card.Load())
	case strings.HasSuffix(r.URL.Path, "/events") && h.push.Load() != nil:
		if h.open != nil {
			h.open()
		}
		from, _ := strconv.ParseInt(r.URL.Query().Get("from"), 10, 64)
		out := []host.Entry{}
		for _, e := range *h.push.Load() {
			if e.Index >= from {
				out = append(out, e)
			}
		}
		var data bytes.Buffer
		enc := json.NewEncoder(&data)
		enc.SetEscapeHTML(false)
		enc.Encode(out)
		w.Write([]byte("event: entries\ndata: " + strings.TrimSuffix(data.String(), "\n") + "\n\n"))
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

// frozenExit is a rules-5 committee's log frozen for member-a, and the exit to member-b that the members took from a
// base below it: the host's last final checkpoint covered base entries, then it logged a tick and the epoch.end that
// froze the log. The relay holds the members' exit notice and, after it, member-a's host.move of the whole frozen log,
// which member-a posts once that log's checkpoint is cosigned. member-a's copy serves the frozen log; member-b serves
// the log the exit began, from its host.exit at the base.
type frozenExit struct {
	path       string
	g          *loadLog
	frozen     []host.Entry // the frozen log
	next       []host.Entry // member-b's log: the frozen log's first base entries, its host.exit and its ticks
	base       int64
	exit, move state.ExitStatement
	notices    []*RelayedEntry // the relay's notices of tenure 1: the exit's, then the move
	hostURL    string          // the host the log froze under, which serves nothing now
	hostKey    string
	hostVKey   string
	nextURL    string
	nextNotes  *tlog.Signer
	copyA      *pageHost // member-a's copy of the frozen log, at /s/… and /standby/v1/… alike
	nextB      *pageHost // member-b's swarm
	down       atomic.Bool
	hold       atomic.Pointer[heldPage]
}

// heldPage holds member-a's copy's first answer from the base on until released, and says when it was asked.
type heldPage struct {
	asked, release chan struct{}
	once           sync.Once
}

func newFrozenExit(t *testing.T) *frozenExit {
	t.Helper()
	x := &frozenExit{copyA: &pageHost{}, nextB: &pageHost{}}
	none := []host.Entry{}
	x.copyA.log.Store(&none)
	x.nextB.log.Store(&none)
	copyA := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h := x.hold.Load(); h != nil {
			if from, _ := strconv.ParseInt(r.URL.Query().Get("from"), 10, 64); from >= x.base {
				h.once.Do(func() { close(h.asked) })
				<-h.release
			}
		}
		x.copyA.ServeHTTP(w, r)
	}))
	t.Cleanup(copyA.Close)
	nextB := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if x.down.Load() {
			panic(http.ErrAbortHandler) // the connection drops, as a host killed right after it took over
		}
		x.nextB.ServeHTTP(w, r)
	}))
	t.Cleanup(nextB.Close)
	old := httptest.NewServer(http.NotFoundHandler()) // the host the log froze under, and the relay
	t.Cleanup(old.Close)
	x.hostURL, x.nextURL = old.URL, "http://"+nextB.Listener.Addr().String()

	x.path = filepath.Join(t.TempDir(), "log.jsonl")
	g := newLoadLog(t, x.path, 13)
	x.g = g
	var sbs []state.Standby
	var keys []ed25519.PrivateKey
	for i, name := range []string{"member-a", "member-b"} {
		k := g.key()
		notes, err := tlog.NewSigner(name, k)
		if err != nil {
			t.Fatal(err)
		}
		url := []string{"http://" + copyA.Listener.Addr().String(), x.nextURL}[i]
		sbs = append(sbs, state.Standby{Name: name, URL: url, Key: proto.DIDKey(k.Public().(ed25519.PublicKey)),
			VKey: notes.VKey})
		keys = append(keys, k)
		if name == "member-b" {
			x.nextNotes = notes
		}
	}
	relayNotes, err := tlog.NewSigner("relay.example", g.key())
	if err != nil {
		t.Fatal(err)
	}
	founder := &loadActor{id: "founder", key: g.key()}
	x.hostKey = proto.DIDKey(g.host.key.Public().(ed25519.PublicKey))
	gen := state.Genesis{Kind: "swarm.genesis", Name: "handoff", Goal: "Hand the log on", Join: state.Join{Mode: "open"},
		HostKey: x.hostKey, Rules: 5,
		Policy: state.Policy{Voting: "all", Standbys: sbs, Committee: &state.Committee{EpochRounds: 80, HandoffRounds: 40},
			Relay: &state.Relay{Name: "relay.example", URL: old.URL, VKey: relayNotes.VKey},
			Beacon: &state.Beacon{ChainHash: strings.Repeat("0b", 32), PublicKey: g.chain.PublicKeyHex(), Period: 3,
				Scheme: beacon.Scheme}}}
	if !g.send(founder, gen, "", nil) {
		t.Fatal("genesis refused")
	}
	member := &loadActor{id: "load-0", key: g.key()}
	g.byID[member.id] = member
	if !g.send(member, map[string]any{"oas": "member.join", "harness": "scripted"}, "", nil) {
		t.Fatal("join refused")
	}
	g.tickAt(100)
	g.tickAt(120)
	x.base = g.n
	atBase := g.st.Clone()
	g.tickAt(140) // past the host's last final checkpoint
	if !g.send(g.host, map[string]any{"oas": "epoch.end", "round": 160,
		"signature": hex.EncodeToString(g.chain.Sign(160))}, "", nil) || g.st.Moving == nil ||
		g.st.Moving.Name != "member-a" {
		t.Fatal("the log isn't frozen for member-a")
	}
	if err := g.w.Flush(); err != nil {
		t.Fatal(err)
	}
	x.frozen = readLog(t, x.path)
	n := int64(len(x.frozen))
	rootOf := func(es []host.Entry) sumtlog.Hash {
		var tree tlog.Tree
		for _, e := range es {
			tree.Add(tlog.LeafFor(e.Message))
		}
		root, err := tree.Root(int64(len(es)))
		if err != nil {
			t.Fatal(err)
		}
		return root
	}
	baseRoot, frozenRoot := rootOf(x.frozen[:x.base]), rootOf(x.frozen)
	x.exit = state.ExitStatement{Swarm: g.st.SwarmID, Tenure: 1, BaseSize: x.base,
		BaseRoot: base64.StdEncoding.EncodeToString(baseRoot[:]), Target: sbs[1]}
	x.move = state.ExitStatement{Swarm: g.st.SwarmID, Tenure: 1, BaseSize: n,
		BaseRoot: base64.StdEncoding.EncodeToString(frozenRoot[:]), Target: sbs[0]}

	// member-b's log, from the state at the base.
	nextPath := filepath.Join(t.TempDir(), "next.jsonl")
	f, err := os.Create(nextPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	g.w = bufio.NewWriter(f)
	g.enc = json.NewEncoder(g.w)
	g.enc.SetEscapeHTML(false)
	g.st, g.n = atBase, x.base
	var sigs []proto.Message
	for _, a := range []*loadActor{founder, member} {
		sig, err := exitcert.Sign(x.exit, a.id, a.key)
		if err != nil {
			t.Fatal(err)
		}
		sigs = append(sigs, sig)
	}
	b := &loadActor{id: "host", key: keys[1]}
	if !g.send(b, map[string]any{"oas": "host.exit", "swarm": x.exit.Swarm, "tenure": x.exit.Tenure,
		"base_size": x.exit.BaseSize, "base_root": x.exit.BaseRoot, "target": x.exit.Target, "signatures": sigs,
		"round": 180, "signature": hex.EncodeToString(g.chain.Sign(180))}, "", nil) {
		t.Fatal("member-b's host.exit refused")
	}
	for _, round := range []uint64{200, 220, 240} {
		if !g.send(b, map[string]any{"oas": "clock.tick", "round": round,
			"signature": hex.EncodeToString(g.chain.Sign(round)), "root": g.st.Root()}, "", nil) {
			t.Fatalf("member-b's tick at %d refused", round)
		}
	}
	if err := g.w.Flush(); err != nil {
		t.Fatal(err)
	}
	x.next = append(append([]host.Entry(nil), x.frozen[:x.base]...), readLog(t, nextPath)...)
	if int64(len(x.next)) <= n {
		t.Fatalf("member-b's log holds %d entries, not past the frozen log's %d", len(x.next), n)
	}

	// The relay's notices of tenure 1: a member's exit at the base, then member-a's move of the frozen log.
	hostNotes, err := tlog.NewSigner("host.example", g.host.key)
	if err != nil {
		t.Fatal(err)
	}
	x.hostVKey = hostNotes.VKey
	origin := "host.example/s/" + g.st.SwarmID + "/0"
	exitNote, err := hostNotes.Checkpoint(origin, x.base, baseRoot)
	if err != nil {
		t.Fatal(err)
	}
	moveNote, err := hostNotes.Checkpoint(origin, n, frozenRoot)
	if err != nil {
		t.Fatal(err)
	}
	notice := func(a *loadActor, kind string, action map[string]any, round uint64) *RelayedEntry {
		m, err := proto.NewMessage(g.st.SwarmID, action, "")
		if err != nil {
			t.Fatal(err)
		}
		if err := proto.Sign(&m, proto.Meta{Swarm: g.st.SwarmID, Author: a.id}, a.key); err != nil {
			t.Fatal(err)
		}
		return &RelayedEntry{Author: a.id, Kind: kind, Round: round, m: m,
			key: proto.DIDKey(a.key.Public().(ed25519.PublicKey))}
	}
	x.notices = []*RelayedEntry{
		notice(founder, "host.failure", map[string]any{"oas": "host.failure", "kind": "handoff", "statement": x.exit,
			"base_note": string(exitNote)}, 180),
		notice(&loadActor{id: "member-a", key: keys[0]}, "host.move", map[string]any{"oas": "host.move",
			"statement": x.move, "base_note": string(moveNote)}, 190),
	}

	x.copyA.past = x.base
	x.copyA.log.Store(&x.frozen)
	copyA.Start()
	nextB.Start()
	return x
}

// membership opens load-0's bridge holding the frozen log's first n entries, following the host it froze under, with
// the relay's notices of tenure 1 read.
func (x *frozenExit) membership(t *testing.T, n int64) *Bridge {
	t.Helper()
	dir := loadMembership(t, x.path, x.g, n)
	cfg, err := ReadConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg.SwarmURL, cfg.HostKey, cfg.HostVKey = x.hostURL+"/s/handoff", x.hostKey, x.hostVKey
	if err := WriteConfig(dir, cfg); err != nil {
		t.Fatal(err)
	}
	b, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	b.mu.Lock()
	b.exitMsgs = x.notices
	b.mu.Unlock()
	return b
}

// follow has the membership follow the exit to member-b, as tryRepoint does once member-b serves its host.exit.
func (x *frozenExit) follow(b *Bridge) {
	b.sendMu.Lock()
	defer b.sendMu.Unlock()
	b.repointTo(ExitCert{Statement: x.exit}, x.nextURL+"/s/handoff", x.exit.Target.Key, x.exit.Target.VKey, "")
}

// serveNext has member-b serve its log and sign it.
func (x *frozenExit) serveNext(t *testing.T) {
	t.Helper()
	var tree tlog.Tree
	for _, e := range x.next {
		tree.Add(tlog.LeafFor(e.Message))
	}
	root, err := tree.Root(int64(len(x.next)))
	if err != nil {
		t.Fatal(err)
	}
	note, err := x.nextNotes.Checkpoint("member-b/s/"+x.exit.Swarm+"/1", int64(len(x.next)), root)
	if err != nil {
		t.Fatal(err)
	}
	x.nextB.log.Store(&x.next)
	x.nextB.note.Store(&note)
	x.down.Store(false)
}

// TestAMoveAnExitSupersededCarriesNothingBack has the members leave the host by an exit to member-b from a base below
// the log the host froze for member-a, member-b drop every connection right after it took over, and the relay pass
// that follows the switch read the relay's notices of the tenure: the exit's, which the replica cut back to its base
// no longer checks, and member-a's host.move of the whole frozen log, a base past the replica. The pass used to carry
// the replica up to the move's base from member-a's copy, putting back the frozen log's tick and epoch.end the exit
// cut: every member's replica then found member-b's entries against the rules ("the swarm is moving to" member-a)
// and its checkpoints a FORK, for good.
func TestAMoveAnExitSupersededCarriesNothingBack(t *testing.T) {
	x := newFrozenExit(t)
	b := x.membership(t, int64(len(x.frozen)))
	ctx := context.Background()
	x.down.Store(true)
	x.follow(b)
	if err := b.catchUp(ctx); err == nil {
		t.Fatal("caught up with a new host that drops every connection")
	}
	b.progressExit(ctx) // the relay pass right after the switch
	if n, asked := b.EntryCount(), x.copyA.asked.Load(); n != x.base || asked != 0 {
		t.Fatalf("after the exit's cut and a relay pass the replica holds %d entries, want %d; member-a's copy was "+
			"asked for the frozen log past the base %d times", n, x.base, asked)
	}
	x.takesNext(t, b)
}

// TestARestartAfterAnExitsCutCarriesNothingBack is TestAMoveAnExitSupersededCarriesNothingBack with the bridge
// restarted between the cut and the relay pass, as people restart bridges while the new host is down: the restarted
// bridge must still know which exit it followed, or the pass carries the frozen log back from member-a's copy.
func TestARestartAfterAnExitsCutCarriesNothingBack(t *testing.T) {
	x := newFrozenExit(t)
	b := x.membership(t, int64(len(x.frozen)))
	ctx := context.Background()
	x.down.Store(true)
	x.follow(b)
	b.Close()
	b, err := Open(b.Dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	b.mu.Lock()
	b.exitMsgs = x.notices
	b.mu.Unlock()
	if err := b.catchUp(ctx); err == nil {
		t.Fatal("caught up with a new host that drops every connection")
	}
	b.progressExit(ctx)
	if n, asked := b.EntryCount(), x.copyA.asked.Load(); n != x.base || asked != 0 || hasAlarm(b, "FORK") ||
		hasAlarm(b, "breaks the rules") {
		t.Fatalf("after the exit's cut, a restart and a relay pass the replica holds %d entries, want %d; member-a's "+
			"copy was asked for the frozen log past the base %d times; alarms %v", n, x.base, asked, b.alarms)
	}
	x.takesNext(t, b)
}

// takesNext has member-b serve again and checks that the membership's replica takes member-b's log, with no FORK and
// no entry against the rules.
func (x *frozenExit) takesNext(t *testing.T, b *Bridge) {
	t.Helper()
	ctx := context.Background()
	x.serveNext(t)
	b.progressExit(ctx)
	if err := b.catchUp(ctx); err != nil {
		t.Fatalf("catching up with member-b once it serves: %v", err)
	}
	b.mu.Lock()
	n, exit := b.entries.len(), b.holdsLocked(x.base, x.next[x.base].ID)
	b.mu.Unlock()
	if n != int64(len(x.next)) || !exit {
		t.Fatalf("the replica holds %d entries, want member-b's %d; member-b's host.exit at the base: %v", n,
			len(x.next), exit)
	}
	if err := b.CheckCheckpoint(ctx); err != nil {
		t.Fatalf("member-b's checkpoint of its log: %v", err)
	}
	if hasAlarm(b, "FORK") || hasAlarm(b, "breaks the rules") {
		t.Fatalf("following member-b: %v", b.alarms)
	}
}

// TestACarryFetchedBeforeTheReplicaMovedOnIsDropped checks that a carry is applied only to the replica it was fetched
// for: not once the membership followed an exit between the fetch and its apply, nor once the replica took the
// notice's tenure meanwhile from the host it follows, as a catch-up beside the relay pass may. Applied, the first put
// the frozen log's suffix back past the exit's base, and the second found the host's own entries a FORK.
func TestACarryFetchedBeforeTheReplicaMovedOnIsDropped(t *testing.T) {
	for _, moved := range []string{"followed the exit", "took the tenure"} {
		t.Run(moved, func(t *testing.T) {
			x := newFrozenExit(t)
			b := x.membership(t, x.base)
			ctx := context.Background()
			want := x.base
			if moved == "took the tenure" {
				// Pointed at member-b already, as a restart leaves a membership that followed the exit before its
				// replica took member-b's host.exit.
				x.serveNext(t)
				b.mu.Lock()
				b.cfg.SwarmURL, b.cfg.HostKey, b.cfg.HostVKey = x.nextURL+"/s/handoff", x.exit.Target.Key,
					x.exit.Target.VKey
				b.mu.Unlock()
				want = int64(len(x.next))
			}
			h := &heldPage{asked: make(chan struct{}), release: make(chan struct{})}
			release := sync.OnceFunc(func() { close(h.release) })
			t.Cleanup(release)
			x.hold.Store(h)
			done := make(chan struct{})
			go func() { defer close(done); b.fetchCarried(ctx, x.move) }()
			<-h.asked
			if moved == "followed the exit" {
				x.follow(b)
			} else if err := b.catchUp(ctx); err != nil {
				t.Fatal(err)
			}
			release()
			<-done
			b.mu.Lock()
			n := b.entries.len()
			b.mu.Unlock()
			if n != want || hasAlarm(b, "FORK") {
				t.Fatalf("the replica holds %d entries, want %d; alarms %v", n, want, b.alarms)
			}
		})
	}
}
