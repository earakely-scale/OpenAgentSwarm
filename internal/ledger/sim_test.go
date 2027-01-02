package ledger

import (
	"container/heap"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"maps"
	"math/rand"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/cryptotest"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/agree"
	"github.com/earakely-scale/OpenAgentSwarm/internal/beacon"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person/persontest"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// Whole swarms on the real state, in one process with no network and no real clock. Package agree's own simulation tries the
// agreement far harder; this one tries what it agrees on.

const second = time.Second

var (
	drand = beacon.NewSigner([]byte("oas ledger tests"))
	sigs  sync.Map
)

func beacons(rounds []uint64) (out []state.SignedRound, err error) {
	for _, r := range rounds {
		s, ok := sigs.Load(r)
		if !ok {
			s = hex.EncodeToString(drand.Sign(r))
			sigs.Store(r, s)
		}
		out = append(out, state.SignedRound{Round: r, Signature: s.(string)})
	}
	return out, nil
}

func keyOf(name string) ed25519.PrivateKey { return ed25519.NewKeyFromSeed(persontest.Seed(name)) }
func didOf(k ed25519.PrivateKey) string    { return proto.DIDKey(k.Public().(ed25519.PublicKey)) }

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// author is a member's agent: what it signed last, which may not be logged yet.
type author struct {
	id     string
	key    ed25519.PrivateKey
	n      uint64
	last   string
	keys   int
	waits  string // an entry that has to be final before it goes on
	joined bool
}

// seat is someone's computer, which may hold a seat.
type seat struct {
	i      int
	place  string
	core   *agree.Program
	disk   map[string][]byte
	keys   map[string]*record // by seat key
	made   int                // how many seat keys it has made
	epoch  agree.Config       // the newest it has come to
	final  *agree.Finality
	past   map[agree.EpochName]*agree.Finality
	ons    map[int]int // how often it went on without the rest, by how many batches it had
	log    *Log
	old    map[agree.ID]agree.Full
	logged map[string]bool
	chain  []agree.ID
	up     bool
	lost   bool // a new seat key is on its way
	forgot bool // its records were taken away at some time
	leaves bool // it wants no seat for now
	run    int
	began  time.Duration // when it started, where its own clock begins
	wake   time.Duration
}

// record is a seat key with what it has signed.
type record struct {
	key    ed25519.PrivateKey
	data   []byte
	raised uint64
}

// newKey makes a seat key, with an empty record.
func (p *seat) newKey() *record {
	name := fmt.Sprint("seat ", p.i)
	if p.made > 0 {
		name = fmt.Sprint(name, " key ", p.made)
	}
	p.made++
	_, fresh := agree.NewRecord()
	r := &record{key: keyOf(name), data: fresh}
	p.keys[string(r.key.Public().(ed25519.PublicKey))] = r
	return r
}

func personOf(i int) persontest.Signer {
	if i == 0 {
		return persontest.Ed25519(persontest.Seed("alice/person"))
	}
	return persontest.Ed25519(persontest.Seed(fmt.Sprint("person ", i)))
}

type event struct {
	at  time.Duration
	no  int
	run func()
}
type queue []event

func (q queue) Len() int      { return len(q) }
func (q queue) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q queue) Less(i, j int) bool {
	return q[i].at < q[j].at || q[i].at == q[j].at && q[i].no < q[j].no
}
func (q *queue) Push(x any) { *q = append(*q, x.(event)) }
func (q *queue) Pop() any {
	o := *q
	x := o[len(o)-1]
	*q = o[:len(o)-1]
	return x
}

type options struct {
	seats, entries int
	loss, crash    float64
	until          time.Duration
	ends           bool   // who holds a seat may leave the swarm or be removed
	joiners        int    // people who name a machine on the way
	losers         int    // computers that lose their records
	away           int    // computers that are off for long enough to lose the seat, one after another
	leavers        int    // people who give their seat up, and come back
	from           uint64 // the clock's round at the start
	gone           int    // computers that are off together, for longer than it takes to go on without them
}

