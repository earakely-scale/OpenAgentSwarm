package agree

import (
	"bytes"
	"crypto/ed25519"
	"maps"
	"slices"
)

// A seat that lost its record signs with a new key, which the log names once a batch is final. Where too few of the seats
// still have their records to go on without the rest, no batch will be. But if everyone is there, they go on together: those
// who lost their records join with the new key and the entry that names it, everyone signs, and the start carries those
// entries. Nobody need wait, since no one is missing who could go on without them. A new key signed nothing before, and what
// its seat forgot, the others know: whatever was final has more than half of the seats' signatures, and someone with a whole
// record among them, who signs for nothing else. A single seat has no others, so it asks whoever it reaches first.

// keyring is the new keys that seats joined with, oldest first.
type keyring map[int][]renewal

type renewal struct {
	key  ed25519.PublicKey
	join Signed
}

const maxRenewals = 4 // that are kept of one seat

// renews keeps the new key that a seat joins with, if its machine named it in an entry that this log would take.
func (k keyring) renews(verify func(key ed25519.PublicKey, statement, sig []byte) bool, l Log, of panel, seat int, s Signed) {
	if slices.ContainsFunc(k[seat], func(r renewal) bool { return r.join.Batch == s.Batch }) {
		return
	}
	who, key, err := l.NewKey(*s.New)
	if err != nil || who != s.Seat || !verify(key, s.Statement(of.epoch), s.Sig) {
		return
	}
	s.by = string(key)
	k[seat] = append(k[seat], renewal{key, s})
	k[seat] = k[seat][max(0, len(k[seat])-maxRenewals):]
}

// signer is the key that signed s: "" for the one its seat began the epoch with.
func (k keyring) signer(verify func(key ed25519.PublicKey, statement, sig []byte) bool, of panel, seat int, s Signed) (by string, ok bool) {
	text := s.Statement(of.epoch)
	if s.New == nil && len(of.seats[seat].Key) > 0 && verify(of.seats[seat].Key, text, s.Sig) {
		return "", true
	}
	for _, r := range k[seat] {
		if (s.Attempt > 0 || s.New != nil && r.join.Batch == s.Batch) && verify(r.key, text, s.Sig) {
			return string(r.key), true
		}
	}
	return "", false
}

// rank orders a seat's keys by when they were heard of.
func (k keyring) rank(seat int, by string) int {
	return 1 + slices.IndexFunc(k[seat], func(r renewal) bool { return string(r.key) == by })
}

// proof is signatures with the joins that show whose the new keys among them are.
func (k keyring) proof(by map[int]Signed) []Signed {
	out := list(by)
	for _, seat := range slices.Sorted(maps.Keys(by)) {
		if at := k.rank(seat, by[seat].by); at > 0 {
			out = append(out, k[seat][at-1].join)
		}
	}
	return out
}

// enough says whether signatures about going on are as many as it takes: more than half of the seats with the keys that the
// epoch began with, or everyone, with whatever key. A start that leaves nobody out takes everyone.
func (p panel) enough(o Onward, by map[int]Signed) bool {
	whole := 0
	for _, s := range by {
		if s.by == "" {
			whole++
		}
	}
	return len(by) == p.n || !o.All && whole >= p.more()
}

func (a *Core) renews(seat int, s Signed) {
	a.on.news.renews(a.c.Verify, a.final.log, a.panel, seat, s)
}

func (a *Core) signer(seat int, s Signed) (string, bool) {
	return a.on.news.signer(a.c.Verify, a.panel, seat, s)
}

func (a *Core) rank(seat int, by string) int { return a.on.news.rank(seat, by) }

func (a *Core) proof(by map[int]Signed) []Signed { return a.on.news.proof(by) }

// renew has a seat that lost its record join with a new key, once its machine has made one and named it in an entry.
func (a *Core) renew() {
	if a.me < 0 || a.retired == "" || a.renewed() || a.start != nil || a.split {
		return
	}
	for _, r := range slices.Backward(a.on.news[a.me]) { // it joined before it stopped
		if a.become(r.key) {
			if !a.rec.joined() {
				a.retire("it joined with a key whose record doesn't say so")
			}
			return
		}
	}
	if a.n == 1 && !a.askedAround() {
		return
	}
	whole := 0
	for i, s := range a.seats {
		switch {
		case i == a.me:
		case a.watch.signer(a.now, s.Person, hearNow):
			whole++
		case !a.watch.answers(a.now, s.Person, false):
			return
		}
	}
	if whole >= a.more() {
		return // they go on without it, or take its new key into the log
	}
	for _, w := range a.waits(a.final, 0, nil) { // of two for one place as well: the record of the first may be gone too
		if w.Seat != a.c.Me && a.n > 1 { // the only seat may also have a key that its person names
			continue
		}
		e := a.entries[w.ID].Entry
		if who, key, err := a.final.log.NewKey(e); err == nil && who == a.c.Me && a.become(key) {
			s := Signed{Kind: Joins, Batch: e.hash(), New: &e, Seat: a.c.Me, by: string(key)}
			a.on.news[a.me] = append(a.on.news[a.me], renewal{key, s})
			a.sign(s)
			j, _ := a.rec.at(Joins, 0)
			a.on.news[a.me][len(a.on.news[a.me])-1].join = j
			a.on.joined = a.now
			a.share(true)
			return
		}
	}
}

