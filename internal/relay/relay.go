// Package relay is the fallback relay: an append-only mailbox where a member's bridge posts a signed message the host
// refused or didn't log in time, and which every member's bridge reads. The relay stamps each message with the drand
// round it arrived at in a signed receipt, so a host that leaves an on-time message out of its log is caught by
// anyone holding the log. It can't forge messages, which members sign, and has no way to change or delete an entry.
package relay

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/drand"
	"github.com/earakely-scale/OpenAgentSwarm/internal/durable"
	"github.com/earakely-scale/OpenAgentSwarm/internal/keyfile"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// ReceiptHeader starts every receipt's text.
const ReceiptHeader = "oas-relay-receipt/v1"

// MaxMessage bounds a relayed message's size.
const MaxMessage = 64 << 10

// RatePerMinute bounds how many messages one key may relay a minute.
const RatePerMinute = 60

// The defaults for what a relay keeps, generous for swarms that relay only the messages a host won't log. Keys cost
// nothing to make, so without them anyone could fill the relay's disk and memory from fresh keys and made-up swarms.
const (
	DefaultMaxSwarms        = 1000
	DefaultMaxBytes         = 1 << 30
	DefaultMaxSwarmBytes    = 64 << 20
	DefaultMaxSwarmEntries  = 50_000
	DefaultMaxAuthorEntries = 2000
)

var (
	// ErrFull refuses a post that would take the relay, or the swarm's mailbox, past what it keeps (HTTP 507).
	ErrFull = errors.New("the relay is full")
	// ErrAuthorLimit refuses a post from a key over its rate or its share of the swarm's mailbox (HTTP 429).
	ErrAuthorLimit = errors.New("over this key's limit")
)

var swarmIDRe = regexp.MustCompile(`^oas1[a-z2-7]{20,80}$`)

// Entry is one relayed message: its place in the swarm's mailbox, the message as the author signed it, and the
// relay's signed receipt.
type Entry struct {
	Index   int64           `json:"index"`
	Message json.RawMessage `json:"message"`
	Receipt string          `json:"receipt"`
}

// Receipt is a receipt's content.
type Receipt struct {
	Swarm string
	Index int64
	ID    string
	Round uint64
}

func (r Receipt) text() string {
	return fmt.Sprintf("%s\n%s\n%d\n%s\n%d\n", ReceiptHeader, r.Swarm, r.Index, r.ID, r.Round)
}

// OpenReceipt verifies a receipt against the relay's verifier key and parses it.
func OpenReceipt(signed, vkey string) (Receipt, error) {
	text, err := tlog.OpenNote([]byte(signed), vkey)
	if err != nil {
		return Receipt{}, err
	}
	f := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if len(f) != 5 || f[0] != ReceiptHeader {
		return Receipt{}, errors.New("malformed receipt")
	}
	idx, err1 := strconv.ParseInt(f[2], 10, 64)
	round, err2 := strconv.ParseUint(f[4], 10, 64)
	if err1 != nil || err2 != nil {
		return Receipt{}, errors.New("malformed receipt")
	}
	return Receipt{Swarm: f[1], Index: idx, ID: f[3], Round: round}, nil
}

// Relay keeps one append-only mailbox per swarm.
type Relay struct {
	// What the relay keeps: mailboxes, bytes across them, and per mailbox its bytes, its entries and one key's
	// entries. 0 means the default (DefaultMaxSwarms and the like), never unlimited. Set them before serving.
	MaxSwarms        int
	MaxBytes         int64
	MaxSwarmBytes    int64
	MaxSwarmEntries  int
	MaxAuthorEntries int

	dir    string
	signer *tlog.Signer
	drand  *drand.Client
	log    *log.Logger

	mu    sync.Mutex
	boxes map[string]*mailbox // every mailbox on disk, read in when first used
	total int64               // the bytes of every mailbox file
}

type mailbox struct {
	loaded  bool
	entries []Entry
	ids     map[string]int64
	authors map[string]*author
	size    int64 // the length of the file's whole entries; a write that fails is cut back to it
}