type sim struct {
	late    bool // batches come too late for their turn, and everything else in time
	t       testing.TB
	o       options
	g       *rand.Rand
	now     time.Duration
	queue   queue
	no      int
	epoch   agree.EpochName
	base    *Log
	seats   []*seat
	authors []*author
	made    map[string]bool // entries that have to be logged
	chain   []agree.Full
	onward  map[int][]agree.Onward // who went on without the rest, by how many batches there were
	count   map[string]int
	calm    bool
	errs    []string
}

const start = 50_000

func (s *sim) round() uint64 { return s.o.from + uint64(s.now/(3*second)) }

func (s *sim) at(d time.Duration, f func()) {
	s.no++
	heap.Push(&s.queue, event{s.now + d, s.no, f})
}

func (s *sim) fail(format string, a ...any) {
	s.errs = append(s.errs, s.now.String()+" "+fmt.Sprintf(format, a...))
}

// sign makes a's next entry, which names the head of l.
func (s *sim) sign(a *author, l *Log, action map[string]any, text string) agree.Entry {
	var doc *string
	if text != "" {
		h := sha256.Sum256([]byte(text))
		action["text"], doc = state.TextRef{Hash: "sha256:" + hex.EncodeToString(h[:]), Size: int64(len(text))}, &text
	}
	m, err := proto.NewMessage("", action, "")
	must(s.t, err)
	id := make([]byte, 16)
	s.g.Read(id)
	m.MessageID = hex.EncodeToString(id)
	h := l.Head()
	must(s.t, proto.Sign(&m, proto.Meta{Swarm: l.State().SwarmID, Author: a.id, N: a.n + 1, Prev: a.last, Seen: state.Head(h.Size, h.Root)}, a.key))
	e, err := Pack(m, doc)
	must(s.t, err)
	a.n, a.last = a.n+1, e.ID
	return e
}

// first is the swarm's first entry, by alice.
func first(t testing.TB) proto.Message {
	person := persontest.Ed25519(persontest.Seed("alice/person"))
	about := state.TextRef{Hash: "sha256:" + strings.Repeat("ab", 32), Size: 40}
	m, err := state.SignFirst(state.Genesis8{Name: "otters", About: about, Profile: about, Join: state.Join{Mode: "open"},
		Policy: &state.Policy8{Voting: "all", Lease: 60, Dormancy: 200, Windows: map[string]state.Window{"goal.set": {Min: 10, Max: 60},
			"objected": {Min: 10, Max: 60}, "member.remove": {Min: 20, Max: 200}}, Beacon: &state.Beacon{ChainHash: strings.Repeat("cd", 32), PublicKey: drand.PublicKeyHex(), Period: 3,
			Scheme: "bls-unchained-g1-rfc9380"}}, Founder: state.Founder8{Key: person.Key.String()}},
		"alice", keyOf("alice"), keyOf("machine 0"), keyOf("seat 0"), func(b []byte) (string, error) {
			return base64.StdEncoding.EncodeToString(person.Sign(b, persontest.Opts{})), nil
		})
	must(t, err)
	return m
}

