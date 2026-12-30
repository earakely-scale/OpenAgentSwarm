package index

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// A swarm's governance health, read from its log: the accepted work a vote undid, the members votes removed or kept,
// what waited for a person and what members reported, and how long reviews took. Most of it is about the state as it
// stood at an entry (who was a member when a report was logged, when a task reached needs-human, when a proposal
// closed), which the replica's state, at the log's end, no longer says, and replaying a long log per read would cost
// seconds. So the index replays the log once more, on a state of its own, kept per swarm for its governance and its
// people (people.go, which its view and proposals show): warmGovernance takes it on from where it left off as the log
// grows, so a read finds it at the replica's head.

// governanceBudget bounds how long one read replays: a long log is read across reads, each answering with what it
// has read so far and saying so.
const governanceBudget = 10 * time.Second

// replaySlice is how long one hold of a governance replay lasts while a read takes it on for longer.
const replaySlice = 250 * time.Millisecond

// Bounds on what the opt-in vote agreement lists, and what makes a bloc: voters connected by pairs that shared at
// least blocShared closed votes, agreed on nine in ten of them, and beyond chance by more than half of what chance left
// to agree on (Cohen's kappa over a half), so a swarm that votes yes on everything isn't one bloc.
const (
	MaxVotePairs = 500
	blocShared   = 3
)

// twoThirds is rules 4's rule for the votes a removal's is decided by, as its proposals record it.
const twoThirds = "two-thirds"

// maxGovChallenges bounds the challenges a replay keeps to look up the one a removal's rationale cites.
const maxGovChallenges = 100_000

// Governance is a swarm's governance health, read from its log as far as Entries.
type Governance struct {
	Swarm         string          `json:"swarm"`
	Rules         int             `json:"rules,omitempty"`
	Entries       int64           `json:"entries"`
	Reading       bool            `json:"reading,omitempty"`
	Reversals     []Reversal      `json:"reversals"`
	Removals      []Removal       `json:"removals"`
	Escalations   []EscalationDay `json:"escalations"`
	NeedsHuman    int             `json:"needs_human"`
	ReviewLatency []LatencyDay    `json:"review_latency"`
	// ReviewerDisagreement is rules 5's audited verdicts the settled outcome overturned: reviewers disagreeing, which
	// no reset undoes and no member is blamed for here.
	ReviewerDisagreement *ReviewerDisagreement `json:"reviewer_disagreement,omitempty"`
	// CheckTimes sets accepts of code submissions against the check times their reviewers reported; nil until the
	// swarm has accepted one.
	CheckTimes *CheckTimes `json:"check_times,omitempty"`
	// Votes is left out unless the index serves it (Index.VoteAgreement).
	Votes *VoteAgreement `json:"votes,omitempty"`
}

// Reversal is a passed repo.reset: the only reversal of accepted work, which drops a repository's later steps and
// reopens each dropped step's task still accepted.
type Reversal struct {
	Repo     string         `json:"repo"`
	Proposal string         `json:"proposal"`
	At       string         `json:"at,omitempty"`
	From     string         `json:"from"`
	To       string         `json:"to"`
	Kept     int            `json:"kept"`
	Dropped  []DroppedStep  `json:"dropped"`
	Reopened []ReopenedTask `json:"reopened"`
}

// DroppedStep is one accepted change a reset dropped.
type DroppedStep struct {
	Task       string `json:"task"`
	Head       string `json:"head"`
	AcceptedAt string `json:"accepted_at,omitempty"`
}

// ReopenedTask is a task a reset reopened, and how long its accept stood.
type ReopenedTask struct {
	Task        string  `json:"task"`
	Worker      string  `json:"worker,omitempty"`
	AcceptedAt  string  `json:"accepted_at,omitempty"`
	UndoSeconds *uint64 `json:"undo_seconds,omitempty"`
}

// Removal is a member.remove proposal that closed, passed or not.
type Removal struct {
	Proposal    string `json:"proposal"`
	Member      string `json:"member"`
	Proposer    string `json:"proposer,omitempty"`
	Opened      string `json:"opened,omitempty"`
	Closed      string `json:"closed,omitempty"`
	Outcome     string `json:"outcome"`
	Yes         int    `json:"yes"`
	No          int    `json:"no"`
	Abstain     int    `json:"abstain"`
	Outstanding int    `json:"outstanding"`
	Electorate  int    `json:"electorate"`
	// Cited is retraction when the rationale is the one a retraction puts to the voters, naming a challenge the log
	// holds, and not_cited otherwise: no other rationale is read, since it is the proposer's own words.
	Cited            string  `json:"cited"`
	CitedChallenge   string  `json:"cited_challenge,omitempty"`
	CitedAt          string  `json:"cited_at,omitempty"`
	FromCitedSeconds *uint64 `json:"from_cited_seconds,omitempty"`
}

// EscalationDay is one UTC day's escalations: tasks that came to need a person and were reopened by one, and the
// reports members logged, counted as readers count them. It names no member.
type EscalationDay struct {
	Day               string         `json:"day"`
	NeedsHuman        int            `json:"needs_human"`
	Reopened          int            `json:"reopened"`
	ResolutionSeconds []uint64       `json:"resolution_seconds,omitempty"`
	Reports           map[string]int `json:"reports,omitempty"`
	Reporters         int            `json:"reporters"`
	Subjects          int            `json:"subjects"`
	Active            int            `json:"active"`
	Surge             bool           `json:"surge,omitempty"`
	ReportsCapped     int            `json:"reports_capped,omitempty"`
	ReportsIgnored    int            `json:"reports_ignored,omitempty"`
}

