//go:build fastclock

package proto

import (
	"testing"
	"time"
)

func TestFastRoundParsesTheRound(t *testing.T) {
	for v, want := range map[string]time.Duration{"": 3 * time.Second, "300ms": 300 * time.Millisecond, "1s": time.Second,
		"3s": 3 * time.Second, "1ms": time.Millisecond} {
		if got, err := FastRound(v); err != nil || got != want {
			t.Errorf("FastRound(%q) = %s, %v; want %s", v, got, err, want)
		}
	}
	for _, v := range []string{"0", "500us", "4s", "-1s", "fast"} {
		if _, err := FastRound(v); err == nil {
			t.Errorf("FastRound(%q) took it", v)
		}
	}
}

// Every paced wait shrinks as a round does, the longest ones included, and keeps its length at quicknet's period.
func TestPacedShrinksAsARoundDoes(t *testing.T) {
	was := RoundDuration
	defer func() { RoundDuration = was }()
	RoundDuration = 300 * time.Millisecond
	for d, want := range map[time.Duration]time.Duration{time.Second: 100 * time.Millisecond, time.Minute: 6 * time.Second,
		10 * time.Minute: time.Minute, 7 * 24 * time.Hour: 7 * 24 * time.Hour / 10, 250 * time.Millisecond: 25 * time.Millisecond} {
		if got := Paced(d); got != want {
			t.Errorf("Paced(%s) = %s at 300ms rounds, want %s", d, got, want)
		}
	}
	RoundDuration = 3 * time.Second
	if got := Paced(10 * time.Minute); got != 10*time.Minute {
		t.Errorf("Paced(10m) = %s at quicknet's period, want 10m", got)
	}
}