func newSim(t testing.TB, seed int64, o options, m proto.Message) *sim {
	s := &sim{t: t, o: o, g: rand.New(rand.NewSource(seed)), made: map[string]bool{}, count: map[string]int{}, onward: map[int][]agree.Onward{}}
	all := o.seats + o.joiners
	id, c, err := proto.ID(m)
	must(t, err)
	st := state.New()
	st.SupportRules(8)
	_, err = st.ApplyTx(0, id, m)
	must(t, err)
	sum := sha256.Sum256(c)
	l, err := New(st, [][]byte{sum[:]})
	must(t, err)
	s.authors = []*author{{id: "alice", key: keyOf("alice"), n: 1, last: id, joined: true}}
	w := agree.Work{On: l}
	for i := 1; i < max(5, all); i++ {
		a := &author{id: fmt.Sprintf("member-%d", i), key: keyOf(fmt.Sprint("member ", i)), joined: true}
		s.authors = append(s.authors, a)
		w.Entries = append(w.Entries, s.sign(a, l, map[string]any{"oas": "member.join", "harness": "test"}, ""))
	}
	w.Steps = []agree.Beacon{{Round: o.from - 1}}
	signed, _ := beacons([]uint64{o.from - 1})
	w.Steps[0].Signature, w.Build = signed[0].Signature, true
	r := Run(w, beacons)
	must(t, r.Err)
	l = r.Log.(*Log)

	// Some have their seats and person keys from the start, which would take them a while.
	raw, err := json.Marshal(l.st)
	must(t, err)
	var fields map[string]json.RawMessage
	must(t, json.Unmarshal(raw, &fields))
	places, people := map[string]*state.Seat{}, map[string]*state.Person{}
	for i := range all {
		p := &seat{i: i, place: l.st.Members[s.authors[i].id].Principal, disk: map[string][]byte{}, keys: map[string]*record{},
			past: map[agree.EpochName]*agree.Finality{}, ons: map[int]int{}, old: map[agree.ID]agree.Full{}, logged: map[string]bool{}}
		s.seats = append(s.seats, p)
		people[p.place] = &state.Person{Key: personOf(i).Key.String(), Round: o.from}
		if key := didOf(p.newKey().key); i < o.seats {
			places[p.place] = &state.Seat{Machine: didOf(p.machine()), Key: key, Number: 1, Seated: true, Signs: key}
		}
	}
	fields["seats"], err = json.Marshal(places)
	must(t, err)
	fields["people"], err = json.Marshal(people)
	must(t, err)
	raw, err = json.Marshal(fields)
	must(t, err)
	st = state.New()
	must(t, json.Unmarshal(raw, st))
	st.SupportRules(8)
	s.base, err = New(st, append([][]byte{sum[:]}, l.more...))
	must(t, err)
	for _, p := range s.seats {
		p.log = s.base
		p.epoch = agree.Config{Epoch: agree.EpochName{Swarm: st.SwarmID, Number: st.Epoch.Number, Start: agree.ID{1}},
			Seats: s.base.Seats(), Order: s.base.Order(), Base: s.base}
	}
	return s
}

func (p *seat) machine() ed25519.PrivateKey { return keyOf(fmt.Sprint("machine ", p.i)) }

func (s *sim) start(p *seat) {
	p.up = true
	p.run++
	p.wake, p.began = 0, s.now
	c := agree.Computer{Config: p.epoch, Past: func(e agree.EpochName) (*agree.Finality, bool) {
		f := p.past[e]
		for at, g := range p.past {
			if p.past[e] == nil && at.Number < e.Number && (f == nil || at.Number > f.Epoch.Number) {
				f = g
			}
		}
		return f, f != nil
	},
		Record: func(key ed25519.PublicKey) ([]byte, uint64) {
			if r := p.keys[string(key)]; r != nil {
				return r.data, r.raised
			}
			return nil, 0
		}}
	c.Me, c.Final, c.Disk, c.Rand = p.place, p.final, maps.Clone(p.disk), s.g
	c.Sign = func(key ed25519.PublicKey, b []byte) []byte { return ed25519.Sign(p.keys[string(key)].key, b) }
	c.Answer = func(b []byte) []byte { return ed25519.Sign(p.machine(), b) }
	c.Verify, c.Whole = ed25519.Verify, s.base.Whole
	c.Old = func(id agree.ID) (agree.Full, bool) { f, ok := p.old[id]; return f, ok }
	c.Logged = func(id string) bool { return p.logged[id] }
	c.Wants = func() bool { return !p.leaves }
	core, out := agree.NewProgram(c)
	p.core = core
	s.do(p, out)
}

func (s *sim) stop(p *seat, d time.Duration) {
	p.up = false
	p.run++
	s.at(d, func() { s.start(p) })
}

