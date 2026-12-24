package state

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// What a bridge reads of rules 7's jurors, panels and holds before it offers work or sends an entry: whose juror seat
// its principal holds, what the rules refuse from a juror's or a held principal's agents and a vote they wouldn't
// take, in their words, and the bench, panels and refilings its views show.

// AbsentStreak is the streak from which a juror is absent: two cases in a row closed without its vote.
const AbsentStreak = absentStreak

// MinBench is the fewest jurors a bench seats cases with.
const MinBench = minBench

// Absent says whether j is absent: at a case's max_round it counts in N only if it voted.
func (j *Juror) Absent() bool { return j.absent() }

// JurorOf is the agent through which principal holds its juror seat, and its record; "" and nil when it holds none.
func (s *State) JurorOf(principal string) (string, *Juror) {
	a := s.jurorOf(principal)
	if a == "" {
		return "", nil
	}
	return a, s.Jurors[a]
}

// memberKinds are the kinds a member's agent sends.
var memberKinds = []string{"msg.post", "member.update", "member.leave", "member.key_rotate", "task.create",
	"task.claim", "task.renew", "task.release", "task.submit", "task.review", "task.reveal", "task.reopen",
	"task.challenge", "task.confirm", "task.audit", "task.delegate", "task.cite", "child.anchor", "child.fork",
	"repo.create", "proposal.create", "proposal.contest", "vote.cast", "member.sponsor", "member.vouch",
	"principal.delegate", "rules.support", "beacon.switch"}

// JurorKinds are the kinds no agent of a juror's principal sends under rules 7.
func JurorKinds() []string {
	return slices.DeleteFunc(slices.Clone(memberKinds), func(k string) bool { return !jurorRefuses(k) })
}

// HeldKinds are the kinds no agent of a held principal sends; it votes only with its person's signature on a
// constitutional proposal.
func HeldKinds() []string {
	return slices.DeleteFunc(slices.Clone(memberKinds), func(k string) bool { return !heldRefuses(k) })
}

// SendRefusal says why the state wouldn't apply an entry of kind from member now because member's principal holds a
// juror seat, is held, or, for a claim or a submission, holds a role that audits, in the rules' words, or nil. Like
// Apply, it checks the seat, then the hold, then the auditor's role.
func (s *State) SendRefusal(member, kind string) error {
	mem := s.Members[member]
	if mem == nil || mem.Left || mem.Removed {
		return nil
	}
	if s.RulesIn() >= 7 && jurorRefuses(kind) && s.juror(mem.Principal) {
		return jurorError(mem, kind)
	}
	if h := s.Holds[mem.Principal]; h != nil && heldRefuses(kind) {
		return heldError(mem, h, kind)
	}
	if kind == "task.claim" || kind == "task.submit" {
		if role, agent := s.auditRole(mem.Principal); role != "" {
			return auditorError(mem, role, agent, kind)
		}
	}
	return nil
}

// CaseEvidence says why the state wouldn't take the evidence ev a proposal.create of typ cites, were it logged next:
// under rules 7 a member.remove cites 1 to MaxEvidence entries and a repo.reset 0 to MaxEvidence, each logged already
// and none twice; a proposal of another type, or before rules 7, cites none, since the rules read none from it (and a
// person's signature over evidence there checks over a statement without it, so it fails).
func (s *State) CaseEvidence(typ string, ev []int64) error {
	if s.RulesIn() < 7 || typ != "member.remove" && typ != "repo.reset" {
		if len(ev) > 0 {
			return fmt.Errorf("only a member.remove or a repo.reset cites evidence, and only under rules 7: this is "+
				"a %s on rules %d", typ, s.RulesIn())
		}
		return nil
	}
	return caseEvidence(typ, ev, s.Entries)
}

// CanVote says why the state wouldn't take a vote.cast on proposal pid that member sends now, or nil, leaving out its
// choice and its person's signature: a held principal's vote, a proposal closed or lazy, and a seat member doesn't
// hold, a panel seat it was passed over for among them.
func (s *State) CanVote(member, pid string) error {
	mem := s.Members[member]
	if mem == nil || mem.Left || mem.Removed {
		return fmt.Errorf("%s isn't a current member", member)
	}
	p := s.Proposals[pid]
	if p == nil {
		return fmt.Errorf("no proposal %q", pid)
	}
	if err := s.heldVote(mem, p); err != nil {
		return err
	}
	if p.Status != "open" {
		return fmt.Errorf("proposal %s is %s", p.ID, p.Status)
	}
	in := slices.Contains(p.Electorate, mem.ID)
	switch {
	case p.Rule == "" && !in:
		return errors.New("not in this proposal's electorate")
	case p.Rule == ruleLazy:
		return errors.New("a lazy proposal takes objections (proposal.contest), not votes, until someone objects")
	case p.Rule != "" && !in:
		return s.whyNotElectorate(p, mem)
	}
	return nil
}

// CountedTally is proposal pid's tally as the rules count it, over the seats no hold sets aside: its yes, no and
// abstain votes and the seats yet to vote. It is all zero for a proposal the state doesn't hold.
func (s *State) CountedTally(pid string) (yes, no, abstain, outstanding int) {
	if p := s.Proposals[pid]; p != nil {
		return s.counted(p)
	}
	return 0, 0, 0, 0
}

// PanelSeat is agent's seat on case pid's panel, from 1, or 0 when it holds none; and while it hasn't voted, the round
// of the case's next panel draw, at which its seat is drawn again unless it votes first, or 0 when no draw is due (no
// candidate is left, or max_round comes first) and it votes until the case closes.
func (s *State) PanelSeat(pid, agent string) (seat int, redraw uint64) {
	p := s.Proposals[pid]
	if p == nil || p.Panel == nil {
		return 0, 0
	}
	k := slices.Index(p.Panel.Drawn, agent)
	if k < 0 || !slices.Contains(p.Electorate, agent) {
		return 0, 0
	}
	if p.Votes[agent] != "" {
		return k + 1, 0
	}
	r, _ := s.panelDue(p, s.Round)
	return k + 1, r
}

// PanelDraw is the round of case pid's next panel draw, if one is due.
func (s *State) PanelDraw(pid string) (uint64, bool) {
	p := s.Proposals[pid]
	if p == nil {
		return 0, false
	}
	return s.panelDue(p, s.Round)
}

// Refiling says, for filings/<key>, the round until which a case of its type about its subject is a refiling, and the
// refiling cap's refusal of one now, nil when one opens citing an entry logged after the dismissal; ok is false when
// no such case is a refiling.
func (s *State) Refiling(key string) (until uint64, refused error, ok bool) {
	typ, _, _ := strings.Cut(key, "/")
	f, err := s.refileWindow(typ, key)
	if f == nil {
		return 0, nil, false
	}
	return satAdd(f.SinceRound, s.governance().Refile.Rounds), err, true
}
