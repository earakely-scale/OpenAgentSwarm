package agree

import (
	"encoding/json"
	"io"
	"maps"
	"slices"
	"time"
)

// One of two seats goes on alone once the other has been silent for as long as a seat may be. No rule for two machines can
// keep that from making two logs if the network is cut between them, and also keep going. So it first asks everyone else
// that it reaches whether the other went on alone before it, and has them keep its start before it signs anything more.

const (
	seekEvery = 30 * time.Second
	toldFor   = 90 * time.Second // after an answer, for which its own connection counts as working
	handOver  = time.Minute      // for which others hand over what they have, after the first answer
	loneFile  = "alone-"
)

// lonely is what a seat knows of going on alone.
type lonely struct {
	starts map[int]Signed // by seat
	apart  map[ID]bool    // starts that this log can't follow

	seen   time.Duration // when it looked last
	heard  time.Duration // when the other last answered
	quiet  time.Duration // for how long it hasn't, while this seat's own connection worked
	worked time.Duration // when the other last signed anything that moves the log
	since  time.Duration // what worked was when idle began
	dull   time.Duration // since when it has answered and signed nothing, while something waited
	idle   time.Duration // for how long of that this seat's own connection worked
	asked  time.Duration
	nonces []ID
	told   time.Duration // when someone outside answered last; negative if nobody has
	// last is the question to everyone just before it goes, and answered says that someone outside did.
	last     ID
	lastAt   time.Duration
	answered bool
	placed   bool // someone outside has its start

	// Of a single seat that lost its record: when someone outside first answered it, for how long it got the beacon's rounds
	// while it asked, and the batch that it said it can't get.
	first   time.Duration
	asking  time.Duration
	missing ID
}

func newLonely(now time.Duration) lonely {
	return lonely{starts: map[int]Signed{}, apart: map[ID]bool{}, seen: now, told: -1, first: -1}
}

// Lone is a start of a seat that went on alone, with its signature.
type Lone struct {
	On     Onward `json:"on"`
	Signed Signed `json:"signed"`
}

// Other is where another log parts from this one: a start of someone who went on alone, or both seats' signatures for the next
// epoch where someone here went on alone. Nothing stops for it. Choose says which of the two to keep.
type Other struct {
	Epoch    EpochName
	On       *Onward
	Signed   []Signed
	Released ID // the batch after which they did
}

func (o Other) id() ID {
	if o.On != nil {
		return o.On.ID()
	}
	return released(o.Released)
}

// went says whether this seat went on alone.
func (r *record) went() bool { _, ok := r.at(Alone, 0); return ok }

// parted says whether this seat signs nothing more in the epoch, since one of its two went on alone.
func (a *Core) parted() bool {
	if a.rec.went() {
		return true
	}
	for _, s := range a.lone.starts {
		if !a.lone.apart[s.Batch] {
			return true
		}
	}
	return false
}

// storeAlone keeps a checked signature of a seat that went on alone.
func (a *Core) storeAlone(seat int, s Signed) {
	if had, ok := a.lone.starts[seat]; ok {
		a.twice(seat, had, s)
		return
	}
	if a.n == 2 {
		a.watch.did(a.now, s.Seat)
		a.lone.starts[seat] = s
	}
}

// fitsAlone says whether a start of one of two seats says what is so after its batch. Only the one that was there first puts
// the other out for doing nothing.
func (a *Core) fitsAlone(o Onward, n *node) bool {
	return a.n == 2 && n.log.MayBeAlone() && len(o.Seats) == 1 && !o.All && len(o.Keys) == 0 && o.Alone.Round >= o.Head.Round &&
		(!o.Idle || n.log.First(persons(a.seats)) == o.Seats[0].Person) &&
		SeatsHash(o.Seats) == SeatsHash(a.among(n, o.People()))
}

// by says whether s is the signature of whoever goes on alone with o.
func (o Onward) by(s Signed) bool {
	return o.Alone != nil && len(o.Seats) == 1 && s.Kind == Alone && s.Seat == o.Seats[0].Person && s.Batch == o.ID()
}

