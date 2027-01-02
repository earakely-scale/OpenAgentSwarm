package state

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// shown is a state's fields as JSON has them, without what any entry of this author changes: its chain, when it was active, and the count.
func shown(t *testing.T, s *State, author string) map[string]any {
	t.Helper()
	raw, err := json.Marshal(s)
	mustOK(t, err)
	var out map[string]any
	mustOK(t, json.Unmarshal(raw, &out))
	delete(out, "entries")
	m := out["members"].(map[string]any)[author].(map[string]any)
	delete(m, "n")
	delete(m, "last")
	delete(m, "last_active_round")
	return out
}

// Nothing of rules 8 is within reach of a swarm on the rules before it: its entries are logged and do nothing, as any kind
// that the rules don't know, no vote makes its changes or moves the swarm to them, and no batch applies.
func TestOlderRulesKnowNothingOfRules8(t *testing.T) {
	hash := fmt.Sprintf("%064x", 1)
	full := map[string]any{"place": "p", "machine": "m", "key": "k", "number": 1, "until": 1 << 30, "seen": "1:" + hash, "sig": "s",
		"machine_sig": "s", "person_sig": "s", "proof": map[string]any{}, "receipt": "r", "others": []string{"o"}, "start": hash, "since": 1,
		"before": hash, "own": hash, "kept": hash, "last": hash, "entries": []string{hash}, "network_key": "k", "network_sig": "s",
		"inbox": true, "task": "t", "file": "sha256:" + hash}
	kinds := []string{seatMachine, seatKey, seatLeave, seatCancel, seatTwice, logSeen, logDrop, logEnd, authorForked, contentHold,
		memberMachine, registryReceipt, "clock.step"}
	for rules := 3; rules <= ReleasedRules; rules++ {
		t.Run(fmt.Sprint(rules), func(t *testing.T) {
			w, f := newWorldRules(t, "open", rules)
			mustOK(t, w.tick(1000))
			before := shown(t, w.st, f.id)
			for _, kind := range kinds {
				act := maps.Clone(full)
				act["oas"] = kind
				if err := w.apply(f, act, ""); err != nil {
					t.Errorf("a %s isn't logged: %v", kind, err)
				}
				if after := shown(t, w.st, f.id); !reflect.DeepEqual(before, after) {
					t.Fatalf("a %s changes the state from\n%v\nto\n%v", kind, before, after)
				}
			}
			for typ, value := range map[string]string{seatsSet: `{"seats_target":7}`, logEnd: `{"since":1}`, "content.withdraw": hash,
				"members.remove": f.id, "rules.set": "8", "log.move": "members"} {
				if err := w.apply(f, map[string]any{"oas": "proposal.create", "change": map[string]string{"type": typ, "value": value}},
					""); err == nil && (rules < 7 || typ != "rules.set") {
					t.Errorf("a %s is proposed", typ)
				}
			}
			s := w.st
			if _, err := s.ApplyBatch(s.Entries, Batch{Roots: testRoots}); err == nil {
				t.Error("a batch applies")
			}
			if err := s.GoOn([]string{s.Members[f.id].Principal}, nil, nil, s.Entries, testRoots); err == nil {
				t.Error("a seat goes on")
			}
			if s.byMembers() || s.MemberHeld || s.Seats != nil || s.Epoch != nil || s.Starts != nil || s.GivenUp != nil || s.Day != nil {
				t.Errorf("the state has something of rules 8: %+v", s)
			}
		})
	}
}

// No released program applies rules 8, however the log comes to them.
func TestNoReleaseAppliesRules8(t *testing.T) {
	if ReleasedRules >= 8 || RulesVersion >= 8 {
		t.Fatalf("rules %d are released, and tests apply %d", ReleasedRules, RulesVersion)
	}
	m := newFounding(t).entry(nil)
	id, _, err := proto.ID(m)
	mustOK(t, err)
	if _, err := New().Apply(0, id, m); err == nil {
		t.Error("a log that its members hold from the start is applied")
	}
	w, f := newWorldRules(t, "open", ReleasedRules)
	mustOK(t, w.tick(1000))
	w.st.Rules = 8
	if err := w.apply(f, map[string]any{"oas": seatLeave}, ""); err == nil {
		t.Error("an entry is applied in a swarm on rules 8")
	}
	if _, err := w.st.ApplyBatch(w.st.Entries, Batch{}); err == nil {
		t.Error("a batch is applied in a swarm on rules 8")
	}
}
