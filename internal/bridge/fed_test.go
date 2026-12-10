package bridge

import (
	"strings"
	"testing"
	"time"
)

// An exit below the newest anchor the parent holds isn't signed, and says why.
func TestExitKeepsTheParentsAnchor(t *testing.T) {
	b := &Bridge{parentAnchor: &ParentAnchor{Size: 40}}
	if !b.keepsAnchorLocked(40) || !b.keepsAnchorLocked(41) {
		t.Fatal("an exit at or past the anchor refused")
	}
	if b.keepsAnchorLocked(39) {
		t.Fatal("an exit below the anchor signed")
	}
	if len(b.alarms) != 1 || !strings.Contains(b.alarms[0], "ANCHOR: not signing the exit at base 39") {
		t.Fatalf("alarms %q", b.alarms)
	}
	if !(&Bridge{}).keepsAnchorLocked(1) {
		t.Fatal("a bridge with no parent refused an exit")
	}
}

// A parent's record that trails what its witnesses cosigned raises PARENT only once it has for ParentStaleAfter, and
// the alarm resolves once the record reaches the size first seen ahead of it.
func TestParentRecordFreshness(t *testing.T) {
	b := &Bridge{}
	t0 := time.Unix(1700000000, 0)
	open := func() []string {
		var out []string
		for i, a := range b.alarms {
			if _, done := b.resolved[i]; !done {
				out = append(out, a)
			}
		}
		return out
	}
	b.checkParentFreshLocked(10, 10, t0)
	b.checkParentFreshLocked(10, 20, t0)
	b.checkParentFreshLocked(10, 25, t0.Add(ParentStaleAfter/2))
	if len(open()) != 0 {
		t.Fatalf("a record a little behind raised %q", open())
	}
	b.checkParentFreshLocked(12, 30, t0.Add(ParentStaleAfter+time.Second))
	if a := open(); len(a) != 1 || !strings.Contains(a[0], "PARENT: the parent's host serves this swarm's record at "+
		"size 12, and its witnesses cosigned size 20") {
		t.Fatalf("alarms %q", a)
	}
	b.checkParentFreshLocked(20, 30, t0.Add(ParentStaleAfter+2*time.Second))
	if len(open()) != 0 || !b.parentBehind.since.IsZero() {
		t.Fatalf("a record that caught up left %q", open())
	}
}
