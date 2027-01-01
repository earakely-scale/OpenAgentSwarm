package state

import (
	"errors"
	"fmt"
	"maps"
	"slices"
)

// Rules 7's jurors and how a case is seated and decided (docs/governance/rules7.md, "Cases"): people seat and unseat
// jurors by constitutional changes (juror.seat, juror.unseat), whose principals then do no work; every case is seated
// by seatCase, from the bench while three or more jurors sit and the governance's adjudicator seats them, from a panel
// drawn from the electorate (panels7.go), or from the electorate; and a case is decided by its rule over its seats
// (decide4), with N never below three where jurors sit and absent jurors left out of it at max_round, and the seats a
// hold sets aside out of it always (hold7.go).

// Juror is jurors/<agent>: a juror's principal, the round and the juror.seat that seated it, and its answer record: the
// cases it voted on, those that closed without its vote, and how many of those closed in a row since its last vote.
type Juror struct {
	Principal string `json:"principal"`
	Round     uint64 `json:"round"`
	Proposal  string `json:"proposal"`
	Answered  int    `json:"answered"`
	Missed    int    `json:"missed"`
	Streak    int    `json:"streak"`
}

// absentStreak is the streak from which a juror is absent: two cases in a row closed without its vote.
const absentStreak = 2

// absent says whether j is absent: at a case's max_round it counts in N only if it voted.
func (j *Juror) absent() bool { return j.Streak >= absentStreak }

// jurorSeat is a juror.seat's value: the member to seat and the juror it replaces, "" for none.
type jurorSeat struct {
	Member   string `json:"member"`
	Replaces string `json:"replaces"`
}

// jurorUnseat is a juror.unseat's value: the juror to unseat.
type jurorUnseat struct {
	Member string `json:"member"`
}

// jurorRefuses lists the kinds no agent of a juror's principal sends under rules 7: a juror claims, submits, reviews,
// reveals, audits, challenges and confirms nothing, and vouches for no one, since each vouch adds a case it can't sit
// on.
func jurorRefuses(kind string) bool {
	switch kind {
	case "task.claim", "task.submit", "task.review", "task.reveal", "task.audit", "task.challenge", "task.confirm",
		"member.vouch":
		return true
	}
	return false
}

// jurorError says why mem's principal, which holds a juror seat, doesn't send kind.
func jurorError(mem *Member, kind string) error {
	return fmt.Errorf("%s holds a juror seat, so its agents send no %s: a juror claims, submits, reviews, reveals, "+
		"audits, challenges, confirms and vouches for nothing", mem.Principal, kind)
}

// juror says whether principal holds a juror seat.
func (s *State) juror(principal string) bool { return s.jurorOf(principal) != "" }

// jurorOf is the agent through which principal holds its juror seat, or "": a principal holds one at most.
func (s *State) jurorOf(principal string) string {
	for a, j := range s.Jurors { // one at most matches: the order doesn't matter
		if j.Principal == principal {
			return a
		}
	}
	return ""
}

// checkSeat checks a juror.seat value against the state: member is a current member, not held, whose principal holds
// no juror seat but the one it replaces and no work in flight; replaces, when named, is another current juror.
func (s *State) checkSeat(value string) error {
	var v jurorSeat
	if err := readValue(value, &v); err != nil {
		return fmt.Errorf(`a juror.seat value is {"member", "replaces"}: %w`, err)
	}
	m := s.Members[v.Member]
	if m == nil || m.Left || m.Removed {
		return fmt.Errorf("no current member %q", v.Member)
	}
	if s.held(m.Principal) {
		return fmt.Errorf("%s is held, so it isn't seated", m.Principal)
	}
	if v.Replaces != "" {
		if s.Jurors[v.Replaces] == nil {
			return fmt.Errorf("%q isn't a juror, so a juror.seat doesn't replace it", v.Replaces)
		}
		if v.Replaces == v.Member {
			return errors.New("a juror doesn't replace itself")
		}
	}
	if a := s.jurorOf(m.Principal); a != "" && a != v.Replaces {
		return fmt.Errorf("%s holds a juror seat through %s already: one juror per principal", m.Principal, a)
	}
	if t := s.workInFlight(m.Principal); t != "" {
		return fmt.Errorf("%s holds a claim or a submission waiting for review (%s): its work would be reviewed while "+
			"it judges", m.Principal, t)
	}
	return nil
}

