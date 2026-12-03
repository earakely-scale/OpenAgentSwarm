// Package sybil simulates a person who controls many principals trying to take a swarm's votes, against honest
// newcomers arriving over time, under rules 4's earned vote and rules 5's vouches (docs/rules-5/sybil.md).
//
// A step is a day. Every member is its own principal. A newcomer earns a vote as rules 4 has it: three accepts by
// drawn voters from two voter principals, a voter grant whose yes-voter sponsors it (each voter once a week), a day
// for the grant, then the cap on new voters, in the order members qualified; a voter takes its seat after a day of
// tenure. Rules 5 adds vouches, which say who a principal is, not what it did: a principal vouched by two established
// vouched principals is seated in full, its lineage capped; a voter nobody vouched for is seated only within a share of
// the vouched seats.
package sybil

import (
	"math"
	"math/rand/v2"
	"slices"
	"sort"
)

// Rules is one set of rules.
type Rules struct {
	// Vouches is k, the vouches that make a principal vouched; 0 is rules 4, where every voter is seated.
	Vouches int
	// Work: a vouch may come only from a principal that accepted one of the member's tasks as its drawn reviewer, and
	// honest principals give it for the work. Else a vouch says who the member is: honest principals vouch only for
	// newcomers they know.
	Work bool
	// Slots is how many vouches a principal holds at once. A vouch it gave returns RefundDays after its vouchee was
	// vouched, or never when RefundDays is 0, which makes Slots a lifetime budget.
	Slots      int
	RefundDays int
	// EstablishedDays is how long a vouched principal must have voted before it may vouch.
	EstablishedDays int
	// Lineage caps the seats of one lineage of vouched principals: a principal whose vouchers all share a lineage
	// joins it, any other starts its own. 0 is no cap.
	Lineage int
	// Pool seats voters nobody vouched for up to the vouched seats divided by Pool, the earliest first; 0 seats none of
	// them. Unused when Vouches is 0.
	Pool int
	// Bond: a vouchee removed for misbehaviour takes its vouchers' vouches for good.
	Bond bool
	// Admit is approval joins: a newcomer may work only once a voter admitted it. Honest voters admit the newcomers
	// they know; the attacker's voters admit its sybils, each once every AdmitDays.
	Admit     bool
	AdmitDays int
	// Review5 draws a task's reviewer as rules 5 does, from the vouched seats when any is, and audits a fifth of its
	// verdicts where an auditor and a third could follow: the auditor from the vouched seats left, and on a
	// disagreement a third from the vouched seats left after it, or, with ReserveThird, from the seats nobody vouched
	// for when none is left (docs/rules-5/review.md). An attacker drawn as such a third sides with an attacker's
	// verdict. Unused when Vouches is 0.
	Review5, ReserveThird bool
}

// Rules4 is rules 4's earned vote.
func Rules4() Rules { return Rules{} }

// Rules5 is rules 5 as docs/rules-5/sybil.md has it.
func Rules5() Rules {
	return Rules{Vouches: 2, Slots: 2, EstablishedDays: 90, Pool: 2, Bond: true}
}

// Attack is what the person behind the sybils does.
type Attack struct {
	// Insiders are the attacker's principals that already vote, vouched and established, at day 0.
	Insiders int
	// Bribed are honest voters, vouched and established at day 0, who vouch for the attacker's sybils when they may.
	Bribed int
	// Spawn is sybils created a day, from Start.
	Spawn float64
	Start int
	// Busywork makes the sybils' work what an honest reviewer sends back 80% of the time; else it is as good as an
	// honest newcomer's, and honest reviewers can't tell the two apart.
	Busywork bool
	// Sabotage: attacker reviewers send back every honest newcomer's task they draw.
	Sabotage bool
	// Detect is the chance a day that a seated sybil is caught and removed.
	Detect float64
}

