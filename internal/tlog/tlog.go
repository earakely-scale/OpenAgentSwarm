// Package tlog is a small append-only Merkle log in the C2SP tlog-tiles shape: RFC 6962 hashing (from Go's own
// sumdb implementation), signed-note checkpoints, and tiles served at C2SP paths. Entries are the 32-byte SHA-256
// commitments of signed swarm messages; the messages themselves are stored beside the log by hash.
package tlog

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math/bits"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/mod/sumdb/note"
	sumtlog "golang.org/x/mod/sumdb/tlog"

	"github.com/earakely-scale/OpenAgentSwarm/internal/durable"
)

// Log is a file-backed append-only log.
type Log struct {
	// wmu orders appends, which write and sync the file holding only it, so readers of the entries in memory, under
	// mu, don't wait for the disk.
	wmu    sync.Mutex
	mu     sync.RWMutex
	dir    string
	f      *os.File
	leaves []byte // the entries, 32 bytes each
	hashes []sumtlog.Hash
	broken error // set when a failed append couldn't be undone
}

// Open opens (or creates) a log in dir.
func Open(dir string) (*Log, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "leaves")
	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	l := &Log{dir: dir}
	if len(raw)%32 != 0 {
		raw = raw[:len(raw)/32*32] // a torn final write: keep only whole entries
	}
	l.leaves = make([]byte, 0, len(raw))
	for i := 0; i+32 <= len(raw); i += 32 {
		if _, err := l.add(raw[i : i+32]); err != nil {
			return nil, err
		}
	}
	l.f, err = os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}
	if raw == nil {
		// A new log: its file must outlive a power cut as surely as the entries synced into it.
		if err := durable.SyncDir(dir); err != nil {
			l.f.Close()
			return nil, err
		}
	}
	if err := l.rewind(); err != nil {
		l.f.Close()
		return nil, err
	}
	return l, nil
}

// rewind cuts the file back to the entries the log holds and puts the next write after the last of them.
func (l *Log) rewind() error {
	end := int64(len(l.leaves))
	if err := l.f.Truncate(end); err != nil {
		return err
	}
	_, err := l.f.Seek(end, 0)
	return err
}

// Close closes the log's file.
func (l *Log) Close() error {
	l.wmu.Lock()
	defer l.wmu.Unlock()
	return l.f.Close()
}

func (l *Log) add(leaf []byte) (int64, error) {
	n := int64(len(l.leaves) / 32)
	hs, err := sumtlog.StoredHashes(n, leaf, l.reader())
	if err != nil {
		return 0, err
	}
	l.leaves = append(l.leaves, leaf...)
	l.hashes = append(l.hashes, hs...)
	return n, nil
}

func (l *Log) reader() sumtlog.HashReader {
	return sumtlog.HashReaderFunc(func(idx []int64) ([]sumtlog.Hash, error) {
		out := make([]sumtlog.Hash, len(idx))
		for i, x := range idx {
			if x >= int64(len(l.hashes)) {
				return nil, fmt.Errorf("hash %d not stored", x)
			}
			out[i] = l.hashes[x]
		}
		return out, nil
	})
}

