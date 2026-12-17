// Package relay is the fallback relay: an append-only mailbox where a member's bridge posts a signed message the host
// refused or didn't log in time, and which every member's bridge reads. The relay stamps each message with the drand
// round it arrived at in a signed receipt, so a host that leaves an on-time message out of its log is caught by
// anyone holding the log. It can't forge messages, which members sign, and has no way to change or delete an entry.
// For a rules-4 swarm it takes a message only from a current member, proven from the swarm's log (membership.go).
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
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/drand"
	"github.com/earakely-scale/OpenAgentSwarm/internal/durable"
	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
	"github.com/earakely-scale/OpenAgentSwarm/internal/keyfile"
	"github.com/earakely-scale/OpenAgentSwarm/internal/limits"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// ReceiptHeader starts every receipt's text.
const ReceiptHeader = "oas-relay-receipt/v1"

// MaxMessage bounds a relayed message's size.
const MaxMessage = 64 << 10

// MaxBody bounds a post's body: the message, the swarm's genesis (a message too) and a membership proof, which after an
// exit at a rules-5 base carries the exit's certificate, and a bootstrap's follow notes.
const MaxBody = 3*MaxMessage + MaxProof + exitcert.MaxSize + (MaxPedigree+1)*MaxFollowNote + 32<<10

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

// Receipt is a receipt's content. On a swarm whose genesis is on rules 5, a notice's receipt also names its place among
// the notices of its tenure (notice.go), on a sixth line: "notice <tenure> <count before it>".
type Receipt struct {
	Swarm  string
	Index  int64
	ID     string
	Round  uint64
	Notice *Ordinal
}

func (r Receipt) text() string {
	s := fmt.Sprintf("%s\n%s\n%d\n%s\n%d\n", ReceiptHeader, r.Swarm, r.Index, r.ID, r.Round)
	if r.Notice != nil {
		s += fmt.Sprintf("%s%d %d\n", noticeLine, r.Notice.Tenure, r.Notice.K)
	}
	return s
}

// OpenReceipt verifies a receipt against the relay's verifier key and parses it.
func OpenReceipt(signed, vkey string) (Receipt, error) {
	text, err := tlog.OpenNote([]byte(signed), vkey)
	if err != nil {
		return Receipt{}, err
	}
	f := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if len(f) != 5 && len(f) != 6 || f[0] != ReceiptHeader {
		return Receipt{}, errors.New("malformed receipt")
	}
	idx, err1 := strconv.ParseInt(f[2], 10, 64)
	round, err2 := strconv.ParseUint(f[4], 10, 64)
	if err1 != nil || err2 != nil {
		return Receipt{}, errors.New("malformed receipt")
	}
	rec := Receipt{Swarm: f[1], Index: idx, ID: f[3], Round: round}
	if len(f) == 6 {
		if rec.Notice, err = parseOrdinal(f[5]); err != nil {
			return Receipt{}, err
		}
	}
	return rec, nil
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
	// RequireProofs refuses every post without a membership proof, so swarms on rules 1 to 3, which can't prove
	// membership, can't use the relay. MaxProofLag is how many rounds a proof's tick may trail the newest tick the
	// relay verified for the swarm (0: DefaultMaxProofLag).
	RequireProofs bool
	MaxProofLag   int
	// Limits bound what is posted to the relay over HTTP as a host's bound what members send it: a swarm's member.join
	// posts, one client address's joins and posts, and a file whose presence pauses joins. The zero value bounds none of
	// them. Only posts count, never reads: a host's drain, a bridge's or a witness's reads and other relays' reads of
	// follow notes all go on (admit).
	Limits limits.Limits

	dir    string
	signer *tlog.Signer
	drand  *drand.Client
	log    *log.Logger

	mu     sync.Mutex
	boxes  map[string]*mailbox // every mailbox on disk, read in when first used
	total  int64               // the bytes of every mailbox file
	trusts map[string]*trust   // what the relay verified of each swarm it keeps a mailbox for, read in when first used
	logs   map[string]*mailLog // each mailbox's log: its checkpoints and how far the witnesses cosigned them

	buckets limits.Buckets // what Limits count
	pause   limits.Pause   // whether Limits' pause file existed when last looked for
}

type mailbox struct {
	loaded  bool
	entries []Entry
	ids     map[string]int64
	authors map[string]*author
	size    int64       // the length of the file's whole entries; a write that fails is cut back to it
	tree    tlog.Tree   // the mailbox as a log: its receipts' leaves (mailbox.go)
	notices noticeCount // its notices by tenure, as receipts count them (notice.go)
}

