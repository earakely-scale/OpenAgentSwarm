package bridge

import (
	"strings"
	"testing"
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
