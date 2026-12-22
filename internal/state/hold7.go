package state

import (
	"fmt"
	"maps"
	"slices"
	"sort"
)

// Rules 7's hold (docs/governance/rules7.md, "The hold"): once a removal case has hold yes votes from jurors sitting on
// it, the subject's principal is held, by the entry that cast the last of them, until the case closes. While held its
// agents claim, submit, review, file, vote and stand behind challenges no more; its claims are released as a leave
// releases them; its submitted work waits, no draw made and no verdict taken, and is drawn afresh when the hold lifts;
// its seats in other open proposals are set aside, out of N with their votes, both back if the hold lifts first, a
// constitutional proposal's excepted; its sealed verdicts count as withheld, without the cost; and every draw passes it
// over. Each rule says which of the model's invariants it keeps (formal/governance/README.md).

// Hold is holds/<principal>: the removal case that holds the principal and the round it was held at.
type Hold struct {
	Case  string `json:"case"`
	Round uint64 `json:"round"`
}

// held says whether principal is held.
func (s *State) held(principal string) bool { return s.Holds[principal] != nil }

// heldRefuses lists the kinds a held principal's agents don't send (HeldInert). vote.cast is refused but on a
// constitutional proposal (heldVote). task.audit is rules 7's auditors' kind, not built yet: until it is, the rules
// keep it as an unknown kind, but not from a held principal, as not from a juror.
func heldRefuses(kind string) bool {
	switch kind {
	case "task.claim", "task.submit", "task.review", "task.reveal", "task.create", "repo.create", "proposal.create",
		"proposal.contest", "member.vouch", "principal.delegate", "task.challenge", "task.confirm", "task.audit":
		return true
	}
	return false
}

// heldError says why mem's principal, held by h, doesn't send kind.
func heldError(mem *Member, h *Hold, kind string) error {
	return fmt.Errorf("%s is held by case %s since round %d, so its agents send no %s until the case closes: a held "+
		"principal posts, rotates a key, leaves, and votes only with its person's signature on a constitutional "+
		"proposal", mem.Principal, h.Case, h.Round, kind)
}

// heldVote says why mem may not vote on p because its principal is held, or is nil: a held principal votes only on a
// constitutional proposal, with its person's signature, which voteOK7 checks (constitutional.md, "What cases and
// agents can't change").
func (s *State) heldVote(mem *Member, p *Proposal) error {
	if h := s.Holds[mem.Principal]; h != nil && p.Rule != rulePeople {
		return heldError(mem, h, "vote.cast but on a constitutional proposal")
	}
	return nil
}

// caseHold is the hold a case opening now fixes in it: the governance's, for a removal seated on the bench or on a
// panel and the bench, unless its subject's principal holds a juror seat, since a juror does no work a hold would stop
// and a hold would only set its seat aside in every other case (HoldByJurorsOnly, the PreFixJurorHold fix).
func (s *State) caseHold(p *Proposal, g Governance, subject string) int {
	if p.Type != "member.remove" || s.juror(subject) {
		return 0
	}
	return g.Hold
}

// aside are p's seats a hold sets aside, sorted: those whose principal is held, on any proposal but a constitutional
// one, whose seats and signed votes no case reaches. Their votes stay in the proposal, out of its tally and its N, and
// count again if the hold lifts before it closes (the model's Aside; HeldInert: a held principal decides nothing).
func (s *State) aside(p *Proposal) []string {
	if len(s.Holds) == 0 || p.Rule == rulePeople {
		return nil
	}
	var out []string
	for _, e := range p.Electorate {
		if m := s.Members[e]; m != nil && s.held(m.Principal) {
			out = append(out, e)
		}
	}
	slices.Sort(out)
	return out
}

// counted is p's tally over the seats no hold sets aside.
func (s *State) counted(p *Proposal) (yes, no, abstain, outstanding int) { return p.tally(s.aside(p)) }

// vouchedCounted is p's vouched tally (VouchedTally) over the seats no hold sets aside, and how many seats of its third
// a hold sets aside.
func (s *State) vouchedCounted(p *Proposal) (yes, no, abstain, outstanding, thirdAside int) {
	aside := s.aside(p)
	if len(aside) == 0 {
		yes, no, abstain, outstanding = p.VouchedTally()
		return yes, no, abstain, outstanding, 0
	}
	for _, a := range aside {
		if slices.Contains(p.Third, a) {
			thirdAside++
		}
	}
	skip := append(slices.Clone(p.Third), aside...)
	slices.Sort(skip)
	yes, no, abstain, outstanding = p.tally(slices.Compact(skip))
	return yes, no, abstain, outstanding, thirdAside
}

// jurorYes counts case p's counted yes votes from jurors sitting on it as jurors, not on its panel.
func (s *State) jurorYes(p *Proposal) int {
	n := 0
	for _, e := range p.Electorate {
		if p.Votes[e] != "yes" || s.Jurors[e] == nil || p.onPanel(e) {
			continue
		}
		if m := s.Members[e]; m != nil && !s.held(m.Principal) {
			n++
		}
	}
	return n
}

