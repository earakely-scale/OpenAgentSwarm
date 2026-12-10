//go:build faults

package standby

import "sync"

// A test-bed build (go build -tags faults) has fault modes for the chaos suite; release builds leave this file out.
var faults = struct {
	sync.Mutex
	silent map[*Standby]bool
	lagged map[*Standby]bool
}{silent: map[*Standby]bool{}, lagged: map[*Standby]bool{}}

func init() {
	faultSilent = func(s *Standby) bool {
		faults.Lock()
		defer faults.Unlock()
		return faults.silent[s]
	}
	faultLagged = func(s *Standby) bool {
		faults.Lock()
		defer faults.Unlock()
		return faults.lagged[s]
	}
}

// Lagged makes the standby cosign no newer checkpoint, still serving the one it last cosigned: a standby behind.
func (s *Standby) Lagged(on bool) {
	faults.Lock()
	defer faults.Unlock()
	faults.lagged[s] = on
}

// Silent makes the standby, once its host.move wins the relay for a committee's handoff, never take the swarm over.
func (s *Standby) Silent(on bool) {
	faults.Lock()
	defer faults.Unlock()
	faults.silent[s] = on
}
