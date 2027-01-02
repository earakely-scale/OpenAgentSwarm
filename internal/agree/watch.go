package agree

import (
	"bytes"
	"crypto/ed25519"
	"io"
	"maps"
	"slices"
	"time"
)

const (
	pingFast   = 10 * time.Second // someone who may soon get a seat, or lose a key
	aRound     = 3 * time.Second
	aMinute    = 20 // rounds
	notesApart = 20 // rounds between a note and the step it is for
	notesAgain = 10 // rounds
	idleAfter  = 3  // batches
)

// Watch is what one computer has noticed of the others' programs. Each judges only by what the others show it themselves:
// a dishonest leader can leave anyone's signature out of a certificate.
type Watch struct {
	swarm, me string
	sign      func(statement []byte) []byte // with the machine key
	verify    func(key ed25519.PublicKey, statement, sig []byte) bool
	rand      io.Reader
	people    map[string]*watched
	notes     map[matter]map[string]Note // by signer
	said      map[matter]Note            // its own
	owed      map[string]time.Duration   // since when it holds enough notes that someone is back
	hurry     bool                       // it has to know soon who is silent
	away      map[string]bool            // who went on in another log
}

// matter is what notes are about.
type matter struct {
	about string
	what  What
}

// watched is someone else's program. All times are this computer's.
type watched struct {
	machine, key ed25519.PublicKey
	asked        time.Duration
	nonces       []ID
	heard        time.Duration // its newest answer, or when this computer began to ask it
	up           time.Duration // since when it has answered without a break; negative if it hasn't yet
	keyHeard     time.Duration // the same two for a machine that holds its present seat key
	keyUp        time.Duration
	useful       time.Duration // when it last showed a signature of its seat, or this computer began to ask it
	seated       bool
	worked       Turn
	first        Turn // the first batch without any work of its own, when it became final, and how many since
	from         time.Duration
	idle         int
	ready        int64
}

func newWatch(c Config) *Watch {
	return &Watch{swarm: c.Epoch.Swarm, me: c.Me, sign: c.Answer, verify: c.Verify, rand: c.Rand, people: map[string]*watched{},
		notes: map[matter]map[string]Note{}, said: map[matter]Note{}, owed: map[string]time.Duration{}, away: map[string]bool{}}
}

// parts notices that someone signs in another log.
func (w *Watch) parts(person string) { w.away[person] = true }

func (t Turn) before(u Turn) bool { return t.Epoch < u.Epoch || t.Epoch == u.Epoch && t.View < u.View }

// see takes in who has a place now.
func (w *Watch) see(now time.Duration, spots []Spot) {
	here := map[string]bool{}
	for _, s := range spots {
		if s.Person == w.me {
			continue
		}
		here[s.Person] = true
		p := w.people[s.Person]
		if p == nil || !bytes.Equal(p.machine, s.Machine) {
			p = &watched{machine: s.Machine, heard: now, useful: now, up: -1}
			w.people[s.Person] = p
		}
		if !bytes.Equal(p.key, s.Key) || len(s.Key) == 0 {
			p.key, p.keyHeard, p.keyUp, p.ready = s.Key, now, -1, 0
			p.forgive()
		}
		if !s.Seated {
			p.forgive()
			if p.seated {
				p.keyUp = -1 // the minute for which it has to answer starts when it lost the seat
			}
		}
		p.seated = s.Seated
	}
	maps.DeleteFunc(w.people, func(name string, _ *watched) bool { return !here[name] })
}

func (p *watched) forgive() { p.idle, p.first, p.from = 0, Turn{}, 0 }

// due says whom to ask now: everyone once a minute, and more often who may soon get a seat or lose a key.
func (w *Watch) due(now time.Duration, spots []Spot, at At) (out []Effect) {
	for _, s := range spots {
		p := w.people[s.Person]
		if p == nil {
			continue
		}
		every := pingEvery
		if p.up >= 0 && !s.Seated || now-p.keyHeard >= pingEvery && now-p.keyHeard < 3*pingEvery || w.hurry && s.Seated {
			every = pingFast
		}
		if p.nonces != nil && now-p.asked < every {
			continue
		}
		var nonce ID
		if _, err := io.ReadFull(w.rand, nonce[:]); err != nil {
			panic(err)
		}
		p.asked, p.nonces = now, append(p.nonces, nonce)
		if len(p.nonces) > 3 {
			p.nonces = p.nonces[1:]
		}
		out = append(out, Effect{Send: &Message{Ping: &Ping{Nonce: nonce, At: at}}, To: s.Person})
	}
	return out
}

