package agree

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/order"
)

// draft is this seat's own batch while it is run.
type draft struct {
	view   uint64
	at     time.Duration // when it had its parent and everything for it
	parent *node
	body   Body
	proof  Proof
	work   Work
}

// accept takes in a batch that the leader of its view signed, with the signatures it brings.
func (a *Core) accept(b Batch) {
	id := b.Header.ID()
	h := b.Header
	if a.nodes[id] != nil || h.V != 1 || h.EpochName != a.c.Epoch || h.View == 0 || len(b.Body.Entries) > order.MaxEntries ||
		h.Body != hashOf("body", b.Body) || h.Proof != hashOf("proof", b.Proof) {
		return
	}
	lead := a.leader(h.View)
	late := h.View <= a.final.view
	if late && h.View <= a.led[lead].Header.View || !a.verify(a.panel, lead, h.Statement(), b.Sig) {
		return
	}
	if a.sawLed(lead, Led{h, b.Sig}); late {
		return
	}
	if h.Parent != a.c.Epoch.Start {
		a.take(b.Proof.Parent)
	}
	for _, s := range b.Proof.Skips {
		a.take(s)
	}
	a.take(b.Proof.Here)
	a.takeFailed(b.Proof.Before)
	if voted, ok := a.certified(h.View); (!ok || voted != id) && id != a.on.agreed {
		if h.View > a.view+viewsAhead {
			return
		}
		if len(a.turn(h.View).led) >= 2 {
			return // two prove that the leader is dishonest, and no more are needed
		}
	}
	t := a.turn(h.View)
	t.led = append(t.led, id)
	a.nodes[id] = &node{id: id, view: h.View, batch: &b}
	if len(t.led) == 2 {
		other := a.nodes[t.led[0]].batch
		a.out = append(a.out, Effect{Caught: a.c.Seats[lead].Person, Twice: &Twice{Epoch: a.c.Epoch, Led: []Led{{other.Header, other.Sig}, {h, b.Sig}}}})
	}
	for _, e := range b.Body.Entries {
		if had, ok := a.entries[e]; ok {
			had.named = true
			a.entries[e] = had
		} else {
			a.wanted[e] = true
		}
	}
}

// sawLed notices that a seat signed a batch in its turn. Others may hold one of this seat that its record doesn't have.
func (a *Core) sawLed(lead int, l Led) {
	if v := l.Header.View; v > a.led[lead].Header.View {
		a.led[lead] = l
	}
	if v := l.Header.View; lead == a.me && !a.renewed() && v > a.rec.Floor && a.rec.Led[v] != l.Header.ID() { // the key that the epoch began with signed it
		a.retire("someone holds a batch of this seat that its record doesn't have")
	}
}

// connect runs each batch whose parent's log and entries are there, and says whether one turned out invalid at once.
func (a *Core) connect() (changed bool) {
	for _, id := range sorted(a.nodes) {
		n := a.nodes[id]
		if n.status != lacking {
			continue
		}
		if !n.whole {
			a.gather(n)
		}
		p := a.nodes[n.batch.Header.Parent]
		switch {
		case p == nil && a.parentView(n) <= a.final.view:
			n.status, n.why = invalid, errors.New("it builds on a batch that isn't final, where another is")
			changed = true
			continue
		case p == nil:
			a.want(Want{Batches: []ID{n.batch.Header.Parent}}, n.batch.Header.Parent.String())
			continue
		case p.status == invalid:
			n.status, n.why = invalid, errors.New("its parent is invalid")
			changed = true
			continue
		}
		if p.status != valid || !n.whole {
			continue
		}
		n.parent = p
		w := Work{On: p.log, Aside: n.batch.Body.LeftOut, Ends: n.batch.Body.Ends, Unclosed: n.batch.Body.Unclosed, Steps: n.batch.Body.Steps,
			Notes: n.batch.Body.Notes, Due: a.due(n.batch, p)}
		if err := a.check(n.batch, p); err != nil && !a.settled(n) {
			n.status, n.why, changed = invalid, err, true
			continue
		}
		if h := n.batch.Header.Head; h.unfinished() || h.partial() {
			n.status, n.why, changed = invalid, errUnfinished, true
			continue
		}
		n.status, w.Batch, w.Entries = running, id, n.entries
		a.out = append(a.out, Effect{Run: &w})
	}
	for _, v := range slices.Sorted(maps.Keys(a.turns)) {
		if id, ok := a.certified(v); ok && v > a.final.view && a.nodes[id] == nil {
			a.want(Want{Batches: []ID{id}}, id.String())
		}
	}
	return changed
}

