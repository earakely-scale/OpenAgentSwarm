package bridge

import (
	"bufio"
	"cmp"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"sort"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/beacon"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// A generated swarm under load, written as a bridge's entries.jsonl: members post to everyone, create, claim, submit
// and review tasks, propose and vote, and the host ticks. Every entry is one the rules accept.

// loadBeacon signs the generated swarm's rounds, as its genesis pins.
var loadBeacon = beacon.NewSigner([]byte("oas load"))

type loadActor struct {
	id   string
	key  ed25519.PrivateKey
	n    uint64
	last string
}

type loadLog struct {
	tb      testing.TB
	r       *rand.Rand
	st      *state.State
	host    *loadActor
	members []*loadActor
	byID    map[string]*loadActor
	w       *bufio.Writer
	enc     *json.Encoder
	n       int64
	created int
	chain   *beacon.Signer // signs the rounds; the genesis pins its key
	rules   int            // the genesis's rules version; 0 for the newest this build applies
	relay   *state.Relay   // the relay the genesis names, if any
	// form, when set, writes a signed member message as it is logged, as a host that logged a copy of it did
	form func(n int64, m proto.Message) proto.Message
}

func newLoadLog(tb testing.TB, path string, seed uint64) *loadLog {
	f, err := os.Create(path)
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { f.Close() })
	g := &loadLog{tb: tb, r: rand.New(rand.NewPCG(seed, seed)), st: state.New(), byID: map[string]*loadActor{},
		w: bufio.NewWriter(f), chain: loadBeacon}
	g.enc = json.NewEncoder(g.w)
	g.enc.SetEscapeHTML(false)
	g.host = &loadActor{id: "host", key: g.key()}
	return g
}

func (g *loadLog) key() ed25519.PrivateKey {
	var seed [32]byte
	for i := range seed {
		seed[i] = byte(g.r.Uint32())
	}
	return ed25519.NewKeyFromSeed(seed[:])
}

// send logs an action from a if the rules take it, and says whether they did.
func (g *loadLog) send(a *loadActor, action any, text string, to []string) bool {
	m, err := proto.NewMessage(g.st.SwarmID, action, text)
	if err != nil {
		g.tb.Fatal(err)
	}
	m.MessageID = fmt.Sprintf("%032x", g.n)
	if err := proto.Sign(&m, proto.Meta{Swarm: g.st.SwarmID, Author: a.id, N: a.n + 1, Prev: a.last, To: to},
		a.key); err != nil {
		g.tb.Fatal(err)
	}
	if g.form != nil && a != g.host && g.st.SwarmID != "" {
		m = g.form(g.n, m)
	}
	id, raw, err := proto.ID(m)
	if err != nil {
		g.tb.Fatal(err)
	}
	if _, err := g.st.Tentative(g.n, id, m); err != nil {
		return false
	}
	g.st.Keep()
	if err := g.enc.Encode(host.Entry{Index: g.n, ID: id, Message: raw}); err != nil {
		g.tb.Fatal(err)
	}
	g.n++
	a.n, a.last = a.n+1, id
	return true
}

func (g *loadLog) genesis(members int) {
	founder := &loadActor{id: "founder", key: g.key()}
	gen := state.Genesis{Kind: "swarm.genesis", Name: "load", Goal: "Carry a load", Join: state.Join{Mode: "open"},
		HostKey: proto.DIDKey(g.host.key.Public().(ed25519.PublicKey)), Rules: cmp.Or(g.rules, state.RulesVersion),
		Policy: state.Policy{Voting: "all", MinOpen: 1, MaxOpen: 20, Relay: g.relay, Beacon: &state.Beacon{
			ChainHash: strings.Repeat("0b", 32), PublicKey: g.chain.PublicKeyHex(), Period: 3, Scheme: beacon.Scheme}}}
	if !g.send(founder, gen, "", nil) {
		g.tb.Fatal("genesis refused")
	}
	g.members = append(g.members, founder)
	g.byID[founder.id] = founder
	for i := 0; i < members; i++ {
		a := &loadActor{id: fmt.Sprintf("load-%d", i), key: g.key()}
		if !g.send(a, map[string]any{"oas": "member.join", "harness": "scripted"}, "", nil) {
			g.tb.Fatalf("join of %s refused", a.id)
		}
		g.members = append(g.members, a)
		g.byID[a.id] = a
	}
}

