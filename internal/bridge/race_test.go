//go:build race

package bridge

// raceEnabled skips the memory measurement under the race detector, which slows the replay tenfold.
const raceEnabled = true
