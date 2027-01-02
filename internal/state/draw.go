package state

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/earakely-scale/OpenAgentSwarm/internal/beacon"
)

// Under rules 4 a submission's reviewer is drawn, so members can't route their reviews to each other
// (docs/rules-4.md, "Drawn reviewers"). The submission fixes the members who may be drawn and the drand rounds of its
// draws; the tick at each of those rounds draws one more reviewer from that round's randomness, and once the last
// draw's window has passed, any member the rules let review may. No tick may pass a draw round, so the host can't
// choose among rounds' outcomes.

// Review draw defaults, in rounds: the first draw a minute after the submission, each next one 30 minutes after the
// one before, three in all, and the submission opens to any eligible reviewer 30 minutes after the third.
const (
	DefaultReviewDelay  = 20
	DefaultReviewWindow = 600
	DefaultReviewDraws  = 3
	maxReviewDraws      = 10
	maxDrawDelay8       = 1200 // an hour, in a log that its members hold
)

// ReviewPolicy is a rules-4 swarm's review draw, policy.review; a field left at 0 takes its default. A policy.set
// replaces it whole, and {} goes back to the defaults.
type ReviewPolicy struct {
	Delay  uint64 `json:"delay_rounds,omitempty"`
	Window uint64 `json:"window_rounds,omitempty"`
	Draws  uint64 `json:"draws,omitempty"`
}

func checkReviewPolicy(p ReviewPolicy) error {
	if p.Delay > maxWindowRounds || p.Window > maxWindowRounds || p.Draws > maxReviewDraws {
		return fmt.Errorf("review: delay_rounds and window_rounds are at most %d rounds and draws at most %d (0 for "+
			"the default)", maxWindowRounds, maxReviewDraws)
	}
	return nil
}

// checkDrawDelay8 keeps the draws that can wait at one time few enough for one step, where the log's members hold it.
func checkDrawDelay8(p *ReviewPolicy) error {
	if p != nil && p.Delay > maxDrawDelay8 {
		return fmt.Errorf("review: delay_rounds is at most %d rounds where the members hold the log", maxDrawDelay8)
	}
	return nil
}

// ReviewPolicy is the swarm's review draw with its defaults filled in.
func (s *State) ReviewPolicy() (delay, window, draws uint64) { return s.reviewPolicy() }

// reviewPolicy is the swarm's review draw with its defaults filled in.
func (s *State) reviewPolicy() (delay, window, draws uint64) {
	var p ReviewPolicy
	if s.Policy.Review != nil {
		p = *s.Policy.Review
	}
	return orDefault(p.Delay, DefaultReviewDelay), orDefault(p.Window, DefaultReviewWindow),
		orDefault(p.Draws, DefaultReviewDraws)
}

// Draw is how a rules-4 submission's reviewer is drawn: the members eligible when it was submitted, sorted; the drand
// round its author last read, if it named one; the rounds of its draws; how many were made and, in order, whom they
// drew; and the round from which any eligible member may review. Candidates is dropped once the submission is
// reviewed or goes back to rebase. A task's Draw is replaced, never changed in place, since the undo log keeps a
// task's fields by value.
//
// Under rules 5 (audit.go) the candidates carry their draw weights, fixed with them; Stage says which part of the
// review the rounds, Made, Drawn and OpenRound are of: the first (0), the audit of its verdict by a panel of two (1),
// or the reveal of every verdict given (2, no draws, due by OpenRound); Verdicts are the sealed reviews given,
// AuditRate the chance, per mille, that the first is audited, and Withheld the members who sealed a verdict on the
// submission and never revealed it, so that it was drawn afresh without them.
type Draw struct {
	Candidates []string  `json:"candidates,omitempty"`
	Weights    []uint64  `json:"weights,omitempty"`
	Seen       uint64    `json:"seen_round,omitempty"`
	Rounds     []uint64  `json:"rounds"`
	Made       int       `json:"made,omitempty"`
	Drawn      []string  `json:"drawn,omitempty"`
	OpenRound  uint64    `json:"open_round"`
	Stage      int       `json:"stage,omitempty"`
	Verdicts   []Verdict `json:"verdicts,omitempty"`
	AuditRate  uint64    `json:"audit_rate,omitempty"`
	Withheld   []string  `json:"withheld,omitempty"`
	// Next says, where the members hold the log, that one more draw waits for the step that sets its round: there each is
	// set only once it is needed, and OpenRound is when the last one drawn has had its time.
	Next bool `json:"next,omitempty"`
}

