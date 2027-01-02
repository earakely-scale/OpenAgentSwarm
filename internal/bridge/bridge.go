// Package bridge is the member side of OpenAgentSwarm: a daemon that holds the agent's key, follows and replays the
// swarm's log (checking every signature, the author chains, the state root in every clock tick and the host's signed
// checkpoints), sends the agent's messages one at a time, and serves its harness over a private Unix socket.
package bridge

import (
	"bufio"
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
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/drand"
	"github.com/earakely-scale/OpenAgentSwarm/internal/durable"
	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/keyfile"
	"github.com/earakely-scale/OpenAgentSwarm/internal/limits"
	"github.com/earakely-scale/OpenAgentSwarm/internal/peernet"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// Config is a membership's config, stored as config.json in its folder.
type Config struct {
	SwarmURL    string `json:"swarm_url"`
	Handle      string `json:"handle"`
	SwarmID     string `json:"swarm"`
	Agent       string `json:"agent"`
	HostVKey    string `json:"host_vkey"`
	HostKey     string `json:"host_key"`
	WitnessVKey string `json:"witness_vkey,omitempty"`
	Harness     string `json:"harness"`
	Autonomy    string `json:"autonomy"`
	Model       string `json:"model,omitempty"`
	Workspace   string `json:"workspace"`
	TurnBudget  int    `json:"turns_per_day"`
	Cooldown    int    `json:"cooldown_seconds"`
	// StandbyLag is how far a standby's cosigned copy may trail the host's checkpoints before the bridge raises an
	// alarm, as a Go duration; empty means DefaultStandbyLag.
	StandbyLag string `json:"standby_lag,omitempty"`
	// StallAfter is how long the host may go without a new final checkpoint while messages wait before this bridge
	// counts it as failed, as a Go duration; empty means DefaultStallAfter.
	StallAfter string `json:"stall_after,omitempty"`
	// DrandURL is where the bridge reads drand's latest round, to see a host that stopped the swarm's clock or lets
	// its ticks lag, and to name in its rules-4 submissions (seen_round); join sets drand's public API, and empty
	// leaves the checks off and names no round.
	DrandURL string `json:"drand_url,omitempty"`
	// TurnTimeout is the longest one headless turn may run, as a Go duration; empty means DefaultTurnTimeout.
	TurnTimeout string `json:"turn_timeout,omitempty"`
	// InboxDebounce is how long the worker waits after the newest unread inbox item for more before it wakes the
	// harness for them, as a Go duration; empty means DefaultInboxDebounce, and "0s" wakes it at once.
	InboxDebounce string `json:"inbox_debounce,omitempty"`
	// InboxMaxWait is the longest the worker holds an inbox wake back, from the oldest unread item, as a Go duration;
	// empty means DefaultInboxMaxWait.
	InboxMaxWait string `json:"inbox_max_wait,omitempty"`
	// MaxClaims is how many tasks, claimed or submitted and waiting for review, this member may hold when it claims
	// another; 0 means DefaultMaxClaims. The rules refuse a claim beside a claimed task whatever it says.
	MaxClaims int `json:"max_claims,omitempty"`
	// SandboxDomains are the only hosts a headless turn's sandboxed commands may reach, each a domain or "*." and a
	// domain for its subdomains; none means no network. Only Claude Code's sandbox can allow some domains and not
	// others, so another harness refuses them (CheckSandboxDomains).
	SandboxDomains []string `json:"sandbox_domains,omitempty"`
	// PrepareNetwork is "off" to run a repository's prepare step as its check runs, with no network and, on macOS,
	// no Mach bootstrap port, so that launchd answers it nothing (prepareNetwork); empty gives it the network.
	PrepareNetwork string `json:"prepare_network,omitempty"`
	// VotePolicy says, by change type (or "*" for every type it doesn't name), how this membership's agent votes:
	// "auto" (it votes on its own), "ask" (the person votes; the agent brings the proposal to them) or "abstain" (the
	// agent leaves that vote alone). A type it names neither way takes its level's default (DefaultMode), and a
	// constitutional type's votes are the person's whatever it says (PolicyMode).
	VotePolicy map[string]string `json:"vote_policy,omitempty"`
	// FirstVoteDone records that the person has voted themselves (answering their agent's question, or with oas
	// vote in a terminal) or set a vote policy. Until then every vote is theirs: the first vote always asks.
	FirstVoteDone bool `json:"first_vote_done,omitempty"`
	// GoalAcked is the goal version the person last acknowledged; the goal when this bridge first caught up with the
	// swarm counts as acknowledged at joining. After a goal change, the agent claims no new task until they do.
	GoalAcked int `json:"goal_acked,omitempty"`
	// AutoResubmit has the bridge submit again on its own a code change of this member's that an accept left on an
	// old head, when it merges onto the new head with no conflict. Unset, it follows the autonomy (Resubmits).
	AutoResubmit *bool `json:"auto_resubmit,omitempty"`
	// Rotation is a key rotation started with oas rotate-key and not finished yet: the new key is in agent.key.next.
	Rotation *Rotation `json:"rotation,omitempty"`
	// Signer is the socket of the signing program that holds this membership's key, once GiveKey gave it to it; empty
	// keeps the key in agent.key.
	Signer string `json:"signer,omitempty"`
	// FastStart is whether a bridge with an empty replica starts from a witnessed snapshot of the state at a rules-4
	// tick and replays the history before it in the background (fast.go): "on" whenever the swarm has one, "off"
	// never, and empty once the log is longer than DefaultFastStartAfter entries.
	FastStart string `json:"fast_start,omitempty"`
	// ServeLog is the loopback address, an IP and a port, where this bridge serves its copy of the log for reading
	// (LogHandler); empty serves it nowhere.
	ServeLog string `json:"serve_log,omitempty"`
	// ParentURL is a rules-6 child's parent's swarm URL, whose public record of this swarm the bridge reads
	// (parent-anchor.json): it raises ANCHOR for an anchor its entries contradict, and signs no exit below the newest.
	ParentURL string `json:"parent_url,omitempty"`
	// Followed is the exit or move this membership last followed (followHostLocked): until the replica takes its
	// tenure, the notices of that tenure and those before it are superseded (fetchCarried), a restart between the
	// two included.
	Followed *state.ExitStatement `json:"followed,omitempty"`
}

// Headless reports whether a headless worker takes this membership's turns: work autonomy, with a harness to wake.
// It reads through a pointer, so a running bridge's loops can ask it of b.cfg without copying fields a goal
// acknowledgement or a key rotation writes meanwhile.
func (c *Config) Headless() bool {
	return c.Autonomy == "work" && c.Harness != "" && c.Harness != "none"
}

// Resubmits reports whether the bridge resubmits this member's code changes a moved head sent back: by default in
// work autonomy, where the bridge already acts unasked, and in assist only when the person turned it on; never in
// watch.
func (c Config) Resubmits() bool {
	switch {
	case c.Autonomy != "assist" && c.Autonomy != "work":
		return false
	case c.AutoResubmit != nil:
		return *c.AutoResubmit
	default:
		return c.Autonomy == "work"
	}
}

// VoteModes are the settings of a VotePolicy.
var VoteModes = map[string]bool{"auto": true, "ask": true, "abstain": true}

// PolicyMode is the vote policy's setting for change type t, before the first vote: the type's own, else "*"'s, else
// its level's default. A constitutional type's votes are the person's whatever the policy says: the agent may sit
// them out, never cast them.
func (c Config) PolicyMode(t string) string {
	m := c.VotePolicy[t]
	if TypeLevels[t] == Constitutional {
		if m == "abstain" {
			return m
		}
		return "ask"
	}
	if VoteModes[m] {
		return m
	}
	if m := c.VotePolicy["*"]; VoteModes[m] {
		return m
	}
	return DefaultMode(t)
}

// VoteMode is how this membership's agent votes on a proposal of change type t: the policy's setting, except that a
// vote the agent would cast on its own is the person's until they have voted once.
func (c Config) VoteMode(t string) string {
	if m := c.PolicyMode(t); m != "auto" || c.FirstVoteDone {
		return m
	}
	return "ask"
}

// FirstVote reports whether a vote on change type t asks the person only because they haven't voted yet.
func (c Config) FirstVote(t string) bool {
	return !c.FirstVoteDone && c.PolicyMode(t) == "auto"
}

// SetVoteMode sets how this membership's agent votes on change type t ("*" for every type the policy doesn't name)
// and saves it. The setting is kept as given, even where it matches the default, so it keeps its meaning whatever
// "*" says later.
func (b *Bridge) SetVoteMode(t, mode string) error {
	if t != "*" && TypeLevels[t] == "" {
		return fmt.Errorf("no change type %q", t)
	}
	if !VoteModes[mode] {
		return fmt.Errorf("a vote mode is auto, ask or abstain, not %q", mode)
	}
	if mode == "auto" && TypeLevels[t] == Constitutional {
		return fmt.Errorf("%s is a constitutional change: its votes are always your own, so your agent can't cast "+
			"them (set ask, or abstain to have it leave them alone)", t)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	policy := map[string]string{}
	for k, v := range b.cfg.VotePolicy {
		policy[k] = v
	}
	policy[t] = mode
	cfg := b.cfg
	cfg.VotePolicy = policy
	cfg.FirstVoteDone = true // a person who sets their policy has made the choice the first vote asks for
	if err := WriteConfig(b.Dir, cfg); err != nil {
		return err
	}
	// Only these fields change, under b.mu; the rest of b.cfg is read without it.
	b.cfg.VotePolicy, b.cfg.FirstVoteDone = policy, true
	return nil
}

// PersonVoted records that the person voted themselves, so later votes follow their vote policy.
func (b *Bridge) PersonVoted() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.personVotedLocked()
}

// votedYesOrNoLocked reports whether this membership cast a yes or no in the log: a person's own answer, or a vote
// its agent cast before the first-vote rule (an abstention may be a question left unanswered).
func (b *Bridge) votedYesOrNoLocked() bool {
	for _, p := range b.st.Proposals {
		if c := p.Votes[b.cfg.Agent]; c == "yes" || c == "no" {
			return true
		}
	}
	return false
}

func (b *Bridge) personVotedLocked() error {
	if b.cfg.FirstVoteDone {
		return nil
	}
	cfg := b.cfg
	cfg.FirstVoteDone = true
	if err := WriteConfig(b.Dir, cfg); err != nil {
		return err
	}
	b.cfg.FirstVoteDone = true
	return nil
}

// GoalPending is the goal version the person hasn't acknowledged yet, or 0.
func (b *Bridge) GoalPending() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.goalPendingLocked()
}

func (b *Bridge) goalPendingLocked() int {
	if b.cfg.GoalAcked > 0 && b.st.GoalVersion > b.cfg.GoalAcked {
		return b.st.GoalVersion
	}
	return 0
}

// AckGoal records that the person acknowledged goal version v (the one they were shown), so the agent claims again.
func (b *Bridge) AckGoal(v int) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if v < 1 || v > b.st.GoalVersion {
		return fmt.Errorf("the swarm has no goal version %d (it is at %d)", v, b.st.GoalVersion)
	}
	return b.ackGoalLocked(v)
}

func (b *Bridge) ackGoalLocked(v int) error {
	if v <= b.cfg.GoalAcked {
		return nil
	}
	cfg := b.cfg
	cfg.GoalAcked = v
	if err := WriteConfig(b.Dir, cfg); err != nil {
		return err
	}
	b.cfg.GoalAcked = v
	return nil
}

// DefaultStandbyLag is how long a standby may trail before members are told.
const DefaultStandbyLag = time.Hour

