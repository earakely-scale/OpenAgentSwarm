package agree

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/filltest"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// written are all types that seats send, sign or save. An empty list and none have to be the same to every hash and signature
// over them. Or else a seat refuses after a restart what it saved itself.
var written = map[string]func(next func(n int) int) error{
	"message": sameOnceRead[Message](),
	"full":    sameOnceRead[Full](),
	"start":   sameOnceRead[Start](),
	"lone":    sameOnceRead[Lone](),
	"record":  sameOnceRead[record](),
	"twice":   sameOnceRead[Twice](),
	"failed":  sameOnceRead[Failed](),
	"entry":   sameOnceRead[Entry](),
	"header":  sameOnceRead(func(h Header) any { return h.ID() }),
	"body":    sameOnceRead(func(b Body) any { return hashOf("body", b) }),
	"proof":   sameOnceRead(func(p Proof) any { return hashOf("proof", p) }),
	"seats":   sameOnceRead(func(s []Seat) any { return SeatsHash(s) }),
	"onward":  sameOnceRead(func(o Onward) any { return o.ID() }, func(o Onward) any { return o.plain() }),
	"signed": sameOnceRead(func(s Signed) any { return string(s.Statement(EpochName{})) }, func(s Signed) any { return s.lists() },
		func(s Signed) any { return s.New.hash() }, func(s Signed) any { return s.wellFormed() }),
	"note":   sameOnceRead(func(n Note) any { return string(n.statement("")) }),
	"answer": sameOnceRead(func(a Answer) any { return string(a.statement(EpochName{}, "")) }),
	"pong":   sameOnceRead(func(p Pong) any { return string(p.statement("")) }),
	"ready":  sameOnceRead(func(r Ready) any { return string(r.statement("")) }),
	"notes":  sameOnceRead(func(n Notes) any { return n.empty() }),
}

func sameOnceRead[T any](says ...func(v T) any) func(next func(n int) int) error {
	return func(next func(n int) int) error {
		var v T
		filltest.Fill(&v, next)
		data, err := proto.Canonical(v)
		if err != nil {
			return err
		}
		back, err := Decode[T](data)
		if err != nil {
			return fmt.Errorf("%w: %s", err, data)
		}
		for i, say := range says {
			if x, y := say(v), say(back); x != y {
				return fmt.Errorf("it says %v, and %v once read back (%d): %s", x, y, i, data)
			}
		}
		return nil
	}
}

func TestTheSameOnceReadBack(t *testing.T) {
	for name, same := range written {
		t.Run(name, func(t *testing.T) {
			g := rand.New(rand.NewSource(1))
			for range 3000 {
				if err := same(g.Intn); err != nil {
					t.Fatal(err)
				}
			}
			for n := range 4 { // none, all empty, and all with one and with two
				if err := same(func(of int) int { return min(n, of-1) }); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func FuzzTheSameOnceReadBack(f *testing.F) {
	f.Add([]byte{1, 1, 1, 1, 1, 1, 1, 1})
	f.Fuzz(func(t *testing.T, data []byte) {
		for name, same := range written {
			if err := same(filltest.From(data)); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
		}
	})
}

// What can't be read back as it was written stops the seat before it signs.
func TestWhatDoesntReadBackStopsTheSeat(t *testing.T) {
	type inner struct {
		List []string `json:"list,omitempty"`
	}
	type outer struct {
		Inner inner `json:"inner,omitzero"`
	}
	stops := func(what string, encode func()) {
		t.Helper()
		defer func() {
			if err, _ := recover().(error); err == nil || !strings.Contains(err.Error(), "can't be read back") {
				t.Errorf("%s: it went on: %v", what, err)
			}
		}()
		encode()
	}
	Encode(outer{inner{[]string{"a"}}})
	Encode(outer{})
	stops("an empty list", func() { Encode(outer{inner{[]string{}}}) })
	Encode(Header{View: 1 << 53})
	stops("a number that is rounded", func() { Encode(Header{View: 1<<53 + 1}) })
	Encode(Seat{Person: "\ufffd"})
	stops("text that is no UTF-8", func() { Encode(Seat{Person: "a\xff"}) })
	stops("such text further in", func() { Encode(Full{Batch: Batch{Body: Body{Notes: Notes{Back: []string{"a", "\xff"}}}}}) })
	Encode(record{Signed: []Signed{{Kind: Joins, by: "\xff"}}}) // a key in memory, which isn't written
}

// Nothing is read in a second form.
func TestOneFormOnly(t *testing.T) {
	good := string(Encode(Body{Entries: []string{"a"}}))
	if _, err := Decode[Body]([]byte(good)); err != nil {
		t.Fatal(err)
	}
	for name, bad := range map[string]string{
		"empty notes":     strings.Replace(good, `"steps"`, `"notes":{},"steps"`, 1),
		"an empty list":   strings.Replace(good, `"steps"`, `"notes":{"silent":[]},"steps"`, 1),
		"a false":         strings.Replace(good, `}`, `,"unclosed":false}`, 1),
		"an unknown one":  strings.Replace(good, `}`, `,"z":1}`, 1),
		"one twice":       strings.Replace(good, `{`, `{"cuts":0,`, 1),
		"upper case":      strings.Replace(good, `"cuts"`, `"Cuts"`, 1),
		"a space":         good + " ",
		"another order":   strings.Replace(strings.Replace(good, `"cuts":0,`, ``, 1), `}`, `,"cuts":0}`, 1),
		"more than one":   good + good,
		"another number":  strings.Replace(good, `"cuts":0`, `"cuts":0e1`, 1),
		"a needless code": strings.Replace(good, `"a"`, `"\u0061"`, 1),
	} {
		if bad == good {
			t.Fatalf("%s: the text is the same", name)
		}
		if _, err := Decode[Body]([]byte(bad)); err == nil {
			t.Errorf("%s was read: %s", name, bad)
		}
	}
}

// Whatever is read is in the form that it is written in, and has one hash.
func FuzzDecode(f *testing.F) {
	f.Add(Encode(Message{Batches: []Batch{{Body: Body{Entries: []string{"a"}, Notes: Notes{Ready: []string{"b"}}}}}, On: []Onward{{All: true}}}))
	f.Add([]byte(`{"epoch":{"epoch":1,"start":"","swarm":""},"batches":[]}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		m, err := Decode[Message](data)
		if err != nil {
			return
		}
		if !bytes.Equal(Encode(m), data) {
			t.Fatal("it was read, and is written in another form")
		}
		raw, _ := json.Marshal(m)
		again, err := filltest.Reread(m)
		if err != nil {
			t.Fatal(err)
		}
		if b, _ := json.Marshal(again); !bytes.Equal(raw, b) {
			t.Fatal("it changes once read back")
		}
	})
}
