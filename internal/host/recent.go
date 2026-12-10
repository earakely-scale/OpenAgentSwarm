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
	ids   []string // ids[i] is its id, or "" if put without one
	bytes int
}

func (r *recentEntries) put(i int64, msg []byte) { r.putEntry(i, "", msg) }

// putEntry keeps entry i with its id, which every event and fetch that serves it names.
func (r *recentEntries) putEntry(i int64, id string, msg []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.msgs) == 0 || i != r.first+int64(len(r.msgs)) {
		// not the next entry (a log read back at start): start over
		r.first, r.msgs, r.ids, r.bytes = i, r.msgs[:0], r.ids[:0], 0
	}
	r.msgs = append(r.msgs, msg)
	r.ids = append(r.ids, id)
	r.bytes += len(msg)
	drop := 0
	for len(r.msgs)-drop > 1 && (len(r.msgs)-drop > recentCap || r.bytes > recentBytes) {
		r.bytes -= len(r.msgs[drop])
		drop++
	}
	if drop > 0 {
		r.msgs = append(r.msgs[:0], r.msgs[drop:]...)
		r.ids = append(r.ids[:0], r.ids[drop:]...)
		r.first += int64(drop)
	}
}

func (r *recentEntries) get(i int64) ([]byte, bool) {
	_, msg, ok := r.entry(i)
	return msg, ok
}

// entry is entry i's id, "" if it was put without one, and bytes.
func (r *recentEntries) entry(i int64) (string, []byte, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if i < r.first || i >= r.first+int64(len(r.msgs)) {
		return "", nil, false
	}
	return r.ids[i-r.first], r.msgs[i-r.first], true
}
