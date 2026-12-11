// Package witness is a c2sp.org/tlog-witness witness: it remembers the latest checkpoint it cosigned for each log it
// knows, cosigns a new one only if a consistency proof shows it extends that one, and answers with a
// c2sp.org/tlog-cosignature cosignature/v1 line, so a host can't show different members different histories. It
// serves any log configured in advance, OAS swarms or not, and learns new logs from witness network log lists
// ("logs/v0"), such as the one every OAS host publishes for its swarms.
package witness

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/sumdb/note"
	sumtlog "golang.org/x/mod/sumdb/tlog"

	"github.com/earakely-scale/OpenAgentSwarm/internal/durable"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// PullEvery is how often a witness rereads its log lists. A checkpoint of a log it doesn't know makes it reread them
// at once, so a swarm a host has just created is witnessed on its first checkpoint, but such reads come at most once
// per PullAfter: requests for unknown logs share one read, and can't make the witness hammer the lists.
const (
	PullEvery = time.Minute
	PullAfter = time.Second
)

// emptyRoot is the RFC 6962 root of the empty tree, the SHA-256 of nothing.
var emptyRoot = sumtlog.Hash(sha256.Sum256(nil))

// Witness cosigns checkpoints.
type Witness struct {
	dir      string
	cosigner *tlog.Cosigner
	client   *http.Client

	mu   sync.Mutex
	logs map[string]*logState

	pullMu sync.Mutex
	lists  []string
	// FollowLists, on unless the operator turns it off, has the witness also read, beside each host list
	// (<host>/witness/logs), the lists the host names at <host>/witness/lists: its witnessed swarms' standbys', which
	// name the origin a swarm goes on under after an exit, and their relays', which name each swarm's mailbox. A
	// rules-5 committee acts on its relay's order only once the swarm's witnesses cosign the mailbox, so a witness that
	// read only its hosts' lists would hold the swarm at its first handoff.
	FollowLists bool
	followed    []string  // lists found that way, read from then on even with their host down
	lastPull    time.Time // when the last read of the lists started
	lastDemand  time.Time // when the last read for an unknown log started
}

type logState struct {
	// Keys are the verifier keys the log signs its checkpoints with.
	Keys []string `json:"keys"`
	// HostVKey is the one key a witness from before the standard API pinned on first sight; New moves it to Keys.
	HostVKey string       `json:"host_vkey,omitempty"`
	Size     int64        `json:"size"`
	Root     sumtlog.Hash `json:"root"`
	// Checkpoint is the latest checkpoint cosigned, with the log's signatures and this witness's cosignature.
	Checkpoint string `json:"checkpoint,omitempty"`
}