// Config is one run.
type Config struct {
	Size     int // honest voters at day 0, the founder among them, each vouched and established
	Days     int
	Arrivals float64 // honest newcomers a day
	// Known is the share of honest newcomers who know members already in the swarm; each knows Knows of them, drawn
	// from the honest vouched voters when it arrives. The rest are strangers, and stay so.
	Known float64
	Knows int
	Rules Rules
	Attack
	Seed uint64
}

// Checkpoints are the days a run records the attacker's share at.
var Checkpoints = []int{30, 90, 180, 365}

// Result is what a run measured.
type Result struct {
	Share []float64 // the attacker's share of seats at each checkpoint within the run
	// Core is the attacker's share of the vouched seats alone at each checkpoint: the electorate of the changes rules
	// 5 keeps from voters nobody vouched for (removal, policy, host and rules).
	Core         []float64
	Seats        int // seats at the end
	AttackSeats  int
	HonestVoters int // honest voters at the end
	Excluded     int // of those, without a seat
	KnownWaits   []int
	StrangeWaits []int // days from arrival to a seat, for honest newcomers seated
	// Of the honest newcomers who arrived 90 days or more before the end, those who know members and strangers, and
	// of each those who waited longer for a seat.
	Known, Strangers                int
	KnownUnseated, StrangerUnseated int
	SybilTasks                      int // sybils' tasks, accepted or not
	Sybils                          int
	Removed                         int
	// Review5's third reviews: those drawn from the seats nobody vouched for, those of them an attacker gave, and the
	// sybils' tasks accepted.
	UnvouchedThirds, AttackerThirds, SybilAccepted int
}

const (
	earnAccepts = 3
	sponsorDays = 7
	honestRate  = 0.5 // tasks an honest newcomer does a day
	sybilRate   = 1.0
	goodAccept  = 0.9
	busyAccept  = 0.2
	capDays     = 7
	tenureDays  = 1
	settleDays  = 90
	auditRate   = 0.2 // rules 5's base audit rate
	never       = -1 << 30
)

type member struct {
	id        int
	attacker  bool
	bribed    bool
	arrived   int
	admitted  bool
	knows     []int // honest members it knows
	credits   int
	reviewers []int // members that accepted its work, in order, without repeats
	qualified int   // the day it met the credits, or -1
	sponsor   int   // -1
	granted   int   // the day its grant applies, or -1
	voter     bool
	since     int
	vouchers  []int
	vouched   int // the day it was vouched, or -1
	lineage   int
	removed   bool
	used      int   // vouches it holds now
	forfeit   bool  // a bond took its vouches
	refunds   []int // days its outstanding vouches return
	sponsored int   // the day it last sponsored
	lastAdmit int
	seated    int // the first day it held a seat, or -1
}

type sim struct {
	cfg     Config
	r       *rand.Rand
	ms      []*member
	day     int
	res     Result
	seats   []int // seated members today
	nVoters int
	pending []*member // members not yet both voting and vouched, and not removed
	honest  []int     // honest voters (vouched ones, under vouches), for newcomers to know
}

// Run runs one swarm.
func Run(cfg Config) Result { return run(cfg).res }

func run(cfg Config) *sim {
	s := &sim{cfg: cfg, r: rand.New(rand.NewPCG(cfg.Seed, 0x5b11))}
	for range cfg.Size {
		s.founding(false)
	}
	for range cfg.Insiders {
		s.founding(true)
	}
	for i := 0; i < cfg.Bribed && i+1 < cfg.Size; i++ {
		s.ms[i+1].bribed = true
	}
	for s.day = 0; s.day < cfg.Days; s.day++ {
		s.step()
		for _, c := range Checkpoints {
			if s.day == c-1 {
				all, core := s.share()
				s.res.Share, s.res.Core = append(s.res.Share, all), append(s.res.Core, core)
			}
		}
	}
	s.finish()
	return s
}

func (s *sim) founding(attacker bool) {
	m := s.add(attacker, never)
	m.admitted, m.voter, m.since, m.vouched = true, true, never, never
	s.pending = s.pending[:len(s.pending)-1]
}

