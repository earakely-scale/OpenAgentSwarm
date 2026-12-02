//go:build faults

package standby

import "sync"

// A test-bed build (go build -tags faults) has fault modes for the chaos suite; release builds leave this file out.
var faults = struct {
	sync.Mutex
	silent map[*Standby]bool
}{silent: map[*Standby]bool{}}

func init() {
	faultSilent = func(s *Standby) bool {
		faults.Lock()
		defer faults.Unlock()
		return faults.silent[s]
	}
}

// Silent makes the standby, once its host.move wins the relay for a committee's handoff, never take the swarm over.
func (s *Standby) Silent(on bool) {
	faults.Lock()
	defer faults.Unlock()
	faults.silent[s] = on
}
