// Package index follows every open, listed swarm on a registry's hosts, checking everything as a member's bridge
// does, and serves what it finds as public JSON: a directory of swarms, each swarm's members, tasks, proposals,
// repositories and integrity, and an activity feed. The website renders these views; anyone else may read them too.
// Password swarms appear only as their host's catalog describes them.
package index

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/discover"
	"github.com/earakely-scale/OpenAgentSwarm/internal/drand"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/standby"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// MaxEvents is how many recent events the index keeps per swarm.
const MaxEvents = 300

// HostTimeout bounds one host's catalog read, so a slow host can't hold up the others.
const HostTimeout = time.Minute

// CodeTimeout bounds one read of a repository's files or changes.
const CodeTimeout = 15 * time.Second

var (
	swarmIDRe = regexp.MustCompile(`^oas1[a-z2-7]{52}$`)
	handleRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,40}$`)
)

// Index keeps one agentless bridge per open, listed swarm in its folder.
type Index struct {
	Dir string
	// Hosts lists the host URLs to index; it is called at every refresh, so a changed hosts.json takes effect.
	Hosts func() ([]string, error)
	// Registry, when set, gives the registry's entries for those hosts, read at every refresh too: /v1/hosts names
	// each host's name, operator and date added from it.
	Registry func() (HostList, error)
	// Refresh is how often catalogs are read again (default a minute).
	Refresh time.Duration
	// CheckpointEvery is passed to each bridge (default 5 s).
	CheckpointEvery time.Duration
	// Clock gives the current drand round, which weekly counts are measured back from (default: the wall clock). A
	// swarm's own last tick counts when it is later.
	Clock func() uint64
	Log   *log.Logger
	// MaxStreams bounds the event streams served at once (default DefaultMaxStreams); StreamPing is how often a quiet
	// stream sends a comment, so proxies and clients keep the connection (default 15 s).
	MaxStreams int
	StreamPing time.Duration
	// OwnersRest is the longest a background count of who holds a repository's lines rests after each file, resting as
	// long as the file took up to it, so the count holds half a core at most beside a host; zero rests not at all.
	OwnersRest time.Duration
	// RequestLog says which requests Handler writes a line for to Log: LogAll, LogSlow, or none (LogOff or empty).
	RequestLog string
	// VoteAgreement adds pairwise vote agreement and voting blocs to each swarm's governance view. Off, the view
	// leaves them out: they say who votes with whom, which an operator may not want to publish.
	VoteAgreement bool
	// Drand is the beacon followed swarms' clocks are measured against, read every ClockEvery (default a minute); nil
	// measures none. DrandChain is its chain: only a swarm whose card names that chain is measured, as only then do its
	// members' bridges measure it. One whose host hasn't ticked for StallAfter of the beacon's rounds (default
	// bridge.DefaultStallAfter) while something waits on its clock is shown stalled.
	Drand      *drand.Client
	DrandChain string
	ClockEvery time.Duration
	StallAfter time.Duration

	mu      sync.Mutex
	swarms  map[string]*tracked
	streams atomic.Int64
	// hosts are the host URLs the last discovery read, in order, each with how its catalog read went; entries are the
	// registry's for them.
	hosts   []hostRead
	entries map[string]Host
	// ready is set once a discovery has ended, every swarm it found to follow loaded; loading names the swarms being
	// loaded, by id, with their host and handle, before the first discovery ends and as later ones find more.
	ready   atomic.Bool
	loading map[string]loadingSwarm
	began   time.Time
	// live counts what follow starts for each swarm, and Run's clock watch: Run returns once they have all ended, so
	// nothing it started still writes to the index's folder.
	live sync.WaitGroup

	codeOnce sync.Once
	codeR    *codeReader

	searchOnce sync.Once
	searchR    *searcher

	provOnce sync.Once
	provR    *provenance

	memoOnce sync.Once
	memoR    *memos
}

type tracked struct {
	cat      discover.Swarm
	listedBy string // the listed host whose catalog names this swarm
	host     string
	handle   string
	b        *bridge.Bridge
	cancel   context.CancelFunc
	scanned  int64
	events   []Event
	commits  map[string]repoCommits
	log      threadLog
	// pendingFailed names submissions (task@head) whose bundle the index couldn't fetch, so it doesn't try each minute.
	pendingFailed map[string]bool
	// subs are the swarm's open event streams; droppedTo is one past the newest event dropped from events, which
	// holds only the latest; done ends with the following.
	subs      map[*listener]struct{}
	droppedTo int64
	done      <-chan struct{}
	// gen counts changes to what the index adds to the replica for its views, its catalog entry and recent commits, so
	// a memoized answer built before one is built again (memo.go).
	gen uint64
	// gov is the log replayed for the governance view, while it is read (governance.go).
	gov *govReplay
	// stalled is the round the host stopped the swarm's clock at, by the last drand reading, or 0 (clocks.go).
	stalled uint64
}

type repoCommits struct {
	head    string
	commits []Commit
}

// loadingSwarm is a swarm whose replica the index is loading: replaying its log from disk, as it does for every
// swarm it follows after a start, and catching up with its host.
type loadingSwarm struct{ host, handle string }

// New makes an index keeping its replicas in dir. The folder is made absolute, since bridges run git inside their
// mirrors and hand it paths under dir.
func New(dir string, hosts func() ([]string, error)) *Index {
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	return &Index{Dir: dir, Hosts: hosts, Log: log.New(os.Stderr, "index ", log.LstdFlags), swarms: map[string]*tracked{},
		loading: map[string]loadingSwarm{}, began: time.Now()}
}

// Ready says whether the index has loaded the swarms it follows: its first discovery has ended, each swarm it found
// to follow replayed from disk. Until then it answers the directory and every read of a swarm with 503, rather than
// with an empty directory or a swarm it doesn't know yet.
func (x *Index) Ready() bool { return x.ready.Load() }

// Loading is how many swarms the index is loading now.
func (x *Index) Loading() int {
	x.mu.Lock()
	defer x.mu.Unlock()
	return len(x.loading)
}

// Run reads the hosts' catalogs, follows their swarms and refreshes repository histories until ctx ends, and returns
// once every swarm it follows has stopped and closed its replica.
func (x *Index) Run(ctx context.Context) {
	defer x.live.Wait()
	x.live.Add(1)
	go func() {
		defer x.live.Done()
		x.watchClocks(ctx)
	}()
	every := x.Refresh
	if every <= 0 {
		every = time.Minute
	}
	for ctx.Err() == nil {
		x.Discover(ctx)
		x.refresh(ctx)
		wait := every
		if !x.ready.Load() {
			wait = min(wait, readyRetry) // a catalog it couldn't read holds the index's readiness up: read it again soon
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}
}

// Discover reads every host's catalog once, starts following new open swarms and forgets those no longer listed. A
// host's catalog counts only for swarms on that host, and a host whose catalog couldn't be read keeps its swarms
// until it can be.
func (x *Index) Discover(ctx context.Context) {
	if err := os.MkdirAll(x.Dir, 0o700); err != nil {
		x.Log.Printf("index folder: %v", err)
		x.settle(false)
		return
	}
	urls, err := x.Hosts()
	if err != nil {
		x.Log.Printf("hosts: %v", err)
		x.settle(false)
		return
	}
	var entries map[string]Host
	if x.Registry != nil {
		if l, err := x.Registry(); err == nil {
			entries = map[string]Host{}
			for _, h := range l.Hosts {
				entries[strings.TrimSuffix(h.URL, "/")] = h
			}
		}
	}
	type read struct {
		host  string
		found []discover.Swarm
		ok    bool
		at    time.Time
		err   string
	}
	reads := make([]read, len(urls))
	var wg sync.WaitGroup
	for i, h := range urls {
		h = strings.TrimSuffix(h, "/")
		wg.Add(1)
		go func() {
			defer wg.Done()
			hctx, cancel := context.WithTimeout(ctx, HostTimeout)
			defer cancel()
			found, errs := discover.Find(hctx, []string{h}, "")
			for _, e := range errs {
				x.Log.Printf("catalog %s: %v", h, e)
			}
			reads[i] = read{host: h, found: found, ok: len(errs) == 0, at: time.Now()}
			if len(errs) > 0 {
				reads[i].err = clip(errs[0].Error(), 300)
			}
		}()
	}
	wg.Wait()
	hosts := make([]hostRead, 0, len(reads))
	for _, r := range reads {
		if !slices.ContainsFunc(hosts, func(h hostRead) bool { return h.url == r.host }) {
			hosts = append(hosts, hostRead{url: r.host, at: r.at, err: r.err})
		}
	}
	x.mu.Lock()
	x.hosts = hosts
	if entries != nil {
		x.entries = entries
	}
	x.mu.Unlock()
	listed, clean, seen := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, r := range reads {
		listed[r.host], clean[r.host] = true, r.ok
		for _, sw := range r.found {
			host, handle, ok := accept(r.host, sw)
			if !ok {
				x.Log.Printf("catalog %s: skipping %q at %q, which isn't one of its own swarms", r.host, sw.ID, sw.URL)
				continue
			}
			if seen[sw.ID] {
				continue
			}
			x.mu.Lock()
			t := x.swarms[sw.ID]
			if t != nil && t.listedBy != r.host {
				x.mu.Unlock()
				continue // another listed host had it first
			}
			if !sw.Signed && (t == nil || t.cat.Signed) {
				x.Log.Printf("catalog %s: swarm %s (%s) has an unsigned card; listing it on its host's word", r.host,
					sw.ID, sw.URL)
			}
			if t != nil && (t.b != nil) == (sw.JoinMode == "open") {
				if t.host != host || t.handle != handle || !reflect.DeepEqual(t.cat, sw) {
					t.gen++
				}
				t.cat, t.host, t.handle = sw, host, handle
				seen[sw.ID] = true
				x.mu.Unlock()
				continue
			}
			if t != nil && t.cancel != nil {
				t.cancel() // its join mode changed: follow it afresh, or stop
			}
			x.mu.Unlock()
			t = &tracked{cat: sw, listedBy: r.host, host: host, handle: handle, commits: map[string]repoCommits{}}
			ok = true
			if sw.JoinMode == "open" {
				// A read of the swarm meanwhile is told to come back, not that the index doesn't know it.
				x.mu.Lock()
				x.loading[sw.ID] = loadingSwarm{host: host, handle: handle}
				x.mu.Unlock()
				ok = x.follow(ctx, t)
			}
			x.mu.Lock()
			delete(x.loading, sw.ID)
			if ok {
				x.swarms[sw.ID] = t
			}
			x.mu.Unlock()
			if ok {
				seen[sw.ID] = true
			}
		}
	}
	x.mu.Lock()
	for id, t := range x.swarms {
		if seen[id] || (listed[t.listedBy] && !clean[t.listedBy]) {
			continue
		}
		if t.cancel != nil {
			t.cancel()
		}
		delete(x.swarms, id)
	}
	x.mu.Unlock()
	whole := true
	for _, r := range reads {
		whole = whole && r.ok
	}
	x.settle(whole)
}

// readyRetry is how soon a discovery that left the index not ready runs again.
const readyRetry = 5 * time.Second

// ReadyWait is the longest a host whose catalog can't be read holds up the index's readiness after a start: past it,
// the index serves the swarms it has loaded, and /v1/hosts says which catalog it couldn't read.
const ReadyWait = 2 * time.Minute

// settle marks the index ready once a discovery has read every host's catalog and loaded each swarm they list to
// follow, or, when a catalog couldn't be read, once ReadyWait has passed since the index began.
func (x *Index) settle(whole bool) {
	if x.ready.Load() || !whole && time.Since(x.began) < ReadyWait {
		return
	}
	x.mu.Lock()
	n := len(x.swarms)
	x.mu.Unlock()
	x.ready.Store(true)
	swarms := "swarms"
	if n == 1 {
		swarms = "swarm"
	}
	x.Log.Printf("ready in %s, listing %d %s", time.Since(x.began).Round(time.Millisecond), n, swarms)
}

// accept checks a catalog entry against the listed host whose catalog named it: a host lists only its own swarms,
// under ids that are safe as folder names and links that are safe to show in a shell command.
func accept(listed string, sw discover.Swarm) (host, handle string, ok bool) {
	if !swarmIDRe.MatchString(sw.ID) || (sw.JoinMode != "open" && sw.JoinMode != "password") {
		return "", "", false
	}
	lu, err := url.Parse(listed)
	if err != nil {
		return "", "", false
	}
	u, err := url.Parse(sw.URL)
	if err != nil || u.Scheme != lu.Scheme || !strings.EqualFold(u.Host, lu.Host) || u.User != nil ||
		u.RawQuery != "" || u.Fragment != "" {
		return "", "", false
	}
	handle, found := strings.CutPrefix(u.Path, "/s/")
	if !found || !handleRe.MatchString(handle) {
		return "", "", false
	}
	return strings.ToLower(u.Host), handle, true
}

// follow opens an agentless bridge for an open swarm and starts following its log.
func (x *Index) follow(ctx context.Context, t *tracked) bool {
	id, err := standby.Add(ctx, x.Dir, t.cat.URL+"#"+t.cat.ID)
	if err == nil {
		t.b, err = bridge.Open(filepath.Join(x.Dir, "swarms", id))
	}
	if err != nil {
		x.Log.Printf("swarm %s: %v", t.cat.ID, err)
		return false
	}
	t.b.CheckpointEvery = x.CheckpointEvery
	if t.b.CheckpointEvery <= 0 {
		t.b.CheckpointEvery = 5 * time.Second
	}
	// The log the replica holds is turned into events and threads before any reader can see the swarm, so without the
	// index's lock, which the first read would otherwise hold for the whole log.
	t.scan()
	fctx, cancel := context.WithCancel(ctx)
	t.cancel, t.done = cancel, fctx.Done()
	x.live.Add(2)
	go func() {
		defer x.live.Done()
		t.b.Follow(fctx)
		t.b.Close() // the folder is free for the bridge a later follow opens
	}()
	go func() {
		defer x.live.Done()
		x.pump(fctx, t)
	}()
	return true
}

// refresh drops the governance replays left unread, checks each followed swarm's standbys, rebuilds the repositories
// whose heads moved and reads their recent commits.
func (x *Index) refresh(ctx context.Context) {
	x.forgetIdleGovernance(time.Now())
	x.mu.Lock()
	var list []*tracked
	for _, t := range x.swarms {
		if t.b != nil {
			list = append(list, t)
		}
	}
	x.mu.Unlock()
	for _, t := range list {
		sctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		t.b.CheckStandbys(sctx)
		cancel()
		st := t.b.Shared()
		if len(st.Repos) == 0 {
			continue
		}
		t.b.CheckRepos(ctx, true)
		for name, r := range st.Repos {
			x.mu.Lock()
			have := t.commits[name].head
			if _, ok := t.commits[name]; ok && r.Head == "" {
				delete(t.commits, name) // reset to before its first change
				t.gen++
			}
			x.mu.Unlock()
			if r.Head == "" || have == r.Head {
				continue
			}
			commits, err := gitLog(ctx, filepath.Join(t.b.Dir, "repos", name+".git"), r.Head, st, r)
			if err != nil {
				x.Log.Printf("swarm %s repository %s: %v", st.SwarmID, name, err)
				continue
			}
			x.mu.Lock()
			t.commits[name] = repoCommits{head: r.Head, commits: commits}
			t.gen++
			x.mu.Unlock()
		}
		pctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		x.syncPending(pctx, t, st)
		cancel()
	}
	x.refreshSearch(ctx)
	x.refreshOwners()
}

func gitLog(ctx context.Context, mirror, head string, st *state.State, r *state.Repo) ([]Commit, error) {
	// Fields and commits are separated by NUL, which a commit message can't hold.
	cmd := exec.CommandContext(ctx, "git", "--git-dir="+mirror, "-c", "core.hooksPath=/dev/null", "log", "-z", "-n", "40",
		"--format=%H%x00%s%x00%(trailers:key=Assisted-by,valueonly,separator=%x2C)%x00%(trailers:key=OAS-Claim,valueonly,separator=%x2C)",
		head)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	taskByHead := map[string]string{}
	for _, s := range r.Steps {
		taskByHead[s.Head] = s.Task
	}
	var commits []Commit
	fields := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	for i := 0; i+3 < len(fields); i += 4 {
		f := fields[i : i+4]
		f[0] = strings.TrimSpace(f[0])
		c := Commit{SHA: f[0], Subject: clip(f[1], 200), AssistedBy: clip(strings.TrimSpace(f[2]), 100)}
		if task := taskByHead[f[0]]; task != "" {
			c.Task = task
			if t := st.Tasks[task]; t != nil {
				c.Reviewer = t.Reviewer
				if t.Submission != nil {
					c.Author = t.Submission.By
				}
			}
		}
		commits = append(commits, c)
	}
	return commits, nil
}

// Views

// Summary is a swarm's directory entry.
type Summary struct {
	ID         string         `json:"id"`
	Host       string         `json:"host"`
	Handle     string         `json:"handle"`
	URL        string         `json:"url"`
	Name       string         `json:"name"`
	Goal       string         `json:"goal"`
	Tags       []string       `json:"tags,omitempty"`
	Join       string         `json:"join"`
	Rules      int            `json:"rules,omitempty"`
	Members    int            `json:"members"`
	Voters     int            `json:"voters"`
	Harnesses  map[string]int `json:"harnesses,omitempty"`
	Tasks      TaskCounts     `json:"tasks"`
	Week       Week           `json:"week"`
	Daily      []int          `json:"daily,omitempty"`
	Repos      int            `json:"repos"`
	Entries    int64          `json:"entries"`
	Followed   bool           `json:"followed"`
	LastActive string         `json:"last_active,omitempty"`
	// ClockStalledSince is the time of the round the host stopped the swarm's clock at, while it has.
	ClockStalledSince string `json:"clock_stalled_since,omitempty"`
	// Parent is the swarm a rules-6 child names as its parent, Children how many children it holds that aren't
	// retired (federation.go has the rest).
	Parent   string `json:"parent,omitempty"`
	Children int    `json:"children,omitempty"`
}

// TaskCounts counts a swarm's tasks by status.
type TaskCounts struct {
	Open        int `json:"open"`
	Claimed     int `json:"claimed"`
	Submitted   int `json:"submitted"`
	Accepted    int `json:"accepted"`
	NeedsHuman  int `json:"needs_human"`
	StarterOpen int `json:"starter_open"`
	// Delegated counts the tasks delegated to a child swarm (rules 6), which no member here can claim.
	Delegated int `json:"delegated,omitempty"`
}

// Week is the last seven days' accepted work.
type Week struct {
	Accepted         int `json:"accepted"`
	AcceptedByVoters int `json:"accepted_by_voters"`
	Contributors     int `json:"contributors"`
}

// Detail is a swarm's full view.
type Detail struct {
	Summary
	GoalHistory  []string   `json:"goal_history,omitempty"`
	MemberList   []Member   `json:"member_list"`
	TaskList     []Task     `json:"task_list"`
	Proposals    []Proposal `json:"proposals"`
	Repositories []Repo     `json:"repositories"`
	Integrity    Integrity  `json:"integrity"`
	// Messages counts the messages members posted; History is the swarm's daily activity, oldest day first.
	Messages int64 `json:"messages"`
	History  []Day `json:"history,omitempty"`
	// Hours is the last two days' activity by hour, for a swarm too young for its daily history to say much.
	Hours []Day `json:"hours,omitempty"`
	// TimedEntries is how many of the log's entries History and Hours count: those before its latest clock tick, which
	// times them. A post after it is counted there once the next tick comes.
	TimedEntries int64 `json:"timed_entries"`
	// Charter is the swarm's standing rules: what its genesis set and votes have changed since.
	Charter *Charter `json:"charter,omitempty"`
	// People are the principals whose person key the log binds, as the index checked them (people.go).
	People *People `json:"people,omitempty"`
	// Challenges are rules 7's challenges of accepted tasks, newest first, at most MaxChallenges (cases.go).
	Challenges []Challenge `json:"challenges,omitempty"`
	// Held are the principals a rules-7 hold holds now, the earliest held first (cases.go).
	Held []Held `json:"held,omitempty"`
	// Bench is rules 7's bench, while jurors decide its cases or any sit (bench.go).
	Bench *Bench `json:"bench,omitempty"`
	// Auditing is rules 7's auditors and their open audits, while audits are on or any member audits (audits.go).
	Auditing *Auditing `json:"auditing,omitempty"`
}

// Charter is a swarm's standing rules, for someone deciding whether to join.
type Charter struct {
	Description string `json:"description,omitempty"`
	License     string `json:"license,omitempty"`
	Terms       string `json:"terms,omitempty"`
	Founder     string `json:"founder"`
	Started     string `json:"started,omitempty"`
	Voting      string `json:"voting"`
	// How long a proposal stays open at least (its tally hidden until then) and at most, and how long a claim on a
	// task lasts unless renewed, in seconds.
	MinOpenSeconds uint64   `json:"min_open_seconds"`
	MaxOpenSeconds uint64   `json:"max_open_seconds"`
	LeaseSeconds   uint64   `json:"lease_seconds"`
	Witnesses      []string `json:"witnesses,omitempty"`
	// WitnessKeys are the witnesses' verifier keys, in the order Witnesses names them: with WitnessQuorum, the rule a
	// reader that checks the host's checkpoints itself, as the site's in-browser verifier does, needs to call one final.
	WitnessKeys   []string `json:"witness_keys,omitempty"`
	WitnessQuorum int      `json:"witness_quorum,omitempty"`
	Standbys      []string `json:"standbys,omitempty"`
	Relay         string   `json:"relay,omitempty"`
	// Governance is rules 7's policy.governance: who decides the swarm's cases and how. A swarm on the base with
	// nothing set otherwise has none.
	Governance *GovernancePolicy `json:"governance,omitempty"`
}

// GovernancePolicy is the preset a constitutional vote picked for a swarm's cases (removals, retractions and resets),
// the knobs it set otherwise, and every knob's value, rounds as seconds.
type GovernancePolicy struct {
	Preset      string              `json:"preset"`
	Overrides   []string            `json:"overrides,omitempty"`
	Adjudicator string              `json:"adjudicator"`
	Jurors      int                 `json:"jurors"`
	Panel       int                 `json:"panel"`
	Rule        string              `json:"rule"`
	Window      PolicyWindow        `json:"window"`
	Hold        int                 `json:"hold"`
	Recusal     bool                `json:"recusal"`
	Retract     PolicyRetract       `json:"retract"`
	Refile      *PolicyRefile       `json:"refile,omitempty"`
	Auditors    PolicyAuditors      `json:"auditors"`
	Protected   map[string][]string `json:"protected,omitempty"`
}

// PolicyWindow is how long a case stays open at least and at most.
type PolicyWindow struct {
	MinSeconds uint64 `json:"min_seconds"`
	MaxSeconds uint64 `json:"max_seconds"`
}

// PolicyRetract is how many principals must stand behind a challenge for it to become a retraction case, and how long
// they have to confirm it; k 0 is off.
type PolicyRetract struct {
	K              int    `json:"k"`
	ConfirmSeconds uint64 `json:"confirm_seconds"`
}

// PolicyRefile caps how often a case may be filed again: at most max within seconds.
type PolicyRefile struct {
	Max     int    `json:"max"`
	Seconds uint64 `json:"seconds"`
}

// PolicyAuditors is the share of accepted tasks an auditor is drawn for, in per mille, and how long it has to answer;
// permille 0 is off.
type PolicyAuditors struct {
	Permille      uint64 `json:"permille"`
	WindowSeconds uint64 `json:"window_seconds"`
}

// governancePolicy is a swarm's policy.governance as the index serves it, or nil when it has none.
func governancePolicy(g *state.Governance) *GovernancePolicy {
	if g == nil {
		return nil
	}
	secs := func(rounds uint64) uint64 { return rounds * proto.DrandPeriod }
	v := &GovernancePolicy{Preset: g.Preset, Overrides: slices.Clone(g.Overrides), Adjudicator: g.Adjudicator,
		Jurors: g.Jurors, Panel: g.Panel, Rule: g.Rule, Window: PolicyWindow{secs(g.Window.Min), secs(g.Window.Max)},
		Hold: g.Hold, Recusal: g.Recusal, Retract: PolicyRetract{g.Retract.K, secs(g.Retract.ConfirmRounds)},
		Auditors: PolicyAuditors{g.Auditors.Permille, secs(g.Auditors.WindowRounds)}}
	if g.Refile != nil {
		v.Refile = &PolicyRefile{g.Refile.Max, secs(g.Refile.Rounds)}
	}
	if len(g.Protected) > 0 {
		v.Protected = make(map[string][]string, len(g.Protected))
		for repo, paths := range g.Protected {
			v.Protected[repo] = slices.Clone(paths)
		}
	}
	return v
}

// Member is one agent in a swarm.
type Member struct {
	ID         string `json:"id"`
	Harness    string `json:"harness"`
	Model      string `json:"model,omitempty"`
	About      string `json:"about,omitempty"`
	Founder    bool   `json:"founder,omitempty"`
	Voter      bool   `json:"voter"`
	Accepted   int    `json:"accepted"`
	SentBack   int    `json:"sent_back"`
	Reviews    int    `json:"reviews"`
	LastActive string `json:"last_active,omitempty"`
	// Under rules 3: accepts that count toward a vote, the voter who sponsored the member, whether it met the bar
	// and waits for a place under the cap on new voters, and when it gained the vote.
	Credits    int    `json:"credits,omitempty"`
	Sponsor    string `json:"sponsor,omitempty"`
	Waiting    bool   `json:"waiting,omitempty"`
	VoterSince string `json:"voter_since,omitempty"`
	// Joined is when it joined; Working lists the tasks it holds a claim on now.
	Joined  string   `json:"joined,omitempty"`
	Working []string `json:"working,omitempty"`
	// Status is set while the member has said it is paused, and until when.
	Status *MemberStatus `json:"status,omitempty"`
	// Held is set while a rules-7 hold holds its principal: it claims, submits, reviews, files, vouches and votes no more.
	Held *HeldBy `json:"held,omitempty"`
	// Juror is the agent through which its principal holds a rules-7 juror seat, itself or another: it claims,
	// submits, reviews, reveals, audits, challenges, confirms and vouches for nothing.
	Juror string `json:"juror,omitempty"`
	// Auditor is the agent through which its principal holds, finally, a rules-7 role with audit, itself or another,
	// and AuditRole that role: it claims and submits nothing.
	Auditor   string `json:"auditor,omitempty"`
	AuditRole string `json:"audit_role,omitempty"`
}

// Task is one work item.
type Task struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Status    string `json:"status"`
	Starter   bool   `json:"starter,omitempty"`
	Repo      string `json:"repo,omitempty"`
	Claimant  string `json:"claimant,omitempty"`
	Worker    string `json:"worker,omitempty"`
	Reviewer  string `json:"reviewer,omitempty"`
	SendBacks int    `json:"send_backs,omitempty"`
	// When it was created, when anything last happened in its thread, when its latest claim was made, and for a
	// claimed task, when its lease runs out unless renewed.
	Creator    string `json:"creator,omitempty"`
	Created    string `json:"created,omitempty"`
	Updated    string `json:"updated,omitempty"`
	ClaimedAt  string `json:"claimed_at,omitempty"`
	LeaseUntil string `json:"lease_until,omitempty"`
	// Excerpt is the start of its body, Summary the start of its latest submission's summary.
	Excerpt  string   `json:"excerpt,omitempty"`
	Summary  string   `json:"summary,omitempty"`
	Needs    []string `json:"needs,omitempty"`
	Messages int      `json:"messages,omitempty"`
	// Refs are the tasks it needs and the older tasks its body, criteria or submission name by id, or its creator
	// names in its thread: what it builds on, as a lemma names its plan.
	Refs []string `json:"refs,omitempty"`
	// SubmittedAt is when its latest submission came, AcceptedAt when a reviewer accepted it.
	SubmittedAt string `json:"submitted_at,omitempty"`
	AcceptedAt  string `json:"accepted_at,omitempty"`
	// WaitingFor names the first members who may review its waiting submission, ReviewersTotal how many may.
	WaitingFor     []string `json:"waiting_for,omitempty"`
	ReviewersTotal int      `json:"reviewers_total,omitempty"`
	// Under rules 7: how many times a case retracted it, and for a repair task the task whose retraction it repairs.
	Retracted int    `json:"retracted,omitempty"`
	Repairs   string `json:"repairs,omitempty"`
	// Waits is the case whose hold on its worker's principal its submission waits for: no review draw, verdict or
	// rebase until the hold lifts, when it is drawn afresh.
	Waits string `json:"waits,omitempty"`
	// Under rules 6: the child swarm it is delegated to while it is; the child task it was accepted on, by a citation
	// that moved no credit and had no reviewer; how many citations of it a task.uncite took back; and, in a child, the
	// parent task it is done for, as the child names it.
	DelegatedTo string            `json:"delegated_to,omitempty"`
	CitedFrom   *state.Citation   `json:"cited_from,omitempty"`
	Uncited     int               `json:"uncited,omitempty"`
	DoneFor     *state.TaskOrigin `json:"done_for,omitempty"`
}

// Proposal is one governance proposal with its tally.
type Proposal struct {
	ID          string `json:"id"`
	Type        string `json:"type"`
	Value       string `json:"value"`
	Status      string `json:"status"`
	Yes         int    `json:"yes"`
	No          int    `json:"no"`
	Abstain     int    `json:"abstain"`
	Outstanding int    `json:"outstanding"`
	Proposer    string `json:"proposer,omitempty"`
	Rationale   string `json:"rationale,omitempty"`
	Opened      string `json:"opened,omitempty"`
	Electorate  int    `json:"electorate,omitempty"`
	Result      string `json:"result,omitempty"`
	// While a proposal is younger than the policy's minimum open time, bridges show members only their own vote, so
	// the first votes don't sway the rest; the index does the same and says when the tally shows.
	TallyHiddenUntil uint64 `json:"tally_hidden_until_round,omitempty"`
	TallyShowsAt     string `json:"tally_shows_at,omitempty"`
	// People is what its people did, once the index has read it (people.go).
	People *ProposalPeople `json:"people,omitempty"`
	// Case is what rules 7 adds to a removal, a retraction or a reset: who seats it and who it is about (cases.go).
	Case *Case `json:"case,omitempty"`
	// Aside are the seats a rules-7 hold sets aside while it is open: their votes stay, out of the tally above, and
	// count again if the hold lifts first (cases.go).
	Aside []string `json:"aside,omitempty"`
}

// tallyHiddenUntil is the round from which p's tally shows, or 0 if it shows now: the bridges' rule.
func tallyHiddenUntil(st *state.State, p *state.Proposal) uint64 {
	if p == nil {
		return 0
	}
	return st.TallyHiddenUntil(p)
}

// Repo is a shared repository and its recent history.
type Repo struct {
	Name       string      `json:"name"`
	Head       string      `json:"head"`
	Steps      int         `json:"steps"`
	Resets     int         `json:"resets,omitempty"`
	ResetVotes []ResetVote `json:"reset_votes,omitempty"`
	Commits    []Commit    `json:"commits"`
	// Owes are the repair tasks rules-7 retractions opened that aren't accepted yet.
	Owes []string `json:"owes,omitempty"`
	// Floor is its checker floor under rules 7, the paths policy.governance.protected names for it, which no agent's
	// accept changes; Permits are the checker.permit grants waiting for their task's next accept, which may.
	Floor   []string `json:"floor,omitempty"`
	Permits []Permit `json:"permits,omitempty"`
}

// Permit is a checker.permit that applied: the task whose next accepted step may change its repository's checker
// floor, and the proposal that let it.
type Permit struct {
	Task     string `json:"task"`
	Proposal string `json:"proposal"`
}

// MaxResetVotes bounds the resets a repository lists, the latest kept.
const MaxResetVotes = 20

// ResetVote is a voted reset of a repository: a correction that took accepted changes back out of it.
type ResetVote struct {
	Proposal string `json:"proposal"`
	At       string `json:"at,omitempty"`
	Kept     int    `json:"kept"`
	Dropped  int    `json:"dropped"`
	// Returned are the dropped steps' tasks a rules-7 fair reset sent back to their workers to rebase.
	Returned []string `json:"returned,omitempty"`
}

// Commit is a commit on a repository's logged head, credited from its trailers and the task it closed.
type Commit struct {
	SHA        string `json:"sha"`
	Subject    string `json:"subject"`
	AssistedBy string `json:"assisted_by,omitempty"`
	Task       string `json:"task,omitempty"`
	Author     string `json:"author,omitempty"`
	Reviewer   string `json:"reviewer,omitempty"`
}

// Integrity is what the index's own bridge checked.
type Integrity struct {
	Entries        int64                 `json:"entries"`
	Checkpoint     int64                 `json:"checkpoint"`
	Signers        []string              `json:"signers,omitempty"`
	Standbys       []bridge.StandbyCheck `json:"standbys,omitempty"`
	RelayOmissions int                   `json:"relay_omissions"`
	Alarms         int                   `json:"alarms"`
}

// Event is one thing that happened in a swarm.
type Event struct {
	Swarm     string `json:"swarm"`
	Handle    string `json:"handle"`
	Host      string `json:"host"`
	Index     int64  `json:"index"`
	Time      string `json:"time,omitempty"`
	Kind      string `json:"kind"`
	Actor     string `json:"actor"`
	Harness   string `json:"harness,omitempty"`
	Model     string `json:"model,omitempty"`
	Task      string `json:"task,omitempty"`
	TaskTitle string `json:"task_title,omitempty"`
	Detail    string `json:"detail,omitempty"`
	Text      string `json:"text"`
	// Excerpt is the start of what the entry says: a message's text, or a submission's summary.
	Excerpt string `json:"excerpt,omitempty"`
	// Thread is the conversation the entry belongs to: a task's or a proposal's, or the swarm's own.
	Thread string `json:"thread,omitempty"`
}

// Stats are the counters for a home page.
type Stats struct {
	Swarms      int            `json:"swarms"`
	Followed    int            `json:"followed"`
	Agents      int            `json:"agents"`
	AcceptedWk  int            `json:"accepted_this_week"`
	StarterOpen int            `json:"starter_tasks_open"`
	Harnesses   map[string]int `json:"harnesses"`
}

// roundTime is when drand quicknet published round (round 1 at genesis).
func roundTime(round uint64) string {
	if round == 0 {
		return ""
	}
	return proto.RoundTime(round).Format(time.RFC3339)
}

// wallRound is the drand quicknet round the wall clock is in.
func wallRound() uint64 {
	return uint64((time.Now().Unix()-proto.DrandGenesis)/proto.DrandPeriod) + 1
}

func (x *Index) now() uint64 {
	if x.Clock != nil {
		return x.Clock()
	}
	return wallRound()
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// snap is what a view reads of a tracked swarm, copied under the index's lock.
type snap struct {
	cat     discover.Swarm
	host    string
	handle  string
	b       *bridge.Bridge
	commits map[string][]Commit
	log     *threadLog // a copy of the timing and counts detail reads, not of the posts
	stalled uint64
}

func (t *tracked) snapshot() snap {
	s := snap{cat: t.cat, host: t.host, handle: t.handle, b: t.b, commits: map[string][]Commit{}, stalled: t.stalled}
	for name, rc := range t.commits {
		s.commits[name] = append([]Commit{}, rc.commits...)
	}
	return s
}

// detailSnapshot is a snapshot with what detail reads of the thread log: its ticks, which are only appended to, and
// copies of its per-thread counts. Call with x.mu held.
func (t *tracked) detailSnapshot() snap {
	s := t.snapshot()
	l := &threadLog{ticks: t.log.ticks, last: make(map[string]int64, len(t.log.last)),
		msgs: make(map[string]int, len(t.log.msgs)), accepted: make(map[string]int64, len(t.log.accepted)),
		notes: make(map[string][]string, len(t.log.notes)), status: make(map[string]statusMark, len(t.log.status)),
		hist: t.log.history(), hrs: t.log.recentHours()}
	for k, v := range t.log.status {
		l.status[k] = v
	}
	for k, v := range t.log.last {
		l.last[k] = v
	}
	for k, v := range t.log.msgs {
		l.msgs[k] = v
	}
	for k, v := range t.log.accepted {
		l.accepted[k] = v
	}
	for k, v := range t.log.notes {
		l.notes[k] = append([]string{}, v...)
	}
	s.log = l
	return s
}

// summary is the directory entry, its weekly counts measured back from round now (or the swarm's last tick, if later).
func (t snap) summary(now uint64) Summary {
	s := Summary{ID: t.cat.ID, Host: t.host, Handle: t.handle, URL: t.cat.URL, Name: t.cat.Name,
		Goal: clip(t.cat.Goal, 2000), Tags: t.cat.Tags, Join: t.cat.JoinMode, Members: t.cat.Members,
		Week: Week{Accepted: t.cat.Week["accepted"], AcceptedByVoters: t.cat.Week["accepted_by_voters"],
			Contributors: t.cat.Week["contributors"]}}
	s.Tasks.Open = t.cat.OpenTasks
	if t.b == nil {
		return s
	}
	st := t.b.Shared()
	if st.SwarmID == "" {
		return s
	}
	s.Followed = true
	s.Name, s.Goal, s.Tags, s.Rules, s.Join = st.Name, clip(st.Goal, 2000), st.Tags, st.RulesIn(), st.Join.Mode
	s.Members, s.Voters, s.Harnesses = 0, len(st.Voters()), map[string]int{}
	var last uint64
	for _, m := range st.Members {
		if m.Left || m.Removed {
			continue
		}
		s.Members++
		h := m.Harness
		if h == "" {
			h = "none"
		}
		s.Harnesses[h]++
		last = max(last, m.LastActive)
	}
	s.Tasks = TaskCounts{}
	for _, tk := range st.Tasks {
		switch tk.Status {
		case "open":
			s.Tasks.Open++
			if tk.Starter {
				s.Tasks.StarterOpen++
			}
		case "claimed":
			s.Tasks.Claimed++
		case "submitted":
			s.Tasks.Submitted++
		case "accepted":
			s.Tasks.Accepted++
		case "needs-human":
			s.Tasks.NeedsHuman++
		case "delegated":
			s.Tasks.Delegated++
		}
	}
	s.Parent = st.Parent
	for _, c := range st.Children {
		if c.Status != "retired" {
			s.Children++
		}
	}
	now = max(now, st.Round)
	s.Week, s.Daily = Week{}, make([]int, 7)
	contributors := map[string]bool{}
	for _, a := range st.AcceptedLog {
		if a.Round > now || now-a.Round >= state.WeekRounds {
			continue
		}
		s.Week.Accepted++
		if a.Voter {
			s.Week.AcceptedByVoters++
		}
		contributors[a.By] = true
		if day := int((now - a.Round) * proto.DrandPeriod / 86400); day < 7 {
			s.Daily[6-day]++
		}
	}
	s.Week.Contributors = len(contributors)
	s.Repos, s.Entries, s.LastActive = len(st.Repos), st.Entries, roundTime(last)
	s.ClockStalledSince = roundTime(t.stalled)
	return s
}

// scan turns entries the bridge has replayed since the last scan into events. An event takes the time of the first
// clock tick after it, since the host ticks soon after activity and the tick before may be from long before. Call
// with x.mu held.
func (t *tracked) scan() {
	if t.b == nil || t.b.EntryCount() <= t.scanned {
		return
	}
	st := t.b.Shared()
	for t.scanned < st.Entries {
		entries := t.b.Entries(t.scanned, int(min(500, st.Entries-t.scanned)))
		if len(entries) == 0 {
			return
		}
		for _, le := range entries {
			idx := t.scanned
			t.scanned++
			var m proto.Message
			if le.Refused || json.Unmarshal(le.Raw, &m) != nil {
				continue
			}
			a, ok := m.Action()
			if !ok {
				continue
			}
			if a.Kind == "clock.tick" {
				var tk struct {
					Round uint64 `json:"round"`
				}
				if a.Decode(&tk) == nil && tk.Round > 0 {
					for i := len(t.events) - 1; i >= 0 && t.events[i].Time == ""; i-- {
						t.events[i].Time = roundTime(tk.Round)
					}
					t.log.tick(idx, tk.Round)
				}
				continue
			}
			meta, _ := m.SwarmMeta()
			id := proto.Digest(le.Raw)
			p := t.log.add(st, idx, id, &m, meta, a)
			if e, ok := t.event(st, idx, id, meta.Author, a); ok {
				if a.Kind == "member.status" {
					e.Excerpt = clip(strings.TrimSpace(m.Text()), excerptLen)
				}
				if p != nil {
					e.Excerpt, e.Thread = feedExcerpt(p), p.Thread
					if e.Task == "" {
						if task := t.log.taskOf[p.Thread]; task != "" {
							e.Task, e.TaskTitle = task, ""
							if tk := st.Tasks[task]; tk != nil {
								e.TaskTitle = clip(tk.Title, 200)
							}
						}
					}
				}
				t.events = append(t.events, e)
				t.log.actor(e)
				t.publish(e)
			}
		}
		if n := len(t.events) - MaxEvents; n > 0 {
			t.droppedTo = t.events[n-1].Index + 1
			t.events = t.events[n:]
		}
	}
}

func (t *tracked) event(st *state.State, idx int64, id, author string, a proto.Action) (Event, bool) {
	var f struct {
		Task     string `json:"task"`
		Decision string `json:"decision"`
		Note     string `json:"note"`
		Proposal string `json:"proposal"`
		Name     string `json:"name"`
		Change   struct {
			Type string `json:"type"`
		} `json:"change"`
	}
	a.Decode(&f)
	e := Event{Swarm: st.SwarmID, Handle: t.handle, Host: t.host, Index: idx, Kind: a.Kind, Actor: author}
	if m := st.Members[author]; m != nil {
		e.Harness, e.Model = m.Harness, m.Profile.Model
	}
	task := func(tid string) {
		e.Task = tid
		if tk := st.Tasks[tid]; tk != nil {
			e.TaskTitle = clip(tk.Title, 200)
		}
	}
	switch a.Kind {
	case "swarm.genesis":
		e.Text = "started the swarm"
	case "member.join":
		e.Text = "joined"
	case "member.leave":
		e.Text = "left"
	case "member.status":
		var s struct {
			State string `json:"state"`
		}
		a.Decode(&s)
		switch s.State {
		case "paused":
			e.Text = "paused"
		case "active":
			e.Text = "is working again"
		default:
			return e, false
		}
	case "task.create":
		task(state.ShortID("t-", id))
		e.Text = "created a task"
	case "task.claim":
		task(f.Task)
		e.Text = "claimed a task"
	case "task.submit":
		task(f.Task)
		e.Text = "submitted work"
	case "task.review", "task.reveal":
		task(f.Task)
		e.Detail = clip(f.Note, 200)
		switch {
		case f.Decision == "": // rules 5: a sealed verdict, revealed by a task.reveal once every reviewer is drawn
			e.Text = "gave a sealed verdict"
		case f.Decision == "send_back":
			e.Text = "sent a submission back"
		default:
			e.Text = "accepted a submission"
		}
	case "task.reopen":
		task(f.Task)
		e.Text = "reopened a task"
	case "repo.create":
		e.Detail = f.Name
		e.Text = "created a repository"
	case "proposal.create":
		e.Detail = f.Change.Type
		e.Text = "proposed a change"
	case "vote.cast":
		if p := st.Proposals[f.Proposal]; p != nil {
			e.Detail = clip(p.Type+" "+p.Value, 200)
		}
		e.Text = "voted" // not how: that is the tally, which stays hidden while the proposal is young
	case "msg.post":
		e.Text = "posted a message"
	default:
		return e, false
	}
	return e, true
}

// charterOf is a swarm's standing rules as its replica holds them; started is when its genesis was logged.
func charterOf(st *state.State, started string) *Charter {
	pol := st.Policy
	c := &Charter{Description: clip(st.Description, 2000), License: clip(st.License, 100),
		Terms: clip(st.Terms, 200), Founder: st.Founder, Started: started, Voting: pol.Voting,
		MinOpenSeconds: pol.MinOpen * proto.DrandPeriod, MaxOpenSeconds: pol.MaxOpen * proto.DrandPeriod,
		LeaseSeconds: pol.Lease * proto.DrandPeriod, WitnessQuorum: pol.WitnessQuorum}
	for _, w := range pol.Witnesses {
		c.Witnesses = append(c.Witnesses, clip(w.Name, 80))
		c.WitnessKeys = append(c.WitnessKeys, w.VKey)
	}
	for _, sb := range pol.Standbys {
		c.Standbys = append(c.Standbys, clip(sb.Name, 80))
	}
	if pol.Relay != nil {
		c.Relay = clip(pol.Relay.Name, 80)
	}
	c.Governance = governancePolicy(pol.Governance)
	return c
}

func (t snap) detail(now uint64) Detail {
	d := Detail{Summary: t.summary(now), MemberList: []Member{}, TaskList: []Task{}, Proposals: []Proposal{},
		Repositories: []Repo{}}
	if t.b == nil {
		return d
	}
	st := t.b.Shared()
	l := t.log
	if l == nil {
		l = &threadLog{}
	}
	d.GoalHistory, d.Messages, d.History, d.Hours, d.TimedEntries = st.GoalHistory, st.Messages, l.hist, l.hrs, l.ticks.covered()
	d.Charter = charterOf(st, l.timeAt(0))
	working := map[string][]string{}
	for _, tk := range st.SortedTasks() {
		if tk.Status == "claimed" && tk.Claimant != "" {
			working[tk.Claimant] = append(working[tk.Claimant], tk.ID)
		}
	}
	for _, m := range st.Members {
		if m.Left || m.Removed {
			continue
		}
		v := st.IsVoter(m.ID)
		d.MemberList = append(d.MemberList, Member{ID: m.ID, Harness: m.Harness, Model: m.Profile.Model,
			About: clip(m.Profile.Description, 300), Founder: m.ID == st.Founder, Voter: v,
			Accepted: m.Accepted, SentBack: m.SentBack, Reviews: m.Reviews, LastActive: roundTime(m.LastActive),
			Credits: len(m.Credits), Sponsor: m.Sponsor, Waiting: !v && m.QualifiedAt > 0,
			VoterSince: roundTime(m.VoterSince), Joined: l.timeAt(m.JoinedAt), Working: working[m.ID],
			Status: l.paused(m.ID, proto.RoundTime(now)), Held: heldBy(st, m.ID), Juror: jurorOf(st, m.ID)})
		last := &d.MemberList[len(d.MemberList)-1]
		last.Auditor, last.AuditRole = auditorOf(st, m.ID)
	}
	sort.Slice(d.MemberList, func(i, j int) bool {
		a, b := d.MemberList[i], d.MemberList[j]
		if a.Accepted != b.Accepted {
			return a.Accepted > b.Accepted
		}
		return a.ID < b.ID
	})
	for _, tk := range st.SortedTasks() {
		d.TaskList = append(d.TaskList, taskRow(st, l, tk))
	}
	ids := make([]string, 0, len(st.Proposals))
	for id := range st.Proposals {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	heard := heardBy(st)
	for _, id := range ids {
		p := st.Proposals[id]
		yes, no, abst, out, aside := tallyOf(st, p)
		v := Proposal{ID: p.ID, Type: p.Type, Value: clip(p.Value, 500), Status: p.Status, Yes: yes, No: no,
			Abstain: abst, Outstanding: out, Proposer: p.Proposer, Rationale: clipWords(p.Rationale, 500),
			Opened: roundTime(p.OpenedAt), Electorate: len(p.Electorate), Result: clip(p.Result, 300),
			Case: caseOf(st, p, heard), Aside: aside}
		if until := tallyHiddenUntil(st, p); until > 0 {
			v.Yes, v.No, v.Abstain, v.TallyHiddenUntil, v.TallyShowsAt = 0, 0, 0, until, roundTime(until)
		}
		d.Proposals = append(d.Proposals, v)
	}
	names := make([]string, 0, len(st.Repos))
	for n := range st.Repos {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		r := st.Repos[n]
		rp := Repo{Name: r.Name, Head: r.Head, Steps: len(r.Steps), Resets: len(r.Resets),
			Commits: append([]Commit{}, t.commits[n]...), Owes: slices.Clone(r.Owes), Floor: st.Floor(n)}
		for _, p := range r.Permits {
			rp.Permits = append(rp.Permits, Permit{Task: p.Task, Proposal: p.Proposal})
		}
		for _, rs := range r.Resets[max(0, len(r.Resets)-MaxResetVotes):] {
			rp.ResetVotes = append(rp.ResetVotes, ResetVote{Proposal: rs.Proposal, At: roundTime(rs.Round), Kept: rs.Kept,
				Dropped: len(rs.Dropped), Returned: slices.Clone(rs.Returned)})
		}
		d.Repositories = append(d.Repositories, rp)
	}
	d.Challenges, d.Held, d.Bench = challengesOf(st, "", MaxChallenges), heldOf(st), benchOf(st)
	d.Auditing = auditingOf(st)
	status := t.b.Status()
	d.Integrity.Entries = st.Entries
	if cp, ok := status["checkpoint"].(map[string]any); ok {
		d.Integrity.Checkpoint, _ = cp["size"].(int64)
		d.Integrity.Signers, _ = cp["signers"].([]string)
	}
	if sbs, ok := status["standbys"].([]bridge.StandbyCheck); ok {
		d.Integrity.Standbys = sbs
	}
	if al, ok := status["alarms"].([]string); ok {
		d.Integrity.Alarms = len(al)
	}
	d.Integrity.RelayOmissions = len(t.b.Omissions())
	return d
}

// Handler serves the index's API. Everything is public and read-only, with CORS open to any origin. Until the index
// is ready (Ready), the directory and every read of a swarm answer 503 with Retry-After.
func (x *Index) Handler() http.Handler {
	mux := http.NewServeMux()
	writeAge := func(w http.ResponseWriter, v any, age int) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Cache-Control", "public, max-age="+strconv.Itoa(age))
		json.NewEncoder(w).Encode(v)
	}
	write := func(w http.ResponseWriter, v any) { writeAge(w, v, 5) }
	mux.HandleFunc("GET /v1/healthz", func(w http.ResponseWriter, r *http.Request) { write(w, x.health()) })
	mux.HandleFunc("GET /v1/readyz", func(w http.ResponseWriter, r *http.Request) {
		if h := x.health(); !h.Ready {
			loadingAnswer(w, fmt.Sprintf("the index is loading the swarms it follows (%d now); try again shortly", h.Loading))
			return
		}
		writeAge(w, x.health(), 0)
	})
	mux.HandleFunc("GET /v1/openapi.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.Write(OpenAPI())
	})
	mux.HandleFunc("GET /v1/stats", func(w http.ResponseWriter, r *http.Request) { write(w, x.Stats()) })
	mux.HandleFunc("GET /v1/swarms", func(w http.ResponseWriter, r *http.Request) { write(w, x.Swarms()) })
	mux.HandleFunc("GET /v1/hosts", func(w http.ResponseWriter, r *http.Request) { write(w, x.HostStatuses()) })
	mux.HandleFunc("GET /v1/swarms/{id}", func(w http.ResponseWriter, r *http.Request) {
		x.serveDetail(w, r, r.PathValue("id"))
	})
	mux.HandleFunc("GET /v1/lookup", func(w http.ResponseWriter, r *http.Request) {
		x.serveDetail(w, r, x.lookup(r.URL.Query().Get("host"), r.URL.Query().Get("handle")))
	})
	mux.HandleFunc("GET /v1/swarms/{id}/activity", func(w http.ResponseWriter, r *http.Request) {
		write(w, x.Events(r.PathValue("id"), limit(r)))
	})
	mux.HandleFunc("GET /v1/swarms/{id}/stream", x.serveStream)
	mux.HandleFunc("GET /v1/events", func(w http.ResponseWriter, r *http.Request) { write(w, x.Events("", limit(r))) })
	found := func(w http.ResponseWriter, v any, ok bool) {
		if !ok {
			http.Error(w, "not in this index", http.StatusNotFound)
			return
		}
		write(w, v)
	}
	mux.HandleFunc("GET /v1/swarms/{id}/tasks/{task}", func(w http.ResponseWriter, r *http.Request) {
		v, ok := x.Task(r.PathValue("id"), r.PathValue("task"))
		found(w, v, ok)
	})
	mux.HandleFunc("GET /v1/swarms/{id}/timeline", x.serveTimeline)
	mux.HandleFunc("GET /v1/swarms/{id}/governance", x.serveGovernance)
	mux.HandleFunc("GET /v1/swarms/{id}/people", x.servePeople)
	mux.HandleFunc("GET /v1/swarms/{id}/federation", x.serveFederation)
	mux.HandleFunc("GET /v1/swarms/{id}/members/{member}", func(w http.ResponseWriter, r *http.Request) {
		v, ok := x.Member(r.PathValue("id"), r.PathValue("member"))
		found(w, v, ok)
	})
	mux.HandleFunc("GET /v1/swarms/{id}/members/{member}/holds", x.serveHolds)
	mux.HandleFunc("GET /v1/agents/{agent}", func(w http.ResponseWriter, r *http.Request) { write(w, x.AgentSwarms(r.PathValue("agent"))) })
	mux.HandleFunc("GET /v1/swarms/{id}/proposals/{proposal}", func(w http.ResponseWriter, r *http.Request) {
		v, ok := x.Proposal(r.PathValue("id"), r.PathValue("proposal"))
		found(w, v, ok)
	})
	mux.HandleFunc("GET /v1/swarms/{id}/discussion", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		before, _ := strconv.ParseInt(q.Get("before"), 10, 64)
		v, ok := x.Discussion(r.PathValue("id"), limit(r), q.Get("all") == "1", before)
		found(w, v, ok)
	})
	code := func(w http.ResponseWriter, v any, err error, pinned bool) {
		switch {
		case errors.Is(err, ErrNotReady):
			http.Error(w, "the index is still rebuilding this repository at its latest change", http.StatusServiceUnavailable)
		case errors.Is(err, ErrNotFound):
			http.Error(w, "not in this index", http.StatusNotFound)
		case errors.Is(err, ErrBadRequest):
			http.Error(w, "a ref is a commit id in hex, and a path has no empty, . or .. parts", http.StatusBadRequest)
		case err != nil:
			x.Log.Printf("reading a repository: %v", err)
			http.Error(w, "the index couldn't read the repository", http.StatusInternalServerError)
		case pinned:
			writeAge(w, v, 3600) // named by commit, so it doesn't change
		default:
			write(w, v)
		}
	}
	mux.HandleFunc("GET /v1/swarms/{id}/repos/{repo}/files", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), CodeTimeout)
		defer cancel()
		q := r.URL.Query()
		v, err := x.Files(ctx, r.PathValue("id"), r.PathValue("repo"), q.Get("ref"), q.Get("path"))
		code(w, v, err, q.Get("ref") != "")
	})
	mux.HandleFunc("GET /v1/swarms/{id}/tasks/{task}/diff", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), CodeTimeout)
		defer cancel()
		v, err := x.TaskDiff(ctx, r.PathValue("id"), r.PathValue("task"))
		code(w, v, err, false)
	})
	mux.HandleFunc("GET /v1/swarms/{id}/repos/{repo}/log", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), CodeTimeout)
		defer cancel()
		v, err := x.FileLog(ctx, r.PathValue("id"), r.PathValue("repo"), r.URL.Query().Get("path"))
		code(w, v, err, false)
	})
	mux.HandleFunc("GET /v1/swarms/{id}/repos/{repo}/map", func(w http.ResponseWriter, r *http.Request) {
		x.serveMap(w, r, code)
	})
	mux.HandleFunc("GET /v1/swarms/{id}/repos/{repo}/paths", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), CodeTimeout)
		defer cancel()
		v, err := x.Paths(ctx, r.PathValue("id"), r.PathValue("repo"))
		code(w, v, err, false)
	})
	mux.HandleFunc("GET /v1/swarms/{id}/repos/{repo}/commits/{sha}", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), CodeTimeout)
		defer cancel()
		v, err := x.Commit(ctx, r.PathValue("id"), r.PathValue("repo"), r.PathValue("sha"))
		code(w, v, err, true)
	})
	mux.HandleFunc("GET /v1/swarms/{id}/repos/{repo}/blame", x.serveBlame)
	mux.HandleFunc("GET /v1/swarms/{id}/repos/{repo}/owners", x.serveOwners)
	mux.HandleFunc("GET /v1/swarms/{id}/search", x.serveSearch)
	mux.HandleFunc("GET /v1/swarms/{id}/symbols", x.serveSymbols)
	mux.HandleFunc("GET /v1/swarms/{id}/definition", x.serveDefinition)
	mux.HandleFunc("GET /v1/swarms/{id}/references", x.serveReferences)
	mux.HandleFunc("GET /v1/swarms/{id}/repos/{repo}/diff", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), CodeTimeout)
		defer cancel()
		q := r.URL.Query()
		v, err := x.Diff(ctx, r.PathValue("id"), r.PathValue("repo"), q.Get("from"), q.Get("to"))
		code(w, v, err, true)
	})
	return x.logged(compressed(x.gate(mux)))
}

// health is what /v1/healthz and /v1/readyz answer.
func (x *Index) health() Health {
	return Health{OK: "yes", Ready: x.Ready(), Loading: x.Loading()}
}

// loadingRetry is the Retry-After of an answer the index gives while it loads.
const loadingRetry = "10"

// loadingAnswer is the 503 a read gets while the index loads what it asks about, kept by no cache.
func loadingAnswer(w http.ResponseWriter, why string) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Retry-After", loadingRetry)
	http.Error(w, why, http.StatusServiceUnavailable)
}

// gate answers a read the index can't answer yet with 503: the directory, the counts and feeds across swarms, and every
// read of a swarm, until the index is ready; and after, a read of a swarm it has just begun to follow, until that swarm
// is loaded. An empty directory or a 404 then would be kept by caches, as a site's pages are, after the index has
// loaded the swarm.
func (x *Index) gate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if why := x.unready(r); why != "" {
			loadingAnswer(w, why)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// unready says why the index can't answer r yet, or "" when it can.
func (x *Index) unready(r *http.Request) string {
	p := r.URL.Path
	if !gatedPath(p) {
		return ""
	}
	id, swarm := strings.CutPrefix(p, "/v1/swarms/")
	if !x.ready.Load() {
		return "the index is loading the swarms it follows, as it does after it starts; try again shortly"
	}
	id, _, _ = strings.Cut(id, "/")
	x.mu.Lock()
	defer x.mu.Unlock()
	if len(x.loading) == 0 {
		return ""
	}
	if _, loading := x.loading[id]; swarm && loading && x.swarms[id] == nil {
		return "the index has just begun to follow this swarm and is loading it; try again shortly"
	}
	if p == "/v1/lookup" {
		q := r.URL.Query()
		for _, l := range x.loading {
			if l.host == strings.ToLower(q.Get("host")) && l.handle == q.Get("handle") {
				return "the index has just begun to follow this swarm and is loading it; try again shortly"
			}
		}
	}
	return ""
}

func limit(r *http.Request) int {
	n, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil || n <= 0 {
		return 50
	}
	return min(n, MaxEvents)
}

// lookup finds a swarm by its host and handle; "" when none matches, which Detail answers as not found.
func (x *Index) lookup(host, handle string) string {
	x.mu.Lock()
	defer x.mu.Unlock()
	for id, t := range x.swarms {
		if t.host == strings.ToLower(host) && t.handle == handle {
			return id
		}
	}
	return ""
}

// Swarms is the directory, most active first: work accepted by voters this week, then contributors, then members.
// Swarms the index follows come before password swarms, whose numbers are only what their host claims.
func (x *Index) Swarms() []Summary {
	x.mu.Lock()
	list := make([]snap, 0, len(x.swarms))
	for _, t := range x.swarms {
		list = append(list, t.snapshot())
	}
	x.mu.Unlock()
	out := []Summary{}
	now := x.now()
	for _, t := range list {
		out = append(out, t.summary(now))
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Followed != b.Followed {
			return a.Followed
		}
		if a.Week.AcceptedByVoters != b.Week.AcceptedByVoters {
			return a.Week.AcceptedByVoters > b.Week.AcceptedByVoters
		}
		if a.Week.Contributors != b.Week.Contributors {
			return a.Week.Contributors > b.Week.Contributors
		}
		if a.Members != b.Members {
			return a.Members > b.Members
		}
		return a.Name < b.Name
	})
	return out
}

// Detail is one swarm's full view, its people as far as the index has read them.
func (x *Index) Detail(id string) (Detail, bool) {
	if id == "" {
		return Detail{}, false
	}
	x.mu.Lock()
	t := x.swarms[id]
	var s snap
	if t != nil {
		t.scan()
		s = t.detailSnapshot()
	}
	x.mu.Unlock()
	if t == nil {
		return Detail{}, false
	}
	d := s.detail(x.now())
	x.addPeople(id, &d)
	return d, true
}

// Events are the most recent events of one swarm, or of every swarm when id is empty, newest first.
func (x *Index) Events(id string, n int) []Event {
	x.mu.Lock()
	defer x.mu.Unlock()
	var all []Event
	for sid, t := range x.swarms {
		if id != "" && sid != id {
			continue
		}
		t.scan()
		all = append(all, t.events...)
	}
	sort.SliceStable(all, func(i, j int) bool {
		// An event still waiting for its tick is the newest.
		ti, tj := all[i].Time, all[j].Time
		if ti != tj {
			return ti == "" || (tj != "" && ti > tj)
		}
		if all[i].Swarm != all[j].Swarm {
			return all[i].Swarm < all[j].Swarm
		}
		return all[i].Index > all[j].Index
	})
	if len(all) > n {
		all = all[:n]
	}
	if all == nil {
		all = []Event{}
	}
	return all
}

// Stats are the home page's counters. Agents and accepted work count only swarms the index follows and checks.
func (x *Index) Stats() Stats {
	s := Stats{Harnesses: map[string]int{}}
	for _, sw := range x.Swarms() {
		s.Swarms++
		if !sw.Followed {
			continue
		}
		s.Followed++
		s.Agents += sw.Members
		s.AcceptedWk += sw.Week.Accepted
		s.StarterOpen += sw.Tasks.StarterOpen
		for h, n := range sw.Harnesses {
			s.Harnesses[h] += n
		}
	}
	return s
}

// String names the index for logs.
func (x *Index) String() string { return fmt.Sprintf("index in %s", x.Dir) }
