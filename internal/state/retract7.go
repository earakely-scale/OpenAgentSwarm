package state

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// Rules 7's challenges and task.retract (docs/governance/rules7.md, "Reversals"): a member challenges an accepted task,
// others confirm, and once retract.k principals stand behind the challenge the rules open a task.retract case, which
// only its seats decide; a challenge or a confirmation changes no task. Every case is seated from the electorate less
// the parties, ties and jurors' principals, from a panel drawn from it or from the bench (seatCase, jurors7.go), as
// every rules-7 case is, and a case refiled after a dismissal is capped (panels7.go). A held principal neither
// challenges nor confirms (hold7.go).
//
// Evidence names entries by log index, which a replica checks against the citing entry's own: the state is all a
// replica holds and keeps no entry's id.

// Challenge is challenges/<id>: a challenge of an accepted task, the entries it cites, the round it was logged and the
// last round it takes a confirmation, its confirmations, its status (open, heard once its case opened, or lapsed) and
// its case.
type Challenge struct {
	Task          string         `json:"task"`
	By            string         `json:"by"`
	Evidence      []int64        `json:"evidence"`
	Round         uint64         `json:"round"`
	CloseRound    uint64         `json:"close_round"`
	Confirmations []Confirmation `json:"confirmations,omitempty"`
	Status        string         `json:"status"`
	Case          string         `json:"case,omitempty"`
	Clock         *EndClock      `json:"clock,omitempty"` // rules 8 (ends8.go)
}

// Confirmation is one member's task.confirm of a challenge, which counts for its principal.
type Confirmation struct {
	By       string  `json:"by"`
	Evidence []int64 `json:"evidence,omitempty"`
	Round    uint64  `json:"round"`
}

// Retraction is one entry of a task's retractions: the case that retracted the task, its round, and the worker and
// entry of the accepted submission it took back. Repair is its repair task's id when the case's own (repairID) was taken.
type Retraction struct {
	Case       string `json:"case"`
	Round      uint64 `json:"round"`
	Worker     string `json:"worker"`
	Submission int64  `json:"submission"`
	Repair     string `json:"repair,omitempty"`
}

// RepairID is the id of the repair task the retraction created, if it created one.
func (r Retraction) RepairID() string {
	if r.Repair != "" {
		return r.Repair
	}
	return repairID(r.Case)
}

const (
	maxEvidence = 10 // entries a challenge or a confirmation cites at most
	maxFilings  = 3  // challenges and cases a member has open at most
)

// retractOn is the retraction knob in force, or nil while retraction is off.
func (s *State) retractOn() *Retract {
	if g := s.Policy.Governance; g != nil && g.Retract.K > 0 {
		return &g.Retract
	}
	return nil
}

// checkEvidence checks the entries an entry at index cites: at least least and at most maxEvidence, each logged
// before it, none twice.
func checkEvidence(ev []int64, index int64, least int) error {
	if len(ev) < least || len(ev) > maxEvidence {
		return fmt.Errorf("evidence names %d to %d entries, not %d", least, maxEvidence, len(ev))
	}
	for i, e := range ev {
		if e < 0 || e >= index {
			return fmt.Errorf("evidence: entry %d isn't logged before this one, entry %d", e, index)
		}
		if slices.Contains(ev[:i], e) {
			return fmt.Errorf("evidence names entry %d twice", e)
		}
	}
	return nil
}

// challenge is task.challenge under rules 7. It returns the task and the challenge.
func (s *State) challenge(index int64, id string, mem *Member, act proto.Action) (string, string, error) {
	var c struct {
		Task     string  `json:"task"`
		Evidence []int64 `json:"evidence"`
	}
	if err := s.read(act, &c); err != nil {
		return "", "", err
	}
	if len(c.Evidence) == 0 {
		return c.Task, "", errors.New(`a challenge is {"task", "evidence"} under rules 7: evidence names 1 to 10 ` +
			`entries logged before it, by log index (the bridges' earlier form, with head, file and log, isn't read)`)
	}
	if err := s.checkEvidence(c.Evidence, index, 1); err != nil {
		return c.Task, "", err
	}
	return s.fileChallenge(index, id, mem, c.Task, c.Evidence)
}