// grow logs entries until the log holds n. posts is the share of entries that are posts to everyone; the rest move
// tasks and proposals along.
func (g *loadLog) grow(n int64, posts float64) {
	for g.n < n {
		if g.n%100 == 0 {
			g.tick()
			continue
		}
		a := g.members[1+g.r.IntN(len(g.members)-1)]
		if g.r.Float64() < posts {
			g.send(a, map[string]any{"oas": "msg.post"}, fmt.Sprintf("status from %s <ok> & fine", a.id), []string{"*"})
			continue
		}
		g.work(a)
	}
	if err := g.w.Flush(); err != nil {
		g.tb.Fatal(err)
	}
}

// tick logs a tick 20 rounds on.
func (g *loadLog) tick() {
	round := g.st.Round + 20
	if !g.send(g.host, map[string]any{"oas": "clock.tick", "round": round,
		"signature": hex.EncodeToString(g.chain.Sign(round)), "root": g.st.Root()}, "", nil) {
		g.tb.Fatal("tick refused")
	}
}

func (g *loadLog) work(a *loadActor) {
	switch x := g.r.IntN(20); {
	case x == 0:
		g.send(a, map[string]any{"oas": "proposal.create", "change": map[string]string{"type": "goal.set",
			"value": fmt.Sprintf("Goal %d: carry the load further", g.n)}}, "Time for a new goal.", nil)
		return
	case x < 4:
		for _, id := range sortedIDs(g.st.Proposals) {
			if p := g.st.Proposals[id]; p.Status == "open" {
				if _, voted := p.Votes[a.id]; !voted {
					g.send(a, map[string]any{"oas": "vote.cast", "proposal": id, "choice": "yes"}, "Fine by me.", nil)
					return
				}
			}
		}
	}
	for _, id := range sortedIDs(g.st.Tasks) {
		t := g.st.Tasks[id]
		switch {
		case t.Status == "submitted" && g.st.CanReview(t, a.id) == nil:
			d := "accept"
			if g.r.IntN(5) == 0 {
				d = "send_back"
			}
			g.send(a, map[string]any{"oas": "task.review", "task": t.ID, "decision": d, "note": "scripted review"},
				"scripted review", nil)
			return
		case t.Status == "claimed" && t.Claimant == a.id:
			g.send(a, map[string]any{"oas": "task.submit", "task": t.ID, "claim": t.Claim, "summary": "scripted work",
				"artifacts": []state.Artifact{{Name: t.ID + ".txt", Digest: proto.Digest([]byte(t.ID + a.id)),
					Size: 20}}}, "", nil)
			return
		case t.Status == "open":
			if g.send(a, map[string]any{"oas": "task.claim", "task": t.ID}, "", nil) {
				return
			}
		}
	}
	g.created++
	g.send(a, map[string]any{"oas": "task.create", "title": fmt.Sprintf("Task %d", g.created),
		"body":     "Write the next piece of the load and test it. Keep it small and say what you changed.",
		"criteria": "Tests pass.", "starter": true}, "", nil)
}