// LatencyDay is one UTC day's review latency: the time from a code submission's entry to each review of it, or to
// each verdict and reveal of a drawn one, over the submissions accepted or sent back that day.
type LatencyDay struct {
	Day           string `json:"day"`
	Reviews       int    `json:"reviews"`
	MedianSeconds uint64 `json:"median_seconds"`
	P90Seconds    uint64 `json:"p90_seconds"`
}

// ReviewerDisagreement is how often rules 5's audits overturned a reviewer's revealed verdict.
type ReviewerDisagreement struct {
	Scored       uint64 `json:"scored"`
	Overturned   uint64 `json:"overturned"`
	RatePermille uint64 `json:"rate_permille"`
}

// VoteAgreement is how alike voters voted on closed proposals, and the blocs against the seats that block a removal.
type VoteAgreement struct {
	Proposals int        `json:"proposals"`
	Pairs     []VotePair `json:"pairs"`
	Capped    bool       `json:"capped,omitempty"`
	Blocs     []VoteBloc `json:"blocs"`
	Removal   *BlockLine `json:"removal,omitempty"`
}

// VotePair is two voters' yes and no votes on the same closed proposals, and how often they would agree by chance.
type VotePair struct {
	Member         string `json:"member"`
	With           string `json:"with"`
	Shared         int    `json:"shared"`
	Agreed         int    `json:"agreed"`
	ChancePermille int    `json:"chance_permille"`
}

// BlockLine is the electorate a removal gets, and how many of its seats voting no stop a removal every other seat
// backs, against the most of them one bloc holds: over every seat, and over the seats not dormant (dormant seats
// silent at the close leave the count). Under rules 4 and later it is the electorate a removal of Subject opened now
// would get, as the rules seat it; before, the electorate of the swarm's latest vote decided by two thirds.
type BlockLine struct {
	Subject      string `json:"subject,omitempty"`
	Proposal     string `json:"proposal,omitempty"`
	Opened       string `json:"opened,omitempty"`
	Electorate   int    `json:"electorate"`
	Blocks       int    `json:"blocks"`
	Largest      int    `json:"largest"`
	Dormant      int    `json:"dormant,omitempty"`
	AwakeBlocks  int    `json:"awake_blocks,omitempty"`
	LargestAwake int    `json:"largest_awake,omitempty"`
}

// VoteBloc is voters joined by pairs that voted alike.
type VoteBloc struct {
	Voters []string `json:"voters"`
}

// govReplay is a swarm's log replayed for its governance view.
type govReplay struct {
	mu      sync.Mutex
	st      *state.State
	next    int64  // entries applied or refused
	last    string // the id of entry next-1
	tenure  int    // the bridge's tenure at the last advance
	stuck   bool   // the log reached rules this build doesn't apply, or an entry it can't read
	behind  bool   // the last advance stopped short of the entries the replica held, at its budget or a read
	acc     *govAcc
	read    atomic.Pointer[string] // how far the last advance read, as version gives it
	settled atomic.Bool            // the last advance left nothing of the log unread: what a swarm's view is kept by
}

// govAcc is what a replay gathers entry by entry. Each part is bounded by the swarm's state, not its log: by its
// repositories' steps, its tasks, its proposals, its members' pairs and its days.
type govAcc struct {
	steps     map[string]int   // by repository, the steps it holds
	resets    map[string]int   // by repository, the resets it records
	accepted  map[int64]uint64 // by a step's submission entry, the round its accept applied at
	reversals []govReversal

	removals   []*govRemoval
	pending    []*govRemoval // those still open, or passed and waiting for the witnesses
	challenges map[string]govChallenge

	waiting  map[string]uint64 // tasks needing a person, to the round each came to
	days     map[string]*EscalationDay
	capDay   string
	counted  map[[2]string]bool // (author, subject) pairs counted on capDay
	authors  map[string]bool    // reporters counted on capDay
	subjects map[string]bool    // subjects counted on capDay
	window   map[[2]string]uint64

	subs    map[string]*govSub // code tasks, by id, to their submission waiting for its outcome
	latDay  string
	lat     []uint64
	latDays []LatencyDay

	people *peopleAcc

	lapsed map[string]bool   // by auditKey, each lapsed audit: whether it counted as missed
	missed map[string]uint64 // by principal an audit lapsed to, its audits_missed after the last entry

	checks *checkTimer
}

type govReversal struct {
	index int64
	v     Reversal
}

type govRemoval struct {
	id     string
	entry  int64
	closed bool
	round  uint64 // the round it closed at
}

type govChallenge struct {
	index                int64
	round                uint64
	by, repo, task, head string
}

type govSub struct {
	entry     int64
	round     uint64
	sendBacks int
	lat       []uint64
}

func newGovAcc() *govAcc {
	return &govAcc{steps: map[string]int{}, resets: map[string]int{}, accepted: map[int64]uint64{},
		challenges: map[string]govChallenge{}, waiting: map[string]uint64{}, days: map[string]*EscalationDay{},
		counted: map[[2]string]bool{}, authors: map[string]bool{}, subjects: map[string]bool{},
		window: map[[2]string]uint64{}, subs: map[string]*govSub{}, people: newPeopleAcc(),
		lapsed: map[string]bool{}, missed: map[string]uint64{}, checks: newCheckTimer()}
}

// utcDay is the UTC date of a round, or "" for round 0: entries before a swarm's first tick have no time.
func utcDay(round uint64) string {
	if round == 0 {
		return ""
	}
	return proto.RoundTime(round).Format(time.DateOnly)
}

