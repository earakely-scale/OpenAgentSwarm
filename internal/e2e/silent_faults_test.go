//go:build faults

package e2e

import "github.com/earakely-scale/OpenAgentSwarm/internal/standby"

// silence makes a committee member a silent winner (BadMode "silent"): it claims its turn and never takes it over.
func silence(s *standby.Standby) bool {
	s.Silent(true)
	return true
}