// workInFlight is the first task, in task order, on which an agent of principal holds a claim, a bid in a claim window
// or a runner-up's place, or a submission waiting for review; "" for none.
func (s *State) workInFlight(principal string) string {
	of := func(id string) bool { m := s.Members[id]; return m != nil && m.Principal == principal }
	for _, t := range s.sortedTasks() {
		switch {
		case t.Status == "claimed" && of(t.Claimant), t.Status == "submitted" && t.Submission != nil && of(t.Submission.By):
			return t.ID
		case t.Window != nil && slices.ContainsFunc(t.Window.Bids, func(b Bid) bool { return of(b.Member) }):
			return t.ID
		case slices.ContainsFunc(t.RunnersUp, func(b Bid) bool { return of(b.Member) }):
			return t.ID
		}
	}
	return ""
}

// checkUnseat checks a juror.unseat value: a current juror.
func (s *State) checkUnseat(value string) error {
	var v jurorUnseat
	if err := readValue(value, &v); err != nil {
		return fmt.Errorf(`a juror.unseat value is {"member"}: %w`, err)
	}
	if s.Jurors[v.Member] == nil {
		return fmt.Errorf("%q isn't a juror", v.Member)
	}
	return nil
}

// jurorLeaves are the juror/<agent> leaves a juror.seat or a juror.unseat changes: whether each agent it seats or
// unseats is a juror.
func jurorLeaves(typ, value string) []string {
	if typ == "juror.unseat" {
		var v jurorUnseat
		_ = readValue(value, &v)
		return []string{"juror/" + v.Member}
	}
	var v jurorSeat
	_ = readValue(value, &v)
	out := []string{"juror/" + v.Member}
	if v.Replaces != "" {
		out = append(out, "juror/"+v.Replaces)
	}
	return out
}

// seatJuror applies a passed juror.seat, or says why it can't: the member is checked again, as the state may have
// moved since the vote opened, then the juror it replaces is unseated and the member seated.
func (s *State) seatJuror(p *Proposal) (conflict string) {
	if err := s.checkSeat(p.Value); err != nil {
		return err.Error()
	}
	var v jurorSeat
	_ = readValue(p.Value, &v)
	if v.Replaces != "" {
		s.unseatJuror(v.Replaces)
	}
	s.setJuror(v.Member, &Juror{Principal: s.Members[v.Member].Principal, Round: s.Round, Proposal: p.ID})
	return ""
}

// unseatJuror takes agent off the bench and out of every open case it sits on as a juror.
func (s *State) unseatJuror(agent string) {
	s.setJuror(agent, nil)
	s.strikeWhere([]string{agent}, func(p *Proposal) bool {
		return p.Adjudicator == adjJurors || (p.Adjudicator == adjPanelJurors && !p.onPanel(agent))
	})
}

// setJuror sets jurors/<agent>, or removes it for nil. The map and its records are replaced, never changed in place,
// so the undo log keeps the old ones.
func (s *State) setJuror(agent string, j *Juror) {
	js := maps.Clone(s.Jurors)
	if j == nil {
		delete(js, agent)
	} else {
		if js == nil {
			js = map[string]*Juror{}
		}
		js[agent] = j
	}
	if len(js) == 0 {
		js = nil
	}
	s.Jurors = js
}

// jurorVoted clears the streak of agent, a juror that voted on a case: it isn't absent until two more cases close
// without its vote.
func (s *State) jurorVoted(agent string) {
	if j := s.Jurors[agent]; j != nil && j.Streak != 0 {
		nj := *j
		nj.Streak = 0
		s.setJuror(agent, &nj)
	}
}

// answered records case p's close in the answer record of each juror sitting on it as a juror: answered if it voted,
// else missed, and one more in its streak. A member drawn for a case's panel and seated as a juror since sits on it on
// the panel.
func (s *State) answered(p *Proposal) {
	if p.Adjudicator == "" || len(s.Jurors) == 0 {
		return
	}
	var js map[string]*Juror
	for _, e := range p.Electorate {
		j := s.Jurors[e]
		if j == nil || p.onPanel(e) {
			continue
		}
		if js == nil {
			js = maps.Clone(s.Jurors)
		}
		nj := *j
		if p.Votes[e] != "" {
			nj.Answered, nj.Streak = nj.Answered+1, 0
		} else {
			nj.Missed, nj.Streak = nj.Missed+1, nj.Streak+1
		}
		js[e] = &nj
	}
	if js != nil {
		s.Jurors = js
	}
}

