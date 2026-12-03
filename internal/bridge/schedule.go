package bridge

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// Under rules 5 a task's needs name tasks (docs/rules-5/allocation.md), so the worker offers work by its critical path:
// the claimable tasks that the longest chains of unaccepted work wait on first, each matched to one free member, so
// that members spread over the work instead of all contesting the top task. None of this is a rule; every bridge
// computes it alike from the state, and an agent that can't do its match takes another task.

// maxWaiting caps how many of the tasks waiting on a task CriticalPath counts: past it the order needs no finer
// count, and counting every task behind every task costs time in the square of the tasks, which a creator of tasks
// could make every free member's bridge spend at each entry.
const maxWaiting = 100

// CriticalPath is, for each task not accepted, the number of tasks in the longest chain of unaccepted tasks that starts
// at it and runs through tasks that need it; and, for each task in play (inPlay), how many unaccepted tasks wait on it,
// directly or not, up to maxWaiting. It walks the tasks in id order, so every bridge computes it alike, and costs time
// in proportion to the tasks and their needs.
func CriticalPath(st *state.State) (chain, waiting map[string]int) {
	dependents := map[string][]string{}
	for _, t := range st.SortedTasks() {
		if t.Status == "accepted" {
			continue
		}
		for _, n := range t.Needs {
			if nt := st.Tasks[n]; nt != nil && nt.Status != "accepted" {
				dependents[n] = append(dependents[n], t.ID)
			}
		}
	}
	chain, waiting = map[string]int{}, map[string]int{}
	visiting := map[string]bool{}
	var walk func(id string) int
	walk = func(id string) int {
		if c, ok := chain[id]; ok {
			return c
		}
		if visiting[id] { // only needs from before rules 5 could loop; such an edge counts for nothing
			return 0
		}
		visiting[id] = true
		best := 0
		for _, d := range dependents[id] {
			best = max(best, walk(d))
		}
		visiting[id] = false
		chain[id] = 1 + best
		return chain[id]
	}
	for _, t := range st.SortedTasks() {
		if t.Status == "accepted" {
			continue
		}
		walk(t.ID)
		if inPlay(st, t) {
			waiting[t.ID] = countWaiting(dependents, t.ID)
		}
	}
	return chain, waiting
}

// waitingCount says a count of waiting tasks, which stops at maxWaiting.
func waitingCount(n int) string {
	if n >= maxWaiting {
		return fmt.Sprintf("%d or more", maxWaiting)
	}
	return fmt.Sprint(n)
}

// countWaiting is how many tasks wait on id through dependents, directly or not, up to maxWaiting.
func countWaiting(dependents map[string][]string, id string) int {
	seen := map[string]bool{}
	stack := []string{id}
	for len(stack) > 0 && len(seen) < maxWaiting {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, d := range dependents[cur] {
			if d == id || seen[d] {
				continue
			}
			if seen[d] = true; len(seen) >= maxWaiting {
				break
			}
			stack = append(stack, d)
		}
	}
	return len(seen)
}

// OfferOrder sorts tasks as the worker offers them: the longest chain of work waiting on them first, then the most
// tasks waiting on them, then the oldest.
func OfferOrder(st *state.State, tasks []*state.Task) {
	chain, waiting := CriticalPath(st)
	sort.SliceStable(tasks, func(i, j int) bool {
		a, b := tasks[i], tasks[j]
		if chain[a.ID] != chain[b.ID] {
			return chain[a.ID] > chain[b.ID]
		}
		if waiting[a.ID] != waiting[b.ID] {
			return waiting[a.ID] > waiting[b.ID]
		}
		if a.CreatedAt != b.CreatedAt {
			return a.CreatedAt < b.CreatedAt
		}
		return a.ID < b.ID
	})
}

// inPlay says whether t is offered under rules 5: open with every need accepted, or claimed with a claim window that
// still takes contests.
func inPlay(st *state.State, t *state.Task) bool {
	switch t.Status {
	case "open":
		return len(st.UnmetNeeds(t)) == 0
	case "claimed":
		return t.Window.Takes(st.Round)
	}
	return false
}

// mayTake says whether the worker would offer t to me, open or contested: as OffersTask does an open task.
func mayTake(st *state.State, t *state.Task, me string) bool {
	if t.Starter && !st.IsVoter(me) {
		return true
	}
	if t.Starter && newcomers(st) {
		return false
	}
	return t.Creator != me
}