// Append adds a 32-byte entry durably and returns its index.
func (l *Log) Append(leaf []byte) (int64, error) {
	if len(leaf) != 32 {
		return 0, errors.New("entries are 32-byte commitments")
	}
	l.wmu.Lock()
	defer l.wmu.Unlock()
	if l.broken != nil {
		return 0, l.broken
	}
	_, err := l.f.Write(leaf)
	if err == nil {
		err = l.f.Sync()
	}
	if err != nil {
		// A write cut short (a full disk) or a sync that failed: take the entry back out, so the next append doesn't
		// land behind a partial or unsynced one. If even that fails, refuse every append until a restart reopens the
		// log, which keeps only whole entries.
		if rerr := l.rewind(); rerr != nil {
			l.broken = fmt.Errorf("the log can't take entries until it is reopened: %v (after %v)", rerr, err)
		}
		return 0, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.add(leaf)
}

// Stage adds a 32-byte entry without syncing it, for a log built whole before anything rests on it: Sync makes the
// entries staged durable, and a log a Stage or Sync failed on is to be thrown away.
func (l *Log) Stage(leaf []byte) (int64, error) {
	if len(leaf) != 32 {
		return 0, errors.New("entries are 32-byte commitments")
	}
	l.wmu.Lock()
	defer l.wmu.Unlock()
	if l.broken != nil {
		return 0, l.broken
	}
	if _, err := l.f.Write(leaf); err != nil {
		l.broken = fmt.Errorf("staging an entry: %w", err)
		return 0, l.broken
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.add(leaf)
}

// Sync makes every entry staged durable.
func (l *Log) Sync() error {
	l.wmu.Lock()
	defer l.wmu.Unlock()
	if l.broken != nil {
		return l.broken
	}
	if err := l.f.Sync(); err != nil {
		l.broken = fmt.Errorf("syncing the staged entries: %w", err)
	}
	return l.broken
}

// Size is the number of entries.
func (l *Log) Size() int64 {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return int64(len(l.leaves) / 32)
}

// Leaf returns entry i.
func (l *Log) Leaf(i int64) []byte {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.leaves[i*32 : (i+1)*32 : (i+1)*32]
}

// Root returns the RFC 6962 root of the first n entries.
func (l *Log) Root(n int64) (sumtlog.Hash, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return sumtlog.TreeHash(n, l.reader())
}

// ConsistencyProof proves the tree of size n extends the tree of size m.
func (l *Log) ConsistencyProof(n, m int64) (sumtlog.TreeProof, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return sumtlog.ProveTree(n, m, l.reader())
}

// InclusionProof is the RFC 6962 proof that entry i is in the tree of the log's first n entries.
func (l *Log) InclusionProof(n, i int64) (sumtlog.RecordProof, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	if size := int64(len(l.leaves) / 32); n < 0 || n > size {
		return nil, fmt.Errorf("the log holds %d entries, not %d", size, n)
	}
	return sumtlog.ProveRecord(n, i, l.reader())
}

// Tile returns the bytes of a C2SP hash tile ("<L>/<N>[.p/<W>]") or entry bundle ("entries/<N>[.p/<W>]").
func (l *Log) Tile(path string) ([]byte, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return ReadTile(path, int64(len(l.leaves)/32), l.reader(), func(i int64) ([]byte, error) {
		return l.leaves[i*32 : (i+1)*32], nil
	})
}

// ReadTile is Log.Tile for the first n entries of a log whose tree hashes and leaves the caller reads.
func ReadTile(path string, n int64, hashes sumtlog.HashReader, leaf func(i int64) ([]byte, error)) ([]byte, error) {
	level := "data"
	rest := path
	if strings.HasPrefix(path, "entries/") {
		rest = strings.TrimPrefix(path, "entries/")
	} else {
		i := strings.IndexByte(path, '/')
		if i < 0 {
			return nil, errors.New("bad tile path")
		}
		level, rest = path[:i], path[i+1:]
	}
	t, err := sumtlog.ParseTilePath("tile/8/" + level + "/" + rest)
	if err != nil {
		return nil, err
	}
	// The hashes of level L a log of n entries has; t.N is compared first, so that the shift can't overflow.
	if have := n >> uint(max(t.L, 0)*t.H); t.N > have || t.N<<uint(t.H)+int64(t.W) > have {
		return nil, errors.New("tile beyond the log")
	}
	if t.L == -1 {
		start := t.N << uint(t.H)
		var out []byte
		for i := start; i < start+int64(t.W); i++ {
			out = binary.BigEndian.AppendUint16(out, 32)
			lf, err := leaf(i)
			if err != nil {
				return nil, err
			}
			out = append(out, lf...)
		}
		return out, nil
	}
	return sumtlog.ReadTileData(t, hashes)
}

// Checkpoints

// Signer signs checkpoints with an Ed25519 key in signed-note form.
type Signer struct {
	Name   string
	priv   ed25519.PrivateKey
	signer note.Signer
	VKey   string
}

// NewSigner wraps an Ed25519 key as a note signer named name.
func NewSigner(name string, priv ed25519.PrivateKey) (*Signer, error) {
	pub := priv.Public().(ed25519.PublicKey)
	vkey, err := note.NewEd25519VerifierKey(name, pub)
	if err != nil {
		return nil, err
	}
	parts := strings.Split(vkey, "+")
	skey := "PRIVATE+KEY+" + name + "+" + parts[1] + "+" +
		base64.StdEncoding.EncodeToString(append([]byte{1}, priv.Seed()...))
	s, err := note.NewSigner(skey)
	if err != nil {
		return nil, err
	}
	return &Signer{Name: name, priv: priv, signer: s, VKey: vkey}, nil
}

// SignNote signs text (ending in a newline) as a signed note.
func (s *Signer) SignNote(text string) ([]byte, error) {
	return note.Sign(&note.Note{Text: text}, s.signer)
}

// OpenNote verifies a signed note against one verifier key and returns its text.
func OpenNote(signed []byte, vkey string) (string, error) {
	v, err := note.NewVerifier(vkey)
	if err != nil {
		return "", err
	}
	n, err := note.Open(signed, note.VerifierList(v))
	if err != nil {
		return "", err
	}
	return n.Text, nil
}

// Checkpoint formats and signs a C2SP checkpoint for origin at size n.
func (s *Signer) Checkpoint(origin string, n int64, root sumtlog.Hash, extra ...note.Signer) ([]byte, error) {
	return s.CheckpointWith(origin, n, root, nil, extra...)
}

// CheckpointWith is Checkpoint with extension lines after the root hash, as c2sp.org/tlog-checkpoint allows: each
// non-empty and without a newline.
func (s *Signer) CheckpointWith(origin string, n int64, root sumtlog.Hash, ext []string,
	extra ...note.Signer) ([]byte, error) {
	body := fmt.Sprintf("%s\n%d\n%s\n", origin, n, base64.StdEncoding.EncodeToString(root[:]))
	for _, l := range ext {
		if l == "" || strings.Contains(l, "\n") {
			return nil, fmt.Errorf("bad checkpoint extension line %q", l)
		}
		body += l + "\n"
	}
	return note.Sign(&note.Note{Text: body}, append([]note.Signer{s.signer}, extra...)...)
}

// StatePrefix starts the extension line in which a rules-4 host's checkpoint names the state root after its entries.
const StatePrefix = "oas-state "

// StateLine is the extension line naming the state root after a checkpoint's entries.
func StateLine(root string) string { return StatePrefix + root }

// StateRoot is the state root a checkpoint's extension lines name, or "" if none does. Two such lines are an error:
// the checkpoint would name two states at one size.
func (c *Checkpoint) StateRoot() (string, error) {
	root := ""
	for _, l := range c.Extensions {
		if r, ok := strings.CutPrefix(l, StatePrefix); ok {
			if root != "" {
				return "", errors.New("the checkpoint names two state roots")
			}
			if r == "" {
				return "", errors.New("the checkpoint's state line names no root")
			}
			root = r
		}
	}
	return root, nil
}

// Cosign adds this signer's signature to an already signed note, keeping the existing signatures.
func (s *Signer) Cosign(signed []byte) ([]byte, error) {
	n, err := note.Open(signed, note.VerifierList())
	if err == nil || n == nil {
		var unverified *note.UnverifiedNoteError
		if !errors.As(err, &unverified) {
			return nil, fmt.Errorf("can't open note: %v", err)
		}
		n = unverified.Note
	}
	sig, err := s.signer.Sign([]byte(n.Text))
	if err != nil {
		return nil, err
	}
	line := fmt.Sprintf("— %s %s\n", s.Name, base64.StdEncoding.EncodeToString(append(keyHashBytes(s.VKey), sig...)))
	return append(append([]byte(nil), signed...), line...), nil
}

func keyHashBytes(vkey string) []byte {
	parts := strings.Split(vkey, "+")
	h, _ := strconv.ParseUint(parts[1], 16, 32)
	b := make([]byte, 4)
	binary.BigEndian.PutUint32(b, uint32(h))
	return b
}

// Checkpoint is a parsed, verified checkpoint. Extensions are the lines after the root hash, in order.
type Checkpoint struct {
	Origin     string
	Size       int64
	Root       sumtlog.Hash
	Extensions []string
	Signers    []string
	Text       string
}

// ParseCheckpointText parses a checkpoint's note text as c2sp.org/tlog-checkpoint lays it out: the origin, the tree
// size in decimal with no leading zeros, the root hash in canonical base64, then any non-empty extension lines.
func ParseCheckpointText(text string) (*Checkpoint, error) {
	if !strings.HasSuffix(text, "\n") {
		return nil, errors.New("malformed checkpoint")
	}
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if len(lines) < 3 {
		return nil, errors.New("malformed checkpoint")
	}
	for _, l := range lines {
		if l == "" {
			return nil, errors.New("malformed checkpoint: an empty line")
		}
	}
	cp := &Checkpoint{Origin: lines[0], Text: text}
	size, err := ParseSize(lines[1])
	if err != nil {
		return nil, fmt.Errorf("malformed checkpoint size: %w", err)
	}
	cp.Size = size
	root, err := ParseHash(lines[2])
	if err != nil {
		return nil, errors.New("bad checkpoint root")
	}
	cp.Root = root
	if len(lines) > 3 {
		cp.Extensions = lines[3:]
	}
	return cp, nil
}

// ParseSize parses a tree size: an ASCII decimal with no sign and no leading zeros.
func ParseSize(s string) (int64, error) {
	if s == "" || (len(s) > 1 && s[0] == '0') || strings.TrimLeft(s, "0123456789") != "" {
		return 0, fmt.Errorf("%q isn't a tree size", s)
	}
	return strconv.ParseInt(s, 10, 64)
}

// ParseHash parses a 32-byte hash in canonical standard base64.
func ParseHash(s string) (sumtlog.Hash, error) {
	var h sumtlog.Hash
	raw, err := base64.StdEncoding.Strict().DecodeString(s)
	if err != nil || len(raw) != len(h) || base64.StdEncoding.EncodeToString(raw) != s {
		return h, fmt.Errorf("%q isn't a base64 hash", s)
	}
	copy(h[:], raw)
	return h, nil
}

// ParseCheckpoint verifies a checkpoint against the host key and any witness keys it can, and parses it. The host key
// is a plain Ed25519 note key; witness keys may be cosignature/v1 keys or plain ones (see witnessVerifiers).
func ParseCheckpoint(signed []byte, hostVKey string, witnessVKeys ...string) (*Checkpoint, error) {
	host, err := note.NewVerifier(hostVKey)
	if err != nil {
		return nil, err
	}
	vs := []note.Verifier{host}
	for _, k := range witnessVKeys {
		ws, err := witnessVerifiers(k)
		if err != nil {
			return nil, err
		}
		vs = append(vs, ws...)
	}
	n, err := note.Open(signed, verifierSet(vs))
	if err != nil {
		return nil, err
	}
	hostSigned := false
	var signers []string
	for _, s := range n.Sigs {
		signers = append(signers, s.Name)
		if s.Name == host.Name() && s.Hash == host.KeyHash() {
			hostSigned = true
		}
	}
	if !hostSigned {
		return nil, errors.New("checkpoint not signed by the host")
	}
	cp, err := ParseCheckpointText(n.Text)
	if err != nil {
		return nil, err
	}
	cp.Signers = signers
	return cp, nil
}

// verifierSet is a note.VerifierList without the duplicates it would refuse as ambiguous.
func verifierSet(vs []note.Verifier) note.Verifiers {
	type id struct {
		name string
		hash uint32
	}
	seen := map[id]bool{}
	var out []note.Verifier
	for _, v := range vs {
		if !seen[id{v.Name(), v.KeyHash()}] {
			seen[id{v.Name(), v.KeyHash()}] = true
			out = append(out, v)
		}
	}
	return note.VerifierList(out...)
}

// Cosigners counts the witness keys among vkeys that signed a note. It checks each key on its own and verifies
// signatures by key, so a signer that takes a witness's name with another key never counts. It never reads the
// clock, so every replica counts the same.
func Cosigners(signed []byte, vkeys []string) int {
	n := 0
	for _, k := range vkeys {
		vs, err := witnessVerifiers(k)
		if err != nil {
			continue
		}
		for _, v := range vs {
			if _, err := note.Open(signed, note.VerifierList(v)); err == nil {
				n++
				break
			}
		}
	}
	return n
}

// MergeCosignatures adds to a signed note the signature lines that each cosigned copy of it carries beyond the
// note itself, skipping copies that aren't extensions of it and lines from a key (name and key ID) it already has:
// c2sp.org/tlog-checkpoint allows one line per key, and two cosignatures from one witness differ in their timestamps.
func MergeCosignatures(signed []byte, copies ...[]byte) []byte {
	out := append([]byte(nil), signed...)
	have := map[string]bool{}
	for _, l := range strings.SplitAfter(string(signed), "\n") {
		if k, ok := lineKey(l); ok {
			have[k] = true
		}
	}
	for _, c := range copies {
		if !bytes.HasPrefix(c, signed) {
			continue
		}
		for _, l := range strings.SplitAfter(string(c[len(signed):]), "\n") {
			if k, ok := lineKey(l); ok && strings.HasSuffix(l, "\n") && !have[k] {
				have[k] = true
				out = append(out, l...)
			}
		}
	}
	return out
}

// lineKey is a signature line's key name and key ID.
func lineKey(line string) (string, bool) {
	rest, ok := strings.CutPrefix(strings.TrimSuffix(line, "\n"), "— ")
	if !ok {
		return "", false
	}
	name, b64, ok := strings.Cut(rest, " ")
	sig, err := base64.StdEncoding.DecodeString(b64)
	if !ok || err != nil || len(sig) < 5 {
		return "", false
	}
	return name + " " + hex.EncodeToString(sig[:4]), true
}

// AddCosignatures appends to a signed checkpoint the signature lines of a witness's add-checkpoint answer that verify
// under the witness's key, ignoring any others as c2sp.org/tlog-witness asks, and fails if none does.
func AddCosignatures(signed, answer []byte, witnessVKey string) ([]byte, error) {
	vs, err := witnessVerifiers(witnessVKey)
	if err != nil {
		return nil, err
	}
	var good []byte
	for _, l := range strings.SplitAfter(string(answer), "\n") {
		if l == "" {
			continue
		}
		if !strings.HasPrefix(l, "— ") || !strings.HasSuffix(l, "\n") {
			return nil, errors.New("the answer isn't a list of signature lines")
		}
		for _, v := range vs {
			if _, err := note.Open(append(append([]byte(nil), signed...), l...), note.VerifierList(v)); err == nil {
				good = append(good, l...)
				break
			}
		}
	}
	if good == nil {
		return nil, errors.New("the answer carries no valid cosignature from the witness's key")
	}
	return MergeCosignatures(signed, append(append([]byte(nil), signed...), good...)), nil
}

// AddCheckpointRequest is the body of a c2sp.org/tlog-witness add-checkpoint request: the old size line, the
// consistency proof one base64 hash per line, an empty line, then the signed checkpoint.
func AddCheckpointRequest(oldSize int64, proof sumtlog.TreeProof, checkpoint []byte) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "old %d\n", oldSize)
	for _, h := range proof {
		b.WriteString(base64.StdEncoding.EncodeToString(h[:]) + "\n")
	}
	b.WriteString("\n")
	b.Write(checkpoint)
	return b.Bytes()
}

