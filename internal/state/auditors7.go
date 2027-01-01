package state

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// Rules 7's auditors (docs/governance/rules7.md, "Audits and auditors"): members holding, finally, a role whose
// permissions include audit. An auditor's principal claims and submits nothing while it holds the role, so
// a principal with work in flight isn't made one, and gives the role up alone whenever it wants to work again. While policy.governance's auditors.permille is above 0, each accept a
// candidate could audit is drawn for at a tick: audited at a rate of permille, by one candidate, who answers with
// task.audit before the audit's close_round. A pass ends the audit; a fail opens the challenge the auditor could open,
// which still needs the adjudicator. The auditor's principal's record counts its answers and its lapses.

// TaskAudit is tasks/<id>'s audit of its accept (rules 7): the accept's log index, the round whose tick draws it once a
// tick has fixed it, then the auditor drawn and the round its answer is due before, and at the end its result (pass,
// fail or lapsed) and the challenge a fail opened. It is replaced, never changed in place, and dropped with the accept.
type TaskAudit struct {
	Entry      int64  `json:"entry"`
	Round      uint64 `json:"round,omitempty"`
	Auditor    string `json:"auditor,omitempty"`
	CloseRound uint64 `json:"close_round,omitempty"`
	Result     string `json:"result,omitempty"`
	Challenge  string `json:"challenge,omitempty"`
}

// waits says whether audit a is still to be drawn.
func (a *TaskAudit) waits() bool { return a != nil && a.Auditor == "" }

// open says whether audit a is drawn and not yet answered or lapsed.
func (a *TaskAudit) open() bool { return a != nil && a.Auditor != "" && a.Result == "" }

