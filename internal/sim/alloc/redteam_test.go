package alloc

import (
	"fmt"
	"os"
	"strconv"
	"strings"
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