// Pending is the round of the next draw still to be made, if any.
func (d *Draw) Pending() (uint64, bool) {
	if d == nil || d.Made >= len(d.Rounds) {
		return 0, false
	}
	return d.Rounds[d.Made], true
}

// startDraw fixes who may be drawn for t's new submission, under rules 4, and the drand round its author last read
// (0 for none): no draw, and today's first-come review, when no member is eligible. Its rounds wait for the next tick
// (scheduleDraws): the swarm's round is only as recent as its last tick, which in a quiet swarm is long past, and
// rounds counted from it could already be public, letting the submitter, or the host, see whom they draw.
func (s *State) startDraw(t *Task, seen uint64) {
	cands := s.drawCandidates(t)
	if len(cands) == 0 {
		t.Draw = nil
		return
	}
	t.Draw = &Draw{Candidates: cands, Seen: seen}
	if s.RulesIn() >= 5 {
		t.Draw.Weights = make([]uint64, len(cands))
		for i, c := range cands {
			t.Draw.Weights[i] = s.DrawWeight(c)
		}
	}
}

// checkSeenRound checks the drand round a rules-4 submission says its author last read: none (no round and no
// signature), or a round with its signature under the swarm's beacon, as a tick's, so it is one drand has published.
func (s *State) checkSeenRound(round uint64, sig string) error {
	if round == 0 && sig == "" {
		return nil
	}
	if round == 0 || sig == "" {
		return errors.New("seen_round: a submission names the drand round its author last read with that round's " +
			"seen_signature, or neither")
	}
	if err := beacon.VerifyHex(s.BeaconKey(), round, sig); err != nil {
		return fmt.Errorf("seen_round: seen_signature isn't drand round %d's under the swarm's beacon, so it doesn't "+
			"show the author saw that round (%v)", round, err)
	}
	return nil
}

// Unscheduled reports whether a draw waits for the tick that fixes its rounds.
func (d *Draw) Unscheduled() bool {
	return d != nil && (d.Rounds == nil || d.Next)
}

// scheduleDraws fixes the rounds of every draw still waiting for them, from the round a rules-4 tick just moved to, or
// the round the submission's author last read if later: an honest host ticks at drand's latest round, and an honest
// author names it, so a draw's rounds are still to come when they're fixed unless both lag. Call after makeDraws, and
// not for a tick that made a draw: the host ticks at a draw round however long after drand published it, so counting
// from that round could fix rounds already public.
func (s *State) scheduleDraws() {
	if s.RulesIn() < 4 {
		return
	}
	delay, window, draws := s.reviewPolicy()
	for _, t := range s.Tasks { // each task's schedule depends only on itself and the round
		if t.Status != "submitted" || !t.Draw.Unscheduled() || s.waits(t) {
			continue
		}
		s.touchTask(t)
		d := *t.Draw
		if d.Stage == 2 { // rules 5: the reveal has no draws, and every verdict is due within a window
			d.Rounds, d.OpenRound = []uint64{}, satAdd(max(s.Round, d.from()), window)
			t.Draw = &d
			s.scheduled = append(s.scheduled, t.ID)
			continue
		}
		d.Rounds = make([]uint64, draws)
		at := satAdd(max(s.Round, d.from()), delay)
		for i := range d.Rounds {
			d.Rounds[i] = at
			at = satAdd(at, window)
		}
		d.OpenRound = at
		t.Draw = &d
		s.scheduled = append(s.scheduled, t.ID)
	}
	slices.Sort(s.scheduled)
}

// drawCandidates are the members who may be drawn to review t's submission: voters the rules let review it (not of
// the worker's principal; a voter for a code change), whose accept would earn the worker credit (not the task's
// creator while another voter could review), and who aren't dormant; of each principal only its voting agent, so a
// person with several agents is drawn no more often than one with one, as rules 4's electorate counts them.
func (s *State) drawCandidates(t *Task) []string {
	byPrincipal := map[string][]*Member{}
	for _, m := range s.Members {
		if !m.Left && !m.Removed {
			byPrincipal[m.Principal] = append(byPrincipal[m.Principal], m)
		}
	}
	voting := map[string]string{} // principal -> its voting agent, as VotingAgent picks it
	for p, agents := range byPrincipal {
		sort.Slice(agents, func(i, j int) bool {
			if agents[i].JoinedAt != agents[j].JoinedAt {
				return agents[i].JoinedAt < agents[j].JoinedAt
			}
			return agents[i].ID < agents[j].ID
		})
		voting[p] = votingAgentOf(s, p, agents)
	}
	var out []string
	for _, id := range s.Voters() {
		m := s.Members[id]
		if voting[m.Principal] != id {
			continue
		}
		if !s.dormantAgent(m) && s.canReview(t, id) == nil && s.EarnsCredit(t, id) {
			out = append(out, id)
		}
	}
	return s.vouchedCandidates(out)
}

