package agree

import (
	"bytes"
	"cmp"
	"crypto/ed25519"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/order"
)

// The times and sizes that a swarm may still have to change once it has been measured.
const (
	firstTimer   = 10 * time.Second
	askAgain     = 10 * time.Second
	resendFirst  = 10 * time.Second
	resendMost   = time.Minute
	pingEvery    = time.Minute
	heardWithin  = 2*pingEvery + askAgain
	aloneTimer   = 15 * time.Minute // without a quorum that answers
	heldBefore   = 5 * time.Second  // an entry is owed only once it has been held this long
	noteEvery    = 5                // rounds
	noteFresh    = 10               // rounds a note may be older than the step it is for
	stepFresh    = 10               // rounds a step may be old when a seat is the first to vote for it
	stepFreshPer = 5                // and for each other seat's vote
	roundsLate   = 4 * aRound       // without a new round a seat gets them late
	wakes        = 2 * aRound       // more of the computer's clock than of the time awake
	onItsWay     = 15 * time.Second // the longest that a message takes, with how much later its sender gets rounds
	viewsAhead   = 64               // signatures further ahead count only as a whole certificate
	maxHeld      = 4096             // entries
	maxAhead     = 256              // places after an author's last in the log
	maxBack      = 256              // who is back, in one list
	maxWanted    = 16               // batches in one answer
)

// promised is how many rounds after its note a seat doesn't skip: until nobody can be the first to vote for its step.
func promised(f int) uint64 { return uint64(25 + 5*f) }

type status int

const (
	lacking status = iota // its parent's log, or entries, are missing
	running
	valid
	invalid
)

// node is a batch that this seat holds, or the epoch's start.
type node struct {
	id      ID
	view    uint64
	batch   *Batch
	entries []Entry
	parent  *node
	status  status
	why     error
	log     Log
	ends    bool // the epoch ends with it
	closed  bool // the same, or it ended before it
	whole   bool // it came with everything needed to check it, at wholeAt
	wholeAt time.Duration
	reads   map[string]reading
}

// reading is what a batch's log says of an entry when nothing is set aside. Neither ever changes, and a seat asks often.
type reading struct {
	raw *byte
	w   order.Waiting
	ok  bool
}

// turn is what this seat holds of one view.
type turn struct {
	votes, finals map[ID]map[int]Signed
	skips, heres  map[int]Signed
	led           []ID // batches its leader signed
}

// question is an Ask that waits for answers.
type question struct {
	nonce ID
	made  time.Duration
	at    time.Duration // when it was asked last
	got   map[int]bool
}

type held struct {
	Entry
	at    time.Duration
	w     order.Waiting
	named bool // by a batch that may still become final
}

// panel is an epoch's seats.
type panel struct {
	epoch   EpochName
	seats   []Seat
	seat    map[string]int
	n, f, q int
}

func newPanel(e EpochName, seats []Seat) panel {
	p := panel{epoch: e, seats: seats, seat: map[string]int{}, n: len(seats), f: order.Faulty(len(seats))}
	p.q = p.n - p.f
	for i, s := range seats {
		p.seat[s.Person] = i
	}
	return p
}

// Core is one seat's part in one epoch.
type Core struct {
	c Config
	panel
	before  panel // the epoch's before this one
	me      int
	leaders []int

	now time.Duration
	out []Effect
	clock

	rec     record
	retired string
	key     ed25519.PublicKey   // what it signs with: its seat's key, or a new one once the record of that is lost
	dropped []ed25519.PublicKey // retired, and their records with them, though Kept may not say so yet

	nodes map[ID]*node
	turns map[uint64]*turn
	base  *node
	final *node
	cert  []Signed // the newest final certificate
	end   *Start
	last  *node // the batch that ended the epoch, once it is final
	// finality is the newest one.
	finality *Finality
	top      []map[Kind]Signed
	led      []Led // each seat's newest batch
	caught   map[int]bool
	watch    *Watch
	spots    []Spot // as of the final batch
	worked   worked // in the epoch before
	on       going
	lone     lonely
	split    bool            // others left out what is final here
	files    map[string]bool // what else is on the disk for this epoch
	fails    map[string]Failed

	view  uint64
	since time.Duration // when it got there, or had nothing to do for the last time
	timer time.Duration
	draft *draft
	saved map[ID]uint64 // batches on the disk, by view

	entries map[string]held
	kept    map[string]bool // those on the disk, since this seat said that it is owed them
	wanted  map[string]bool
	asked   map[string]time.Duration // what it asked others for, and when

	start, lock *question
	resent, gap time.Duration
}

// worked is the newest work that a seat did in an epoch.
type worked struct {
	in   EpochName
	mine []Signed
}

// New starts a seat from what is on its disk.
func New(c Config) (*Core, []Effect) {
	a := open(c)
	a.settle()
	return a, a.flush()
}

