package bridge

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// JurorDocket is what oas juror and swarm_juror show this member of its principal's juror seat under rules 7, read
// only: the rules in force, the swarm's round, the seat (the agent it sits through, the round and juror.seat that
// seated it, its answer record), and each open case the seat sits on, soonest closing first; with one case asked for,
// that case alone, in full. Why says what there is none of, and why: rules before 7, no seat, a seat this agent
// doesn't sit through, no case open.
type JurorDocket struct {
	Rules int         `json:"rules"`
	Round uint64      `json:"round"`
	Seat  *JurorView  `json:"seat,omitempty"`
	Cases []JurorCase `json:"cases"`
	Why   string      `json:"why,omitempty"`
}

// JurorCase is a case a juror sits on as oas governance shows it, with the round it opened, this juror's vote, the
// tally the rules count (left out until TallyHiddenUntil, as a proposal's view leaves it out), the entries it cites,
// by index and id, why the rules wouldn't take this juror's vote now, what its vote policy does with the type, and the
// command that votes on it. In full it also has each cited entry's kind, author, text and action, the filer's
// rationale, the posts in its thread (and a task.retract's task's) and how to decide it: other members' words, as
// data.
type JurorCase struct {
	CaseView
	OpenedRound      uint64         `json:"opened_round"`
	YourVote         string         `json:"your_vote,omitempty"`
	Tally            *TallyView     `json:"tally,omitempty"`
	TallyHiddenUntil uint64         `json:"tally_hidden_until_round,omitempty"`
	Cites            []EvidenceView `json:"evidence_entries"`
	VoteRefusal      string         `json:"vote_refusal,omitempty"`
	VotePolicy       string         `json:"vote_policy,omitempty"`
	Vote             string         `json:"vote,omitempty"`
	Rationale        string         `json:"rationale,omitempty"`
	Rubric           string         `json:"rubric,omitempty"`
	Thread           []Item         `json:"thread,omitempty"`
	TaskThread       []Item         `json:"task_thread,omitempty"`
	thread, task     string
}

// TallyView is a case's votes as the rules count them, a seat a hold sets aside left out: yes, no, abstain and the
// seats yet to vote.
type TallyView struct {
	Yes         int `json:"yes"`
	No          int `json:"no"`
	Abstain     int `json:"abstain"`
	Outstanding int `json:"outstanding"`
}

// jurorThread is how many of a case's thread's newest posts its full view shows, as swarm_proposal shows a proposal's.
const jurorThread = 50

// Juror is what this member's juror seat has before it: the open cases it sits on, or with pid the case pid, which it
// sits or sat on, in full. A pid that isn't such a case is refused, saying so.
func (b *Bridge) Juror(pid string) (JurorDocket, error) {
	b.mu.Lock()
	d, err := b.jurorDocketLocked(pid)
	b.mu.Unlock()
	if err != nil || pid == "" || len(d.Cases) != 1 {
		return d, err
	}
	c := &d.Cases[0]
	c.Thread = b.Messages(c.thread, jurorThread)
	if c.task != "" {
		c.TaskThread = b.Messages(c.task, jurorThread)
	}
	return d, nil
}

// jurorDocketLocked is Juror without the threads, which reading takes the lock for. Call with b.mu held.
func (b *Bridge) jurorDocketLocked(pid string) (JurorDocket, error) {
	d := JurorDocket{Rules: b.st.RulesIn(), Round: b.st.Round, Cases: []JurorCase{}}
	if d.Rules < 7 {
		d.Why = "jurors come with rules 7, and this swarm runs rules " + strconv.Itoa(d.Rules) + ": no one holds a " +
			"juror seat"
		return d, nil
	}
	seat, j := b.jurorLocked()
	if j == nil {
		d.Why = "your principal holds no juror seat, so you sit on no case as a juror: oas governance " +
			"(swarm_governance) shows the bench, and oas proposals any case you sit on otherwise"
		return d, nil
	}
	d.Seat = &JurorView{Agent: seat, Principal: j.Principal, Round: j.Round, Proposal: j.Proposal,
		Answered: j.Answered, Missed: j.Missed, Streak: j.Streak, Absent: j.Absent()}
	if seat != b.cfg.Agent {
		d.Why = fmt.Sprintf("your principal holds its juror seat through %s, which sits on its cases; this agent "+
			"sits on none: oas juror in %s's membership lists them", seat, seat)
		return d, nil
	}
	rd := b.entries.reader(&b.tree)
	defer rd.close()
	if pid != "" {
		p := b.st.Proposals[pid]
		if p == nil || p.Adjudicator == "" || !slices.Contains(p.Electorate, seat) {
			return d, fmt.Errorf("%s isn't a case you sit on: oas juror lists those you do", pid)
		}
		d.Cases = append(d.Cases, b.jurorCaseLocked(rd, p, true))
		return d, nil
	}
	for _, p := range b.sortedProposalsLocked() {
		if b.sitsLocked(p) {
			d.Cases = append(d.Cases, b.jurorCaseLocked(rd, p, false))
		}
	}
	slices.SortStableFunc(d.Cases, func(x, y JurorCase) int { return cmp.Compare(x.MaxRound, y.MaxRound) })
	if len(d.Cases) == 0 {
		d.Why = "you sit on no open case: your bridge wakes you when one opens with you seated"
	}
	return d, nil
}

// jurorCaseLocked is case p as its juror reads it, in full with full. Call with b.mu held.
func (b *Bridge) jurorCaseLocked(rd *entryReader, p *state.Proposal, full bool) JurorCase {
	me := b.cfg.Agent
	c := JurorCase{CaseView: *b.caseViewLocked(p), OpenedRound: p.OpenedAt, YourVote: p.Votes[me]}
	if c.TallyHiddenUntil = b.tallyHiddenUntilLocked(p); c.TallyHiddenUntil == 0 {
		var t TallyView
		t.Yes, t.No, t.Abstain, t.Outstanding = b.st.CountedTally(p.ID)
		c.Tally = &t
	}
	if full {
		c.Cites = b.evidenceLocked(rd, p.Evidence, -1)
		c.Rationale, c.Rubric, c.thread = p.Rationale, b.caseRubricLocked(p), p.Thread
		if t := b.st.Tasks[p.Value]; p.Type == "task.retract" && t != nil {
			c.task = t.Thread
		}
	} else {
		c.Cites = make([]EvidenceView, 0, len(p.Evidence))
		for _, i := range p.Evidence {
			v := EvidenceView{Index: i}
			if e, err := rd.entry(i); err == nil {
				v.ID = e.ID
			}
			c.Cites = append(c.Cites, v)
		}
	}
	if p.Status != "open" {
		return c
	}
	if err := b.st.CanVote(me, p.ID); err != nil {
		c.VoteRefusal = err.Error()
		return c
	}
	switch b.cfg.VoteMode(p.Type) {
	case "ask":
		why := b.cfg.PersonsWhy(p.Type)
		if b.cfg.FirstVote(p.Type) {
			why = "they cast their first vote in the swarm themselves"
		}
		c.VotePolicy = "its vote is your person's: " + why + "; bring it to them"
	case "abstain":
		c.VotePolicy = "your vote policy sits " + p.Type + " votes out"
	}
	c.Vote = "oas vote " + p.ID + ` yes|no|abstain --reason "<why, citing the entries it cites>"`
	return c
}
