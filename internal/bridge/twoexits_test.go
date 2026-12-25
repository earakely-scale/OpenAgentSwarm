package bridge

import (
	"bufio"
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
	"sync/atomic"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/beacon"
	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// exitChain writes a rules-5 committee's logs across tenures, each served by its host as a pageHost: the genesis host
// (host.example), member-b and member-a, each a standby too, so an exit may lead back to a host the swarm left. The
// committee's rotation has member-a lead epoch 2 (rounds 160 to 239) and the genesis host epoch 3. The relay's notices
// and signatures go to every membership it opens, as a relay pass reads them.
type exitChain struct {
	t       *testing.T
	g       *loadLog
	path    string // tenure 0's log, as the genesis host wrote it
	founder *loadActor
	member  *loadActor // load-0, whose bridge the tests open
	sbs     map[string]state.Standby
	keys    map[string]ed25519.PrivateKey
	notes   map[string]*tlog.Signer
	hosts   map[string]*pageHost
	gone    map[string]*atomic.Bool // a host that answers but serves the swarm no more
	notices []*RelayedEntry
}

func newExitChain(t *testing.T) *exitChain {
	t.Helper()
	c := &exitChain{t: t, sbs: map[string]state.Standby{}, keys: map[string]ed25519.PrivateKey{},
		notes: map[string]*tlog.Signer{}, hosts: map[string]*pageHost{}, gone: map[string]*atomic.Bool{}}
	c.path = filepath.Join(t.TempDir(), "log.jsonl")
	g := newLoadLog(t, c.path, 17)
	c.g = g
	relay := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(relay.Close)
	var sbs []state.Standby
	for _, name := range []string{"host.example", "member-b", "member-a"} {
		k := g.host.key
		if name != "host.example" {
			k = g.key()
		}
		notes, err := tlog.NewSigner(name, k)
		if err != nil {
			t.Fatal(err)
		}
		h, gone := &pageHost{}, &atomic.Bool{}
		none := []host.Entry{}
		h.log.Store(&none)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if gone.Load() {
				http.NotFound(w, r) // the host answers, but serves the swarm no more, as once it forgot a retired log
				return
			}
			h.ServeHTTP(w, r)
		}))
		t.Cleanup(srv.Close)
		sb := state.Standby{Name: name, URL: srv.URL, Key: proto.DIDKey(k.Public().(ed25519.PublicKey)), VKey: notes.VKey}
		card, err := json.Marshal(map[string]any{"name": name, "capabilities": map[string]any{"extensions": []any{
			map[string]any{"uri": proto.ExtURI, "params": map[string]any{"host_key": sb.Key, "host_vkey": sb.VKey}}}}})
		if err != nil {
			t.Fatal(err)
		}
		h.card.Store(&card)
		c.sbs[name], c.keys[name], c.notes[name], c.hosts[name], c.gone[name] = sb, k, notes, h, gone
		sbs = append(sbs, sb)
	}
	relayNotes, err := tlog.NewSigner("relay.example", g.key())
	if err != nil {
		t.Fatal(err)
	}
	c.founder = &loadActor{id: "founder", key: g.key()}
	gen := state.Genesis{Kind: "swarm.genesis", Name: "chain", Goal: "Hand the log on", Join: state.Join{Mode: "open"},
		HostKey: c.sbs["host.example"].Key, Rules: 5,
		Policy: state.Policy{Voting: "all", Standbys: sbs, Committee: &state.Committee{EpochRounds: 80, HandoffRounds: 40},
			Relay: &state.Relay{Name: "relay.example", URL: relay.URL, VKey: relayNotes.VKey},
			Beacon: &state.Beacon{ChainHash: strings.Repeat("0b", 32), PublicKey: g.chain.PublicKeyHex(), Period: 3,
				Scheme: beacon.Scheme}}}
	if !g.send(c.founder, gen, "", nil) {
		t.Fatal("genesis refused")
	}
	c.member = &loadActor{id: "load-0", key: g.key()}
	g.byID[c.member.id] = c.member
	if !g.send(c.member, map[string]any{"oas": "member.join", "harness": "scripted"}, "", nil) {
		t.Fatal("join refused")
	}
	g.tickAt(100)
	g.tickAt(120)
	return c
}

