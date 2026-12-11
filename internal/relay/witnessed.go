package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"

	sumtlog "golang.org/x/mod/sumdb/tlog"

	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// Witnessed is a reader's copy of a relay's mailbox log, which it takes entries into only as far as a checkpoint the
// swarm's witness quorum cosigned covers them: every reader that does so reads one history, since the witnesses
// cosign one history of an origin (mailbox.go). It holds the leaves and receipts of the entries taken, so a checkpoint
// the relay signed that contradicts them is a portable proof (Fork), and the newest witnessed checkpoint it checked,
// which each later one must extend (by the relay's consistency proof where its leaves don't reach).
type Witnessed struct {
	Swarm, VKey string // the swarm, and the relay's note key

	mu       sync.Mutex
	tree     tlog.Tree
	receipts []string
	notices  noticeCount      // the entries held, counted as notices of their tenures (notice.go)
	cp       *tlog.Checkpoint // the newest witnessed checkpoint checked
	cpRaw    []byte
	last     *tlog.Checkpoint // the newest checkpoint the relay signed that was checked, witnessed or not
	lastRaw  []byte
	held     *tlog.Checkpoint // the newest witnessed checkpoint checked within the entries held, for Evidence
	heldRaw  []byte
}

// NewWitnessed starts a reader's copy of the swarm's mailbox on the relay with note key vkey.
func NewWitnessed(swarm, vkey string) *Witnessed { return &Witnessed{Swarm: swarm, VKey: vkey} }

// Size is how many entries the copy holds.
func (w *Witnessed) Size() int64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.tree.Size()
}

// Witnessed is the newest witnessed checkpoint the copy checked, or nil.
func (w *Witnessed) Checkpoint() []byte {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.cpRaw
}

// Fork is a portable proof that a relay showed two histories of a swarm's mailbox: a mailbox checkpoint it signed, and
// either a second checkpoint of the same size with another root (Other), or its receipts of the checkpoint's first
// Size entries (Receipts), whose leaves have another root. Or that a follow note it signed lies about its decision
// (Note and Entry, notice.go): the note claims its decision of the next tenure is the first notice of that tenure in
// the relay's witnessed mailbox, and the entry, under a checkpoint the relay signed (Checkpoint, the entry's), shows
// another. Anyone with the relay's key can check it (Check).
type Fork struct {
	Swarm      string          `json:"swarm"`
	Relay      string          `json:"relay"` // the relay's note key
	Checkpoint string          `json:"checkpoint"`
	Other      string          `json:"other,omitempty"`
	Receipts   []string        `json:"receipts,omitempty"`
	Note       string          `json:"note,omitempty"`
	Entry      *NoticeEvidence `json:"entry,omitempty"`
}

// Kind names what the proof shows: "checkpoints", "receipts" or "note".
func (f *Fork) Kind() string {
	switch {
	case f.Note != "":
		return "note"
	case f.Other != "":
		return "checkpoints"
	}
	return "receipts"
}

func (f *Fork) Error() string {
	switch f.Kind() {
	case "note":
		return "the relay signed a follow note whose decision isn't the first notice of its tenure in its own mailbox"
	case "checkpoints":
		return "the relay signed two checkpoints of the mailbox with one size and two roots"
	}
	return fmt.Sprintf("the relay signed a checkpoint of the mailbox that its own receipts of its first %d entries "+
		"contradict", len(f.Receipts))
}

