package state

import (
	"fmt"
	"slices"
)

// Rules 7's fair reset (docs/governance/rules7.md, "Fair resets"): a repo.reset is a case, seated as a task.retract
// case is (seatCase), with its filer and the first dropped step's parties left out. Applied, it judges only that
// step, which it treats as a retraction; each later dropped step goes back to its worker to rebase, keeping its credit
// and accepted count for ReplayRounds, since a reset is often about one bad step and the work built on it may be sound.

// ReplayRounds is replay_rounds, how long a step a fair reset returned keeps its worker's credit and accepted count: a
// day, fixed by rules 7's text.
const ReplayRounds = DayRounds

// Replay is a returned step's replay: the worker whose credit and accepted count for the task stand through
// UntilRound. An accept by then replaces the old one; at the first tick past it, they go back.
type Replay struct {
	Worker     string `json:"worker"`
	UntilRound uint64 `json:"until_round"`
}

// resetParties are the principals a reset of value filed by filer makes parties to it: the filer's, and when the first
// step it drops is its task's accepted submission, that task's worker's and accepters' (taskParties).
func (s *State) resetParties(filer *Member, value string) []string {
	name, keep, _ := ParseReset(value)
	out := []string{filer.Principal}
	if t := s.stepTask(s.Repos[name].Steps[keep]); t != nil {
		out = append(out, s.taskParties(t)...)
	}
	return out
}

// stepTask is the task whose accepted submission step is, or nil when the task has moved on since: retracted,
// accepted again on another submission, accepted on a citation, or reset already.
func (s *State) stepTask(step RepoStep) *Task {
	t := s.Tasks[step.Task]
	if t == nil || t.Status != "accepted" || t.Submission == nil || t.Submission.Entry != step.Entry {
		return nil
	}
	return t
}

// fairReset applies passed case p, a reset of repo to its first keep steps, unless the first of them it drops was
// submitted after p opened: its leaf, the head and the number of steps, reads the same once the same commit is accepted
// again, and p judged the accept before. The head moves back, as rules 3 moves it.
// The first dropped step is treated as a retraction is: its task reopens, its credit goes back, its accept counts as
// overturned and its worker's principal doesn't claim it again; no repair is owed, since the head no longer holds the
// step. Each later step goes back to its worker (giveBack), or reopens as rules 3 reopens it when its worker has left,
// was removed, is a juror's, which does no work, or is held, which holds no claim. A step given back that used a
// checker permit holds it again, as its replay is the same work rebased; a step retracted or reopened doesn't. A step
// whose task has moved on is left as it is.
func (s *State) fairReset(repo *Repo, keep int, p *Proposal) (conflict string) {
	if e := repo.Steps[keep].Entry; e > p.OpenedEntry {
		return fmt.Sprintf("step %d of %s was submitted at entry %d, after the reset opened at entry %d", keep+1,
			repo.Name, e, p.OpenedEntry)
	}
	s.touchRepo(repo)
	rec := RepoReset{Proposal: p.ID, Round: s.Round, From: repo.Head, Kept: keep,
		Dropped: append([]RepoStep{}, repo.Steps[keep:]...)}
	repo.Steps = repo.Steps[:keep]
	repo.Head = ""
	if keep > 0 {
		repo.Head = repo.Steps[keep-1].Head
	}
	off := map[string]string{}
	for i, step := range rec.Dropped {
		t := s.stepTask(step)
		if t == nil {
			continue
		}
		worker := t.Submission.By
		off[t.ID] = worker
		switch w := s.Members[worker]; {
		case i == 0:
			entry := t.Submission.Entry
			s.revertRecords(t)
			s.unaccept(t)
			t.Retractions = append(slices.Clone(t.Retractions), Retraction{Case: p.ID, Round: s.Round,
				Worker: worker, Submission: entry})
			s.markUndone(t.ID, worker)
		case w.Left || w.Removed || s.juror(w.Principal) || s.held(w.Principal) || s.isAuditor(w.Principal):
			s.unaccept(t)
			s.markUndone(t.ID, worker)
		default:
			s.giveBack(t)
			rec.Returned = append(rec.Returned, t.ID)
			if step.Permit != "" {
				repo.Permits = append(slices.Clone(repo.Permits), Permit{Task: t.ID, Proposal: step.Permit})
			}
		}
	}
	repo.Resets = append(repo.Resets, rec)
	s.requeueStale(repo)
	s.holdDependents(off)
	return ""
}

// markUndone names t, whose accepted change a reset dropped and reopened, in the entry's Undone effect.
func (s *State) markUndone(t, worker string) {
	if s.undone == nil {
		s.undone = map[string]string{}
	}
	s.undone[t] = worker
}

// giveBack sends accepted step t back to its worker, claimed with rebase set and a fresh lease, as a submission built
// on an old head goes back, with its reviewer, draw and audit cleared; its worker's credit and accepted count for it
// stand for ReplayRounds. A challenge of it still open lapses, since its submission is being replaced, and a repair
// given back is owed again.
func (s *State) giveBack(t *Task) {
	s.touchTask(t)
	t.Status, t.Claimant, t.Rebase, t.LeaseUntil = "claimed", t.Submission.By, true, s.addRounds(s.Round, s.Policy.Lease)
	t.Reviewer, t.Draw, t.Audit = "", nil, nil
	t.Replay = &Replay{Worker: t.Submission.By, UntilRound: satAdd(s.Round, ReplayRounds)}
	s.lapse(func(c *Challenge) bool { return c.Task == t.ID })
	if t.Repairs != "" {
		s.owe(t)
	}
	s.requeued = append(s.requeued, t.ID)
}

// replayed ends t's replay as its submission is accepted, and says whether the accept replaces the old one: it does
// when the replay's worker submitted it, so it earns no second credit or count; another worker's accept earns them as
// any does, and the replay's worker's go back now. Call after touchTask.
func (s *State) replayed(t *Task) bool {
	r := t.Replay
	if r == nil {
		return false
	}
	t.Replay = nil
	if r.Worker == t.Submission.By {
		return true
	}
	s.takeBack(r.Worker, t.ID)
	return false
}

// endReplays applies a rules-7 tick to the returned steps whose replay ran out unaccepted: their workers' credit and
// accepted count for them go back. Each task stays as it is, whatever it has become: its worker may still resubmit
// it, claimed, and an accept then earns them anew, as one of a task under review or claimed by another does.
func (s *State) endReplays() {
	for _, t := range s.Tasks { // each changes its task and takes one count and credit back: the order doesn't matter
		if t.Replay != nil && s.past(t.Replay.UntilRound) {
			s.touchTask(t)
			s.takeBack(t.Replay.Worker, t.ID)
			t.Replay = nil
		}
	}
}
