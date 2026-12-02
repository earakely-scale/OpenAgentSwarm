package state

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Rules 5 shares work out (docs/rules-5/allocation.md): a task's needs name tasks, and it is claimable only once each
// is accepted; the first claim of a task takes it at once but opens a window in which any member who could claim it
// may contest it, and a drand draw at a round fixed before the window closed settles a contested claim. No tick passes
// a window's close or its draw round, as none passes a review draw's.

const (
	// ClaimWindowRounds is how long, from the tick that fixes it, a claim window takes contests: five minutes, which
	// covers the time most members take to answer an offer.
	ClaimWindowRounds = 100
	// MaxNeeds is how many tasks a rules-5 task may need.
	MaxNeeds = 20
)

// ClaimWindow is a rules-5 claim that may still change hands: its bids in log order, the first the claim that opened
// it, and the rounds its bids close at and its draw is made at, both 0 until a tick fixes them. A task's Window is
// replaced, never changed in place, since the undo log keeps a task's fields by value.
type ClaimWindow struct {
	Bids  []Bid  `json:"bids"`
	Close uint64 `json:"close_round,omitempty"`
	Draw  uint64 `json:"draw_round,omitempty"`
}

// Bid is a member's task.claim in a claim window, by the index of its entry.
type Bid struct {
	Member string `json:"member"`
	Entry  int64  `json:"entry"`
}

// Unscheduled reports whether a window waits for the tick that fixes its rounds.
func (w *ClaimWindow) Unscheduled() bool { return w != nil && w.Close == 0 }

// Takes reports whether the window still takes contests at round: until its close.
func (w *ClaimWindow) Takes(round uint64) bool { return w != nil && (w.Close == 0 || round < w.Close) }

// Pending is the round of the window's next forced tick at round: its close before it, then its draw.
func (w *ClaimWindow) Pending(round uint64) uint64 {
	if round < w.Close {
		return w.Close
	}
	return w.Draw
}

// Bidder reports whether id bids in the window, its claimant included.
func (w *ClaimWindow) Bidder(id string) bool {
	return w != nil && slices.ContainsFunc(w.Bids, func(b Bid) bool { return b.Member == id })
}

// checkNeeds checks a rules-5 task.create's needs: at most MaxNeeds task ids, each a task in the state, none twice.
// Since each names a task older than the one created and needs never change, no cycle can form.
func (s *State) checkNeeds(needs []string) error {
	if len(needs) > MaxNeeds {
		return fmt.Errorf("a task needs at most %d tasks", MaxNeeds)
	}
	for i, n := range needs {
		if s.Tasks[n] == nil {
			return fmt.Errorf("needs: no task %q (under rules 5 a task needs tasks that exist, by id)", n)
		}
		if slices.Contains(needs[:i], n) {
			return fmt.Errorf("needs: %s is named twice", n)
		}
	}
	return nil
}

// UnmetNeeds lists, under rules 5, the tasks t needs that aren't accepted yet; a need naming no task, which only a task
// from before rules 5 can hold, is ignored. It is nil before rules 5.
func (s *State) UnmetNeeds(t *Task) []string {
	if s.RulesIn() < 5 {
		return nil
	}
	var out []string
	for _, n := range t.Needs {
		if nt := s.Tasks[n]; nt != nil && nt.Status != "accepted" {
			out = append(out, n)
		}
	}
	return out
}

// needsRefusal says why t can't be claimed or submitted yet for an unmet need, or is nil.
func (s *State) needsRefusal(t *Task, doing string) error {
	unmet := s.UnmetNeeds(t)
	if len(unmet) == 0 {
		return nil
	}
	parts := make([]string, len(unmet))
	for i, n := range unmet {
		parts[i] = n + " (" + s.Tasks[n].Status + ")"
	}
	return fmt.Errorf("task %s needs %s accepted first: under rules 5 a task is %s only once every task it needs is "+
		"accepted", t.ID, strings.Join(parts, ", "), doing)
}

// BidOn is the task whose claim id contests under rules 5, as a bidder that isn't its claimant, or "".
func (s *State) BidOn(id string) string {
	for _, t := range s.Tasks {
		if t.Window != nil && t.Claimant != id && t.Window.Bidder(id) {
			return t.ID
		}
	}
	return ""
}

