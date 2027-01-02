package agree

import (
	"bytes"
	"errors"
	"slices"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/order"
)

// backHeld is how long a seat has held enough notes that someone is back when it refuses a batch that leaves that out.
const backHeld = 5 * time.Second

// watching asks who is there, and says what it noticed.
func (a *Core) watching() {
	if a.c.Me == "" {
		return
	}
	a.watch.see(a.now, a.spots)
	for _, e := range a.watch.due(a.now, a.spots, a.at()) {
		a.send(e.To, *e.Send)
	}
	a.watch.forget(a.round())
	if a.signs() && !a.rec.joined() && a.beacon.Round > 0 {
		sign := func(n Note) Note {
			n.Seat = a.c.Me
			n.Sig = a.c.Sign(a.key, n.statement(a.c.Epoch.Swarm))
			return n
		}
		if notes := a.watch.notice(a.now, a.beacon.Round, a.spots, a.final.log.DropAfter(), sign); notes != nil {
			for _, n := range notes {
				a.watch.keep(n)
			}
			a.send("", Message{Notes: notes})
		}
	}
	held := a.noted(a.final, a.round())
	for _, s := range a.spots {
		if !slices.Contains(held.Back, s.Person) {
			delete(a.watch.owed, s.Person)
		} else if _, ok := a.watch.owed[s.Person]; !ok {
			a.watch.owed[s.Person] = a.now
		}
	}
}

func (a *Core) at() At { return At{a.c.Epoch, a.final.view, a.view} }

// pinged answers whoever asks whether this program runs. Only an answer with its seat key offers to take a seat.
func (a *Core) pinged(from string, p Ping) {
	a.behind(from, p.At)
	if a.c.Me == "" {
		return
	}
	pong := Pong{Nonce: p.Nonce, To: from, Person: a.c.Me, At: a.at()}
	if i := slices.IndexFunc(a.spots, func(s Spot) bool { return s.Person == a.c.Me }); i >= 0 && a.holds(a.spots[i].Key) && (a.spots[i].Seated || a.c.Wants()) {
		s := a.spots[i]
		pong.Key = s.Key
		if h := a.final.log.Head(); !s.Seated && s.ReadyDue > 0 && h.Size >= s.ReadyDue {
			r := Ready{Size: h.Size, Root: h.Root}
			r.Sig = a.c.Sign(s.Key, r.statement(a.c.Epoch.Swarm))
			pong.Ready = &r
		}
	}
	w := a.work()
	pong.Worked, pong.Mine = w.in, w.mine
	pong.Sig = a.c.Answer(pong.statement(a.c.Epoch.Swarm))
	a.send(from, Message{Pong: &pong})
}

// holds says whether this computer can sign with a seat key, now or once it has asked what it signed.
func (a *Core) holds(key []byte) bool {
	if len(key) == 0 {
		return false
	}
	if rec, _ := a.c.Kept(key); rec == nil {
		return false
	}
	return a.retired == "" || !bytes.Equal(key, a.seats[a.me].Key)
}

// work is this seat's newest work.
func (a *Core) work() worked {
	if a.me >= 0 {
		if w := (worked{a.c.Epoch, newest(a.top[a.me])}); len(w.mine) > 0 {
			return w
		}
	}
	return a.worked
}

// hear keeps the notes of others that it can check.
func (a *Core) hear(notes []Note) {
	for _, n := range notes {
		i, ok := a.seat[n.Seat]
		known := slices.ContainsFunc(a.spots, func(s Spot) bool { return s.Person == n.About })
		if had, have := a.watch.notes[matter{n.About, n.What}][n.Seat]; have && had.Round >= n.Round {
			continue
		}
		if ok && known && n.wellFormed() && near(n.Round, a.round()) && a.verify(a.panel, i, n.statement(a.c.Epoch.Swarm), n.Sig) {
			a.watch.keep(n)
		}
	}
}

// noted is what the notes that this seat holds come to, in a batch after n with a step to round, without what it knows to
// be wrong.
func (a *Core) noted(n *node, round uint64) Notes {
	out := add(a.watch.held(round), round, n.log.Spots(), n.log.DropAfter(), a.f, a.q)
	out.Silent = slices.DeleteFunc(out.Silent, func(p string) bool { return a.watch.answers(a.now, p, false) })
	out.Idle = slices.DeleteFunc(out.Idle, a.works)
	out.KeyGone = slices.DeleteFunc(out.KeyGone, func(p string) bool { return a.watch.answers(a.now, p, true) })
	return out
}

// works says whether someone whom others call idle has shown this seat work since.
func (a *Core) works(person string) bool {
	p := a.watch.people[person]
	return person == a.c.Me || p != nil && p.idle == 0 && p.worked != Turn{}
}