func open(c Config) *Core {
	if c.Watch == nil {
		c.Watch = newWatch(c)
	}
	a := &Core{c: c, panel: newPanel(c.Epoch, c.Seats), me: -1, watch: c.Watch,
		leaders: Leaders(c.Epoch, c.Seats, c.Order), nodes: map[ID]*node{}, turns: map[uint64]*turn{}, view: 1, timer: firstTimer,
		top: make([]map[Kind]Signed, len(c.Seats)), led: make([]Led, len(c.Seats)), caught: map[int]bool{},
		entries: map[string]held{}, kept: map[string]bool{}, wanted: map[string]bool{}, asked: map[string]time.Duration{}, gap: resendFirst, saved: map[ID]uint64{},
		on: newGoing(), lone: newLonely(c.Now), files: map[string]bool{}, fails: map[string]Failed{}}
	if c.From != nil {
		a.before = newPanel(c.From.Epoch, c.From.Seats)
	}
	for i, s := range c.Seats {
		a.top[i] = map[Kind]Signed{}
		if s.Person == c.Me && len(s.Key) > 0 && !c.Base.GivenUp() {
			a.me, a.key = i, s.Key
		}
	}
	a.now, a.since, a.resent, a.on.from, a.on.seen = c.Now, c.Now, c.Now, c.Now, c.Now
	a.blind, a.blindAt = true, c.Now
	a.base = &node{id: c.Epoch.Start, status: valid, log: c.Base, whole: true}
	a.final = a.base
	a.nodes[a.base.id] = a.base
	if a.me >= 0 {
		var err error
		if a.rec, err = loadRecord(c.Epoch, c.Disk, c.Raised); err != nil {
			a.retire(err.Error())
		}
	}
	if f := c.Final; f != nil {
		last := f.last()
		n := &node{id: last.Batch.Header.ID(), view: last.Batch.Header.View, batch: &last.Batch, entries: last.Entries,
			status: valid, log: f.Log, ends: f.End != nil, closed: f.End != nil, whole: true}
		a.nodes[n.id], a.final, a.cert, a.end, a.finality = n, n, f.Cert, f.End, f
		if f.End != nil {
			a.last = &node{id: f.End.id(), view: f.End.Batch.Header.View, batch: &f.End.Batch, status: valid, log: f.Log, ends: true, closed: true, whole: true}
			a.nodes[a.last.id] = a.last
		}
		a.led[a.leader(n.view)] = Led{last.Batch.Header, last.Batch.Sig}
		a.view = n.view + 1
		if a.rec.Floor < n.view {
			a.rec.raise(n.view)
		}
		a.take(f.Votes)
		a.take(f.Cert)
	}
	if a.me >= 0 {
		a.view = max(a.view, a.rec.highest())
		a.take(a.rec.Signed)
	}
	if _, seated := a.seat[c.Me]; c.Me != "" && !c.Asked && (a.n > 1 || !seated) {
		a.start = a.newQuestion()
	}
	if s, ok := a.rec.at(Here, a.view); ok { // its promise ends even if no round comes any more
		a.counted, a.countedAt = s.Round, c.Now
	}
	a.spots = a.final.log.Spots()
	for _, name := range slices.Sorted(maps.Keys(c.Disk)) {
		a.load(name, c.Disk[name])
	}
	return a
}

// load takes in a file that this seat saved.
func (a *Core) load(name string, data []byte) {
	var full Full
	var o Onward
	var l Lone
	var f Failed
	var e Entry
	switch {
	case strings.HasPrefix(name, batchFile) && json.Unmarshal(data, &full) == nil:
		for _, e := range full.Entries {
			a.hold(e, true)
		}
		a.accept(full.Batch)
		a.saved[full.Batch.Header.ID()] = full.Batch.Header.View
	case strings.HasPrefix(name, onwardFile) && json.Unmarshal(data, &o) == nil:
		if a.files[name] = true; o.EpochName == a.c.Epoch {
			a.on.known[o.ID()] = o
		}
	case strings.HasPrefix(name, loneFile) && json.Unmarshal(data, &l) == nil:
		if a.files[name] = true; l.On.EpochName == a.c.Epoch {
			a.take([]Signed{l.Signed})
			a.learn([]Onward{l.On})
		}
	case strings.HasPrefix(name, failedFile) && json.Unmarshal(data, &f) == nil:
		if a.fails[name] = f; f.Epoch == a.c.Epoch {
			a.take(f.Skips)
		}
	case strings.HasPrefix(name, entryFile) && json.Unmarshal(data, &e) == nil:
		a.hold(e, false)
		if _, ok := a.entries[e.ID]; ok {
			a.kept[e.ID] = true
		} else {
			a.out = append(a.out, Effect{Save: name})
		}
	}
}

const (
	batchFile = "batch-"
	entryFile = "entry-"
)

// Handle takes an event and says what to do. Messages from others have to come from Decode, which bounds what they can hold: a
// value that Encode can't write makes it panic, in every seat that gets it.
func (a *Core) Handle(e Event) []Effect {
	a.lately(e.Now, e.Round)
	a.now = max(a.now, e.Now)
	switch {
	case e.Message != nil:
		a.receive(e.From, *e.Message)
	case e.Beacon != nil:
		a.newer(e.Beacon)
		if e.Asked > a.blindAt {
			a.blind, a.sure = false, true
		}
	case e.Entry != nil:
		a.hold(*e.Entry, false)
	case e.Ran != nil:
		a.ran(*e.Ran)
	}
	a.settle()
	if m := e.Message; m != nil && m.Seek != nil && e.From != "" { // now that what came with it is kept
		out := a.lones()
		out.Sought = m.Seek
		a.send(e.From, out)
	}
	return a.flush()
}

