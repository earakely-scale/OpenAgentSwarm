package state

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"slices"
	"strings"

	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
	"github.com/earakely-scale/OpenAgentSwarm/internal/smt"
)

// A snapshot is the state as a rules-4 tick's root committed to it, written as the map's leaves, so a replica can start
// from a tick rather than from the genesis: one JSON line of SnapshotHeader, then one SnapshotLeaf a line, in the
// order of their paths. A reader rebuilds the state from the leaves and takes it only if that state's root is the
// tick's (ReadSnapshot); a leaf's value is its JCS form, but the check is on the state the leaves decode to, so no
// byte of the stream is taken on trust.

// KeptTicks is how many of the latest rules-4 ticks' maps a host keeps (KeepTicks), so it can serve the state at a
// tick a witnessed checkpoint covers while newer ticks wait for the witnesses. The maps share every node the ticks
// between them left alone, but each keeps the leaves that changed after it, so a replica that serves none keeps only
// the latest.
const KeptTicks = 8

// KeepTicks makes the replica keep the maps of its latest n rules-4 ticks rather than only the latest.
func (s *State) KeepTicks(n int) { s.keepTicks = n }

// TickMap is the state map as one rules-4 tick's root committed to it. It never changes, so it can be read without
// the state's lock.
type TickMap struct {
	Tick TickRef
	Root string
	snap *smt.Snapshot
}

// Leaves yields the map's keys and values in the order of their paths.
func (tm TickMap) Leaves() iter.Seq2[string, []byte] { return tm.snap.Leaves() }

// Len is how many leaves the map holds.
func (tm TickMap) Len() int { return tm.snap.Len() }

// TickMaps are the maps of the latest rules-4 ticks this replica applied, as many as it keeps, oldest first.
func (s *State) TickMaps() []TickMap {
	out := make([]TickMap, 0, len(s.tickMaps))
	for _, tm := range s.tickMaps {
		out = append(out, TickMap{Tick: tm.ref, Root: tm.root, snap: tm.snap})
	}
	return out
}

// TickMapAt is the kept map of the tick at log index i.
func (s *State) TickMapAt(i int64) (TickMap, bool) {
	for _, tm := range s.tickMaps {
		if tm.ref.Index == i {
			return TickMap{Tick: tm.ref, Root: tm.root, snap: tm.snap}, true
		}
	}
	return TickMap{}, false
}

// keepTick adds tm to the kept maps. The slice is replaced, never changed in place, since the undo log keeps the
// state's fields by value.
func (s *State) keepTick(tm *tickMap) {
	kept, n := s.tickMaps, max(1, s.keepTicks)
	if len(kept) >= n {
		kept = kept[len(kept)-n+1:]
	}
	s.tickMaps = append(slices.Clip(kept), tm)
}

// SnapshotHeader is a snapshot's first line: the tick whose root the leaves make, and how many leaves follow.
// Checkpoint, which a host leaves out, is the witnessed checkpoint covering the tick that a bridge took the snapshot
// on, kept with its copy so a restart checks it again.
type SnapshotHeader struct {
	Tick       TickRef `json:"tick"`
	Root       string  `json:"root"`
	Leaves     int     `json:"leaves"`
	Checkpoint string  `json:"checkpoint,omitempty"`
}

// SnapshotLeaf is a line of a snapshot after the header.
type SnapshotLeaf struct {
	Key   string          `json:"key"`
	Value json.RawMessage `json:"value"`
}

// WriteSnapshot writes tm as a snapshot. It reads only the frozen map, so it needs no lock.
func WriteSnapshot(w io.Writer, tm TickMap) error {
	bw := bufio.NewWriterSize(w, 64<<10)
	enc := json.NewEncoder(bw)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(SnapshotHeader{Tick: tm.Tick, Root: tm.Root, Leaves: tm.Len()}); err != nil {
		return err
	}
	for k, v := range tm.Leaves() {
		if err := enc.Encode(SnapshotLeaf{Key: k, Value: v}); err != nil {
			return err
		}
	}
	return bw.Flush()
}

// Snapshot limits: a reader refuses a line, a leaf count or a stream past these, so a host can't make it read without
// end. A leaf is one object of the state, which a message of at most 1 MiB makes.
var (
	MaxSnapshotLine   = 32 << 20
	MaxSnapshotLeaves = 1 << 24
	MaxSnapshotBytes  = int64(4 << 30)
)

