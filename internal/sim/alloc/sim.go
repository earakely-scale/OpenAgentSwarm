// Package alloc simulates how a swarm's members come to work its tasks: rules 4's first-come claims against rules 5's
// dependencies, claim windows and drawn assignment, with and without the worker's critical-path offers, to choose
// rules 5's allocation and its parameters (docs/rules-5/allocation.md). It models members and their claims, not the
// log: members react to the task list after a delay of their own, work at a speed of their own, and a ring among them
// takes the most valuable tasks it can. The numbers are rates the rules give, not a test of the code that applies them.
package alloc

import (
	"container/heap"
	"crypto/sha256"
	"encoding/binary"
	"math"
	"math/rand/v2"
	"slices"
	"sort"
)

// Rule is how a claim takes a task.
type Rule int

const (
	// FirstCome is rules 4: the first claim of an open task takes it.
	FirstCome Rule = iota
	// NextTick holds claims of an open task until the host's next tick, whose randomness draws among them.
	NextTick
	// Window is rules 5: the first claim takes the task at once, others may contest it for a window, and a contested
	// claim is drawn at a round fixed after the window closed.
	Window
)

// Shape is the dependency graph of a run's tasks.
type Shape int

const (
	// Independent tasks need nothing.
	Independent Shape = iota
	// Chains are four chains, each task needing the one before it.
	Chains
	// Layered tasks are in six layers, each needing one to three tasks of the layer before.
	Layered
	// Spine is a chain of a third of the tasks, the rest independent: the order work starts in decides the makespan.
	Spine
	// Random tasks each need any earlier task with a chance that gives one and a half needs on average.
	Random
)

var shapeNames = map[Shape]string{Independent: "independent", Chains: "four chains", Layered: "six layers",
	Spine: "a spine and leaves", Random: "random"}

func (s Shape) String() string { return shapeNames[s] }

// Config is one simulated swarm and the rules it runs. Times are drand rounds of 3 seconds.
type Config struct {
	Members   int     // members who work; the founder, who created the tasks, doesn't
	Ring      int     // the last Ring members are a ring
	Tasks     int     // tasks, all created at the start
	Shape     Shape   // their dependencies
	HighValue float64 // share of tasks worth HighWorth rather than 1
	HighWorth float64

	Rule      Rule
	Deps      bool    // rules 5: a task is claimable only once every task it needs is accepted
	Offers    bool    // the worker offers claimable tasks by critical path and matches free members to them
	Weighted  bool    // draws weight members by their work record, from 0.5 to 2
	Window    float64 // rounds a first claim may be contested
	Delay     float64 // rounds from the window's close to its draw
	TickEvery float64 // rounds between the host's ticks, for NextTick
	HostAlly  bool    // the host grinds NextTick's draws for the ring, choosing among the rounds of its interval

	Speed      float64 // members' speeds spread log-uniformly over [1/Speed, Speed]
	ReactFast  float64 // honest members' mean rounds from work appearing to claiming it, spread log-uniformly
	ReactSlow  float64 // from ReactFast to ReactSlow
	ReactRing  float64
	Respect    float64 // without Deps: the chance an honest member checks a task's needs before claiming it
	Stall      float64 // without Deps: the share of a blocked task's work a member does before giving it up
	Follow     float64 // with Offers: the chance an honest member claims the task the worker matched it to
	ValueSeek  float64 // the chance an honest member not following a match takes the most valuable task it can
	Effort     float64 // mean rounds a task takes a member of speed 1
	Review     float64 // mean rounds from submission to verdict
	SendBack   float64 // chance an honest submission is sent back
	RingBack   float64 // chance a ring submission is sent back
	RingGreedy bool    // the ring claims and contests the most valuable task it can
	Batch      int     // tasks are created Batch at a time, every Arrive rounds; 0 creates them all at the start
	Arrive     float64
	Resets     float64 // the chance an accepted task is later reset, ResetAfter rounds on average after its accept
	ResetAfter float64
	Hold       bool // a dependent claimed when a task it needs is reset keeps its claim and waits, rather than reopen
	// Grief: the ring contests every honest claim it can, whatever the task's worth, and releases each it wins at
	// once, so the task reopens and its honest bidders lose their work (docs/rules-5/red-team-review.md).
	Grief bool
	// Squat: a griefing ring holds each claim it wins, without working, until its lease lapses, rather than release it.
	Squat bool
	// RunnerUp: a contest's winner that gives its claim up within its first lease hands it to the next bid of the
	// draw's order still free, with a fresh lease, rather than reopen the task; that bidder keeps its work.
	RunnerUp bool
	// LapseHandOn: with RunnerUp, a claim a draw gave is handed on when its holder lets its lease lapse too, or
	// releases it after renewing, rather than only when it releases within its first lease: the claim passes to the
	// first runner-up still free, which starts on it afresh, and with none free the task reopens.
	LapseHandOn bool
	// FirstLease: the lease a draw or a hand-on gives a drawn claim, in rounds, rather than a full one (0). An honest
	// holder's bridge renews within its two-minute check, so it keeps the claim; one that doesn't renew loses it sooner.
	// Progress checkpoints that the rules can't check come to the same: a holder that posts nothing loses the claim at
	// the first one missed, and one willing to post renews.
	FirstLease float64
	// SquatHold: with Squat, the ring renews what it wins and holds it this many rounds before it releases it; 0
	// holds it, without renewing, until its first lease lapses.
	SquatHold float64
	// Cooldown: rounds a member that let a drawn claim lapse, or released it unsubmitted, with runners-up waiting, may
	// not claim or bid.
	Cooldown float64
	// RunnersWork: honest runners-up of a draw keep working on its task while its winner hasn't renewed, rather than
	// stop at the draw; they stop at the winner's first renewal or submission, and the first of them takes a claim
	// handed on with its work so far. A bridge strategy, not a rule.
	RunnersWork bool
	// Vouching: a contest's draw picks among the vouched members' bids when any bid is vouched. Honest members are
	// vouched, and the first RingVouched members of the ring; the rest of the ring is a farm nobody vouched for.
	Vouching    bool
	RingVouched int
	Seed        uint64
}

