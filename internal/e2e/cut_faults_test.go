//go:build faults

package e2e

import (
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
)

// setCutPause makes the bridge of agent (every bridge, for "") pause for d once an exit cut its replica back, before
// it follows the new host, as a bridge on a loaded machine may lose the CPU there; zero ends it.
func setCutPause(d time.Duration, agent string) bool {
	bridge.PauseAfterCut(d, agent)
	return true
}