// ParseAddCheckpointRequest parses an add-checkpoint request body, refusing what c2sp.org/tlog-witness forbids: a
// malformed old size line, a proof line that isn't a canonical base64 hash, or more than 63 of them.
func ParseAddCheckpointRequest(body []byte) (oldSize int64, proof sumtlog.TreeProof, checkpoint []byte, err error) {
	head, cp, ok := bytes.Cut(body, []byte("\n\n"))
	if !ok {
		return 0, nil, nil, errors.New("no empty line before the checkpoint")
	}
	lines := strings.Split(string(head), "\n")
	size, ok := strings.CutPrefix(lines[0], "old ")
	if !ok {
		return 0, nil, nil, errors.New("the first line isn't an old size line")
	}
	if oldSize, err = ParseSize(size); err != nil {
		return 0, nil, nil, err
	}
	if len(lines)-1 > 63 {
		return 0, nil, nil, errors.New("more than 63 consistency proof lines")
	}
	for _, l := range lines[1:] {
		h, err := ParseHash(l)
		if err != nil {
			return 0, nil, nil, err
		}
		proof = append(proof, h)
	}
	return oldSize, proof, cp, nil
}

// Tree is an RFC 6962 tree held in memory and grown one leaf at a time, as a replica does: the root at any size it
// holds costs O(log n), where TreeRoot rehashes every leaf.
type Tree struct {
	hashes []sumtlog.Hash
	n      int64
}