// newer takes in a round whose signature was checked.
func (a *Core) newer(b *Beacon) {
	if b != nil && b.Round > a.beacon.Round {
		if b.Round > a.round() {
			a.counted, a.countedAt = b.Round, a.now
		}
		a.beacon, a.beaconAt = *b, a.now
	}
}

// vouches notices who else tells a seat that may be behind which round is the newest. One of more than f is honest, so the
// newest that they show is right, but for the time that it was on its way.
func (a *Core) vouches(from string, m Message) {
	if !a.blind || from == a.c.Me || !m.Newest || m.Beacon == nil || a.now-a.blindAt < onItsWay {
		return
	}
	if a.vouched == nil {
		a.vouched = map[string]bool{}
	}
	a.vouched[from] = true
	count := 0
	for who := range a.vouched {
		if _, ok := a.seat[who]; ok {
			count++
		}
	}
	a.blind = count <= a.f
}

func (a *Core) flush() []Effect {
	wait := 5 * time.Second
	if a.busy() || a.start != nil || a.rec.joined() || a.leaving() {
		wait = time.Second
	}
	out := append(a.out, Effect{WakeAt: a.now + wait})
	a.out = nil
	return out
}

func (a *Core) send(to string, m Message) {
	m.Epoch = a.c.Epoch
	if b := a.beacon; b.Round > 0 {
		m.Beacon, m.Newest = &b, !a.blind && a.sure && b.Round+1 >= a.round()
	}
	a.out = append(a.out, Effect{Send: &m, To: to})
}

// clock is how a seat counts the beacon's rounds: from the newest that it got, by the time since. The computer's own clock
// has no part in it, so it doesn't matter when that is wrong, or is set.
type clock struct {
	beacon    Beacon // the newest round that it got
	beaconAt  time.Duration
	counted   uint64 // a round that was out at countedAt, and no later one was known to be
	countedAt time.Duration
	// blind says that the count may have stood still, since the computer slept or the program didn't run, until blindAt. That
	// ends with a round that this seat asked the beacon for since, or once more than f others showed it one that they call the
	// newest. What comes shortly after blindAt may have been on its way for all that time.
	blind   bool
	blindAt time.Duration
	// sure says that the beacon itself ended it. Only then does this seat call a round the newest: if it did on the word of
	// others, each could be a little later than the one before.
	sure    bool
	vouched map[string]bool // who showed it one
	wall    uint64          // the round that was due by the computer's own clock, which only tells that it slept
}

// round is the newest round that is out by this seat's count. The count never goes back, and never runs ahead.
func (a *Core) round() uint64 {
	if a.counted == 0 {
		return 0
	}
	return a.counted + uint64((a.now-a.countedAt)/aRound)
}

// late says whether this seat's count may be behind. Then it makes no new promise, and isn't among the first to vote for a
// step. Whoever gave a note before goes on by the count.
func (a *Core) late() bool {
	return a.blind || a.now-a.beaconAt > roundsLate
}

func (a *Core) leader(view uint64) int { return a.leaders[(view-1)%uint64(len(a.leaders))] }

func (a *Core) turn(view uint64) *turn {
	t := a.turns[view]
	if t == nil {
		t = &turn{votes: map[ID]map[int]Signed{}, finals: map[ID]map[int]Signed{}, skips: map[int]Signed{}, heres: map[int]Signed{}}
		a.turns[view] = t
	}
	return t
}

func (a *Core) retire(why string) {
	if a.retired == "" || a.renewed() {
		a.out = append(a.out, Effect{Save: recordFile, Key: a.key}, Effect{Retired: why}) // without its record the key stays retired
		a.dropped = append(a.dropped, a.key)
		a.retired, a.key = why, a.seats[a.me].Key
	}
}

// renewed says whether this seat signs with a new key, which the log doesn't know yet.
func (a *Core) renewed() bool { return a.by() != "" }

func (a *Core) by() string {
	if a.me < 0 || bytes.Equal(a.key, a.seats[a.me].Key) {
		return ""
	}
	return string(a.key)
}

// signs says whether this seat may sign at all: not while it waits to hear that its record is the newest.
func (a *Core) signs() bool {
	return a.me >= 0 && (a.retired == "" || a.renewed()) && a.start == nil && !a.split
}

// sign signs s, if what it signed before allows it, and puts it on the disk before anyone gets it.
func (a *Core) sign(s Signed) bool {
	s.Seat = a.c.Me
	if (s.Kind == Vote || s.Kind == Skip) && !s.onward() {
		s.Owed = s.lists()
	}
	if !a.signs() || !a.rec.allows(s) {
		return false
	}
	s.by, s.Sig = a.by(), a.c.Sign(a.key, s.Statement(a.c.Epoch))
	a.rec.add(s)
	a.keepOwed(s.List)
	a.save()
	a.store(a.me, s)
	return true
}

func (a *Core) save() {
	a.out = append(a.out, Effect{Save: recordFile, Data: a.rec.bytes(), Key: a.key}, Effect{Raise: a.rec.Number, Key: a.key})
}