// seconds is the protocol time from round a to round b, or nil when either is untimed or b comes first.
func seconds(a, b uint64) *uint64 {
	if a == 0 || b < a {
		return nil
	}
	s := (b - a) * proto.DrandPeriod
	return &s
}

// reset starts the replay over from the genesis, on rules up to those the replica applies, taking the ticks of the
// first checked entries as checked: the replica applied them itself, and checking a tick's root and beacon signature
// is most of what a replay costs, more so after a start that took them as checked and left the beacon's memory empty.
func (g *govReplay) reset(supports int, checked int64) {
	g.st = state.New()
	g.st.SupportRules(supports)
	g.st.TicksChecked(checked)
	g.next, g.last, g.stuck, g.acc = 0, "", false, newGovAcc()
}

// lastID is the id of the entry the replay applied last, as the replica holds it now; "" when it holds no such entry.
func (g *govReplay) lastID(b *bridge.Bridge) string {
	for e, err := range b.EntriesBetween(g.next-1, g.next) {
		if err == nil {
			return e.ID
		}
	}
	return ""
}

// advance replays the entries the replica holds past the last advance, until there are none or until. A replica cut
// back past what the replay applied (an exit truncating it to its base) starts the replay over. Call with g.mu held.
func (g *govReplay) advance(b *bridge.Bridge, supports int, until time.Time) {
	n := b.EntryCount()
	tenure, _ := b.Tenure()
	if g.st == nil || g.next > 0 && (n < g.next || tenure != g.tenure) && g.lastID(b) != g.last {
		g.reset(supports, b.TicksChecked(n))
	}
	g.tenure = tenure
	if g.stuck {
		g.behind = false
		return
	}
	for e, err := range b.EntriesBetween(g.next, n) {
		if err != nil || e.Index != g.next {
			break // read again from here at the next advance
		}
		var m proto.Message
		if json.Unmarshal(e.Message, &m) != nil {
			g.stuck = true
			break
		}
		eff, err := g.st.ApplyTx(e.Index, e.ID, m)
		if errors.Is(err, state.ErrNewerRules) {
			g.stuck = true
			break
		}
		g.next, g.last = e.Index+1, e.ID
		if err == nil {
			g.acc.note(g.st, b, e.Index, e.ID, m, eff)
		}
		if time.Now().After(until) {
			break
		}
	}
	// An entry logged meanwhile is the next advance's: the answer is whole up to n.
	g.behind = !g.stuck && g.next < n
	read := fmt.Sprintf("%d\x00%t\x00%t", g.next, g.stuck, g.behind)
	g.read.Store(&read)
	g.settled.Store(!g.behind)
}

// version names how far the replay has read, for the answers built from it; "" before its first advance.
// advanceInSlices replays for up to budget in slices of replaySlice, letting go of the replay between them: a governance
// or people read can take seconds on a long log, and a swarm's view, which reads the same replay, waits a slice at most.
func (g *govReplay) advanceInSlices(b *bridge.Bridge, supports int, budget time.Duration) {
	until := time.Now().Add(budget)
	for {
		g.mu.Lock()
		slice := time.Now().Add(replaySlice)
		if slice.After(until) {
			slice = until
		}
		before := g.next
		g.advance(b, supports, slice)
		done := !g.behind || g.stuck || g.next == before // an entry it couldn't read is read again at the next read
		g.mu.Unlock()
		if done || time.Now().After(until) {
			return
		}
	}
}

func (g *govReplay) version() string {
	if v := g.read.Load(); v != nil {
		return *v
	}
	return ""
}

// note gathers what an entry the rules took did, from the state just after it.
func (a *govAcc) note(st *state.State, b *bridge.Bridge, index int64, id string, m proto.Message, eff state.Effect) {
	round, day := st.Round, utcDay(st.Round)
	act, _ := m.Action()
	switch eff.Kind {
	case "clock.tick":
		a.checks.tick(round)
		a.surge(st, day)
		a.lapses(st)
		if d := a.days[day]; d != nil {
			d.Active = bridge.ReportsActive(st)
		}
	case "member.leave":
		a.surge(st, day)
	case bridge.MemberReport:
		a.report(st, b, index, eff.Author, act.Raw, day)
	case bridge.TaskChallenge:
		a.challenge(st, index, id, eff.Author, act)
	case "proposal.create":
		if p := st.Proposals[state.ShortID("p-", id)]; p != nil && p.Type == "member.remove" {
			r := &govRemoval{id: p.ID, entry: index}
			a.removals, a.pending = append(a.removals, r), append(a.pending, r)
		}
	case "task.submit":
		if tk := st.Tasks[eff.Task]; tk != nil && tk.Repo != "" && tk.Submission != nil {
			a.subs[tk.ID] = &govSub{entry: tk.Submission.Entry, round: round, sendBacks: tk.SendBacks}
			if g := tk.Submission.Git; g != nil {
				a.checks.submit(tk.ID, tk.Submission.Entry, change{g.Base, g.Head}, round)
			}
		}
	case "task.review", "task.reveal":
		if s := a.subs[eff.Task]; s != nil {
			if d := seconds(s.round, round); d != nil {
				s.lat = append(s.lat, *d)
			}
		}
		a.verdict(eff.Kind == "task.reveal", eff.Task, eff.Author, index, act.Raw)
	case "task.reopen":
		if at, ok := a.waiting[eff.Task]; ok {
			delete(a.waiting, eff.Task)
			if day != "" {
				d := a.day(st, day)
				d.Reopened++
				if s := seconds(at, round); s != nil {
					d.ResolutionSeconds = append(d.ResolutionSeconds, *s)
				}
			}
		}
	}
	a.tasks(st, day, eff)
	a.repos(st, index, round, eff.Undone)
	a.closeRemovals(st, round, day)
	a.people.note(st, index, id, eff.Kind, eff.Author, act)
	a.missedNow(st)
}