// Default is the swarm most tables run: nine working members, a ring of three that reacts in seconds, 60 tasks in six
// layers, a fifth of them worth five times the rest, an hour's work each at speed 1.
func Default() Config {
	return Config{Members: 9, Ring: 3, Tasks: 60, Shape: Layered, HighValue: 0.2, HighWorth: 5, Rule: FirstCome,
		Window: 100, Delay: 20, TickEvery: 10, Speed: 2, ReactFast: 20, ReactSlow: 200, ReactRing: 5, Respect: 0.7,
		Stall: 0.5, Follow: 0.9, ValueSeek: 0.5, Effort: 1200, Review: 300, SendBack: 0.1, RingBack: 0.3,
		RingGreedy: true, Seed: 1}
}

// Rules4 is c under rules 4: first-come claims, needs not read, offers in the task list's order.
func Rules4(c Config) Config {
	c.Rule, c.Deps, c.Offers, c.Weighted = FirstCome, false, false, false
	return c
}

// Rules5 is c under rules 5 as built: dependencies, claim windows drawn uniformly, and critical-path offers.
func Rules5(c Config) Config {
	c.Rule, c.Deps, c.Offers, c.Weighted = Window, true, true, false
	return c
}

// Result is what a run measured.
type Result struct {
	Makespan       float64 // rounds until every task was accepted
	Accepted       int
	Idle           float64 // member-rounds spent free while a task it could claim was open
	MemberRounds   float64 // member-rounds until the makespan
	Blocked        int     // claims of a task some task it needs wasn't accepted for
	High, RingHigh int     // high-value tasks accepted, and those by the ring
	RingAll        int     // tasks the ring was accepted for
	Resets         int     // accepts reset
	Released       int     // claims a reset released
	Contests       int     // claims that were drawn among several members
	Griefed        int     // contested claims a griefing ring won and released at once
	HandedOn       int     // LapseHandOn: claims a squatting winner let lapse that passed to a runner-up
	Held           float64 // member-rounds the ring spent holding claims it won without working on them
	Lost           float64 // rounds of work members did on claims they lost
	Claims         int
	// Honest members' high-value share of their accepted tasks, the fastest-reacting half and the slowest.
	FastHigh, FastAll, SlowHigh, SlowAll int
	Unfinished                           bool
	Runs                                 int
}

type status int

const (
	open status = iota
	claimed
	submitted
	accepted
)

type bid struct {
	m  int
	at float64
}

type task struct {
	id         int
	hidden     bool // not created yet
	wasReset   bool // reset once already
	waits      bool // held, waiting for a reset need to be accepted again
	needs      []int
	dependents []int
	effort     float64
	worth      float64
	status     status
	claimant   int
	bids       []bid   // under Window, while the claim may be contested or waits for its draw; under NextTick, the claims
	close      float64 // Window: the window's close, then its draw
	draw       float64
	drawn      bool  // the claim is settled: uncontested at the close, or drawn
	blocked    bool  // the claim was made while a need wasn't accepted
	runners    []int // RunnerUp: the draw's other bidders, in its order, while a squatting winner holds the claim
	working    []int // RunnersWork: honest runners-up still working on the task while its winner hasn't renewed
}

