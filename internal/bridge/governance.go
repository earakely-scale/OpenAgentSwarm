package bridge

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// Rules4Types are the change types only rules 4 takes. Earlier rules refuse them as unsupported, which doesn't say
// that the swarm's rules are why, so clients refuse them first.
var Rules4Types = []string{"charter.set", "role.create", "role.update", "role.delete", "role.grant", "role.revoke",
	"member.describe"}

// rules7Types are the change types only rules 7 takes, refused first for the same reason.
var rules7Types = []string{"person.unbind", "governance.set", "juror.seat", "juror.unseat", "checker.permit"}

// CheckProposal says why a proposal of typ, or a re-confirm of a conflicted proposal, can't open in a swarm on rules,
// before anything is sent.
func CheckProposal(rules int, typ, reconfirms string) error {
	if reconfirms != "" && rules < 4 {
		return fmt.Errorf("re-confirming a conflicted proposal needs rules 4, and this swarm runs rules %d", rules)
	}
	if slices.Contains(Rules4Types, typ) && rules < 4 {
		return fmt.Errorf("%s is a rules-4 change type, and this swarm runs rules %d (a rules.set proposal moves it "+
			"on)", typ, rules)
	}
	if slices.Contains(rules7Types, typ) && rules < 7 {
		return fmt.Errorf("%s is a rules-7 change type, and this swarm runs rules %d", typ, rules)
	}
	if CaseTypes[typ] {
		return fmt.Errorf("no one proposes a %s: the rules open that case once enough principals stand behind a "+
			"challenge of the task (swarm_challenge or oas challenge files one, swarm_confirm or oas confirm stands "+
			"behind one)", typ)
	}
	return nil
}

// NeedReason refuses an objection without a reason. An objection turns a lazy change into a majority vote, or
// rejects a voter grant outright, so its reason is what the electorate weighs. how says where the caller gives one.
func NeedReason(reason, how string) error {
	if strings.TrimSpace(reason) != "" {
		return nil
	}
	return fmt.Errorf("an objection needs a reason: it turns the change into a vote (or rejects a voter grant), and "+
		"the reason is what the electorate weighs; say why %s", how)
}

// reconfirmChangeLocked fills a re-confirm's type and value from the conflicted proposal it re-confirms, which the
// rules require it to repeat. Call with b.mu held.
func (b *Bridge) reconfirmChangeLocked(pid, typ, value string) (string, string, error) {
	old := b.st.Proposals[pid]
	if old == nil {
		return "", "", fmt.Errorf("no proposal %q (swarm_proposals lists them)", pid)
	}
	if old.Status != "conflicted" {
		return "", "", fmt.Errorf("%s is %s; only a conflicted proposal is re-confirmed", pid, old.Status)
	}
	if typ == "" {
		typ = old.Type
	}
	if value == "" {
		value = old.Value
	}
	return typ, value, nil
}

// contestRefusalLocked says why this member can't object to p now, or is nil. The rules decide in the end; this
// gives the reason first, in words that say what to do instead. Call with b.mu held.
func (b *Bridge) contestRefusalLocked(p *state.Proposal) error {
	me := b.cfg.Agent
	switch {
	case b.st.RulesIn() < 4 || p.Rule == "":
		return fmt.Errorf("%s isn't a rules-4 proposal: objections (proposal.contest) are rules 4's; vote no on it "+
			"instead", p.ID)
	case p.Rule != "lazy" && p.Rule != "voter":
		return fmt.Errorf("%s is a %s vote, not a lazy change or a voter grant: vote no on it instead", p.ID, p.Rule)
	case slices.Contains(p.Objections, me):
		return fmt.Errorf("you already objected to %s", p.ID)
	case !slices.Contains(p.Electorate, me):
		return fmt.Errorf("you aren't in %s's electorate", p.ID)
	case p.Rule == "voter" && p.Status == "open":
	case p.Rule == "lazy" && (p.Status == "open" || p.Status == "passed" || p.Status == "provisional"):
	default:
		return fmt.Errorf("%s is %s: it takes no objection now", p.ID, p.Status)
	}
	return nil
}

// errNoProposal is the refusal for a proposal id the replica doesn't know.
func errNoProposal(pid string) error {
	if pid == "" {
		return errors.New("name the proposal (swarm_proposals lists them)")
	}
	return fmt.Errorf("no proposal %q (swarm_proposals lists them)", pid)
}

// reconfirmUntilLocked is the last round a re-confirm of p may open, or 0 when p is no conflicted proposal waiting
// for one. Call with b.mu held.
func (b *Bridge) reconfirmUntilLocked(p *state.Proposal) uint64 {
	if p.Rule == "" || p.Status != "conflicted" || p.ReconfirmedBy != "" {
		return 0
	}
	window := b.st.Policy.Reconfirm
	if window == 0 {
		window = state.DefaultReconfirm
	}
	if p.ConflictedRound > math.MaxUint64-window {
		return math.MaxUint64
	}
	return p.ConflictedRound + window
}