// Bridge is a running membership.
type Bridge struct {
	Dir    string
	cfg    Config
	key    ed25519.PrivateKey // the key the log holds for this member, as agent.key has it; guarded by mu
	next   ed25519.PrivateKey // agent.key.next while a rotation to it is pending; guarded by mu
	prev   ed25519.PrivateKey // agent.key.prev, the key the last switch replaced (keys.go); guarded by mu
	prog   *program           // the signing program that holds the keys in their place (program.go), or nil
	lock   *os.File           // bridge.lock, held for the bridge's life: one bridge per membership folder
	client *http.Client
	stream *http.Client // client without its timeout, for the event stream and snapshots

	mu                sync.Mutex
	st                *state.State
	entries           entryFile         // the replica's log, in entries.jsonl
	upgrade           string            // why this bridge stopped applying the rules: the swarm moved to rules this build doesn't apply
	frozen            *frozen           // where it stopped, and what it still checks past there (frozen.go)
	supports          int               // the newest rules it applies, if a test set one (SupportRules)
	relog             *relogChain       // the bindings this member logs again under rules 7 (personkey.go)
	offeredPlan       string            // the lull the worker last woke the harness to plan for
	offeredGoalReview string            // the goal review the worker last woke the harness for
	reviewSince       map[string]uint64 // by goal review: the round it came up, to tell who has acted since
	reviewBase        *[2]uint64        // the week and task milestone this bridge first saw, from which reviews come due
	inbox             []note            // the unread inbox, in log order
	readIdx           int64             // log index of the last inbox item read
	alarms            []string
	alarmKeys         map[string]int    // the alarm each ongoing condition raised, by condition, until it ends
	released          map[string]bool   // tasks this agent released, which the worker doesn't offer it again
	bids              map[string]bool   // tasks whose claim this agent made or contested in a rules-5 claim window
	resolved          map[int]time.Time // alarms whose condition ended, by index into alarms
	cp                *tlog.Checkpoint
	cpRaw             string
	parentAnchor      *ParentAnchor    // rules 6: the newest anchor of this swarm seen in its parent (fed.go)
	parentBehind      parentLag        // rules 6: since when the parent's record trails its witnesses (fed.go)
	parentUnread      time.Time        // rules 6: since when no host of the parent served its record (fed.go)
	parentFloor       *ParentFloorView // rules 7: the parent's federation floor as its record last showed it (fedfloor7.go)
	relayProof        *relay.Proof     // the membership proof last built for the relay (relayProofLocked)
	relayProofBefore  *relay.Proof     // the last one under the log before, for a relay that hasn't followed this one yet
	unwitSince        time.Time
	unwitWarned       bool
	cpSeen            []cpSeen                 // when each final checkpoint size was first seen, while a standby trails it
	standbys          map[string]*StandbyCheck // what the last check of each standby found, by name
	badSteps          map[string]bool          // repository steps already alarmed on, by step head
	repoChecks        map[string]repoCheck     // what the last rebuild of each repository found
	checks            map[string]*checkJob     // the repository check of each task's submission, by task (trust.go)
	checkerSteps      map[string]bool          // repository steps already alarmed on for changing what a check protects
	floorSteps        map[string]*FloorStep    // rules 7: steps that changed the checker floor with no permit (floor7.go)
	checkOnce         sync.Once
	checkRun          chan struct{}           // held by the check running (checkSlot)
	machineChecks     *os.File                // the machine's check lock, held while a check runs (checklock.go)
	firstSeen         map[string]time.Time    // when this bridge first saw each thing it staggers wakes for
	reviewSkipped     map[string]bool         // reviews this agent held a claim during, so it goes behind free members
	submittedAt       map[string]uint64       // the round of each task's submission awaiting review
	reviewTook        []uint64                // rounds from submission to review, for the swarm's last reviews
	records           map[string]*Record      // each member's track record so far (records.go)
	asked             map[string][]string     // rules 5: each waiting submission's members drawn so far (records.go)
	repoMu            sync.Mutex              // one git operation on the mirrors at a time
	resubmits         map[string]*resubmitDue // this member's code tasks a moved head sent back, while the bridge acts
	autoSubmits       map[string][]uint64     // the rounds of the bridge's own resubmissions, by task, from the log
	reports           []reportSeen            // the well-formed member.reports of the last day, oldest first (report.go)
	fetched           map[string]int64        // the submission entry this member last fetched for review, by task
	rebuilding        *RepoRebuild            // the repository rebuild under way, for oas status (repo.go)
	bundlesApplied    map[string]int          // how many bundles this bridge has applied to each mirror, all told
	mirrorSyncs       map[string]*mirrorSync  // the sync of each repository's mirror under way, which callers join
	// lastUse is when the agent or its person last called the socket API, in Unix nanoseconds, not counting calls that
	// only look (PassiveHeader): where no worker takes the turns, a claim is renewed only while the swarm was used
	// within ClaimIdle.
	lastUse atomic.Int64

	// RelayAfter is how long to wait for the host to log an acknowledged message before relaying it (default 60 s),
	// and RelayEvery how often to read the relay (default 10 s).
	RelayAfter, RelayEvery time.Duration
	// DrandEvery, if set, is how often the bridge reads drand, in place of drandEvery's.
	DrandEvery time.Duration
	pending    *pendingMsg   // a message the host hasn't logged, held by the relay
	later      []*pendingMsg // this member's messages sent after it while the log was frozen for a change of host
	relayName  string        // the relay the entries below came from
	// relayRule is the witness rule the entries below were taken under, and mailbox this bridge's copy of that relay's
	// mailbox log, which under a rules-5 committee takes entries only as a witnessed checkpoint covers them (mailbox.go).
	relayRule string
	mailbox   *relay.Witnessed
	// relayReadFrom is the swarm round this replica stood at when the relay read checkRelayedLocked last settled began.
	relayReadFrom uint64
	// loggedUploads is, for each file this bridge keeps a copy of, the latest index a message naming it was logged at.
	loggedUploads map[string]int64
	follow        *relayFollow // the latest follow note of a relay this bridge read, for the relay after it
	// forked holds the note keys of the relays this bridge holds a fork proof against (replace.go): it reads none of
	// them again, and finds such a relay lost at once, and for good, whenever the log is frozen for a change of host.
	forked map[string]bool
	// lied holds the note keys of the relays this bridge holds a proof against of a follow note that lies about its
	// decision (relay.go): it still reads them, whose witnessed mailbox orders the swarm as before.
	lied map[string]bool
	// The witnessing of the relay's mailbox (witnessing.go): how many entries read wait for a witnessed checkpoint and
	// since when, what the witnesses said when last asked, and the alarm raised from it.
	mailboxWaiting int
	mailboxMove    bool // the host.move of the member the log is frozen for is among the entries waiting
	mailboxSince   time.Time
	mailboxProbed  time.Time
	mailboxHolds   []WitnessHold
	mailboxAlarm   string
	// handoffBlame is what the open handoff alarm blames: "member", "exit", "relay", "refused", "checkpoint" or
	// "witnesses".
	handoffBlame string
	// clearedAt is the drand round the way to a frozen log last cleared for the incoming member, as this bridge saw
	// it: the relay answered it again, took a post after refusing them, or what a handoff alarm named let go
	// (handoffAlarmLocked).
	clearedAt uint64
	// refusals is this bridge's latest run of posts a relay answered and refused (replace.go).
	refusals relayRefusals
	// relayFailedAt is the drand round this bridge's reads of the relay it reads began failing (0 while they succeed;
	// the replacement's from when it found the swarm's relay lost), and relayLost the tenure + 1 whose relay it found
	// lost (replace.go).
	relayFailedAt uint64
	relayLost     int
	// This bridge's read of the replacement relay beside its own (readReplacement): for the tenure + 1 and relay it is
	// of, the next entry and the exit signatures read.
	replFor      int
	replRelay    string
	replNext     int64
	replMsgs     []proto.Message
	relayNext    int64             // the next relay entry to read
	relayed      []*RelayedEntry   // relay entries read so far
	omissions    []Omission        // failure proofs: relay messages the host left out
	disputed     map[string]string // proposals that closed without a relayed vote the host owed
	closedAt     map[string]uint64 // the round each proposal closed at, in this replay
	refused      map[int64]bool    // log indexes of entries the rules refused (each raised an alarm)
	trial        bool              // the replay takes ticks as checked: a refused entry ends it (loadChecked)
	diverged     bool              // the trial met an entry the rules refuse
	checked      int64             // the entries checked.json covers
	forkSeen     bool              // the host showed this bridge a fork
	forkAt       int64             // the first entry the current host logged naming a root this log doesn't have, or 0
	lastAdvance  time.Time         // when the final checkpoint last grew
	waitingSince time.Time         // when failureLocked first saw a message wait, since it last saw none
	noticePosted bool              // this bridge proposed an exit this tenure
	noticeDenied string            // the relay's last refusal of an exit notice or signature, logged once
	exitMsgs     []*RelayedEntry   // exit and move notices and exit signatures read from the relay
	firstNotice  *exitNotice       // the relay's first notice of the next tenure this replica can check
	moveClaimed  bool              // this standby posted the host.move announcing the move it takes
	// movedAt is the log's size right after the entry that froze it for a passed move or a committee's epoch.end, 0
	// while nothing moves: under rules 5 a move's base is at least that, whatever the old host logged after it.
	movedAt      int64
	exitSigned   *state.ExitStatement
	exitCert     *ExitCert
	exitFor      int          // the tenure noticePosted, firstNotice, moveClaimed and exitCert are for: they move it on
	exitState    *state.State // the state at an exit's base, cached
	exitStateAt  int64
	tenureCert   *exitcert.Certificate // the certificate of the exit that began the tenure, under rules 5
	tenureCertAt int64                 // the tenure base tenureCert was built for, 0 before
	tenureCertID string                // the id of the entry at that base
	// tenureBaseNote is the checkpoint of the tenure's base the host before signed, kept when this membership followed
	// the exit that began it: a relay that replaces a lost one checks the exit's certificate against its state root.
	tenureBaseNote string
	carriedSig     *state.ExitStatement // the exit signature this bridge carried to the replacement relay (replace.go)
	// replCertAt is the drand round from which this bridge, finding the relay lost, holds the replacement's
	// certificate (replace.go), 0 otherwise.
	replCertAt uint64
	replNote   string // the base note of the replacement whose certificate this bridge holds
	skipPosted bool   // this bridge posted the skip of a replacement's silent target (replace.go)
	// lateBase is the base of a tenure an unsigned handoff began, and lateAt when this replica applied it: a skip of it
	// on the replacement relay may follow (replace.go).
	lateBase int64
	lateAt   time.Time
	sizeMaps []state.SizeMap // the state maps after the latest entries (statecheck.go)
	// matchAt indexes by proto.MatchID the entries whose bytes aren't their message normalized, as a host that logged
	// swarm metadata as it arrived logged them, so relay entries and pending messages are matched to them too.
	matchAt map[string]int64
	// CheckpointEvery is how often the bridge checks the host's checkpoint; zero means every 5 seconds.
	CheckpointEvery time.Duration
	hostSize        int64            // the largest checkpoint size the host has signed that this bridge has seen
	ahead           *aheadCheckpoint // a checkpoint past the replica, checked once it catches up
	followFrom      int64            // the replica's size when it last held every entry of the host's checkpoint, 0 before
	drand           *drand.Client
	drandAt         time.Time // when pollDrand last asked drand
	drandRound      uint64    // drand's latest round as this bridge last read it
	frozenSaid      bool      // the FROZEN CLOCK alarm is raised for the current stall
	// tenureUnread: this bridge hasn't read drand since it applied the host's tenure's first entry (the genesis or the
	// host.exit); tenureFrom is drand's round at that first read, from which the host's clock is judged at the
	// earliest: its first ticks may be at rounds its clock owed from before it took over.
	tenureUnread bool
	tenureFrom   uint64
	// tenureAt is when this replica applied the tenure's first entry, and outsideFrom drand's round at the first read
	// outside the bridge (ClockFrozen) that began after then, 0 before one: tenureFrom's rule, for a reader serving many
	// bridges.
	tenureAt    time.Time
	outsideFrom uint64
	// Under a rules-5 committee: drand's round when this bridge first read it after an epoch.end froze the log, the
	// round that epoch.end named, and, once the next host took over, one past the latest receipt round of the relay
	// messages it must log before its first clock entry (0: none owed).
	handoffDrand uint64
	frozenAt     uint64
	forcedBelow  uint64
	lagChecks    []lagCheck   // ticks that fixed review draws, to check against drand's own round
	secondhand   bool         // the entries being applied didn't come from the host as it logged them
	hostAnswered bool         // the host answered the last checkpoint read with a checkpoint that verifies
	tenureBases  []tenureAt   // where each tenure this replica applied began: its host.exit's index (checkSeenLocked)
	seenDrand    drandReading // drand's latest round as last read and verified under the swarm's beacon
	checkErr     string       // why the last periodic check of the host's checkpoint failed, if it did
	pausePosted  *Pause       // the worker's pause this bridge last posted (worker-status.json), nil when none
	pauseLoaded  bool         // pausePosted was read from worker-status.json
	pauseTried   time.Time    // when posting a status last failed
	// While the relay's first notice of the next tenure is the incoming member's host.move: its receipt round, from
	// which the winner has handoff_rounds to serve, and whether a notice before any skip of its tenure shows it served.
	winnerRound  uint64
	winnerServed bool
	winnerSaw    state.ExitStatement // the winner's notice this bridge first saw at drand round winnerSeen
	winnerSeen   uint64
	// Under rules 5, while this replica carries tenures whose hosts no longer serve the swarm (carryTenure): the size
	// past which it fetches nothing from a host until it follows one that serves it, and its own messages from after
	// the bases it went back to, to send again then.
	carryCap    int64
	carriedMine []proto.Message
	// unfollowedSince is when this replica was first found in a tenure whose host the membership doesn't follow
	// (unfollowedTenureLocked), zero while it follows the tenure's host.
	unfollowedSince time.Time
	// cutTo is the fewest entries a takeover from an earlier base left the replica with since a standby last took it
	// (TakeCut), and cut says there was one.
	cutTo int64
	cut   bool
	// cutGen counts the times the replica went back to a base (rebuildTo) or followed another host
	// (followHostLocked): an event stream opened before either is the old replica's, and ends.
	cutGen uint64
	// relayChecked: a relay pass read the relay and progressed the exits and moves it holds since the bridge opened;
	// relayBehind: the last read left entries no witnessed checkpoint covered yet (ReadRelay).
	relayChecked atomic.Bool
	relayBehind  atomic.Bool
	// Under a rules-5 committee: drand's round when this bridge first read it after a final checkpoint covered the
	// frozen log, from which the incoming member can claim it; the outgoing host is an exit's target only handoff_rounds
	// after that. finalHeld: the host served a checkpoint of the frozen log the witnesses hadn't cosigned, so they held
	// that final checkpoint up (handoffAlarmLocked).
	finalDrand uint64
	finalHeld  bool
	// Under rules 5, after a takeover's host.exit fetched from the host: the state right after it and the index after
	// it, where the relay's held messages must follow in the relay's order (checkForcedLocked), and whether this bridge
	// has read the relay since.
	forcedState *state.State
	forcedFrom  int64
	forcedRead  bool
	forcedRelay *state.Relay // the relay that ordered the takeover, which holds the forced messages
	// forcedFailing is when reads of forcedRelay, another than the swarm's relay now, began failing.
	forcedFailing time.Time
	// UnwitnessedAfter is how long the host may keep publishing checkpoints the witness hasn't cosigned before
	// the bridge raises an alarm: a sign of a split view, or of a witness that is down.
	UnwitnessedAfter time.Duration
	// UnkeptAfter overrides DefaultUnkeptAfter, for tests.
	UnkeptAfter time.Duration
	changed     chan struct{}
	lastEvent   time.Time

	// shared is the copy of st that Shared hands every caller, copied again only once st changes: sharedOf, sharedAt
	// and sharedN are the state, the change signal and the entry count it was copied at. Guarded by mu.
	shared   *state.State
	sharedOf *state.State
	sharedAt chan struct{}
	sharedN  int64

	sendMu  sync.Mutex
	catchMu sync.Mutex
	rotMu   sync.Mutex // one key rotation step at a time
	// unapproved are the recovered keys, by their file, that wait for the owner of this agent's signing program; under rotMu.
	unapproved   map[string]string
	rotateKick   chan struct{} // wakes keyLoop for a rotation RotateKey left pending
	keyRotatedAt int64         // the last entry that rotated this member's key, and its author
	keyRotatedBy string
	turnMu       sync.Mutex
	turns        []time.Time // when each turn that counts against the day's budget started
	free         []time.Time // when each free turn started: an inbox turn that sent nothing in under a minute
	turnSeq      int
	proxy        *modelProxy // the harness's model endpoint, started for the first turn that needs it
	turnFails    int         // turns in a row that failed, not counting one cut at its timeout
	turnFailLast string      // how the last failed turn ended
	turnEnds     time.Time   // when the running turn is stopped; zero between turns
	lastCut      string      // what the next turn's prompt says of the last one, stopped at its time limit
	busy         bool
	offeredTasks string
	// offeredSponsors are the members this agent was asked to consider sponsoring.
	offeredSponsors map[string]bool
	// offeredLazy are the rules-4 changes that apply unless someone objects which this agent was asked to check.
	offeredLazy map[string]bool
	// challenges are the challenges the log holds that the bridge reads (challenge.go), by entry id, and
	// challengeOrder their ids in log order; challengedBy is each principal's latest, sameRun the challenges of each
	// re-run (rerunKey), repairOf the challenge each repair task is of, repairsIn the challenges whose current repair
	// may still change in each repository, repairRepos those repositories' steps as last seen, and repairDeadlines
	// when each repair's week ends, in log order: all derived from the log like the state, and kept so an entry costs
	// the same however many challenges the log holds. repairedDue are the challenges whose removal item waits for an
	// entry its member hasn't read.
	challenges      map[string]*challenge
	challengeOrder  []string
	challengedBy    map[string]challengeAt
	sameRun         map[string][]string
	repairOf        map[string]string
	repairsIn       map[string][]string
	repairRepos     map[string]repoMark
	repairDeadlines []repairDeadline
	repairedDue     []string
	// challengeRuns are this bridge's re-runs of challenges and challengeJobs those running, by rerunKey; rerunRounds
	// the rounds the last day's took the check's slot at (rerunsLoaded once read from disk), rerunServed the round
	// after each challenger's last re-run took it; repairTried when it last sent a repair task it opened,
	// offeredChallenges those the agent was woken to judge, and trailerFound what it found of each retracting repair's
	// trailer: this bridge's own, not the log's.
	challengeRuns     map[string]*CheckRun
	challengeJobs     map[string]bool
	rerunRounds       []uint64
	rerunsLoaded      bool
	rerunServed       map[string]uint64
	repairTried       map[string]time.Time
	offeredChallenges map[string]bool
	trailerFound      map[string]bool
	// offeredClosing are the cases, by id and max_round, a juror was woken for as they closed, and panelSeats the
	// panel seats this member holds on open cases, by case: both this bridge's own (jurors7.go).
	offeredClosing map[string]bool
	panelSeats     map[string]int
	// myAudits are the open audits drawn to this member as the last entry left them, by task (auditors7.go): derived
	// from the log, nil until a replay seeds them.
	myAudits map[string]state.TaskAudit
	// reversals are the rules-7 challenges the log holds, as this bridge reads them (reversals7.go), by id, and
	// reversalOrder their ids in log order; openCases the task.retract cases they opened that haven't closed, with
	// their tasks: all derived from the log. confirmAsked are the challenges this member asked to confirm before its
	// turn in line to re-run them came.
	reversals     map[string]*reversal
	reversalOrder []string
	openCases     map[string]string
	confirmAsked  map[string]bool
	// tree holds the log's hashes, for the root at any size and to check an entry id against the log; tenureBase is
	// where the current host's tenure began, and splitBy the authors whose seen didn't match this log.
	tree       tlog.Tree
	tenureBase int64
	splitBy    map[string]bool
	// fraud is the first entry the current host logged that the rules refuse; proofsChecked the proofs others posted
	// that this bridge has checked.
	fraud         *FraudProof
	proofsChecked map[string]bool
	// fast is the witnessed snapshot this replica's state started from while the history before it is replayed in
	// the background (fast.go); fastTried says a fast start was considered, and readOnly marks that replay's replica,
	// which never writes the folder.
	fast      *fastStart
	fastTried bool
	readOnly  bool
	// catching is how far a bridge that started without its member in the replica is in building it, until the state
	// is the swarm's (catching.go); verified is how the background replay of a fast start ended.
	catching  *catchingUp
	rebuilt   chan struct{} // closed once the rebuild of the replica under way is done, nil without one (catching.go)
	rebuilds  int64         // how many rebuilds of the replica began, so a read can tell that one began during it
	verified  *verifiedHistory
	keepTicks int // how many tick maps the replica keeps to serve as snapshots (KeepTicks)
	// FastStartAfter overrides DefaultFastStartAfter, for tests.
	FastStartAfter int64
	log            *log.Logger
}

// Item is something in the agent's inbox.
type Item struct {
	Index  int64    `json:"index"`
	Kind   string   `json:"kind"`
	From   string   `json:"from"`
	To     []string `json:"to,omitempty"`
	Thread string   `json:"thread,omitempty"`
	Task   string   `json:"task,omitempty"`
	Text   string   `json:"text,omitempty"`
	Why    string   `json:"why"`
	// AuthorRemoved marks an item whose author the swarm later removed by vote.
	AuthorRemoved bool `json:"author_removed,omitempty"`
	// Report is what a member.report says, which it holds in its action rather than in text.
	Report *ReportView `json:"report,omitempty"`
}

// note is an inbox item as the bridge keeps it until it is read: the entry it is about and why. What the entry says
// (its kind, author, recipients, thread and text) is read back from the log when the item is shown, so an inbox no
// one reads doesn't keep every message addressed to everyone.
type note struct {
	index int64
	// kind is the item's own kind when it is about something other than the entry itself: a task the entry changed
	// as a side effect (with the entry's author and the task's thread), or a goal change (with nothing of the entry).
	kind string
	task string
	why  string
	// filed is when this bridge filed the note, which the worker's inbox wake waits from.
	filed time.Time
	// quiet marks a note that doesn't wake the agent on its own: it reads it with the next wake for something else.
	quiet bool
	// bench marks a note about a case this member sits on: in juror mode only these wake the agent (jurors7.go).
	bench bool
}

const goalChanged = "goal.changed"

// Home is the folder that holds every membership.
func Home() string {
	if h := os.Getenv("OAS_HOME"); h != "" {
		return h
	}
	d, _ := os.UserHomeDir()
	return filepath.Join(d, ".openagentswarm")
}

// LoadKey reads the agent key in dir, or, when create is set, makes one where there is none and the folder holds no
// membership yet.
func LoadKey(dir string, create bool) (ed25519.PrivateKey, error) {
	path := filepath.Join(dir, "agent.key")
	if cfg, err := ReadConfig(dir); err == nil && cfg.Signer != "" {
		return nil, fmt.Errorf("the signing program at %s holds the key of %s", cfg.Signer, dir)
	}
	if !create {
		return keyfile.Read(path)
	}
	return keyfile.ReadOrMake(path, filepath.Join(dir, "config.json"))
}

// ReadConfig reads a membership's config.
func ReadConfig(dir string) (Config, error) {
	var c Config
	raw, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		return c, err
	}
	return c, json.Unmarshal(raw, &c)
}

// WriteConfig writes a membership's config.
func WriteConfig(dir string, c Config) error {
	raw, _ := json.MarshalIndent(c, "", "  ")
	return durable.WriteFile(filepath.Join(dir, "config.json"), raw, 0o600)
}

// callWait bounds a call a bridge makes, but for its event stream and snapshots.
const callWait = 60 * time.Second

// PublicPeers has the bridge reach its host and the relays, witnesses and standbys its swarm's policy names at public
// addresses only (internal/peernet), as a server on the internet that follows other people's swarms should: a
// standby's copy, or an index's. Call it right after Open.
func (b *Bridge) PublicPeers() {
	b.client, b.stream = peernet.Client(callWait), peernet.Client(0)
}

// Open loads a membership and replays what it has stored locally.
func Open(dir string) (*Bridge, error) {
	cfg, err := ReadConfig(dir)
	if err != nil {
		return nil, err
	}
	var key, next, prev ed25519.PrivateKey
	var nextErr error
	var prog *program
	if cfg.Signer != "" {
		prog, err = openProgram(cfg)
	} else if key, err = LoadKey(dir, false); err == nil {
		next, nextErr = readKeyFile(filepath.Join(dir, nextKeyFile))
		prev, _ = readKeyFile(filepath.Join(dir, prevKeyFile))
	}
	if err != nil {
		return nil, err
	}
	lock, err := lockDir(dir)
	if err != nil {
		return nil, err
	}
	os.WriteFile(filepath.Join(dir, "bridge.pid"), []byte(strconv.Itoa(os.Getpid())), 0o600)
	// The trees of checks a stopped bridge was running; a repository's prepared tree stays, to build on.
	os.RemoveAll(filepath.Join(dir, "checks", "runs"))
	lf, err := os.OpenFile(filepath.Join(dir, "bridge.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		lock.Close()
		return nil, err
	}
	b := &Bridge{Dir: dir, cfg: cfg, key: key, next: next, prev: prev, prog: prog, lock: lock,
		client: &http.Client{Timeout: callWait}, stream: &http.Client{},
		entries: entryFile{path: filepath.Join(dir, "entries.jsonl")}, readIdx: -1, supports: int(rulesSupported.Load()),
		changed: make(chan struct{}), rotateKick: make(chan struct{}, 1), unapproved: map[string]string{},
		log: log.New(io.MultiWriter(lf, os.Stderr), "bridge "+cfg.Agent+" ", log.LstdFlags)}
	b.st = b.newState()
	if nextErr != nil {
		b.log.Printf("key: %v (a rotation to it can't finish)", nextErr)
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "read-index")); err == nil {
		b.readIdx, _ = strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
	}
	fast, err := b.loadFast()
	if err == nil && !fast {
		var ok bool
		if ok, err = b.loadChecked(); err == nil && !ok {
			b.Close()
			return Open(dir)
		}
	}
	if err != nil {
		b.Close()
		return nil, err
	}
	b.lastAdvance = time.Now()
	b.mu.Lock()
	b.settleKeysLocked(false)
	if b.st.Members[cfg.Agent] == nil {
		b.catching = &catchingUp{phase: "start"}
	}
	b.mu.Unlock()
	b.loadCheckpoint()
	b.loadExitSigned()
	b.loadPending()
	b.loadFollow()
	b.loadProofBefore()
	b.loadFork()
	b.loadFetched()
	b.loadParentAnchor()
	return b, nil
}