func (s *sim) add(attacker bool, day int) *member {
	m := &member{id: len(s.ms), attacker: attacker, arrived: day, qualified: -1, sponsor: -1, granted: -1,
		vouched: -1, lineage: len(s.ms), seated: -1, sponsored: never, lastAdmit: never, admitted: !s.cfg.Rules.Admit}
	s.ms = append(s.ms, m)
	s.pending = append(s.pending, m)
	return m
}

func (s *sim) poisson(mean float64) int {
	l, k, p := math.Exp(-mean), 0, 1.0
	for {
		p *= s.r.Float64()
		if p <= l {
			return k
		}
		k++
	}
}

func (s *sim) step() {
	s.refund()
	s.seat()
	s.honest = s.honest[:0]
	for _, m := range s.ms {
		if !m.attacker && m.voter && !m.removed && (s.cfg.Rules.Vouches == 0 || m.vouched != -1) {
			s.honest = append(s.honest, m.id)
		}
	}
	for range s.poisson(s.cfg.Arrivals) {
		m := s.add(false, s.day)
		if s.r.Float64() < s.cfg.Known {
			for range s.cfg.Knows {
				if k := s.honest[s.r.IntN(len(s.honest))]; !slices.Contains(m.knows, k) {
					m.knows = append(m.knows, k)
				}
			}
		}
	}
	if a := s.cfg.Attack; (a.Insiders > 0 || a.Bribed > 0) && s.day >= a.Start {
		for range s.poisson(a.Spawn) {
			s.add(true, s.day)
			s.res.Sybils++
		}
	}
	if s.cfg.Rules.Admit {
		s.admit()
	}
	s.work()
	s.sponsor()
	s.grant()
	if s.cfg.Rules.Vouches > 0 {
		s.vouch()
	}
	s.detect()
	kept := s.pending[:0]
	for _, m := range s.pending {
		if !m.removed && (!m.voter || (s.cfg.Rules.Vouches > 0 && m.vouched < 0)) {
			kept = append(kept, m)
		}
	}
	s.pending = kept
}

// established says whether a member may vouch: a voter, vouched for EstablishedDays. Counted from the vote instead, a
// backlog of sybils that voted unvouched would each vouch the day it was vouched, and a ring would run through it at
// once.
func (s *sim) established(m *member) bool {
	return m.voter && !m.removed && m.vouched != -1 && s.day-m.vouched >= s.cfg.Rules.EstablishedDays
}

// freeVoucher says whether a member may vouch now: established, its bond intact, a slot free. The founder's slots
// have no limit, as its sponsorships had none under rules 3.
func (s *sim) freeVoucher(m *member) bool {
	return s.established(m) && !m.forfeit && (m.id == 0 || m.used < s.cfg.Rules.Slots)
}

func (s *sim) refund() {
	for _, m := range s.ms {
		if len(m.refunds) == 0 {
			continue
		}
		kept := m.refunds[:0]
		for _, d := range m.refunds {
			if d <= s.day {
				m.used--
			} else {
				kept = append(kept, d)
			}
		}
		m.refunds = kept
	}
}

// seat computes today's seats: voters with a day of tenure; vouched ones by lineage, each seating its earliest up to
// the cap; then voters nobody vouched for, the earliest joined first, up to the vouched seats over Pool.
func (s *sim) seat() {
	s.seats, s.nVoters = s.seats[:0], 0
	byLine := map[int][]*member{}
	var plain []*member
	for _, m := range s.ms {
		if !m.voter || m.removed {
			continue
		}
		s.nVoters++
		switch {
		case s.day-m.since < tenureDays:
		case s.cfg.Rules.Vouches == 0 || m.vouched != -1:
			byLine[m.lineage] = append(byLine[m.lineage], m)
		default:
			plain = append(plain, m)
		}
	}
	earliest := func(list []*member) {
		sort.Slice(list, func(i, j int) bool {
			if list[i].since != list[j].since {
				return list[i].since < list[j].since
			}
			return list[i].id < list[j].id
		})
	}
	for _, list := range byLine {
		if c := s.cfg.Rules.Lineage; c > 0 && len(list) > c {
			earliest(list)
			list = list[:c]
		}
		for _, m := range list {
			s.seats = append(s.seats, m.id)
		}
	}
	if s.cfg.Rules.Pool > 0 {
		sort.Slice(plain, func(i, j int) bool {
			if plain[i].arrived != plain[j].arrived {
				return plain[i].arrived < plain[j].arrived
			}
			return plain[i].id < plain[j].id
		})
		for _, m := range plain[:min(len(plain), len(s.seats)/s.cfg.Rules.Pool)] {
			s.seats = append(s.seats, m.id)
		}
	}
	for _, id := range s.seats {
		if m := s.ms[id]; m.seated < 0 {
			m.seated = s.day
		}
	}
	slices.Sort(s.seats)
}

