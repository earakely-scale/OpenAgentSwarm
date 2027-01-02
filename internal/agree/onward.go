package agree

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"time"
)

// Where no quorum is left, more than half of an epoch's seats go on without the rest. Each joins by itself, once the log has
// stood still for as long as a seat may be silent, and signs nothing more in the epoch's views. Those who joined agree on
// the batch to go on from and on who goes on, by votes, skips and finals as in the views, with attempts in their place and
// more than half of the seats as a quorum. Two such majorities may share no honest seat. So before a final they wait, and
// ask all but f of the others.

const (
	drandDown   = time.Minute      // without a new round
	steadyFor   = 10 * time.Minute // of work that gets through, before a stall is over
	hearNow     = 3*pingFast + 5*time.Second
	hurryBefore = 3 * time.Minute // joining, when it starts to ask the others often
	joinedFor   = 30 * time.Second
	leadAfter   = 10 * time.Second // into its attempt, when most of what the others show is there
	heldFor     = time.Minute      // a certificate, before a final
	firstTry    = 2 * time.Minute
	longestTry  = 16 * time.Minute
	lacksFor    = 5 * time.Minute // a batch that it knows enough votes for
	passOn      = 5 * time.Minute // with its votes and no finals, before what an attempt chose goes on into the next
	shareAgain  = 10 * time.Second
	napped      = 30 * time.Second // more of the clock than of the time awake
)

const onwardFile = "onward-"

// tryFor is how long an attempt may take before it is skipped.
func tryFor(attempt uint64) time.Duration { return min(firstTry<<min(attempt-1, 30), longestTry) }

// going is what this seat knows of going on without the rest.
type going struct {
	seen   time.Duration // when it looked last
	from   time.Duration // when this epoch began, if some went on to it without the rest: no wait is older
	due    time.Duration // since when something other than an entry waits; negative if nothing does
	waited time.Duration // how long the log has stood still, with what got through in between
	steady time.Duration
	stuck  bool

	known map[ID]Onward
	joins map[int]Signed
	news  keyring
	joint map[ID]Log // what a start that leaves nobody out makes of the log, or nil if it doesn't fit
	moved map[ID]map[int]Signed
	tries map[uint64]*try
	// agreed is a start that has its finals, while its batch is missing here.
	agreed ID

	joined time.Duration // when it joined, or started again after that
	ready  time.Duration // since when enough have joined
	woke   time.Duration // when the computer last came back from sleep
	slept  bool          // it has come back at all
	// lacks is since when it knows that a batch has enough votes, and not the batch.
	lacks  map[ID]time.Duration
	at     uint64 // the attempt it is in, from 1
	since  time.Duration
	late   bool // it hadn't joined, had slept, or wasn't there shortly before that attempt began
	shared time.Duration
}

// try is what this seat holds of one attempt.
type try struct {
	by map[Kind]map[ID]map[int]Signed // skips under no id
	// got is the start that has its votes, as of gotAt, and inTime says that this was well before the attempt's time was up.
	got    ID
	gotAt  time.Duration
	inTime bool
}

func newGoing() going {
	return going{due: -1, known: map[ID]Onward{}, joins: map[int]Signed{}, news: keyring{}, joint: map[ID]Log{}, moved: map[ID]map[int]Signed{}, tries: map[uint64]*try{}, lacks: map[ID]time.Duration{}}
}

func (g *going) try(attempt uint64) *try {
	t := g.tries[attempt]
	if t == nil {
		t = &try{by: map[Kind]map[ID]map[int]Signed{}}
		g.tries[attempt] = t
	}
	return t
}

// more is how many seats have to go on.
func (p panel) more() int { return p.n/2 + 1 }

// lately notices that the computer slept: the clock went on, and its time awake didn't.
func (a *Core) lately(now time.Duration, round uint64) {
	if a.wall > 0 && round > a.wall {
		gone := time.Duration(round-a.wall)*aRound - (now - a.now)
		if gone > wakes {
			a.blind, a.blindAt, a.sure, a.vouched = true, now, false, nil
		}
		if gone > napped {
			a.on.woke, a.on.slept = now, true
		}
	}
	if round > 0 {
		a.wall = round
	}
}

