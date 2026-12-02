package state

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/conformance"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// The state vectors in conformance/ (docs/conformance.md) are logs this package's rules replay: each entry's exact
// bytes, its verdict and the class of check that refused it, and the state root after it. TestStateVectors replays
// the files, so they are the spec these rules are checked against; TestStateVectorsCurrent writes them again from the
// generator and fails if the files differ, and with -update rewrites them.

var update = flag.Bool("update", false, "rewrite the state vectors in conformance/ from these rules")

const vectorRoot = "../../conformance"

// vectorSeeds are the golden logs (randomLog(seed, 200), TestPropertyGolden's) written as state vectors, picked to
// cover every rules version, password and vote-all swarms, witnesses and finality, exits, a voted move and a vote
// to newer rules.
var vectorSeeds = []uint64{3, 9, 12, 17, 24, 37, 45, 47, 52, 57, 58}

type stateLog struct {
	Format        string       `json:"format"`
	Kind          string       `json:"kind"`
	Description   string       `json:"description"`
	Applies       int          `json:"applies,omitempty"`        // rules 4 on (vectors45_test.go)
	DefaultBeacon string       `json:"default_beacon,omitempty"` // rules 4 on
	Source        string       `json:"source"`
	Swarm         string       `json:"swarm"`
	Entries       []stateEntry `json:"entries"`
	FinalState    string       `json:"final_state"`
}

type stateEntry struct {
	Index   *int64 `json:"index,omitempty"` // the entry's index, when it isn't its position in the log
	Entry   string `json:"entry"`
	ID      string `json:"id"`
	Kind    string `json:"kind,omitempty"`
	Verdict string `json:"verdict"`
	Class   string `json:"class,omitempty"`
	Error   string `json:"error,omitempty"`
	Root    string `json:"root"`
}

// chainLog is one log of the author-chain vectors: verdicts that follow from signatures, membership and chains alone.
type chainLog struct {
	Name        string       `json:"name"`
	Description string       `json:"description"`
	Entries     []stateEntry `json:"entries"`
}

// refusalClass names the check in Apply that refused an entry, in the order Apply makes them; st is the state the
// entry was applied to, which a refusal leaves as it was but for the entry count.
func refusalClass(st *State, m proto.Message, err error) string {
	if _, verr := proto.Verify(m); verr != nil {
		return "signature"
	}
	act, ok := m.Action()
	if !ok {
		return "no_action"
	}
	if act.Kind == "swarm.genesis" {
		return "rule"
	}
	if errors.Is(err, errNoSwarm) {
		return "no_genesis"
	}
	meta, _ := m.SwarmMeta()
	if meta.Swarm != st.SwarmID {
		return "wrong_swarm"
	}
	if errors.Is(err, ErrNewerRules) {
		return "newer_rules"
	}
	switch act.Kind {
	case "clock.tick", "checkpoint.final", "host.exit", "epoch.end":
		if act.Kind == "epoch.end" && st.RulesIn() < 5 {
			break
		}
		if err.Error() == "host chain broken" {
			return "host_chain"
		}
		if act.Kind != "host.exit" && st.Moving != nil && strings.Contains(err.Error(), "is moving to") {
			return "moving"
		}
		return "rule"
	}
	if st.Moving != nil {
		return "moving"
	}
	if act.Kind == "member.join" {
		return "rule"
	}
	mem := st.Members[meta.Author]
	if mem == nil || mem.Key != meta.Key || mem.Left || mem.Removed {
		return "not_member"
	}
	if meta.N != mem.N+1 || meta.Prev != mem.Last {
		return "author_chain"
	}
	return "rule"
}

// record replays a log with ApplyTx and records each entry's verdict and root.
func record(log []genEntry) ([]stateEntry, *State) {
	st := New()
	var out []stateEntry
	for i, e := range log {
		id, c, err := proto.ID(e.m)
		if err != nil || id != e.id {
			panic(fmt.Sprintf("entry %d: id %s, generated as %s (%v)", i, id, e.id, err))
		}
		se := stateEntry{Entry: string(c), ID: id, Verdict: "applied"}
		if a, ok := e.m.Action(); ok {
			se.Kind = a.Kind
		}
		if _, err := st.ApplyTx(int64(i), id, e.m); err != nil {
			se.Verdict, se.Class, se.Error = "refused", refusalClass(st, e.m, err), err.Error()
		}
		se.Root = st.Root()
		out = append(out, se)
	}
	return out, st
}