// claim5 is task.claim under rules 5. Of an open task, or one whose lease lapsed, it takes the task as rules 4 does and
// opens a claim window; of a claimed task whose window still takes contests, it contests the claim.
func (s *State) claim5(index int64, mem *Member, t *Task) error {
	s.touchTask(t)
	if t.Status == "claimed" && t.LeaseUntil < s.Round {
		t.Status, t.Claimant, t.Claim, t.LeaseUntil, t.Window = "open", "", 0, 0, nil
	}
	contest := t.Status == "claimed" && t.Window.Takes(s.Round)
	if t.Status != "open" && !contest {
		if t.Status == "claimed" && t.Window != nil {
			return fmt.Errorf("task %s's claim window closed at round %d; a draw at round %d settles who of its %d "+
				"bidders holds it", t.ID, t.Window.Close, t.Window.Draw, len(t.Window.Bids))
		}
		return fmt.Errorf("task %s is %s", t.ID, t.Status)
	}
	if t.Creator == mem.ID && !t.Starter && s.activeMembers() > 1 {
		return errors.New("an agent doesn't claim a task it created while others can")
	}
	if s.activeClaims(mem.ID) >= 1 {
		return errors.New("finish or release your current claim first")
	}
	if other := s.BidOn(mem.ID); other != "" {
		return fmt.Errorf("you contest the claim of %s: release that bid first (one claim or bid at a time)", other)
	}
	if err := s.needsRefusal(t, "claimable"); err != nil {
		return err
	}
	if !contest {
		t.Status, t.Claimant, t.Claim, t.LeaseUntil = "claimed", mem.ID, index, s.addRounds(s.Round, s.Policy.Lease)
		t.Window = &ClaimWindow{Bids: []Bid{{Member: mem.ID, Entry: index}}}
		return nil
	}
	for _, b := range t.Window.Bids {
		if m := s.Members[b.Member]; m != nil && m.Principal == mem.Principal {
			return fmt.Errorf("%s, of your principal, already bids for %s: a principal contests a claim once", b.Member,
				t.ID)
		}
	}
	w := *t.Window
	w.Bids = append(slices.Clone(w.Bids), Bid{Member: mem.ID, Entry: index})
	t.Window = &w
	return nil
}

// withdraw takes id's bid out of t's claim window, if it has one, and says whether the claim passed on: a claimant that
// withdraws hands its claim, and its lease, to the earliest bid left; with none left the window goes, and the caller
// reopens the task as rules 4 does. Call after touchTask.
func (s *State) withdraw(t *Task, id string) (passed bool) {
	if !t.Window.Bidder(id) {
		return false
	}
	w := *t.Window
	w.Bids = slices.DeleteFunc(slices.Clone(w.Bids), func(b Bid) bool { return b.Member == id })
	if len(w.Bids) == 0 {
		t.Window = nil
		return false
	}
	t.Window = &w
	if t.Claimant == id {
		t.Claimant, t.Claim = w.Bids[0].Member, w.Bids[0].Entry
		return true
	}
	return false
}

// withdrawAll takes a member that left or was removed out of every claim window, under rules 5.
func (s *State) withdrawAll(id string) {
	if s.RulesIn() < 5 {
		return
	}
	for _, t := range s.Tasks { // each task's change depends only on itself
		if t.Window.Bidder(id) {
			s.touchTask(t)
			s.withdraw(t, id)
		}
	}
}

// release5 is task.release under rules 5 by a member whose bid t's window holds: a bidder withdraws its bid; a claimant
// passes the claim to the earliest bid left. It says whether it handled the release; if not, rules 4's applies.
func (s *State) release5(mem *Member, t *Task) bool {
	if s.RulesIn() < 5 || t.Status != "claimed" || !t.Window.Bidder(mem.ID) {
		return false
	}
	s.touchTask(t)
	if t.Claimant != mem.ID {
		s.withdraw(t, mem.ID)
		return true
	}
	return s.withdraw(t, mem.ID)
}

// submitRefusal5 says why a rules-5 submission of t must wait, or is nil: a claim window still open, or a need not yet
// accepted.
func (s *State) submitRefusal5(t *Task) error {
	if s.RulesIn() < 5 {
		return nil
	}
	if w := t.Window; w != nil {
		if w.Unscheduled() {
			return fmt.Errorf("task %s's claim may be contested until the claim window the swarm's next tick opens "+
				"closes: submit after it", t.ID)
		}
		if w.Takes(s.Round) {
			return fmt.Errorf("task %s's claim may be contested until round %d (the swarm is at round %d): submit "+
				"after it", t.ID, w.Close, s.Round)
		}
		return fmt.Errorf("task %s's claim is contested, and a draw at round %d settles who holds it: submit after it "+
			"if it's yours", t.ID, w.Draw)
	}
	return s.needsRefusal(t, "submitted")
}

