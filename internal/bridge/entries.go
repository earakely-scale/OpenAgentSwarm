package bridge

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/earakely-scale/OpenAgentSwarm/internal/durable"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// entryFile is the replica's log as the bridge keeps it: entries.jsonl holds the entries in the host's exact bytes,
// one line each, and the bridge keeps only where each line starts, so its memory doesn't grow with the bytes of the
// log. Entries a failed write (a full disk) left out of the file wait in memory for the next write. A stored line a
// read finds changed on disk is cut off with every line after it: those entries are missing until the bridge fetches
// them from the host again (fill). Use it with b.mu held.
type entryFile struct {
	path    string
	offsets []int64      // where each stored entry's line starts
	size    int64        // where the last stored line ends: the file holds whole lines up to here
	missing int64        // entries after the stored ones that the file lost, fetched again from the host
	unsaved []host.Entry // the entries after those
	bad     int64        // 1 + the first stored entry a read found changed on disk, or 0
}

func (f *entryFile) len() int64    { return f.stored() + f.missing + int64(len(f.unsaved)) }
func (f *entryFile) stored() int64 { return int64(len(f.offsets)) }

// add takes the entry the replica just replayed: one read from the file is its next line, line bytes long; one
// fetched from the host (line 0) waits for save.
func (f *entryFile) add(e host.Entry, line int64) {
	if line > 0 && f.missing == 0 && len(f.unsaved) == 0 {
		f.offsets = append(f.offsets, f.size)
		f.size += line
		return
	}
	f.unsaved = append(f.unsaved, e)
}

// save appends the unsaved entries to the file, once it lacks none before them. A write that fails is cut back off,
// and its entries go out with the next one, so the file is always the replica's first entries, whole.
func (f *entryFile) save() error {
	if len(f.unsaved) == 0 || f.missing > 0 {
		return nil
	}
	if err := f.write(f.unsaved); err != nil {
		return err
	}
	clear(f.unsaved)
	f.unsaved = f.unsaved[:0]
	return nil
}

// fill stores e, fetched again from the host, as the first entry the file lost.
func (f *entryFile) fill(e host.Entry) error {
	if f.missing == 0 || e.Index != f.stored() {
		return fmt.Errorf("entries.jsonl doesn't lack entry %d", e.Index)
	}
	if err := f.write([]host.Entry{e}); err != nil {
		return err
	}
	f.missing--
	return nil
}

