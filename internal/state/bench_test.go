package state

import (
	"fmt"
	"runtime"
	"sync"
	"testing"
)

// Benchmarks of the state machine on generated logs, every entry accepted, on rules 3 (the flat root) and rules 4
// (the state map). Sizes are named by the rules, the members and tasks the log reaches and its entries; pick one by
// its whole name, as -bench 'Replay/rules=3/members=50/tasks=500/' (members=50 alone also matches members=500).

var benchRules = []int{3, 4}

var benchSizes = []struct{ members, tasks, entries int }{
	{50, 500, 2500},
	{500, 5000, 25000},
	{2000, 20000, 100000},
}

var (
	benchLogsMu sync.Mutex
	benchLogs   = map[string]*gen{}
)

func benchLog(rules, members, tasks, entries int) *gen {
	benchLogsMu.Lock()
	defer benchLogsMu.Unlock()
	k := fmt.Sprint(rules, members, tasks, entries)
	if g := benchLogs[k]; g != nil {
		return g
	}
	g := bigLogRules(1, rules, members, tasks, entries)
	benchLogs[k] = g
	return g
}

type ruleSize struct{ rules, members, tasks, entries int }

func benchRuleSizes(sizes []struct{ members, tasks, entries int }) []ruleSize {
	var out []ruleSize
	for _, sz := range sizes {
		for _, r := range benchRules {
			out = append(out, ruleSize{r, sz.members, sz.tasks, sz.entries})
		}
	}
	return out
}

func sizeName(rules, members, tasks, entries int) string {
	return fmt.Sprintf("rules=%d/members=%d/tasks=%d/entries=%d", rules, members, tasks, entries)
}

func replay(tb testing.TB, log []genEntry) *State {
	st := New()
	for i, e := range log {
		if _, err := st.ApplyTx(int64(i), e.id, e.m); err != nil {
			tb.Fatalf("entry %d: %v", i, err)
		}
	}
	return st
}

// BenchmarkReplay replays a whole log from genesis, as a bridge does when it starts.
func BenchmarkReplay(b *testing.B) {
	for _, sz := range benchRuleSizes(benchSizes) {
		b.Run(sizeName(sz.rules, sz.members, sz.tasks, sz.entries), func(b *testing.B) {
			g := benchLog(sz.rules, sz.members, sz.tasks, sz.entries)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				replay(b, g.log)
			}
			b.ReportMetric(float64(b.Elapsed().Microseconds())/float64(b.N*len(g.log)), "µs/entry")
			b.ReportMetric(float64(len(g.st.Members)), "members")
			b.ReportMetric(float64(len(g.st.Tasks)), "tasks")
			b.ReportMetric(float64(len(g.st.Voters())), "voters")
		})
	}
}

// largeState forks the cached log's generator into one with a replica of its own, at the log's size, which the
// benchmark may extend.
func largeState(b *testing.B, rules, members, tasks, entries int) (*gen, *State) {
	b.Helper()
	src := benchLog(rules, members, tasks, entries)
	g := &gen{r: src.r, cfg: src.cfg, st: New(), host: &gActor{}, hostNotes: src.hostNotes, byID: map[string]*gActor{},
		log: append([]genEntry(nil), src.log...), msgs: src.msgs + 1<<40, names: src.names}
	g.cfg.strict = false
	*g.host = *src.host
	for _, a := range src.members {
		c := *a
		g.members = append(g.members, &c)
		g.byID[c.id] = &c
	}
	for i, e := range g.log {
		if _, err := g.st.Apply(int64(i), e.id, e.m); err != nil {
			b.Fatalf("entry %d: %v", i, err)
		}
	}
	return g, g.st
}

// BenchmarkAppend applies one more entry to a large state, as the host does for each message it logs: a post that
// is accepted, a claim the rules refuse, and a tick (which hashes the state twice: once to sign it, once to check it).
func BenchmarkAppend(b *testing.B) {
	for _, sz := range benchRuleSizes(benchSizes[1:]) {
		b.Run(sizeName(sz.rules, sz.members, sz.tasks, sz.entries), func(b *testing.B) {
			g, st := largeState(b, sz.rules, sz.members, sz.tasks, sz.entries)
			author := g.members[len(g.members)/2]
			b.Run("post", func(b *testing.B) {
				b.ReportAllocs()
				for i := 0; i < b.N; i++ {
					b.StopTimer()
					id, m := g.message(author, st.SwarmID, map[string]any{"oas": "msg.post"}, "hello")
					idx := int64(len(g.log))
					g.log = append(g.log, genEntry{id, m})
					b.StartTimer()
					if _, err := st.ApplyTx(idx, id, m); err != nil {
						b.Fatal(err)
					}
					author.n, author.last = author.n+1, id
				}
			})
			b.Run("rejected", func(b *testing.B) {
				id, m := g.message(author, st.SwarmID, map[string]any{"oas": "task.claim", "task": "t-none"}, "")
				root := st.Root()
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					if _, err := st.ApplyTx(int64(len(g.log)), id, m); err == nil {
						b.Fatal("a claim of no task was accepted")
					}
				}
				b.StopTimer()
				st.Entries = int64(len(g.log))
				if st.Root() != root {
					b.Fatal("a rejected entry changed the state")
				}
			})
			b.Run("tick", func(b *testing.B) {
				b.ReportAllocs()
				for i := 0; i < b.N; i++ {
					if err := g.tick(1); err != nil {
						b.Fatal(err)
					}
				}
			})
		})
	}
}