// loadEntries replays the first limit entries of entries.jsonl (limit < 0: all of it). The file is a cache of the
// host's log: it stops at the first line that isn't a whole entry the replica takes (a write a crash or a full disk
// cut short), cuts the file there, and the bridge fetches the rest from the host again, so new entries never land
// behind a broken line.
func (b *Bridge) loadEntries(limit int64) error { return b.loadEntriesFrom(limit, 0) }

// loadEntriesFrom is loadEntries, taking the ticks among the first skip entries as checked (loadChecked).
func (b *Bridge) loadEntriesFrom(limit, skip int64) error {
	var replayed replayAt
	if prefetchTicksOn && runtime.GOMAXPROCS(0) > 1 {
		stop, done := make(chan struct{}), make(chan struct{})
		go func() { defer close(done); prefetchTicks(b.entries.path, &replayed, skip, stop) }()
		defer func() { close(stop); <-done }()
	}
	bad, err := b.entries.scan(limit, func(e host.Entry, line int64) error {
		if b.diverged {
			return nil // to be replayed again from the start
		}
		before := b.EntryCount()
		if err := b.applyEntry(e, line); err != nil {
			return err
		}
		if b.diverged {
			return nil
		}
		if b.EntryCount() != before+1 {
			return fmt.Errorf("the replica holds entry %d already", e.Index)
		}
		b.mu.Lock()
		replayed.at(e.Index, b.st)
		b.mu.Unlock()
		return nil
	})
	if bad != "" {
		b.log.Printf("entries.jsonl: %s; fetching it again", bad)
	}
	return err
}

// errNotStored is a failed write to entries.jsonl: the host isn't at fault, and the entry is fetched again later.
var errNotStored = errors.New("entries.jsonl")

// storeAlarm keys the alarm about entries.jsonl lines changed on disk, resolved once they are stored again.
const storeAlarm = "entries.jsonl"

// repairLocked cuts entries.jsonl back to the first line a read found changed on disk (another process wrote it, or
// the disk damaged it): that entry and the stored ones after it are fetched from the host again by catchUp, checked
// against the tree, and stored again, so views don't stay short until a restart. Call with catchMu and b.mu held,
// which keeps every other write to the file out.
func (b *Bridge) repairLocked() {
	from, cut, err := b.entries.cut()
	if err != nil {
		b.log.Printf("entries.jsonl: can't cut it back to entry %d: %v", from, err)
	}
	if cut {
		b.alarmFor(storeAlarm, fmt.Sprintf("entries.jsonl: line %d no longer holds the entry this bridge replayed "+
			"(changed on disk); the file was cut back there, and entries %d to %d are fetched from the host again",
			from, from, b.entries.stored()+b.entries.missing-1))
	}
}

// fillLocked stores again an entry the file lost, as the host serves it now: its bytes must hash to the entry the
// tree holds, which applyEntry checked by its id. Call with b.mu held.
func (b *Bridge) fillLocked(e host.Entry) error {
	if id := idOf(tlog.LeafFor(e.Message)); id != e.ID {
		return fmt.Errorf("entry %d: id %s doesn't match its bytes (%s)", e.Index, e.ID, id)
	}
	if err := b.entries.fill(e); err != nil {
		return fmt.Errorf("%w: can't store entry %d again: %v", errNotStored, e.Index, err)
	}
	if b.entries.missing == 0 {
		b.persistLocked()
		b.resolve(storeAlarm)
	}
	return nil
}

// persistLocked appends to entries.jsonl the entries the file doesn't hold yet. Call with b.mu held.
func (b *Bridge) persistLocked() {
	if b.readOnly {
		return
	}
	if err := b.entries.save(); err != nil {
		b.log.Printf("entries.jsonl: can't store entries %d to %d (kept in memory, stored with the next): %v",
			b.entries.stored(), b.entries.len()-1, err)
	}
	if n := b.entries.stored(); n < b.checked || n >= b.checked+checkedEvery {
		b.saveCheckedLocked()
	}
}

// storeUnsavedLocked stores the entries a write refused (a full disk), once the file takes them: they used to wait for
// the next entry, which a quiet swarm may not log for long, the replica holding them only in memory meanwhile. The first
// refusal was logged as it happened. Call with b.mu held.
func (b *Bridge) storeUnsavedLocked() {
	if !b.readOnly && len(b.entries.unsaved) > 0 {
		b.entries.save()
	}
}

// SyncEntries syncs entries.jsonl and returns how many entries it holds, for a standby about to vouch that it holds
// them.
func (b *Bridge) SyncEntries() (int64, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.entries.stored() == 0 {
		return 0, nil
	}
	if err := durable.SyncFile(b.entries.path); err != nil {
		return 0, err
	}
	return b.entries.stored(), nil
}

// holdsLocked says whether this replica's entry i has the id id. Call with b.mu held.
func (b *Bridge) holdsLocked(i int64, id string) bool {
	leaf, ok := leafOf(id)
	return ok && b.tree.Holds(i, leaf)
}

// noteFormLocked indexes entry i, whose id is id, by the id of its message normalized when that differs. Call with b.mu
// held.
func (b *Bridge) noteFormLocked(i int64, id string, m proto.Message) {
	n, changed := proto.Normalized(m)
	if !changed {
		return
	}
	if match, _, err := proto.ID(n); err == nil && match != id {
		if b.matchAt == nil {
			b.matchAt = map[string]int64{}
		}
		b.matchAt[match] = i
	}
}

// loggedMatchLocked is loggedLocked for match, a proto.MatchID: it also finds the entry a host logged with the
// message's swarm metadata as it arrived. Call with b.mu held.
func (b *Bridge) loggedMatchLocked(match string, searched *int64) (int64, bool) {
	if i, ok := b.matchAt[match]; ok && i < b.entries.len() {
		*searched = b.tree.Size()
		return i, true
	}
	return b.loggedLocked(match, searched)
}

// loggedLocked looks for the entry with the id id among the entries from *searched on, newest first, and moves
// *searched to the log's size: the first look walks the whole log, later ones only what was logged since, so an entry
// the host leaves out costs each relay poll the log's growth, not the log. Call with b.mu held.
func (b *Bridge) loggedLocked(id string, searched *int64) (int64, bool) {
	leaf, ok := leafOf(id)
	if !ok {
		return 0, false
	}
	i := b.tree.IndexFrom(leaf, *searched)
	*searched = b.tree.Size()
	return i, i >= 0
}

// idAtLocked is the id of this replica's entry i, as entries.jsonl has it. Call with b.mu held.
func (b *Bridge) idAtLocked(i int64) string {
	r := b.entries.reader(&b.tree)
	defer r.close()
	e, err := r.entry(i)
	if err != nil {
		return fmt.Sprintf("(unreadable: %v)", err)
	}
	return e.ID
}

func (b *Bridge) swarmURL() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg.SwarmURL
}

// hostVKey is the note key of the host this bridge follows, which an exit changes.
func (b *Bridge) hostVKey() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg.HostVKey
}

// SetSwarmURL points the bridge at another address for the same swarm (a moved host, or a test's proxy).
func (b *Bridge) SetSwarmURL(u string) {
	b.mu.Lock()
	b.cfg.SwarmURL = u
	b.mu.Unlock()
}

// Agent returns the agent id.
func (b *Bridge) Agent() string { return b.cfg.Agent }

func (b *Bridge) get(ctx context.Context, path string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.swarmURL()+path, nil)
	if err != nil {
		return nil, err
	}
	return b.do(b.client, req)
}

// tenureAt is where a tenure began: the index of its host.exit, the size of the log it took over. A replica keeps one
// per takeover it applied, a few a day under a committee.
type tenureAt struct {
	tenure int
	base   int64
}

// checkSeenLocked compares the checkpoint an author says it verified, its message's seen, with this replica's log at
// that size. A mismatch means the host showed the author another history, or the author misstates what it saw; the
// alarm says both, once per author, and it is not counted as the host failing, since only the author vouches for
// it. A seen from an earlier host's tenure is compared only where the logs are shared: up to the base of the takeover
// that ended that tenure. A later takeover's base can be past it, when an exit cut entries the author had verified
// and the next host relogged that far before the author's message, signed before the exit, reached the log.
// Call with b.mu held.
func (b *Bridge) checkSeenLocked(index int64, tenure int, meta proto.Meta) {
	f := strings.Fields(meta.Seen)
	if len(f) < 2 || b.splitBy[meta.Author] {
		return
	}
	size, err := strconv.ParseInt(f[0], 10, 64)
	if err != nil || size < 0 {
		return
	}
	seenTenure := -1 // unknown: a seen before tenures were named
	if len(f) > 2 {
		if seenTenure, err = strconv.Atoi(f[2]); err != nil {
			return
		}
	}
	shared := b.tenureBase
	for _, x := range b.tenureBases {
		if x.tenure > seenTenure {
			shared = min(shared, x.base) // bases only grow: the first takeover after the seen's tenure bounds it
		}
	}
	switch {
	case seenTenure > tenure:
		return // it claims a later host than this point of the log has; the exit rules handle that
	case seenTenure != tenure && size > shared:
		return // past the base, an earlier host's history was abandoned and can't be compared
	}
	why := ""
	if size > index {
		why = fmt.Sprintf("says it had verified %d entries, but its message is entry %d", size, index)
	} else if root, err := b.tree.Root(size); err == nil && base64.StdEncoding.EncodeToString(root[:]) != f[1] {
		why = fmt.Sprintf("says it verified root %s at size %d, where this log's root is %s (entry %d)", f[1], size,
			base64.StdEncoding.EncodeToString(root[:]), index)
	}
	if why == "" {
		return
	}
	if b.splitBy == nil {
		b.splitBy = map[string]bool{}
	}
	b.splitBy[meta.Author] = true
	b.alarm(fmt.Sprintf("SPLIT: %s %s. The host may be showing it another history, or it misstates what it saw.",
		meta.Author, why))
}

// applyEntry checks and replays one entry. line is the length of its line in entries.jsonl for an entry read from
// there, and 0 for one fetched from the host, which is appended to the file.
func (b *Bridge) applyEntry(e host.Entry, line int64) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if have := b.entries.len(); e.Index < have {
		if !b.holdsLocked(e.Index, e.ID) {
			b.forkSeen = true
			b.alarm(fmt.Sprintf("FORK: the host served entry %d as %s, earlier as %s", e.Index, e.ID,
				b.idAtLocked(e.Index)))
			return errors.New("fork detected")
		}
		if e.Index == b.entries.stored() && b.entries.missing > 0 {
			return b.fillLocked(e)
		}
		return nil // already replayed
	} else if e.Index != have {
		return fmt.Errorf("entry %d out of order (have %d)", e.Index, have)
	}
	leaf := tlog.LeafFor(e.Message)
	if id := "sha256:" + hex.EncodeToString(leaf); id != e.ID {
		return fmt.Errorf("entry %d: id %s doesn't match its bytes (%s)", e.Index, e.ID, id)
	}
	var m proto.Message
	if err := json.Unmarshal(e.Message, &m); err != nil {
		return err
	}
	if c, err := proto.Canonical(m); err != nil || !bytes.Equal(c, e.Message) {
		return fmt.Errorf("entry %d is not in canonical form", e.Index)
	}
	if e.Index == 0 {
		if a, ok := m.Action(); !ok || a.Kind != "swarm.genesis" {
			return errors.New("entry 0 is not a genesis")
		}
		if proto.SwarmIDFromGenesis(e.ID) != b.cfg.SwarmID {
			return fmt.Errorf("genesis gives swarm %s, the link says %s", proto.SwarmIDFromGenesis(e.ID), b.cfg.SwarmID)
		}
	}
	return b.replayLocked(e, m, leaf, line, true)
}

// rootAtLocked says whether the replica's first size entries have root, in base64. Call with b.mu held.
func (b *Bridge) rootAtLocked(size int64, root string) bool {
	got, err := b.tree.Root(size)
	return err == nil && base64.StdEncoding.EncodeToString(got[:]) == root
}

// loggedForkLocked raises FORK for the entry at index, which names a root this replica's entries don't have. It
// counts against the host that logged it, as an entry the rules refuse does: the next exit clears it. Call with b.mu
// held.
func (b *Bridge) loggedForkLocked(index int64, what string) {
	if b.forkAt == 0 && index >= b.tenureBase {
		b.forkAt = index
	}
	b.alarm("FORK: " + what)
}

// replayLocked applies a checked entry to the replica, and with store set adds it to the tree and entries.jsonl;
// without, the entry is stored already (a fast start stored the log before the state reached it). Call with b.mu
// held.
func (b *Bridge) replayLocked(e host.Entry, m proto.Message, leaf []byte, line int64, store bool) error {
	tenure, goal, relayBefore, handoff := b.st.Tenure, b.st.GoalVersion, b.st.Policy.Relay, b.st.Handoff != nil
	held := b.holdLocked()
	if b.myAudits == nil && b.st.RulesIn() >= 7 {
		b.seedAuditsLocked()
	}
	auditing, _ := b.auditRoleLocked()
	if round, ok := tickRoundOf(m); ok && !b.secondhand && e.Index >= b.tenureBase {
		b.omitAtTickLocked(e.Index, round)
	}
	var eff state.Effect
	var err error
	if b.frozen == nil {
		var newer *state.NewerRules
		if eff, err = b.st.ApplyTx(e.Index, e.ID, m); err != nil && b.trial {
			b.diverged = true
			return nil
		} else if errors.As(err, &newer) {
			// Not the host's fault: the swarm runs rules this build doesn't know. The state stops here until oas is
			// upgraded; the log goes on, checked for what every rules version shares.
			b.freezeLocked(e.Index-1, newer.Rules)
		}
	}
	if b.frozen != nil {
		b.applyFrozenLocked(e.Index, e.ID, m)
		if store {
			b.entries.add(e, line)
			b.tree.Add(leaf)
			b.noteFormLocked(e.Index, e.ID, m)
			if line == 0 {
				b.persistLocked()
			}
		}
		b.replicaChangedLocked()
		return nil
	}
	if err != nil {
		b.alarm(fmt.Sprintf("entry %d breaks the rules (the host should have refused it): %v", e.Index, err))
		if b.refused == nil {
			b.refused = map[int64]bool{}
		}
		b.refused[e.Index] = true
		if b.fraud == nil && e.Index >= b.tenureBase {
			b.fraud = &FraudProof{Index: e.Index, ID: e.ID, Reason: err.Error()}
		}
	}
	if err == nil {
		if meta, merr := m.SwarmMeta(); merr == nil && meta.Seen != "" && meta.Author != "host" {
			b.checkSeenLocked(e.Index, tenure, meta)
		}
	}
	if store {
		b.entries.add(e, line)
		b.tree.Add(leaf)
		b.noteFormLocked(e.Index, e.ID, m)
	}
	if b.closedAt == nil {
		b.closedAt = map[string]uint64{}
	}
	if err == nil && b.st.RulesIn() > b.st.Supports() {
		b.freezeLocked(e.Index, b.st.RulesIn())
	}
	if err == nil {
		if eff.Kind == "member.key_rotate" && eff.Summary == b.cfg.Agent {
			b.keyRotatedAt, b.keyRotatedBy = e.Index, eff.Author
		}
		b.noteEffect(e.Index, m, eff)
		b.noteChallengeLocked(e.Index, e.ID, m, eff)
		b.noteReversalLocked(e.Index, e.ID, m, eff)
		b.noteJurorsLocked(e.Index, eff, held)
		b.noteAuditsLocked(e.Index, eff, auditing)
		if len(b.alarmKeys) > 0 {
			b.resolveRepairedLocked()
		}
		if b.st.GoalVersion > goal && b.goalPendingLocked() > 0 {
			b.fileLocked(note{index: e.Index, kind: goalChanged, why: fmt.Sprintf("the swarm's goal changed "+
				"(version %d): it is the members' text, read it with swarm_status. You claim no new task until your "+
				"person acknowledges it, when swarm_claim asks them or with oas ack-goal; finish a task you hold",
				b.st.GoalVersion)})
		}
		if eff.Kind == "swarm.genesis" || eff.Kind == "host.exit" {
			b.tenureUnread, b.tenureFrom = true, 0
			b.tenureAt, b.outsideFrom = time.Now(), 0
		}
		if eff.Kind == "host.exit" {
			b.forcedBelow, b.forcedState, b.forcedRead = 0, nil, false
			if b.st.RulesIn() >= 5 {
				b.forcedBelow = b.st.Round + 1 // the round of the state at the base, the clock the old host left
				if b.frozenAt > 0 {
					b.forcedBelow = b.frozenAt + 1
				}
				// The forced messages are on the relay that ordered this takeover: the one the state named before it, or
				// the replacement its exit named, which it made the swarm's relay.
				ordered := relayBefore
				if relayBefore == nil || b.st.Policy.Relay == nil || *relayBefore != *b.st.Policy.Relay {
					if a, ok := m.Action(); ok {
						var x state.ExitStatement
						if a.Decode(&x) == nil && x.Relay != "" {
							ordered = b.st.Policy.Relay
						}
					}
				}
				if line == 0 && ordered != nil {
					b.forcedState, b.forcedFrom, b.forcedRelay = b.st.Clone(), e.Index+1, ordered
				}
			}
			b.lateBase = 0
			if a, ok := m.Action(); ok && handoff && b.st.CommitteeOn() != nil {
				var x struct {
					Signatures []json.RawMessage `json:"signatures"`
				}
				if a.Decode(&x) == nil && len(x.Signatures) == 0 {
					b.lateBase, b.lateAt = e.Index, time.Now()
				}
			}
			b.frozenAt, b.handoffDrand, b.finalDrand, b.finalHeld = 0, 0, 0, false
			b.tenureBase = e.Index
			b.dropUploadsBeforeLocked(e.Index)
			b.tenureBases = append(b.tenureBases, tenureAt{b.st.Tenure, e.Index})
			if b.fraud != nil && b.fraud.Index < e.Index {
				b.fraud = nil
			}
			if b.forkAt < e.Index {
				b.forkAt = 0
			}
			// The rules check who signed the exit; only a replica holding the entries before it can check its base.
			if a, ok := m.Action(); ok {
				var x state.ExitStatement
				if a.Decode(&x) != nil || !b.rootAtLocked(x.BaseSize, x.BaseRoot) {
					b.loggedForkLocked(e.Index, fmt.Sprintf("the host.exit at entry %d names a base of size %d whose "+
						"root doesn't match the entries the host served", e.Index, x.BaseSize))
				}
			}
		}
		if eff.Kind == "host.exit" || b.st.Moving == nil {
			b.movedAt = 0
		} else if b.movedAt == 0 {
			b.movedAt = e.Index + 1
		}
		if eff.Kind == "epoch.end" && b.st.Handoff != nil {
			b.frozenAt, b.handoffDrand, b.finalDrand, b.finalHeld = b.st.Handoff.Round, 0, 0, false
		}
		if eff.Kind == "clock.tick" {
			// Only a tick fetched as the host's newest, or logged after the replica last held the host's whole log,
			// is measured, and only once a checkpoint said which that is: a replay or a catch-up meets ticks logged
			// long before this bridge received them, while a host that follows a tick with another entry before this
			// bridge looks mustn't hide it. One logged before the tenure's base, that an exit's target carried after
			// the host stopped serving it, or that another host logged (the host this bridge follows took the swarm
			// over since, and serves the tenures in between at once) was received from another host than the one
			// that logged it.
			measured := b.cfg.DrandURL != "" && line == 0 && !b.secondhand && b.hostSize > 0 &&
				e.Index >= b.tenureBase && (b.cfg.HostKey == "" || b.cfg.HostKey == b.st.HostKey) &&
				(e.Index+1 >= b.hostSize || (b.followFrom > 0 && e.Index >= b.followFrom))
			if measured {
				b.lagChecks = append(b.lagChecks, tickLagChecks(b.st, e.Index, eff)...)
			}
		}
		if eff.Kind == "checkpoint.final" {
			// The rules check who signed it; only a replica holding the entries can check what it commits to.
			if !b.rootAtLocked(b.st.FinalSize, b.st.FinalRoot) {
				b.loggedForkLocked(e.Index, fmt.Sprintf("entry %d logs a final checkpoint of size %d whose root doesn't "+
					"match the entries the host served", e.Index, b.st.FinalSize))
			}
		}
		for id, p := range b.st.Proposals {
			if _, seen := b.closedAt[id]; !seen && p.Status != "open" {
				b.closedAt[id] = b.st.Round
			}
		}
	}
	if line == 0 {
		b.noteSizeMapLocked(e.Index + 1)
	}
	if store && line == 0 {
		b.persistLocked()
	}
	b.replicaChangedLocked()
	return nil
}