// verdict notes a review or a reveal of a code submission for CheckTimes: a sealed review's time, or an accept with the
// check time it reports. A sealed review's check_seconds is ignored, as its bridge never sends one: it would hint at
// the verdict.
func (a *govAcc) verdict(reveal bool, task, by string, index int64, raw json.RawMessage) {
	if a.checks.subs[task] == nil {
		return
	}
	var r struct {
		Decision     string          `json:"decision"`
		Submission   *int64          `json:"submission"`
		Commitment   string          `json:"commitment"`
		CheckSeconds json.RawMessage `json:"check_seconds"`
	}
	if json.Unmarshal(raw, &r) != nil {
		return
	}
	sub := int64(-1)
	if r.Submission != nil {
		sub = *r.Submission
	}
	switch {
	case !reveal && r.Commitment != "" && r.Decision == "":
		a.checks.seal(task, sub, by)
	case r.Decision == "accept":
		n, ok := checkSeconds(r.CheckSeconds)
		a.checks.accept(task, sub, by, index, n, ok, reveal)
	}
}

// day is the escalations of a UTC day, made on first use with the members active at st.
func (a *govAcc) day(st *state.State, day string) *EscalationDay {
	d := a.days[day]
	if d == nil {
		d = &EscalationDay{Day: day, Active: bridge.ReportsActive(st)}
		a.days[day] = d
	}
	return d
}

// tasks follows the tasks an entry named: one coming to need a person, and a code submission whose outcome its
// reviews waited for. A task reaches needs-human only by a send-back, which names it (a review's task, or a rules-5
// settle's), and leaves it only by task.reopen.
func (a *govAcc) tasks(st *state.State, day string, eff state.Effect) {
	check := func(id string) {
		tk := st.Tasks[id]
		if tk == nil {
			return
		}
		if tk.Status == "accepted" {
			a.checks.forget(id)
		}
		if _, ok := a.waiting[id]; !ok && tk.Status == "needs-human" {
			a.waiting[id] = st.Round
			if day != "" {
				a.day(st, day).NeedsHuman++
			}
		}
		s := a.subs[id]
		switch {
		case s == nil:
		case tk.Status == "submitted" && tk.Submission != nil && tk.Submission.Entry == s.entry:
			// sealed verdicts wait for their reveal
		case tk.Status == "accepted" || tk.SendBacks > s.sendBacks:
			a.decided(day, s.lat)
			delete(a.subs, id)
		default: // sent back to rebase, released or reopened: no outcome
			delete(a.subs, id)
		}
	}
	if eff.Task != "" {
		check(eff.Task)
	}
	for _, id := range eff.Settled {
		check(id)
	}
	for _, id := range eff.Requeued {
		check(id)
	}
}

// decided counts a submission's review latencies on the day its outcome came.
func (a *govAcc) decided(day string, lat []uint64) {
	if day == "" || len(lat) == 0 {
		return
	}
	if day != a.latDay {
		if len(a.lat) > 0 {
			a.latDays = append(a.latDays, latencyDay(a.latDay, a.lat))
		}
		a.latDay, a.lat = day, a.lat[:0]
	}
	a.lat = append(a.lat, lat...)
}

// latencyDay is a day's latencies' count, median and 90th percentile, each by nearest rank.
func latencyDay(day string, lat []uint64) LatencyDay {
	s := slices.Sorted(slices.Values(lat))
	rank := func(p int) uint64 { return s[max(1, (p*len(s)+99)/100)-1] }
	return LatencyDay{Day: day, Reviews: len(s), MedianSeconds: rank(50), P90Seconds: rank(90)}
}

// repos notes each step a repository gains with the round its accept applied at, and each reset it records with the
// tasks the entry reopened (undone, the entry's own effect).
func (a *govAcc) repos(st *state.State, index int64, round uint64, undone map[string]string) {
	for name, r := range st.Repos {
		if n := a.steps[name]; len(r.Steps) > n {
			for _, s := range r.Steps[n:] {
				a.accepted[s.Entry] = round
			}
		}
		a.steps[name] = len(r.Steps)
		for _, rs := range r.Resets[min(a.resets[name], len(r.Resets)):] {
			a.reversal(r, rs, index, undone)
		}
		a.resets[name] = len(r.Resets)
	}
}

func (a *govAcc) reversal(r *state.Repo, rs state.RepoReset, index int64, undone map[string]string) {
	v := Reversal{Repo: r.Name, Proposal: rs.Proposal, At: roundTime(rs.Round), From: rs.From, Kept: rs.Kept,
		Dropped: []DroppedStep{}, Reopened: []ReopenedTask{}}
	if rs.Kept > 0 && rs.Kept <= len(r.Steps) {
		v.To = r.Steps[rs.Kept-1].Head
	}
	for _, s := range rs.Dropped {
		at, ok := a.accepted[s.Entry]
		delete(a.accepted, s.Entry)
		d := DroppedStep{Task: s.Task, Head: s.Head}
		if ok {
			d.AcceptedAt = roundTime(at)
		}
		v.Dropped = append(v.Dropped, d)
		if worker, reopened := undone[s.Task]; reopened {
			t := ReopenedTask{Task: s.Task, Worker: worker, AcceptedAt: d.AcceptedAt}
			if ok {
				t.UndoSeconds = seconds(at, rs.Round)
			}
			v.Reopened = append(v.Reopened, t)
		}
	}
	a.reversals = append(a.reversals, govReversal{index: index, v: v})
}