// BenchmarkRoot hashes a large state: after one change, as at every tick, and cold, as on a fresh copy.
func BenchmarkRoot(b *testing.B) {
	for _, sz := range benchRuleSizes(benchSizes[1:]) {
		b.Run(sizeName(sz.rules, sz.members, sz.tasks, sz.entries), func(b *testing.B) {
			g, st := largeState(b, sz.rules, sz.members, sz.tasks, sz.entries)
			author := g.members[len(g.members)/3]
			b.Run("after-post", func(b *testing.B) {
				b.ReportAllocs()
				for i := 0; i < b.N; i++ {
					b.StopTimer()
					if err := g.send(author, map[string]any{"oas": "msg.post"}, "hello"); err != nil {
						b.Fatal(err)
					}
					b.StartTimer()
					_ = st.Root()
				}
			})
			b.Run("cold", func(b *testing.B) {
				b.ReportAllocs()
				for i := 0; i < b.N; i++ {
					b.StopTimer()
					c := st.Clone()
					b.StartTimer()
					_ = c.Root()
				}
			})
		})
	}
}

// BenchmarkHeap reports the heap a replayed state holds.
func BenchmarkHeap(b *testing.B) {
	for _, sz := range benchRuleSizes(benchSizes) {
		b.Run(sizeName(sz.rules, sz.members, sz.tasks, sz.entries), func(b *testing.B) {
			g := benchLog(sz.rules, sz.members, sz.tasks, sz.entries)
			var st *State
			var before, after runtime.MemStats
			for i := 0; i < b.N; i++ {
				st = nil
				runtime.GC()
				runtime.ReadMemStats(&before)
				st = replay(b, g.log)
				st.Root()
				runtime.GC()
				runtime.ReadMemStats(&after)
			}
			b.ReportMetric(float64(after.HeapAlloc-before.HeapAlloc)/(1<<20), "heap-MB")
			runtime.KeepAlive(st)
		})
	}
}

// BenchmarkNextDeadline looks for the earliest deadline of a large state, which walks every task and proposal: the
// host did it after every entry it logged, with the swarm locked.
func BenchmarkNextDeadline(b *testing.B) {
	for _, sz := range benchRuleSizes(benchSizes[1:]) {
		b.Run(sizeName(sz.rules, sz.members, sz.tasks, sz.entries), func(b *testing.B) {
			_, st := largeState(b, sz.rules, sz.members, sz.tasks, sz.entries)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				st.NextDeadline()
			}
		})
	}
}

// BenchmarkCheck asks whether the rules take a message as a large state's next entry, as a bridge does for one the
// host refused and for each one the relay holds: on a copy of the state, as it did, and in place, applying the
// message and undoing it, as it does now.
func BenchmarkCheck(b *testing.B) {
	for _, sz := range benchRuleSizes(benchSizes[1:]) {
		b.Run(sizeName(sz.rules, sz.members, sz.tasks, sz.entries), func(b *testing.B) {
			g, st := largeState(b, sz.rules, sz.members, sz.tasks, sz.entries)
			author := g.members[len(g.members)/2]
			for _, c := range []struct {
				name   string
				action map[string]any
			}{{"refused", map[string]any{"oas": "task.claim", "task": "t-none"}}, {"accepted", map[string]any{"oas": "msg.post"}}} {
				id, m := g.message(author, st.SwarmID, c.action, "")
				idx := int64(len(g.log))
				root := st.Root()
				b.Run(c.name+"/copy", func(b *testing.B) {
					b.ReportAllocs()
					for i := 0; i < b.N; i++ {
						st.Clone().ApplyTx(idx, id, m)
					}
				})
				b.Run(c.name+"/in-place", func(b *testing.B) {
					b.ReportAllocs()
					for i := 0; i < b.N; i++ {
						if _, err := st.Tentative(idx, id, m); err == nil {
							st.Undo()
						}
					}
				})
				if st.Root() != root || st.Entries != idx {
					b.Fatal("checking a message changed the state")
				}
			}
		})
	}
}