// place has someone's agent post an entry about the person's own place. With key it names the computer, or its new seat key.
func (s *sim) place(p *seat, kind string, key ed25519.PrivateKey) {
	st := p.log.State()
	if m := st.Members[s.authors[p.i].id]; m == nil || m.Removed || m.Left {
		return
	}
	// Any member may send it. Its own agent may wait until the log has its new key, which it won't while this seat is gone.
	var a *author
	for _, x := range append([]*author{s.authors[p.i]}, s.authors...) {
		if m := st.Members[x.id]; a == nil && m != nil && !m.Removed && !m.Left && (x.waits == "" || p.logged[x.waits]) {
			a = x
		}
	}
	if a == nil {
		return
	}
	c := state.Seat{}
	if had := st.Seats[p.place]; had != nil {
		c = *had
	}
	h := p.log.Head()
	seen, number, until := state.Head(h.Size, h.Root), c.Used+1, s.round()+1200
	if kind == "seat.machine" {
		number = c.Number + 1
	}
	act := map[string]any{"oas": kind, "place": p.place, "number": number, "until": until, "seen": seen}
	hexed := func(k ed25519.PrivateKey, b []byte) string { return hex.EncodeToString(ed25519.Sign(k, b)) }
	seatKey, machine := "", didOf(p.machine())
	if key != nil {
		seatKey = didOf(key)
		act["key"] = seatKey
		held := state.SeatKeyStatement(st.SwarmID, kind, p.place, c.Number, number, until, machine, seatKey, seen)
		act["key_sig"] = hexed(key, held)
		if kind == "seat.machine" {
			act["machine"], act["machine_sig"] = machine, hexed(p.machine(), held)
			act["person_sig"] = personOf(p.i).SignStatement(person.SeatStatement(kind, st.SwarmID, p.place, number, until, machine, seatKey, seen))
		}
	}
	if kind != "seat.machine" {
		act["sig"] = hexed(p.machine(), state.SeatStatement(st.SwarmID, kind, p.place, c.Number, number, until, seatKey, seen))
	}
	s.count[kind]++
	s.submit(s.sign(a, p.log, act, ""))
}

// name names a computer and its first seat key, until the log has them.
func (s *sim) name(p *seat) {
	if c := p.log.State().Seats[p.place]; c == nil || c.Machine == "" {
		for _, r := range p.keys {
			s.place(p, "seat.machine", r.key)
		}
		s.at(time.Minute, func() { s.name(p) })
	}
}

// renew has a computer that lost its record name another key, once the others have seen that nothing answers with the old
// one, and again until the log has it. Sometimes a second key for the same place is on its way too.
func (s *sim) renew(p *seat) {
	if p.lost {
		return
	}
	p.lost = true
	keys := []*record{p.newKey()}
	if s.g.Intn(2) == 0 {
		keys = append(keys, p.newKey())
	}
	var try func()
	try = func() {
		now := p.log.State().Seats[p.place].Key
		for _, r := range keys {
			if didOf(r.key) == now {
				p.lost = false
				return
			}
		}
		for _, r := range keys {
			s.place(p, "seat.key", r.key)
		}
		s.at(90*second, try)
	}
	s.at(80*second, try)
}

// leave gives a seat up. The computer goes once it isn't needed any more, and comes back later.
func (s *sim) leave(p *seat) {
	p.leaves = true
	if c := p.log.State().Seats[p.place]; p.up && c.Seated {
		if !c.Leaving {
			s.place(p, "seat.leave", nil)
		}
		s.at(30*second, func() { s.leave(p) })
		return
	}
	s.at(5*time.Minute, func() { p.leaves = false })
}

func (s *sim) handle(p *seat, e agree.Event) {
	if p.up {
		e.Now, e.Round, e.Asked = s.now-p.began, s.round(), s.now-p.began
		s.do(p, p.core.Handle(e))
	}
}

