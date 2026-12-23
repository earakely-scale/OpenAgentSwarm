package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/earakely-scale/OpenAgentSwarm/internal/fed"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// Rules 7's federation floor (docs/governance/rules7.md, "The federation floor"): a parent's policy.federation.floor,
// set only by a governance.set, names the least governance a child keeps for the parent to cite its work. Every anchor
// records what the floor reads of the child's proved policy leaf (Child.Governance), and a child whose newest anchor is
// below the floor is held: anchored, never cited or delegated to, until an anchor shows it at the floor again. A held
// child is a reading of its record against the floor, not a field or an entry, so a floor raised holds every child below
// it at once; child.hold stays an unknown kind. task.uncite reopens a task accepted on a citation once the child's
// settled anchor proves the cited child task no longer accepted.

// FedFloor is policy.federation.floor: a juror adjudicator (jurors, or panel+jurors) with at least Jurors jurors, an
// audit rate and an auditors' rate of at least these per mille, and, for each repository it names, those protected
// paths among the child's for a repository of that name. Repositories are matched by name: a child's protected paths
// are in its policy leaf, its repositories aren't, so the floor names the child's repositories it asks paths of.
type FedFloor struct {
	Jurors    int                 `json:"jurors"`
	AuditRate uint64              `json:"audit_rate_permille,omitempty"`
	Auditors  uint64              `json:"auditors_permille,omitempty"`
	Protected map[string][]string `json:"protected,omitempty"`
}

// checkFedFloor checks a floor's ranges, as governance.set's knobs are checked.
func checkFedFloor(f FedFloor) error {
	if f.Jurors < minBench || f.Jurors > maxBench {
		return fmt.Errorf("floor: jurors is %d to %d, the least bench a child's juror adjudicator seats", minBench,
			maxBench)
	}
	if f.AuditRate > maxAuditRate || f.Auditors > maxPermille {
		return fmt.Errorf("floor: audit_rate_permille and auditors_permille are at most %d", maxPermille)
	}
	for _, repo := range slices.Sorted(maps.Keys(f.Protected)) {
		if err := checkProtected(repo, f.Protected[repo]); err != nil {
			return fmt.Errorf("floor: %w", err)
		}
	}
	return nil
}

// floor is the federation floor in force: none before rules 7.
func (s *State) floor() *FedFloor {
	if s.RulesIn() < 7 {
		return nil
	}
	return s.federation().Floor
}

// setFloor writes policy.federation.floor, leaving the rest of the federation policy as it is.
func (s *State) setFloor(f *FedFloor) {
	fp := s.federation()
	fp.Floor = f
	s.Policy.Federation = nil
	if fp != (Federation{}) {
		s.Policy.Federation = &fp
	}
}

// ChildGovernance is what a parent's floor reads of a child's policy leaf at its newest anchor, by exact names: the
// adjudicator and jurors of its governance, its audit rate (rules 5's default when unset), its auditors' rate, its
// protected paths, and Since, the child's entry from which these have stood as they are. A policy with no governance
// reads with its audit rate alone, and one with a field of the wrong type reads as nothing: both are below any floor.
type ChildGovernance struct {
	Adjudicator string              `json:"adjudicator,omitempty"`
	Jurors      int                 `json:"jurors,omitempty"`
	AuditRate   uint64              `json:"audit_rate_permille,omitempty"`
	Auditors    uint64              `json:"auditors_permille,omitempty"`
	Protected   map[string][]string `json:"protected,omitempty"`
	Since       int64               `json:"since,omitempty"`
}

// readChildGovernance reads a child's proved policy leaf for the floor: fields by their exact names, an absent or null
// field as its zero, a count from 0 to 2^53, and a field of any other type the whole reading's undoing.
func readChildGovernance(raw json.RawMessage) ChildGovernance {
	var pol map[string]json.RawMessage
	if json.Unmarshal(raw, &pol) != nil || pol == nil {
		return ChildGovernance{}
	}
	var g ChildGovernance
	audit, ok := leafObject(pol["audit"])
	if !ok {
		return ChildGovernance{}
	}
	rate, ok := leafCount(audit["rate_permille"])
	if !ok {
		return ChildGovernance{}
	}
	g.AuditRate = orDefault(uint64(rate), DefaultAuditRate)
	gov, ok := leafObject(pol["governance"])
	if !ok {
		return ChildGovernance{}
	}
	if gov == nil {
		return g
	}
	auditors, ok1 := leafObject(gov["auditors"])
	permille, ok2 := leafCount(auditors["permille"])
	jurors, ok3 := leafCount(gov["jurors"])
	since, ok4 := leafCount(gov["since"])
	adj, ok5 := leafString(gov["adjudicator"])
	protected, ok6 := leafPaths(gov["protected"])
	if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !ok6 {
		return ChildGovernance{}
	}
	g.Adjudicator, g.Jurors, g.Auditors, g.Protected, g.Since = adj, int(jurors), uint64(permille), protected, since
	return g
}

