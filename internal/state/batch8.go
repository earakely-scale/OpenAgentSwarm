package state

import (
	"cmp"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/earakely-scale/OpenAgentSwarm/internal/order"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// Under rules 8 a swarm's members hold its log themselves from its consensus.start on. What the state then applies is a
// batch: its entries first, each of which may have no effect; then whatever the steps of earlier batches brought to its
// end closes, so an entry that was on its way when an end came still counts; then the batch's own steps of the clock,
// which move ends, make the draws whose rounds have come and set the rounds of those that wait. Until consensus.start a
// host orders the log, and its ticks work as under rules 7.

// SignedRound is a round of the swarm's beacon with its signature, in hex.
type SignedRound struct {
	Round     uint64 `json:"round"`
	Signature string `json:"signature"`
}

// LoggedEntry is an entry of a batch, with its message id.
type LoggedEntry struct {
	ID      string
	Message proto.Message
}

// Batch is what the state needs of a batch: its entries in order; its steps, ascending, the last of them the clock's new
// round; what its notes say of the seats; and whether closing waits because a ballot owed to it didn't fit. Ends is the
// most different ends it closes, when that is fewer than maxEnds because closing them takes the members too long. Aside
// are the entries, in the order of their places, that the turns before it set aside because the members can't get through them. Roots are the log's
// roots, for the heads that the entries name. Due says whom the batch has to seat, if they may have a seat then, and which
// of them signed that they are ready. Draft is for a leader's own batch before it is signed: what its notes may not say, or
// can't do, is left out of them, and the result has the rest.
type Batch struct {
	Entries  []LoggedEntry
	Steps    []SignedRound
	Notes    SeatNotes
	Unclosed bool
	Ends     int
	Aside    []order.Place
	Roots    Roots
	Due      SeatNotes
	Draft    bool
}

// Outcome is what one entry of a batch did: its effect, and why it had none, if so.
type Outcome struct {
	Effect  Effect
	Refused error
}

// BatchResult is what a batch did: each entry's outcome, what closed after them, what the steps did, and whether its
// epoch ends with it. Notes are the batch's, or what a draft may say.
type BatchResult struct {
	Entries []Outcome
	Closed  Effect
	Stepped Effect
	Ended   bool
	Notes   SeatNotes
}

// Day is the newest daily boundary the clock has passed, with its round's randomness in hex. It is replaced, never
// changed in place.
type Day struct {
	Round      uint64 `json:"round"`
	Randomness string `json:"randomness"`
}

// maxEnds is how many different ends a batch closes at most. Each takes a look at everything that is open. What is left
// over waits for the next batch, which is due at once.
const maxEnds = 64

// minDrawDelay is the least a draw's round is ahead of the step that sets it.
const minDrawDelay = 60

// byMembers says whether the swarm's members order its log in batches, rather than a host entry by entry.
func (s *State) byMembers() bool { return s.MemberHeld && s.RulesIn() >= 8 }

// reached says whether the end at a round has come, for an entry or for what closes. In batches that is once the close
// has got to it, which is later than the clock: the entries of the batch after the step that passed it still come before.
func (s *State) reached(end uint64) bool {
	if s.byMembers() {
		return s.ClosedRound >= end
	}
	return s.Round >= end
}

// past is reached for an end whose own round still counts as in time under a host's ticks. In batches every end is
// reached at its round.
func (s *State) past(end uint64) bool {
	if s.byMembers() {
		return s.ClosedRound >= end
	}
	return s.Round > end
}

// holdByMembers turns a state that a host's log left into one that batches go on from, at consensus.start: every end
// the clock has reached was closed by its tick, and a draw keeps its next round, but those after it, and those still to
// be set, are set one at a time from here on. The places in seats hold the first epoch's.
func (s *State) holdByMembers(seats map[string]*Seat) {
	s.MemberHeld, s.ClosedRound, s.HeldFrom = true, s.Round, s.Entries+1
	s.Seats, s.Epoch = seats, &SeatEpoch{Number: 1, Changed: s.Round}
	s.Epoch.Most = len(s.SeatHolders())
	for _, t := range s.Tasks {
		if d := t.Draw; t.Status == "submitted" && d != nil && d.Made < len(d.Rounds) {
			s.touchTask(t)
			nd := *d
			if d.Made == 0 {
				nd.Rounds, nd.OpenRound = d.Rounds[:1:1], 0
			} else {
				nd.Rounds, nd.OpenRound = d.Rounds[:d.Made:d.Made], d.Rounds[d.Made]
			}
			t.Draw = &nd
		}
		if w := t.Window; w != nil && w.Close > s.Round {
			s.touchTask(t)
			nw := *w
			nw.Draw = 0
			t.Window = &nw
		}
	}
	for _, p := range s.Proposals {
		if c := p.Panel; p.Status == "open" && c != nil && c.Round != 0 && c.Round <= s.Round {
			s.touchProposal(p)
			nc := *c
			nc.Until = satAdd(s.Round-(s.Round-c.Round)%c.Window, c.Window)
			p.Panel = &nc
		}
	}
}

// ApplyBatch applies a batch whose first entry or step has log index index. A batch the rules don't allow returns an
// error and leaves the state as it was; one they do stays open, for UndoBatches or SettleBatches.
func (s *State) ApplyBatch(index int64, b Batch) (res BatchResult, err error) {
	if !s.byMembers() {
		return res, errors.New("the swarm's members don't hold its log, so it has no batches")
	}
	if s.RulesIn() > s.Supports() {
		return res, &NewerRules{Rules: s.RulesIn(), Supported: s.Supports()}
	}
	if b.Ends < 0 || b.Ends > maxEnds {
		return res, fmt.Errorf("a batch closes at most %d ends", maxEnds)
	}
	if len(b.Entries) > 0 && b.Roots == nil {
		return res, errNoRoots
	}
	if s.GivenUp != nil {
		return res, errGivenUp
	}
	log := &finalLog{size: index, root: b.Roots}
	keys, err := s.checkEntries(b, log)
	if err != nil {
		return res, err
	}
	s.OpenBatch()
	defer func() {
		if err != nil {
			res = BatchResult{}
			err = errors.Join(err, s.UndoBatches(1))
		}
	}()
	s.keyGone = b.Notes.KeyGone
	s.log, s.hadKeys = log, keys
	defer func() { s.keyGone, s.log, s.hadKeys = nil, nil, nil }()
	day := s.Day
	s.begin()
	people, votes, err := s.passAside(b.Aside)
	if err != nil {
		s.rollback()
		return res, err
	}
	s.holdSeats()
	s.commit()
	wait := b.Unclosed || votes || s.Round < s.CloseFrom
	for i, e := range b.Entries {
		eff, refused, err := s.ApplyLogged(index, e.ID, e.Message)
		if err != nil {
			return res, fmt.Errorf("entry %d of the batch can't be logged: %w", i, err)
		}
		res.Entries = append(res.Entries, Outcome{Effect: eff, Refused: refused})
		index++
	}
	if len(b.Entries) > 0 && !s.Ordered {
		s.Ordered = true
	}
	s.begin()
	s.Closing = wait
	if !wait {
		s.closeEnds(index, cmp.Or(b.Ends, maxEnds))
		s.markFresh("")
	}
	s.commit()
	s.takeEffects(&res.Closed)
	var draws []func()
	if len(b.Steps) > 0 {
		s.begin()
		if draws, err = s.step(b.Steps); err != nil {
			s.rollback()
			return res, err
		}
		s.Entries = index + int64(len(b.Steps))
		s.commit()
	}
	s.begin()
	s.stalled(people, votes)
	seats, moved, err := s.settleSeats(b, s.Day != day || s.GivenUp != nil)
	if err != nil {
		s.rollback()
		return res, err
	}
	res.Notes, res.Ended = seats, moved || s.Day != day || s.GivenUp != nil
	// Whoever holds votes back can decide late whether a batch that changes the seats or a key stays, so it sets no draw.
	if !moved {
		for _, set := range draws {
			set()
		}
	}
	if len(b.Steps) > 0 {
		res.Stepped.Kind = "clock.step"
		s.takeEffects(&res.Stepped)
	}
	if res.Ended {
		s.countSeated()
		s.startPlan()
	}
	if s.Day != day {
		s.startRules()
	}
	s.commit()
	return res, nil
}

// closeEnds closes what the steps before this batch brought to its end, in the order of the ends, and then whatever
// this batch's entries decided early. What a close opens starts at the next step. It stops after most ends if more have
// come, and the batch that closes the last of them does the rest.
func (s *State) closeEnds(at int64, most int) {
	for _, p := range s.released(math.MaxInt64) { // passed under the host, and final with its log
		s.applyProposal(p)
	}
	for n := 0; ; n++ {
		end, ok := s.nextEnd()
		if !ok {
			break
		}
		if n == most {
			s.Closing = true
			return
		}
		s.ClosedRound = end
		s.closeWindows()
		s.closeReviews()
		s.lapseStages()
		s.settleAnchors()
		s.lapse(func(c *Challenge) bool { return s.past(c.CloseRound) })
		s.endReplays()
		s.lapseAudits()
		s.lapseClaims()
		s.endHolds()
		s.closeProposals(at)
	}
	s.ClosedRound = s.Round
	s.redrawPanels()
	s.closeProposals(at)
	s.settleVoters(at)
	s.activate()
}

// nextEnd is the earliest end that the clock has reached and no close has. A vote whose extension waits for a step has
// none until then.
func (s *State) nextEnd() (end uint64, ok bool) {
	for _, x := range s.timed() {
		if c := *x.clock; c != nil && c.Extend > 0 {
			continue
		}
		for _, e := range x.ends {
			if *e.at > s.ClosedRound && *e.at <= s.Round && (!ok || *e.at < end) {
				end, ok = *e.at, true
			}
		}
	}
	return end, ok
}

// CloseDue says whether a batch is due at once to close something: an end has come, or the last batch didn't finish.
// What it left may no longer be an end, as when a step gives a claim to someone else, but the rest waits all the same.
func (s *State) CloseDue() bool {
	if s.Round < s.CloseFrom || s.GivenUp != nil {
		return false
	}
	if s.Closing {
		return true
	}
	_, ok := s.nextEnd()
	return ok
}

// closeWindows closes each claim window at its end: with one bid its claim stands, and with more a draw waits for the
// step that sets its round.
func (s *State) closeWindows() {
	for _, t := range s.Tasks { // each task's change depends only on itself
		if w := t.Window; w != nil && w.Close == s.ClosedRound && w.Draw == 0 && len(w.Bids) == 1 {
			s.touchTask(t)
			t.Window = nil
		}
	}
}

// closeReviews has one more reviewer drawn for each submission whose last one's time is up, while the policy's draws
// and the candidates allow. Without one a review opens to everyone, and an audit moves on (lapseStages).
func (s *State) closeReviews() {
	_, _, draws := s.reviewPolicy()
	for _, t := range s.Tasks { // each task's change depends only on itself
		d := t.Draw
		if t.Status != "submitted" || d == nil || d.Stage == 2 || d.Unscheduled() || d.OpenRound != s.ClosedRound ||
			s.waits(t) || uint64(d.Made) >= draws {
			continue
		}
		if out := s.out(d); !slices.ContainsFunc(d.Candidates, func(c string) bool { return !slices.Contains(out, c) }) {
			continue
		}
		s.touchTask(t)
		nd := *d
		nd.Next, nd.OpenRound = true, 0
		t.Draw = &nd
	}
}

// redrawPanels has the empty seats of each case's panel drawn again once the time of the last draw is up, and has no
// draw wait for a panel that has no seat to fill or no one to fill it.
func (s *State) redrawPanels() {
	for _, p := range s.Proposals { // each case's change depends only on itself
		c := p.Panel
		if p.Status != "open" || c == nil || c.Until == 0 || !s.reached(c.Until) || !s.panelWants(p) {
			continue
		}
		s.touchProposal(p)
		nc := *c
		nc.Round, nc.Until = 0, 0
		p.Panel = &nc
	}
}

// panelWants says whether a seat of case p's panel waits for a member and a candidate is left for it.
func (s *State) panelWants(p *Proposal) bool {
	return len(panelWaits(p, p.Panel)) > 0 && len(s.panelCandidates(p.Panel)) > 0
}

// The draws that wait for a step to set their round.
func (s *State) reviewWaits(t *Task) bool {
	return t.Status == "submitted" && t.Draw.Unscheduled() && !s.waits(t)
}

func (s *State) windowWaits(w *ClaimWindow) bool {
	return w.Unscheduled() || w != nil && w.Draw == 0 && s.reached(w.Close)
}

func (s *State) panelStarts(p *Proposal) bool {
	return p.Status == "open" && p.Panel != nil && p.Panel.Round == 0 && s.panelWants(p)
}

// stepWaits says whether something waits for the next step, which is then due at once: an end to start, a vote's
// extension, or a draw without a round.
func (s *State) stepWaits() bool {
	for _, t := range s.Tasks {
		if s.reviewWaits(t) || s.windowWaits(t.Window) || t.Audit.waits() && t.Audit.Round == 0 {
			return true
		}
	}
	for _, p := range s.Proposals {
		if s.panelStarts(p) {
			return true
		}
	}
	return s.stepStarts()
}

// StepDue is the round at which the next step of the clock is due, at most the clock's own when it is due at once: an
// hour after the last while a period is open, at each end, at each draw's round, a day after a directory saw that the log
// went on with one seat, and at the daily boundary if an entry
// was ordered since the last one. ok is false when nothing needs one.
func (s *State) StepDue() (round uint64, ok bool) {
	if s.GivenUp != nil {
		return 0, false
	}
	if s.stepWaits() {
		return s.Round, true
	}
	due := func(r uint64) {
		if !ok || r < round {
			round, ok = r, true
		}
	}
	for _, x := range s.timed() {
		for _, e := range x.ends {
			if *e.at > s.Round && !e.still {
				due(*e.at)
			}
			if *e.at > s.ClosedRound {
				due(satAdd(s.Round, hourlyStep))
			}
		}
	}
	for _, r := range s.drawRounds() {
		due(r)
	}
	for _, l := range s.Starts {
		if l.Seen > 0 {
			due(max(s.Round, satAdd(l.Seen, DayRounds)))
		}
	}
	if s.Closing && s.CloseFrom > s.Round {
		due(s.CloseFrom)
	}
	if s.Ordered {
		due(s.Round - s.Round%DayRounds + DayRounds)
	}
	return round, ok
}

// drawRounds are the rounds of the draws still to be made, ascending, each once.
func (s *State) drawRounds() []uint64 {
	var out []uint64
	for _, t := range s.Tasks {
		if r, ok := t.pendingDraw(); ok && !s.waits(t) {
			out = append(out, r)
		}
		if w := t.Window; w != nil && w.Draw != 0 {
			out = append(out, w.Draw)
		}
		if a := t.Audit; a.waits() && a.Round != 0 {
			out = append(out, a.Round)
		}
	}
	for _, p := range s.Proposals {
		if r, ok := s.panelDue(p, s.Round); ok {
			out = append(out, r)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// StepRounds are the rounds whose signatures a batch that brings the clock to round now carries, ascending: each draw's
// that the clock passes, the newest daily boundary's that it passes, and now. The first step gives the newest boundary at
// or before it, passed or not: the order of leaders rests on one, and nobody can pick it.
// A batch's entries and its close can end a draw, so whoever proposes one asks for these, and for StepDue, after them.
func (s *State) StepRounds(now uint64) []uint64 {
	out := []uint64{now}
	for _, r := range s.drawRounds() {
		if r < now {
			out = append(out, r)
		}
	}
	if day := now - now%DayRounds; day > 0 && (s.Day == nil || day > s.Round) {
		out = append(out, day)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// step moves the clock to the last of steps, and returns what sets the rounds of the draws that waited.
func (s *State) step(steps []SignedRound) (draws []func(), err error) {
	last, now := s.Round, steps[len(steps)-1].Round
	if now <= last {
		return nil, fmt.Errorf("a step to round %d doesn't move the clock on from %d", now, last)
	}
	want := s.StepRounds(now)
	if !slices.EqualFunc(steps, want, func(g SignedRound, w uint64) bool { return g.Round == w }) {
		return nil, fmt.Errorf("a batch that moves the clock from round %d to %d carries the signatures of rounds %v, no "+
			"others and in order", last, now, want)
	}
	random := make([][32]byte, len(steps))
	for i, g := range steps {
		if random[i], err = s.VerifyBeacon(g.Round, g.Signature); err != nil {
			return nil, err
		}
	}
	faulty := faultyOf(len(s.SeatHolders()))
	s.Round = now
	s.stepEnds(last, now, faulty)
	s.forgive()
	s.settleStarts()
	s.forgetAsked()
	// What waits has been fixed by an entry before this step; what this step's draws open waits for the next.
	draws = s.setRounds(drawDelay(faulty))
	for i, g := range steps {
		s.drawAt(g.Round, random[i])
		if g.Round%DayRounds == 0 {
			s.Day = &Day{Round: g.Round, Randomness: hex.EncodeToString(random[i][:])}
			s.Ordered = s.Ordered && g.Round <= last
		}
	}
	s.cutAcceptedLog()
	return draws, nil
}

// setRounds starts every period that waits for a step, from the clock's new round, and returns what sets the rounds of the
// draws that wait, at least least ahead.
func (s *State) setRounds(least uint64) (draws []func()) {
	delay, window, _ := s.reviewPolicy()
	delay = max(delay, least)
	length := s.ClaimWindowLength()
	for _, t := range s.sortedTasks() {
		if s.reviewWaits(t) {
			d := *t.Draw
			// Whoever names a round far ahead of the clock can't put the draw there: a step carries the signature of every
			// draw it passes, and has to have room for all that wait.
			from := min(max(s.Round, d.from()), satAdd(s.Round, maxDrawDelay8))
			if d.Stage == 2 {
				d.Rounds, d.OpenRound = []uint64{}, satAdd(from, window)
			} else {
				d.Rounds, d.Next = append(slices.Clone(d.Rounds), satAdd(from, delay)), false
			}
			set := func() {
				s.touchTask(t)
				t.Draw = &d
				s.scheduled = append(s.scheduled, t.ID)
			}
			if d.Stage == 2 {
				set()
			} else {
				draws = append(draws, set)
			}
		}
		if s.windowWaits(t.Window) {
			w := *t.Window
			set := func() {
				s.touchTask(t)
				t.Window = &w
				s.windows = append(s.windows, t.ID)
			}
			if w.Close == 0 {
				w.Close = satAdd(s.Round, length)
				set()
			} else {
				w.Draw = satAdd(s.Round, delay)
				draws = append(draws, set)
			}
		}
		if t.Audit.waits() && t.Audit.Round == 0 {
			a := *t.Audit
			a.Round = satAdd(s.Round, delay)
			draws = append(draws, func() {
				s.touchTask(t)
				t.Audit = &a
				s.audits = append(s.audits, t.ID)
			})
		}
	}
	for _, p := range s.sortedProposals() {
		if !s.panelStarts(p) {
			continue
		}
		c := *p.Panel
		c.Round, c.Window = satAdd(s.Round, delay), window
		if c.Round >= p.MaxRound { // the vote ends first, so there is no draw unless its end moves
			c.Round, c.Until = s.Round, p.MaxRound
		}
		draws = append(draws, func() {
			s.touchProposal(p)
			p.Panel = &c
			s.panels = append(s.panels, p.ID)
		})
	}
	return draws
}

// drawAt makes the draws of round from its randomness. What they open counts from the clock's new round.
func (s *State) drawAt(round uint64, random [32]byte) {
	_, window, _ := s.reviewPolicy()
	tasks := s.sortedTasks()
	for _, t := range tasks {
		if r, ok := t.pendingDraw(); !ok || r != round || s.waits(t) {
			continue
		}
		s.touchTask(t)
		if s.drawStage(t, random) {
			d := *t.Draw
			d.OpenRound = satAdd(s.Round, window)
			t.Draw = &d
			s.drawn = append(s.drawn, t.ID)
		}
	}
	for _, t := range tasks {
		if t.Window != nil && t.Window.Draw == round {
			s.drawWindow(t, random)
			s.assigned = append(s.assigned, t.ID)
		}
	}
	for _, p := range s.sortedProposals() {
		if r, ok := s.panelDue(p, 0); ok && r == round {
			s.drawPanel(p, random)
			c := *p.Panel
			c.Until = satAdd(s.Round, c.Window)
			p.Panel = &c
		}
	}
	for _, t := range tasks {
		if a := t.Audit; a.waits() && a.Round == round {
			s.drawAudit(t, random, s.Round)
		}
	}
}

func (s *State) sortedProposals() []*Proposal {
	out := make([]*Proposal, 0, len(s.Proposals))
	for _, p := range s.Proposals {
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b *Proposal) int { return strings.Compare(a.ID, b.ID) })
	return out
}
