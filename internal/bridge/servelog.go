package bridge

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"path"
	"strconv"
	"strings"

	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// LogHandler serves this member's copy of the log, for reading only, under the paths the swarm's host serves it at, so
// whoever reads from the host can read from a member instead and checks it the same way. It serves the newest final
// checkpoint this bridge checked its own entries against, and no entry past it: a reader never gets one that the
// witnesses haven't vouched for. Who may read is as at the host (CheckReader).
func (b *Bridge) LogHandler() http.Handler {
	mux := http.NewServeMux()
	at := "GET /s/{swarm}"
	mux.HandleFunc(at+"/checkpoint", func(w http.ResponseWriter, r *http.Request) {
		_, raw := b.finalCheckpoint()
		if raw == "" {
			http.Error(w, "this copy holds no final checkpoint yet", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write([]byte(raw))
	})
	mux.HandleFunc(at+"/tile/{path...}", func(w http.ResponseWriter, r *http.Request) {
		data, err := b.tile(r.PathValue("path"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Write(data)
	})
	mux.HandleFunc(at+"/proof", b.serveProof)
	mux.HandleFunc(at+"/entries", b.reads(b.serveEntries))
	mux.HandleFunc(at+"/snapshot", b.reads(func(w http.ResponseWriter, r *http.Request) {
		host.ServeSnapshot(w, r, b.TickMaps())
	}))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// By the address and not the config's handle, which it may lack. The address changes when the swarm moves.
		if !strings.HasPrefix(r.URL.Path, "/s/"+path.Base(b.Config().SwarmURL)+"/") {
			http.NotFound(w, r)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// finalCheckpoint is the newest final checkpoint the bridge holds, and the size it covers; "" for none.
func (b *Bridge) finalCheckpoint() (size int64, raw string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return sizeOf(b.cp), b.cpRaw
}

func (b *Bridge) reads(f http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := b.CheckReader(r); err != nil {
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		}
		f(w, r)
	}
}

func (b *Bridge) tile(path string) ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	r := b.entries.reader(&b.tree)
	defer r.close()
	return tlog.ReadTile(path, min(sizeOf(b.cp), b.tree.Size()), b.tree.Reader(), func(i int64) ([]byte, error) {
		raw, err := r.message(i)
		if err != nil {
			return nil, err
		}
		return tlog.LeafFor(raw), nil
	})
}

func (b *Bridge) serveProof(w http.ResponseWriter, r *http.Request) {
	from, _ := strconv.ParseInt(r.URL.Query().Get("from"), 10, 64)
	to, _ := strconv.ParseInt(r.URL.Query().Get("to"), 10, 64)
	b.mu.Lock()
	defer b.mu.Unlock()
	if from <= 0 || to < from || to > min(sizeOf(b.cp), b.tree.Size()) {
		http.Error(w, "bad range", http.StatusBadRequest)
		return
	}
	p, err := b.tree.ConsistencyProof(to, from)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(p)
}

func (b *Bridge) serveEntries(w http.ResponseWriter, r *http.Request) {
	from, _ := strconv.ParseInt(r.URL.Query().Get("from"), 10, 64)
	limit, _ := strconv.ParseInt(r.URL.Query().Get("limit"), 10, 64)
	if limit <= 0 || limit > 1000 {
		limit = 1000
	}
	size, _ := b.finalCheckpoint()
	from = min(max(from, 0), size)
	to := min(from+limit, size)
	out := []host.Entry{}
	for e, err := range b.EntriesBetween(from, to) {
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		out = append(out, e)
	}
	if int64(len(out)) != to-from {
		// Never a short page: a reader takes one for the log's end. An exit cut this replica back meanwhile.
		http.Error(w, fmt.Sprintf("this copy can't read entry %d", from+int64(len(out))), http.StatusInternalServerError)
		return
	}
	w.Header().Set("OAS-Log-Size", strconv.FormatInt(size, 10))
	host.WriteEntries(w, out)
}

// listenLog opens the address the config serves this member's copy on, or nil for none. It takes a loopback address
// alone: only programs on this machine read it.
func (b *Bridge) listenLog() (net.Listener, error) {
	addr := b.cfg.ServeLog
	if addr == "" {
		return nil, nil
	}
	h, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("serve_log %q: %w", addr, err)
	}
	if ip := net.ParseIP(h); ip == nil || !ip.IsLoopback() {
		return nil, fmt.Errorf("serve_log %q: a member's copy is served on a loopback address alone, such as "+
			"127.0.0.1:7070", addr)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("serve_log: %w", err)
	}
	return ln, nil
}