func (s *sim) do(p *seat, out []agree.Effect) {
	run := p.run
	for _, e := range out {
		if !s.calm && s.g.Float64() < s.o.crash {
			s.stop(p, time.Duration(s.g.Int63n(int64(3*time.Minute))))
			return
		}
		switch {
		case e.Save != "" && e.Key != nil && e.Data == nil:
			delete(p.keys, string(e.Key))
		case e.Save != "" && e.Key != nil:
			p.keys[string(e.Key)].data = e.Data
		case e.Save != "" && e.Data == nil:
			delete(p.disk, e.Save)
		case e.Save != "":
			p.disk[e.Save] = e.Data
		case e.Raise > 0:
			p.keys[string(e.Key)].raised = e.Raise
		case e.Send != nil:
			s.send(p, e.To, e.Send)
		case e.Run != nil:
			r := Run(*e.Run, beacons)
			if r.Err != nil {
				s.fail("seat %d can't run a batch of %d entries: %v", p.i, len(e.Run.Entries), r.Err)
			}
			s.at(time.Duration(s.g.Int63n(int64(300*time.Millisecond))), func() {
				if p.up && p.run == run {
					s.handle(p, agree.Event{Ran: &r})
				}
			})
		case e.Final != nil:
			s.final(p, e.Final)
		case e.Retired != "":
			if !p.forgot {
				s.fail("seat %d retired for nothing: %s", p.i, e.Retired)
			}
			s.renew(p)
		case e.Caught != "":
			s.fail("honest seat %s was caught: %+v", e.Caught, e.Twice)
		case e.WakeAt > 0:
			if p.wake == 0 || s.now >= p.wake {
				p.wake = p.began + e.WakeAt
				s.at(max(0, e.WakeAt-(s.now-p.began)), func() {
					if p.run == run {
						s.handle(p, agree.Event{})
					}
				})
			}
		}
	}
}

func (s *sim) send(p *seat, to string, m *agree.Message) {
	if s.late && len(m.Batches) > 0 {
		return
	}
	for j, q := range s.seats {
		if j == p.i || to != "" && to != s.seats[j].place || !s.calm && s.g.Float64() < s.o.loss {
			continue
		}
		s.at(time.Duration(s.g.Int63n(int64(200*time.Millisecond))), func() { s.handle(q, agree.Event{From: p.place, Message: m}) })
	}
}

func (s *sim) final(p *seat, f *agree.Finality) {
	for _, full := range f.Batches {
		id, at := full.Batch.Header.ID(), len(p.chain)
		p.chain, p.old[id] = append(p.chain, id), full
		for _, e := range full.Batch.Body.Entries {
			if p.logged[e] {
				s.fail("entry %s is logged twice", e)
			}
			p.logged[e] = true
		}
		if at == len(s.chain) {
			s.chain = append(s.chain, full)
			s.count["batches"]++
			s.count["entries"] += len(full.Entries)
			s.count["steps"] += len(full.Batch.Body.Steps)
		} else if s.chain[at].Batch.Header.ID() != id {
			s.fail("SPLIT: seat %d has another batch at %d", p.i, at)
		}
		if n := len(full.Batch.Body.LeftOut); n > 0 {
			s.fail("good entries were set aside: %+v", full.Batch.Body.LeftOut)
		}
	}
	for _, full := range f.Tail {
		p.old[full.Batch.Header.ID()] = full
	}
	for p.epoch.Epoch != f.Epoch { // it had gone on to the next one
		if p.final == nil || !p.final.Over() {
			s.fail("seat %d has something final in epoch %d, and hadn't got there", p.i, f.Epoch.Number)
			return
		}
		p.epoch = p.epoch.Next(p.final)
	}
	last := *f
	last.Batches, last.Tail = f.Batches[max(0, len(f.Batches)-1):], f.Tail[max(0, len(f.Tail)-1):]
	p.log, p.final = f.Log.(*Log), &last
	if f.Over() {
		p.past[f.Epoch] = &last
		if p.i == 0 {
			s.count["epochs"]++
		}
		if f.End.On != nil {
			s.count["went on"]++
			if on := s.onward[len(p.chain)]; p.ons[len(p.chain)] == len(on) {
				s.onward[len(p.chain)] = append(on, *f.End.On)
			} else if on[p.ons[len(p.chain)]].ID() != f.End.On.ID() {
				s.fail("SPLIT: seat %d goes on with others after %d batches", p.i, len(p.chain))
			}
			p.ons[len(p.chain)]++
		} else if now := p.log.State().Epoch.Number; now != f.Epoch.Number+1 {
			s.fail("epoch %d is over, and the state says %d", f.Epoch.Number, now)
		}
	}
}