// answered takes an answer, and says whether it is one. at is the epoch this computer is in, and root is its own log's. Who
// went on in another log doesn't answer in this one until they are where it is.
func (w *Watch) answered(now time.Duration, a Pong, at EpochName, root func(int64) (ID, bool)) bool {
	p := w.people[a.Person]
	if p == nil || a.To != w.me {
		return false
	}
	i := slices.Index(p.nonces, a.Nonce)
	if i < 0 || !signedBy(w.verify, p.machine, a.statement(w.swarm), a.Sig) {
		return false
	}
	p.nonces = slices.Delete(p.nonces, i, i+1)
	if p.nonces == nil {
		p.nonces = []ID{}
	}
	if w.away[a.Person] {
		if a.At.Epoch != at {
			return true
		}
		delete(w.away, a.Person)
	}
	if p.up < 0 || now-p.heard > heardWithin {
		p.up = now
	}
	p.heard = now
	if len(p.key) == 0 || !bytes.Equal(a.Key, p.key) {
		if !p.seated {
			p.keyUp = -1 // it wants no seat
		}
		return true
	}
	if p.keyUp < 0 || now-p.keyHeard > heardWithin {
		p.keyUp = now
	}
	p.keyHeard = now
	for _, s := range a.Mine {
		if t := (Turn{a.Worked.Number, s.View}); s.Seat == a.Person && s.Kind != Here && s.wellFormed() && w.verify(p.key, s.Statement(a.Worked), s.Sig) {
			if p.worked.before(t) {
				p.worked = t
			}
		}
	}
	if p.idle > 0 && !p.worked.before(p.first) {
		p.forgive()
	}
	if r := a.Ready; r != nil && r.Size > p.ready {
		if had, ok := root(r.Size); ok && had == r.Root && w.verify(p.key, r.statement(w.swarm), r.Sig) {
			p.ready = r.Size
		}
	}
	return true
}

// final counts a batch that became final against everyone with a seat who has shown no work on it or later.
func (w *Watch) final(now time.Duration, t Turn, seats []Seat) {
	for _, s := range seats {
		if p := w.people[s.Person]; p != nil && p.worked.before(t) {
			if p.idle == 0 {
				p.first, p.from = t, now
			}
			p.idle++
		}
	}
}

// answers says whether someone has answered within the last minute, with the present seat key if that is asked.
func (w *Watch) answers(now time.Duration, person string, key bool) bool {
	p := w.people[person]
	if p == nil {
		return person == w.me
	}
	if key {
		return p.keyUp >= 0 && now-p.keyHeard <= pingEvery
	}
	return p.up >= 0 && now-p.heard <= pingEvery
}

// there says whether someone's program runs, as far as this computer knows.
func (w *Watch) there(now time.Duration, person string) bool {
	p := w.people[person]
	return p != nil && p.up >= 0 && now-p.heard < heardWithin
}

// signer says whether someone has answered lately with the present seat key.
func (w *Watch) signer(now time.Duration, person string, within time.Duration) bool {
	p := w.people[person]
	return p != nil && p.keyUp >= 0 && now-p.keyHeard <= within
}

// gone says whether someone's machine has answered for a minute, and nothing with the present seat key.
func (w *Watch) gone(now time.Duration, person string) bool {
	p := w.people[person]
	return p != nil && p.up >= 0 && now-p.heard <= hearNow && now-p.up >= pingEvery && (p.keyUp < 0 || now-p.keyHeard >= pingEvery)
}

// silent is for how long someone hasn't answered.
func (w *Watch) silent(now time.Duration, person string) time.Duration {
	if p := w.people[person]; p != nil {
		return now - p.heard
	}
	return 0
}

// did notices a signature of someone's seat that is new here.
func (w *Watch) did(now time.Duration, person string) {
	if p := w.people[person]; p != nil {
		p.useful = now
	}
}

// useless says whether someone has given nothing for so long, or nothing but answers.
func (w *Watch) useless(now time.Duration, person string, long time.Duration) bool {
	p := w.people[person]
	return p == nil || now-p.heard >= long || now-p.useful >= long
}

func rounds(d time.Duration) uint64 { return uint64(max(d, 0) / aRound) }

// idles is for how many rounds someone has answered and done none of its seat's work, if that is so.
func (w *Watch) idles(now time.Duration, person string) (uint64, bool) {
	p := w.people[person]
	if p == nil || p.idle < idleAfter || !w.there(now, person) {
		return 0, false
	}
	return rounds(now - max(p.from, p.up)), true
}

// back says whether someone without a seat has answered for a minute, and is ready if it has to be.
func (w *Watch) back(now time.Duration, s Spot) bool {
	p := w.people[s.Person]
	return p != nil && !s.Seated && s.May && p.keyUp >= 0 && now-p.keyHeard <= pingEvery && now-p.keyUp >= aMinute*aRound && p.ready >= s.ReadyDue
}