// author is what one key has in a mailbox: its entries, the times of its posts in the last minute, and by kind the
// latest tenure of its posts the relay keeps past the limits (pastLimits): a standby's host.move announcing the
// tenure it takes over, a member's exit notice or exit signature.
type author struct {
	entries int
	recent  []time.Time
	latest  map[string]int
}

// saw records that the key posted m, for pastLimits.
func (a *author) saw(m proto.Message, key string) {
	if kind, tenure, ok := pastLimitsTenure(m, key); ok {
		if a.latest == nil {
			a.latest = map[string]int{}
		}
		a.latest[kind] = max(a.latest[kind], tenure)
	}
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
		boxes: map[string]*mailbox{}, trusts: map[string]*trust{}, logs: map[string]*mailLog{}}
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
		b.author(meta.Key).saw(m, meta.Key)
		if err := b.tree.Add(receiptLeaf(e.Receipt)); err != nil {
			return nil, err
		}
		if rec, err := OpenReceipt(e.Receipt, r.VKey()); err == nil {
			b.notices.next(rec, e.Message) // its own receipts: a count that disagrees with one is its own to repeat
		}
		b.ids[id] = e.Index
		b.entries = append(b.entries, e)
		b.size += int64(len(line)) + 1
		rest = after
	}
	r.total += b.size - have.size
	r.boxes[swarm] = b
	return b, nil
}