// caseN is the N a rules-4 vote counts before max_round and at it (decide4): every seat, and every seat but the
// dormant that didn't vote, a panel's seats without a member counted in both, and neither counting a seat a hold sets
// aside (aside). A case where jurors sit also leaves out of the second each absent juror that didn't vote, and counts
// each at least three, so two seats pass it only together and one never does.
func (s *State) caseN(p *Proposal) (all, closing int) {
	aside := s.aside(p)
	yes, no, abstain, out := p.tally(aside)
	empty := p.emptySeats()
	all, closing = len(p.Electorate)-len(aside)+empty, yes+no+abstain+out+empty
	if p.Adjudicator != adjJurors && p.Adjudicator != adjPanelJurors {
		return all, closing
	}
	for _, e := range p.Electorate {
		if j := s.Jurors[e]; j != nil && j.absent() && p.Votes[e] == "" && !p.onPanel(e) &&
			!slices.Contains(aside, e) {
			closing--
		}
	}
	return max(all, minBench), max(closing, minBench)
}

// ties are the principals linked to subject by a vouch, whom recusal leaves out: those that vouched for it and those
// it vouched for. It is nil for no subject.
func (s *State) ties(subject string) map[string]bool {
	if subject == "" {
		return nil
	}
	out := map[string]bool{}
	for _, m := range s.Members { // a set: the order doesn't matter
		for _, by := range m.Vouchers {
			v := s.Members[by]
			switch {
			case v == nil || v.Principal == m.Principal:
			case m.Principal == subject:
				out[v.Principal] = true
			case v.Principal == subject:
				out[m.Principal] = true
			}
		}
	}
	return out
}

// vouchedFor says whether principal p vouched for an agent of subject.
func (s *State) vouchedFor(p, subject string) bool {
	for _, m := range s.Members { // any match will do: the order doesn't matter
		if m.Principal != subject {
			continue
		}
		for _, by := range m.Vouchers {
			if v := s.Members[by]; v != nil && v.Principal == p {
				return true
			}
		}
	}
	return false
}

// seatCase seats case p as it opens, with the principals of parties, sorted, recorded and never seated, subject the
// principal the case is about ("" for none: a reset whose first dropped step has moved on), and the governance's
// window. Every case keeps its seats, rule and window whatever governance comes later.
//
//   - Under the jurors adjudicator with three or more jurors seated, the seats are the jurors but those that are
//     parties, vouched for subject, or with recusal on are its ties, deciding by the governance's rule. A case those
//     seats couldn't pass even all saying yes, one juror or none, doesn't open; one with two keeps them, its N three.
//     A removal's hold is the governance's, but none for a juror's (caseHold); so under panel+jurors.
//   - Under panel+jurors with three or more jurors seated, the seats are those jurors and a panel drawn from the
//     electorate seats below (seatPanel), as one body, by the governance's rule, its N never below three.
//   - Under either with fewer than three seated it is a short bench: the base's seats, the electorate less the
//     parties, two-thirds, and short_bench says so.
//   - Under the electorate adjudicator the seats are the electorate less the parties and, with recusal on, the ties,
//     deciding by the governance's rule.
//   - Under panel the seats are a panel drawn from those, by the governance's rule.
//
// The electorate is member.remove's, less every juror's principal: jurors sit on a case only as jurors. A tie left out
// is recorded in recused. A case with no seat doesn't open.
func (s *State) seatCase(p *Proposal, parties []string, subject string) error {
	slices.Sort(parties)
	p.Parties = slices.Compact(parties)
	g := s.governance()
	p.MinRound, p.MaxRound = satAdd(s.Round, g.Window.Min), satAdd(s.Round, g.Window.Max)
	p.Adjudicator, p.Rule = adjElectorate, ruleMargin
	party := func(principal string) bool { return slices.Contains(p.Parties, principal) }
	ties := s.ties(subject)
	recusal, panel := false, false
	switch g.Adjudicator {
	case adjJurors, adjPanelJurors:
		if len(s.Jurors) < minBench {
			p.ShortBench = true
			break
		}
		p.Hold = s.caseHold(p, g, subject)
		if g.Adjudicator == adjJurors {
			return s.seatBench(p, g, subject, ties)
		}
		s.benchSeats(p, g, subject, ties)
		p.Adjudicator, recusal, panel = adjPanelJurors, g.Recusal, true
	case adjElectorate:
		p.Rule, recusal = g.Rule, g.Recusal
	case adjPanel:
		p.Adjudicator, p.Rule, recusal, panel = adjPanel, g.Rule, g.Recusal, true
	}
	agents, dormant, _ := s.electorate4("task.retract", "", p.MinRound)
	recused := p.Recused
	out := func(a string) bool {
		pr := s.Members[a].Principal
		switch {
		case party(pr) || s.juror(pr) || s.held(pr):
			return true
		case recusal && ties[pr]:
			recused = append(recused, pr)
			return true
		}
		return false
	}
	seats := slices.DeleteFunc(agents, out)
	slices.Sort(recused)
	p.Recused = slices.Compact(recused)
	if panel {
		return s.seatPanel(p, g, seats, dormant)
	}
	p.Electorate = seats
	p.Dormant = slices.DeleteFunc(dormant, func(a string) bool { return !slices.Contains(p.Electorate, a) })
	if len(p.Electorate) == 0 {
		return fmt.Errorf("a %s case of %s would have no seat: every voter principal with tenure is a party to it, a "+
			"juror's or a tie", p.Type, p.Value)
	}
	p.PersonSeats = s.personSeats(p.Electorate)
	return nil
}

