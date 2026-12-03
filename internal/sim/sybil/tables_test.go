package sybil

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
)

// Pooled is a cell's runs taken together.
type Pooled struct {
	Share, Core                   []float64 // means at each checkpoint
	KnownWait, StrangerWait       int       // median days to a seat
	Known, KnownUnseated          int
	Strangers, StrangerUnseated   int
	AttackSeats, CoreSeats, Seats float64 // means at the end
	SybilTasks                    float64 // mean tasks the sybils did
	// Means a run: sybils' tasks accepted, third reviews drawn from the seats nobody vouched for, and those of them an
	// attacker gave (Review5).
	SybilAccepted, UnvouchedThirds, AttackerThirds float64
	Removed                                        float64 // mean sybils caught
	HonestVoters, Excluded                         int
}

// Pool runs seeds swarms of cfg, seeds 1 to n, in parallel.
func Pool(cfg Config, n int) Pooled {
	rs := make([]*sim, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := cfg
			c.Seed = uint64(i + 1)
			rs[i] = run(c)
		}()
	}
	wg.Wait()
	var p Pooled
	var kw, sw []int
	for _, s := range rs {
		r := s.res
		if p.Share == nil {
			p.Share, p.Core = make([]float64, len(r.Share)), make([]float64, len(r.Core))
		}
		for i := range r.Share {
			p.Share[i] += r.Share[i] / float64(n)
			p.Core[i] += r.Core[i] / float64(n)
		}
		kw, sw = append(kw, r.KnownWaits...), append(sw, r.StrangeWaits...)
		p.Known, p.KnownUnseated = p.Known+r.Known, p.KnownUnseated+r.KnownUnseated
		p.Strangers, p.StrangerUnseated = p.Strangers+r.Strangers, p.StrangerUnseated+r.StrangerUnseated
		p.AttackSeats += float64(r.AttackSeats) / float64(n)
		p.Seats += float64(r.Seats) / float64(n)
		p.SybilTasks += float64(r.SybilTasks) / float64(n)
		p.SybilAccepted += float64(r.SybilAccepted) / float64(n)
		p.UnvouchedThirds += float64(r.UnvouchedThirds) / float64(n)
		p.AttackerThirds += float64(r.AttackerThirds) / float64(n)
		p.Removed += float64(r.Removed) / float64(n)
		p.HonestVoters, p.Excluded = p.HonestVoters+r.HonestVoters, p.Excluded+r.Excluded
		for _, id := range s.seats {
			if m := s.ms[id]; m.attacker && (cfg.Rules.Vouches == 0 || m.vouched != -1) {
				p.CoreSeats += 1 / float64(n)
			}
		}
	}
	p.KnownWait, p.StrangerWait = median(kw), median(sw)
	return p
}

func median(x []int) int {
	if len(x) == 0 {
		return -1
	}
	slices.Sort(x)
	return x[len(x)/2]
}

func pct(x float64) string { return fmt.Sprintf("%.1f%%", 100*x) }

func rate(a, n int) string {
	if n == 0 {
		return "–"
	}
	return pct(float64(a) / float64(n))
}

func days(d int) string {
	if d < 0 {
		return "never"
	}
	return fmt.Sprint(d)
}

func row(b *strings.Builder, cells ...string) {
	b.WriteString("| " + strings.Join(cells, " | ") + " |\n")
}

func header(b *strings.Builder, title string, cols ...string) {
	fmt.Fprintf(b, "\n%s\n\n", title)
	row(b, cols...)
	seps := make([]string, len(cols))
	for i := range seps {
		seps[i] = "---"
	}
	row(b, seps...)
}

// arrivals is the honest newcomers a day in a swarm of size: one every week in a swarm of 10, five a day in one of
// 1,000.
func arrivals(size int) float64 { return 0.1 + 0.005*float64(size) }

func base(size int) Config {
	return Config{Size: size, Days: 365, Arrivals: arrivals(size), Known: 0.5, Knows: 3, Rules: Rules5()}
}

type variant struct {
	name string
	r    Rules
}