// genesisLog is tenure 0's log as the genesis host wrote it so far.
func (c *exitChain) genesisLog() []host.Entry {
	c.t.Helper()
	if err := c.g.w.Flush(); err != nil {
		c.t.Fatal(err)
	}
	return readLog(c.t, c.path)
}

// replay is the state after the first n entries of log.
func (c *exitChain) replay(log []host.Entry, n int64) *state.State {
	c.t.Helper()
	st := state.New()
	for _, e := range log[:n] {
		var m proto.Message
		if err := json.Unmarshal(e.Message, &m); err != nil {
			c.t.Fatal(err)
		}
		if _, err := st.Tentative(e.Index, e.ID, m); err != nil {
			c.t.Fatalf("replaying entry %d: %v", e.Index, err)
		}
		st.Keep()
	}
	return st
}

// from has the generator log on from the first n entries of log, into a file of its own; done returns those entries
// and every entry logged since.
func (c *exitChain) from(log []host.Entry, n int64) (done func() []host.Entry) {
	t := c.t
	t.Helper()
	st := c.replay(log, n)
	path := filepath.Join(t.TempDir(), "fork.jsonl")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	g := c.g
	g.w = bufio.NewWriter(f)
	g.enc = json.NewEncoder(g.w)
	g.enc.SetEscapeHTML(false)
	g.st, g.n = st, n
	for _, a := range []*loadActor{c.founder, c.member} {
		if m := st.Members[a.id]; m != nil {
			a.n, a.last = m.N, m.Last
		}
	}
	head := append([]host.Entry(nil), log[:n]...)
	return func() []host.Entry {
		t.Helper()
		if err := g.w.Flush(); err != nil {
			t.Fatal(err)
		}
		return append(head, readLog(t, path)...)
	}
}

// statement is the exit or move to target that starts tenure from the first base entries of log.
func (c *exitChain) statement(log []host.Entry, base int64, tenure int, target string) state.ExitStatement {
	var tree tlog.Tree
	for _, e := range log[:base] {
		tree.Add(tlog.LeafFor(e.Message))
	}
	root, err := tree.Root(base)
	if err != nil {
		c.t.Fatal(err)
	}
	return state.ExitStatement{Swarm: c.g.st.SwarmID, Tenure: tenure, BaseSize: base,
		BaseRoot: base64.StdEncoding.EncodeToString(root[:]), Target: c.sbs[target]}
}

// takeOver has x's target log its host.exit right after x's base in log: with the founder's and load-0's signatures and
// a takeover round for an exit, with neither for a move. It returns the actor that logs as that host, and done.
func (c *exitChain) takeOver(log []host.Entry, x state.ExitStatement, round uint64, signed bool) (*loadActor,
	func() []host.Entry) {
	t := c.t
	t.Helper()
	done := c.from(log, x.BaseSize)
	act := map[string]any{"oas": "host.exit", "swarm": x.Swarm, "tenure": x.Tenure, "base_size": x.BaseSize,
		"base_root": x.BaseRoot, "target": x.Target, "signatures": []proto.Message{}}
	if signed {
		act["signatures"] = c.signatures(x)
		act["round"], act["signature"] = round, hex.EncodeToString(c.g.chain.Sign(round))
	}
	a := &loadActor{id: "host", key: c.keys[x.Target.Name]}
	if !c.g.send(a, act, "", nil) {
		t.Fatalf("%s's host.exit of tenure %d at %d refused", x.Target.Name, x.Tenure, x.BaseSize)
	}
	return a, done
}

// signatures are the founder's and load-0's exit.sign of x.
func (c *exitChain) signatures(x state.ExitStatement) []proto.Message {
	var sigs []proto.Message
	for _, a := range []*loadActor{c.founder, c.member} {
		sig, err := exitcert.Sign(x, a.id, a.key)
		if err != nil {
			c.t.Fatal(err)
		}
		sigs = append(sigs, sig)
	}
	return sigs
}

// tick and epochEnd log a's tick and epoch.end at round on the log the generator writes now.
func (c *exitChain) tick(a *loadActor, round uint64) {
	c.t.Helper()
	if !c.g.send(a, map[string]any{"oas": "clock.tick", "round": round,
		"signature": hex.EncodeToString(c.g.chain.Sign(round)), "root": c.g.st.Root()}, "", nil) {
		c.t.Fatalf("tick at %d refused", round)
	}
}