// Check verifies the proof under the relay's key: nil means the relay signed two histories of the mailbox, or a follow
// note that lies about its decision.
func (f Fork) Check() error {
	if f.Note != "" {
		if f.Entry == nil || f.Checkpoint != f.Entry.Checkpoint {
			return errors.New("the proof's checkpoint isn't its entry's")
		}
		return f.noteLie()
	}
	origin := MailboxOrigin(f.Relay, f.Swarm)
	cp, err := tlog.ParseCheckpoint([]byte(f.Checkpoint), f.Relay)
	if err != nil {
		return fmt.Errorf("the checkpoint: %w", err)
	}
	if cp.Origin != origin {
		return fmt.Errorf("the checkpoint is of %q, not %q", cp.Origin, origin)
	}
	if f.Other != "" {
		other, err := tlog.ParseCheckpoint([]byte(f.Other), f.Relay)
		if err != nil {
			return fmt.Errorf("the other checkpoint: %w", err)
		}
		if other.Origin != origin || other.Size != cp.Size || other.Root == cp.Root {
			return errors.New("the two checkpoints aren't of one size with two roots")
		}
		return nil
	}
	if int64(len(f.Receipts)) != cp.Size {
		return fmt.Errorf("%d receipts for a checkpoint of %d entries", len(f.Receipts), cp.Size)
	}
	var leaves [][]byte
	for i, signed := range f.Receipts {
		rec, err := OpenReceipt(signed, f.Relay)
		if err != nil || rec.Swarm != f.Swarm || rec.Index != int64(i) {
			return fmt.Errorf("receipt %d isn't the relay's receipt of entry %d of this swarm's mailbox", i, i)
		}
		leaves = append(leaves, rec.Leaf())
	}
	root, err := tlog.TreeRoot(leaves)
	if err != nil {
		return err
	}
	if root == cp.Root {
		return errors.New("the receipts agree with the checkpoint")
	}
	return nil
}

// leaves checks entries read from index from: each carries the relay's receipt of its index in this swarm's mailbox,
// whose notice ordinal, if any, is its place among the notices of its tenure, as every notice's receipt names once one
// did (notice.go). Call with w.mu held.
func (w *Witnessed) leaves(entries []Entry, from int64) ([][]byte, error) {
	var out [][]byte
	count := w.notices.clone()
	for i, e := range entries {
		rec, err := OpenReceipt(e.Receipt, w.VKey)
		if err != nil || rec.Swarm != w.Swarm || rec.Index != from+int64(i) || e.Index != rec.Index {
			return nil, fmt.Errorf("entry %d carries no receipt of the relay's for it", from+int64(i))
		}
		if err := count.next(rec, e.Message); err != nil {
			return nil, err
		}
		out = append(out, rec.Leaf())
	}
	return out, nil
}

// hold adds entries checked by leaves to the copy. Call with w.mu held.
func (w *Witnessed) hold(entries []Entry, leaves [][]byte) {
	for i, l := range leaves {
		w.tree.Add(l)
		w.receipts = append(w.receipts, entries[i].Receipt)
		rec, _ := OpenReceipt(entries[i].Receipt, w.VKey)
		w.notices.next(rec, entries[i].Message)
	}
}

// Evidence is the evidence of entry i, which holds message, under the newest witnessed checkpoint the copy checked
// that its entries reach, or nil when no such checkpoint covers it.
func (w *Witnessed) Evidence(i int64, message json.RawMessage) *NoticeEvidence {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.held == nil || i < 0 || i >= w.held.Size {
		return nil
	}
	proof, err := w.tree.InclusionProof(w.held.Size, i)
	if err != nil {
		return nil
	}
	return &NoticeEvidence{Relay: w.VKey, Checkpoint: string(w.heldRaw), Index: i, Receipt: w.receipts[i],
		Message: append(json.RawMessage(nil), message...), Inclusion: proof}
}

// TakeUnchecked takes entries read after those held without a checkpoint: a reader that doesn't act on the relay's
// order now keeps its copy whole, for when it does.
func (w *Witnessed) TakeUnchecked(entries []Entry) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	leaves, err := w.leaves(entries, w.tree.Size())
	if err != nil {
		return err
	}
	w.hold(entries, leaves)
	return nil
}

// Prover fetches the relay's proof that its mailbox of size n extends its first m entries.
type Prover func(m, n int64) (sumtlog.TreeProof, error)