// receive takes each part of a message by itself.
func (a *Core) receive(from string, m Message) {
	a.newer(m.Beacon)
	a.vouches(from, m)
	a.take(m.Signed)
	a.learn(m.On)
	a.takeFailed(m.Failed)
	for _, b := range m.Batches {
		a.accept(b)
	}
	for _, e := range m.Entries {
		a.hold(e, a.wanted[e.ID])
	}
	if i, ok := a.seat[from]; ok && m.Answer != nil {
		a.answered(i, *m.Answer)
	}
	if m.Ask != nil && from != "" {
		a.answer(from, *m.Ask)
	}
	if m.Want != nil && from != "" {
		a.give(from, *m.Want)
	}
	if m.Ping != nil && from != "" {
		a.pinged(from, *m.Ping)
	}
	if m.Sought != nil {
		a.sought(from, *m.Sought)
	}
	if m.Pong != nil && a.watch.answered(a.now, *m.Pong, a.c.Epoch, a.final.log.Root) {
		a.behind(from, m.Pong.At)
	}
	a.hear(m.Notes)
}

// hold keeps an entry that isn't logged yet, and passes a new one on. One that a batch names is kept even if it can't be
// logged, since the batch is refused for it.
func (a *Core) hold(e Entry, named bool) {
	if had, ok := a.entries[e.ID]; ok {
		had.named = had.named || named
		a.entries[e.ID] = had
		return
	}
	if !a.c.Whole(e) {
		return
	}
	w, err := a.final.log.Read(e, nil)
	if !named {
		if err != nil || w.ID != e.ID || passed(a.final.log, w) || !a.room(w) {
			return
		}
		a.send("", Message{Entries: []Entry{e}})
	}
	delete(a.wanted, e.ID)
	a.entries[e.ID] = held{e, a.now, w, named}
}

// room says whether an entry that no batch names may be kept, and makes room for it. An author may be so many places ahead, and
// two entries for one place prove enough. Once this seat holds as many as it can, whoever has most of them gives one up, so nobody
// can keep the others' out. All who want to join count as one.
func (a *Core) room(w order.Waiting) bool {
	if next, _ := a.final.log.Next(w.Author); w.N > next+maxAhead {
		return false
	}
	whose := func(w order.Waiting) string {
		if w.Class == order.Joins {
			return ""
		}
		return w.Person
	}
	same, count, last := 0, map[string]int{}, map[string]order.Waiting{}
	for id, h := range a.entries {
		if h.w.Author == w.Author && h.w.N == w.N {
			same++
		}
		if h.named {
			continue
		}
		p := whose(h.w)
		count[p]++
		if l := last[p]; l.ID == "" || cmp.Or(cmp.Compare(h.w.N, l.N), cmp.Compare(id, l.ID)) > 0 {
			last[p] = h.w
		}
	}
	if same >= 2 || len(a.entries) < maxHeld {
		return same < 2
	}
	most := ""
	for _, p := range slices.Sorted(maps.Keys(count)) {
		if count[p] > count[most] {
			most = p
		}
	}
	if count[whose(w)] >= count[most] {
		return false
	}
	a.drop(last[most].ID)
	return true
}

// drop lets go of an entry.
func (a *Core) drop(id string) {
	delete(a.entries, id)
	if a.kept[id] {
		delete(a.kept, id)
		a.out = append(a.out, Effect{Save: entryFile + id})
	}
}

// keepOwed puts entries on the disk before this seat signs that it is owed them: the next batch has to hold them, and if all
// stopped at once, nobody else may have them any more.
func (a *Core) keepOwed(ids []string) {
	for _, id := range ids {
		e, ok := a.entries[id]
		if !ok || a.kept[id] {
			continue
		}
		data := Encode(e.Entry)
		a.kept[id] = true
		a.out = append(a.out, Effect{Save: entryFile + id, Data: data})
	}
}

type group struct {
	kind  Kind
	view  uint64
	batch ID
}

// take checks signatures and keeps them.
func (a *Core) take(list []Signed) {
	list = slices.Clone(list)
	ok := make([]bool, len(list))
	seats := map[group]map[int]bool{}
	for _, s := range list { // first, since what a new key signed can be checked only then
		if seat, known := a.seat[s.Seat]; known && s.New != nil && s.wellFormed() {
			a.renews(seat, s)
		}
	}
	for i, s := range list {
		seat, known := a.seat[s.Seat]
		if !known || !s.wellFormed() {
			continue
		}
		if had, have := a.stored(seat, s); have && had.same(s) && bytes.Equal(had.Sig, s.Sig) {
			list[i].by = had.by
		} else if by, signed := a.signer(seat, s); signed {
			list[i].by = by
		} else {
			continue
		}
		ok[i] = true
		g := groupOf(s)
		if seats[g] == nil {
			seats[g] = map[int]bool{}
		}
		seats[g][seat] = true
	}
	for i, s := range list {
		if !ok[i] {
			continue
		}
		seat := a.seat[s.Seat]
		if seat == a.me && s.by == a.by() && !a.rec.knows(s) {
			a.retire("someone holds a signature of this seat that its record doesn't have")
		}
		if seat == a.me && s.Kind == Joins && s.by != "" && a.retired == "" {
			a.retire("this seat gave its key up for a new one")
		}
		t, had := a.top[seat][s.slot()]
		if now, then := a.rank(seat, s.by), a.rank(seat, t.by); !had || now > then || now == then && (s.View > t.View || s.View == t.View && s.Round > t.Round || s.Attempt > t.Attempt) {
			a.top[seat][s.slot()] = s
		}
		if s.onward() {
			a.storeOn(seat, s)
			continue
		}
		whole := len(seats[groupOf(s)]) >= a.q
		if s.View < a.final.view || s.View > a.view+viewsAhead && !whole {
			continue
		}
		// More than two votes of one seat in a view prove nothing more, and could fill the memory.
		if t := a.turn(s.View); !whole && (s.Kind == Vote && crowded(t.votes, seat) || s.Kind == Final && crowded(t.finals, seat)) {
			continue
		}
		a.store(seat, s)
	}
}

