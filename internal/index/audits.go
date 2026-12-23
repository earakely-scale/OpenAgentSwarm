package index

import (
	"cmp"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// Rules 7's auditors (docs/protocol.md, "Auditors (rules 7)"): members holding, finally, a role whose permissions
// include audit, drawn for accepted tasks at governance.auditors.permille, each to answer task.audit pass or fail before
// its close round. An auditor's principal claims and submits nothing while it holds the role. A lapse counts in the
// principal's record as missed unless the principal was held or a juror's then; the state keeps only that it lapsed,
// so the index's replay tells the two apart.

// Auditing is a rules-7 swarm's auditors and the audits drawn to them and not yet answered.
type Auditing struct {
	Auditors []Auditor `json:"auditors"`
	// Open are the audits drawn and not yet answered or lapsed, the soonest due first.
	Open []OpenAudit `json:"open,omitempty"`
	// Short is "none" while auditors.permille is above 0 and no member holds a role with audit, so no accept is
	// audited.
	Short string `json:"short,omitempty"`
}

// Auditor is an agent holding, finally, a role with audit, and its principal's record of audits.
type Auditor struct {
	Member    string `json:"member"`
	Role      string `json:"role"`
	Principal string `json:"principal"`
	Answered  uint64 `json:"answered"`
	Missed    uint64 `json:"missed"`
	// Unable is "held" or "juror" while its principal can't audit, so no audit is drawn to it.
	Unable string `json:"unable,omitempty"`
}

// OpenAudit is an audit drawn and waiting for its auditor's answer.
type OpenAudit struct {
	Task    string `json:"task"`
	Title   string `json:"title"`
	Auditor string `json:"auditor"`
	Due     string `json:"due"`
}

// Audit is an accepted task's rules-7 audit.
type Audit struct {
	// Accept is the log index of the accept it audits.
	Accept int64 `json:"accept"`
	// Status is waiting (for its draw), open, pass, fail or lapsed.
	Status string `json:"status"`
	// DrawAt is when the tick that draws it is due, once a tick has fixed it; a draw may also find it not audited.
	DrawAt  string `json:"draw_at,omitempty"`
	Auditor string `json:"auditor,omitempty"`
	Due     string `json:"due,omitempty"`
	// Answer is the auditor's task.audit, for a pass or a fail.
	Answer *AuditAnswer `json:"answer,omitempty"`
	// Challenge is the challenge a fail opened; "" when none could open.
	Challenge string `json:"challenge,omitempty"`
	// Missed, for a lapse, says whether it counted in its auditor's principal's record as missed: false when that
	// principal was held or a juror's then. Absent until the index's replay of the log reaches the lapse.
	Missed *bool `json:"missed,omitempty"`
}

// AuditAnswer is an auditor's task.audit.
type AuditAnswer struct {
	Entry    int64   `json:"entry"`
	At       string  `json:"at,omitempty"`
	Evidence []int64 `json:"evidence,omitempty"`
	// Check is the re-run of the step's own check the answer cites first, posted by the auditor's bridge as an
	// audit.check: its entry and exit.
	Check *AuditCheck `json:"check,omitempty"`
}

// AuditCheck is an audit.check entry.
type AuditCheck struct {
	Entry int64 `json:"entry"`
	Exit  int   `json:"exit"`
}

// auditingOf is st's auditors under rules 7 while audits are on or any member audits, else nil.
func auditingOf(st *state.State) *Auditing {
	if st.RulesIn() < 7 {
		return nil
	}
	on := st.GovernanceInForce().Auditors.Permille > 0
	agents := st.Auditors()
	if !on && len(agents) == 0 {
		return nil
	}
	v := &Auditing{Auditors: []Auditor{}}
	for _, a := range agents {
		pr := st.Members[a].Principal // the key the rules keep its record and its hold by
		r := st.Record(pr)
		row := Auditor{Member: a, Role: st.AuditorRole(a), Principal: pr, Answered: r.Audits, Missed: r.AuditsMissed}
		if st.Holds[pr] != nil {
			row.Unable = "held"
		} else if j, _ := st.JurorOf(pr); j != "" {
			row.Unable = "juror"
		}
		v.Auditors = append(v.Auditors, row)
	}
	if on && len(agents) == 0 {
		v.Short = "none"
	}
	for _, t := range st.Tasks {
		if au := t.Audit; au.Open() {
			v.Open = append(v.Open, OpenAudit{Task: t.ID, Title: clip(t.Title, 200), Auditor: au.Auditor,
				Due: roundTime(au.CloseRound)})
		}
	}
	slices.SortFunc(v.Open, func(x, y OpenAudit) int {
		return cmp.Or(cmp.Compare(st.Tasks[x.Task].Audit.CloseRound, st.Tasks[y.Task].Audit.CloseRound),
			strings.Compare(x.Task, y.Task))
	})
	return v
}

// auditorOf is the agent of member's principal holding, finally, a role with audit, member itself or another, and
// the role; "" for none.
func auditorOf(st *state.State, member string) (agent, role string) {
	if st.RulesIn() < 7 {
		return "", ""
	}
	role, agent = st.AuditRole(principalOf(st, member))
	return agent, role
}

// auditOf is tk's audit, its answer read from the log thread holds (the task's posts) and b, or nil.
func auditOf(tk *state.Task, thread []Post, b *bridge.Bridge, l *threadLog) *Audit {
	au := tk.Audit
	if au == nil {
		return nil
	}
	v := &Audit{Accept: au.Entry, Auditor: au.Auditor, Challenge: au.Challenge}
	switch {
	case au.Auditor == "":
		v.Status = "waiting"
		if au.Round > 0 {
			v.DrawAt = roundTime(au.Round)
		}
		return v
	case au.Result == "":
		v.Status = "open"
	default:
		v.Status = au.Result
	}
	v.Due = roundTime(au.CloseRound)
	if v.Status != "pass" && v.Status != "fail" {
		return v
	}
	for i := len(thread) - 1; i >= 0; i-- {
		if p := thread[i]; p.Kind == "task.audit" && p.Actor == au.Auditor && p.Index > au.Entry {
			v.Answer = &AuditAnswer{Entry: p.Index, At: l.timeAt(p.Index)}
			break
		}
	}
	if v.Answer == nil || b == nil {
		return v
	}
	var f struct {
		Evidence []int64 `json:"evidence"`
	}
	if actionAt(b, v.Answer.Entry, "task.audit", &f) {
		v.Answer.Evidence = f.Evidence
	}
	var c struct {
		Task string `json:"task"`
		Exit int    `json:"exit"`
	}
	if len(f.Evidence) > 0 && actionAt(b, f.Evidence[0], "audit.check", &c) && c.Task == tk.ID {
		v.Answer.Check = &AuditCheck{Entry: f.Evidence[0], Exit: c.Exit}
	}
	return v
}

// actionAt decodes into v the action of b's log entry at index, when it is one of kind the rules took.
func actionAt(b *bridge.Bridge, index int64, kind string, v any) bool {
	es := b.Entries(index, 1)
	if len(es) != 1 || es[0].Refused {
		return false
	}
	var m proto.Message
	if json.Unmarshal(es[0].Raw, &m) != nil {
		return false
	}
	a, ok := m.Action()
	return ok && a.Kind == kind && a.Decode(v) == nil
}

// auditKey names an audit across its task's accepts: an accept dropped and made again is audited anew.
func auditKey(task string, accept int64) string { return task + "\x00" + strconv.FormatInt(accept, 10) }

// lapses notes the audits a rules-7 tick just lapsed, and whether each counted as missed: its auditor's principal's
// audits_missed moved at the tick. The tick excuses a principal's lapses all together or none of them, by its state
// then. Call before missedNow, at every tick.
func (a *govAcc) lapses(st *state.State) {
	if st.RulesIn() < 7 {
		return
	}
	type lapse struct{ key, principal string }
	var due []lapse
	for _, t := range st.Tasks {
		au := t.Audit
		if au == nil || au.Result != "lapsed" {
			continue
		}
		key := auditKey(t.ID, au.Entry)
		if _, seen := a.lapsed[key]; seen {
			continue
		}
		pr := ""
		if m := st.Members[au.Auditor]; m != nil {
			pr = m.Principal
		}
		due = append(due, lapse{key, pr})
	}
	for _, l := range due {
		a.lapsed[l.key] = st.Record(l.principal).AuditsMissed != a.missed[l.principal]
	}
	for _, l := range due {
		a.missed[l.principal] = st.Record(l.principal).AuditsMissed
	}
}

// missedNow keeps, for each principal an audit lapsed to, its audits_missed after the entry just applied: what the
// next lapse is measured against.
func (a *govAcc) missedNow(st *state.State) {
	for pr := range a.missed {
		a.missed[pr] = st.Record(pr).AuditsMissed
	}
}

// addLapse says, from the replay, whether a's lapse counted as missed, when the replay has read that far.
func (x *Index) addLapse(id, key string, a *Audit) {
	g := x.peopleReplay(id, peopleBudget)
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.acc == nil {
		return
	}
	if missed, ok := g.acc.lapsed[key]; ok {
		a.Missed = &missed
	}
}
