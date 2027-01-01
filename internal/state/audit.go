package state

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// Under rules 5 a verdict on a drawn submission is sealed: its reviewer logs a commitment to it, and reveals it only
// once no later stage of the submission's review can still be drawn, so no drawn reviewer sees an earlier verdict
// before giving its own. The first verdict waits for a drand round fixed after it, whose randomness decides whether a
// panel of two more drawn reviewers audits it; then every verdict is revealed and the majority of those revealed
// settles the submission; and each principal's record of how its audited verdicts and its own work held up sets its
// draw weight and how often its verdicts are audited (docs/rules-5/review.md). A draw's stage is 0 while its first
// reviewer is drawn, 1 while its verdict waits for or undergoes its audit, 2 while its verdicts are revealed; the
// audit stage has rounds of its own, fixed as the first stage's are, and lapses at its open round, and the reveal
// stage has only that round, by which every verdict is due.

// auditPanel is how many reviewers an audit draws, so that a disagreement has a majority without a later draw.
const auditPanel = 2

// Verdict is one review of a rules-5 submission: who gave it, its commitment, the decision once revealed (accept or
// send_back), the drand round its author last read, whether it came from someone other than the first member drawn,
// and whether its author revealed it before its reveal stage, which strikes it.
type Verdict struct {
	By         string `json:"by"`
	Commitment string `json:"commitment,omitempty"`
	Decision   string `json:"decision,omitempty"`
	Seen       uint64 `json:"seen_round,omitempty"`
	Late       bool   `json:"late,omitempty"`
	Disclosed  bool   `json:"disclosed,omitempty"`
}

// sealed says whether v is still to be revealed.
func (v Verdict) sealed() bool { return v.Decision == "" && !v.Disclosed }

// VerdictCommitment is what a rules-5 drawn reviewer logs in place of its verdict on the submission at log index entry
// of task: the SHA-256, in hex, of
//
//	"oas-verdict-5\n" + task + "\n" + decimal(entry) + "\n" + reviewer + "\n" + decision + "\n" + salt + "\n" + note
//
// salt being 32 random bytes in lowercase hex. It binds the reviewer, so no one can reveal a copy of another's, and the
// submission, so no one can reuse one; the note comes last, so no field's text can stand for another's. While members
// hold the log, the hash of the reveal's text stands for the note.
func VerdictCommitment(task string, entry int64, reviewer, decision, salt, note string) string {
	h := sha256.Sum256([]byte("oas-verdict-5\n" + task + "\n" + strconv.FormatInt(entry, 10) + "\n" + reviewer + "\n" +
		decision + "\n" + salt + "\n" + note))
	return hex.EncodeToString(h[:])
}

// auditPolicy is the swarm's audit policy with its defaults filled in.
func (s *State) auditPolicy() AuditPolicy {
	var p AuditPolicy
	if s.Policy.Audit != nil {
		p = *s.Policy.Audit
	}
	return p.Filled()
}

// AuditPolicy is the swarm's audit policy with its defaults filled in.
func (s *State) AuditPolicy() AuditPolicy { return s.auditPolicy() }

func checkAuditPolicy(p AuditPolicy) error {
	f := p.Filled()
	if f.Rate > maxAuditRate || f.LowRate > maxAuditRate || f.Bound > maxScoreBound || f.Down > f.Bound ||
		f.MinWeight > newMemberWeight || f.MaxWeight < newMemberWeight || f.MaxWeight > maxDrawWeight {
		return fmt.Errorf("audit: rates are at most %d per mille, score_down at most score_bound, which is at most "+
			"%d, and min_weight_permille ≤ %d ≤ max_weight_permille ≤ %d (0 for the default)", maxAuditRate,
			maxScoreBound, newMemberWeight, maxDrawWeight)
	}
	return nil
}

// Record is a principal's rules-5 record, the zero record for one that has none.
func (s *State) Record(principal string) ReviewRecord {
	if r := s.Records[principal]; r != nil {
		return *r
	}
	return ReviewRecord{}
}

// setRecord writes a principal's record.
func (s *State) setRecord(principal string, r ReviewRecord) {
	if old := s.Records[principal]; old != nil {
		s.touchRecord(principal, old)
		*old = r
		return
	}
	s.insertRecord(principal, &r)
}