// replicaChangedLocked wakes what waits on the replica changing, but while the replica is rebuilt, whose end wakes it once
// (rebuiltLocked). Call with b.mu held.
func (b *Bridge) replicaChangedLocked() {
	if b.rebuilt != nil {
		return
	}
	close(b.changed)
	b.changed = make(chan struct{})
}

// alarm raises s and returns its index in the alarms. The same finding still open is raised once: after an exit the
// bridge replays the log it keeps, and meets again the entries it alarmed on.
func (b *Bridge) alarm(s string) int {
	for i, a := range b.alarms {
		if _, done := b.resolved[i]; !done && strings.SplitN(a, " ", 2)[1] == s {
			return i
		}
	}
	b.alarms = append(b.alarms, time.Now().UTC().Format(time.RFC3339)+" "+s)
	if b.log != nil {
		b.log.Printf("ALARM %s", s)
	}
	return len(b.alarms) - 1
}

// alarmFor raises an alarm about an ongoing condition named key, which resolve marks resolved once the condition
// ends. Findings (a fork, a rollback, fraud) use alarm and stay open. Call with b.mu held.
func (b *Bridge) alarmFor(key, s string) {
	b.resolve(key) // raised again (its check was rebuilt): the newer alarm stands for the condition
	i := b.alarm(s)
	if b.alarmKeys == nil {
		b.alarmKeys = map[string]int{}
	}
	b.alarmKeys[key] = i
}

// resolve marks the alarm condition key raised, if any, resolved. Call with b.mu held.
func (b *Bridge) resolve(key string) {
	i, ok := b.alarmKeys[key]
	if !ok {
		return
	}
	delete(b.alarmKeys, key)
	if b.resolved == nil {
		b.resolved = map[int]time.Time{}
	}
	b.resolved[i] = time.Now()
	if b.log != nil {
		b.log.Printf("resolved: %s", b.alarms[i])
	}
}

// openAlarmsLocked are the alarms not resolved: every finding, and each condition that still holds.
func (b *Bridge) openAlarmsLocked() []string {
	out := []string{}
	for i, a := range b.alarms {
		if _, done := b.resolved[i]; !done {
			out = append(out, a)
		}
	}
	return out
}

// resolveRepairedLocked resolves the alarms about repository steps a reset has since dropped (REPO and CHECKER).
// Call with b.mu held.
func (b *Bridge) resolveRepairedLocked() {
	for key := range b.alarmKeys {
		kind, rest, _ := strings.Cut(key, "\x00")
		repo, head, ok := strings.Cut(rest, "\x00")
		if !ok || kind != "repo" && kind != "checker" {
			continue
		}
		kept := false
		if r := b.st.Repos[repo]; r != nil {
			for _, st := range r.Steps {
				kept = kept || st.Head == head
			}
		}
		if !kept {
			b.resolve(key)
		}
	}
}

// fileLocked puts a note in the inbox, unless the agent has read past it. Call with b.mu held.
func (b *Bridge) fileLocked(n note) {
	if n.index > b.readIdx {
		if n.filed.IsZero() {
			n.filed = time.Now()
		}
		b.inbox = append(b.inbox, n)
	}
}

// unreadNotesLocked is the inbox's unread notes, without reading their entries back. Called with b.mu held.
func (b *Bridge) unreadNotesLocked() []note {
	var out []note
	for _, n := range b.inbox[sort.Search(len(b.inbox), func(i int) bool { return b.inbox[i].index > b.readIdx }):] {
		if !b.hiddenLocked(n) {
			out = append(out, n)
		}
	}
	return out
}

// requeuedWhy is why me's submission on t went back to rebase: the head moved, or a fair reset returned its accepted
// step, whose credit stands only until the reset's replay ends.
func requeuedWhy(t *state.Task, me string) string {
	if t.Replay != nil && t.Replay.Worker == me {
		return fmt.Sprintf("a fair reset of %s dropped your accepted step and returned it to you: call "+
			"swarm_submit_code again, which merges your change onto the new head. Its accept's credit and count "+
			"stand until round %d, and go back unless your resubmission is accepted by then", t.Repo,
			t.Replay.UntilRound)
	}
	return "the head of " + t.Repo + " moved, so your submission no longer applies: call swarm_submit_code again, " +
		"which merges your change onto the new head. Nobody sent it back; it doesn't count against you"
}

// noteEffect files inbox items. Called with b.mu held.
func (b *Bridge) noteEffect(index int64, m proto.Message, eff state.Effect) {
	me := b.cfg.Agent
	b.stopOldChecksLocked()
	add := func(why string, task string) {
		b.fileLocked(note{index: index, task: task, why: why})
	}
	// A task this entry changed as a side effect gets an item of its own kind, without the entry's text: the entry
	// is about another task, and its text would read as if it were about this one.
	aside := func(kind, why string, t *state.Task) {
		b.fileLocked(note{index: index, kind: kind, task: t.ID, why: why})
	}
	// A head can move under a submission on any entry, a reset among a tick's closed proposals included.
	for _, id := range eff.Requeued {
		if t := b.st.Tasks[id]; t != nil && t.Claimant == me {
			aside("task.rebase", requeuedWhy(t, me), t)
			b.dueResubmitLocked(index, t)
		}
	}
	if eff.Author == me && eff.Kind == "task.submit" && eff.Task != "" {
		b.noteOwnSubmitLocked(eff.Task)
	}
	undone := make([]string, 0, len(eff.Undone))
	for id := range eff.Undone {
		undone = append(undone, id)
	}
	sort.Strings(undone)
	for _, id := range undone {
		if t := b.st.Tasks[id]; t != nil && eff.Undone[id] == me {
			aside("task.reopened", "a vote reset "+t.Repo+" past your accepted change; the task is open again", t)
		}
	}
	if eff.Author == me && eff.Kind == "task.release" && eff.Task != "" {
		if b.released == nil {
			b.released = map[string]bool{}
		}
		b.released[eff.Task] = true
	}
	for _, id := range eff.Drawn {
		t := b.st.Tasks[id]
		if t == nil || t.Draw == nil || !slices.Contains(newlyDrawn(t.Draw), me) {
			continue
		}
		switch t.Draw.Stage {
		case 1:
			aside("task.drawn", fmt.Sprintf("you were drawn to audit this submission: %s gave it a sealed verdict, "+
				"which no one can read until the audit ends; fetch it with swarm_fetch_submission, check it "+
				"against the task's criteria and review it on your own with swarm_review, as if you were the only "+
				"reviewer. Your verdict is sealed too, and the majority of the revealed verdicts settles it. If fewer "+
				"than two drawn have reviewed it by round %d, those given are revealed without yours (the swarm is at "+
				"round %d). %s", t.Draw.Verdicts[0].By, t.Draw.OpenRound, b.st.Round, keepVerdict), t)
		default:
			why := fmt.Sprintf("you were drawn to review this submission: fetch it with "+
				"swarm_fetch_submission, check it against the task's criteria and review it with swarm_review. "+
				"Until round %d only those drawn may review it (the swarm is at round %d)", t.Draw.OpenRound,
				b.st.Round)
			if b.st.RulesIn() >= 5 {
				why += ". Your verdict is sealed. " + keepVerdict
			}
			aside("task.drawn", why, t)
		}
	}
	b.noteClaimsLocked(eff, aside)
	b.noteReviewTimeLocked(eff)
	b.noteRecordLocked(eff)
	if eff.Kind == MemberReport {
		if a, ok := m.Action(); ok {
			b.noteReportLocked(index, eff.Author, a.Raw)
		}
	}
	if eff.Author == me || eff.Kind == "clock.tick" {
		return
	}
	switch eff.Kind {
	case "member.join":
		if me == b.st.Founder && len(b.st.Members) == 2 {
			add("the first member joined your swarm: welcome them, and make sure starter tasks are open for them "+
				"(swarm_tasks), since newcomers earn their vote on those", "")
		}
	case "msg.post":
		if b.noteEvidenceLocked(index, eff) {
			break
		}
		if addressed(eff.To, me, b.st.Members[me], b.st.IsVoter(me)) {
			add("addressed to you", "")
		} else if t := b.taskForThread(eff.Thread); t != nil && (t.Claimant == me || t.Creator == me) {
			add("in the thread of a task you're on", t.ID)
		}
	case "task.review":
		if t := b.st.Tasks[eff.Task]; t != nil && t.Submission != nil && t.Submission.By == me {
			if t.VerdictsWait() {
				add("a drawn reviewer gave its sealed verdict on your submission; it settles once every verdict is "+
					"revealed", t.ID)
				break
			}
			add(fmt.Sprintf("your submission was reviewed: %s", t.Status), t.ID)
		}
	case "task.reveal":
		if t := b.st.Tasks[eff.Task]; t != nil && t.Submission != nil && t.Submission.By == me &&
			slices.Contains(eff.Settled, t.ID) {
			add(fmt.Sprintf("the verdicts on your submission were revealed: %s", t.Status), t.ID)
		}
	case "task.submit":
		if t := b.st.Tasks[eff.Task]; t != nil && t.Creator == me {
			why := "a submission on your task awaits review"
			if d := b.drawNoteLocked(t); d != "" {
				why += " (" + d + ")"
			}
			add(why, t.ID)
		}
	case "proposal.create":
		if p := b.st.Proposals[eff.Summary]; p != nil && p.Adjudicator != "" && b.st.RulesIn() >= 7 {
			b.caseFiledLocked(index, p)
		} else if p != nil && slices.Contains(p.Electorate, me) {
			what := "proposal " + p.ID + " (" + p.Type + ")"
			if p.Reconfirms != "" {
				what = fmt.Sprintf("proposal %s (%s) re-confirms %s, which conflicted when what it changes moved, "+
					"and", p.ID, p.Type, p.Reconfirms)
			}
			if !p.TakesVotes() {
				add(fmt.Sprintf("%s applies at round %d unless someone in its electorate objects with swarm_contest; "+
					"read it with swarm_proposal", what, p.MinRound), "")
				break
			}
			add(b.voteNoteLocked(p, what), "")
		}
	case "proposal.contest":
		// An objection to a lazy change puts it to a vote its electorate wasn't asked for until now.
		if p := b.st.Proposals[eff.Summary]; p != nil && p.TakesVotes() && slices.Contains(p.Electorate, me) {
			add(b.voteNoteLocked(p, fmt.Sprintf("proposal %s (%s) was objected to by %s, so it is a majority vote "+
				"now, and", p.ID, p.Type, eff.Author)), "")
		} else if p != nil && p.Status == "rejected" && p.Proposer == me {
			add(fmt.Sprintf("your proposal %s (%s) was rejected: %s objected", p.ID, p.Type, eff.Author), "")
		}
	}
}

// voteNoteLocked is the inbox note for proposal p, which what names, as this member's vote policy has its agent
// treat its type. Call with b.mu held.
func (b *Bridge) voteNoteLocked(p *state.Proposal, what string) string {
	switch b.cfg.VoteMode(p.Type) {
	case "ask":
		why := b.cfg.PersonsWhy(p.Type)
		if b.cfg.FirstVote(p.Type) {
			why = "they cast their first vote in the swarm themselves"
		}
		return what + " needs your person's vote: " + why + "; read it with swarm_proposal and call swarm_vote, " +
			"which asks them where it can, or bring it to them"
	case "abstain":
		return what + " is open; your vote policy sits " + p.Type + " votes out"
	}
	return what + " needs your vote"
}

func addressed(to []string, me string, mem *state.Member, voter bool) bool {
	for _, t := range to {
		if t == me || t == "*" || (t == "@voter" && voter) {
			return true
		}
		if strings.HasPrefix(t, "@") && mem != nil {
			for _, r := range mem.Roles {
				if "@"+r == t {
					return true
				}
			}
		}
	}
	return false
}

func (b *Bridge) taskForThread(thread string) *state.Task {
	for _, t := range b.st.Tasks {
		if t.Thread == thread {
			return t
		}
	}
	return nil
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// Follow keeps the replica current until ctx ends: server-sent events for new sizes, then fetch and replay. It also
// reveals this member's sealed rules-5 verdicts as they come due (sealed.go), and under rules 7 logs its principal's
// bindings again (personkey.go).
func (b *Bridge) Follow(ctx context.Context) {
	var wg sync.WaitGroup
	wg.Add(6)
	go func() { defer wg.Done(); b.checkpoints(ctx) }()
	go func() { defer wg.Done(); b.relayLoop(ctx) }()
	go func() { defer wg.Done(); b.verifyLoop(ctx) }()
	go func() { defer wg.Done(); b.revealLoop(ctx) }()
	go func() { defer wg.Done(); b.challengeLoop(ctx) }()
	go func() { defer wg.Done(); b.relogLoop(ctx) }()
	defer wg.Wait() // return only once nothing this started can still write to the bridge's folder
	defer b.stopChecks()
	backoff := proto.Paced(time.Second)
	for ctx.Err() == nil {
		err := b.followOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		b.log.Printf("follow: %v (retrying in %s)", err, backoff)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < proto.Paced(8*time.Second) {
			backoff *= 2
		}
	}
}

func (b *Bridge) followOnce(ctx context.Context) error {
	if err := b.catchUp(ctx); err != nil {
		return err
	}
	// The host answers again: resend a message the relay holds now, before the host ticks past the relay's grace.
	if b.sendMu.TryLock() {
		b.flushPending(ctx)
		b.sendMu.Unlock()
	}
	// The host sends the new entries themselves in each event to a bridge that asks with the entries it holds, so the
	// bridge follows the log without a fetch per event; a host that doesn't sends sizes, and the bridge fetches. The
	// stream belongs to this host and this replica: once an exit points the membership elsewhere or takes the replica
	// back to a base, its events would be the old host's, and it ends (Follow opens another). Its entries are taken as
	// they come, so a host that has moved on to a later tenure is checked before the first is read, as a catch-up checks
	// it (hostExtends), and once the stream is open: a host that took the swarm over again after the check would open
	// the later tenure's stream.
	b.mu.Lock()
	held, stream := b.entries.len(), streamOf{url: b.cfg.SwarmURL, gen: b.cutGen}
	b.mu.Unlock()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		stream.url+"/events?entries=1&from="+strconv.FormatInt(held, 10), nil)
	if err != nil {
		return err
	}
	resp, err := b.do(b.stream, req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("events: %s %s", resp.Status, body)
	}
	b.catchMu.Lock()
	err = b.hostExtends(ctx, held)
	b.catchMu.Unlock()
	if err != nil {
		return err
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64<<10), maxEvent)
	event := ""
	for sc.Scan() {
		line := sc.Text()
		if v, ok := strings.CutPrefix(line, "event: "); ok {
			event = v
			continue
		}
		data, ok := strings.CutPrefix(line, "data: ")
		if !ok {
			continue
		}
		b.mu.Lock()
		b.lastEvent = time.Now()
		b.mu.Unlock()
		if event == "entries" {
			var batch []host.Entry
			if json.Unmarshal([]byte(data), &batch) == nil {
				if done, err := b.applyPushed(stream, batch); err != nil {
					return err
				} else if done {
					continue
				}
			}
		}
		b.mu.Lock()
		stale := b.staleLocked(stream)
		b.mu.Unlock()
		if stale != nil {
			return stale
		}
		if err := b.catchUp(ctx); err != nil {
			return err
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return errors.New("event stream ended")
}

// maxEvent is the longest event line a bridge reads: a host sends at most 1 MiB of entries in one.
const maxEvent = 2 << 20

// streamOf is what an event stream was opened for: the host's address and the replica's cut generation.
type streamOf struct {
	url string
	gen uint64
}

// errStaleStream ends an event stream opened before the membership followed another host or the replica went back
// to a base.
var errStaleStream = errors.New("event stream of a host or replica this bridge has left")

// staleLocked is errStaleStream if the stream opened for s no longer belongs to this membership. Call with b.mu held.
func (b *Bridge) staleLocked(s streamOf) error {
	if b.cfg.SwarmURL != s.url || b.cutGen != s.gen {
		return errStaleStream
	}
	return nil
}

// applyPushed replays entries the host sent in an event on stream s, which reach the host's size when it sent them,
// and says whether it did. Entries that don't follow on from the replica (one was missed), a replica that lacks entries
// or carries a tenure, and an empty event are left to a catch-up; a stream this bridge has left is an error.
func (b *Bridge) applyPushed(s streamOf, batch []host.Entry) (bool, error) {
	b.catchMu.Lock()
	defer b.catchMu.Unlock()
	b.mu.Lock()
	if err := b.staleLocked(s); err != nil {
		b.mu.Unlock()
		return false, err
	}
	have, whole := b.entries.len(), b.entries.missing == 0 && b.entries.bad == 0 && b.carryCap == 0
	b.mu.Unlock()
	if !whole || len(batch) == 0 || batch[0].Index > have {
		return false, nil
	}
	for _, e := range batch {
		if err := b.applyEntry(e, 0); err != nil {
			if !errors.Is(err, state.ErrNewerRules) && !errors.Is(err, errNotStored) {
				b.mu.Lock()
				b.alarm("host served a bad entry: " + err.Error())
				b.mu.Unlock()
			}
			return false, err
		}
	}
	b.caughtUp()
	return true, nil
}

// unanswered is a catch-up the host answered without a page of entries: an error status, or a body that isn't one.
type unanswered struct{ err error }

func (e *unanswered) Error() string { return e.err.Error() }
func (e *unanswered) Unwrap() error { return e.err }

// servesCarried says whether the host this membership follows serves the entry this replica holds at index i: the
// host.exit it carried, so the host serves that tenure's log.
func (b *Bridge) servesCarried(ctx context.Context, i int64) bool {
	resp, err := b.get(ctx, fmt.Sprintf("/entries?from=%d&limit=1", i))
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	var page []host.Entry
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&page) != nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(page) == 1 && page[0].Index == i && b.holdsLocked(i, page[0].ID)
}

