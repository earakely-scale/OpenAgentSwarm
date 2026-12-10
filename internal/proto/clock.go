//go:build !fastclock

package proto

import "time"

// DrandURL is drand quicknet's public HTTP endpoint.
const DrandURL = "https://api.drand.sh/" + DrandChain

// RoundDuration is a drand round on the wall clock: quicknet's period. Code that turns rounds into a wait, or a wait
// into rounds, uses it rather than DrandPeriod, so a fast-clock build (fastclock.go) moves it with its beacon.
const RoundDuration = DrandPeriod * time.Second

// Paced returns d, a wait, interval or limit the code sets against drand's pace (a poll, a retry, the patience before
// an alarm or a fallback), as this build keeps it: d itself. A fast-clock build shortens it as it shortens a round.
func Paced(d time.Duration) time.Duration { return d }