// write appends entries after the stored ones, cutting a write that fails back off.
func (f *entryFile) write(entries []host.Entry) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	lines := make([]int64, len(entries))
	for i, e := range entries {
		start := buf.Len()
		if err := enc.Encode(e); err != nil {
			return err
		}
		lines[i] = int64(buf.Len() - start)
	}
	out, err := os.OpenFile(f.path, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if err = out.Truncate(f.size); err == nil {
		_, err = out.WriteAt(buf.Bytes(), f.size)
	}
	if err != nil {
		out.Truncate(f.size)
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	for _, n := range lines {
		f.offsets = append(f.offsets, f.size)
		f.size += n
	}
	return nil
}

// damaged records that a read found stored entry i changed on disk.
func (f *entryFile) damaged(i int64) {
	if i < f.stored() && (f.bad == 0 || i < f.bad-1) {
		f.bad = i + 1
	}
}

// cut cuts the file back to before the first entry a read found damaged, if any, and returns it: that entry and every
// stored one after it are missing until fill stores them again.
func (f *entryFile) cut() (int64, bool, error) {
	if f.bad == 0 {
		return 0, false, nil
	}
	i := f.bad - 1
	if err := os.Truncate(f.path, f.offsets[i]); err != nil {
		return i, false, err
	}
	if err := durable.SyncFile(f.path); err != nil {
		return i, false, err
	}
	f.missing += f.stored() - i
	f.size, f.offsets, f.bad = f.offsets[i], f.offsets[:i], 0
	return i, true, nil
}

// scan reads the file's lines from the start, handing each to take with its length, until take refuses one, a line
// is cut short or doesn't decode, or limit lines (limit < 0: all) were taken, and says which line stopped it. It then
// cuts the file after the lines taken, so a torn write never stays in the middle of it.
func (f *entryFile) scan(limit int64, take func(e host.Entry, line int64) error) (bad string, err error) {
	in, err := os.Open(f.path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer in.Close()
	r := bufio.NewReaderSize(in, 1<<16)
	var end int64
	for n := int64(0); limit < 0 || n < limit; n++ {
		line, rerr := r.ReadBytes('\n')
		if rerr != nil && rerr != io.EOF {
			return "", rerr // a read that failed says nothing about the file, which stays as it is
		}
		if rerr == io.EOF && len(line) == 0 {
			break
		}
		var e host.Entry
		if rerr == io.EOF || json.Unmarshal(line, &e) != nil {
			bad = fmt.Sprintf("entry %d was cut short", n)
			break
		}
		if err := take(e, int64(len(line))); err != nil {
			bad = fmt.Sprintf("stored entry %d doesn't follow the replica (%v)", e.Index, err)
			break
		}
		end += int64(len(line))
	}
	fi, err := in.Stat()
	if err != nil {
		return bad, err
	}
	if fi.Size() > end {
		if err := os.Truncate(f.path, end); err != nil {
			return bad, err
		}
		return bad, durable.SyncFile(f.path)
	}
	return bad, nil
}

// entryReader reads entries back from an entryFile, checking each stored one against the replica's tree: a line
// changed on disk is an error, never an entry. Take one per view and close it after; it opens the file at its first
// read of a stored entry.
type entryReader struct {
	f    *entryFile
	tree *tlog.Tree
	in   *os.File
	buf  []byte // the file from at to at+len(buf), read ahead in the direction the view walks
	at   int64
	last int64
	view shownMessage // the last message a view decoded, cleared and reused by the next
}

// readAhead is how much of the file a reader reads at once, so a view walking many entries makes one read per block
// rather than one per entry.
var readAhead int64 = 64 << 10

func (f *entryFile) reader(tree *tlog.Tree) *entryReader {
	return &entryReader{f: f, tree: tree, last: -1}
}

func (r *entryReader) close() {
	if r.in != nil {
		r.in.Close()
	}
}

// line returns entry i's line as stored, unchecked, or the message of an entry not stored yet. It is valid until the
// next read.
func (r *entryReader) line(i int64) ([]byte, error) {
	f := r.f
	if i < 0 || i >= f.len() {
		return nil, fmt.Errorf("no entry %d", i)
	}
	if u := i - f.stored() - f.missing; u >= 0 {
		return f.unsaved[u].Message, nil
	}
	if i >= f.stored() {
		return nil, fmt.Errorf("entries.jsonl: entry %d is being fetched from the host again", i)
	}
	if r.in == nil {
		in, err := os.Open(f.path)
		if err != nil {
			return nil, err
		}
		r.in = in
	}
	start, end := f.offsets[i], f.size
	if i+1 < f.stored() {
		end = f.offsets[i+1]
	}
	backward := i < r.last
	r.last = i
	if start >= r.at && end <= r.at+int64(len(r.buf)) {
		return r.buf[start-r.at : end-r.at], nil
	}
	from, to := start, min(f.size, max(end, start+readAhead))
	if backward {
		from, to = max(0, min(start, end-readAhead)), end
	}
	if n := int(to - from); cap(r.buf) < n {
		r.buf = make([]byte, n)
	} else {
		r.buf = r.buf[:n]
	}
	r.at = from
	if _, err := r.in.ReadAt(r.buf, from); err != nil {
		r.buf = r.buf[:0]
		if errors.Is(err, io.EOF) {
			f.damaged(i) // the file was cut short under the bridge
		}
		return nil, fmt.Errorf("entries.jsonl: entry %d: %w", i, err)
	}
	return r.buf[start-from : end-from], nil
}

// entry returns entry i as the host served it.
func (r *entryReader) entry(i int64) (host.Entry, error) {
	if u := i - r.f.stored() - r.f.missing; u >= 0 && i < r.f.len() {
		return r.f.unsaved[u], nil
	}
	id, msg, err := r.stored(i)
	if err != nil {
		return host.Entry{}, err
	}
	return host.Entry{Index: i, ID: string(id), Message: bytes.Clone(msg)}, nil
}

// message returns entry i's message in the host's bytes. They are valid until the next read.
func (r *entryReader) message(i int64) ([]byte, error) {
	if u := i - r.f.stored() - r.f.missing; u >= 0 && i < r.f.len() {
		return r.f.unsaved[u].Message, nil
	}
	_, msg, err := r.stored(i)
	return msg, err
}

// stored returns stored entry i's id and message, cut from its line rather than decoded: the line must be exactly the
// one write makes, {"index":i,"id":"sha256:<hex>","message":<message>} and a newline, and the message must hash to
// that id and to the leaf the replica's tree holds at i. They are valid until the next read.
func (r *entryReader) stored(i int64) (id, msg []byte, err error) {
	line, err := r.line(i)
	if err != nil {
		return nil, nil, err
	}
	const prefix, sep, end = "sha256:", `","message":`, "}\n"
	var buf [48]byte
	head := append(strconv.AppendInt(append(buf[:0], `{"index":`...), i, 10), `,"id":"`...)
	at := len(head) + len(prefix) + 2*sha256.Size
	if len(line) >= at+len(sep)+len(end) && bytes.HasPrefix(line, head) && string(line[at:at+len(sep)]) == sep &&
		bytes.HasSuffix(line, []byte(end)) {
		id, msg = line[len(head):at], line[at+len(sep):len(line)-len(end)]
		leaf := tlog.LeafFor(msg)
		var want [len(prefix) + 2*sha256.Size]byte
		hex.Encode(want[copy(want[:], prefix):], leaf)
		if bytes.Equal(id, want[:]) && r.tree.Holds(i, leaf) {
			return id, msg, nil
		}
	}
	r.f.damaged(i)
	return nil, nil, fmt.Errorf("entries.jsonl: line %d no longer holds the entry this bridge replayed", i)
}

// decoded returns entry i's message, decoded whole.
func (r *entryReader) decoded(i int64) (proto.Message, error) {
	var m proto.Message
	raw, err := r.message(i)
	if err != nil {
		return m, err
	}
	return m, json.Unmarshal(raw, &m)
}

// shown is what a view shows of a message: its thread, its action's kind, its text, and the author and recipients its
// swarm metadata names.
type shown struct {
	Thread, Kind, Text, Author string
	To                         []string
}

// shownMessage is what a view decodes of a message, in one pass. The bridge replays only messages in canonical form,
// whose keys are exactly proto.Message's; metadata is a map, so that only the swarm extension's own key counts, where
// a field would take any key that differs from it only in case.
type shownMessage struct {
	ContextID string `json:"contextId"`
	Parts     []struct {
		Text string `json:"text"`
		Data struct {
			Kind string `json:"oas"`
		} `json:"data"`
	} `json:"parts"`
	Metadata map[string]shownMeta `json:"metadata"`
}

type shownMeta struct {
	Author string   `json:"author"`
	To     []string `json:"to"`
}

// shown decodes entry i's message for a view, once. A message that doesn't decode so (a data part that isn't an
// object, say, or another metadata key's value that isn't one) is read whole.
func (r *entryReader) shown(i int64) (shown, error) {
	raw, err := r.message(i)
	if err != nil {
		return shown{}, err
	}
	// encoding/json decodes into what a value holds, so the last message's parts and metadata are cleared first.
	parts := r.view.Parts[:cap(r.view.Parts)]
	clear(parts)
	clear(r.view.Metadata)
	r.view = shownMessage{Parts: parts[:0], Metadata: r.view.Metadata}
	if json.Unmarshal(raw, &r.view) != nil {
		return shownWhole(raw)
	}
	meta := r.view.Metadata[proto.ExtURI]
	v := shown{Thread: r.view.ContextID, Author: meta.Author, To: meta.To}
	for _, p := range r.view.Parts {
		if v.Kind == "" {
			v.Kind = p.Data.Kind
		}
		switch {
		case p.Text == "":
		case v.Text == "":
			v.Text = p.Text
		default:
			v.Text += "\n" + p.Text
		}
	}
	return v, nil
}

// shownWhole reads what a view shows of a message by decoding it whole, then its metadata and action.
func shownWhole(raw []byte) (shown, error) {
	var m proto.Message
	if err := json.Unmarshal(raw, &m); err != nil {
		return shown{}, err
	}
	meta, _ := m.SwarmMeta()
	a, _ := m.Action()
	return shown{m.ContextID, a.Kind, m.Text(), meta.Author, meta.To}, nil
}

func idOf(leaf []byte) string { return "sha256:" + hex.EncodeToString(leaf) }

// leafOf is the log entry an entry id names.
func leafOf(id string) ([]byte, bool) {
	leaf, err := hex.DecodeString(strings.TrimPrefix(id, "sha256:"))
	return leaf, err == nil && len(leaf) == 32 && strings.HasPrefix(id, "sha256:")
}