func describe(g *gen) string {
	c := g.cfg
	var b strings.Builder
	fmt.Fprintf(&b, "rules %d", c.rules)
	if c.rules == 0 {
		b.WriteString(" (the genesis names none, so 1)")
	}
	if c.password {
		b.WriteString(", password joins")
	} else {
		b.WriteString(", open joins")
	}
	if c.voteAll {
		b.WriteString(", every member votes")
	}
	if c.witnesses > 0 {
		fmt.Fprintf(&b, ", %d witnesses (quorum %d)", c.witnesses, c.quorum)
	}
	fmt.Fprintf(&b, ", %d standbys", c.standbys)
	if c.relay {
		b.WriteString(", a relay")
	}
	if c.story {
		b.WriteString(", mostly tasks worked through, so members earn votes")
	}
	return b.String()
}

func stateFile(seed uint64) (string, []byte) {
	g := randomLog(seed, 200)
	entries, st := record(g.log)
	final, err := proto.Canonical(st)
	if err != nil {
		panic(err)
	}
	f := stateLog{Format: conformance.Format, Kind: "state-log", Description: describe(g),
		Source: fmt.Sprintf("internal/state randomLog(%d, 200)", seed), Swarm: st.SwarmID, Entries: entries,
		FinalState: string(final)}
	return fmt.Sprintf("state/seed-%03d.json", seed), conformance.Encode(f)
}

// chainLogs are logs whose every verdict follows from signatures, membership, joins and the author and host chains,
// so a checker without the rest of the rules can predict each one.
func chainLogs() []chainLog {
	g := newGen(1, genConfig{rules: 3})
	g.genesis()
	f := g.members[0]
	post := map[string]any{"oas": "msg.post"}
	swarm := func() string { return g.st.SwarmID }
	_ = g.send(f, post, "hello")
	alice, _ := g.join("alice")
	_ = g.send(alice, post, "first")
	id, m := g.messageAt(alice, alice.key, swarm(), post, "the same position again", alice.n, alice.last)
	_ = g.push(alice, id, m)
	id, m = g.messageAt(alice, alice.key, swarm(), post, "a gap", alice.n+2, alice.last)
	_ = g.push(alice, id, m)
	id, m = g.messageAt(alice, alice.key, swarm(), post, "a wrong prev", alice.n+1, f.last)
	_ = g.push(alice, id, m)
	_ = g.send(alice, post, "second")
	bob := &gActor{id: "bob", key: g.key()}
	_ = g.send(bob, post, "not joined")
	id, m = g.messageAt(alice, bob.key, swarm(), post, "alice's name, bob's key", alice.n+1, alice.last)
	_ = g.push(alice, id, m)
	id, m = g.message(alice, swarm(), post, "signed")
	m.Parts[0].Text = "changed after signing"
	id, _, _ = proto.ID(m)
	_ = g.push(alice, id, m)
	id, m = g.messageAt(alice, alice.key, swarm(), nil, "no action", alice.n+1, alice.last)
	_ = g.push(alice, id, m)
	id, m = g.messageAt(alice, alice.key, "oas1other", post, "", alice.n+1, alice.last)
	meta, _ := m.SwarmMeta()
	meta.Swarm = "oas1other"
	_ = proto.Sign(&m, meta, alice.key)
	id, _, _ = proto.ID(m)
	_ = g.push(alice, id, m)
	join := map[string]any{"oas": "member.join", "harness": "gen"}
	id, m = g.messageAt(alice, alice.key, swarm(), join, "", 1, "")
	_ = g.push(nil, id, m)
	carol := &gActor{id: "carol", key: g.key()}
	id, m = g.messageAt(carol, carol.key, swarm(), join, "", 2, f.last)
	_ = g.push(nil, id, m)
	id, m = g.messageAt(carol, alice.key, swarm(), join, "", 1, "")
	_ = g.push(nil, id, m)
	_, _ = g.join("carol")
	_ = g.send(f, map[string]any{"oas": "x.future", "note": "a kind these rules don't know"}, "")
	id, m = g.messageAt(f, f.key, swarm(), post, "after the unknown kind, the same position", f.n, f.last)
	_ = g.push(f, id, m)
	id, m = g.messageAt(g.host, g.host.key, swarm(), map[string]any{"oas": "clock.tick", "round": 1000,
		"signature": "00", "root": g.st.Root()}, "", 5, "")
	_ = g.push(nil, id, m)
	id, m = g.messageAt(g.host, alice.key, swarm(), map[string]any{"oas": "clock.tick", "round": 1000,
		"signature": "00", "root": g.st.Root()}, "", 1, "")
	_ = g.push(nil, id, m)
	_ = g.send(alice, map[string]any{"oas": "member.leave"}, "")
	_ = g.send(alice, post, "after leaving")
	_ = g.send(f, post, "still here")
	chains, _ := record(g.log)

	h := newGen(2, genConfig{rules: 3})
	early := &gActor{id: "early", key: h.key()}
	id, m = h.messageAt(early, early.key, "", post, "before the genesis", 1, "")
	_ = h.push(nil, id, m)
	founder := &gActor{id: "founder", key: h.key()}
	id, m = h.message(founder, "", Genesis{Kind: "swarm.genesis", Name: "late", Goal: "Begin second",
		Rules: 3, Join: Join{Mode: "open"}, HostKey: did(h.host.key)}, "")
	_ = h.push(founder, id, m)
	pre, _ := record(h.log)

	return []chainLog{
		{Name: "chains", Description: "joins, posts and a leave with every way an author's or the host's chain " +
			"breaks, strangers, a borrowed key, a tampered message, no action, another swarm and an unknown kind",
			Entries: chains},
		{Name: "before-genesis", Description: "an entry before the genesis, which then can't be the first entry",
			Entries: pre},
	}
}

