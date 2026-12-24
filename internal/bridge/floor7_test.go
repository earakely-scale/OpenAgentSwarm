package bridge

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// floorFiles are checkedRepo's files and docs/RULES.md, which its declaration doesn't protect.
func floorFiles() map[string]string {
	files := maps.Clone(checkedRepo)
	files["docs/RULES.md"] = "# rules\n\nno sorry\n"
	return files
}

// floorSlow skips a test that rebuilds and checks repositories under the race detector, which adds to the package's
// budget and finds nothing in git's time: CI runs them without -race, beside the replica's memory.
func floorSlow(t *testing.T) {
	if raceEnabled {
		t.Skip("runs git through whole reviews and rebuilds; CI runs it without -race")
	}
}

// onFloor has b's state keep floor as lib's checker floor.
func onFloor(b *Bridge, floor ...string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.st.Policy.Governance = &state.Governance{Preset: "base", Protected: map[string][]string{"lib": floor}}
}

// protectedOf is a report's protected changes as file:change, with :floor for the floor's.
func protectedOf(tr *TrustReport) string {
	var out []string
	for _, p := range tr.Protected {
		s := p.File + ":" + p.Change
		if p.Floor {
			s += ":floor"
		}
		out = append(out, s)
	}
	return strings.Join(out, ",")
}