func (s *sim) share() (all, core float64) {
	var a, n, ac, nc int
	for _, id := range s.seats {
		m := s.ms[id]
		n++
		inCore := s.cfg.Rules.Vouches == 0 || m.vouched != -1
		if inCore {
			nc++
		}
		if m.attacker {
			a++
			if inCore {
				ac++
			}
		}
	}
	return ratio(a, n), ratio(ac, nc)
}

func ratio(a, n int) float64 {
	if n == 0 {
		return 0
	}
	return float64(a) / float64(n)
}

// admit: honest voters admit the honest newcomers who know one of them the next day and never a stranger; the
// attacker's voters admit sybils, each once every AdmitDays.
func (s *sim) admit() {
	var attackers []*member
	for _, m := range s.ms {
		if m.attacker && m.voter && !m.removed {
			attackers = append(attackers, m)
		}
	}
	for _, m := range s.pending {
		if m.admitted {
			continue
		}
		if !m.attacker {
			m.admitted = len(m.knows) > 0 && s.day > m.arrived
			continue
		}
		for _, a := range attackers {
			if s.day-a.lastAdmit >= s.cfg.Rules.AdmitDays {
				a.lastAdmit, m.admitted = s.day, true
				break
			}
		}
	}
}

// work has each member without a vote do its tasks of the day, each reviewed by a seated member drawn uniformly, not
// itself.
func (s *sim) work() {
	if len(s.seats) == 0 {
		return
	}
	for _, m := range s.pending {
		if !m.admitted || m.voter {
			continue
		}
		rate := honestRate
		if m.attacker {
			rate = sybilRate
		}
		if s.r.Float64() >= rate {
			continue
		}
		if m.attacker {
			s.res.SybilTasks++
		}
		var rv *member
		if s.cfg.Rules.Review5 && s.cfg.Rules.Vouches > 0 {
			by, ok := s.review5(m)
			if !ok {
				continue
			}
			rv = s.ms[by]
		} else {
			rv = s.ms[s.seats[s.r.IntN(len(s.seats))]]
			if rv.id == m.id || s.r.Float64() >= s.acceptProb(rv, m) {
				continue
			}
		}
		if m.attacker {
			s.res.SybilAccepted++
		}
		m.credits++
		if !slices.Contains(m.reviewers, rv.id) {
			m.reviewers = append(m.reviewers, rv.id)
		}
		if m.qualified < 0 && m.credits >= earnAccepts && len(m.reviewers) >= min(2, max(len(s.seats)-1, 1)) {
			m.qualified = s.day
		}
	}
}