// Take checks entries read after those held, from index Size(), and a mailbox checkpoint the relay served, against the
// copy, and takes the entries a checkpoint cosigned by quorum of witnesses covers: this one, or one checked before.
// It returns how many it took. A checkpoint the relay signed that the copy's receipts contradict, or one of the size
// of the newest witnessed checkpoint with another root, is a *Fork. A checkpoint past the entries read is checked by
// the relay's consistency proof (prove), as each witnessed checkpoint is against the one before it.
func (w *Witnessed) Take(entries []Entry, checkpoint []byte, witnesses []string, quorum int, prove Prover) (int,
	error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	m := w.tree.Size()
	leaves, err := w.leaves(entries, m)
	if err != nil {
		return 0, err
	}
	k := int64(len(leaves))
	if checkpoint != nil {
		if err := w.check(checkpoint, leaves, entries, witnesses, quorum, prove); err != nil {
			return 0, err
		}
	}
	if w.cp == nil {
		return 0, nil
	}
	take := max(0, min(k, w.cp.Size-m))
	w.hold(entries[:take], leaves[:take])
	if w.cp.Size <= w.tree.Size() {
		w.held, w.heldRaw = w.cp, w.cpRaw
	}
	return int(take), nil
}

// check checks a checkpoint against the copy and the entries read past it, and keeps it as the newest witnessed one
// when the quorum cosigned it. Call with w.mu held.
func (w *Witnessed) check(raw []byte, leaves [][]byte, entries []Entry, witnesses []string, quorum int,
	prove Prover) error {
	cp, err := tlog.ParseCheckpoint(raw, w.VKey, witnesses...)
	if err != nil {
		return fmt.Errorf("the mailbox checkpoint: %w", err)
	}
	if origin := MailboxOrigin(w.VKey, w.Swarm); cp.Origin != origin {
		return fmt.Errorf("the mailbox checkpoint is of %q, not %q", cp.Origin, origin)
	}
	signed := bareNote(raw)
	for _, seen := range []struct {
		cp  *tlog.Checkpoint
		raw []byte
	}{{w.cp, w.cpRaw}, {w.last, w.lastRaw}} {
		if seen.cp != nil && cp.Size == seen.cp.Size && cp.Root != seen.cp.Root {
			return &Fork{Swarm: w.Swarm, Relay: w.VKey, Checkpoint: string(bareNote(seen.raw)), Other: string(signed)}
		}
	}
	if w.last == nil || cp.Size >= w.last.Size {
		w.last, w.lastRaw = cp, raw
	}
	m, k, n := w.tree.Size(), int64(len(leaves)), cp.Size
	fork := func(held int64) error {
		f := &Fork{Swarm: w.Swarm, Relay: w.VKey, Checkpoint: string(signed)}
		f.Receipts = append(f.Receipts, w.receipts[:min(held, m)]...)
		for i := int64(0); i < held-m; i++ {
			f.Receipts = append(f.Receipts, entries[i].Receipt)
		}
		return f
	}
	switch {
	case n <= m:
		root, err := w.tree.Root(n)
		if err != nil {
			return err
		}
		if root != cp.Root {
			return fork(n)
		}
	case n <= m+k:
		root, err := w.tree.RootAfter(leaves[:n-m])
		if err != nil {
			return err
		}
		if root != cp.Root {
			return fork(n)
		}
	default:
		if prove == nil {
			return nil
		}
		root, err := w.tree.RootAfter(leaves)
		if err != nil {
			return err
		}
		proof, err := prove(m+k, n)
		if err != nil {
			return fmt.Errorf("the relay's proof that its mailbox of %d entries extends the %d read: %w", n, m+k, err)
		}
		if err := tlog.CheckConsistency(proof, n, cp.Root, m+k, root); err != nil {
			return fmt.Errorf("the relay's checkpoint of %d entries doesn't extend the %d it served", n, m+k)
		}
	}
	if tlog.Cosigners(raw, witnesses) < quorum || w.cp != nil && n <= w.cp.Size {
		return nil
	}
	if w.cp != nil && w.cp.Size > m+k {
		// The newest witnessed checkpoint reaches past every entry read: the new one must extend it.
		if prove == nil {
			return nil
		}
		proof, err := prove(w.cp.Size, n)
		if err != nil {
			return fmt.Errorf("the relay's proof that its mailbox of %d entries extends %d: %w", n, w.cp.Size, err)
		}
		if err := tlog.CheckConsistency(proof, n, cp.Root, w.cp.Size, w.cp.Root); err != nil {
			return fmt.Errorf("the relay's witnessed checkpoint of %d entries doesn't extend its witnessed one of %d",
				n, w.cp.Size)
		}
	}
	w.cp, w.cpRaw = cp, raw
	return nil
}

