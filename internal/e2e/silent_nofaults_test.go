//go:build !faults

package e2e

import "github.com/earakely-scale/OpenAgentSwarm/internal/standby"

// setSilent needs the faults build tag: without it, a replay of a silent or late member is skipped.
func setSilent(*standby.Standby, bool) bool { return false }