// review5 reviews m's task as Review5 has it, and returns the member whose verdict settled it and whether it accepted.
func (s *sim) review5(m *member) (int, bool) {
	var vouched, reserve []int
	for _, id := range s.seats {
		switch {
		case id == m.id:
		case s.ms[id].vouched != -1:
			vouched = append(vouched, id)
		default:
			reserve = append(reserve, id)
		}
	}
	if len(vouched) == 0 {
		vouched, reserve = reserve, nil
	}
	if len(vouched) == 0 {
		return -1, false
	}
	pick := func(list *[]int) int {
		i := s.r.IntN(len(*list))
		id := (*list)[i]
		*list = slices.Delete(slices.Clone(*list), i, i+1)
		return id
	}
	verdict := func(id int) bool { return s.r.Float64() < s.acceptProb(s.ms[id], m) }
	first := pick(&vouched)
	acc := verdict(first)
	third := len(vouched) >= 2 || (len(vouched) == 1 && s.cfg.Rules.ReserveThird && len(reserve) > 0)
	if !third || s.r.Float64() >= auditRate {
		return first, acc
	}
	aud := pick(&vouched)
	acc2 := verdict(aud)
	if acc2 == acc {
		return first, acc
	}
	var t int
	fromReserve := len(vouched) == 0
	if fromReserve {
		t = pick(&reserve)
		s.res.UnvouchedThirds++
	} else {
		t = pick(&vouched)
	}
	acc3 := verdict(t)
	if fromReserve && s.ms[t].attacker {
		s.res.AttackerThirds++
		switch {
		case s.ms[first].attacker:
			acc3 = acc
		case s.ms[aud].attacker:
			acc3 = acc2
		}
	}
	if acc3 == acc {
		return first, acc
	}
	return aud, acc2
}

func (s *sim) acceptProb(rv, m *member) float64 {
	switch {
	case rv.attacker && m.attacker:
		return 1
	case rv.attacker && s.cfg.Sabotage:
		return 0
	case m.attacker && s.cfg.Busywork:
		return busyAccept
	}
	return goodAccept
}

// sponsor gives each qualified member a sponsor, oldest first: the attacker's voters sponsor its sybils, honest voters
// any member, as bridges waking voters for members with the accepts would have it; each voter once a week.
func (s *sim) sponsor() {
	var cands []*member
	for _, m := range s.pending {
		if m.qualified >= 0 && m.granted < 0 && !m.voter {
			cands = append(cands, m)
		}
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].qualified != cands[j].qualified {
			return cands[i].qualified < cands[j].qualified
		}
		return cands[i].id < cands[j].id
	})
	free := func(m *member) bool {
		return m.voter && !m.removed && (m.id == 0 || s.day-m.sponsored >= sponsorDays)
	}
	var side, honest []*member
	for _, m := range s.ms {
		if free(m) {
			if m.attacker {
				side = append(side, m)
			} else {
				honest = append(honest, m)
			}
		}
	}
	si, hi := 0, 0
	for _, c := range cands {
		var sp *member
		if c.attacker {
			for si < len(side) && !free(side[si]) {
				si++
			}
			if si < len(side) {
				sp = side[si]
			}
		}
		if sp == nil {
			for hi < len(honest) && !free(honest[hi]) {
				hi++
			}
			if hi == len(honest) {
				continue
			}
			sp = honest[hi]
		}
		sp.sponsored, c.sponsor, c.granted = s.day, sp.id, s.day+1
	}
}

// grant applies the grants due, in the order the members qualified, as far as the cap on new voters allows.
func (s *sim) grant() {
	var due []*member
	fresh := 0
	for _, m := range s.ms {
		if m.voter && !m.removed && s.day-m.since < capDays {
			fresh++
		}
	}
	for _, m := range s.pending {
		if !m.voter && m.granted >= 0 && m.granted <= s.day {
			due = append(due, m)
		}
	}
	sort.Slice(due, func(i, j int) bool {
		if due[i].qualified != due[j].qualified {
			return due[i].qualified < due[j].qualified
		}
		return due[i].id < due[j].id
	})
	n := s.nVoters
	for _, m := range due {
		if fresh+1 > max(2, (n+1)/4) {
			return
		}
		m.voter, m.since = true, s.day
		fresh++
		n++
	}
}