func (a *Core) parentView(n *node) uint64 {
	if len(n.batch.Proof.Parent) == 0 || n.batch.Header.Parent == a.c.Epoch.Start {
		return 0
	}
	return n.batch.Proof.Parent[0].View
}

// gather finds the entries that a batch holds, and those owed to it, without which nobody can tell whether it is valid.
func (a *Core) gather(n *node) {
	var lack []string
	n.entries = nil
	for _, id := range n.batch.Body.Entries {
		if e, ok := a.entries[id]; ok {
			n.entries = append(n.entries, e.Entry)
		} else {
			lack = append(lack, id)
		}
	}
	owing := a.owing(n.batch.Proof, n.batch.Header.Parent)
	if p := a.nodes[n.batch.Header.Parent]; a.settled(n) || p != nil && p.closed { // what comes after an epoch's last batch is empty
		owing = nil
	}
	for _, id := range owing {
		if _, ok := a.entries[id]; !ok && !a.logged(a.nodes[n.batch.Header.Parent], id) {
			lack = append(lack, id)
		}
	}
	if len(lack) == 0 {
		n.whole, n.wholeAt = true, a.now
		return
	}
	for _, id := range lack {
		a.wanted[id] = true
	}
	a.want(Want{Batches: []ID{n.id}, Entries: lack}, "entries "+n.id.String())
}

// settled says whether a quorum voted for a batch, or went on from it. Honest seats among it have checked what was owed to
// the batch, and whoever catches up may no longer find it anywhere.
func (a *Core) settled(n *node) bool {
	id, ok := a.certified(n.view)
	return ok && id == n.id || a.on.agreed == n.id
}

// logged says whether n's log has an entry, as far as its batches are known.
func (a *Core) logged(n *node, id string) bool {
	for ; n != nil && n.batch != nil; n = n.parent {
		if slices.Contains(n.batch.Body.Entries, id) {
			return true
		}
	}
	return a.c.Logged(id)
}

// certs are the certificates of a proof, each with the seats that signed it.
func (a *Core) certs(p Proof, parent ID) (certs [][]Signed, by []panel) {
	certs, by = append([][]Signed{p.Parent}, p.Skips...), make([]panel, 1+len(p.Skips))
	for i := range by {
		by[i] = a.panel
	}
	if parent == a.c.Epoch.Start {
		by[0] = a.before
	}
	for _, c := range p.Closing {
		certs, by = append(certs, c.Votes), append(by, a.before)
	}
	return certs, by
}

