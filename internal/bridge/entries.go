package bridge

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/earakely-scale/OpenAgentSwarm/internal/durable"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// entryFile is the replica's log as the bridge keeps it: entries.jsonl holds the entries in the host's exact bytes,
// one line each, and the bridge keeps only where each line starts, so its memory doesn't grow with the bytes of the
// log. Entries a failed write (a full disk) left out of the file wait in memory for the next write. Use it with b.mu
// held.
type entryFile struct {
	path    string
	offsets []int64      // where each stored entry's line starts
	size    int64        // where the last stored line ends: the file holds whole lines up to here
	unsaved []host.Entry // the entries after the stored ones
}

func (f *entryFile) len() int64    { return int64(len(f.offsets) + len(f.unsaved)) }
func (f *entryFile) stored() int64 { return int64(len(f.offsets)) }

// add takes the entry the replica just replayed: one read from the file is its next line, line bytes long; one
// fetched from the host (line 0) waits for save.
func (f *entryFile) add(e host.Entry, line int64) {
	if line > 0 && len(f.unsaved) == 0 {
		f.offsets = append(f.offsets, f.size)
		f.size += line
		return
	}
	f.unsaved = append(f.unsaved, e)
}

// save appends the unsaved entries to the file. A write that fails is cut back off, and its entries go out with the
// next one, so the file is always the replica's first entries, whole.
func (f *entryFile) save() error {
	if len(f.unsaved) == 0 {
		return nil
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	lines := make([]int64, len(f.unsaved))
	for i, e := range f.unsaved {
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
	clear(f.unsaved)
	f.unsaved = f.unsaved[:0]
	return nil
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
	buf  []byte
}

func (f *entryFile) reader(tree *tlog.Tree) *entryReader { return &entryReader{f: f, tree: tree} }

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
	if i >= f.stored() {
		return f.unsaved[i-f.stored()].Message, nil
	}
	if r.in == nil {
		in, err := os.Open(f.path)
		if err != nil {
			return nil, err
		}
		r.in = in
	}
	end := f.size
	if i+1 < f.stored() {
		end = f.offsets[i+1]
	}
	if n := int(end - f.offsets[i]); cap(r.buf) < n {
		r.buf = make([]byte, n)
	} else {
		r.buf = r.buf[:n]
	}
	if _, err := r.in.ReadAt(r.buf, f.offsets[i]); err != nil {
		return nil, fmt.Errorf("entries.jsonl: entry %d: %w", i, err)
	}
	return r.buf, nil
}

// entry returns entry i as the host served it.
func (r *entryReader) entry(i int64) (host.Entry, error) {
	if i >= r.f.stored() && i < r.f.len() {
		return r.f.unsaved[i-r.f.stored()], nil
	}
	line, err := r.line(i)
	if err != nil {
		return host.Entry{}, err
	}
	var e host.Entry
	if err := json.Unmarshal(line, &e); err != nil || e.Index != i || !r.holds(i, e) {
		return host.Entry{}, fmt.Errorf("entries.jsonl: line %d no longer holds the entry this bridge replayed", i)
	}
	return e, nil
}

func (r *entryReader) holds(i int64, e host.Entry) bool {
	leaf := tlog.LeafFor(e.Message)
	return e.ID == idOf(leaf) && r.tree.Holds(i, leaf)
}

// message returns entry i's message.
func (r *entryReader) message(i int64) (proto.Message, error) {
	var m proto.Message
	e, err := r.entry(i)
	if err != nil {
		return m, err
	}
	return m, json.Unmarshal(e.Message, &m)
}

func idOf(leaf []byte) string { return "sha256:" + hex.EncodeToString(leaf) }

// leafOf is the log entry an entry id names.
func leafOf(id string) ([]byte, bool) {
	leaf, err := hex.DecodeString(strings.TrimPrefix(id, "sha256:"))
	return leaf, err == nil && len(leaf) == 32 && strings.HasPrefix(id, "sha256:")
}