type member struct {
	speed, react float64
	ring         bool
	task         int // the task it holds or bids for, or -1
	gen          int // bumped whenever its task changes, so stale events are dropped
	work         int // its work record: +1 per accept, -4 per send back, within ±48
	pending      bool
	high, all    int
	workStart    float64
	finished     bool // its work on its task is done, waiting for the claim to settle or submitted
	doneAt       float64
	coolUntil    float64 // Cooldown: it may not claim or bid before this round
}

type event struct {
	at   float64
	kind int
	m, t int
	gen  int
	seq  int
}

const (
	evDecide = iota
	evWorkDone
	evReviewed
	evClose
	evDraw
	evTick
	evStall
	evArrive
	evReset
	evLapse
	evRenew
)

// lease is the rounds a claim lasts unless renewed: rules 4's 30 minutes.
const lease = 600

type queue []*event

func (q queue) Len() int { return len(q) }
func (q queue) Less(i, j int) bool {
	if q[i].at != q[j].at {
		return q[i].at < q[j].at
	}
	return q[i].seq < q[j].seq
}
func (q queue) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q *queue) Push(x any)   { *q = append(*q, x.(*event)) }
func (q *queue) Pop() any {
	old := *q
	e := old[len(old)-1]
	*q = old[:len(old)-1]
	return e
}

type sim struct {
	c       Config
	r       *rand.Rand
	tasks   []*task
	members []*member
	q       queue
	seq     int
	now     float64
	res     Result
	done    int
}

func (s *sim) push(at float64, kind, m, t, gen int) {
	s.seq++
	heap.Push(&s.q, &event{at: at, kind: kind, m: m, t: t, gen: gen, seq: s.seq})
}

func (s *sim) exp(mean float64) float64 { return -mean * math.Log(1-s.r.Float64()) }

func (s *sim) logUniform(lo, hi float64) float64 {
	return lo * math.Exp(s.r.Float64()*math.Log(hi/lo))
}

// graph makes the run's tasks and their dependencies; every need points to an earlier task, so the graph is acyclic
// as rules 5's are (a task can need only tasks that exist when it is created).
func (s *sim) graph() {
	n := s.c.Tasks
	for i := 0; i < n; i++ {
		t := &task{id: i, effort: s.c.Effort * (0.5 + s.r.Float64()), worth: 1, claimant: -1}
		if s.r.Float64() < s.c.HighValue {
			t.worth = s.c.HighWorth
		}
		s.tasks = append(s.tasks, t)
	}
	need := func(t, on int) {
		if !slices.Contains(s.tasks[t].needs, on) {
			s.tasks[t].needs = append(s.tasks[t].needs, on)
			s.tasks[on].dependents = append(s.tasks[on].dependents, t)
		}
	}
	switch s.c.Shape {
	case Chains:
		for i := 0; i < n; i++ {
			if i%(n/4) != 0 {
				need(i, i-1)
			}
		}
	case Layered:
		per := n / 6
		for i := per; i < n; i++ {
			layer := i / per
			for k := 1 + s.r.IntN(3); k > 0; k-- {
				need(i, (layer-1)*per+s.r.IntN(per))
			}
		}
	case Spine:
		for i := 1; i < n/3; i++ {
			need(i, i-1)
		}
	case Random:
		for i := 1; i < n; i++ {
			p := 1.5 / float64(min(i, 12))
			for j := max(0, i-12); j < i; j++ {
				if s.r.Float64() < p {
					need(i, j)
				}
			}
		}
	}
}

// Run runs cfg once.
func Run(c Config) Result {
	s := &sim{c: c, r: rand.New(rand.NewPCG(c.Seed, 0x616c6c6f63))}
	s.graph()
	for i := 0; i < c.Members; i++ {
		m := &member{speed: s.logUniform(1/c.Speed, c.Speed), react: s.logUniform(c.ReactFast, c.ReactSlow), task: -1}
		if i >= c.Members-c.Ring {
			m.ring, m.react = true, c.ReactRing
		}
		s.members = append(s.members, m)
	}
	if c.Rule == NextTick {
		s.push(c.TickEvery, evTick, -1, -1, 0)
	}
	if c.Batch > 0 {
		for _, t := range s.tasks[c.Batch:] {
			t.hidden = true
		}
		s.push(c.Arrive, evArrive, -1, c.Batch, 0)
	}
	s.wakeAll()
	limit := 200 * c.Effort * float64(c.Tasks) / float64(c.Members)
	last := 0.0
	for s.q.Len() > 0 && s.done < len(s.tasks) {
		e := heap.Pop(&s.q).(*event)
		if e.at > limit {
			s.res.Unfinished = true
			break
		}
		s.account(last, e.at)
		s.now, last = e.at, e.at
		s.handle(e)
	}
	if s.done < len(s.tasks) {
		s.res.Unfinished = true
	}
	s.res.Makespan = s.now
	s.res.MemberRounds = s.now * float64(len(s.members))
	s.split()
	return s.res
}

