package agree

import (
	"bytes"
	"cmp"
	"container/heap"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"math/rand"
	"reflect"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/order"
	"strings"
)

// A simulation of whole swarms in one process, with no network and no real clock: a seed gives the same run every time.

const second = time.Second

// toyEntry is an entry of the simulation's log.
type toyEntry struct {
	Author string
	N      uint64
	Urgent bool          // a ballot, for the end that is open
	Opens  uint64        // opens something that ends so many rounds after the next step
	Takes  time.Duration // how long a seat takes to check it
	Prev   string
	Key    int  // which of its author's keys signed it
	Rotate bool // gives its author the next key
	Salt   int
	Seat   string // what it does to its author's place: machine, key, leave, out
	Holds  []byte // the seat key it names
	End    *End   // gives the log up in which it was made, after Seen
	Seen   Head
}

// toyPlace is a person's place for a machine, as the real state has it.
type toyPlace struct {
	Key, Signs []byte
	Seated     bool
	Leaving    bool
	Went       bool
	Out        uint64
	ReadyDue   int64
}

func (t toyEntry) entry() Entry {
	raw, _ := json.Marshal(t)
	h := sha256.Sum256(raw)
	return Entry{ID: ID(h).String(), Raw: raw}
}

// toyTail is an author's chain in the log: its next place, its last entry, and its key.
type toyTail struct {
	N    uint64
	Prev string
	Key  int
}

// toyLog stands in for a swarm's state.
type toyLog struct {
	head    Head
	next    map[string]toyTail
	waiting []uint64 // opened, and not started before the next step
	ends    []uint64
	closed  int
	late    int            // ballots that came after their end had closed
	behind  int            // draws whose time passed while the log stood still
	stalls  map[string]int // how many entries of an author were set aside
	places  map[string]toyPlace
	changed uint64
	day     uint64 // rounds between two boundaries, or 0
	order   []byte
	epoch   uint64
	ended   bool
	pauses  bool     // two seats never go on as one
	fewest  int      // how many seats have to go on
	over    bool     // given up for another log
	was     []string // who had a seat in the epoch before
	had     []string // who had a seat as the epoch began
	moved   bool     // it changed the seats or a key, so it started nothing that waited
	sizes   []Head
	starts  []toyStart // of epochs that began with one seat going on alone, or with everyone since a record was lost
}

// toyStart is what the log keeps of a start, as the real state does.
type toyStart struct {
	from      uint64 // the epoch in which it was signed
	epoch     uint64 // the one that it begins
	id        ID
	by, first string
}

// givesUp says whether the log can be the one that e gives up, as far as it can tell, as the real state does.
func (l *toyLog) givesUp(e *End) bool {
	var own, before, last toyStart
	for _, x := range l.starts {
		if x.from+1 == e.Since {
			own = x
		} else if x.from+1 < e.Since {
			before = x
		}
		if x.epoch+1 == e.Since {
			last = x
		}
		if x.id == e.Start.named() {
			return false
		}
	}
	if e.Since > l.epoch+1 || own.id != e.Own || before.id != e.Before || e.Own == (ID{}) && e.Start == nil {
		return false
	}
	other := ""
	if o := e.Start; o != nil {
		if o.Number+1 != e.Since || last.id != (ID{}) && last.id != o.Start {
			return false
		}
		if o.Alone != nil {
			other = o.Seats[0].Person
		}
	}
	claim := func(who string) int {
		switch who {
		case own.first:
			return 0
		case "":
			return 1
		}
		return 2
	}
	return own.first == "" || claim(own.by) >= claim(other)
}

const toyDrop, toyMany, toyGap = 300, 67, 200

func (l *toyLog) Seats() (out []Seat) {
	for _, p := range l.Spots() {
		if s := p.Seat; p.Seated {
			s.Key = l.places[p.Person].Signs
			out = append(out, s)
		}
	}
	return out
}

func (l *toyLog) Spots() (out []Spot) {
	for _, name := range slices.Sorted(maps.Keys(l.places)) {
		p := l.places[name]
		out = append(out, Spot{Seat: Seat{Person: name, Key: p.Key, Machine: []byte("machine " + name)}, Seated: p.Seated, May: p.Out <= l.head.Round, Went: p.Went, ReadyDue: p.ReadyDue})
	}
	return out
}

func (l *toyLog) DropAfter() uint64 { return max(toyDrop, l.StopLimit()+toyGap) }
func (l *toyLog) StopLimit() uint64 {
	n := 0
	for _, p := range l.places {
		if p.Seated {
			n++
		}
	}
	return 60 + 20*uint64(min(20, order.Faulty(n)))
}
func (l *toyLog) Epoch() uint64 { return l.epoch }
func (l *toyLog) GivenUp() bool { return l.over }

// First goes by name.
func (l *toyLog) First(people []string) string { return slices.Min(people) }
func (l *toyLog) MayBeAlone() bool             { return !l.pauses }
func (l *toyLog) Fewest() int                  { return l.fewest }
func (l *toyLog) Order() []byte                { return l.order }

func (l *toyLog) NewKey(e Entry) (string, ed25519.PublicKey, error) {
	var t toyEntry
	if json.Unmarshal(e.Raw, &t) != nil || t.Seat != "key" && (t.Seat != "machine" || len(l.Seats()) > 1) {
		return "", nil, errors.New("it names no seat key")
	}
	if p := l.places[t.Author]; !p.Seated || bytes.Equal(p.Key, t.Holds) {
		return t.Author, nil, errors.New("it has no effect")
	}
	return t.Author, t.Holds, nil
}

func (l *toyLog) GoOn(o Onward) (Log, error) {
	n := *l
	on := o.People()
	n.places = maps.Clone(l.places)
	for _, e := range o.Keys {
		name, key, err := n.NewKey(e)
		if err != nil {
			return nil, err
		}
		p := n.places[name]
		p.Key, p.Signs = key, key
		n.places[name], on = p, append(on, name)
	}
	for _, name := range on {
		if !l.places[name].Seated {
			return nil, fmt.Errorf("%s has no seat", name)
		}
	}
	for name, p := range n.places {
		if p.Seated && !slices.Contains(on, name) {
			p.Seated, p.Signs, p.Leaving = false, nil, false
			if o.Idle {
				p.ReadyDue = l.head.Size
			}
			n.places[name] = p
		}
	}
	n.epoch, n.changed, n.ended = l.epoch+1, l.head.Round, false
	if o.Alone != nil || o.All {
		x, had := toyStart{from: o.Number, epoch: n.epoch, id: o.ID()}, l.had
		if o.Number < l.epoch { // its last batch had ended the epoch
			had = l.was
		}
		if o.Alone != nil {
			x.by = o.Seats[0].Person
		}
		if len(had) == 2 {
			x.first = l.First(had)
		}
		n.starts = append(slices.Clip(l.starts), x)
	}
	n.had = persons(n.Seats())
	n.head.State = n.sum()
	n.sizes = append(l.sizes[:len(l.sizes)-1:len(l.sizes)-1], n.head)
	return &n, nil
}

func (l *toyLog) sum() ID {
	return sha256.Sum256(fmt.Append(nil, l.next, l.ends, l.waiting, l.closed, l.stalls, l.places, l.changed, l.order, l.epoch))
}
func (l *toyLog) Root(size int64) (ID, bool) {
	for _, h := range l.sizes {
		if h.Size == size {
			return h.Root, true
		}
	}
	return ID{}, false
}

// Count is as in the real state: the others leave these checks to it.
func (l *toyLog) Count(n Notes, round uint64) (out Notes) {
	if len(l.Seats()) > toyMany && round < l.changed+toyGap {
		return Notes{KeyGone: n.KeyGone}
	}
	out.KeyGone = n.KeyGone
	keep := func(l []string, ok func(string) bool) (kept []string) {
		for _, p := range l {
			if ok(p) {
				kept = append(kept, p)
			}
		}
		return kept
	}
	out.Silent = keep(n.Silent, func(p string) bool { return l.places[p].Seated })
	out.Idle = keep(n.Idle, func(p string) bool { return l.places[p].Seated && !slices.Contains(out.Silent, p) })
	out.Back = keep(n.Back, func(p string) bool {
		c := l.places[p]
		return !c.Seated && c.Out <= round && (c.ReadyDue == 0 || slices.Contains(n.Ready, p))
	})
	out.Ready = keep(n.Ready, func(p string) bool { return slices.Contains(out.Back, p) })
	if len(out.Back) == 0 && !slices.ContainsFunc(l.Seats(), func(s Seat) bool { return !l.goes(s.Person, out, round) }) {
		out.Silent, out.Idle = nil, nil
	}
	return out
}

// othersSign says whether a seat but this person's stays, as far as the batch so far says: the last one can't be given up.
func (l *toyLog) othersSign(name string) bool {
	return slices.ContainsFunc(l.Seats(), func(s Seat) bool { return s.Person != name && !l.places[s.Person].Leaving })
}

// goes says whether a seat is given up with these notes. Where nobody would be left, nobody goes.
func (l *toyLog) goes(name string, n Notes, round uint64) bool {
	p := l.places[name]
	return p.Seated && (slices.Contains(n.Silent, name) || slices.Contains(n.Idle, name) || p.Leaving || p.Out > round)
}

// settle changes the seats as a batch says.
func (l *toyLog) settle(w Work, before *toyLog, moved bool) (Notes, error) {
	n, stepped := w.Notes, len(w.Steps) > 0
	if !stepped && !n.empty() {
		if !w.Build {
			return n, errors.New("notes without a step")
		}
		n = Notes{}
	}
	if stepped {
		can := l.Count(n, l.head.Round)
		if w.Build {
			n = can
		} else if fmt.Sprint(can) != fmt.Sprint(n) {
			return n, fmt.Errorf("the notes say what can't be: %+v, not %+v", n, can)
		}
		for _, p := range l.Count(w.Due, l.head.Round).Back {
			if !slices.Contains(n.Back, p) {
				return n, fmt.Errorf("%s was due to come back", p)
			}
		}
	}
	free := len(before.Seats()) <= toyMany || stepped && l.head.Round >= l.changed+toyGap
	going, left := map[string]bool{}, len(n.Back)
	for _, s := range l.Seats() {
		if going[s.Person] = free && l.goes(s.Person, n, l.head.Round); !going[s.Person] {
			left++
		}
	}
	changed, rekeyed := false, false
	for name, p := range l.places { // each place's change depends only on itself
		was := p
		switch {
		case going[name] && left > 0:
			p.Went = p.Leaving && p.Out <= l.head.Round && !slices.Contains(n.Silent, name) && !slices.Contains(n.Idle, name)
			p.Seated, p.Signs, p.Leaving = false, nil, false
			if slices.Contains(n.Idle, name) {
				p.ReadyDue = l.head.Size
			}
			changed = true
		case slices.Contains(n.Back, name):
			p.Seated, p.Signs, p.Went, p.ReadyDue, changed = true, p.Key, false, 0, true
		case p.Seated && !bytes.Equal(p.Key, p.Signs):
			p.Signs, rekeyed = p.Key, true
		}
		if fmt.Sprint(was) != fmt.Sprint(p) {
			l.places[name] = p
		}
	}
	if changed {
		l.changed = l.head.Round
	}
	l.moved = changed || rekeyed
	if l.ended = l.moved || moved || l.over; l.ended {
		l.epoch++
		l.was, l.had = l.had, persons(l.Seats())
	}
	return n, nil
}

func (l *toyLog) Head() Head { return l.head }
func (l *toyLog) tail(author string) toyTail {
	if t, ok := l.next[author]; ok {
		return t
	}
	return toyTail{N: 1}
}

func (l *toyLog) Next(author string) (uint64, string) {
	t := l.tail(author)
	return t.N, t.Prev
}

