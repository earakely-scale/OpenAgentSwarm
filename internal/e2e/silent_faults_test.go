//go:build faults

package e2e

import "github.com/earakely-scale/OpenAgentSwarm/internal/standby"

// setSilent makes a committee member a silent winner (BadMode "silent"), which claims its turn and never takes it over,
// or lets it take its turn over again.
func setSilent(s *standby.Standby, on bool) bool {
	s.Silent(on)
	return true
}
