package agree

import (
	"bytes"
	"crypto/ed25519"
	"maps"
	"slices"
	"time"
)

const (
	maxLater  = 256             // messages of the next epochs that it keeps
	laterEach = 32              // of one sender
	pastAgain = 2 * time.Second // how often it gives one member the end of an old epoch
)

// Computer is what a computer starts from: what it has on its disk. Config is of the newest epoch that it knows, without a
// record, since each seat key has one of its own.
type Computer struct {
	Config
	// Record is a seat key's record and the number beside it, or nil if this computer has no record for it.
	Record func(key ed25519.PublicKey) (record []byte, raised uint64)
	// Past is what became final last in an epoch that is over. For one that this log never had, it is that of the newest
	// epoch before it: others went on from there.
	Past func(EpochName) (*Finality, bool)
}

// Program is what one computer does in a swarm, from epoch to epoch.
type Program struct {
	c     Computer
	core  *Core
	kept  map[string]signing // by seat key, the newest that it said to save
	later []from
	gave  map[string]time.Duration
	split bool
	apart map[ID]bool // the other logs that it has told of
}

// signing is a seat key's record and the number beside it.
type signing struct {
	data   []byte
	raised uint64
}

type from struct {
	who string
	m   Message
}

// NewProgram starts a computer from what is on its disk.
func NewProgram(c Computer) (*Program, []Effect) {
	p := &Program{c: c, gave: map[string]time.Duration{}, apart: map[ID]bool{}, kept: map[string]signing{}}
	p.c.Kept = func(key ed25519.PublicKey) ([]byte, uint64) { s := p.record(key); return s.data, s.raised }
	p.c.Watch, p.c.Asked = newWatch(c.Config), false
	for f := c.Final; f != nil && f.Over(); f = p.c.Final { // it stopped as that epoch ended
		p.c.Config = p.c.Config.Next(f)
		p.c.Config.Disk = c.Disk // what it saved in the next one is there too
	}
	p.enter(p.c.Config)
	return p, p.settle(nil)
}

func (p *Program) record(key ed25519.PublicKey) signing {
	if s, ok := p.kept[string(key)]; ok {
		return s
	}
	data, raised := p.c.Record(key)
	return signing{data, raised}
}

// enter begins an epoch.
func (p *Program) enter(c Config) {
	c.Disk = maps.Clone(c.Disk)
	if c.Disk == nil {
		c.Disk = map[string][]byte{}
	}
	delete(c.Disk, recordFile)
	c.Raised = 0
	if i := slices.IndexFunc(c.Seats, func(s Seat) bool { return s.Person == c.Me }); i >= 0 && len(c.Seats[i].Key) > 0 {
		if s := p.record(c.Seats[i].Key); s.data != nil {
			c.Disk[recordFile], c.Raised = s.data, s.raised
		}
	}
	p.c.Config = c
	p.core = open(c)
	p.core.split = p.split
}

// Next is the epoch after c, which is over with f.
func (c Config) Next(f *Finality) Config {
	c.Epoch = EpochName{Swarm: c.Epoch.Swarm, Number: f.Log.Epoch(), Start: f.End.id()}
	c.Seats, c.Order, c.Base, c.From, c.Final, c.Disk = f.Log.Seats(), f.Log.Order(), f.Log, f.End, nil, nil
	return c
}

// Epoch is where the program is: what its computer has to start with the next time, beside the newest Finality.
func (p *Program) Epoch() Config { return p.c.Config }

// Handle takes an event and says what to do. Messages from others have to come from Decode, which bounds what they can hold: a
// value that Encode can't write makes it panic, in every seat that gets it.
func (p *Program) Handle(e Event) []Effect {
	if m := e.Message; m != nil {
		at := m.Epoch
		if m.Ping != nil {
			at = m.Ping.At.Epoch
		} else if m.Pong != nil {
			at = m.Pong.At.Epoch
		}
		switch now := p.c.Epoch; {
		case at == EpochName{} || at == now:
		case at.Swarm != now.Swarm:
			return nil
		case at.Number > now.Number:
			sent := 0
			for _, l := range p.later {
				if l.who == e.From {
					sent++
				}
			}
			// The next epoch is one or two further. Nobody can fill the room for what others send.
			if at.Number <= now.Number+2 && sent < laterEach && len(p.later) < maxLater && m.Ping == nil && m.Pong == nil {
				p.later = append(p.later, from{e.From, *m})
			}
			p.core.now = max(p.core.now, e.Now)
			p.core.ahead(e.From)
			e.Message = m.anyEpoch()
			e.Message.Seek = nil // what came with it isn't kept yet
		default:
			p.core.now = max(p.core.now, e.Now)
			if f := p.overtaken(at, m); f != nil {
				p.core.finality = f
				p.core.out = append(p.core.out, Effect{Final: f})
			}
			e.Message = m.anyEpoch()
			if p.past(e.From, at, m) {
				e.Message.Seek = nil
			}
		}
	}
	return p.settle(p.core.Handle(e))
}