func (l *toyLog) Read(e Entry, aside []order.Place) (order.Waiting, error) {
	var t toyEntry
	if h := sha256.Sum256(e.Raw); ID(h).String() != e.ID || json.Unmarshal(e.Raw, &t) != nil || t.N == 0 {
		return order.Waiting{}, errors.New("no entry")
	}
	if root, ok := l.Root(t.Seen.Size); t.End != nil && (!ok || root != t.Seen.Root) {
		return order.Waiting{}, errors.New("it is for another log")
	}
	if t.End != nil && !l.givesUp(t.End) {
		return order.Waiting{}, errors.New("it gives up another log")
	}
	if key := l.tail(t.Author).Key; t.Key != key {
		return order.Waiting{}, errors.New("another key")
	}
	stalls := l.stalls[t.Author]
	for _, a := range aside {
		if a.Author == t.Author {
			stalls++
		}
	}
	if stalls > 1 {
		return order.Waiting{}, errors.New("its author has to wait")
	}
	w := order.Waiting{ID: e.ID, Author: t.Author, Person: t.Author, N: t.N, Prev: t.Prev, Urgent: t.Urgent, Size: len(e.Raw)}
	if t.Seat == "key" {
		w.Seat = t.Author
	}
	return w, nil
}

func (l *toyLog) StepDue() (uint64, bool) {
	if l.over {
		return 0, false
	}
	if len(l.waiting) > 0 || l.behind > 0 {
		return l.head.Round, true
	}
	due, ok := uint64(0), false
	for _, e := range l.ends {
		if e > l.head.Round && (!ok || e < due) {
			due, ok = e, true
		}
	}
	return due, ok
}

func (l *toyLog) CloseDue() bool {
	return !l.over && slices.ContainsFunc(l.ends, func(e uint64) bool { return e <= l.head.Round })
}
func (l *toyLog) Ended() bool { return l.ended }

func (l *toyLog) run(w Work) (*toyLog, Ran) {
	r := Ran{Batch: w.Batch, Turn: w.Turn, Steps: w.Steps}
	n, notes, err := l.after(w)
	if r.Notes, r.Err = notes, err; err == nil {
		r.Log = n
	}
	return n, r
}

func (l *toyLog) after(w Work) (*toyLog, Notes, error) {
	if l.over {
		return nil, Notes{}, errors.New("the log was given up")
	}
	n := *l
	n.places = maps.Clone(l.places)
	n.next, n.ends, n.waiting, n.stalls = maps.Clone(l.next), slices.Clone(l.ends), slices.Clone(l.waiting), map[string]int{}
	maps.Copy(n.stalls, l.stalls)
	for _, a := range w.Aside {
		at := n.tail(a.Author)
		if at.N != a.N {
			return nil, Notes{}, errors.New("set aside out of place")
		}
		n.next[a.Author] = toyTail{a.N + 1, a.ID, at.Key}
		n.stalls[a.Author]++
	}
	for _, e := range w.Entries {
		var t toyEntry
		if err := json.Unmarshal(e.Raw, &t); err != nil {
			return nil, Notes{}, err
		}
		at := n.tail(t.Author)
		if at.N != t.N || at.Prev != t.Prev || l.tail(t.Author).Key != t.Key {
			return nil, Notes{}, fmt.Errorf("entry %d of %s out of place", t.N, t.Author)
		}
		overtaken := at.Key != t.Key
		at.N, at.Prev = t.N+1, e.ID
		if t.Rotate && !overtaken {
			at.Key++
		}
		n.next[t.Author] = at
		if overtaken {
			continue
		}
		if t.Opens > 0 {
			n.waiting = append(n.waiting, t.Opens)
		}
		n.over = n.over || t.End != nil
		p, had := n.places[t.Author]
		switch t.Seat {
		case "machine":
			p.Key = t.Holds
			n.places[t.Author] = p
		case "key":
			if had && slices.Contains(w.Notes.KeyGone, t.Author) {
				p.Key = t.Holds
				n.places[t.Author] = p
			}
		case "leave":
			if p.Leaving = p.Seated && n.othersSign(t.Author); had {
				n.places[t.Author] = p
			}
		}
	}
	if !w.Unclosed {
		slices.Sort(n.ends)
		for range w.Ends {
			if len(n.ends) == 0 || n.ends[0] > n.head.Round {
				break
			}
			n.ends, n.closed = n.ends[1:], n.closed+1
		}
	}
	moved, ends := false, n.ends
	for i, s := range w.Steps {
		if s.Round <= n.head.Round {
			return nil, Notes{}, errors.New("the clock went back")
		}
		if n.day > 0 && s.Round/n.day > n.head.Round/n.day {
			moved, n.order = true, fmt.Append(nil, s.Round/n.day)
		}
		n.head.Round, n.behind = s.Round, 0
		for _, o := range n.waiting {
			if i == 0 {
				n.ends = append(n.ends, s.Round+o)
			}
		}
	}
	n.head.Size += int64(len(w.Entries) + len(w.Steps))
	notes, err := n.settle(w, l, moved)
	if err != nil {
		return nil, notes, err
	}
	if n.moved {
		n.ends = ends
	} else if len(w.Steps) > 0 {
		n.waiting = nil
	}
	if len(w.Entries)+len(w.Steps) > 0 { // as in a real log, whose root is that of its entries and steps
		data, _ := json.Marshal([]any{l.head.Root, w.Entries, w.Steps})
		n.head.Root = sha256.Sum256(data)
	}
	n.head.State = n.sum()
	n.sizes = append(l.sizes[:len(l.sizes):len(l.sizes)], n.head)
	return &n, notes, nil
}

func toySign(key, statement []byte) []byte {
	h := sha256.Sum256(append(slices.Clone(key), statement...))
	return h[:]
}

// toySeat is a computer with a seat. It may be stopped between any two effects.
type toySeat struct {
	i       int
	core    *Program
	twin    *Program // a dishonest seat's other face
	disk    map[string][]byte
	records map[string]*toyRecord // by seat key
	epoch   Config                // the newest it has come to
	final   *Finality
	past    map[EpochName]*Finality
	keys    int    // how many seat keys it has made
	posted  string // its newest entry about its place
	gone    bool   // it is away for long
	mute    bool   // it answers, and does none of its seat's work
	leaves  bool   // it wants no seat for now
	old     map[ID]Full
	chain   []ID
	path    Path
	asks    time.Duration // since when its person has to choose between two logs
	bare    bool          // it lost a record, and another log may still have that key
	names   []byte        // the key that it names a machine with
	end     *End          // with which its log was given up
	logged  map[string]bool
	up      bool
	asleep  time.Duration // how long it has slept in all
	stopped time.Duration
	run     int // counts its starts, so that what was meant for an earlier one is dropped
	retired string
	wake    time.Duration
	lost    bool // its record was taken away
	checked bool // the signatures of the draws that waited, which it then remembers until it stops
	queued  time.Duration
	naps    bool          // its computer sleeps: it hears nothing, and its clock stands still
	later   []func()      // what was due while it slept
	off     uint64        // how far its computer's clock is wrong, in rounds
	lag     time.Duration // how much later than others it gets the beacon's rounds
	dry     time.Duration // until when it gets none
}

type toyRecord struct {
	data   []byte
	raised uint64
}

type toyEvent struct {
	at  time.Duration
	no  int
	run func()
}
type toyQueue []toyEvent

func (q toyQueue) Len() int      { return len(q) }
func (q toyQueue) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q toyQueue) Less(i, j int) bool {
	return q[i].at < q[j].at || q[i].at == q[j].at && q[i].no < q[j].no
}
func (q *toyQueue) Push(x any) { *q = append(*q, x.(toyEvent)) }
func (q *toyQueue) Pop() any {
	o := *q
	x := o[len(o)-1]
	*q = o[:len(o)-1]
	return x
}

type toyOptions struct {
	seats, liars int
	loss, twice  float64 // of each message
	slowest      time.Duration
	crash        float64 // between two effects
	losers       int     // seats whose record is lost once
	old          bool    // such a seat gets an old record back, not none
	rolled       bool    // its whole computer goes back to an older day, without any record
	images       int     // times that a whole computer goes back by up to some minutes, records and all
	cut          bool    // the network is cut in two now and then
	until        time.Duration
	entries      int
	slow         int           // entries that no seat ever gets through
	pest         int           // as many of those in a row, by one author
	flood        bool          // an author signs another entry that nobody gets through for the same place every 3 s
	heavy        bool          // good entries take some seconds to check
	forks        int           // authors who sign two entries for a place, or go on with an old key or too early with a new one
	outages      int           // times that every seat stops at the same moment
	naps         int           // times that each computer sleeps for up to half an hour
	behind       int           // draws that wait when the log goes on after a long stop
	each         time.Duration // how long a seat takes to check the signature of one
	hollow       bool          // dishonest leaders also send their batch without its head, to some or to all
	late         bool          // dishonest seats have one face, and hold back what they have as long as they like
	joiners      int           // people who get a place for a machine on the way
	sleepers     int           // computers that are off for longer than it takes to lose the seat, one after another
	leavers      int           // people who give the seat up, and come back later
	exodus       int           // people who give the seat up together, while another's computer goes off for long
	idlers       int           // computers that answer, and do none of their seat's work for an hour
	gone         int           // computers that are off together for an hour and a half, from some moment on
	apart        bool          // those are cut off together, and don't stop
	faces        bool          // dishonest leaders show two starts to go on from, and all dishonest seats sign both
	day          uint64        // rounds between two boundaries
	torn         bool          // some seats don't hear for a while that an epoch has ended, and some get each other's word of it
	halts        int           // times that a seat stops right after it signed something, for each kind
	lag          time.Duration // how much later one seat may get the beacon's rounds than another
	jitter       time.Duration // how much later than the first few all other rounds come to everyone
	clocks       bool          // computers' clocks are wrong, and are set now and then, and for some minutes a seat gets no rounds
	headers      bool          // those keep no batches, but for one that is away until the trouble is over
	helpers      int           // those outside who keep the starts of seats that went on alone, and are always there
	parts        time.Duration // the network is cut between the seats for about so long, again and again
	turns        time.Duration // the seats are never on together: each is for about so long, in turn
	secret       bool          // some of those who stay can't get the newest batch or its certificate, and others only the certificate
	mixed        bool          // names are given at random, so that the dishonest may come anywhere in an order by name
}

// pair lets two seats end with two logs where one may never hear that the other left the epoch, and so goes on alone.
func (o toyOptions) pair() toyOptions {
	if o.seats == 2 && o.torn {
		o.parts, o.helpers, o.apart, o.until = 2*time.Minute, 2, true, 8*time.Hour
	}
	return o
}

// proposal is what the simulation knows of a batch whose step set a draw: when the draw's result comes out, and when an
// honest seat first voted for the batch.
type proposal struct {
	epoch  EpochName
	view   uint64
	public time.Duration
	voted  time.Duration
}

// first is when a batch first was final for anyone.
type first struct {
	epoch EpochName
	view  uint64
	at    time.Duration
}

type sim struct {
	t      testing.TB
	o      toyOptions
	g      *rand.Rand
	now    time.Duration
	queue  toyQueue
	no     int
	seats  []*toySeat
	cfg    Config
	names  []string
	side   []int
	chain  []ID        // what is final for anyone
	wired  map[ID]bool // the batches and starts that wire has checked
	firsts []first
	sent   map[string][]Signed // by epoch and key
	ours   map[string][]placed // by key
	panel  map[EpochName]panel
	made   map[string]toyEntry
	errs   []string
	draws  map[ID]*proposal
	moves  map[ID]bool // batches that change the seats or a key, and so set no draw
	count  map[string]int
	plans  map[string]*toyPlan
	deaf   map[string]time.Duration                // by epoch and seat, until when it doesn't hear that the epoch has ended
	cuts   func(from, to int, m *Message) *Message // what comes of a message on its way, or nil
	secret func(p *toySeat, x Signed)              // counts what those sign who can't get a certificate
	calm   bool
	log    func(string, ...any)
	helper []*toyHelper
	parent map[ID]ID // of each batch that is final for anyone
	lones  map[ID]Lone
	whole  map[EpochName][]ID // what both of two seats made final
	ends   []ended            // logs that were given up
	strays []stray
	back   time.Duration // when a computer last went back to an image, and which
	backed *toySeat
}