// holdIfReached holds open removal case p's subject once p's jurors' counted yes votes reach its hold, unless it was
// removed meanwhile, by another removal of one of its agents, or another open removal holds it already
// (HoldByJurorsOnly). A juror changing its vote later doesn't lift the hold, which stands for the case. A subject whose
// agents all left is held too, so an agent joining under its principal while the case is open is held.
func (s *State) holdIfReached(p *Proposal) {
	if p.Hold == 0 {
		return
	}
	m := s.Members[p.Value]
	if m.Removed || s.held(m.Principal) || s.jurorYes(p) < p.Hold {
		return
	}
	subject := m.Principal
	s.setHold(subject, &Hold{Case: p.ID, Round: s.Round})
	s.touchProposal(p)
	p.HeldRound = s.Round
	for _, id := range slices.Sorted(maps.Keys(s.Members)) {
		if m := s.Members[id]; m.Principal == subject && !m.Left && !m.Removed {
			s.releaseClaims(m)
		}
	}
}

// liftHold lifts the hold closed case p kept, if any (HoldBounded: a hold lasts only while its case is open), then
// holds anew by every open removal whose jurors' yes votes reach its hold now: another removal of the same principal,
// or one whose juror's vote the lifted hold had set aside (HoldByJurorsOnly). A principal no longer held has its
// submitted work drawn afresh.
func (s *State) liftHold(p *Proposal) {
	if p.Hold == 0 {
		return
	}
	subject := s.Members[p.Value].Principal
	if h := s.Holds[subject]; h == nil || h.Case != p.ID {
		return
	}
	s.setHold(subject, nil)
	var open []*Proposal
	for _, o := range s.Proposals {
		if o.Status == "open" && o.Hold > 0 {
			open = append(open, o)
		}
	}
	sort.Slice(open, func(i, j int) bool {
		if open[i].OpenedEntry != open[j].OpenedEntry {
			return open[i].OpenedEntry < open[j].OpenedEntry
		}
		return open[i].ID < open[j].ID
	})
	for _, o := range open {
		s.holdIfReached(o)
	}
	if !s.held(subject) {
		s.redraw(subject)
	}
}

// setHold sets holds/<principal>, or removes it for nil. The map and its records are replaced, never changed in place,
// so the undo log keeps the old ones.
func (s *State) setHold(principal string, h *Hold) {
	hs := maps.Clone(s.Holds)
	if h == nil {
		delete(hs, principal)
	} else {
		if hs == nil {
			hs = map[string]*Hold{}
		}
		hs[principal] = h
	}
	if len(hs) == 0 {
		hs = nil
	}
	s.Holds = hs
}

// holdOf is the hold on t's submission's worker's principal, for a submission waiting for review: no draw is made and
// no verdict taken on it while there is one (HeldInert: a held principal's work is accepted nothing).
func (s *State) holdOf(t *Task) *Hold {
	if len(s.Holds) == 0 || t.Status != "submitted" || t.Submission == nil {
		return nil
	}
	if m := s.Members[t.Submission.By]; m != nil {
		return s.Holds[m.Principal]
	}
	return nil
}

// waits says whether t's submission waits for its worker's principal's hold to lift.
func (s *State) waits(t *Task) bool { return s.holdOf(t) != nil }

// waitRefusal says why no verdict is taken on t's submission now, or is nil.
func (s *State) waitRefusal(t *Task) error {
	if h := s.holdOf(t); h != nil {
		return fmt.Errorf("%s's worker's principal is held by case %s since round %d, so no verdict is taken on its "+
			"submission until the hold lifts, and then its review is drawn afresh", t.ID, h.Case, h.Round)
	}
	return nil
}

// redraw starts afresh the review of every submission of principal's agents waiting for review, in task order, once
// its hold lifted: a code change whose repository's head moved goes back to rebase, as one would have meanwhile; any
// other is drawn as a new submission is, from the members who may review it now, its verdicts so far dropped without
// cost and the members who withheld one still passed over.
func (s *State) redraw(principal string) {
	for _, t := range s.sortedTasks() {
		if t.Status != "submitted" || t.Submission == nil {
			continue
		}
		if m := s.Members[t.Submission.By]; m == nil || m.Principal != principal {
			continue
		}
		s.touchTask(t)
		if repo := s.Repos[t.Repo]; repo != nil && t.Submission.Git != nil && t.Submission.Git.Base != repo.Head {
			s.toRebase(t)
			continue
		}
		var seen uint64
		var withheld []string
		if t.Draw != nil {
			seen, withheld = t.Draw.Seen, t.Draw.Withheld
		}
		s.startDraw(t, seen)
		if t.Draw != nil {
			t.Draw.Withheld = withheld
		}
	}
}

// releaseClaims releases m's claims as a leave does: its bids withdrawn, and each task it claims handed on to a
// runner-up or reopened, in task order (HeldInert: a held principal holds no work).
func (s *State) releaseClaims(m *Member) {
	s.withdrawAll(m.ID)
	for _, tk := range s.sortedTasks() { // in task order: a claim handed on takes its runner-up out of the others
		if tk.Claimant == m.ID && tk.Status == "claimed" {
			s.touchTask(tk)
			if s.RulesIn() >= 5 {
				s.handOn(tk, nil)
				continue
			}
			tk.Status, tk.Claimant, tk.Claim, tk.LeaseUntil = "open", "", 0, 0
		}
	}
}

// Aside is p's seats a hold sets aside, sorted: none on a constitutional proposal (aside).
func (s *State) Aside(p *Proposal) []string { return s.aside(p) }

// Counted is p's tally over the seats no hold sets aside (counted).
func (s *State) Counted(p *Proposal) (yes, no, abstain, outstanding int) { return s.counted(p) }

// JurorYes counts case p's counted yes votes from jurors sitting on it as jurors, not on its panel: what its hold
// reaches (jurorYes).
func (s *State) JurorYes(p *Proposal) int { return s.jurorYes(p) }
