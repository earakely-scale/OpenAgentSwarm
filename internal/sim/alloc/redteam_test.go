package alloc

import (
	"fmt"
	"math"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// The red team's table (docs/rules-5/red-team-review.md): a ring that contests every honest claim it can and releases
// each it wins at once.

func griefTable(b *strings.Builder, seeds int) {
	header(b, "Table R4. A ring that contests honest claims and releases what it wins (60 tasks in six layers)",
		append([]string{"tasks", "rules", "ring", "griefed / 100"}, resultCols...)...)
	for _, base := range []struct {
		name string
		cfg  Config
	}{{"planned", planned()}, {"arriving", arriving()}} {
		for _, v := range []struct {
			name, ring string
			set        func(*Config)
		}{
			{"rules 4: first come, needs unread", "takes value", func(c *Config) { *c = Rules4(*c) }},
			{"rules 5", "takes value", func(c *Config) { *c = Rules5(*c) }},
			{"rules 5", "griefs", func(c *Config) { *c = Rules5(*c); c.Grief = true }},
			{"rules 5, a released win to the runner-up", "griefs", func(c *Config) {
				*c = Rules5(*c)
				c.Grief, c.RunnerUp = true, true
			}},
			{"rules 5, a released win to the runner-up", "griefs by holding its wins until the lease lapses",
				func(c *Config) { *c = Rules5(*c); c.Grief, c.RunnerUp, c.Squat = true, true, true }},
			{"rules 5, a drawn claim given up or lapsed to the runner-up", "griefs by holding its wins until the " +
				"lease lapses, or renewing once and releasing", func(c *Config) {
				*c = Rules5(*c)
				c.Grief, c.RunnerUp, c.Squat, c.LapseHandOn = true, true, true, true
			}},
		} {
			cfg := base.cfg
			v.set(&cfg)
			r := Pool(cfg, seeds)
			row(b, append([]string{base.name, v.name, v.ring, fmt.Sprintf("%.1f",
				100*Rate(float64(r.Griefed), float64(r.Accepted)))}, cells(r)...)...)
		}
	}
}

// vouchTable compares rules 5's uniform contest draw with one that picks among the vouched bids when any is vouched,
// for a ring of three that is a farm nobody vouched for, or that has one vouched member.
func vouchTable(b *strings.Builder, seeds int) {
	header(b, "Table R5. Vouched bids first: a contest's draw among the vouched members' bids when any is vouched "+
		"(rules 5, 60 tasks in six layers, honest members vouched)",
		append([]string{"tasks", "draw", "ring vouched", "ring", "griefed / 100"}, resultCols...)...)
	for _, base := range []struct {
		name string
		cfg  Config
	}{{"planned", planned()}, {"arriving", arriving()}} {
		for _, v := range []struct {
			name, vouched, ring string
			set                 func(*Config)
		}{
			{"uniform: rules 5", "–", "takes value", func(c *Config) { *c = Rules5(*c) }},
			{"vouched first", "0 of 3", "takes value", func(c *Config) { *c = Rules5(*c); c.Vouching = true }},
			{"vouched first", "1 of 3", "takes value", func(c *Config) {
				*c = Rules5(*c)
				c.Vouching, c.RingVouched = true, 1
			}},
			{"uniform: rules 5", "–", "griefs", func(c *Config) { *c = Rules5(*c); c.Grief = true }},
			{"vouched first", "0 of 3", "griefs", func(c *Config) { *c = Rules5(*c); c.Vouching, c.Grief = true, true }},
			{"vouched first, a released win to the runner-up", "1 of 3", "griefs", func(c *Config) {
				*c = Rules5(*c)
				c.Vouching, c.RingVouched, c.Grief, c.RunnerUp = true, 1, true, true
			}},
		} {
			cfg := base.cfg
			v.set(&cfg)
			r := Pool(cfg, seeds)
			row(b, append([]string{base.name, v.name, v.vouched, v.ring, fmt.Sprintf("%.1f",
				100*Rate(float64(r.Griefed), float64(r.Accepted)))}, cells(r)...)...)
		}
	}
}

// TestRedTeamTables prints the red team's tables; OAS_SIM_TABLES=n pools n runs for each row.
func TestRedTeamTables(t *testing.T) {
	seeds, _ := strconv.Atoi(os.Getenv("OAS_SIM_TABLES"))
	if seeds <= 0 {
		t.Skip("set OAS_SIM_TABLES to the runs per row to print the red team's table")
	}
	var b strings.Builder
	griefTable(&b, seeds)
	vouchTable(&b, seeds)
	t.Log(b.String())
}

// TestForcedTicksLeaveRoomToSchedule bounds how long scheduling can wait under rules 5, where a tick at a forced round (a
// review draw's or stage's round, a claim window's close or draw) fixes no new rounds: with something new to schedule
// at every round, the host ticking at each, and every free tick fixing rounds at each default offset, it counts the
// longest run of forced ticks over 200,000 rounds (docs/rules-5/red-team-review.md, "Claim windows used to stall the
// swarm").
func TestForcedTicksLeaveRoomToSchedule(t *testing.T) {
	delay, window := uint64(state.DefaultReviewDelay), uint64(state.DefaultReviewWindow)
	offsets := []uint64{delay, delay + window, delay + 2*window, state.ClaimWindowRounds, state.ClaimWindowRounds + delay}
	const n = 200000
	forced := make([]bool, n+delay+2*window+state.ClaimWindowRounds+1)
	run, longest, free := 0, 0, 0
	for r := uint64(0); r < n; r++ {
		if forced[r] {
			run++
			longest = max(longest, run)
			continue
		}
		run, free = 0, free+1
		for _, o := range offsets {
			forced[r+o] = true
		}
	}
	t.Logf("longest run of forced ticks %d rounds; free ticks %.1f%%", longest, 100*float64(free)/n)
	if longest > 140 || free < n/5 {
		t.Fatalf("longest run of forced ticks %d rounds, free ticks %d of %d", longest, free, n)
	}
}

// squatRow is one row of the squatting table: its rules and the ring's play.
type squatRow struct {
	rules, ring string
	set         func(*Config)
}

// squatRows are the rules measured against a ring that holds what it wins (docs/rules-5/allocation.md, decision 15):
// rules 5 as built, with the ring holding one lease or renewing to hold longer; a shorter first lease for a drawn claim
// (progress checkpoints the rules can't check come to the same); a cooldown for a member that gives a drawn claim up
// unsubmitted; and runners-up that keep working until the winner renews, which is a bridge's choice, not a rule.
func squatRows() []squatRow {
	built := func(c *Config) {
		*c = Rules5(*c)
		c.Grief, c.RunnerUp, c.LapseHandOn = true, true, true
	}
	squat := func(more func(*Config)) func(*Config) {
		return func(c *Config) {
			built(c)
			c.Squat = true
			if more != nil {
				more(c)
			}
		}
	}
	return []squatRow{
		{"rules 5", "takes value", func(c *Config) { *c = Rules5(*c) }},
		{"rules 5 as built", "releases what it wins at once", built},
		{"rules 5 as built", "holds what it wins until its lease lapses", squat(nil)},
		{"rules 5 as built", "renews what it wins and holds it two leases", squat(func(c *Config) { c.SquatHold = 2 * lease })},
		{"rules 5 as built", "renews what it wins and holds it four leases", squat(func(c *Config) { c.SquatHold = 4 * lease })},
		{"a drawn claim's first lease 10 minutes", "holds what it wins until its lease lapses",
			squat(func(c *Config) { c.FirstLease = 200 })},
		{"a drawn claim's first lease 5 minutes", "holds what it wins until its lease lapses",
			squat(func(c *Config) { c.FirstLease = 100 })},
		{"a drawn claim's first lease 10 minutes", "renews what it wins once and holds it a lease",
			squat(func(c *Config) { c.FirstLease, c.SquatHold = 200, lease })},
		{"a lease's cooldown for a drawn claim given up", "holds what it wins until its lease lapses",
			squat(func(c *Config) { c.Cooldown = lease })},
		{"three leases' cooldown for a drawn claim given up", "holds what it wins until its lease lapses",
			squat(func(c *Config) { c.Cooldown = 3 * lease })},
		{"three leases' cooldown for a drawn claim given up", "renews what it wins and holds it two leases",
			squat(func(c *Config) { c.Cooldown, c.SquatHold = 3*lease, 2*lease })},
		{"three leases' cooldown for a drawn claim given up", "releases what it wins at once", func(c *Config) {
			built(c)
			c.Cooldown = 3 * lease
		}},
		{"rules 5 as built, runners-up work until the winner renews", "takes value", func(c *Config) {
			*c = Rules5(*c)
			c.RunnerUp, c.LapseHandOn, c.RunnersWork = true, true, true
		}},
		{"rules 5 as built, runners-up work until the winner renews", "holds what it wins until its lease lapses",
			squat(func(c *Config) { c.RunnersWork = true })},
		{"rules 5 as built, runners-up work until the winner renews", "renews what it wins once and holds it a lease",
			squat(func(c *Config) { c.RunnersWork, c.SquatHold = true, lease })},
		{"first lease 10 minutes, runners-up work until the winner renews", "takes value", func(c *Config) {
			*c = Rules5(*c)
			c.RunnerUp, c.LapseHandOn, c.RunnersWork, c.FirstLease = true, true, true, 200
		}},
		{"first lease 10 minutes, runners-up work until the winner renews", "holds what it wins until its lease lapses",
			squat(func(c *Config) { c.RunnersWork, c.FirstLease = true, 200 })},
		{"first lease 10 minutes, runners-up work until the winner renews", "renews what it wins once and holds it a lease",
			squat(func(c *Config) { c.RunnersWork, c.FirstLease, c.SquatHold = true, 200, lease })},
	}
}

// meanCI is the mean of xs and the half-width of its 95% confidence interval.
func meanCI(xs []float64) (float64, float64) {
	var sum, sq float64
	for _, x := range xs {
		sum += x
	}
	mean := sum / float64(len(xs))
	for _, x := range xs {
		sq += (x - mean) * (x - mean)
	}
	if len(xs) < 2 {
		return mean, 0
	}
	return mean, 1.96 * math.Sqrt(sq/float64(len(xs)-1)/float64(len(xs)))
}

// pooledCI pools n runs of cfg, as Pool does, with 95% intervals for the mean makespan (hours) and the mean minutes lost
// per task of a run.
func pooledCI(cfg Config, n int) (r Result, hours, hoursCI, lost, lostCI float64) {
	var hs, ls []float64
	for seed := 1; seed <= n; seed++ {
		cfg.Seed = uint64(seed)
		one := Run(cfg)
		r.Add(one)
		hs, ls = append(hs, one.Makespan*3/3600), append(ls, one.LostPerTask())
	}
	hours, hoursCI = meanCI(hs)
	lost, lostCI = meanCI(ls)
	return r, hours, hoursCI, lost, lostCI
}

// squatTable measures a ring that wins contests and holds what it wins, against the rules that could cut that short.
func squatTable(b *strings.Builder, seeds int) {
	header(b, "Table R7. A ring that holds what it wins (rules 5 with the runner-up rule, 60 tasks in six layers)",
		"tasks", "rules", "ring", "held / task it holds (leases)", "ring's leases held / 100 tasks", "griefed / 100",
		"makespan (h)", "ring's share: high-value / all", "contests / 100", "minutes lost / task")
	type cell struct {
		r                        Result
		hours, hCI, lost, lostCI float64
	}
	bases := []struct {
		name string
		cfg  Config
	}{{"planned", planned()}, {"arriving", arriving()}}
	rows := squatRows()
	out := make([][]cell, len(bases))
	var wg sync.WaitGroup
	sem := make(chan struct{}, runtime.GOMAXPROCS(0))
	for i, base := range bases {
		out[i] = make([]cell, len(rows))
		for j, v := range rows {
			wg.Add(1)
			go func() {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				cfg := base.cfg
				v.set(&cfg)
				var c cell
				c.r, c.hours, c.hCI, c.lost, c.lostCI = pooledCI(cfg, seeds)
				out[i][j] = c
			}()
		}
	}
	wg.Wait()
	for i, base := range bases {
		for j, v := range rows {
			c := out[i][j]
			held := "–"
			if c.r.Held > 0 {
				held = fmt.Sprintf("%.2f", Rate(c.r.Held, float64(c.r.Griefed))/lease)
			}
			row(b, base.name, v.rules, v.ring, held, fmt.Sprintf("%.1f", 100*Rate(c.r.Held/lease, float64(c.r.Accepted))),
				fmt.Sprintf("%.1f", 100*Rate(float64(c.r.Griefed), float64(c.r.Accepted))),
				fmt.Sprintf("%.1f ± %.1f", c.hours, c.hCI), pct(c.r.RingShare())+" / "+pct(c.r.RingAllShare()),
				fmt.Sprintf("%.1f", c.r.ContestsPer100()), fmt.Sprintf("%.1f ± %.1f", c.lost, c.lostCI))
		}
	}
}

// TestSquatTable prints Table R7; OAS_SIM_TABLES=n pools n runs for each row.
func TestSquatTable(t *testing.T) {
	seeds, _ := strconv.Atoi(os.Getenv("OAS_SIM_TABLES"))
	if seeds <= 0 {
		t.Skip("set OAS_SIM_TABLES to the runs per row to print Table R7")
	}
	var b strings.Builder
	squatTable(&b, seeds)
	t.Log(b.String())
}