func vectorFiles() map[string][]byte {
	files := map[string][]byte{}
	for _, seed := range vectorSeeds {
		name, data := stateFile(seed)
		files[name] = data
	}
	for _, e := range edgeLogs() {
		name, data := edgeFile(e)
		files[name] = data
	}
	files["wire/author-chain.json"] = conformance.Encode(conformance.File{Format: conformance.Format,
		Kind: "author-chain", Description: "Logs whose verdicts follow from signatures, joins, membership and the " +
			"author and host chains alone, with the state root after each entry.", Vectors: chainLogs()})
	return files
}

// vectorRules is the newest rules version the state vectors' build applies: they are rules 1 to 3's, and a build that
// applies newer rules writes and replays them as one capped there would.
const vectorRules = 3

func TestStateVectorsCurrent(t *testing.T) {
	if raceEnabled {
		t.Skip("writes 11 logs; the race detector only slows it")
	}
	defer capRules(vectorRules)()
	if err := conformance.Sync(vectorRoot, vectorFiles(), *update, "state"); err != nil {
		t.Fatal(err)
	}
}

// replayVectors applies a vector log's entries from their bytes and checks every verdict, class, error and root.
func replayVectors(t *testing.T, name string, entries []stateEntry) *State {
	t.Helper()
	st := New()
	for i, e := range entries {
		var m proto.Message
		if err := json.Unmarshal([]byte(e.Entry), &m); err != nil {
			t.Fatalf("%s entry %d: %v", name, i, err)
		}
		id, c, err := proto.ID(m)
		if err != nil || id != e.ID || string(c) != e.Entry {
			t.Fatalf("%s entry %d: the bytes aren't canonical or the id isn't theirs: %s, %v", name, i, id, err)
		}
		verdict, class, msg := "applied", "", ""
		if _, err := st.ApplyTx(int64(i), id, m); err != nil {
			verdict, class, msg = "refused", refusalClass(st, m, err), err.Error()
		}
		if verdict != e.Verdict || class != e.Class || msg != e.Error {
			t.Fatalf("%s entry %d (%s): got %s %s %q, the vector says %s %s %q", name, i, e.Kind, verdict, class, msg,
				e.Verdict, e.Class, e.Error)
		}
		if root := st.Root(); root != e.Root {
			t.Fatalf("%s entry %d (%s): root %s, the vector says %s", name, i, e.Kind, root, e.Root)
		}
	}
	return st
}

func TestStateVectors(t *testing.T) {
	defer capRules(vectorRules)()
	paths, err := filepath.Glob(filepath.Join(vectorRoot, "state", "*.json"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no state vectors under %s (%v)", vectorRoot, err)
	}
	sort.Strings(paths)
	applied, refused := 0, map[string]int{}
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var f stateLog
		if err := json.Unmarshal(raw, &f); err != nil {
			t.Fatal(err)
		}
		if f.Format != conformance.Format || f.Kind != "state-log" {
			t.Fatalf("%s: format %q kind %q", path, f.Format, f.Kind)
		}
		st := replayVectors(t, filepath.Base(path), f.Entries)
		if final, _ := proto.Canonical(st); string(final) != f.FinalState || st.SwarmID != f.Swarm {
			t.Fatalf("%s: the final state differs", path)
		}
		for _, e := range f.Entries {
			if e.Verdict == "applied" {
				applied++
			} else {
				refused[e.Class]++
			}
		}
	}
	raw, err := os.ReadFile(filepath.Join(vectorRoot, "wire", "author-chain.json"))
	if err != nil {
		t.Fatal(err)
	}
	var chains struct {
		Vectors []chainLog `json:"vectors"`
	}
	if err := json.Unmarshal(raw, &chains); err != nil {
		t.Fatal(err)
	}
	for _, l := range chains.Vectors {
		replayVectors(t, "author-chain "+l.Name, l.Entries)
	}
	t.Logf("%d state logs: %d entries applied, refused by class %v; %d author-chain logs", len(paths), applied,
		refused, len(chains.Vectors))
}