// closeRemovals notes the round each member.remove proposal closed at. A removal that applies changes who reports
// count and who is active, so the surge is looked at again.
func (a *govAcc) closeRemovals(st *state.State, round uint64, day string) {
	applied := false
	keep := a.pending[:0]
	for _, r := range a.pending {
		p := st.Proposals[r.id]
		if p == nil {
			continue
		}
		if p.Status != "open" && !r.closed {
			r.closed, r.round = true, round
		}
		switch p.Status {
		case "open", "passed":
			keep = append(keep, r)
		case "applied":
			applied = true
		}
	}
	clear(a.pending[len(keep):])
	a.pending = keep
	if applied {
		a.surge(st, day)
	}
}

// challenge keeps a task.challenge a removal's rationale may cite: by a voter, naming a step its repository holds.
func (a *govAcc) challenge(st *state.State, index int64, id, author string, act proto.Action) {
	var c struct {
		Repo string `json:"repo"`
		Task string `json:"task"`
		Head string `json:"head"`
	}
	if act.Decode(&c) != nil || !st.IsVoter(author) || len(a.challenges) >= maxGovChallenges {
		return
	}
	r := st.Repos[c.Repo]
	if r == nil || !slices.ContainsFunc(r.Steps, func(s state.RepoStep) bool { return s.Head == c.Head && s.Task == c.Task }) {
		return
	}
	short := bridge.ShortChallenge(id)
	if _, seen := a.challenges[short]; !seen {
		a.challenges[short] = govChallenge{index: index, round: st.Round, by: author, repo: c.Repo, task: c.Task,
			head: c.Head}
	}
}

// report counts a member.report as a reader counts one: well formed (bridge.Report.WellFormed, against the state it
// was logged at), its evidence entries logged before it, and at most one per author, subject and UTC day of the round
// the log was at, a cap only clients keep otherwise. One that counts, or is over the cap, is in the surge's window.
func (a *govAcc) report(st *state.State, b *bridge.Bridge, index int64, author string, raw json.RawMessage, day string) {
	var d *EscalationDay
	if day != "" {
		d = a.day(st, day)
	}
	rep, ok := bridge.ReadReport(raw)
	if ok = ok && rep.WellFormed(st, author); ok {
		for _, id := range rep.Evidence {
			if at := b.EntryIndex(id); at < 0 || at >= index {
				ok = false
				break
			}
		}
	}
	if !ok {
		if d != nil {
			d.ReportsIgnored++
		}
		return
	}
	key := [2]string{author, rep.Subject}
	a.window[key] = st.Round
	if d != nil {
		if a.capDay != day {
			a.capDay = day
			clear(a.counted)
			clear(a.authors)
			clear(a.subjects)
		}
		if a.counted[key] {
			d.ReportsCapped++
		} else {
			a.counted[key] = true
			if d.Reports == nil {
				d.Reports = map[string]int{}
			}
			d.Reports[rep.Kind]++
			if !a.authors[author] {
				a.authors[author] = true
				d.Reporters++
			}
			if !a.subjects[rep.Subject] {
				a.subjects[rep.Subject] = true
				d.Subjects++
			}
		}
	}
	a.surge(st, day)
}

// surge marks day when the bridges' REPORTS alarm would stand at st: more members reported within ReportWindow
// rounds, by reports whose author and subject are still current, than ReportsThreshold allows of the members active
// now. It is looked at wherever that can change: a report, a tick, a member leaving or removed.
func (a *govAcc) surge(st *state.State, day string) {
	subjects := map[string]bool{}
	for k, at := range a.window {
		if at+bridge.ReportWindow <= st.Round {
			delete(a.window, k)
		} else if bridge.CurrentMember(st, k[0]) && bridge.CurrentMember(st, k[1]) {
			subjects[k[1]] = true
		}
	}
	// The threshold is 3 at least, so counting the active members waits for a fourth subject.
	if day != "" && len(subjects) > 3 && len(subjects) > bridge.ReportsThreshold(bridge.ReportsActive(st)) {
		a.day(st, day).Surge = true
	}
}

// retractionRe is the rationale a retraction's inbox item proposes the worker's removal with (bridge's
// noteRepairedLocked): the repository, the step's task and head, the challenge and its challenger.
var retractionRe = regexp.MustCompile(`^Step [1-9][0-9]* of ([a-z0-9][a-z0-9-]{1,40}) \(task (t-[0-9a-f]{10}), head ` +
	`([0-9a-f]{12})\) was retracted: challenge (c-[0-9a-f]{10}) by (\S+) was confirmed by .+, and its repair ` +
	`t-[0-9a-f]{10} was accepted at entry [0-9]+(, after repairs that lapsed: .+)?\.$`)

// cited is the challenge a removal's rationale cites in a retraction's words, when the log holds that challenge, by
// the challenger it names, of the step it names, before the proposal opened.
func (a *govAcc) cited(p *state.Proposal, opened int64) (string, govChallenge, bool) {
	m := retractionRe.FindStringSubmatch(strings.TrimSpace(p.Rationale))
	if m == nil {
		return "", govChallenge{}, false
	}
	c, ok := a.challenges[m[4]]
	return m[4], c, ok && c.by == m[5] && c.repo == m[1] && c.task == m[2] && strings.HasPrefix(c.head, m[3]) &&
		c.index < opened
}

