//go:build fastclock

package proto

import (
	"fmt"
	"os"
	"time"
)

// A fast-clock build (go build -tags fastclock) runs the protocol's clock faster for soaks on the test bed: a drand
// round lasts OAS_FASTCLOCK_ROUND (a Go duration, default quicknet's 3 s), every wait the code paces against drand
// shrinks with it, and drand is read at OAS_FASTCLOCK_DRAND, a local beacon (cmd/oas-drand) whose key the swarm's
// policy pins, in place of quicknet. Release builds leave this file out; CI looks for these names in a release binary.

// DrandURL is where this build reads drand: OAS_FASTCLOCK_DRAND, or quicknet's endpoint.
var DrandURL = fastDrandURL(os.Getenv("OAS_FASTCLOCK_DRAND"))

// RoundDuration is a drand round on the wall clock: OAS_FASTCLOCK_ROUND, or quicknet's period.
var RoundDuration = mustFastRound(os.Getenv("OAS_FASTCLOCK_ROUND"))

// Paced returns d, a wait the code sets against drand's pace, shortened as a round is: d * RoundDuration / 3 s.
func Paced(d time.Duration) time.Duration {
	return time.Duration(float64(d) * float64(RoundDuration) / float64(DrandPeriod*time.Second))
}

func fastDrandURL(v string) string {
	if v == "" {
		return "https://api.drand.sh/" + DrandChain
	}
	return v
}

// FastRound parses OAS_FASTCLOCK_ROUND's value: empty for quicknet's period, else a duration from 1 ms to 3 s.
func FastRound(v string) (time.Duration, error) {
	if v == "" {
		return DrandPeriod * time.Second, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < time.Millisecond || d > DrandPeriod*time.Second {
		return 0, fmt.Errorf("OAS_FASTCLOCK_ROUND=%q: a round is a duration from 1ms to %ds", v, DrandPeriod)
	}
	return d, nil
}

func mustFastRound(v string) time.Duration {
	d, err := FastRound(v)
	if err != nil {
		fmt.Fprintln(os.Stderr, "oas:", err)
		os.Exit(2)
	}
	return d
}