// DrawWeight is a member's rules-5 draw weight, per mille: its principal's record's.
func (s *State) DrawWeight(id string) uint64 {
	if m := s.Members[id]; m != nil {
		return s.auditPolicy().Weight(s.Record(m.Principal))
	}
	return newMemberWeight
}

// DrawReviewer5 is the k-th draw (from 1) of stage stage for the submission at log index entry of task, from a
// round's randomness, under rules 5: of the candidates not in out, the one whose share of their weights the number
//
//	SHA-256("oas-review-draw-5\n" + hex(randomness) + "\n" + task + "\n" + decimal(entry) + "\n" + decimal(stage) +
//	"\n" + decimal(k)) mod W
//
// falls in, W being their weights' sum and the candidates taken in order, so each is drawn with a chance in
// proportion to its weight. weights is per candidate, per mille; nil gives each a new member's. It is "" when every
// candidate is out.
func DrawReviewer5(randomness [32]byte, task string, entry int64, stage, k int, candidates []string,
	weights []uint64, out []string) string {
	weight := func(i int) uint64 {
		if weights == nil {
			return newMemberWeight
		}
		return weights[i]
	}
	var total uint64
	for i, c := range candidates {
		if !slices.Contains(out, c) {
			total += weight(i)
		}
	}
	if total == 0 {
		return ""
	}
	h := sha256.Sum256([]byte("oas-review-draw-5\n" + hex.EncodeToString(randomness[:]) + "\n" + task + "\n" +
		strconv.FormatInt(entry, 10) + "\n" + strconv.Itoa(stage) + "\n" + strconv.Itoa(k)))
	x := modBytes(h[:], total)
	for i, c := range candidates {
		if slices.Contains(out, c) {
			continue
		}
		if x < weight(i) {
			return c
		}
		x -= weight(i)
	}
	return ""
}

// AuditCoin is the number, from 0 to 999, that decides whether the verdict on the submission at log index entry of
// task is audited, from the randomness of its audit round: SHA-256("oas-review-audit\n" + hex(randomness) + "\n" +
// task + "\n" + decimal(entry)) mod 1000. The verdict is audited when it is below its audit rate.
func AuditCoin(randomness [32]byte, task string, entry int64) uint64 {
	h := sha256.Sum256([]byte("oas-review-audit\n" + hex.EncodeToString(randomness[:]) + "\n" + task + "\n" +
		strconv.FormatInt(entry, 10)))
	return modBytes(h[:], maxAuditRate)
}

// modBytes is b, read as a big-endian integer, modulo m (0 < m < 2^55).
func modBytes(b []byte, m uint64) uint64 {
	var r uint64
	for _, x := range b {
		r = (r<<8 | uint64(x)) % m
	}
	return r
}

// from is the drand round a stage's rounds count from at the least: the submission's seen_round for the first
// stage, the latest any verdict names for its audit or its reveal.
func (d *Draw) from() uint64 {
	if d.Stage == 0 {
		return d.Seen
	}
	var r uint64
	for _, v := range d.Verdicts {
		r = max(r, v.Seen)
	}
	return r
}