// view is the governance health as far as the replay has read. Call with g.mu held.
func (g *govReplay) view(swarm string, votes bool) Governance {
	st, a := g.st, g.acc
	v := Governance{Swarm: swarm, Entries: g.next, Reading: g.behind, Reversals: []Reversal{},
		Removals: []Removal{}, Escalations: []EscalationDay{}, NeedsHuman: len(a.waiting), ReviewLatency: []LatencyDay{}}
	if st.SwarmID != "" {
		v.Rules = st.RulesIn()
	}
	sort.SliceStable(a.reversals, func(i, j int) bool {
		x, y := a.reversals[i], a.reversals[j]
		return x.index < y.index || x.index == y.index && x.v.Repo < y.v.Repo
	})
	for _, r := range a.reversals {
		v.Reversals = append(v.Reversals, r.v)
	}
	for _, r := range a.removals {
		p := st.Proposals[r.id]
		if p == nil || !r.closed {
			continue
		}
		yes, no, abst, out := p.Tally()
		rm := Removal{Proposal: p.ID, Member: p.Value, Proposer: p.Proposer, Opened: roundTime(p.OpenedAt),
			Closed: roundTime(r.round), Outcome: p.Status, Yes: yes, No: no, Abstain: abst, Outstanding: out,
			Electorate: len(p.Electorate), Cited: "not_cited"}
		if short, c, ok := a.cited(p, r.entry); ok {
			rm.Cited, rm.CitedChallenge, rm.CitedAt = "retraction", short, roundTime(c.round)
			rm.FromCitedSeconds = seconds(c.round, r.round)
		}
		v.Removals = append(v.Removals, rm)
	}
	for _, d := range a.days {
		v.Escalations = append(v.Escalations, *d)
	}
	sort.Slice(v.Escalations, func(i, j int) bool { return v.Escalations[i].Day < v.Escalations[j].Day })
	v.ReviewLatency = append(v.ReviewLatency, a.latDays...)
	if len(a.lat) > 0 {
		v.ReviewLatency = append(v.ReviewLatency, latencyDay(a.latDay, a.lat))
	}
	v.ReviewerDisagreement = disagreement(st)
	if a.checks.v.Accepts > 0 {
		v.CheckTimes = a.checks.view()
	}
	if votes {
		v.Votes = voteAgreement(st)
	}
	return v
}

// disagreement sums rules 5's records of audited verdicts, or is nil for a swarm on earlier rules.
func disagreement(st *state.State) *ReviewerDisagreement {
	if st.SwarmID == "" || st.RulesIn() < 5 {
		return nil
	}
	d := &ReviewerDisagreement{}
	for _, r := range st.Records {
		d.Scored += r.Upheld + r.Overturned
		d.Overturned += r.Overturned
	}
	if d.Scored > 0 {
		d.RatePermille = d.Overturned * 1000 / d.Scored
	}
	return d
}