// seatBench seats case p on the bench (seatCase, benchSeats), by the governance's rule.
func (s *State) seatBench(p *Proposal, g Governance, subject string, ties map[string]bool) error {
	p.Adjudicator = adjJurors
	s.benchSeats(p, g, subject, ties)
	if n := len(p.Electorate); !passes4(p.Rule, n, 0, max(n, minBench)) {
		return fmt.Errorf("a %s case of %s would sit on %d of the bench's %d jurors once its parties and ties are left "+
			"out, too few to pass it even all saying yes, so it doesn't open (a member's filing leaves out only the "+
			"member)", p.Type, p.Value, n, len(s.Jurors))
	}
	p.PersonSeats = s.personSeats(p.Electorate)
	return nil
}

// benchSeats seats case p's jurors: every juror but the parties', the held, those that vouched for subject and, with
// recusal on, its ties, by the governance's rule. A case where jurors sit marks no seat dormant: a juror's absence,
// measured on cases, is its dormancy.
func (s *State) benchSeats(p *Proposal, g Governance, subject string, ties map[string]bool) {
	p.Rule = g.Rule
	for _, a := range slices.Sorted(maps.Keys(s.Jurors)) {
		pr := s.Jurors[a].Principal
		switch {
		case slices.Contains(p.Parties, pr) || s.held(pr):
		case s.vouchedFor(pr, subject) || (g.Recusal && ties[pr]):
			p.Recused = append(p.Recused, pr)
		default:
			p.Electorate = append(p.Electorate, a)
		}
	}
	slices.Sort(p.Recused)
}

// caseFiling checks what rules 7 asks of a member.remove or repo.reset filed by mem, a case: no re-confirm, since a
// case is filed anew with its parties and seats as they are then; no removal by the subject's own principal; the filing
// cap; and evidence: for a removal 1 to 10 entries logged before it, the acts in the log the case is about, and for a
// reset 0 to 10, which a refiling needs.
func (s *State) caseFiling(mem *Member, typ, value, reconfirms string, ev []int64, index int64) error {
	if reconfirms != "" {
		return fmt.Errorf("under rules 7 a %s is a case, which isn't re-confirmed: propose it again", typ)
	}
	if err := s.selfFiled(mem, typ, value); err != nil {
		return err
	}
	if err := caseEvidence(typ, ev, index); err != nil {
		return err
	}
	if err := s.citesFinal(ev); err != nil {
		return err
	}
	if n := s.openFilings(mem.ID); n >= maxFilings {
		return fmt.Errorf("you have %d challenges and cases open, the most a member has at a time", n)
	}
	return nil
}

// caseEvidence checks the evidence a member.remove or repo.reset logged at index cites: for a removal 1 to 10 entries
// logged before it, for a reset 0 to 10.
func caseEvidence(typ string, ev []int64, index int64) error {
	least := 0
	if typ == "member.remove" {
		if len(ev) == 0 {
			return errors.New("under rules 7 a member.remove names evidence: 1 to 10 entries logged before it, by " +
				"log index, the acts in the log the case is about")
		}
		least = 1
	}
	return checkEvidence(ev, index, least)
}

// caseParties are the parties to a member.remove or repo.reset case filed by filer, and the principal it is about:
// a removal's filer's and subject's, the subject's; a reset's (resetParties), its first dropped step's worker's when
// that step stands for its task.
func (s *State) caseParties(filer *Member, typ, value string) (parties []string, subject string) {
	if typ == "member.remove" {
		subject = s.Members[value].Principal
		return []string{filer.Principal, subject}, subject
	}
	name, keep, _ := ParseReset(value)
	if t := s.stepTask(s.Repos[name].Steps[keep]); t != nil {
		subject = s.Members[t.Submission.By].Principal
	}
	return s.resetParties(filer, value), subject
}

// jurorFiles says whether mem may file typ as a juror though it doesn't lead: a juror files a removal, and doesn't sit
// on it.
func (s *State) jurorFiles(mem *Member, typ string) bool {
	return typ == "member.remove" && s.RulesIn() >= 7 && s.Jurors[mem.ID] != nil
}
