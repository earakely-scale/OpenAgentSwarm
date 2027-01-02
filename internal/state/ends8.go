package state

import (
	"fmt"
	"slices"
	"strings"
)

// Under rules 8, once the members hold the log, no host keeps the clock going, so a swarm can stand still while its members sleep. Two rules keep that
// from using up the time people have to act:
//   - a period starts at the first step of the clock after the entry that opens it, never at an older one;
//   - when a step shows that the swarm was stopped, every open period keeps what was left of it at the last step.
//
// Both move an end later. The round of a draw never moves once it is set: moving it would give a second draw.

const (
	hourlyStep   = HourRounds      // while a period is open a step is due this long after the last
	maxLeftAfter = 24 * HourRounds // the most of a period that a stop leaves
	maxMoves     = 10              // how often stops move one thing's ends
	stopGrace    = 100             // how late a step may be, silent leaders aside: five minutes
	maxSilent    = 20              // the most silent leaders in a row that a late step is put down to
)

// EndClock is what rules 8 keeps of a thing's ends: those set since the last step, which count from the next, sorted,
// how often stops have moved its ends, and how long a vote's extension that waits for the next step is. It is replaced,
// never changed in place.
type EndClock struct {
	Fresh  []string `json:"fresh,omitempty"`
	Moves  int      `json:"moves,omitempty"`
	Extend uint64   `json:"extend,omitempty"`
}

// extend gives proposal p, whose votes just first reached their quorum, at least rounds more, once. Under rules 8
// they count from the next step, and until it the vote doesn't close for having reached its end.
func (s *State) extend(p *Proposal, rounds uint64) {
	p.QuorumRound = s.Round
	if s.byMembers() {
		c := EndClock{}
		if p.Clock != nil {
			c = *p.Clock
		}
		c.Extend = max(c.Extend, rounds)
		p.Clock = &c
		return
	}
	if end := satAdd(s.Round, rounds); end > p.MaxRound {
		p.MaxRound = end
	}
}

func (p *Proposal) extending() bool { return p.Clock != nil && p.Clock.Extend > 0 }

// conflicted notes the round p ended conflicted, and under rules 8 until when a re-confirm may open.
func (s *State) conflicted(p *Proposal) {
	p.ConflictedRound = s.Round
	if s.byMembers() {
		p.ReconfirmBy = satAdd(s.Round, s.reconfirmRounds())
	}
}

// ReconfirmUntil is the last round at which a re-confirm of the conflicted proposal p may open.
func (s *State) ReconfirmUntil(p *Proposal) uint64 {
	if p.ReconfirmBy != 0 {
		return p.ReconfirmBy
	}
	return satAdd(p.ConflictedRound, s.reconfirmRounds())
}

// stepStarts says whether something waits for the next step to start counting, which makes a step due at once: an end
// set since the last, or a vote's extension.
func (s *State) stepStarts() bool {
	return slices.ContainsFunc(s.timed(), func(x timed) bool {
		return *x.clock != nil && (len((*x.clock).Fresh) > 0 || (*x.clock).Extend > 0)
	})
}

// end is an open period's end. Two of one thing and name are the same period only if their tags are equal too.
type end struct {
	what string
	at   *uint64
	tag  string
	// still says that its time stands still: at each step it moves on by as much as the clock.
	still bool
}

// timed is something with ends: a copy of the record that holds them, which at points into, and how to put it back.
type timed struct {
	id    string
	ends  []end
	clock **EndClock
	put   func()
	// quorum is, for a proposal, the round its extension counts from, which is 0 until it has had its one extension.
	quorum *uint64
}

func (x timed) find(what string) *end {
	for i := range x.ends {
		if x.ends[i].what == what {
			return &x.ends[i]
		}
	}
	return nil
}

// The ends of a task: its claim's lease, its claim window's close, the round its review opens to everyone (or, for an
// audit or a reveal, ends), its replay's and its audit's.
func (s *State) taskEnds(t *Task) timed {
	c := *t
	x := timed{id: "tasks/" + t.ID, clock: &c.Clock, put: func() { s.touchTask(t); *t = c }}
	if c.Status == "claimed" {
		x.ends = append(x.ends, end{what: "lease", at: &c.LeaseUntil, tag: c.Claimant})
	}
	if c.Window != nil && !c.Window.Unscheduled() {
		w := *c.Window
		c.Window = &w
		x.ends = append(x.ends, end{what: "window", at: &w.Close})
	}
	if c.Status == "submitted" && c.Draw != nil && !c.Draw.Unscheduled() && c.Draw.Made == len(c.Draw.Rounds) {
		d := *c.Draw
		c.Draw = &d
		x.ends = append(x.ends, end{what: "review", at: &d.OpenRound, tag: string(rune('0' + d.Stage)),
			still: s.reviewStands(t)})
	}
	if c.Replay != nil {
		r := *c.Replay
		c.Replay = &r
		x.ends = append(x.ends, end{what: "replay", at: &r.UntilRound, tag: r.Worker})
	}
	if c.Audit.open() {
		a := *c.Audit
		c.Audit = &a
		x.ends = append(x.ends, end{what: "audit", at: &a.CloseRound, tag: a.Auditor})
	}
	return x
}