func groupOf(s Signed) group {
	g := group{s.Kind, s.View, s.Batch}
	if s.Kind == Skip {
		g.batch = ID{}
	}
	return g
}

func crowded(m map[ID]map[int]Signed, seat int) bool {
	n := 0
	for _, by := range m {
		if _, ok := by[seat]; ok {
			n++
		}
	}
	return n >= 2
}

func (a *Core) stored(seat int, s Signed) (Signed, bool) {
	if s.onward() {
		return a.storedOn(seat, s)
	}
	t := a.turns[s.View]
	if t == nil {
		return Signed{}, false
	}
	var had Signed
	var ok bool
	switch s.Kind {
	case Vote:
		had, ok = t.votes[s.Batch][seat]
	case Final:
		had, ok = t.finals[s.Batch][seat]
	case Skip:
		had, ok = t.skips[seat]
	case Here:
		had, ok = t.heres[seat]
	}
	return had, ok
}

func (a *Core) store(seat int, s Signed) {
	if s.onward() {
		a.storeOn(seat, s)
		return
	}
	if _, ok := a.stored(seat, s); !ok {
		a.watch.did(a.now, s.Seat)
		if seat != a.me && s.Kind != Here {
			a.lone.worked = a.now
		}
	}
	t := a.turn(s.View)
	put := func(m map[ID]map[int]Signed) {
		if m[s.Batch] == nil {
			m[s.Batch] = map[int]Signed{}
		}
		if _, ok := m[s.Batch][seat]; !ok {
			m[s.Batch][seat] = s
		}
	}
	switch s.Kind {
	case Vote:
		put(t.votes)
	case Final:
		put(t.finals)
	case Skip:
		if had, ok := t.skips[seat]; !ok || had.Saw == Nothing {
			t.skips[seat] = s
		}
	case Here:
		if s.Round > t.heres[seat].Round {
			t.heres[seat] = s
		}
	}
	for _, other := range a.of(t, seat) {
		a.twice(seat, other, s)
	}
}

// twice reports two signatures of a seat if no honest one makes both.
func (a *Core) twice(seat int, x, y Signed) {
	if !a.caught[seat] && x.contradicts(y) {
		a.caught[seat] = true
		x.List, x.Back, x.At, y.List, y.Back, y.At = nil, nil, 0, nil, nil, 0 // the signatures cover only their hashes
		a.out = append(a.out, Effect{Caught: x.Seat, Twice: &Twice{Epoch: a.c.Epoch, Signed: []Signed{x, y}}})
	}
}

// of is what this seat holds of another's votes, finals and skip in a view.
func (a *Core) of(t *turn, seat int) (out []Signed) {
	for _, m := range []map[ID]map[int]Signed{t.votes, t.finals} {
		for _, id := range sorted(m) {
			if s, ok := m[id][seat]; ok {
				out = append(out, s)
			}
		}
	}
	if s, ok := t.skips[seat]; ok {
		out = append(out, s)
	}
	return out
}

func sorted[V any](m map[ID]V) []ID {
	return slices.SortedFunc(maps.Keys(m), func(x, y ID) int { return slices.Compare(x[:], y[:]) })
}

func list(m map[int]Signed) (out []Signed) {
	for _, i := range slices.Sorted(maps.Keys(m)) {
		out = append(out, m[i])
	}
	return out
}

// certified is the batch that has its votes in a view, if one has.
func (a *Core) certified(view uint64) (ID, bool) {
	if t := a.turns[view]; t != nil {
		for _, id := range sorted(t.votes) {
			if len(t.votes[id]) >= a.q {
				return id, true
			}
		}
	}
	return ID{}, false
}

func (a *Core) skipped(view uint64) bool {
	t := a.turns[view]
	return t != nil && len(t.skips) >= a.q
}

// tip is the newest certified batch, or the one that is final. known is false while this seat can't build on it, as it
// lacks the batch or hasn't checked it.
func (a *Core) tip() (n *node, known bool) {
	views := slices.Sorted(maps.Keys(a.turns))
	for _, v := range slices.Backward(views) {
		if v <= a.final.view {
			break
		}
		if id, ok := a.certified(v); ok {
			n := a.nodes[id]
			return n, n != nil && n.status == valid
		}
	}
	return a.final, true
}

// Over says whether the epoch has ended for good: more than half of its seats moved after the batch that ends it, or went on
// without the rest.
func (a *Core) Over() bool { return a.finality != nil && a.finality.Over() }