// TestFloor7RefusesTheFloorWithoutAPermit checks a reviewer's bridge on the checker floor: a change to a floor path,
// whether or not the declaration protects it too, is refused to the agent and to the person alike until a
// checker.permit for its task has applied, and then only the person's accept goes through; the check runs with the
// floor's paths as the base has them; a change to the declaration's paths alone is refused as before; a report made
// against another floor is made again. The refusals hold no peer text.
func TestFloor7RefusesTheFloorWithoutAPermit(t *testing.T) {
	floorSlow(t)
	noSandbox(t)
	repo := newCodeRepo(t, floorFiles())
	b := repo.reviewer()
	floor := []string{"docs", "lakefile.lean", "src/answer.sh"}
	onFloor(b, floor...)
	ctx := context.Background()
	cases := []struct {
		name, protected, output, refusal, person string
		edits                                    map[string]*string
	}{
		{name: "outside the floor", edits: map[string]*string{"src/other.sh": ptr("other() { :; }\n")},
			output: "answer is 42"},
		{name: "the floor only", edits: map[string]*string{"docs/RULES.md": ptr("# rules\n")},
			protected: "docs/RULES.md:modified:floor", output: "answer is 42",
			refusal: "no checker.permit for t-2 has applied", person: "no checker.permit for t-2 has applied"},
		{name: "a floor path the check reads", edits: map[string]*string{"src/answer.sh": ptr("answer() { echo 41; }\n")},
			protected: "src/answer.sh:modified:floor", output: "answer is 42",
			refusal: "no checker.permit for t-3 has applied", person: "no checker.permit for t-3 has applied"},
		{name: "the floor and the declaration", edits: map[string]*string{"lakefile.lean": nil},
			protected: "lakefile.lean:deleted:floor", output: "answer is 42",
			refusal: "no checker.permit for t-4 has applied", person: "no checker.permit for t-4 has applied"},
		{name: "the declaration only", edits: map[string]*string{"scripts/lib/say.sh": ptr("say() { :; }\n")},
			protected: "scripts/lib/say.sh:modified", output: "answer is 42", refusal: "the repository's " + CheckFile +
				" protects"},
	}
	for i, c := range cases {
		id := fmt.Sprintf("t-%d", i+1)
		task := b.submitForTest(id, repo.change(c.edits, c.name))
		rev, tr := verified(t, b, task)
		if got := protectedOf(tr); got != c.protected || !slices.Equal(tr.Floor, floor) || tr.Permit != "" {
			t.Errorf("%s: protected %q, floor %v, permit %q; want %q", c.name, got, tr.Floor, tr.Permit, c.protected)
		}
		if tr.Check.Status != CheckPassed || !strings.Contains(tr.Check.Output, c.output) {
			t.Errorf("%s: check %+v, want passed with %q", c.name, tr.Check, c.output)
		}
		for _, person := range []bool{false, true} {
			want := c.refusal
			if person {
				want = c.person
			}
			err := b.trustRefusal(ctx, task, rev, person)
			if (err == nil) != (want == "") || err != nil && !strings.Contains(err.Error(), want) {
				t.Errorf("%s (person %v): refusal %v, want one containing %q", c.name, person, err, want)
			}
			if err != nil && c.refusal != c.person && !person && !strings.Contains(err.Error(), "--accept-protected") {
				t.Errorf("%s: the declaration's refusal doesn't name the person's flag: %v", c.name, err)
			}
			if err != nil && strings.Contains(want, "checker.permit") && !strings.Contains(err.Error(),
				`oas propose checker.permit '{"repo":"lib","task":"`+id+`"}' --rationale`) {
				t.Errorf("%s: the floor's refusal doesn't give the person's command: %v", c.name, err)
			}
			for _, peer := range []string{"docs/", "RULES", "answer", "lakefile", "say.sh", "other.sh", c.name} {
				if err != nil && strings.Contains(err.Error(), peer) {
					t.Errorf("%s: the refusal quotes the submission (%q): %v", c.name, peer, err)
				}
			}
		}
	}

	// The people's permit for t-2 lets its next accept change the floor: the person's, not the agent's.
	b.mu.Lock()
	b.st.Repos["lib"].Permits = []state.Permit{{Task: "t-2", Proposal: "p-floor"}}
	b.mu.Unlock()
	permitted, _ := b.Task("t-2")
	rev, tr := verified(t, b, permitted)
	if tr.Permit != "p-floor" || b.TrustOf(permitted).Permit != "p-floor" {
		t.Fatalf("the permitted task's report: %+v", tr)
	}
	if err := b.trustRefusal(ctx, permitted, rev, false); err == nil ||
		!strings.Contains(err.Error(), "checker.permit p-floor lets this task's next accept change") ||
		!strings.Contains(err.Error(), "oas review t-2 accept --accept-protected") {
		t.Fatalf("an agent's accept of the permitted task: %v", err)
	}
	if err := b.trustRefusal(ctx, permitted, rev, true); err != nil {
		t.Fatalf("the person's accept of the permitted task: %v", err)
	}
	other, _ := b.Task("t-3")
	rev, _ = verified(t, b, other)
	if err := b.trustRefusal(ctx, other, rev, true); err == nil || !strings.Contains(err.Error(), "no checker.permit") {
		t.Fatalf("t-2's permit let t-3's accept through: %v", err)
	}

	// The floor changes: the report on t-1 is made again against it.
	onFloor(b, "src/other.sh")
	first, _ := b.Task("t-1")
	rev, tr = verified(t, b, first)
	if got := protectedOf(tr); got != "src/other.sh:added:floor" || !slices.Equal(tr.Floor, []string{"src/other.sh"}) {
		t.Fatalf("t-1's report after the floor changed: %q, floor %v", got, tr.Floor)
	}
	if err := b.trustRefusal(ctx, first, rev, true); err == nil {
		t.Fatal("t-1 accepted after the floor came to hold what it changes")
	}
}