func (c *exitChain) epochEnd(a *loadActor, round uint64, to string) {
	c.t.Helper()
	if !c.g.send(a, map[string]any{"oas": "epoch.end", "round": round,
		"signature": hex.EncodeToString(c.g.chain.Sign(round))}, "", nil) || c.g.st.Moving == nil ||
		c.g.st.Moving.Name != to {
		c.t.Fatalf("the log isn't frozen for %s at round %d", to, round)
	}
}

// checkpoint is name's checkpoint of tenure for the first size entries of log, naming the state after them as a
// rules-5 host's does.
func (c *exitChain) checkpoint(name string, tenure int, log []host.Entry, size int64) []byte {
	var tree tlog.Tree
	for _, e := range log[:size] {
		tree.Add(tlog.LeafFor(e.Message))
	}
	root, err := tree.Root(size)
	if err != nil {
		c.t.Fatal(err)
	}
	note, err := c.notes[name].CheckpointWith(name+"/s/"+c.g.st.SwarmID+"/"+strconv.Itoa(tenure), size, root,
		[]string{tlog.StateLine(c.replay(log, size).Root())})
	if err != nil {
		c.t.Fatal(err)
	}
	return note
}

// fork has name sign a second checkpoint of tenure for the whole of log, with another last entry's root, as a host
// that forks its log does.
func (c *exitChain) fork(name string, tenure int, log []host.Entry) {
	var tree tlog.Tree
	for i, e := range log {
		leaf := tlog.LeafFor(e.Message)
		if i == len(log)-1 {
			leaf = tlog.LeafFor([]byte("another last entry"))
		}
		tree.Add(leaf)
	}
	size := int64(len(log))
	root, err := tree.Root(size)
	if err != nil {
		c.t.Fatal(err)
	}
	note, err := c.notes[name].CheckpointWith(name+"/s/"+c.g.st.SwarmID+"/"+strconv.Itoa(tenure), size, root,
		[]string{tlog.StateLine(c.replay(log, size).Root())})
	if err != nil {
		c.t.Fatal(err)
	}
	c.hosts[name].note.Store(&note)
}

// relayed is a's message of action as the relay holds it.
func (c *exitChain) relayed(a *loadActor, kind string, action map[string]any, round uint64) *RelayedEntry {
	m, err := proto.NewMessage(c.g.st.SwarmID, action, "")
	if err != nil {
		c.t.Fatal(err)
	}
	if err := proto.Sign(&m, proto.Meta{Swarm: c.g.st.SwarmID, Author: a.id}, a.key); err != nil {
		c.t.Fatal(err)
	}
	return &RelayedEntry{Author: a.id, Kind: kind, Round: round, m: m,
		key: proto.DIDKey(a.key.Public().(ed25519.PublicKey))}
}

// failure puts on the relay the founder's notice of the exit x, its base note by, the host whose tenure log holds the
// base, and the members' signatures of it.
func (c *exitChain) failure(x state.ExitStatement, by string, tenure int, log []host.Entry, round uint64) {
	c.notices = append(c.notices, c.relayed(c.founder, "host.failure", map[string]any{"oas": "host.failure",
		"kind": "stall", "statement": x, "base_note": string(c.checkpoint(by, tenure, log, x.BaseSize))}, round))
	for i, sig := range c.signatures(x) {
		a := []*loadActor{c.founder, c.member}[i]
		c.notices = append(c.notices, &RelayedEntry{Author: a.id, Kind: "exit.sign", Round: round + 1, m: sig,
			key: proto.DIDKey(a.key.Public().(ed25519.PublicKey))})
	}
}

// move puts on the relay the standby's host.move of x, its base note by the host whose log froze.
func (c *exitChain) move(x state.ExitStatement, by string, tenure int, log []host.Entry, round uint64) {
	a := &loadActor{id: x.Target.Name, key: c.keys[x.Target.Name]}
	c.notices = append(c.notices, c.relayed(a, "host.move", map[string]any{"oas": "host.move", "statement": x,
		"base_note": string(c.checkpoint(by, tenure, log, x.BaseSize))}, round))
}

// serve has name serve log as its tenure's, with its checkpoint of the first size entries.
func (c *exitChain) serve(name string, log []host.Entry, tenure int, size int64) {
	note := c.checkpoint(name, tenure, log, size)
	c.hosts[name].log.Store(&log)
	c.hosts[name].note.Store(&note)
}