func (t *Tree) reader() sumtlog.HashReader {
	return sumtlog.HashReaderFunc(func(idx []int64) ([]sumtlog.Hash, error) {
		out := make([]sumtlog.Hash, len(idx))
		for i, x := range idx {
			if x >= int64(len(t.hashes)) {
				return nil, fmt.Errorf("hash %d not stored", x)
			}
			out[i] = t.hashes[x]
		}
		return out, nil
	})
}

// Reader reads the tree's stored hashes, for proofs the tree's own methods don't make.
func (t *Tree) Reader() sumtlog.HashReader { return t.reader() }

// Add appends a leaf.
func (t *Tree) Add(leaf []byte) error {
	hs, err := sumtlog.StoredHashes(t.n, leaf, t.reader())
	if err != nil {
		return err
	}
	t.hashes = append(t.hashes, hs...)
	t.n++
	return nil
}

// With is a tree of its own with more leaves after this one's.
func (t *Tree) With(more [][]byte) (*Tree, error) {
	n := &Tree{hashes: slices.Clone(t.hashes), n: t.n}
	for _, leaf := range more {
		if err := n.Add(leaf); err != nil {
			return nil, err
		}
	}
	return n, nil
}

// Size is the number of leaves.
func (t *Tree) Size() int64 { return t.n }