// busy says whether there is anything to agree on. Without, nobody leads, skips or sends.
func (a *Core) busy() bool {
	if a.end != nil || a.Over() {
		return false
	}
	tip, known := a.tip()
	if !known || tip != a.final {
		return true
	}
	return a.stepDue(tip) || tip.log.CloseDue() || len(a.waiting(tip, 0, nil)) > 0
}

func (a *Core) stepDue(n *node) bool {
	if n.log.Head().Round >= a.round() {
		return false
	}
	r, ok := n.log.StepDue()
	return ok && r <= a.round() || a.changeDue(n)
}

// passed says whether an entry's place in its author's chain is taken, or comes right after another entry than the one it
// names. Then it can never be logged.
func passed(l Log, w order.Waiting) bool {
	n, prev := l.Next(w.Author)
	return w.N < n || w.N == n && w.Prev != prev
}

// waiting are the entries held for a while that can be logged after n, by a batch that sets these aside.
func (a *Core) waits(n *node, while time.Duration, aside []order.Place) (out []order.Waiting) {
	for _, id := range slices.Sorted(maps.Keys(a.entries)) {
		e := a.entries[id]
		if a.now-e.at < while {
			continue
		}
		if w, ok := n.read(e.Entry, aside); ok {
			out = append(out, w)
		}
	}
	return out
}

// read says whether n's log could take an entry once it is its author's turn.
func (n *node) read(e Entry, aside []order.Place) (order.Waiting, bool) {
	if len(aside) > 0 || len(e.Raw) == 0 {
		w, err := n.log.Read(e, aside)
		return w, err == nil && w.ID == e.ID
	}
	r, had := n.reads[e.ID]
	if !had || r.raw != &e.Raw[0] {
		w, err := n.log.Read(e, nil)
		r = reading{&e.Raw[0], w, err == nil && w.ID == e.ID}
		if n.reads == nil {
			n.reads = map[string]reading{}
		}
		n.reads[e.ID] = r
	}
	return r.w, r.ok
}

// waiting are those of them that n's log can take.
func (a *Core) waiting(n *node, while time.Duration, aside []order.Place) []order.Waiting {
	return order.Ready(n.log.Next, a.waits(n, while, aside))
}

// owed is the list that goes with a signature on n: what this seat has held for a while and n's log lacks. What the epoch's
// last batch lacks is owed by the next epoch's first.
func (a *Core) owed(n *node) []string {
	if n == nil || n.log == nil || n.closed && !n.ends {
		return nil
	}
	return order.List(n.id, n.log.Next, a.waiting(n, heldBefore, nil))
}

// listing adds to a signature what goes with it on n.
func (a *Core) listing(s Signed, n *node) Signed {
	s.List = a.owed(n)
	if n != nil && n.log != nil && (!n.closed || n.ends) {
		for _, p := range n.log.Spots() {
			if len(s.Back) < maxBack && a.watch.back(a.now, p) {
				r := Return{Person: p.Person}
				if p.ReadyDue > 0 {
					r.Ready = a.watch.people[p.Person].ready
				}
				s.Back, s.At = append(s.Back, r), a.beacon.Round
			}
		}
	}
	return s
}

// settle does whatever can be done now.
func (a *Core) settle() {
	a.follow()
	for a.connect() {
		a.follow()
	}
	a.questions()
	a.watching()
	a.leave()
	a.goingOn()
	if a.Over() || a.rec.joined() || a.parted() {
		return
	}
	if !a.busy() {
		a.since = a.now
		a.gap = resendFirst
		a.resent = a.now
		return
	}
	a.giveUp()
	a.note() // before it leads, since its own note may be the last that its step needs
	a.lead()
	a.vote()
	a.skip()
	a.follow()
	if a.now-a.resent >= a.gap {
		a.resent, a.gap = a.now, min(2*a.gap, resendMost)
		a.resend()
	}
}

// follow moves on with the certificates it holds: to the view after the newest, with a final for each batch that has
// its votes, and with what is final.
func (a *Core) follow() {
	if a.end != nil {
		return
	}
	for _, v := range slices.Sorted(maps.Keys(a.turns)) {
		if v <= a.final.view {
			continue
		}
		if id, ok := a.certified(v); ok {
			if a.sign(Signed{Kind: Final, View: v, Batch: id}) {
				s, _ := a.rec.at(Final, v)
				a.send("", Message{Signed: append(list(a.turn(v).votes[id]), s)})
			}
			a.enter(v+1, false)
		} else if a.skipped(v) {
			a.enter(v+1, true)
		}
	}
	for _, v := range slices.Backward(slices.Sorted(maps.Keys(a.turns))) {
		if v <= a.final.view {
			break
		}
		for _, id := range sorted(a.turns[v].finals) {
			if n := a.nodes[id]; len(a.turns[v].finals[id]) >= a.q && n != nil && n.status == valid {
				a.finish(n, list(a.turns[v].finals[id]))
				return
			}
		}
	}
}

// enter goes to a later view. Each skipped turn gives the next one longer.
func (a *Core) enter(view uint64, skipped bool) {
	if view <= a.view {
		return
	}
	if skipped {
		if a.timer < 40*time.Second {
			a.timer *= 2
		} else {
			a.timer = max(a.timer+10*time.Second, time.Minute)
		}
		f := Failed{Epoch: a.c.Epoch, Skips: list(a.turn(view - 1).skips)}
		a.send("", Message{Signed: f.Skips})
		f.Tried = a.tried(f)
		a.keepFailed(f)
	}
	a.view, a.since, a.lock, a.draft = view, a.now, nil, nil
	a.gap, a.resent = resendFirst, a.now
}

