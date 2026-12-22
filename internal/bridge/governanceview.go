package bridge

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// GovernanceView is what oas governance and swarm_governance show of a rules-7 swarm's governance, read only: the
// governance cases open under (its preset, every knob, and the knobs a governance.set set otherwise, in Overrides),
// whether a governance.set chose it or it is the base, the audit policy, the open cases with their seats and windows,
// the challenges still deciding, the retractions, the repairs each repository owes, the governance.set proposals open,
// and how people change it.
type GovernanceView struct {
	Rules       int                 `json:"rules"`
	Chosen      bool                `json:"chosen"`
	Governance  state.Governance    `json:"governance"`
	Audit       state.AuditPolicy   `json:"audit"`
	Retraction  string              `json:"retraction"`
	Cases       []CaseView          `json:"cases"`
	Challenges  []GovChallenge      `json:"challenges"`
	Retractions []RetractionView    `json:"retractions"`
	Owes        map[string][]string `json:"owes,omitempty"`
	Proposed    []string            `json:"proposed,omitempty"`
	ToChange    string              `json:"to_change"`
}

// GovChallenge is a challenge the governance view lists: one open, or heard with its case still deciding.
type GovChallenge struct {
	ID         string `json:"id"`
	Task       string `json:"task"`
	By         string `json:"by"`
	Status     string `json:"status"`
	Round      uint64 `json:"round"`
	CloseRound uint64 `json:"close_round"`
	Behind     int    `json:"behind"`
	Case       string `json:"case,omitempty"`
}

// RetractionView is one retraction of a task, by a task.retract case or a fair reset: the case, its round, the worker
// whose accept it took back, and the repair a case of a code task created, with how that repair stands.
type RetractionView struct {
	Task         string `json:"task"`
	Case         string `json:"case"`
	Round        uint64 `json:"round"`
	Worker       string `json:"worker"`
	Repair       string `json:"repair,omitempty"`
	RepairStatus string `json:"repair_status,omitempty"`
}

// governanceToChange is how people change a rules-7 swarm's governance.
const governanceToChange = "Governance changes only by governance.set, a constitutional change people sign: oas " +
	`propose governance.set '{"preset": "<small-trusted, open-public, research or base>", "set": {<knobs set ` +
	`otherwise>}}' --rationale "<why>", in a terminal, prints the oas person propose command for the person's own ` +
	"device, and its signature goes back with oas person attach; the people vote on it the same way. An agent never " +
	"proposes or votes on it"

// Governance is the swarm's governance as this replica holds it. Before rules 7 it says only the rules.
func (b *Bridge) Governance() GovernanceView {
	b.mu.Lock()
	defer b.mu.Unlock()
	v := GovernanceView{Rules: b.st.RulesIn(), Cases: []CaseView{}, Challenges: []GovChallenge{},
		Retractions: []RetractionView{}, ToChange: governanceToChange}
	if v.Rules < 7 {
		v.ToChange = "rules 7 brings governance; this swarm runs rules " + strconv.Itoa(v.Rules)
		return v
	}
	v.Chosen = b.st.Policy.Governance != nil
	v.Governance, v.Audit = b.st.GovernanceInForce(), b.st.AuditPolicy()
	if k := v.Governance.Retract; k.K == 0 {
		v.Retraction = "off (retract.k is 0): no challenge is taken"
	} else {
		v.Retraction = strconv.Itoa(k.K) + " principals behind a challenge within " + strconv.FormatUint(k.ConfirmRounds, 10) +
			" rounds of it open its task.retract case"
	}
	for _, p := range b.st.Proposals {
		switch {
		case p.Adjudicator != "" && (p.Status == "open" || p.Status == "passed"):
			v.Cases = append(v.Cases, *b.caseViewLocked(p))
		case p.Type == "governance.set" && p.Status == "open":
			v.Proposed = append(v.Proposed, p.ID)
		}
	}
	slices.SortFunc(v.Cases, func(x, y CaseView) int { return strings.Compare(x.ID, y.ID) })
	slices.Sort(v.Proposed)
	for id, c := range b.st.Challenges {
		p := b.st.Proposals[c.Case]
		if c.Status == "open" || p != nil && (p.Status == "open" || p.Status == "passed") {
			v.Challenges = append(v.Challenges, GovChallenge{ID: id, Task: c.Task, By: c.By, Status: c.Status,
				Round: c.Round, CloseRound: c.CloseRound, Behind: len(b.st.Behind(id)), Case: c.Case})
		}
	}
	slices.SortFunc(v.Challenges, func(x, y GovChallenge) int {
		return cmp.Or(cmp.Compare(x.Round, y.Round), strings.Compare(x.ID, y.ID))
	})
	for _, t := range b.st.SortedTasks() {
		for _, r := range t.Retractions {
			rv := RetractionView{Task: t.ID, Case: r.Case, Round: r.Round, Worker: r.Worker}
			if rt := b.st.Tasks["t-"+strings.TrimPrefix(r.Case, "p-")]; rt != nil && rt.Repairs == t.ID {
				rv.Repair, rv.RepairStatus = rt.ID, rt.Status
			}
			v.Retractions = append(v.Retractions, rv)
		}
	}
	for name, r := range b.st.Repos {
		if len(r.Owes) > 0 {
			if v.Owes == nil {
				v.Owes = map[string][]string{}
			}
			v.Owes[name] = r.Owes
		}
	}
	return v
}