// storeOn keeps a checked signature about going on.
func (a *Core) storeOn(seat int, s Signed) {
	if s.Kind == Alone {
		a.storeAlone(seat, s)
		return
	}
	if _, ok := a.storedOn(seat, s); !ok && seat != a.me {
		a.lone.worked = a.now
	}
	if s.Kind == Joins {
		if had, ok := a.on.joins[seat]; !ok || a.rank(seat, s.by) > a.rank(seat, had.by) {
			a.on.joins[seat] = s
			a.watch.did(a.now, s.Seat)
		}
		return
	}
	if s.Kind == Moves {
		if _, ok := a.on.moved[s.Batch][seat]; ok || crowded(a.on.moved, seat) {
			return
		}
		a.watch.did(a.now, s.Seat)
		for _, id := range sorted(a.on.moved) {
			if other, ok := a.on.moved[id][seat]; ok {
				a.twice(seat, other, s)
			}
		}
		if a.on.moved[s.Batch] == nil {
			a.on.moved[s.Batch] = map[int]Signed{}
		}
		a.on.moved[s.Batch][seat] = s
		return
	}
	if s.Attempt > a.on.at+viewsAhead {
		return
	}
	t := a.on.try(s.Attempt)
	m := t.by[s.Kind]
	if m == nil {
		m = map[ID]map[int]Signed{}
		t.by[s.Kind] = m
	}
	if had, ok := m[s.Batch][seat]; ok && (had.by == "" || s.by != "") || !ok && crowded(m, seat) {
		return
	}
	a.watch.did(a.now, s.Seat)
	for _, other := range t.of(seat) {
		if s.by == other.by { // a new key knows nothing of what the lost one signed
			a.twice(seat, other, s)
		}
	}
	if m[s.Batch] == nil {
		m[s.Batch] = map[int]Signed{}
	}
	m[s.Batch][seat] = s
}

// of is what it holds of one seat.
func (t *try) of(seat int) (out []Signed) {
	for _, k := range []Kind{Starts, Vote, Holds, Final, Skip} {
		for _, id := range sorted(t.by[k]) {
			if s, ok := t.by[k][id][seat]; ok {
				out = append(out, s)
			}
		}
	}
	return out
}

func (a *Core) storedOn(seat int, s Signed) (Signed, bool) {
	if s.Kind == Alone {
		had, ok := a.lone.starts[seat]
		return had, ok
	}
	if s.Kind == Joins {
		had, ok := a.on.joins[seat]
		return had, ok
	}
	if s.Kind == Moves {
		had, ok := a.on.moved[s.Batch][seat]
		return had, ok
	}
	if t := a.on.tries[s.Attempt]; t != nil {
		had, ok := t.by[s.Kind][s.Batch][seat]
		return had, ok
	}
	return Signed{}, false
}

// learn keeps a start that someone names. Only one that a seat signed something for counts.
func (a *Core) learn(list []Onward) {
	for _, o := range list {
		id := o.ID()
		if _, ok := a.on.known[id]; ok || o.EpochName != a.c.Epoch {
			continue
		}
		for _, s := range a.lone.starts {
			if o.by(s) {
				a.on.known[id] = o
			}
		}
		for _, t := range a.on.tries {
			if slices.ContainsFunc([]Kind{Starts, Vote, Holds, Final}, func(k Kind) bool { return len(t.by[k][id]) > 0 }) {
				a.on.known[id] = o
				break
			}
		}
	}
}

// goingOn looks whether the others went on, whether this seat has to, and does its part.
func (a *Core) goingOn() {
	if a.arrive() {
		return
	}
	a.goAlone()
	if a.parted() {
		return
	}
	a.stalled()
	a.renew()
	a.watch.hurry = a.on.waited+hurryBefore >= a.dropFor() || a.rec.joined() || a.retired != "" || len(a.on.news) > 0
	if !a.signs() {
		return
	}
	switch long := a.mayJoin(); {
	case a.rec.joined():
		if a.rec.Soon && long {
			a.rec.Soon = false
			a.save()
		}
	case !long && !a.everyone():
		return
	default:
		a.rec.Soon = !long
		a.sign(Signed{Kind: Joins})
		a.on.joined = a.now
		a.share(true)
	}
	a.attempt()
	if a.now-a.on.shared >= shareAgain {
		a.on.shared = a.now
		a.share(false)
	}
	if a.now-a.resent >= a.gap {
		a.resent, a.gap = a.now, min(2*a.gap, resendMost)
		a.share(true)
	}
}