// ReadSnapshot reads a snapshot from r, rebuilds the state its leaves make, and returns it only if its root is the
// header's, it is a rules-4 map, and it has applied exactly the entries before the tick. line, if set, sees each
// line as read (a copy kept on disk, say) and can stop the read. supports is the newest rules the replica applies
// (SupportRules), 0 for this build's.
func ReadSnapshot(r io.Reader, supports int, line func([]byte) error) (SnapshotHeader, *State, error) {
	var h SnapshotHeader
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), MaxSnapshotLine)
	var total int64
	next := func() ([]byte, error) {
		if !sc.Scan() {
			if err := sc.Err(); err != nil {
				return nil, err
			}
			return nil, io.ErrUnexpectedEOF
		}
		b := sc.Bytes()
		if total += int64(len(b)) + 1; total > MaxSnapshotBytes {
			return nil, fmt.Errorf("snapshot: longer than %d bytes", MaxSnapshotBytes)
		}
		if line != nil {
			if err := line(b); err != nil {
				return nil, err
			}
		}
		return b, nil
	}
	b, err := next()
	if err != nil {
		return h, nil, fmt.Errorf("snapshot header: %w", err)
	}
	if err := json.Unmarshal(b, &h); err != nil {
		return h, nil, fmt.Errorf("snapshot header: %w", err)
	}
	if h.Leaves < 0 || h.Leaves > MaxSnapshotLeaves {
		return h, nil, fmt.Errorf("snapshot: %d leaves", h.Leaves)
	}
	if _, err := smt.ParseRoot(h.Root); err != nil {
		return h, nil, err
	}
	l := snapshotLoader{fields: map[string]json.RawMessage{}, maps: map[string]map[string]json.RawMessage{},
		credits: map[string]json.RawMessage{}}
	for i := 0; i < h.Leaves; i++ {
		b, err := next()
		if err != nil {
			return h, nil, fmt.Errorf("snapshot leaf %d of %d: %w", i, h.Leaves, err)
		}
		var lf SnapshotLeaf
		if err := json.Unmarshal(b, &lf); err != nil {
			return h, nil, fmt.Errorf("snapshot leaf %d: %w", i, err)
		}
		if err := l.add(lf); err != nil {
			return h, nil, err
		}
	}
	if sc.Scan() || sc.Err() != nil {
		return h, nil, errors.New("snapshot: more lines than its header's leaves")
	}
	st, err := l.state(supports)
	if err != nil {
		return h, nil, err
	}
	if !st.mapped() {
		return h, nil, errors.New("snapshot: the state isn't on rules 4, so it has no map root")
	}
	if root := st.Root(); root != h.Root {
		return h, nil, &SnapshotMismatch{Tick: h.Tick, Root: h.Root, Got: root}
	}
	if st.Entries != h.Tick.Index {
		return h, nil, fmt.Errorf("snapshot: the state has applied %d entries, not the %d before its tick", st.Entries,
			h.Tick.Index)
	}
	return h, st, nil
}

// SnapshotMismatch is ReadSnapshot's error for leaves whose state doesn't have the header's root.
type SnapshotMismatch struct {
	Tick      TickRef
	Root, Got string
}

func (e *SnapshotMismatch) Error() string {
	return fmt.Sprintf("snapshot of tick %d: its leaves make a state with root %s, not %s", e.Tick.Index, e.Got,
		e.Root)
}

type snapshotLoader struct {
	fields     map[string]json.RawMessage
	maps       map[string]map[string]json.RawMessage
	credits    map[string]json.RawMessage // credits/<id>, by member
	electorate bool
}

func (l *snapshotLoader) add(lf SnapshotLeaf) error {
	field, key, keyed := strings.Cut(lf.Key, "/")
	if field == "credits" && keyed && key != "" && len(lf.Value) > 0 {
		if _, dup := l.credits[key]; dup {
			return fmt.Errorf("snapshot: leaf %q twice", lf.Key)
		}
		l.credits[key] = lf.Value
		return nil
	}
	if lf.Key == exitcert.SummaryKey {
		// Derived from the rest under rules 5 (electorate.go): the root check computes it again.
		if l.electorate {
			return fmt.Errorf("snapshot: leaf %q twice", lf.Key)
		}
		l.electorate = true
		return nil
	}
	known := false
	for _, tf := range topFields {
		known = known || tf.name == field
	}
	switch {
	case !known || keyed != mapFields[field] || (keyed && key == ""):
		return fmt.Errorf("snapshot: no state leaf is keyed %q", lf.Key)
	case len(lf.Value) == 0:
		return fmt.Errorf("snapshot: leaf %q has no value", lf.Key)
	case keyed:
		m := l.maps[field]
		if m == nil {
			m = map[string]json.RawMessage{}
			l.maps[field] = m
		}
		if _, dup := m[key]; dup {
			return fmt.Errorf("snapshot: leaf %q twice", lf.Key)
		}
		m[key] = lf.Value
	default:
		if _, dup := l.fields[field]; dup {
			return fmt.Errorf("snapshot: leaf %q twice", lf.Key)
		}
		l.fields[field] = lf.Value
	}
	return nil
}

// state decodes the leaves as the state's JSON would hold them, as Clone does.
func (l *snapshotLoader) state(supports int) (*State, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	obj := make(map[string]any, len(l.fields)+len(l.maps))
	for k, v := range l.fields {
		obj[k] = v
	}
	for k, v := range l.maps {
		obj[k] = v
	}
	if err := enc.Encode(obj); err != nil {
		return nil, fmt.Errorf("snapshot: %w", err)
	}
	st := New()
	if supports != 0 {
		st.SupportRules(supports)
	}
	dec := json.NewDecoder(&buf)
	if err := dec.Decode(st); err != nil {
		return nil, fmt.Errorf("snapshot: %w", err)
	}
	for id, raw := range l.credits {
		m := st.Members[id]
		if m == nil || len(m.Credits) > 0 {
			return nil, fmt.Errorf("snapshot: leaf %q has no member without credits to go with", "credits/"+id)
		}
		if err := json.Unmarshal(raw, &m.Credits); err != nil {
			return nil, fmt.Errorf("snapshot: leaf %q: %w", "credits/"+id, err)
		}
	}
	return st, nil
}
