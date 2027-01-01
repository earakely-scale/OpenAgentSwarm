package state

import (
	"math/rand/v2"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// TestApplyLogged replays random logs, and before random entries logs one the rules refuse: a claim of a task that
// isn't there, signed by a current member at its chain's next position. It must move only that member's chain and the
// entry count. A batch of them, with entries that may not be logged between, is then undone.
func TestApplyLogged(t *testing.T) {
	refusedSeen, barred, seeds := 0, 0, 20
	if raceEnabled {
		seeds = 2
	}
	for seed := uint64(1); seed <= uint64(seeds); seed++ {
		for rules, log := range map[int]func(uint64, int) *gen{5: randomLog5, 7: randomLog7} {
			g := log(seed, 120)
			r := rand.New(rand.NewPCG(seed, uint64(rules)))
			st := New()
			for i, e := range g.log {
				want := st.Clone()
				wantEff, wantErr := want.ApplyTx(int64(i), e.id, e.m)
				if i > 0 && st.Moving == nil && r.IntN(4) == 0 { // rules 8 has no host to move
					before := viewOf(st)
					st.OpenBatch()
					for range 1 + r.IntN(3) {
						a := pick(g, g.members)
						mem := st.Members[a.id]
						if mem == nil || mem.Left || mem.Removed || mem.Key != did(a.key) {
							continue
						}
						claim := map[string]any{"oas": "task.claim", "task": "t-0000000000"}
						id, m := g.messageAt(a, a.key, "", claim, "", mem.N+1, mem.Last)
						plain := st.Clone()
						_, refused, err := st.ApplyLogged(st.Entries, id, m)
						if err != nil || refused == nil {
							t.Fatalf("rules %d, seed %d, entry %d: refused %v, err %v", rules, seed, i, refused, err)
						}
						refusedSeen++
						pm := plain.Members[a.id]
						pm.N, pm.Last = pm.N+1, id
						plain.Entries++
						if d := viewJSON(t, plain); d != viewJSON(t, st) || st.Root() != freshRoot(plain) {
							t.Fatalf("rules %d, seed %d, entry %d: more than the chain changed", rules, seed, i)
						}
						old := viewOf(st)
						if _, refused, err := st.ApplyLogged(st.Entries, id, m); err == nil || refused != nil {
							t.Fatalf("rules %d, seed %d: the same entry twice: refused %v, err %v", rules, seed, refused, err)
						}
						barred++
						if d := old.diff(viewOf(st)); d != "" {
							t.Fatalf("rules %d, seed %d: an entry that may not be logged: %s", rules, seed, d)
						}
					}
					if err := st.UndoBatches(1); err != nil {
						t.Fatal(err)
					}
					if d := before.diff(viewOf(st)); d != "" || st.Root() != before.root {
						t.Fatalf("rules %d, seed %d, entry %d, undone: %s", rules, seed, i, d)
					}
				}
				if wantErr != nil {
					_, _ = st.ApplyTx(int64(i), e.id, e.m)
					continue
				}
				eff, refused, err := st.ApplyLogged(int64(i), e.id, e.m)
				if err != nil || refused != nil || eff.Kind != wantEff.Kind || st.Root() != freshRoot(want) {
					t.Fatalf("rules %d, seed %d, entry %d (%s): refused %v, err %v", rules, seed, i, kindOf(e), refused, err)
				}
			}
		}
	}
	if refusedSeen < 25*seeds || barred < 25*seeds {
		t.Fatalf("only %d entries without effect and %d barred", refusedSeen, barred)
	}
	t.Logf("%d entries without effect, %d that may not be logged", refusedSeen, barred)
}

func viewJSON(t *testing.T, s *State) string {
	t.Helper()
	c, err := proto.Canonical(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(c)
}
