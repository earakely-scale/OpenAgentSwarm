package order

import (
	"bytes"
	"cmp"
	"container/heap"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"slices"
)

// Class is whose entry it is, in the order in which they go.
type Class int

const (
	Voters  Class = iota // from someone with a vote
	Members              // from another member
	Joins                // from someone who isn't a member yet
)

// Waiting is an entry that can be logged and isn't yet. N is its place in its author's chain, after
// Prev. Urgent is an entry that an
// end would make worthless: a ballot, a verdict, a reveal, a renewal or an objection. Size counts its texts.
type Waiting struct {
	ID     string
	Author string
	Person string
	N      uint64
	Prev   string // the id of the author's entry before it
	Class  Class
	Urgent bool
	Size   int
	Seat   string // whose seat key it replaces, which takes notes that the present one doesn't answer
}

// room is what a selection may still take.
type room struct{ entries, bytes int }

func (r room) fits(unit []Waiting) bool { return len(unit) <= r.entries && size(unit) <= r.bytes }

func (r *room) take(unit []Waiting) {
	r.entries -= len(unit)
	r.bytes -= size(unit)
}

func size(unit []Waiting) (n int) {
	for _, w := range unit {
		n += w.Size
	}
	return n
}

// chain is one author's entries that wait, without a gap, and how many of them are taken.
type chain struct {
	author, person string
	byPerson       [32]byte
	byAuthor       [32]byte
	entries        []Waiting
	taken          int
}

// picker selects entries. What it does next depends only on what it took and never on what it passed over. So whoever
// holds just the entries a leader took, and any others the leader had too, selects the same.
type picker struct {
	parent    [32]byte
	chains    []*chain
	perPerson int
	count     map[string]int
}

// Tail is an author's chain in the log: the place of the next entry, and the id of the last, or "".
type Tail func(author string) (n uint64, prev string)

// newPicker sorts entries into chains. Of two that an author signed for one place, the first by id goes, and with it
// what was signed after it.
func newPicker(parent [32]byte, next Tail, entries []Waiting, perPerson int) *picker {
	p := &picker{parent: parent, perPerson: perPerson, count: map[string]int{}}
	byAuthor := map[string][]Waiting{}
	for _, w := range entries {
		byAuthor[w.Author] = append(byAuthor[w.Author], w)
	}
	for author, list := range byAuthor {
		slices.SortFunc(list, func(a, b Waiting) int {
			return cmp.Or(cmp.Compare(a.N, b.N), cmp.Compare(a.ID, b.ID))
		})
		c := &chain{author: author, person: list[0].Person, byPerson: p.tie(list[0].Person), byAuthor: p.tie(author)}
		n, prev := next(author)
		for _, w := range list {
			if w.N == n && w.Prev == prev {
				c.entries = append(c.entries, w)
				n, prev = n+1, w.ID
			}
		}
		p.chains = append(p.chains, c)
	}
	return p
}

// Ready are the waiting entries that the log can take, one after the other. An entry after a gap, or after one that isn't
// in the log, isn't ready.
func Ready(next Tail, waiting []Waiting) []Waiting {
	on := map[string]bool{}
	for _, c := range newPicker([32]byte{}, next, waiting, 0).chains {
		for _, w := range c.entries {
			on[w.ID] = true
		}
	}
	return slices.DeleteFunc(slices.Clone(waiting), func(w Waiting) bool { return !on[w.ID] })
}

func (p *picker) tie(name string) [32]byte { return sha256.Sum256(append(p.parent[:], name...)) }

// unit is what the chain offers next: one entry of class, or with urgent its next urgent entry and those before it.
func (c *chain) unit(urgent bool, class Class) []Waiting {
	rest := c.entries[c.taken:]
	if !urgent {
		if len(rest) == 0 || rest[0].Class != class {
			return nil
		}
		return rest[:1]
	}
	i := slices.IndexFunc(rest, func(w Waiting) bool { return w.Urgent })
	return rest[:i+1]
}

// turn is a chain in the queue, with how much its person had taken when it was put there.
type turn struct {
	*chain
	had int
}

type queue []turn

func (q queue) Len() int      { return len(q) }
func (q queue) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q *queue) Push(x any)   { *q = append(*q, x.(turn)) }
func (q *queue) Pop() any {
	old := *q
	x := old[len(old)-1]
	*q = old[:len(old)-1]
	return x
}