// toyHelper keeps what it is shown of starts and releases, by epoch, and gives it to whoever asks.
type toyHelper struct {
	name string
	side int
	down bool // for a while it neither keeps nor answers
	on   map[EpochName][]Onward
	by   map[EpochName][]Signed
	seen map[ID]uint64 // the round at which it first had a start
	// With full it keeps all batches and entries.
	full    bool
	away    bool
	had     map[string]bool
	batches map[EpochName][]toyBatch
	entries map[string]Entry
}

type toyBatch struct {
	id ID
	Batch
}

func (h *toyHelper) keep(m *Message, round uint64) {
	for _, x := range m.Signed {
		if key := fmt.Sprint(m.Epoch, x.Seat, x.by, x.Kind, x.View, x.Batch, x.Attempt); (x.Kind == Vote || x.Kind == Final || x.Kind == Joins) && !h.had[key] {
			h.had[key] = true
			h.by[m.Epoch] = append(h.by[m.Epoch], x)
		}
		if (x.Kind == Alone || x.Kind == Moves) && !slices.ContainsFunc(h.by[m.Epoch], x.same) {
			h.by[m.Epoch] = append(h.by[m.Epoch], x)
		}
	}
	for _, o := range m.On {
		if !slices.ContainsFunc(h.on[m.Epoch], func(p Onward) bool { return p.ID() == o.ID() }) {
			h.on[m.Epoch], h.seen[o.ID()] = append(h.on[m.Epoch], o), round
		}
	}
	for _, b := range m.Batches {
		if id := b.Header.ID(); !h.had[id.String()] {
			h.had[id.String()] = true
			h.batches[m.Epoch] = append(h.batches[m.Epoch], toyBatch{id, b})
		}
	}
	for _, e := range m.Entries {
		h.entries[e.ID] = e
	}
}

// has is everything it kept of an epoch, or what a Want asks for.
func (h *toyHelper) has(m *Message) *Message {
	out := &Message{Epoch: m.Epoch}
	if m.Seek != nil {
		out.On, out.Signed, out.Sought = slices.Clone(h.on[m.Epoch]), slices.Clone(h.by[m.Epoch]), m.Seek
	}
	if !h.full {
		return out
	}
	for _, b := range h.batches[m.Epoch] {
		if m.Ask != nil && b.Header.View > m.Ask.Final || m.Want != nil && slices.Contains(m.Want.Batches, b.id) {
			out.Batches = append(out.Batches, b.Batch)
			for _, e := range b.Body.Entries {
				if x, ok := h.entries[e]; ok {
					out.Entries = append(out.Entries, x)
				}
			}
		}
	}
	if m.Want != nil {
		for _, id := range m.Want.Entries {
			if e, ok := h.entries[id]; ok {
				out.Entries = append(out.Entries, e)
			}
		}
	}
	return out
}

// help gives the helpers a message, and its sender their answers.
func (s *sim) help(p *toySeat, to string, m *Message) {
	for _, h := range s.helper {
		lost := func() bool {
			return !s.calm && (h.down || (s.o.cut || s.o.apart) && h.side != s.side[p.i] || s.g.Float64() < s.o.loss)
		}
		if to != "" && to != h.name {
			continue
		}
		if lost() {
			if h.full { // it asks for the batches that it lacks
				h.keep(&Message{Epoch: m.Epoch, Batches: m.Batches, Entries: m.Entries, Signed: m.Signed}, s.round())
			}
			continue
		}
		s.at(time.Duration(s.g.Int63n(int64(200*time.Millisecond))), func() {
			h.keep(m, s.round())
			out := h.has(m)
			if out.Sought == nil && out.Batches == nil && out.Entries == nil || lost() || h.away && !s.calm {
				return
			}
			s.at(time.Duration(s.g.Int63n(int64(200*time.Millisecond))), func() { s.handle(p, Event{From: h.name, Message: out}) })
		})
	}
}

// takeTurns has one seat on at a time, and nobody else's computer off.
func (s *sim) takeTurns() {
	on := s.g.Intn(s.o.seats)
	var turn func()
	turn = func() {
		if s.calm {
			return
		}
		on = (on + 1) % s.o.seats
		for i, p := range s.seats[:s.o.seats] {
			if p.gone = i != on; p.gone && p.up {
				s.stop(p)
			} else if !p.gone && !p.up {
				s.start(p)
			}
		}
		s.at(s.o.turns/2+time.Duration(s.g.Int63n(int64(s.o.turns))), turn)
	}
	s.at(time.Duration(s.g.Int63n(int64(5*time.Minute))), turn)
}

func (s *sim) fail(format string, a ...any) {
	s.errs = append(s.errs, s.now.String()+" "+fmt.Sprintf(format, a...))
}

func (s *sim) at(d time.Duration, f func()) {
	s.no++
	heap.Push(&s.queue, toyEvent{s.now + d, s.no, f})
}

func (s *sim) round() uint64 { return 1000 + uint64(s.now/(3*second)) }

// due is the round that is due by a computer's own clock.
func (s *sim) due(p *toySeat) uint64 { return s.round() + p.off }

// clocks sets the computers' clocks wrong, and stops the beacon's rounds on their way to one.
func (s *sim) clocks() {
	for _, p := range s.seats {
		p.off = uint64(s.g.Intn(1 << 20))
		for range 4 {
			s.at(time.Duration(s.g.Int63n(int64(s.o.until))), func() { p.off = uint64(s.g.Intn(1 << 20)) })
			s.at(time.Duration(s.g.Int63n(int64(s.o.until))), func() { p.dry = s.now + time.Duration(s.g.Int63n(int64(3*time.Minute))) })
		}
	}
}

func newSim(t testing.TB, seed int64, o toyOptions) *sim {
	s := &sim{t: t, o: o, g: rand.New(rand.NewSource(seed)), panel: map[EpochName]panel{}, sent: map[string][]Signed{}, made: map[string]toyEntry{}, draws: map[ID]*proposal{}, wired: map[ID]bool{}, moves: map[ID]bool{}, deaf: map[string]time.Duration{}, count: map[string]int{}, plans: map[string]*toyPlan{}, parent: map[ID]ID{}, lones: map[ID]Lone{}, whole: map[EpochName][]ID{}, log: func(string, ...any) {}}
	s.cfg = Config{Epoch: EpochName{Swarm: "test", Number: 1, Start: ID{1}}, Order: fmt.Append(nil, seed),
		Rand:  s.g,
		Whole: func(e Entry) bool { return ID(sha256.Sum256(e.Raw)).String() == e.ID },
		Verify: func(key ed25519.PublicKey, statement, sig []byte) bool {
			return bytes.Equal(toySign(key, statement), sig)
		}}
	base := &toyLog{head: Head{Round: 999, Size: 1, Root: ID{2}}, next: map[string]toyTail{}, behind: o.behind, places: map[string]toyPlace{}, day: o.day, epoch: 1}
	base.sizes = []Head{base.head}
	named := make([]int, o.seats+o.joiners)
	for i := range named {
		named[i] = i
	}
	if o.mixed {
		named = rand.New(rand.NewSource(seed)).Perm(len(named))
	}
	for i := range named {
		name := fmt.Sprintf("p%02d", named[i])
		s.names = append(s.names, name)
		p := &toySeat{i: i, old: map[ID]Full{}, logged: map[string]bool{}, disk: map[string][]byte{}, records: map[string]*toyRecord{}, past: map[EpochName]*Finality{}}
		s.seats = append(s.seats, p)
		if key := p.newKey(name); i < o.seats {
			base.places[name] = toyPlace{Key: key, Signs: key, Seated: true}
		}
	}
	base.had = persons(base.Seats())
	s.cfg.Base, s.cfg.Seats = base, base.Seats()
	s.side = make([]int, len(s.seats))
	for i := range o.helpers {
		s.helper = append(s.helper, &toyHelper{name: fmt.Sprint("helper ", i), on: map[EpochName][]Onward{}, by: map[EpochName][]Signed{}, seen: map[ID]uint64{},
			full: !o.headers || i == 0, away: o.headers && i == 0, had: map[string]bool{}, batches: map[EpochName][]toyBatch{}, entries: map[string]Entry{}})
	}
	return s
}

// newKey makes a seat key, with an empty record.
func (p *toySeat) newKey(name string) []byte {
	key := fmt.Appendf(nil, "key %d of %s", p.keys, name)
	_, fresh := NewRecord()
	p.keys++
	p.records[string(key)] = &toyRecord{data: fresh}
	return key
}

func (s *sim) liar(i int) bool { return i < s.o.liars }

// config is what one core of the first epoch starts from.
func (s *sim) config(p *toySeat) Config {
	c := s.computer(p).Config
	r := p.records[string(c.Seats[slices.IndexFunc(c.Seats, func(x Seat) bool { return x.Person == s.names[p.i] })].Key)]
	if c.Disk[recordFile] = r.data; r.data == nil {
		delete(c.Disk, recordFile)
	}
	c.Raised = r.raised
	c.Kept = s.computer(p).Record
	return c
}

func (s *sim) computer(p *toySeat) Computer {
	c := Computer{Config: s.cfg}
	if p.epoch.Base != nil {
		c.Config = p.epoch
	}
	c.Now = s.now - p.asleep
	c.Me, c.Final, c.Wants = s.names[p.i], p.final, func() bool { return !p.leaves }
	c.Disk = maps.Clone(p.disk)
	c.Sign = func(key ed25519.PublicKey, b []byte) []byte { return toySign(key, b) }
	c.Answer = func(b []byte) []byte { return toySign([]byte("machine "+s.names[p.i]), b) }
	c.Old = func(id ID) (Full, bool) { f, ok := p.old[id]; return f, ok }
	c.Logged = func(id string) bool { return p.logged[id] }
	c.Past = func(e EpochName) (*Finality, bool) {
		f := p.past[e]
		for at, g := range p.past {
			if p.past[e] == nil && at.Number < e.Number && (f == nil || at.Number > f.Epoch.Number) {
				f = g
			}
		}
		return f, f != nil
	}
	c.Record = func(key ed25519.PublicKey) ([]byte, uint64) {
		if r := p.records[string(key)]; r != nil {
			return r.data, r.raised
		}
		return nil, 0
	}
	return c
}

func (s *sim) start(p *toySeat) {
	p.up, p.checked = true, false
	p.run++
	if p.stopped > 0 {
		p.asleep += s.now - p.stopped
	}
	p.retired = ""
	core, out := NewProgram(s.computer(p))
	p.core = core
	if s.liar(p.i) && !s.o.late {
		c := s.computer(p)
		_, fresh := NewRecord()
		c.Disk, c.Record = nil, func(ed25519.PublicKey) ([]byte, uint64) { return fresh, 0 }
		twin, more := NewProgram(c)
		p.twin = twin
		s.do(p, twin, more)
	}
	s.do(p, core, out)
	if len(p.records) == 0 && core.core.me < 0 { // no seat whose record it could miss
		s.replace(p)
	}
}

func (s *sim) stop(p *toySeat) {
	p.up, p.stopped = false, s.now
	p.run++
}

// awake does something on a seat's computer now, or when the computer wakes.
func (s *sim) awake(p *toySeat, f func()) {
	if p.naps {
		p.later = append(p.later, f)
		return
	}
	f()
}

func (s *sim) nap(p *toySeat) {
	if !p.up || p.naps {
		return
	}
	d := time.Duration(s.g.Int63n(int64(30 * time.Minute)))
	p.naps = true
	s.at(d, func() {
		p.naps = false
		p.asleep += d
		later := p.later
		p.later = nil
		for _, f := range later {
			f()
		}
	})
}

// handle gives a seat an event.
func (s *sim) handle(p *toySeat, e Event) {
	if !p.up || p.naps {
		return
	}
	e.Now, e.Round = s.now-p.asleep, s.due(p)
	e.Asked = e.Now
	for _, c := range []*Program{p.core, p.twin} {
		if c == nil || !p.up {
			continue
		}
		if s.liar(p.i) {
			c.core.retired, c.core.start = "", nil
		}
		was := c.core
		out := c.Handle(e)
		if c.core != was && (c.core.beacon != was.beacon || c.core.round() != was.round() || c.core.blind != was.blind) {
			s.fail("seat %d counts the beacon's rounds anew in epoch %d", p.i, c.core.c.Epoch.Number)
		}
		s.do(p, c, out)
	}
}