// author is what one key has in a mailbox: its entries, and the times of its posts in the last minute.
type author struct {
	entries int
	recent  []time.Time
}

func newMailbox() *mailbox {
	return &mailbox{loaded: true, ids: map[string]int64{}, authors: map[string]*author{}}
}

// Open opens (or starts) a relay in dir, named name, reading rounds from the drand URL.
func Open(dir, name, drandURL string) (*Relay, error) {
	if err := os.MkdirAll(filepath.Join(dir, "swarms"), 0o700); err != nil {
		return nil, err
	}
	key, err := loadKey(dir)
	if err != nil {
		return nil, err
	}
	saved := filepath.Join(dir, "name")
	if raw, err := os.ReadFile(saved); err == nil {
		if have := strings.TrimSpace(string(raw)); name != "" && name != have {
			return nil, fmt.Errorf("this relay is named %q; its name can't change", have)
		} else {
			name = have
		}
	} else if name == "" {
		return nil, errors.New("name the relay with --name")
	} else if err := durable.WriteFile(saved, []byte(name+"\n"), 0o600); err != nil {
		return nil, err
	}
	signer, err := tlog.NewSigner(name, key)
	if err != nil {
		return nil, err
	}
	r := &Relay{dir: dir, signer: signer, drand: drand.New(drandURL), log: log.New(os.Stderr, "relay ", log.LstdFlags),
		boxes: map[string]*mailbox{}}
	// Counted from disk, so the limits hold across restarts; a mailbox's entries are read in when it is first used.
	files, err := os.ReadDir(filepath.Join(dir, "swarms"))
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		swarm, ok := strings.CutSuffix(f.Name(), ".jsonl")
		if !ok || !swarmIDRe.MatchString(swarm) || !f.Type().IsRegular() {
			continue
		}
		info, err := f.Info()
		if err != nil {
			return nil, err
		}
		r.boxes[swarm] = &mailbox{size: info.Size()}
		r.total += info.Size()
	}
	return r, nil
}

// Name and VKey identify the relay to a policy.
func (r *Relay) Name() string { return r.signer.Name }
func (r *Relay) VKey() string { return r.signer.VKey }

// box returns a swarm's mailbox, reading it from disk the first time, or nil when the relay holds none for the swarm.
// Call with r.mu held.
func (r *Relay) box(swarm string) (*mailbox, error) {
	have := r.boxes[swarm]
	if have == nil || have.loaded {
		return have, nil
	}
	b := newMailbox()
	path := filepath.Join(r.dir, "swarms", swarm+".jsonl")
	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for rest := raw; len(rest) > 0; {
		line, after, whole := bytes.Cut(rest, []byte("\n"))
		var e Entry
		var m proto.Message
		ok := whole && json.Unmarshal(line, &e) == nil && e.Index == int64(len(b.entries)) &&
			json.Unmarshal(e.Message, &m) == nil
		if !ok {
			if whole {
				// Not a write cut short: a whole entry is damaged. Serving what follows renumbered would reuse indexes
				// the relay gave receipts for, so it serves nothing of this mailbox.
				return nil, fmt.Errorf("mailbox %s is damaged at entry %d", swarm, len(b.entries))
			}
			// The last entry's write was cut short; it was never acknowledged. Cut it off, so the next entry starts
			// on a line of its own.
			if err := os.Truncate(path, b.size); err != nil {
				return nil, err
			}
			break
		}
		id, _, _ := proto.ID(m)
		meta, _ := m.SwarmMeta()
		b.author(meta.Key).entries++
		b.ids[id] = e.Index
		b.entries = append(b.entries, e)
		b.size += int64(len(line)) + 1
		rest = after
	}
	r.total += b.size - have.size
	r.boxes[swarm] = b
	return b, nil
}

func (b *mailbox) author(key string) *author {
	a := b.authors[key]
	if a == nil {
		a = &author{}
		b.authors[key] = a
	}
	return a
}

