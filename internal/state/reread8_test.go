package state

import (
	"bytes"
	"encoding/json"
	"math/rand"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/filltest"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// A replica that reads its state back has to have the same root as one that never stopped, whatever lists in it are empty.
func TestTheStateIsTheSameOnceReadBack(t *testing.T) {
	g := rand.New(rand.NewSource(1))
	for range 300 {
		stateOnceRead(t, g.Intn)
	}
	for n := range 4 {
		stateOnceRead(t, func(of int) int { return min(n, of-1) })
	}
}

func FuzzTheStateIsTheSameOnceReadBack(f *testing.F) {
	f.Add([]byte{1, 1, 1, 1, 1, 1, 1, 1})
	f.Fuzz(func(t *testing.T, data []byte) { stateOnceRead(t, filltest.From(data)) })
}

func stateOnceRead(t *testing.T, next func(n int) int) {
	t.Helper()
	s := New()
	filltest.Fill(s, next)
	one, err := proto.Canonical(s)
	if err != nil {
		t.Fatal(err)
	}
	back := New()
	if err := json.Unmarshal(one, back); err != nil {
		t.Fatal(err)
	}
	two, err := proto.Canonical(back)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(one, two) {
		at := 0
		for at < min(len(one), len(two)) && one[at] == two[at] {
			at++
		}
		t.Fatalf("it changes once read back: %.200s\nbecomes %.200s", one[max(0, at-80):], two[max(0, at-80):])
	}
}