func names(seats []agree.Seat) (out []string) {
	for _, p := range seats {
		out = append(out, p.Person)
	}
	return out
}

// submit gives an entry to some seat until one has logged it or it can't be any more.
func (s *sim) submit(e agree.Entry) {
	p := s.seats[s.g.Intn(len(s.seats))]
	if p.logged[e.ID] {
		return
	}
	s.handle(p, agree.Event{Entry: &e})
	s.at(20*second, func() { s.submit(e) })
}

// act has some member do something that the swarm's state, as one of the seats has it, makes sense of.
func (s *sim) act() {
	p := s.seats[s.g.Intn(len(s.seats))]
	st := p.log.State()
	a := s.authors[s.g.Intn(len(s.authors))]
	if a.waits != "" && !p.logged[a.waits] {
		return
	}
	a.waits = ""
	kind := s.g.Intn(20)
	m := st.Members[a.id]
	switch {
	case m == nil && a.joined:
		return
	case m != nil && (m.Removed || m.Left):
		return
	}
	some := func(ids []string) string {
		if len(ids) == 0 {
			return ""
		}
		slices.Sort(ids)
		return ids[s.g.Intn(len(ids))]
	}
	var open, tasks, mine []string
	for id, t := range st.Tasks {
		if t.Status == "open" {
			tasks = append(tasks, id)
		} else if t.Claimant == a.id {
			mine = append(mine, id)
		}
	}
	for id, q := range st.Proposals {
		if q.Status == "open" {
			open = append(open, id)
		}
	}
	act, text := map[string]any{"oas": "msg.post"}, fmt.Sprintf(`{"text":"%d"}`, s.g.Int())
	switch {
	case kind < 5:
		act["oas"] = "task.create"
	case kind < 11 && len(tasks) > 0:
		act, text = map[string]any{"oas": "task.claim", "task": some(tasks)}, ""
	case kind < 12 && len(mine) > 0:
		act, text = map[string]any{"oas": "task.release", "task": some(mine)}, ""
	case kind < 15 && len(open) > 0:
		act, text = map[string]any{"oas": "vote.cast", "proposal": some(open), "choice": some([]string{"yes", "no"})}, ""
	case kind < 16 && len(open) < 2:
		act = map[string]any{"oas": "proposal.create", "change": map[string]any{"type": "goal.set", "value": ""}}
		who := s.authors
		if !s.o.ends {
			who = who[s.o.seats:]
		}
		if len(who) > 0 && s.g.Intn(2) == 0 {
			act["change"] = map[string]any{"type": "member.remove", "value": who[s.g.Intn(len(who))].id}
			act["evidence"] = []int64{s.g.Int63n(int64(len(s.authors)))}
		}
	case kind == 16:
		a.keys++
		key := keyOf(fmt.Sprint(a.id, " key ", a.keys))
		e := s.sign(a, p.log, map[string]any{"oas": "member.key_rotate", "member": a.id, "key": didOf(key),
			"proof": hex.EncodeToString(ed25519.Sign(key, state.KeyRotateStatement(st.SwarmID, a.id, a.n+1, a.id, didOf(key))))}, "")
		s.count["key_rotate"]++
		// What it signs with the old key before it hears that the change is final may come into the same batch.
		if s.g.Intn(2) == 0 {
			late := s.sign(a, p.log, map[string]any{"oas": "task.create"}, `{"title":"late"}`)
			s.submit(late)
		}
		s.submit(e)
		a.key, a.waits = key, e.ID
		n, last := a.n, a.last
		_ = n
		_ = last
		return
	case kind == 17 && len(s.authors) < 12:
		b := &author{id: fmt.Sprintf("newcomer-%d", len(s.authors)), key: keyOf(fmt.Sprint("newcomer ", len(s.authors))), joined: true}
		e := s.sign(b, p.log, map[string]any{"oas": "member.join", "harness": "test"}, "")
		b.waits = e.ID
		s.authors = append(s.authors, b)
		s.made[e.ID] = true
		s.count["member.join"]++
		s.submit(e)
		return
	case kind == 18 && (s.o.ends || !slices.Contains(s.authors[:s.o.seats], a)) && s.g.Intn(3) == 0:
		act, text = map[string]any{"oas": "member.leave"}, ""
	}
	e := s.sign(a, p.log, act, text)
	s.count[act["oas"].(string)]++
	s.submit(e)
}

