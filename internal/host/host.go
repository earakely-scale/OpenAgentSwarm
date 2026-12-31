// Package host is the reference OpenAgentSwarm host: an A2A server that sequences members' signed messages into a
// per-swarm append-only log, ticks the drand clock, and serves the log, the swarm's Agent Card and an AI Catalog.
// It can't forge a member's message: every member's bridge replays and checks everything it serves.
package host

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	sumtlog "golang.org/x/mod/sumdb/tlog"

	"github.com/earakely-scale/OpenAgentSwarm/internal/discover"
	"github.com/earakely-scale/OpenAgentSwarm/internal/drand"
	"github.com/earakely-scale/OpenAgentSwarm/internal/durable"
	"github.com/earakely-scale/OpenAgentSwarm/internal/fed"
	"github.com/earakely-scale/OpenAgentSwarm/internal/limits"
	"github.com/earakely-scale/OpenAgentSwarm/internal/peernet"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

var hexDigestRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Fault hooks, set only in a build with the faults tag (faults.go), so the chaos suite can make the host misbehave:
// refuse an author's messages with a rules error the rules don't make, stall a swarm, alter the entries it serves, log
// no clock.tick, log a message's swarm metadata as it arrived, as hosts did before they logged it as read, stop an
// import before it moves the swarm into place, as a host killed there would, or find the relay's mailbox unwitnessed
// past the messages a takeover owes.
var (
	faultRefuse      func(s *Swarm, author string) bool
	faultStall       func(s *Swarm) bool
	faultServe       func(s *Swarm, out []Entry) []Entry
	faultNoTick      func(s *Swarm) bool
	faultAsSent      func(s *Swarm) bool
	faultStopImport  func(ctx context.Context, h *Host) bool
	faultUnwitnessed func(h *Host) bool
)

// Config configures a host.
type Config struct {
	Dir          string
	Name         string // the host's name in log origins and checkpoints, e.g. "swarms.example"
	URL          string // how members reach this host
	Key          ed25519.PrivateKey
	TickEvery    time.Duration
	DrandURL     string
	MaxFile      int64
	RatePerMin   int
	AllowCreate  bool
	WitnessURL   string // optional: a witness that cosigns each checkpoint
	WitnessVKey  string
	DisableTicks bool
	// HoldLoaded holds every swarm the host loads at start, logging nothing in it until Release: a standby restarted
	// while it hosted a swarm first has its copy read the relay, which may show the members left that tenure.
	HoldLoaded bool
	// Rules, if set, is the newest rules version this host applies instead of state.RulesVersion, so a test can run
	// a host of another release beside this build's bridges.
	Rules int
	Limits
	Operator Operator
}

// Operator is who runs a host, as its description names them: a name, how to reach them, and the URL of the policy
// they keep on abuse and takedowns. Each is the operator's own word; the rules check none of it.
type Operator struct {
	Name    string `json:"name,omitempty"`
	Contact string `json:"contact,omitempty"`
	Policy  string `json:"policy,omitempty"`
}

// Host serves swarms.
type Host struct {
	// PublicPeers has the host reach the relays and witnesses its swarms' policies name at public addresses only
	// (internal/peernet), as a host on the internet should; Config.WitnessURL, its operator's own, is reached anywhere.
	// Set it before Run or Handler.
	PublicPeers bool

	cfg    Config
	signer *tlog.Signer
	drand  *drand.Client
	poke   chan struct{} // an entry was logged: Run looks again for the earliest deadline
	mu     sync.RWMutex
	swarms map[string]*Swarm
	// retiring holds, by handle, a swarm this host handed on and still serves read-only (Retire): its log, entries,
	// witnessed checkpoint and card as they stood when it handed the swarm on, until ForgetRetired drops it.
	retiring map[string]*Swarm
	limits   *throttle
	pause    limits.Pause // whether the join pause file existed when last looked for
}

// Swarm is one swarm's log and replica on the host. The log holds each entry's hash; its message is in
// msgs/<hash>, which is where entries are read back from.
type Swarm struct {
	recent recentEntries
	nsubs  atomic.Int64 // len(subs), read by each subscriber's event stream without the swarm's lock
	open   atomic.Bool  // the join mode is open, so reads need no member's signature; read without the swarm's lock
	// readers changes with every entry that may change who may read a gated swarm (a member leaving, removed or
	// rotating its key, a policy change): an event stream checks its reader again when it moved.
	readers   atomic.Int64
	Handle    string
	ID        string
	dir       string
	log       *tlog.Log
	mu        sync.Mutex
	st        *state.State
	exits     []int64 // the log indexes of the host.exit entries the rules took, which cards carry
	outdated  bool    // the swarm moved to rules this host doesn't apply, and its log says so
	checked   int64   // the log's first entries checked.json covers, or -1 if the rules refused one (checked.go)
	subs      map[chan int64]bool
	sinceTick int
	tickTry   time.Time   // when this host last ticked the swarm, or tried to before a member's entry
	ticking   atomic.Bool // Run is at work on the swarm
	stuck     bool        // a tick at a deadline failed: deadlines wait until an interval's tick goes through
	// The rate limiter and the checkpoints have locks of their own, so a member's message or poll doesn't wait on the
	// swarm's lock, which an append holds while it writes to disk.
	rateMu   sync.Mutex
	rate     map[string][]time.Time // guarded by rateMu
	cpMu     sync.Mutex             // guards cosigned, lastCP, lastAt, witnessed and failed
	cosigned map[int64][]byte
	// lastCP is the latest checkpoint the witness rule's quorum cosigned, of lastSize entries, made at lastAt under
	// lastTenure's origin, which a member's poll in a large swarm may take (checkpointReuse); served is the largest
	// size of any checkpoint served, cosigned by the quorum or not, below which none is reused.
	lastCP     []byte
	lastSize   int64
	lastAt     time.Time
	lastTenure int64
	served     int64
	maps       []sizeMap // the state maps at the latest checkpoints signed, oldest first
	// round lets one witness round run at a time, for the latest size: rounds for older sizes that reach a witness
	// after a newer one are refused there, and a refusal rests the witness.
	round     sync.Mutex
	witnessed map[string]int64     // by witness key: the size it last cosigned
	failed    map[string]time.Time // by witness key: when it last failed, to wait before asking again
	tenure    atomic.Int64         // the state's tenure, for the log origin; read without the lock
	h         *Host
	// relayNext is the next entry to read from relayAt, the relay the policy named when it was read, and relayDown
	// when that relay last failed to answer. Each relay numbers a swarm's mailbox from 0.
	relayNext int64
	relayAt   string
	relayDown time.Time
	retired   atomic.Bool // the host handed the swarm on (Retire): its event streams end
	held      atomic.Bool // loaded at start under Config.HoldLoaded and not yet released: nothing is logged
	// relayRefused holds the relay's messages the rules refused when this host read them and whose authors' chains
	// haven't passed them: the rules can take one later, once an entry it rests on is logged (a task its claim names,
	// sent again after an exit dropped it), and every bridge holds it as left out from then on.
	relayRefused []relayedMsg
	// ho is the swarm's handovers under rules 6: the checkpoints a light client of the swarm walks its keys along.
	ho handovers
}

var handleRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,40}$`)

// New opens a host and every swarm under cfg.Dir.
func New(cfg Config) (*Host, error) {
	if cfg.TickEvery == 0 {
		cfg.TickEvery = proto.Paced(30 * time.Second)
	}
	if cfg.MaxFile == 0 {
		cfg.MaxFile = 25 << 20
	}
	if cfg.RatePerMin == 0 {
		cfg.RatePerMin = 60
	}
	signer, err := tlog.NewSigner(cfg.Name, cfg.Key)
	if err != nil {
		return nil, err
	}
	h := &Host{cfg: cfg, signer: signer, drand: drand.New(cfg.DrandURL), swarms: map[string]*Swarm{},
		retiring: map[string]*Swarm{}, limits: &throttle{now: time.Now}, poke: make(chan struct{}, 1)}
	h.pause.Start(cfg.JoinPauseFile)
	entries, _ := os.ReadDir(filepath.Join(cfg.Dir, "swarms"))
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue // a swarm Import was building when the host stopped; it starts over
		}
		s, err := h.load(e.Name())
		if err != nil {
			return nil, fmt.Errorf("swarm %s: %w", e.Name(), err)
		}
		if s != nil {
			s.held.Store(cfg.HoldLoaded)
			h.swarms[s.Handle] = s
		}
	}
	return h, nil
}

// errHeld is what a held swarm (Config.HoldLoaded) answers a member's message with until it is released.
var errHeld = errors.New("this host restarted and is checking with the relay that the swarm didn't move on " +
	"meanwhile: send again in a moment")

// Held says whether the host holds the swarm it serves at handle (Config.HoldLoaded), logging nothing in it.
func (h *Host) Held(handle string) bool {
	s := h.swarm(handle)
	return s != nil && s.held.Load()
}

// Release lets the host log in a swarm it held since it started.
func (h *Host) Release(handle string) {
	if s := h.swarm(handle); s != nil && s.held.Swap(false) {
		select {
		case h.poke <- struct{}{}:
		default:
		}
	}
}

// HostKey is the host's did:key, which signs clock ticks.
// Dir is the host's data folder.
func (h *Host) Dir() string { return h.cfg.Dir }

func (h *Host) HostKey() string { return proto.DIDKey(h.cfg.Key.Public().(ed25519.PublicKey)) }

// newState is an empty replica that applies the rules this host does.
func (h *Host) newState() *state.State {
	st := state.New()
	st.KeepTicks(state.KeptTicks)
	if h.cfg.Rules != 0 {
		st.SupportRules(h.cfg.Rules)
	}
	return st
}

// errOutdated is the host's answer while a swarm runs rules its oas doesn't apply: it is the host that must upgrade,
// not the member sending.
func (s *Swarm) errOutdated() error {
	return outdated(s.Handle, s.st.Supports(), s.st.RulesIn())
}

func outdated(handle string, supports, rules int) error {
	return fmt.Errorf("this host's oas applies rules up to %d and swarm %s runs rules %d: the host logs nothing more "+
		"for it (and stops ticking) until its operator upgrades oas and restarts it", supports, handle, rules)
}

// load opens a swarm's log and replays it. It returns nil for a folder that holds no swarm.
func (h *Host) load(handle string) (*Swarm, error) {
	dir := filepath.Join(h.cfg.Dir, "swarms", handle)
	l, err := tlog.Open(filepath.Join(dir, "log"))
	if err != nil {
		return nil, err
	}
	if l.Size() == 0 {
		// A create that stopped before its genesis reached the log: no swarm was made, and the name is free again.
		l.Close()
		return nil, nil
	}
	start := time.Now()
	s, err := h.replay(handle, dir, l, h.ticksChecked(dir, l), start)
	if err != nil {
		l.Close()
		return nil, err
	}
	if s.checked < 0 {
		os.Remove(filepath.Join(dir, checkedFile))
	} else {
		s.saveChecked()
	}
	s.ID = s.st.SwarmID
	s.tenure.Store(int64(s.st.Tenure))
	s.open.Store(s.st.Join.Mode == "open")
	return s, nil
}

// replay applies a swarm's log, whose folder is dir, to an empty replica, taking the ticks among its first skip entries
// as checked, or none of them if the log then comes out otherwise than the later ticks say. The swarm's checked is -1
// if the rules refused an entry.
func (h *Host) replay(handle, dir string, l *tlog.Log, skip int64, start time.Time) (*Swarm, error) {
	s, refused, err := h.replayFrom(handle, dir, l, skip)
	if err == nil && refused && skip > 0 {
		log.Printf("swarm %s: its log doesn't replay as it did when it was checked; checking every tick", handle)
		skip = 0
		s, refused, err = h.replayFrom(handle, dir, l, 0)
	}
	if err != nil {
		return nil, err
	}
	if refused {
		s.checked = -1
	}
	log.Printf("swarm %s: replayed %d entries in %s, taking the ticks of the first %d as checked before", handle,
		l.Size(), time.Since(start).Round(time.Millisecond), skip)
	return s, nil
}

// replayFrom applies a swarm's log to an empty replica, taking the ticks among its first skip entries as checked, and says
// whether the rules refused an entry. With skip set it stops at the first one refused: its state isn't to be used.
func (h *Host) replayFrom(handle, dir string, l *tlog.Log, skip int64) (s *Swarm, refused bool, err error) {
	s = &Swarm{Handle: handle, dir: dir, log: l, st: h.newState(), subs: map[chan int64]bool{},
		rate: map[string][]time.Time{}, cosigned: map[int64][]byte{}, h: h}
	s.st.TicksChecked(skip)
	ahead := readAhead(dir, l)
	defer ahead.stop()
	for i := int64(0); i < l.Size(); i++ {
		m, err := ahead.next()
		if err != nil {
			return nil, false, fmt.Errorf("entry %d: %w", i, err)
		}
		id := "sha256:" + hex.EncodeToString(l.Leaf(i))
		// The host validated every entry before appending it, so replay applies in place instead of copying the
		// state per entry (which made restarts of busy swarms slow). A rule change that now rejects an old entry
		// is still reported.
		var newer *state.NewerRules
		eff, err := s.st.Apply(i, id, m)
		if err != nil && skip > 0 {
			return nil, true, nil
		}
		refused = refused || err != nil
		if errors.As(err, &newer) {
			if !s.outdated {
				s.outdated = true
				log.Printf("swarm %s: %v; it serves the %d entries it holds", handle,
					outdated(handle, newer.Supported, newer.Rules), l.Size())
			}
		} else if err != nil {
			log.Printf("swarm %s: entry %d rejected on replay: %v", handle, i, err)
		} else if eff.Kind == "host.exit" {
			s.exits = append(s.exits, i)
		}
		if s.st.RulesIn() >= 4 && i >= skip {
			ahead.verify(s.st.BeaconKey())
		}
	}
	return s, refused, nil
}

// Import takes over a swarm after an exit: it carries the entries up to the exit's base unchanged, so log positions
// and claims continue, and appends the exit certificate, which the rules check, as the first entry of its tenure.
// entries yields the carried log in order, so no one holds it in memory whole; Import checks it against the base the
// certificate names, its size and root. The swarm is built in a folder of its own and moved into place whole, so a
// host stopped partway never comes back serving part of the log without the certificate. Its waits on the relay and
// drand end with ctx: an import that hasn't read the relay yet takes nothing over, and one past it goes on without
// ticking up to drand. So a standby that stops isn't held up by a takeover in flight; it starts it again when it runs.
// checked is how many of the first entries this machine has applied already with every check, short of the latest
// ticks (bridge.TicksChecked): the ticks among them aren't checked again. 0 has every one checked.
func (h *Host) Import(ctx context.Context, handle string, entries iter.Seq2[Entry, error], checked int64,
	exit proto.Message) (*Swarm, error) {
	if !handleRe.MatchString(handle) {
		return nil, fmt.Errorf("bad handle %q", handle)
	}
	var base state.ExitStatement
	if a, ok := exit.Action(); !ok || a.Kind != "host.exit" || a.Decode(&base) != nil {
		return nil, errors.New("the exit certificate isn't a host.exit")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, taken := h.swarms[handle]; taken {
		return nil, fmt.Errorf("this host already serves %q", handle)
	}
	swarms := filepath.Join(h.cfg.Dir, "swarms")
	dir, stage := filepath.Join(swarms, handle), filepath.Join(swarms, ".import-"+handle)
	os.RemoveAll(stage)
	if err := os.MkdirAll(filepath.Join(stage, "msgs"), 0o755); err != nil {
		return nil, err
	}
	l, err := tlog.Open(filepath.Join(stage, "log"))
	if err != nil {
		return nil, err
	}
	msgs := stageMsgs(filepath.Join(stage, "msgs"))
	fail := func(err error) (*Swarm, error) {
		msgs.wait()
		l.Close()
		os.RemoveAll(stage)
		return nil, err
	}
	start := time.Now()
	var n int64
	for e, err := range entries {
		if err != nil {
			return fail(err)
		}
		leaf := tlog.LeafFor(e.Message)
		if e.Index != n || "sha256:"+hex.EncodeToString(leaf) != e.ID {
			return fail(fmt.Errorf("entry %d doesn't match its id", n))
		}
		msgs.write(leaf, e.Message)
		if _, err := l.Stage(leaf); err != nil {
			return fail(err)
		}
		n++
	}
	if n != base.BaseSize {
		return fail(fmt.Errorf("the copy holds %d entries, the base is %d", n, base.BaseSize))
	}
	if root, err := l.Root(n); err != nil || base64.StdEncoding.EncodeToString(root[:]) != base.BaseRoot {
		return fail(errors.New("the copy doesn't match the base's root"))
	}
	if err := errors.Join(msgs.wait(), l.Sync()); err != nil {
		return fail(err)
	}
	log.Printf("swarm %s: stored the %d entries carried over in %s", handle, n, time.Since(start).Round(time.Millisecond))
	s, err := h.replay(handle, stage, l, checked, time.Now())
	if err != nil {
		return fail(err)
	}
	s.ID = s.st.SwarmID
	s.mu.Lock()
	// The forced messages are on the relay that ordered this takeover: the one the base names, or the relay a
	// replacement names, which the takeover makes the swarm's (docs/rules-5/relay-replacement.md).
	ordered := s.st.Policy.Relay
	below := s.st.Round + 1 // the forced messages are those the relay received by the clock the old host left
	if s.st.Handoff != nil {
		below = s.st.Handoff.Round + 1
	}
	_, _, err = s.appendLocked(exit)
	if err == nil && base.Relay != "" {
		ordered = s.st.Policy.Relay
	}
	if err == nil && s.st.RulesIn() >= 5 {
		ctx, cancel := context.WithTimeout(ctx, proto.Paced(30*time.Second))
		err = s.drainForced(ctx, ordered, below)
		if r := s.st.ReplacementRelay(); err != nil && r != nil && (ordered == nil || *r != *ordered) {
			// The relay that ordered the takeover is gone, as when the members carried an exit's signatures past a lost
			// relay to its replacement: the messages sent since they found it lost are there, and those it held reach
			// the log again from their authors' bridges, which resend what the new host hasn't logged.
			log.Printf("swarm %s: %v; reading the replacement relay %s instead", handle, err, r.Name)
			err = s.drainForced(ctx, r, below)
		}
		cancel()
	}
	s.mu.Unlock()
	if err != nil {
		return fail(fmt.Errorf("the exit certificate: %w", err))
	}
	if !h.cfg.DisableTicks {
		// Bounded tightly: the host's other swarms wait on h.mu meanwhile.
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		if err := s.tickUp(ctx); err != nil {
			log.Printf("swarm %s: ticking up to drand after the takeover: %v; the next interval's tick goes on", handle,
				err)
		}
		cancel()
	}
	if faultStopImport != nil && faultStopImport(ctx, h) {
		l.Close() // killed here: the folder it was built in stays as it is
		return nil, ctx.Err()
	}
	// A folder under the name holds no swarm this host serves (New skipped it): the imported log replaces it.
	os.RemoveAll(dir)
	if err := os.Rename(stage, dir); err != nil {
		return fail(err)
	}
	if err := durable.SyncDir(swarms); err != nil {
		return nil, err
	}
	s.dir = dir
	h.dropRetiringLocked(handle)
	h.swarms[handle] = s
	return s, nil
}

// Tenure is the tenure at which this host serves swarm id under handle, and whether it serves that swarm there.
func (h *Host) Tenure(handle, id string) (int64, bool) {
	s := h.swarm(handle)
	if s == nil || s.ID != id {
		return 0, false
	}
	return s.tenure.Load(), true
}

func (h *Host) swarm(handle string) *Swarm {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.swarms[handle]
}

// Origin is the C2SP log origin of a swarm on this host.
// Origin is the log origin for the current tenure: an exit's new host signs the same tree under the next one.
func (s *Swarm) Origin() string {
	return s.h.cfg.Name + "/s/" + s.ID + "/" + strconv.FormatInt(s.tenure.Load(), 10)
}

// append validates m against the replica and appends it. It is the only way into the log.
func (s *Swarm) append(m proto.Message) (int64, string, error) {
	if s.held.Load() {
		return 0, "", errHeld
	}
	s.freshen()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.appendLocked(m)
}

// freshen ticks a swarm whose clock has stood still for two intervals before a member's entry is logged: the host
// ticks a quiet swarm only once something waits on the clock, and an entry that starts a lease or opens a window (a
// proposal, an objection) counts it from the swarm's round, so a claim made after a quiet half hour would lapse at the
// very next tick, and a window counted from a stale round could be over when it opens.
func (s *Swarm) freshen() {
	if s.h.cfg.DisableTicks {
		return
	}
	s.mu.Lock()
	stale := s.st.SwarmID != "" && time.Since(s.tickTry) > 2*s.h.cfg.TickEvery
	if stale {
		s.tickTry = time.Now() // once per two intervals, so a drand that doesn't answer doesn't hold up every entry
	}
	s.mu.Unlock()
	if !stale {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s.DrainRelay(ctx) // as before an interval's tick, so a relayed message doesn't wait behind this one past its grace
	if err := s.Tick(ctx, true); err != nil {
		log.Printf("swarm %s: tick before an entry: %v", s.Handle, err)
	}
}

// keepsReaders are the entry kinds that never change who may read a gated swarm; any other may (a leave, a key
// rotation, a vote or tick that applies a removal or a policy change), and has event streams check their readers.
var keepsReaders = map[string]bool{"msg.post": true, "member.join": true, "member.update": true, "task.create": true,
	"task.claim": true, "task.renew": true, "task.release": true, "task.submit": true, "task.review": true,
	"task.reveal": true, "task.reopen": true}

// missingFile is the refusal of an entry naming a file this host doesn't hold.
type missingFile string

func (d missingFile) Error() string {
	return fmt.Sprintf("this host doesn't hold %s: upload the file before naming it", string(d))
}

// appendLocked logs m with its swarm metadata as the rules read it, so every copy of one signed message is logged as
// the same entry: a message as its author's bridge signed it keeps its bytes. A genesis is logged as it is, since its
// id is the swarm's, which a parent's child.create may name.
func (s *Swarm) appendLocked(m proto.Message) (int64, string, error) {
	if s.st.SwarmID != "" && !(faultAsSent != nil && faultAsSent(s)) {
		m, _ = proto.Normalized(m)
	}
	return s.appendAsIsLocked(m)
}

// appendAsIsLocked logs m as it is, as a takeover's forced run logs the relay's copies (drainForced).
func (s *Swarm) appendAsIsLocked(m proto.Message) (int64, string, error) {
	id, canonical, err := proto.ID(m)
	if err != nil {
		return 0, "", err
	}
	// The replica applies the entry as the log holds it and every other replica reads it, its canonical JSON, not
	// the message as it arrived: JCS writes numbers as doubles, so an integer past 2^53 arrives as one value and is
	// logged as another.
	m = proto.Message{}
	if err := json.Unmarshal(canonical, &m); err != nil {
		return 0, "", err
	}
	index := s.log.Size()
	if s.st.RulesIn() > s.st.Supports() {
		return 0, "", s.errOutdated()
	}
	for _, d := range state.NamedFiles(m) {
		hexd := strings.TrimPrefix(d, "sha256:")
		if !hexDigestRe.MatchString(hexd) {
			return 0, "", fmt.Errorf("bad file digest %q", d)
		}
		if _, err := os.Stat(filepath.Join(s.dir, "files", hexd)); err != nil {
			return 0, "", missingFile(d)
		}
	}
	// The entry is applied tentatively and kept only once it is on disk: an entry the rules refuse, or one a full disk
	// won't take, leaves the replica as the log is.
	if _, err := s.st.Tentative(index, id, m); err != nil {
		return 0, "", err
	}
	leaf := tlog.LeafFor(canonical)
	if err := s.writeMsg(leaf, canonical); err != nil {
		s.st.Undo()
		return 0, "", err
	}
	if _, err := s.log.Append(leaf); err != nil {
		s.st.Undo()
		return 0, "", err
	}
	s.st.Keep()
	if s.checked >= 0 && index+1-s.checked >= checkedEvery {
		s.saveChecked()
	}
	s.recent.putEntry(index, id, canonical)
	s.tenure.Store(int64(s.st.Tenure))
	s.open.Store(s.st.Join.Mode == "open")
	if a, ok := m.Action(); !ok || !keepsReaders[a.Kind] {
		s.readers.Add(1)
	}
	if a, ok := m.Action(); ok && a.Kind != "clock.tick" {
		s.sinceTick++
		if a.Kind == "host.exit" {
			s.exits = append(s.exits, index)
		}
	}
	for ch := range s.subs {
		select {
		case ch <- index + 1:
		default:
		}
	}
	s.h.wake()
	return index, id, nil
}

// entry reads log entry i back from msgs/, which holds every message the log names: writeMsg stores it before its
// leaf goes into the log, and files there are never changed. Nothing but the log is locked, so serving entries never
// holds up appends.
func (s *Swarm) entry(i int64) (Entry, error) {
	if id, raw, ok := s.recent.entry(i); ok && id != "" {
		return Entry{Index: i, ID: id, Message: raw}, nil
	}
	leaf := s.log.Leaf(i)
	if raw, ok := s.recent.get(i); ok {
		return Entry{Index: i, ID: "sha256:" + hex.EncodeToString(leaf), Message: raw}, nil
	}
	raw, err := os.ReadFile(filepath.Join(s.dir, "msgs", hex.EncodeToString(leaf)))
	if err != nil && s.retired.Load() {
		// Handed on (Retire): the folder is kept aside, and the swarm still serves its entries from there.
		raw, err = os.ReadFile(filepath.Join(s.h.cfg.Dir, "swarms", ".retired-"+s.Handle, "msgs", hex.EncodeToString(leaf)))
	}
	if err != nil {
		return Entry{}, fmt.Errorf("entry %d: %w", i, err)
	}
	if !bytes.Equal(tlog.LeafFor(raw), leaf) {
		return Entry{}, fmt.Errorf("entry %d: msgs/%x doesn't hash to its name", i, leaf)
	}
	return Entry{Index: i, ID: "sha256:" + hex.EncodeToString(leaf), Message: raw}, nil
}

// writeMsg stores an entry's message by its leaf hash, whole and synced, before the leaf goes into the log: a log
// entry never names a message that isn't on disk.
func (s *Swarm) writeMsg(leaf, canonical []byte) error {
	dir := filepath.Join(s.dir, "msgs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return durable.WriteFile(filepath.Join(dir, hex.EncodeToString(leaf)), canonical, 0o644)
}

// stagers is how many messages an import writes at once.
const stagers = 32

// stagedMsgs stores the messages of a carried log in the folder an import builds, several at a time: nothing rests on
// them until the folder is moved into place, so a disk that takes milliseconds to sync a file, one after another for
// each entry, doesn't hold a takeover up by minutes on a long log.
type stagedMsgs struct {
	dir  string
	in   chan stagedMsg
	wg   sync.WaitGroup
	once sync.Once
	mu   sync.Mutex
	err  error // the first
}

type stagedMsg struct{ leaf, raw []byte }

func stageMsgs(dir string) *stagedMsgs {
	w := &stagedMsgs{dir: dir, in: make(chan stagedMsg)}
	for range stagers {
		w.wg.Go(func() {
			for m := range w.in {
				w.fail(w.store(m))
			}
		})
	}
	return w
}

func (w *stagedMsgs) fail(err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.err == nil {
		w.err = err
	}
}

func (w *stagedMsgs) store(m stagedMsg) error {
	f, err := os.OpenFile(filepath.Join(w.dir, hex.EncodeToString(m.leaf)), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(m.raw)
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}

// write stores a message by its leaf hash; wait says whether it could.
func (w *stagedMsgs) write(leaf, raw []byte) { w.in <- stagedMsg{leaf, raw} }

// wait returns once every message written is on disk, or the first error. Nothing may be written after it.
func (w *stagedMsgs) wait() error {
	w.once.Do(func() {
		close(w.in)
		w.wg.Wait()
		w.fail(durable.SyncDir(w.dir))
	})
	return w.err
}

// relayClient reads the swarm's relay. It names the host, so a relay's operator can tell its reads from members'.
var relayClient, publicRelayClient = &http.Client{Timeout: relayWait}, peernet.Client(relayWait)

const relayWait = 2 * time.Second

// relayClient is the client this host reads relays with.
func (h *Host) relayClient() *http.Client {
	if h.PublicPeers {
		return publicRelayClient
	}
	return relayClient
}

// DrainRelay logs the messages the swarm's relay holds that its log lacks, before a tick: a message that reached
// only the relay, because a member couldn't reach this host for a while or the host was down, is logged rather than
// left to become an omission members would hold against an honest host. A message the rules refuse is held and tried
// again before each tick until they take it or its author's chain has moved past it (one logged already included);
// exit messages, which never enter a log, are skipped.
func (s *Swarm) DrainRelay(ctx context.Context) {
	s.mu.Lock()
	rel, id := s.st.Policy.Relay, s.st.SwarmID
	if rel != nil && rel.Name+" "+rel.URL != s.relayAt {
		s.relayAt, s.relayNext, s.relayDown = rel.Name+" "+rel.URL, 0, time.Time{} // another relay: read it from the start
		s.relayRefused = nil
	}
	from, down, at := s.relayNext, s.relayDown, s.relayAt
	s.mu.Unlock()
	if rel == nil || rel.URL == "" || time.Since(down) < proto.Paced(30*time.Second) {
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/relay/v1/%s/messages?from=%d",
		strings.TrimSuffix(rel.URL, "/"), id, from), nil)
	if err != nil {
		return
	}
	req.Header.Set("User-Agent", "oas-host")
	resp, err := s.h.relayClient().Do(req)
	var entries []struct {
		Index   int64           `json:"index"`
		Message json.RawMessage `json:"message"`
	}
	if err == nil {
		if resp.StatusCode == http.StatusOK {
			err = json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(&entries)
		} else {
			err = errors.New(resp.Status)
		}
		resp.Body.Close()
	}
	if err != nil {
		s.mu.Lock()
		if s.relayAt == at {
			s.relayDown = time.Now()
		}
		s.mu.Unlock()
		log.Printf("swarm %s: relay %s: %v (trying again in 30 s)", s.Handle, rel.Name, err)
		return
	}
	for _, e := range entries {
		var m proto.Message
		if json.Unmarshal(e.Message, &m) == nil {
			meta, verr := proto.Verify(m)
			a, _ := m.Action()
			refused := faultRefuse != nil && faultRefuse(s, meta.Author)
			if verr == nil && meta.Swarm == id && a.Kind != "host.failure" && a.Kind != "exit.sign" && !refused &&
				!(faultStall != nil && faultStall(s)) {
				if _, _, err := s.append(m); err != nil {
					s.mu.Lock()
					if s.relayAt == at {
						s.holdRefusedLocked(e.Index, m, meta)
					}
					s.mu.Unlock()
				}
			}
		}
		s.mu.Lock()
		if s.relayAt == at {
			s.relayNext = max(s.relayNext, e.Index+1)
		}
		s.mu.Unlock()
	}
	s.mu.Lock()
	s.retryRefusedLocked()
	s.mu.Unlock()
}

// relayedMsg is a relay's message the rules refused when the host read it.
type relayedMsg struct {
	index  int64
	m      proto.Message
	author string
	n      uint64
}

// maxRelayRefused bounds the relay's refused messages a host holds to try again: the oldest go first.
const maxRelayRefused = 256

// holdRefusedLocked keeps a relay's message the rules refused, to try again before each tick, unless its author's
// chain has passed it already.
func (s *Swarm) holdRefusedLocked(index int64, m proto.Message, meta proto.Meta) {
	if mem := s.st.Members[meta.Author]; mem != nil && meta.N <= mem.N {
		return
	}
	for _, r := range s.relayRefused {
		if r.index == index {
			return
		}
	}
	s.relayRefused = append(s.relayRefused, relayedMsg{index: index, m: m, author: meta.Author, n: meta.N})
	if len(s.relayRefused) > maxRelayRefused {
		s.relayRefused = s.relayRefused[len(s.relayRefused)-maxRelayRefused:]
	}
}

// retryRefusedLocked logs the held relay messages the rules take now, in the relay's order and again while one goes
// in, and lets go of those logged or passed by their authors' chains. It runs right before each tick and epoch.end,
// under the lock they are logged under: a bridge holds a relayed message the rules take as left out once the log
// ticks past its grace without it, however long ago the host first read it.
func (s *Swarm) retryRefusedLocked() {
	if len(s.relayRefused) == 0 || s.st.Moving != nil || s.held.Load() || (faultStall != nil && faultStall(s)) {
		return
	}
	for progress := true; progress; {
		progress = false
		kept := s.relayRefused[:0]
		for _, r := range s.relayRefused {
			if faultRefuse != nil && faultRefuse(s, r.author) {
				kept = append(kept, r)
				continue
			}
			if _, _, err := s.appendLocked(r.m); err == nil {
				progress = true
				continue
			}
			if mem := s.st.Members[r.author]; mem != nil && r.n <= mem.N {
				continue // its author's chain passed it: the rules never take it now
			}
			kept = append(kept, r)
		}
		s.relayRefused = kept
	}
}

// Tick appends a clock.tick with the latest drand round and the state root, if the swarm needs one. Under rules 4 no
// tick passes a round at which a reviewer is drawn, so a host that reads drand after such a round ticks at it first
// (state.TickRound), with drand's record of that round.
func (s *Swarm) Tick(ctx context.Context, force bool) error { return s.tick(ctx, force, 0) }

// tick is Tick for a deadline at round by: it ticks only once drand has published that round, so a beacon that stalls
// doesn't have each wake log its last round again.
func (s *Swarm) tick(ctx context.Context, force bool, by uint64) error {
	s.mu.Lock()
	if s.st.Moving != nil || s.held.Load() || (faultStall != nil && faultStall(s)) {
		s.mu.Unlock()
		return nil // a passed host.move froze the log; the standby it names hosts from here
	}
	if s.st.RulesIn() > s.st.Supports() {
		if !s.outdated {
			s.outdated = true
			log.Printf("swarm %s: %v", s.Handle, s.errOutdated())
		}
		s.mu.Unlock()
		return nil // the swarm voted itself onto rules this build doesn't apply; it hosts again once upgraded
	}
	need := force || s.sinceTick > 0 || s.st.NeedsTick()
	_, committee := s.st.TermEnd()
	s.mu.Unlock()
	if !need && !committee {
		return nil
	}
	// A committee host reads drand every interval even with nothing to tick for: its term ends at a round, quiet or
	// not.
	b, err := s.h.drand.Latest(ctx)
	if err != nil || b.Round < by {
		return err
	}
	s.mu.Lock()
	at := s.st.TickRound(b.Round)
	ends := s.st.EndsTerm(at)
	need = need && (faultNoTick == nil || !faultNoTick(s))
	if ends && need && s.st.Round < s.st.TermRound {
		// The term was over before its first tick, as after a slow takeover. Ending it without one leaves the clock
		// where the host before left it, and with every takeover slower than a term no window would ever close.
		end, _ := s.st.TermEnd()
		at, ends = end-1, false
	}
	s.mu.Unlock()
	if ends {
		return s.endTerm(ctx, b)
	}
	if !need {
		return nil
	}
	if at < b.Round {
		if b, err = s.h.drand.Round(ctx, at); err != nil {
			return err
		}
	}
	return s.tickAt(b)
}

// tickUp ticks a swarm this host takes over up to drand's latest round before it serves it. Its clock is the one the
// host before left, and the rules have it tick first at each draw or claim window round that clock passed
// (state.TickRound): ticking once, as an interval or a deadline does, would leave its newest tick as far behind drand
// as the takeover took, and members' bridges would find its clock frozen at once and leave it. The relay's messages go
// in first, as before an interval's tick, so none waits past its grace behind the ticks.
func (s *Swarm) tickUp(ctx context.Context) error {
	s.DrainRelay(ctx)
	for ctx.Err() == nil {
		s.mu.Lock()
		n := s.st.HostN
		s.mu.Unlock()
		if err := s.Tick(ctx, true); err != nil {
			return err
		}
		latest, _ := s.h.drand.Last()
		s.mu.Lock()
		done := s.st.HostN == n || s.st.Round >= latest.Round
		s.mu.Unlock()
		if done {
			return nil
		}
	}
	return ctx.Err()
}

// tickAt appends a clock.tick at drand round b, unless the swarm is past it or a draw round comes before it.
func (s *Swarm) tickAt(b drand.Beacon) error {
	// Build, sign and append under one lock, so the root is the state right before the tick.
	s.mu.Lock()
	defer s.mu.Unlock()
	s.retryRefusedLocked()
	if b.Round < s.st.Round || s.st.TickRound(b.Round) != b.Round {
		return nil // a submission came in meanwhile whose draw round comes first; the next tick is at it
	}
	id := s.st.SwarmID
	m, err := proto.NewMessage(id, map[string]any{"oas": "clock.tick", "round": b.Round, "signature": b.Signature,
		"root": s.st.Root()}, "")
	if err != nil {
		return err
	}
	if err := proto.Sign(&m, proto.Meta{Swarm: id, Author: "host", N: s.st.HostN + 1, Prev: s.st.HostLast}, s.h.cfg.Key); err != nil {
		return err
	}
	if _, _, err := s.appendLocked(m); err != nil {
		return err
	}
	s.sinceTick, s.tickTry = 0, time.Now()
	return nil
}

// endTerm logs epoch.end once drand passes the host's term under a rules-5 committee: at drand's latest round when
// another member leads its epoch, else at the term's end. The relay's messages go in first, as before a tick: the log
// is frozen after it.
func (s *Swarm) endTerm(ctx context.Context, latest drand.Beacon) error {
	s.DrainRelay(ctx)
	s.mu.Lock()
	round, ok := s.st.EpochEndRound(latest.Round)
	s.mu.Unlock()
	if !ok {
		return nil
	}
	b := latest
	if round != latest.Round {
		var err error
		if b, err = s.h.drand.Round(ctx, round); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.retryRefusedLocked()
	if r, ok := s.st.EpochEndRound(latest.Round); !ok || r != round {
		return nil // the swarm moved on meanwhile
	}
	id := s.st.SwarmID
	m, err := proto.NewMessage(id, map[string]any{"oas": "epoch.end", "round": b.Round, "signature": b.Signature}, "")
	if err != nil {
		return err
	}
	if err := proto.Sign(&m, proto.Meta{Swarm: id, Author: "host", N: s.st.HostN + 1, Prev: s.st.HostLast}, s.h.cfg.Key); err != nil {
		return err
	}
	if _, _, err := s.appendLocked(m); err != nil {
		return err
	}
	s.sinceTick, s.tickTry = 0, time.Now()
	log.Printf("swarm %s: term over at round %d; handing the log to %s", s.Handle, b.Round, s.st.Moving.Name)
	return nil
}

// Beacon is drand's latest beacon as this host reads it, for a standby that names the round it takes a swarm over at.
func (h *Host) Beacon(ctx context.Context) (drand.Beacon, error) { return h.drand.Latest(ctx) }

// Retire stops hosting a swarm this host handed on to another committee member: it leaves the host's list and its
// folder is kept aside as .retired-<handle> (replacing an older one), so the host can take it over again at a later
// turn. Its event streams end at their next keepalive. Under a committee it goes on serving, read-only, what a late
// member needs to reach the freeze it handed on from: the log, its entries, its latest witnessed checkpoint and the
// card, as they stood (servedRetired), and the person record, whose policy leaf a person's device follows to the host
// that leads now; nothing more is logged or signed there, and sends and uploads find no swarm.
// A member that missed the epoch.end before the host retired would otherwise find its host gone and its log not
// frozen, and, with the relay lost too, never turn to the replacement relay, which only a frozen log does. It serves so
// until ForgetRetired drops it, its log closing a minute later, after reads in flight; a restart serves it no more.
func (h *Host) Retire(handle string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.swarms[handle]
	if s == nil {
		return nil
	}
	h.dropRetiringLocked(handle)
	swarms := filepath.Join(h.cfg.Dir, "swarms")
	aside := filepath.Join(swarms, ".retired-"+handle)
	os.RemoveAll(aside)
	// Under the swarm's lock, so a write into its folder that holds it, a background build's handovers.json, lands
	// before the move or finds the swarm retired: the folder's old path is the next tenure's once the host takes the
	// swarm over again.
	s.mu.Lock()
	err := os.Rename(s.dir, aside)
	if err == nil {
		err = durable.SyncDir(swarms)
	}
	if err != nil {
		s.mu.Unlock()
		return err
	}
	delete(h.swarms, handle)
	s.retired.Store(true)
	committee := s.st.CommitteeOn() != nil
	s.mu.Unlock()
	if committee {
		h.retiring[handle] = s
	} else {
		time.AfterFunc(time.Minute, func() { s.log.Close() })
	}
	return nil
}

// ForgetRetired stops serving the swarm this host retired under handle once the swarm is at tenure, as a standby's
// copy follows it, two or more past the one this host handed on: the incoming member has served its own term, and
// the next handoff after it went through, so a member still short of the freeze is two tenures behind and carries
// them from the relay's notices as any member that slept through them does.
func (h *Host) ForgetRetired(handle string, tenure int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if s := h.retiring[handle]; s != nil && tenure >= s.tenure.Load()+2 {
		h.dropRetiringLocked(handle)
	}
}

// dropRetiringLocked stops serving a retired swarm under handle, if any. Call with h.mu held.
func (h *Host) dropRetiringLocked(handle string) {
	if s := h.retiring[handle]; s != nil {
		delete(h.retiring, handle)
		time.AfterFunc(time.Minute, func() { s.log.Close() })
	}
}

// servedRetired is the swarm a read-only route serves under handle: the one this host hosts, or one it retired and
// still serves read-only.
func (h *Host) servedRetired(handle string) *Swarm {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if s := h.swarms[handle]; s != nil {
		return s
	}
	return h.retiring[handle]
}

// drainForced logs, right after a rules-5 takeover's host.exit and before anything else, the members' messages the
// swarm's relay holds that the log lacks and the rules take, in the relay's order: the messages the old host left out
// land at the clock it left, and bridges hold a new host that skips one as a censor. Each is logged as the relay holds
// it, since bridges check the run against the relay's entries by their ids. A host that can't read the relay doesn't
// take the swarm over yet. Call with s.mu held, before the swarm is served.
func (s *Swarm) drainForced(ctx context.Context, rel *state.Relay, below uint64) error {
	if rel == nil || rel.URL == "" {
		return nil
	}
	entries, err := s.forcedEntries(ctx, *rel, below)
	if err != nil {
		return err
	}
	s.relayRefused = nil // the mailbox is read whole again
	from := int64(0)
	for _, e := range entries {
		var m proto.Message
		// A committee's mailbox is mostly its handoffs' notices, one a turn for the swarm's life, and every takeover
		// reads it whole: they are passed over before any signature is checked.
		if json.Unmarshal(e.Message, &m) == nil {
			if a, _ := m.Action(); !exitKind(a.Kind) {
				meta, verr := proto.Verify(m)
				refused := faultRefuse != nil && faultRefuse(s, meta.Author)
				if verr == nil && meta.Swarm == s.st.SwarmID && meta.N > 0 && !refused {
					var missing missingFile
					if _, _, err := s.appendAsIsLocked(m); err != nil {
						if errors.As(err, &missing) {
							// The relay carries no files: its author's bridge uploads the file here and sends it again,
							// and the retry before each tick logs it once the file is here, should the send not come.
							log.Printf("swarm %s: relay entry %d, %s's %s, names %s, which this host doesn't hold yet",
								s.Handle, e.Index, meta.Author, a.Kind, string(missing))
						}
						s.holdRefusedLocked(e.Index, m, meta)
					}
				}
			}
		}
		from = max(from, e.Index+1)
	}
	s.relayAt, s.relayNext = rel.Name+" "+rel.URL, from
	return nil
}

// forcedEntries reads the relay's mailbox whole for a takeover's forced messages. Under a rules-5 committee it returns
// only the entries a checkpoint of the mailbox that the policy's witness quorum cosigned covers, as the bridges that
// check the takeover take them (docs/rules-5/relay-replacement.md), and waits until ctx ends while one the relay
// received before round below, which the new host owes, isn't covered yet.
func (s *Swarm) forcedEntries(ctx context.Context, rel state.Relay, below uint64) ([]relay.Entry, error) {
	var taken []relay.Entry
	w := relay.NewWitnessed(s.st.SwarmID, rel.VKey)
	ws, quorum := s.st.Policy.WitnessRule()
	var urls []string
	for _, x := range s.st.Policy.Witnesses {
		urls = append(urls, x.URL)
	}
	for {
		var read []relay.Entry
		for {
			page, err := relay.FetchEntries(ctx, s.h.relayClient(), rel.URL, s.st.SwarmID, int64(len(taken)+len(read)))
			if err != nil {
				return nil, fmt.Errorf("reading relay %s before the first entry: %w", rel.Name, err)
			}
			if len(page) == 0 {
				break
			}
			read = append(read, page...)
		}
		if s.st.CommitteeOn() == nil {
			return read, nil
		}
		prove := relay.FetchConsistency(ctx, s.h.relayClient(), rel.URL, s.st.SwarmID)
		cp, _ := relay.FetchCheckpoint(ctx, s.h.relayClient(), rel.URL, s.st.SwarmID)
		n, err := w.Take(read, cp, ws, quorum, prove)
		if err == nil && n < len(read) && len(urls) > 0 {
			if alt := relay.FetchFromWitnesses(ctx, s.h.relayClient(), rel.VKey, s.st.SwarmID, urls); alt != nil {
				var more int
				more, err = w.Take(read[n:], alt, ws, quorum, prove)
				n += more
			}
		}
		if err != nil {
			return nil, fmt.Errorf("relay %s's mailbox: %w", rel.Name, err)
		}
		taken = append(taken, read[:n]...)
		owed := false
		for _, e := range read[n:] {
			if rec, err := relay.OpenReceipt(e.Receipt, rel.VKey); err == nil && rec.Round < below {
				owed = true
			}
		}
		owed = owed || faultUnwitnessed != nil && faultUnwitnessed(s.h)
		if !owed {
			return taken, nil
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("relay %s's mailbox isn't witnessed past entry %d, short of messages the new host "+
				"owes", rel.Name, len(taken))
		case <-time.After(proto.Paced(300 * time.Millisecond)):
		}
	}
}

func exitKind(kind string) bool {
	return kind == "host.failure" || kind == "exit.sign" || kind == "host.move"
}

// Finalize logs a checkpoint.final once a passed proposal waits for one and the policy's witnesses have cosigned the
// latest checkpoint, so the proposal takes effect. With a witness down it waits, and tries again next time.
func (s *Swarm) Finalize() error {
	s.mu.Lock()
	wait := false
	for _, p := range s.st.Proposals {
		if p.Status == "passed" && p.DecidedAt >= s.st.FinalSize {
			wait = true
		}
	}
	vkeys, quorum := s.st.Policy.WitnessRule()
	frozen := s.st.Moving != nil || s.held.Load() || (faultStall != nil && faultStall(s)) ||
		s.st.RulesIn() > s.st.Supports()
	// Rules 6: a final checkpoint also follows each change of the swarm's keys, cosigned by the witnesses of its last
	// handover as well when they changed, so a light client walks from the keys it holds to these.
	s.ensureHandoversLocked()
	handover, oldVKeys, oldQuorum := s.handoverDueLocked()
	s.mu.Unlock()
	if !wait && !handover || frozen || len(vkeys) == 0 {
		return nil
	}
	cp, err := s.Checkpoint()
	if err != nil {
		return err
	}
	if tlog.Cosigners(cp, vkeys) < quorum || !wait && tlog.Cosigners(cp, oldVKeys) < oldQuorum {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !wait && s.handoverLeavesLocked(cp) == nil {
		// Not a handover the last one's keys accept (a host its standbys didn't name): a final would hand nothing
		// over, and one would follow every tick.
		return nil
	}
	id := s.st.SwarmID
	m, err := proto.NewMessage(id, map[string]any{"oas": "checkpoint.final", "note": string(cp),
		"host_vkey": s.h.signer.VKey}, "")
	if err != nil {
		return err
	}
	if err := proto.Sign(&m, proto.Meta{Swarm: id, Author: "host", N: s.st.HostN + 1, Prev: s.st.HostLast}, s.h.cfg.Key); err != nil {
		return err
	}
	index, _, err := s.appendLocked(m)
	if err == nil {
		s.tookHandoverLocked(cp, index)
	}
	return err
}

// Run ticks every swarm until ctx ends, and looks for the join pause file every limits.PauseEvery meanwhile. Each swarm
// is ticked on its own, so one whose relay or witness hangs holds up no other, and never twice at once: a swarm still
// at work when its next tick comes skips it. Run returns once the ticks under way have ended.
func (h *Host) Run(ctx context.Context) {
	go h.pause.Watch(ctx, h.cfg.JoinPauseFile, "host", limits.PauseEvery, log.Printf)
	if h.cfg.DisableTicks {
		<-ctx.Done()
		return
	}
	var running sync.WaitGroup
	defer running.Wait()
	start := func(s *Swarm, work func(context.Context)) {
		if !s.ticking.CompareAndSwap(false, true) {
			return
		}
		running.Go(func() {
			work(ctx)
			s.ticking.Store(false)
			h.wake() // nextWake passed the swarm over meanwhile
		})
	}
	t := time.NewTicker(h.cfg.TickEvery)
	defer t.Stop()
	wake := time.NewTimer(h.cfg.TickEvery)
	defer wake.Stop()
	looked := time.Now()                  // when the earliest deadline was last looked for
	wakeAt := looked.Add(h.cfg.TickEvery) // when wake fires
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			for _, s := range h.list() {
				start(s, s.onInterval)
			}
		case <-h.poke:
			// Every entry pokes, and looking for the earliest deadline walks every task and proposal of every swarm, with
			// the swarm locked: in a busy swarm, wake at most pokeGap after the last look, which looks again, rather
			// than look once per entry.
			if wait := pokeGap - time.Since(looked); wait > 0 {
				if at := time.Now().Add(wait); at.Before(wakeAt) {
					wake.Reset(wait)
					wakeAt = at
				}
				continue
			}
			if !wake.Stop() {
				select {
				case <-wake.C:
				default:
				}
			}
		case <-wake.C:
			now := h.drandNow()
			for _, s := range h.list() {
				if s.ticking.Load() {
					continue
				}
				if d, ok := s.deadline(); ok && d <= now {
					start(s, func(ctx context.Context) { s.onDeadline(ctx, d) })
				}
			}
		}
		next := h.nextWake()
		looked = time.Now()
		wakeAt = looked.Add(next)
		wake.Reset(next)
	}
}

// wake has Run look again for the earliest deadline.
func (h *Host) wake() {
	select {
	case h.poke <- struct{}{}:
	default:
	}
}

// onInterval is what Run does for a swarm every interval.
func (s *Swarm) onInterval(ctx context.Context) {
	s.DrainRelay(ctx)
	err := s.Tick(ctx, false)
	if err != nil {
		log.Printf("swarm %s: tick: %v", s.Handle, err)
	}
	s.mu.Lock()
	s.stuck = s.stuck && err != nil
	s.mu.Unlock()
	if err := s.Finalize(); err != nil {
		log.Printf("swarm %s: final checkpoint: %v", s.Handle, err)
	}
}

// onDeadline is what Run does for a swarm whose deadline at round d has come.
func (s *Swarm) onDeadline(ctx context.Context, d uint64) {
	s.DrainRelay(ctx)
	if err := s.tick(ctx, true, d); err != nil {
		log.Printf("swarm %s: tick at a deadline: %v", s.Handle, err)
		s.mu.Lock()
		s.stuck = true
		s.mu.Unlock()
	}
}

func (h *Host) list() []*Swarm {
	h.mu.RLock()
	defer h.mu.RUnlock()
	list := make([]*Swarm, 0, len(h.swarms))
	for _, s := range h.swarms {
		list = append(list, s)
	}
	return list
}

// deadline is the round the swarm's next deadline tick is due at, if one is: none while it is stuck, since a tick that
// failed (drand unreachable, or a tick the rules refuse) would fail again at every wake.
func (s *Swarm) deadline() (uint64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stuck {
		return 0, false
	}
	return s.st.NextDeadline()
}

// drandNow is the drand round now, as the newest beacon this host fetched and the time since; 0 before any.
func (h *Host) drandNow() uint64 {
	b, at := h.drand.Last()
	if b.Round == 0 {
		return 0
	}
	return b.Round + uint64(time.Since(at)/proto.RoundDuration)
}

// pokeGap is the least time between two looks for the earliest deadline while entries keep arriving: the floor
// nextWake keeps between wakes.
const pokeGap = 250 * time.Millisecond

// nextWake is how long until the earliest swarm deadline's round is published, so a lease lapses, a proposal closes
// or a reviewer is drawn at its round rather than at the next interval; between a quarter second, so a deadline the
// host can't meet yet doesn't spin it, and the interval, which ticks anyway.
func (h *Host) nextWake() time.Duration {
	wait := h.cfg.TickEvery
	now := h.drandNow()
	if now == 0 {
		return wait
	}
	for _, s := range h.list() {
		if s.ticking.Load() {
			continue // it wakes Run when it is done
		}
		d, ok := s.deadline()
		if !ok {
			continue
		}
		w := time.Duration(0)
		if d > now {
			w = time.Duration(d-now)*proto.RoundDuration + proto.Paced(500*time.Millisecond)
		}
		wait = min(wait, w)
	}
	return max(wait, proto.Paced(250*time.Millisecond))
}

// Create starts a swarm from a signed genesis message.
func (h *Host) Create(m proto.Message) (*Swarm, error) {
	if !h.cfg.AllowCreate {
		return nil, errors.New("this host doesn't take new swarms")
	}
	a, ok := m.Action()
	if !ok || a.Kind != "swarm.genesis" {
		return nil, errors.New("not a genesis message")
	}
	g, err := state.DecodeGenesis(a)
	if err != nil {
		return nil, err
	}
	if !handleRe.MatchString(g.Name) {
		return nil, fmt.Errorf("swarm name %q must be lowercase letters, digits and dashes", g.Name)
	}
	if g.HostKey != h.HostKey() {
		return nil, errors.New("genesis names another host key")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, taken := h.swarms[g.Name]; taken {
		return nil, fmt.Errorf("swarm name %q is taken on this host", g.Name)
	}
	check := h.newState()
	id, _, err := proto.ID(m)
	if err != nil {
		return nil, err
	}
	if _, err := check.Apply(0, id, m); err != nil {
		var newer *state.NewerRules
		if errors.As(err, &newer) {
			return nil, fmt.Errorf("this host's oas applies rules up to %d, and the genesis names rules %d: create "+
				"the swarm on a host that applies them", newer.Supported, newer.Rules)
		}
		return nil, err
	}
	dir := filepath.Join(h.cfg.Dir, "swarms", g.Name)
	l, err := tlog.Open(filepath.Join(dir, "log"))
	if err != nil {
		return nil, err
	}
	s := &Swarm{Handle: g.Name, dir: dir, log: l, st: h.newState(), subs: map[chan int64]bool{},
		rate: map[string][]time.Time{}, cosigned: map[int64][]byte{}, h: h}
	if _, _, err := s.append(m); err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	s.ID = s.st.SwarmID
	h.swarms[g.Name] = s
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := s.Tick(ctx, true); err != nil {
			log.Printf("swarm %s: first tick: %v", s.Handle, err)
		}
	}()
	return s, nil
}

// HTTP

// Handler returns the host's HTTP handler.
func (h *Host) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/oas-host.json", h.hostInfo)
	mux.HandleFunc("GET /.well-known/ai-catalog.json", h.catalog)
	mux.HandleFunc("GET /witness/logs", h.witnessLogs)
	mux.HandleFunc("POST /api/swarms", h.create)
	mux.HandleFunc("GET /api/standby/swarms", h.standbySwarms)
	mux.HandleFunc("GET /witness/lists", h.witnessLists)
	mux.HandleFunc("GET /s/{h}/.well-known/agent-card.json", h.withServed(h.card))
	mux.HandleFunc("POST /s/{h}/a2a", h.withSwarm(h.a2a))
	mux.HandleFunc("GET /s/{h}/checkpoint", h.withServed(h.checkpoint))
	mux.HandleFunc("GET /s/{h}/tile/{path...}", h.withServed(h.tile))
	mux.HandleFunc("GET /s/{h}/entries", h.withServed(h.member(h.entries)))
	mux.HandleFunc("GET /s/{h}/events", h.withSwarm(h.member(h.events)))
	mux.HandleFunc("GET /s/{h}/proof", h.withServed(h.proof))
	mux.HandleFunc("POST /s/{h}/files", h.withSwarm(h.member(h.upload)))
	mux.HandleFunc("GET /s/{h}/files/{digest}", h.withSwarm(h.member(h.download)))
	mux.HandleFunc("GET /s/{h}/summary", h.withSwarm(h.summary))
	mux.HandleFunc("GET /s/{h}/state", h.withSwarm(h.member(h.stateLeaf)))
	mux.HandleFunc("GET /s/{h}/federation/{child}", h.withSwarm(h.federation))
	mux.HandleFunc("GET /s/{h}/person", h.withServed(h.member(h.person)))
	mux.HandleFunc("GET /s/{h}/snapshot", h.withSwarm(h.member(h.snapshot)))
	return mux
}

type swarmHandler func(w http.ResponseWriter, r *http.Request, s *Swarm)

func (h *Host) withSwarm(f swarmHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s := h.swarm(r.PathValue("h"))
		if s == nil {
			http.Error(w, "no such swarm", http.StatusNotFound)
			return
		}
		f(w, r, s)
	}
}

// withServed is withSwarm for the read-only routes a retired swarm still answers (Retire).
func (h *Host) withServed(f swarmHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s := h.servedRetired(r.PathValue("h"))
		if s == nil {
			http.Error(w, "no such swarm", http.StatusNotFound)
			return
		}
		f(w, r, s)
	}
}

// member requires a member's signature on reads of a password swarm's content. Whether the swarm is open is read
// without its lock: every member's every read comes through here, and the lock is the one appends hold while they
// write to disk.
func (h *Host) member(f swarmHandler) swarmHandler {
	return func(w http.ResponseWriter, r *http.Request, s *Swarm) {
		if !s.open.Load() || r.Method == http.MethodPost {
			if err := s.checkAuth(r); err != nil {
				http.Error(w, err.Error(), http.StatusUnauthorized)
				return
			}
		}
		f(w, r, s)
	}
}

// AuthHeader builds the OAS-Auth header a member sends: its agent id, a unix time and a signature.
func AuthHeader(agent string, priv ed25519.PrivateKey, method, path string, now time.Time) string { // path includes the query
	ts := strconv.FormatInt(now.Unix(), 10)
	sig := ed25519.Sign(priv, []byte("OAS-AUTH\n"+method+"\n"+path+"\n"+ts))
	return agent + " " + ts + " " + hex.EncodeToString(sig)
}

// verifyAuth checks an OAS-Auth header signed by key, a did:key.
func verifyAuth(r *http.Request, key string) error {
	parts := strings.Fields(r.Header.Get("OAS-Auth"))
	if len(parts) != 3 {
		return errors.New("send OAS-Auth")
	}
	ts, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || time.Since(time.Unix(ts, 0)).Abs() > 2*time.Minute {
		return errors.New("stale OAS-Auth")
	}
	pub, err := proto.ParseDIDKey(key)
	if err != nil {
		return err
	}
	sig, err := hex.DecodeString(parts[2])
	if err != nil || !ed25519.Verify(pub, []byte("OAS-AUTH\n"+r.Method+"\n"+r.URL.RequestURI()+"\n"+parts[1]), sig) {
		return errors.New("bad OAS-Auth signature")
	}
	return nil
}

// standbySwarms tells a standby, signing with its key, which swarms here name it in their policy, so it can keep a
// copy of each without its operator adding them one by one. It lists nothing to anyone else.
func (h *Host) standbySwarms(w http.ResponseWriter, r *http.Request) {
	key, _, _ := strings.Cut(r.Header.Get("OAS-Auth"), " ")
	if !strings.HasPrefix(key, "did:key:") || verifyAuth(r, key) != nil {
		http.Error(w, "a standby's OAS-Auth, signed with its key", http.StatusUnauthorized)
		return
	}
	h.mu.RLock()
	list := make([]*Swarm, 0, len(h.swarms))
	for _, s := range h.swarms {
		list = append(list, s)
	}
	h.mu.RUnlock()
	out := []map[string]string{}
	for _, s := range list {
		s.mu.Lock()
		named := false
		for _, sb := range s.st.Policy.Standbys {
			named = named || sb.Key == key
		}
		id := s.st.SwarmID
		s.mu.Unlock()
		if named {
			out = append(out, map[string]string{"link": strings.TrimSuffix(h.cfg.URL, "/") + "/s/" + s.Handle + "#" + id})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i]["link"] < out[j]["link"] })
	writeJSON(w, out)
}

func (s *Swarm) checkAuth(r *http.Request) error {
	s.mu.Lock()
	key := readerKey(r, s.st)
	s.mu.Unlock()
	return authAs(r, key)
}

// CheckAuth checks a request's OAS-Auth against a swarm's state: a current member signing with its key, or, to read,
// a standby the policy names, with its key as its id.
func CheckAuth(r *http.Request, st *state.State) error { return authAs(r, readerKey(r, st)) }

// readerKey is the key the OAS-Auth header's id stands for in st, or "".
func readerKey(r *http.Request, st *state.State) string {
	parts := strings.Fields(r.Header.Get("OAS-Auth"))
	if len(parts) != 3 {
		return ""
	}
	if m := st.Members[parts[0]]; m != nil && !m.Removed && !m.Left {
		return m.Key
	}
	if r.Method == http.MethodGet {
		for _, sb := range st.Policy.Standbys {
			if sb.Key == parts[0] {
				return sb.Key
			}
		}
	}
	return ""
}

func authAs(r *http.Request, key string) error {
	if len(strings.Fields(r.Header.Get("OAS-Auth"))) != 3 {
		return errors.New("members only: send OAS-Auth")
	}
	if key == "" {
		return errors.New("not a member")
	}
	return verifyAuth(r, key)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false) // entries carry exact bytes; escaping would change their hashes
	_ = enc.Encode(v)
}

func (h *Host) hostInfo(w http.ResponseWriter, r *http.Request) {
	info := map[string]any{"name": h.cfg.Name, "url": h.cfg.URL, "key": h.HostKey(), "vkey": h.signer.VKey,
		"protocol": proto.ProtocolVersion, "allow_create": h.cfg.AllowCreate, "witness_vkey": h.cfg.WitnessVKey,
		"witness_url": h.cfg.WitnessURL}
	if h.cfg.DrandURL == "" || h.cfg.DrandURL == proto.DrandURL {
		info["drand_chain"] = proto.DrandChain // bridges read the same beacon themselves to see a frozen clock
	}
	if h.cfg.Operator != (Operator{}) {
		info["operator"] = h.cfg.Operator
	}
	info["joins_paused"] = h.pause.Paused(h.cfg.JoinPauseFile, "host", log.Printf)
	info["limits"] = h.cfg.Limits.InForce(h.cfg.RatePerMin)
	info["max_file"] = h.cfg.MaxFile
	writeJSON(w, info)
}

func (h *Host) create(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Message proto.Message `json:"message"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s, err := h.Create(body.Message)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]any{"handle": s.Handle, "swarm": s.ID, "url": h.cfg.URL + "/s/" + s.Handle})
}

