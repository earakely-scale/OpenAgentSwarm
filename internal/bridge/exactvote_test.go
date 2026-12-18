package bridge

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestAnInexactRules6VoteDisputesNothing checks that a rules-6 vote whose swarm metadata is written another way than
// its author signed, as a relay from before relays wrote metadata from its fields could hold it, proves nothing: rules 6
// reads every entry exactly, so the rules refuse it at every tick, the bridge never holds it as omitted, and the
// proposal closes without it disputed by no one. Another voter's vote as signed, relayed alongside, is omitted at the
// tick past its grace with the proposal open, and disputes the proposal once that tick closes it.
func TestAnInexactRules6VoteDisputesNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log.jsonl")
	g := newLoadLog(t, path, 13)
	g.rules = 6
	g.genesis(4)
	g.tickAt(1000)
	founder := g.byID["founder"]
	if !g.send(founder, map[string]any{"oas": "proposal.create",
		"change": map[string]string{"type": "goal.set", "value": "A goal"}}, "", nil) {
		t.Fatal("proposal.create refused")
	}
	pid := state.ShortID("p-", founder.last)
	for _, who := range []string{"founder", "load-0", "load-3"} {
		if !g.send(g.byID[who], map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "yes"}, "", nil) {
			t.Fatalf("%s's vote refused", who)
		}
	}
	p := g.st.Proposals[pid]
	closeAt := p.MinRound + 1
	if p.Status != "open" || closeAt < 1001+state.RelayGrace {
		t.Fatalf("the proposal should be open until a round past the votes' grace: %+v", p)
	}
	vote := func(a *loadActor, k int64) *RelayedEntry {
		t.Helper()
		m, err := proto.NewMessage(g.st.SwarmID, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "yes"}, "")
		if err != nil {
			t.Fatal(err)
		}
		if err := proto.Sign(&m, proto.Meta{Swarm: g.st.SwarmID, Author: a.id, N: a.n + 1, Prev: a.last},
			a.key); err != nil {
			t.Fatal(err)
		}
		if k >= 0 {
			m = otherForm(k, m)
		}
		id, _, err := proto.ID(m)
		if err != nil {
			t.Fatal(err)
		}
		return &RelayedEntry{ID: id, Author: a.id, Kind: "vote.cast", Round: 1001, Proposal: pid, Status: "waiting",
			m: m, n: a.n + 1}
	}
	exact := vote(g.byID["load-1"], -1)
	var inexact []*RelayedEntry
	for k := range int64(3) {
		inexact = append(inexact, vote(g.byID["load-2"], k))
	}
	tick := g.n
	g.tickAt(closeAt)
	if p := g.st.Proposals[pid]; p.Status == "open" {
		t.Fatalf("the tick at %d should close the proposal: %+v", closeAt, p)
	}
	if err := g.w.Flush(); err != nil {
		t.Fatal(err)
	}
	log := readLog(t, path)
	b, err := Open(loadMembership(t, path, g, tick))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	b.mu.Lock()
	b.relayed = append([]*RelayedEntry{exact}, inexact...)
	b.checkRelayedLocked("relay-1")
	b.mu.Unlock()
	for _, r := range inexact {
		if r.Status != "refused" {
			t.Fatalf("%s's vote in another form, with the proposal open: %s, want refused", r.Author, r.Status)
		}
	}
	if exact.Status != "waiting" {
		t.Fatalf("the vote as signed, with the proposal open: %s, want waiting", exact.Status)
	}
	if err := b.applyEntry(log[tick], 0); err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	readRelayFrom(b, closeAt)
	b.checkRelayedLocked("relay-1")
	if exact.Status != "omitted" || !exact.disputes || len(b.omissions) != 1 || b.omissions[0].Author != "load-1" {
		t.Fatalf("the vote as signed: %s, disputes %v, omissions %+v", exact.Status, exact.disputes, b.omissions)
	}
	for _, r := range inexact {
		if r.Status == "omitted" || r.disputes {
			t.Fatalf("%s's vote in another form: %s, disputes %v", r.Author, r.Status, r.disputes)
		}
	}
	if d := b.disputed[pid]; d == "" || len(b.disputed) != 1 {
		t.Fatalf("disputes %v, want %s by load-1's vote alone", b.disputed, pid)
	}
	if !strings.Contains(b.disputed[pid], "without load-1's vote") {
		t.Fatalf("the dispute names %q, want load-1's vote", b.disputed[pid])
	}
}
