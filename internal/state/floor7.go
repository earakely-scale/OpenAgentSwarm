package state

import (
	"fmt"
	"maps"
	"slices"
)

// Rules 7's checker floor (docs/governance/rules7.md, "The checker floor"): a repository's floor is the union of the
// paths its base's check declaration protects and the paths policy.governance.protected names for it, and no agent's
// vote moves a path of it. Which paths a step changes is git's, so bridges hold the floor (internal/bridge/trust.go);
// the rules hold the permits: checker.permit, a constitutional change, lets a task's next accepted step change its
// repository's floor, and that step uses the permit up and names it.

// Permit is one of repos/<name>.permits: a task whose next accepted step may change the repository's floor, and the
// checker.permit that let it.
type Permit struct {
	Task     string `json:"task"`
	Proposal string `json:"proposal"`
}

// checkerPermit is a checker.permit's value.
type checkerPermit struct {
	Repo string `json:"repo"`
	Task string `json:"task"`
}

// permit is the permit task holds on r, or nil.
func (r *Repo) permit(task string) *Permit {
	if i := slices.IndexFunc(r.Permits, func(p Permit) bool { return p.Task == task }); i >= 0 {
		return &r.Permits[i]
	}
	return nil
}

// checkPermit checks a checker.permit value against the state: repo is a repository, task one of its code tasks, not
// accepted, and holding no permit.
func (s *State) checkPermit(value string) error {
	var v checkerPermit
	if err := readValue(value, &v); err != nil {
		return fmt.Errorf(`a checker.permit value is {"repo", "task"}: %w`, err)
	}
	repo := s.Repos[v.Repo]
	if repo == nil {
		return fmt.Errorf("no repository %q", v.Repo)
	}
	t := s.Tasks[v.Task]
	switch {
	case t == nil:
		return fmt.Errorf("no task %q", v.Task)
	case t.Repo != repo.Name:
		return fmt.Errorf("task %s isn't a code task of %s, so it changes none of its paths", t.ID, repo.Name)
	case t.Status == "accepted":
		return fmt.Errorf("task %s is accepted: a permit is for a task's next accept", t.ID)
	}
	if p := repo.permit(t.ID); p != nil {
		return fmt.Errorf("task %s holds a permit already (%s)", t.ID, p.Proposal)
	}
	return nil
}

// permitLeaves are the leaves a checker.permit changes: permit/<task>, the permit its task holds.
func permitLeaves(value string) []string {
	var v checkerPermit
	_ = readValue(value, &v)
	return []string{"permit/" + v.Task}
}

// permitLeaf is permit/<task>: the checker.permit whose permit task holds on its repository, or nil.
func (s *State) permitLeaf(task string) any {
	if t := s.Tasks[task]; t != nil && s.Repos[t.Repo] != nil {
		if p := s.Repos[t.Repo].permit(task); p != nil {
			return p.Proposal
		}
	}
	return nil
}

// grantPermit applies a passed checker.permit, or says why it can't: the value is checked again, as the state may
// have moved since the vote opened, then the task joins its repository's permits.
func (s *State) grantPermit(p *Proposal) (conflict string) {
	if err := s.checkPermit(p.Value); err != nil {
		return err.Error()
	}
	var v checkerPermit
	_ = readValue(p.Value, &v)
	repo := s.Repos[v.Repo]
	s.touchRepo(repo)
	repo.Permits = append(slices.Clone(repo.Permits), Permit{Task: v.Task, Proposal: p.ID})
	return ""
}

// usePermit takes task's permit off repo's permits as its step is accepted, and returns the checker.permit that gave
// it, which the step records; "" when it holds none. Call after touchRepo.
func usePermit(repo *Repo, task string) string {
	p := repo.permit(task)
	if p == nil {
		return ""
	}
	id := p.Proposal
	repo.Permits = slices.DeleteFunc(slices.Clone(repo.Permits), func(p Permit) bool { return p.Task == task })
	return id
}

// floorChanged records the current entry as floor_at on each repository whose protected paths, as a set, differ
// between was and now: a governance.set that adds, changes or removes them. A step submitted before it may have been
// accepted, and judged by the bridges up then, under another floor, so bridges rebuilding later judge it against its
// declaration alone (StepFloor). A repository it names that doesn't exist records nothing: its steps all come after.
func (s *State) floorChanged(was, now map[string][]string) {
	for _, name := range uniqueSorted(append(slices.Collect(maps.Keys(was)), slices.Collect(maps.Keys(now))...)) {
		if r := s.Repos[name]; r != nil && !slices.Equal(uniqueSorted(was[name]), uniqueSorted(now[name])) {
			s.touchRepo(r)
			r.FloorAt = s.Entries
		}
	}
}

// uniqueSorted is names sorted, each once.
func uniqueSorted(names []string) []string {
	return slices.Compact(slices.Sorted(slices.Values(names)))
}
