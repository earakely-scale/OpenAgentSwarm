package host

import "sync"

// recentCap and recentBytes bound how many of a swarm's newest entries a host keeps in memory. Every member fetches
// each entry soon after it is logged, so serving those from memory spares the host a file read and a hash per member
// per entry; a member catching up on older entries reads them from msgs/ as before.
const (
	recentCap   = 4096
	recentBytes = 512 << 10
)

// recentEntries holds the canonical bytes of a swarm's newest entries, the ones append wrote, by index. Entries never
// change once logged, so a copy here is the file's bytes and needs no check against its leaf.
type recentEntries struct {
	mu    sync.RWMutex // read by every subscriber's event stream and every member's fetch
	first int64
	msgs  [][]byte // msgs[i] is entry first+i
	bytes int
}

func (r *recentEntries) put(i int64, msg []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.msgs) == 0 || i != r.first+int64(len(r.msgs)) {
		r.first, r.msgs, r.bytes = i, r.msgs[:0], 0 // not the next entry (a log read back at start): start over
	}
	r.msgs = append(r.msgs, msg)
	r.bytes += len(msg)
	drop := 0
	for len(r.msgs)-drop > 1 && (len(r.msgs)-drop > recentCap || r.bytes > recentBytes) {
		r.bytes -= len(r.msgs[drop])
		drop++
	}
	if drop > 0 {
		r.msgs = append(r.msgs[:0], r.msgs[drop:]...)
		r.first += int64(drop)
	}
}

func (r *recentEntries) get(i int64) ([]byte, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if i < r.first || i >= r.first+int64(len(r.msgs)) {
		return nil, false
	}
	return r.msgs[i-r.first], true
}