func variants() []variant {
	work := Rules5()
	work.Work, work.RefundDays, work.Pool = true, 30, 0
	gate := Rules5()
	gate.Pool = 0
	line := Rules5()
	line.Lineage = 1
	refund := Rules5()
	refund.RefundDays = 30
	approval := Rules4()
	approval.Admit, approval.AdmitDays = true, 7
	return []variant{
		{"rules 4", Rules4()},
		{"vouches for work (drawn reviewers' accepts)", work},
		{"vouches for persons, nobody else seated", gate},
		{"rules 5: vouches for persons, the rest a third", Rules5()},
		{"rules 5 + one seat per lineage", line},
		{"rules 5 with vouches returned after 30 days", refund},
		{"rules 4 + approval joins", approval},
	}
}

type attack struct {
	name string
	set  func(*Config)
}

func attacks() []attack {
	spawn := func(c *Config, k float64) { c.Spawn = k * c.Arrivals }
	return []attack{
		{"farm: one insider", func(c *Config) { c.Insiders = 1; spawn(c, 1) }},
		{"ring: two insiders", func(c *Config) { c.Insiders = 2; spawn(c, 1) }},
		{"bribe: an insider and two bribed voters", func(c *Config) { c.Insiders, c.Bribed = 1, 2; spawn(c, 1) }},
		{"flood: one insider, five times the newcomers", func(c *Config) { c.Insiders = 1; spawn(c, 5) }},
		{"sabotage: a ring that sends back honest work", func(c *Config) {
			c.Insiders, c.Sabotage = 2, true
			spawn(c, 1)
		}},
	}
}

type table func(b *strings.Builder, seeds int)

// TestTables prints the tables of docs/rules-5/sybil.md. It runs only with OAS_SIM_TABLES set (to the number of
// seeds, 20 for the doc's), as it takes minutes: on the dev VM, not a laptop.
func TestTables(t *testing.T) {
	seeds := 0
	fmt.Sscan(os.Getenv("OAS_SIM_TABLES"), &seeds)
	if seeds <= 0 {
		t.Skip("set OAS_SIM_TABLES to the number of seeds to print the doc's tables")
	}
	var b strings.Builder
	for _, tb := range []table{rulesTable, timeTable, sizeTable, honestTable, paramTable, costTable} {
		tb(&b, seeds)
	}
	fmt.Print(b.String())
}

func late(a, n int) string { return rate(a, n) }

func rulesTable(b *strings.Builder, seeds int) {
	header(b, "Table 1. Each set of rules against each attack, 100 voters, after a year",
		"attack", "rules", "attacker's seats", "of vouched seats", "known newcomers late", "strangers late",
		"tasks a sybil seat cost")
	for _, a := range attacks() {
		for i, v := range variants() {
			cfg := base(100)
			cfg.Rules = v.r
			a.set(&cfg)
			p := Pool(cfg, seeds)
			name := a.name
			if i > 0 {
				name = ""
			}
			row(b, name, v.name, pct(p.Share[3]), core(cfg, p), late(p.KnownUnseated, p.Known),
				late(p.StrangerUnseated, p.Strangers), perSeat(p))
		}
	}
}

func core(cfg Config, p Pooled) string {
	if cfg.Rules.Vouches == 0 || cfg.Rules.Work {
		return "–"
	}
	return pct(p.Core[3])
}

func perSeat(p Pooled) string {
	if p.AttackSeats < 1 {
		return "–"
	}
	return fmt.Sprintf("%.1f", p.SybilTasks/p.AttackSeats)
}

func timeTable(b *strings.Builder, seeds int) {
	header(b, "Table 2. The attacker's share of seats over time, 100 voters (rules 5: all seats / vouched seats)",
		"attack", "rules", "day 30", "day 90", "day 180", "day 365")
	for _, a := range attacks()[:4] {
		for _, r := range []variant{{"rules 4", Rules4()}, {"rules 5", Rules5()}} {
			cfg := base(100)
			cfg.Rules = r.r
			a.set(&cfg)
			p := Pool(cfg, seeds)
			cells := []string{a.name, r.name}
			if r.name == "rules 5" {
				cells[0] = ""
			}
			for i := range Checkpoints {
				c := pct(p.Share[i])
				if cfg.Rules.Vouches > 0 {
					c += " / " + pct(p.Core[i])
				}
				cells = append(cells, c)
			}
			row(b, cells...)
		}
	}
}

