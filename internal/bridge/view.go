package bridge

// LogEntry is one entry as the bridge verified and replayed it. Refused marks an entry the rules refused: it raised
// an alarm and changed nothing.
type LogEntry struct {
	Raw     []byte
	Refused bool
}

// Entries returns up to limit log entries from index from.
func (b *Bridge) Entries(from int64, limit int) []LogEntry {
	b.mu.Lock()
	defer b.mu.Unlock()
	r := b.entries.reader(&b.tree)
	defer r.close()
	var out []LogEntry
	for i := max(from, 0); i < b.entries.len() && len(out) < limit; i++ {
		e, err := r.entry(i)
		if err != nil {
			break // a reader asks again from here
		}
		out = append(out, LogEntry{Raw: e.Message, Refused: b.refused[i]})
	}
	return out
}

// EntryCount is how many entries the bridge has replayed.
func (b *Bridge) EntryCount() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.entries.len()
}