// overtaken looks at how others went on from an epoch that is over here. If this log went on from the same batch, and nothing
// has become final since, it follows them. Otherwise it stops, and people have to choose.
func (p *Program) overtaken(at EpochName, m *Message) *Finality {
	if len(m.On)+len(m.Signed) == 0 || p.split || p.core.Over() {
		return nil
	}
	f, ok := p.c.Past(at)
	if !ok || f.Epoch != at || f.End == nil {
		return nil
	}
	of := newPanel(at, f.End.Seats)
	p.beside(of, f, m)
	news := keyring{}
	for _, s := range m.Signed {
		if i, ok := of.seat[s.Seat]; ok && s.New != nil && s.wellFormed() {
			news.renews(p.c.Verify, f.Log, of, i, s)
		}
	}
	for _, o := range m.On {
		id := o.ID()
		if o.EpochName != at || o.plain() || o.Alone != nil || f.End.id() == id {
			continue
		}
		by := map[int]Signed{}
		for _, s := range m.Signed {
			i, ok := of.seat[s.Seat]
			if _, had := by[i]; had || !ok || s.Kind != Final || s.Attempt == 0 || s.Batch != id || !s.wellFormed() {
				continue
			}
			if s.by, ok = news.signer(p.c.Verify, of, i, s); ok {
				by[i] = s
			}
		}
		if !of.backed(o, f.Log, by) {
			continue
		}
		finals := news.proof(by)
		if f.End.On == nil && o.Batch == f.End.Batch.Header.ID() && p.c.Epoch.Start == o.Batch && p.core.final == p.core.base {
			if l, err := f.Log.GoOn(o); err == nil {
				view := f.End.Batch.Header.View
				return &Finality{Epoch: at, Log: l, End: &Start{Epoch: at, Seats: f.End.Seats, On: &o, Finals: finals, Cuts: f.End.cuts(),
					Gone: []Gone{{Epoch: at, Seats: f.End.Seats, Order: f.End.Order, After: view}}}}
			}
		}
		p.split = true
		p.core.parts(o)
		return nil
	}
	return nil
}

// beside looks for another log that parts from this one at an epoch of two seats which is over here: someone went on alone
// there, or both signed for the next epoch and one of them went on alone here.
func (p *Program) beside(of panel, f *Finality, m *Message) {
	if of.n != 2 {
		return
	}
	tell := func(o Other, who string) {
		if !p.apart[o.id()] {
			p.core.watch.parts(who)
			p.core.out = append(p.core.out, Effect{Apart: &o})
		}
	}
	signed := func(s Signed) bool {
		i, ok := of.seat[s.Seat]
		return ok && s.wellFormed() && signedBy(p.c.Verify, of.seats[i].Key, s.Statement(of.epoch), s.Sig)
	}
	for _, o := range m.On {
		for _, s := range m.Signed {
			if o.EpochName == of.epoch && o.by(s) && s.Batch != f.End.id() && signed(s) {
				tell(Other{Epoch: of.epoch, On: &o, Signed: []Signed{s}}, s.Seat)
			}
		}
	}
	on := f.End.On
	if on == nil || on.Alone == nil {
		return
	}
	by := map[int]Signed{}
	for _, s := range m.Signed {
		if s.Kind == Moves && s.Batch == on.Batch && signed(s) {
			by[of.seat[s.Seat]] = s
		}
	}
	if len(by) == 2 {
		for _, s := range of.seats {
			if s.Person != on.Seats[0].Person {
				tell(Other{Epoch: of.epoch, Signed: list(by), Released: on.Batch}, s.Person)
			}
		}
	}
}

// anyEpoch is the part of a message that counts whatever epoch it comes from.
func (m *Message) anyEpoch() *Message {
	return &Message{Beacon: m.Beacon, Newest: m.Newest, Entries: m.Entries, Ping: m.Ping, Pong: m.Pong, Notes: m.Notes, Seek: m.Seek, Sought: m.Sought}
}

// past answers someone who is still in an epoch that is over, and says whether that answers a Seek.
func (p *Program) past(who string, at EpochName, m *Message) (sought bool) {
	if who == "" {
		return false
	}
	if m.Want != nil && len(m.Want.Batches) > 0 {
		out := Message{}
		for _, id := range m.Want.Batches[:min(len(m.Want.Batches), maxWanted)] {
			if full, ok := p.c.Old(id); ok {
				out.Batches, out.Entries = append(out.Batches, full.Batch), append(out.Entries, full.Entries...)
			}
		}
		if out.Batches != nil {
			p.core.send(who, out)
			p.core.out[len(p.core.out)-1].Send.Epoch = at
		}
		return false
	}
	if t, ok := p.gave[who]; ok && p.core.now-t < pastAgain && m.Seek == nil {
		return false
	}
	if f, ok := p.c.Past(at); ok {
		p.gave[who] = p.core.now
		out := p.ending(f)
		out.Sought = m.Seek
		p.core.send(who, out)
		p.core.out[len(p.core.out)-1].Send.Epoch = f.Epoch
		return m.Seek != nil
	}
	return false
}

