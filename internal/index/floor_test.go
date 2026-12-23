package index

import (
	"slices"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestFloorOf: a step is judged against the floor it was submitted under, none when a governance.set changed the floor
// after it, and names the permit it used; a change not accepted yet is judged against the floor now and names the
// permit its task holds. Paths match as bridges match them, ignoring case and taking a folder's files.
func TestFloorOf(t *testing.T) {
	st := &state.State{Rules: 7,
		Policy: state.Policy{Governance: &state.Governance{Protected: map[string][]string{"lib": {"RULES.md", "scripts/**"}}}},
		Repos: map[string]*state.Repo{"lib": {Name: "lib", FloorAt: 10,
			Permits: []state.Permit{{Task: "t-held", Proposal: "p-2"}}}}}
	files := []FileStat{{Path: "README.md"}, {Path: "rules.md"}, {Path: "scripts/check/run.sh"}, {Path: "src/scripts"}}
	both := []string{"rules.md", "scripts/check/run.sh"}
	for _, c := range []struct {
		name, task string
		step       *state.RepoStep
		floor      []string
		permit     string
	}{
		{"a step that used a permit", "t-a", &state.RepoStep{Entry: 12, Permit: "p-1"}, both, "p-1"},
		{"a step that used none", "t-a", &state.RepoStep{Entry: 10}, both, ""},
		{"a step submitted before the floor changed", "t-a", &state.RepoStep{Entry: 9}, nil, ""},
		{"a submission whose task holds a permit", "t-held", nil, both, "p-2"},
		{"a submission whose task holds none", "t-a", nil, both, ""},
	} {
		ch := &Change{Files: files}
		floorOf(st, "lib", c.task, c.step, ch)
		if !slices.Equal(ch.Floor, c.floor) || ch.Permit != c.permit {
			t.Errorf("%s: floor %q, permit %q; want %q, %q", c.name, ch.Floor, ch.Permit, c.floor, c.permit)
		}
	}
	st.Rules = 6
	ch := &Change{Files: files}
	if floorOf(st, "lib", "t-a", nil, ch); ch.Floor != nil {
		t.Errorf("before rules 7 a change touches no floor: %q", ch.Floor)
	}
}

// TestTaskChangeStep: the change of an accepted task comes with its step, a submission's with none, and a dropped
// step's with the step the reset dropped.
func TestTaskChangeStep(t *testing.T) {
	r := &state.Repo{Name: "lib",
		Steps:  []state.RepoStep{{Task: "t-a", Head: "h1", Entry: 4, Permit: "p-1"}},
		Resets: []state.RepoReset{{Dropped: []state.RepoStep{{Task: "t-c", Head: "h3", Entry: 6, Permit: "p-3"}}}}}
	sub := &state.Submitted{Git: &state.GitChange{Base: "h1", Head: "h2"}}
	for _, c := range []struct {
		tk     *state.Task
		head   string
		permit string
		step   bool
	}{
		{&state.Task{ID: "t-a"}, "h1", "p-1", true},
		{&state.Task{ID: "t-b", Submission: sub}, "h2", "", false},
		{&state.Task{ID: "t-c"}, "h3", "p-3", true},
	} {
		ch, s := taskChange(r, c.tk)
		if ch == nil || ch.Head != c.head || (s != nil) != c.step || s != nil && s.Permit != c.permit {
			t.Errorf("%s: change %+v, step %+v", c.tk.ID, ch, s)
		}
	}
}
