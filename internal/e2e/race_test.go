//go:build race

package e2e

// raceEnabled skips the slowest tests under the race detector, which slows them several times over; CI runs them
// without it in a step of their own.
const raceEnabled = true