var sizes = []int{10, 30, 100, 300, 1000}

func sizeTable(b *strings.Builder, seeds int) {
	header(b, "Table 3. Swarms of 10 to 1,000 voters after a year (rules 5: all seats / vouched seats)",
		"voters", "newcomers a day", "farm, rules 4", "farm, rules 5", "ring, rules 4", "ring, rules 5",
		"bribe, rules 5", "flood, rules 4", "flood, rules 5")
	for _, n := range sizes {
		cells := []string{fmt.Sprint(n), fmt.Sprintf("%.2f", arrivals(n))}
		for _, i := range []int{0, 1, 2} {
			for _, r := range []Rules{Rules4(), Rules5()} {
				if i == 2 && r.Vouches == 0 {
					continue
				}
				cfg := base(n)
				cfg.Rules = r
				attacks()[i].set(&cfg)
				cells = append(cells, both(cfg, Pool(cfg, seeds)))
			}
		}
		for _, r := range []Rules{Rules4(), Rules5()} {
			cfg := base(n)
			cfg.Rules = r
			attacks()[3].set(&cfg)
			cells = append(cells, both(cfg, Pool(cfg, seeds)))
		}
		row(b, cells...)
	}
}

func both(cfg Config, p Pooled) string {
	if cfg.Rules.Vouches == 0 {
		return pct(p.Share[3])
	}
	return pct(p.Share[3]) + " / " + pct(p.Core[3])
}

func honestTable(b *strings.Builder, seeds int) {
	header(b, "Table 4. What honest newcomers pay, with no attacker and against a flood: days from arrival to a "+
		"seat (median) and the share still without one 90 days after arriving",
		"voters", "rules", "attack", "known: days", "known: late", "strangers: days", "strangers: late",
		"voters without a seat")
	for _, n := range sizes {
		for _, r := range []variant{{"rules 4", Rules4()}, {"rules 5", Rules5()}} {
			for _, a := range []attack{{"none", func(*Config) {}}, attacks()[3]} {
				if n == 1000 && a.name != "none" {
					continue
				}
				cfg := base(n)
				cfg.Rules = r.r
				a.set(&cfg)
				p := Pool(cfg, seeds)
				row(b, fmt.Sprint(n), r.name, strings.SplitN(a.name, ":", 2)[0], days(p.KnownWait),
					late(p.KnownUnseated, p.Known), days(p.StrangerWait), late(p.StrangerUnseated, p.Strangers),
					rate(p.Excluded, p.HonestVoters))
			}
		}
	}
}

func paramTable(b *strings.Builder, seeds int) {
	header(b, "Table 5. Rules 5's parameters against a ring of two insiders and against a farm, 100 voters, after a "+
		"year", "parameter", "ring: all seats", "ring: vouched seats", "farm: all seats",
		"known newcomers late (ring and farm)", "strangers late (farm)")
	type p struct {
		name string
		set  func(*Rules)
	}
	ps := []p{
		{"rules 5: 2 vouches, 2 for life, established after 90 days, a third", func(*Rules) {}},
		{"established after 30 days", func(r *Rules) { r.EstablishedDays = 30 }},
		{"established after 180 days", func(r *Rules) { r.EstablishedDays = 180 }},
		{"3 vouches for life", func(r *Rules) { r.Slots = 3 }},
		{"2 vouches, returned 30 days after the vouchee was vouched", func(r *Rules) { r.RefundDays = 30 }},
		{"2 vouches, returned 180 days after the vouchee was vouched", func(r *Rules) { r.RefundDays = 180 }},
		{"3 vouches needed, 3 for life", func(r *Rules) { r.Vouches, r.Slots = 3, 3 }},
		{"one seat per lineage", func(r *Rules) { r.Lineage = 1 }},
		{"unvouched voters a fifth (a quarter of the vouched)", func(r *Rules) { r.Pool = 4 }},
		{"unvouched voters never seated", func(r *Rules) { r.Pool = 0 }},
	}
	for _, x := range ps {
		ring, farm := base(100), base(100)
		x.set(&ring.Rules)
		x.set(&farm.Rules)
		attacks()[1].set(&ring)
		attacks()[0].set(&farm)
		pr, pf := Pool(ring, seeds), Pool(farm, seeds)
		row(b, x.name, pct(pr.Share[3]), pct(pr.Core[3]), pct(pf.Share[3]),
			late(pr.KnownUnseated+pf.KnownUnseated, pr.Known+pf.Known), late(pf.StrangerUnseated, pf.Strangers))
	}
}