// New opens a witness that keeps its state in dir and cosigns as name.
func New(dir, name string, key ed25519.PrivateKey) (*Witness, error) {
	c, err := tlog.NewCosigner(name, key)
	if err != nil {
		return nil, err
	}
	w := &Witness{dir: dir, cosigner: c, logs: map[string]*logState{}, client: &http.Client{Timeout: 10 * time.Second},
		FollowLists: true}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(filepath.Join(dir, "logs.json"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err == nil {
		if err := json.Unmarshal(raw, &w.logs); err != nil {
			return nil, fmt.Errorf("logs.json: %w", err)
		}
	}
	for _, st := range w.logs {
		if len(st.Keys) == 0 && st.HostVKey != "" {
			st.Keys, st.HostVKey = []string{st.HostVKey}, ""
		}
	}
	return w, nil
}

// VKey is the witness's cosignature/v1 verifier key.
func (w *Witness) VKey() string { return w.cosigner.VKey }

// save writes the witness's state durably: whole, synced, and with the directory synced after the rename, so the
// size a cosignature vouches for outlives a power cut. Call with w.mu held.
func (w *Witness) save() error {
	raw, err := json.MarshalIndent(w.logs, "", " ")
	if err != nil {
		return err
	}
	return durable.WriteFile(filepath.Join(w.dir, "logs.json"), raw, 0o600)
}

// AddLog configures a log: the witness cosigns checkpoints for origin signed by one of vkeys. A log it already knows
// keeps its keys, and adding a key it lacks is refused: changing whom a log trusts is for the operator to do by hand.
func (w *Witness) AddLog(origin string, vkeys ...string) error {
	if origin == "" || strings.ContainsAny(origin, "\n") || len(vkeys) == 0 {
		return errors.New("a log needs an origin and at least one key")
	}
	for _, k := range vkeys {
		if _, err := tlog.NewVerifier(k); err != nil {
			return fmt.Errorf("log %s: key %q: %w", origin, k, err)
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if st := w.logs[origin]; st != nil {
		for _, k := range vkeys {
			if !contains(st.Keys, k) {
				return fmt.Errorf("log %s is known with other keys", origin)
			}
		}
		return nil
	}
	w.logs[origin] = &logState{Keys: append([]string(nil), vkeys...)}
	if err := w.save(); err != nil {
		delete(w.logs, origin)
		return err
	}
	return nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// AddLogList adds a source of logs, an http(s) URL or a file path holding a witness network log list, and reads it.
// The witness reads it again every PullEvery, and when it is asked about a log it doesn't know.
func (w *Witness) AddLogList(ctx context.Context, src string) {
	w.pullMu.Lock()
	w.lists = append(w.lists, src)
	w.pullMu.Unlock()
	w.Pull(ctx)
}

// Pull reads every log list and adds the logs it doesn't know yet. Like witnessctl pull-logs it never changes the keys
// of a log it knows, and it takes from a list only logs whose origin is in the namespace of the key that signs them
// (the key's name, or that name followed by "/"), so one host's list can't claim another host's swarms.
func (w *Witness) Pull(ctx context.Context) {
	w.pullMu.Lock()
	defer w.pullMu.Unlock()
	w.pullLocked(ctx)
}

// pullSince rereads the lists for a log a request that arrived at since doesn't find, unless a read that started
// after it has already run, waiting first until PullAfter has passed since the last such read.
func (w *Witness) pullSince(ctx context.Context, since time.Time) {
	w.pullMu.Lock()
	defer w.pullMu.Unlock()
	if len(w.lists) == 0 || w.lastPull.After(since) {
		return
	}
	if wait := proto.Paced(PullAfter) - time.Since(w.lastDemand); wait > 0 {
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return
		}
	}
	w.lastDemand = time.Now()
	w.pullLocked(ctx)
}

// maxFollowed caps how many lists one host may point a witness at.
const maxFollowed = 32

func (w *Witness) pullLocked(ctx context.Context) {
	w.lastPull = time.Now()
	if w.FollowLists {
		seen := map[string]bool{}
		for _, u := range w.followed {
			seen[u] = true
		}
		for _, src := range w.lists {
			base, ok := strings.CutSuffix(src, "/witness/logs")
			if !ok || (!strings.HasPrefix(src, "http://") && !strings.HasPrefix(src, "https://")) {
				continue
			}
			raw, err := w.read(ctx, base+"/witness/lists")
			if err != nil {
				continue // a host from before /witness/lists, or one down: its own list is read below
			}
			n := 0
			for _, u := range strings.Fields(string(raw)) {
				if n < maxFollowed && !seen[u] && strings.HasSuffix(u, "/witness/logs") &&
					(strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://")) {
					seen[u], n = true, n+1
					w.followed = append(w.followed, u)
				}
			}
		}
	}
	for _, src := range append(append([]string(nil), w.lists...), w.followed...) {
		raw, err := w.read(ctx, src)
		if err != nil {
			log.Printf("witness: log list %s: %v", src, err)
			continue
		}
		logs, err := ParseLogList(raw)
		if err != nil {
			log.Printf("witness: log list %s: %v", src, err)
			continue
		}
		w.mu.Lock()
		var added []string
		for _, l := range logs {
			name := strings.SplitN(l.VKey, "+", 2)[0]
			if (l.Origin != name && !strings.HasPrefix(l.Origin, name+"/")) || strings.Contains(l.Origin, "\n") ||
				w.logs[l.Origin] != nil {
				continue
			}
			w.logs[l.Origin] = &logState{Keys: []string{l.VKey}}
			added = append(added, l.Origin)
		}
		if len(added) > 0 {
			if err := w.save(); err != nil {
				log.Printf("witness: log list %s: %v", src, err)
				for _, o := range added {
					delete(w.logs, o)
				}
			}
		}
		w.mu.Unlock()
	}
}

func (w *Witness) read(ctx context.Context, src string) ([]byte, error) {
	if !strings.HasPrefix(src, "http://") && !strings.HasPrefix(src, "https://") {
		return os.ReadFile(src)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src, nil)
	if err != nil {
		return nil, err
	}
	resp, err := w.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s", resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 8<<20))
}

// Sources is what a witness says of where it learns logs (GET /witness/sources): whether it follows the lists its
// hosts name, and the lists it reads, its own and those it followed, by URL. A member checks there that the swarm's
// witnesses will learn its relay's mailbox before voting a committee on (bridge.MailboxWitnessing).
type Sources struct {
	FollowLists bool     `json:"follow_lists"`
	Lists       []string `json:"lists"`
}

// Sources says where the witness learns logs. Lists read from files aren't named.
func (w *Witness) Sources() Sources {
	w.pullMu.Lock()
	defer w.pullMu.Unlock()
	out := Sources{FollowLists: w.FollowLists, Lists: []string{}}
	for _, src := range append(append([]string(nil), w.lists...), w.followed...) {
		if strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://") {
			out.Lists = append(out.Lists, src)
		}
	}
	return out
}

// Run rereads the log lists every PullEvery until ctx ends.
func (w *Witness) Run(ctx context.Context) {
	t := time.NewTicker(proto.Paced(PullEvery))
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			w.Pull(ctx)
		}
	}
}

// ListedLog is one entry of a witness network log list.
type ListedLog struct {
	VKey   string
	Origin string
}

// ParseLogList parses a witness network log list: a "logs/v0" header, then for each log a "vkey <key>" line,
// optionally followed by "origin <origin>" (the key's name when absent). Comments ("#") and empty lines are skipped,
// as are other keywords and keys this witness can't verify.
func ParseLogList(raw []byte) ([]ListedLog, error) {
	var out []ListedLog
	header := false
	var cur *ListedLog
	flush := func() {
		if cur != nil {
			if cur.Origin == "" {
				cur.Origin = strings.SplitN(cur.VKey, "+", 2)[0]
			}
			if _, err := tlog.NewVerifier(cur.VKey); err == nil {
				out = append(out, *cur)
			}
		}
		cur = nil
	}
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !header {
			if line != "logs/v0" {
				return nil, fmt.Errorf("not a log list: header %q", line)
			}
			header = true
			continue
		}
		key, value, _ := strings.Cut(line, " ")
		switch {
		case key == "vkey":
			flush()
			cur = &ListedLog{VKey: value}
		case cur == nil:
			return nil, fmt.Errorf("expected a vkey line, got %q", line)
		case key == "origin":
			cur.Origin = value
		}
	}
	flush()
	return out, sc.Err()
}