// image copies a computer, and has the copy take its place a little later. Only one goes back at a time: otherwise nobody may be
// left who knows what it signed.
func (s *sim) image(p *toySeat) {
	if !p.up || s.liar(p.i) {
		return
	}
	at, c := s.now, *p
	c.disk, c.past, c.old, c.chain, c.path, c.logged = maps.Clone(p.disk), maps.Clone(p.past), maps.Clone(p.old), slices.Clone(p.chain), slices.Clone(p.path), maps.Clone(p.logged)
	c.records = map[string]*toyRecord{}
	for key, r := range p.records {
		of := *r
		c.records[key] = &of
	}
	longest := 5 * time.Minute
	if s.g.Intn(2) == 0 {
		longest = 5 * second
	}
	s.at(time.Duration(s.g.Int63n(int64(longest))), func() {
		if !p.up || s.calm || s.back > 0 && s.now-s.back < 10*time.Minute && s.backed != p {
			return
		}
		s.back, s.backed = s.now, p
		s.stop(p)
		s.count["images"]++
		s.log("%v seat %d goes back to %v", s.now, p.i, at)
		p.disk, p.past, p.old, p.chain, p.path, p.logged, p.records = c.disk, c.past, c.old, c.chain, c.path, c.logged, c.records
		p.epoch, p.final, p.end, p.keys = c.epoch, c.final, c.end, max(c.keys, p.keys)
		p.lost, p.posted = true, ""
		s.at(time.Duration(s.g.Int63n(int64(time.Minute))), func() { s.start(p) })
	})
}

// halt stops a seat that has just signed something new, now and then, for a while.
func (s *sim) halt(p *toySeat, had, has []Signed) bool {
	if s.calm || s.liar(p.i) {
		return false
	}
	for _, x := range has {
		if slices.ContainsFunc(had, func(y Signed) bool { return y.same(x) }) {
			continue
		}
		what := "stops after " + string(x.Kind)
		if x.Attempt > 0 {
			what += " in an attempt"
		}
		if s.count[what] < s.o.halts && s.g.Intn(3) == 0 {
			s.count[what]++
			return true
		}
	}
	return false
}

func (s *sim) pause(p *toySeat) {
	s.log("%v seat %d stops", s.now, p.i)
	s.stop(p)
	s.at(time.Duration(s.g.Int63n(int64(time.Minute))), func() { s.start(p) })
}

func (s *sim) do(p *toySeat, c *Program, out []Effect) {
	run := p.run
	halt := false
	defer func() {
		if halt && p.up {
			s.pause(p)
		}
	}()
	if e := c.Epoch(); s.panel[e.Epoch].n == 0 {
		s.panel[e.Epoch] = newPanel(e.Epoch, e.Seats)
		s.count["epochs"]++
		s.log("%v epoch %d has %v", s.now, e.Epoch.Number, people(e.Seats))
	} else if had := s.panel[e.Epoch]; !reflect.DeepEqual(had.seats, e.Seats) {
		s.fail("seat %d has other seats in epoch %d", p.i, e.Epoch.Number)
	}
	for _, e := range out {
		if !s.calm && !s.liar(p.i) && s.g.Float64() < s.o.crash {
			s.log("%v seat %d stops", s.now, p.i)
			s.stop(p)
			s.at(time.Duration(s.g.Int63n(int64(3*time.Minute))), func() { s.start(p) })
			return
		}
		switch {
		case e.Save != "" && c == p.core:
			switch {
			case e.Save == recordFile && e.Data == nil:
				if !s.liar(p.i) { // who is dishonest signs on
					delete(p.records, string(e.Key))
				}
			case e.Data == nil:
				delete(p.disk, e.Save)
			case e.Save != recordFile:
				p.disk[e.Save] = e.Data
			case p.records[string(e.Key)] == nil:
				s.fail("seat %d signs with a key whose record it doesn't have", p.i)
			default:
				if !s.liar(p.i) {
					s.recorded(p, e.Key, e.Data)
				}
				had := parseRecord(p.records[string(e.Key)].data)
				p.records[string(e.Key)].data = e.Data
				if s.o.halts > 0 && s.halt(p, had.Signed, parseRecord(e.Data).Signed) {
					if halt = true; s.g.Intn(2) == 0 { // before anyone gets it
						return
					}
				}
			}
		case e.Raise > 0 && c == p.core:
			p.records[string(e.Key)].raised = e.Raise
		case e.Send != nil:
			s.send(p, c, e.To, e.Send)
		case e.Run != nil:
			s.work(p, c, *e.Run)
		case e.Final != nil && c == p.core:
			s.finality(p, e.Final)
		case e.Apart != nil:
			s.count["apart"]++
			if s.o.parts == 0 {
				s.fail("seat %d sees another log: %+v", p.i, e.Apart)
			}
		case e.Missing != ID{}:
			s.count["missing"]++
		case e.Split != nil:
			s.fail("seat %d stops: others went on without what is final here", p.i)
		case e.Retired != "":
			p.retired = e.Retired
			if !p.lost && !p.bare && !s.liar(p.i) {
				s.fail("seat %d retired for nothing: %s", p.i, e.Retired)
			}
			if c == p.core && !s.liar(p.i) {
				s.replace(p)
			}
		case e.Caught != "":
			i := slices.Index(s.names, e.Caught)
			if err := e.Twice.Check(s.cfg.Epoch.Swarm, s.keyIn(e.Twice.Epoch, i), s.cfg.Verify); err != nil {
				s.fail("what seat %d was caught with proves nothing: %v", i, err)
			} else if !s.liar(i) && !s.seats[i].lost {
				s.fail("honest seat %d was caught: %+v", i, e.Twice)
			}
		case e.WakeAt > 0 && c == p.core:
			if s.now >= p.queued || p.queued == 0 {
				p.queued = s.now + e.WakeAt - c.core.now
				s.at(e.WakeAt-c.core.now, func() {
					s.awake(p, func() {
						if p.run == run {
							s.handle(p, Event{})
						}
					})
				})
			}
		}
	}
}

func people(seats []Seat) (out []string) {
	for _, p := range seats {
		out = append(out, fmt.Sprintf("%s/%s", p.Person, p.Key))
	}
	return out
}

// keyIn is someone's seat key in an epoch.
func (s *sim) keyIn(e EpochName, i int) ed25519.PublicKey {
	p := s.panel[e]
	if j, ok := p.seat[s.names[i]]; ok {
		return p.seats[j].Key
	}
	return nil
}

// replace has a machine that lost its record name another key, once the others have seen for a minute that nothing answers
// with the old one, and again until the log has it.
func (s *sim) replace(p *toySeat) {
	if p.posted == "key" {
		return
	}
	p.posted = "key"
	key := p.newKey(s.names[p.i])
	var try func()
	try = func() {
		if p.records[string(key)] == nil { // an image of the computer from before took its place
			return
		}
		if l := s.newest(p); bytes.Equal(l.places[s.names[p.i]].Key, key) {
			p.posted, p.lost = "", false
			return
		}
		s.place(p, "key", key)
		s.at(90*second, try)
	}
	s.at(80*second, try)
}

// name names a machine for a place, until the log has it.
func (s *sim) name(p *toySeat) {
	at := s.newest(p).places[s.names[p.i]]
	if at.Key == nil || !at.Seated && p.posted == "" && p.records[string(at.Key)] == nil {
		if p.records[string(p.names)] == nil {
			if p.names = []byte("key 0 of " + s.names[p.i]); at.Key != nil { // it went over to a log that knows only a key it lost
				p.names = p.newKey(s.names[p.i])
			}
		}
		s.place(p, "machine", p.names)
		s.at(time.Minute, func() { s.name(p) })
	} else if s.o.parts > 0 { // the log that has it may go
		s.at(10*time.Minute, func() { s.name(p) })
	}
}

// leave gives a seat up. The computer stops once it isn't needed any more, and comes back later.
func (s *sim) leave(p *toySeat) {
	p.leaves = true
	if !p.up {
		s.at(20*second, func() { s.leave(p) })
		return
	}
	if s.newest(p).places[s.names[p.i]].Seated {
		if p.posted == "" {
			s.place(p, "leave", nil)
		}
		s.at(20*second, func() { s.leave(p) })
		return
	}
	s.count["left"]++
	s.stop(p)
	s.at(5*time.Minute, func() { p.leaves = false; s.start(p) })
}

func (s *sim) newest(p *toySeat) *toyLog {
	if p.final != nil {
		return p.final.Log.(*toyLog)
	}
	return s.cfg.Base.(*toyLog)
}

// place posts an entry about someone's own place, when the one before is logged.
func (s *sim) place(p *toySeat, what string, key []byte) {
	n, prev := s.newest(p).Next(s.names[p.i])
	e := toyEntry{Author: s.names[p.i], N: n, Prev: prev, Seat: what, Holds: key}.entry()
	s.handle(p, Event{Entry: &e})
}

func (s *sim) work(p *toySeat, c *Program, w Work) {
	run, takes := p.run, time.Duration(s.g.Int63n(int64(300*time.Millisecond)))
	for _, e := range w.Entries {
		var t toyEntry
		_ = json.Unmarshal(e.Raw, &t)
		takes += t.Takes
	}
	behind := len(w.Steps) > 0 && w.On.(*toyLog).behind > 0
	if behind && !p.checked {
		takes += time.Duration(s.o.behind) * s.o.each
	}
	n, r := w.On.(*toyLog).run(w)
	if r.Err == nil && n.moved {
		s.moves[w.Batch] = true
	}
	if takes > time.Hour {
		return
	}
	s.at(takes, func() {
		s.awake(p, func() {
			if p.up && p.run == run {
				p.checked = p.checked || behind
				s.do(p, c, c.Handle(Event{Now: s.now - p.asleep, Round: s.due(p), Ran: &r}))
			}
		})
	})
}

func (s *sim) send(p *toySeat, c *Program, to string, m *Message) {
	if c == p.twin && s.tooMany(c.c.Epoch) {
		return
	}
	if p.mute {
		n := *m
		n.Signed = slices.DeleteFunc(slices.Clone(m.Signed), func(x Signed) bool { return x.Seat == s.names[p.i] })
		if m.Pong != nil {
			a := *m.Pong
			a.Mine, a.Worked = nil, EpochName{}
			a.Sig = toySign([]byte("machine "+s.names[p.i]), a.statement("test"))
			n.Pong = &a
		}
		n.Batches, n.Answer = nil, nil
		m = &n
	}
	for _, b := range m.Batches {
		s.draw(&b)
	}
	s.wire(m)
	if !s.liar(p.i) {
		for _, x := range m.Signed {
			if x.Seat == s.names[p.i] {
				s.signed(p, m.Epoch, x)
			}
		}
	}
	s.help(p, to, m)
	for j, q := range s.seats {
		if j == p.i || to != "" && to != s.names[j] {
			continue
		}
		if s.liar(p.i) && s.o.late && !s.calm {
			if s.g.Intn(3) > 0 {
				s.at(time.Duration(s.g.Int63n(int64(5*time.Minute))), func() { s.handle(q, Event{From: s.names[p.i], Message: m}) })
				continue
			}
		} else if s.liar(p.i) && !s.calm {
			// Each face shows itself to about half of the others, and keeps quiet at times.
			if (j+p.i)%2 == 0 == (c == p.core) && s.g.Intn(4) > 0 || s.g.Intn(5) == 0 {
				continue
			}
		}
		if s.liar(p.i) && s.o.hollow && (j+p.i)%2 == 0 {
			m = s.hollow(p, m)
		}
		m := m
		if s.o.torn && !s.calm {
			m = s.tear(j, m)
		}
		if s.cuts != nil {
			if m = s.cuts(p.i, j, m); m == nil {
				continue
			}
		}
		if s.liar(p.i) && !s.calm && len(m.Entries) > 0 && s.g.Intn(3) == 0 {
			junk := *m
			junk.Entries = nil
			for _, e := range m.Entries {
				junk.Entries = append(junk.Entries, Entry{e.ID, []byte("junk")})
			}
			m = &junk
		}
		if s.liar(p.i) && m.Beacon != nil && s.g.Intn(3) == 0 { // it shows an old round as the newest
			old := *m
			old.Newest = true
			old.Beacon = &Beacon{Round: max(1000, m.Beacon.Round-uint64(s.g.Intn(200))), Signature: m.Beacon.Signature}
			m = &old
		}
		copies := 1
		if !s.calm {
			if (s.o.cut || s.o.apart) && s.side[j] != s.side[p.i] || s.g.Float64() < s.o.loss {
				copies = 0
			} else if s.g.Float64() < s.o.twice {
				copies = 2
			}
		}
		for range copies {
			d := time.Duration(s.g.Int63n(int64(200 * time.Millisecond)))
			if !s.calm && s.o.slowest > 0 && s.g.Intn(5) == 0 {
				d += time.Duration(s.g.Int63n(int64(s.o.slowest)))
			}
			s.at(d, func() { s.handle(q, Event{From: s.names[p.i], Message: m}) })
		}
	}
}