func (a *Core) dropFor() time.Duration { return time.Duration(a.final.log.DropAfter()) * aRound }

// stalled counts for how long the log has stood still. Steady work for a while starts that again, and a single batch doesn't.
func (a *Core) stalled() {
	dt := a.now - a.on.seen
	if dt < time.Second && a.on.seen > 0 {
		return
	}
	a.on.seen = a.now
	n := a.final
	stop := time.Duration(n.log.StopLimit()) * aRound
	since, waits := time.Duration(0), false
	for _, w := range a.waiting(n, 0, nil) {
		if at := max(a.entries[w.ID].at, a.on.from); !waits || at < since {
			since, waits = at, true
		}
	}
	// A step, and what needs one, waits only while the beacon's rounds arrive.
	needs := a.stepDue(n) || a.replaces()
	up := a.now-a.beaconAt < drandDown
	tip, known := a.tip()
	switch other := !known || tip != n || n.log.CloseDue() || a.leaving(); {
	case other || needs && up:
		if a.on.due < 0 {
			a.on.due = a.now
		}
	case needs:
		if a.on.due >= 0 {
			a.on.due += dt
		}
		if !waits {
			a.on.stuck = false
			return
		}
	default:
		a.on.due = -1
	}
	if d := a.on.due; d >= 0 && (!waits || d < since) {
		since, waits = d, true
	}
	a.on.stuck = waits && a.now-since > stop
	switch {
	case a.on.stuck:
		a.on.waited, a.on.steady = max(a.on.waited+dt, a.now-since), 0
	case a.on.waited > 0:
		a.on.waited, a.on.steady = a.on.waited+dt, a.on.steady+dt
		if a.on.steady >= max(steadyFor, 2*stop) {
			a.on.waited, a.on.steady = 0, 0
		}
	}
}

// replaces says whether someone's seat has to change: no quorum answers, someone has been silent for too long, or is back.
func (a *Core) replaces() bool {
	there := 1
	for i, s := range a.seats {
		if i != a.me && a.watch.signer(a.now, s.Person, heardWithin) {
			there++
		}
	}
	return there < a.q || slices.ContainsFunc(a.spots, func(s Spot) bool {
		return s.Seated && a.watch.silent(a.now, s.Person) >= a.dropFor() || a.watch.back(a.now, s)
	})
}

// mayJoin says whether this seat gives the epoch up now: the log has stood still for long enough, enough others answer, and
// this isn't the beginning of a cut. Of two seats one goes on alone, or both are there and sign on.
func (a *Core) mayJoin() bool {
	if a.n <= 2 || a.renewed() || !a.on.stuck || a.on.waited < a.dropFor() {
		return false
	}
	there := 1
	for i, s := range a.seats {
		if i != a.me && a.watch.signer(a.now, s.Person, hearNow) {
			there++
		}
	}
	return there >= a.more() && a.justGone() <= a.f
}

// justGone is how many of the others it can't hear, and could less than drop.after ago.
func (a *Core) justGone() (n int) {
	for i, s := range a.seats {
		if gone := a.watch.silent(a.now, s.Person); i != a.me && gone > hearNow && gone < a.dropFor() {
			n++
		}
	}
	return n
}

// started is the batch that a start names, if this seat has checked it and the start fits it.
func (a *Core) started(id ID) (*node, bool) {
	o, ok := a.on.known[id]
	if !ok {
		return nil, false
	}
	if o.plain() {
		return a.last, a.last != nil && id == a.plain().ID()
	}
	n := a.nodes[o.Batch]
	if n == nil || n.status != valid {
		if !a.c.behind(o.Batch) && (n == nil || n.status != invalid) && o.Batch != a.c.Epoch.Start {
			a.want(Want{Batches: []ID{o.Batch}}, o.Batch.String())
		}
		return nil, false
	}
	return n, a.fits(o, n)
}

func (c Config) behind(id ID) bool { _, ok := c.Old(id); return ok }

// fits says whether a start says what is so after its batch. Who goes on had a seat in this epoch,
// and still has one there.
func (a *Core) fits(o Onward, n *node) bool {
	if n.closed && !n.ends || o.Head != n.log.Head() {
		return false
	}
	if o.Alone != nil {
		return a.fitsAlone(o, n)
	}
	if o.Idle {
		return false
	}
	if o.All {
		return a.joint(o, n) != nil
	}
	if !a.most(o, n.log) || len(o.Seats)+len(a.went(n)) < a.more() || len(o.Keys) > 0 {
		return false
	}
	return SeatsHash(o.Seats) == SeatsHash(a.among(n, o.People()))
}

