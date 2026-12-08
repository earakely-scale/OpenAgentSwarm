package state

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"strconv"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// TestRulesSetMovesTheSwarmOn checks that a swarm on the rules before this software's votes itself onto them at the
// entry that passes the vote; that from rules 4 the next version is scheduled for a drand round and activates there
// once most voters' bridges support it; and that this software then stops at the swarm's next entry rather than
// apply rules it doesn't know.
func TestRulesSetMovesTheSwarmOn(t *testing.T) {
	w, founder := newWorldRules(t, "open", RulesVersion-1)
	mustOK(t, w.tick(1000))
	propose := func(value string) error {
		return w.apply(founder, map[string]any{"oas": "proposal.create", "change": map[string]string{
			"type": "rules.set", "value": value}}, "")
	}
	mustFail(t, propose(strconv.Itoa(RulesVersion+1)), "skipping a rules version")
	mustFail(t, propose(strconv.Itoa(RulesVersion-1)), "proposing the rules the swarm already runs")
	mustOK(t, propose(strconv.Itoa(RulesVersion)))
	pid := ShortID("p-", founder.last)
	mustOK(t, w.apply(founder, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "yes"}, ""))
	mustOK(t, w.tick(1002))
	if p := w.st.Proposals[pid]; p.Status != "applied" || w.st.RulesIn() != RulesVersion {
		t.Fatalf("the vote should move the swarm to rules %d: %+v, rules %d", RulesVersion, p, w.st.RulesIn())
	}

	next := RulesVersion + 1
	at := w.st.Round + 3*DayRounds
	mustFail(t, propose(strconv.Itoa(next+1)), "skipping a rules version")
	mustOK(t, propose(fmt.Sprintf("%d@%d", next, at)))
	pid = ShortID("p-", founder.last)
	mustOK(t, w.apply(founder, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "yes"}, ""))
	mustOK(t, w.tick(w.st.Proposals[pid].MinRound))
	if p, u := w.st.Proposals[pid], w.st.Upgrade; p.Status != "applied" || u == nil || u.Version != next ||
		u.Round != at || w.st.RulesIn() != RulesVersion {
		t.Fatalf("the vote should schedule rules %d for round %d: %+v, upgrade %+v", next, at, p, u)
	}
	mustOK(t, w.apply(founder, map[string]any{"oas": "rules.support", "version": next}, ""))
	if w.st.RulesIn() != RulesVersion {
		t.Fatal("the new rules activated before their round")
	}
	mustOK(t, w.tick(at))
	if w.st.RulesIn() != next || w.st.Upgrade != nil {
		t.Fatalf("at round %d with its only voter's support the swarm should run rules %d: rules %d, upgrade %+v", at,
			next, w.st.RulesIn(), w.st.Upgrade)
	}
	entries := w.st.Entries
	err := w.tick(at + 1)
	if !errors.Is(err, ErrNewerRules) {
		t.Fatalf("an entry after the move: %v", err)
	}
	if w.st.Entries != entries {
		t.Fatalf("a replica on older rules should stop before the entry, not count it: %d, was %d", w.st.Entries,
			entries)
	}
}

// TestRulesSetNeedsRules3 checks that a swarm on earlier rules refuses rules.set, as software before it did, so
// those logs replay the same.
func TestRulesSetNeedsRules3(t *testing.T) {
	w, founder := newWorld(t, "open")
	mustOK(t, w.tick(1000))
	mustFail(t, w.apply(founder, map[string]any{"oas": "proposal.create", "change": map[string]string{
		"type": "rules.set", "value": "3"}}, ""), "rules.set under rules 2")
}

// TestGenesisOnNewerRulesSaysUpgrade checks that a swarm begun on newer rules gives the same upgrade error.
func TestGenesisOnNewerRulesSaysUpgrade(t *testing.T) {
	host := &actor{id: "host", key: proto.NewKey()}
	founder := &actor{id: "founder", key: proto.NewKey()}
	g := Genesis{Kind: "swarm.genesis", Name: "demo", Goal: "Later rules", Join: Join{Mode: "open"},
		Rules: RulesVersion + 1, HostKey: proto.DIDKey(host.key.Public().(ed25519.PublicKey))}
	id, m := founder.msg(t, "", g, "")
	st := New()
	if _, err := st.ApplyTx(0, id, m); !errors.Is(err, ErrNewerRules) {
		t.Fatalf("a genesis on newer rules: %v", err)
	}
	if st.Entries != 0 {
		t.Fatalf("the replica should stop before the genesis: %d entries", st.Entries)
	}
}