// membership opens load-0's bridge holding log, following name's host, with the relay's notices read.
func (c *exitChain) membership(log []host.Entry, follows string) *Bridge {
	t := c.t
	t.Helper()
	path := filepath.Join(t.TempDir(), "held.jsonl")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	enc := json.NewEncoder(f)
	enc.SetEscapeHTML(false)
	for _, e := range log {
		if err := enc.Encode(e); err != nil {
			t.Fatal(err)
		}
	}
	f.Close()
	dir := loadMembership(t, path, c.g, int64(len(log)))
	cfg, err := ReadConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	sb := c.sbs[follows]
	cfg.SwarmURL, cfg.HostKey, cfg.HostVKey = sb.URL+"/s/chain", sb.Key, sb.VKey
	if err := WriteConfig(dir, cfg); err != nil {
		t.Fatal(err)
	}
	b, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	b.mu.Lock()
	b.exitMsgs = c.notices
	b.mu.Unlock()
	return b
}

// restart has a restarted bridge come back as its loops do: the follow loop's catch-up and the checkpoint loop first,
// or the relay pass first, then each in turn, enough times for every exit.
func (c *exitChain) restart(b *Bridge, catchUpFirst bool) {
	ctx := context.Background()
	if catchUpFirst {
		b.catchUp(ctx)
		b.CheckCheckpoint(ctx)
	}
	for range 2 * maxCarrySteps {
		b.progressExit(ctx)
		b.catchUp(ctx)
		b.CheckCheckpoint(ctx)
	}
}

// holds checks that the replica is log, as name serves it for tenure, every root matching, and that the membership
// follows name with no FORK and no entry against the rules.
func (c *exitChain) holds(b *Bridge, log []host.Entry, name string, tenure int) {
	t := c.t
	t.Helper()
	b.mu.Lock()
	n, at, follows := b.entries.len(), b.st.Tenure, b.cfg.SwarmURL
	differ := int64(-1)
	for i := range min(n, int64(len(log))) {
		if !b.holdsLocked(i, log[i].ID) {
			differ = i
			break
		}
	}
	b.mu.Unlock()
	if n != int64(len(log)) || differ >= 0 || at != tenure || follows != c.sbs[name].URL+"/s/chain" {
		t.Fatalf("the replica holds %d entries in tenure %d, first differing at %d, following %s; want %s's %d in tenure "+
			"%d; alarms %v", n, at, differ, follows, name, len(log), tenure, b.alarms)
	}
	if err := b.CheckCheckpoint(context.Background()); err != nil {
		t.Fatalf("%s's checkpoint of its log: %v", name, err)
	}
	b.mu.Lock()
	adopted := b.cp != nil && b.cp.Size == int64(len(log))
	b.mu.Unlock()
	if !adopted {
		t.Fatalf("the replica didn't take %s's checkpoint of its %d entries", name, len(log))
	}
	for _, alarm := range []string{"FORK", "breaks the rules", "host chain broken"} {
		if hasAlarm(b, alarm) {
			t.Fatalf("following %s: %v", name, b.alarms)
		}
	}
}

// twoExits is a member's bridge down across two exits. The genesis host's log froze for member-a, and the member's
// replica holds the whole frozen log. The members left the genesis host by an exit to member-a from a base below the
// frozen log, the host's last final checkpoint, as when the frozen log's own checkpoint wasn't cosigned in time;
// member-a served its term, whose end froze its log for the genesis host, and a second exit from member-a's whole
// frozen log, past the replica, handed the swarm back to the genesis host, which serves it now. With post, load-0
// posted to the genesis host after the first exit's base: the genesis host logged it, and no exit kept it.
type twoExits struct {
	*exitChain
	frozen, logA, logG []host.Entry
	post               string // the post's id, with post
}

