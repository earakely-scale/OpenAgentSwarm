package bridge

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// GovernanceView is what oas governance and swarm_governance show of a rules-7 swarm's governance, read only: the
// governance cases open under (its preset, every knob, and the knobs a governance.set set otherwise, in Overrides),
// whether a governance.set chose it or it is the base, the audit policy, the open cases with their seats and windows,
// the challenges still deciding, the retractions, the repairs each repository owes, the governance.set proposals open,
// the bench with each juror's answer record and why it needs its people (JURORS), the holds, the refilings the cap
// counts, the auditors with their records and the audits drawn and answered, the checker floor with its permits, the
// federation floor with the children it holds and the parent's, and how people change it.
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
	Bench       []JurorView         `json:"bench,omitempty"`
	JurorsShort string              `json:"jurors_short,omitempty"`
	Holds       []HoldView          `json:"holds,omitempty"`
	Filings     []FilingView        `json:"filings,omitempty"`
	// Auditors are rules 7's auditors, Audits the audits drawn and unanswered, soonest due first, and AuditResults
	// the newest audits answered or lapsed, as the tasks keep them (auditors7.go).
	Auditors     []AuditorView `json:"auditors,omitempty"`
	Audits       []AuditView   `json:"audits,omitempty"`
	AuditResults []AuditView   `json:"audit_results,omitempty"`
	// Floor is the checker floor, each repository's protected paths; Permits the checker.permit grants that have
	// applied, by repository, each waiting for its task's next accept; and Permitting the checker.permit proposals
	// open (floor7.go).
	Floor      map[string][]string       `json:"floor,omitempty"`
	Permits    map[string][]state.Permit `json:"permits,omitempty"`
	Permitting []PermitView              `json:"permitting,omitempty"`
	// Federation is the federation floor: this swarm's, with the children it holds, and its parent's as the parent's
	// record of this swarm showed it (fedfloor7.go).
	Federation *FederationView `json:"federation,omitempty"`
	ToChange   string          `json:"to_change"`
}

// JurorView is a seated juror: its agent and principal, the round and juror.seat that seated it, the cases it voted on
// and those that closed without its vote, how many of those in a row since its last vote, and whether that makes it
// absent.
type JurorView struct {
	Agent     string `json:"agent"`
	Principal string `json:"principal"`
	Round     uint64 `json:"round"`
	Proposal  string `json:"proposal"`
	Answered  int    `json:"answered"`
	Missed    int    `json:"missed"`
	Streak    int    `json:"streak"`
	Absent    bool   `json:"absent,omitempty"`
}

// HoldView is a held principal: the removal case that holds it, whose subject is Member, and the round it began.
type HoldView struct {
	Principal string `json:"principal"`
	Case      string `json:"case"`
	Member    string `json:"member,omitempty"`
	Round     uint64 `json:"round"`
}

// FilingView is a case type and subject a dismissal made refilings of until Until: the refilings counted against the
// cap's Max since, the dismissal's round and entry (a refiling cites an entry logged after it), and the cap's refusal
// of one now, in the rules' words.
type FilingView struct {
	Type        string `json:"type"`
	Subject     string `json:"subject"`
	Count       int    `json:"count"`
	Max         int    `json:"max"`
	SinceRound  uint64 `json:"since_round"`
	ClosedEntry int64  `json:"closed_entry"`
	Until       uint64 `json:"until_round"`
	Refused     string `json:"refused,omitempty"`
}

// PanelView is a case's panel: its seats, each one's member in seat order ("" for none) once drawn, the round of its
// first draw and the window after which a seat whose member hasn't voted is drawn again (both 0 until a tick fixes
// them), the next draw's round (0 for none due), how many candidates it draws from, and the members passed over.
type PanelView struct {
	Seats      int      `json:"seats"`
	Drawn      []string `json:"drawn,omitempty"`
	Round      uint64   `json:"round,omitempty"`
	Window     uint64   `json:"window_rounds,omitempty"`
	NextDraw   uint64   `json:"next_draw_round,omitempty"`
	Candidates int      `json:"candidates,omitempty"`
	Passed     []string `json:"passed,omitempty"`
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
	"proposes or votes on it. Its protected knob is the checker floor, each repository's paths no agent's accept " +
	`changes; a checker.permit '{"repo": "<repository>", "task": "<task>"}', proposed and decided the same way, lets ` +
	"that task's next accept change them, sent by a person from a terminal. Its federation floor (set.floor: " +
	`{"jurors": <3 to 15>, "audit_rate_permille": …, "auditors_permille": …, "protected": {"<repository>": [<paths>]}}) ` +
	"is the least governance a child keeps for this swarm to cite its work or delegate to it"

// Governance is the swarm's governance as this replica holds it. Before rules 7 it says only the rules.
func (b *Bridge) Governance() GovernanceView {
	b.mu.Lock()
	defer b.mu.Unlock()
	v := GovernanceView{Rules: b.st.RulesIn(), Cases: []CaseView{}, Challenges: []GovChallenge{},
		Retractions: []RetractionView{}, ToChange: governanceToChange, Federation: b.federationViewLocked()}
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
	b.benchViewLocked(&v)
	b.auditorsViewLocked(&v)
	b.floorViewLocked(&v)
	return v
}

// benchViewLocked adds the bench, the holds and the refilings to v. Call with b.mu held.
func (b *Bridge) benchViewLocked(v *GovernanceView) {
	for _, a := range slices.Sorted(maps.Keys(b.st.Jurors)) {
		j := b.st.Jurors[a]
		v.Bench = append(v.Bench, JurorView{Agent: a, Principal: j.Principal, Round: j.Round, Proposal: j.Proposal,
			Answered: j.Answered, Missed: j.Missed, Streak: j.Streak, Absent: j.Absent()})
	}
	v.JurorsShort = JurorsShort(b.st)
	for _, pr := range slices.Sorted(maps.Keys(b.st.Holds)) {
		h := b.st.Holds[pr]
		hv := HoldView{Principal: pr, Case: h.Case, Round: h.Round}
		if p := b.st.Proposals[h.Case]; p != nil {
			hv.Member = p.Value
		}
		v.Holds = append(v.Holds, hv)
	}
	r := v.Governance.Refile
	for _, key := range slices.Sorted(maps.Keys(b.st.Filings)) {
		until, refused, ok := b.st.Refiling(key)
		if !ok || r == nil {
			continue
		}
		f := b.st.Filings[key]
		typ, subject, _ := strings.Cut(key, "/")
		fv := FilingView{Type: typ, Subject: subject, Count: f.Count, Max: r.Max, SinceRound: f.SinceRound,
			ClosedEntry: f.ClosedEntry, Until: until}
		if refused != nil {
			fv.Refused = refused.Error()
		}
		v.Filings = append(v.Filings, fv)
	}
}

// panelViewLocked is case p's panel as a PanelView, or nil for a case without one. Call with b.mu held.
func (b *Bridge) panelViewLocked(p *state.Proposal) *PanelView {
	c := p.Panel
	if c == nil {
		return nil
	}
	v := &PanelView{Seats: c.Seats, Drawn: c.Drawn, Round: c.Round, Window: c.Window, Candidates: len(c.Candidates),
		Passed: c.Passed}
	v.NextDraw, _ = b.st.PanelDraw(p.ID)
	return v
}