// Error is a refused add-checkpoint request, with the HTTP status c2sp.org/tlog-witness gives it.
type Error struct {
	Status int
	Reason string
}

func (e *Error) Error() string { return e.Reason }

func refuse(status int, format string, args ...any) *Error {
	return &Error{Status: status, Reason: fmt.Sprintf(format, args...)}
}

// ErrConflict carries the size the witness last cosigned, so the host can prove consistency from it (409).
type ErrConflict struct{ Size int64 }

func (e ErrConflict) Error() string { return fmt.Sprintf("witness is at size %d", e.Size) }

// Add handles an add-checkpoint request body and returns the cosignature line. Its refusals are *Error or
// ErrConflict; any other error means the witness couldn't record the checkpoint and cosigned nothing.
func (w *Witness) Add(ctx context.Context, body []byte) ([]byte, error) {
	arrived := time.Now()
	old, proof, signed, err := tlog.ParseAddCheckpointRequest(body)
	if err != nil {
		return nil, refuse(http.StatusBadRequest, "%v", err)
	}
	origin, _, _ := strings.Cut(string(signed), "\n")
	keys := w.keys(origin)
	if keys == nil {
		w.pullSince(ctx, arrived)
		keys = w.keys(origin)
	}
	if keys == nil {
		return nil, refuse(http.StatusNotFound, "this witness doesn't know the log %q", origin)
	}
	var vs []note.Verifier
	for _, k := range keys {
		if v, err := tlog.NewVerifier(k); err == nil {
			vs = append(vs, v)
		}
	}
	n, err := note.Open(signed, note.VerifierList(vs...))
	var unverified *note.UnverifiedNoteError
	var invalid *note.InvalidSignatureError
	switch {
	case errors.As(err, &unverified):
		return nil, refuse(http.StatusForbidden, "the checkpoint carries no signature from a key this witness trusts for %q",
			origin)
	case errors.As(err, &invalid):
		return nil, refuse(http.StatusForbidden, "a signature from a trusted key doesn't verify")
	case err != nil:
		return nil, refuse(http.StatusBadRequest, "malformed checkpoint: %v", err)
	}
	cp, err := tlog.ParseCheckpointText(n.Text)
	if err != nil {
		return nil, refuse(http.StatusBadRequest, "%v", err)
	}
	if old > cp.Size {
		return nil, refuse(http.StatusBadRequest, "the old size %d is past the checkpoint's %d", old, cp.Size)
	}

	// Checking the old size and recording the new checkpoint happen under one lock, so two requests can't roll the
	// log back.
	w.mu.Lock()
	defer w.mu.Unlock()
	st := w.logs[origin]
	if old != st.Size {
		return nil, ErrConflict{Size: st.Size}
	}
	if cp.Size == 0 && cp.Root != emptyRoot {
		return nil, refuse(http.StatusUnprocessableEntity, "a checkpoint of size 0 must have the empty tree's root")
	}
	if old == 0 && len(proof) > 0 {
		return nil, refuse(http.StatusUnprocessableEntity, "a consistency proof from size 0 must be empty")
	}
	if old > 0 {
		if err := sumtlog.CheckTree(proof, cp.Size, cp.Root, old, st.Root); err != nil {
			log.Printf("witness: %s: a checkpoint at %d doesn't extend the one cosigned at %d:\n%s", origin, cp.Size,
				old, signed)
			return nil, refuse(http.StatusUnprocessableEntity,
				"the checkpoint isn't consistent with the one cosigned at %d", old)
		}
	}
	lines, err := w.cosigner.Lines(n.Text)
	if err != nil {
		return nil, refuse(http.StatusBadRequest, "%v", err)
	}
	var verified strings.Builder
	verified.WriteString(n.Text + "\n")
	for _, s := range n.Sigs {
		verified.WriteString("— " + s.Name + " " + s.Base64 + "\n")
	}
	prev := *st
	st.Size, st.Root, st.Checkpoint = cp.Size, cp.Root, verified.String()+string(lines)
	if err := w.save(); err != nil {
		*st = prev
		return nil, fmt.Errorf("can't record the checkpoint: %w", err)
	}
	return lines, nil
}