func costTable(b *strings.Builder, seeds int) {
	header(b, "Table 6. Bonds: a ring of two whose seated sybils are each caught with the chance a day shown, 100 "+
		"voters, after a year", "caught a day", "bond", "all seats", "vouched seats", "sybils caught")
	for _, d := range []float64{0, 0.002, 0.01} {
		for _, bond := range []bool{false, true} {
			if d == 0 && bond {
				continue
			}
			cfg := base(100)
			cfg.Rules.Bond = bond
			attacks()[1].set(&cfg)
			cfg.Detect = d
			p := Pool(cfg, seeds)
			on := "no"
			if bond {
				on = "yes"
			}
			row(b, pct(d), on, pct(p.Share[3]), pct(p.Core[3]), fmt.Sprintf("%.1f", p.Removed))
		}
	}
}

// reviewTable measures a third reviewer drawn from the voters nobody vouched for (docs/rules-5/review.md) against the
// sybil bounds: the sim's own review (a seated member drawn uniformly), rules 5's review (vouched seats first, audits
// where a vouched third could follow), and rules 5's with the third from the unvouched seats when no vouched one is
// left, in swarms of 1 to 100 voters after a year.
func reviewTable(b *strings.Builder, seeds int) {
	header(b, "Table R7. A third from the unvouched against the sybil bounds, after a year (all seats / vouched seats)",
		"voters", "attack", "review", "attacker's seats", "known newcomers late", "strangers late",
		"sybil tasks accepted", "thirds from the unvouched a run", "of them the attacker's")
	review5 := Rules5()
	review5.Review5 = true
	reserve := review5
	reserve.ReserveThird = true
	busy := attack{"farm, busywork: one insider, sybils' work sent back 80% of the time", func(c *Config) {
		attacks()[0].set(c)
		c.Busywork = true
	}}
	for _, n := range []int{1, 10, 30, 100} {
		for _, a := range []attack{attacks()[0], busy, attacks()[1], attacks()[3]} {
			for _, v := range []variant{{"a seated member, uniformly (the sim's)", Rules5()},
				{"rules 5: vouched seats first, audited where a vouched third could follow", review5},
				{"rules 5: a third from the unvouched seats", reserve}} {
				cfg := base(n)
				cfg.Rules = v.r
				a.set(&cfg)
				p := Pool(cfg, seeds)
				row(b, fmt.Sprint(n), strings.SplitN(a.name, ":", 2)[0], v.name, both(cfg, p),
					late(p.KnownUnseated, p.Known), late(p.StrangerUnseated, p.Strangers),
					rate(int(p.SybilAccepted*1000), int(p.SybilTasks*1000)), fmt.Sprintf("%.1f", p.UnvouchedThirds),
					fmt.Sprintf("%.1f", p.AttackerThirds))
			}
		}
	}
}

// TestReviewTable prints Table R7; OAS_SIM_TABLES=n pools n seeds per row.
func TestReviewTable(t *testing.T) {
	seeds := 0
	fmt.Sscan(os.Getenv("OAS_SIM_TABLES"), &seeds)
	if seeds <= 0 {
		t.Skip("set OAS_SIM_TABLES to the number of seeds to print the review table")
	}
	var b strings.Builder
	reviewTable(&b, seeds)
	fmt.Print(b.String())
}