// Holds says whether leaf i is leaf, by its record hash, so a replica needn't keep the leaves themselves.
func (t *Tree) Holds(i int64, leaf []byte) bool {
	return i >= 0 && i < t.n && t.hashes[sumtlog.StoredHashIndex(0, i)] == sumtlog.RecordHash(leaf)
}

// Index finds leaf in the tree, newest first, and returns its index, or -1 if the tree doesn't hold it.
func (t *Tree) Index(leaf []byte) int64 { return t.IndexFrom(leaf, 0) }

// IndexFrom finds leaf among the leaves from index from on, newest first, and returns its index, or -1. It walks only
// those leaves, so a search repeated as the tree grows can look at just the leaves added since.
func (t *Tree) IndexFrom(leaf []byte, from int64) int64 {
	if t.n == 0 || from >= t.n {
		return -1
	}
	h := sumtlog.RecordHash(leaf)
	// Leaf i's record hash is stored right after leaf i-1's and the 1 + (trailing ones of i-1) hashes it completed.
	at := sumtlog.StoredHashIndex(0, t.n-1)
	for i := t.n - 1; ; i-- {
		if t.hashes[at] == h {
			return i
		}
		if i <= max(from, 0) {
			return -1
		}
		at -= 1 + int64(bits.TrailingZeros64(^uint64(i-1)))
	}
}