// become has this seat sign with a new key from now on, if its computer has the record of that.
func (a *Core) become(key ed25519.PublicKey) bool {
	data, raised := a.c.Kept(key)
	if slices.ContainsFunc(a.dropped, func(k ed25519.PublicKey) bool { return bytes.Equal(k, key) }) {
		return false
	}
	rec, err := loadRecord(a.c.Epoch, map[string][]byte{recordFile: data}, raised)
	if err != nil {
		return false
	}
	a.key, a.rec = key, rec
	for _, s := range a.ofMine() {
		if s.by == a.by() && !a.rec.knows(s) { // it was shown this before it knew whose key that is
			a.retire("someone holds a signature of this seat's new key that its record doesn't have")
			return false
		}
	}
	a.take(rec.Signed)
	return true
}

// ofMine is what this seat holds of itself: its newest signatures, and all about going on.
func (a *Core) ofMine() []Signed {
	out := newest(a.top[a.me])
	for _, at := range slices.Sorted(maps.Keys(a.on.tries)) {
		out = append(out, a.on.tries[at].of(a.me)...)
	}
	return out
}

// everyone says whether all who have a seat are there, while too few of them still have their records to go on without the
// rest. Nothing may answer any more with a key that was lost.
func (a *Core) everyone() bool {
	whole := 0
	for i, s := range a.seats {
		switch {
		case i == a.me && a.renewed():
		case i == a.me || a.watch.signer(a.now, s.Person, hearNow):
			whole++
		case len(a.on.news[i]) == 0 || !a.watch.gone(a.now, s.Person):
			return false
		}
	}
	return whole < a.more()
}

// together is the start after n that leaves nobody out.
func (a *Core) together(n *node) (o Onward, ok bool) {
	o = Onward{EpochName: a.c.Epoch, Batch: n.id, Head: n.log.Head(), All: true}
	all := a.among(n, persons(a.seats))
	for i, s := range a.seats {
		at := slices.IndexFunc(all, func(x Seat) bool { return x.Person == s.Person })
		if at < 0 || i == a.me && !a.renewed() || i != a.me && a.watch.signer(a.now, s.Person, hearNow) {
			continue
		}
		news := a.on.news[i]
		r := news[len(news)-1]
		if i == a.me {
			r = news[a.rank(i, a.by())-1]
		}
		if !bytes.Equal(all[at].Key, r.key) { // or else the batch named it already
			o.Keys = append(o.Keys, *r.join.New)
		}
	}
	l, err := n.log.GoOn(Onward{Seats: all, Keys: o.Keys})
	if err != nil {
		return o, false
	}
	o.Seats = l.Seats()
	return o, true
}

// joint is the log after n as the next epoch has it with everyone, if the start says what is so.
func (a *Core) joint(o Onward, n *node) Log {
	id := o.ID()
	l, seen := a.on.joint[id]
	if !seen {
		var err error
		if l, err = n.log.GoOn(Onward{Seats: a.among(n, persons(a.seats)), Keys: o.Keys}); err != nil || SeatsHash(l.Seats()) != SeatsHash(o.Seats) {
			l = nil
		}
		a.on.joint[id] = l
	}
	return l
}

// renamed says whether a start gives new keys only to those whose present one doesn't answer, and this seat the one it has.
func (a *Core) renamed(o Onward, n *node) bool {
	mine := a.key
	if at := slices.IndexFunc(n.log.Seats(), func(s Seat) bool { return s.Person == a.c.Me }); at >= 0 && !a.renewed() {
		mine = n.log.Seats()[at].Key
	}
	for _, e := range o.Keys {
		if who, _, err := n.log.NewKey(e); err != nil || who != a.c.Me && !a.watch.gone(a.now, who) {
			return false
		}
	}
	at := slices.IndexFunc(o.Seats, func(s Seat) bool { return s.Person == a.c.Me })
	return at < 0 || bytes.Equal(o.Seats[at].Key, mine)
}

func persons(seats []Seat) []string { return Onward{Seats: seats}.People() }