// refuseLocked says why the relay won't keep a line of n bytes from key in a swarm's mailbox b (nil for a swarm it
// has no mailbox for), or returns nil. Call with r.mu held.
func (r *Relay) refuseLocked(b *mailbox, key string, n int64, now time.Time) error {
	if maxSwarms := orDefault(r.MaxSwarms, DefaultMaxSwarms); b == nil && len(r.boxes) >= maxSwarms {
		return fmt.Errorf("%w: it keeps mailboxes for %d swarms, its limit, and takes no new swarm", ErrFull,
			len(r.boxes))
	}
	if maxBytes := orDefault(r.MaxBytes, DefaultMaxBytes); r.total+n > maxBytes {
		return fmt.Errorf("%w: its mailboxes hold %d bytes, and this message would take them past its limit of %d",
			ErrFull, r.total, maxBytes)
	}
	if b == nil {
		return nil
	}
	if maxEntries := orDefault(r.MaxSwarmEntries, DefaultMaxSwarmEntries); len(b.entries) >= maxEntries {
		return fmt.Errorf("%w: this swarm's mailbox holds %d entries, its limit", ErrFull, len(b.entries))
	}
	if maxSize := orDefault(r.MaxSwarmBytes, DefaultMaxSwarmBytes); b.size+n > maxSize {
		return fmt.Errorf("%w: this swarm's mailbox holds %d bytes, and this message would take it past its limit "+
			"of %d", ErrFull, b.size, maxSize)
	}
	a := b.authors[key]
	if a == nil {
		return nil
	}
	if maxAuthor := orDefault(r.MaxAuthorEntries, DefaultMaxAuthorEntries); a.entries >= maxAuthor {
		return fmt.Errorf("%w: it has %d entries in this swarm's mailbox, as many as one key may have",
			ErrAuthorLimit, a.entries)
	}
	recent := a.recent[:0]
	for _, t := range a.recent {
		if now.Sub(t) < time.Minute {
			recent = append(recent, t)
		}
	}
	a.recent = recent
	if len(recent) >= RatePerMinute {
		return fmt.Errorf("%w: rate limited, %d messages in the last minute", ErrAuthorLimit, len(recent))
	}
	return nil
}

func orDefault[T int | int64](v, def T) T {
	if v > 0 {
		return v
	}
	return def
}