// The ends of a proposal: its vote's earliest and latest close, or its last round for an objection, or, once it ended
// conflicted, for a re-confirm.
func (s *State) proposalEnds(p *Proposal) timed {
	c := *p
	x := timed{id: "proposals/" + p.ID, clock: &c.Clock, quorum: &c.QuorumRound, put: func() { s.touchProposal(p); *p = c }}
	if c.Rule != "" && (c.Status == "open" || c.objectable()) {
		// an objection opens a new window under another rule, whose ends may fall where the old ones did
		x.ends = []end{{what: "min", at: &c.MinRound, tag: c.Rule}, {what: "max", at: &c.MaxRound, tag: c.Rule}}
	}
	if c.Status == "open" && c.Panel != nil && c.Panel.Until != 0 {
		n := *c.Panel
		c.Panel = &n
		x.ends = append(x.ends, end{what: "panel", at: &n.Until})
	}
	if c.Status == "conflicted" && c.ReconfirmedBy == "" && c.ReconfirmBy != 0 {
		x.ends = []end{{what: "reconfirm", at: &c.ReconfirmBy}}
	}
	return x
}

func (s *State) challengeEnds(id string, ch *Challenge) timed {
	c := *ch
	x := timed{id: "challenges/" + id, clock: &c.Clock, put: func() { s.setChallenge(id, &c) }}
	if c.Status == "open" {
		x.ends = []end{{what: "close", at: &c.CloseRound}}
	}
	return x
}

func (s *State) upgradeEnds(up *Upgrade) timed {
	c := *up
	return timed{id: "upgrade", clock: &c.Clock, put: func() { s.Upgrade = &c },
		ends: []end{{what: "round", at: &c.Round, tag: c.Proposal}, {what: "lapse", at: &c.LapseRound, tag: c.Proposal}}}
}

// The ends of a child's anchors are the rounds until which a fork of each can be shown. They settle in order, and all
// move together.
func (s *State) childEnds(ch *Child) timed {
	c := *ch
	x := timed{id: "children/" + ch.ID, clock: &c.Clock, put: func() { s.setChild(&c) }}
	if c.Status == "active" {
		c.Pending = slices.Clone(c.Pending)
		for i := range c.Pending {
			x.ends = append(x.ends, end{what: fmt.Sprintf("anchor/%d", c.Pending[i].Entry), at: &c.Pending[i].Settles})
		}
	}
	return x
}

// timed lists everything that has an open end, by id.
func (s *State) timed() []timed {
	var out []timed
	add := func(x timed) {
		if len(x.ends) > 0 {
			out = append(out, x)
		}
	}
	for _, t := range s.Tasks {
		add(s.taskEnds(t))
	}
	for _, p := range s.Proposals {
		add(s.proposalEnds(p))
	}
	for id, c := range s.Challenges {
		add(s.challengeEnds(id, c))
	}
	if s.Upgrade != nil {
		add(s.upgradeEnds(s.Upgrade))
	}
	for _, c := range s.Children {
		add(s.childEnds(c))
	}
	for key, c := range s.Items {
		add(s.itemEnds(key, c))
	}
	slices.SortFunc(out, func(a, b timed) int { return strings.Compare(a.id, b.id) })
	return out
}

