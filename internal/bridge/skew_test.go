package bridge

import (
	"crypto/ed25519"
	"encoding/hex"
	"io"
	"log"
	"path/filepath"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// skewLog feeds hand-made entries to a bridge through applyEntry, as catchUp does.
type skewLog struct {
	t    *testing.T
	b    *Bridge
	host ed25519.PrivateKey
	keys map[string]ed25519.PrivateKey
	last map[string]string // each author's last entry, for the next one's prev
	n    map[string]uint64
}

func newSkewLog(t *testing.T, supports, rules int) *skewLog {
	t.Helper()
	dir := t.TempDir()
	l := &skewLog{t: t, host: proto.NewKey(), keys: map[string]ed25519.PrivateKey{"founder": proto.NewKey()},
		last: map[string]string{}, n: map[string]uint64{}}
	l.b = &Bridge{Dir: dir, cfg: Config{Agent: "founder"}, entries: entryFile{path: filepath.Join(dir,
		"entries.jsonl")}, supports: supports, changed: make(chan struct{}), log: log.New(io.Discard, "", 0)}
	l.b.st = l.b.newState()
	g := state.Genesis{Kind: "swarm.genesis", Name: "skew", Goal: "Follow newer rules", Rules: rules,
		Join: state.Join{Mode: "open"}, HostKey: proto.DIDKey(l.host.Public().(ed25519.PublicKey))}
	m, _ := proto.NewMessage("", g, "")
	if err := proto.Sign(&m, proto.Meta{Author: "founder", N: 1}, l.keys["founder"]); err != nil {
		t.Fatal(err)
	}
	id, _, _ := proto.ID(m)
	l.b.cfg.SwarmID = proto.SwarmIDFromGenesis(id)
	l.add(m)
	l.last["founder"], l.n["founder"] = id, 1
	return l
}

// add feeds m to the bridge as the next entry and returns its id.
func (l *skewLog) add(m proto.Message) string {
	l.t.Helper()
	c, err := proto.Canonical(m)
	if err != nil {
		l.t.Fatal(err)
	}
	id := "sha256:" + hex.EncodeToString(tlog.LeafFor(c))
	if err := l.b.applyEntry(host.Entry{Index: l.b.EntryCount(), ID: id, Message: c}, 0); err != nil {
		l.t.Fatal(err)
	}
	return id
}

// send signs action for author with key (its own when nil), at n and prev given (its next when n is 0).
func (l *skewLog) send(author string, key ed25519.PrivateKey, n uint64, prev string, action map[string]any) string {
	l.t.Helper()
	if key == nil {
		if l.keys[author] == nil {
			l.keys[author] = proto.NewKey()
		}
		key = l.keys[author]
	}
	if n == 0 {
		n, prev = l.n[author]+1, l.last[author]
	}
	m, _ := proto.NewMessage(l.b.cfg.SwarmID, action, "hello")
	if err := proto.Sign(&m, proto.Meta{Swarm: l.b.cfg.SwarmID, Author: author, N: n, Prev: prev}, key); err != nil {
		l.t.Fatal(err)
	}
	id := l.add(m)
	own := key.Equal(l.keys[author]) || author == "host" && key.Equal(l.host)
	if own && n == l.n[author]+1 && prev == l.last[author] {
		l.n[author], l.last[author] = n, id
	}
	return id
}

func (l *skewLog) tick(key ed25519.PrivateKey) {
	l.t.Helper()
	root := l.b.State().Root()
	l.send("host", key, 0, "", map[string]any{"oas": "clock.tick", "round": 1000, "signature": "00", "root": root})
}

// alarmed returns the alarms raised since the last call.
func (l *skewLog) alarmed(seen *int) []string {
	l.b.mu.Lock()
	defer l.b.mu.Unlock()
	out := append([]string{}, l.b.alarms[*seen:]...)
	*seen = len(l.b.alarms)
	return out
}

// TestFrozenBridgeChecksWhatEveryRulesVersionShares freezes a replica where the swarm moves to rules it doesn't
// apply, then feeds it honest entries, which pass silently, and forgeries, each of which every rules version refuses
// and which it still catches, while the state stays where it stopped.
func TestFrozenBridgeChecksWhatEveryRulesVersionShares(t *testing.T) {
	l := newSkewLog(t, 3, 3)
	l.tick(l.host)
	l.send("alice", nil, 1, "", map[string]any{"oas": "member.join", "harness": "none"})
	l.send("alice", nil, 0, "", map[string]any{"oas": "msg.post"})
	b := l.b
	b.mu.Lock()
	at := b.entries.len() - 1
	b.cp, b.cpRaw = &tlog.Checkpoint{Size: 2}, "cp 2"
	b.st.Members["alice"].Principal = b.st.Members["founder"].Principal // two agents of one person, as rules 4 has
	b.freezeLocked(at, 4)                                               // as a passed rules.set does
	// A standby cosigns what FinalCheckpoint gives: nothing past the entries the state applied.
	b.frozenCheckpointLocked("cp 9", 9)
	if raw, size := b.frozen.cp, b.frozen.cpAt; raw != "cp 2" || size != 2 {
		b.mu.Unlock()
		t.Fatalf("a frozen bridge offers checkpoint %q (%d) to cosign", raw, size)
	}
	b.frozenCheckpointLocked("cp 4", 4)
	root := b.st.Root()
	b.mu.Unlock()
	if raw, size := b.FinalCheckpoint(); raw != "cp 4" || size != 4 {
		t.Fatalf("FinalCheckpoint gives %q (%d), want the checkpoint at the frozen entry's size", raw, size)
	}
	seen := 0
	if a := l.alarmed(&seen); len(a) != 1 || !strings.Contains(a[0], "UPGRADE: rules v4 unknown: state checked to "+
		"entry 3") {
		t.Fatalf("freezing raised %q", a)
	}
	honest := func(what string, f func()) {
		t.Helper()
		f()
		if a := l.alarmed(&seen); len(a) > 0 {
			t.Fatalf("%s raised %q", what, a)
		}
	}
	caught := func(what, want string, f func()) {
		t.Helper()
		before := b.EntryCount()
		f()
		a := l.alarmed(&seen)
		if len(a) != 1 || !strings.Contains(a[0], "breaks the rules every version shares") ||
			!strings.Contains(a[0], want) {
			t.Fatalf("%s raised %q, want one alarm naming %q", what, a, want)
		}
		if !b.refused[before] {
			t.Fatalf("%s: entry %d isn't marked refused", what, before)
		}
	}
	honest("a member's next post and a host tick", func() {
		l.send("alice", nil, 0, "", map[string]any{"oas": "msg.post"})
		l.send("founder", nil, 0, "", map[string]any{"oas": "a.kind.newer.rules.add", "x": 1})
		l.tick(l.host)
	})
	caught("a post that skips alice's chain", "author chain broken for alice", func() {
		l.send("alice", nil, l.n["alice"]+2, l.last["alice"], map[string]any{"oas": "msg.post"})
	})
	caught("a post signed for the founder by another key", "which no entry of its own", func() {
		l.send("founder", proto.NewKey(), 0, "", map[string]any{"oas": "msg.post"})
	})
	mallory := proto.NewKey()
	honest("a newcomer naming a key for the founder", func() {
		l.send("eve", nil, 1, "", map[string]any{"oas": "member.join", "harness": "none"})
		l.send("eve", nil, 0, "", map[string]any{"oas": "member.key_rotate", "member": "founder",
			"key": proto.DIDKey(mallory.Public().(ed25519.PublicKey))})
	})
	caught("a post signed for the founder by the key a newcomer named", "which no entry of its own", func() {
		l.send("founder", mallory, 0, "", map[string]any{"oas": "msg.post"})
	})
	caught("a tick another key signed", "clock.tick must be signed by the host key", func() {
		l.tick(proto.NewKey())
	})
	caught("a new author whose chain doesn't start at 1", "must start its chain at n=1", func() {
		l.send("carol", nil, 2, "sha256:00", map[string]any{"oas": "member.join"})
	})
	caught("a message whose bytes its signature doesn't cover", "bad signature", func() {
		m, _ := proto.NewMessage(b.cfg.SwarmID, map[string]any{"oas": "msg.post"}, "signed")
		proto.Sign(&m, proto.Meta{Swarm: b.cfg.SwarmID, Author: "alice", N: l.n["alice"] + 1, Prev: l.last["alice"]},
			l.keys["alice"])
		m.Parts[0].Text = "changed"
		l.add(m)
	})
	honest("a new member and a key alice's own entry names", func() {
		l.send("bob", nil, 1, "", map[string]any{"oas": "member.join", "harness": "none"})
		next := proto.NewKey()
		l.send("alice", nil, 0, "", map[string]any{"oas": "member.key_rotate",
			"key": proto.DIDKey(next.Public().(ed25519.PublicKey))})
		l.keys["alice"] = next
		l.send("alice", nil, 0, "", map[string]any{"oas": "msg.post"})
	})
	honest("a key the founder's other agent names for it", func() {
		recovered := proto.NewKey()
		l.send("alice", nil, 0, "", map[string]any{"oas": "member.key_rotate", "member": "founder",
			"key": proto.DIDKey(recovered.Public().(ed25519.PublicKey))})
		l.keys["founder"] = recovered
		l.send("founder", nil, 0, "", map[string]any{"oas": "msg.post"})
	})
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.st.Root() != root || b.st.Entries != at+1 {
		t.Fatalf("the state moved past entry %d: %d entries", at, b.st.Entries)
	}
	if n := len(readLog(t, b.entries.path)); int64(n) != b.entries.len() {
		t.Fatalf("entries.jsonl holds %d entries of %d", n, b.entries.len())
	}
	if err := b.refuseFrozenLocked("task.claim"); err == nil || !strings.Contains(err.Error(), "rules v4 unknown") ||
		!strings.Contains(err.Error(), "upgrade oas") || !strings.Contains(err.Error(), "task.claim") {
		t.Fatalf("a claim while frozen: %v", err)
	}
	if err := b.refuseFrozenLocked("member.leave"); err != nil {
		t.Fatalf("a leave while frozen: %v", err)
	}
}

// TestFrozenFromGenesis follows a swarm that began on rules newer than the replica's: nothing is applied, and the
// founder's and the host's chains are still checked from the genesis on.
func TestFrozenFromGenesis(t *testing.T) {
	l := newSkewLog(t, 2, 3)
	seen := 0
	if a := l.alarmed(&seen); len(a) != 1 || !strings.Contains(a[0], "rules v3 unknown: no state checked") {
		t.Fatalf("the genesis raised %q", a)
	}
	l.tick(l.host)
	l.send("founder", nil, 0, "", map[string]any{"oas": "msg.post"})
	if a := l.alarmed(&seen); len(a) > 0 {
		t.Fatalf("honest entries raised %q", a)
	}
	l.send("founder", nil, l.n["founder"]+1, "sha256:00", map[string]any{"oas": "msg.post"})
	if a := l.alarmed(&seen); len(a) != 1 || !strings.Contains(a[0], "author chain broken for founder") {
		t.Fatalf("a broken chain raised %q", a)
	}
	if st := l.b.State(); st.SwarmID != "" || l.b.Status()["frozen"] == nil {
		t.Fatalf("the replica applied a genesis on newer rules: %+v", st)
	}
}
