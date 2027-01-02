// Package agree lets a swarm's seats agree on its log's batches (Simplex: a vote, and then a final or a skip), and on who
// holds the seats: a batch that changes that ends an epoch, and the seats it leaves begin the next. A Core is one seat's
// part in one epoch, and a Program goes from epoch to epoch. Both are single-threaded and touch nothing outside: events
// come in, and effects go out, in the order in which they have to be carried out. So a simulation can run them with any
// order of events, and stop them between any two effects.
package agree

import (
	"bytes"
	"cmp"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/order"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// ID is a SHA-256 hash, written in hex.
type ID [32]byte

func (h ID) String() string               { return hex.EncodeToString(h[:]) }
func (h ID) MarshalText() ([]byte, error) { return []byte(h.String()), nil }

func (h *ID) UnmarshalText(b []byte) error {
	if len(b) != 2*len(h) || bytes.ContainsAny(b, "ABCDEF") {
		return fmt.Errorf("a hash is %d lower-case hex digits", 2*len(h))
	}
	_, err := hex.Decode(h[:], b)
	return err
}

// Seat is a person's place in the agreement. Key signs its part in it, and Machine its answers to others, so a seat
// whose Key is lost can still answer. Without a Key the seat is empty: it counts among the seats, and nothing signs for it.
type Seat struct {
	Person  string            `json:"person"`
	Key     ed25519.PublicKey `json:"key"`
	Machine ed25519.PublicKey `json:"machine"`
}

// EpochName tells two epochs of one number apart: Start is the batch or statement the epoch starts from.
type EpochName struct {
	Swarm  string `json:"swarm"`
	Number uint64 `json:"epoch"`
	Start  ID     `json:"start"`
}

// Head is where the log stands after a batch: the clock's round, its length and root, and the state's root.
type Head struct {
	Round uint64 `json:"round"`
	Size  int64  `json:"size"`
	Root  ID     `json:"root"`
	State ID     `json:"state"`
}

// unfinished is the head of a batch that its leader didn't get through.
func (h Head) unfinished() bool { return h == Head{} }

// partial says whether only some of it is left out.
func (h Head) partial() bool {
	return !h.unfinished() && (h.Size == 0 || h.Root == ID{} || h.State == ID{})
}

// Header names a batch. Its hash is the batch's id.
type Header struct {
	V int `json:"v"`
	EpochName
	View      uint64 `json:"view"`
	Parent    ID     `json:"parent"`
	Seats     ID     `json:"seats"`
	NextSeats ID     `json:"next_seats"`
	Body      ID     `json:"body"`
	Proof     ID     `json:"proof"`
	Head
}

// Beacon is a round of the swarm's beacon with its signature, in hex.
type Beacon struct {
	Round     uint64 `json:"round"`
	Signature string `json:"signature"`
}

// Body is what a batch puts into the log: entries by id, and steps of the clock. Only names the entry of a batch that
// has just one, so that others can set it aside without reading it. Ends is the most different ends the batch closes, 0
// if none, and Unclosed says that closing waits, since a ballot that was owed didn't fit. LeftOut are the entries that the
// batch sets aside. So whoever only replays the log needs nothing but this.
type Body struct {
	Entries  []string      `json:"entries"`
	Only     *order.Place  `json:"only,omitempty"`
	Steps    []Beacon      `json:"steps"`
	Ends     int           `json:"ends"`
	Unclosed bool          `json:"unclosed,omitempty"`
	LeftOut  []order.Place `json:"left_out"`
	// Cuts is how often the batch's limits were cut after turns that came to nothing.
	Cuts int `json:"cuts"`
	// Notes is what the notes in the proof say of the seats.
	Notes Notes `json:"notes,omitzero"`
}

// Tried is a batch that came to nothing, as far as it shows which entry it held.
type Tried struct {
	Header Header `json:"header"`
	Body   Body   `json:"body"`
}

// Proof is what makes a batch valid in its view: the parent's certificate, a skip certificate for every view between, and
// for a batch with steps the notes of a quorum that was awake. Before are turns of the epochs that were given up since the
// newest batch, those that the limits count.
type Proof struct {
	Parent []Signed   `json:"parent"`
	Skips  [][]Signed `json:"skips"`
	Here   []Signed   `json:"here"`
	Tried  []Tried    `json:"tried"`
	Watch  []Note     `json:"watch,omitempty"`
	Before []Failed   `json:"before,omitempty"`
	// Closing are empty batches after the one that ended the epoch before, for an epoch's first batch: it owes what their
	// votes list too. Seats can hold different ones, so a batch is judged by those it brings, and may bring none.
	Closing []Closing `json:"closing,omitempty"`
}

// Closing is an empty batch after the one that ends an epoch, with its votes.
type Closing struct {
	Header Header   `json:"header"`
	Votes  []Signed `json:"votes"`
}

const maxClosing = 4 // in one proof, the first ones

// Failed is a turn that was skipped, with the batches that its seats refused.
type Failed struct {
	Epoch EpochName `json:"epoch"`
	Skips []Signed  `json:"skips"`
	Tried []Tried   `json:"tried,omitempty"`
}

// Onward is where more than half of an epoch's seats go on without the rest: from which batch, or the epoch's start, where
// the log stands after it, and with whom. Its hash begins the next epoch, and covers no signatures, since those could be
// gathered in another way.
type Onward struct {
	EpochName
	Batch ID `json:"batch"`
	Head
	Seats []Seat `json:"seats"`
	// All says that nobody is left out: everyone who has a seat signs, though some lost their records. Keys are the entries
	// that name the seat keys of those from now on.
	All  bool    `json:"all,omitempty"`
	Keys []Entry `json:"keys,omitempty"`
	// Alone says that one of two seats goes on without the other, with the newest round that it has.
	Alone *Beacon `json:"alone,omitempty"`
	// Idle says that the other answered and did none of its seat's work. Then an answer alone doesn't bring it back.
	Idle bool `json:"idle,omitempty"`
}

// plain says whether it is the next epoch as the log has it, after the batch that ends this one. It names no seats.
func (o Onward) plain() bool { return len(o.Seats) == 0 }

// ID names it.
func (o Onward) ID() ID { return hashOf("onward", o) }

// Text is a start as the entry that gives a log up names it.
func (o Onward) Text() string {
	b, err := proto.Canonical(o)
	if err != nil {
		panic(err) // it has no field that could fail
	}
	return string(b)
}

// ReadOnward reads a start of one or of both of two seats, which has only one way to be written.
func ReadOnward(text string) (o Onward, err error) {
	if err := json.Unmarshal([]byte(text), &o); err != nil {
		return o, err
	}
	if o.Text() != text || (o.Alone != nil) == o.All || o.Alone != nil && len(o.Seats) != 1 {
		return o, errors.New("it isn't a start of one seat alone, or of everyone")
	}
	return o, nil
}

// People are those who go on with it.
func (o Onward) People() (out []string) {
	for _, s := range o.Seats {
		out = append(out, s.Person)
	}
	return out
}

// Batch is a leader's proposal.
type Batch struct {
	Header Header `json:"header"`
	Body   Body   `json:"body"`
	Proof  Proof  `json:"proof"`
	Sig    []byte `json:"sig"`
}

// Led is what a view's leader signed of a batch.
type Led struct {
	Header Header `json:"header"`
	Sig    []byte `json:"sig"`
}

// Twice is what one key signed in one view and no honest seat does: two votes or two finals for different batches, a
// final and a skip, or two batches. An honest seat signs a batch only in its own turn, so nobody has to know whose it was.
type Twice struct {
	Epoch  EpochName `json:"epoch"`
	Signed []Signed  `json:"signed,omitempty"`
	Led    []Led     `json:"led,omitempty"`
}

// Check says why it proves nothing against the holder of a key.
func (t Twice) Check(swarm string, key ed25519.PublicKey, verify func(key ed25519.PublicKey, statement, sig []byte) bool) error {
	if t.Epoch.Swarm != swarm {
		return errors.New("it is about another swarm")
	}
	var text, sig [][]byte
	switch {
	case len(t.Signed) == 2 && len(t.Led) == 0:
		x, y := t.Signed[0], t.Signed[1]
		if !x.contradicts(y) || !x.listless() || !y.listless() {
			return errors.New("an honest seat may sign both")
		}
		text, sig = [][]byte{x.Statement(t.Epoch), y.Statement(t.Epoch)}, [][]byte{x.Sig, y.Sig}
	case len(t.Led) == 2 && len(t.Signed) == 0:
		x, y := t.Led[0], t.Led[1]
		if x.Header.EpochName != t.Epoch || y.Header.EpochName != t.Epoch || x.Header.View != y.Header.View || x.Header == y.Header {
			return errors.New("an honest seat may lead both")
		}
		text, sig = [][]byte{x.Header.Statement(), y.Header.Statement()}, [][]byte{x.Sig, y.Sig}
	default:
		return errors.New("it holds no two of one sort")
	}
	for i := range text {
		if !verify(key, text[i], sig[i]) {
			return errors.New("the key didn't sign both")
		}
	}
	return nil
}

// Kind is what a signature of a seat says.
type Kind string

const (
	Vote  Kind = "vote"  // this batch is valid, and the only one I vote for in this view
	Final Kind = "final" // this batch has its votes, and I never skip its view
	Skip  Kind = "skip"  // I give this view up, and never sign final in it
	Here  Kind = "here"  // I'm awake, and won't skip this view for a while after Round

	// Those who go on without the rest sign these, and a vote, a final or a skip with an attempt in place of a view.
	Joins  Kind = "join"  // I sign nothing more in this epoch's views
	Moves  Kind = "moved" // this batch ends the epoch and is final, and I hadn't joined
	Starts Kind = "start" // in this attempt, which I lead, I propose to go on from there
	Alone  Kind = "alone" // I go on from there without the other of two seats, and sign nothing more in this epoch
	Holds  Kind = "holds" // I hold the votes for it, saw no other in this attempt, and never skip it
)

// Saw is what a seat that skips says of the batch it saw in that view.
type Saw string

const (
	Nothing Saw = ""
	Late    Saw = "late"    // it came too late
	Slow    Saw = "slow"    // it came in time, and checking it took too long
	Invalid Saw = "invalid" // the rules refuse it
)

// Notes is what a batch's notes say of the seats, by person: whom they put out, as silent or as idle, whose present seat key
// doesn't answer, who comes back, and who of those signed that it is ready.
type Notes struct {
	Silent  []string `json:"silent,omitempty"`
	Idle    []string `json:"idle,omitempty"`
	KeyGone []string `json:"key_gone,omitempty"`
	Back    []string `json:"back,omitempty"`
	Ready   []string `json:"ready,omitempty"`
}

// moves says whether they change who holds a seat.
func (n Notes) moves() bool { return len(n.Silent)+len(n.Idle)+len(n.Back) > 0 }

func (n Notes) empty() bool { return !n.moves() && len(n.Ready)+len(n.KeyGone) == 0 }

// IsZero has notes that hold empty lists written as none, as they are once read back. Or else the batch had another hash then.
func (n Notes) IsZero() bool { return n.empty() }

// What is what a seat noticed of someone's program.
type What string

const (
	IsSilent  What = "silent" // it hasn't answered
	IsIdle    What = "idle"   // it answers, and does none of its seat's work
	KeySilent What = "key"    // nothing answers that holds its present seat key
	IsBack    What = "back"   // it answers, with its present seat key, for a minute
)

// Note is what a seat noticed of someone's program. It names no epoch: it counts by its round, while its signer's seat has
// that key. Watched is for how many rounds this has been so. Ready is the size of the log on which the person signed that
// it is ready, if it has to. Key is the seat key that doesn't answer.
type Note struct {
	Seat    string `json:"seat"`
	About   string `json:"about"`
	What    What   `json:"what"`
	Watched uint64 `json:"watched,omitempty"`
	Ready   int64  `json:"ready,omitempty"`
	Round   uint64 `json:"round"`
	Key     []byte `json:"key,omitempty"`
	Sig     []byte `json:"sig"`
}

func (n Note) statement(swarm string) []byte {
	n.Sig = nil
	return statement("watch", struct {
		Swarm string `json:"swarm"`
		Note  Note   `json:"note"`
	}{swarm, n})
}

// Return is someone without a seat whose program answers. Ready is the size of the log it signed that it is ready on, if it did.
type Return struct {
	Person string `json:"person"`
	Ready  int64  `json:"ready,omitempty"`
}

// Signed is one signature of a seat. List and Back travel beside a vote or a skip, which covers their hash: the entries
// its signer is owed, and who was back at round At.
type Signed struct {
	Kind Kind   `json:"kind"`
	Seat string `json:"seat"`
	View uint64 `json:"view"`
	// Attempt is set in place of View while seats go on without the rest. Batch is an Onward then.
	Attempt uint64   `json:"attempt,omitempty"`
	Batch   ID       `json:"batch,omitzero"`
	Owed    ID       `json:"owed,omitzero"`
	Saw     Saw      `json:"saw,omitempty"`
	Round   uint64   `json:"round,omitempty"`
	List    []string `json:"list,omitempty"`
	Back    []Return `json:"back,omitempty"`
	At      uint64   `json:"at,omitempty"`
	// New is the entry that names a new seat key, beside the join that this key signs in place of the lost one. The join's
	// Batch is its hash.
	New *Entry `json:"new,omitempty"`
	Sig []byte `json:"sig"`
	// by is the new seat key that signed it, or "" for the one that the epoch began with.
	by string
}

// Statement is what the signature covers.
func (s Signed) Statement(e EpochName) []byte {
	return statement(string(s.Kind), struct {
		EpochName
		View    uint64 `json:"view"`
		Attempt uint64 `json:"attempt,omitempty"`
		Batch   ID     `json:"batch,omitzero"`
		Owed    ID     `json:"owed_hash,omitzero"`
		Saw     Saw    `json:"saw,omitempty"`
		Round   uint64 `json:"round,omitempty"`
	}{e, s.View, s.Attempt, s.Batch, s.Owed, s.Saw, s.Round})
}

// onward says whether it is about going on without the rest.
func (s Signed) onward() bool {
	return s.Attempt > 0 || s.Kind == Joins || s.Kind == Moves || s.Kind == Alone
}

// wellFormed says whether s has the fields of its kind and no others, so that one statement has one form.
func (s Signed) wellFormed() bool {
	if s.New != nil && s.Kind != Joins {
		return false
	}
	if s.onward() {
		switch s.Kind {
		case Joins:
			if s.Attempt > 0 || s.Batch != s.New.hash() {
				return false
			}
		case Skip:
			if s.Batch != (ID{}) {
				return false
			}
		case Moves, Alone:
			if s.Batch == (ID{}) || s.Attempt > 0 {
				return false
			}
		case Starts, Vote, Holds, Final:
			if s.Batch == (ID{}) {
				return false
			}
		default:
			return false
		}
		return s.View == 0 && s.Saw == Nothing && s.Round == 0 && s.Owed == ID{} && s.listless()
	}
	if s.View == 0 {
		return false
	}
	if len(s.List) > order.MaxListed || len(s.Back) > maxBack {
		return false
	}
	switch s.Kind {
	case Vote:
		return s.Batch != ID{} && s.Saw == Nothing && s.Round == 0 && s.Owed == s.lists()
	case Final:
		return s.Batch != ID{} && s.Saw == Nothing && s.Round == 0 && s.Owed == ID{} && s.listless()
	case Skip:
		saw := s.Saw == Late || s.Saw == Slow || s.Saw == Invalid
		return (saw || s.Saw == Nothing) && saw == (s.Batch != ID{}) && s.Round == 0 && s.Owed == s.lists()
	case Here:
		return s.Batch == ID{} && s.Saw == Nothing && s.Round > 0 && s.Owed == ID{} && s.listless()
	}
	return false
}

func (s Signed) listless() bool { return s.List == nil && s.Back == nil && s.At == 0 }

// lists is the hash of what travels with it.
func (s Signed) lists() ID {
	if s.listless() {
		return ID{}
	}
	return hashOf("owed", struct {
		Entries []string `json:"entries,omitempty"`
		Back    []Return `json:"back,omitempty"`
		At      uint64   `json:"at"`
	}{s.List, s.Back, s.At})
}

// same says whether two signatures say the same, whatever lists travel with them.
func (s Signed) same(t Signed) bool {
	return s.Kind == t.Kind && s.Seat == t.Seat && s.View == t.View && s.Attempt == t.Attempt && s.Batch == t.Batch && s.Owed == t.Owed &&
		s.Saw == t.Saw && s.Round == t.Round
}

// contradicts says whether the two prove that their signer is dishonest.
func (s Signed) contradicts(t Signed) bool {
	if s.Seat != t.Seat || s.View != t.View || s.Attempt != t.Attempt {
		return false
	}
	if s.Attempt > 0 {
		if s.Kind == Skip || t.Kind == Skip {
			return s.Kind == Final || s.Kind == Holds || t.Kind == Final || t.Kind == Holds
		}
		return (s.Kind == t.Kind || s.Kind != Starts && t.Kind != Starts) && s.Batch != t.Batch
	}
	return s.Kind == t.Kind && (s.Kind == Vote || s.Kind == Final || s.Kind == Moves || s.Kind == Alone) && s.Batch != t.Batch ||
		s.Kind == Final && t.Kind == Skip || s.Kind == Skip && t.Kind == Final
}

func statement(kind string, v any) []byte {
	b, err := proto.Canonical(v)
	if err != nil {
		panic(err) // only this package's own types come here
	}
	return append([]byte("oas8/"+kind+"\n"), b...)
}

func hashOf(kind string, v any) ID { return sha256.Sum256(statement(kind, v)) }

// Statement is what its leader signs of a batch.
func (h Header) Statement() []byte { return statement("batch", h) }

// ID is the batch's id.
func (h Header) ID() ID { return hashOf("batch", h) }

// SeatsHash names a set of seats.
func SeatsHash(seats []Seat) ID { return hashOf("seats", seats) }

// Ask asks the other seats for the newest signatures of the asker that they hold, and for their own. Nonce is new each
// time, so an old answer can't stand in for a new one.
type Ask struct {
	Nonce ID `json:"nonce"`
	// Final is the asker's newest final view, and View the one it is in, so that whoever is ahead hands over what it lacks.
	Final uint64 `json:"final"`
	View  uint64 `json:"view"`
}

// Answer answers an Ask of Seat To: what it signed last, the newest batch that it led, and what the one who answers signed
// last. It is signed with the machine key.
type Answer struct {
	Nonce ID       `json:"nonce"`
	To    string   `json:"to"`
	Yours []Signed `json:"yours"`
	Led   *Led     `json:"led,omitempty"`
	Mine  []Signed `json:"mine"`
	Sig   []byte   `json:"sig"`
}

func (a Answer) statement(e EpochName, from string) []byte {
	a.Sig = nil
	return statement("answer", struct {
		EpochName
		From   string `json:"from"`
		Answer Answer `json:"answer"`
	}{e, from, a})
}

// Ping asks whether someone's program runs, and says where the asker is.
type Ping struct {
	Nonce ID `json:"nonce"`
	At
}

// At is where a program is in the log: its epoch, its newest final view, and the view it is in.
type At struct {
	Epoch EpochName `json:"epoch"`
	Final uint64    `json:"final"`
	View  uint64    `json:"view"`
}

// Pong answers a Ping of To, and is signed with the machine key that the log names for Person. Key is the seat key that
// the log names for it, if this machine can sign with that. Mine is its newest work as a seat, in epoch Worked.
type Pong struct {
	Nonce  ID                `json:"nonce"`
	To     string            `json:"to"`
	Person string            `json:"person"`
	Key    ed25519.PublicKey `json:"key,omitempty"`
	At
	Worked EpochName `json:"worked,omitzero"`
	Mine   []Signed  `json:"mine,omitempty"`
	Ready  *Ready    `json:"ready,omitempty"`
	Sig    []byte    `json:"sig"`
}

func (p Pong) statement(swarm string) []byte {
	p.Sig = nil
	return statement("pong", struct {
		Swarm string `json:"swarm"`
		Pong  Pong   `json:"pong"`
	}{swarm, p})
}

// Ready says that the program with this seat key runs and has the log up to Size. It is signed with that key.
type Ready struct {
	Size int64  `json:"size"`
	Root ID     `json:"root"`
	Sig  []byte `json:"sig"`
}

func (r Ready) statement(swarm string) []byte {
	return statement("ready", struct {
		Swarm string `json:"swarm"`
		Size  int64  `json:"size"`
		Root  ID     `json:"root"`
	}{swarm, r.Size, r.Root})
}

// Want asks for batches and entries by id.
type Want struct {
	Batches []ID     `json:"batches,omitempty"`
	Entries []string `json:"entries,omitempty"`
}

// Message is what seats send each other. Every part is checked by itself, so anyone may pass one on. Epoch is that of its
// batches, signatures and questions.
type Message struct {
	Epoch   EpochName `json:"epoch"`
	Batches []Batch   `json:"batches,omitempty"`
	Signed  []Signed  `json:"signed,omitempty"`
	Entries []Entry   `json:"entries,omitempty"`
	Beacon  *Beacon   `json:"beacon,omitempty"`
	// Newest says that Beacon is the newest round by the sender's count, or the one before, and that the sender trusts its count. Only such a
	// round tells a seat that just woke where the beacon is.
	Newest bool     `json:"newest,omitempty"`
	Ask    *Ask     `json:"ask,omitempty"`
	Answer *Answer  `json:"answer,omitempty"`
	Want   *Want    `json:"want,omitempty"`
	Ping   *Ping    `json:"ping,omitempty"`
	Pong   *Pong    `json:"pong,omitempty"`
	Notes  []Note   `json:"notes,omitempty"`
	On     []Onward `json:"on,omitempty"`
	Failed []Failed `json:"failed,omitempty"` // of epochs given up
	// Seek asks anyone who can be reached for starts of seats that went on alone. Whoever has kept those that came with it
	// gives it back as Sought, with those it knows.
	Seek   *ID `json:"seek,omitempty"`
	Sought *ID `json:"sought,omitempty"`
}

// Entry is an entry with its text, and the id that its bytes give.
type Entry struct {
	ID  string `json:"id"`
	Raw []byte `json:"raw"`
}

func (e *Entry) hash() ID {
	if e == nil {
		return ID{}
	}
	return sha256.Sum256(e.Raw)
}

// Log is a swarm's log after a batch. It never changes: what a batch makes of it is another Log.
type Log interface {
	// Head is where it stands.
	Head() Head
	// Next is the place of author's next entry, and the id of the one before it.
	Next(author string) (n uint64, prev string)
	// Read is what the order needs to know of an entry, or why no batch on this log may hold it. Everything but its place in its
	// author's chain is judged here, so what an earlier entry of the same batch changes doesn't count. What the batch sets
	// aside does: its author may have to wait.
	Read(e Entry, aside []order.Place) (order.Waiting, error)
	// StepDue is the round from which a step of the clock is due, if something needs one.
	StepDue() (round uint64, ok bool)
	// CloseDue says whether something has come to its end and isn't closed.
	CloseDue() bool
	// Ended says whether the epoch ends with this batch: after it only empty batches follow.
	Ended() bool
	// GivenUp says that its people gave it up for another log, so that none follow at all.
	GivenUp() bool
	// Seats is who holds the seats after the batch, by person, and begins the next epoch if this one ends with it.
	Seats() []Seat
	// Spots is everyone with a place for a machine, by person.
	Spots() []Spot
	// DropAfter is how many rounds a seat may be silent or idle before it goes.
	DropAfter() uint64
	// StopLimit is how many rounds a log may stand still while leaders are silent without anything being wrong.
	StopLimit() uint64
	// Epoch is the number of the epoch that the next batch belongs to, unless it only closes the one before.
	Epoch() uint64
	// GoOn is the log as the next epoch has it in which the people of a start hold the seats, and the others don't any more.
	// Beside them go those whose new seat key one of its entries names, unless that puts them out.
	GoOn(o Onward) (Log, error)
	// NewKey is whose seat key an entry replaces, and by which, if it may once nothing answers with the present one.
	NewKey(e Entry) (person string, key ed25519.PublicKey, err error)
	// Count leaves of what notes say what would count in a batch with a step to round.
	Count(n Notes, round uint64) Notes
	// Order is what the next epoch's order of leaders is drawn from: the randomness of the newest daily boundary.
	Order() []byte
	// First is who of these people has had a vote for longest, and MayBeAlone says whether the swarm goes on with one seat.
	// Fewest is how many seats the swarm goes on with at least.
	First(people []string) string
	MayBeAlone() bool
	Fewest() int
	// Root is the log's root at a size it has had.
	Root(size int64) (ID, bool)
}

// Spot is a person's place: the machine and the seat key that the log names for it, whether it has a seat and may have one,
// and, for who lost it by doing none of its work, the size of the log that it has to be ready on.
type Spot struct {
	Seat
	Seated, May bool
	Went        bool // it left the seat it had by itself
	ReadyDue    int64
}

// Work is a batch to run on a log: its entries in order, those set aside before them, the ends it closes, and the steps.
// For a leader's own batch Build is set, and Steps has the newest round alone: whoever runs it adds the others that the
// step needs.
type Work struct {
	Batch   ID
	Turn    Turn // says which of a leader's own batches it is, and comes back with the result
	On      Log
	Entries []Entry
	Aside   []order.Place
	Ends    int
	// Unclosed says that closing waits, since an urgent entry that was owed didn't fit.
	Unclosed bool
	Steps    []Beacon
	// Notes is what the notes say of the seats, and Due who has to come back, if they may. Of a leader's own batch,
	// whoever runs it leaves out the notes that don't count.
	Notes Notes
	Due   Notes
	Build bool
}

// Turn is a view of an epoch.
type Turn struct{ Epoch, View uint64 }

// Event is something that happened. Now is the time the computer has been awake, and Round the beacon's round that is
// due by the computer's own clock, which tells only that the computer slept.
type Event struct {
	Now   time.Duration
	Round uint64
	// At most one of these is set. With none, time has passed.
	From    string // the seat that Message came from, or "" for someone else
	Message *Message
	Beacon  *Beacon       // one whose signature was checked, and the newest that any of the beacon's servers had
	Asked   time.Duration // when they were asked for it
	Entry   *Entry        // one from this machine's own members
	Ran     *Ran
}

// Ran is what came of a Work.
type Ran struct {
	Batch ID
	Turn  Turn
	Log   Log
	Steps []Beacon
	Notes Notes
	Err   error
}

// Effect is something to do. Those of one call are done in order, each only once the one before is done: Save and Drop
// once they are on the disk.
type Effect struct {
	// Save puts Data on the disk under this name, or with Data nil removes it. A record is Key's, and each key has its own.
	Save string
	Data []byte
	// Raise puts a number beside Key's record, where no backup takes it.
	Raise uint64
	Key   ed25519.PublicKey
	// Send goes to seat To, or to all others with To "".
	Send *Message
	To   string
	Run  *Work
	// Final is what became final, to be kept for good.
	Final *Finality
	// Retired says why this seat's key signs nothing any more. The machine has to name another.
	Retired string
	// Caught is a seat that Twice proves dishonest.
	Caught string
	Twice  *Twice
	// Split is how others went on, if that leaves out what is final here. Then this program signs nothing any more, and
	// people have to choose.
	Split *Onward
	// Missing is a batch that a single seat signed before it lost its record, and that nobody it reached has handed over. It
	// goes on once someone does.
	Missing ID
	// Apart is another log beside this one, since one of two seats went on alone.
	Apart *Other
	// WakeAt is when to call again if nothing happens before.
	WakeAt time.Duration
}

// Finality is a run of batches that are final, in order, each with its entries, and for the last one both certificates and
// the log after it. With End the last batch of the epoch is final, and the epoch is over once End has Released. Where more than half went on without
// the rest, End has their signatures in place of Cert and Votes, and there may be no batches.
type Finality struct {
	Epoch   EpochName
	Batches []Full
	// Tail is the empty batches after the one that ends the epoch, if its certificates are those of the last of them. They are
	// kept for whoever lags behind, and aren't in the log.
	Tail  []Full
	Cert  []Signed
	Votes []Signed
	Log   Log
	End   *Start
}

// last is the batch that its certificates are for.
func (f *Finality) last() Full {
	if len(f.Tail) > 0 {
		return f.Tail[len(f.Tail)-1]
	}
	if len(f.Batches) > 0 {
		return f.Batches[len(f.Batches)-1]
	}
	return Full{Batch: f.End.Batch}
}

// Over says whether the next epoch may begin.
func (f *Finality) Over() bool { return f.End != nil && (f.End.On != nil || f.End.Released != nil) }

// Full is a batch with its entries.
type Full struct {
	Batch   Batch   `json:"batch"`
	Entries []Entry `json:"entries"`
}

// Start is where an epoch starts: a batch of the epoch before, with its votes and that epoch's seats. Or else On, with the
// finals of those who went on, how often the limits of the newest batch before were cut, and the epochs given up since.
type Start struct {
	Epoch EpochName `json:"epoch"`
	Batch Batch     `json:"batch"`
	Seats []Seat    `json:"seats"`
	Order []byte    `json:"order,omitempty"`
	Votes []Signed  `json:"votes"`
	// Closing are the empty batches after Batch up to the one that showed this seat that it is final.
	Closing []Closing `json:"closing,omitempty"`
	On      *Onward   `json:"on,omitempty"`
	Finals  []Signed  `json:"finals,omitempty"`
	// Released is what let the next epoch begin after Batch: that more than half of the seats moved, or their finals for it.
	Released []Signed `json:"released,omitempty"`
	Cuts     int      `json:"cuts,omitempty"`
	Gone     []Gone   `json:"gone,omitempty"`
}

// Gone is an epoch that was given up, whose turns after this view led to no batch that counts.
type Gone struct {
	Epoch EpochName `json:"epoch"`
	Seats []Seat    `json:"seats"`
	Order []byte    `json:"order"`
	After uint64    `json:"after"`
}

// id is what the next epoch's name has of it.
func (s Start) id() ID {
	if s.On != nil {
		return s.On.ID()
	}
	return s.Batch.Header.ID()
}

// cuts is how often the limits were cut before the next epoch's first batch.
func (s Start) cuts() int {
	if s.On != nil {
		return s.Cuts
	}
	return s.Batch.Body.Cuts
}

// Config is an epoch as one seat sees it.
type Config struct {
	Epoch EpochName
	Seats []Seat
	// Order is what the order of leaders is drawn from: the randomness of the newest daily boundary.
	Order []byte
	// Base is the log that the epoch starts from, From the batch that made it, unless this is the log's first epoch, and
	// Final the newest finality of this epoch that was kept, if any.
	Base  Log
	From  *Start
	Final *Finality
	// Asked says that this computer has run since before the epoch, and had its answers, so that it knows what it signed.
	Asked bool
	// Me is this seat's person, or "" for a member without one, who follows and signs nothing.
	Me string
	// Sign signs with a seat key that this computer holds.
	Sign func(key ed25519.PublicKey, statement []byte) []byte
	// Answer signs with the machine's key.
	Answer func(statement []byte) []byte
	Verify func(key ed25519.PublicKey, statement, sig []byte) bool
	// Whole says whether an entry is what its id names, with everything that goes with it. It needn't be a good one.
	Whole func(Entry) bool
	// Old gives a batch that is final, by id, for whoever lags behind.
	Old func(ID) (Full, bool)
	// Logged says whether an entry is in the log up to the newest Final.
	Logged func(id string) bool
	// Disk is what was saved, with NewRecord's record at least, and Raised the number beside the record.
	Disk   map[string][]byte
	Raised uint64
	// Now is the time at which the program starts, by the clock of its events. Nothing it finds has waited for longer.
	Now  time.Duration
	Rand io.Reader
	// Kept is this computer's record for a seat key, and the number beside it. Without a record it can't sign with that key.
	Kept func(key ed25519.PublicKey) (record []byte, raised uint64)
	// Wants says whether this computer wants a seat. Without that it keeps the one it has until the others take it out.
	Wants func() bool
	// Watch is what this computer has noticed of the others' programs, from one epoch to the next.
	Watch *Watch
}

// Leaders is the order in which seats lead, from view 1 on, by index. Nobody picks it, and every history of the epoch has
// the same. Nobody leads for an empty seat.
func Leaders(e EpochName, seats []Seat, from []byte) []int {
	if len(from) == 0 {
		from = e.Start[:]
	}
	key := make([]ID, len(seats))
	out := make([]int, len(seats))
	for i, s := range seats {
		key[i], out[i] = hashOf("leader", struct {
			From   string `json:"from"`
			Epoch  uint64 `json:"epoch"`
			Person string `json:"person"`
		}{hex.EncodeToString(from), e.Number, s.Person}), i
	}
	slices.SortFunc(out, func(a, b int) int {
		return cmp.Or(bytes.Compare(key[a][:], key[b][:]), cmp.Compare(seats[a].Person, seats[b].Person))
	})
	return slices.DeleteFunc(out, func(i int) bool { return len(seats[i].Key) == 0 })
}