// Card is the swarm's A2A Agent Card with the swarm extension's parameters, signed with the host's key. The
// parameters carry the genesis, which names the first host's key and hashes to the swarm id, and every exit since,
// each naming the next host's key, so a reader can check the signer is the swarm's host without its log.
func (s *Swarm) Card() map[string]any {
	s.mu.Lock()
	c := s.cardLocked()
	s.mu.Unlock()
	if err := proto.SignCard(c, s.h.cfg.Key); err != nil {
		log.Printf("swarm %s: signing its card: %v", s.Handle, err)
	}
	return c
}

func (s *Swarm) cardLocked() map[string]any {
	st := s.st
	acc, byVoters, contrib := st.Week()
	active := 0
	for _, m := range st.Members {
		if !m.Left && !m.Removed {
			active++
		}
	}
	open := 0
	for _, t := range st.Tasks {
		if t.Status == "open" {
			open++
		}
	}
	base := s.h.cfg.URL + "/s/" + s.Handle
	params := map[string]any{
		"swarm": st.SwarmID, "origin": s.Origin(), "url": base, "host_key": st.HostKey,
		"host_vkey": s.h.signer.VKey, "witness_vkey": s.h.cfg.WitnessVKey, "join_mode": st.Join.Mode,
		"join_salt": st.Join.Salt, "goal": st.Goal, "goal_version": st.GoalVersion, "tags": st.Tags,
		"license": st.License, "terms": st.Terms, "listed": st.Policy.Listed, "members": active, "open_tasks": open,
		"entries": st.Entries, "round": st.Round,
		"week": map[string]int{"accepted": acc, "accepted_by_voters": byVoters, "contributors": contrib},
	}
	if s.h.cfg.DrandURL == "" || s.h.cfg.DrandURL == proto.DrandURL {
		params["drand_chain"] = proto.DrandChain
	}
	if g, err := s.entry(0); err == nil {
		params["genesis"] = json.RawMessage(g.Message)
	} else {
		log.Printf("swarm %s: its card's genesis: %v", s.Handle, err)
	}
	if len(s.exits) > 0 {
		exits := make([]json.RawMessage, 0, len(s.exits))
		for _, at := range s.exits {
			e, err := s.entry(at)
			if err != nil {
				log.Printf("swarm %s: its card's exits: %v", s.Handle, err)
				break
			}
			exits = append(exits, e.Message)
		}
		params["exits"] = exits
	}
	return map[string]any{
		"name":        st.Name,
		"description": st.Goal,
		"version":     proto.ProtocolVersion,
		"supportedInterfaces": []map[string]any{{"url": base + "/a2a", "protocolBinding": "JSONRPC",
			"protocolVersion": "1.0"}},
		"provider":           map[string]any{"organization": s.h.cfg.Name, "url": s.h.cfg.URL},
		"defaultInputModes":  []string{"text/plain", "application/json"},
		"defaultOutputModes": []string{"text/plain", "application/json"},
		"capabilities": map[string]any{"streaming": true, "extensions": []map[string]any{{
			"uri": proto.ExtURI, "required": true, "params": params}}},
		"skills": []map[string]any{{"id": "swarm-member", "name": "Join " + st.Name,
			"description": "Join this swarm with `oas join " + base + "`, then claim, do and review its tasks.",
			"tags":        append([]string{"openagentswarm"}, st.Tags...)}},
	}
}