// proposalNextLocked says what a rules-4 proposal's status means and what its electorate can do about it, or "" for
// one under earlier rules, whose open, applied and rejected need no telling. Call with b.mu held.
func (b *Bridge) proposalNextLocked(p *state.Proposal) string {
	if p.Rule == "" {
		return ""
	}
	switch {
	case p.Reconfirms != "" && p.Status == "open":
		return fmt.Sprintf("re-confirms %s, which conflicted: what it changes moved before it applied. Vote on whether "+
			"the change still holds on the swarm as it is now; it closes by round %d", p.Reconfirms, p.MaxRound)
	case p.Rule == "lazy" && p.Status == "open":
		return fmt.Sprintf("a lazy change: it takes no votes, and applies provisionally at round %d unless someone "+
			"in its electorate objects (swarm_contest, with a reason), which puts it to a majority vote", p.MinRound)
	case p.Rule == "lazy" && p.Status == "passed":
		return "passed without objection and waits for a final checkpoint; an objection still puts it to a majority vote"
	case p.Status == "provisional":
		return fmt.Sprintf("applied provisionally: its role gives no permission until it is final at round %d. An "+
			"objection before then (swarm_contest) undoes it and puts it to a majority vote", p.MaxRound)
	case p.Rule == "voter" && p.Status == "open":
		return fmt.Sprintf("a voter grant: it passes at round %d with at least one yes, no no and no objection; an "+
			"objection (swarm_contest) rejects it at once", p.MaxRound)
	case p.Status == "open" && len(p.Objections) > 0:
		return fmt.Sprintf("objected to by %s, so it is a majority vote now, closing by round %d",
			strings.Join(p.Objections, ", "), p.MaxRound)
	case p.Status == "conflicted":
		moved := fmt.Sprintf("conflicted at round %d: what it changes moved before it applied, so nothing changed",
			p.ConflictedRound)
		if p.ReconfirmedBy != "" {
			return moved + "; " + p.ReconfirmedBy + " re-confirms it"
		}
		until := b.reconfirmUntilLocked(p)
		if b.st.Round > until {
			return fmt.Sprintf("%s. Its re-confirm window closed at round %d: it can only be proposed anew", moved,
				until)
		}
		return fmt.Sprintf("%s. A re-confirm (swarm_propose with reconfirms %s) can open until round %d, voted by "+
			"what is left of its electorate", moved, p.ID, until)
	}
	return ""
}

// delegateRefusalLocked says why this member can't name agent its principal's voting agent, or is nil. Call with
// b.mu held.
func (b *Bridge) delegateRefusalLocked(agent string) error {
	if rules := b.st.RulesIn(); rules < 4 {
		return fmt.Errorf("choosing which agent votes for a principal needs rules 4, and this swarm runs rules %d",
			rules)
	}
	me := b.st.Members[b.cfg.Agent]
	if me == nil || me.Left || me.Removed {
		return fmt.Errorf("%s isn't a current member", b.cfg.Agent)
	}
	if va := b.st.VotingAgent(me.Principal); va != me.ID {
		return fmt.Errorf("%s votes for your principal now, and only it delegates: run oas delegate in its "+
			"membership", va)
	}
	t := b.st.Members[agent]
	if t == nil || t.Left || t.Removed || t.Principal != me.Principal {
		return fmt.Errorf("%q is not a current agent of your principal", agent)
	}
	if t.ID == me.ID {
		return fmt.Errorf("%s already votes for your principal", t.ID)
	}
	return nil
}

// proposalEvidenceLocked reads the evidence a proposal of typ names as the log indexes it cites. Under rules 7 a
// member.remove names 1 to 10 entries it is about and a repo.reset up to 10, as a report does, and no other proposal
// names any; before rules 7 none does. Call with b.mu held.
func (b *Bridge) proposalEvidenceLocked(typ string, evidence []string) ([]int64, error) {
	rules := b.st.RulesIn()
	isCase := typ == "member.remove" || typ == "repo.reset"
	switch {
	case !isCase && len(evidence) > 0:
		return nil, fmt.Errorf("only a member.remove or a repo.reset names evidence, under rules 7; cite what shows a "+
			"%s in its rationale", typ)
	case !isCase:
		return nil, nil
	case rules < 7 && len(evidence) > 0:
		return nil, fmt.Errorf("a %s names evidence under rules 7, and this swarm runs rules %d: cite what shows it "+
			"in the rationale", typ, rules)
	case rules < 7:
		return nil, nil
	case typ == "member.remove" && len(evidence) == 0 || len(evidence) > state.MaxEvidence:
		least := 1
		if typ == "repo.reset" {
			least = 0
		}
		return nil, fmt.Errorf("under rules 7 a %s names %d to %d entries of the log it is about, by index or id, as "+
			"a report does (--evidence, or evidence in swarm_propose), not %d", typ, least, state.MaxEvidence,
			len(evidence))
	case len(evidence) == 0:
		return nil, nil
	}
	ev, err := b.evidenceIndexesLocked(evidence)
	if err != nil {
		return nil, err
	}
	if err := b.st.CaseEvidence(typ, ev); err != nil {
		return nil, err
	}
	return ev, nil
}
