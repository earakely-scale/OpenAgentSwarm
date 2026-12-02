//go:build !faults

package e2e

import "github.com/earakely-scale/OpenAgentSwarm/internal/standby"

// silence needs the faults build tag: without it, a replay of a silent member is skipped.
func silence(*standby.Standby) bool { return false }
