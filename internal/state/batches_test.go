package state

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// batchView is everything a replica can be asked for: the state's JSON, its root, its latest tick and its kept tick
// maps, and who may vote.
type batchView struct {
	json, root string
	ticks      []TickMap
	tick       TickRef
	tickRoot   string
}

func viewOf(s *State) batchView {
	c, err := proto.Canonical(s)
	if err != nil {
		panic(err)
	}
	v := batchView{json: string(c), root: freshRoot(s), ticks: s.TickMaps()}
	v.tick, v.tickRoot, _ = s.LatestTick()
	return v
}

func (v batchView) diff(w batchView) string {
	switch {
	case v.json != w.json:
		return "the state's JSON differs"
	case v.root != w.root:
		return "the root differs"
	case v.tick != w.tick || v.tickRoot != w.tickRoot:
		return "the latest tick differs"
	case len(v.ticks) != len(w.ticks):
		return "another number of kept tick maps"
	}
	for i := range v.ticks {
		if v.ticks[i].Tick != w.ticks[i].Tick || v.ticks[i].Root != w.ticks[i].Root {
			return "a kept tick map differs"
		}
	}
	return ""
}

// undoBatches replays log in random batches on one state. It takes back a random number of them again and again, each
// time applying other batches in their place (entries left out, doubled or out of order) and taking those back too,
// and settles old ones. Every undo must give the view saved when the batch opened, and every entry of the log must do
// at the end what it does in a plain replay.
func undoBatches(log []genEntry, seed uint64) (undone, deepest int, problem string) {
	const window = 12
	r := rand.New(rand.NewPCG(seed, 88))
	plain := New()
	plain.KeepTicks(3)
	want := make([]step, len(log))
	for i, e := range log {
		eff, err := plain.ApplyTx(int64(i), e.id, e.m)
		want[i] = step{err: errText(err), eff: eff, root: plain.Root()}
	}
	st := New()
	st.KeepTicks(3)
	type open struct {
		at   int
		view batchView
	}
	var stack []open
	at := 0
	check := func(w batchView, what string) bool {
		got := viewOf(st)
		if d := w.diff(got); d != "" {
			problem = fmt.Sprintf("entry %d, %s: %s", at, what, d)
		} else if st.Root() != w.root {
			problem = fmt.Sprintf("entry %d, %s: the cached root differs", at, what)
		}
		return problem == ""
	}
	budget := 2 * len(log)
	for at < len(log) {
		if r.IntN(3) == 0 { // batches that lose: applied, then all taken back
			before, n := viewOf(st), 1+r.IntN(4)
			for range n {
				st.OpenBatch()
				for range r.IntN(8) {
					i := min(len(log)-1, max(0, at+r.IntN(12)-2))
					_, _ = st.ApplyTx(st.Entries, log[i].id, log[i].m)
					if r.IntN(3) == 0 {
						st.Root()
					}
				}
			}
			if err := st.UndoBatches(n); err != nil {
				return undone, deepest, err.Error()
			}
			undone += n
			if !check(before, fmt.Sprintf("%d losing batches", n)) {
				return
			}
		}
		stack = append(stack, open{at, viewOf(st)})
		st.OpenBatch()
		for n := r.IntN(10); n > 0 && at < len(log); n-- {
			eff, err := st.ApplyTx(int64(at), log[at].id, log[at].m)
			got := step{err: errText(err), eff: eff, root: want[at].root}
			if r.IntN(2) == 0 {
				got.root = st.Root()
			}
			if got.err != want[at].err || got.root != want[at].root || !reflect.DeepEqual(got.eff, want[at].eff) {
				return undone, deepest, fmt.Sprintf("entry %d (%s): want %v\n got %v", at, kindOf(log[at]), want[at], got)
			}
			at++
		}
		if len(stack) > window {
			n := 1 + r.IntN(window/2)
			if err := st.SettleBatches(n); err != nil {
				return undone, deepest, err.Error()
			}
			stack = stack[n:]
		}
		if budget > 0 && r.IntN(4) == 0 {
			n := 1 + r.IntN(len(stack))
			o := stack[len(stack)-n]
			if err := st.UndoBatches(n); err != nil {
				return undone, deepest, err.Error()
			}
			budget -= at - o.at
			stack, at = stack[:len(stack)-n], o.at
			undone, deepest = undone+n, max(deepest, n)
			if !check(o.view, fmt.Sprintf("%d batches undone", n)) {
				return
			}
			if st.OpenBatches() != len(stack) {
				return undone, deepest, "the wrong number of batches is open"
			}
		}
	}
	check(viewOf(plain), "the end")
	return
}

func TestUndoBatchesGivesBackTheState(t *testing.T) {
	logs := envInt("OAS_PROPERTY_LOGSB", 60)
	if raceEnabled {
		logs = 3
	}
	makers := []func(uint64, int) *gen{randomLog, randomLog4, randomLog5, randomLog6, randomLog7}
	var next, undone, deepest atomic.Int64
	var wg sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1)) - 1
				if i >= logs*len(makers) {
					return
				}
				seed, rules := uint64(i/len(makers)+1), i%len(makers)+3
				n, deep, problem := undoBatches(makers[i%len(makers)](seed, 150).log, seed)
				if problem != "" {
					t.Errorf("rules %d, seed %d: %s", rules, seed, problem)
				}
				undone.Add(int64(n))
				for was := deepest.Load(); int64(deep) > was && !deepest.CompareAndSwap(was, int64(deep)); {
					was = deepest.Load()
				}
			}
		}()
	}
	wg.Wait()
	t.Logf("%d logs under rules 3 to 7: %d batches undone, up to %d at once", logs*len(makers), undone.Load(),
		deepest.Load())
}

func TestUndoBatchesRefusesMoreThanAreOpen(t *testing.T) {
	st := New()
	st.OpenBatch()
	st.OpenBatch()
	if err := st.SettleBatches(1); err != nil {
		t.Fatal(err)
	}
	if err := st.UndoBatches(2); !errors.Is(err, ErrNoBatch) || st.OpenBatches() != 1 {
		t.Fatalf("undoing a settled batch: %v, %d open", err, st.OpenBatches())
	}
	if err := st.UndoBatches(1); err != nil || st.OpenBatches() != 0 {
		t.Fatalf("undoing the open batch: %v, %d open", err, st.OpenBatches())
	}
}
