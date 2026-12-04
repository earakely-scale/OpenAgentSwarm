//go:build faults

package e2e

import "testing"

// A test-bed build replays trace/censor.cfg too: a host that keeps answering while it refuses every member's messages
// (Swarm.Refuse), which the members leave for a standby while it serves.
func init() {
	censorHost = func(rig *takeoverRig) {
		for name := range takeoverAgentNames() {
			rig.sw.Refuse(name, true)
		}
	}
	exitTraceConfigs = append(exitTraceConfigs, exitTraceConfig{"censor", "ExitTakeoverTrace.tla",
		func(t *testing.T, tr tlaTrace) string { return replayTakeover(t, tr, 2, true) }})
}