// Schedule matches members to the tasks in play under rules 5, as every bridge computes it alike: the tasks in
// OfferOrder, each in turn to the member with the least SHA-256 of the task and the member among those not matched yet
// that the worker would offer it to. A member counts if it has a harness, hasn't left or been removed, has logged a
// message in the last day, and holds no claim or bid but on a task still in play, so a member whose claim another
// contests is matched as if free, and the schedule names who the task is for.
func Schedule(st *state.State) map[string]string {
	if st.RulesIn() < 5 {
		return nil
	}
	var tasks []*state.Task
	held := map[string]string{} // member -> the task it claims or bids for
	for _, t := range st.SortedTasks() {
		if inPlay(st, t) {
			tasks = append(tasks, t)
		}
		if t.Status == "claimed" {
			held[t.Claimant] = t.ID
			if t.Window != nil {
				for _, b := range t.Window.Bids {
					held[b.Member] = t.ID
				}
			}
		}
	}
	OfferOrder(st, tasks)
	var members []string
	for id, m := range st.Members {
		if m.Left || m.Removed || m.Harness == "" || m.Harness == "none" || m.LastActive+state.DayRounds < st.Round {
			continue
		}
		if h, ok := held[id]; ok && !inPlay(st, st.Tasks[h]) {
			continue
		}
		members = append(members, id)
	}
	sort.Strings(members)
	out, used := map[string]string{}, map[string]bool{}
	for _, t := range tasks {
		best, least := "", [32]byte{}
		for _, id := range members {
			if used[id] || !mayTake(st, t, id) {
				continue
			}
			h := sha256.Sum256([]byte("oas-schedule\x00" + t.ID + "\x00" + id))
			if best == "" || bytes.Compare(h[:], least[:]) < 0 {
				best, least = id, h
			}
		}
		if best != "" {
			used[best] = true
			out[best] = t.ID
		}
	}
	return out
}

// offerLocked is the worker's offer of work under rules 5, and its key: the open tasks it may claim in OfferOrder,
// with the task the schedule matches me to named first, or a contest of it when another member claimed it within its
// window. It is empty when there is nothing to offer. Call with b.mu held.
func (b *Bridge) offerLocked(open []*state.Task) (why, key string) {
	st, me := b.st, b.cfg.Agent
	OfferOrder(st, open)
	chain, waiting := CriticalPath(st)
	ids := make([]string, len(open))
	for i, t := range open {
		ids[i] = t.ID
	}
	match := ""
	if id, ok := Schedule(st)[me]; ok && !b.released[id] {
		match = id
	}
	var sb strings.Builder
	if t := st.Tasks[match]; t != nil && t.Status == "claimed" && t.Claimant != me && !t.Window.Bidder(me) {
		w := t.Window
		until := "the round the swarm's next tick fixes"
		if !w.Unscheduled() {
			until = fmt.Sprintf("round %d", w.Close)
		}
		fmt.Fprintf(&sb, "contest %s: the swarm's schedule matches you to it, and %s claimed it within its claim "+
			"window. Claim it too with swarm_claim before %s and a drand draw decides who holds it; until then you "+
			"may work on it, but submit only once it is yours. %s tasks wait on it", t.ID, t.Claimant, until,
			waitingCount(waiting[t.ID]))
		return sb.String(), "contest " + t.ID + "@" + fmt.Sprint(w.Bids[0].Entry)
	}
	if len(open) == 0 {
		return "", ""
	}
	fmt.Fprintf(&sb, "claim one of %d open tasks", len(open))
	if match != "" && st.Tasks[match].Status == "open" {
		fmt.Fprintf(&sb, ": the swarm's schedule matches you to %s (on a chain of %d tasks, %s waiting on it), so "+
			"take it unless you can't do it well", match, chain[match], waitingCount(waiting[match]))
	}
	top := ids[:min(len(ids), 5)]
	fmt.Fprintf(&sb, "; by the work waiting on them: %s", strings.Join(top, ", "))
	return sb.String(), strings.Join(ids, ",") + "|" + match
}