// closings are empty batches with the votes that this seat holds for them, as far as those are enough.
func (a *Core) closings(tail []Full) (out []Closing) {
	for _, full := range tail[:min(len(tail), maxClosing)] {
		h := full.Batch.Header
		c := Closing{h, list(a.turn(h.View).votes[h.ID()])}
		if len(c.Votes) < a.q {
			break
		}
		out = append(out, c)
	}
	return out
}

// finish makes n final, and every batch before it.
func (a *Core) finish(n *node, cert []Signed) {
	var run []Full
	for m := n; m != a.final; m = m.parent {
		if m == nil || m.batch == nil {
			return // it doesn't hold the batches between yet, or this one is beside the final one
		}
		run = append(run, Full{*m.batch, m.entries})
	}
	slices.Reverse(run)
	tail := 0
	for m := n; m != a.final; m = m.parent {
		if m.closed && !m.ends {
			tail++
		}
		if m.ends {
			a.last = m
			a.end = &Start{Epoch: a.c.Epoch, Batch: *m.batch, Seats: a.seats, Order: a.c.Order, Votes: list(a.turn(m.view).votes[m.id]), Closing: a.closings(run[len(run)-tail:])}
		}
	}
	l := n.log
	if a.last != nil { // the next epoch goes on from there, whatever came after it
		l = a.last.log
	}
	a.on.due = -1
	a.dropFailed(n.view)
	for _, full := range run {
		a.watch.final(a.now, Turn{a.c.Epoch.Number, full.Batch.Header.View}, a.seats)
	}
	a.out = append(a.out, Effect{Final: &Finality{Epoch: a.c.Epoch, Batches: run[:len(run)-tail], Tail: run[len(run)-tail:], Cert: cert, Votes: list(a.turn(n.view).votes[n.id]), Log: l, End: a.end}})
	a.final, a.cert, a.spots = n, cert, l.Spots()
	a.finality = a.out[len(a.out)-1].Final
	n.parent = nil
	if a.last != nil {
		a.last.parent = nil
	}
	if a.me >= 0 {
		for _, id := range sorted(a.saved) {
			if a.saved[id] <= n.view {
				a.out = append(a.out, Effect{Save: batchFile + id.String()})
				delete(a.saved, id)
			}
		}
		if a.retired == "" { // a seat without its record mustn't make one that looks whole the next time
			a.rec.raise(n.view)
			a.out = append(a.out, Effect{Save: recordFile, Data: a.rec.bytes(), Key: a.key})
		}
	}
	maps.DeleteFunc(a.nodes, func(_ ID, m *node) bool { return m != n && m != a.last && m.view <= n.view })
	maps.DeleteFunc(a.turns, func(v uint64, _ *turn) bool { return v < n.view })
	named := map[string]bool{} // by a later batch: that one's log may take what this one's can't yet
	for _, m := range a.nodes {
		if m.batch != nil && m.view > n.view {
			for _, id := range m.batch.Body.Entries {
				named[id] = true
			}
		}
	}
	for _, id := range slices.Sorted(maps.Keys(a.entries)) {
		e := a.entries[id]
		w, err := n.log.Read(e.Entry, nil)
		if !named[id] && (err != nil || passed(n.log, w)) {
			a.drop(id)
			continue
		}
		if e.named = named[id]; err == nil {
			e.w = w
		}
		a.entries[id] = e
	}
	maps.DeleteFunc(a.wanted, func(id string, _ bool) bool { return !named[id] })
	clear(a.asked)
	a.timer = max(firstTimer, a.timer/2)
	a.enter(n.view+1, false)
	a.gap, a.resent = resendFirst, a.now
}

func (a *Core) newQuestion() *question {
	q := &question{made: a.now, got: map[int]bool{}}
	if _, err := a.c.Rand.Read(q.nonce[:]); err != nil {
		panic(err)
	}
	a.ask(q)
	return q
}

func (a *Core) ask(q *question) {
	q.at = a.now
	a.send("", Message{Ask: &Ask{Nonce: q.nonce, Final: a.final.view, View: a.view}})
}

// heard says whether others have told this seat what it signed since its program started. Where it was alone there was nobody to ask.
func (a *Core) heard() bool { return a.c.Asked || a.n > 1 && a.start == nil }

// questions asks again what wasn't answered.
func (a *Core) questions() {
	if a.start != nil && len(a.start.got) >= a.f+1 {
		a.start = nil
	}
	if a.start != nil && a.now-a.start.at >= askAgain {
		a.ask(a.start)
	}
}

// answer gives what this seat holds of the asker's newest signatures and its own, whatever it is waiting for itself,
// and what an asker who is behind lacks.
func (a *Core) answer(from string, q Ask) {
	if a.me >= 0 {
		ans := Answer{Nonce: q.Nonce, To: from, Yours: []Signed{}, Mine: newest(a.top[a.me])}
		if i, ok := a.seat[from]; ok {
			ans.Yours = newest(a.top[i])
			if l := a.led[i]; l.Sig != nil {
				ans.Led = &l
			}
		}
		ans.Sig = a.c.Answer(ans.statement(a.c.Epoch, a.c.Me))
		a.send(from, Message{Answer: &ans})
	}
	a.behind(from, At{a.c.Epoch, q.Final, q.View})
}