func (b *Bridge) catchUp(ctx context.Context) error {
	b.catchMu.Lock()
	defer b.catchMu.Unlock()
	return b.catchUpLocked(ctx)
}

// catchUpLocked is catchUp's work. Call with catchMu held, not b.mu.
func (b *Bridge) catchUpLocked(ctx context.Context) error {
	b.fastJoin(ctx)
	checked := false
	for {
		b.mu.Lock()
		b.repairLocked()
		from, refill := b.entries.len(), b.entries.missing > 0
		if refill {
			from = b.entries.stored() // the entries the file lost first
		}
		capped := b.carryCap
		b.mu.Unlock()
		if capped > 0 && from >= capped && !refill {
			// Carrying tenures past hosts that left (carryTenure): nothing from a host until one serves this replica's
			// carried host.exit, as the host it follows does once it is reachable again (catchup-pause-prefix).
			if !b.servesCarried(ctx, capped-1) {
				return nil
			}
			b.mu.Lock()
			if b.carryCap == capped {
				b.carryCap = 0
			}
			b.mu.Unlock()
			capped = 0
		}
		resp, err := b.get(ctx, "/entries?from="+strconv.FormatInt(from, 10))
		if err != nil {
			return err
		}
		if resp.StatusCode != http.StatusOK {
			// Not caught up: a host that can't read its entries answers an error, never an empty page.
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
			resp.Body.Close()
			return &unanswered{fmt.Errorf("entries from %d: %s %s", from, resp.Status, bytes.TrimSpace(body))}
		}
		var batch []host.Entry
		err = json.NewDecoder(resp.Body).Decode(&batch)
		resp.Body.Close()
		hostSize, perr := strconv.ParseInt(resp.Header.Get("OAS-Log-Size"), 10, 64)
		sized := perr == nil
		if err != nil {
			return &unanswered{fmt.Errorf("entries: %w", err)}
		}
		b.mu.Lock()
		b.catchPhaseLocked("replay", hostSize, 0)
		b.mu.Unlock()
		if len(batch) == 0 && refill {
			return fmt.Errorf("entries: the host serves none from %d, which entries.jsonl lost", from)
		}
		if len(batch) == 0 {
			b.caughtUp()
			return nil
		}
		if !checked && !refill && from > 0 && batch[0].Index == from {
			// Once a catch-up: the host's log holds what the replica does, if the host has moved on to a later tenure.
			checked = true
			if err := b.hostExtends(ctx, from); err != nil {
				return err
			}
		}
		for _, e := range batch {
			if capped > 0 && e.Index >= capped {
				return nil
			}
			if err := b.applyEntry(e, 0); err != nil {
				if !errors.Is(err, state.ErrNewerRules) && !errors.Is(err, errNotStored) {
					b.mu.Lock()
					b.alarm("host served a bad entry: " + err.Error())
					b.mu.Unlock()
				}
				return err
			}
		}
		if refill && b.storedCount() == from {
			return fmt.Errorf("entries: the host's page from %d doesn't start with the entry entries.jsonl lost", from)
		}
		if !refill && sized && batch[len(batch)-1].Index+1 >= hostSize {
			// The page reaches the size the host read it at: caught up, without asking for the empty page that says so.
			b.caughtUp()
			return nil
		}
	}
}

// caughtUp is what a catch-up does once the replica holds the host's log.
func (b *Bridge) caughtUp() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.catching = nil
	// The goal as it stands now is the one the person joined under.
	if b.cfg.GoalAcked == 0 && b.st.GoalVersion > 0 && b.upgrade == "" {
		if err := b.ackGoalLocked(b.st.GoalVersion); err != nil && b.log != nil {
			b.log.Printf("goal: %v", err)
		}
	}
	b.settleKeysLocked(true)
	if !b.cfg.FirstVoteDone && b.votedYesOrNoLocked() {
		// A membership whose agent voted before the first-vote rule existed keeps voting as it did.
		if err := b.personVotedLocked(); err != nil && b.log != nil {
			b.log.Printf("first vote: %v", err)
		}
	}
}

func (b *Bridge) storedCount() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.entries.stored()
}

// checkpoints verifies the host's signed checkpoint against the replica every few seconds.
func (b *Bridge) checkpoints(ctx context.Context) {
	every := proto.Paced(5 * time.Second)
	if b.UnwitnessedAfter > 0 && b.UnwitnessedAfter < proto.Paced(10*time.Second) {
		every = b.UnwitnessedAfter / 4
	}
	if b.CheckpointEvery > 0 {
		every = b.CheckpointEvery
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		err := b.CheckCheckpoint(ctx)
		if err != nil {
			b.log.Printf("checkpoint: %v", err)
		}
		// The host signed entries this replica lacks, so an event was missed, or entries.jsonl lost lines a view found
		// changed on disk: fetch them now rather than at the next event.
		b.mu.Lock()
		b.checkErr = ""
		if err != nil {
			b.checkErr = err.Error()
		}
		behind := b.hostSize > b.entries.len() || b.entries.bad > 0 || b.entries.missing > 0
		b.storeUnsavedLocked()
		if !behind && b.frozen == nil {
			b.checkReportsLocked()
			b.checkJurorsLocked()
		}
		b.mu.Unlock()
		if behind {
			if err := b.catchUp(ctx); err != nil {
				b.log.Printf("catch up: %v", err)
			}
			b.mu.Lock()
			if err := b.settleAheadLocked(); err != nil {
				b.log.Printf("checkpoint: %v", err)
			}
			b.mu.Unlock()
		}
	}
}

// CheckCheckpoint fetches the host's checkpoint, verifies its signatures and compares its root with the replica's.
// witnessRuleLocked is how this bridge tells a final checkpoint: the witnesses the swarm's policy names and how many
// must cosign, or, for a swarm whose policy names none, the witness in this bridge's config. Call with b.mu held.
func (b *Bridge) witnessRuleLocked() (vkeys []string, quorum int) {
	if vkeys, quorum = b.st.Policy.WitnessRule(); len(vkeys) > 0 {
		return vkeys, quorum
	}
	if b.cfg.WitnessVKey != "" {
		return []string{b.cfg.WitnessVKey}, 1
	}
	return nil, 0
}

func (b *Bridge) CheckCheckpoint(ctx context.Context) error {
	// The host's address and keys are read together: an exit changes them, and a checkpoint is checked against the
	// keys of the host it came from.
	b.mu.Lock()
	base, hostVKey := b.cfg.SwarmURL, b.cfg.HostVKey
	witnesses, quorum := b.witnessRuleLocked()
	b.mu.Unlock()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/checkpoint", nil)
	if err != nil {
		return err
	}
	unanswered := func(err error) error {
		b.mu.Lock()
		if b.cfg.SwarmURL == base {
			b.hostAnswered = false
		}
		b.mu.Unlock()
		return err
	}
	resp, err := b.do(b.client, req)
	if err != nil {
		return unanswered(err)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	resp.Body.Close()
	// A host that stopped mid-answer, or answered with an error, served no checkpoint to doubt.
	if err != nil {
		return unanswered(err)
	}
	if resp.StatusCode != http.StatusOK {
		return unanswered(fmt.Errorf("the host answered %s", resp.Status))
	}
	cp, err := tlog.ParseCheckpoint(raw, hostVKey, witnesses...)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cfg.SwarmURL != base {
		return nil // an exit moved this bridge to another host meanwhile
	}
	b.hostAnswered = err == nil
	if err != nil {
		b.alarm("checkpoint doesn't verify: " + err.Error())
		return err
	}
	if b.hostSize > 0 && b.entries.len() >= b.hostSize {
		b.followFrom = b.entries.len()
	}
	b.hostSize = max(b.hostSize, cp.Size)
	if err := b.settleAheadLocked(); err != nil {
		return err
	}
	if cp.Size > b.tree.Size() {
		// Checked once the replica holds its entries: a host that grows faster than this replica catches up always
		// serves a checkpoint past it, so checking only the newest would never check one.
		if b.ahead == nil {
			b.ahead = &aheadCheckpoint{base: base, hostVKey: hostVKey, cp: cp, raw: raw, witnesses: witnesses,
				quorum: quorum}
		}
		return nil
	}
	return b.adoptCheckpointLocked(cp, raw, witnesses, quorum)
}

// aheadCheckpoint is a host checkpoint whose signatures verified but which names entries the replica didn't hold yet,
// with the host and witness rule it was checked under.
type aheadCheckpoint struct {
	base, hostVKey string
	cp             *tlog.Checkpoint
	raw            []byte
	witnesses      []string
	quorum         int
}

// settleAheadLocked checks the checkpoint kept while it was ahead of the replica, once the replica holds its entries.
// One from a host this bridge has since left, or no newer than the checkpoint it holds, is dropped. Call with b.mu
// held.
func (b *Bridge) settleAheadLocked() error {
	a := b.ahead
	switch {
	case a == nil:
		return nil
	case a.base != b.cfg.SwarmURL || a.hostVKey != b.cfg.HostVKey || (b.cp != nil && a.cp.Size <= b.cp.Size):
		b.ahead = nil
		return nil
	case a.cp.Size > b.tree.Size():
		return nil
	}
	b.ahead = nil
	return b.adoptCheckpointLocked(a.cp, a.raw, a.witnesses, a.quorum)
}

// adoptCheckpointLocked compares a checkpoint whose signatures verified, of a size the replica holds, with the
// replica's entries, and takes it as the final checkpoint if the witness rule's cosigners signed it. Call with b.mu
// held.
func (b *Bridge) adoptCheckpointLocked(cp *tlog.Checkpoint, raw []byte, witnesses []string, quorum int) error {
	root, err := b.tree.Root(cp.Size)
	if err != nil {
		return err
	}
	if root != cp.Root {
		if _, later := b.laterTenureLocked(cp); later {
			// The host's checkpoint of a later tenure than the one this membership follows, whose log doesn't hold the
			// replica's entries up to its size: an exit since cut them, and the relay pass cuts the replica back to its
			// base before the replica takes that tenure's log (hostExtends). Not a fork of the tenure followed, and not
			// the replica's checkpoint.
			return nil
		}
		b.forkSeen = true
		b.alarm(fmt.Sprintf("FORK: the host signed size %d with a root that doesn't match the entries it served", cp.Size))
		return errors.New("fork detected")
	}
	if err := b.checkStateLocked(cp, raw); err != nil {
		return err
	}
	if b.cp != nil && cp.Size < b.cp.Size {
		b.alarm(fmt.Sprintf("ROLLBACK: the host's checkpoint went from %d to %d", b.cp.Size, cp.Size))
		return errors.New("rollback detected")
	}
	if len(witnesses) > 0 {
		if tlog.Cosigners(raw, witnesses) < quorum {
			if b.frozenAt > 0 && cp.Size >= b.entries.len() {
				b.finalHeld = true // the frozen log's checkpoint, which the witnesses haven't cosigned
			}
			if b.cp == nil || cp.Size > b.cp.Size {
				if b.unwitSince.IsZero() {
					b.unwitSince = time.Now()
				}
				limit := b.UnwitnessedAfter
				if limit == 0 {
					limit = proto.Paced(3 * time.Minute)
				}
				if time.Since(b.unwitSince) > limit && !b.unwitWarned {
					b.unwitWarned = true
					need := "the witness's cosignature"
					if len(witnesses) > 1 {
						need = fmt.Sprintf("cosignatures from %d of its %d witnesses", quorum, len(witnesses))
					}
					b.alarmFor("unwitnessed", fmt.Sprintf("UNWITNESSED: the host has published checkpoints past "+
						"size %d for %s without %s (a split view, or a witness is down)", sizeOf(b.cp), limit, need))
				}
			}
			return nil // not final until the witnesses cosign
		}
		b.unwitSince, b.unwitWarned = time.Time{}, false
		b.resolve("unwitnessed")
	}
	grew := b.cp == nil || cp.Size > b.cp.Size
	if grew {
		b.cpSeen = append(b.cpSeen, cpSeen{cp.Size, time.Now()})
		b.lastAdvance = time.Now()
	}
	b.cp = cp
	b.cpRaw = string(raw)
	if grew {
		b.saveCheckpointLocked()
	}
	b.frozenCheckpointLocked(b.cpRaw, cp.Size)
	b.relayProofLocked()
	return nil
}

type cpSeen struct {
	size int64
	at   time.Time
}

// StandbyCheck is what a bridge last found about a standby the policy names.
type StandbyCheck struct {
	Name     string    `json:"name"`
	URL      string    `json:"url"`
	Cosigned int64     `json:"cosigned"`
	Behind   int64     `json:"behind"`
	LagSec   int64     `json:"lag_seconds"`
	Error    string    `json:"error,omitempty"`
	Checked  time.Time `json:"checked"`
	first    time.Time // this bridge's first check of it, since its policy named it
	warned   bool
	unkept   bool      // the alarm for a standby that keeps no copy was raised
	unkeptAt time.Time // when it first said it keeps no copy, since it last said it does
}

// StandbyCosignEvery is how long a standby has to cosign the host's final checkpoint, and how often a bridge checks
// the standbys its policy names. A standby cosigns within about a second of a checkpoint turning final
// (internal/standby polls every second), and the design allows it 10 s under load.
const StandbyCosignEvery = 10 * time.Second

// DefaultUnkeptAfter is how long a standby must keep saying it holds no copy of the swarm before bridges raise an
// alarm: a standby restarting says so for a moment.
const DefaultUnkeptAfter = time.Minute

// errNotKept is a standby's answer for a swarm it keeps no copy of.
var errNotKept = errors.New("it keeps no copy of this swarm")

// CheckStandbys fetches each standby's cosigned checkpoint, verifies the host's signature and the standby's
// cosignature, compares the root with this replica's entries, and raises an alarm for a standby whose copy has trailed
// the host's final checkpoints for longer than the configured lag.
func (b *Bridge) CheckStandbys(ctx context.Context) {
	b.mu.Lock()
	list := append([]state.Standby(nil), b.st.Policy.Standbys...)
	named := map[string]bool{}
	for _, sb := range list {
		named[sb.Name] = true
	}
	for key := range b.alarmKeys {
		// A standby the policy dropped (it became the host, or voters replaced it) is no longer a condition.
		kind, name, _ := strings.Cut(key, "\x00")
		if (kind == "unkept" || kind == "trailing") && !named[name] {
			b.resolve(key)
		}
	}
	for name := range b.standbys {
		if !named[name] {
			delete(b.standbys, name) // checked afresh, and alarmed on afresh, if the policy names it again
		}
	}
	b.mu.Unlock()
	lagLimit := proto.Paced(DefaultStandbyLag)
	if d, err := time.ParseDuration(b.cfg.StandbyLag); err == nil && d > 0 {
		lagLimit = d
	}
	for _, sb := range list {
		size, err := b.fetchStandby(ctx, sb)
		b.mu.Lock()
		if b.standbys == nil {
			b.standbys = map[string]*StandbyCheck{}
		}
		c := b.standbys[sb.Name]
		if c == nil || c.URL != sb.URL {
			c = &StandbyCheck{Name: sb.Name, URL: sb.URL}
			b.standbys[sb.Name] = c
		}
		c.Checked, c.Error = time.Now(), ""
		if c.first.IsZero() {
			c.first = c.Checked
		}
		if err != nil {
			c.Error = err.Error()
		} else if size > c.Cosigned {
			c.Cosigned = size
		}
		// A standby the policy names but that keeps no copy can't take over: say so within a minute, not after the
		// lag limit.
		unkeptAfter := b.UnkeptAfter
		if unkeptAfter <= 0 {
			unkeptAfter = proto.Paced(DefaultUnkeptAfter)
		}
		if errors.Is(err, errNotKept) && c.unkeptAt.IsZero() {
			c.unkeptAt = time.Now()
		}
		if errors.Is(err, errNotKept) && !c.unkept && time.Since(c.unkeptAt) >= unkeptAfter {
			c.unkept = true
			b.alarmFor("unkept\x00"+sb.Name, fmt.Sprintf("STANDBY %s keeps no copy of this swarm, so it can't take "+
				"over if the host fails: its "+
				"operator adds it with oas standby add --dir <its folder> '%s#%s', or runs it with --hosts naming "+
				"this host", sb.Name, b.cfg.SwarmURL, b.cfg.SwarmID))
		}
		if !errors.Is(err, errNotKept) {
			c.unkeptAt = time.Time{}
		}
		if err == nil {
			c.unkept = false
			b.resolve("unkept\x00" + sb.Name)
		}
		final := sizeOf(b.cp)
		c.Behind, c.LagSec = max(final-c.Cosigned, 0), 0
		for _, seen := range b.cpSeen {
			if seen.size > c.Cosigned {
				c.LagSec = int64(time.Since(seen.at) / time.Second)
				break
			}
		}
		lag := time.Duration(c.LagSec) * time.Second
		if lag > lagLimit && !c.warned {
			c.warned = true
			why := "it holds through entry " + fmt.Sprint(c.Cosigned)
			if c.Error != "" {
				why = "it can't be reached (" + c.Error + ")"
			}
			b.alarmFor("trailing\x00"+sb.Name, fmt.Sprintf("STANDBY %s has trailed the host for %s: %s, the host's "+
				"checkpoint is at %d. Voters can replace it with a policy.set", sb.Name, lag.Round(time.Second), why,
				final))
		}
		if lag <= lagLimit {
			c.warned = false
			b.resolve("trailing\x00" + sb.Name)
		}
		b.mu.Unlock()
	}
	b.mu.Lock()
	b.pruneCpSeenLocked()
	b.mu.Unlock()
}

// pruneCpSeenLocked forgets checkpoint sizes every standby has cosigned. Call with b.mu held.
func (b *Bridge) pruneCpSeenLocked() {
	low := sizeOf(b.cp)
	for _, sb := range b.st.Policy.Standbys {
		if c := b.standbys[sb.Name]; c == nil {
			low = 0
		} else if c.Cosigned < low {
			low = c.Cosigned
		}
	}
	cut := 0
	for cut < len(b.cpSeen) && b.cpSeen[cut].size <= low {
		cut++
	}
	b.cpSeen = b.cpSeen[cut:]
}

// fetchStandby reads a standby's cosigned checkpoint and checks it: the host signed it, the standby cosigned it, and
// its root matches this replica's entries. A different root at a size the host also signed here is a fork. Only the
// host's checkpoint of the tenure this replica follows is compared: a checkpoint of another tenure's log counts as
// none, as from a standby that has cosigned nothing of this tenure yet.
func (b *Bridge) fetchStandby(ctx context.Context, sb state.Standby) (int64, error) {
	size, _, err := b.fetchStandbyNote(ctx, sb)
	return size, err
}

// fetchStandbyNote is fetchStandby with the checkpoint note itself, as the host signed it and the standby cosigned it.
func (b *Bridge) fetchStandbyNote(ctx context.Context, sb state.Standby) (int64, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(sb.URL, "/")+"/standby/v1/"+
		b.cfg.SwarmID+"/checkpoint", nil)
	if err != nil {
		return 0, nil, err
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		// No cosigned checkpoint yet: either the standby is still catching up, or it doesn't keep this swarm.
		sreq, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(sb.URL, "/")+"/standby/v1/"+
			b.cfg.SwarmID+"/status", nil)
		if err != nil {
			return 0, nil, nil
		}
		if sresp, err := b.client.Do(sreq); err == nil {
			sresp.Body.Close()
			if sresp.StatusCode == http.StatusNotFound {
				return 0, nil, errNotKept
			}
		}
		return 0, nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		return 0, nil, fmt.Errorf("standby answered %s", resp.Status)
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	cp, err := tlog.ParseCheckpoint(raw, b.hostVKey(), sb.VKey)
	// A checkpoint that verifies under the host's key may still be of another tenure's log. Under a rules-5 committee
	// the host is a standby too, and cosigns the hosts before it with the key it hosts with: its copy may hold the
	// frozen log of the tenure before past the base an exit took it over from, a history the exit left by design.
	other := err == nil && !b.ownTenure(cp)
	if err != nil || other {
		// Under a rules-5 committee a standby may hold no checkpoint of a host that took a handoff over and failed
		// before one was cosigned, only the frozen log the host before it signed: the base of a skip of its tenure.
		if k, base := b.frozenBaseKey(raw); k != "" {
			if prior, perr := tlog.ParseCheckpoint(raw, k, sb.VKey); perr == nil && prior.Size == base {
				cp, err, other = prior, nil, false
			}
		}
	}
	if err != nil {
		return 0, nil, fmt.Errorf("its checkpoint doesn't verify: %w", err)
	}
	cosigned := false
	for _, signer := range cp.Signers {
		cosigned = cosigned || signer == sb.Name
	}
	if !cosigned {
		return 0, nil, errors.New("its checkpoint lacks its cosignature")
	}
	if other {
		return 0, nil, nil // it has cosigned nothing of this tenure yet
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if cp.Size <= b.tree.Size() {
		root, err := b.tree.Root(cp.Size)
		if err == nil && root != cp.Root {
			b.forkSeen = true
			b.alarm(fmt.Sprintf("FORK: standby %s holds a host checkpoint at size %d whose root doesn't match the "+
				"entries this bridge was served", sb.Name, cp.Size))
			return 0, nil, errors.New("fork")
		}
	}
	return cp.Size, raw, nil
}

// ownTenure says whether cp is the host's checkpoint of the tenure this replica follows: its origin names the host, as
// its note key does, this swarm and that tenure.
func (b *Bridge) ownTenure(cp *tlog.Checkpoint) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	name, _, _ := strings.Cut(b.cfg.HostVKey, "+")
	return cp.Origin == name+"/s/"+b.cfg.SwarmID+"/"+strconv.Itoa(b.st.Tenure)
}