// account adds the time from a to b to the idle time of each free member while a task it could claim is open.
func (s *sim) account(a, b float64) {
	if b <= a {
		return
	}
	for i, m := range s.members {
		if m.task < 0 && len(s.claimable(i, true)) > 0 {
			s.res.Idle += b - a
		}
	}
}

// split counts the honest members' high-value share by how fast they react: the faster half against the slower.
func (s *sim) split() {
	var honest []int
	for i, m := range s.members {
		if !m.ring {
			honest = append(honest, i)
		}
	}
	sort.Slice(honest, func(a, b int) bool { return s.members[honest[a]].react < s.members[honest[b]].react })
	half := len(honest) / 2
	for k, i := range honest {
		m := s.members[i]
		if k < half {
			s.res.FastHigh += m.high
			s.res.FastAll += m.all
		} else if k >= len(honest)-half {
			s.res.SlowHigh += m.high
			s.res.SlowAll += m.all
		}
	}
}

// needsMet says whether every task t needs is accepted.
func (s *sim) needsMet(t *task) bool {
	for _, n := range t.needs {
		if s.tasks[n].status != accepted {
			return false
		}
	}
	return true
}

// claimable lists the open tasks member i could claim now; check says whether it reads the tasks' needs (under rules
// 5 the rules do).
func (s *sim) claimable(i int, check bool) []*task {
	var out []*task
	for _, t := range s.tasks {
		if t.hidden || t.status != open || (s.c.Rule == NextTick && slices.ContainsFunc(t.bids, func(b bid) bool { return b.m == i })) {
			continue
		}
		if (s.c.Deps || check) && !s.needsMet(t) {
			continue
		}
		out = append(out, t)
	}
	return out
}

// contestable lists the tasks member i could contest: claimed by another within its window (Window), or open with
// claims waiting for the next tick (NextTick, where claimable lists them already).
func (s *sim) contestable(i int) []*task {
	if s.c.Rule != Window {
		return nil
	}
	var out []*task
	for _, t := range s.tasks {
		if t.status == claimed && !t.drawn && s.now < t.close &&
			!slices.ContainsFunc(t.bids, func(b bid) bool { return b.m == i }) {
			out = append(out, t)
		}
	}
	return out
}

// criticalPath is the length, in tasks, of the longest chain of t and its dependents not yet accepted: the worker's
// order of offers.
func (s *sim) criticalPath() []int {
	cp := make([]int, len(s.tasks))
	for i := len(s.tasks) - 1; i >= 0; i-- { // dependents come later, so this is a reverse topological order
		t := s.tasks[i]
		if t.status == accepted {
			continue
		}
		best := 0
		for _, d := range t.dependents {
			best = max(best, cp[d])
		}
		cp[i] = 1 + best
	}
	return cp
}

func hashRank(t, m int) uint64 {
	var b [16]byte
	binary.BigEndian.PutUint64(b[:8], uint64(t))
	binary.BigEndian.PutUint64(b[8:], uint64(m))
	h := sha256.Sum256(b[:])
	return binary.BigEndian.Uint64(h[:8])
}

// offerOrder is list in the worker's order: longest critical path first, then oldest. The worker doesn't know what a
// task is worth.
func (s *sim) offerOrder(list []*task, cp []int) []*task {
	out := slices.Clone(list)
	sort.SliceStable(out, func(a, b int) bool {
		if cp[out[a].id] != cp[out[b].id] {
			return cp[out[a].id] > cp[out[b].id]
		}
		return out[a].id < out[b].id
	})
	return out
}

// match is the worker's schedule: the tasks open or still contestable, by critical path, each matched in turn to the
// unmatched member, free or holding a claim it may still lose, whose hash with the task is least. Every bridge
// computes the same one.
func (s *sim) match() map[int]int {
	cp := s.criticalPath()
	var list []*task
	inPlay := map[int]bool{}
	for i, m := range s.members {
		if m.task < 0 {
			inPlay[i] = true
		}
	}
	for _, t := range s.tasks {
		ok := !t.hidden && t.status == open && s.needsMet(t)
		if s.c.Rule == Window && t.status == claimed && !t.drawn && s.now < t.close {
			ok = true
			for _, b := range t.bids {
				inPlay[b.m] = true
			}
		}
		if ok {
			list = append(list, t)
		}
	}
	list = s.offerOrder(list, cp)
	out := map[int]int{}
	used := map[int]bool{}
	for _, t := range list {
		best, least := -1, uint64(0)
		for i := range s.members {
			if !inPlay[i] || used[i] {
				continue
			}
			if h := hashRank(t.id, i); best < 0 || h < least {
				best, least = i, h
			}
		}
		if best < 0 {
			break
		}
		used[best] = true
		out[best] = t.id
	}
	return out
}