// hollow takes the heads out of a dishonest leader's own batches.
func (s *sim) hollow(p *toySeat, m *Message) *Message {
	n := *m
	n.Batches = slices.Clone(m.Batches)
	for i := range n.Batches {
		b := &n.Batches[i]
		if b.Header.EpochName == p.core.c.Epoch && p.core.core.leader(b.Header.View) == p.core.core.me && b.Header.Head != (Head{}) {
			b.Header.Head = Head{}
			b.Sig = toySign(s.keyIn(b.Header.EpochName, p.i), b.Header.Statement())
		}
	}
	return &n
}

func parseRecord(data []byte) (r record) {
	if err := json.Unmarshal(data, &r); err != nil {
		panic(err)
	}
	return r
}

// recorded checks each signature that an honest seat puts on its disk against those that were there. One seat's mistake
// shows here at once, where a split would take enough seats to make it in the same view.
func (s *sim) recorded(p *toySeat, key, data []byte) {
	old, r := parseRecord(p.records[string(key)].data), parseRecord(data)
	if r.Number < old.Number || r.EpochName == old.EpochName && r.Floor < old.Floor || r.EpochName.Number < old.EpochName.Number {
		s.fail("seat %d's record goes back from %d to %d", p.i, old.Number, r.Number)
	}
	if r.EpochName != old.EpochName {
		old = record{}
	}
	for _, x := range r.Signed {
		if slices.ContainsFunc(old.Signed, func(y Signed) bool { return y.same(x) }) {
			continue
		}
		if x.onward() {
			for _, y := range old.Signed {
				if x.contradicts(y) {
					s.fail("seat %d signs %s after %s in attempt %d", p.i, x.Kind, y.Kind, x.Attempt)
				}
			}
			continue
		}
		if slices.ContainsFunc(old.Signed, func(y Signed) bool { return y.Kind == Joins }) {
			s.fail("seat %d signs %s in view %d, and had given the epoch up", p.i, x.Kind, x.View)
		}
		if at := p.core.core.beacon.Round; x.At > 0 && x.At != at || x.Kind == Here && x.Round != at {
			s.fail("seat %d signs %s with round %d or %d, and holds %d", p.i, x.Kind, x.At, x.Round, at)
		}
		if x.View <= old.Floor {
			s.fail("seat %d signs %s in view %d, and %d is final", p.i, x.Kind, x.View, old.Floor)
		}
		if first := old.highestVoteOrSkip(); (x.Kind == Vote || x.Kind == Skip) && x.View < first {
			s.fail("seat %d signs %s in view %d after one in view %d", p.i, x.Kind, x.View, first)
		}
		for _, y := range old.Signed {
			if x.contradicts(y) {
				s.fail("seat %d signs %s after %s in view %d", p.i, x.Kind, y.Kind, x.View)
			}
			if x.Kind == Skip && y.Kind == Here && x.View == y.View && s.round() <= y.Round+promised(s.panel[r.EpochName].f) && !p.core.core.freed(x.View) {
				s.fail("seat %d skips view %d at round %d, and had promised at %d that it wouldn't", p.i, x.View, s.round(), y.Round)
			}
		}
	}
}

// placed is a signature with the epoch that it names.
type placed struct {
	EpochName
	Signed
}

// signed checks that an honest seat never signs two things that contradict each other, across all its starts.
func (s *sim) signed(p *toySeat, e EpochName, x Signed) {
	key := []byte(cmp.Or(x.by, string(s.keyIn(e, p.i))))
	by := fmt.Sprint(e.Number, " ", e.Start, " ", string(key))
	for _, had := range s.sent[by] {
		if x.contradicts(had) {
			s.fail("seat %d signed %s and %s in view %d", p.i, had.Kind, x.Kind, x.View)
		}
		if had.same(x) {
			return
		}
	}
	if had := p.records[string(key)]; !p.lost && had != nil {
		if r := parseRecord(had.data); r.EpochName == e && !r.knows(x) {
			s.fail("seat %d sends %s of view %d, which isn't on its disk", p.i, x.Kind, x.View)
		}
	}
	s.sent[by] = append(s.sent[by], x)
	if s.ours == nil {
		s.ours = map[string][]placed{}
	}
	s.ours[string(key)] = append(s.ours[string(key)], placed{e, x})
	s.log("%v seat %d signs %s %s of view %d, %.4s, attempt %d", s.now, p.i, x.Kind, x.Saw, x.View, x.Batch, x.Attempt)
	s.count[string(x.Kind)+" "+string(x.Saw)]++
	if s.secret != nil && p.core != nil {
		s.secret(p, x)
	}
	if d := s.draws[x.Batch]; d != nil && x.Kind == Vote && d.voted == 0 {
		d.voted = s.now
	}
}

// wire checks that what is sent has the same hashes once written and read, as it is on a disk and for the others.
func (s *sim) wire(m *Message) {
	for _, b := range m.Batches {
		id := b.Header.ID()
		if s.wired[id] {
			continue
		}
		s.wired[id] = true
		back := reread(s.t, b)
		if back.Header.ID() != id || hashOf("body", back.Body) != hashOf("body", b.Body) || hashOf("proof", back.Proof) != hashOf("proof", b.Proof) {
			s.fail("a batch of view %d isn't the same once read back", b.Header.View)
		}
	}
	for _, o := range m.On {
		if id := o.ID(); !s.wired[id] {
			s.wired[id] = true
			if reread(s.t, o).ID() != id {
				s.fail("a start isn't the same once read back")
			}
		}
	}
}