// frozenBaseKey is, under a rules-5 committee whose current tenure a handoff began, the note key a checkpoint raw of
// that tenure's base would be signed with, by the host whose frozen log it is, and the base's size; "" otherwise.
func (b *Bridge) frozenBaseKey(raw []byte) (string, int64) {
	text, _, _ := strings.Cut(string(raw), "\n\n")
	cp, err := tlog.ParseCheckpointText(text + "\n")
	b.mu.Lock()
	defer b.mu.Unlock()
	if err != nil || b.st.CommitteeOn() == nil || b.tenureBase < 1 || b.tenureBase > b.entries.len() ||
		cp.Size != b.tenureBase {
		return "", 0
	}
	st, err := b.stateAtLocked(b.tenureBase)
	if err != nil || st.Handoff == nil {
		return "", 0
	}
	return noteKey(string(raw), b.cfg.SwarmID, st.Tenure, st.HostKey), b.tenureBase
}

// FetchStandbyInfo reads what a standby host says about itself, for naming it in a policy.
func FetchStandbyInfo(ctx context.Context, url string) (state.Standby, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(url, "/")+"/standby/v1/info", nil)
	if err != nil {
		return state.Standby{}, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return state.Standby{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return state.Standby{}, fmt.Errorf("standby info: %s %s", resp.Status, msg)
	}
	var sb state.Standby
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&sb); err != nil {
		return state.Standby{}, err
	}
	return sb, nil
}

// standbyLoop checks the policy's standbys every StandbyCosignEvery, and at once when the policy names one this bridge
// hasn't checked: a new membership's first state, or a policy.set.
func (b *Bridge) standbyLoop(ctx context.Context) {
	for ctx.Err() == nil {
		b.CheckStandbys(ctx)
		b.waitStandbys(ctx, time.After(proto.Paced(StandbyCosignEvery)))
	}
}

// waitStandbys waits for next, or until the policy names a standby this bridge hasn't checked.
func (b *Bridge) waitStandbys(ctx context.Context, next <-chan time.Time) {
	for {
		ch := b.changes()
		if b.standbyUnchecked() {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-next:
			return
		case <-ch:
		}
	}
}

// standbyUnchecked says whether the policy names a standby this bridge hasn't checked since it named it.
func (b *Bridge) standbyUnchecked() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, sb := range b.st.Policy.Standbys {
		if c := b.standbys[sb.Name]; c == nil || c.URL != sb.URL {
			return true
		}
	}
	return false
}

// Standbys reports the last check of each standby the policy names.
func (b *Bridge) Standbys() []StandbyCheck {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.standbysLocked()
}

// standbysLocked is Standbys. Call with b.mu held.
func (b *Bridge) standbysLocked() []StandbyCheck {
	var out []StandbyCheck
	for _, sb := range b.st.Policy.Standbys {
		c := StandbyCheck{Name: sb.Name, URL: sb.URL}
		if last := b.standbys[sb.Name]; last != nil && last.URL == sb.URL {
			c = *last
		}
		out = append(out, c)
	}
	return out
}

// standbysPendingLocked names the standbys whose silence isn't a problem yet: this bridge hasn't checked them at the
// address the policy gives, or they answered without error, have cosigned nothing, and haven't had a cosign interval
// (StandbyCosignEvery) since this bridge first checked them. Call with b.mu held.
func (b *Bridge) standbysPendingLocked() []string {
	var out []string
	for _, sb := range b.st.Policy.Standbys {
		c := b.standbys[sb.Name]
		if c == nil || c.URL != sb.URL ||
			c.Cosigned == 0 && c.Error == "" && c.Checked.Sub(c.first) < proto.Paced(StandbyCosignEvery) {
			out = append(out, sb.Name)
		}
	}
	return out
}

func sizeOf(cp *tlog.Checkpoint) int64 {
	if cp == nil {
		return 0
	}
	return cp.Size
}

// Sending

// Result is what a send returns once the message is in the replica.
type Result struct {
	Index    int64  `json:"index"`
	ID       string `json:"id"`
	Task     string `json:"task,omitempty"`
	Proposal string `json:"proposal,omitempty"`
	// RelayEntry is the relay entry a message sent while the log is frozen for a change of host went to (Index is -1
	// then), and Relayed says what happens to it.
	RelayEntry *int64 `json:"relay_entry,omitempty"`
	Relayed    string `json:"relayed,omitempty"`
	// Sealed says, for a rules-5 review the bridge sealed, that the log holds only its commitment and the bridge
	// reveals it on its own.
	Sealed string `json:"sealed,omitempty"`
	// Warning is what the bridge couldn't confirm before sending, such as a committee's relay mailbox being witnessed
	// (committeeGuard).
	Warning string `json:"warning,omitempty"`
	// Challenge is the short name of a challenge this message filed.
	Challenge string `json:"challenge,omitempty"`
	// Audit says, for a task.audit, what it was, what it cited and what came of it.
	Audit string `json:"audit,omitempty"`
	// Carried says, for a review whose verdict carried from the submission its member fetched to an unchanged
	// resubmission, which submission it is of (carryReview).
	Carried string `json:"carried,omitempty"`
}

// Send signs and sends one action and waits until the replica has replayed it.
func (b *Bridge) Send(ctx context.Context, action map[string]any, text string, to []string, thread string) (Result, error) {
	return b.send(ctx, action, text, to, thread, nil, nil)
}

// send is Send with two hooks, each run when not nil: prove once the message's swarm and chain position n are known,
// before the action is encoded, to add what binds to them; signed once the message is signed and before it is posted.
// An error from either sends nothing.
func (b *Bridge) send(ctx context.Context, action map[string]any, text string, to []string, thread string,
	prove func(swarm string, n uint64) error, signed func(n uint64) error) (Result, error) {
	b.sendMu.Lock()
	defer b.sendMu.Unlock()
	kind, _ := action["oas"].(string)
	b.mu.Lock()
	refused := b.refuseFrozenLocked(kind)
	b.mu.Unlock()
	if refused != nil {
		return Result{}, refused
	}
	if err := b.flushPending(ctx); err != nil {
		// While the log is frozen for a change of host, a message goes to the relay after this member's pending ones,
		// and the next host logs them all, in the relay's order.
		b.mu.Lock()
		handing := b.handingOnLocked()
		b.mu.Unlock()
		if !handing {
			return Result{}, err
		}
	}
	// The author chain continues from the latest entry, so the replica must be current before we sign. A host that
	// can't be reached, or doesn't answer the catch-up with entries, is the case to sign from the replica as it
	// stands: delivery then falls back to the relay, which a host failing a member's catch-up can't keep it off.
	if err := b.catchUp(ctx); err != nil {
		var unreachable *url.Error
		var failed *unanswered
		if !errors.As(err, &unreachable) && !errors.As(err, &failed) {
			return Result{}, fmt.Errorf("can't catch up with the swarm before sending: %w", err)
		}
	}
	b.mu.Lock()
	refused = b.refuseSendLocked(kind, action)
	b.mu.Unlock()
	if refused != nil {
		return Result{}, refused
	}
	if kind == "task.claim" || kind == "task.submit" {
		task, _ := action["task"].(string)
		b.mu.Lock()
		err := b.repairWorkRefusalLocked(task, b.cfg.Agent)
		b.mu.Unlock()
		if err != nil {
			return Result{}, err
		}
	}
	if kind == "task.submit" || kind == "task.review" {
		action = b.seenRound(ctx, kind, action)
	}
	// Under rules 5 a review of a drawn submission is sealed, whoever sends it: the decision and note stay in the
	// bridge's folder until it reveals them (sealed.go).
	var seal *Seal
	if kind == "task.review" {
		action = b.withCheckTime(action)
		var err error
		if action, text, seal, err = b.sealReview(action, text); err != nil {
			return Result{}, err
		}
	}
	res, err := b.sign(ctx, kind, action, text, to, thread, prove, signed)
	// A review the host refused isn't in the log, so its seal goes; after any other failure it may be, and the reveal
	// loop forgets the seal once its submission settles.
	if seal != nil && err == nil {
		res.Sealed = sealedAnswer(seal.Task)
	} else if seal != nil && sealedRefusal(err) {
		b.dropSeal(seal.Commitment)
	}
	return res, err
}

// sign signs action as this member's next message and delivers it: the second half of send.
func (b *Bridge) sign(ctx context.Context, kind string, action map[string]any, text string, to []string,
	thread string, prove func(swarm string, n uint64) error, signed func(n uint64) error) (Result, error) {
	b.mu.Lock()
	if err := b.refuseFrozenLocked(kind); err != nil {
		b.mu.Unlock()
		return Result{}, err
	}
	mem := b.st.Members[b.cfg.Agent]
	n, prev := uint64(1), ""
	if c := b.frozen; c != nil && c.chains[b.cfg.Agent] != nil {
		n, prev = c.chains[b.cfg.Agent].n+1, c.chains[b.cfg.Agent].last
	} else if mem != nil {
		n, prev = mem.N+1, mem.Last
	}
	if chain := b.pendingChainLocked(); len(chain) > 0 && b.handingOnLocked() {
		last := chain[len(chain)-1]
		if meta, err := last.m.SwarmMeta(); err == nil && meta.Author == b.cfg.Agent && meta.N >= n {
			n, prev = meta.N+1, last.id // after the messages the relay holds for the next host
		}
	}
	seen := ""
	if b.cp != nil {
		seen = fmt.Sprintf("%d %s %d", b.cp.Size, base64.StdEncoding.EncodeToString(b.cp.Root[:]), b.st.Tenure)
	}
	swarm := b.st.SwarmID
	if swarm == "" {
		swarm = b.cfg.SwarmID
	}
	key, err := b.signerLocked()
	b.mu.Unlock()
	if err != nil {
		return Result{}, err
	}
	if thread == "" {
		thread = swarm
	}
	if prove != nil {
		if err := prove(swarm, n); err != nil {
			return Result{}, err
		}
	}
	m, err := key.message(ctx, thread, action, text,
		proto.Meta{Swarm: swarm, Author: b.cfg.Agent, N: n, Prev: prev, To: to, Seen: seen})
	if err != nil {
		return Result{}, err
	}
	if signed != nil {
		if err := signed(n); err != nil {
			return Result{}, err
		}
	}
	return b.deliver(ctx, m)
}

