// Package ledger is the log that package agree's batches make: it runs them on the swarm's state and computes the log's root.
package ledger

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/earakely-scale/OpenAgentSwarm/internal/agree"
	"github.com/earakely-scale/OpenAgentSwarm/internal/order"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/smt"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// Wire is an entry as it travels: the signed message, and the text it names, if any.
type Wire struct {
	Entry json.RawMessage `json:"entry"`
	Text  *string         `json:"text,omitempty"`
}

// Pack makes an entry out of a signed message and the text it names, or nil.
func Pack(m proto.Message, text *string) (agree.Entry, error) {
	id, c, err := proto.ID(m)
	if err != nil {
		return agree.Entry{}, err
	}
	raw, err := json.Marshal(Wire{c, text})
	return agree.Entry{ID: id, Raw: raw}, err
}

// maxRead bounds the entries kept as read. Each is read again on every log that may hold it.
const maxRead = 8192

// reader checks entries by themselves, each once.
type reader struct {
	sync.Mutex
	done map[string]read
}

type read struct {
	raw   [32]byte
	m     proto.Message
	whole bool
	err   error
}

func (r *reader) read(e agree.Entry) read {
	sum := sha256.Sum256(e.Raw)
	r.Lock()
	defer r.Unlock()
	if had, ok := r.done[e.ID]; ok && had.raw == sum {
		return had
	}
	x := unpack(e)
	x.raw = sum
	if len(r.done) >= maxRead {
		clear(r.done)
	}
	r.done[e.ID] = x
	return x
}

// unpack checks all of an entry that needs no state: its one spelling, its id, its signature and its text. Whoever changes
// the text or the spelling on the way makes it another than the one its id names. What its author did wrong doesn't.
func unpack(e agree.Entry) (x read) {
	var w Wire
	if x.err = json.Unmarshal(e.Raw, &w); x.err != nil {
		return x
	}
	if x.err = json.Unmarshal(w.Entry, &x.m); x.err != nil {
		return x
	}
	id, c, err := proto.ID(x.m)
	if err != nil {
		x.err = err
		return x
	}
	if raw, err := json.Marshal(Wire{c, w.Text}); err != nil || id != e.ID || !bytes.Equal(raw, e.Raw) {
		x.err = errors.New("the entry isn't the one its id names")
		return x
	}
	ref, err := state.NamedText(x.m)
	switch {
	case ref == nil && w.Text != nil:
		x.err = errors.New("the entry comes with a text and names none")
		return x
	case ref != nil && w.Text == nil:
		x.err = errors.New("the entry comes without its text")
		return x
	case ref != nil:
		if sum := sha256.Sum256([]byte(*w.Text)); ref.Size != int64(len(*w.Text)) || ref.Hash != "sha256:"+hex.EncodeToString(sum[:]) {
			x.err = errors.New("the entry comes with another text than the one it names")
			return x
		}
	}
	x.whole = true
	if x.err = err; x.err == nil {
		_, x.err = proto.Verify(x.m)
	}
	return x
}

// Log is a swarm's log after a batch. It never changes.
type Log struct {
	head  agree.Head
	st    *state.State
	tree  *tlog.Tree // never changes either; more are the leaves after it
	more  [][]byte
	ended bool
	read  *reader
	seats []agree.Seat
	spots []agree.Spot
}

// foldAt is how many leaves follow the tree before a log gets a tree of its own. Each root hashes them anew, and each tree
// copies the one before.
const foldAt = 1024

// New is the log that leaves are, with the state after them.
func New(st *state.State, leaves [][]byte) (*Log, error) {
	l := &Log{st: st.Clone(), tree: &tlog.Tree{}, read: &reader{done: map[string]read{}}}
	for _, leaf := range leaves {
		if err := l.tree.Add(leaf); err != nil {
			return nil, err
		}
	}
	if st.Entries != l.size() {
		return nil, fmt.Errorf("the state is of %d entries, and the log has %d", st.Entries, l.size())
	}
	return l, l.setHead()
}

func (l *Log) size() int64 { return l.tree.Size() + int64(len(l.more)) }

// root is the root of the log's first n leaves.
func (l *Log) root(n int64) ([32]byte, bool) {
	if n < 1 || n > l.size() {
		return [32]byte{}, false
	}
	if had := l.tree.Size(); n > had {
		r, err := l.tree.RootAfter(l.more[:n-had])
		return r, err == nil
	}
	r, err := l.tree.Root(n)
	return r, err == nil
}