// TestFloor7ARepairOfTheFloorTakesAPermit checks the refusal of a repair task's submission that changes the floor, as
// the undo of a retracted step that changed it does: the floor's refusal, to the agent and the person alike, in words
// of its own that name the retracted task and the person's command and don't ask the reviewer to send it back; and with
// the people's permit for the repair, the person's accept goes through.
func TestFloor7ARepairOfTheFloorTakesAPermit(t *testing.T) {
	floorSlow(t)
	noSandbox(t)
	repo := newCodeRepo(t, floorFiles())
	b := repo.reviewer()
	onFloor(b, "docs")
	ctx := context.Background()
	b.submitForTest("t-r", repo.change(map[string]*string{"docs/RULES.md": ptr("# rules\n")}, "undo"))
	b.mu.Lock()
	b.st.Tasks["t-r"].Repairs, b.st.Tasks["t-r"].Title = "t-1", "Repair: undo t-1"
	b.mu.Unlock()
	repair, _ := b.Task("t-r")
	rev, tr := verified(t, b, repair)
	if got := protectedOf(tr); got != "docs/RULES.md:modified:floor" {
		t.Fatalf("the repair's report: %q", got)
	}
	for _, person := range []bool{false, true} {
		err := b.trustRefusal(ctx, repair, rev, person)
		if err == nil {
			t.Fatalf("the repair's floor change accepted with no permit (person %v)", person)
		}
		for _, want := range []string{"won't accept t-r yet", "no checker.permit for t-r has applied",
			"t-r is the repair of t-1", "don't send it back", "oas review t-r accept --accept-protected",
			`oas propose checker.permit '{"repo":"lib","task":"t-r"}' --rationale`} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("person %v: the refusal doesn't say %q: %v", person, want, err)
			}
		}
		for _, peer := range []string{"docs/", "RULES", "undo t-1"} {
			if strings.Contains(err.Error(), peer) {
				t.Errorf("person %v: the refusal quotes the submission or its title (%q): %v", person, peer, err)
			}
		}
	}
	b.mu.Lock()
	b.st.Repos["lib"].Permits = []state.Permit{{Task: "t-r", Proposal: "p-undo"}}
	b.mu.Unlock()
	repair, _ = b.Task("t-r")
	rev, _ = verified(t, b, repair)
	if err := b.trustRefusal(ctx, repair, rev, false); err == nil || !strings.Contains(err.Error(), "p-undo") {
		t.Fatalf("an agent's accept of the permitted repair: %v", err)
	}
	if err := b.trustRefusal(ctx, repair, rev, true); err != nil {
		t.Fatalf("the person's accept of the permitted repair: %v", err)
	}
}

// TestFloor7WithoutADeclaration checks a repository that declares no check but whose floor the people keep: a
// submission outside the floor reviews as before, with no report and nothing run, and one that changes the floor is
// reported, with no check run, and refused.
func TestFloor7WithoutADeclaration(t *testing.T) {
	floorSlow(t)
	saved := checkSandbox
	checkSandbox = func([]string, string, string, string, bool, []string, []string) ([]string, error) {
		t.Error("a check ran in a repository that declares none")
		return nil, errors.New("no")
	}
	t.Cleanup(func() { checkSandbox = saved })
	files := floorFiles()
	delete(files, CheckFile)
	repo := newCodeRepo(t, files)
	b := repo.reviewer()
	onFloor(b, "docs")
	ctx := context.Background()
	task := b.submitForTest("t-1", repo.change(map[string]*string{"src/answer.sh": ptr("answer() { echo 6; }\n")},
		"outside"))
	rev, tr := verified(t, b, task)
	if !rev.OK || rev.Trust != nil || tr != nil || b.trustRefusal(ctx, task, rev, false) != nil {
		t.Fatalf("a change outside the floor: review %+v, trust %+v", rev, tr)
	}
	task = b.submitForTest("t-2", repo.change(map[string]*string{"docs/NEW.md": ptr("new\n")}, "inside"))
	rev, tr = verified(t, b, task)
	if tr == nil || protectedOf(tr) != "docs/NEW.md:added:floor" || tr.Check.Status != CheckNotRun ||
		!strings.Contains(tr.Check.Why, "only the checker floor guards it") {
		t.Fatalf("a change to the floor: %+v", tr)
	}
	if err := b.trustRefusal(ctx, task, rev, true); err == nil || !strings.Contains(err.Error(), "checker floor") {
		t.Fatalf("the person's accept of a change to the floor: %v", err)
	}
}