// leafObject reads an object field of a leaf: nil for absent or null.
func leafObject(raw json.RawMessage) (map[string]json.RawMessage, bool) {
	if raw == nil || string(raw) == "null" {
		return nil, true
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return nil, false
	}
	return m, true
}

// leafCount reads a count field of a leaf: 0 for absent or null, else an integer from 0 to 2^53.
func leafCount(raw json.RawMessage) (int64, bool) {
	if raw == nil || string(raw) == "null" {
		return 0, true
	}
	var n int64
	if json.Unmarshal(raw, &n) != nil || n < 0 || n > 1<<53 {
		return 0, false
	}
	return n, true
}

// leafString reads a string field of a leaf: "" for absent or null.
func leafString(raw json.RawMessage) (string, bool) {
	if raw == nil || string(raw) == "null" {
		return "", true
	}
	if raw[0] != '"' {
		return "", false
	}
	var v string
	return v, json.Unmarshal(raw, &v) == nil
}

// leafPaths reads a protected field of a leaf: an object of lists of strings, nil for absent or null.
func leafPaths(raw json.RawMessage) (map[string][]string, bool) {
	m, ok := leafObject(raw)
	if !ok || len(m) == 0 {
		return nil, ok
	}
	out := map[string][]string{}
	for repo, list := range m {
		var items []json.RawMessage
		if json.Unmarshal(list, &items) != nil || items == nil {
			return nil, false
		}
		for _, it := range items {
			p, ok := leafString(it)
			if !ok || string(it) == "null" {
				return nil, false
			}
			out[repo] = append(out[repo], p)
		}
	}
	return out, true
}

// floorLacks lists the parts of floor f a child's anchored governance g falls short of, in the floor's order: jurors,
// audit_rate_permille, auditors_permille and protected; every part for a child no rules-7 anchor has read (g nil).
func floorLacks(f *FedFloor, g *ChildGovernance) []string {
	if g == nil {
		g = &ChildGovernance{}
	}
	var out []string
	if (g.Adjudicator != adjJurors && g.Adjudicator != adjPanelJurors) || g.Jurors < f.Jurors {
		out = append(out, "jurors")
	}
	if g.AuditRate < f.AuditRate {
		out = append(out, "audit_rate_permille")
	}
	if g.Auditors < f.Auditors {
		out = append(out, "auditors_permille")
	}
	if len(missingPaths(f, g)) > 0 {
		out = append(out, "protected")
	}
	return out
}

// missingPaths are the floor's protected paths g doesn't name, by repository.
func missingPaths(f *FedFloor, g *ChildGovernance) map[string][]string {
	var out map[string][]string
	for _, repo := range slices.Sorted(maps.Keys(f.Protected)) {
		for _, p := range f.Protected[repo] {
			if !slices.Contains(g.Protected[repo], p) {
				if out == nil {
					out = map[string][]string{}
				}
				out[repo] = append(out[repo], p)
			}
		}
	}
	return out
}

// childHeld says why c is held below this swarm's federation floor, or is nil: no floor, or c's newest anchor at it.
func (s *State) childHeld(c *Child) error {
	words := HoldWords(s.floor(), c.Governance)
	if words == "" {
		return nil
	}
	return fmt.Errorf("%s is held below this swarm's federation floor (policy.federation.floor): %s; it is cited and "+
		"delegated to again once an anchor shows its policy at the floor", c.ID, words)
}