// Root is the root of the first n leaves.
func (t *Tree) Root(n int64) (sumtlog.Hash, error) {
	if n < 0 || n > t.n {
		return sumtlog.Hash{}, fmt.Errorf("the tree holds %d leaves, not %d", t.n, n)
	}
	return sumtlog.TreeHash(n, t.reader())
}

// RootAfter is the root of the tree's leaves followed by more, which the tree doesn't keep: a reader checks leaves
// against a checkpoint before it takes them.
func (t *Tree) RootAfter(more [][]byte) (sumtlog.Hash, error) {
	var extra []sumtlog.Hash
	base := int64(len(t.hashes))
	r := sumtlog.HashReaderFunc(func(idx []int64) ([]sumtlog.Hash, error) {
		out := make([]sumtlog.Hash, len(idx))
		for i, x := range idx {
			switch {
			case x < base:
				out[i] = t.hashes[x]
			case x-base < int64(len(extra)):
				out[i] = extra[x-base]
			default:
				return nil, fmt.Errorf("hash %d not stored", x)
			}
		}
		return out, nil
	})
	for i, leaf := range more {
		hs, err := sumtlog.StoredHashes(t.n+int64(i), leaf, r)
		if err != nil {
			return sumtlog.Hash{}, err
		}
		extra = append(extra, hs...)
	}
	return sumtlog.TreeHash(t.n+int64(len(more)), r)
}