func (s *sim) wake(i int) {
	m := s.members[i]
	if m.task >= 0 || m.pending {
		return
	}
	m.pending = true
	s.push(s.now+s.exp(m.react), evDecide, i, -1, m.gen)
}

func (s *sim) wakeAll() {
	for i := range s.members {
		s.wake(i)
	}
}

func (s *sim) handle(e *event) {
	switch e.kind {
	case evDecide:
		m := s.members[e.m]
		m.pending = false
		if m.task < 0 {
			s.decide(e.m)
		}
	case evWorkDone:
		m := s.members[e.m]
		if m.gen != e.gen || m.task != e.t {
			return
		}
		m.finished, m.doneAt = true, s.now
		if t := s.tasks[e.t]; t.claimant == e.m && t.status == claimed && s.settled(t) && !t.waits {
			s.submit(t)
		}
	case evStall:
		m := s.members[e.m]
		if m.gen != e.gen || m.task != e.t {
			return
		}
		s.res.Lost += s.now - m.workStart
		s.release(s.tasks[e.t])
	case evReviewed:
		if t := s.tasks[e.t]; t.status == submitted {
			s.reviewed(t)
		}
	case evReset:
		s.reset(s.tasks[e.t], e.m)
	case evClose:
		t := s.tasks[e.t]
		if t.status != claimed || t.drawn || t.close != e.at {
			return
		}
		if len(t.bids) == 1 {
			t.drawn, t.bids = true, nil
			if s.members[t.claimant].finished {
				s.submit(t)
			}
		}
	case evDraw:
		t := s.tasks[e.t]
		if t.status != claimed || t.drawn || t.draw != e.at {
			return
		}
		s.drawWindow(t)
	case evArrive:
		for _, t := range s.tasks[e.t:min(e.t+s.c.Batch, len(s.tasks))] {
			t.hidden = false
		}
		if e.t+s.c.Batch < len(s.tasks) {
			s.push(s.now+s.c.Arrive, evArrive, -1, e.t+s.c.Batch, 0)
		}
		s.wakeAll()
	case evTick:
		s.tick()
		s.push(s.now+s.c.TickEvery, evTick, -1, -1, 0)
	case evLapse:
		m := s.members[e.m]
		t := s.tasks[e.t]
		if m.gen != e.gen || m.task != e.t || t.claimant != e.m || t.status != claimed {
			return
		}
		m.task, m.gen, m.finished = -1, m.gen+1, false
		if s.c.Cooldown > 0 && len(t.runners) > 0 {
			m.coolUntil = s.now + s.c.Cooldown
		}
		runners, working := t.runners, t.working
		t.status, t.claimant, t.drawn, t.bids, t.runners, t.working = open, -1, false, nil, nil, nil
		if s.c.LapseHandOn {
			for _, i := range runners {
				r := s.members[i]
				if r.task == t.id && slices.Contains(working, i) {
					// It kept working: it takes the claim with its work so far.
					s.res.HandedOn++
					working = slices.DeleteFunc(working, func(j int) bool { return j == i })
					t.status, t.claimant, t.drawn = claimed, i, true
					if r.finished {
						s.submit(t)
					}
					break
				}
				if r.task < 0 {
					s.res.HandedOn++
					t.status, t.claimant, t.drawn = claimed, i, true
					s.startWork(i, t, s.duration(i, t))
					break
				}
			}
		}
		for _, j := range working {
			s.drop(j)
		}
		s.wakeAll()
	case evRenew:
		if t := s.tasks[e.t]; t.claimant == e.m && s.members[e.m].gen == e.gen {
			s.stopRunners(t)
		}
	}
}

// renewDelay is how long after a draw its winner's bridge first renews the claim: once less than half a lease is
// left, at its next two-minute check.
func (s *sim) renewDelay() float64 {
	first := float64(lease)
	if s.c.FirstLease > 0 {
		first = s.c.FirstLease
	}
	return max(0, first-lease/2) + 40*s.r.Float64()
}

// keepOrDrop settles a draw's other bidders: with RunnersWork its honest runners-up keep working on t, and the rest
// stop, their work lost.
func (s *sim) keepOrDrop(t *task, others []int) {
	for _, i := range others {
		if s.c.RunnersWork && !s.members[i].ring {
			t.working = append(t.working, i)
			continue
		}
		s.drop(i)
	}
}

