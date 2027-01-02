package ledger

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"math/rand"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/agree"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

func TestWhatAnEntryIs(t *testing.T) {
	s := newSim(t, 1, options{seats: 1}, first(t))
	l, a := s.base, s.authors[1]
	text := `{"title":"a < b && c > d"}`
	h := sha256.Sum256([]byte(text))
	signed := func(action map[string]any) proto.Message {
		m, err := proto.NewMessage("", action, "")
		must(t, err)
		must(t, proto.Sign(&m, proto.Meta{Swarm: l.State().SwarmID, Author: a.id, N: a.n + 1, Prev: a.last, Seen: state.Head(l.Head().Size, l.Head().Root)}, a.key))
		return m
	}
	named := signed(map[string]any{"oas": "task.create", "text": state.TextRef{Hash: "sha256:" + hex.EncodeToString(h[:]), Size: int64(len(text))}})
	bare := signed(map[string]any{"oas": "member.leave"})
	pack := func(m proto.Message, text *string) agree.Entry {
		e, err := Pack(m, text)
		must(t, err)
		return e
	}
	with := func(e agree.Entry, edit func([]byte) []byte) agree.Entry {
		return agree.Entry{ID: e.ID, Raw: edit(bytes.Clone(e.Raw))}
	}
	other, good := text+" ", pack(named, &text)
	formless := signed(map[string]any{"oas": "task.create", "text": "words"})
	for name, c := range map[string]struct {
		e           agree.Entry
		whole, good bool
	}{
		"with its text":       {good, true, true},
		"without a text":      {pack(bare, nil), true, true},
		"its text missing":    {pack(named, nil), false, false},
		"another text":        {pack(named, &other), false, false},
		"a text it has not":   {pack(bare, &text), false, false},
		"nothing":             {agree.Entry{ID: good.ID}, false, false},
		"junk":                {agree.Entry{ID: good.ID, Raw: []byte("junk")}, false, false},
		"another's bytes":     {agree.Entry{ID: good.ID, Raw: pack(bare, nil).Raw}, false, false},
		"spelled otherwise":   {with(good, func(b []byte) []byte { return append(b, ' ') }), false, false},
		"with one thing more": {with(good, func(b []byte) []byte { return append([]byte(`{"more":1,`), b[1:]...) }), false, false},
		"out of form":         {pack(formless, nil), true, false},
	} {
		if l.Whole(c.e) != c.whole {
			t.Errorf("an entry %s: it is whole is %v", name, !c.whole)
		}
		if _, err := l.Read(c.e, nil); (err == nil) != c.good {
			t.Errorf("an entry %s: %v", name, err)
		}
		if r := Run(agree.Work{On: l, Entries: []agree.Entry{c.e}, Unclosed: true}, beacons); !c.good && r.Err == nil {
			t.Errorf("a batch takes an entry %s", name)
		}
	}
}

// The log's tree is that of its leaves, however they came into it, and a log stays as it was when others follow it.
func TestTheTreeOfALongLog(t *testing.T) {
	g := rand.New(rand.NewSource(1))
	plain, parts := &tlog.Tree{}, &tlog.Tree{}
	var more [][]byte
	for range 40 {
		var leaves [][]byte
		for range g.Intn(100) {
			h := make([]byte, 32)
			g.Read(h)
			leaves = append(leaves, h)
			must(t, plain.Add(h))
		}
		more = append(more, leaves...)
		before, _ := parts.Root(parts.Size())
		next, err := parts.With(leaves)
		must(t, err)
		if after, _ := parts.Root(parts.Size()); after != before {
			t.Fatal("the tree before changed")
		}
		// Another that follows the same one must not share what this one added.
		if _, err := parts.With([][]byte{make([]byte, 32)}); err != nil {
			t.Fatal(err)
		}
		parts = next
		want, _ := plain.Root(plain.Size())
		if got, err := parts.Root(parts.Size()); err != nil || got != want || parts.Size() != int64(len(more)) {
			t.Fatalf("after %d leaves the root is %x, want %x (%v)", len(more), got, want, err)
		}
	}
}

// The state learns of a start of one seat alone, or of everyone after a loss, but not of one of a majority.
func TestWhatTheStateLearnsOfAStart(t *testing.T) {
	l := newSim(t, 1, options{seats: 1}, first(t)).base
	me := l.Seats()
	from := l.Epoch()
	for what, c := range map[string]struct {
		o    agree.Onward
		want string
	}{
		"alone":       {agree.Onward{EpochName: agree.EpochName{Number: from}, Batch: agree.ID{7}, Seats: me, Alone: &agree.Beacon{Round: l.Head().Round}}, me[0].Person},
		"everyone":    {agree.Onward{EpochName: agree.EpochName{Number: from}, Batch: agree.ID{7}, Seats: me, All: true}, ""},
		"most of all": {agree.Onward{EpochName: agree.EpochName{Number: from}, Batch: agree.ID{7}, Seats: me}, "none"},
	} {
		n, err := l.GoOn(c.o)
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		got := n.(*Log).State().Alone
		if c.want == "none" {
			if len(got) > 0 {
				t.Errorf("%s: it keeps %+v", what, got)
			}
			continue
		}
		if len(got) != 1 || got[0].By != c.want || got[0].From != from || got[0].ID != c.o.ID().String() || got[0].After != c.o.Batch.String() {
			t.Errorf("%s: it keeps %+v", what, got)
		}
	}
}