func reread[T any](t testing.TB, v T) (out T) {
	data, err := json.Marshal(v)
	if err == nil {
		err = json.Unmarshal(data, &out)
	}
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func (s *sim) draw(b *Batch) {
	id := b.Header.ID()
	if s.draws[id] != nil || len(b.Body.Steps) == 0 {
		return
	}
	after := uint64(max(60, 20+5*s.panel[b.Header.EpochName].f))
	s.draws[id] = &proposal{epoch: b.Header.EpochName, view: b.Header.View,
		public: time.Duration(b.Header.Round+after-1000) * 3 * second}
}

// toyPlan is what the dishonest do in an attempt that one of them leads: whom they show which start, and when.
type toyPlan struct {
	kind  string
	half  []int
	when  time.Duration
	shown [2]*Onward
}

// tooMany says whether an epoch has more dishonest seats than it can bear, as one may that went on without honest ones. From
// then on they do nothing that could split the log: nothing would keep them from it.
func (s *sim) tooMany(e EpochName) bool {
	of, n := s.panel[e], 0
	for i := range s.o.liars {
		if _, ok := of.seat[s.names[i]]; ok {
			n++
		}
	}
	return n > of.f
}

// keepSecret picks an epoch and a view, and from then on shows up to f seats none of the batches, and most others too few of
// the votes to know that one is certified. As soon as any of the rest hold a certificate, so many go off that the epoch is given
// up. Then those who know a certificate and those who can't get it have to go on together, if anyone does.
func (s *sim) keepSecret() {
	n, f, r := s.o.seats, order.Faulty(s.o.seats), s.o.seats/2+1
	honest := s.g.Perm(n - s.o.liars)
	for i := range honest {
		honest[i] += s.o.liars
	}
	bare := honest[:1+s.g.Intn(f)]
	rest := honest[len(bare):]
	off := rest[:min(len(rest)-1, n-r, f+1-len(bare)+s.g.Intn(n-r-f+len(bare)))]
	rest = rest[len(off):]
	holders := rest[:1+s.g.Intn(len(rest))]
	shown := map[int][]string{} // whose votes reach a seat
	for i, p := range s.seats {
		if p.up && !s.liar(i) && !slices.Contains(holders, i) {
			for _, j := range s.g.Perm(n)[:f+1+s.g.Intn(n-2*f-1)] {
				shown[i] = append(shown[i], s.names[j])
			}
		}
	}
	e, from := s.seats[holders[0]].core.c.Epoch, uint64(0)
	for _, p := range s.seats {
		if p.core.c.Epoch == e {
			from = max(from, p.core.core.highest()+1)
		}
	}
	healed := false
	s.cuts = func(_, to int, m *Message) *Message {
		names, ok := shown[to]
		if healed || s.calm || !ok || m.Epoch != e {
			return m
		}
		hidden := func(x Signed) bool {
			return x.Kind == Vote && x.Attempt == 0 && x.View >= from && x.Seat != s.names[to] && !slices.Contains(names, x.Seat)
		}
		c := *m
		c.Signed = slices.DeleteFunc(slices.Clone(m.Signed), hidden)
		c.Batches = slices.DeleteFunc(slices.Clone(m.Batches), func(b Batch) bool {
			return b.Header.EpochName == e && b.Header.View >= from && (slices.Contains(bare, to) || slices.ContainsFunc(b.Proof.Parent, hidden))
		})
		if m.Answer != nil && slices.ContainsFunc(m.Answer.Mine, hidden) {
			c.Answer = nil
		}
		return &c
	}
	s.secret = func(p *toySeat, x Signed) {
		on := p.core.core.on.known[x.Batch]
		if x.Kind != Starts && (x.Kind != Vote || x.Attempt == 0) || p.core.c.Epoch != e || s.liar(p.i) {
			return
		}
		for _, i := range holders {
			c := s.seats[i].core.core
			id, ok := c.certified(c.highest())
			for v := c.highest(); v > from && !ok; v-- {
				id, ok = c.certified(v - 1)
			}
			if _, joined := c.rec.in(Joins, 0); s.seats[i].core.c.Epoch == e && ok && joined && ending(c.nodes[id]).id != on.Batch {
				s.count[fmt.Sprintf("%s below a certificate", x.Kind)]++
				return
			}
		}
	}
	var watch func()
	watch = func() {
		if !slices.ContainsFunc(holders, func(i int) bool {
			c := s.seats[i].core.core
			for v := from; c.c.Epoch == e && v <= c.highest(); v++ {
				if _, ok := c.certified(v); ok {
					return true
				}
			}
			return false
		}) {
			if !s.calm {
				s.at(50*time.Millisecond, watch)
			}
			return
		}
		s.count["secrets"]++
		for _, i := range off {
			if p := s.seats[i]; p.up {
				s.stop(p)
				p.gone = true
			}
		}
		s.at(20*time.Minute+time.Duration(s.g.Int63n(int64(70*time.Minute))), func() { healed = true })
		s.at(95*time.Minute, func() {
			for _, i := range off {
				if p := s.seats[i]; p.gone {
					p.gone = false
					s.start(p)
				}
			}
		})
	}
	watch()
}

// tear takes out of a message what says that an epoch has ended, for who mustn't know yet.
func (s *sim) tear(to int, m *Message) *Message {
	key := fmt.Sprint(m.Epoch, " ", to)
	until, ok := s.deaf[key]
	if !ok {
		if !slices.ContainsFunc(s.seats, func(p *toySeat) bool { return p.core != nil && p.core.c.Epoch == m.Epoch && p.core.core.tipCloses() }) {
			return m
		}
		if s.g.Intn(2) == 0 {
			until = s.now + time.Duration(s.g.Int63n(int64(40*time.Minute)))
		}
		s.deaf[key] = until
	}
	if s.now >= until {
		return m
	}
	n := *m
	n.Signed = nil
	for _, x := range m.Signed {
		if x.Kind != Moves && (x.Kind != Final || x.Attempt > 0) {
			n.Signed = append(n.Signed, x)
		}
	}
	return &n
}

// twoFaces has the dishonest seats show what they made up about going on. They know what the honest seats hold.
func (s *sim) twoFaces() {
	for _, p := range s.seats {
		if s.liar(p.i) || !p.up || p.naps || s.calm {
			continue
		}
		c := p.core.core
		at, panel := c.on.at, s.panel[c.c.Epoch]
		var liars []string
		for i := range s.o.liars {
			if _, ok := panel.seat[s.names[i]]; ok {
				liars = append(liars, s.names[i])
			}
		}
		if c.Over() || len(liars) == 0 || s.tooMany(c.c.Epoch) {
			continue
		}
		if tip, ok := c.tip(); ok && tip.closed && s.g.Intn(10) == 0 { // they say that they moved, whatever else they sign
			m := &Message{Epoch: c.c.Epoch}
			for _, name := range liars {
				x := Signed{Seat: name, Kind: Moves, Batch: ending(tip).id}
				x.Sig = toySign(panel.seats[panel.seat[name]].Key, x.Statement(c.c.Epoch))
				m.Signed = append(m.Signed, x)
			}
			s.count["false moves"]++
			s.at(time.Duration(s.g.Int63n(int64(2*second))), func() { s.handle(p, Event{From: liars[0], Message: m}) })
		}
		if !c.rec.joined() {
			continue
		}
		tell := func(o *Onward, kinds ...Kind) {
			for _, name := range liars {
				m := &Message{Epoch: c.c.Epoch}
				for _, k := range kinds {
					x := Signed{Seat: name, Kind: k}
					if k != Joins {
						x.Attempt = at
					}
					if o != nil {
						m.On, x.Batch = []Onward{*o}, o.ID()
					}
					if k == Starts && name != c.seats[c.leads(at)].Person {
						continue
					}
					x.Sig = toySign(panel.seats[panel.seat[name]].Key, x.Statement(c.c.Epoch))
					m.Signed = append(m.Signed, x)
				}
				s.at(time.Duration(s.g.Int63n(int64(2*second))), func() { s.handle(p, Event{From: name, Message: m}) })
			}
		}
		if s.g.Intn(3) == 0 {
			tell(nil, Joins)
		}
		if at == 0 {
			continue
		}
		key := fmt.Sprint(c.c.Epoch, at)
		plan := s.plans[key]
		if plan == nil {
			plan = &toyPlan{kind: []string{"faces", "faces", "late", "late", "help", "hold"}[s.g.Intn(6)], when: time.Duration(s.g.Int63n(int64(tryFor(at))))}
			for i := range s.seats {
				plan.half = append(plan.half, (i+s.g.Intn(2)*s.g.Intn(2))%2)
			}
			s.plans[key] = plan
		}
		if plan.kind != "help" && s.g.Intn(5) == 0 {
			tell(nil, Skip)
		}
		if !slices.Contains(liars, c.seats[c.leads(at)].Person) || plan.kind == "hold" {
			continue
		}
		h := plan.half[p.i]
		if plan.kind == "help" {
			h = 0
		}
		if plan.kind == "late" && h == 1 && c.now-c.on.since < plan.when {
			continue
		}
		if plan.shown[h] == nil {
			plan.shown[h] = s.forge(c, at, h, liars, plan)
		}
		if o := plan.shown[h]; o != nil {
			s.count["face "+plan.kind]++
			tell(o, Starts, Vote, Holds, Final)
		}
	}
}

// forge makes a start that some honest seat may vote for, different for each half.
func (s *sim) forge(c *Core, at uint64, h int, liars []string, plan *toyPlan) *Onward {
	old, known := c.carried(at)
	if !known {
		return nil
	}
	if len(old) > 0 {
		o := c.on.known[old[s.g.Intn(len(old))]]
		return &o
	}
	n, known := c.pick()
	if !known {
		return nil
	}
	if n.ends && s.g.Intn(2) == 0 {
		return &Onward{EpochName: c.c.Epoch, Batch: n.id, Head: n.batch.Header.Head}
	}
	who := slices.Clone(liars)
	for i := range c.on.joins {
		if p := c.seats[i].Person; !slices.Contains(who, p) {
			who = append(who, p)
		}
	}
	slices.Sort(who)
	for i := len(who) - 1; i >= 0 && len(who) > c.more(); i-- {
		if k := slices.Index(s.names, who[i]); !s.liar(k) && plan.half[k] != h && s.g.Intn(5) > 0 {
			who = slices.Delete(who, i, i+1)
		}
	}
	o := &Onward{EpochName: c.c.Epoch, Batch: n.id, Head: n.log.Head(), Seats: c.among(n, who)}
	if !c.fits(*o, n) {
		return nil
	}
	return o
}

// checkDraws says whether anyone could choose, after a draw's result was out, whether it counts. Only a leader that signs two
// batches can, and leaves proof of it.
func (s *sim) checkDraws() {
	for id, d := range s.draws {
		if s.tooMany(d.epoch) || s.moves[id] {
			continue
		}
		stays := slices.Contains(s.chain, id)
		voted := d.voted > 0 && d.voted < d.public
		if stays && voted {
			s.count["draw kept"]++
		} else if !stays {
			s.count["draw dropped"]++
		}
		if !stays && slices.ContainsFunc(s.firsts, func(f first) bool { return f.epoch == d.epoch && f.view > d.view && f.at < d.public }) {
			continue // that was settled before anyone knew the result
		}
		if stays != voted && d.public < s.now {
			if stays {
				s.fail("CHOICE: the batch of view %d stays, and nobody honest had voted before its draw came out", d.view)
			} else {
				s.fail("CHOICE: the batch of view %d was dropped after its draw came out at %v; an honest seat had voted at %v", d.view, d.public, d.voted)
			}
		}
	}
}

func (s *sim) finality(p *toySeat, f *Finality) {
	if f.End != nil && f.End.On == nil && len(f.End.Votes) < len(f.End.Seats)-order.Faulty(len(f.End.Seats)) {
		s.count["ends without the votes"]++
	}
	for _, full := range f.Batches {
		id := full.Batch.Header.ID()
		at := len(p.chain)
		p.chain = append(p.chain, id)
		p.old[id] = full
		if n := len(full.Batch.Proof.Closing); n > 0 {
			s.count[fmt.Sprint("brings closing ", n)]++
			if slices.ContainsFunc(full.Batch.Proof.Closing, func(c Closing) bool {
				return slices.ContainsFunc(c.Votes, func(x Signed) bool { return len(x.List) > 0 })
			}) {
				s.count["brings closing lists"]++
			}
		}
		for _, e := range full.Batch.Body.Entries {
			if p.logged[e] {
				s.fail("entry %s is logged twice", e)
			}
			p.logged[e] = true
			if x := s.made[e].End; x != nil {
				p.end = x
			}
		}
		s.count[fmt.Sprint("leaves out ", len(full.Batch.Body.LeftOut))]++
		for _, e := range full.Batch.Body.LeftOut {
			p.logged[e.ID] = true
			if e.Author == "pest" {
				if e.N == 1 || e.N > 3 {
					s.fail("entry %d of someone who has to wait holds the swarm up", e.N)
				}
				s.count["pest"]++
			} else if e.Author != "flood" && s.made[e.ID].Takes < time.Hour {
				s.fail("good entry %d of %s was set aside", e.N, e.Author)
			}
			s.count["aside"]++
		}
		s.count["batch"]++
		before := ID{}
		if at > 0 {
			before = p.chain[at-1]
		}
		if had, ok := s.parent[id]; ok && had != before {
			s.fail("seat %d has a batch after another one than others", p.i)
		}
		if _, ok := s.parent[id]; !ok && len(f.Cert) == 2 {
			s.whole[f.Epoch] = append(s.whole[f.Epoch], id)
		}
		s.parent[id] = before
		if s.o.parts > 0 {
			continue
		}
		if at == len(s.chain) {
			s.chain = append(s.chain, id)
			s.firsts = append(s.firsts, first{f.Epoch, full.Batch.Header.View, s.now})
		} else if s.chain[at] != id && !s.liar(p.i) {
			s.fail("SPLIT: seat %d has another batch at %d", p.i, at)
		}
	}
	for _, full := range f.Tail {
		p.old[full.Batch.Header.ID()] = full
	}
	if p.epoch.Base == nil {
		p.epoch = s.cfg
	}
	for p.epoch.Epoch != f.Epoch { // it had gone on to the next one
		if p.final == nil || !p.final.Over() {
			s.fail("seat %d has something final in epoch %d, and hadn't got there", p.i, f.Epoch.Number)
			return
		}
		p.epoch = p.epoch.Next(p.final)
	}
	p.path = p.path.Add(f)
	if f.Log.GivenUp() {
		s.count["given up"]++
		s.ends = append(s.ends, ended{slices.Clone(p.path), *p.end})
	}
	last := *f
	last.Batches, last.Tail = f.Batches[max(0, len(f.Batches)-1):], f.Tail[max(0, len(f.Tail)-1):]
	p.final = &last
	if f.Over() && f.End.On == nil {
		s.count["released by "+string(f.End.Released[0].Kind)]++
	}
	if f.End != nil && f.End.On != nil {
		s.count["went on"]++
		if f.End.On.Alone != nil {
			s.count["alone"]++
			s.lones[f.End.On.ID()] = Lone{*f.End.On, f.End.Finals[0]}
		} else if f.End.On.All && len(f.End.Seats) == 2 {
			s.count["both, after a loss"]++
		}
		s.log("%v seat %d goes on from view %d with %v", s.now, p.i, f.End.Gone[len(f.End.Gone)-1].After, people(f.End.On.Seats))
	}
	if f.Over() {
		p.past[f.Epoch] = &last
		s.count["ended"]++
	}
}

// run goes through the run: trouble first, then a good network for long enough, and then the checks.
func (s *sim) run() []string {
	for _, p := range s.seats {
		s.start(p)
	}
	var beat func()
	beat = func() {
		for _, p := range s.seats {
			if b := (Beacon{Round: s.round(), Signature: fmt.Sprint(s.round())}); p.dry > s.now {
				continue
			} else if p.lag == 0 && s.o.jitter == 0 {
				s.handle(p, Event{Beacon: &b})
			} else {
				d := p.lag
				if s.o.jitter > 0 && s.now > 30*second { // the first few came at once, and its count follows the fastest
					d += s.o.jitter + time.Duration(s.g.Int63n(int64(second)))
				}
				s.at(d, func() { s.handle(p, Event{Beacon: &b}) })
			}
		}
		if s.o.faces {
			s.twoFaces()
		}
		s.at(3*second, beat)
	}
	if s.o.lag > 0 {
		for _, p := range s.seats {
			p.lag = time.Duration(s.g.Int63n(int64(s.o.lag)))
		}
	}
	if s.o.clocks {
		s.clocks()
	}
	s.at(0, beat)
	next := map[string]toyTail{}
	for range s.o.entries {
		s.at(time.Duration(s.g.Int63n(int64(s.o.until))), func() {
			a := fmt.Sprintf("a%d", s.g.Intn(5))
			at := next[a]
			t := toyEntry{Author: a, N: at.N + 1, Prev: at.Prev, Urgent: s.g.Intn(4) == 0}
			if s.o.heavy {
				t.Takes = time.Duration(s.g.Int63n(int64(4 * second)))
			}
			if s.g.Intn(4) == 0 {
				t.Opens = uint64(20 + s.g.Intn(200))
			}
			e := t.entry()
			next[a] = toyTail{N: t.N, Prev: e.ID}
			s.made[e.ID] = t
			s.submit(e, 1<<30)
		})
	}
	for k := range s.o.forks {
		s.at(time.Duration(s.g.Int63n(int64(s.o.until))), func() { s.fork(fmt.Sprintf("fork%d", k)) })
	}
	for k := range s.o.slow {
		s.at(time.Duration(s.g.Int63n(int64(s.o.until))), func() {
			prev := ""
			for i, takes := range []time.Duration{2 * time.Hour, 0} {
				t := toyEntry{Author: fmt.Sprintf("slow%d", k), N: uint64(i + 1), Takes: takes, Prev: prev}
				e := t.entry()
				prev = e.ID
				s.made[e.ID] = t
				s.submit(e, 1<<30)
			}
		})
	}
	prev := ""
	for i := range s.o.pest {
		t := toyEntry{Author: "pest", N: uint64(i + 1), Prev: prev, Takes: 2 * time.Hour, Salt: s.g.Int()}
		if i == 0 {
			t.Takes = 0 // what comes first is a join, and has other rules
		}
		e := t.entry()
		prev = e.ID
		s.at(0, func() { s.submit(e, 1<<30) })
	}
	if s.o.flood {
		first := toyEntry{Author: "flood", N: 1}.entry()
		s.at(0, func() { s.submit(first, 1<<30) })
		var more []Entry
		for range s.o.until / (3 * second) {
			t := toyEntry{Author: "flood", N: 2, Prev: first.ID, Takes: 2 * time.Hour, Salt: s.g.Int()}
			more = append(more, t.entry())
		}
		// Of two for one place the smaller id goes first, so the newest always does.
		slices.SortFunc(more, func(a, b Entry) int { return cmp.Compare(b.ID, a.ID) })
		for i, e := range more {
			s.at(time.Duration(i)*3*second, func() { s.submit(e, 3) })
		}
	}
	for range s.o.outages {
		s.at(time.Duration(s.g.Int63n(int64(s.o.until))), func() {
			for _, p := range s.seats {
				if p.up {
					s.stop(p)
					s.at(time.Duration(s.g.Int63n(int64(5*time.Minute))), func() { s.start(p) })
				}
			}
		})
	}
	if s.o.turns > 0 {
		s.takeTurns()
	}
	if s.o.parts > 0 {
		s.partings()
	}
	for _, p := range s.seats {
		for range s.o.naps {
			s.at(time.Duration(s.g.Int63n(int64(s.o.until))), func() { s.nap(p) })
		}
	}
	if s.o.cut {
		var turn func()
		turn = func() {
			for i := range s.side {
				s.side[i] = 0
			}
			if s.g.Intn(2) == 0 {
				for i := range s.side {
					s.side[i] = s.g.Intn(2)
				}
			}
			s.at(time.Duration(10+s.g.Intn(120))*second, turn)
		}
		s.at(0, turn)
	}
	for k := range s.o.losers {
		p := s.seats[s.o.seats-1-k]
		kept, files := map[string]toyRecord{}, map[string][]byte{}
		var older func()
		s.at(s.o.until/4, func() {
			final, epoch, path, chain, old, logged, past := p.final, p.epoch, slices.Clone(p.path), slices.Clone(p.chain), maps.Clone(p.old), maps.Clone(p.logged), maps.Clone(p.past)
			older = func() {
				p.final, p.epoch, p.path, p.chain, p.old, p.logged, p.past = final, epoch, path, chain, old, logged, past
			}
			files = maps.Clone(p.disk)
			for key, r := range p.records {
				kept[key] = *r
			}
		})
		at := s.o.until / 2
		if s.o.parts > 0 { // one may have gone on alone before the other loses its own
			at = s.o.until/8 + time.Duration(s.g.Int63n(int64(s.o.until/2)))
		}
		s.at(at, func() {
			p.lost, p.posted = true, ""
			s.stop(p)
			s.count["lost"]++
			p.disk = map[string][]byte{}
			if s.o.rolled {
				older()
				s.count["forgot"] += len(s.chain) - len(p.chain)
			}
			if !s.o.old {
				clear(p.records)
				p.bare = s.o.parts > 0
			} else {
				p.disk = files
				for key, r := range p.records {
					if old, ok := kept[key]; ok {
						r.data = old.data
						if s.g.Intn(2) == 0 {
							r.raised = old.raised
						}
					} else {
						delete(p.records, key)
					}
				}
			}
			s.at(time.Minute, func() { s.start(p) })
			if s.o.parts > 0 {
				s.at(2*time.Minute, func() { s.name(p) })
			}
		})
	}
	for range s.o.images {
		s.at(time.Duration(s.g.Int63n(int64(s.o.until))), func() { s.image(s.seats[s.g.Intn(len(s.seats))]) })
	}
	for k := range s.o.joiners {
		p := s.seats[s.o.seats+k]
		s.at(time.Duration(s.g.Int63n(int64(s.o.until))), func() { s.name(p) })
	}
	// One after another goes away for long enough to lose the seat.
	for k := range s.o.sleepers {
		p := s.seats[s.o.seats-1-k%(s.o.seats-s.o.liars)]
		from := time.Duration(k)*25*time.Minute + time.Duration(s.g.Int63n(int64(3*time.Minute)))
		s.at(from, func() {
			if p.up {
				s.stop(p)
				p.gone = true
				s.count["away"]++
				s.at(20*time.Minute+time.Duration(s.g.Int63n(int64(10*time.Minute))), func() { p.gone = false; s.start(p) })
			}
		})
	}
	for k := range s.o.leavers {
		p := s.seats[s.o.seats-1-k]
		s.at(time.Duration(s.g.Int63n(int64(s.o.until))), func() { s.leave(p) })
	}
	if s.o.exodus > 0 {
		who := s.g.Perm(s.o.seats)
		at := time.Duration(s.g.Int63n(int64(10 * time.Minute)))
		for _, i := range who[1 : s.o.exodus+1] {
			s.at(at, func() { s.leave(s.seats[i]) })
		}
		p := s.seats[who[0]]
		at += time.Duration(s.g.Int63n(int64(time.Minute)))
		s.at(at, func() {
			if p.up {
				s.stop(p)
				p.gone = true
			}
		})
		s.at(at+time.Hour, func() {
			if p.gone {
				p.gone = false
				s.start(p)
			}
		})
	}
	for k := range s.o.idlers {
		p := s.seats[s.o.seats-1-k]
		s.at(time.Duration(s.g.Int63n(int64(5*time.Minute))), func() { p.mute = true })
		s.at(time.Hour, func() { p.mute = false })
	}
	if s.o.gone > 0 {
		from := time.Duration(s.g.Int63n(int64(10 * time.Minute)))
		off := s.g.Perm(s.o.seats - s.o.liars)[:s.o.gone]
		for i := range off {
			off[i] += s.o.liars
		}
		s.at(from, func() {
			for _, i := range off {
				if p := s.seats[i]; s.o.apart {
					s.side[i] = 1
				} else if p.up {
					s.stop(p)
					p.gone = true
				}
			}
		})
		s.at(from+90*time.Minute, func() {
			for _, i := range off {
				if p := s.seats[i]; s.o.apart {
					s.side[i] = 0
				} else if p.gone {
					p.gone = false
					s.start(p)
				}
			}
		})
	}
	if s.o.secret {
		s.at(time.Duration(s.g.Int63n(int64(10*time.Minute))), s.keepSecret)
	}
	s.advance(s.o.until)
	s.calm = true
	for _, p := range s.seats {
		if !p.up {
			s.start(p)
		}
	}
	done := s.o.until + time.Duration(60+30*(s.o.slow+min(s.o.pest, 2)))*time.Minute
	s.advance(done)
	s.check()
	if !s.o.secret && (s.o.late || s.o.liars == 0 && s.o.loss == 0 && !s.o.cut) {
		s.checkDraws()
	}
	return s.errs
}

// submit gives an entry to one of the seats, whose machines pass it on, and again until it is logged.
func (s *sim) submit(e Entry, times int) {
	p := s.seats[s.g.Intn(len(s.seats))]
	if p.logged[e.ID] || times == 0 {
		return
	}
	s.handle(p, Event{Entry: &e})
	s.at(30*second, func() { s.submit(e, times-1) })
}

// fork has an author sign up to two entries for each place, go on from either, and change its key on the way. Nobody is
// owed those, and they may hold nobody up.
func (s *sim) fork(author string) {
	before, key := []string{""}, 0
	for n := range uint64(5) {
		var here []string
		rotated := false
		for range 1 + s.g.Intn(2) {
			t := toyEntry{Author: author, N: n + 1, Prev: before[s.g.Intn(len(before))], Key: key, Rotate: s.g.Intn(3) == 0,
				Salt: s.g.Int(), Urgent: s.g.Intn(3) == 0}
			if key > 0 && s.g.Intn(3) == 0 {
				t.Key--
			}
			rotated = rotated || t.Rotate
			e := t.entry()
			here = append(here, e.ID)
			s.submit(e, 20)
		}
		before = here
		if rotated {
			key++
		}
	}
}

func (s *sim) advance(to time.Duration) {
	for len(s.queue) > 0 && s.queue[0].at <= to && len(s.errs) < 5 {
		e := heap.Pop(&s.queue).(toyEvent)
		s.now = e.at
		e.run()
	}
	s.now = to
}

func (s *sim) check() {
	s.checkLones()
	for _, p := range s.seats {
		if s.liar(p.i) {
			continue
		}
		if p.final != nil && p.final.Log.(*toyLog).behind > 0 {
			s.fail("the clock stands still: seat %d has had no step, in view %d", p.i, p.core.core.view)
		}
		missing := 0
		for _, id := range slices.Sorted(maps.Keys(s.made)) {
			if !p.logged[id] && s.made[id].End == nil {
				missing++
			}
		}
		if missing > 0 {
			c := p.core.core
			s.fail("seat %d lacks %d of %d entries; it is in epoch %d, view %d, final in %d", p.i, missing, len(s.made), c.c.Epoch.Number, c.view, c.final.view)
		}
		for name := range p.disk {
			if id, ok := strings.CutPrefix(name, entryFile); ok && !p.core.core.kept[id] {
				s.fail("seat %d left the file of entry %s on the disk", p.i, id)
			}
		}
		// By now everyone is there, so everyone has a seat again, and signs for it.
		if c := p.core.core; c.me < 0 || c.retired != "" {
			s.fail("seat %d has no seat that it signs for, in epoch %d of %d seats: %+v; %s", p.i, c.c.Epoch.Number, c.n, s.newest(p).places[s.names[p.i]], c.retired)
		}
	}
	// What the honest seats signed can't make two certificates of one view that contradict each other.
	type at struct {
		epoch EpochName
		view  uint64
	}
	votes, skips, finals := map[at]map[ID]int{}, map[at]int{}, map[at]map[ID]int{}
	for e, of := range s.panel {
		if s.tooMany(e) {
			continue
		}
		for i := range s.seats {
			skipped := map[uint64]bool{}
			for _, x := range s.sent[fmt.Sprint(e.Number, " ", e.Start, " ", string(s.keyIn(e, i)))] {
				v := at{e, x.View}
				if x.onward() {
					continue
				}
				switch x.Kind {
				case Vote, Final:
					m := votes
					if x.Kind == Final {
						m = finals
					}
					if m[v] == nil {
						m[v] = map[ID]int{}
					}
					m[v][x.Batch]++
				case Skip:
					if !skipped[x.View] {
						skips[v]++
					}
					skipped[x.View] = true
				}
			}
		}
		liars := 0
		for i := range s.o.liars {
			if _, ok := of.seat[s.names[i]]; ok {
				liars++
			}
		}
		q := of.q - liars
		for v, m := range votes {
			n := 0
			for _, c := range m {
				if c >= q {
					n++
				}
			}
			if v.epoch == e && n > 1 {
				s.fail("SPLIT: two batches of view %d in epoch %d have their votes", v.view, e.Number)
			}
		}
		for v, m := range finals {
			for _, c := range m {
				if v.epoch == e && c >= q && skips[v] >= q {
					s.fail("SPLIT: view %d in epoch %d is final and skipped", v.view, e.Number)
				}
			}
		}
	}
}

var (
	simSeeds = flag.Int("seeds", 1, "seeds of each simulation")
	simSeed  = flag.Int64("seed", -1, "run this seed alone")
	simAll   = flag.Bool("all", false, "simulate every number of seats up to ten")
	simQuick = flag.Bool("quick", false, "stop at the first simulation that fails")
	simLarge = flag.Bool("large", false, "simulate large swarms")
	broken   atomic.Bool
)

func simulate(t *testing.T, o toyOptions) {
	if o.until == 0 {
		o.until = 20 * time.Minute
	}
	if o.entries == 0 {
		o.entries = 40
	}
	o.mixed = true
	total := map[string]int{}
	defer func() { t.Log(total) }()
	for seed := range int64(*simSeeds) {
		if *simQuick && broken.Load() {
			return
		}
		if *simSeed >= 0 {
			if seed > 0 {
				return
			}
			seed = *simSeed
		}
		s := newSim(t, seed, o)
		if *simSeed >= 0 {
			s.log = func(format string, a ...any) { fmt.Printf(format+"\n", a...) }
		}
		errs := s.run()
		for k, n := range s.count {
			total[k] += n
		}
		if len(errs) > 0 {
			broken.Store(true)
			t.Errorf("seed %d: %d batches\n%s", seed, len(s.chain), errs[0])
			if len(errs) > 1 {
				t.Errorf("and %d more, such as %s", len(errs)-1, errs[1])
			}
			return
		}
	}
}

// A seed plays out in one way, or a run that fails couldn't be looked at again.
func TestASeedIsOneRun(t *testing.T) {
	for name, o := range map[string]toyOptions{
		"worst":  {seats: 4, liars: 1, loss: .1, twice: .1, slowest: 10 * second, crash: .001, cut: true, until: 20 * time.Minute},
		"exodus": {seats: 3, exodus: 2, torn: true, until: 90 * time.Minute},
		"losers": {seats: 4, losers: 1, loss: .05, until: 20 * time.Minute},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			o.entries, o.mixed = 40, true
			var first map[string]int
			for i := range 4 {
				s := newSim(t, 1, o)
				s.run()
				if s.count["messages"] = s.no; i == 0 {
					first = s.count
				} else if !maps.Equal(s.count, first) {
					t.Fatalf("another run of the seed differs: %v, not %v", s.count, first)
				}
			}
		})
	}
}