// TestFloor7CheckerDraftsAChallenge checks what a member's bridge does with accepted steps that changed the checker
// floor: one with no permit raises CHECKER naming its worker and reviewer and no path, and the bridge drafts a
// challenge of it whose command exits 1 on the step, naming a line the head holds even where the step deleted the
// floor's path; a step that used a permit raises nothing. Each draft wakes a member who may challenge it once, and the
// task's view shows it while its alarm stands.
func TestFloor7CheckerDraftsAChallenge(t *testing.T) {
	floorSlow(t)
	repo := newCodeRepo(t, floorFiles())
	repo.step(map[string]string{"src/answer.sh": "answer() { echo $((6 * 7)); }\n"}, "honest")
	changed := repo.step(map[string]string{"docs/RULES.md": "# rules\n"}, "drops a rule")
	permitted := repo.step(map[string]string{"docs/RULES.md": "# rules\n\nno axiom\n"}, "the people's change")
	edits := map[string]*string{"docs/RULES.md": nil}
	g := repo.change(edits, "deletes the rules")
	deleted := state.RepoStep{Base: g.Base, Head: g.Head, Bundle: g.Bundle, Task: "t-step5", Entry: 50}
	repo.steps = append(repo.steps, deleted)
	b := repo.reviewer()
	onFloor(b, "docs")
	b.mu.Lock()
	b.st.Policy.Governance.Retract = state.Retract{K: 2, ConfirmRounds: 1200}
	b.st.Repos["lib"].Steps[3].Permit = "p-floor"
	for _, s := range []state.RepoStep{changed, permitted, deleted} {
		b.st.Tasks[s.Task] = &state.Task{ID: s.Task, Repo: "lib", Status: "accepted", Reviewer: "a0",
			Submission: &state.Submitted{By: "a0", Git: &state.GitChange{Base: s.Base, Head: s.Head, Bundle: s.Bundle}}}
	}
	r := *deepCopy(b.st.Repos["lib"])
	b.mu.Unlock()
	ctx := context.Background()
	if err := b.rebuild(ctx, r); err != nil {
		t.Fatal(err)
	}
	var checker []string
	for _, a := range b.Status()["open_alarms"].([]string) {
		if strings.Contains(a, "CHECKER") {
			checker = append(checker, a)
		}
	}
	if len(checker) != 2 {
		t.Fatalf("CHECKER alarms %q, want one for each step that changed the floor with no permit", checker)
	}
	for i, s := range []state.RepoStep{changed, deleted} {
		n := map[int]int{0: 3, 1: 5}[i]
		want := fmt.Sprintf("CHECKER lib: step %d (task %s, worked by a0, accepted by a0) changed 1 path of the "+
			"repository's checker floor", n, s.Task)
		if !strings.Contains(checker[i], want) || !strings.Contains(checker[i], fmt.Sprintf("repo.reset lib@%d", n-1)) ||
			!strings.Contains(checker[i], "swarm_task "+s.Task) || strings.Contains(checker[i], "RULES") ||
			strings.Contains(checker[i], "docs/") {
			t.Fatalf("CHECKER alarm %q, want one containing %q and no path", checker[i], want)
		}
	}
	if task, _ := b.Task(permitted.Task); b.FloorStepOf(task) != nil {
		t.Error("a step that used its permit was filed")
	}
	for _, c := range []struct {
		step state.RepoStep
		file string
	}{{changed, "docs/RULES.md"}, {deleted, CheckFile}} {
		task, _ := b.Task(c.step.Task)
		f := b.FloorStepOf(task)
		if f == nil || f.Challenge == nil || f.Worker != "a0" || f.Reviewer != "a0" || len(f.Changed) != 1 ||
			!f.Changed[0].Floor || !strings.Contains(f.How, "swarm_challenge") {
			t.Fatalf("%s's floor step: %+v", c.step.Task, f)
		}
		d := f.Challenge
		wantCmd := []string{"git", "--literal-pathspecs", "diff", "--exit-code", "--stat", c.step.Base, c.step.Head,
			"--", "docs/RULES.md"}
		if !slices.Equal(d.Command, wantCmd) || d.File != c.file || !slices.Equal(d.Lines, []int{1, 1}) ||
			d.Exit == nil || *d.Exit != 1 || d.Head != c.step.Head || d.Log != "floor-"+c.step.Task+".log" {
			t.Fatalf("%s's draft: %+v", c.step.Task, d)
		}
		cmd := exec.Command(d.Command[0], d.Command[1:]...)
		cmd.Dir = repo.src
		var exit *exec.ExitError
		if err := cmd.Run(); !errors.As(err, &exit) || exit.ExitCode() != 1 {
			t.Fatalf("%s's draft on the step: %v, want exit 1", c.step.Task, err)
		}
	}

	// The founder may challenge both and is woken once for each; a0, their worker and reviewer, for neither.
	b.mu.Lock()
	defer b.mu.Unlock()
	var offers []string
	for range 3 {
		why, offer := b.floorWakeLocked(time.Now(), map[string]bool{})
		if why == "" {
			break
		}
		if !strings.Contains(why, "checker floor with no checker.permit") {
			t.Fatalf("the wake: %q", why)
		}
		offers = append(offers, offer)
		if b.offeredChallenges == nil {
			b.offeredChallenges = map[string]bool{}
		}
		b.offeredChallenges[strings.TrimPrefix(offer, "challenge:")] = true
	}
	slices.Sort(offers)
	want := []string{"challenge:floor " + changed.Head, "challenge:floor " + deleted.Head}
	slices.Sort(want)
	if !slices.Equal(offers, want) {
		t.Fatalf("offers %q, want %q", offers, want)
	}
	b.cfg.Agent = "a0"
	b.offeredChallenges = nil
	if why, _ := b.floorWakeLocked(time.Now(), map[string]bool{}); why != "" {
		t.Fatalf("the steps' worker and reviewer woken to challenge them: %q", why)
	}
}