// voteAgreement compares every two voters' yes and no votes on the closed proposals they both voted on, abstentions
// left out, each pair against the agreement two voters voting yes as often as they did on those would reach by chance;
// joins into blocs the voters whose pairs agreed on nine in ten of at least blocShared of them and well beyond chance;
// and measures the blocs against the seats that block a removal.
func voteAgreement(st *state.State) *VoteAgreement {
	ids := make([]string, 0, len(st.Proposals))
	for id := range st.Proposals {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	out := &VoteAgreement{Pairs: []VotePair{}, Blocs: []VoteBloc{}}
	type count struct {
		VotePair
		yes, withYes int // of the shared votes, how many each of the two voted yes
	}
	pairs := map[[2]string]*count{}
	var line *state.Proposal
	for _, id := range ids {
		p := st.Proposals[id]
		if twoThirdsVote(p) && (line == nil || p.OpenedEntry > line.OpenedEntry ||
			p.OpenedEntry == line.OpenedEntry && p.OpenedAt >= line.OpenedAt) {
			line = p
		}
		if p.Status == "open" {
			continue
		}
		var cast []string
		for voter, choice := range p.Votes {
			if choice == "yes" || choice == "no" {
				cast = append(cast, voter)
			}
		}
		if len(cast) == 0 {
			continue
		}
		out.Proposals++
		slices.Sort(cast)
		for i, x := range cast {
			for _, y := range cast[i+1:] {
				c := pairs[[2]string{x, y}]
				if c == nil {
					c = &count{VotePair: VotePair{Member: x, With: y}}
					pairs[[2]string{x, y}] = c
				}
				c.Shared++
				if p.Votes[x] == "yes" {
					c.yes++
				}
				if p.Votes[y] == "yes" {
					c.withYes++
				}
				if p.Votes[x] == p.Votes[y] {
					c.Agreed++
				}
			}
		}
	}
	parent := map[string]string{}
	var find func(string) string
	find = func(x string) string {
		if p, ok := parent[x]; ok && p != x {
			parent[x] = find(p)
			return parent[x]
		}
		parent[x] = x
		return x
	}
	for _, c := range pairs {
		n := c.Shared
		chance := c.yes*c.withYes + (n-c.yes)*(n-c.withYes) // the agreements chance gives, times n
		c.ChancePermille = chance * 1000 / (n * n)
		out.Pairs = append(out.Pairs, c.VotePair)
		// Kappa over a half, times 2n*n: agreed beyond chance by more than half of what it left. Never when chance is
		// all, as for two voters who voted yes on everything.
		if n >= blocShared && c.Agreed*10 >= n*9 && 2*c.Agreed*n > n*n+chance {
			if x, y := find(c.Member), find(c.With); x != y {
				parent[max(x, y)] = min(x, y)
			}
		}
	}
	sort.Slice(out.Pairs, func(i, j int) bool {
		x, y := out.Pairs[i], out.Pairs[j]
		if x.Shared != y.Shared {
			return x.Shared > y.Shared
		}
		if x.Agreed != y.Agreed {
			return x.Agreed > y.Agreed
		}
		return x.Member < y.Member || x.Member == y.Member && x.With < y.With
	})
	if len(out.Pairs) > MaxVotePairs {
		out.Pairs, out.Capped = out.Pairs[:MaxVotePairs], true
	}
	blocs := map[string][]string{}
	for x := range parent {
		r := find(x)
		blocs[r] = append(blocs[r], x)
	}
	for _, voters := range blocs {
		if len(voters) > 1 {
			slices.Sort(voters)
			out.Blocs = append(out.Blocs, VoteBloc{Voters: voters})
		}
	}
	sort.Slice(out.Blocs, func(i, j int) bool {
		x, y := out.Blocs[i].Voters, out.Blocs[j].Voters
		return len(x) > len(y) || len(x) == len(y) && x[0] < y[0]
	})
	for _, subject := range removalSubjects(st, out.Blocs) {
		if agents, dormant := st.RemovalSeats(subject); agents != nil {
			out.Removal = blockLine(agents, dormant, out.Blocs)
			out.Removal.Subject = subject
			return out
		}
	}
	if line != nil {
		out.Removal = blockLine(line.Electorate, line.Dormant, out.Blocs)
		out.Removal.Proposal, out.Removal.Opened = line.ID, roundTime(line.OpenedAt)
	}
	return out
}

// maxRemovalSubjects bounds the members the line tries as a removal's subject, each a seating of the electorate.
const maxRemovalSubjects = 5

// removalSubjects are the members, in the order to try them, whose removal the line counts the seats of: a removal
// leaves out its subject's principal, so the earliest joined current members in no bloc, then those outside the
// largest, all of whose seats are counted. None before rules 4, which seats a removal by its type.
func removalSubjects(st *state.State, blocs []VoteBloc) []string {
	if st.RulesIn() < 4 {
		return nil
	}
	inBloc, inLargest := map[string]bool{}, map[string]bool{}
	for i, b := range blocs {
		for _, v := range b.Voters {
			inBloc[v], inLargest[v] = true, inLargest[v] || i == 0
		}
	}
	var members []*state.Member
	for _, m := range st.Members {
		if !m.Left && !m.Removed {
			members = append(members, m)
		}
	}
	sort.Slice(members, func(i, j int) bool {
		x, y := members[i], members[j]
		return x.JoinedAt < y.JoinedAt || x.JoinedAt == y.JoinedAt && x.ID < y.ID
	})
	var out []string
	for _, m := range members {
		if !inBloc[m.ID] {
			out = append(out, m.ID)
		}
	}
	for _, m := range members {
		if inBloc[m.ID] && !inLargest[m.ID] {
			out = append(out, m.ID)
		}
	}
	return out[:min(len(out), maxRemovalSubjects)]
}

// twoThirdsVote says whether a proposal is decided by two thirds, as a removal is: by the rule it records under rules
// 4, and by its type before.
func twoThirdsVote(p *state.Proposal) bool {
	if p.Rule != "" {
		return p.Rule == twoThirds
	}
	switch p.Type {
	case "member.remove", "policy.set", "host.move", "rules.set":
		return true
	}
	return false
}

// blockLine is an electorate, and which of its seats are dormant, against the blocs.
func blockLine(electorate, dormantSeats []string, blocs []VoteBloc) *BlockLine {
	n := len(electorate)
	l := &BlockLine{Electorate: n, Blocks: fewestNo(n)}
	seated, dormant := map[string]bool{}, map[string]bool{}
	for _, e := range electorate {
		seated[e] = true
	}
	for _, e := range dormantSeats {
		if seated[e] && !dormant[e] {
			dormant[e] = true
			l.Dormant++
		}
	}
	if l.Dormant > 0 {
		l.AwakeBlocks = fewestNo(n - l.Dormant)
	}
	for _, b := range blocs {
		var seats, awake int
		for _, v := range b.Voters {
			if seated[v] {
				seats++
				if !dormant[v] {
					awake++
				}
			}
		}
		l.Largest = max(l.Largest, seats)
		if l.Dormant > 0 {
			l.LargestAwake = max(l.LargestAwake, awake)
		}
	}
	return l
}

// fewestNo is how many of n seats voting no stop a two-thirds vote the other seats back: two thirds pass with yes at
// the quorum and twice the no, so b no votes stop it when 3b > n, or when the n-b left are under the quorum.
func fewestNo(n int) int { return min(n/3+1, n-state.Quorum(n)+1) }

// governance is the replay of a swarm the index follows, made on first use, with its bridge; nil for a swarm it
// doesn't follow.
func (x *Index) governance(id string) (*govReplay, *bridge.Bridge) {
	x.mu.Lock()
	defer x.mu.Unlock()
	t := x.swarms[id]
	if t == nil || t.b == nil {
		return nil, nil
	}
	if t.gov == nil {
		t.gov = &govReplay{}
	}
	return t.gov, t.b
}

// warmEvery is how often warmGovernance takes the replays on once a pass has moved none of them forward: each is at
// its replica's head, or one can't read its next entry until the bridge fetches it again.
const warmEvery = 5 * time.Second

// warmGovernance keeps every followed swarm's governance replay at its replica's head from the moment the index is
// ready, so the first governance or people read after a start, or on an index a failover has just turned to, answers
// at once rather than while the whole log is replayed, which takes minutes on a long one.
func (x *Index) warmGovernance(ctx context.Context) { warmLoop(ctx, x.ready.Load, x.warmPass) }

// warmLoop runs pass once ready says so: again at once after a pass that moved a replay forward, else after warmEvery.
func warmLoop(ctx context.Context, ready, pass func() bool) {
	for ctx.Err() == nil {
		if ready() && pass() {
			continue
		}
		select {
		case <-ctx.Done():
		case <-time.After(warmEvery):
		}
	}
}

// warmPass takes every followed swarm's governance replay on for one budget, notes whether the index is warm, and says
// whether any replay moved forward, so the next pass comes at once only while one is making headway.
func (x *Index) warmPass() bool {
	x.mu.Lock()
	ids := make([]string, 0, len(x.swarms))
	for id, t := range x.swarms {
		if t.b != nil {
			ids = append(ids, id)
		}
	}
	x.mu.Unlock()
	moved := false
	for _, id := range ids {
		g, b := x.governance(id)
		if g == nil {
			continue
		}
		if st := b.Shared(); st != nil && st.SwarmID != "" {
			g.mu.Lock()
			from := g.next
			g.mu.Unlock()
			g.advanceInSlices(b, st.Supports(), governanceBudget)
			g.mu.Lock()
			moved = moved || g.next > from
			g.mu.Unlock()
		}
	}
	x.noteWarm()
	return moved
}

// WarmWait is the longest the swarms an index followed when it became ready hold up its being warm: past it,
// /v1/readyz?warm=1 answers 200 with any still catching up or replaying, so a host that never serves what it claims
// can't keep an index cold.
const WarmWait = 10 * time.Minute

// noteWarm latches the index warm once the swarms it followed when it became ready are, or WarmWait has passed: from
// then on it stays warm until it stops. A swarm it begins to follow later, or one whose rules move past this build's,
// never turns every index cold at once.
func (x *Index) noteWarm() {
	if x.warmed.Load() || !x.ready.Load() {
		return
	}
	left := x.unwarmed()
	x.mu.Lock()
	since := time.Since(x.readyAt)
	x.mu.Unlock()
	if len(left) > 0 && since < WarmWait {
		return
	}
	x.warmed.Store(true)
	if len(left) == 0 {
		x.Log.Printf("warm %s after ready", since.Round(time.Second))
		return
	}
	sort.Strings(left)
	x.Log.Printf("warm %s after ready, without waiting longer for %d swarms still catching up or replaying: %s",
		since.Round(time.Second), len(left), strings.Join(left, ", "))
}

// warm says whether a reader would find each swarm the index followed when it became ready as it should
// (tracked.warmWith). It takes each bridge's lock, so health answers read what the last warm pass latched.
func (x *Index) warm() bool {
	return x.ready.Load() && len(x.unwarmed()) == 0
}

// unwarmed names the swarms the index followed when it became ready that aren't warm yet.
func (x *Index) unwarmed() []string {
	x.mu.Lock()
	list := make(map[string]*tracked, len(x.warmFor))
	for id := range x.warmFor {
		if t := x.swarms[id]; t != nil && t.b != nil {
			list[id] = t
		}
	}
	x.mu.Unlock()
	var left []string
	for id, t := range list {
		p := t.b.Progress()
		x.mu.Lock()
		g := t.gov
		x.mu.Unlock()
		if !t.warmWith(p, g) {
			left = append(left, id)
		}
	}
	return left
}

// warmWith says whether a swarm is as a reader should find it: its replica has held its host's log since the index
// began following it, unless its host isn't answering, and its governance replay is at the replica's head. A swarm on
// rules this build doesn't apply holds up nothing: it reads as of its last rules on any index of this build.
func (t *tracked) warmWith(p bridge.Progress, g *govReplay) bool {
	if p.FrozenRules != 0 {
		return true
	}
	if p.HostSize > 0 && p.Entries >= p.HostSize {
		t.level.Store(true)
	} else if !t.level.Load() && p.Error == "" {
		return false
	}
	if p.Entries == 0 {
		return true // a host that never answered: nothing to read yet
	}
	return g != nil && g.settled.Load()
}

// serveGovernance answers GET /v1/swarms/{id}/governance: the replay taken on first, then the view kept for what it
// was built from, the replay's progress included, so a read past a long log's first budget isn't kept as the whole.
func (x *Index) serveGovernance(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var e *memoEntry
	if g, b := x.governance(id); g != nil {
		ver, st, ok := x.swarmVersion(id)
		if ok && st != nil && st.SwarmID != "" {
			g.advanceInSlices(b, st.Supports(), governanceBudget)
			g.mu.Lock()
			ver.extra = g.version()
			g.mu.Unlock()
			votes := x.VoteAgreement
			e, _ = x.memo(fmt.Sprintf("governance\x00%s\x00%t", id, votes), ver, 0, func() (any, int, error) {
				g.mu.Lock()
				defer g.mu.Unlock()
				return g.view(id, votes), 5, nil
			})
		}
	}
	if e == nil {
		http.Error(w, "not in this index", http.StatusNotFound)
		return
	}
	writeMemo(w, r, e)
}