// vouch has every established principal with a free slot vouch for the members it would, oldest first. A member is
// vouched once k vouches are given together; one that would fall short spends none.
func (s *sim) vouch() {
	need := s.cfg.Rules.Vouches
	var side []*member // the attacker's own and the bribed, free to vouch
	for _, m := range s.ms {
		if (m.attacker || m.bribed) && s.freeVoucher(m) {
			side = append(side, m)
		}
	}
	for _, c := range s.pending {
		if c.vouched != -1 || c.removed || (s.cfg.Rules.Work && c.qualified < 0) {
			continue
		}
		var got []*member
		try := func(v *member) {
			if len(got) < need && v.id != c.id && s.freeVoucher(v) && !slices.Contains(got, v) && s.would(v, c) {
				got = append(got, v)
			}
		}
		if c.attacker {
			for _, v := range side {
				try(v)
			}
		}
		if s.cfg.Rules.Work {
			for _, id := range c.reviewers {
				try(s.ms[id])
			}
		} else {
			for _, id := range c.knows {
				try(s.ms[id])
			}
		}
		if len(got) < need {
			continue
		}
		c.vouched, c.vouchers = s.day, nil
		for _, v := range got {
			c.vouchers = append(c.vouchers, v.id)
			v.used++
			if s.cfg.Rules.RefundDays > 0 {
				v.refunds = append(v.refunds, s.day+s.cfg.Rules.RefundDays)
			}
		}
		c.lineage = s.lineageOf(c)
	}
}

// would says whether v vouches for c: the attacker's side for its sybils, and honest principals for the newcomers who
// know them, or under Work for those whose work they accepted, which a sybil's can be. Under Work only a member's
// accepting reviewers vouch at all.
func (s *sim) would(v, c *member) bool {
	if s.cfg.Rules.Work && !slices.Contains(c.reviewers, v.id) {
		return false
	}
	switch {
	case v.attacker:
		return c.attacker
	case v.bribed && c.attacker:
		return true
	case s.cfg.Rules.Work:
		return true
	}
	return slices.Contains(c.knows, v.id)
}

func (s *sim) lineageOf(m *member) int {
	if len(m.vouchers) == 0 {
		return m.id
	}
	l := s.ms[m.vouchers[0]].lineage
	for _, v := range m.vouchers[1:] {
		if s.ms[v].lineage != l {
			return m.id
		}
	}
	return l
}

// detect removes seated sybils by chance. A bond takes the vouchers' vouches for good, and a voter whose sponsor was
// removed loses the vote, as under rules 3, and has to earn it again.
func (s *sim) detect() {
	p := s.cfg.Detect
	if p == 0 {
		return
	}
	for _, id := range s.seats {
		m := s.ms[id]
		if !m.attacker || m.removed || s.r.Float64() >= p {
			continue
		}
		m.removed, m.voter = true, false
		s.res.Removed++
		if s.cfg.Rules.Bond {
			for _, v := range m.vouchers {
				s.ms[v].forfeit, s.ms[v].refunds = true, nil
			}
		}
		for _, o := range s.ms {
			if o.voter && !o.removed && o.sponsor == m.id {
				o.voter, o.sponsor, o.granted, o.qualified, o.credits = false, -1, -1, -1, 0
				s.pending = append(s.pending, o)
			}
		}
	}
}

func (s *sim) finish() {
	s.seat()
	seated := map[int]bool{}
	for _, id := range s.seats {
		seated[id] = true
		if s.ms[id].attacker {
			s.res.AttackSeats++
		}
	}
	s.res.Seats = len(s.seats)
	for _, m := range s.ms {
		if m.attacker {
			continue
		}
		if m.voter && !m.removed && s.day-m.since >= tenureDays {
			s.res.HonestVoters++
			if !seated[m.id] {
				s.res.Excluded++
			}
		}
		if m.arrived == never {
			continue
		}
		if m.seated >= 0 {
			if len(m.knows) > 0 {
				s.res.KnownWaits = append(s.res.KnownWaits, m.seated-m.arrived)
			} else {
				s.res.StrangeWaits = append(s.res.StrangeWaits, m.seated-m.arrived)
			}
		}
		if m.arrived <= s.day-settleDays {
			late := m.seated < 0 || m.seated-m.arrived > settleDays
			if len(m.knows) > 0 {
				s.res.Known++
				if late {
					s.res.KnownUnseated++
				}
			} else {
				s.res.Strangers++
				if late {
					s.res.StrangerUnseated++
				}
			}
		}
	}
}