func (l *Log) setHead() error {
	root, ok := l.root(l.size())
	if !ok {
		return errors.New("an empty log has no root")
	}
	if err := l.setSeats(); err != nil {
		return err
	}
	l.head = agree.Head{Round: l.st.Round, Size: l.size(), Root: root}
	return l.head.State.UnmarshalText([]byte(strings.TrimPrefix(l.st.Root(), smt.RootPrefix)))
}

func (l *Log) setSeats() error {
	for _, s := range l.st.Spots() {
		machine, err := keyOfDID(s.Machine)
		if err != nil {
			return err
		}
		key, err := keyOfDID(s.Key)
		if err != nil {
			return err
		}
		signs, err := keyOfDID(s.Signs)
		if err != nil {
			return err
		}
		l.spots = append(l.spots, agree.Spot{Seat: agree.Seat{Person: s.Place, Key: key, Machine: machine}, Seated: s.Seated, May: s.May, Went: s.Went, ReadyDue: s.ReadyDue})
		if s.Seated {
			l.seats = append(l.seats, agree.Seat{Person: s.Place, Key: signs, Machine: machine})
		}
	}
	return nil
}

func keyOfDID(did string) (ed25519.PublicKey, error) {
	if did == "" {
		return nil, nil
	}
	return proto.ParseDIDKey(did)
}

// State is the swarm's state after the log. Nobody may change it.
func (l *Log) State() *state.State { return l.st }

func (l *Log) Head() agree.Head               { return l.head }
func (l *Log) StepDue() (uint64, bool)        { return l.st.StepDue() }
func (l *Log) CloseDue() bool                 { return l.st.CloseDue() }
func (l *Log) Ended() bool                    { return l.ended }
func (l *Log) GivenUp() bool                  { return l.st.GivenUp != nil }
func (l *Log) Seats() []agree.Seat            { return l.seats }
func (l *Log) Spots() []agree.Spot            { return l.spots }
func (l *Log) DropAfter() uint64              { return l.st.DropAfter() }
func (l *Log) Next(a string) (uint64, string) { return l.st.NextPlace(a) }

func (l *Log) Count(n agree.Notes, round uint64) agree.Notes {
	return agree.Notes(l.st.CountNotes(state.SeatNotes(n), round))
}

func (l *Log) StopLimit() uint64 { return l.st.StopLimit() }

func (l *Log) First(people []string) string { return l.st.VotedFirst(people) }
func (l *Log) MayBeAlone() bool             { return l.st.MayBeAlone() }
func (l *Log) Fewest() int                  { return l.st.Fewest() }

// Epoch is the number of the epoch that the log is in, or that begins after it.
func (l *Log) Epoch() uint64 {
	if l.st.Epoch == nil {
		return 0
	}
	return l.st.Epoch.Number
}

// GoOn is the log as its seats go on with it, without the rest or with new keys. Nothing is added to it.
func (l *Log) GoOn(o agree.Onward) (agree.Log, error) {
	acts := make([]proto.Action, len(o.Keys))
	for i, e := range o.Keys {
		var err error
		if acts[i], err = l.action(e); err != nil {
			return nil, err
		}
	}
	n := &Log{st: l.st.Clone(), tree: l.tree, more: l.more, read: l.read}
	var start *state.Went
	if o.Alone != nil {
		start = &state.Went{From: o.Number, ID: o.ID().String(), After: o.Batch.String(), By: o.Seats[0].Person, Round: o.Alone.Round, Idle: o.Idle}
	} else if o.All {
		start = &state.Went{From: o.Number, ID: o.ID().String(), After: o.Batch.String()}
	}
	if err := n.st.GoOn(o.People(), acts, start, l.size(), l.root); err != nil {
		return nil, err
	}
	return n, n.setHead()
}

// NewKey is whose seat key an entry replaces, and by which, if it may once the present one is silent.
func (l *Log) NewKey(e agree.Entry) (person string, key ed25519.PublicKey, err error) {
	act, err := l.action(e)
	if err != nil {
		return "", nil, err
	}
	person, did, err := l.st.NewKey(act, l.size(), l.root)
	if err != nil {
		return person, nil, err
	}
	key, err = keyOfDID(did)
	return person, key, err
}

func (l *Log) action(e agree.Entry) (proto.Action, error) {
	x := l.read.read(e)
	if x.err != nil {
		return proto.Action{}, x.err
	}
	act, ok := x.m.Action()
	if !ok {
		return act, errors.New("message carries no swarm action")
	}
	return act, nil
}