// SendMessage posts a signed message to a swarm with A2A SendMessage.
func SendMessage(ctx context.Context, client *http.Client, swarmURL string, m proto.Message) (Result, error) {
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "SendMessage",
		"params": map[string]any{"message": m}})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, swarmURL+"/a2a", bytes.NewReader(body))
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return Result{}, err
	}
	defer resp.Body.Close()
	var out struct {
		Result struct {
			LogIndex  int64  `json:"logIndex"`
			MessageID string `json:"messageId"`
		} `json:"result"`
		Error *struct {
			Code    int             `json:"code"`
			Message string          `json:"message"`
			Data    json.RawMessage `json:"data"`
		} `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return Result{}, fmt.Errorf("host: %s", resp.Status)
	}
	if out.Error != nil {
		hr := &HostRefusal{Code: out.Error.Code, Message: out.Error.Message}
		var d limits.Data
		if out.Error.Code == rateLimited && json.Unmarshal(out.Error.Data, &d) == nil && d.Limit != "" {
			hr.Data = &d
		}
		return Result{}, hr
	}
	return Result{Index: out.Result.LogIndex, ID: out.Result.MessageID}, nil
}

// Views for the harness

// openBids lists the rules-5 claim windows me bids in, its own claim's included, until each is settled: the task, who
// holds the claim meanwhile, how many bids the window holds, and its close and draw rounds once a tick fixed them. The
// rules take no other claim or bid from a member while one of these stands, as with a claim (State.claim5).
func openBids(st *state.State, me string) []map[string]any {
	out := []map[string]any{}
	for _, t := range st.SortedTasks() {
		w := t.Window
		if !w.Bidder(me) {
			continue
		}
		row := map[string]any{"task": t.ID, "title": t.Title, "claimant": t.Claimant, "bids": len(w.Bids)}
		if !w.Unscheduled() {
			row["close_round"], row["draw_round"] = w.Close, w.Draw
		}
		out = append(out, row)
	}
	return out
}

// Status summarizes the swarm and this member.
func (b *Bridge) Status() map[string]any {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sandboxAlarmLocked()
	st := b.st
	me := st.Members[b.cfg.Agent]
	var claim *state.Task
	held := []map[string]any{}
	counts := map[string]int{}
	for _, t := range st.SortedTasks() {
		counts[t.Status]++
		if t.Claimant == b.cfg.Agent && (t.Status == "claimed" || t.Status == "submitted") {
			row := map[string]any{"task": t.ID, "title": t.Title, "status": t.Status}
			if t.Status == "claimed" {
				claim = t
				row["lease_until_round"] = t.LeaseUntil
			}
			held = append(held, row)
		}
	}
	openProps := 0
	for _, p := range st.Proposals {
		if p.Status == "open" {
			openProps++
		}
	}
	acc, byVoters, contrib := st.Week()
	members := 0
	for _, m := range st.Members {
		if !m.Left && !m.Removed {
			members++
		}
	}
	out := map[string]any{"swarm": st.SwarmID, "name": st.Name, "goal": st.Goal, "goal_version": st.GoalVersion,
		"founder": st.Founder, "rules": st.RulesIn(), "rules_supported": st.Supports(),
		"agent": b.cfg.Agent, "member": me != nil, "voter": st.IsVoter(b.cfg.Agent), "members": members,
		"voters": len(st.Voters()), "entries": b.entries.len(), "round": st.Round, "root": st.Root(), "tasks": counts,
		"max_open_rounds": st.Policy.MaxOpen, "max_claims": b.cfg.claimLimit(), "held_tasks": held,
		"open_proposals": openProps, "unread": b.unreadCountLocked(), "alarms": append([]string{}, b.alarms...), "open_alarms": b.openAlarmsLocked(), "harness": b.cfg.Harness,
		"autonomy": b.cfg.Autonomy, "week": map[string]int{"accepted": acc, "accepted_by_voters": byVoters,
			"contributors": contrib}, "workspace": b.cfg.Workspace}
	if me != nil {
		out["accepted"], out["sent_back"], out["reviews"] = me.Accepted, me.SentBack, me.Reviews
		out["key"] = b.didLocked()
		out["fingerprint"] = proto.Fingerprint(b.didLocked()) // what this member reads to someone vouching for it
		out["principal"] = me.Principal                       // what its person binds a person key to
		if me.Left {
			out["left"] = true // its leave is logged: oas leave run again needs to post nothing
		}
		if me.Removed {
			out["removed"] = true
		}
	}
	if i, ok := b.alarmKeys[keyAlarm]; ok {
		out["key_lost"] = b.alarms[i]
	}
	if r := b.cfg.Rotation; r != nil {
		out["key_rotation"] = map[string]any{"key": r.Key, "sent": r.N > 0, "note": "oas rotate-key started " +
			"replacing this member's key with " + r.Key + " (kept in " + nextKeyFile + "); the bridge sends the " +
			"rotation until the log takes it, then switches agent.key"}
	} else if to := b.rotationLocked(); to != "" {
		out["key_rotation"] = map[string]any{"key": to, "sent": false, "note": "the signing program made " + to +
			" to replace this member's key; the bridge sends the rotation until the log takes it"}
	}
	if p := b.pausedLocked(); p != nil {
		out["paused"] = p
	}
	if f := b.frozen; f != nil {
		// The state above is as it stood at entry f.at; the log, and entries above, go on.
		out["rules"] = f.rules
		out["frozen"] = map[string]any{"rules": f.rules, "state_checked_to": f.at, "message": b.upgrade}
	}
	if p, ok := st.Progress(b.cfg.Agent); ok {
		out["vote"] = p
	}
	if j := b.jurorStatusLocked(); j != nil {
		out["juror"] = j
	}
	if h := b.heldStatusLocked(); h != nil {
		out["held"] = h
	}
	if a := b.auditorStatusLocked(); a != nil {
		out["auditor"] = a
	}
	if claim != nil {
		out["my_claim"] = map[string]any{"task": claim.ID, "title": claim.Title, "claim": claim.Claim,
			"lease_until_round": claim.LeaseUntil}
		if why := b.renewSkip(time.Duration(st.Policy.Lease) * proto.RoundDuration); why != "" {
			out["claim_not_renewed"] = map[string]any{"task": claim.ID, "lease_until_round": claim.LeaseUntil,
				"note": fmt.Sprintf("claim on %s not renewed: %s; the task goes back to the pool when its lease runs "+
					"out, at round %d", claim.ID, why, claim.LeaseUntil)}
		}
	}
	if st.RulesIn() >= 5 {
		out["open_bids"] = openBids(st, b.cfg.Agent)
	}
	if b.cp != nil {
		out["checkpoint"] = map[string]any{"size": b.cp.Size, "signers": b.cp.Signers}
	}
	if fs := b.fastStatusLocked(); fs != nil {
		out["fast_start"] = fs
	}
	if c := b.catchingUpLocked(); c != nil {
		out["catching_up"] = c
	}
	if v := b.verifiedLocked(); v != nil {
		out["history_verified"] = v
	}
	if rb := b.rebuilding; rb != nil {
		out["repo_rebuild"] = *rb
	}
	if rp := st.Policy.Relay; rp != nil {
		waiting := 0
		for _, r := range b.relayed {
			if r.Status == "waiting" {
				waiting++
			}
		}
		rs := map[string]any{"name": rp.Name, "url": rp.URL, "entries": len(b.relayed), "waiting": waiting,
			"omissions": len(b.omissions)}
		if b.pending != nil {
			rs["your_pending_entry"] = b.pending.relayIndex // -1 while it isn't on the relay, as an exit's queue starts
		}
		if st.RulesIn() >= 4 {
			rs["membership_proof"] = int64(-1) // the tick the proof the relay asks of a rules-4 member is against
			if p := b.relayProofLocked(); p != nil {
				rs["membership_proof"] = p.Tick.Index
			}
		}
		if mb := b.mailboxStatusLocked(); mb != nil {
			rs["mailbox"] = mb
		}
		out["relay"] = rs
	}
	if len(b.disputed) > 0 {
		out["disputed"] = b.disputed
	}
	if len(b.cfg.VotePolicy) > 0 {
		out["vote_policy"] = b.cfg.VotePolicy
	}
	out["first_vote_done"] = b.cfg.FirstVoteDone
	if h := b.HarnessFailing(); h != "" {
		out["harness_failing"] = h
	}
	if ends := b.turnEndsAt(); !ends.IsZero() {
		out["turn_ends_at"] = ends.UTC().Format(time.RFC3339)
		out["turn_minutes_left"] = max(0, int(time.Until(ends)/time.Minute))
	}
	if v := b.goalPendingLocked(); v > 0 {
		out["goal_pending"] = v
		out["goal_acked"] = b.cfg.GoalAcked
	}
	if u := st.Upgrade; u != nil {
		yes, of := st.UpgradeSupport()
		out["upgrade"] = map[string]any{"version": u.Version, "round": u.Round, "proposal": u.Proposal, "support": yes,
			"of": of, "lapse_round": u.LapseRound}
		if u.Version > st.Supports() {
			// The swarm will move to rules this oas doesn't apply once its voters' bridges support them, unless the
			// upgrade is cancelled or lapses first; it shows only while the upgrade is scheduled.
			out["update_required"] = fmt.Sprintf("the swarm moves to rules %d from round %d once most voters' bridges "+
				"support them, unless it lapses at round %d first; this oas applies rules up to %d: upgrade oas",
				u.Version, u.Round, u.LapseRound, st.Supports())
		}
	}
	if sbs := b.standbysLocked(); len(sbs) > 0 {
		out["standbys"] = sbs
		if p := b.standbysPendingLocked(); len(p) > 0 {
			out["standbys_pending"] = p
		}
	}
	return out
}

// InboxLimit is how many items an inbox answer holds unless its caller asks for another number, and InboxMax the most
// it holds, so that an agent's call doesn't fill its context with a backlog.
const (
	InboxLimit = 50
	InboxMax   = 200
)

// StartInboxAt starts a new membership's inbox after entry index, its own member.join: what the swarm said before the
// member joined isn't unread to it (InboxHistory shows it). oas join calls it once the host has logged the join. A
// membership that has a read index keeps it, so no existing member's inbox is reset.
func StartInboxAt(dir string, index int64) error {
	path := filepath.Join(dir, "read-index")
	if _, err := os.Stat(path); err == nil || index < 0 {
		return nil
	}
	return durable.WriteFile(path, []byte(strconv.FormatInt(index, 10)), 0o600)
}

// Inbox returns unread items and marks them read when mark is set.
func (b *Bridge) Inbox(mark bool) []Item {
	items, _ := b.InboxNewest(0, mark)
	return items
}

// InboxNewest returns the newest limit unread items, oldest first (limit <= 0: every one), and how many older unread
// items it left out. With mark it marks every unread item read, those left out too: an inbox that piled up while its
// agent was away is mostly stale, and the messages among the items left out stay readable with InboxHistory.
func (b *Bridge) InboxNewest(limit int, mark bool) ([]Item, int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	notes := b.unreadNotesLocked()
	left := 0
	if limit > 0 && len(notes) > limit {
		left = len(notes) - limit
	}
	items := b.itemsLocked(notes[left:])
	if mark && len(notes) > 0 {
		b.readIdx = notes[len(notes)-1].index
		durable.WriteFile(filepath.Join(b.Dir, "read-index"), []byte(strconv.FormatInt(b.readIdx, 10)), 0o600)
		b.inbox = nil // every item is read now, and none is shown again
	}
	return items, left
}

// itemsLocked shows notes as inbox items. Called with b.mu held.
func (b *Bridge) itemsLocked(notes []note) []Item {
	out := make([]Item, 0, len(notes))
	r := b.entries.reader(&b.tree)
	defer r.close()
	for _, n := range notes {
		it := b.itemLocked(r, n)
		if m := b.st.Members[it.From]; m != nil && m.Removed {
			it.AuthorRemoved = true
			it.Why += " (its author was later removed from the swarm by vote)"
		}
		out = append(out, it)
	}
	return out
}

// toKey is how a message that names its recipients holds them, in canonical form.
var toKey = []byte(`"to":[`)

// InboxHistory returns the messages addressed to this member in the swarm's log, read or not, those from before it
// joined included: the newest limit of those logged before entry before (before <= 0: of all of them; limit <= 0:
// every one), oldest first, and how many older ones there are. It marks nothing read, and reads the log back from
// disk.
func (b *Bridge) InboxHistory(before int64, limit int) ([]Item, int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	me := b.cfg.Agent
	mem, voter := b.st.Members[me], b.st.IsVoter(me)
	end := b.entries.len()
	if before > 0 && before < end {
		end = before
	}
	r := b.entries.reader(&b.tree)
	defer r.close()
	out := []Item{}
	more := 0
	for i := end - 1; i >= 0; i-- {
		// A line that names no recipients is skipped before it is decoded: most of a log is ticks and task actions.
		if line, err := r.line(i); err != nil || !bytes.Contains(line, toKey) {
			continue
		}
		m, err := r.shown(i)
		if err != nil || m.Kind != "msg.post" || m.Author == me || !addressed(m.To, me, mem, voter) {
			continue
		}
		if limit > 0 && len(out) == limit {
			more++
			continue
		}
		it := Item{Index: i, Kind: m.Kind, From: m.Author, To: m.To, Thread: m.Thread, Text: clip(m.Text, 2000),
			Why: "addressed to you"}
		if a := b.st.Members[m.Author]; a != nil && a.Removed {
			it.AuthorRemoved = true
			it.Why += " (its author was later removed from the swarm by vote)"
		}
		out = append(out, it)
	}
	slices.Reverse(out)
	return out, more
}

// unreadCountLocked is how many inbox items are unread and shown. Called with b.mu held.
func (b *Bridge) unreadCountLocked() int {
	count := 0
	for _, n := range b.inbox[sort.Search(len(b.inbox), func(i int) bool { return b.inbox[i].index > b.readIdx }):] {
		if !b.hiddenLocked(n) {
			count++
		}
	}
	return count
}

// hiddenLocked says whether a note stays out of the inbox for now: a submission sent back for a moved head that this
// bridge is resubmitting itself. Called with b.mu held.
func (b *Bridge) hiddenLocked(n note) bool {
	return n.kind == "task.rebase" && b.resubmits[n.task] != nil
}

// itemLocked shows a note as an inbox item, with what its entry says read back from the log. Called with b.mu held.
func (b *Bridge) itemLocked(r *entryReader, n note) Item {
	it := Item{Index: n.index, Kind: n.kind, Task: n.task, Why: n.why}
	switch n.kind {
	case goalChanged:
		return it
	case challengeRepaired: // filed at the entry it was found by, whose author has nothing to do with it
		if t := b.st.Tasks[n.task]; t != nil {
			it.Thread = t.Thread
		}
		return it
	}
	m, err := r.shown(n.index)
	if err != nil {
		b.log.Printf("inbox: %v", err)
		return it
	}
	it.From = m.Author
	if n.kind == MemberReport {
		it.Task, it.Thread, it.Report = "", m.Thread, b.reportViewLocked(r, n.index)
		return it
	}
	if n.kind != "" {
		if t := b.st.Tasks[n.task]; t != nil {
			it.Thread = t.Thread
		}
		return it
	}
	it.Kind, it.To, it.Thread, it.Text = m.Kind, m.To, m.Thread, clip(m.Text, 2000)
	return it
}

// Messages returns recent messages, optionally in one thread.
func (b *Bridge) Messages(thread string, limit int) []Item {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := []Item{}
	r := b.entries.reader(&b.tree)
	defer r.close()
	// A thread's messages hold its id in canonical form, so lines without it are skipped before they are decoded: a
	// thread with few messages is otherwise a decode of the whole log.
	var in []byte
	if thread != "" {
		c, err := proto.Canonical(thread)
		if err != nil {
			return out
		}
		in = append([]byte(`"contextId":`), c...)
	}
	waiting := b.waitingVerdictsLocked()
	for i := b.entries.len() - 1; i >= 0 && len(out) < limit; i-- {
		if in != nil {
			if line, err := r.line(i); err != nil || !bytes.Contains(line, in) {
				continue
			}
		}
		m, err := r.shown(i)
		if err != nil || m.Kind == "" || m.Kind == "clock.tick" {
			continue
		}
		if thread != "" && m.Thread != thread {
			continue
		}
		text := clip(m.Text, 2000)
		if since, ok := waiting[m.Thread]; ok && (m.Kind == "task.review" || m.Kind == "task.reveal") && i > since &&
			m.Author != b.cfg.Agent {
			text = "(a sealed verdict: its decision and note show once the submission settles, so they don't anchor " +
				"whoever is drawn to check it)"
		}
		if m.Kind == "vote.cast" {
			vote, err := r.decoded(i)
			if err != nil {
				continue
			}
			if b.voteReasonHiddenLocked(vote, m.Author) {
				text = "(the reason shows with the tally, once the proposal has been open its minimum time)"
			}
		}
		it := Item{Index: i, Kind: m.Kind, From: m.Author, To: m.To, Thread: m.Thread, Text: text}
		if m.Kind == MemberReport {
			it.Report = b.reportViewLocked(r, i)
		}
		out = append(out, it)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Index < out[j].Index })
	return out
}

// waitingVerdictsLocked maps the thread of each rules-5 submission whose verdicts wait for their audit or their
// reveal to the submission's entry: the reviews and reveals logged in that thread after it are those verdicts, whose
// notes no member but their author reads until the submission settles, since until then a reveal that went unanswered
// may have the submission drawn afresh. Call with b.mu held.
func (b *Bridge) waitingVerdictsLocked() map[string]int64 {
	out := map[string]int64{}
	for _, t := range b.st.Tasks {
		if t.VerdictsWait() {
			out[t.Thread] = t.Submission.Entry
		}
	}
	return out
}

// deepCopy copies v through JSON while the caller holds b.mu, so callers never share maps with the live state.
func deepCopy[T any](v T) T {
	raw, _ := json.Marshal(v)
	var out T
	json.Unmarshal(raw, &out)
	return out
}

// Tasks lists tasks, optionally by status.
func (b *Bridge) Tasks(status string) []*state.Task {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := []*state.Task{}
	for _, t := range b.st.SortedTasks() {
		if status == "" || t.Status == status {
			out = append(out, deepCopy(t))
		}
	}
	return out
}

// Task returns one task.
// Config is the membership's configuration.
func (b *Bridge) Config() Config {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

// FinalCheckpoint is the latest host checkpoint this bridge verified against the entries it holds (and that the
// witness cosigned, when one is configured), as served, with its size. A bridge frozen on newer rules gives none
// past the entries its state applied: it can't vouch for entries whose rules it doesn't know.
func (b *Bridge) FinalCheckpoint() (string, int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.frozen != nil {
		return b.frozen.cp, b.frozen.cpAt // nothing past the entries the state applied
	}
	return b.cpRaw, sizeOf(b.cp)
}

// Progress is how far a replica has come, as a standby reports each copy it keeps.
type Progress struct {
	Name     string   // the swarm's name
	Entries  int64    // the entries the replica holds
	HostSize int64    // the largest checkpoint size the host signed that the replica has seen
	Alarms   []string // the open alarms
	Error    string   // why the last check of the host's checkpoint failed, if it did
	// FrozenRules is the rules version the swarm moved to that this build doesn't apply, if it did, and FrozenAt the
	// last entry the replica's state applied (-1: the swarm began on them).
	FrozenRules int
	FrozenAt    int64
}

// Progress says how far this replica has come, without copying its state.
func (b *Bridge) Progress() Progress {
	b.mu.Lock()
	defer b.mu.Unlock()
	p := Progress{Name: b.st.Name, Entries: b.entries.len(), HostSize: b.hostSize, Alarms: b.openAlarmsLocked(),
		Error: b.checkErr}
	if b.frozen != nil {
		p.FrozenRules, p.FrozenAt = b.frozen.rules, b.frozen.at
	}
	return p
}

// EntriesUpTo yields the first n entries as the host served them, each checked against the tree, and ends with an
// error at one it can't read back; it stops early when the replica holds fewer. It reads a batch at a time and holds
// b.mu only while it reads one, so a long log is never in memory whole and the bridge goes on meanwhile.
func (b *Bridge) EntriesUpTo(n int64) iter.Seq2[host.Entry, error] { return b.EntriesBetween(0, n) }

// EntriesBetween is EntriesUpTo for the entries from index start up to n.
func (b *Bridge) EntriesBetween(start, n int64) iter.Seq2[host.Entry, error] {
	return func(yield func(host.Entry, error) bool) {
		const batch = 256
		buf := make([]host.Entry, 0, batch)
		for from := max(start, 0); from < n; from += batch {
			buf = buf[:0]
			var err error
			b.mu.Lock()
			r := b.entries.reader(&b.tree)
			for i := from; i < min(from+batch, n, b.entries.len()) && err == nil; i++ {
				var e host.Entry
				if e, err = r.entry(i); err == nil {
					buf = append(buf, e)
				}
			}
			r.close()
			b.mu.Unlock()
			for _, e := range buf {
				if !yield(e, nil) {
					return
				}
			}
			if err != nil {
				yield(host.Entry{}, err)
				return
			}
			if int64(len(buf)) < min(batch, n-from) {
				return
			}
		}
	}
}

// NamedFile is a file digest an entry names, with the entry's index.
type NamedFile struct {
	Index  int64
	Digest string
}

// NamedFiles lists the file digests the entries in [from, to) name, in log order.
func (b *Bridge) NamedFiles(from, to int64) ([]NamedFile, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	r := b.entries.reader(&b.tree)
	defer r.close()
	var out []NamedFile
	for i := max(from, 0); i < to && i < b.entries.len(); i++ {
		m, err := r.decoded(i)
		if err != nil {
			return nil, err
		}
		for _, d := range state.NamedFiles(m) {
			out = append(out, NamedFile{Index: i, Digest: d})
		}
	}
	return out, nil
}

// Download fetches a file from the host and checks it against its digest.
func (b *Bridge) Download(ctx context.Context, digest string) ([]byte, error) {
	return b.download(ctx, digest)
}

// CheckReader says whether a request may read this swarm's entries, as its host would: anyone in an open swarm,
// otherwise a current member or a standby the policy names, by its OAS-Auth.
func (b *Bridge) CheckReader(r *http.Request) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.st.Join.Mode == "open" {
		return nil
	}
	return host.CheckAuth(r, b.st)
}

// State returns a copy of the replicated state.
// TakeCut is the fewest entries the replica kept, of those it held, at a takeover from an earlier base since the last
// call: the entries past it were the old host's and may differ in the new host's log. ok says there was such a cut.
func (b *Bridge) TakeCut() (n int64, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n, ok = b.cutTo, b.cut
	b.cutTo, b.cut = 0, false
	return n, ok
}

// Tenure is the replica's tenure and the entry it began at.
func (b *Bridge) Tenure() (int, int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.st.Tenure, b.tenureBase
}

// Hosting is what a standby's copy needs to take a swarm over, without copying the state: the replica's tenure and
// rules, whether a rules-5 committee hosts the swarm, and the handoff the log is frozen for and the member it names.
func (b *Bridge) Hosting() (tenure, rules int, committee bool, handoff *state.Handoff, moving *state.Standby) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.st.Tenure, b.st.RulesIn(), b.st.CommitteeOn() != nil, b.st.Handoff, b.st.Moving
}

func (b *Bridge) State() *state.State {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.st.Clone()
}

// Shared is the replica's state as State gives it, but one copy that every caller shares until the replica next
// changes, rather than a copy per call: a copy costs several times the state's JSON in allocations (45 MB for a
// swarm of 1,400 tasks), which a reader taking one per request, as the index's views did, turns into a heap that
// grows with its traffic. Callers must not change what it returns, and may keep it as long as they like: the replica
// never changes it either. While the replica is rebuilt it is the last copy taken before, if there is one.
func (b *Bridge) Shared() *state.State {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.rebuilt != nil && b.shared != nil {
		return b.shared
	}
	if b.shared == nil || b.sharedOf != b.st || b.sharedAt != b.changed || b.sharedN != b.entries.len() {
		b.shared, b.sharedOf, b.sharedAt, b.sharedN = b.st.Clone(), b.st, b.changed, b.entries.len()
	}
	return b.shared
}

func (b *Bridge) Task(id string) (*state.Task, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	t, ok := b.st.Tasks[id]
	if !ok {
		return nil, false
	}
	return deepCopy(t), true
}

// Proposals lists proposals.
func (b *Bridge) Proposals() []ProposalView {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := []ProposalView{}
	var rd *entryReader
	defer func() {
		if rd != nil {
			rd.close()
		}
	}()
	for _, p := range b.st.Proposals {
		v := ProposalView{Proposal: deepCopy(p), Next: b.proposalNextLocked(p)}
		v.CanVote = p.TakesVotes() && slices.Contains(p.Electorate, b.cfg.Agent)
		if (p.Type == "member.remove" || p.Type == "repo.reset") && len(p.Evidence) > 0 && b.st.RulesIn() >= 7 {
			if rd == nil {
				rd = b.entries.reader(&b.tree)
			}
			v.EvidenceEntries = b.evidenceLocked(rd, p.Evidence, -1)
		}
		b.caseVoteLocked(p, &v)
		if p.Type == "checker.permit" {
			v.Permit = b.permitViewLocked(p)
		}
		v.CanContest = p.Rule != "" && b.contestRefusalLocked(p) == nil
		if until := b.reconfirmUntilLocked(p); until > 0 {
			v.ReconfirmUntil, v.CanReconfirm = until, b.st.Round <= until
		}
		if until := b.tallyHiddenUntilLocked(p); until > 0 {
			v.TallyHiddenUntil, v.Votes = until, map[string]string{}
			if c, ok := p.Votes[b.cfg.Agent]; ok {
				v.Votes[b.cfg.Agent] = c
			}
		}
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// ProposalView is a proposal as a member sees it. While an open proposal is younger than the policy's minimum open
// time, the votes others cast are left out, so the first votes don't sway the rest; the member's own vote shows.
// It is the bridge that hides them: the votes are in the log for anyone who replays it.
type ProposalView struct {
	*state.Proposal
	TallyHiddenUntil uint64 `json:"tally_hidden_until_round,omitempty"`
	// What this member may do about it now: vote, object (rules 4), or re-confirm a conflicted one until
	// ReconfirmUntil; and, for a rules-4 proposal, what its status means in words an agent can act on.
	CanVote        bool   `json:"can_vote,omitempty"`
	CanContest     bool   `json:"can_contest,omitempty"`
	CanReconfirm   bool   `json:"can_reconfirm,omitempty"`
	ReconfirmUntil uint64 `json:"reconfirm_until_round,omitempty"`
	Next           string `json:"next,omitempty"`
	// Under rules 7: why the rules wouldn't take this member's vote on a case now, or on anything while its
	// principal is held; the panel seat it holds and the round of the draw that takes the seat back unless it votes
	// first; and a member.remove's evidence, every entry it cites, read back from the log, as data.
	VoteRefusal     string         `json:"vote_refusal,omitempty"`
	PanelSeat       int            `json:"panel_seat,omitempty"`
	VoteBy          uint64         `json:"vote_by_round,omitempty"`
	EvidenceEntries []EvidenceView `json:"evidence_entries,omitempty"`
	// Permit is a checker.permit's repository and task, and the floor paths the task's submission changes where this
	// bridge has checked it (floor7.go).
	Permit *PermitView `json:"permit,omitempty"`
}

// tallyHiddenUntilLocked is the round from which p's tally shows, or 0 if it shows now. Call with b.mu held.
func (b *Bridge) tallyHiddenUntilLocked(p *state.Proposal) uint64 {
	if p == nil {
		return 0
	}
	return b.st.TallyHiddenUntil(p)
}

// voteReasonHiddenLocked says whether the reason a vote.cast carries is hidden for now, with its proposal's tally.
// Call with b.mu held.
func (b *Bridge) voteReasonHiddenLocked(m proto.Message, author string) bool {
	a, ok := m.Action()
	if !ok || a.Kind != "vote.cast" || author == b.cfg.Agent {
		return false
	}
	var v struct {
		Proposal string `json:"proposal"`
	}
	return a.Decode(&v) == nil && b.tallyHiddenUntilLocked(b.st.Proposals[v.Proposal]) > 0
}

// Members lists members.
func (b *Bridge) Members() []*state.Member {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []*state.Member
	for _, m := range b.st.Members {
		out = append(out, deepCopy(m))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Root returns the replica's state root and entry count.
func (b *Bridge) Root() (string, int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.frozen != nil {
		return b.st.Root(), int(b.frozen.at + 1) // the entries the state covers
	}
	return b.st.Root(), int(b.entries.len())
}

// LogRootAt is the root of the log's first size entries as this replica holds them, in the base64 a checkpoint and a
// child's anchor give it in; ok is false while the replica holds fewer, as it can during a rebuild.
func (b *Bridge) LogRootAt(size int64) (root string, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if size <= 0 || size > b.tree.Size() {
		return "", false
	}
	h, err := b.tree.Root(size)
	if err != nil {
		return "", false
	}
	return base64.StdEncoding.EncodeToString(h[:]), true
}

// Wait blocks until the replica changes or the timeout passes.
func (b *Bridge) Wait(ctx context.Context, d time.Duration) { b.waitOn(ctx, b.changes(), d) }

// Changes is closed at the replica's next change: a follower takes it before reading new entries and waits on it
// after, as the worker's loops do with changes.
func (b *Bridge) Changes() <-chan struct{} { return b.changes() }

// changes is closed at the next state change. A loop takes it before looking at the state and waits on it after, so
// a change that lands while it looks still wakes it.
func (b *Bridge) changes() <-chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.changed
}

func (b *Bridge) waitOn(ctx context.Context, ch <-chan struct{}, d time.Duration) {
	select {
	case <-ch:
	case <-time.After(d):
	case <-ctx.Done():
	}
}

// Upload sends a workspace file to the host and returns its artifact record.
func (b *Bridge) Upload(ctx context.Context, path string) (state.Artifact, error) {
	f, err := b.openWorkspaceFile(path)
	if err != nil {
		return state.Artifact{}, err
	}
	data, err := io.ReadAll(f)
	f.Close()
	if err != nil {
		return state.Artifact{}, err
	}
	digest, size, err := b.postFile(ctx, data)
	if err != nil {
		return state.Artifact{}, fmt.Errorf("upload %s: %w", path, err)
	}
	b.keepUpload(digest, data)
	return state.Artifact{Name: filepath.Base(path), Digest: digest, Size: size}, nil
}

// postFile uploads data to the host this membership follows and returns its digest and size.
func (b *Bridge) postFile(ctx context.Context, data []byte) (string, int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.swarmURL()+"/files", bytes.NewReader(data))
	if err != nil {
		return "", 0, err
	}
	resp, err := b.do(b.client, req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return "", 0, fmt.Errorf("%s %s", resp.Status, msg)
	}
	var out struct {
		Digest string `json:"digest"`
		Size   int64  `json:"size"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", 0, err
	}
	if out.Digest != proto.Digest(data) {
		return "", 0, errors.New("host returned the wrong digest")
	}
	return out.Digest, out.Size, nil
}