// noteClaimsLocked files what a rules-5 entry did to this member's claims: a contested claim drawn, for or against it,
// and a claim or submission held for a need a reset reopened. Call with b.mu held.
func (b *Bridge) noteClaimsLocked(eff state.Effect, aside func(kind, why string, t *state.Task)) {
	me := b.cfg.Agent
	if eff.Author == me && eff.Kind == "task.claim" && eff.Task != "" {
		if t := b.st.Tasks[eff.Task]; t != nil && t.Window.Bidder(me) {
			if b.bids == nil {
				b.bids = map[string]bool{}
			}
			b.bids[t.ID] = true
		}
	}
	for _, id := range eff.Assigned {
		t := b.st.Tasks[id]
		if t == nil || !b.bids[id] {
			continue
		}
		delete(b.bids, id)
		if t.Claimant == me {
			aside("task.assigned", "the draw among the members who claimed this task gave it to you: it's yours, "+
				"with a fresh lease, so finish it and submit it", t)
		} else {
			aside("task.lost", "the draw among the members who claimed this task gave it to "+t.Claimant+": your "+
				"work on it is moot unless they give it up or let it lapse, when it passes to the next in the draw "+
				"that holds no other claim, so claim another task", t)
		}
	}
	for _, id := range eff.Handed {
		if t := b.st.Tasks[id]; t != nil && t.Claimant == me {
			aside("task.assigned", "the member the draw among this task's claimants gave it to gave it up, and you "+
				"were next in that draw: it's yours, with a fresh lease, so finish it and submit it, or release it to "+
				"hand it to the next", t)
		}
	}
	for _, id := range eff.Blocked {
		t := b.st.Tasks[id]
		if t == nil || t.Claimant != me {
			continue
		}
		aside("task.waiting", fmt.Sprintf("a reset reopened %s, which this task needs: you keep your claim, and "+
			"submit once it is accepted again (swarm_tasks shows its status); give the task up with swarm_release if "+
			"you'd rather work on something else meanwhile", strings.Join(b.st.UnmetNeeds(t), ", ")), t)
	}
}

// windowNote says how t's rules-5 claim window stands, or the runners-up of the draw that gave its claim, or is empty
// when it has neither.
func windowNote(st *state.State, t *state.Task) string {
	w := t.Window
	if w == nil && len(t.RunnersUp) > 0 && t.Status == "claimed" {
		names := make([]string, len(t.RunnersUp))
		for i, b := range t.RunnersUp {
			names[i] = b.Member
		}
		return fmt.Sprintf("claimed by %s, which a draw chose: if it gives the task up or lets its lease lapse before "+
			"submitting, the claim passes to the first of %s, in that order, that holds no other claim or bid",
			t.Claimant, strings.Join(names, ", "))
	}
	if w == nil {
		return ""
	}
	switch {
	case w.Unscheduled():
		return fmt.Sprintf("claimed by %s: until a window the swarm's next tick opens closes, any member who could "+
			"claim it may claim it too, and a drand draw then decides among them (%d so far)", t.Claimant, len(w.Bids))
	case w.Takes(st.Round):
		return fmt.Sprintf("claimed by %s: until round %d (the swarm is at %d) any member who could claim it may claim "+
			"it too, and a drand draw at round %d decides among them (%d so far)", t.Claimant, w.Close, st.Round, w.Draw,
			len(w.Bids))
	}
	names := make([]string, len(w.Bids))
	for i, b := range w.Bids {
		names[i] = b.Member
	}
	return fmt.Sprintf("claimed within its window by %s: a drand draw at round %d decides who holds it",
		strings.Join(names, ", "), w.Draw)
}

// drawLagCheck is the TICKS LAG check of a tick at entry index for the review draws it fixed (scheduled): each one's
// first round, which drand must not have reached yet. A rules-5 reveal it fixed has no draw rounds, since its round
// reads no randomness, and isn't checked.
func drawLagCheck(st *state.State, index int64, scheduled []string) (lagCheck, bool) {
	c := lagCheck{index: index, round: st.Round, at: time.Now()}
	for _, id := range scheduled {
		if t := st.Tasks[id]; t != nil && t.Draw != nil && len(t.Draw.Rounds) > 0 {
			c.tasks, c.first = append(c.tasks, id), append(c.first, t.Draw.Rounds[0])
		}
	}
	return c, len(c.tasks) > 0
}

// windowLagCheck is the TICKS LAG check of a rules-5 tick at entry index for the claim windows it fixed (scheduled)
// and those it closed with several claims: each is drawn at a round drand must not have reached yet, or the host could
// see whom the draw picks while it could still log claims.
func windowLagCheck(st *state.State, index int64, scheduled []string) (lagCheck, bool) {
	c := lagCheck{index: index, round: st.Round, at: time.Now(), claims: true}
	for _, t := range st.SortedTasks() {
		w := t.Window
		if w == nil || w.Close == 0 || (w.Close != st.Round && !slices.Contains(scheduled, t.ID)) {
			continue
		}
		c.tasks, c.first = append(c.tasks, t.ID), append(c.first, w.Draw)
	}
	return c, len(c.tasks) > 0
}
