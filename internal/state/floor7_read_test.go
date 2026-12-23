package state

import (
	"slices"
	"testing"
)

// TestFloor7ReadsSayWhatTheRulesRefuse checks CanPermit against checker.permit proposals themselves, before rules 7
// and for each of the value's refusals in Apply's order, and the floor and permits a bridge reads.
func TestFloor7ReadsSayWhatTheRulesRefuse(t *testing.T) {
	c := &vctx{t: t, p: profiles()[0]}
	v := c.world("all", 1, func(g *Genesis) { g.Rules = 6 })
	mustOK(t, v.apply(v.founder, map[string]any{"oas": "repo.create", "name": "core"}, ""))
	_, err := v.propose(v.founder, "checker.permit", PermitValue("core", "t-none"))
	sameRefusal(t, v.st.CanPermit("core", "t-none"), err)
	if v.st.Floor("core") != nil {
		t.Fatalf("rules 6's floor: %v", v.st.Floor("core"))
	}

	w := c.resetWorld(3, 0, 2*DayRounds)
	mustOK(t, w.apply(w.founder, map[string]any{"oas": "repo.create", "name": "lib"}, ""))
	if w.st.Floor("core") != nil {
		t.Fatalf("the base's floor: %v", w.st.Floor("core"))
	}
	w.govern(gov("base", map[string]any{"protected": map[string][]string{"core": {"scripts/**", ".oas/**"}}}))
	if got := w.st.Floor("core"); !slices.Equal(got, []string{"scripts/**", ".oas/**"}) || w.st.Floor("lib") != nil {
		t.Fatalf("the floor: core %v, lib %v", got, w.st.Floor("lib"))
	}
	code, lib, plain := w.codeTaskOpen("core"), w.codeTaskOpen("lib"), w.newTask()
	done := w.step(w.by["m00"], 'a')
	held := w.codeTaskOpen("core")
	pid := w.permits(held)[0]
	if w.st.PermitOf("core", held) != pid || w.st.PermitOf("core", code) != "" || w.st.PermitOf("lib", held) != "" {
		t.Fatalf("PermitOf: %q, %q, %q", w.st.PermitOf("core", held), w.st.PermitOf("core", code),
			w.st.PermitOf("lib", held))
	}
	for _, r := range [][2]string{{"nope", "t-none"}, {"core", "t-none"}, {"core", lib}, {"lib", code},
		{"core", plain}, {"core", done}, {"core", held}, {"core", code}} {
		sameRefusal(t, w.st.CanPermit(r[0], r[1]), w.proposeSigned(w.founder, "checker.permit", PermitValue(r[0], r[1])))
	}
}