// ending is what someone in an epoch that is over needs to finish it.
func (p *Program) ending(f *Finality) Message {
	if f.End.On != nil {
		return Message{Signed: f.End.Finals, On: []Onward{*f.End.On}}
	}
	m := Message{Signed: slices.Concat(f.Cert, f.Votes, f.End.Votes, f.End.Released), Batches: []Batch{f.End.Batch}}
	if len(f.Tail) > 0 {
		m.Batches = append(m.Batches, f.last().Batch)
	}
	if f.End.Released[0].Kind == Final {
		m.On = []Onward{f.End.plain()}
	}
	if full, ok := p.c.Old(f.End.id()); ok {
		m.Entries = full.Entries
	}
	return m
}

// settle goes on to the next epoch once this one is over, and gives each record its key.
func (p *Program) settle(out []Effect) []Effect {
	if out == nil { // it has just begun
		p.core.settle()
		out = p.keyed(p.core.flush())
	} else {
		out = p.keyed(out)
	}
	for p.core.Over() {
		old := p.core
		f := old.finality
		for _, id := range sorted(old.saved) {
			out = append(out, Effect{Save: batchFile + id.String()})
		}
		for _, name := range slices.Sorted(maps.Keys(old.files)) {
			out = append(out, Effect{Save: name})
		}
		p.split = old.split
		work := old.work()
		c := p.c.Config.Next(f)
		c.Asked = old.heard()
		p.enter(c)
		n := p.core
		n.now, n.since, n.resent, n.clock, n.worked = old.now, old.now, old.now, old.clock, work
		n.on.seen = old.now
		n.on.from = old.now
		if f.End.On == nil { // one batch more, which is no end of a stall
			n.on.waited, n.on.steady = old.on.waited, old.on.steady
		}
		for _, name := range slices.Sorted(maps.Keys(old.fails)) {
			if g := old.fails[name]; slices.ContainsFunc(n.gone(n.final), func(x Gone) bool { return x.Epoch == g.Epoch && g.view() > x.After }) {
				n.fails[name] = g
			} else {
				out = append(out, Effect{Save: name})
			}
		}
		if n.start != nil {
			n.start.at = old.now
		}
		p.carry(old)
		for _, id := range slices.Sorted(maps.Keys(old.kept)) {
			if _, ok := n.entries[id]; ok {
				n.kept[id] = true
			} else {
				out = append(out, Effect{Save: entryFile + id})
			}
		}
		if old.me >= 0 { // for those who still lack a signature of this one
			m := p.ending(f)
			m.Epoch = old.c.Epoch
			out = append(out, Effect{Send: &m})
		}
		n.settle()
		out = append(out, p.keyed(n.flush())...)
		later := p.later
		p.later = nil
		for _, l := range later {
			switch {
			case l.m.Epoch.Number > p.c.Epoch.Number:
				p.later = append(p.later, l)
			case l.m.Epoch == p.c.Epoch:
				out = append(out, p.keyed(p.core.Handle(Event{Now: n.now, Round: n.wall, From: l.who, Message: &l.m}))...)
			}
		}
	}
	return out
}

// carry hands on what the epoch before held and didn't log, and the notes of those who still have their seats and keys.
func (p *Program) carry(old *Core) {
	n := p.core
	for id, e := range old.entries {
		if w, err := n.final.log.Read(e.Entry, nil); err == nil && w.ID == id && !passed(n.final.log, w) {
			n.entries[id] = held{Entry: e.Entry, at: e.at, w: w}
		}
	}
	for _, by := range n.watch.notes {
		maps.DeleteFunc(by, func(seat string, _ Note) bool {
			i, was := old.seat[seat]
			j, is := n.seat[seat]
			return !was || !is || !bytes.Equal(old.seats[i].Key, n.seats[j].Key)
		})
	}
}

// keyed remembers the records to save: nothing of this is on the disk yet.
func (p *Program) keyed(out []Effect) []Effect {
	out = slices.DeleteFunc(out, func(e Effect) bool {
		if e.Apart == nil {
			return false
		}
		had := p.apart[e.Apart.id()]
		p.apart[e.Apart.id()] = true
		return had
	})
	for i := range out {
		if e := &out[i]; e.Save == recordFile || e.Raise > 0 {
			s := p.record(e.Key)
			if e.Raise > 0 {
				s.raised = e.Raise
			} else {
				s.data = e.Data
			}
			p.kept[string(e.Key)] = s
		}
	}
	return out
}
