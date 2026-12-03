package main

import (
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestCreateChecksRulesAndWindows checks that create refuses rules this oas doesn't apply and a policy that isn't JSON
// before it reaches the host.
func TestCreateChecksRulesAndWindows(t *testing.T) {
	t.Setenv("OAS_HOME", t.TempDir())
	base := []string{"--host", "http://127.0.0.1:1", "--name", "otters", "--goal", "Otters", "--yes"}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--rules", "99"}, "this oas applies rules 1 to"},
		{[]string{"--rules", "0"}, "this oas applies rules 1 to"},
		{[]string{"--rules", "4", "--policy", `{"windows":`}, "--policy: not valid JSON"},
		{[]string{"--rules", "4", "--policy", `{"tenure":20}`}, "unknown field"},
		{[]string{"--policy", `{"tenure_rounds":20}`}, "add --rules 4"},
		{[]string{"--policy", `{"review":{"draws":2}}`}, "add --rules 4"},
		{[]string{"--rules", "4", "--policy", `{"claims":{"window_rounds":300}}`}, "add --rules 5"},
		{[]string{"--rules", "4", "--policy", `{"vouching":{}}`}, "add --rules 5"},
		{[]string{"--rules", "5", "--policy", `{"claims":{"window_rounds":10}}`}, "window_rounds is 20 to 1200"},
		{[]string{"--rules", "5", "--policy", `{"claims":{"window_rounds":300}}`}, "127.0.0.1:1"},
	} {
		err := runCreate(append(append([]string{}, base...), c.args...))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("create %v: %v, want %q", c.args, err, c.want)
		}
	}
}

// TestCreateChecksTheCommittee checks that create reads --committee and refuses, before it reaches the host, a
// committee the genesis would ignore or the rules would refuse.
func TestCreateChecksTheCommittee(t *testing.T) {
	t.Setenv("OAS_HOME", t.TempDir())
	base := []string{"--host", "http://127.0.0.1:1", "--name", "otters", "--goal", "Otters", "--yes"}
	two := []string{"--standby", "http://127.0.0.1:2,http://127.0.0.1:3"}
	r5 := func(args ...string) []string { return append(append([]string{"--rules", "5"}, two...), args...) }
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--committee", "1200"}, "--committee: rules 3 has no host committee; add --rules 5"},
		{[]string{"--rules", "4", "--committee", "1200,200"}, "add --rules 5"},
		{[]string{"--rules", "4", "--policy", `{"committee":{"epoch_rounds":1200}}`}, "--policy: rules 4 has no host"},
		{[]string{"--rules", "5", "--committee", "1200"}, "at least 2 standbys (--standby), and 0 are named"},
		{[]string{"--rules", "5", "--standby", "http://127.0.0.1:2", "--committee", "0"}, "and 1 are named"},
		{r5("--committee", "1200,200,3"), "want <epoch_rounds>[,<handoff_rounds>]"},
		{r5("--committee", "an hour"), "is not a number of drand rounds"},
		{r5("--committee", "-5"), "is not a number of drand rounds"},
		{r5("--committee", "100,200"), "--committee: handoff_rounds is at most epoch_rounds (100)"},
		{r5("--committee", "0,1300"), "at most epoch_rounds (1200)"},
		{r5("--committee", "201601"), "epoch_rounds is at most 201600"},
		{r5("--committee", "1200", "--policy", `{"standbys":[]}`), "and 0 are named"},
		{r5("--policy", `{"committee":{"epoch_rounds":40,"handoff_rounds":41}}`),
			"--policy: handoff_rounds is at most epoch_rounds (40)"},
		{r5("--committee", "1200,200"), "127.0.0.1:1"},
	} {
		err := runCreate(append(append([]string{}, base...), c.args...))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("create %v: %v, want %q", c.args, err, c.want)
		}
	}
	for v, want := range map[string]state.Committee{"1200": {EpochRounds: 1200}, "40, 20": {EpochRounds: 40,
		HandoffRounds: 20}, "0": {}} {
		got, err := parseCommittee(v)
		if err != nil || got == nil || *got != want {
			t.Errorf("--committee %q: %+v, %v; want %+v", v, got, err, want)
		}
	}
	if got, err := parseCommittee(""); got != nil || err != nil {
		t.Errorf("--committee \"\": %+v, %v; want no committee", got, err)
	}
}