// among are the seats after n of those of these people who have one in this epoch too.
func (a *Core) among(n *node, people []string) (out []Seat) {
	for _, s := range n.log.Seats() {
		if _, ok := a.seat[s.Person]; ok && len(s.Key) > 0 && slices.Contains(people, s.Person) {
			out = append(out, s)
		}
	}
	return out
}

// most says whether a start seats more than half of those who still have a seat after l, or one of two. Otherwise who left
// could leave the log to one dishonest seat alone. Nor does a swarm go on with fewer seats than it set itself.
func (p panel) most(o Onward, l Log) bool {
	stay := 0
	for _, s := range l.Seats() {
		if _, ok := p.seat[s.Person]; ok && len(s.Key) > 0 {
			stay++
		}
	}
	return len(o.Seats) > 0 && len(o.Seats) >= l.Fewest() && (2*len(o.Seats) > stay || stay == 2)
}

// backed says whether a start after l has enough signatures. Whoever lost the seat with what l holds doesn't count, unless
// everyone signed or the next epoch is as the log has it. Who left by themselves does.
func (p panel) backed(o Onward, l Log, by map[int]Signed) bool {
	if o.Alone != nil { // that takes one signature, of its own kind
		return false
	}
	if !p.enough(o, by) || o.plain() || len(by) == p.n {
		return p.enough(o, by)
	}
	if !p.most(o, l) {
		return false
	}
	count := 0
	for i, s := range by {
		who := p.seats[i].Person
		if s.by == "" && (slices.ContainsFunc(l.Seats(), func(x Seat) bool { return x.Person == who && len(x.Key) > 0 }) ||
			slices.ContainsFunc(l.Spots(), func(x Spot) bool { return x.Person == who && x.Went })) {
			count++
		}
	}
	return count >= p.more()
}

// went are the seats of this epoch whose people left by themselves before n's end.
func (a *Core) went(n *node) (people []string) {
	for _, s := range n.log.Spots() {
		if _, ok := a.seat[s.Person]; ok && s.Went {
			people = append(people, s.Person)
		}
	}
	return people
}

// has are the starts that have enough signatures of a kind in an attempt.
func (a *Core) has(k Kind, t *try) (ids []ID) {
	for _, id := range sorted(t.by[k]) {
		if by := t.by[k][id]; a.enough(a.on.known[id], by) {
			if n, ok := a.started(id); ok && a.backed(a.on.known[id], n.log, by) {
				ids = append(ids, id)
			}
		}
	}
	return ids
}

// pick is the newest batch that shows its votes, or as many as an honest seat's: one that voted may have seen a draw's
// result since. known is false while this seat can't tell. For a batch that it has only votes for it waits a while: those who have it
// may be slow. Whoever holds it back on purpose could as well have hidden the votes, and mustn't keep the others from going on.
func (a *Core) pick() (best *node, known bool) {
	if a.last != nil {
		return a.last, true
	}
	for v := a.highest(); v > a.final.view; v-- {
		if id, ok := a.certified(v); ok {
			n := a.nodes[id]
			if n == nil || n.status != valid {
				return nil, false
			}
			return ending(n), true
		}
		t := a.turns[v]
		if t == nil {
			continue
		}
		for _, id := range sorted(t.votes) {
			if len(t.votes[id]) < max(2, a.f+1) {
				continue
			}
			n := a.nodes[id]
			if n == nil || n.status == lacking || n.status == running {
				since, ok := a.on.lacks[id]
				if !ok {
					since, a.on.lacks[id] = a.now, a.now
				}
				if a.now-since < lacksFor {
					if n == nil {
						a.want(Want{Batches: []ID{id}}, id.String())
					}
					return nil, false
				}
				continue
			}
			if n.status == valid && (best == nil || len(t.votes[id]) > len(t.votes[best.id])) {
				best = n
			}
		}
		if best != nil {
			return ending(best), true
		}
	}
	return a.final, true
}

func (a *Core) highest() (v uint64) {
	for w := range a.turns {
		v = max(v, w)
	}
	return v
}

// ending is the batch that ends the epoch, for an empty one that came after it.
func ending(n *node) *node {
	for n.closed && !n.ends && n.parent != nil {
		n = n.parent
	}
	return n
}