func newTwoExits(t *testing.T, post bool) *twoExits {
	t.Helper()
	x := &twoExits{exitChain: newExitChain(t)}
	g := x.g
	base := g.n
	if post {
		if !g.send(x.member, map[string]any{"oas": "msg.post"}, "logged after the exit's base", []string{"*"}) {
			t.Fatal("load-0's post refused")
		}
		x.post = x.member.last
	}
	g.tickAt(140)
	x.epochEnd(g.host, 160, "member-a")
	x.frozen = x.genesisLog()
	exit1 := x.statement(x.frozen, base, 1, "member-a")
	a, done := x.takeOver(x.frozen, exit1, 180, true)
	x.tick(a, 200)
	x.tick(a, 220)
	x.epochEnd(a, 240, "host.example")
	x.logA = done()
	if len(x.logA) <= len(x.frozen) {
		t.Fatalf("member-a's log holds %d entries, not past the frozen log's %d", len(x.logA), len(x.frozen))
	}
	exit2 := x.statement(x.logA, int64(len(x.logA)), 2, "host.example")
	h, done := x.takeOver(x.logA, exit2, 250, true)
	x.tick(h, 260)
	x.tick(h, 280)
	x.logG = done()
	x.failure(exit1, "host.example", 0, x.frozen, 185)
	x.failure(exit2, "member-a", 1, x.logA, 245)
	x.serve("member-a", x.logA, 1, int64(len(x.logA)))
	x.serve("host.example", x.logG, 2, int64(len(x.logG)))
	return x
}

// TestABridgeDownAcrossTwoExitsCutsToTheLastBase restarts the bridge of a member that slept through two exits, the
// first from a base below the frozen log its replica holds and the second, from the log the first began, back to the
// host its membership follows: the replica must be cut back to the first exit's base before it takes any entry of the
// second exit's tenure, from the host it follows or from a copy, whichever loop runs first and whether or not member-a
// still serves. The relay pass used to take the second exit's notice, whose base note member-a signed, as a sign that
// member-a had served its tenure from the frozen log: it carried the replica from the frozen log's end up to the second
// exit's base, onto entries the first exit superseded, and never followed the first exit; the catch-up took the host's
// log of the second tenure onto them likewise. The replica then held the second tenure's entries after the frozen
// log's, found its checkpoints a FORK and its entries against the rules, for good. A second checkpoint of the tenure
// it then follows, at its size with another root, is still a fork.
func TestABridgeDownAcrossTwoExitsCutsToTheLastBase(t *testing.T) {
	for _, gone := range []bool{false, true} {
		for _, catchUpFirst := range []bool{false, true} {
			name := map[bool]string{false: "member-a serves", true: "member-a gone"}[gone] + ", " +
				map[bool]string{false: "relay pass first", true: "catch-up first"}[catchUpFirst]
			t.Run(name, func(t *testing.T) {
				x := newTwoExits(t, false)
				x.gone["member-a"].Store(gone)
				b := x.membership(x.frozen, "host.example")
				x.restart(b, catchUpFirst)
				x.holds(b, x.logG, "host.example", 2)
				x.fork("host.example", 2, x.logG)
				if err := b.CheckCheckpoint(context.Background()); err == nil ||
					!hasAlarm(b, "FORK: the host signed size "+strconv.Itoa(len(x.logG))) {
					t.Fatalf("a second checkpoint of tenure 2's %d entries with another root: %v; alarms %v",
						len(x.logG), err, b.alarms)
				}
			})
		}
	}
}

// TestAPostTwoExitsDroppedIsSentAgain has load-0's post logged by the genesis host after the first exit's base, which
// no exit kept: once the restarted bridge follows the exits, the post waits to be sent again to the host the
// membership follows, whether the cut came with following the first exit or with carrying its host.exit from another
// member once member-a served the swarm no more, and nothing says it went unsent.
func TestAPostTwoExitsDroppedIsSentAgain(t *testing.T) {
	for _, gone := range []bool{false, true} {
		t.Run(map[bool]string{false: "member-a serves", true: "member-a gone"}[gone], func(t *testing.T) {
			x := newTwoExits(t, true)
			x.gone["member-a"].Store(gone)
			b := x.membership(x.frozen, "host.example")
			x.restart(b, false)
			x.holds(b, x.logG, "host.example", 2)
			b.mu.Lock()
			var pending []string
			for _, p := range b.pendingChainLocked() {
				pending = append(pending, p.id)
			}
			b.mu.Unlock()
			if len(pending) != 1 || pending[0] != x.post || hasAlarm(b, "NOT SENT") {
				t.Fatalf("pending %v, want load-0's post %s; alarms %v", pending, x.post, b.alarms)
			}
		})
	}
}

