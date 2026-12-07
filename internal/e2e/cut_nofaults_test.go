//go:build !faults

package e2e

import "time"

// setCutPause needs the faults build tag: without it, bridges cut their replicas back without pausing.
func setCutPause(time.Duration, string) bool { return false }