// carried are the starts that an attempt has to take over: those with their votes in the newest earlier attempt that has
// any, if all after it were skipped. known is false while this seat can't tell.
func (a *Core) carried(attempt uint64) (ids []ID, known bool) {
	for c := attempt - 1; c > 0; c-- {
		t := a.on.try(c)
		if ids := a.has(Vote, t); len(ids) > 0 {
			return ids, true
		}
		if !a.enough(Onward{}, t.by[Skip][ID{}]) {
			return nil, false
		}
	}
	return nil, true
}

func (a *Core) leads(attempt uint64) int { return a.leaders[(attempt-1)%uint64(len(a.leaders))] }

// shown are the starts that an attempt's leader signed.
func (a *Core) shown(attempt uint64) (ids []ID) {
	for _, id := range sorted(a.on.try(attempt).by[Starts]) {
		if _, ok := a.on.tries[attempt].by[Starts][id][a.leads(attempt)]; ok {
			ids = append(ids, id)
		}
	}
	return ids
}

// attempt does this seat's part in going on.
func (a *Core) attempt() {
	g := &a.on
	if at := a.rec.attempt(); at > g.at { // it started again
		g.at, g.since, g.late = at, a.now, true
	}
	if !a.enough(Onward{}, g.joins) {
		g.ready = a.now
	}
	for {
		// The last to join may sign no final in an attempt that begins with it.
		enough := a.enough(Onward{}, g.joins) && (a.now-g.ready >= heldFor || a.beyond(0) > a.f)
		if g.at > 0 {
			t := g.try(g.at)
			if ids := a.has(Vote, t); len(ids) > 0 && t.got == (ID{}) {
				t.got, t.gotAt, t.inTime = ids[0], a.now, !g.late && a.now-g.since <= tryFor(g.at)-heldFor && !(g.slept && g.woke >= g.since)
			}
			enough = t.got != (ID{}) && (a.now-t.gotAt >= passOn || a.beyond(g.at) > a.f) || a.enough(Onward{}, t.by[Skip][ID{}])
		}
		if !enough {
			break
		}
		g.at, g.since = g.at+1, a.now
		g.late = a.now-g.joined < heldFor || g.slept && a.now-g.woke < heldFor
	}
	if g.at == 0 {
		return
	}
	a.show()
	a.choose()
	if t := g.try(g.at); t.got == (ID{}) && a.now-g.since >= tryFor(g.at) {
		a.say(Signed{Kind: Skip, Attempt: g.at})
	}
	for at := uint64(1); at <= g.at; at++ {
		a.confirm(at)
	}
}

// beyond is how many seats have signed something in a later attempt.
func (a *Core) beyond(attempt uint64) int {
	seats := map[int]bool{}
	for at, t := range a.on.tries {
		if at > attempt {
			for i := range a.seats {
				if !seats[i] && len(t.of(i)) > 0 {
					seats[i] = true
				}
			}
		}
	}
	return len(seats)
}

// say signs something about going on, and sends it with the start it is about.
func (a *Core) say(s Signed) {
	if !a.sign(s) {
		return
	}
	m := Message{Signed: []Signed{a.rec.Signed[len(a.rec.Signed)-1]}}
	if j, _ := a.rec.at(Joins, 0); a.renewed() {
		m.Signed = append(m.Signed, j)
	}
	if o, ok := a.on.known[s.Batch]; ok {
		m.On = []Onward{o}
		for _, t := range list(a.on.try(s.Attempt).by[Starts][s.Batch]) {
			if t.Seat != a.c.Me {
				m.Signed = append(m.Signed, t)
			}
		}
	}
	a.send("", m)
}

