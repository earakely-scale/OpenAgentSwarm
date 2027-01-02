package state

import (
	"bytes"
	"errors"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

// TestSnapshotStartsAReplica replays random rules-4 logs and, at each kept tick, starts a second replica from the
// tick's snapshot: it must hold the state the full replay held right before the tick, and then reach the same verdict
// and root at every entry after it.
func TestSnapshotStartsAReplica(t *testing.T) {
	logs := 40
	if testing.Short() || raceEnabled {
		logs = 6
	}
	var started atomic.Int64
	t.Run("logs", func(t *testing.T) {
		for seed := uint64(1); seed <= uint64(logs); seed++ {
			t.Run(strconv.FormatUint(seed, 10), func(t *testing.T) {
				t.Parallel()
				g := randomLog4(seed, 150)
				full := New()
				full.KeepTicks(KeptTicks)
				var states []string
				for i, e := range g.log {
					states = append(states, string(mustCanonical(full.Clone())))
					full.ApplyTx(int64(i), e.id, e.m)
				}
				for _, tm := range full.TickMaps() {
					var buf bytes.Buffer
					if err := WriteSnapshot(&buf, tm); err != nil {
						t.Fatal(err)
					}
					h, st, err := ReadSnapshot(&buf, 0, nil)
					if err != nil {
						t.Fatalf("seed %d, tick %d: %v", seed, tm.Tick.Index, err)
					}
					if h.Tick != tm.Tick || h.Root != tm.Root {
						t.Fatalf("seed %d: header %+v for tick %+v", seed, h, tm.Tick)
					}
					if got := string(mustCanonical(st)); got != states[tm.Tick.Index] {
						t.Fatalf("seed %d, tick %d: the snapshot's state differs from the replay's", seed, tm.Tick.Index)
					}
					ref := New()
					for i, e := range g.log[:tm.Tick.Index] {
						ref.ApplyTx(int64(i), e.id, e.m)
					}
					for i := tm.Tick.Index; i < int64(len(g.log)); i++ {
						e := g.log[i]
						_, err1 := ref.ApplyTx(i, e.id, e.m)
						_, err2 := st.ApplyTx(i, e.id, e.m)
						if (err1 == nil) != (err2 == nil) || ref.Root() != st.Root() {
							t.Fatalf("seed %d, from tick %d: entry %d differs (%v / %v)", seed, tm.Tick.Index, i, err1, err2)
						}
					}
					started.Add(1)
				}
			})
		}
	})
	if started.Load() == 0 {
		t.Fatal("no log kept a tick")
	}
}

// TestSnapshotRefusesChangedLeaves changes, adds and drops leaves of a snapshot: the state they make has another
// root, or isn't a state, and ReadSnapshot refuses it.
func TestSnapshotRefusesChangedLeaves(t *testing.T) {
	g := randomLog4(3, 120)
	st := New()
	for i, e := range g.log {
		st.ApplyTx(int64(i), e.id, e.m)
	}
	tms := st.TickMaps()
	if len(tms) == 0 {
		t.Fatal("no tick kept")
	}
	var buf bytes.Buffer
	if err := WriteSnapshot(&buf, tms[len(tms)-1]); err != nil {
		t.Fatal(err)
	}
	good := buf.String()
	lines := strings.Split(strings.TrimSuffix(good, "\n"), "\n")
	header := lines[0]
	count := func(n int) string {
		return strings.Replace(header, `"leaves":`+strconv.Itoa(len(lines)-1), `"leaves":`+strconv.Itoa(n), 1)
	}
	cases := map[string]string{
		"a changed value": strings.Replace(good, `{"key":"round","value":`, `{"key":"round","value":9`, 1),
		"a dropped leaf":  strings.Join(append([]string{count(len(lines) - 2)}, lines[2:]...), "\n") + "\n",
		"an unknown leaf": strings.Join(append([]string{count(len(lines))}, append(lines[1:],
			`{"key":"mallory","value":1}`)...), "\n") + "\n",
		"a repeated leaf": strings.Join(append([]string{count(len(lines))}, append(lines[1:], lines[1])...), "\n") + "\n",
		"a short stream":  strings.Join(lines[:len(lines)-1], "\n") + "\n",
		"a longer stream": good + lines[1] + "\n",
	}
	for name, doctored := range cases {
		if doctored == good {
			t.Fatalf("%s: the case changes nothing", name)
		}
		if _, _, err := ReadSnapshot(strings.NewReader(doctored), 0, nil); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
	var mismatch *SnapshotMismatch
	if _, _, err := ReadSnapshot(strings.NewReader(cases["a changed value"]), 0, nil); !errors.As(err, &mismatch) {
		t.Errorf("a changed value: %v, not a mismatch", err)
	}
}
