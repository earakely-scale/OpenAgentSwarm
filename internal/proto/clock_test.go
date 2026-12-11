//go:build !fastclock

package proto

import (
	"testing"
	"time"
)

// A release build keeps quicknet's clock: a round is 3 s, every paced wait is its own length, and drand is quicknet.
// Only a build with -tags fastclock may change them (fastclock.go).
func TestReleaseBuildKeepsQuicknetsClock(t *testing.T) {
	if RoundDuration != 3*time.Second {
		t.Fatalf("RoundDuration = %s, want 3s", RoundDuration)
	}
	for _, d := range []time.Duration{0, time.Millisecond, 250 * time.Millisecond, time.Second, 10 * time.Second,
		time.Minute, 10 * time.Minute, time.Hour, 24 * time.Hour, 7 * 24 * time.Hour} {
		if got := Paced(d); got != d {
			t.Errorf("Paced(%s) = %s, want it unchanged", d, got)
		}
	}
	if DrandURL != "https://api.drand.sh/52db9ba70e0cc0f6eaf7803dd07447a1f5477735fd3f661792ba94600c84e971" {
		t.Errorf("DrandURL = %s, want quicknet's", DrandURL)
	}
}
