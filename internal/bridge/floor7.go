package bridge

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// Rules 7's checker floor is the paths of a repository the people keep: policy.governance.protected names them, and a
// governance.set changes them. Bridges protect them as they protect what a repository's .oas/check.toml protects, with
// the floor read from the state they hold as they check (trust.go): a reviewer's bridge refuses any accept of a change
// to the floor unless a checker.permit for its task has applied, and then sends only the person's accept from a
// terminal; a challenge's or an audit's re-run puts the floor's paths back as the step's base has them (baseTree). A
// step that changed the floor with no permit, which no honest bridge sent, raises CHECKER on each member's bridge that
// rebuilds past it, naming its worker and reviewer, and the bridge drafts the challenge a member may file of it: a
// command that exits 1 on any checkout holding the step, because the step's head differs from its base in those
// paths. A member who may challenge the step is woken once to, in its turn among those who may.

// FloorStep is an accepted step that changed the checker floor with no checker.permit, as this bridge found it
// rebuilding past it: the repository, the step's number and task, who worked and accepted it, its base and head, the
// protected paths it changed (Floor marks the floor's), and the challenge the bridge drafted of it, with How saying
// how to file it. The paths and the challenge's file and command name the step's files: the worker's words, as data.
type FloorStep struct {
	Repo      string            `json:"repo"`
	Step      int               `json:"step"`
	Task      string            `json:"task"`
	Worker    string            `json:"worker"`
	Reviewer  string            `json:"reviewer"`
	Base      string            `json:"base"`
	Head      string            `json:"head"`
	Changed   []ProtectedChange `json:"changed"`
	Challenge *ChallengeIn      `json:"challenge,omitempty"`
	How       string            `json:"how"`
}

// floorHow is how a member files the challenge its bridge drafted of a step that changed the floor.
const floorHow = "A member who may challenge the step (not its worker or reviewer, under retraction) runs the " +
	"challenge's command in its clone of the repository (swarm_repo_sync), which exits 1, with its output in the " +
	"workspace file the challenge's log names, then files it with swarm_challenge (oas challenge <task> " +
	"<file>:<first>-<last> --exit 1 --log <file> -- <command>). Members' bridges re-run it on the step's head with " +
	"the floor's paths as its base had them, and exit 1 as it does. A retraction opens a repair task, whose undo " +
	"changes the floor back and so takes the people's checker.permit for the repair, and a person's accept, as any " +
	"change to the floor does. Voters can also drop the step, with no repair, by repo.reset"

// floorChallenge drafts the challenge of step, which changed the checker floor's paths among changed: git diff of
// them from the step's base to its head, which exits 1 since they differ, naming line 1 of the first of them the head
// holds, or where the step deleted them all, of the first file it holds. Its log is the challenger's own run. It is nil
// if the head holds no file with a line to name. Call with repoMu held and the step's commits in the mirror m.
func (b *Bridge) floorChallenge(ctx context.Context, m string, step state.RepoStep, changed []ProtectedChange) *ChallengeIn {
	command := []string{"git", "--literal-pathspecs", "diff", "--exit-code", "--stat", step.Base, step.Head, "--"}
	size := 0
	for _, a := range command {
		size += len(a)
	}
	var held []string
	for _, c := range changed {
		if !c.Floor {
			continue
		}
		if c.Change != "deleted" {
			held = append(held, c.File)
		}
		if len(command) < maxChallengeArgs && len(c.File) <= maxChallengeArg && size+len(c.File) <= maxChallengeCommand {
			command, size = append(command, c.File), size+len(c.File)
		}
	}
	if len(held) == 0 {
		out, err := b.gitIO(ctx, m, nil, nil, "ls-tree", "-r", "-z", "--name-only", step.Head)
		if err != nil {
			return nil
		}
		held = strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
	}
	for i, f := range held {
		if i == maxFloorNamed {
			break
		}
		if checkChallengePath(f) != nil {
			continue
		}
		out, err := b.git(ctx, m, "cat-file", "-s", step.Head+":"+f)
		if bytes, _ := strconv.Atoi(out); err == nil && bytes > 0 {
			one := 1
			return &ChallengeIn{Task: step.Task, Head: step.Head, File: f, Lines: []int{1, 1}, Command: command,
				Exit: &one, Log: "floor-" + step.Task + ".log"}
		}
	}
	return nil
}

// maxFloorNamed is how many of a step's files floorChallenge tries before it drafts no challenge.
const maxFloorNamed = 100