// notice is what this seat has to say about the others' programs now. Notes that still hold are signed again in time for
// the next step.
func (w *Watch) notice(now time.Duration, round uint64, spots []Spot, drop uint64, sign func(Note) Note) (out []Note) {
	say := func(s Spot, what What, watched uint64) {
		m := matter{s.Person, what}
		if had, ok := w.said[m]; ok && had.Round+notesAgain > round {
			return
		}
		n := Note{About: s.Person, What: what, Watched: watched, Round: round}
		if what == IsBack && s.ReadyDue > 0 {
			n.Ready = w.people[s.Person].ready
		}
		if what == KeySilent {
			n.Key = s.Key
		}
		n = sign(n)
		w.said[m] = n
		out = append(out, n)
	}
	for _, s := range spots {
		p := w.people[s.Person]
		if p == nil {
			continue
		}
		if silent := rounds(now - p.heard); s.Seated && silent >= drop {
			say(s, IsSilent, silent)
		}
		if idle, ok := w.idles(now, s.Person); ok && s.Seated && idle >= drop {
			say(s, IsIdle, idle)
		}
		if gone := rounds(now - p.keyHeard); gone > aMinute && (s.Seated || w.answers(now, s.Person, false)) {
			say(s, KeySilent, gone)
		}
		if w.back(now, s) {
			say(s, IsBack, 0)
		}
	}
	return out
}

// keep holds on to a note that someone with a seat signed.
func (w *Watch) keep(n Note) (fresh bool) {
	m := matter{n.About, n.What}
	if had, ok := w.notes[m][n.Seat]; ok && had.Round >= n.Round {
		return false
	}
	if w.notes[m] == nil {
		w.notes[m] = map[string]Note{}
	}
	w.notes[m][n.Seat] = n
	return true
}

// forget drops notes that are too old for any step.
func (w *Watch) forget(round uint64) {
	for m, by := range w.notes {
		maps.DeleteFunc(by, func(_ string, n Note) bool { return n.Round+2*notesApart < round })
		if len(by) == 0 {
			delete(w.notes, m)
		}
	}
}

// held are the notes that may count for a step to round, in one order.
func (w *Watch) held(round uint64) (out []Note) {
	for _, by := range w.notes {
		for _, n := range by {
			if near(n.Round, round) {
				out = append(out, n)
			}
		}
	}
	slices.SortFunc(out, func(a, b Note) int {
		return slices.Compare([]string{a.About, string(a.What), a.Seat}, []string{b.About, string(b.What), b.Seat})
	})
	return out
}

// near says whether a note is fresh against a step. Notes from different times can't be added up.
func near(note, step uint64) bool { return note+notesApart >= step && step+notesApart >= note }

// wellFormed says whether a note has the fields of its kind and no others.
func (n Note) wellFormed() bool {
	switch n.What {
	case IsSilent, IsIdle:
		return n.Watched > 0 && n.Ready == 0 && len(n.Key) == 0
	case KeySilent:
		return n.Watched > 0 && n.Ready == 0
	case IsBack:
		return n.Watched == 0 && n.Ready >= 0 && len(n.Key) == 0
	}
	return false
}

// add is what notes by different seats come to, for a step to round on a log with these places: who goes needs a quorum of
// them, and who comes back f+1.
func add(notes []Note, round uint64, spots []Spot, drop uint64, f, q int) (out Notes) {
	for _, s := range spots { // ascending
		by := map[What]map[string]bool{}
		for _, n := range notes {
			ok := n.About == s.Person && near(n.Round, round)
			switch n.What {
			case IsSilent, IsIdle:
				ok = ok && n.Watched >= drop
			case KeySilent:
				ok = ok && n.Watched >= aMinute && bytes.Equal(n.Key, s.Key) // and not of the one before, or one loss could replace two
			case IsBack:
				ok = ok && n.Ready >= s.ReadyDue
			}
			if ok {
				if by[n.What] == nil {
					by[n.What] = map[string]bool{}
				}
				by[n.What][n.Seat] = true
			}
		}
		switch {
		case s.Seated && len(by[IsSilent]) >= q:
			out.Silent = append(out.Silent, s.Person)
		case s.Seated && len(by[IsIdle]) >= q:
			out.Idle = append(out.Idle, s.Person)
		case !s.Seated && len(by[IsBack]) >= f+1:
			out.Back = append(out.Back, s.Person)
			if s.ReadyDue > 0 {
				out.Ready = append(out.Ready, s.Person)
			}
		}
		if len(by[KeySilent]) >= q {
			out.KeyGone = append(out.KeyGone, s.Person)
		}
	}
	return out
}

// returns is who has to come back in a batch with a step to round: whom f+1 lists of one certificate name that are as
// fresh as notes have to be. fs is each certificate's f.
func returns(certs [][]Signed, fs []int, round uint64, spots []Spot) (out Notes) {
	for _, s := range spots {
		for i, c := range certs {
			n := 0
			for _, x := range c {
				if near(x.At, round) && slices.ContainsFunc(x.Back, func(r Return) bool { return r.Person == s.Person && r.Ready >= s.ReadyDue }) {
					n++
				}
			}
			if n > fs[i] && !s.Seated {
				out.Back = append(out.Back, s.Person)
				if s.ReadyDue > 0 {
					out.Ready = append(out.Ready, s.Person)
				}
				break
			}
		}
	}
	return out
}

func union(a, b []string) []string {
	out := slices.Concat(a, b)
	slices.Sort(out)
	return slices.Compact(out)
}

// within says whether every name in a is in b.
func within(a, b []string) bool {
	return !slices.ContainsFunc(a, func(x string) bool { return !slices.Contains(b, x) })
}