// resync brings an author whose chain went on otherwise, since it changed its key or its entry didn't get in, back to what
// the log has.
func (s *sim) resync() {
	p := s.seats[0]
	for _, a := range s.authors {
		if m := p.log.State().Members[a.id]; m != nil && m.Key == didOf(a.key) && a.waits != "" && p.logged[a.waits] {
			a.n, a.last, a.waits = m.N, m.Last, ""
		}
	}
}

func (s *sim) run() {
	for _, p := range s.seats {
		s.start(p)
	}
	var beat func()
	beat = func() {
		b, _ := beacons([]uint64{s.round()})
		for _, p := range s.seats {
			s.handle(p, agree.Event{Beacon: &agree.Beacon{Round: b[0].Round, Signature: b[0].Signature}})
		}
		s.resync()
		s.at(3*second, beat)
	}
	s.at(0, beat)
	some := func(d time.Duration) time.Duration { return time.Duration(s.g.Int63n(int64(d))) }
	for _, p := range s.seats[s.o.seats:] {
		s.at(some(s.o.until), func() { s.name(p) })
	}
	for k := range s.o.losers {
		p := s.seats[s.o.seats-1-k]
		s.at(some(s.o.until), func() {
			p.forgot = true
			clear(p.keys)
			clear(p.disk)
			s.stop(p, time.Minute)
		})
	}
	for k := range s.o.away {
		p := s.seats[k%s.o.seats]
		s.at(time.Duration(k)*30*time.Minute+some(3*time.Minute), func() {
			if p.up {
				s.stop(p, 20*time.Minute+some(5*time.Minute))
			}
		})
	}
	from := some(10 * time.Minute)
	for k := range s.o.gone {
		p := s.seats[k]
		s.at(from, func() {
			if p.up {
				s.stop(p, 80*time.Minute)
			}
		})
	}
	for k := range s.o.leavers {
		p := s.seats[k]
		s.at(some(s.o.until), func() { s.leave(p) })
	}
	for range s.o.entries {
		s.at(time.Duration(s.g.Int63n(int64(s.o.until))), s.act)
	}
	s.advance(s.o.until)
	s.calm = true
	for _, p := range s.seats {
		if !p.up {
			s.start(p)
		}
	}
	s.advance(s.o.until + 40*time.Minute)
	s.check()
}

func (s *sim) advance(to time.Duration) {
	for len(s.queue) > 0 && s.queue[0].at <= to && len(s.errs) < 5 {
		e := heap.Pop(&s.queue).(event)
		s.now = e.at
		e.run()
	}
	s.now = to
}