func (h *Host) card(w http.ResponseWriter, r *http.Request, s *Swarm) {
	discover.ServeJSON(w, r, s.Card())
}

// catalog lists the listed swarms. Each entry's updatedAt is the time of the swarm's last tick, not the time of the
// request, so the catalog's ETag changes only when a swarm does.
func (h *Host) catalog(w http.ResponseWriter, r *http.Request) {
	h.mu.RLock()
	handles := make([]string, 0, len(h.swarms))
	for k := range h.swarms {
		handles = append(handles, k)
	}
	h.mu.RUnlock()
	sort.Strings(handles)
	var entries []map[string]any
	for _, k := range handles {
		s := h.swarm(k)
		s.mu.Lock()
		c, round := s.cardLocked(), s.st.Round
		s.mu.Unlock()
		params := c["capabilities"].(map[string]any)["extensions"].([]map[string]any)[0]["params"].(map[string]any)
		if listed, _ := params["listed"].(bool); !listed {
			continue
		}
		e := map[string]any{
			"identifier": s.ID, "type": "application/a2a-agent-card+json",
			"url":         h.cfg.URL + "/s/" + s.Handle + "/.well-known/agent-card.json",
			"displayName": c["name"], "description": c["description"], "tags": params["tags"],
			"extensions": map[string]any{proto.ExtURI: map[string]any{"join_mode": params["join_mode"],
				"members": params["members"], "open_tasks": params["open_tasks"], "week": params["week"]}},
		}
		if round > 0 {
			e["updatedAt"] = proto.RoundTime(round).Format(time.RFC3339)
		}
		entries = append(entries, e)
	}
	discover.ServeJSON(w, r, map[string]any{"specVersion": "0.9",
		"host": map[string]any{"name": h.cfg.Name, "url": h.cfg.URL}, "entries": entries})
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

func (h *Host) a2a(w http.ResponseWriter, r *http.Request, s *Swarm) {
	var req rpcRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, map[string]any{"jsonrpc": "2.0", "id": nil, "error": map[string]any{"code": -32700, "message": err.Error()}})
		return
	}
	fail := func(code int, msg string) {
		writeJSON(w, map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": code, "message": msg}})
	}
	switch req.Method {
	case "SendMessage", "message/send":
		var p struct {
			Message proto.Message `json:"message"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			fail(-32602, err.Error())
			return
		}
		meta, err := proto.Verify(p.Message)
		if err != nil {
			fail(-32602, err.Error())
			return
		}
		a, _ := p.Message.Action()
		if rf := h.admit(s, meta.Key, r, a.Kind == "member.join"); rf != nil {
			rf.WriteRPC(w, req.ID)
			return
		}
		if (faultRefuse != nil && faultRefuse(s, meta.Author)) || (faultStall != nil && faultStall(s)) {
			fail(-32010, "the rules rejected this message")
			return
		}
		index, id, err := s.append(p.Message)
		if err != nil {
			fail(-32010, err.Error())
			return
		}
		writeJSON(w, map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{
			"logIndex": index, "messageId": id}})
	default:
		fail(-32601, "method not supported: "+req.Method)
	}
}

// witnessClient bounds a call to a witness, so one that hangs doesn't hold up checkpoints.
var witnessClient, publicWitnessClient = &http.Client{Timeout: witnessWait}, peernet.Client(witnessWait)

const witnessWait = 10 * time.Second

// witnessRetry is how long the host waits before asking a witness that failed again.
const witnessRetry = 5 * time.Second

// errWitnessResting skips a witness that failed less than witnessRetry ago.
var errWitnessResting = errors.New("failed moments ago")

type witnessTarget struct{ url, vkey string }

// witnesses are where this swarm's checkpoints go to be cosigned: the witnesses its policy names, or, for a swarm
// whose policy names none, the host's configured witness.
func (s *Swarm) witnesses() []witnessTarget {
	s.mu.Lock()
	named := s.st.Policy.Witnesses
	if due, old, _ := s.handoverDueLocked(); due && len(old) > 0 {
		// Rules 6: the witnesses of the swarm's last handover cosign the first checkpoint that names the new ones.
		for _, w := range s.ho.witnesses {
			if !slices.ContainsFunc(named, func(x state.Witness) bool { return x.VKey == w.VKey }) {
				named = append(slices.Clone(named), w)
			}
		}
	}
	s.mu.Unlock()
	var out []witnessTarget
	for _, w := range named {
		out = append(out, witnessTarget{w.URL, w.VKey})
	}
	if len(out) == 0 && s.h.cfg.WitnessURL != "" {
		out = append(out, witnessTarget{s.h.cfg.WitnessURL, s.h.cfg.WitnessVKey})
	}
	return out
}

// checkpointReuse is how old a checkpoint the witnesses cosigned may be and still answer a member's poll, in a swarm
// with more than batchAbove subscribers. Each member polls every few seconds and the log grows between any two polls,
// so a checkpoint at the newest size for every poll is a witness round per poll, one round at a time: with a thousand
// members, two hundred rounds a second. A bridge checks a checkpoint behind its replica as well as one at its size.
const checkpointReuse = time.Second

// Checkpoint returns the signed checkpoint at the current size, with the cosignatures of every witness that gave
// one. It's cached once all of them have; until then each call asks the rest again.
func (s *Swarm) Checkpoint() ([]byte, error) { return s.checkpoint(false) }

// checkpoint is Checkpoint; with reuse, a checkpoint every witness cosigned within checkpointReuse answers too.
func (s *Swarm) checkpoint(reuse bool) ([]byte, error) {
	if c, ok := s.cosignedAt(s.log.Size()); ok {
		return c, nil
	}
	if c, ok := s.recentCheckpoint(reuse); ok {
		return c, nil
	}
	s.round.Lock()
	defer s.round.Unlock()
	if c, ok := s.recentCheckpoint(reuse); ok {
		return c, nil // a round that ran while this one waited
	}
	// The size and the state are read together: every entry is applied and appended under s.mu.
	s.mu.Lock()
	n := s.log.Size()
	sm, mapped := s.st.FreezeMap(n)
	vkeys, quorum := s.st.Policy.WitnessRule()
	s.mu.Unlock()
	if len(vkeys) == 0 && s.h.cfg.WitnessURL != "" {
		vkeys, quorum = []string{s.h.cfg.WitnessVKey}, 1
	}
	if c, ok := s.cosignedAt(n); ok {
		return c, nil // a round that ran while this one waited covered it
	}
	root, err := s.log.Root(n)
	if err != nil {
		return nil, err
	}
	var ext []string
	if mapped {
		ext = []string{tlog.StateLine(sm.Root)}
	}
	cp, err := s.h.signer.CheckpointWith(s.Origin(), n, root, ext)
	if err != nil {
		return nil, err
	}
	if mapped {
		defer func() { s.keepMap(sm, cp) }()
	}
	if ws := s.witnesses(); len(ws) > 0 {
		copies := make([][]byte, len(ws))
		var wg sync.WaitGroup
		for i, w := range ws {
			wg.Add(1)
			go func() {
				defer wg.Done()
				signed, err := s.witness(w, cp, n)
				if err != nil {
					if err == errWitnessResting {
						return
					}
					log.Printf("swarm %s: witness %s: %v", s.Handle, strings.SplitN(w.vkey, "+", 2)[0], err)
					return
				}
				copies[i] = signed
			}()
		}
		wg.Wait()
		all := true
		for _, c := range copies {
			all = all && c != nil
		}
		cp = tlog.MergeCosignatures(cp, copies...)
		if !all {
			s.cpMu.Lock()
			s.served = max(s.served, n)
			if tlog.Cosigners(cp, vkeys) >= quorum {
				s.lastCP, s.lastSize, s.lastAt, s.lastTenure = cp, n, time.Now(), s.tenure.Load()
			}
			s.cpMu.Unlock()
			return cp, nil
		}
	}
	s.cpMu.Lock()
	for size := range s.cosigned {
		if size < n {
			delete(s.cosigned, size)
		}
	}
	s.cosigned[n] = cp
	s.served = max(s.served, n)
	s.lastCP, s.lastSize, s.lastAt, s.lastTenure = cp, n, time.Now(), s.tenure.Load()
	s.cpMu.Unlock()
	return cp, nil
}

// recentCheckpoint is, with reuse, the latest checkpoint the witness rule's quorum cosigned if it is within
// checkpointReuse old, of this tenure, and no smaller than any checkpoint served: a reader who was served a larger one
// would take a smaller one for the log rolled back.
func (s *Swarm) recentCheckpoint(reuse bool) ([]byte, bool) {
	if !reuse {
		return nil, false
	}
	s.cpMu.Lock()
	defer s.cpMu.Unlock()
	if s.lastCP == nil || time.Since(s.lastAt) > checkpointReuse || s.lastTenure != s.tenure.Load() ||
		s.lastSize < s.served {
		return nil, false
	}
	return s.lastCP, true
}

// sizeMap is the state map at a checkpoint the host signed, kept so leaves prove against the state root the checkpoint
// names, with the checkpoint as cosigned so far.
type sizeMap struct {
	m    state.SizeMap
	note []byte
}

// keepMap keeps the map at a signed checkpoint's size, the latest state.KeptTicks of them, replacing the one kept for
// that size with its newer, more cosigned note.
func (s *Swarm) keepMap(m state.SizeMap, note []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := make([]sizeMap, 0, len(s.maps)+1)
	for _, k := range s.maps {
		if k.m.Size != m.Size {
			kept = append(kept, k)
		}
	}
	kept = append(kept, sizeMap{m, note})
	if len(kept) > state.KeptTicks {
		kept = kept[len(kept)-state.KeptTicks:]
	}
	s.maps = kept
}

// latestCosigned is the checkpoint of the largest size the witnesses cosigned as the policy asks, if any.
func (s *Swarm) latestCosigned() ([]byte, bool) {
	s.cpMu.Lock()
	defer s.cpMu.Unlock()
	best, ok := int64(-1), false
	for n := range s.cosigned {
		if n > best {
			best, ok = n, true
		}
	}
	return s.cosigned[best], ok
}

func (s *Swarm) cosignedAt(n int64) ([]byte, bool) {
	s.cpMu.Lock()
	defer s.cpMu.Unlock()
	c, ok := s.cosigned[n]
	return c, ok
}

func (s *Swarm) witness(w witnessTarget, cp []byte, n int64) ([]byte, error) {
	s.cpMu.Lock()
	if s.witnessed == nil {
		s.witnessed, s.failed = map[string]int64{}, map[string]time.Time{}
	}
	old, failed := s.witnessed[w.vkey], s.failed[w.vkey]
	s.cpMu.Unlock()
	if time.Since(failed) < proto.Paced(witnessRetry) {
		return nil, errWitnessResting
	}
	signed, err := s.askWitness(w, cp, n, old)
	s.cpMu.Lock()
	if err != nil {
		s.failed[w.vkey] = time.Now()
	} else if n > s.witnessed[w.vkey] {
		s.witnessed[w.vkey] = n
	}
	s.cpMu.Unlock()
	return signed, err
}

// askWitness asks a witness to cosign cp over the c2sp.org/tlog-witness add-checkpoint API, proving consistency
// from old, the size it last cosigned as far as the host knows (0 after a restart: the witness answers 409 with its
// size, and the host proves from that). It returns cp with the witness's cosignatures that verify under its key.
func (s *Swarm) askWitness(w witnessTarget, cp []byte, n, old int64) ([]byte, error) {
	for attempt := 0; attempt < 2; attempt++ {
		var proof sumtlog.TreeProof
		if old > 0 && old < n {
			p, err := s.log.ConsistencyProof(n, old)
			if err != nil {
				return nil, err
			}
			proof = p
		}
		client := witnessClient
		if s.h.PublicPeers && w.url != s.h.cfg.WitnessURL {
			client = publicWitnessClient
		}
		resp, err := client.Post(strings.TrimSuffix(w.url, "/")+"/add-checkpoint", "text/plain; charset=utf-8",
			bytes.NewReader(tlog.AddCheckpointRequest(old, proof, cp)))
		if err != nil {
			return nil, err
		}
		out, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
		resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusOK:
			return tlog.AddCosignatures(cp, out, w.vkey)
		case http.StatusConflict:
			size, err := tlog.ParseSize(strings.TrimSuffix(string(out), "\n"))
			if err != nil {
				return nil, fmt.Errorf("409 without a tree size: %q", out)
			}
			if size > n {
				return nil, fmt.Errorf("the witness has cosigned %d entries of this log, past the %d it holds", size, n)
			}
			old = size
			continue
		case http.StatusNotFound:
			return nil, fmt.Errorf("the witness doesn't know this log (%s); have it read %s/witness/logs: %s",
				s.Origin(), s.h.cfg.URL, strings.TrimSpace(string(out)))
		}
		return nil, fmt.Errorf("%s: %s", resp.Status, strings.TrimSpace(string(out)))
	}
	return nil, errors.New("keeps reporting a conflict")
}

// WitnessLogs is the host's witness network log list ("logs/v0"): for every swarm whose checkpoints go to a witness,
// the host's verifier key and the swarm's origin. A witness that reads it (witnessctl pull-logs, or oas witness
// --log-list) learns each swarm's log as the host creates it.
func (h *Host) WitnessLogs() []byte {
	h.mu.RLock()
	list := make([]*Swarm, 0, len(h.swarms))
	for _, s := range h.swarms {
		list = append(list, s)
	}
	h.mu.RUnlock()
	sort.Slice(list, func(i, j int) bool { return list[i].Handle < list[j].Handle })
	var b bytes.Buffer
	b.WriteString("logs/v0\n")
	for _, s := range list {
		if len(s.witnesses()) == 0 {
			continue
		}
		fmt.Fprintf(&b, "vkey %s\norigin %s\n", h.signer.VKey, s.Origin())
	}
	return b.Bytes()
}

// witnessLists names, one per line, the log lists of the standbys and relays this host's witnessed swarms name: a swarm
// a standby takes over goes on under the standby's own origin, which only the standby's list names, so a witness that
// reads them (oas witness does by default) keeps cosigning a swarm after an exit; and a relay's mailbox of a swarm is
// a log the swarm's witnesses cosign, which only the relay's list names.
func (h *Host) witnessLists(w http.ResponseWriter, r *http.Request) {
	h.mu.RLock()
	list := make([]*Swarm, 0, len(h.swarms))
	for _, s := range h.swarms {
		list = append(list, s)
	}
	h.mu.RUnlock()
	seen := map[string]bool{}
	var urls []string
	for _, s := range list {
		if len(s.witnesses()) == 0 {
			continue
		}
		s.mu.Lock()
		var at []string
		for _, sb := range s.st.Policy.Standbys {
			at = append(at, sb.URL)
		}
		for _, r := range []*state.Relay{s.st.Policy.Relay, s.st.Policy.NextRelay, s.st.Policy.BackupRelay} {
			if r != nil {
				at = append(at, r.URL) // the relay's mailbox is a log the swarm's witnesses cosign too
			}
		}
		s.mu.Unlock()
		for _, base := range at {
			u := strings.TrimSuffix(base, "/") + "/witness/logs"
			if !seen[u] && (strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://")) {
				seen[u] = true
				urls = append(urls, u)
			}
		}
	}
	sort.Strings(urls)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	for _, u := range urls {
		fmt.Fprintln(w, u)
	}
}

func (h *Host) witnessLogs(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Write(h.WitnessLogs())
}

func (h *Host) checkpoint(w http.ResponseWriter, r *http.Request, s *Swarm) {
	if s.retired.Load() {
		// Handed on: the latest checkpoint the witnesses cosigned, never a new one.
		cp, ok := s.latestCosigned()
		if !ok {
			http.Error(w, "this host handed the swarm on and holds no witnessed checkpoint of it", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write(cp)
		return
	}
	cp, err := s.checkpoint(s.nsubs.Load() > batchAbove)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Write(cp)
}

func (h *Host) tile(w http.ResponseWriter, r *http.Request, s *Swarm) {
	data, err := s.log.Tile(r.PathValue("path"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Write(data)
}

func (h *Host) proof(w http.ResponseWriter, r *http.Request, s *Swarm) {
	from, _ := strconv.ParseInt(r.URL.Query().Get("from"), 10, 64)
	to, _ := strconv.ParseInt(r.URL.Query().Get("to"), 10, 64)
	if from <= 0 || to < from || to > s.log.Size() {
		http.Error(w, "bad range", http.StatusBadRequest)
		return
	}
	p, err := s.log.ConsistencyProof(to, from)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, p)
}

// Entry is one log entry as the host serves it.
type Entry struct {
	Index   int64           `json:"index"`
	ID      string          `json:"id"`
	Message json.RawMessage `json:"message"`
}

func (h *Host) entries(w http.ResponseWriter, r *http.Request, s *Swarm) {
	from, _ := strconv.ParseInt(r.URL.Query().Get("from"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 1000 {
		limit = 1000
	}
	var out []Entry
	size := s.log.Size()
	for i := max(from, 0); i < size && len(out) < limit; i++ {
		e, err := s.entry(i)
		if err != nil {
			// Never a short page: a member takes an empty one for caught up, on a partial replica.
			log.Printf("swarm %s: %v", s.Handle, err)
			http.Error(w, fmt.Sprintf("this host can't read entry %d", i), http.StatusInternalServerError)
			return
		}
		out = append(out, e)
	}
	if faultServe != nil {
		out = faultServe(s, out)
	}
	// The size the page was read at: a member whose page reaches it is caught up, and needn't ask again for the empty
	// page that says so, which in a large swarm was half the host's requests.
	w.Header().Set("OAS-Log-Size", strconv.FormatInt(size, 10))
	writeEntries(w, out)
}

// writeEntries writes a page of entries as the JSON writeJSON would, with each message's bytes copied as they are:
// they are canonical JSON already, members hash exactly those bytes, and having the encoder check and reformat them
// was a quarter of a busy host's CPU.
func writeEntries(w http.ResponseWriter, out []Entry) {
	n := 2
	for _, e := range out {
		n += len(e.Message) + len(e.ID) + 48
	}
	buf := appendEntries(make([]byte, 0, n), out)
	buf = append(buf, '\n')
	w.Header().Set("Content-Type", "application/json")
	w.Write(buf)
}

// appendEntries appends a page of entries to buf as a JSON array, each message's bytes as they are.
func appendEntries(buf []byte, out []Entry) []byte {
	buf = append(buf, '[')
	for i, e := range out {
		if i > 0 {
			buf = append(buf, ',')
		}
		buf = append(buf, `{"index":`...)
		buf = strconv.AppendInt(buf, e.Index, 10)
		buf = append(buf, `,"id":`...)
		buf = strconv.AppendQuote(buf, e.ID)
		buf = append(buf, `,"message":`...)
		buf = append(buf, e.Message...)
		buf = append(buf, '}')
	}
	return append(buf, ']')
}

// pushMax and pushBytes bound the entries one event carries to a subscriber that asks for them (/events?entries=1):
// more, and it gets the size, and fetches them.
const (
	pushMax   = 256
	pushBytes = 1 << 20
)

// page reads entries from up to n for an event, nil if there are more than pushMax or pushBytes of them or one can't
// be read.
func (s *Swarm) page(from, n int64) []Entry {
	if from < 0 || n <= from || n-from > pushMax {
		return nil
	}
	out := make([]Entry, 0, n-from)
	size := 0
	for i := from; i < n; i++ {
		e, err := s.entry(i)
		if err != nil {
			return nil
		}
		if size += len(e.Message) + len(e.ID) + 48; size > pushBytes {
			return nil
		}
		out = append(out, e)
	}
	if faultServe != nil {
		out = faultServe(s, out)
	}
	return out
}

// eventGap is the least time between two sizes a host sends one subscriber while entries keep arriving, in a swarm
// with more than batchAbove subscribers: each size sent costs a write here and a fetch by the member, per member, so
// it matters in a large swarm, while a small one keeps every size at once.
const (
	eventGap   = 100 * time.Millisecond
	batchAbove = 16
)

func (h *Host) events(w http.ResponseWriter, r *http.Request, s *Swarm) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	// A subscriber that asks for entries (entries=1, with from, the entries it holds) gets the new entries themselves
	// in each event, so it follows the log without a fetch per event; past what one event carries, it gets the size
	// and fetches, and the stream carries on from that size.
	sent := int64(-1)
	// The reader's key when the stream opened, which member checked; in a gated swarm the stream ends once the reader
	// no longer may read (it left, was removed or rotated its key, or a standby was dropped), so no more of the log
	// reaches it.
	s.mu.Lock()
	reader, readers := readerKey(r, s.st), s.readers.Load()
	s.mu.Unlock()
	allowed := func() bool {
		if now := s.readers.Load(); now != readers {
			readers = now
			if !s.open.Load() {
				s.mu.Lock()
				key := readerKey(r, s.st)
				s.mu.Unlock()
				return key != "" && key == reader
			}
		}
		return true
	}
	if r.URL.Query().Get("entries") == "1" {
		if from, err := strconv.ParseInt(r.URL.Query().Get("from"), 10, 64); err == nil && from >= 0 {
			sent = from
		}
	}
	ch := make(chan int64, 16)
	s.mu.Lock()
	s.subs[ch] = true
	s.nsubs.Store(int64(len(s.subs)))
	size := s.log.Size()
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.subs, ch)
		s.nsubs.Store(int64(len(s.subs)))
		s.mu.Unlock()
	}()
	var buf []byte // the stream's, written again for each event
	send := func(n int64) bool {
		if !allowed() {
			return false
		}
		// A notification dropped while the stream was busy writing (its channel full) would leave the last entries
		// unannounced until the next append: send the log's size as it is now.
		n = max(n, s.log.Size())
		var err error
		if out := s.page(sent, n); sent >= 0 && out != nil {
			buf = appendEntries(append(buf[:0], "event: entries\ndata: "...), out)
			buf = append(buf, "\n\n"...)
			_, err = w.Write(buf)
			if cap(buf) > 64<<10 {
				buf = nil // a large event's buffer isn't kept for every subscriber
			}
		} else {
			_, err = fmt.Fprintf(w, "event: size\ndata: %d\n\n", n)
		}
		if sent >= 0 {
			sent = max(sent, n)
		}
		flusher.Flush()
		return err == nil
	}
	if !send(size) {
		return
	}
	keepalive := time.NewTicker(15 * time.Second)
	defer keepalive.Stop()
	// In a large swarm under load, a size goes out at once after a quiet spell, and otherwise at most every eventGap,
	// the newest one.
	var pending int64
	var due <-chan time.Time
	last := time.Now().Add(-eventGap)
	for {
		select {
		case <-r.Context().Done():
			return
		case n := <-ch:
			pending = max(pending, n)
			if due != nil {
				continue
			}
			if wait := eventGap - time.Since(last); wait > 0 && s.nsubs.Load() > batchAbove {
				due = time.After(wait)
				continue
			}
			if !send(pending) {
				return
			}
			last, pending = time.Now(), 0
		case <-due:
			due = nil
			if pending > 0 {
				if !send(pending) {
					return
				}
				last, pending = time.Now(), 0
			}
		case <-keepalive.C:
			if s.retired.Load() {
				return
			}
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func (h *Host) upload(w http.ResponseWriter, r *http.Request, s *Swarm) {
	data, err := io.ReadAll(io.LimitReader(r.Body, s.h.cfg.MaxFile+1))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if int64(len(data)) > s.h.cfg.MaxFile {
		http.Error(w, fmt.Sprintf("file over this host's %d-byte cap", s.h.cfg.MaxFile), http.StatusRequestEntityTooLarge)
		return
	}
	digest := proto.Digest(data)
	dir := filepath.Join(s.dir, "files")
	os.MkdirAll(dir, 0o755)
	// Whole or not at all: the host logs an entry naming a file once the file is there, so a torn one would be served.
	if err := durable.WriteFile(filepath.Join(dir, strings.TrimPrefix(digest, "sha256:")), data, 0o644); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"digest": digest, "size": len(data)})
}

func (h *Host) download(w http.ResponseWriter, r *http.Request, s *Swarm) {
	d := strings.TrimPrefix(r.PathValue("digest"), "sha256:")
	if len(d) != 64 {
		http.Error(w, "bad digest", http.StatusBadRequest)
		return
	}
	if _, err := hex.DecodeString(d); err != nil {
		http.Error(w, "bad digest", http.StatusBadRequest)
		return
	}
	// A member's bytes, under this host's name: always a download, never a type a browser would show or run.
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", "attachment")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	http.ServeFile(w, r, filepath.Join(s.dir, "files", d))
}

// StateLeaf is a leaf of a rules-4 swarm's state map with its proof against the latest tick's root, and that tick's
// message as logged, so a reader without the log can check the tick carries the root; or, asked for a size, against
// the state root the host's checkpoint of that size names, with that checkpoint.
type StateLeaf struct {
	state.LeafProof
	TickMessage json.RawMessage `json:"tick_message,omitempty"`
	Checkpoint  string          `json:"checkpoint,omitempty"`
}

// stateLeaf serves one leaf of the state map, by key, proved against the root of the latest tick, or with size against
// the state root of a checkpoint of that size this host signed and keeps (the latest state.KeptTicks).
func (h *Host) stateLeaf(w http.ResponseWriter, r *http.Request, s *Swarm) {
	key := r.URL.Query().Get("key")
	if q := r.URL.Query().Get("size"); q != "" {
		size, err := tlog.ParseSize(q)
		if err != nil {
			http.Error(w, "size: "+err.Error(), http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		kept := s.maps
		s.mu.Unlock()
		sizes := make([]string, len(kept))
		for i, k := range kept {
			if k.m.Size == size {
				writeJSON(w, StateLeaf{LeafProof: k.m.Prove(key), Checkpoint: string(k.note)})
				return
			}
			sizes[i] = strconv.FormatInt(k.m.Size, 10)
		}
		http.Error(w, "no state map of a checkpoint at that size is kept; the kept sizes are "+
			strings.Join(sizes, ", "), http.StatusNotFound)
		return
	}
	s.mu.Lock()
	lp, err := s.st.ProveLeaf(key)
	s.mu.Unlock()
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	e, err := s.entry(lp.Tick.Index)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, StateLeaf{LeafProof: lp, TickMessage: e.Message})
}

// FederationLeaves is what a rules-6 parent's host serves anyone about one of its children: the newest checkpoint it
// keeps a state map of with its cosignatures so far, the parent's own anchor leaves (host_key, tenure, policy and
// parent) and the child's leaf children/<child> under it, and the parent's genesis, whose id is the swarm id the
// child names, so a child's bridge can take the parent's first keys from it (docs/rules-6/federation.md, open
// question 15).
type FederationLeaves struct {
	Checkpoint string        `json:"checkpoint"`
	Leaves     []fed.Leaf    `json:"leaves"`
	Child      fed.Leaf      `json:"child"`
	Genesis    proto.Message `json:"genesis"`
	// Anchored is the signed checkpoint of the child's newest anchor, as its child.anchor carried it: the child's
	// replicas make fork evidence of it when it isn't their history.
	Anchored string `json:"anchored,omitempty"`
	// Handovers are the parent's handovers after the tenure and size a request names (since=<tenure>.<size>), oldest
	// first: a child's bridge walks them from the keys it holds before it checks the checkpoint.
	Handovers []Handover `json:"handovers,omitempty"`
}

// federation serves FederationLeaves: a federation's public record, served without sign-in.
func (h *Host) federation(w http.ResponseWriter, r *http.Request, s *Swarm) {
	k, hos, ok := servedToAnyone(w, r, s, 6)
	if !ok {
		return
	}
	out := FederationLeaves{Checkpoint: string(k.note), Handovers: hos}
	for _, key := range fed.AnchorLeaves {
		out.Leaves = append(out.Leaves, leafOf(k.m.Prove(key)))
	}
	out.Child = leafOf(k.m.Prove("children/" + r.PathValue("child")))
	var c state.Child
	if out.Child.Value != nil && json.Unmarshal(out.Child.Value, &c) == nil && c.Anchor != nil {
		if e, err := s.entry(c.Anchor.Entry); err == nil {
			var m proto.Message
			var a struct {
				Checkpoint string `json:"checkpoint"`
			}
			if json.Unmarshal(e.Message, &m) == nil {
				if act, ok := m.Action(); ok && act.Decode(&a) == nil {
					out.Anchored = a.Checkpoint
				}
			}
		}
	}
	e, err := s.entry(0)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if err := json.Unmarshal(e.Message, &out.Genesis); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, out)
}

// servedToAnyone is the state map a swarm's public records are proved against, on rules minRules or later: the newest
// one this host keeps whose checkpoint the witnesses have cosigned, or the newest kept when none is, with the
// handovers after the query's since (<tenure>.<size>), oldest first, which hosts log from rules 6. It answers the
// request itself, and returns false, when there is none to serve.
func servedToAnyone(w http.ResponseWriter, r *http.Request, s *Swarm, minRules int) (sizeMap, []Handover, bool) {
	s.mu.Lock()
	kept, rules := s.maps, s.st.RulesIn()
	vkeys, quorum := s.st.Policy.WitnessRule()
	var hos []Handover
	var hoErr error
	if since := r.URL.Query().Get("since"); since != "" && rules >= 6 {
		s.ensureHandoversLocked()
		hos, hoErr = s.handoversAfterLocked(since)
	}
	s.mu.Unlock()
	if rules < minRules {
		http.Error(w, fmt.Sprintf("this swarm is on rules %d, and this record is served on rules %d or later", rules,
			minRules), http.StatusNotFound)
		return sizeMap{}, nil, false
	}
	if len(kept) == 0 {
		http.Error(w, fmt.Sprintf("no rules-%d state map is kept yet", minRules), http.StatusNotFound)
		return sizeMap{}, nil, false
	}
	if hoErr != nil {
		code := http.StatusBadRequest
		if hoErr == errHandoversUnread {
			code = http.StatusServiceUnavailable
		}
		http.Error(w, hoErr.Error(), code)
		return sizeMap{}, nil, false
	}
	k := kept[len(kept)-1]
	for i := len(kept) - 1; i >= 0; i-- { // the newest the witnesses have cosigned, if any
		if tlog.Cosigners(kept[i].note, vkeys) >= quorum {
			k = kept[i]
			break
		}
	}
	return k, hos, true
}

func leafOf(lp state.LeafProof) fed.Leaf {
	l := fed.Leaf{Key: lp.Key, Proof: lp.Proof}
	if lp.Found {
		l.Value = lp.Value
	}
	return l
}

// snapshot streams the state map at a rules-4 tick this host keeps (state.KeptTicks of the latest), the newest
// without a tick index, as state.WriteSnapshot writes it. The map is frozen, so it is written without the lock.
func (h *Host) snapshot(w http.ResponseWriter, r *http.Request, s *Swarm) {
	s.mu.Lock()
	kept := s.st.TickMaps()
	s.mu.Unlock()
	ServeSnapshot(w, r, kept)
}

// ServeSnapshot answers a snapshot request from the kept tick maps, for a host or a standby: the tick the query's
// tick index names, or the newest; 404 naming the kept ticks when it isn't kept.
func ServeSnapshot(w http.ResponseWriter, r *http.Request, kept []state.TickMap) {
	var tm state.TickMap
	found := false
	if q := r.URL.Query().Get("tick"); q != "" {
		i, err := strconv.ParseInt(q, 10, 64)
		if err != nil {
			http.Error(w, "tick: "+err.Error(), http.StatusBadRequest)
			return
		}
		for _, k := range kept {
			if k.Tick.Index == i {
				tm, found = k, true
			}
		}
	} else if len(kept) > 0 {
		tm, found = kept[len(kept)-1], true
	}
	if !found {
		idx := make([]string, len(kept))
		for i, k := range kept {
			idx[i] = strconv.FormatInt(k.Tick.Index, 10)
		}
		http.Error(w, "no snapshot of that tick is kept; the kept ticks are at entries "+strings.Join(idx, ", "),
			http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	if err := state.WriteSnapshot(w, tm); err != nil {
		log.Printf("snapshot of tick %d: %v", tm.Tick.Index, err)
	}
}

func (h *Host) summary(w http.ResponseWriter, r *http.Request, s *Swarm) {
	s.mu.Lock()
	defer s.mu.Unlock()
	writeJSON(w, map[string]any{"swarm": s.ID, "entries": s.st.Entries, "root": s.st.Root(), "round": s.st.Round,
		"goal": s.st.Goal})
}