// keys are the keys a log is known with, or nil if the witness doesn't know it.
func (w *Witness) keys(origin string) []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if st := w.logs[origin]; st != nil {
		return append([]string(nil), st.Keys...)
	}
	return nil
}

// Checkpoint is the latest checkpoint the witness cosigned for origin, with the log's signatures it verified and its
// own cosignature, or nil.
func (w *Witness) Checkpoint(origin string) []byte {
	w.mu.Lock()
	defer w.mu.Unlock()
	if st := w.logs[origin]; st != nil && st.Checkpoint != "" {
		return []byte(st.Checkpoint)
	}
	return nil
}

// Handler serves the c2sp.org/tlog-witness API with one prefix for submission and monitoring: POST /add-checkpoint
// and GET /<hex SHA-256 of an origin>/checkpoint. GET /info, an OAS addition, gives the witness's name and key.
func (w *Witness) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /add-checkpoint", func(rw http.ResponseWriter, req *http.Request) {
		body, err := io.ReadAll(io.LimitReader(req.Body, 1<<20))
		if err != nil {
			http.Error(rw, err.Error(), http.StatusBadRequest)
			return
		}
		out, err := w.Add(req.Context(), body)
		var conflict ErrConflict
		var refused *Error
		switch {
		case errors.As(err, &conflict):
			rw.Header().Set("Content-Type", "text/x.tlog.size")
			rw.WriteHeader(http.StatusConflict)
			fmt.Fprintf(rw, "%d\n", conflict.Size)
		case errors.As(err, &refused):
			http.Error(rw, refused.Reason, refused.Status)
		case err != nil:
			http.Error(rw, err.Error(), http.StatusInternalServerError)
		default:
			rw.Header().Set("Content-Type", "text/plain; charset=utf-8")
			rw.Write(out)
		}
	})
	mux.HandleFunc("GET /witness/sources", func(rw http.ResponseWriter, req *http.Request) {
		rw.Header().Set("Content-Type", "application/json")
		json.NewEncoder(rw).Encode(w.Sources())
	})
	mux.HandleFunc("GET /{hash}/checkpoint", func(rw http.ResponseWriter, req *http.Request) {
		want := req.PathValue("hash")
		var found []byte
		w.mu.Lock()
		for origin := range w.logs {
			if sum := sha256.Sum256([]byte(origin)); hex.EncodeToString(sum[:]) == want {
				found = []byte(w.logs[origin].Checkpoint)
			}
		}
		w.mu.Unlock()
		if len(found) == 0 {
			w.mu.Lock()
			known := false
			for origin := range w.logs {
				if sum := sha256.Sum256([]byte(origin)); hex.EncodeToString(sum[:]) == want {
					known = true
				}
			}
			w.mu.Unlock()
			if known {
				rw.WriteHeader(http.StatusNoContent) // it knows the log and has cosigned none of it yet
				return
			}
			http.Error(rw, "this witness doesn't know that log", http.StatusNotFound)
			return
		}
		rw.Header().Set("Content-Type", "text/plain; charset=utf-8")
		rw.Write(found)
	})
	mux.HandleFunc("GET /info", func(rw http.ResponseWriter, req *http.Request) {
		rw.Header().Set("Content-Type", "application/json")
		json.NewEncoder(rw).Encode(map[string]string{"name": w.cosigner.Name(), "vkey": w.VKey()})
	})
	return mux
}