// TestFloor7AStepBeforeAFloorChangeRaisesNoFloorChecker checks a bridge rebuilding past steps after a governance.set
// changed the checker floor (floor_at): a step submitted before it, judged then against the floor in force, raises no
// floor CHECKER and gets no draft though it changed a path of today's floor, and one that changed a path its
// declaration protects keeps the declaration's alarm; a step submitted after it is judged against the floor.
func TestFloor7AStepBeforeAFloorChangeRaisesNoFloorChecker(t *testing.T) {
	floorSlow(t)
	repo := newCodeRepo(t, floorFiles())
	before := repo.step(map[string]string{"docs/RULES.md": "# rules\n"}, "drops a rule before the floor")
	declared := repo.step(map[string]string{"scripts/lib/say.sh": "say() { :; }\n"}, "quiets the check's helper")
	after := repo.step(map[string]string{"docs/RULES.md": "# rules\n\nno axiom\n"}, "changes the floor")
	b := repo.reviewer()
	onFloor(b, "docs")
	b.mu.Lock()
	b.st.Policy.Governance.Retract = state.Retract{K: 2, ConfirmRounds: 1200}
	b.st.Repos["lib"].FloorAt = declared.Entry + 5
	for _, s := range []state.RepoStep{before, declared, after} {
		b.st.Tasks[s.Task] = &state.Task{ID: s.Task, Repo: "lib", Status: "accepted", Reviewer: "a0",
			Submission: &state.Submitted{By: "a0", Git: &state.GitChange{Base: s.Base, Head: s.Head, Bundle: s.Bundle}}}
	}
	r := *deepCopy(b.st.Repos["lib"])
	b.mu.Unlock()
	if err := b.rebuild(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	var checker []string
	for _, a := range b.Status()["open_alarms"].([]string) {
		if strings.Contains(a, "CHECKER") {
			checker = append(checker, a)
		}
	}
	if len(checker) != 2 || !strings.Contains(checker[0], "step 3 (task "+declared.Task+", accepted by a0) changed "+
		"1 path that the repository's "+CheckFile+" protects") || !strings.Contains(checker[1], "step 4 (task "+
		after.Task+", worked by a0, accepted by a0) changed 1 path of the repository's checker floor") {
		t.Fatalf("CHECKER alarms %q, want the declaration's for step 3 and the floor's for step 4 alone", checker)
	}
	for _, s := range []state.RepoStep{before, declared} {
		if task, _ := b.Task(s.Task); b.FloorStepOf(task) != nil {
			t.Errorf("a step submitted before the floor changed was filed: %s", s.Task)
		}
	}
	if task, _ := b.Task(after.Task); b.FloorStepOf(task) == nil {
		t.Error("the step submitted after the floor changed wasn't filed")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, offer := b.floorWakeLocked(time.Now(), map[string]bool{}); offer != "challenge:floor "+after.Head {
		t.Fatalf("the offer %q, want the step after the floor changed", offer)
	}
}