// show proposes where to go on from, in this seat's own attempt.
func (a *Core) show() {
	g := &a.on
	if _, done := a.rec.in(Starts, g.at); done || a.leads(g.at) != a.me || a.now-g.joined < joinedFor || a.now-g.since < leadAfter {
		return
	}
	old, known := a.carried(g.at)
	if !known {
		return
	}
	if len(old) > 0 {
		a.keepOn(old[0])
		a.say(Signed{Kind: Starts, Attempt: g.at, Batch: old[0]})
		return
	}
	if a.last != nil && len(g.moved[a.last.id]) > 0 {
		o := a.plain()
		g.known[o.ID()] = o
		a.keepOn(o.ID())
		a.say(Signed{Kind: Starts, Attempt: g.at, Batch: o.ID()})
		return
	}
	n, known := a.pick()
	if _, lacks := a.lacks(); !known || a.n == 1 && lacks {
		return
	}
	if a.everyone() {
		if o, ok := a.together(n); ok {
			g.known[o.ID()] = o
			a.keepOn(o.ID())
			a.say(Signed{Kind: Starts, Attempt: g.at, Batch: o.ID()})
		}
		return
	}
	if a.renewed() || a.rec.Soon {
		return
	}
	people := []string{a.c.Me}
	for i := range g.joins {
		if p := a.seats[i].Person; i != a.me && a.watch.signer(a.now, p, hearNow) {
			people = append(people, p)
		}
	}
	o := Onward{EpochName: a.c.Epoch, Batch: n.id, Head: n.log.Head(), Seats: a.among(n, people)}
	if a.fits(o, n) {
		g.known[o.ID()] = o
		a.keepOn(o.ID())
		a.say(Signed{Kind: Starts, Attempt: g.at, Batch: o.ID()})
	}
}

// keepOn puts a start on the disk, before this seat signs for it.
func (a *Core) keepOn(id ID) {
	name := onwardFile + id.String()
	if a.files[name] {
		return
	}
	data, err := json.Marshal(a.on.known[id])
	if err != nil {
		panic(err)
	}
	a.files[name] = true
	a.out = append(a.out, Effect{Save: name, Data: data})
}

// choose votes for what the attempt's leader shows, if it takes over what it has to, or else begins no lower than this seat
// would and doesn't leave it out.
func (a *Core) choose() {
	at := a.on.at
	if _, voted := a.rec.in(Vote, at); voted || a.on.try(at).got != (ID{}) {
		return
	}
	for _, id := range a.shown(at) {
		n, ok := a.started(id)
		if !ok {
			continue
		}
		old, known := a.carried(at)
		if !known {
			return
		}
		if len(old) > 0 {
			ok = slices.Contains(old, id)
		} else if _, moved := a.rec.at(Moves, 0); moved || a.on.known[id].plain() {
			ok = a.on.known[id].plain()
		} else {
			mine, known := a.pick()
			if ok = known && n.view >= mine.view; a.on.known[id].All {
				ok = ok && a.renamed(a.on.known[id], n)
			} else {
				ok = ok && !a.renewed() && !a.rec.Soon && slices.Contains(append(a.went(n), a.on.known[id].People()...), a.c.Me)
			}
		}
		if ok {
			a.keepOn(id)
			a.say(Signed{Kind: Vote, Attempt: at, Batch: id})
			return
		}
	}
}

// confirm says that this seat holds an attempt's certificate, and signs the final once it has held it for a while, all but f
// of the others say so too, and nothing else was shown.
func (a *Core) confirm(at uint64) {
	t := a.on.try(at)
	if t.got == (ID{}) || len(a.shown(at)) > 1 {
		return
	}
	if _, done := a.rec.in(Final, at); done {
		return
	}
	if _, holds := a.rec.in(Holds, at); !holds {
		if !a.rec.allows(Signed{Kind: Holds, Attempt: at, Batch: t.got}) {
			return
		}
		a.keepOn(t.got)
		a.say(Signed{Kind: Holds, Attempt: at, Batch: t.got})
	}
	if a.on.known[t.got].All { // nobody is missing who could go on without the rest
		a.say(Signed{Kind: Final, Attempt: at, Batch: t.got})
		return
	}
	if !t.inTime || a.now-t.gotAt < heldFor || a.on.slept && a.on.woke >= t.gotAt || a.justGone() > a.f {
		return
	}
	missing := 0
	for i, s := range a.seats {
		if _, ok := t.by[Holds][t.got][i]; !ok && i != a.me && len(s.Key) > 0 && !a.watch.useless(a.now, s.Person, a.dropFor()) {
			missing++
		}
	}
	if missing <= a.f {
		a.say(Signed{Kind: Final, Attempt: at, Batch: t.got})
	}
}