// bareNote is a signed note without the lines after its first signature line: the relay's own signature, when the
// relay signed first, which a fork's evidence needs.
func bareNote(raw []byte) []byte {
	text, sigs, ok := bytes.Cut(raw, []byte("\n\n"))
	if !ok {
		return raw
	}
	first, _, _ := bytes.Cut(sigs, []byte("\n"))
	return append(append(append([]byte(nil), text...), "\n\n"...), append(first, '\n')...)
}

// FetchCheckpoint reads the relay's mailbox checkpoint for the swarm (nil, nil when it holds none yet).
func FetchCheckpoint(ctx context.Context, client *http.Client, relayURL, swarm string) ([]byte, error) {
	raw, status, err := get(ctx, client, strings.TrimSuffix(relayURL, "/")+"/relay/v1/"+swarm+"/checkpoint", 1<<16)
	if status == http.StatusNotFound {
		return nil, nil
	}
	return raw, err
}

// FetchConsistency is a Prover that asks the relay.
func FetchConsistency(ctx context.Context, client *http.Client, relayURL, swarm string) Prover {
	return func(m, n int64) (sumtlog.TreeProof, error) {
		raw, _, err := get(ctx, client, fmt.Sprintf("%s/relay/v1/%s/consistency?old=%d&new=%d",
			strings.TrimSuffix(relayURL, "/"), swarm, m, n), 1<<16)
		if err != nil {
			return nil, err
		}
		var p sumtlog.TreeProof
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		return p, nil
	}
}

// FetchFromWitnesses asks witnesses for the newest checkpoint each cosigned of the swarm's mailbox on the relay with
// note key vkey, and returns the newest one with every cosignature they gave of it: a reader whose relay doesn't serve
// a witnessed checkpoint gets one from them, and checks the relay's entries against it.
func FetchFromWitnesses(ctx context.Context, client *http.Client, vkey, swarm string, urls []string) []byte {
	path := "/" + OriginHash(MailboxOrigin(vkey, swarm)) + "/checkpoint"
	var copies [][]byte
	var best []byte
	var bestSize int64 = -1
	for _, u := range urls {
		raw, _, err := get(ctx, client, strings.TrimSuffix(u, "/")+path, 1<<16)
		if err != nil {
			continue
		}
		cp, err := tlog.ParseCheckpoint(raw, vkey)
		if err != nil || cp.Origin != MailboxOrigin(vkey, swarm) {
			continue
		}
		copies = append(copies, raw)
		if cp.Size > bestSize {
			best, bestSize = bareNote(raw), cp.Size
		}
	}
	if best == nil {
		return nil
	}
	return tlog.MergeCosignatures(best, copies...)
}

func get(ctx context.Context, client *http.Client, url string, limit int64) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, 0, err
	}
	if faultReader != nil {
		faultReader(ctx, req)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode, fmt.Errorf("%s: %s", resp.Status, strings.TrimSpace(string(raw)))
	}
	return raw, resp.StatusCode, err
}

// FetchEntries reads a page of the swarm's mailbox from index from.
func FetchEntries(ctx context.Context, client *http.Client, relayURL, swarm string, from int64) ([]Entry, error) {
	raw, _, err := get(ctx, client, fmt.Sprintf("%s/relay/v1/%s/messages?from=%d", strings.TrimSuffix(relayURL, "/"),
		swarm, from), 64<<20)
	if err != nil {
		return nil, err
	}
	var entries []Entry
	err = json.Unmarshal(raw, &entries)
	return entries, err
}

type readerKey struct{}

// ReaderContext names who reads a relay with ctx. Only a build with the faults tag sends the name (faults.go), so that
// a relay the chaos suite makes lie can show each reader its own mailbox.
func ReaderContext(ctx context.Context, name string) context.Context {
	return context.WithValue(ctx, readerKey{}, name)
}

// faultReader, set only in a build with the faults tag, puts the reader's name on a request to a relay.
var faultReader func(ctx context.Context, req *http.Request)