// changeDue says whether the notes, with an entry where one is needed, change a seat in the next batch with a step.
func (a *Core) changeDue(n *node) bool {
	notes := a.noted(n, a.round())
	if notes.empty() {
		return false
	}
	if n.log.Count(notes, a.round()).moves() {
		return true
	}
	return len(notes.KeyGone) > 0 && slices.ContainsFunc(a.waiting(n, 0, nil), func(w order.Waiting) bool { return slices.Contains(notes.KeyGone, w.Seat) })
}

// due is who has to come back in a batch, by the lists of its certificates.
func (a *Core) due(b *Batch, p *node) Notes {
	if len(b.Body.Steps) == 0 {
		return Notes{}
	}
	return a.returns(b.Proof, p, b.Body.Steps[len(b.Body.Steps)-1].Round)
}

func (a *Core) returns(proof Proof, p *node, round uint64) Notes {
	certs, by := a.certs(proof, p.id)
	fs := make([]int, len(by))
	for i := range by {
		fs[i] = by[i].f
	}
	return returns(certs, fs, round, p.log.Spots())
}

// addNotes puts into a draft with a step what the notes say of the seats, and who has to come back.
func (a *Core) addNotes(d *draft) {
	round := d.work.Steps[0].Round
	d.work.Due = a.returns(d.proof, d.parent, round)
	d.work.Notes = a.noted(d.parent, round)
	d.work.Notes.Back = union(d.work.Notes.Back, d.work.Due.Back)
	d.work.Notes.Ready = union(d.work.Notes.Ready, d.work.Due.Ready)
	d.proof.Watch = slices.DeleteFunc(a.watch.held(round), func(n Note) bool { _, ok := a.seat[n.Seat]; return !ok })
}

// say says whether a note is about something that these say.
func (n Notes) say(x Note) bool {
	return slices.Contains(map[What][]string{IsSilent: n.Silent, IsIdle: n.Idle, KeySilent: n.KeyGone, IsBack: n.Back}[x.What], x.About)
}

// checkNotes refuses a batch that says more of the seats than its notes and lists bear out.
func (a *Core) checkNotes(b *Batch, p *node) error {
	signed := map[matter]map[string]bool{}
	for _, n := range b.Proof.Watch {
		i, ok := a.seat[n.Seat]
		m := matter{n.About, n.What}
		if !ok || !n.wellFormed() || signed[m][n.Seat] || !b.Body.Notes.say(n) || !a.verify(a.panel, i, n.statement(a.c.Epoch.Swarm), n.Sig) {
			return errors.New("it brings a note that is wrong or that it doesn't use")
		}
		if signed[m] == nil {
			signed[m] = map[string]bool{}
		}
		signed[m][n.Seat] = true
	}
	round := b.Body.Steps[len(b.Body.Steps)-1].Round
	may := add(b.Proof.Watch, round, p.log.Spots(), p.log.DropAfter(), a.f, a.q)
	due, says := a.due(b, p), b.Body.Notes
	if !within(says.Silent, may.Silent) || !within(says.Idle, may.Idle) || !within(says.KeyGone, may.KeyGone) ||
		!within(says.Back, union(may.Back, due.Back)) || !within(says.Ready, union(may.Ready, due.Ready)) {
		return errors.New("it says something of a seat that its notes don't bear out")
	}
	return nil
}

// objects says whether this seat knows better than the notes of a valid batch: it puts out someone who answers, or changes
// the seats and leaves out someone who is back. That only holds a vote back, so it can't split anything. Once more than f
// others voted it gives in: they can't skip any more, and the view would never end.
func (a *Core) objects(n *node) bool {
	if a.others(n) > a.f {
		return false
	}
	says := n.batch.Body.Notes
	if slices.ContainsFunc(says.Silent, func(p string) bool { return a.watch.answers(a.now, p, false) }) || slices.ContainsFunc(says.Idle, a.works) ||
		slices.ContainsFunc(says.KeyGone, func(p string) bool { return a.watch.answers(a.now, p, true) }) {
		return true
	}
	if len(n.batch.Body.Steps) == 0 || !n.ends || n.parent == nil || slices.EqualFunc(n.log.Seats(), n.parent.log.Seats(), func(x, y Seat) bool { return x.Person == y.Person }) {
		return false
	}
	round := n.log.Head().Round
	held := a.noted(n.parent, round)
	for _, p := range n.parent.log.Count(Notes{Back: held.Back, Ready: held.Ready}, round).Back {
		since, ok := a.watch.owed[p]
		if ok && a.now-since >= backHeld && !slices.ContainsFunc(n.log.Seats(), func(s Seat) bool { return s.Person == p }) {
			return true
		}
	}
	return false
}