// arrive leaves the epoch with a start that has its finals, whoever signed them.
func (a *Core) arrive() bool {
	if a.Over() || a.split {
		return a.Over()
	}
	if a.followAlone() {
		return true
	}
	a.on.agreed = ID{}
	for _, at := range slices.Sorted(maps.Keys(a.on.tries)) {
		t := a.on.tries[at]
		for _, id := range sorted(t.by[Final]) {
			o, known := a.on.known[id]
			if !known || !a.enough(o, t.by[Final][id]) {
				continue
			}
			if !o.plain() && a.nodes[o.Batch] == nil && (a.c.behind(o.Batch) || o.Batch == a.c.Epoch.Start) {
				a.parts(o)
				return false
			}
			a.on.agreed = o.Batch
			n, ok := a.started(id)
			if !ok || !a.backed(o, n.log, t.by[Final][id]) {
				continue
			}
			if o.plain() {
				a.release(a.proof(t.by[Final][id]))
				return true
			}
			run, ok := a.runTo(n)
			if !ok {
				a.parts(o)
				return false
			}
			a.goOn(o, n, run, a.proof(t.by[Final][id]))
			return true
		}
	}
	return false
}

// parts stops this program: others left out what is final here.
func (a *Core) parts(o Onward) {
	a.split = true
	a.out = append(a.out, Effect{Split: &o})
}

// runTo are the batches after the final one up to n. It is false if n doesn't come after it.
func (a *Core) runTo(n *node) (run []Full, ok bool) {
	for m := n; m != a.final && (m == nil || m != a.last); m = m.parent {
		if m == nil || m.batch == nil {
			return nil, false
		}
		run = append(run, Full{*m.batch, m.entries})
	}
	slices.Reverse(run)
	return run, true
}

// goOn ends the epoch for those who go on.
func (a *Core) goOn(o Onward, n *node, run []Full, finals []Signed) {
	l, err := n.log.GoOn(o)
	if err != nil {
		panic(fmt.Sprintf("the log can't go on with those who have a seat there: %v", err))
	}
	end := &Start{Epoch: a.c.Epoch, Seats: a.seats, Order: a.c.Order, On: &o, Finals: finals}
	gone := Gone{Epoch: a.c.Epoch, Seats: a.seats, Order: a.c.Order, After: n.view}
	switch {
	case n.batch != nil:
		end.Cuts, end.Gone = n.batch.Body.Cuts, []Gone{gone}
	case a.c.From != nil:
		end.Cuts, end.Gone = a.c.From.cuts(), append(slices.Clone(a.c.From.Gone), gone)
	default:
		end.Gone = []Gone{gone}
	}
	for _, full := range run {
		a.watch.final(a.now, Turn{a.c.Epoch.Number, full.Batch.Header.View}, a.seats)
	}
	a.finality = &Finality{Epoch: a.c.Epoch, Batches: run, Log: l, End: end}
	a.out = append(a.out, Effect{Final: a.finality})
}

// share shows the others what this seat holds: its own signatures about going on with what they are about, and now and then
// everything.
func (a *Core) share(all bool) {
	var m Message
	if all {
		m = a.latest()
		m.Batches = nil
		for _, id := range sorted(a.nodes) {
			if n := a.nodes[id]; n.batch != nil && n.view > a.final.view && n.status != invalid {
				m.Batches = append(m.Batches, *n.batch)
			}
		}
		for _, view := range slices.Sorted(maps.Keys(a.turns)) {
			t := a.turns[view]
			for _, id := range sorted(t.votes) {
				m.Signed = append(m.Signed, list(t.votes[id])...)
			}
		}
		m.Signed = append(m.Signed, list(a.on.joins)...)
		for _, seat := range slices.Sorted(maps.Keys(a.on.news)) {
			for _, r := range a.on.news[seat] {
				m.Signed = append(m.Signed, r.join)
			}
		}
		m.Failed = a.given()
	}
	for _, s := range a.rec.Signed {
		if s.onward() || all {
			m.Signed = append(m.Signed, s)
		}
	}
	named := map[ID]bool{}
	for _, at := range slices.Sorted(maps.Keys(a.on.tries)) {
		t := a.on.tries[at]
		for i := range a.seats {
			for _, s := range t.of(i) {
				if all || s.Kind == Starts && at == a.on.at {
					m.Signed = append(m.Signed, s)
				}
			}
		}
		for _, by := range t.by {
			for id := range by {
				named[id] = true
			}
		}
	}
	for _, id := range sorted(named) {
		if o, ok := a.on.known[id]; ok {
			m.On = append(m.On, o)
		}
	}
	a.send("", m)
}