// HoldWords says what floor f asks that a child's anchored governance g (nil before an anchor under rules 7 read it)
// lacks, as the parent's rules and a child's bridge tell it, or is empty when the child isn't held: no floor, or g at
// it. What g names is the child's, quoted as data.
func HoldWords(f *FedFloor, g *ChildGovernance) string {
	switch {
	case f == nil:
		return ""
	case g == nil:
		return "no anchor under rules 7 has shown its policy yet"
	}
	var parts []string
	for _, part := range floorLacks(f, g) {
		switch part {
		case "jurors":
			has := "no juror adjudicator"
			if g.Adjudicator == adjJurors || g.Adjudicator == adjPanelJurors {
				has = fmt.Sprintf("%d", g.Jurors)
			} else if g.Adjudicator != "" {
				has = fmt.Sprintf("adjudicator %q", g.Adjudicator)
			}
			parts = append(parts, fmt.Sprintf("the floor asks for a juror adjudicator (jurors or panel+jurors) of at "+
				"least %d jurors, and its anchored policy has %s", f.Jurors, has))
		case "audit_rate_permille":
			parts = append(parts, fmt.Sprintf("an audit rate of at least %d per mille, and it has %d", f.AuditRate,
				g.AuditRate))
		case "auditors_permille":
			parts = append(parts, fmt.Sprintf("auditors drawn for at least %d per mille of accepted tasks, and it has "+
				"%d", f.Auditors, g.Auditors))
		case "protected":
			miss := missingPaths(f, g)
			var ps []string
			for _, repo := range slices.Sorted(maps.Keys(miss)) {
				q := make([]string, len(miss[repo]))
				for i, p := range miss[repo] {
					q[i] = strconv.Quote(p)
				}
				ps = append(ps, strconv.Quote(repo)+": "+strings.Join(q, ", "))
			}
			parts = append(parts, "the protected paths "+strings.Join(ps, "; ")+", which it doesn't protect")
		}
	}
	return strings.Join(parts, "; ")
}

// childAcceptedAt is the entry of the child's log a cited child task's accept came at or after, read from its leaf by
// exact names: its submission's entry, or for a task the child accepted on a citation of its own, that citation's; -1
// when the leaf shows neither or can't be read so.
func childAcceptedAt(v json.RawMessage) int64 {
	var task map[string]json.RawMessage
	if json.Unmarshal(v, &task) != nil || task == nil {
		return -1
	}
	at := int64(-1)
	for _, k := range []string{"submission", "citation"} {
		o, ok := leafObject(task[k])
		if !ok {
			return -1
		}
		if o == nil {
			continue
		}
		e, ok := leafCount(o["entry"])
		if !ok {
			return -1
		}
		at = max(at, e)
	}
	return at
}

// floorSaw refuses a citation of a child task accepted before the governance the floor read of its child had stood
// unchanged since: the child's governance changes only by its people's governance.set, which records its entry
// (Governance.Since), so a task accepted after it was accepted under the governance its newest anchor shows.
func (s *State) floorSaw(c *Child, v json.RawMessage) error {
	if s.floor() == nil {
		return nil
	}
	since := c.Governance.Since // held is refused before this, so Governance is set
	at := childAcceptedAt(v)
	switch {
	case at < 0:
		return errors.New("the child task's leaf shows no submission or citation entry, so not when it was " +
			"accepted, and the federation floor cites only work accepted under the governance it saw")
	case at <= since:
		return fmt.Errorf("the child task's leaf shows it submitted or cited at %s's entry %d, and the governance "+
			"its newest anchor shows at the federation floor has stood only since entry %d: work accepted before "+
			"then isn't cited, and the child does it anew to be cited", c.ID, at, since)
	}
	return nil
}

// recordGovernance records what the floor reads of a child's proved policy leaf, under rules 7.
func (s *State) recordGovernance(c *Child, leaves []fed.Leaf) {
	if s.RulesIn() < 7 {
		return
	}
	g := readChildGovernance(leaves[2].Value)
	c.Governance = &g
}

// Uncite is a citation a task.uncite took back: the child and its task, the citation's entry, the size of the settled
// anchor whose state showed the child task no longer accepted, and the task.uncite's entry and round.
type Uncite struct {
	Child string `json:"child"`
	Task  string `json:"task"`
	Cited int64  `json:"cited"`
	Size  int64  `json:"size"`
	Entry int64  `json:"entry"`
	Round uint64 `json:"round"`
}

