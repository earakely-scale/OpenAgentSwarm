package state

import (
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"maps"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// TestNoRulesReadACheckTime: check_seconds on a review or a reveal, whatever it holds, changes neither what any rules
// version does with the entry nor the state it leaves.
func TestNoRulesReadACheckTime(t *testing.T) {
	for rules := 1; rules <= 7; rules++ {
		t.Run(fmt.Sprint(rules), func(t *testing.T) {
			t.Parallel()
			seen := map[string]int{}
			for seed := uint64(1); seed <= 4; seed++ {
				g := checkTimeLog(seed, rules)
				st := New()
				for i, e := range g.log {
					act, ok := e.m.Action()
					kind := act.Kind
					meta, _ := e.m.SwarmMeta()
					a := g.byID[meta.Author]
					if ok && a != nil && did(a.key) == meta.Key && (kind == "task.review" || kind == "task.reveal") {
						plain := st.Clone()
						_, want := plain.ApplyTx(int64(i), e.id, e.m)
						for _, v := range []string{"640", `"long"`, "null"} {
							told := st.Clone()
							_, err := told.ApplyTx(int64(i), e.id, withCheckSeconds(t, e.m, v, meta, a.key))
							if fmt.Sprint(err) != fmt.Sprint(want) || told.Root() != plain.Root() {
								t.Fatalf("rules %d, seed %d, entry %d, %s with check_seconds %s: %v, without: %v", rules,
									seed, i, kind, v, err, want)
							}
						}
						if want == nil {
							seen[kind]++
						}
					}
					_, _ = st.ApplyTx(int64(i), e.id, e.m)
				}
			}
			if seen["task.review"] == 0 || rules >= 5 && seen["task.reveal"] == 0 {
				t.Errorf("rules %d: the logs hold too few applied reviews and reveals: %v", rules, seen)
			}
		})
	}
}

func checkTimeLog(seed uint64, rules int) *gen {
	if rules < 4 {
		return bigLogRules(seed, rules, 12, 30, 250)
	}
	return randomLogRules(seed, 400, rules)
}

// withCheckSeconds is m with check_seconds in its action, signed again by its author.
func withCheckSeconds(t *testing.T, m proto.Message, value string, meta proto.Meta,
	key ed25519.PrivateKey) proto.Message {
	out := m
	out.Parts = append([]proto.Part{}, m.Parts...)
	for i, p := range out.Parts {
		var act map[string]json.RawMessage
		if p.Data == nil || json.Unmarshal(p.Data, &act) != nil || act["oas"] == nil {
			continue
		}
		act["check_seconds"] = json.RawMessage(value)
		raw, err := json.Marshal(act)
		if err != nil {
			t.Fatal(err)
		}
		out.Parts[i].Data = raw
		out.Metadata = maps.Clone(m.Metadata)
		meta.Sig = ""
		if err := proto.Sign(&out, meta, key); err != nil {
			t.Fatal(err)
		}
		return out
	}
	t.Fatal("no action in the entry")
	return out
}