// floorStepLocked files f, a step that changed n paths of the checker floor with no permit, and raises its CHECKER
// alarm under key. Call with b.mu held.
func (b *Bridge) floorStepLocked(key string, f FloorStep, n int) {
	f.How = floorHow + " " + f.Repo + "@" + strconv.Itoa(f.Step-1)
	if b.floorSteps == nil {
		b.floorSteps = map[string]*FloorStep{}
	}
	b.floorSteps[f.Head] = &f
	offer := "swarm_task " + f.Task + " (oas task " + f.Task + ") shows them and the challenge your bridge " +
		"drafted of the step, under floor_step, and how a member who may challenge it files it"
	if f.Challenge == nil {
		offer = "swarm_task " + f.Task + " (oas task " + f.Task + ") shows them, under floor_step; your bridge " +
			"drafted no challenge, as the step's head holds no file one could name"
	}
	b.alarmFor(key, fmt.Sprintf("CHECKER %s: step %d (task %s, worked by %s, accepted by %s) changed %s of the "+
		"repository's checker floor, which the people keep under policy.governance.protected, and no checker.permit "+
		"let it: no agent's accept moves the floor. %s; voters can also drop it with repo.reset %s@%d", f.Repo, f.Step,
		f.Task, f.Worker, f.Reviewer, plural(n, "path"), offer, f.Repo, f.Step-1))
}

// FloorStepOf is the step that changed the checker floor with no permit that t's accept made, as this bridge found
// it, while its CHECKER alarm stands; nil for any other task.
func (b *Bridge) FloorStepOf(t *state.Task) *FloorStep {
	if t == nil || t.Status != "accepted" || t.Submission == nil || t.Submission.Git == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	f := b.floorSteps[t.Submission.Git.Head]
	if f == nil || f.Task != t.ID {
		return nil
	}
	if _, open := b.alarmKeys["checker\x00"+f.Repo+"\x00"+f.Head]; !open {
		return nil
	}
	c := *f
	return &c
}

// floorWakeLocked is why the worker wakes its agent to challenge a step that changed the checker floor with no
// permit, and the offer it records: the first such step whose alarm stands and that this member may challenge, once
// per step, each member in turn among those who may, so that the first challenge ends the others' turns. Call with
// b.mu held.
func (b *Bridge) floorWakeLocked(now time.Time, seen map[string]bool) (why, offer string) {
	me := b.cfg.Agent
	for _, head := range slices.Sorted(maps.Keys(b.floorSteps)) {
		f := b.floorSteps[head]
		if _, open := b.alarmKeys["checker\x00"+f.Repo+"\x00"+head]; !open || f.Challenge == nil ||
			b.offeredChallenges["floor "+head] {
			continue
		}
		t := b.st.Tasks[f.Task]
		if t == nil || t.Status != "accepted" || t.Submission == nil || t.Submission.Git == nil ||
			t.Submission.Git.Head != head || b.st.CanChallenge(me, f.Task) != nil {
			continue
		}
		r := rank(b.st, "floor\x00"+head, me, func(id string) bool { return b.st.CanChallenge(id, f.Task) == nil },
			func(string) bool { return true })
		if b.dueLocked("floor "+head, r, ReviewStagger, now, seen) {
			return fmt.Sprintf("challenge task %s's accepted step: it changed %s's checker floor with no "+
				"checker.permit (swarm_status shows the CHECKER alarm; swarm_task %s shows the challenge your bridge "+
				"drafted, under floor_step, and how to file it)", f.Task, f.Repo, f.Task), "challenge:floor " + head
		}
	}
	return "", ""
}

// PermitView is an open checker.permit: its proposal, repository and task, the task's status, and, where this bridge
// has checked the task's submission (trust.go), the floor paths it changes, as data.
type PermitView struct {
	Proposal   string   `json:"proposal"`
	Repo       string   `json:"repo"`
	Task       string   `json:"task"`
	TaskStatus string   `json:"task_status"`
	Checked    bool     `json:"checked"`
	Changes    []string `json:"floor_changed,omitempty"`
}

// floorViewLocked adds the checker floor to v: each repository's floor, the permits that have applied, and the
// checker.permit proposals open. Call with b.mu held.
func (b *Bridge) floorViewLocked(v *GovernanceView) {
	v.Floor = v.Governance.Protected
	for _, name := range slices.Sorted(maps.Keys(b.st.Repos)) {
		if ps := b.st.Repos[name].Permits; len(ps) > 0 {
			if v.Permits == nil {
				v.Permits = map[string][]state.Permit{}
			}
			v.Permits[name] = ps
		}
	}
	for _, id := range slices.Sorted(maps.Keys(b.st.Proposals)) {
		if p := b.st.Proposals[id]; p.Type == "checker.permit" && p.Status == "open" {
			v.Permitting = append(v.Permitting, *b.permitViewLocked(p))
		}
	}
}

// permitViewLocked is checker.permit p as a PermitView. Call with b.mu held.
func (b *Bridge) permitViewLocked(p *state.Proposal) *PermitView {
	repo, task := state.PermitTarget(p.Value)
	pv := &PermitView{Proposal: p.ID, Repo: repo, Task: task}
	t := b.st.Tasks[task]
	if t == nil {
		return pv
	}
	pv.TaskStatus = t.Status
	if job := b.checks[task]; job != nil && t.Submission != nil && t.Submission.Git != nil &&
		job.key == checkKey(t.Submission.Git) {
		pv.Checked = true
		for _, c := range job.report.Protected {
			if c.Floor {
				pv.Changes = append(pv.Changes, c.File)
			}
		}
	}
	return pv
}