// endDraw drops a settled draw's candidates and their weights, keeping whom it drew and the verdicts. Call after
// touchTask.
func (s *State) endDraw(t *Task) {
	if t.Draw != nil && (t.Draw.Candidates != nil || t.Draw.Weights != nil) {
		d := *t.Draw
		d.Candidates, d.Weights = nil, nil
		t.Draw = &d
	}
}

// pendingDraw is the round of t's next draw, for a submission still waiting for review.
func (t *Task) pendingDraw() (uint64, bool) {
	if t.Status != "submitted" {
		return 0, false
	}
	return t.Draw.Pending()
}

// NextDraw is the earliest round at which a waiting submission's reviewer is still to be drawn, and the task (the
// least id of those due then); 0 and "" when none is. Under rules 4 no tick may pass it: the host ticks at exactly
// that round first, which it can, since drand serves every past round. Under rules 7 a held worker's submission makes
// no draw until its hold lifts (hold7.go).
func (s *State) NextDraw() (round uint64, task string) {
	if s.RulesIn() < 4 {
		return 0, ""
	}
	for _, t := range s.Tasks {
		if s.waits(t) {
			continue
		}
		if r, ok := t.pendingDraw(); ok && (task == "" || r < round || (r == round && t.ID < task)) {
			round, task = r, t.ID
		}
	}
	return round, task
}

// drawWaits says whether t's review draw waits on the clock at round: rounds still to fix, a draw still to make, or
// its opening to everyone.
func (t *Task) drawWaits(round uint64) bool {
	return t.Status == "submitted" && t.Draw != nil && (t.Draw.Unscheduled() || round < t.Draw.OpenRound)
}

// NextForced is the earliest round no tick may pass, and what is due then: a review draw's task, under rules 5 a claim
// window's task, or under rules 7 a panel draw's case or an audit draw's task; 0 and "" when none is.
func (s *State) NextForced() (round uint64, what string) {
	round, what = s.NextDraw()
	if r, w := s.NextWindowRound(); w != "" && (what == "" || r < round) {
		round, what = r, w
	}
	if r, p := s.NextPanelDraw(); p != "" && (what == "" || r < round) {
		round, what = r, p
	}
	if r, t := s.NextAuditDraw(); t != "" && (what == "" || r < round) {
		round, what = r, t
	}
	return round, what
}

// TickRound is the round a host whose drand reads latest ticks at next: the earliest pending draw round, under rules 5
// claim window round or under rules 7 panel or audit draw round, if latest is past it, since no tick may pass one,
// else latest.
func (s *State) TickRound(latest uint64) uint64 {
	if next, what := s.NextForced(); what != "" && next < latest {
		return next
	}
	return latest
}

// TickRandomness is the randomness of the drand round a tick carries: the SHA-256 of its signature, decoded from hex,
// as drand defines a round's randomness. It is all a draw reads of the tick.
func TickRandomness(sig string) ([32]byte, error) {
	raw, err := hex.DecodeString(sig)
	if err != nil {
		return [32]byte{}, errors.New("a tick's signature must be hex")
	}
	return sha256.Sum256(raw), nil
}

// checkDrawTick refuses a rules-4 tick to round that passes a round at which a reviewer is still to be drawn, and one
// at such a round whose signature gives no randomness.
func (s *State) checkDrawTick(round uint64, sig string) error {
	next, task := s.NextDraw()
	if task == "" || round < next {
		return nil
	}
	if round > next {
		return fmt.Errorf("tick round %d passes round %d, at which the reviewer of task %s's submission is drawn: "+
			"the host ticks at round %d first", round, next, task, next)
	}
	if _, err := TickRandomness(sig); err != nil {
		return fmt.Errorf("the tick at round %d draws a reviewer: %w", round, err)
	}
	return nil
}