// ahead asks someone who is in a later epoch for the end of this one.
func (a *Core) ahead(who string) {
	if at, ok := a.asked["ahead "+who]; who == "" || ok && a.now-at < pastAgain {
		return
	}
	a.asked["ahead "+who] = a.now
	a.send(who, Message{Want: &Want{}})
}

// behind hands over what someone lacks who is behind in this epoch.
func (a *Core) behind(from string, at At) {
	name := "behind " + from
	if t, ok := a.asked[name]; ok && a.now-t < pastAgain {
		return
	}
	if at.Epoch == a.c.Epoch && (at.Final < a.final.view || at.View < a.view) {
		a.asked[name] = a.now
		a.send(from, a.latest())
	}
}

// onSlot keeps a seat's newest signature in an attempt apart from that in a view.
const onSlot = "on "

func (s Signed) slot() Kind {
	if s.Attempt > 0 {
		return onSlot + s.Kind
	}
	return s.Kind
}

func newest(m map[Kind]Signed) []Signed {
	out := []Signed{}
	for _, k := range []Kind{Vote, Final, Skip, Here, Moves, Joins, Alone, onSlot + Starts, onSlot + Vote, onSlot + Holds, onSlot + Final, onSlot + Skip} {
		if s, ok := m[k]; ok {
			out = append(out, s)
		}
	}
	return out
}

func (a *Core) answered(from int, ans Answer) {
	if ans.To != a.c.Me || from == a.me {
		return
	}
	var open []*question
	for _, q := range []*question{a.start, a.lock} {
		if q != nil && q.nonce == ans.Nonce {
			open = append(open, q)
		}
	}
	if open == nil || !signedBy(a.c.Verify, a.c.Seats[from].Machine, ans.statement(a.c.Epoch, a.c.Seats[from].Person), ans.Sig) {
		return
	}
	if l := ans.Led; l != nil && a.me >= 0 && l.Header.EpochName == a.c.Epoch && l.Header.View > 0 && a.leader(l.Header.View) == a.me &&
		a.verify(a.panel, a.me, l.Header.Statement(), l.Sig) {
		a.sawLed(a.me, *l)
	}
	a.take(ans.Yours)
	a.take(ans.Mine)
	for _, q := range open {
		q.got[from] = true
	}
}

// latest is what someone needs who is behind: the newest final batch with its certificates, and everything later.
func (a *Core) latest() Message {
	m := Message{Signed: slices.Clone(a.cert)}
	for _, v := range slices.Sorted(maps.Keys(a.turns)) {
		t := a.turns[v]
		if id, ok := a.certified(v); ok {
			m.Signed = append(m.Signed, list(t.votes[id])...)
			m.Signed = append(m.Signed, list(t.finals[id])...)
			if n := a.nodes[id]; n != nil && n.batch != nil {
				m.Batches = append(m.Batches, *n.batch)
			}
		} else if a.skipped(v) {
			m.Signed = append(m.Signed, list(t.skips)...)
		}
	}
	if a.end != nil && !a.rec.went() {
		m.Signed = append(m.Signed, list(a.on.moved[a.last.id])...)
	}
	return m
}

// resend sends again what others may have missed.
func (a *Core) resend() {
	m := a.latest()
	m.Failed = a.given()
	if t := a.turns[a.view]; t != nil {
		for _, id := range sorted(t.votes) {
			m.Signed = append(m.Signed, list(t.votes[id])...)
		}
		m.Signed = append(m.Signed, list(t.skips)...)
		m.Signed = append(m.Signed, list(t.heres)...)
		for _, id := range t.led {
			if n := a.nodes[id]; n != nil {
				m.Batches = append(m.Batches, *n.batch)
			}
		}
	}
	if a.me >= 0 {
		m.Signed = append(m.Signed, a.rec.Signed...)
	}
	if tip, known := a.tip(); known {
		for _, id := range a.owed(tip) {
			m.Entries = append(m.Entries, a.entries[id].Entry)
		}
	}
	a.send("", m)
}

// give answers a Want.
func (a *Core) give(to string, w Want) {
	var m Message
	for _, id := range w.Batches[:min(len(w.Batches), maxWanted)] {
		if n := a.nodes[id]; n != nil && n.batch != nil {
			m.Batches, m.Entries = append(m.Batches, *n.batch), append(m.Entries, n.entries...)
		} else if full, ok := a.c.Old(id); ok {
			m.Batches, m.Entries = append(m.Batches, full.Batch), append(m.Entries, full.Entries...)
		}
	}
	for _, id := range w.Entries {
		if e, ok := a.entries[id]; ok {
			m.Entries = append(m.Entries, e.Entry)
		}
	}
	if m.Batches != nil || m.Entries != nil {
		a.send(to, m)
	}
}

// want asks the others for something once in a while.
func (a *Core) want(w Want, name string) {
	if at, ok := a.asked[name]; ok && a.now-at < askAgain/4 {
		return
	}
	a.asked[name] = a.now
	a.send("", Message{Want: &w})
}