func TestSimulations(t *testing.T) {
	for n := 1; n <= 10; n++ {
		if !*simAll && n > 4 && n != 7 {
			continue
		}
		f := order.Faulty(n)
		for name, o := range map[string]toyOptions{
			"calm":   {seats: n},
			"lossy":  {seats: n, loss: .3, twice: .1, slowest: 20 * second},
			"cut":    {seats: n, loss: .05, cut: true},
			"crash":  {seats: n, loss: .05, crash: .002},
			"liars":  {seats: n, liars: f, loss: .05, slowest: 5 * second},
			"worst":  {seats: n, liars: f, loss: .1, twice: .1, slowest: 10 * second, crash: .001, cut: true},
			"losers": {seats: n, losers: f, loss: .05},
			// Too few keep their records to go on without the rest, so everyone has to.
			"most lost":  {seats: n + 1, losers: n/2 + 1, loss: .05},
			"all lost":   {seats: n + 1, losers: n + 1, loss: .05},
			"lost crash": {seats: n + 1, losers: n/2 + 1, loss: .1, crash: .0005, old: true, day: 100, until: time.Hour, entries: 60},
			"lost cut":   {seats: n + 1, losers: n/2 + 1, loss: .02, cut: true, joiners: 1, until: time.Hour, entries: 60},
			"lost torn":  {seats: n + 1, losers: n/2 + 1, loss: .02, torn: true, joiners: 2, day: 150, until: 2 * time.Hour, entries: 60},
			"slow":       {seats: n, slow: 1, loss: .02, entries: 12},
			"pest":       {seats: n, pest: 16, loss: .02, entries: 12},
			"flood":      {seats: n, flood: true, loss: .02, entries: 12, until: time.Hour},
			"late":       {seats: n, liars: f, late: true},
			"late lag":   {seats: n, liars: f, late: true, lag: 10 * second, slowest: 4 * second},
			"clocks":     {seats: n, liars: f, loss: .02, lag: 10 * second, clocks: true, naps: 2, crash: .0005},
			"heavy":      {seats: n, loss: .02, heavy: true},
			"forks":      {seats: n, loss: .05, forks: 8},
			"hollow":     {seats: n, liars: f, loss: .05, hollow: true, forks: 2},
			"outage":     {seats: n, loss: .05, outages: 4},
			"naps":       {seats: n, loss: .02, naps: 2},
			// A step that takes longer to check than its turns last gets through only since beacon.Verify remembers what it
			// has checked, so that the next try costs nothing. Without that the clock would stand still for good.
			"behind":     {seats: n, loss: .02, behind: 2400, each: 5 * time.Millisecond},
			"far behind": {seats: n, liars: f, loss: .05, behind: 2400, each: 50 * time.Millisecond},
			"backup":     {seats: n, losers: f, loss: .05, old: true},
			"joiners":    {seats: n, joiners: 4, loss: .05},
			"leavers":    {seats: n + 1, leavers: n, loss: .02},
			"days":       {seats: n, joiners: 1, loss: .05, day: 100, crash: .001},
			"away":       {seats: n + 3, liars: order.Faulty(n + 2), loss: .02, sleepers: 3, until: 2 * time.Hour},
			"idle":       {seats: n + 3, idlers: 1, loss: .02, until: 90 * time.Minute, entries: 80},
			"half":       {seats: n, gone: n - n/2 - 1, loss: .02, until: 2 * time.Hour, entries: 80},
			"half cut":   {seats: n, gone: n - n/2 - 1, apart: true, loss: .02, until: 2 * time.Hour, entries: 80},
			"half faces": {seats: n, liars: f, faces: true, gone: n - n/2 - 1, loss: .02, until: 2 * time.Hour, entries: 80},
			"few faces":  {seats: n, liars: f, faces: true, gone: f, loss: .02, until: 2 * time.Hour, entries: 80},
			"late faces": {seats: n, liars: f, late: true, faces: true, gone: n - n/2 - 1, apart: true, until: 2 * time.Hour, entries: 80},
			"burst":      {seats: n, liars: f, loss: .05, entries: 400, until: 3 * time.Minute},
			// Everything that changes who signs, at once.
			"changes":     {seats: n + 2, losers: f, joiners: 2, sleepers: 2, leavers: 1, day: 100, loss: .05, crash: .0005, until: 2 * time.Hour, entries: 60},
			"half slow":   {seats: n, slow: 2, flood: true, gone: n - n/2 - 1, loss: .02, until: 2 * time.Hour, entries: 30},
			"half days":   {seats: n, gone: n - n/2 - 1, sleepers: 2, joiners: 1, day: 150, loss: .05, until: 2 * time.Hour, entries: 80},
			"torn":        {seats: n, torn: true, joiners: 3, day: 150, loss: .02, until: 2 * time.Hour, entries: 60},
			"torn crash":  {seats: n, torn: true, joiners: 3, leavers: 1, day: 200, crash: .0005, loss: .1, until: 2 * time.Hour, entries: 60},
			"torn half":   {seats: n, torn: true, gone: n - n/2 - 1, joiners: 2, day: 200, loss: .02, until: 2 * time.Hour, entries: 60},
			"torn faces":  {seats: n, torn: true, liars: f, faces: true, gone: (n - n/2 - 1) / 2, joiners: 3, day: 200, loss: .02, until: 2 * time.Hour, entries: 60},
			"exodus":      {seats: n, exodus: min(n-1, (n+1)/2), loss: .02, until: 90 * time.Minute},
			"torn exodus": {seats: n, exodus: min(n-1, (n+1)/2), torn: true, loss: .05, until: 90 * time.Minute},
			"half crash":  {seats: n, gone: n - n/2 - 1, crash: .0005, loss: .1, until: 2 * time.Hour, entries: 80, day: 300},
		} {
			t.Run(fmt.Sprintf("%d %s", n, name), func(t *testing.T) {
				t.Parallel()
				simulate(t, o.pair())
			})
		}
	}
}