// followAlone leaves the epoch with the start of a seat that went on alone. If both did, this seat goes with its own, and
// anyone else with that of whoever had a vote first. What becomes of the other log is for Choose.
func (a *Core) followAlone() bool {
	if len(a.lone.starts) == 0 {
		return false
	}
	order := []int{0, 1}
	if a.final.log.First(persons(a.seats)) == a.seats[1].Person {
		order = []int{1, 0}
	}
	var with *Lone
	var from *node
	var run []Full
	for _, i := range order {
		s, ok := a.lone.starts[i]
		o, known := a.on.known[s.Batch]
		if !ok || !known || a.lone.apart[s.Batch] || i == a.me && !a.lone.placed {
			continue
		}
		if i != a.me {
			a.keepLone(Lone{o, s})
		}
		if gone := a.nodes[o.Batch] == nil && (a.c.behind(o.Batch) || o.Batch == a.c.Epoch.Start); gone || with != nil || i != a.me && a.rec.went() {
			a.part(Lone{o, s})
			continue
		}
		n, ok := a.started(s.Batch)
		if ok && !o.by(s) || !ok && n != nil {
			a.lone.apart[s.Batch] = true // it says what isn't so
		}
		if !ok || !o.by(s) {
			continue
		}
		if b, ok := a.runTo(n); ok {
			with, from, run = &Lone{o, s}, n, b
		} else {
			a.part(Lone{o, s})
		}
	}
	if with == nil {
		return false
	}
	a.goOn(with.On, from, run, []Signed{with.Signed})
	return true
}

// part says that there is another log beside this one.
func (a *Core) part(l Lone) {
	a.lone.apart[l.Signed.Batch] = true
	a.out = append(a.out, Effect{Apart: &Other{Epoch: a.c.Epoch, On: &l.On, Signed: []Signed{l.Signed}}})
	a.watch.parts(l.Signed.Seat)
}

// keepLone puts someone's start on the disk, before this program says that it has it.
func (a *Core) keepLone(l Lone) {
	name := loneFile + l.Signed.Batch.String()
	if a.files[name] {
		return
	}
	data, err := json.Marshal(l)
	if err != nil {
		panic(err)
	}
	a.files[name] = true
	a.out = append(a.out, Effect{Save: name, Data: data})
}

// goAlone goes on alone once this seat may, and has others keep its start.
func (a *Core) goAlone() {
	g := &a.lone
	dt := min(a.now-g.seen, 10*time.Second)
	g.seen = a.now
	if a.n == 1 {
		a.askAround(dt)
		return
	}
	if a.n != 2 || a.me < 0 || a.split || a.retired != "" || !a.final.log.MayBeAlone() {
		return
	}
	if a.rec.went() {
		if a.now-g.asked >= askAgain {
			a.seek()
		}
		return
	}
	if a.parted() { // the other's start, whose batch it still lacks
		return
	}
	other := a.seats[1-a.me].Person
	mine := !a.late() && g.told >= 0 && a.now-g.told <= toldFor
	silent := a.watch.silent(a.now, other)
	if heard := a.now - silent; heard != g.heard {
		g.heard, g.quiet = heard, 0
	} else if mine {
		g.quiet += dt
	}
	if answers := silent <= pingEvery+askAgain; !answers || g.worked != g.since || !a.busy() && !a.leaving() {
		g.idle, g.since, g.dull = 0, g.worked, a.now
	} else if mine {
		g.idle += dt
	}
	// Only the seat that was there first puts the other out for doing nothing. Each may see the other like that.
	idles := a.now-g.dull > pingEvery+3*askAgain && a.final.log.First(persons(a.seats)) == a.c.Me
	if (silent > pingEvery+3*askAgain || idles) && a.now-g.asked >= seekEvery {
		a.seek()
	}
	if drop := a.dropFor(); !(g.quiet >= drop || idles && g.idle >= drop) || a.late() {
		g.last = ID{}
		return
	}
	switch {
	case g.last == ID{}, !g.answered && a.now-g.lastAt >= seekEvery:
		g.last, g.lastAt, g.answered = a.seek(), a.now, false
		return
	case !g.answered || a.now-g.lastAt < onItsWay:
		return
	}
	n, known := a.pick()
	if !known {
		return
	}
	b := a.beacon
	o := Onward{EpochName: a.c.Epoch, Batch: n.id, Head: n.log.Head(), Seats: a.among(n, []string{a.c.Me}), Alone: &b, Idle: g.quiet < a.dropFor()}
	if !a.fits(o, n) {
		return
	}
	a.start = nil // whoever it asked would have shown it what it forgot
	a.on.known[o.ID()] = o
	a.keepOn(o.ID())
	if a.sign(Signed{Kind: Alone, Batch: o.ID()}) {
		g.nonces = nil // only what is asked from now on is asked with the start
		a.seek()
	}
}