// out is who a stage's next draw passes over: those drawn in it so far, and every candidate of a principal that
// gave a verdict on the submission or withheld one, or that holds a juror seat or is held now (rules 7).
func (s *State) out(d *Draw) []string {
	out := slices.Clone(d.Drawn)
	var gave []string
	for _, v := range d.Verdicts {
		if m := s.Members[v.By]; m != nil {
			gave = append(gave, m.Principal)
		}
	}
	for _, id := range d.Withheld {
		if m := s.Members[id]; m != nil {
			gave = append(gave, m.Principal)
		}
	}
	for _, c := range d.Candidates {
		if m := s.Members[c]; m != nil && (slices.Contains(gave, m.Principal) || s.juror(m.Principal) ||
			s.held(m.Principal)) && !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	return out
}

// nextStage moves d to stage n, its rounds waiting for the next tick.
func (d *Draw) nextStage(n int) {
	d.Stage, d.Rounds, d.Made, d.Drawn, d.OpenRound, d.Next = n, nil, 0, nil, 0, false
}

// seal records mem's sealed verdict on t's drawn submission under rules 5 and moves its draw on: the first verdict to
// its audit stage, with the chance it is audited fixed now, and the audit panel's last to the reveal. The chance can't
// depend on the decision, which no one knows yet: it is the reviewer's rate by its score or the worker's by its record,
// the higher, and every verdict but the first drawn member's is audited. Call after touching t, mem and the worker.
func (s *State) seal(t *Task, mem *Member, commitment string, seen uint64) {
	d := *t.Draw
	v := Verdict{By: mem.ID, Commitment: commitment, Seen: seen}
	if d.Stage == 0 {
		v.Late = len(d.Drawn) == 0 || d.Drawn[0] != mem.ID
		d.AuditRate = maxAuditRate
		if !v.Late {
			var work ReviewRecord
			if w := s.Members[t.Submission.By]; w != nil {
				work = s.Record(w.Principal)
			}
			d.AuditRate = s.auditPolicy().AuditRate(s.Record(mem.Principal), work, true)
		}
		d.Verdicts = []Verdict{v}
		d.nextStage(1)
	} else {
		d.Verdicts = append(slices.Clone(d.Verdicts), v)
		if len(d.Verdicts) == 1+auditPanel {
			d.nextStage(2)
		}
	}
	t.Draw = &d
}

// drawStage makes t's draws due at the swarm's round under rules 5, from the round's randomness: a reviewer, or at
// an audit stage's first round the decision whether to audit and, if so, the panel of two, then one more at each later
// round while fewer than two of them have given a verdict. An audit not made, or not possible because fewer than two
// candidates are left, moves the draw to its reveal. Call after touching t. It reports whether anyone was drawn.
func (s *State) drawStage(t *Task, rnd [32]byte) bool {
	d := *t.Draw
	d.Drawn = slices.Clone(d.Drawn)
	for r, ok := d.Pending(); ok && r <= s.Round; r, ok = d.Pending() {
		if d.Stage == 1 && d.Made == 0 && (AuditCoin(rnd, t.ID, t.Submission.Entry) >= d.AuditRate || !s.panelLeft(&d)) {
			d.nextStage(2)
			t.Draw = &d
			return false
		}
		d.Made++
		k, n := d.Made, 1
		if d.Stage == 1 { // the panel's first round makes the stage's draws 1 and 2, each later round one more
			k = d.Made + auditPanel - 1
			if d.Made == 1 {
				k, n = 1, auditPanel
			}
		}
		for i := range n {
			if who := DrawReviewer5(rnd, t.ID, t.Submission.Entry, d.Stage, k+i, d.Candidates, d.Weights,
				s.out(&d)); who != "" {
				d.Drawn = append(d.Drawn, who)
			}
		}
	}
	t.Draw = &d
	return true
}

// panelLeft says whether an audit panel of two could still be drawn for d: at least two candidates of principals that
// gave no verdict. With fewer, a lone auditor's objection would settle the submission unchecked, a veto over honest
// accepts that rules 4's single draw never gave anyone, so the verdict isn't audited.
func (s *State) panelLeft(d *Draw) bool {
	out, left := s.out(d), 0
	for _, c := range d.Candidates {
		if !slices.Contains(out, c) {
			left++
		}
	}
	return left >= auditPanel
}

// lapseStages moves on, at a rules-5 tick, every submission whose audit or reveal reached its open round: an audit
// to its reveal with the verdicts given, a reveal to its outcome with those revealed, in task order, since a settled
// submission can move a repository's head and a record another settles.
func (s *State) lapseStages() {
	var due []*Task
	for _, t := range s.Tasks {
		if d := t.Draw; t.Status == "submitted" && d != nil && d.Stage > 0 && !d.Unscheduled() && s.reached(d.OpenRound) &&
			!s.waits(t) {
			due = append(due, t)
		}
	}
	slices.SortFunc(due, func(a, b *Task) int { return strings.Compare(a.ID, b.ID) })
	for _, t := range due {
		if t.Status != "submitted" { // a settled submission before it may have sent this one back to rebase
			continue
		}
		s.touchTask(t)
		if t.Draw.Stage == 1 {
			d := *t.Draw
			d.nextStage(2)
			t.Draw = &d
			continue
		}
		s.resolve(t)
	}
}

// resolve settles t's rules-5 submission once its verdicts are revealed, or their reveal round has come: each verdict
// still sealed, or struck for being revealed early, costs its author as an overturned accept and counts for nothing,
// but under rules 7 one sealed by a principal held now counts for nothing without the cost, since the hold kept it
// from revealing; the majority of those revealed is the outcome, scored against each of them when two or more were
// revealed; a single one stands unscored; a tie sends the work back unscored, since an accept doesn't stand against an
// objection no one resolved. With none revealed nothing was decided: the submission is drawn afresh, without the
// withholders. Call after touching t.
func (s *State) resolve(t *Task) {
	d := t.Draw
	p := s.auditPolicy()
	var withheld []string
	revealed, accepts := 0, 0
	for _, v := range d.Verdicts {
		switch {
		case v.Decision == "":
			withheld = append(withheld, v.By)
			if m := s.Members[v.By]; m != nil && !(v.sealed() && s.held(m.Principal)) {
				s.setRecord(m.Principal, p.Unrevealed(s.Record(m.Principal)))
			}
		case v.Decision == "accept":
			revealed++
			accepts++
		default:
			revealed++
		}
	}
	if revealed == 0 {
		nd := *d
		nd.Withheld = append(slices.Clone(nd.Withheld), withheld...)
		nd.Verdicts, nd.AuditRate = nil, 0
		nd.nextStage(0)
		t.Draw = &nd
		return
	}
	decision := "send_back"
	if accepts*2 > revealed {
		decision = "accept"
	}
	s.settle(t, decision, revealed >= 2 && accepts*2 != revealed)
}

// settle applies the outcome of t's rules-5 submission: the decision as rules 1 to 4 apply a review, by the
// earliest member whose verdict it is; the worker's record; and, when scored, every revealed verdict's score against
// the outcome. An accept of a code change whose repository's head moved while its verdicts waited goes back to its
// worker to rebase instead, and moves the scores but not the worker's record, since nothing landed.
func (s *State) settle(t *Task, decision string, scored bool) {
	d := t.Draw
	p := s.auditPolicy()
	var rev *Member
	for _, v := range d.Verdicts {
		if v.Decision == decision {
			rev = s.Members[v.By]
			break
		}
	}
	rebase := decision == "accept" && t.Repo != "" && s.staleBase(t)
	worker := s.Members[t.Submission.By]
	if worker != nil && !rebase {
		s.touchMember(worker)
		s.setRecord(worker.Principal, p.Worked(s.Record(worker.Principal), decision == "accept"))
	}
	if scored {
		for _, v := range d.Verdicts {
			if m := s.Members[v.By]; m != nil && v.Decision != "" {
				s.setRecord(m.Principal, p.Scored(s.Record(m.Principal), v.Decision == "accept", v.Decision == decision))
			}
		}
	}
	if rebase {
		s.toRebase(t)
	} else {
		s.endDraw(t)
		s.decide(t, rev, decision)
	}
	s.settled = append(s.settled, t.ID)
}

// reveal opens mem's sealed verdict on t's submission (task.reveal, rules 5): the decision, note and salt must give
// the commitment it logged. In the reveal stage the verdict counts, and the last one revealed settles the submission.
// Before it, while a later stage could still be drawn, a reveal is a disclosure: it strikes the verdict, which then
// counts as one withheld, so showing a verdict to the reviewers still to come never pays.
func (s *State) reveal(mem *Member, act proto.Action) (string, error) {
	var r struct {
		Task       string `json:"task"`
		Submission *int64 `json:"submission"`
		Decision   string `json:"decision"`
		Note       string `json:"note"`
		Salt       string `json:"salt"`
	}
	if err := s.read(act, &r); err != nil {
		return "", err
	}
	t := s.Tasks[r.Task]
	if t == nil {
		return "", fmt.Errorf("no task %q", r.Task)
	}
	if t.Status != "submitted" || t.Submission == nil || t.Draw == nil {
		return t.ID, fmt.Errorf("no sealed verdict on %s waits to be revealed", t.ID)
	}
	if err := s.waitRefusal(t); err != nil {
		return t.ID, err
	}
	if r.Submission != nil && *r.Submission != t.Submission.Entry {
		return t.ID, fmt.Errorf("this reveal is of the submission at entry %d, and the task's submission is now the one "+
			"at entry %d", *r.Submission, t.Submission.Entry)
	}
	i := slices.IndexFunc(t.Draw.Verdicts, func(v Verdict) bool { return v.By == mem.ID && v.sealed() })
	if i < 0 {
		return t.ID, fmt.Errorf("you have no sealed verdict on %s's submission to reveal", t.ID)
	}
	if r.Decision != "accept" && r.Decision != "send_back" {
		return t.ID, fmt.Errorf("decision must be accept or send_back, not %q", r.Decision)
	}
	if !hex64Re.MatchString(r.Salt) {
		return t.ID, errors.New("salt: 32 bytes in lowercase hex")
	}
	note := cmp.Or(s.textHash(), r.Note)
	if VerdictCommitment(t.ID, t.Submission.Entry, mem.ID, r.Decision, r.Salt, note) != t.Draw.Verdicts[i].Commitment {
		return t.ID, fmt.Errorf("the decision, note and salt don't give the commitment you logged for %s's submission",
			t.ID)
	}
	s.touchTask(t)
	d := *t.Draw
	d.Verdicts = slices.Clone(d.Verdicts)
	if d.Stage < 2 {
		d.Verdicts[i].Disclosed = true
		t.Draw = &d
		return t.ID, nil
	}
	d.Verdicts[i].Decision = r.Decision
	t.Draw = &d
	if !slices.ContainsFunc(d.Verdicts, Verdict.sealed) {
		s.resolve(t)
	}
	return t.ID, nil
}

// revertRecords counts a reset's first dropped step, t, as an accept the swarm overturned (rules 5): each member
// whose verdict accepted it loses as for an overturned audited accept, and its worker as for a send back.
func (s *State) revertRecords(t *Task) {
	p := s.auditPolicy()
	for _, id := range accepters(t) {
		if m := s.Members[id]; m != nil {
			s.setRecord(m.Principal, p.Scored(s.Record(m.Principal), true, false))
		}
	}
	if w := s.Members[t.Submission.By]; w != nil {
		s.setRecord(w.Principal, p.Worked(s.Record(w.Principal), false))
	}
}

// stageRefusal says why id may not give the verdict t's rules-5 draw waits for, or is nil: only a member drawn in
// the audit stage gives one, no one before the stage draws, and no one once the verdicts are being revealed.
func (s *State) stageRefusal(t *Task, id string) error {
	d := t.Draw
	for _, v := range d.Verdicts {
		if v.By == id {
			return fmt.Errorf("you gave your verdict on %s's submission already (rules 5 checks a verdict with "+
				"other drawn reviewers, never the same one)", t.ID)
		}
	}
	if d.Stage == 0 {
		return nil
	}
	if d.Stage == 1 && d.Made > 0 && slices.Contains(d.Drawn, id) {
		return nil
	}
	first := d.Verdicts[0]
	var b strings.Builder
	switch {
	case d.Stage == 2:
		fmt.Fprintf(&b, "every drawn reviewer of %s's submission has given its sealed verdict, and the verdicts are "+
			"being revealed", t.ID)
	case d.Unscheduled():
		fmt.Fprintf(&b, "%s's sealed verdict on %s's submission waits for the drand round the swarm's next tick "+
			"fixes, whose randomness decides whether two more drawn reviewers audit it", first.By, t.ID)
	case d.Made == 0:
		fmt.Fprintf(&b, "%s's sealed verdict on %s's submission waits for drand round %d (the swarm is at round %d), "+
			"whose randomness decides whether two more drawn reviewers audit it", first.By, t.ID, d.Rounds[0], s.Round)
	default:
		fmt.Fprintf(&b, "%s's sealed verdict on %s's submission is audited by %s, drawn from the voters who could "+
			"review it when it was submitted, and you weren't drawn", first.By, t.ID, strings.Join(d.Drawn, ", "))
	}
	if next, ok := d.Pending(); ok && d.Stage == 1 && d.Made > 0 {
		fmt.Fprintf(&b, "; if fewer than two of them have given theirs by round %d, one more is drawn then", next)
	}
	b.WriteString(" (rules 5)")
	return errors.New(b.String())
}

// withheldRefusal says why id may not review t's submission because it, or another agent of its principal, sealed a
// verdict on it and never revealed it, or is nil.
func (s *State) withheldRefusal(t *Task, id string) error {
	m := s.Members[id]
	for _, w := range t.Draw.Withheld {
		if o := s.Members[w]; w == id || (m != nil && o != nil && o.Principal == m.Principal) {
			return fmt.Errorf("%s sealed a verdict on %s's submission and didn't reveal it, so the submission is "+
				"reviewed afresh without its principal (rules 5)", w, t.ID)
		}
	}
	return nil
}