// stopRunners stops the runners-up still working on t: its winner renewed or submitted.
func (s *sim) stopRunners(t *task) {
	for _, i := range t.working {
		if s.members[i].task == t.id {
			s.drop(i)
		}
	}
	t.working = nil
}

func (s *sim) duration(i int, t *task) float64 {
	return t.effort / s.members[i].speed * math.Exp(0.3*s.r.NormFloat64())
}

// settled says whether t's claim can no longer change hands, so its work may be submitted.
func (s *sim) settled(t *task) bool {
	return s.c.Rule != Window || t.drawn
}

// decide is member i, free, choosing a task. The ring takes the most valuable task it can claim or contest. An honest
// member does too with chance ValueSeek, as any member would rather do valuable work; otherwise it takes the task the
// worker matched it to (Follow), or one of the first three offered.
func (s *sim) decide(i int) {
	m := s.members[i]
	if s.now < m.coolUntil {
		m.pending = true
		s.push(m.coolUntil, evDecide, i, -1, m.gen)
		return
	}
	if m.ring && s.c.Grief {
		for _, t := range s.contestable(i) {
			if !s.members[t.claimant].ring {
				s.claim(i, t)
				return
			}
		}
	}
	check := m.ring || s.r.Float64() < s.c.Respect
	list := s.claimable(i, check)
	var pick *task
	switch {
	case (m.ring && s.c.RingGreedy) || (!m.ring && s.r.Float64() < s.c.ValueSeek):
		pick = s.mostValuable(list, s.contestable(i))
	case s.c.Offers && s.r.Float64() < s.c.Follow:
		if id, ok := s.match()[i]; ok {
			pick = s.tasks[id]
		} else if len(list) > 0 {
			pick = s.offerOrder(list, s.criticalPath())[0]
		}
	case len(list) == 0:
	case s.c.Offers:
		top := s.offerOrder(list, s.criticalPath())
		pick = top[s.r.IntN(min(3, len(top)))]
	default:
		pick = list[s.r.IntN(len(list))]
	}
	if pick == nil {
		return
	}
	s.claim(i, pick)
}

// mostValuable is the most valuable task of list, or of contest when one is worth more than every task of list: an
// open task first, since contesting one only costs time unless it is worth more.
func (s *sim) mostValuable(list, contest []*task) *task {
	var pick *task
	for _, t := range list {
		if pick == nil || t.worth > pick.worth {
			pick = t
		}
	}
	for _, t := range contest {
		if pick == nil || t.worth > pick.worth {
			pick = t
		}
	}
	return pick
}

func (s *sim) claim(i int, t *task) {
	m := s.members[i]
	s.res.Claims++
	switch {
	case t.status == open && s.c.Rule == NextTick:
		t.bids = append(t.bids, bid{i, s.now})
		s.startWork(i, t, s.duration(i, t))
	case t.status == open:
		t.status, t.claimant, t.drawn = claimed, i, s.c.Rule != Window
		t.blocked = !s.needsMet(t)
		if t.blocked {
			s.res.Blocked++
		}
		if s.c.Rule == Window {
			t.bids = []bid{{i, s.now}}
			t.close = s.now + s.c.Window
			t.draw = t.close + s.c.Delay
			s.push(t.close, evClose, -1, t.id, 0)
			s.push(t.draw, evDraw, -1, t.id, 0)
		}
		if t.blocked {
			m.task, m.gen, m.workStart, m.finished = t.id, m.gen+1, s.now, false
			s.push(s.now+s.c.Stall*s.duration(i, t), evStall, i, t.id, m.gen)
		} else {
			s.startWork(i, t, s.duration(i, t))
		}
	case t.status == claimed && s.c.Rule == Window && !t.drawn && s.now < t.close:
		t.bids = append(t.bids, bid{i, s.now})
		s.startWork(i, t, s.duration(i, t))
	}
	if s.c.Rule != FirstCome {
		s.wakeAll() // the worker offers a task claimed within its window, or with claims waiting, to the others
	}
}

func (s *sim) startWork(i int, t *task, d float64) {
	m := s.members[i]
	if m.task != t.id {
		m.workStart = s.now
	}
	m.task, m.gen, m.finished = t.id, m.gen+1, false
	s.push(s.now+d, evWorkDone, i, t.id, m.gen)
}

// drop frees member i from a claim or bid it lost or gave up, counting the work it did on it as lost.
func (s *sim) drop(i int) {
	m := s.members[i]
	end := s.now
	if m.finished {
		end = m.doneAt
	}
	s.res.Lost += end - m.workStart
	m.task, m.gen, m.finished = -1, m.gen+1, false
	s.wake(i)
}