// askAround has a single seat that lost its record ask everyone for what it may have forgotten. Nobody else signs in its log,
// so if it went on from an older batch than its newest, there would be two logs.
func (a *Core) askAround(dt time.Duration) {
	g := &a.lone
	if a.me < 0 || a.retired == "" {
		return
	}
	if len(g.nonces) == 0 || a.now-g.asked >= seekEvery {
		a.seek()
	}
	if !a.late() {
		g.asking += dt
	}
	if id, ok := a.lacks(); ok && id != g.missing && g.first >= 0 && a.now-g.first >= handOver {
		g.missing = id
		a.out = append(a.out, Effect{Missing: id})
	}
}

// askedAround says whether a single seat has heard what there is to hear, and has all of it.
func (a *Core) askedAround() bool {
	g := &a.lone
	if _, lacks := a.lacks(); lacks {
		return false
	}
	return g.first >= 0 && a.now-g.first >= handOver || g.first < 0 && g.asking >= a.dropFor()
}

// lacks is a batch of a single seat which it signed after the newest that it has whole.
func (a *Core) lacks() (ID, bool) {
	for _, v := range slices.Backward(slices.Sorted(maps.Keys(a.turns))) {
		if v <= a.final.view {
			break
		}
		for _, by := range []map[ID]map[int]Signed{a.turns[v].finals, a.turns[v].votes} {
			for _, id := range sorted(by) {
				if n := a.nodes[id]; n == nil || n.status == lacking || n.status == running {
					return id, true
				}
			}
		}
	}
	return ID{}, false
}

// seek asks everyone whether they know of a start, and shows them this seat's own.
func (a *Core) seek() ID {
	var nonce ID
	if _, err := io.ReadFull(a.c.Rand, nonce[:]); err != nil {
		panic(err)
	}
	g := &a.lone
	g.asked, g.nonces = a.now, append(g.nonces, nonce)
	if len(g.nonces) > 3 {
		g.nonces = g.nonces[1:]
	}
	m := a.lones()
	m.Seek = &nonce
	if a.n == 1 {
		m.Ask = &Ask{Nonce: nonce, Final: a.final.view, View: a.view}
	}
	a.send("", m)
	return nonce
}

// lones are the starts that this program knows, and whoever moved.
func (a *Core) lones() (m Message) {
	for _, s := range list(a.lone.starts) {
		if o, ok := a.on.known[s.Batch]; ok {
			m.On, m.Signed = append(m.On, o), append(m.Signed, s)
		}
	}
	if a.last != nil && !a.rec.went() {
		m.Signed = append(m.Signed, list(a.on.moved[a.last.id])...)
	}
	return m
}

// sought notices that someone outside answered a question.
func (a *Core) sought(from string, nonce ID) {
	if _, seated := a.seat[from]; seated || from == "" || !slices.Contains(a.lone.nonces, nonce) {
		return
	}
	a.lone.told = a.now
	if a.lone.first < 0 {
		a.lone.first = a.now
	}
	a.lone.answered = a.lone.answered || nonce == a.lone.last
	a.lone.placed = a.lone.placed || a.rec.went()
}