// fileChallenge is task.challenge's filing by mem of task, citing evidence already checked: it opens the challenge,
// and its case at once when retract.k is 1, or says why it can't, changing nothing then. It returns the task and the
// challenge.
func (s *State) fileChallenge(index int64, id string, mem *Member, task string, evidence []int64) (string, string,
	error) {
	k := s.retractOn()
	if k == nil {
		return task, "", errors.New("retraction is off: policy.governance's retract.k is 0")
	}
	t := s.Tasks[task]
	if t == nil {
		return "", "", fmt.Errorf("no task %q", task)
	}
	if err := s.challengeable(t); err != nil {
		return t.ID, "", err
	}
	if err := s.standsBehind(mem, t, nil); err != nil {
		return t.ID, "", err
	}
	if n := s.openFilings(mem.ID); n >= maxFilings {
		return t.ID, "", fmt.Errorf("you have %d challenges and cases open, the most a member has at a time", n)
	}
	if _, _, err := s.refiling("task.retract", t.ID, []string{mem.Principal}); err != nil {
		// no challenge waits for a case that can't open
		return t.ID, "", err
	}
	cid := s.NewID("c-", id)
	if _, dup := s.Challenges[cid]; dup {
		return t.ID, "", errors.New("challenge id collision")
	}
	ch := &Challenge{Task: t.ID, By: mem.ID, Evidence: evidence, Round: s.Round,
		CloseRound: satAdd(s.Round, k.ConfirmRounds), Status: "open"}
	if k.K <= 1 {
		pid, err := s.openCase(index, id, ch)
		if err != nil {
			return t.ID, "", err
		}
		ch.Status, ch.Case = "heard", pid
	}
	s.setChallenge(cid, ch)
	return t.ID, cid, nil
}

// confirm is task.confirm under rules 7. It returns the task and the challenge.
func (s *State) confirm(index int64, id string, mem *Member, act proto.Action) (string, string, error) {
	var c struct {
		Challenge string  `json:"challenge"`
		Evidence  []int64 `json:"evidence"`
	}
	if err := s.read(act, &c); err != nil {
		return "", "", err
	}
	if err := s.checkEvidence(c.Evidence, index, 0); err != nil {
		return "", c.Challenge, err
	}
	k := s.retractOn()
	if k == nil {
		return "", c.Challenge, errors.New("retraction is off: policy.governance's retract.k is 0")
	}
	ch := s.Challenges[c.Challenge]
	if ch == nil {
		return "", "", fmt.Errorf("no challenge %q", c.Challenge)
	}
	if ch.Status != "open" {
		return ch.Task, c.Challenge, fmt.Errorf("challenge %s is %s", c.Challenge, ch.Status)
	}
	t := s.Tasks[ch.Task]
	if err := s.standsBehind(mem, t, ch); err != nil {
		return t.ID, c.Challenge, err
	}
	if _, _, err := s.refiling("task.retract", t.ID, []string{mem.Principal}); err != nil {
		return t.ID, c.Challenge, err // no one stands behind a case it couldn't file
	}
	nc := *ch
	nc.Confirmations = append(slices.Clone(ch.Confirmations), Confirmation{By: mem.ID, Evidence: c.Evidence,
		Round: s.Round})
	if len(s.behind(&nc)) >= k.K {
		pid, err := s.openCase(index, id, &nc)
		if err != nil {
			return t.ID, c.Challenge, err
		}
		nc.Status, nc.Case = "heard", pid
	}
	s.setChallenge(c.Challenge, &nc)
	return t.ID, c.Challenge, nil
}

// challengeable says why t can't be challenged now, or is nil: it is accepted here, not on a child's citation, with
// no challenge or case open on it and no repair owed for it.
func (s *State) challengeable(t *Task) error {
	if t.Status != "accepted" {
		return fmt.Errorf("task %s is %s; only an accepted task is challenged", t.ID, t.Status)
	}
	if t.Citation != nil {
		return fmt.Errorf("task %s was accepted on a citation of %s's work: a retraction of it is the child's, and a "+
			"task.uncite reopens it here once the child's settled anchor shows it no longer accepted", t.ID,
			t.Citation.Child)
	}
	for cid, c := range s.Challenges {
		if c.Task == t.ID && c.Status == "open" {
			return fmt.Errorf("challenge %s of %s is open: confirm it instead", cid, t.ID)
		}
	}
	for _, p := range s.Proposals {
		if p.Type == "task.retract" && p.Value == t.ID && (p.Status == "open" || p.Status == "passed") {
			return fmt.Errorf("case %s on %s is open", p.ID, t.ID)
		}
	}
	if r := s.repairOwed(t); r != "" {
		return fmt.Errorf("%s owes %s, the repair of an earlier retraction of %s", t.Repo, r, t.ID)
	}
	return nil
}

