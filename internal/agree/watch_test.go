package agree

import (
	"bytes"
	"crypto/ed25519"
	"fmt"
	"slices"
	"testing"
	"time"
)

// Who goes needs a quorum's notes and who comes back f+1, each by someone else, long enough and as old as the step.
func TestAddNotes(t *testing.T) {
	const drop, round = 300, 5000
	spots := []Spot{{Seat: Seat{Person: "in"}, Seated: true, May: true}, {Seat: Seat{Person: "out", Key: []byte("new")}, May: true}, {Seat: Seat{Person: "owes"}, May: true, ReadyDue: 40}}
	by := func(n int, note Note) (out []Note) {
		for i := range n {
			note.Seat = fmt.Sprint("seat ", i)
			if note.Round == 0 {
				note.Round = round
			}
			out = append(out, note)
		}
		return out
	}
	for name, c := range map[string]struct {
		notes []Note
		want  Notes
	}{
		"a quorum says silent":           {by(5, Note{About: "in", What: IsSilent, Watched: drop}), Notes{Silent: []string{"in"}}},
		"one too few":                    {by(4, Note{About: "in", What: IsSilent, Watched: drop}), Notes{}},
		"one seat says it often":         {slices.Repeat(by(1, Note{About: "in", What: IsSilent, Watched: drop}), 5), Notes{}},
		"not silent for long enough":     {by(5, Note{About: "in", What: IsSilent, Watched: drop - 1}), Notes{}},
		"silent before the step":         {by(5, Note{About: "in", What: IsSilent, Watched: drop, Round: round - notesApart}), Notes{Silent: []string{"in"}}},
		"silent long before the step":    {by(5, Note{About: "in", What: IsSilent, Watched: drop, Round: round - notesApart - 1}), Notes{}},
		"silent long after the step":     {by(5, Note{About: "in", What: IsSilent, Watched: drop, Round: round + notesApart + 1}), Notes{}},
		"silent, and idle too":           {slices.Concat(by(5, Note{About: "in", What: IsIdle, Watched: drop}), by(5, Note{About: "in", What: IsSilent, Watched: drop})), Notes{Silent: []string{"in"}}},
		"idle":                           {by(5, Note{About: "in", What: IsIdle, Watched: drop}), Notes{Idle: []string{"in"}}},
		"who has no seat is silent":      {by(7, Note{About: "out", What: IsSilent, Watched: drop}), Notes{}},
		"a key that is gone":             {by(5, Note{About: "out", What: KeySilent, Watched: aMinute, Key: []byte("new")}), Notes{KeyGone: []string{"out"}}},
		"a key that is gone for less":    {by(7, Note{About: "out", What: KeySilent, Watched: aMinute - 1, Key: []byte("new")}), Notes{}},
		"the key before it is gone":      {by(7, Note{About: "out", What: KeySilent, Watched: aMinute, Key: []byte("old")}), Notes{}},
		"a key that isn't named":         {by(7, Note{About: "out", What: KeySilent, Watched: aMinute}), Notes{}},
		"more than f say back":           {by(3, Note{About: "out", What: IsBack}), Notes{Back: []string{"out"}}},
		"f say back":                     {by(2, Note{About: "out", What: IsBack}), Notes{}},
		"back, with a seat":              {by(7, Note{About: "in", What: IsBack}), Notes{}},
		"back, and not ready":            {by(7, Note{About: "owes", What: IsBack, Ready: 39}), Notes{}},
		"back, and ready":                {by(3, Note{About: "owes", What: IsBack, Ready: 40}), Notes{Back: []string{"owes"}, Ready: []string{"owes"}}},
		"more than f, not all of a time": {slices.Concat(by(2, Note{About: "out", What: IsBack}), []Note{{Seat: "z", About: "out", What: IsBack, Round: round - 21}}), Notes{}},
	} {
		if got := add(c.notes, round, spots, drop, 2, 5); fmt.Sprint(got) != fmt.Sprint(c.want) {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
}

// Who more than f lists of one certificate name is owed a seat. Lists of two certificates don't add up.
func TestReturnsByLists(t *testing.T) {
	spots := []Spot{{Seat: Seat{Person: "in"}, Seated: true}, {Seat: Seat{Person: "out"}}, {Seat: Seat{Person: "owes"}, ReadyDue: 40}}
	cert := func(n int, at uint64, back ...Return) (out []Signed) {
		for range n {
			out = append(out, Signed{Back: back, At: at})
		}
		return out
	}
	out := Return{Person: "out"}
	for name, c := range map[string]struct {
		certs [][]Signed
		want  []string
	}{
		"more than f":           {[][]Signed{cert(3, 1000, out)}, []string{"out"}},
		"f":                     {[][]Signed{cert(2, 1000, out)}, nil},
		"f in each of two":      {[][]Signed{cert(2, 1000, out), cert(2, 1000, out)}, nil},
		"in the second":         {[][]Signed{nil, cert(3, 1000, out)}, []string{"out"}},
		"too old":               {[][]Signed{cert(3, 979, out)}, nil},
		"who has a seat":        {[][]Signed{cert(5, 1000, Return{Person: "in"})}, nil},
		"ready with too little": {[][]Signed{cert(5, 1000, Return{Person: "owes", Ready: 39})}, nil},
		"ready":                 {[][]Signed{cert(5, 1000, Return{Person: "owes", Ready: 41})}, []string{"owes"}},
	} {
		if got := returns(c.certs, []int{2, 2}, 1000, spots); !slices.Equal(got.Back, c.want) {
			t.Errorf("%s: %v, want %v", name, got.Back, c.want)
		}
	}
}

// watcher is someone who watches p with the toy's keys.
type watcher struct {
	*Watch
	now  time.Duration
	spot Spot
}

func newWatcher() *watcher {
	c := Config{Epoch: EpochName{Swarm: "test"}, Me: "me", Answer: func(b []byte) []byte { return nil }, Verify: func(key ed25519.PublicKey, b, sig []byte) bool { return bytes.Equal(toySign(key, b), sig) }}
	c.Rand = zeros{}
	return &watcher{Watch: newWatch(c), spot: Spot{Seat: Seat{Person: "p", Key: []byte("key"), Machine: []byte("machine")}, May: true}}
}

// zeros makes every question the same, which is enough here.
type zeros struct{}

func (zeros) Read(b []byte) (int, error) { clear(b); return len(b), nil }

// pass lets time go by, with an answer every 30 s by key.
func (w *watcher) pass(d time.Duration, key string, mine ...Signed) {
	for end := w.now + d; w.now < end; {
		w.now += 30 * time.Second
		w.see(w.now, []Spot{w.spot})
		w.people["p"].nonces = nil
		w.due(w.now, []Spot{w.spot}, At{})
		if key == "silent" {
			continue
		}
		p := Pong{To: "me", Person: "p", Key: []byte(key), Mine: mine, Worked: EpochName{Swarm: "test", Number: 1}}
		p.Sig = toySign([]byte("machine"), p.statement("test"))
		if !w.answered(w.now, p, EpochName{}, func(int64) (ID, bool) { return ID{}, false }) {
			panic("it takes no answer")
		}
	}
}

// Someone is back after a minute of answers with the seat key, since they lost the seat if they had one, unless they want none.
func TestWatchBack(t *testing.T) {
	w := newWatcher()
	w.pass(30*time.Second, "key")
	if w.back(w.now, w.spot) {
		t.Error("back after the first answer")
	}
	w.pass(time.Minute, "key")
	if !w.back(w.now, w.spot) {
		t.Error("not back after a minute")
	}
	w.spot.Seated = true
	w.pass(5*time.Minute, "key")
	w.spot.Seated = false
	w.pass(30*time.Second, "key")
	if w.back(w.now, w.spot) {
		t.Error("back at once after losing the seat")
	}
	w.pass(time.Minute, "")
	if w.back(w.now, w.spot) {
		t.Error("back, and wants no seat")
	}
	w.pass(90*time.Second, "key")
	if !w.back(w.now, w.spot) {
		t.Error("not back once it wants the seat again")
	}
	w.pass(3*time.Minute, "silent")
	if w.back(w.now, w.spot) {
		t.Error("back while silent")
	}
}

// What a seat says of another: that it is silent, that its key is, or that it does no work, and nothing of who works.
func TestWatchNotices(t *testing.T) {
	said := func(w *watcher) (out []What) {
		for _, n := range w.notice(w.now, uint64(1000+w.now/aRound), []Spot{w.spot}, toyDrop, func(n Note) Note { return n }) {
			out = append(out, n.What)
		}
		slices.Sort(out)
		return out
	}
	vote := Signed{Kind: Vote, Seat: "p", View: 9, Batch: ID{1}}
	vote.Sig = toySign([]byte("key"), vote.Statement(EpochName{Swarm: "test", Number: 1}))
	finals := func(w *watcher, n int) {
		for i := range n {
			w.final(w.now, Turn{1, uint64(1 + i)}, []Seat{w.spot.Seat})
		}
	}
	for name, c := range map[string]struct {
		do   func(w *watcher)
		want []What
	}{
		"it works":         {func(w *watcher) { finals(w, 3); w.pass(time.Hour, "key", vote) }, nil},
		"it is silent":     {func(w *watcher) { w.pass(time.Hour, "silent") }, []What{KeySilent, IsSilent}},
		"its key is gone":  {func(w *watcher) { w.pass(time.Hour, "another") }, []What{KeySilent}},
		"it is idle":       {func(w *watcher) { finals(w, 3); w.pass(time.Hour, "key") }, []What{IsIdle}},
		"idle for too few": {func(w *watcher) { finals(w, 2); w.pass(time.Hour, "key") }, nil},
		"idle for less":    {func(w *watcher) { finals(w, 3); w.pass(10*time.Minute, "key") }, nil},
	} {
		w := newWatcher()
		w.spot.Seated = true
		w.pass(30*time.Second, "key")
		c.do(w)
		if got := said(w); !slices.Equal(got, c.want) {
			t.Errorf("%s: says %v, want %v", name, got, c.want)
		}
		if got := said(w); got != nil {
			t.Errorf("%s: says %v again at once", name, got)
		}
		if n, ok := w.said[matter{"p", KeySilent}]; ok && string(n.Key) != "key" {
			t.Errorf("%s: says that the key %q doesn't answer", name, n.Key)
		}
	}
}

// A note says only what belongs to it.
func TestTheFieldsOfANote(t *testing.T) {
	for what, good := range map[What]Note{IsSilent: {Watched: 1}, IsIdle: {Watched: 1}, KeySilent: {Watched: 1, Key: []byte("k")}, IsBack: {Ready: 5}} {
		if good.What = what; !good.wellFormed() {
			t.Errorf("%s: refuses a good note", what)
		}
		more := good
		if more.Key = []byte("k"); more.wellFormed() != (what == KeySilent) {
			t.Errorf("%s: takes a key: %v", what, more.wellFormed())
		}
		more = good
		if more.Watched, more.Ready = 1, 5; more.wellFormed() {
			t.Errorf("%s: takes both a time and a size", what)
		}
	}
}