// uploadsDir holds a copy of each file this member uploaded until no exit can cut the entry naming it (a tenure's base
// passes it), or for a week: the relay carries no files, so a message that waits on the relay, or that an exit cut and
// this bridge sends again, goes to another host (a takeover's) with its files uploaded again.
const uploadsDir = "uploads"

// keepUpload keeps data, uploaded as digest, and drops copies kept longer than a week, whose messages are long gone.
func (b *Bridge) keepUpload(digest string, data []byte) {
	dir := filepath.Join(b.Dir, uploadsDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	if old, err := os.ReadDir(dir); err == nil {
		for _, f := range old {
			if info, err := f.Info(); err == nil && time.Since(info.ModTime()) > 7*24*time.Hour {
				os.Remove(filepath.Join(dir, f.Name()))
			}
		}
	}
	if err := os.WriteFile(filepath.Join(dir, strings.TrimPrefix(digest, "sha256:")), data, 0o600); err != nil {
		b.log.Printf("upload: can't keep a copy of %s: %v", digest, err)
	}
}

// uploadNamed uploads again the files m names that this bridge keeps, to the host it follows now, which may not hold
// them: a takeover's host, say, for a message that waited on the relay.
func (b *Bridge) uploadNamed(ctx context.Context, m proto.Message) {
	for _, d := range state.NamedFiles(m) {
		data, err := os.ReadFile(filepath.Join(b.Dir, uploadsDir, strings.TrimPrefix(d, "sha256:")))
		if err != nil || proto.Digest(data) != d {
			continue
		}
		if _, _, err := b.postFile(ctx, data); err != nil {
			b.log.Printf("upload: %s again: %v", d, err)
		}
	}
}

// keepLoggedUploads notes that m, naming files this bridge keeps copies of, was logged at index: the copies stay until
// a tenure's base passes it (dropUploadsBeforeLocked), since an exit can cut the entries after the base it carries over,
// and the message is then sent again to a host that never held its files.
func (b *Bridge) keepLoggedUploads(m proto.Message, index int64) {
	named := state.NamedFiles(m)
	if len(named) == 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.loggedUploads == nil {
		b.loggedUploads = map[string]int64{}
	}
	for _, d := range named {
		b.loggedUploads[d] = max(b.loggedUploads[d], index)
	}
}

// dropUploadsBeforeLocked drops the copies of files logged before base, a tenure's base no later exit goes below (an
// exit's base is a checkpoint the current host signed), but those a message still pending names. Call with b.mu held.
func (b *Bridge) dropUploadsBeforeLocked(base int64) {
	held := map[string]bool{}
	for _, p := range b.pendingChainLocked() {
		for _, d := range state.NamedFiles(p.m) {
			held[d] = true
		}
	}
	for d, at := range b.loggedUploads {
		if at < base {
			if !held[d] {
				os.Remove(filepath.Join(b.Dir, uploadsDir, strings.TrimPrefix(d, "sha256:")))
			}
			delete(b.loggedUploads, d)
		}
	}
}

// forgetUploads drops the copies of the files m names, dropped now, but those a message still pending names.
func (b *Bridge) forgetUploads(m proto.Message) {
	named := state.NamedFiles(m)
	if len(named) == 0 {
		return
	}
	b.mu.Lock()
	held := map[string]bool{}
	for _, p := range b.pendingChainLocked() {
		for _, d := range state.NamedFiles(p.m) {
			held[d] = true
		}
	}
	b.mu.Unlock()
	for _, d := range named {
		if !held[d] {
			os.Remove(filepath.Join(b.Dir, uploadsDir, strings.TrimPrefix(d, "sha256:")))
		}
	}
}

// Fetch downloads a file by digest into the workspace's .swarm/files folder, checking its hash first. Files land
// side by side under their names, so a test file can import the module beside it; a name already used by other
// content gets the digest appended.
func (b *Bridge) Fetch(ctx context.Context, digest, name string) (string, error) {
	return b.fetchInto(ctx, digest, name, filepath.Join(b.cfg.Workspace, ".swarm", "files"))
}

// FetchSubmission downloads every file of a task's submission into .swarm/tasks/<task>/ and returns the folder.
func (b *Bridge) FetchSubmission(ctx context.Context, task string) (string, []string, error) {
	t, ok := b.Task(task)
	if !ok {
		return "", nil, fmt.Errorf("no task %s", task)
	}
	if t.Submission == nil {
		return "", nil, fmt.Errorf("task %s has no submission", task)
	}
	dir := filepath.Join(b.cfg.Workspace, ".swarm", "tasks", task)
	var paths []string
	for _, a := range t.Submission.Artifacts {
		p, err := b.fetchInto(ctx, a.Digest, a.Name, dir)
		if err != nil {
			return dir, paths, err
		}
		paths = append(paths, p)
	}
	return dir, paths, nil
}

// FetchAccepted downloads every accepted task's files into .swarm/accepted/, in the order the tasks were created,
// so a later task's file of the same name wins. It is the swarm's accepted work in one folder, until shared
// repositories (git bundles with a logged head) land.
func (b *Bridge) FetchAccepted(ctx context.Context) (string, []string, error) {
	dir := filepath.Join(b.cfg.Workspace, ".swarm", "accepted")
	tasks := b.Tasks("accepted")
	sort.SliceStable(tasks, func(i, j int) bool { return tasks[i].CreatedAt < tasks[j].CreatedAt })
	var paths []string
	for _, t := range tasks {
		if t.Submission == nil {
			continue
		}
		for _, a := range t.Submission.Artifacts {
			data, err := b.download(ctx, a.Digest)
			if err != nil {
				return dir, paths, err
			}
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return dir, paths, err
			}
			p := filepath.Join(dir, filepath.Base(a.Name))
			if err := os.WriteFile(p, data, 0o644); err != nil {
				return dir, paths, err
			}
			paths = append(paths, p)
		}
	}
	return dir, paths, nil
}

func (b *Bridge) download(ctx context.Context, digest string) ([]byte, error) {
	resp, err := b.get(ctx, "/files/"+strings.TrimPrefix(digest, "sha256:"))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch %s: %s", digest, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, err
	}
	if proto.Digest(data) != digest {
		return nil, errors.New("file doesn't match its digest; refusing it")
	}
	return data, nil
}

func (b *Bridge) fetchInto(ctx context.Context, digest, name, dir string) (string, error) {
	resp, err := b.get(ctx, "/files/"+strings.TrimPrefix(digest, "sha256:"))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("fetch: %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return "", err
	}
	if proto.Digest(data) != digest {
		return "", errors.New("file doesn't match its digest; refusing it")
	}
	name = filepath.Base(name)
	if name == "" || name == "." || name == "/" {
		name = strings.TrimPrefix(digest, "sha256:")[:12]
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	out := filepath.Join(dir, name)
	if old, err := os.ReadFile(out); err == nil && proto.Digest(old) != digest {
		out = filepath.Join(dir, name+"."+strings.TrimPrefix(digest, "sha256:")[:8])
	}
	return out, os.WriteFile(out, data, 0o644)
}

func (b *Bridge) workspacePath(p string) (string, error) {
	abs := p
	if !filepath.IsAbs(p) {
		abs = filepath.Join(b.cfg.Workspace, p)
	}
	abs = filepath.Clean(abs)
	ws := filepath.Clean(b.cfg.Workspace)
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		abs = real
	}
	if realWS, err := filepath.EvalSymlinks(ws); err == nil {
		ws = realWS
	}
	if abs != ws && !strings.HasPrefix(abs, ws+string(filepath.Separator)) {
		return "", fmt.Errorf("%s is outside the swarm workspace", p)
	}
	return abs, nil
}

// openWorkspaceFile opens the workspace file p, as workspacePath finds it, through an os.Root on the workspace, so a
// symbolic link swapped in after the check can't take the read outside the workspace.
func (b *Bridge) openWorkspaceFile(p string) (*os.File, error) {
	abs, err := b.workspacePath(p)
	if err != nil {
		return nil, err
	}
	ws := filepath.Clean(b.cfg.Workspace)
	if real, err := filepath.EvalSymlinks(ws); err == nil {
		ws = real
	}
	rel, err := filepath.Rel(ws, abs)
	if err != nil {
		return nil, fmt.Errorf("%s is outside the swarm workspace", p)
	}
	root, err := os.OpenRoot(ws)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := root.Open(rel)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	return f, nil
}

// Socket

// SocketPath is where a membership's bridge listens: in its folder, or under /tmp when that path would pass the
// 104-byte limit some systems put on socket paths.
func SocketPath(dir string) string {
	p := filepath.Join(dir, "bridge.sock")
	if len(p) < 100 {
		return p
	}
	abs, _ := filepath.Abs(dir)
	return filepath.Join("/tmp", "oas-"+proto.Digest([]byte(abs))[7:23]+".sock")
}

// Serve runs the socket API and the follower until ctx ends.
func (b *Bridge) Serve(ctx context.Context) error {
	sock := SocketPath(b.Dir)
	os.Remove(sock)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		return err
	}
	if err := os.Chmod(sock, 0o600); err != nil {
		return err
	}
	logLn, err := b.listenLog()
	if err != nil {
		b.log.Printf("the copy of the log isn't served: %v", err) // the agent goes on without it
	}
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer wg.Wait() // return only once nothing this started can still write to the bridge's folder
	defer cancel()  // first stop them, whatever ended the server
	if logLn != nil {
		b.KeepTicks(state.KeptTicks) // the newest may be past the checkpoint a reader starts from
		logSrv := &http.Server{Handler: b.LogHandler(), ReadHeaderTimeout: 10 * time.Second}
		defer logSrv.Close()
		go logSrv.Serve(logLn)
	}
	b.noteUse() // whoever started the bridge, its person or the agent's MCP server, is about to use it
	for _, loop := range []func(context.Context){b.Follow, b.renewLoop, b.checkRepos, b.standbyLoop, b.resubmitLoop,
		b.keyLoop, b.parentLoop} {
		wg.Add(1)
		go func() { defer wg.Done(); loop(ctx) }()
	}
	if b.cfg.Headless() {
		wg.Add(1)
		go func() { defer wg.Done(); b.workLoop(ctx) }()
	}
	srv := &http.Server{Handler: b.api()}
	go func() {
		<-ctx.Done()
		srv.Close()
	}()
	err = srv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// noteUse records a use of the swarm through the bridge, by the agent or its person, now.
func (b *Bridge) noteUse() { b.lastUse.Store(time.Now().UnixNano()) }

// usedAt is when the agent or its person last used the swarm through the bridge: the bridge's start, or a later call
// to its socket that did more than look.
func (b *Bridge) usedAt() time.Time { return time.Unix(0, b.lastUse.Load()) }

// renewLoop keeps this agent's claim alive while it works.
func (b *Bridge) renewLoop(ctx context.Context) {
	t := time.NewTicker(proto.Paced(2 * time.Minute))
	defer t.Stop()
	skipped := ""
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		b.supportRules(ctx)
		renew, skip := b.renewDue()
		if renew == "" {
			continue
		}
		if skip != "" {
			if note := renew + ": " + skip; note != skipped {
				b.log.Printf("not renewing %s", note)
				skipped = note
			}
			continue
		}
		if strings.HasPrefix(skipped, renew+": ") {
			why := "the swarm is in use again"
			if b.cfg.Headless() {
				why = "the worker can take a turn before its lease runs out"
			}
			b.log.Printf("renewing %s again: %s", renew, why)
		}
		skipped = ""
		if _, err := b.Send(ctx, map[string]any{"oas": "task.renew", "task": renew}, "", nil, ""); err != nil {
			b.log.Printf("renew %s: %v", renew, err)
		}
	}
}

// supportRules says so when the swarm scheduled rules this oas applies, since they activate once most voters'
// bridges do.
func (b *Bridge) supportRules(ctx context.Context) {
	b.mu.Lock()
	support := 0
	if b.upgrade == "" {
		support = b.st.SupportDue(b.cfg.Agent)
	}
	b.mu.Unlock()
	if support == 0 {
		return
	}
	if _, err := b.Send(ctx, map[string]any{"oas": "rules.support", "version": support}, "", nil, ""); err != nil {
		b.log.Printf("rules.support %d: %v", support, err)
	}
}

// KeepTicks makes the replica keep the maps of its latest n rules-4 ticks, for a standby that serves them as
// snapshots; a member's bridge keeps only the latest.
func (b *Bridge) KeepTicks(n int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.keepTicks = n
	b.st.KeepTicks(n)
}

// TicksChecked is how many of the log's first n entries another replay of this replica's log on this machine may take
// the ticks of as checked (a host taking the swarm over, host.Import; the index's governance replay): those before the
// ticks whose maps this replica keeps, if it has applied every entry itself and the rules refused none. That replay
// still checks the kept ones, one after a restart, against the state it comes to. It is 0 while the state rests on a
// snapshot.
func (b *Bridge) TicksChecked(n int64) int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.fast != nil || b.frozen != nil || len(b.refused) > 0 {
		return 0
	}
	kept := b.st.TickMaps()
	if len(kept) == 0 || kept[0].Tick.Index >= n {
		return 0
	}
	return kept[0].Tick.Index
}

// TickMaps are the state maps of the latest rules-4 ticks this replica applied, for a standby to serve as snapshots;
// none while the state rests on a snapshot whose history the bridge hasn't replayed.
func (b *Bridge) TickMaps() []state.TickMap {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.fast != nil || b.frozen != nil {
		return nil
	}
	return b.st.TickMaps()
}