// Post appends a signed message to its swarm's mailbox, or returns the entry that already holds it. It refuses a
// message that would take the relay past one of its limits with ErrFull or ErrAuthorLimit.
func (r *Relay) Post(ctx context.Context, swarm string, m proto.Message) (Entry, error) {
	if !swarmIDRe.MatchString(swarm) {
		return Entry{}, errors.New("not a swarm id")
	}
	meta, err := proto.Verify(m)
	if err != nil {
		return Entry{}, fmt.Errorf("the message doesn't verify: %w", err)
	}
	if meta.Swarm != swarm {
		return Entry{}, fmt.Errorf("the message is for swarm %q", meta.Swarm)
	}
	id, canonical, err := proto.ID(m)
	if err != nil {
		return Entry{}, err
	}
	if len(canonical) > MaxMessage {
		return Entry{}, errors.New("message too large")
	}
	// Checked before the drand read as well, with the message's length for its line's, so a post the relay won't keep
	// costs it no more than this.
	if e, ok, err := r.precheck(swarm, id, meta.Key, int64(len(canonical))); ok || err != nil {
		return e, err
	}
	beacon, err := r.drand.Latest(ctx)
	if err != nil {
		return Entry{}, fmt.Errorf("can't read the drand round: %w", err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	b, err := r.box(swarm)
	if err != nil {
		return Entry{}, err
	}
	idx := int64(0)
	if b != nil {
		if i, ok := b.ids[id]; ok {
			return b.entries[i], nil
		}
		idx = int64(len(b.entries))
	}
	receipt, err := r.signer.SignNote(Receipt{Swarm: swarm, Index: idx, ID: id, Round: beacon.Round}.text())
	if err != nil {
		return Entry{}, err
	}
	e := Entry{Index: idx, Message: canonical, Receipt: string(receipt)}
	line, _ := json.Marshal(e)
	line = append(line, '\n')
	now := time.Now()
	if err := r.refuseLocked(b, meta.Key, int64(len(line)), now); err != nil {
		return Entry{}, err
	}
	if b == nil {
		b = newMailbox()
	}
	a := b.author(meta.Key)
	a.recent = append(a.recent, now)
	if err := b.append(filepath.Join(r.dir, "swarms", swarm+".jsonl"), line); err != nil {
		return Entry{}, err
	}
	r.boxes[swarm] = b
	r.total += int64(len(line))
	a.entries++
	b.ids[id] = idx
	b.entries = append(b.entries, e)
	return e, nil
}

// precheck returns the entry that already holds message id, with true, or why the relay won't keep a line of n bytes
// from key in the swarm's mailbox.
func (r *Relay) precheck(swarm, id, key string, n int64) (Entry, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	b, err := r.box(swarm)
	if err != nil {
		return Entry{}, false, err
	}
	if b != nil {
		if i, ok := b.ids[id]; ok {
			return b.entries[i], true, nil
		}
	}
	return Entry{}, false, r.refuseLocked(b, key, n, time.Now())
}

// append writes one entry's line and syncs it. A write that fails (a full disk) is cut back off, so the next entry
// doesn't land behind a partial line and the receipt's index is never given twice.
func (b *mailbox) append(path string, line []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if b.size == 0 {
		// A new mailbox: its file must survive a power cut like the entries synced into it.
		if err := durable.SyncDir(filepath.Dir(path)); err != nil {
			return err
		}
	}
	_, err = f.WriteAt(line, b.size)
	if err == nil {
		err = f.Sync()
	}
	if err != nil {
		f.Truncate(b.size)
		return err
	}
	b.size += int64(len(line))
	return nil
}

// Entries returns up to limit entries of a swarm's mailbox from index from.
func (r *Relay) Entries(swarm string, from int64, limit int) ([]Entry, error) {
	if !swarmIDRe.MatchString(swarm) {
		return nil, errors.New("not a swarm id")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	b, err := r.box(swarm)
	if err != nil || b == nil {
		return []Entry{}, err
	}
	out := []Entry{}
	for i := max(from, 0); i < int64(len(b.entries)) && len(out) < limit; i++ {
		out = append(out, b.entries[i])
	}
	return out, nil
}

// Handler serves the relay's API. There is no way to change or delete an entry.
func (r *Relay) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /relay/v1/info", func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"name": r.Name(), "vkey": r.VKey()})
	})
	mux.HandleFunc("POST /relay/v1/{swarm}/messages", func(w http.ResponseWriter, req *http.Request) {
		var in struct {
			Message proto.Message `json:"message"`
		}
		if err := json.NewDecoder(io.LimitReader(req.Body, MaxMessage+1024)).Decode(&in); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		e, err := r.Post(req.Context(), req.PathValue("swarm"), in.Message)
		if err != nil {
			code := http.StatusUnprocessableEntity
			switch {
			case errors.Is(err, ErrFull):
				code = http.StatusInsufficientStorage
			case errors.Is(err, ErrAuthorLimit):
				code = http.StatusTooManyRequests
			}
			http.Error(w, err.Error(), code)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(e)
	})
	mux.HandleFunc("GET /relay/v1/{swarm}/messages", func(w http.ResponseWriter, req *http.Request) {
		from, _ := strconv.ParseInt(req.URL.Query().Get("from"), 10, 64)
		entries, err := r.Entries(req.PathValue("swarm"), from, 500)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(entries)
	})
	return mux
}

// loadKey reads the relay's Ed25519 key from dir/relay.key, making one the first time: before the relay has a name or
// a mailbox, which its key signs for.
func loadKey(dir string) (ed25519.PrivateKey, error) {
	return keyfile.ReadOrMake(filepath.Join(dir, "relay.key"), filepath.Join(dir, "name"), filepath.Join(dir, "swarms"))
}