// Order is the randomness of the newest daily boundary, if the clock has passed one.
func (l *Log) Order() []byte {
	if l.st.Day == nil {
		return nil
	}
	b, err := hex.DecodeString(l.st.Day.Randomness)
	if err != nil {
		panic(err) // the state computed it
	}
	return b
}

func (l *Log) Root(size int64) (agree.ID, bool) {
	r, ok := l.root(size)
	return r, ok
}

func (l *Log) Read(e agree.Entry, aside []order.Place) (order.Waiting, error) {
	if l.GivenUp() {
		return order.Waiting{}, errors.New("the log was given up for another")
	}
	x := l.read.read(e)
	if x.err != nil {
		return order.Waiting{}, x.err
	}
	return l.st.Waits(l.size(), e.ID, x.m, l.root, aside...)
}

// Whole says whether an entry is the one that its id names, with its text. It may still be one that nobody may log.
func (l *Log) Whole(e agree.Entry) bool { return l.read.read(e).whole }

// Beacons gives the signatures of rounds that are out.
type Beacons func(rounds []uint64) ([]state.SignedRound, error)

// StepLeaf is the log's leaf for a step of the clock.
func StepLeaf(s state.SignedRound) ([]byte, error) {
	c, err := proto.Canonical(struct {
		Kind string `json:"oas"`
		state.SignedRound
	}{"clock.step", s})
	if err != nil {
		return nil, err
	}
	return tlog.LeafFor(c), nil
}

// Run runs a batch on the log it follows. It changes nothing that others see, so it may run beside anything else.
func Run(w agree.Work, beacons Beacons) agree.Ran {
	r := agree.Ran{Batch: w.Batch, Turn: w.Turn}
	on, ok := w.On.(*Log)
	if !ok {
		r.Err = errors.New("the batch follows a log of another kind")
		return r
	}
	n, err := on.run(w, beacons)
	if err != nil {
		r.Err = err
		return r
	}
	r.Log, r.Notes = n.Log, n.notes
	for _, s := range n.steps {
		r.Steps = append(r.Steps, agree.Beacon{Round: s.Round, Signature: s.Signature})
	}
	return r
}

type after struct {
	*Log
	steps []state.SignedRound
	notes agree.Notes
}

func (l *Log) run(w agree.Work, beacons Beacons) (after, error) {
	n := after{Log: &Log{st: l.st.Clone(), tree: l.tree, read: l.read}}
	b := state.Batch{Unclosed: w.Unclosed, Ends: w.Ends, Aside: w.Aside, Roots: l.root,
		Notes: state.SeatNotes(w.Notes), Due: state.SeatNotes(w.Due), Draft: w.Build}
	leaves := l.more[:len(l.more):len(l.more)]
	for _, e := range w.Entries {
		x := l.read.read(e)
		if x.err != nil {
			return n, fmt.Errorf("entry %s: %w", e.ID, x.err)
		}
		_, c, err := proto.ID(x.m)
		if err != nil {
			return n, err
		}
		b.Entries = append(b.Entries, state.LoggedEntry{ID: e.ID, Message: x.m})
		leaves = append(leaves, tlog.LeafFor(c))
	}
	for _, s := range w.Steps {
		b.Steps = append(b.Steps, state.SignedRound{Round: s.Round, Signature: s.Signature})
	}
	if w.Build && len(w.Steps) > 0 {
		// Which rounds a step needs goes by what the entries and the close leave.
		now := b.Steps
		b.Steps = nil
		if _, err := n.st.ApplyBatch(l.size(), b); err != nil {
			return n, err
		}
		rounds := n.st.StepRounds(now[0].Round)
		if err := n.st.UndoBatches(1); err != nil {
			return n, err
		}
		var err error
		if b.Steps, err = beacons(rounds[:len(rounds)-1]); err != nil {
			return n, err
		}
		b.Steps = append(b.Steps, now...)
	}
	res, err := n.st.ApplyBatch(l.size(), b)
	if err != nil {
		return n, err
	}
	if err := n.st.SettleBatches(1); err != nil {
		return n, err
	}
	n.steps, n.ended, n.notes = b.Steps, res.Ended, agree.Notes(res.Notes)
	for _, s := range b.Steps {
		leaf, err := StepLeaf(s)
		if err != nil {
			return n, err
		}
		leaves = append(leaves, leaf)
	}
	n.more = leaves
	if len(leaves) >= foldAt {
		if n.tree, err = l.tree.With(leaves); err != nil {
			return n, err
		}
		n.more = nil
	}
	if n.st.Entries != n.size() {
		return n, fmt.Errorf("the state is of %d entries, and the log has %d", n.st.Entries, n.size())
	}
	return n, n.setHead()
}