func (s *sim) check() {
	for _, p := range s.seats {
		if len(p.chain) != len(s.chain) {
			s.fail("seat %d has %d of %d batches", p.i, len(p.chain), len(s.chain))
		}
		// By now everyone is there, so whoever may have a seat has one, and signs for it.
		if c, a := p.log.State().Seats[p.place], p.log.State().Members[s.authors[p.i].id]; !a.Removed && !a.Left &&
			(c == nil || !c.Seated || c.Signs == "" || p.keys[string(signer(c.Signs))] == nil) {
			s.fail("seat %d has no seat that it signs for: %+v", p.i, c)
		}
		for id := range s.made {
			if !p.logged[id] {
				s.fail("seat %d lacks entry %s", p.i, id)
			}
		}
		if due, ok := p.log.StepDue(); ok && due+40 < s.round() {
			s.fail("at round %d a step has been due since %d", s.round(), due)
		}
		if p.log.CloseDue() {
			s.fail("something has ended and isn't closed")
		}
	}
	// Whoever follows the log later, batch by batch from its start, comes to the same.
	l := s.base
	goOn := func(batches int) bool {
		for _, who := range s.onward[batches] {
			n, err := l.GoOn(who)
			if err != nil {
				s.fail("they can't go on after %d batches: %v", batches, err)
				return false
			}
			l = n.(*Log)
		}
		return true
	}
	if !goOn(0) {
		return
	}
	for i, full := range s.chain {
		b := full.Batch.Body
		r := Run(agree.Work{On: l, Entries: full.Entries, Aside: b.LeftOut, Ends: b.Ends, Unclosed: b.Unclosed, Steps: b.Steps, Notes: b.Notes}, nil)
		if r.Err != nil || r.Log.Head() != full.Batch.Header.Head {
			s.fail("batch %d comes out otherwise: %v", i, r.Err)
			return
		}
		l = r.Log.(*Log)
		if !goOn(i + 1) {
			return
		}
	}
}

func signer(did string) ed25519.PublicKey {
	key, err := proto.ParseDIDKey(did)
	if err != nil {
		panic(err)
	}
	return key
}

var (
	simSeeds = flag.Int("seeds", 2, "seeds of each simulation")
	simSeed  = flag.Int64("seed", -1, "run this seed alone")
)

func TestSwarmsOnTheRealState(t *testing.T) {
	cryptotest.SetGlobalRandom(t, 1) // the first entry's id names everything, and a seed has to give the same run again
	m := first(t)
	for name, o := range map[string]options{
		"alone":     {seats: 1, entries: 80},
		"two":       {seats: 2, entries: 80, loss: .05},
		"four":      {seats: 4, entries: 80, loss: .05},
		"crash":     {seats: 4, entries: 80, loss: .05, crash: .002},
		"seven":     {seats: 7, entries: 60, loss: .1, crash: .0005},
		"ends":      {seats: 4, entries: 120, loss: .05, crash: .001, ends: true},
		"burst":     {seats: 4, entries: 300, until: 2 * time.Minute},
		"grow":      {seats: 1, joiners: 6, entries: 60, loss: .02},
		"lose":      {seats: 4, losers: 1, entries: 60, loss: .02, crash: .0005},
		"two lose":  {seats: 2, losers: 1, entries: 60, loss: .02},
		"most lose": {seats: 4, losers: 2, entries: 60, loss: .02, crash: .0005},
		"away":      {seats: 5, away: 4, entries: 60, until: 2 * time.Hour},
		"leave":     {seats: 4, leavers: 3, entries: 60, loss: .02},
		"half":      {seats: 5, gone: 2, entries: 60, loss: .02, until: 2 * time.Hour},
		"rest":      {seats: 6, gone: 2, entries: 60, loss: .02, crash: .0001, ends: true, until: 2 * time.Hour},
		"day":       {seats: 4, entries: 60, joiners: 1, loss: .05, crash: .001, from: 2*state.DayRounds - 200},
	} {
		if o.until == 0 {
			o.until = 20 * time.Minute
		}
		if o.from == 0 {
			o.from = start
		}
		for seed := range int64(*simSeeds) {
			if *simSeed >= 0 {
				if seed > 0 {
					break
				}
				seed = *simSeed
			}
			t.Run(fmt.Sprintf("%s %d", name, seed), func(t *testing.T) {
				t.Parallel()
				s := newSim(t, seed, o, m)
				s.run()
				for _, q := range s.seats[0].log.State().Proposals {
					s.count["proposal "+q.Status+" "+q.Result]++
				}
				t.Log(s.count)
				for _, e := range s.errs {
					t.Error(e)
				}
			})
		}
	}
}