// weight is a member's draw weight, per mille: 1000 for a record of 0, linear to 2000 at +48 and 500 at -48.
func (s *sim) weight(i int) float64 {
	if !s.c.Weighted {
		return 1000
	}
	w := s.members[i].work
	if w >= 0 {
		return 1000 + 1000*float64(w)/48
	}
	return 1000 - 500*float64(-w)/48
}

// drawAmong picks one of bids in proportion to the members' weights.
func (s *sim) drawAmong(bids []bid) int {
	total := 0.0
	for _, b := range bids {
		total += s.weight(b.m)
	}
	x := s.r.Float64() * total
	for _, b := range bids {
		if x -= s.weight(b.m); x < 0 {
			return b.m
		}
	}
	return bids[len(bids)-1].m
}

// vouched says whether member i's principal is vouched: every honest member, and the ring's first RingVouched.
func (s *sim) vouched(i int) bool { return i < s.c.Members-s.c.Ring+s.c.RingVouched }

// first are the bids a contest's draw picks among: under Vouching, the vouched bids when any bid is vouched.
func (s *sim) first(bids []bid) (first, rest []bid) {
	if !s.c.Vouching {
		return bids, nil
	}
	for _, b := range bids {
		if s.vouched(b.m) {
			first = append(first, b)
		} else {
			rest = append(rest, b)
		}
	}
	if len(first) == 0 {
		return rest, nil
	}
	return first, rest
}

// drawWindow settles a contested claim: the winner keeps its work so far, every other bidder loses its. With RunnerUp
// the draw orders every bid, the winner first.
func (s *sim) drawWindow(t *task) {
	s.res.Contests++
	first, rest := s.first(t.bids)
	if !s.c.RunnerUp {
		s.award(t, s.drawAmong(first))
		return
	}
	var order []int
	for _, group := range [][]bid{first, rest} {
		for len(group) > 0 {
			w := s.drawAmong(group)
			order = append(order, w)
			group = slices.DeleteFunc(slices.Clone(group), func(b bid) bool { return b.m == w })
		}
	}
	s.awardInOrder(t, order)
}

// awardInOrder gives t to the first of order (RunnerUp): a griefing ring member that wins releases at once, and the
// claim passes down the order to the first bidder that keeps it, who keeps its work; the others lose theirs. A ring
// that squats instead holds the claim until its lease lapses, past its first lease, and the task reopens.
func (s *sim) awardInOrder(t *task, order []int) {
	honest := slices.ContainsFunc(order, func(i int) bool { return !s.members[i].ring })
	win := order[0]
	if s.c.Grief && s.members[win].ring && honest {
		s.res.Griefed++
		if s.c.Squat {
			s.squat(t, win, true)
			t.runners = order[1:]
			return
		}
		k := slices.IndexFunc(order, func(i int) bool { return !s.members[i].ring })
		for _, i := range order[:k] {
			m := s.members[i] // releases at once, its work moot
			m.task, m.gen, m.finished = -1, m.gen+1, false
			if s.c.Cooldown > 0 {
				m.coolUntil = s.now + s.c.Cooldown
			}
			s.wake(i)
		}
		win, order = order[k], order[k:]
	}
	s.keepOrDrop(t, order[1:])
	t.status, t.claimant, t.drawn, t.bids = claimed, win, true, nil
	if len(t.working) > 0 {
		s.push(s.now+s.renewDelay(), evRenew, win, t.id, s.members[win].gen)
	}
	if s.members[win].finished {
		s.submit(t)
	}
	if s.c.Grief {
		s.wakeAll()
	}
}

// squat has ring member win hold t without working until its lease lapses, or, with SquatHold, renew it and hold it
// that long; the other bidders lose their work, or with keep and RunnersWork the honest ones keep working.
func (s *sim) squat(t *task, win int, keep bool) {
	var others []int
	for _, b := range t.bids {
		if b.m != win {
			others = append(others, b.m)
		}
	}
	if keep {
		s.keepOrDrop(t, others)
	} else {
		for _, i := range others {
			s.drop(i)
		}
	}
	m := s.members[win]
	m.gen, m.finished = m.gen+1, false
	t.status, t.claimant, t.drawn, t.bids = claimed, win, true, nil
	hold := float64(lease)
	if s.c.FirstLease > 0 {
		hold = s.c.FirstLease
	}
	if s.c.SquatHold > 0 {
		hold = s.c.SquatHold
		if len(t.working) > 0 {
			s.push(s.now+min(hold, s.renewDelay()), evRenew, win, t.id, m.gen)
		}
	}
	s.res.Held += hold
	s.push(s.now+hold, evLapse, win, t.id, m.gen)
}