// auditors are the current agents holding, finally, a role whose permissions include audit, sorted: rules 7's
// auditors.
func (s *State) auditors() []string {
	if s.RulesIn() < 7 {
		return nil
	}
	var out []string
	for _, r := range s.Roles { // sorted below
		if !slices.Contains(r.Permissions, auditPermission) {
			continue
		}
		for _, h := range r.Holders {
			m, p := s.Members[h.Member], s.Proposals[h.Proposal]
			if m != nil && !m.Left && !m.Removed && p != nil && p.Status == "applied" {
				out = append(out, h.Member)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// auditRole is the first role, by name, that makes principal an auditor, and the agent of it holding the role, in
// the role's order; "" for none.
func (s *State) auditRole(principal string) (role, agent string) {
	if s.RulesIn() < 7 {
		return "", ""
	}
	for _, name := range slices.Sorted(maps.Keys(s.Roles)) {
		r := s.Roles[name]
		if !slices.Contains(r.Permissions, auditPermission) {
			continue
		}
		for _, h := range r.Holders {
			m, p := s.Members[h.Member], s.Proposals[h.Proposal]
			if m != nil && !m.Left && !m.Removed && m.Principal == principal && p != nil && p.Status == "applied" {
				return name, h.Member
			}
		}
	}
	return "", ""
}

// isAuditor says whether principal is an auditor's: one of its current agents holds, finally, a role with audit.
func (s *State) isAuditor(principal string) bool {
	role, _ := s.auditRole(principal)
	return role != ""
}

// auditorError says why mem, an auditor's principal's agent, doesn't send kind.
func auditorError(mem *Member, role, agent, kind string) error {
	return fmt.Errorf("%s holds role %s, which audits, through %s, so its agents send no %s: an auditor's principal "+
		"neither claims nor submits while it holds the role", mem.Principal, role, agent, kind)
}

// auditCandidates are the auditors who may audit t's accept, sorted: of each principal its first auditor agent, of no
// party to t (its worker's or an accepting reviewer's principal), not held and not a juror's.
func (s *State) auditCandidates(t *Task) []string {
	parties := s.taskParties(t)
	seen := map[string]bool{}
	var out []string
	for _, a := range s.auditors() {
		pr := s.Members[a].Principal
		if seen[pr] {
			continue
		}
		seen[pr] = true
		if !slices.Contains(parties, pr) && !s.held(pr) && !s.juror(pr) {
			out = append(out, a)
		}
	}
	return out
}

// startAudit marks the accept decide just made of t for an audit draw: under rules 7, while auditors.permille is
// above 0 and a candidate could audit it, so a swarm without auditors schedules no draw. The accept is the entry
// being applied. Call after touchTask.
func (s *State) startAudit(t *Task) {
	t.Audit = nil
	if s.RulesIn() < 7 || s.governance().Auditors.Permille == 0 || len(s.auditCandidates(t)) == 0 {
		return
	}
	t.Audit = &TaskAudit{Entry: s.Entries}
}

// scheduleAudits fixes the draw round of every audit waiting for one, from the round a rules-7 tick that made no draw
// just moved to: policy.review's delay_rounds on. As a review draw's and a panel's, it waits for a tick, since the
// swarm's round is only as recent as its last one, and a tick at a draw round may come long after drand published it.
func (s *State) scheduleAudits() {
	if s.RulesIn() < 7 {
		return
	}
	delay, _, _ := s.reviewPolicy()
	for _, t := range s.Tasks { // each audit's schedule depends only on itself and the round
		if a := t.Audit; !a.waits() || a.Round != 0 {
			continue
		}
		s.touchTask(t)
		na := *t.Audit
		na.Round = satAdd(s.Round, delay)
		t.Audit = &na
		s.audits = append(s.audits, t.ID)
	}
	slices.Sort(s.audits)
}

// NextAuditDraw is the earliest round at which an accept's audit is still to be drawn, and the task (the least id of
// those due then); 0 and "" when none is. Under rules 7 no tick may pass it.
func (s *State) NextAuditDraw() (round uint64, task string) {
	if s.RulesIn() < 7 {
		return 0, ""
	}
	for _, t := range s.Tasks {
		a := t.Audit
		if !a.waits() || a.Round == 0 {
			continue
		}
		if task == "" || a.Round < round || (a.Round == round && t.ID < task) {
			round, task = a.Round, t.ID
		}
	}
	return round, task
}

// checkAuditTick refuses a rules-7 tick to round that passes a round at which an audit is still to be drawn, and one
// at such a round whose signature gives no randomness.
func (s *State) checkAuditTick(round uint64, sig string) error {
	next, task := s.NextAuditDraw()
	if task == "" || round < next {
		return nil
	}
	if round > next {
		return fmt.Errorf("tick round %d passes round %d, at which task %s's audit is drawn: the host ticks at round "+
			"%d first", round, next, task, next)
	}
	if _, err := TickRandomness(sig); err != nil {
		return fmt.Errorf("the tick at round %d draws an audit: %w", round, err)
	}
	return nil
}

// drawAudits makes every audit draw due at the round a rules-7 tick just moved to, from its signature's randomness,
// under the auditors in force, and says whether it made any. An accept the coin passes, or that no candidate is left
// for, isn't audited.
func (s *State) drawAudits(sig string) bool {
	if s.RulesIn() < 7 {
		return false
	}
	var due []*Task
	for _, t := range s.Tasks {
		if a := t.Audit; a.waits() && a.Round != 0 && a.Round <= s.Round {
			due = append(due, t)
		}
	}
	// Each draw depends only on its task, so the order doesn't matter; checkAuditTick checked the signature.
	slices.SortFunc(due, func(a, b *Task) int { return strings.Compare(a.ID, b.ID) })
	rnd, _ := TickRandomness(sig)
	for _, t := range due {
		s.drawAudit(t, rnd, t.Audit.Round)
	}
	return len(due) > 0
}

// drawAudit draws t's audit from its round's randomness; the auditor's time counts from the round from.
func (s *State) drawAudit(t *Task, rnd [32]byte, from uint64) {
	g := s.governance().Auditors
	s.touchTask(t)
	a := *t.Audit
	cands := s.auditCandidates(t)
	if len(cands) == 0 || PostAuditCoin(rnd, t.ID, a.Entry) >= g.Permille {
		t.Audit = nil
		return
	}
	a.Auditor, a.CloseRound = DrawAuditor(rnd, t.ID, a.Entry, cands), satAdd(from, g.WindowRounds)
	t.Audit = &a
}

// PostAuditCoin is the coin of a rules-7 post-accept audit: the SHA-256 of
//
//	"oas-post-audit-7\n" + hex(randomness) + "\n" + task + "\n" + decimal(entry)
//
// read as a big-endian integer modulo 1000, entry being the accept's log index. The accept is audited when it is below
// auditors.permille.
func PostAuditCoin(randomness [32]byte, task string, entry int64) uint64 {
	h := sha256.Sum256([]byte("oas-post-audit-7\n" + hex.EncodeToString(randomness[:]) + "\n" + task + "\n" +
		strconv.FormatInt(entry, 10)))
	return modBytes(h[:], 1000)
}

// DrawAuditor is the auditor of task's accept at entry from a round's randomness: of the candidates, sorted, the one
// at the SHA-256 of
//
//	"oas-auditor-7\n" + hex(randomness) + "\n" + task + "\n" + decimal(entry)
//
// read as a big-endian integer modulo their number, each weighing the same. It is "" when there is none.
func DrawAuditor(randomness [32]byte, task string, entry int64, candidates []string) string {
	if len(candidates) == 0 {
		return ""
	}
	h := sha256.Sum256([]byte("oas-auditor-7\n" + hex.EncodeToString(randomness[:]) + "\n" + task + "\n" +
		strconv.FormatInt(entry, 10)))
	return candidates[modBytes(h[:], uint64(len(candidates)))]
}

// audit is task.audit under rules 7: the drawn auditor's answer to a task's open audit, before its close_round, whose
// tick lapses it (lapseAudits), so an open audit is one still in time. A pass ends the audit. A fail ends it too, and
// opens the challenge task.challenge from the auditor with its evidence would open, the auditor its challenger and the
// first of retract.k; when that challenge can't open (retraction off, the task not challengeable, the auditor's
// filings at their cap, a refiling refused), the fail stands alone. Either way the auditor's principal's record gains
// an audit. It returns the task and the challenge a fail opened.
func (s *State) audit(index int64, id string, mem *Member, act proto.Action) (string, string, error) {
	var a struct {
		Task     string  `json:"task"`
		Result   string  `json:"result"`
		Evidence []int64 `json:"evidence"`
	}
	if err := s.read(act, &a); err != nil {
		return "", "", err
	}
	least := 0
	switch a.Result {
	case "pass":
	case "fail":
		least = 1
	default:
		return a.Task, "", fmt.Errorf("an audit's result is pass or fail, not %q", a.Result)
	}
	if err := s.checkEvidence(a.Evidence, index, least); err != nil {
		return a.Task, "", err
	}
	t := s.Tasks[a.Task]
	if t == nil {
		return "", "", fmt.Errorf("no task %q", a.Task)
	}
	au := t.Audit
	switch {
	case !au.open():
		return t.ID, "", fmt.Errorf("task %s has no open audit", t.ID)
	case au.Auditor != mem.ID:
		return t.ID, "", fmt.Errorf("task %s's audit was drawn to %s, not %s", t.ID, au.Auditor, mem.ID)
	}
	cid := ""
	if a.Result == "fail" {
		if _, c, err := s.fileChallenge(index, id, mem, t.ID, a.Evidence); err == nil {
			cid = c
		}
	}
	s.touchTask(t)
	na := *au
	na.Result, na.Challenge = a.Result, cid
	t.Audit = &na
	r := s.Record(mem.Principal)
	r.Audits++
	s.setRecord(mem.Principal, r)
	return t.ID, cid, nil
}

// lapseAudits lapses, at a rules-7 tick, every open audit whose close_round the swarm's round has reached: its
// auditor's principal's record gains audits_missed, unless that principal is held or a juror's now and so couldn't
// answer it.
func (s *State) lapseAudits() {
	var due []*Task
	for _, t := range s.Tasks {
		if a := t.Audit; a.open() && s.reached(a.CloseRound) {
			due = append(due, t)
		}
	}
	slices.SortFunc(due, func(a, b *Task) int { return strings.Compare(a.ID, b.ID) })
	for _, t := range due {
		s.touchTask(t)
		a := *t.Audit
		a.Result = "lapsed"
		t.Audit = &a
		if pr := s.Members[a.Auditor].Principal; !s.held(pr) && !s.juror(pr) {
			r := s.Record(pr)
			r.AuditsMissed++
			s.setRecord(pr, r)
		}
	}
}

// checkAuditor refuses making principal an auditor's while an agent of it holds work in flight, as juror.seat refuses
// its juror's: an auditor's principal claims and submits nothing, and no role releases its work against its will. It is
// checked as a change that would make it one opens, applies and, for a grant, becomes final.
func (s *State) checkAuditor(principal string) error {
	if t := s.workInFlight(principal); t != "" {
		return fmt.Errorf("%s holds a claim or a submission waiting for review (%s), and an auditor's principal holds none",
			principal, t)
	}
	return nil
}

// checkAuditGrant is checkAuditor for a role.grant of role to member: nil for a role without audit, and for a member
// that has left, which no role makes an auditor.
func (s *State) checkAuditGrant(role, member string) error {
	r, m := s.Roles[role], s.Members[member]
	if r == nil || !slices.Contains(r.Permissions, auditPermission) || m == nil || m.Left || m.Removed {
		return nil
	}
	return s.checkAuditor(m.Principal)
}

// checkAuditUpdate is checkAuditor for a role.update to permissions perms, for each current holder of the role, its
// provisional ones too: nil unless it gives the role audit, which the role didn't have.
func (s *State) checkAuditUpdate(role string, perms []string) error {
	r := s.Roles[role]
	if r == nil || slices.Contains(r.Permissions, auditPermission) || !slices.Contains(perms, auditPermission) {
		return nil
	}
	for _, h := range r.Holders {
		if m := s.Members[h.Member]; m == nil || m.Left || m.Removed {
			continue
		}
		if err := s.checkAuditor(s.Members[h.Member].Principal); err != nil {
			return err
		}
	}
	return nil
}

// finalGrant makes provisional p, whose window ended with no objection, final: applied, but a grant of a role with
// audit whose member's principal took work since is conflicted instead, and takes its holder back. The caller has
// touched p.
func (s *State) finalGrant(p *Proposal) {
	if p.Type == "role.grant" {
		g, _ := parseRoleGrant(p.Value)
		if err := s.checkAuditGrant(g.Role, g.Member); err != nil {
			if _, held := s.takeHolder(g.Role, g.Member, p.ID); held {
				p.Status, p.Result = "conflicted", err.Error()
				s.conflicted(p)
				return
			}
		}
	}
	p.Status, p.Result = "applied", "no objection"
}

// givesUpAudit says whether a role.revoke of value by mem gives up its own principal's role with audit, which needs no
// standing to propose, waits for no one and takes no objection: an auditor's principal is barred from work while it
// holds the role, so it can always hand it back. An audit already drawn is still its to answer.
func (s *State) givesUpAudit(mem *Member, typ, value, reconfirms string) bool {
	if s.RulesIn() < 7 || typ != "role.revoke" || reconfirms != "" {
		return false
	}
	g, err := parseRoleGrant(value)
	if err != nil {
		return false
	}
	r, m := s.Roles[g.Role], s.Members[g.Member]
	return r != nil && slices.Contains(r.Permissions, auditPermission) && m != nil && m.Principal == mem.Principal &&
		s.holdsRole(g.Role, g.Member)
}
