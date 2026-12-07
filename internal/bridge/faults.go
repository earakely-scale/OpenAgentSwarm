//go:build faults

package bridge

import (
	"sync"
	"sync/atomic"
	"time"
)

// A test-bed build (go build -tags faults) has fault modes for the chaos suite; release builds leave this file out.

var unwitnessed atomic.Bool

// cutPause is what PauseAfterCut set.
var cutPause struct {
	sync.Mutex
	d     time.Duration
	agent string
}

func init() {
	faultUnwitnessed = unwitnessed.Load
	faultCutPause = func(agent string) {
		cutPause.Lock()
		d, only := cutPause.d, cutPause.agent
		cutPause.Unlock()
		if only == "" || only == agent {
			time.Sleep(d)
		}
	}
}

// TrustRelayOrder makes every bridge in this process take the relay's entries as the relay serves them, under a
// rules-5 committee too, as bridges did before the relay's mailbox was witnessed: the chaos suite shows what a relay
// that lies about order does then.
func TrustRelayOrder(on bool) { unwitnessed.Store(on) }

// PauseAfterCut makes the bridge of agent in this process (every bridge, for "") pause for d once an exit cut its
// replica back below the entries it held, before it follows the new host, as a bridge on a loaded machine may lose the
// CPU there; zero ends it.
func PauseAfterCut(d time.Duration, agent string) {
	cutPause.Lock()
	cutPause.d, cutPause.agent = d, agent
	cutPause.Unlock()
}