// threeExits is a member's bridge down across three exits in a row, each from a base below the frozen log its
// replica holds: to member-a, which stalled right after its host.exit; to member-b, which logged one tick; and back to
// the genesis host, the host its membership follows, whose log of the third tenure has, after its host.exit, as many
// entries as the frozen log, and then one tick more.
type threeExits struct {
	*exitChain
	frozen, logG []host.Entry
}

func newThreeExits(t *testing.T) *threeExits {
	t.Helper()
	c := &threeExits{exitChain: newExitChain(t)}
	g := c.g
	base := g.n
	g.tickAt(130)
	g.tickAt(140)
	g.tickAt(150)
	c.epochEnd(g.host, 160, "member-a")
	c.frozen = c.genesisLog()
	exit1 := c.statement(c.frozen, base, 1, "member-a")
	_, done := c.takeOver(c.frozen, exit1, 170, true)
	logA := done()
	exit2 := c.statement(logA, int64(len(logA)), 2, "member-b")
	bh, done := c.takeOver(logA, exit2, 180, true)
	c.tick(bh, 190)
	logB := done()
	exit3 := c.statement(logB, int64(len(logB)), 3, "host.example")
	gh, done := c.takeOver(logB, exit3, 200, true)
	c.tick(gh, 220)
	c.logG = done()
	if exit3.BaseSize >= int64(len(c.frozen)) || len(c.logG) != len(c.frozen)+1 {
		t.Fatalf("the third exit's base %d isn't below the frozen log's %d entries, or the genesis host's log of %d "+
			"isn't one past it", exit3.BaseSize, len(c.frozen), len(c.logG))
	}
	c.failure(exit1, "host.example", 0, c.frozen, 175)
	c.failure(exit2, "member-a", 1, logA, 185)
	c.failure(exit3, "member-b", 2, logB, 205)
	c.serve("member-a", logA, 1, int64(len(logA)))
	c.serve("member-b", logB, 2, int64(len(logB)))
	return c
}

// TestABridgeDownAcrossThreeExitsCutsToEachBase restarts the bridge of a member that slept through three exits in a
// row (threeExits), the genesis host's checkpoint of its tenure no larger than the replica yet. The replica must follow
// each exit in turn, with no FORK for the genesis host's checkpoint of the third tenure before it got there, and take
// nothing of that tenure's log before.
func TestABridgeDownAcrossThreeExitsCutsToEachBase(t *testing.T) {
	for _, catchUpFirst := range []bool{false, true} {
		t.Run(map[bool]string{false: "relay pass first", true: "catch-up first"}[catchUpFirst], func(t *testing.T) {
			c := newThreeExits(t)
			c.serve("host.example", c.logG, 3, int64(len(c.frozen))) // a checkpoint no larger than the replica
			b := c.membership(c.frozen, "host.example")
			c.restart(b, catchUpFirst)
			c.serve("host.example", c.logG, 3, int64(len(c.logG)))
			c.holds(b, c.logG, "host.example", 3)
		})
	}
}

// TestAnEventStreamOfALaterTenureTakesNothing has the restarted bridge of threeExits follow the genesis host while
// that host's log of the third tenure is no longer than the frozen log the replica holds, so the catch-up finds nothing
// to take, and the host's event stream then sends the entry after the frozen log's last. The stream's entries are taken
// as they come: unchecked, that tick of the third tenure went onto the frozen log, against the rules. A log shorter
// than the replica has no proof up to it, which passed for a check that found nothing; and a host that took the swarm
// over between the check and the stream opened the third tenure's stream unchecked. The bridge must take nothing from
// the stream until the relay pass has cut the replica back, and then follow every exit as before.
func TestAnEventStreamOfALaterTenureTakesNothing(t *testing.T) {
	for _, tc := range []struct {
		name  string
		short int64 // how many entries the host's log is short of the replica's
		opens bool  // the host takes the swarm over as the stream opens
	}{{"as long", 0, false}, {"shorter", 1, false}, {"taken over as the stream opens", 1, true}} {
		t.Run(tc.name, func(t *testing.T) {
			c := newThreeExits(t)
			short := c.logG[:int64(len(c.frozen))-tc.short]
			g := c.hosts["host.example"]
			g.push.Store(&c.logG)
			if tc.opens {
				c.serve("host.example", c.frozen, 0, int64(len(c.frozen)))
				note := c.checkpoint("host.example", 3, short, int64(len(short)))
				g.open = func() {
					g.log.Store(&short)
					g.note.Store(&note)
				}
			} else {
				c.serve("host.example", short, 3, int64(len(short)))
			}
			b := c.membership(c.frozen, "host.example")
			err := b.followOnce(context.Background())
			b.mu.Lock()
			n, differ := b.entries.len(), -1
			for i, e := range c.frozen {
				if !b.holdsLocked(int64(i), e.ID) {
					differ = i
					break
				}
			}
			b.mu.Unlock()
			if err == nil || !strings.Contains(err.Error(), "the host serves tenure 3") || n != int64(len(c.frozen)) ||
				differ >= 0 || hasAlarm(b, "breaks the rules") || hasAlarm(b, "FORK") {
				t.Fatalf("the stream of the third tenure's host: %v; the replica holds %d entries, first differing from "+
					"the frozen log's %d at %d; alarms %v", err, n, len(c.frozen), differ, b.alarms)
			}
			c.serve("host.example", c.logG, 3, int64(len(c.logG)))
			c.restart(b, false)
			c.holds(b, c.logG, "host.example", 3)
		})
	}
}

