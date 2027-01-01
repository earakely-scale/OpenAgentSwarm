package registry

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/sumdb/note"
	sumtlog "golang.org/x/mod/sumdb/tlog"

	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// View reads a registry's folder, which its writer keeps, and serves the list up to the writer's latest checkpoint.
// It holds no key and writes nothing.
type View struct {
	dir  string
	vkey string

	mu         sync.RWMutex
	read       time.Time
	offsets    [2]int64 // how far the records and receipts files have been read
	lines      [][]byte
	rows       []Record
	tree       tlog.Tree
	handles    map[string]int64
	receipts   [][]byte
	checkpoint []byte
	size       int64  // the checkpoint's size: the rows served
	described  []byte // the registry's signed description, when it has one that checks
}

// OpenView serves the registry in dir, whose checkpoints and receipts must be signed by the key vkey. It reads
// nothing yet: Refresh does, and until a read succeeds every route answers 503.
func OpenView(dir, vkey string) (*View, error) {
	if _, err := note.NewVerifier(vkey); err != nil {
		return nil, fmt.Errorf("the registry's key: %w", err)
	}
	return &View{dir: dir, vkey: vkey, handles: map[string]int64{}}, nil
}

// Refresh reads the registry's latest checkpoint, which must be signed by its key, and the rows and receipts it adds,
// no further: a line past the checkpoint may still be cut back. It takes nothing unless the new rows give the
// checkpoint's root, so a failed read leaves the View serving what it did.
func (v *View) Refresh() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.read = time.Now()
	v.described = nil
	if d, err := os.ReadFile(filepath.Join(v.dir, descriptionFile)); err == nil {
		if _, err := ParseDescription(d, v.vkey); err == nil {
			v.described = d
		}
	}
	cp, err := os.ReadFile(filepath.Join(v.dir, checkpointFile))
	if err != nil {
		return err
	}
	if bytes.Equal(cp, v.checkpoint) {
		return nil
	}
	c, err := tlog.ParseCheckpoint(cp, v.vkey)
	if err != nil {
		return fmt.Errorf("the registry's checkpoint: %w", err)
	}
	if name, _, _ := strings.Cut(v.vkey, "+"); c.Origin != Origin(name) {
		return fmt.Errorf("the registry's checkpoint is of %q, not %q", c.Origin, Origin(name))
	}
	if c.Size < v.size {
		return fmt.Errorf("the checkpoint is of %d rows, fewer than the %d served", c.Size, v.size)
	}
	lines, recordsAt, err := readLines(filepath.Join(v.dir, recordsFile), v.offsets[0], c.Size-v.size)
	if err != nil {
		return err
	}
	if int64(len(lines)) < c.Size-v.size {
		return fmt.Errorf("the checkpoint is of %d rows, but %d are written", c.Size, v.size+int64(len(lines)))
	}
	var rows []Record
	var leaves [][]byte
	handles := map[string]bool{}
	for k, line := range lines {
		row, err := ParseRecord(line)
		if err != nil {
			return fmt.Errorf("row %d: %w", v.size+int64(k), err)
		}
		if _, ok := v.handles[row.Handle]; ok || handles[row.Handle] {
			return fmt.Errorf("row %d gives the handle %q a second time", v.size+int64(k), row.Handle)
		}
		handles[row.Handle] = true
		rows = append(rows, row)
		leaves = append(leaves, tlog.LeafFor(line))
	}
	if root, err := v.tree.RootAfter(leaves); err != nil || root != c.Root {
		return fmt.Errorf("the checkpoint's root isn't that of the first %d rows", c.Size)
	}
	raw, receiptsAt, err := readLines(filepath.Join(v.dir, receiptsFile), v.offsets[1],
		c.Size-int64(len(v.receipts)))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var receipts [][]byte
	for k, line := range raw {
		rc, err := base64.StdEncoding.DecodeString(string(line))
		if err != nil {
			return fmt.Errorf("receipt %d: %w", len(v.receipts)+k, err)
		}
		receipts = append(receipts, rc)
	}
	for k, leaf := range leaves {
		if err := v.tree.Add(leaf); err != nil {
			return err
		}
		v.handles[rows[k].Handle] = v.size + int64(k)
	}
	v.rows = append(v.rows, rows...)
	v.lines = append(v.lines, lines...)
	v.receipts = append(v.receipts, receipts...)
	v.offsets = [2]int64{recordsAt, receiptsAt}
	v.checkpoint, v.size = cp, c.Size
	return nil
}

// readLines reads at most max whole lines of the file at path from offset, and returns them and the offset after them.
// A line still being written waits for the next read.
func readLines(path string, offset, max int64) ([][]byte, int64, error) {
	if max <= 0 {
		return nil, offset, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, offset, err
	}
	defer f.Close()
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return nil, offset, err
	}
	br := bufio.NewReader(f)
	var lines [][]byte
	for int64(len(lines)) < max {
		line, err := br.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, offset, err
		}
		offset += int64(len(line))
		lines = append(lines, line[:len(line)-1])
	}
	return lines, offset, nil
}

// Lookup is a handle's row, as the handle route answers it.
type Lookup struct {
	Record     Record   `json:"record"`
	Index      int64    `json:"index"`
	Receipt    string   `json:"receipt,omitempty"` // the signed note; empty while the writer hasn't written it yet
	Checkpoint string   `json:"checkpoint"`        // the signed checkpoint the proof is against
	Proof      []string `json:"proof"`             // the row's RFC 6962 inclusion proof in that checkpoint, base64
}

// MaxPage is the most rows one read of the records route returns.
const MaxPage = 1000