func (q queue) Less(i, j int) bool {
	a, b := q[i], q[j]
	if a.had != b.had {
		return a.had < b.had
	}
	if c := bytes.Compare(a.byPerson[:], b.byPerson[:]); c != 0 {
		return c < 0
	}
	return bytes.Compare(a.byAuthor[:], b.byAuthor[:]) < 0
}

// take takes what fits into r: everyone's first, then everyone's second. An author whose next doesn't fit is passed over.
func (p *picker) take(r *room, urgent bool, class Class) (out []Waiting) {
	had := map[string]int{}
	q := &queue{}
	for _, c := range p.chains {
		if len(c.unit(urgent, class)) > 0 {
			*q = append(*q, turn{c, 0})
		}
	}
	heap.Init(q)
	for q.Len() > 0 && r.entries > 0 {
		t := heap.Pop(q).(turn)
		if t.had != had[t.person] {
			t.had = had[t.person]
			heap.Push(q, t)
			continue
		}
		unit := t.unit(urgent, class)
		if !r.fits(unit) || p.count[t.person]+len(unit) > p.perPerson {
			continue
		}
		out = append(out, unit...)
		r.take(unit)
		p.count[t.person] += len(unit)
		t.taken += len(unit)
		had[t.person]++
		if len(t.unit(urgent, class)) > 0 {
			t.had = had[t.person]
			heap.Push(q, t)
		}
	}
	return out
}

// Select picks the entries of the next batch, in their order in it: the urgent ones with the author's earlier ones they
// need, then the rest of those from people with a vote, then other members', then joins. A quarter of the places is kept
// for the last two. Ties go by a hash of parent, the batch before, which nobody chose for it.
func Select(parent [32]byte, next Tail, waiting []Waiting, entries, bytes, perPerson int) []Waiting {
	p := newPicker(parent, next, waiting, perPerson)
	kept := room{entries / 4, bytes / 4}
	out := p.take(&kept, false, Members)
	out = append(out, p.take(&kept, false, Joins)...)
	all := room{entries - len(out), bytes - size(out)}
	out = append(out, p.take(&all, true, 0)...)
	for class := Voters; class <= Joins; class++ {
		out = append(out, p.take(&all, false, class)...)
	}
	return arrange(parent, next, out)
}

// arrange puts a batch's entries in their order, which follows from the set of them alone.
func arrange(parent [32]byte, next Tail, entries []Waiting) []Waiting {
	p := newPicker(parent, next, entries, len(entries))
	all := room{len(entries), size(entries)}
	out := p.take(&all, true, 0)
	for class := Voters; class <= Joins; class++ {
		out = append(out, p.take(&all, false, class)...)
	}
	return out
}

// Contents is what a batch holds: its entries in order, the most ends it closes, and whether it has steps. Ends is 0 when
// it closes nothing.
type Contents struct {
	Entries []Waiting
	Ends    int
	Steps   bool
}

// Need is what a batch has to go by: the batch before it, each author's next place, the limits, what is set aside, and
// whether that batch left something to close.
type Need struct {
	Parent   [32]byte
	Next     Tail
	Limits   Limits
	Aside    []Place
	Failing  []Place // for a leader alone, since nobody has to hold these
	CloseDue bool
}

func (n Need) aside(id string) bool {
	return slices.ContainsFunc(n.Aside, func(e Place) bool { return e.ID == id })
}

// next is an author's next place once what the batch sets aside has taken its own, which comes first. A join has no chain
// to take a place in yet, and is the only entry at place 1.
func (n Need) next(author string) (uint64, string) {
	at, prev := n.Next(author)
	for _, e := range n.Aside {
		if e.Author == author && e.N == at && at > 1 {
			at, prev = at+1, e.ID
		}
	}
	return at, prev
}

// Fits leaves out of what After sets aside whatever can't take a place now. After a continuation some of the turns may be
// unknown, and with them why an author's earlier entry was set aside.
func Fits(next Tail, aside []Place) (out []Place) {
	for _, e := range aside {
		at, _ := Need{Next: next, Aside: out}.next(e.Author)
		if e.N == at {
			out = append(out, e)
		}
	}
	return out
}

func (n Need) pick(waiting []Waiting, steps bool) []Waiting {
	waiting = slices.DeleteFunc(slices.Clone(waiting), func(w Waiting) bool { return n.aside(w.ID) })
	most := MaxBytes
	if steps {
		most = MaxStepBytes
	}
	return Select(n.Parent, n.next, waiting, n.Limits.Entries, most, PerPerson)
}