// Some of those who go on hold a certificate, and others can't get it. Ten seats are the fewest of which as many as 2f, those who
// can't and the dishonest, are enough to go on.
func TestSimulationsOfSecretCertificates(t *testing.T) {
	for _, n := range []int{4, 5, 7, 10, 13} {
		f := order.Faulty(n)
		if !*simAll && n != 4 && n != 10 {
			continue
		}
		for name, o := range map[string]toyOptions{
			"honest": {},
			"lossy":  {loss: .05, crash: .0003},
			"faces":  {liars: f, faces: true, loss: .02},
			"late":   {liars: f, faces: true, late: true},
			"some":   {liars: f / 2, faces: true, loss: .02},
		} {
			t.Run(fmt.Sprintf("%d %s", n, name), func(t *testing.T) {
				t.Parallel()
				o.seats, o.secret, o.entries, o.until = n, true, 60, 2*time.Hour+30*time.Minute
				simulate(t, o)
			})
		}
	}
}

// TestPairs has two seats of which one goes off, or only answers. With the network whole there is never more than one log.
func TestPairs(t *testing.T) {
	for name, o := range map[string]toyOptions{
		"off":       {gone: 1, loss: .02},
		"off crash": {gone: 1, loss: .05, crash: .0005, day: 300},
		"off torn":  {gone: 1, torn: true, loss: .05, joiners: 2, day: 200},
		"off leave": {gone: 1, torn: true, leavers: 1, joiners: 1, loss: .02},
		"turns":     {turns: 40 * time.Minute, loss: .02, until: 6 * time.Hour},
		"short":     {turns: 20 * time.Minute, loss: .05, until: 6 * time.Hour, joiners: 1, day: 300},
		"naps":      {naps: 8, loss: .02, clocks: true, lag: 10 * second},
		"idle":      {idlers: 1, loss: .02},
		"lost":      {losers: 1, gone: 1, loss: .02},
		"halts":     {gone: 1, halts: 4, loss: .05, outages: 3},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			o.seats, o.helpers = 2, 2
			if o.entries = 60; o.until == 0 {
				o.until = 2 * time.Hour
			}
			simulate(t, o)
		})
	}
}

// A single seat that loses its record goes on with a new key, and in its only log.
func TestSimulationsOfOneSeat(t *testing.T) {
	for name, o := range map[string]toyOptions{
		"lost":       {loss: .02},
		"lost crash": {loss: .1, crash: .0005, old: true, day: 100},
		"old":        {loss: .02, rolled: true, day: 300},
		"old joins":  {loss: .05, rolled: true, joiners: 2, day: 300},
		"headers":    {loss: .02, rolled: true, headers: true},
		"no helpers": {loss: .02, helpers: -1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			o.seats, o.losers, o.entries, o.until = 1, 1, 60, 2*time.Hour
			o.helpers = max(0, o.helpers+2*min(1, 1+o.helpers))
			simulate(t, o)
		})
	}
}

// TestLargeSimulations takes minutes, so it runs only when asked for.
func TestLargeSimulations(t *testing.T) {
	if !*simLarge {
		t.Skip("run it with -large")
	}
	for _, n := range []int{16, 22, 46, 67, 70, 100} {
		f := order.Faulty(n)
		for name, o := range map[string]toyOptions{
			"liars":   {seats: n, liars: f, loss: .02, slowest: 2 * second, until: 15 * time.Minute},
			"away":    {seats: n, sleepers: 3, joiners: 2, loss: .02, until: 90 * time.Minute},
			"silent":  {seats: n, gone: f, loss: .02, until: 2 * time.Hour},
			"half":    {seats: n, gone: n - n/2 - 1, loss: .02, until: 2 * time.Hour},
			"faces":   {seats: n, liars: f, faces: true, gone: n - n/2 - 1 - f/2, loss: .01, until: 2 * time.Hour},
			"changes": {seats: n, losers: f / 2, joiners: 2, leavers: 2, day: 300, loss: .02, until: 90 * time.Minute},
		} {
			o.entries = 30
			t.Run(fmt.Sprintf("%d %s", n, name), func(t *testing.T) {
				t.Parallel()
				simulate(t, o)
			})
		}
	}
}
