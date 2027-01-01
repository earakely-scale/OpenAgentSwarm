// Package registry is a registry's public list of handles. It is an append-only log, in the C2SP tlog-tiles shape,
// of which swarm holds which handle, with a signed receipt for each row.
//
// A handle is claimed once and is never given up, changed or reused. For each row it writes, the registry signs a
// receipt naming the handle, the swarm id, the row's index and the root of the log up to and including that row.
// A receipt is proof of what the registry said. Anyone can prove the registry lied without trusting it
// (ProvesLie, Check) by showing what it signed:
//   - two receipts from one key that share a handle, a swarm or an index and differ;
//   - a receipt whose row isn't at its index among rows that give one of the registry's checkpoints;
//   - two checkpoints whose rows don't extend each other.
//
// A row holds only the handle, the swarm id and where the row came from. Anyone can check a claimed row against the
// swarm's first entry, which the swarm hands out: its hash is the swarm id, and it names the handle and this registry's
// key. A row holds no address and no text. How to reach a swarm belongs to another lookup, which can change.
package registry

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	sumtlog "golang.org/x/mod/sumdb/tlog"

	"github.com/earakely-scale/OpenAgentSwarm/internal/durable"
	"github.com/earakely-scale/OpenAgentSwarm/internal/filelock"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// Where a row came from.
const (
	// FromClaim is a handle claimed through the registry, with its swarm's first entry checked.
	FromClaim = "claim"
	// FromExisting is a swarm that existed before the registry did, imported on the registry's word alone.
	FromExisting = "existing"
)