// owing is what the certificates of a proof oblige the batch to hold.
func (a *Core) owing(p Proof, parent ID) (ids []string) {
	certs, by := a.certs(p, parent)
	for i, c := range certs {
		var lists [][]string
		for _, s := range c {
			lists = append(lists, s.List)
		}
		ids = append(ids, order.Owed(by[i].n, lists)...)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// checkClosing refuses what isn't a chain of batches after the last one of the epoch before, each with its votes there.
func (a *Core) checkClosing(list []Closing) error {
	if len(list) > maxClosing {
		return fmt.Errorf("it brings %d batches of the epoch before, and may bring %d", len(list), maxClosing)
	}
	last := a.c.From.Batch.Header
	for _, c := range list {
		if h := c.Header; h.EpochName != last.EpochName || h.Parent != last.ID() || h.View <= last.View {
			return errors.New("it brings a batch that doesn't follow the one before")
		}
		if err := a.checkCert(a.before, c.Votes, Vote, c.Header.View, c.Header.ID()); err != nil {
			return err
		}
		last = c.Header
	}
	return nil
}

// checkCert refuses what isn't a quorum's signatures of one kind in one view, for one batch if it is given.
func (a *Core) checkCert(of panel, list []Signed, kind Kind, view uint64, batch ID) error {
	by := map[int]bool{}
	for _, s := range list {
		i, ok := of.seat[s.Seat]
		if !ok || by[i] || s.Kind != kind || s.View != view || !s.wellFormed() || kind == Vote && s.Batch != batch {
			return fmt.Errorf("a %s certificate for view %d holds something else", kind, view)
		}
		if !a.verify(of, i, s.Statement(of.epoch), s.Sig) {
			return fmt.Errorf("a signature of %s in view %d is wrong", s.Seat, view)
		}
		by[i] = true
	}
	if len(by) < of.q {
		return fmt.Errorf("the %s certificate for view %d has %d signatures, and needs %d", kind, view, len(by), of.q)
	}
	return nil
}

// verify checks a seat's signature. An empty seat has none.
func (a *Core) verify(of panel, i int, statement, sig []byte) bool {
	return signedBy(a.c.Verify, of.seats[i].Key, statement, sig)
}

// signedBy checks a signature by a key that the log may not name: who has canceled theirs has none until they name another.
func signedBy(verify func(key ed25519.PublicKey, statement, sig []byte) bool, key ed25519.PublicKey, statement, sig []byte) bool {
	return len(key) > 0 && verify(key, statement, sig)
}

func refusals(c []Signed, id ID) (n int) {
	for _, s := range c {
		if s.Batch == id && (s.Saw == Invalid || s.Saw == Slow) {
			n++
		}
	}
	return n
}

// refused are the batches that more than f seats of a skip certificate call invalid or too slow.
func refused(c []Signed, f int) (ids []ID) {
	seen := map[ID]bool{}
	for _, s := range c {
		if s.Batch != (ID{}) && !seen[s.Batch] && refusals(c, s.Batch) > f {
			ids = append(ids, s.Batch)
		}
		seen[s.Batch] = true
	}
	return ids
}

// need is what the order asks of the next batch after p, and how often its limits are cut.
func (a *Core) need(p *node, f failures) (order.Need, int) {
	before := 0
	if p.batch != nil {
		before = p.batch.Body.Cuts
	} else if a.c.From != nil {
		before = a.c.From.cuts()
	}
	since, aside := order.After(f.seats, f.turns)
	cuts := order.Cuts(before, since)
	return order.Need{Parent: p.id, Next: p.log.Next, Limits: order.LimitsOf(cuts), Aside: order.Fits(p.log.Next, aside),
		Failing: order.Failing(f.seats, f.turns), CloseDue: p.log.CloseDue()}, cuts
}

// read is what the order knows of these entries after p, in a batch that sets these aside. One that can't be logged
// there, or is already, is left out.
func (a *Core) read(p *node, ids []string, aside []order.Place) (out []order.Waiting) {
	for _, id := range ids {
		if e, ok := a.entries[id]; ok {
			if w, err := p.log.Read(e.Entry, aside); err == nil && w.ID == id && !passed(p.log, w) {
				out = append(out, w)
			}
		}
	}
	return out
}

// unclosed says whether a ballot that was owed is left out, so that nothing may close yet.
func unclosed(in []order.Waiting, owed []order.Waiting) bool {
	return slices.ContainsFunc(owed, func(w order.Waiting) bool {
		return w.Urgent && !slices.ContainsFunc(in, func(x order.Waiting) bool { return x.Author == w.Author && x.N == w.N })
	})
}

// check refuses a batch that breaks a rule which its own contents show.
func (a *Core) check(b *Batch, p *node) error {
	h, body, proof := b.Header, b.Body, b.Proof
	switch {
	case p.view > 0:
		if err := a.checkCert(a.panel, proof.Parent, Vote, p.view, p.id); err != nil {
			return err
		}
	case a.c.From != nil && a.c.From.On == nil:
		if err := a.checkCert(a.before, proof.Parent, Vote, a.c.From.Batch.Header.View, p.id); err != nil {
			return err
		}
		if err := a.checkClosing(proof.Closing); err != nil {
			return err
		}
	case len(proof.Parent) != 0:
		return errors.New("nobody votes for where the epoch starts")
	}
	if len(proof.Closing) > 0 && (p.view > 0 || a.c.From == nil || a.c.From.On != nil) {
		return errors.New("only the first batch after another epoch's last one brings the empty ones after that")
	}
	if h.View <= p.view || uint64(len(proof.Skips)) != h.View-p.view-1 {
		return errors.New("it needs a skip certificate for each view since its parent's, and no others")
	}
	for i, c := range proof.Skips {
		if err := a.checkCert(a.panel, c, Skip, p.view+1+uint64(i), ID{}); err != nil {
			return err
		}
	}
	if h.Seats != SeatsHash(a.seats) {
		return errors.New("it names other seats")
	}
	if err := a.checkBefore(proof.Before, p); err != nil {
		return err
	}
	turns, used := a.failed(p, proof)
	if used != len(proof.Tried) {
		return errors.New("its proof brings a batch that nobody refused")
	}
	need, cuts := a.need(p, turns)
	if body.Cuts != cuts {
		return fmt.Errorf("its limits were cut %d times, and not %d", cuts, body.Cuts)
	}
	if p.closed {
		if len(body.Entries)+len(body.Steps)+len(body.LeftOut)+len(proof.Here)+body.Ends != 0 || body.Only != nil || !body.Unclosed ||
			!body.Notes.empty() || len(proof.Watch) != 0 {
			return errors.New("the epoch has ended, and it isn't empty")
		}
		return nil
	}
	in := a.read(p, body.Entries, need.Aside)
	if len(in) != len(body.Entries) {
		return errors.New("it holds an entry that can't be logged")
	}
	if (body.Only != nil) != (len(in) == 1) || len(in) == 1 && *body.Only != place(in[0]) {
		return errors.New("it names its only entry wrongly")
	}
	owed := a.read(p, a.owing(proof, h.Parent), need.Aside)
	if !slices.Equal(body.LeftOut, need.Aside) {
		return errors.New("it doesn't set aside what the turns before it do")
	}
	if err := need.Check(order.Contents{Entries: in, Ends: body.Ends, Steps: len(body.Steps) > 0}, owed); err != nil {
		return err
	}
	if len(body.Steps) == 0 {
		if len(proof.Here)+len(proof.Watch) != 0 || !body.Notes.empty() {
			return errors.New("it has notes and no step")
		}
	} else {
		if err := a.checkCert(a.panel, proof.Here, Here, h.View, ID{}); err != nil {
			return err
		}
		now := body.Steps[len(body.Steps)-1].Round
		if now <= p.log.Head().Round {
			return errors.New("its step doesn't move the clock on")
		}
		for _, s := range proof.Here {
			if s.Round+noteFresh < now {
				return errors.New("a note is too old for its step")
			}
		}
		if err := a.checkNotes(b, p); err != nil {
			return err
		}
	}
	if body.Unclosed != (body.Ends == 0 || unclosed(in, owed)) {
		return errors.New("it says wrongly whether closing waits")
	}
	return nil
}

func place(w order.Waiting) order.Place { return order.Place{ID: w.ID, Author: w.Author, N: w.N} }

// ran takes what came of running a batch.
func (a *Core) ran(r Ran) {
	if r.Batch == (ID{}) {
		a.built(r)
		return
	}
	n := a.nodes[r.Batch]
	if n == nil || n.status != running {
		return
	}
	switch {
	case r.Err != nil:
		n.status, n.why = invalid, r.Err
	case r.Log.Head() != n.batch.Header.Head:
		n.status, n.why = invalid, errors.New("the log or the state comes out otherwise")
	case SeatsHash(r.Log.Seats()) != n.batch.Header.NextSeats:
		n.status, n.why = invalid, errors.New("other seats come after it than it says")
	default:
		n.came(r.Log)
	}
}

// came takes in the log that a good batch makes.
func (n *node) came(l Log) {
	n.status, n.log = valid, l
	n.ends = !n.parent.closed && l.Ended()
	n.closed = n.ends || n.parent.closed
}

// lead proposes, in this seat's own turn.
func (a *Core) lead() {
	if !a.proposes() || a.draft != nil || a.leader(a.view) != a.me || a.view <= a.rec.Floor || a.rec.Led[a.view] != (ID{}) {
		return
	}
	p, known := a.tip()
	if !known {
		return
	}
	proof := Proof{}
	if p.view > 0 {
		if proof.Parent = list(a.turn(p.view).votes[p.id]); len(proof.Parent) < a.q {
			return
		}
	} else if a.c.From != nil {
		proof.Parent, proof.Closing = a.c.From.Votes, a.c.From.Closing
	}
	for v := p.view + 1; v < a.view; v++ {
		if !a.skipped(v) {
			return
		}
		c := list(a.turn(v).skips)
		proof.Skips = append(proof.Skips, c)
		proof.Tried = append(proof.Tried, a.tried(Failed{Epoch: a.c.Epoch, Skips: c})...)
	}
	proof.Before = a.needed(p, proof)
	waited := a.now-a.since >= a.timer/4
	turns, _ := a.failed(p, proof)
	need, cuts := a.need(p, turns)
	d := &draft{view: a.view, at: a.now, parent: p, body: Body{Cuts: cuts}, proof: proof, work: Work{On: p.log, Build: true, Turn: Turn{a.c.Epoch.Number, a.view}}}
	if p.closed {
		if !waited {
			return
		}
		d.body.Unclosed, d.work.Unclosed = true, true
		a.run(d)
		return
	}
	var lack []string
	owed := a.owing(proof, p.id)
	for _, id := range owed {
		if _, ok := a.entries[id]; !ok && !a.logged(p, id) {
			a.wanted[id], lack = true, append(lack, id)
		}
	}
	if lack != nil {
		a.want(Want{Entries: lack}, "owed")
		return
	}
	var notes []Signed
	for _, s := range list(a.turn(a.view).heres) {
		if s.Round+noteFresh >= a.beacon.Round {
			notes = append(notes, s)
		}
	}
	stepDue := a.stepDue(p)
	step := stepDue && len(notes) >= a.q && a.beacon.Round > p.log.Head().Round
	if stepDue && !step && !waited {
		return // the notes and the round are on their way
	}
	due := a.read(p, owed, need.Aside)
	// All that wait, since Fill chooses by what is owed where an author signed several for one place.
	c := need.Fill(a.waits(p, 0, need.Aside), due, step)
	if len(c.Entries) == 0 && !c.Steps && !need.CloseDue && !waited {
		return // it would be empty: its parent may become final without it
	}
	d.body.Ends, d.body.LeftOut = c.Ends, need.Aside
	for _, w := range c.Entries {
		d.body.Entries = append(d.body.Entries, w.ID)
		d.work.Entries = append(d.work.Entries, a.entries[w.ID].Entry)
	}
	if len(c.Entries) == 1 {
		only := place(c.Entries[0])
		d.body.Only = &only
	}
	if c.Steps {
		d.proof.Here, d.work.Steps = notes, []Beacon{a.beacon}
		a.addNotes(d)
	}
	d.work.Aside, d.work.Ends = need.Aside, c.Ends
	d.work.Unclosed = c.Ends == 0 || unclosed(c.Entries, due)
	d.body.Unclosed = d.work.Unclosed
	a.run(d)
}

func (a *Core) run(d *draft) {
	a.draft = d
	a.out = append(a.out, Effect{Run: &d.work})
}

// proposes says whether this seat may still sign a batch: one that joined to go on without the rest signs nothing in a view.
func (a *Core) proposes() bool { return a.signs() && !a.rec.joined() && !a.rec.went() }

// built takes what came of running this seat's own batch.
func (a *Core) built(r Ran) {
	d := a.draft
	if d == nil || d.work.Turn != r.Turn || r.Err != nil || !a.proposes() {
		return
	}
	d.body.Steps, d.body.Notes = r.Steps, r.Notes
	d.proof.Watch = slices.DeleteFunc(d.proof.Watch, func(n Note) bool { return !r.Notes.say(n) })
	a.propose(d, r.Log.Head(), SeatsHash(r.Log.Seats())).came(r.Log)
}

// giveUp proposes a batch that this seat couldn't get through in time, without saying what the log is after it. All
// others refuse that. But it shows which entry it was, and once enough leaders have failed with one entry alone, it is set aside.
// An entry that is too slow for everyone would otherwise never be proposed, and hold up everything behind it for good.
func (a *Core) giveUp() {
	if d := a.draft; d != nil && a.proposes() && a.now-d.at >= a.timer/2 {
		d.body.Steps, d.proof.Watch = d.work.Steps, nil
		n := a.propose(d, Head{}, SeatsHash(a.seats))
		n.status, n.why = invalid, errUnfinished
	}
}

var errUnfinished = errors.New("its leader didn't get through it")

// propose signs a batch and sends it.
func (a *Core) propose(d *draft, h Head, next ID) *node {
	a.draft = nil
	b := &Batch{Body: d.body, Proof: d.proof, Header: Header{V: 1, EpochName: a.c.Epoch, View: d.view, Parent: d.parent.id, Seats: SeatsHash(a.seats),
		NextSeats: next, Body: hashOf("body", d.body), Proof: hashOf("proof", d.proof), Head: h}}
	b.Sig = a.c.Sign(a.key, b.Header.Statement())
	n := &node{id: b.Header.ID(), view: d.view, batch: b, entries: d.work.Entries, parent: d.parent, whole: true, wholeAt: a.now}
	a.nodes[n.id] = n
	a.turn(d.view).led = append(a.turn(d.view).led, n.id)
	a.rec.Led[d.view] = n.id
	a.rec.Number++
	a.save() // first, since a batch of its own that its record lacks would mean that the record is old
	a.keep(n)
	a.send("", Message{Batches: []Batch{*b}})
	return n
}

func (a *Core) newestStep(b *Batch) *Beacon {
	if len(b.Body.Steps) == 0 {
		return nil
	}
	return &b.Body.Steps[len(b.Body.Steps)-1]
}

// keep puts a batch on the disk. Who votes for one can't skip its view, so if all stop at once, the batch has to be
// somewhere when they come back.
func (a *Core) keep(n *node) {
	if _, ok := a.saved[n.id]; ok {
		return
	}
	data, err := json.Marshal(Full{*n.batch, n.entries})
	if err != nil {
		panic(err)
	}
	a.saved[n.id] = n.view
	a.out = append(a.out, Effect{Save: batchFile + n.id.String(), Data: data})
}

// note says that this seat is awake and won't skip for a while, when a step is due.
func (a *Core) note() {
	p, known := a.tip()
	if !known || p.closed || !a.stepDue(p) || a.ranOut() || a.late() {
		return
	}
	if _, voted := a.rec.at(Vote, a.view); voted {
		return
	}
	if need := a.after(p); need.Limits.Alone && (need.CloseDue || len(a.waiting(p, 0, need.Aside)) > 0) {
		return // the next batch is too small for a step, and a promise would only make its turn longer
	}
	if had, ok := a.rec.at(Here, a.view); ok && had.Round+noteEvery > a.beacon.Round {
		return
	}
	if a.sign(Signed{Kind: Here, View: a.view, Round: a.beacon.Round}) {
		s, _ := a.rec.at(Here, a.view)
		a.send("", Message{Signed: []Signed{s}})
	}
}

// tried are the batches that a skipped turn refused.
func (a *Core) tried(f Failed) (out []Tried) {
	for _, id := range refused(f.Skips, a.f) {
		if n := a.nodes[id]; n != nil && n.batch != nil {
			out = append(out, Tried{n.batch.Header, n.batch.Body})
			continue
		}
		for _, t := range a.fails[f.file()].Tried { // from before this program started again
			if t.Header.ID() == id {
				out = append(out, t)
			}
		}
	}
	return out
}

// after is what the order asks of a batch after p now.
func (a *Core) after(p *node) order.Need {
	proof := Proof{Before: a.given()}
	for v := p.view + 1; v < a.view; v++ {
		proof.Skips = append(proof.Skips, list(a.turn(v).skips))
	}
	turns, _ := a.failed(p, proof)
	need, _ := a.need(p, turns)
	return need
}

// bound says whether this seat promised not to skip yet.
func (a *Core) bound() bool {
	s, ok := a.rec.at(Here, a.view)
	return ok && a.round() <= s.Round+promised(a.f) && !a.freed(a.view)
}

// freed says whether a view's leader ended the promises itself. The notes are there so that a step which the leader has
// made gets its votes. Nobody can vote for a batch without a head. With a real one beside it a draw could be made again,
// but the two prove that the leader is dishonest.
func (a *Core) freed(view uint64) bool {
	return slices.ContainsFunc(a.turn(view).led, func(id ID) bool {
		n := a.nodes[id]
		return n != nil && n.batch.Header.Head.unfinished()
	})
}

// ranOut says whether the view has taken too long. While no quorum answers, seats wait much longer.
func (a *Core) ranOut() bool {
	there := 1
	for i, s := range a.seats {
		if i != a.me && a.watch.there(a.now, s.Person) {
			there++
		}
	}
	if there < a.q {
		return a.now-a.since >= max(aloneTimer, a.timer)
	}
	return a.now-a.since >= a.timer
}

// fresh says whether a batch's step is new enough to vote for. Each vote that others gave allows more, so that once an
// honest seat has voted in time, all others that are awake do.
func (a *Core) fresh(n *node) bool {
	s := a.newestStep(n.batch)
	if s == nil {
		return true
	}
	others := a.others(n)
	return others > a.f || !a.late() && s.Round+uint64(stepFresh+stepFreshPer*others) >= a.round()
}

// others is how many others voted for a batch.
func (a *Core) others(n *node) (count int) {
	for i := range a.turn(n.view).votes[n.id] {
		if i != a.me {
			count++
		}
	}
	return count
}

// vote votes for the first valid batch of the view.
func (a *Core) vote() {
	for _, id := range a.turn(a.view).led {
		n := a.nodes[id]
		if n == nil || n.status != valid || !a.fresh(n) || a.objects(n) {
			continue
		}
		s := a.listing(Signed{Kind: Vote, View: a.view, Batch: id}, n)
		if !a.signs() || !a.rec.allows(s) {
			return
		}
		a.keep(n)
		a.sign(s)
		a.send("", Message{Batches: []Batch{*n.batch}, Signed: list(a.turn(a.view).votes[id])})
		return
	}
}

// skip gives the view up when its time is over, or when what came is no good. Who voted does so only once the batch can't
// get its votes any more.
func (a *Core) skip() {
	if !a.signs() || a.bound() {
		return
	}
	saw, batch := Nothing, ID{}
	if v, voted := a.rec.at(Vote, a.view); voted {
		if !a.released(v.Batch) {
			return
		}
	} else {
		at := false
		if saw, batch, at = a.saw(); !at && !a.ranOut() {
			return
		}
	}
	tip, _ := a.tip()
	if a.sign(a.listing(Signed{Kind: Skip, View: a.view, Saw: saw, Batch: batch}, tip)) {
		a.send("", Message{Signed: list(a.turn(a.view).skips)})
	}
}

// saw is what a seat that hasn't voted says of the view's batch, and whether it may say so before its time is over.
func (a *Core) saw() (saw Saw, batch ID, now bool) {
	for _, id := range a.turn(a.view).led {
		n := a.nodes[id]
		switch {
		case n == nil:
		case n.status == invalid:
			return Invalid, id, true
		case n.status == valid:
			return Late, id, true // its step is too old, or this seat objects to what it does to others' seats
		case n.status == running && n.wholeAt-a.since <= a.timer/2:
			return Slow, id, false
		default:
			return Late, id, false
		}
	}
	return Nothing, ID{}, false
}

// released says whether a seat that voted for a batch may skip its view: when the leader signed two, or more than f seats
// refuse it while no more than f votes for it can be found.
func (a *Core) released(id ID) bool {
	t := a.turn(a.view)
	if len(t.led) > 1 {
		return true
	}
	bad, late := 0, 0
	for _, s := range t.skips {
		if s.Batch == id && s.Saw == Invalid {
			bad++
		} else if s.Batch == id && s.Saw != Nothing {
			late++
		}
	}
	if bad > a.f {
		return true
	}
	if late <= a.f || len(t.votes[id]) > a.f {
		return false
	}
	if a.lock == nil || a.now-a.lock.made >= 3*askAgain {
		a.lock = a.newQuestion()
	} else if a.now-a.lock.at >= askAgain { // the same one, since an answer may take longer than that
		a.ask(a.lock)
	}
	return len(a.lock.got)+1 >= a.q
}