// makeDraws makes every draw due at the round a rules-4 tick just moved to, from its signature's randomness, and says
// whether it made any.
func (s *State) makeDraws(sig string) bool {
	if s.RulesIn() < 4 {
		return false
	}
	made := false
	rnd, _ := TickRandomness(sig) // checkDrawTick checked it
	if s.RulesIn() >= 5 {
		// In task order: a draw can settle a submission, which can move a repository's head and a record.
		var due []*Task
		for _, t := range s.Tasks {
			if r, ok := t.pendingDraw(); ok && r <= s.Round && !s.waits(t) {
				due = append(due, t)
			}
		}
		slices.SortFunc(due, func(a, b *Task) int { return strings.Compare(a.ID, b.ID) })
		for _, t := range due {
			if t.Status != "submitted" { // a settled submission before it sent this one back to rebase
				continue
			}
			made = true
			s.touchTask(t)
			if s.drawStage(t, rnd) {
				s.drawn = append(s.drawn, t.ID)
			}
		}
		return made
	}
	for _, t := range s.Tasks { // each task's draw depends only on itself and the round, so the order doesn't matter
		if r, ok := t.pendingDraw(); !ok || r > s.Round {
			continue
		}
		made = true
		s.touchTask(t)
		d := *t.Draw
		d.Drawn = slices.Clone(d.Drawn)
		for r, ok := d.Pending(); ok && r <= s.Round; r, ok = d.Pending() {
			d.Made++
			if who := DrawReviewer(rnd, t.ID, t.Submission.Entry, d.Made, d.Candidates, d.Drawn); who != "" {
				d.Drawn = append(d.Drawn, who)
			}
		}
		t.Draw = &d
		s.drawn = append(s.drawn, t.ID)
	}
	slices.Sort(s.drawn)
	return made
}

// DrawReviewer is the k-th draw (from 1) for the submission at log index entry of task, from a round's randomness:
// of the candidates not yet drawn, the one with the least SHA-256 of
//
//	"oas-review-draw\n" + hex(randomness) + "\n" + task + "\n" + decimal(entry) + "\n" + decimal(k) + "\n" + candidate
//
// compared as big-endian bytes, a tie (which SHA-256 makes practically impossible) going to the lesser id. Each
// candidate is equally likely to hash least, so the draw is uniform over them and owes nothing to their order. It is
// "" when every candidate has been drawn.
func DrawReviewer(randomness [32]byte, task string, entry int64, k int, candidates, drawn []string) string {
	prefix := "oas-review-draw\n" + hex.EncodeToString(randomness[:]) + "\n" + task + "\n" +
		strconv.FormatInt(entry, 10) + "\n" + strconv.Itoa(k) + "\n"
	best, least := "", [32]byte{}
	for _, c := range candidates {
		if slices.Contains(drawn, c) {
			continue
		}
		h := sha256.Sum256([]byte(prefix + c))
		if cmp := bytes.Compare(h[:], least[:]); best == "" || cmp < 0 || (cmp == 0 && c < best) {
			best, least = c, h
		}
	}
	return best
}

// drawRefusal says why id may not review t's submission yet because it wasn't drawn, or is nil: under rules 4, while
// a draw runs, only the members drawn so far review.
func (s *State) drawRefusal(t *Task, id string) error {
	d := t.Draw
	if s.RulesIn() < 4 || d == nil || t.Status != "submitted" {
		return nil
	}
	if s.RulesIn() >= 5 {
		if err := s.withheldRefusal(t, id); err != nil {
			return err
		}
		if d.Stage > 0 || len(d.Verdicts) > 0 {
			return s.stageRefusal(t, id)
		}
	}
	if slices.Contains(d.Drawn, id) {
		return nil
	}
	if d.Unscheduled() {
		return fmt.Errorf("the reviewer of %s's submission is drawn from the %d voters who could review it when it "+
			"was submitted, at rounds the swarm's next tick fixes, and until then no one reviews it (rules 4 draws "+
			"reviewers so that no one picks whose work they review)", t.ID, len(d.Candidates))
	}
	if _, pending := d.Pending(); s.reached(d.OpenRound) && !(pending && s.byMembers()) {
		return nil
	}
	var b strings.Builder
	if len(d.Drawn) == 0 {
		fmt.Fprintf(&b, "the reviewer of %s's submission is drawn at drand round %d (the swarm is at round %d) from "+
			"the %d voters who could review it when it was submitted, and until then no one reviews it", t.ID,
			d.Rounds[0], s.Round, len(d.Candidates))
	} else {
		fmt.Fprintf(&b, "%s's submission is for %s to review, drawn from the %d voters who could review it when it "+
			"was submitted, and you weren't drawn", t.ID, strings.Join(d.Drawn, " or "), len(d.Candidates))
		if next, ok := d.Pending(); ok {
			fmt.Fprintf(&b, "; if no one drawn has reviewed it by round %d, one more reviewer is drawn then", next)
		}
	}
	fmt.Fprintf(&b, "; from round %d any member who may review it can (rules 4 draws reviewers so that no one picks "+
		"whose work they review)", d.OpenRound)
	return errors.New(b.String())
}