func sortedIDs[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// loadMembership writes a membership folder for agent load-0, with its key, holding the first n entries of the log
// g wrote to path.
func loadMembership(tb testing.TB, path string, g *loadLog, n int64) string {
	dir := tb.TempDir()
	if err := writeKeyFile(filepath.Join(dir, "agent.key"), g.byID["load-0"].key); err != nil {
		tb.Fatal(err)
	}
	if err := WriteConfig(dir, Config{SwarmID: g.st.SwarmID, Agent: "load-0", Harness: "none", Autonomy: "watch",
		Workspace: tb.TempDir()}); err != nil {
		tb.Fatal(err)
	}
	in, err := os.Open(path)
	if err != nil {
		tb.Fatal(err)
	}
	defer in.Close()
	out, err := os.Create(filepath.Join(dir, "entries.jsonl"))
	if err != nil {
		tb.Fatal(err)
	}
	defer out.Close()
	sc := bufio.NewScanner(in)
	sc.Buffer(nil, 1<<20)
	for i := int64(0); i < n && sc.Scan(); i++ {
		out.Write(append(sc.Bytes(), '\n'))
	}
	return dir
}

func heapInUse() uint64 {
	runtime.GC()
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return ms.HeapAlloc
}

// TestReplicaMemoryPerEntry measures what a bridge holds in memory for each entry of its log: it opens a membership
// at half a generated log and at the whole of it, and takes the difference in live heap per entry. A bridge reads
// entries back from entries.jsonl, so what it keeps grows with the swarm's state and the log's hashes, not with the
// bytes of the log: about 220 bytes an entry for the default mix, where keeping the entries took over 1,300. The bound
// is tight enough that a slice of per-entry ids (about +95 bytes) or leaves (+60) fails it. CI runs it without -race.
func TestReplicaMemoryPerEntry(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("generates and replays a long log; the race detector slows that tenfold")
	}
	n := int64(envInt("OAS_MEMORY_ENTRIES", 20000))
	posts := 0.8
	if v := os.Getenv("OAS_MEMORY_POSTS"); v != "" {
		fmt.Sscan(v, &posts)
	}
	path := filepath.Join(t.TempDir(), "log.jsonl")
	g := newLoadLog(t, path, 1)
	g.genesis(20)
	g.grow(n, posts)
	t.Logf("log: %d entries, %d tasks, %d proposals, %d bytes of entries", g.n, len(g.st.Tasks),
		len(g.st.Proposals), fileSize(t, path))

	var heap [2]uint64
	for i, size := range []int64{n / 2, n} {
		dir := loadMembership(t, path, g, size)
		base := heapInUse()
		b, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := b.Root(); got != rootAt(t, path, size) {
			t.Fatalf("replica at %d entries has root %s", size, got)
		}
		heap[i] = heapInUse() - base
		if p := os.Getenv("OAS_HEAP_PROFILE"); p != "" && i == 1 {
			f, err := os.Create(p)
			if err != nil {
				t.Fatal(err)
			}
			pprof.Lookup("heap").WriteTo(f, 0)
			f.Close()
		}
		runtime.KeepAlive(b)
		t.Logf("%d entries: %d bytes live", size, heap[i])
	}
	per := float64(heap[1]-heap[0]) / float64(n-n/2)
	t.Logf("%.0f bytes per entry", per)
	if os.Getenv("OAS_MEMORY_POSTS") == "" && per > 250 {
		t.Errorf("a replica keeps %.0f bytes per entry; it should be about 220, not grow with the log's bytes", per)
	}
}

func envInt(name string, def int) int {
	var v int
	if _, err := fmt.Sscan(os.Getenv(name), &v); err != nil {
		return def
	}
	return v
}

func fileSize(tb testing.TB, path string) int64 {
	fi, err := os.Stat(path)
	if err != nil {
		tb.Fatal(err)
	}
	return fi.Size()
}

// rootAt replays the first n entries at path into a fresh state.
func rootAt(tb testing.TB, path string, n int64) string {
	f, err := os.Open(path)
	if err != nil {
		tb.Fatal(err)
	}
	defer f.Close()
	st := state.New()
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for i := int64(0); i < n && sc.Scan(); i++ {
		var e host.Entry
		var m proto.Message
		if json.Unmarshal(sc.Bytes(), &e) != nil || json.Unmarshal(e.Message, &m) != nil {
			tb.Fatalf("entry %d doesn't decode", i)
		}
		st.ApplyTx(e.Index, e.ID, m)
	}
	return st.Root()
}