// Handler serves the list, read-only and open to any origin, at paths relative to where it is mounted:
//
//	checkpoint          the latest signed checkpoint (C2SP tlog-checkpoint)
//	tile/...            hash tiles and entry bundles (C2SP tlog-tiles); an entry is a row's 32-byte commitment
//	records?start=&n=   rows from start, at most MaxPage, one canonical row per line
//	handle/{handle}     a handle's row, its index, receipt and inclusion proof (Lookup)
//	description         who runs the registry, in its own words, signed (ParseDescription)
func (v *View) Handler() http.Handler {
	mux := http.NewServeMux()
	fail := func(w http.ResponseWriter, code int, msg string) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		http.Error(w, msg, code)
	}
	send := func(w http.ResponseWriter, typ, cache string, body []byte) {
		w.Header().Set("Content-Type", typ)
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Cache-Control", cache)
		w.Write(body)
	}
	mux.HandleFunc("GET /checkpoint", func(w http.ResponseWriter, r *http.Request) {
		v.mu.RLock()
		defer v.mu.RUnlock()
		send(w, "text/plain; charset=utf-8", "no-cache", v.checkpoint)
	})
	mux.HandleFunc("GET /description", func(w http.ResponseWriter, r *http.Request) {
		v.mu.RLock()
		defer v.mu.RUnlock()
		if v.described == nil {
			fail(w, http.StatusNotFound, "this registry doesn't say who runs it")
			return
		}
		send(w, "text/plain; charset=utf-8", "public, max-age=300", v.described)
	})
	mux.HandleFunc("GET /tile/{path...}", func(w http.ResponseWriter, r *http.Request) {
		v.mu.RLock()
		defer v.mu.RUnlock()
		body, full, err := v.tile(r.PathValue("path"))
		if err != nil {
			fail(w, http.StatusNotFound, err.Error())
			return
		}
		cache := "public, max-age=5"
		if full {
			cache = "public, max-age=31536000, immutable"
		}
		send(w, "application/octet-stream", cache, body)
	})
	mux.HandleFunc("GET /records", func(w http.ResponseWriter, r *http.Request) {
		v.mu.RLock()
		defer v.mu.RUnlock()
		start, err1 := strconv.ParseInt(r.URL.Query().Get("start"), 10, 64)
		n, err2 := strconv.ParseInt(r.URL.Query().Get("n"), 10, 64)
		if r.URL.Query().Get("n") == "" {
			n, err2 = MaxPage, nil
		}
		if err1 != nil || err2 != nil || start < 0 || n < 1 || start > v.size {
			fail(w, http.StatusBadRequest, fmt.Sprintf("start is a row from 0 to %d, and n a count from 1", v.size))
			return
		}
		end := min(start+min(n, MaxPage), v.size)
		var out bytes.Buffer
		for _, line := range v.lines[start:end] {
			out.Write(line)
			out.WriteByte('\n')
		}
		// Rows never change, so a full page can be kept for good; a short one grows, and a cached short page would make
		// an honest list look cut short.
		cache := "no-cache"
		if end-start == min(n, MaxPage) {
			cache = "public, max-age=31536000, immutable"
		}
		send(w, "application/jsonl", cache, out.Bytes())
	})
	mux.HandleFunc("GET /handle/{handle}", func(w http.ResponseWriter, r *http.Request) {
		v.mu.RLock()
		defer v.mu.RUnlock()
		i, ok := v.handles[strings.ToLower(r.PathValue("handle"))]
		if !ok || i >= v.size {
			fail(w, http.StatusNotFound, "no swarm has that handle here")
			return
		}
		proof, err := v.tree.InclusionProof(v.size, i)
		if err != nil {
			fail(w, http.StatusInternalServerError, err.Error())
			return
		}
		l := Lookup{Record: v.rows[i], Index: i, Checkpoint: string(v.checkpoint), Proof: []string{}}
		if i < int64(len(v.receipts)) {
			l.Receipt = string(v.receipts[i])
		}
		for _, h := range proof {
			l.Proof = append(l.Proof, base64.StdEncoding.EncodeToString(h[:]))
		}
		body, _ := json.Marshal(l)
		send(w, "application/json", "public, max-age=5", body)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v.mu.RLock()
		stale := time.Since(v.read) > time.Second
		v.mu.RUnlock()
		if stale {
			v.Refresh() // a failed read keeps serving what the last good one found
		}
		v.mu.RLock()
		unread := v.checkpoint == nil
		v.mu.RUnlock()
		if unread {
			fail(w, http.StatusServiceUnavailable, "the registry's list can't be read yet")
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// tile is a C2SP hash tile ("<L>/<N>[.p/<W>]") or entry bundle ("entries/<N>[.p/<W>]") of the rows the checkpoint
// covers, and whether it is full, so never changes.
func (v *View) tile(path string) ([]byte, bool, error) {
	level, rest, ok := strings.Cut(path, "/")
	if !ok {
		return nil, false, errors.New("bad tile path")
	}
	if level == "entries" {
		level = "data"
	}
	t, err := sumtlog.ParseTilePath("tile/8/" + level + "/" + rest)
	if err != nil {
		return nil, false, err
	}
	need := t.N<<uint(t.H) + int64(t.W) // the rows the tile reaches, counted at its level
	if t.L > 0 {
		need <<= uint(t.H * t.L)
	}
	if need > v.size {
		return nil, false, errors.New("tile beyond the checkpoint")
	}
	full := t.W == 1<<uint(t.H)
	if t.L == -1 {
		var out []byte
		for i := t.N << uint(t.H); i < t.N<<uint(t.H)+int64(t.W); i++ {
			out = binary.BigEndian.AppendUint16(out, 32)
			out = append(out, tlog.LeafFor(v.lines[i])...)
		}
		return out, full, nil
	}
	data, err := sumtlog.ReadTileData(t, v.tree.Reader())
	return data, full, err
}
