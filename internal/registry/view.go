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
	size       int64 // the checkpoint's size: the rows served
}

// OpenView reads the registry in dir, whose checkpoints and receipts must be signed by the key vkey.
func OpenView(dir, vkey string) (*View, error) {
	v := &View{dir: dir, vkey: vkey, handles: map[string]int64{}}
	return v, v.Refresh()
}

// Refresh reads what the writer has added since the last read, and its latest checkpoint, which must be signed by the
// registry's key and match the rows read.
func (v *View) Refresh() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.read = time.Now()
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
	if err := v.readLines(0, recordsFile, func(line []byte) error {
		row, err := ParseRecord(line)
		if err != nil {
			return err
		}
		if _, ok := v.handles[row.Handle]; ok {
			return fmt.Errorf("the handle %q a second time", row.Handle)
		}
		if err := v.tree.Add(tlog.LeafFor(line)); err != nil {
			return err
		}
		v.handles[row.Handle] = int64(len(v.rows))
		v.rows = append(v.rows, row)
		v.lines = append(v.lines, line)
		return nil
	}); err != nil {
		return err
	}
	if err := v.readLines(1, receiptsFile, func(line []byte) error {
		raw, err := base64.StdEncoding.DecodeString(string(line))
		v.receipts = append(v.receipts, raw)
		return err
	}); err != nil {
		return err
	}
	if c.Size < v.size || c.Size > v.tree.Size() {
		return fmt.Errorf("the checkpoint is of %d rows; %d are served and %d read", c.Size, v.size, v.tree.Size())
	}
	root, err := v.tree.Root(c.Size)
	if err != nil {
		return err
	}
	if root != c.Root {
		return fmt.Errorf("the checkpoint's root isn't that of the first %d rows", c.Size)
	}
	v.checkpoint, v.size = cp, c.Size
	return nil
}

// readLines reads the whole lines added to a file since the last read.
func (v *View) readLines(k int, name string, take func([]byte) error) error {
	f, err := os.Open(filepath.Join(v.dir, name))
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Seek(v.offsets[k], io.SeekStart); err != nil {
		return err
	}
	br := bufio.NewReader(f)
	for {
		line, err := br.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			return nil // a line still being written waits for the next read
		}
		if err != nil {
			return err
		}
		if err := take(line[:len(line)-1]); err != nil {
			return fmt.Errorf("%s at byte %d: %w", name, v.offsets[k], err)
		}
		v.offsets[k] += int64(len(line))
	}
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
		send(w, "application/jsonl", "public, max-age=5", out.Bytes())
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