// lookup returns the index of the entry holding message id, if the mailbox (which may be nil) holds one.
func (b *mailbox) lookup(id string) (int64, bool) {
	if b == nil {
		return 0, false
	}
	i, ok := b.ids[id]
	return i, ok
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
// has no mailbox for), or returns nil. A post kept past the limits (pastLimits) is held only to the relay's own
// bytes and the key's rate. Call with r.mu held.
func (r *Relay) refuseLocked(b *mailbox, key string, n int64, now time.Time, past bool) error {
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
	if past {
		return rateLocked(b.authors[key], now)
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
	return rateLocked(a, now)
}

// rateLocked refuses a key over its rate. Call with r.mu held.
func rateLocked(a *author, now time.Time) error {
	if a == nil {
		return nil
	}
	recent := a.recent[:0]
	for _, t := range a.recent {
		if now.Sub(t) < proto.Paced(time.Minute) {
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

// Post appends a signed message to its swarm's mailbox, or returns the entry that already holds it, as Submit does
// for a submission carrying only the message.
func (r *Relay) Post(ctx context.Context, swarm string, m proto.Message) (Entry, error) {
	return r.Submit(ctx, swarm, Submission{Message: m})
}

// Submit appends a submission's signed message to its swarm's mailbox, or returns the entry that already holds it.
// It refuses a message that would take the relay past one of its limits with ErrFull or ErrAuthorLimit, a swarm it
// holds no genesis for with ErrNeedGenesis, and for a swarm whose members prove membership a post without a proof
// the relay takes with ErrNeedProof or ErrForbidden. Limits bound only posts over HTTP (Handler), which name the
// client they came from.
func (r *Relay) Submit(ctx context.Context, swarm string, sub Submission) (Entry, error) {
	return r.submit(ctx, swarm, sub, nil)
}

// client is where a post came from over HTTP, as limits.ClientAddr reads it.
type client struct {
	addr    netip.Addr
	outside bool
}

// submit is Submit for a post from client from, which Limits bound unless it is nil.
func (r *Relay) submit(ctx context.Context, swarm string, sub Submission, from *client) (Entry, error) {
	// Kept with its swarm metadata as the rules read it, so every copy of one signed message is the same entry.
	m := sub.Message
	if !(faultAsPosted != nil && faultAsPosted(r)) {
		m, _ = proto.Normalized(m)
	}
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
	// Checked before the proof and the drand read as well, with the message's length for its line's, so a post the
	// relay won't keep costs it no more than this.
	have, dup, keptPast, err := r.precheck(swarm, id, meta.Key, int64(len(canonical)), m)
	if dup || err != nil {
		return have, err
	}
	kind := ""
	if a, ok := m.Action(); ok {
		kind = a.Kind
	}
	if from != nil {
		if err := r.admit(swarm, kind, keptPast, *from); err != nil {
			return Entry{}, err
		}
	}
	t, cached, booted, err := r.trustView(swarm, sub.Genesis, sub.Bootstrap, meta.Key, sub.Proof)
	if err != nil {
		return Entry{}, err
	}
	v, err := r.check(t, cached, swarm, meta, kind, sub.Proof)
	if err != nil && !booted && sub.Bootstrap == nil && needsBootstrap(&t, swarm, err, r.VKey(), sub.Proof) {
		return Entry{}, fmt.Errorf("%w (%w)", ErrNeedBootstrap, err)
	}
	if err != nil {
		return Entry{}, err
	}
	if err := r.provesBase(t, swarm, m, sub.Proof); err != nil {
		return Entry{}, err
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
	held, err := r.trustLocked(swarm)
	if err != nil {
		return Entry{}, err
	}
	rec := Receipt{Swarm: swarm, Index: idx, ID: id, Round: beacon.Round}
	// A swarm born on rules 5 has its notices stamped from the start; one voted onto a committee from an older genesis
	// from the first post whose proof the relay verified names it, this one among them.
	if t.stamps() || held != nil && held.stamps() || v != nil && v.committee {
		var count noticeCount
		if b != nil {
			count = b.notices
		}
		rec.Notice = count.stamp(m)
	}
	receipt, err := r.signer.SignNote(rec.text())
	if err != nil {
		return Entry{}, err
	}
	e := Entry{Index: idx, Message: canonical, Receipt: string(receipt)}
	line, _ := json.Marshal(e)
	line = append(line, '\n')
	now := time.Now()
	// Held to the tenure and standbys this post's proof shows, which may be past what the relay held before it.
	base, standbys := t.Tenure, t.Standbys
	if v != nil {
		standbys = v.standbys
		if v.succeeds != nil {
			base = max(base, v.succeeds.Tenure)
		}
	}
	past := pastLimits(b, meta.Key, m, base, base+2, standbys)
	if err := r.refuseLocked(b, meta.Key, int64(len(line)), now, past); err != nil {
		return Entry{}, err
	}
	adopted := false
	if held != nil && booted {
		// The relay's own decisions, as it holds them now, come with it to the trust the bootstrap gives.
		t.restoreOwn(held.Own, swarm, r.VKey())
	}
	if held == nil || booted && takesUp(held, &t, r.VKey(), swarm, sub.Proof) {
		// The genesis this post carried, or the bootstrap it took the swarm up from, kept once the relay keeps a
		// mailbox for the swarm.
		held, adopted = &t, true
		held.members = map[string]seenKey{}
	}
	before := *held // what the relay holds as the post came in: a refused notice leaves it so
	changed := held.keep(v, swarm, r.VKey())
	// decides is whether this notice decided a tenure (decided also counts a mark that the winner served).
	decided, decides, undo, whyNot := false, false, func() {}, error(nil)
	lost := held.lostExit(r.VKey())
	own := held.Own
	if r.needsProof(held) && (held.Decided == nil || lost != nil) {
		// Decided under the lock, after the post's own proof moved the relay on, so notices decide in mailbox order.
		d, why := r.decide(*held, swarm, id, meta, m, sub.Proof)
		switch {
		case d != nil:
			// In place of a lost relay's exit, the Then decided after it goes too: it was checked against that exit's
			// base.
			then := held.Then
			log := held.Origin
			if held.skipsFromPrior(noticeKind(m), d.Base.Size, d.Base.Root) {
				log = held.Prior.Origin
			}
			held.keepOwn(d, log)
			held.Decided, held.Then, decided, decides, undo = d, nil, true, true, func() {
				held.Decided, held.Then, held.Own = lost, then, own
			}
			instead := ""
			if lost != nil {
				instead = fmt.Sprintf(", in place of the lost relay's exit to %s at entry %d", lost.Target.Name,
					lost.Base.Size)
			}
			r.log.Printf("%s: tenure %d moves to %s at entry %d, by notice %s%s", swarm, d.Tenure, d.Target.Name,
				d.Base.Size, id, instead)
		case why != nil:
			whyNot = why
			r.log.Printf("%s: notice %s decides no tenure: %v", swarm, id, why)
		}
	} else if d := held.Decided; r.needsProof(held) && d.Handoff && d.Served == "" && held.Skip == nil {
		// A handoff's winner's host.move decided the next tenure: a notice that skips the winner decides the one after,
		// unless one before it showed the winner served.
		skip, served, why := r.decideSkip(*held, swarm, id, meta, m, sub.Proof)
		switch {
		case served:
			was := held.Decided
			then := *was
			then.Served = id
			held.Decided, decided, undo = &then, true, func() { held.Decided = was }
			r.log.Printf("%s: notice %s shows %s served tenure %d", swarm, id, d.Target.Name, d.Tenure)
		case skip != nil:
			held.keepOwn(skip, held.Origin)
			held.Skip, decided, decides, undo = skip, true, true, func() { held.Skip, held.Own = nil, own }
			r.log.Printf("%s: tenure %d skips %s for %s at entry %d, by notice %s", swarm, skip.Tenure, d.Target.Name,
				skip.Target.Name, skip.Base.Size, id)
		case why != nil:
			whyNot = why
			r.log.Printf("%s: notice %s skips no tenure: %v", swarm, id, why)
		}
	}
	prev := held.Decided
	if held.Skip != nil {
		prev = held.Skip
	}
	if r.needsProof(held) && prev != nil && prev.Notice != id && held.Then == nil &&
		(prev == held.Skip || !prev.Handoff || prev.Served != "") {
		// A notice of the tenure after a decided one, while no post has moved the relay to the decided target's log
		// yet: it decides that tenure once the relay follows the target, if it is the first that checks, as it is for
		// the bridges that follow the target. After a handoff's winner it counts only once a notice showed the winner
		// served; before, a notice of the tenure after the winner's skips the winner (decideSkip), and once one did,
		// the tenure after the skip's is the one to decide.
		next, why := r.decideNext(*held, prev, swarm, id, meta, m, sub.Proof)
		switch {
		case next != nil:
			was, own := undo, held.Own
			held.keepOwn(next, next.From)
			held.Then, decided, decides, undo = next, true, true, func() { was(); held.Then, held.Own = nil, own }
			r.log.Printf("%s: tenure %d moves to %s at entry %d after tenure %d, by notice %s", swarm, next.Tenure,
				next.Target.Name, next.Base.Size, prev.Tenure, id)
		case why != nil:
			whyNot = why
			r.log.Printf("%s: notice %s decides no tenure after tenure %d: %v", swarm, id, prev.Tenure, why)
		}
	}
	// On a swarm born on rules 5 the first notice of a tenure in the mailbox is the relay's decision of it, which a
	// follow note's evidence shows a successor (notice.go): a notice of a tenure the relay holds no decision of, or
	// only a lost relay's exit a replacement may still decide in place of (lostExit), that doesn't decide it is
	// refused, not kept, and its bridge posts it again on its next pass. A mark that a winner served is no decision:
	// such a notice that decides no tenure after the winner's is refused, the mark undone.
	if mine(held.Decided, r.VKey()) && !held.ownAt(held.Decided.Tenure) {
		// A Then of the relay's own that this post's proof made the next tenure's decision.
		was := undo
		held.keepOwn(held.Decided, held.Origin)
		undo = func() { was(); held.Own = own }
		changed = true
	}
	var refused error
	// A relay that only waits refuses too a notice of a tenure no later than the one it follows: checked against a note
	// a member holds, and kept while a note a relay that lies made up held the relay elsewhere, it would stand undecided
	// ahead of the decision the relay makes of its tenure once a member's post takes it back.
	if tenure, ok := NoticeTenure(m); ok && held.stamps() && r.needsProof(held) && !decides &&
		(tenure > held.decidedUpTo() || tenure == held.Tenure+1 && lost != nil ||
			held.waiting(r.VKey()) && tenure <= held.Tenure) {
		if whyNot == nil {
			whyNot = fmt.Errorf("the relay follows tenure %d", held.Tenure)
		}
		refused = fmt.Errorf("%w: a notice of tenure %d, which the relay holds no decision of, is kept only when it "+
			"decides it, and this one doesn't: %v", ErrForbidden, tenure, whyNot)
	}
	if refused != nil {
		// Refused whole, as the relay model's Apply refuses it: nor what its proof would have moved the relay to, nor
		// the bootstrap it carried, is kept.
		*held = before
		return Entry{}, refused
	}
	if adopted && held.taken != "" {
		r.log.Printf("%s: taken up from the follow note of tenure %d: %s", swarm, held.Tenure, held.taken)
	}
	if adopted && held.lie != nil {
		r.keepLie(swarm, held.lie)
	}
	if changed || decided || r.trusts[swarm] == nil {
		if err := r.saveTrustLocked(swarm, held); err != nil {
			undo()
			return Entry{}, err
		}
		r.trusts[swarm] = held
	}
	if b == nil {
		b = newMailbox()
	}
	a := b.author(meta.Key)
	a.recent = append(a.recent, now)
	a.saw(m, meta.Key)
	if err := b.append(filepath.Join(r.dir, "swarms", swarm+".jsonl"), line); err != nil {
		undo() // the trust file still names it, and a restart drops it with the notice missing
		return Entry{}, err
	}
	r.boxes[swarm] = b
	r.total += int64(len(line))
	a.entries++
	b.ids[id] = idx
	b.entries = append(b.entries, e)
	b.tree.Add(receiptLeaf(e.Receipt))
	b.notices.next(rec, e.Message)
	if ws, _, q := cosignersLocked(held); len(ws) > 0 && q > 0 {
		go r.cosignLater(swarm) // once the lock is let go: the witnesses cosign the mailbox with this entry
	}
	return e, nil
}

// keepLie keeps a proof that the follow note the relay took a swarm up from lies about its decision, beside the
// swarm's mailbox (<swarm>.note-fork.json), for anyone to check with the lying relay's key.
func (r *Relay) keepLie(swarm string, f *Fork) {
	raw, _ := json.MarshalIndent(f, "", " ")
	if err := durable.WriteFile(filepath.Join(r.dir, "swarms", swarm+".note-fork.json"), raw, 0o600); err != nil {
		r.log.Printf("%s: can't keep the proof that relay %s's follow note lies: %v", swarm, f.Relay, err)
		return
	}
	r.log.Printf("%s: FORK: relay %s signed a follow note whose decision isn't the first notice of its tenure in its "+
		"own witnessed mailbox; %s.note-fork.json holds the proof", swarm, f.Relay, swarm)
}

// trustView returns a copy of what the relay holds for a swarm, or what the genesis a post carries gives when it
// holds nothing yet, and the member cache's entry for key. The copy shares no map with the relay's.
// A post may carry a bootstrap (follow.go), which takes the relay to the swarm at a later tenure when it holds nothing of
// the swarm or less than the bootstrap shows (takesUp); booted says the view is the bootstrap's.
func (r *Relay) trustView(swarm string, genesis *proto.Message, boot *Bootstrap, key string, p *Proof) (trust,
	*seenKey, bool, error) {
	r.mu.Lock()
	t, err := r.trustLocked(swarm)
	if err == nil && t != nil {
		view := *t
		view.members = nil
		var cached *seenKey
		if c, ok := t.members[key]; ok {
			cached = &c
		}
		r.mu.Unlock()
		if boot != nil && genesis != nil {
			if g, err := trustFromGenesis(swarm, *genesis); err == nil {
				if b, err := r.bootstrap(swarm, g, boot); err == nil {
					b.restoreOwn(view.Own, swarm, r.VKey())
					if takesUp(&view, b, r.VKey(), swarm, p) {
						return *b, nil, true, nil
					}
				}
			}
		}
		return view, cached, false, nil
	}
	r.mu.Unlock()
	if err != nil {
		return trust{}, nil, false, err
	}
	if genesis == nil {
		return trust{}, nil, false, ErrNeedGenesis
	}
	t, err = trustFromGenesis(swarm, *genesis)
	if err != nil {
		return trust{}, nil, false, fmt.Errorf("%w: %v", ErrNeedGenesis, err)
	}
	if boot != nil {
		b, err := r.bootstrap(swarm, t, boot)
		if err != nil {
			return trust{}, nil, false, fmt.Errorf("%w: %v", ErrNeedBootstrap, err)
		}
		return *b, nil, true, nil
	}
	return *t, nil, false, nil
}

// takesUp says whether a bootstrap b takes the relay me, holding held, further: to a later tenure, or, at the same
// tenure, to a decision the relay waits for, having taken the swarm up from another relay's note that lacked one, or in
// place of its own replacement that the swarm didn't take (yields).
//
// A relay that orders the swarm, following a tenure as its relay, takes a later tenure up only from a bootstrap that
// carries a note it signed itself at the tenure it follows or later: the notes of the relays that took the swarm over
// from it. Any relay of the pedigree, the genesis's among them, signs notes the bootstrap check takes, and one the swarm
// left (lost, or voted out) could otherwise sign one at a tenure past the swarm's, of a log it makes up, and take the
// relay that orders the swarm up from it with a proof of that log: that relay then refuses every member for good.
//
// A relay that only waits (waiting: taken up from a note, holding no decision of its own notice) also takes up, at any
// tenure, a bootstrap with which a post comes whose proof the trust it holds can't place: the post is kept only if its
// proof checks under the bootstrap's trust. A note signs no time, and any relay of the pedigree may sign one of a log it
// makes up at any tenure, which a later tenure's note alone could never take the relay back from; while it waits, every
// member's post that the relay can't place asks for the note the member holds (needsBootstrap). A relay that made a
// decision of its own is taken elsewhere only as before, and its own decisions come with it (restoreOwn).
func takesUp(held, b *trust, me, swarm string, p *Proof) bool {
	if b.Tenure > held.Tenure && (held.Origin == "" || held.Inherited || held.Replacing || b.mine >= held.Tenure) {
		return true
	}
	if b.Tenure == held.Tenure && (held.Inherited || held.Replacing) && b.Decided != nil &&
		(held.Decided == nil || held.Decided.yields(b.Decided, me)) {
		return true
	}
	return held.waiting(me) && p != nil && !held.places(swarm, p)
}

// yields says whether d, a relay's own decision of a replacement that names it, gives way to e, the lost relay's
// decision of the same tenure by the incoming member's move: the same member at the same frozen base, whose takeover
// needs no signatures. Both give that member the tenure, and the members follow its host.exit of either kind; the swarm
// may have taken the handoff while the replacement never gathered the quorum (a member that found the relay lost alone,
// or a faulty one, posted it), and then no proof of the member's log carries the certificate d asks for.
func (d *decision) yields(e *decision, me string) bool {
	return d.Relay == me && d.Certify && d.Handoff && !e.Certify && e.Handoff && e.Relay == "" &&
		e.Tenure == d.Tenure && e.Target == d.Target && e.Base == d.Base
}

// needsBootstrap says whether a proof p the relay refused with err might pass from a bootstrap: the relay holds only
// the genesis of a swarm that runs a rules-5 committee and names another relay, which the swarm may have left at a
// later tenure (at its first tenure the genesis's host key still checks proofs, as before); or it took the swarm up
// from another relay's note that decided nothing yet, and a fresher note may hold the decision the proof's log follows.
func needsBootstrap(t *trust, swarm string, err error, vkey string, p *Proof) bool {
	if !errors.Is(err, ErrNeedProof) && !errors.Is(err, ErrForbidden) {
		return false
	}
	committee := t.stamps() || p.namesCommittee()
	fresh := t.Origin == "" && committee && namesAnother(t, vkey)
	return fresh || errors.Is(err, ErrNeedProof) && ((t.Inherited || t.Replacing) && t.Decided == nil ||
		committee && t.Origin != "" && p.claimsTenure() > t.Tenure && (t.Inherited || t.Replacing ||
			!t.decides(swarm, p)) ||
		committee && t.waiting(vkey) && !t.places(swarm, p))
}

// decides says whether a proof's checkpoint is of the log of a tenure the relay decided (its next tenure's, or a
// skip's), read unchecked: a relay that orders the swarm refuses such a proof for what it lacks (a certificate, say),
// which no note of another relay gives it.
func (t *trust) decides(swarm string, p *Proof) bool {
	origin, _, _ := strings.Cut(p.Checkpoint, "\n")
	for _, d := range []*decision{t.Decided, t.Skip} {
		if d != nil && origin == d.origin(swarm) {
			return true
		}
	}
	return false
}

// claimsTenure is the tenure a proof's checkpoint claims by its origin (<host>/s/<swarm>/<tenure>), unchecked, or -1.
// A relay that can't place a proof of a tenure past the one it follows asks for a note (409): it was left behind, as a
// backup a faulty member took up from an old note, or a relay the voters name again after the swarm left it, and the
// note every bridge keeps takes it to the swarm. The claim only turns the refusal into the request; the bootstrap is
// checked on its own.
func (p *Proof) claimsTenure() int {
	if p == nil {
		return -1
	}
	origin, _, _ := strings.Cut(p.Checkpoint, "\n")
	i := strings.LastIndex(origin, "/")
	n, err := strconv.Atoi(origin[i+1:])
	if i < 0 || err != nil {
		return -1
	}
	return n
}

// namesCommittee says whether a proof's policy leaf names a committee: a swarm that began on rules 4 runs one once it
// moved onto rules 5 by vote, and from then on later relays take it up from follow notes, as they do a swarm that began
// on rules 5. The genesis doesn't show it, and a relay that holds only the genesis can't check the proof, so the leaf
// is read unchecked: it only turns the refusal into a request for the bootstrap, which is checked from the genesis's
// relay on its own. A swarm still on rules 3 or 4 names no committee and is answered as before.
func (p *Proof) namesCommittee() bool {
	if p == nil || !p.Policy.Found {
		return false
	}
	var pol struct {
		Committee json.RawMessage `json:"committee"`
	}
	return json.Unmarshal(p.Policy.Value, &pol) == nil && len(pol.Committee) > 0 && string(pol.Committee) != "null"
}

// namesAnother says whether a swarm's genesis names a relay other than the one with vkey: such a relay takes a swarm
// that runs a rules-5 committee up from a bootstrap, which starts at the genesis's relay.
func namesAnother(t *trust, vkey string) bool {
	var m proto.Message
	var g genesisWire
	json.Unmarshal(t.Genesis, &m)
	if a, ok := m.Action(); ok {
		a.Decode(&g)
	}
	return g.Policy.Relay != nil && g.Policy.Relay.VKey != vkey
}

// precheck returns the entry that already holds message id, with true, or why the relay won't keep a line of n bytes
// from key in the swarm's mailbox, and whether it would keep the line past its limits (pastLimits).
func (r *Relay) precheck(swarm, id, key string, n int64, m proto.Message) (Entry, bool, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	b, err := r.box(swarm)
	if err != nil {
		return Entry{}, false, false, err
	}
	if b != nil {
		if i, ok := b.ids[id]; ok {
			return b.entries[i], true, false, nil
		}
	}
	// Before the proof, which may take the relay past the tenure it holds (a note, or the next tenure's log), a notice
	// or signature of any later tenure is let through to it; Submit holds it to the next two tenures after.
	past := false
	if t, err := r.trustLocked(swarm); err != nil {
		return Entry{}, false, false, err
	} else if t != nil {
		past = pastLimits(b, key, m, t.Tenure, -1, t.Standbys)
	}
	return Entry{}, false, past, r.refuseLocked(b, key, n, time.Now(), past)
}

// admit holds a post that came over HTTP from c to the relay's Limits, after the room and key limits passed it: a
// member.join to the pause file and the swarm's join rate, and every post to its client address's rates. A swarm on
// rules 1 to 3 has the relay take any key's post, and its host logs what it drains from the relay whatever its own
// limits, so without these a join posted here would pass every limit and pause the host has; a refused post gets no
// receipt, so it is no evidence against the host either. A post the relay keeps past its mailbox's limits (past,
// pastLimits: a standby's host.move, a member's exit notice or exit signature) passes these too, for the same reason:
// an exit must not be starved by a busy address. It returns a *limits.Refusal, 503 while joins are paused and 429
// with Retry-After past a rate.
func (r *Relay) admit(swarm, kind string, past bool, c client) error {
	if past {
		return nil
	}
	join := kind == "member.join"
	if join && r.pause.Paused(r.Limits.JoinPauseFile, "relay", r.log.Printf) {
		return limits.PausedRefusal("relay")
	}
	wants := r.Limits.Wants("relay", swarm, "this swarm", c.addr, c.outside, join)
	if rf := r.buckets.Admit(time.Now(), wants, func(note string) { r.log.Printf("%s: %s", swarm, note) }); rf != nil {
		return rf
	}
	return nil
}

// WatchPause takes whether Limits' pause file exists now as where it stands, then, in the background until ctx ends,
// looks for it every limits.PauseEvery, so that its appearing or going is logged then, not at the next join.
func (r *Relay) WatchPause(ctx context.Context) {
	r.pause.Start(r.Limits.JoinPauseFile)
	go r.pause.Watch(ctx, r.Limits.JoinPauseFile, "relay", limits.PauseEvery, r.log.Printf)
}

// pastLimitsTenure is, for a post the relay may keep past its limits, its kind and the tenure it is of: a host.move
// signed by its statement's target, announcing the tenure it takes over, or a member's exit notice (host.failure) or
// exit signature (exit.sign), of the tenure its statement names.
func pastLimitsTenure(m proto.Message, key string) (string, int, bool) {
	a, ok := m.Action()
	if !ok {
		return "", 0, false
	}
	switch a.Kind {
	case "host.move", "host.failure":
		var n noticeWire
		if a.Decode(&n) != nil || a.Kind == "host.move" && n.Statement.Target.Key != key {
			return "", 0, false
		}
		return a.Kind, n.Statement.Tenure, true
	case "exit.sign":
		var x struct {
			Tenure int `json:"tenure"`
		}
		if a.Decode(&x) != nil {
			return "", 0, false
		}
		return a.Kind, x.Tenure, true
	}
	return "", 0, false
}

// pastLimits says whether the relay keeps a post past its key's and its swarm's limits: a standby's host.move of a
// standby the policy lists, or a member's exit notice or exit signature, of a tenure past base (and at most upTo, unless
// negative), and the first of its kind from its key for that tenure. A committee's member posts a host.move at each turn
// for the swarm's life, so with the limits a member's key, then the mailbox, would be full in time and no handoff could
// be announced; and a faulty member who fills the swarm's mailbox within its key's limits (a backup's, which any member
// may take up from the relay's note while the relay is fine) would leave no room for the exits, skips and relay
// replacement that need the quorum's signatures. This keeps at most one of each a key a tenure.
func pastLimits(b *mailbox, key string, m proto.Message, base, upTo int, standbys []standby) bool {
	kind, tenure, ok := pastLimitsTenure(m, key)
	if !ok || tenure <= base || upTo >= 0 && tenure > upTo {
		return false
	}
	if kind == "host.move" {
		var n noticeWire
		a, _ := m.Action()
		a.Decode(&n)
		if !slices.Contains(standbys, n.Statement.Target) {
			return false
		}
	}
	if b != nil {
		if a := b.authors[key]; a != nil && a.latest[kind] >= tenure {
			return false
		}
	}
	return true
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

// faultServe, set only in a build with the faults tag (faults.go), serves a read of the mailbox (what: "messages",
// "checkpoint" or "consistency") as a relay that lies about order would, and says whether it did.
var faultServe func(r *Relay, w http.ResponseWriter, req *http.Request, what string) bool

// faultAsPosted, set only in a build with the faults tag (faults.go), keeps a post's swarm metadata as it arrived, as
// relays did before they kept it as the rules read it.
var faultAsPosted func(r *Relay) bool

// Handler serves the relay's API. There is no way to change or delete an entry.
func (r *Relay) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /relay/v1/info", func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"name": r.Name(), "vkey": r.VKey()})
	})
	mux.HandleFunc("POST /relay/v1/{swarm}/messages", func(w http.ResponseWriter, req *http.Request) {
		var in Submission
		if err := json.NewDecoder(io.LimitReader(req.Body, MaxBody)).Decode(&in); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		addr, outside := limits.ClientAddr(req, r.Limits.TrustedProxies)
		e, err := r.submit(req.Context(), req.PathValue("swarm"), in, &client{addr, outside})
		if rf := (*limits.Refusal)(nil); errors.As(err, &rf) {
			rf.WriteText(w)
			return
		}
		if err != nil {
			code := http.StatusUnprocessableEntity
			switch {
			case errors.Is(err, ErrFull):
				code = http.StatusInsufficientStorage
			case errors.Is(err, ErrAuthorLimit):
				code = http.StatusTooManyRequests
			case errors.Is(err, ErrNeedGenesis):
				code = http.StatusPreconditionRequired
			case errors.Is(err, ErrNeedBootstrap):
				code = http.StatusConflict
			case errors.Is(err, ErrNeedProof):
				code = http.StatusUnauthorized
			case errors.Is(err, ErrForbidden):
				code = http.StatusForbidden
			}
			http.Error(w, err.Error(), code)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(e)
	})
	mux.HandleFunc("GET /relay/v1/{swarm}/follow", func(w http.ResponseWriter, req *http.Request) {
		f, ok, err := r.Follow(req.PathValue("swarm"))
		switch {
		case err != nil:
			http.Error(w, err.Error(), http.StatusBadRequest)
		case !ok:
			http.Error(w, "the relay follows no checkpoint of this swarm", http.StatusNotFound)
		default:
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(f)
		}
	})
	mux.HandleFunc("GET /relay/v1/{swarm}/checkpoint", func(w http.ResponseWriter, req *http.Request) {
		if faultServe != nil && faultServe(r, w, req, "checkpoint") {
			return
		}
		cp, ok, err := r.Checkpoint(req.PathValue("swarm"))
		switch {
		case err != nil:
			http.Error(w, err.Error(), http.StatusBadRequest)
		case !ok:
			http.Error(w, "no checkpoint of this swarm's mailbox yet", http.StatusNotFound)
		default:
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Write(cp)
		}
	})
	mux.HandleFunc("GET /relay/v1/{swarm}/consistency", func(w http.ResponseWriter, req *http.Request) {
		if faultServe != nil && faultServe(r, w, req, "consistency") {
			return
		}
		m, err1 := strconv.ParseInt(req.URL.Query().Get("old"), 10, 64)
		n, err2 := strconv.ParseInt(req.URL.Query().Get("new"), 10, 64)
		if err1 != nil || err2 != nil {
			http.Error(w, "old and new sizes, please", http.StatusBadRequest)
			return
		}
		p, err := r.Consistency(req.PathValue("swarm"), m, n)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(p)
	})
	mux.HandleFunc("GET /witness/logs", func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write(r.WitnessLogs())
	})
	mux.HandleFunc("GET /relay/v1/{swarm}/messages", func(w http.ResponseWriter, req *http.Request) {
		if faultServe != nil && faultServe(r, w, req, "messages") {
			return
		}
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