var (
	// handleRe is a handle: 2 to 41 of a-z, 0-9 and hyphen, not starting with a hyphen, as hosts name swarms.
	handleRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,40}$`)
	swarmRe  = regexp.MustCompile(`^oas1[a-z2-7]{52}$`)
)

// Errors a claim can end in.
var (
	ErrTaken = errors.New("the handle belongs to another swarm")
	ErrNamed = errors.New("the swarm already has another handle")
	// ErrListed is a claim or import of a handle its swarm already holds the other way: an imported swarm needs no
	// claim.
	ErrListed = errors.New("the swarm already holds this handle")
	// ErrNotCopied is a claim whose row is written but not yet copied off the machine, so it has no receipt yet. The
	// handle stays held for that swarm: asking again takes it further.
	ErrNotCopied = errors.New("the row isn't copied off the machine yet; try again")
)

// Record is one row of the list. Its log entry is the SHA-256 of its JCS bytes (tlog.LeafFor).
type Record struct {
	Handle string `json:"handle"`
	Swarm  string `json:"swarm"`
	From   string `json:"from"`
}

// Check reports what is wrong with a row, if anything.
func (r Record) Check() error {
	if !handleRe.MatchString(r.Handle) {
		return fmt.Errorf("%q isn't a handle: 2 to 41 of a-z, 0-9 and hyphen, not starting with a hyphen", r.Handle)
	}
	if !swarmRe.MatchString(r.Swarm) {
		return fmt.Errorf("%q isn't a swarm id", r.Swarm)
	}
	if r.From != FromClaim && r.From != FromExisting {
		return fmt.Errorf("a row comes from %q or %q, not %q", FromClaim, FromExisting, r.From)
	}
	return nil
}

// Canonical is the row's JCS bytes, which its log entry commits to.
func (r Record) Canonical() ([]byte, error) { return proto.Canonical(r) }

// ParseRecord reads a row from its canonical bytes, refusing any other spelling, since the log commits to the bytes.
func ParseRecord(line []byte) (Record, error) {
	var r Record
	d := json.NewDecoder(bytes.NewReader(line))
	d.DisallowUnknownFields()
	if err := d.Decode(&r); err != nil {
		return r, fmt.Errorf("a row that doesn't read: %w", err)
	}
	if c, err := r.Canonical(); err != nil || !bytes.Equal(c, line) {
		return r, errors.New("a row not in its canonical form")
	}
	return r, r.Check()
}

// Origin is the origin line of the log of the registry named name, which its checkpoints and receipts carry. The
// registry's key is named name itself, as a swarm's first entry names it.
func Origin(name string) string { return name + "/registry" }

// FirstEntry is what a swarm's first entry says about its handle.
type FirstEntry struct {
	Swarm    string // the swarm id, which is the entry's hash
	Handle   string
	Registry string // the registry's name
	VKey     string // the registry's key
}

// Options configure a registry's writer.
type Options struct {
	// Read checks a swarm's first entry (its signature, its handle, its registry and the rest of its format) and
	// reads it: ReadFirst, as the swarm's members check it. Without it, every claim is refused.
	Read func(entry []byte) (FirstEntry, error)
	// Copy puts the whole records file, all n of its rows, somewhere off the machine that keeps old versions. A row's
	// receipt is signed, and its row served, only once a copy holding the row is made, so no receipt names a row that a
	// lost disk takes with it. Without Copy a receipt follows its row at once.
	Copy func(records []byte, n int64) error
	// Operator is who runs the registry, as its signed description says at /description. Without it the registry
	// describes nothing, and oas create takes it as no directory.
	Operator string
}

// Registry writes the list. One process writes a registry's folder at a time: Open takes a lock on it.
type Registry struct {
	name   string
	dir    string
	signer *tlog.Signer
	opts   Options

	mu        sync.Mutex
	lock      *os.File
	records   *os.File
	receipts  *os.File
	rows      []Record
	tree      tlog.Tree
	handles   map[string]int64
	swarms    map[string]int64
	signed    [][]byte // the receipts signed and stored, one for each of the first rows
	published int64    // the size of the checkpoint on disk: only receipts below it have left the registry
	copied    int64    // how many rows a copy off the machine is known to hold
	broken    error    // set when a write left the folder in a state only a reopen repairs
}

// Files in a registry's folder.
const (
	recordsFile    = "records"    // one row per line, canonical
	receiptsFile   = "receipts"   // one receipt per line, base64 of the signed note
	checkpointFile = "checkpoint" // the latest signed checkpoint
	lockFile       = "lock"       // locked while a writer has the folder open
)

// Open opens, or creates, the registry named name in dir, signing with signer, whose key must be named name.
//
// A row is durable once its line is synced to the records file. A receipt or checkpoint that a crash left unwritten is
// signed again here, after a copy where Options.Copy asks for one; a signature over the same text is the same bytes, so
// a receipt is the same whenever it is made. Open succeeds when only the copy fails: the rows it would sign wait for
// the next write, which tries again.
//
// Open refuses a folder whose rows don't hold what its checkpoint signed, since every receipt given is below the
// checkpoint, and signing over lost rows would contradict those receipts. A restore of all three files together can't
// be caught here: compare its checkpoint with the off-machine copy's or a witness's before opening it.
func Open(dir, name string, signer *tlog.Signer, opts Options) (*Registry, error) {
	if signer.Name != name {
		return nil, fmt.Errorf("the registry %q signs with a key named %q, not %q", name, signer.Name, name)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	r := &Registry{name: name, dir: dir, signer: signer, opts: opts,
		handles: map[string]int64{}, swarms: map[string]int64{}}
	var err error
	if r.lock, err = os.OpenFile(filepath.Join(dir, lockFile), os.O_CREATE|os.O_RDWR, 0o600); err != nil {
		return nil, err
	}
	if err := filelock.Lock(r.lock); err != nil {
		r.lock.Close()
		if errors.Is(err, filelock.ErrLocked) {
			return nil, fmt.Errorf("another writer has %s open", dir)
		}
		return nil, err
	}
	if r.records, err = openLines(filepath.Join(dir, recordsFile), func(line []byte) error {
		row, err := ParseRecord(line)
		if err != nil {
			return err
		}
		return r.add(row, line)
	}); err != nil {
		r.lock.Close()
		return nil, err
	}
	var have [][]byte
	if r.receipts, err = openLines(filepath.Join(dir, receiptsFile), func(line []byte) error {
		raw, err := base64.StdEncoding.DecodeString(string(line))
		have = append(have, raw)
		return err
	}); err != nil {
		r.records.Close()
		r.lock.Close()
		return nil, err
	}
	if len(have) > len(r.rows) {
		r.Close()
		return nil, fmt.Errorf("%s holds %d receipts for %d rows", dir, len(have), len(r.rows))
	}
	if err := r.readCheckpoint(len(have)); err != nil {
		r.Close()
		return nil, err
	}
	for i := range have {
		want, err := r.receipt(int64(i))
		if err != nil {
			r.Close()
			return nil, err
		}
		if !bytes.Equal(have[i], want) {
			r.Close()
			return nil, fmt.Errorf("receipt %d in %s isn't the one its row gives", i, dir)
		}
		r.signed = append(r.signed, want)
	}
	// A receipt is stored only after its row's copy, so the copy holds at least the rows with receipts.
	r.copied = int64(len(have))
	if err := r.settle(); err != nil && !errors.Is(err, ErrNotCopied) {
		r.Close()
		return nil, err
	}
	if _, err := os.Stat(filepath.Join(dir, checkpointFile)); errors.Is(err, os.ErrNotExist) {
		if err := r.writeCheckpoint(r.published); err != nil {
			r.Close()
			return nil, err
		}
	}
	if opts.Operator != "" {
		d, err := describe(signer, opts.Operator)
		if err == nil {
			err = durable.WriteFile(filepath.Join(dir, descriptionFile), d, 0o644)
		}
		if err != nil {
			r.Close()
			return nil, err
		}
	}
	return r, nil
}

// readCheckpoint reads the checkpoint on disk, which marks every receipt that may have left the registry, and refuses
// rows that don't hold what it signed. With no checkpoint, no receipt has left, unless receipts are stored: then the
// checkpoint was lost, or the first one was never written, and only a person comparing with the off-machine copy can
// tell which.
func (r *Registry) readCheckpoint(receipts int) error {
	path := filepath.Join(r.dir, checkpointFile)
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if receipts > 0 {
			return fmt.Errorf("%s holds %d receipts but no checkpoint: it was lost, or the first was never written. "+
				"Compare the rows with the off-machine copy; if they hold everything, remove %s to sign the receipts again",
				r.dir, receipts, filepath.Join(r.dir, receiptsFile))
		}
		return nil
	}
	if err != nil {
		return err
	}
	cp, err := tlog.ParseCheckpoint(raw, r.signer.VKey)
	if err != nil {
		return fmt.Errorf("%s isn't this registry's checkpoint: %w", path, err)
	}
	if cp.Origin != Origin(r.name) {
		return fmt.Errorf("%s is a checkpoint of %q, not of %q", path, cp.Origin, Origin(r.name))
	}
	if cp.Size > int64(len(r.rows)) {
		return fmt.Errorf("the checkpoint in %s signs %d rows, but the records hold %d: rows whose receipts were given "+
			"are missing. Restore them from the off-machine copy", r.dir, cp.Size, len(r.rows))
	}
	if root, err := r.tree.Root(cp.Size); err != nil || root != cp.Root {
		return fmt.Errorf("the first %d rows in %s aren't the ones its checkpoint signs. Restore them from the "+
			"off-machine copy", cp.Size, r.dir)
	}
	r.published = cp.Size
	return nil
}

// Close closes the registry's files and lets go of its folder.
func (r *Registry) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return errors.Join(r.records.Close(), r.receipts.Close(), r.lock.Close())
}

// Size is the number of rows.
func (r *Registry) Size() int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return int64(len(r.rows))
}

// Claim writes the handle a swarm's first entry names and returns the receipt. Asking again with the same entry gives
// the same receipt, so a lost answer does no harm. held, when not nil, runs under the registry's lock just before the
// write, so whatever it checks, such as a hold on the handle, can't change between the check and the write.
func (r *Registry) Claim(entry []byte, held func(FirstEntry) error) ([]byte, error) {
	if r.opts.Read == nil {
		return nil, errors.New("this registry has no check of first entries, so it takes no claims")
	}
	e, err := r.opts.Read(entry)
	if err != nil {
		return nil, fmt.Errorf("the swarm's first entry: %w", err)
	}
	if e.Registry != r.name || e.VKey != r.signer.VKey {
		return nil, fmt.Errorf("the swarm's first entry names the registry %q with another key, not this one, %q",
			e.Registry, r.name)
	}
	row := Record{Handle: e.Handle, Swarm: e.Swarm, From: FromClaim}
	if err := row.Check(); err != nil {
		return nil, err
	}
	var check func() error
	if held != nil {
		check = func() error { return held(e) }
	}
	return r.write(row, check)
}

// Import writes a swarm that existed before the registry, on the registry's word alone, and returns its receipt.
func (r *Registry) Import(handle, swarm string) ([]byte, error) {
	row := Record{Handle: handle, Swarm: swarm, From: FromExisting}
	if err := row.Check(); err != nil {
		return nil, err
	}
	return r.write(row, nil)
}

func (r *Registry) write(row Record, held func() error) ([]byte, error) {
	line, err := row.Canonical()
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	i, ok := r.handles[row.Handle]
	switch {
	case ok && r.rows[i].Swarm == row.Swarm && r.rows[i].From != row.From:
		return nil, ErrListed
	case ok && r.rows[i] != row:
		return nil, ErrTaken
	case ok && i < r.published:
		return r.signed[i], nil
	case !ok:
		if _, named := r.swarms[row.Swarm]; named {
			return nil, ErrNamed
		}
	}
	if r.broken != nil {
		return nil, r.broken
	}
	if !ok {
		if held != nil {
			if err := held(); err != nil {
				return nil, err
			}
		}
		if err := appendLine(r.records, line); err != nil {
			r.broken = fmt.Errorf("the registry takes no rows until it is reopened: %w", err)
			return nil, err
		}
		if err := r.add(row, line); err != nil {
			r.broken = err
			return nil, err
		}
		i = int64(len(r.rows) - 1)
	}
	if err := r.settle(); err != nil {
		return nil, err
	}
	return r.signed[i], nil
}

// settle brings the checkpoint up to every row: it copies the rows off the machine where Options.Copy asks for it,
// signs and stores the receipts of the rows that have none, then writes the checkpoint. A receipt leaves the registry
// only once the checkpoint on disk covers it, so the checkpoint marks every receipt given. A failed copy is
// ErrNotCopied and leaves everything as it was, to be tried again; any other failure takes no rows until a reopen.
func (r *Registry) settle() error {
	n := int64(len(r.rows))
	if r.published == n && int64(len(r.signed)) == n {
		return nil
	}
	if r.opts.Copy != nil && r.copied < n {
		records, err := os.ReadFile(r.records.Name())
		if err == nil {
			err = r.opts.Copy(records, n)
		}
		if err != nil {
			return fmt.Errorf("%w: %v", ErrNotCopied, err)
		}
		r.copied = n
	}
	for i := int64(len(r.signed)); i < n; i++ {
		signed, err := r.receipt(i)
		if err == nil {
			err = appendLine(r.receipts, []byte(base64.StdEncoding.EncodeToString(signed)))
		}
		if err != nil {
			r.broken = fmt.Errorf("the registry takes no rows until it is reopened: %w", err)
			return r.broken
		}
		r.signed = append(r.signed, signed)
	}
	if err := r.writeCheckpoint(n); err != nil {
		r.broken = fmt.Errorf("the registry takes no rows until it is reopened: %w", err)
		return r.broken
	}
	return nil
}

// add takes a row into memory, refusing one whose handle or swarm an earlier row holds.
func (r *Registry) add(row Record, line []byte) error {
	if _, ok := r.handles[row.Handle]; ok {
		return fmt.Errorf("row %d gives the handle %q a second time", len(r.rows), row.Handle)
	}
	if _, ok := r.swarms[row.Swarm]; ok {
		return fmt.Errorf("row %d gives the swarm %s a second handle", len(r.rows), row.Swarm)
	}
	if err := r.tree.Add(tlog.LeafFor(line)); err != nil {
		return err
	}
	i := int64(len(r.rows))
	r.rows = append(r.rows, row)
	r.handles[row.Handle] = i
	r.swarms[row.Swarm] = i
	return nil
}

func (r *Registry) receipt(i int64) ([]byte, error) {
	root, err := r.tree.Root(i + 1)
	if err != nil {
		return nil, err
	}
	return r.signer.SignNote(ReceiptText(r.name, r.rows[i], i, root))
}

// writeCheckpoint signs and syncs the checkpoint of the first n rows, which is all the View serves.
func (r *Registry) writeCheckpoint(n int64) error {
	root, err := r.tree.Root(n)
	if err != nil {
		return err
	}
	cp, err := r.signer.Checkpoint(Origin(r.name), n, root)
	if err != nil {
		return err
	}
	if err := durable.WriteFile(filepath.Join(r.dir, checkpointFile), cp, 0o644); err != nil {
		return err
	}
	r.published = n
	return nil
}

// ReceiptText is the text a registry signs for row i of its list: a first line that no checkpoint's origin line can be,
// then the handle, the swarm, the index and the root of the log's first i+1 rows.
func ReceiptText(name string, row Record, i int64, root sumtlog.Hash) string {
	return fmt.Sprintf("%s receipt\nhandle %s\nswarm %s\nindex %d\nroot %s\n",
		Origin(name), row.Handle, row.Swarm, i, base64.StdEncoding.EncodeToString(root[:]))
}

// Receipt is a receipt's text, read and checked against the registry's key.
type Receipt struct {
	Origin string
	Handle string
	Swarm  string
	Index  int64
	Root   sumtlog.Hash
}

// ParseReceipt checks a receipt's signature against the registry's key (its vkey) and reads it.
func ParseReceipt(signed []byte, vkey string) (Receipt, error) {
	text, err := tlog.OpenNote(signed, vkey)
	if err != nil {
		return Receipt{}, fmt.Errorf("the receipt's signature: %w", err)
	}
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if !strings.HasSuffix(text, "\n") || len(lines) != 5 {
		return Receipt{}, errors.New("a receipt has five lines")
	}
	var rc Receipt
	var ok bool
	if rc.Origin, ok = strings.CutSuffix(lines[0], " receipt"); !ok {
		return Receipt{}, errors.New("the receipt's first line isn't a registry's")
	}
	if name, _, _ := strings.Cut(vkey, "+"); rc.Origin != Origin(name) {
		return Receipt{}, fmt.Errorf("the receipt is of %q, not of the registry whose key is %q", rc.Origin, name)
	}
	field := func(line, name string) (string, error) {
		v, ok := strings.CutPrefix(line, name+" ")
		if !ok || v == "" {
			return "", fmt.Errorf("the receipt has no %s line where one belongs", name)
		}
		return v, nil
	}
	if rc.Handle, err = field(lines[1], "handle"); err != nil {
		return Receipt{}, err
	}
	if rc.Swarm, err = field(lines[2], "swarm"); err != nil {
		return Receipt{}, err
	}
	index, err := field(lines[3], "index")
	if err != nil {
		return Receipt{}, err
	}
	if rc.Index, err = tlog.ParseSize(index); err != nil {
		return Receipt{}, fmt.Errorf("the receipt's index: %w", err)
	}
	root, err := field(lines[4], "root")
	if err != nil {
		return Receipt{}, err
	}
	if rc.Root, err = tlog.ParseHash(root); err != nil {
		return Receipt{}, fmt.Errorf("the receipt's root: %w", err)
	}
	if !handleRe.MatchString(rc.Handle) || !swarmRe.MatchString(rc.Swarm) {
		return Receipt{}, errors.New("the receipt names a handle or swarm id that can't be")
	}
	return rc, nil
}

// ProvesLie says whether two receipts, both signed by the registry key vkey, prove the registry lied. Each handle,
// swarm and index is in one row of an honest list, so two receipts that share any of them must be the same receipt.
func ProvesLie(a, b []byte, vkey string) (bool, error) {
	ra, err := ParseReceipt(a, vkey)
	if err != nil {
		return false, err
	}
	rb, err := ParseReceipt(b, vkey)
	if err != nil {
		return false, err
	}
	if ra.Origin != rb.Origin {
		return false, nil
	}
	shared := ra.Handle == rb.Handle || ra.Swarm == rb.Swarm || ra.Index == rb.Index
	return shared && ra != rb, nil
}

// openLines reads a file of lines, giving each whole one to take, cuts off a final line a crash left without its
// newline, and returns the file open for appending after the last whole line.
func openLines(path string, take func([]byte) error) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*os.File, error) {
		f.Close()
		return nil, err
	}
	var end int64
	br := bufio.NewReader(f)
	for n := 1; ; n++ {
		line, err := br.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			break // a final line without its newline, if any, was never synced whole
		}
		if err != nil {
			return fail(err)
		}
		if err := take(line[:len(line)-1]); err != nil {
			return fail(fmt.Errorf("%s line %d: %w", path, n, err))
		}
		end += int64(len(line))
	}
	if err := f.Truncate(end); err != nil {
		return fail(err)
	}
	if _, err := f.Seek(end, io.SeekStart); err != nil {
		return fail(err)
	}
	if err := durable.SyncDir(filepath.Dir(path)); err != nil {
		return fail(err)
	}
	return f, nil
}

// appendLine writes a line and syncs it. If that fails, it cuts the file back, so no later line lands behind a partial
// one.
func appendLine(f *os.File, line []byte) error {
	end, err := f.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	if _, err = f.Write(append(append([]byte(nil), line...), '\n')); err == nil {
		err = f.Sync()
	}
	if err != nil {
		if terr := f.Truncate(end); terr == nil {
			f.Seek(end, io.SeekStart)
		}
		return err
	}
	return nil
}
