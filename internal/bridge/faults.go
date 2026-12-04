//go:build faults

package bridge

import "sync/atomic"

// A test-bed build (go build -tags faults) has fault modes for the chaos suite; release builds leave this file out.

var unwitnessed atomic.Bool

func init() {
	faultUnwitnessed = unwitnessed.Load
}

// TrustRelayOrder makes every bridge in this process take the relay's entries as the relay serves them, under a
// rules-5 committee too, as bridges did before the relay's mailbox was witnessed: the chaos suite shows what a relay
// that lies about order does then.
func TrustRelayOrder(on bool) { unwitnessed.Store(on) }