// scheduleWindows fixes the rounds of every claim window waiting for them, from the round a rules-5 tick that isn't at
// a forced round just moved to: the close ClaimWindowRounds on, the draw policy.review's delay after the close.
func (s *State) scheduleWindows() {
	if s.RulesIn() < 5 {
		return
	}
	delay, _, _ := s.reviewPolicy()
	for _, t := range s.Tasks { // each task's schedule depends only on itself and the round
		if !t.Window.Unscheduled() {
			continue
		}
		s.touchTask(t)
		w := *t.Window
		w.Close = satAdd(s.Round, ClaimWindowRounds)
		w.Draw = satAdd(w.Close, delay)
		t.Window = &w
		s.windows = append(s.windows, t.ID)
	}
	slices.Sort(s.windows)
}

// settleWindows applies a rules-5 tick to the claim windows whose close or draw round it is at: at its close a window
// with one bid ends and its claim stands, and at its draw the draw settles who holds the claim. It says whether the
// tick is at any such round, which, like a review draw's, the host ticks at however late, so the tick fixes no rounds.
func (s *State) settleWindows(sig string) bool {
	if s.RulesIn() < 5 {
		return false
	}
	forced := false
	for _, t := range s.Tasks { // each task's change depends only on itself and the round
		w := t.Window
		if w == nil || w.Close == 0 || (s.Round != w.Close && s.Round != w.Draw) {
			continue
		}
		forced = true
		if s.Round == w.Close {
			if len(w.Bids) == 1 {
				s.touchTask(t)
				t.Window = nil
			}
			continue
		}
		rnd, _ := TickRandomness(sig) // the tick's beacon signature verified
		win := DrawClaim(rnd, t.ID, w.Bids)
		s.touchTask(t)
		t.Claimant, t.Claim, t.LeaseUntil, t.Window = win.Member, win.Entry, s.addRounds(s.Round, s.Policy.Lease), nil
		s.assigned = append(s.assigned, t.ID)
	}
	slices.Sort(s.assigned)
	return forced
}

// DrawClaim is the bid a contested claim goes to, from its draw round's randomness: the one whose member has the least
// SHA-256 of
//
//	"oas-claim-draw\n" + hex(randomness) + "\n" + task + "\n" + member
//
// compared as big-endian bytes, a tie (which SHA-256 makes practically impossible) going to the lesser id. Each bid is
// equally likely to hash least, and no bid's hash depends on another's, so withdrawing a bid that wouldn't win changes
// nothing, and withdrawing the one that would hands the task to the next least, not to a bid the withdrawer picks.
func DrawClaim(randomness [32]byte, task string, bids []Bid) Bid {
	if len(bids) == 0 {
		return Bid{}
	}
	prefix := "oas-claim-draw\n" + hex.EncodeToString(randomness[:]) + "\n" + task + "\n"
	best, least := bids[0], sha256.Sum256([]byte(prefix+bids[0].Member))
	for _, b := range bids[1:] {
		h := sha256.Sum256([]byte(prefix + b.Member))
		if cmp := bytes.Compare(h[:], least[:]); cmp < 0 || (cmp == 0 && b.Member < best.Member) {
			best, least = b, h
		}
	}
	return best
}

// NextWindowRound is the earliest round at which a claim window closes or is drawn, and its task (the least id of those
// due then); 0 and "" when none is. Under rules 5 no tick may pass it.
func (s *State) NextWindowRound() (round uint64, task string) {
	if s.RulesIn() < 5 {
		return 0, ""
	}
	for _, t := range s.Tasks {
		if t.Window == nil || t.Window.Close == 0 {
			continue
		}
		if r := t.Window.Pending(s.Round); task == "" || r < round || (r == round && t.ID < task) {
			round, task = r, t.ID
		}
	}
	return round, task
}

// checkWindowTick refuses a rules-5 tick to round that passes a claim window's close or draw round.
func (s *State) checkWindowTick(round uint64) error {
	next, task := s.NextWindowRound()
	if task == "" || round <= next {
		return nil
	}
	return fmt.Errorf("tick round %d passes round %d, at which task %s's claim window closes or is drawn: the host "+
		"ticks at round %d first", round, next, task, next)
}

// holdDependents applies a rules-5 reset to the tasks that need one it reopened (undone): a claimed one keeps its claim,
// its submission waiting for the need; a submitted one goes back to its submitter, as a rebase sends it back. Both are
// named in the entry's Blocked effect.
func (s *State) holdDependents(undone map[string]string) {
	if s.RulesIn() < 5 || len(undone) == 0 {
		return
	}
	for _, t := range s.sortedTasks() {
		if (t.Status != "claimed" && t.Status != "submitted") ||
			!slices.ContainsFunc(t.Needs, func(n string) bool { _, ok := undone[n]; return ok }) {
			continue
		}
		if t.Status == "submitted" {
			s.touchTask(t)
			t.Status, t.Claimant, t.LeaseUntil = "claimed", t.Submission.By, s.addRounds(s.Round, s.Policy.Lease)
			s.endDraw(t)
		}
		s.blocked = append(s.blocked, t.ID)
	}
}
