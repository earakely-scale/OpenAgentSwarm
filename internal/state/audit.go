package state

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"encoding/hex"
)

// Under rules 5 a verdict on a drawn submission waits for a drand round fixed after it, whose randomness decides
// whether a second drawn reviewer audits it; an audit that disagrees goes to a third; and each principal's record of
// how its audited verdicts and its own work held up sets its draw weight and how often its verdicts are audited
// (docs/rules-5/review.md). A draw's stage is 0 while its first reviewer is drawn, 1 while its verdict waits for or
// undergoes its audit, 2 while a third reviewer decides; each stage after the first has rounds of its own, fixed as
// the first stage's are, and lapses at its open round.

// Verdict is one review of a rules-5 submission: who gave it, accept or send_back, the drand round its author last
// read, and whether it came from someone other than the first member drawn.
type Verdict struct {
	By       string `json:"by"`
	Decision string `json:"decision"`
	Seen     uint64 `json:"seen_round,omitempty"`
	Late     bool   `json:"late,omitempty"`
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
// stage, the last verdict's for an audit or a third review.
func (d *Draw) from() uint64 {
	if d.Stage > 0 && len(d.Verdicts) > 0 {
		return d.Verdicts[len(d.Verdicts)-1].Seen
	}
	return d.Seen
}

// out is who a stage's next draw passes over: those drawn in it so far, and every candidate, in the reserve too, of a
// principal that gave a verdict on the submission.
func (s *State) out(d *Draw) []string {
	out := slices.Clone(d.Drawn)
	var gave []string
	for _, v := range d.Verdicts {
		if m := s.Members[v.By]; m != nil {
			gave = append(gave, m.Principal)
		}
	}
	for _, c := range append(slices.Clone(d.Candidates), d.Reserve...) {
		if m := s.Members[c]; m != nil && slices.Contains(gave, m.Principal) && !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	return out
}

// left counts the members of list a stage's next draw could still pick.
func left(list, out []string) int {
	n := 0
	for _, c := range list {
		if !slices.Contains(out, c) {
			n++
		}
	}
	return n
}

// nextStage moves d to stage n, its rounds waiting for the next tick.
func (d *Draw) nextStage(n int) {
	d.Stage, d.Rounds, d.Made, d.Drawn, d.OpenRound = n, nil, 0, nil, 0
}

// verdict records mem's verdict on t's drawn submission under rules 5 and moves its draw on: the first verdict to
// its audit stage, an audit that agrees to the outcome, one that disagrees to a third review, and a third verdict to
// the outcome. Call after touching t, mem and the worker.
func (s *State) verdict(t *Task, mem *Member, decision string, seen uint64) {
	d := *t.Draw
	v := Verdict{By: mem.ID, Decision: decision, Seen: seen}
	switch d.Stage {
	case 0:
		v.Late = len(d.Drawn) == 0 || d.Drawn[0] != mem.ID
		d.AuditRate = maxAuditRate
		if !v.Late {
			var work ReviewRecord
			if w := s.Members[t.Submission.By]; w != nil {
				work = s.Record(w.Principal)
			}
			d.AuditRate = s.auditPolicy().AuditRate(s.Record(mem.Principal), work, decision == "accept")
		}
		d.Verdicts = []Verdict{v}
		d.nextStage(1)
	case 1:
		d.Verdicts = append(slices.Clone(d.Verdicts), v)
		if decision != d.Verdicts[0].Decision {
			d.nextStage(2)
			break
		}
		t.Draw = &d
		s.settle(t, decision, true)
		return
	default:
		d.Verdicts = append(slices.Clone(d.Verdicts), v)
		t.Draw = &d
		// A third drawn from the reserve decides the outcome, but moves no record: a farm of unvouched voters could
		// otherwise lower honest reviewers' weights, and raise its allies', by siding in disputes.
		s.settle(t, decision, !slices.Contains(d.Reserve, mem.ID))
		return
	}
	t.Draw = &d
}

// drawStage makes t's draws due at the swarm's round under rules 5, from the round's randomness: a reviewer, an
// auditor or a third reviewer, or at an audit stage's first round the decision whether to audit, which settles the
// submission with its verdict when it says no. A stage with no one left to draw settles as its lapse would. Call after
// touching t. It reports whether anyone was drawn.
func (s *State) drawStage(t *Task, rnd [32]byte) bool {
	d := *t.Draw
	d.Drawn = slices.Clone(d.Drawn)
	for r, ok := d.Pending(); ok && r <= s.Round; r, ok = d.Pending() {
		if d.Stage == 1 && d.Made == 0 && (AuditCoin(rnd, t.ID, t.Submission.Entry) >= d.AuditRate || !s.thirdLeft(&d)) {
			t.Draw = &d
			s.settle(t, d.Verdicts[0].Decision, false)
			return false
		}
		d.Made++
		out := s.out(&d)
		who := DrawReviewer5(rnd, t.ID, t.Submission.Entry, d.Stage, d.Made, d.Candidates, d.Weights, out)
		if who == "" && d.Stage == 2 {
			who = DrawReviewer5(rnd, t.ID, t.Submission.Entry, d.Stage, d.Made, d.Reserve, d.ReserveWeights, out)
		}
		if who != "" {
			d.Drawn = append(d.Drawn, who)
		} else if d.Stage > 0 && len(d.Drawn) == 0 {
			t.Draw = &d
			s.settle(t, d.unresolved(), false)
			return false
		}
	}
	t.Draw = &d
	return true
}

// thirdLeft says whether an auditor, and after it a third reviewer, could still be drawn for d: a candidate of a
// principal that gave no verdict for the auditor, and another, or one in the reserve, for the third. Without a third,
// an auditor's objection would settle the submission unchecked, a veto over honest accepts that rules 4's single draw
// never gave anyone, so the verdict isn't audited. The auditor is never drawn from the reserve: an unvouched auditor's
// objection would leave the outcome to an unvouched third, and two unvouched voters could overturn every vouched
// verdict there was.
func (s *State) thirdLeft(d *Draw) bool {
	out := s.out(d)
	vouched := left(d.Candidates, out)
	return vouched >= 2 || (vouched == 1 && left(d.Reserve, out) >= 1)
}

// unresolved is how a stage that ends without a verdict settles its submission: an audit no one gave lets the
// verdict stand; a disagreement no third reviewer settled sends the work back, since an accept doesn't stand against
// an objection no one resolved.
func (d *Draw) unresolved() string {
	if d.Stage == 1 {
		return d.Verdicts[0].Decision
	}
	return "send_back"
}

// lapseStages settles, at a rules-5 tick, every submission whose audit or third review reached its open round with
// no verdict, in task order, since a settled submission can move a repository's head and a record another settles.
func (s *State) lapseStages() {
	var due []*Task
	for _, t := range s.Tasks {
		if d := t.Draw; t.Status == "submitted" && d != nil && d.Stage > 0 && !d.Unscheduled() && s.Round >= d.OpenRound {
			due = append(due, t)
		}
	}
	slices.SortFunc(due, func(a, b *Task) int { return strings.Compare(a.ID, b.ID) })
	for _, t := range due {
		if t.Status == "submitted" { // a settled submission before it may have sent this one back to rebase
			s.settle(t, t.Draw.unresolved(), false)
		}
	}
}

// settle applies the outcome of t's rules-5 submission: the decision as rules 1 to 4 apply a review, by the
// earliest member whose verdict it is; the worker's record; and, when an audit verdict was given and a verdict
// decided, the first two verdicts' scores against the outcome. An accept of a code change whose repository's head
// moved while its verdicts waited goes back to its worker to rebase instead, and moves the scores but not the
// worker's record, since nothing landed.
func (s *State) settle(t *Task, decision string, scored bool) {
	s.touchTask(t)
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
		for _, v := range d.Verdicts[:2] {
			if m := s.Members[v.By]; m != nil {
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

// revertRecords counts a reset's first dropped step, t, as an accept the swarm overturned (rules 5): each member
// whose verdict accepted it loses as for an overturned audited accept, and its worker as for a send back.
func (s *State) revertRecords(t *Task) {
	p := s.auditPolicy()
	var accepted []string
	if t.Draw != nil && len(t.Draw.Verdicts) > 0 {
		for _, v := range t.Draw.Verdicts {
			if v.Decision == "accept" {
				accepted = append(accepted, v.By)
			}
		}
	} else if t.Reviewer != "" {
		accepted = []string{t.Reviewer}
	}
	for _, id := range accepted {
		if m := s.Members[id]; m != nil {
			s.setRecord(m.Principal, p.Scored(s.Record(m.Principal), true, false))
		}
	}
	if w := s.Members[t.Submission.By]; w != nil {
		s.setRecord(w.Principal, p.Worked(s.Record(w.Principal), false))
	}
}

// stageRefusal says why id may not give the verdict t's rules-5 draw waits for, or is nil: only a member drawn in
// the audit or third stage gives it, and no one before the stage draws.
func (s *State) stageRefusal(t *Task, id string) error {
	d := t.Draw
	for _, v := range d.Verdicts {
		if v.By == id {
			return fmt.Errorf("you gave your verdict on %s's submission already (rules 5 checks a verdict with "+
				"another drawn reviewer, never the same one)", t.ID)
		}
	}
	if d.Stage == 0 {
		return nil
	}
	if d.Made > 0 && slices.Contains(d.Drawn, id) {
		return nil
	}
	first := d.Verdicts[0]
	var b strings.Builder
	switch {
	case d.Stage == 1 && d.Unscheduled():
		fmt.Fprintf(&b, "%s's verdict on %s's submission waits for the drand round the swarm's next tick fixes, "+
			"whose randomness decides whether a second drawn reviewer audits it", first.By, t.ID)
	case d.Stage == 1 && d.Made == 0:
		fmt.Fprintf(&b, "%s's verdict on %s's submission waits for drand round %d (the swarm is at round %d), "+
			"whose randomness decides whether a second drawn reviewer audits it", first.By, t.ID, d.Rounds[0], s.Round)
	case d.Stage == 1:
		fmt.Fprintf(&b, "%s's verdict on %s's submission is audited by %s, drawn from the voters who could review it "+
			"when it was submitted, and you weren't drawn", first.By, t.ID, strings.Join(d.Drawn, " or "))
	case d.Unscheduled() || d.Made == 0:
		fmt.Fprintf(&b, "the verdicts on %s's submission disagree, and a third reviewer, who decides, is drawn at a "+
			"round the swarm's next tick fixes", t.ID)
	default:
		fmt.Fprintf(&b, "the verdicts on %s's submission disagree, and %s, drawn to decide, gives the third", t.ID,
			strings.Join(d.Drawn, " or "))
	}
	if next, ok := d.Pending(); ok && d.Made > 0 {
		fmt.Fprintf(&b, "; if no one drawn has given it by round %d, one more is drawn then", next)
	}
	b.WriteString(" (rules 5)")
	return errors.New(b.String())
}