// award gives t to win among its bids; the others go free, their work lost, and the winner submits if its work is
// done.
func (s *sim) award(t *task, win int) {
	honest := slices.ContainsFunc(t.bids, func(b bid) bool { return !s.members[b.m].ring })
	if s.c.Grief && s.c.Squat && s.members[win].ring && honest {
		s.res.Griefed++
		s.squat(t, win, false)
		return
	}
	for _, b := range t.bids {
		if b.m != win {
			s.drop(b.m)
		}
	}
	if s.c.Grief && s.members[win].ring && honest {
		m := s.members[win]
		m.task, m.gen, m.finished = -1, m.gen+1, false
		t.status, t.claimant, t.drawn, t.bids = open, -1, false, nil
		s.res.Griefed++
		s.wakeAll()
		return
	}
	t.status, t.claimant, t.drawn, t.bids = claimed, win, true, nil
	if s.members[win].finished {
		s.submit(t)
	}
}

// tick resolves NextTick's claims: each open task with claims goes to one of them, drawn from the tick's randomness;
// a host allied with the ring tries every round of its interval and keeps one that gives the task to the ring.
func (s *sim) tick() {
	for _, t := range s.tasks {
		if t.status != open || len(t.bids) == 0 {
			continue
		}
		if len(t.bids) > 1 {
			s.res.Contests++
		}
		win := s.drawAmong(t.bids)
		if s.c.HostAlly && len(t.bids) > 1 && !s.members[win].ring {
			for k := 1; k < int(s.c.TickEvery); k++ {
				if w := s.drawAmong(t.bids); s.members[w].ring {
					win = w
					break
				}
			}
		}
		s.award(t, win)
	}
}

func (s *sim) submit(t *task) {
	s.stopRunners(t)
	t.status = submitted
	s.push(s.now+s.exp(s.c.Review), evReviewed, -1, t.id, 0)
}

func (s *sim) reviewed(t *task) {
	m := s.members[t.claimant]
	back := s.c.SendBack
	if m.ring {
		back = s.c.RingBack
	}
	if s.r.Float64() < back {
		m.work = max(m.work-4, -48)
		t.status, m.finished = claimed, false
		s.push(s.now+0.3*s.duration(t.claimant, t), evWorkDone, t.claimant, t.id, m.gen)
		return
	}
	m.work = min(m.work+1, 48)
	t.status = accepted
	s.done++
	s.res.Accepted++
	m.all++
	if m.ring {
		s.res.RingAll++
	}
	if t.worth > 1 {
		s.res.High++
		m.high++
		if m.ring {
			s.res.RingHigh++
		}
	}
	m.task, m.gen, m.finished = -1, m.gen+1, false
	if !t.wasReset && s.c.Resets > 0 && s.r.Float64() < s.c.Resets {
		s.push(s.now+s.exp(s.c.ResetAfter), evReset, t.claimant, t.id, 0)
	}
	for _, d := range s.tasks {
		if d.waits && s.needsMet(d) {
			d.waits = false
			h := s.members[d.claimant]
			h.finished = false
			s.push(s.now+0.3*s.duration(d.claimant, d), evWorkDone, d.claimant, d.id, h.gen)
		}
	}
	s.wakeAll()
}

// reset undoes t's accept, by member by: it opens again, and each dependent claimed or submitted reopens (rules 5) or,
// with Hold, keeps its claim and waits for t to be accepted again, then redoes a third of its work.
func (s *sim) reset(t *task, by int) {
	if t.status != accepted {
		return
	}
	m := s.members[by]
	t.wasReset, t.status, t.claimant = true, open, -1
	s.done--
	s.res.Accepted--
	s.res.Resets++
	m.all--
	if m.ring {
		s.res.RingAll--
	}
	if t.worth > 1 {
		s.res.High--
		m.high--
		if m.ring {
			s.res.RingHigh--
		}
	}
	for _, id := range t.dependents {
		d := s.tasks[id]
		if d.status != claimed && d.status != submitted {
			continue
		}
		if s.c.Hold {
			d.waits, d.status = true, claimed
			continue
		}
		s.res.Released++
		s.stopRunners(d)
		for _, b := range d.bids {
			if b.m != d.claimant {
				s.drop(b.m)
			}
		}
		s.drop(d.claimant)
		d.status, d.claimant, d.bids, d.drawn = open, -1, nil, false
	}
	s.wakeAll()
}

// release gives a blocked task up: it opens again, and its claimant and any bidder go free.
func (s *sim) release(t *task) {
	for _, b := range t.bids {
		if b.m != t.claimant {
			s.drop(b.m)
		}
	}
	m := s.members[t.claimant]
	m.task, m.gen, m.finished = -1, m.gen+1, false
	t.status, t.claimant, t.bids, t.drawn = open, -1, nil, false
	s.wakeAll()
}