// Fill is what a leader proposes who holds the entries waiting, those owed to its batch among them. steps says that it
// has steps to add. Where an author signed several entries for one place, one that leaders have failed with goes, and else
// one that is owed: whoever checks the batch may not know the other, and couldn't tell why neither is in it.
func (n Need) Fill(waiting, owed []Waiting, steps bool) Contents {
	type at struct {
		author string
		n      uint64
	}
	id, place := map[string]bool{}, map[at]bool{}
	for _, p := range n.Failing {
		// One leader's word is enough to be among these, so the entry itself has to say that it goes there now.
		next, prev := n.next(p.Author)
		if !place[at{p.Author, p.N}] && p.N == next && slices.ContainsFunc(waiting, func(w Waiting) bool {
			return w.ID == p.ID && w.Author == p.Author && w.N == p.N && w.Prev == prev
		}) {
			id[p.ID], place[at{p.Author, p.N}] = true, true
		}
	}
	failing := maps.Clone(place)
	for _, w := range owed {
		if p := (at{w.Author, w.N}); !failing[p] {
			id[w.ID], place[p] = true, true
		}
	}
	return n.fill(slices.DeleteFunc(slices.Clone(waiting), func(w Waiting) bool {
		return place[at{w.Author, w.N}] && !id[w.ID]
	}), steps)
}

func (n Need) fill(waiting []Waiting, steps bool) Contents {
	if !n.Limits.Alone {
		return Contents{Entries: n.pick(waiting, steps), Ends: n.Limits.Ends, Steps: steps}
	}
	if es := n.pick(waiting, false); len(es) > 0 {
		return Contents{Entries: es}
	}
	if n.CloseDue {
		return Contents{Ends: n.Limits.Ends}
	}
	return Contents{Ends: n.Limits.Ends, Steps: steps}
}

// Check refuses a batch that holds anything but what follows from its own entries and those owed to it, the ones that
// enough seats had listed before. Whoever checks it needs no other entry.
func (n Need) Check(c Contents, owed []Waiting) error {
	in, at := map[string]bool{}, map[string]bool{}
	place := func(w Waiting) string { return fmt.Sprintf("%d %s", w.N, w.Author) }
	for _, w := range c.Entries {
		if n.aside(w.ID) {
			return fmt.Errorf("the batch holds entry %s, which is set aside", w.ID)
		}
		if at[place(w)] {
			return fmt.Errorf("the batch holds two entries at place %d of %s", w.N, w.Author)
		}
		in[w.ID], at[place(w)] = true, true
	}
	all := slices.Clone(c.Entries)
	for _, w := range owed {
		// Another entry at the same place took its place, so this one can't be logged any more.
		if !in[w.ID] && !at[place(w)] {
			all = append(all, w)
		}
	}
	want := n.fill(all, c.Steps)
	if !slices.EqualFunc(c.Entries, want.Entries, func(a, b Waiting) bool { return a.ID == b.ID }) {
		for _, w := range want.Entries {
			if !in[w.ID] {
				return fmt.Errorf("the batch leaves out entry %s, which was due", w.ID)
			}
		}
		return errors.New("the batch's entries are too many, or aren't in their order")
	}
	if c.Steps != want.Steps {
		return errors.New("the batch has steps, and may hold only one thing")
	}
	if c.Ends != want.Ends {
		return fmt.Errorf("the batch closes up to %d ends, and not %d", c.Ends, want.Ends)
	}
	return nil
}

// Lists are short, and each certificate brings one for every seat that signed.
const (
	MaxListed       = 64
	listedPerPerson = 4
)

// List is what a seat says it is owed when it signs: the first of the entries it has held for a while that the log it
// signs on lacks.
func List(parent [32]byte, next Tail, held []Waiting) []string {
	var ids []string
	for _, w := range Select(parent, next, held, MaxListed, MaxBytes, listedPerPerson) {
		ids = append(ids, w.ID)
	}
	return ids
}

// Owed is what the next batch owes after one certificate with these lists: each entry on more lists than lying seats can
// fill, and on two at least where there are three seats.
func Owed(seats int, lists [][]string) []string {
	need := Faulty(seats) + 1
	if seats == 3 {
		need = 2
	}
	on := map[string]int{}
	for _, l := range lists {
		for _, id := range slices.Compact(slices.Sorted(slices.Values(l))) {
			on[id]++
		}
	}
	var ids []string
	for id, n := range on {
		if n >= need {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}
