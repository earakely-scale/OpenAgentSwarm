package state

import (
	"fmt"
	"os"
	"slices"
	"testing"
)

// TestRemovalSeatsMatchesOpened checks, over random logs on rules 4 to 7, that every member.remove a log opens gets
// the electorate RemovalSeats gave for its member just before, and no third. Under the race detector it stops at four
// removals per rules version: the jobs without it replay every log.
func TestRemovalSeatsMatchesOpened(t *testing.T) {
	type seated struct{ agents, dormant []string }
	logs, enough := envInt("OAS_PROPERTY_SEATS", 40), 0
	switch {
	case raceEnabled && os.Getenv("OAS_PROPERTY_SEATS") == "":
		enough = 4
	case testing.Short():
		logs = 8
	}
	for rules := 4; rules <= RulesVersion; rules++ {
		cases, dormant := 0, 0
		for seed := uint64(1); seed <= uint64(logs) && (enough == 0 || cases < enough); seed++ {
			g := newGen4(seed, rules)
			seen := map[string]bool{}
			for id := range g.st.Proposals {
				seen[id] = true
			}
			for len(g.log) < 300 {
				before := map[string]seated{}
				for id := range g.st.Members {
					a, d := g.st.RemovalSeats(id)
					before[id] = seated{a, d}
				}
				n := len(g.log)
				g.randomStep()
				for _, id := range sortedKeys(g.st.Proposals) {
					if seen[id] {
						continue
					}
					seen[id] = true
					p := g.st.Proposals[id]
					if p.Type != "member.remove" || p.Reconfirms != "" || len(g.log) != n+1 {
						continue
					}
					want, ok := before[p.Value]
					if !ok {
						t.Fatalf("rules %d, seed %d, entry %d: %s removes %q, which wasn't a member before", rules,
							seed, len(g.log), id, p.Value)
					}
					got := seated{p.Electorate, p.Dormant}
					if !slices.Equal(got.agents, want.agents) || !slices.Equal(got.dormant, want.dormant) ||
						len(p.Third) > 0 {
						t.Fatalf("rules %d, seed %d, entry %d: %s opened with %s and third %v; RemovalSeats gave %s",
							rules, seed, len(g.log), id, fmt.Sprint(got), p.Third, fmt.Sprint(want))
					}
					cases++
					if len(p.Dormant) > 0 {
						dormant++
					}
				}
			}
		}
		want := logs
		if enough > 0 {
			want = enough
		}
		if cases < want {
			t.Fatalf("rules %d: only %d member.remove proposals opened, want %d", rules, cases, want)
		}
		t.Logf("rules %d: %d removals opened, %d with dormant seats", rules, cases, dormant)
	}
}

func TestRemovalSeatsNilForNoMember(t *testing.T) {
	g := newGen4(1, 4)
	if a, d := g.st.RemovalSeats("no-such-member"); a != nil || d != nil {
		t.Fatalf("RemovalSeats of no member = %v %v, want nil", a, d)
	}
}