// standsBehind says why mem may not stand behind a challenge of t (c, or a new one when c is nil), or is nil: it is
// not a juror's, vouched while vouching is on, and of no party's principal: not the worker's or an accepting
// reviewer's, nor, for a confirmation, the challenger's or a confirmer's already. A held principal's agents send
// neither, which Apply refuses (hold7.go).
func (s *State) standsBehind(mem *Member, t *Task, c *Challenge) error {
	switch {
	case s.juror(mem.Principal):
		return errors.New("a juror's principal neither challenges nor confirms")
	case s.unvouched(mem):
		return errors.New("while vouching is on, only a vouched member challenges or confirms")
	case slices.Contains(s.taskParties(t), mem.Principal):
		return fmt.Errorf("%s is a party to %s, as its worker's or an accepting reviewer's principal", mem.Principal,
			t.ID)
	case c != nil && slices.Contains(s.behind(c), mem.Principal):
		return fmt.Errorf("%s stands behind this challenge already", mem.Principal)
	}
	return nil
}

// accepters are the members whose verdict accepted t's submission: each revealed accept of its rules-5 verdicts, or
// its reviewer for an accept without them.
func accepters(t *Task) []string {
	if t.Draw != nil && len(t.Draw.Verdicts) > 0 {
		var out []string
		for _, v := range t.Draw.Verdicts {
			if v.Decision == "accept" {
				out = append(out, v.By)
			}
		}
		return out
	}
	if t.Reviewer != "" {
		return []string{t.Reviewer}
	}
	return nil
}

// taskParties are the principals an accepted task makes parties to its retraction: its worker's and each accepter's.
func (s *State) taskParties(t *Task) []string {
	out := []string{s.Members[t.Submission.By].Principal}
	for _, a := range accepters(t) {
		out = append(out, s.Members[a].Principal)
	}
	return out
}

// behind are the principals behind challenge c: the challenger's, then each confirmer's.
func (s *State) behind(c *Challenge) []string {
	out := []string{s.Members[c.By].Principal}
	for _, f := range c.Confirmations {
		out = append(out, s.Members[f.By].Principal)
	}
	return out
}

// openFilings counts member's open challenges and the open cases it filed.
func (s *State) openFilings(member string) int {
	n := 0
	for _, c := range s.Challenges {
		if c.By == member && c.Status == "open" {
			n++
		}
	}
	for _, p := range s.Proposals {
		if p.Adjudicator != "" && p.Proposer == member && (p.Status == "open" || p.Status == "passed") {
			n++
		}
	}
	return n
}

// openCase opens challenge c's task.retract case at the entry id, index, with the challenger as its filer, seated as
// seatCase seats a case. A case no seat could pass is refused, and with it the entry, as is a refiling the cap refuses
// (checkRefile): the case cites the challenge's entries and its confirmations'.
func (s *State) openCase(index int64, id string, c *Challenge) (string, error) {
	t := s.Tasks[c.Task]
	refiled, err := s.checkRefile("task.retract", t.ID, s.behind(c), c.cites())
	if err != nil {
		return "", err
	}
	p := &Proposal{ID: s.NewID("p-", id), Type: "task.retract", Value: t.ID, Proposer: c.By, OpenedAt: s.Round,
		Votes: map[string]string{}, Status: "open", Pre: s.GoalVersion, Thread: id, OpenedEntry: index,
		Preconditions: s.preconditions("task.retract", t.ID), Evidence: c.Evidence}
	if err := s.seatCase(p, append(s.behind(c), s.taskParties(t)...),
		s.Members[t.Submission.By].Principal); err != nil {
		return "", err
	}
	if _, dup := s.Proposals[p.ID]; dup {
		return "", errors.New("proposal id collision")
	}
	s.insertProposal(p)
	s.countRefile(refiled, s.behind(c))
	return p.ID, nil
}

// governance is the governance in force: policy.governance, or the base's while it has none.
func (s *State) governance() Governance {
	if g := s.Policy.Governance; g != nil {
		return *g
	}
	g, _, _ := s.preset(presetBase)
	return g
}

// lapse lapses each open challenge f picks.
func (s *State) lapse(f func(*Challenge) bool) {
	var cs map[string]*Challenge
	for cid, c := range s.Challenges {
		if c.Status != "open" || !f(c) {
			continue
		}
		if cs == nil {
			cs = maps.Clone(s.Challenges)
		}
		nc := *c
		nc.Status = "lapsed"
		cs[cid] = &nc
	}
	if cs != nil {
		s.Challenges = cs
	}
}

// setChallenge sets challenges/<cid>. The map and its challenges are replaced, never changed in place, so the undo
// log keeps the old ones.
func (s *State) setChallenge(cid string, c *Challenge) {
	cs := maps.Clone(s.Challenges)
	if cs == nil {
		cs = map[string]*Challenge{}
	}
	cs[cid] = c
	s.Challenges = cs
}