// unciteRefusal says why task t isn't uncited, before its leaf is read, or returns the child it was cited from.
func (s *State) unciteRefusal(t *Task) (*Child, error) {
	if t.Status != "accepted" || t.Citation == nil {
		return nil, fmt.Errorf("task %s isn't accepted on a citation", t.ID)
	}
	c := s.Children[t.Citation.Child]
	if c == nil || c.Settled == nil {
		return nil, fmt.Errorf("%s has no settled anchor", t.Citation.Child)
	}
	return c, nil
}

// unciteCheck is every refusal of a task.uncite of task with leaf, in Apply's order, or the task and its child.
func (s *State) unciteCheck(task string, leaf fed.Leaf) (*Task, *Child, error) {
	t := s.Tasks[task]
	if t == nil {
		return nil, nil, fmt.Errorf("no task %q", task)
	}
	c, err := s.unciteRefusal(t)
	if err != nil {
		return t, nil, err
	}
	if leaf.Key != "tasks/"+t.Citation.Task {
		return t, nil, fmt.Errorf("an uncite proves the cited child task's leaf, tasks/%s", t.Citation.Task)
	}
	if err := leaf.Verify(c.Settled.State); err != nil {
		return t, nil, err
	}
	if leaf.Value != nil {
		status, _, err := childTask(leaf.Value)
		if err != nil {
			return t, nil, err
		}
		if status == "accepted" {
			return t, nil, fmt.Errorf("the child task is accepted in the state of %s's settled anchor (size %d)", c.ID,
				c.Settled.Size)
		}
	}
	return t, c, nil
}

// unciteTask applies a task.uncite: a task accepted on a citation reopens once the child's settled anchor proves the
// cited child task no longer accepted (retracted, reopened by a reset, or absent). Any member files it. It takes back
// what the citation gave, the accept and nothing more, since a citation moves no credit, record or repository: the task
// is delegated to the child again while it is active, else open, and the tasks that need it go back as after a
// retraction. It is the only way back for a cited task, which no challenge reaches.
func (s *State) unciteTask(index int64, act proto.Action) (string, error) {
	var u struct {
		Task string   `json:"task"`
		Leaf fed.Leaf `json:"leaf"`
	}
	if err := s.read(act, &u); err != nil {
		return "", err
	}
	t, c, err := s.unciteCheck(u.Task, u.Leaf)
	if t == nil || err != nil {
		return u.Task, err
	}
	s.touchTask(t)
	old := t.Citation
	t.Uncites = append(slices.Clone(t.Uncites), Uncite{Child: old.Child, Task: old.Task, Cited: old.Entry,
		Size: c.Settled.Size, Entry: index, Round: s.Round})
	t.Citation, t.Status = nil, "delegated"
	if c.Status != "active" || t.Delegation == nil || t.Delegation.Child != c.ID {
		t.Status, t.Delegation = "open", nil
	}
	s.holdDependents(map[string]string{t.ID: ""})
	return t.ID, nil
}

// FederationFloor is the swarm's federation floor, nil when it has none.
func (s *State) FederationFloor() *FedFloor { return s.floor() }

// ChildHeld says why child id is held below the swarm's federation floor, as task.cite and task.delegate refuse it, or
// is nil.
func (s *State) ChildHeld(id string) error {
	if c := s.Children[id]; c != nil {
		return s.childHeld(c)
	}
	return nil
}

// CanCite says why a task.cite of task would be refused before its leaf is read, in the rules' words, or is nil.
func (s *State) CanCite(task string) error {
	t := s.Tasks[task]
	if t == nil {
		return fmt.Errorf("no task %q", task)
	}
	_, err := s.citeRefusal(t)
	return err
}

// CanUncite says why a task.uncite of task would be refused before its leaf is read, in the rules' words, or is nil.
// Before rules 7 the kind is unknown, kept and not read, so it would reopen nothing: CanUncite says so.
func (s *State) CanUncite(task string) error {
	if s.RulesIn() < 7 {
		return errors.New("task.uncite is rules 7's")
	}
	t := s.Tasks[task]
	if t == nil {
		return fmt.Errorf("no task %q", task)
	}
	_, err := s.unciteRefusal(t)
	return err
}

// CheckUncite says why a task.uncite of task with leaf would be refused, in the rules' words, or is nil: CanUncite's
// refusals, then the leaf's against the child's settled anchor.
func (s *State) CheckUncite(task string, leaf fed.Leaf) error {
	if err := s.CanUncite(task); err != nil {
		return err
	}
	_, _, err := s.unciteCheck(task, leaf)
	return err
}
