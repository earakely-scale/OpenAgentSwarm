package index

import (
	"slices"
	"sort"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// Rules 7's challenges, cases and retractions as the swarm's state holds them (docs/protocol.md, "Challenges and
// task.retract (rules 7)" and "Jurors and cases (rules 7)"): a member challenges an accepted task, principals confirm,
// and at the governance's retract.k a task.retract case opens, which only its seats decide.

// MaxChallenges bounds the challenges a swarm view lists, the newest kept.
const MaxChallenges = 100

// Challenge is a rules-7 challenge of an accepted task.
type Challenge struct {
	ID            string                  `json:"id"`
	Task          string                  `json:"task"`
	By            string                  `json:"by"`
	Evidence      []int64                 `json:"evidence"`
	Opened        string                  `json:"opened,omitempty"`
	Closes        string                  `json:"closes,omitempty"`
	Confirmations []ChallengeConfirmation `json:"confirmations,omitempty"`
	Behind        int                     `json:"behind"`
	Status        string                  `json:"status"`
	Case          string                  `json:"case,omitempty"`
}

// ChallengeConfirmation is one member's task.confirm of a challenge.
type ChallengeConfirmation struct {
	By       string  `json:"by"`
	Evidence []int64 `json:"evidence,omitempty"`
	At       string  `json:"at,omitempty"`
}

// Case is what rules 7 adds to a proposal that is a case: a member's removal, a task's retraction or a repository's
// reset, seated by the swarm's governance.
type Case struct {
	Adjudicator string     `json:"adjudicator"`
	Parties     []string   `json:"parties,omitempty"`
	Evidence    []int64    `json:"evidence,omitempty"`
	Challenge   string     `json:"challenge,omitempty"`
	Unheard     bool       `json:"unheard,omitempty"`
	Recused     []string   `json:"recused,omitempty"`
	ShortBench  bool       `json:"short_bench,omitempty"`
	Panel       *CasePanel `json:"panel,omitempty"`
}

// CasePanel is a case's panel.
type CasePanel struct {
	Seats         int      `json:"seats"`
	Drawn         []string `json:"drawn,omitempty"`
	Passed        []string `json:"passed,omitempty"`
	DrawnAt       string   `json:"drawn_at,omitempty"`
	RedrawSeconds uint64   `json:"redraw_seconds,omitempty"`
}

// Retraction is an applied retraction of a task.
type Retraction struct {
	Case       string `json:"case"`
	At         string `json:"at,omitempty"`
	Worker     string `json:"worker"`
	Submission int64  `json:"submission"`
}

// Replay is a step a fair reset sent back to its worker to rebase, whose credit stands meanwhile.
type Replay struct {
	Worker string `json:"worker"`
	Until  string `json:"until,omitempty"`
}

// challengeView is challenge c, id id, as the index serves it.
func challengeView(st *state.State, id string, c *state.Challenge) Challenge {
	v := Challenge{ID: id, Task: c.Task, By: c.By, Evidence: slices.Clone(c.Evidence), Opened: roundTime(c.Round),
		Closes: roundTime(c.CloseRound), Status: c.Status, Case: c.Case}
	behind := map[string]bool{principalOf(st, c.By): true}
	for _, f := range c.Confirmations {
		v.Confirmations = append(v.Confirmations, ChallengeConfirmation{By: f.By, Evidence: slices.Clone(f.Evidence),
			At: roundTime(f.Round)})
		behind[principalOf(st, f.By)] = true
	}
	v.Behind = len(behind)
	return v
}

// principalOf is member's principal, or the member itself when the state names none.
func principalOf(st *state.State, member string) string {
	if m := st.Members[member]; m != nil && m.Principal != "" {
		return m.Principal
	}
	return member
}

// challengesOf are st's challenges, newest first, of task alone unless it is empty, at most limit of them.
func challengesOf(st *state.State, task string, limit int) []Challenge {
	ids := make([]string, 0, len(st.Challenges))
	for id, c := range st.Challenges {
		if task == "" || c.Task == task {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := st.Challenges[ids[i]], st.Challenges[ids[j]]
		if a.Round != b.Round {
			return a.Round > b.Round
		}
		return ids[i] < ids[j]
	})
	var out []Challenge
	for _, id := range ids[:min(len(ids), limit)] {
		out = append(out, challengeView(st, id, st.Challenges[id]))
	}
	return out
}

// heardBy maps each case a challenge opened to that challenge.
func heardBy(st *state.State) map[string]string {
	m := map[string]string{}
	for id, c := range st.Challenges {
		if c.Case != "" {
			m[c.Case] = id
		}
	}
	return m
}

// caseOf is proposal p's case, or nil when it isn't one.
func caseOf(p *state.Proposal, heard map[string]string) *Case {
	if p.Adjudicator == "" {
		return nil
	}
	c := &Case{Adjudicator: p.Adjudicator, Parties: slices.Clone(p.Parties), Evidence: slices.Clone(p.Evidence),
		Challenge: heard[p.ID], Unheard: p.Unheard, Recused: slices.Clone(p.Recused), ShortBench: p.ShortBench}
	if pn := p.Panel; pn != nil {
		c.Panel = &CasePanel{Seats: pn.Seats, Drawn: slices.Clone(pn.Drawn), Passed: slices.Clone(pn.Passed),
			DrawnAt: roundTime(pn.Round), RedrawSeconds: pn.Window * proto.DrandPeriod}
	}
	return c
}

// retractionsOf are task tk's applied retractions, oldest first.
func retractionsOf(tk *state.Task) []Retraction {
	var out []Retraction
	for _, r := range tk.Retractions {
		out = append(out, Retraction{Case: r.Case, At: roundTime(r.Round), Worker: r.Worker, Submission: r.Submission})
	}
	return out
}