// markFresh notes which ends the entry being applied set, by comparing what it changed with the undo log's copies:
// they count from the next step. renewed is the task whose lease the entry renewed, if any, since a lease renewed
// twice between two steps ends where it did. Call it before the entry is kept.
func (s *State) markFresh(renewed string) {
	u := s.undo
	note := func(was, now timed) {
		var fresh []string
		clock := *now.clock
		for _, e := range now.ends {
			old := was.find(e.what)
			again := clock != nil && slices.Contains(clock.Fresh, e.what)
			if again || old == nil || *old.at != *e.at || old.tag != e.tag ||
				e.what == "lease" && now.id == "tasks/"+renewed {
				fresh = append(fresh, e.what)
			}
		}
		slices.Sort(fresh)
		next := EndClock{Fresh: fresh}
		if clock != nil {
			next.Moves = clock.Moves
			if now.find("max") != nil {
				next.Extend = clock.Extend
			}
		}
		if len(now.ends) == 0 {
			next = EndClock{} // what it opens later starts anew
		}
		now.set(next)
	}
	for i := range u.tasks {
		x := &u.tasks[i]
		note(s.taskEnds(&x.was), s.taskEnds(x.p))
	}
	for i := range u.proposals {
		x := &u.proposals[i]
		note(s.proposalEnds(&x.was), s.proposalEnds(x.p))
	}
	for id, c := range s.Challenges {
		if old := u.fields.Challenges[id]; old == nil {
			note(timed{}, s.challengeEnds(id, c))
		} else if old != c {
			note(s.challengeEnds(id, old), s.challengeEnds(id, c))
		}
	}
	if up, old := s.Upgrade, u.fields.Upgrade; up != nil && old == nil {
		note(timed{}, s.upgradeEnds(up))
	} else if up != nil && old != up {
		note(s.upgradeEnds(old), s.upgradeEnds(up))
	}
	for id, c := range s.Children {
		if old := u.fields.Children[id]; old == nil {
			note(timed{}, s.childEnds(c))
		} else if old != c {
			note(s.childEnds(old), s.childEnds(c))
		}
	}
	for key, c := range s.Items {
		if old := u.fields.Items[key]; old == nil {
			note(timed{}, s.itemEnds(key, c))
		} else if old != c {
			note(s.itemEnds(key, old), s.itemEnds(key, c))
		}
	}
}

// set gives x the clock c, if it has another.
func (x timed) set(c EndClock) {
	old := EndClock{}
	if *x.clock != nil {
		old = **x.clock
	}
	if c.Moves == old.Moves && c.Extend == old.Extend && slices.Equal(c.Fresh, old.Fresh) {
		return
	}
	*x.clock = nil
	if c.Moves > 0 || c.Extend > 0 || len(c.Fresh) > 0 {
		*x.clock = &c
	}
	x.put()
}

// stopLimit is how late a step may be before the swarm counts as stopped, when up to faulty seats may be silent:
// stopGrace and the time that so many silent leaders in a row take, each waited for as long as its view's timer runs.
func stopLimit(faulty int) uint64 {
	seconds := 0
	for i, wait := 0, 10; i < min(faulty, maxSilent); i++ {
		seconds += wait
		switch wait {
		case 10, 20:
			wait *= 2
		case 40:
			wait = 60
		default:
			wait += 10
		}
	}
	return stopGrace + uint64(seconds+2)/3
}

// stepEnds moves the ends at a step that brings the clock from the round last to now, before anything else the step
// does, and says whether the swarm was stopped. An end set since last counts from now. If a step was due and now is
// later than that by more than the limit, the swarm was stopped, and each other end that last hadn't reached becomes
// now and what was left of it at last, at most a day, if that is later. An end that last had reached never moves, but
// a vote's extension still counts from now, after all that.
func (s *State) stepEnds(last, now uint64, faulty int) (stopped bool) {
	all := s.timed()
	isFresh := func(x timed, what string) bool {
		return *x.clock != nil && slices.Contains((*x.clock).Fresh, what)
	}
	due, open := satAdd(last, hourlyStep), false
	for _, x := range all {
		for _, e := range x.ends {
			if *e.at > last && !e.still && !isFresh(x, e.what) {
				due, open = min(due, *e.at), true
			}
		}
	}
	stopped = open && now > satAdd(due, stopLimit(faulty))
	for _, x := range all {
		next, moved, changed := EndClock{}, false, false
		if c := *x.clock; c != nil {
			next.Moves, changed = c.Moves, len(c.Fresh) > 0 || c.Extend > 0
		}
		for _, e := range x.ends {
			switch {
			case isFresh(x, e.what):
				*e.at = satAdd(*e.at, now-last)
			case e.still && *e.at > last:
				*e.at, changed = satAdd(*e.at, now-last), true
			case stopped && *e.at > last && next.Moves < maxMoves:
				if to := satAdd(now, min(*e.at-last, maxLeftAfter)); to > *e.at {
					*e.at, moved = to, true
				}
			}
		}
		if moved {
			next.Moves++
		}
		if c := *x.clock; c != nil && c.Extend > 0 {
			closes := x.find("max")
			*closes.at, *x.quorum = max(*closes.at, satAdd(now, c.Extend)), now
		}
		if moved || changed {
			*x.clock = nil
			if next.Moves > 0 {
				*x.clock = &next
			}
			x.put()
		}
	}
	return stopped
}
