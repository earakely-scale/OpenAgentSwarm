//go:build faults

package e2e

import (
	"strings"
	"testing"
	"time"
)

// TestChaosAMessageRelayedInAQuietSwarmIsNoStall keeps a swarm quiet for longer than the bridges' stall limit, then has
// one member's message reach only the relay, which the host doesn't take for 1 s, less than the limit: as a host on a
// 30-second tick may not, after a member couldn't reach it for a moment. The host logs it from the relay, and no bridge
// counts it stalled: the limit runs from when the message began to wait, not from the last final checkpoint. The host
// refuses it for less than the relay's grace (RelayGrace rounds, 2 s here): refused for the whole grace, it is logged
// only after the tick a quiet host logs before a member's message, which passes the grace, so the rules find it
// omitted, and whether a bridge said so turned on whether it read the log between that tick and the message.
func TestChaosAMessageRelayedInAQuietSwarmIsNoStall(t *testing.T) {
	c := newChaos(t)
	time.Sleep(4 * time.Second) // past the 3 s stall limit with nothing new to cosign
	c.swarm.Refuse("alice", true)
	if err := c.post("alice", "relayed once"); err == nil || !strings.Contains(err.Error(), "on the relay as entry") {
		t.Fatalf("alice's post wasn't relayed: %v", err)
	}
	time.Sleep(time.Second)
	c.swarm.Refuse("alice", false)
	waitFor(t, "alice's post logged from the relay", func() bool {
		for _, e := range c.bridges["founder"].Entries(0, 1<<20) {
			if strings.Contains(string(e.Raw), "relayed once") {
				return true
			}
		}
		return false
	})
	time.Sleep(3 * time.Second)
	if f := c.failure(); f != "?" {
		t.Fatalf("a bridge posted a %s notice against a host that logged the message; founder's alarms %v", f,
			alarms(c.bridges["founder"]))
	}
	for _, n := range c.names {
		if st := c.bridges[n].State(); st.Tenure != 0 {
			t.Fatalf("%s left the host: tenure %d, alarms %v", n, st.Tenure, alarms(c.bridges[n]))
		}
	}
}