// TreeRoot computes the RFC 6962 root of a list of entries, for a bridge that holds the whole log.
func TreeRoot(leaves [][]byte) (sumtlog.Hash, error) {
	var hashes []sumtlog.Hash
	r := sumtlog.HashReaderFunc(func(idx []int64) ([]sumtlog.Hash, error) {
		out := make([]sumtlog.Hash, len(idx))
		for i, x := range idx {
			out[i] = hashes[x]
		}
		return out, nil
	})
	for i, leaf := range leaves {
		hs, err := sumtlog.StoredHashes(int64(i), leaf, r)
		if err != nil {
			return sumtlog.Hash{}, err
		}
		hashes = append(hashes, hs...)
	}
	return sumtlog.TreeHash(int64(len(leaves)), r)
}

// LeafFor is the log entry for a message's canonical bytes.
func LeafFor(canonical []byte) []byte {
	sum := sha256.Sum256(canonical)
	return sum[:]
}

// InclusionProof is the RFC 6962 inclusion proof of leaf i in the tree's first n leaves.
func (t *Tree) InclusionProof(n, i int64) (sumtlog.RecordProof, error) {
	if n < 0 || n > t.n {
		return nil, fmt.Errorf("the tree holds %d leaves, not %d", t.n, n)
	}
	return sumtlog.ProveRecord(n, i, t.reader())
}

// ConsistencyProof is the RFC 6962 proof that the tree's first n leaves extend its first m.
func (t *Tree) ConsistencyProof(n, m int64) (sumtlog.TreeProof, error) {
	if n < m || n > t.n {
		return nil, fmt.Errorf("the tree holds %d leaves, and can't prove %d extends %d", t.n, n, m)
	}
	return sumtlog.ProveTree(n, m, t.reader())
}

// CheckConsistency checks that the tree of size n with root root extends the tree of size m with root old, by its
// RFC 6962 consistency proof.
func CheckConsistency(proof sumtlog.TreeProof, n int64, root sumtlog.Hash, m int64, old sumtlog.Hash) error {
	return sumtlog.CheckTree(proof, n, root, m, old)
}

// CheckInclusion checks that leaf is leaf i of the tree of size n with root root, by its RFC 6962 inclusion proof.
func CheckInclusion(proof sumtlog.RecordProof, n int64, root sumtlog.Hash, i int64, leaf []byte) error {
	return sumtlog.CheckRecord(proof, n, root, i, sumtlog.RecordHash(leaf))
}