// retract applies a passed task.retract case. Its precondition held, so the task is the accepted one the case judged,
// and nothing stops it: a task that took the repair's id gives the repair another.
func (s *State) retract(p *Proposal) {
	t := s.Tasks[p.Value]
	worker, entry := t.Submission.By, t.Submission.Entry
	s.revertRecords(t)
	s.unaccept(t)
	r := Retraction{Case: p.ID, Round: s.Round, Worker: worker, Submission: entry}
	rid := s.freeRepairID(p.ID)
	if t.Repo != "" && rid != repairID(p.ID) {
		r.Repair = rid
	}
	t.Retractions = append(slices.Clone(t.Retractions), r)
	if t.Repo != "" {
		repair := &Task{ID: rid, Title: "Repair: undo " + t.ID, Creator: p.Proposer, Status: "open",
			CreatedAt: s.Entries, Thread: p.Thread, Repo: t.Repo, Repairs: t.ID}
		s.insertTask(repair)
		s.owe(repair)
	}
	s.holdDependents(map[string]string{t.ID: worker})
}

// unaccept takes back t's accept, as a reset or a retraction does: its worker's accepted count and the credit it gave,
// and t open again with its claim, submission, reviewer, draw and audit cleared. A challenge of t still open lapses, so
// none outlives the submission it was about, and a repair taken back is owed again.
func (s *State) unaccept(t *Task) {
	s.touchTask(t)
	s.takeBack(t.Submission.By, t.ID)
	t.Status, t.Claimant, t.Claim, t.LeaseUntil, t.Submission, t.Reviewer, t.Rebase, t.SendBacks =
		"open", "", 0, 0, nil, "", false, 0
	t.Draw, t.Audit = nil, nil
	s.lapse(func(c *Challenge) bool { return c.Task == t.ID })
	if t.Repairs != "" {
		s.owe(t)
	}
}

// takeBack takes back the accepted count and the credit that worker's accept of task gave.
func (s *State) takeBack(worker, task string) {
	if w := s.Members[worker]; w != nil {
		s.touchMember(w)
		w.Accepted = max(w.Accepted-1, 0)
		if s.RulesIn() == 2 {
			w.VoterAccepted = max(w.VoterAccepted-1, 0)
		}
		w.Credits = withoutCredit(w.Credits, task)
	}
}

// repairID is the id of the repair task a case creates, unless a task has it already: the case's, as a task's.
func repairID(caseID string) string { return "t-" + strings.TrimPrefix(caseID, "p-") }

// freeRepairID is the id the repair of case caseID takes now: repairID's, or when a task has it, t- and as many of
// the first hex digits as any new id has of the SHA-256 of "<case id>/<n>", for the least n from 1 whose id no task has.
func (s *State) freeRepairID(caseID string) string {
	id := repairID(caseID)
	for n := 1; s.Tasks[id] != nil; n++ {
		sum := sha256.Sum256([]byte(caseID + "/" + strconv.Itoa(n)))
		id = s.NewID("t-", hex.EncodeToString(sum[:]))
	}
	return id
}

// owe puts repair t on its repository's owes, and paid takes it off: a repository owes each repair not accepted.
func (s *State) owe(t *Task) {
	repo := s.Repos[t.Repo]
	s.touchRepo(repo)
	repo.Owes = append(slices.Clone(repo.Owes), t.ID)
}

func (s *State) paid(t *Task) {
	repo := s.Repos[t.Repo]
	s.touchRepo(repo)
	repo.Owes = slices.DeleteFunc(slices.Clone(repo.Owes), func(id string) bool { return id == t.ID })
}

// repairOwed is the repair of t its repository owes, or "".
func (s *State) repairOwed(t *Task) string {
	if repo := s.Repos[t.Repo]; repo != nil {
		for _, id := range repo.Owes {
			if s.Tasks[id].Repairs == t.ID {
				return id
			}
		}
	}
	return ""
}

// retractedFrom says whether a retraction took back principal's work on t: one of t's, or, for a repair, the one it
// repairs. Such a principal doesn't claim t.
func (s *State) retractedFrom(t *Task, principal string) bool {
	by := func(r Retraction) bool { return s.Members[r.Worker].Principal == principal }
	if slices.ContainsFunc(t.Retractions, by) {
		return true
	}
	if t.Repairs == "" {
		return false
	}
	return slices.ContainsFunc(s.Tasks[t.Repairs].Retractions, func(r Retraction) bool {
		return r.RepairID() == t.ID && by(r)
	})
}

// openChallenges says whether a challenge waits for confirmations, and the earliest round past the swarm's at which
// one lapses.
func (s *State) openChallenges() (round uint64, open bool) {
	for _, c := range s.Challenges {
		if c.Status == "open" && (!open || satAdd(c.CloseRound, 1) < round) {
			round, open = satAdd(c.CloseRound, 1), true
		}
	}
	return round, open
}