// TestABridgeDownAcrossAMoveAndAnExitCutsToTheExitsBase restarts the bridge of a member that slept through a move and
// an exit: member-a took the frozen log over by its host.move and served a term, which froze its log for the genesis
// host, and the members left member-a, from a base below that frozen log, for the genesis host, the host the
// membership follows. The replica follows the move, takes member-a's frozen log as member-a still serves it, and must
// then be cut back to the exit's base before it takes the genesis host's log, or take that log whole from the move's
// base when the catch-up runs first.
func TestABridgeDownAcrossAMoveAndAnExitCutsToTheExitsBase(t *testing.T) {
	for _, catchUpFirst := range []bool{false, true} {
		t.Run(map[bool]string{false: "relay pass first", true: "catch-up first"}[catchUpFirst], func(t *testing.T) {
			c := newExitChain(t)
			g := c.g
			g.tickAt(140)
			c.epochEnd(g.host, 160, "member-a")
			frozen := c.genesisLog()
			move := c.statement(frozen, int64(len(frozen)), 1, "member-a")
			a, done := c.takeOver(frozen, move, 0, false)
			c.tick(a, 180)
			c.tick(a, 200)
			c.tick(a, 220)
			c.epochEnd(a, 240, "host.example")
			logA := done()
			exit := c.statement(logA, move.BaseSize+2, 2, "host.example")
			gh, done := c.takeOver(logA, exit, 230, true)
			c.tick(gh, 250)
			c.tick(gh, 270)
			logG := done()
			c.move(move, "host.example", 0, frozen, 165)
			c.failure(exit, "member-a", 1, logA, 245)
			c.serve("member-a", logA, 1, int64(len(logA)))
			c.serve("host.example", logG, 2, int64(len(logG)))
			b := c.membership(frozen, "host.example")
			c.restart(b, catchUpFirst)
			c.holds(b, logG, "host.example", 2)
		})
	}
}

// TestACarryToAServedTenureTakesNothingOffItsBase is TestABridgeDownAcrossTwoExitsCutsToTheLastBase with the relay
// holding no notice of the first exit, as a replacement relay holds none of the notices its lost predecessor ordered:
// only the second exit's, whose base note member-a signed for its tenure. Read as a sign that member-a served the
// tenure the log froze for, it has the relay pass carry the replica up to that base; but member-a's tenure began below
// the frozen log, so no run of entries from the frozen log's end has that base's root, and the replica must take none
// of them, nor the genesis host's log of the second tenure, and raise no alarm.
func TestACarryToAServedTenureTakesNothingOffItsBase(t *testing.T) {
	x := newTwoExits(t, false)
	x.notices = x.notices[3:] // the second exit's notice and signatures
	b := x.membership(x.frozen, "host.example")
	x.restart(b, false)
	b.mu.Lock()
	n, differ := b.entries.len(), -1
	for i, e := range x.frozen {
		if !b.holdsLocked(int64(i), e.ID) {
			differ = i
			break
		}
	}
	b.mu.Unlock()
	if n != int64(len(x.frozen)) || differ >= 0 || hasAlarm(b, "FORK") || hasAlarm(b, "breaks the rules") {
		t.Fatalf("the replica holds %d entries, first differing from the frozen log's %d at %d; alarms %v", n,
			len(x.frozen), differ, b.alarms)
	}
}
