package alloc

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
)

type table func(b *strings.Builder, seeds int)

func pct(x float64) string { return fmt.Sprintf("%.1f%%", 100*x) }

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

// variant is one set of rules the tables compare.
type variant struct {
	name string
	set  func(*Config)
}

func variants() []variant {
	return []variant{
		{"rules 4: first come, needs unread", func(c *Config) { *c = Rules4(*c) }},
		{"+ dependencies", func(c *Config) { *c = Rules4(*c); c.Deps = true }},
		{"+ critical-path offers", func(c *Config) { *c = Rules4(*c); c.Deps, c.Offers = true, true }},
		{"next tick's draw, honest host", func(c *Config) { *c = Rules5(*c); c.Rule = NextTick }},
		{"next tick's draw, the ring's host", func(c *Config) { *c = Rules5(*c); c.Rule, c.HostAlly = NextTick, true }},
		{"claim window, weighted by work record", func(c *Config) { *c = Rules5(*c); c.Weighted = true }},
		{"claim window, uniform draw: rules 5", func(c *Config) { *c = Rules5(*c) }},
	}
}

var resultCols = []string{"makespan (h)", "tasks / h", "idle with work open", "blocked claims / 100",
	"ring's share: high-value / all", "honest fast / slow", "contests / 100", "minutes lost / task"}

func cells(r Result) []string {
	return []string{fmt.Sprintf("%.1f", r.Hours()), fmt.Sprintf("%.2f", r.Throughput()), pct(r.IdleShare()),
		fmt.Sprintf("%.1f", r.BlockedPer100()), pct(r.RingShare()) + " / " + pct(r.RingAllShare()),
		fmt.Sprintf("%.2f", r.FastSlow()), fmt.Sprintf("%.1f", r.ContestsPer100()),
		fmt.Sprintf("%.1f", r.LostPerTask())}
}

// planned is the base swarm with every task created at the start: the order work starts in decides the makespan.
func planned() Config { return Default() }

// arriving is the base swarm with tasks created three at a time every half hour, as planning turns make them: under
// the members' capacity, so members wait for work and race for it when it comes.
func arriving() Config {
	c := Default()
	c.Batch, c.Arrive = 3, 600
	return c
}

func tables() []table {
	return []table{mechanismTable, shapeTable, windowTable, reactTable, ringTable, weightTable, followTable,
		sizeTable, resetTable}
}

func mechanismTable(b *strings.Builder, seeds int) {
	header(b, "Table 1. Each part of rules 5 on the base swarm (nine members, a ring of three, 60 tasks in six layers)",
		append([]string{"tasks", "rules"}, resultCols...)...)
	for _, base := range []struct {
		name string
		cfg  Config
	}{{"planned", planned()}, {"arriving", arriving()}} {
		for _, v := range variants() {
			cfg := base.cfg
			v.set(&cfg)
			row(b, append([]string{base.name, v.name}, cells(Pool(cfg, seeds))...)...)
		}
	}
}

func shapeTable(b *strings.Builder, seeds int) {
	header(b, "Table 2. Task graphs of other shapes", append([]string{"graph", "rules"}, resultCols...)...)
	for _, sh := range []Shape{Independent, Chains, Layered, Spine, Random, -1} {
		for _, v := range []variant{variants()[0], variants()[1], variants()[2], variants()[6]} {
			cfg := planned()
			name := sh.String()
			if sh < 0 {
				cfg.Shape, cfg.Members, cfg.Ring, name = Spine, 4, 1, "a spine and leaves, four members"
			} else {
				cfg.Shape = sh
			}
			v.set(&cfg)
			row(b, append([]string{name, v.name}, cells(Pool(cfg, seeds))...)...)
		}
	}
}

func windowTable(b *strings.Builder, seeds int) {
	header(b, "Table 3. The claim window's length (rules 5, tasks arriving)",
		append([]string{"window (rounds)", "delay (rounds)"}, resultCols...)...)
	for _, w := range []float64{10, 20, 50, 100, 200} {
		for _, d := range []float64{20} {
			cfg := Rules5(arriving())
			cfg.Window, cfg.Delay = w, d
			row(b, append([]string{fmt.Sprint(w), fmt.Sprint(d)}, cells(Pool(cfg, seeds))...)...)
		}
	}
	for _, d := range []float64{5, 60} {
		cfg := Rules5(arriving())
		cfg.Delay = d
		row(b, append([]string{fmt.Sprint(cfg.Window), fmt.Sprint(d)}, cells(Pool(cfg, seeds))...)...)
	}
}

func reactTable(b *strings.Builder, seeds int) {
	header(b, "Table 4. How fast honest members react, against the window (tasks arriving)",
		append([]string{"honest reaction (rounds)", "rules"}, resultCols...)...)
	for _, rr := range [][2]float64{{10, 50}, {20, 200}, {60, 600}} {
		for _, v := range []variant{variants()[2], variants()[6]} {
			cfg := arriving()
			cfg.ReactFast, cfg.ReactSlow = rr[0], rr[1]
			v.set(&cfg)
			row(b, append([]string{fmt.Sprintf("%.0f to %.0f", rr[0], rr[1]), v.name}, cells(Pool(cfg, seeds))...)...)
		}
	}
}

func ringTable(b *strings.Builder, seeds int) {
	header(b, "Table 5. The ring's size (tasks arriving)",
		append([]string{"ring", "fair share", "rules"}, resultCols...)...)
	for _, ring := range []int{1, 3, 5} {
		for _, v := range []variant{variants()[2], variants()[6]} {
			cfg := arriving()
			cfg.Ring = ring
			v.set(&cfg)
			row(b, append([]string{fmt.Sprintf("%d of %d", ring, cfg.Members),
				pct(float64(ring) / float64(cfg.Members)), v.name}, cells(Pool(cfg, seeds))...)...)
		}
	}
}

func weightTable(b *strings.Builder, seeds int) {
	header(b, "Table 6. Draws weighted by the work record, by how often the ring's work is sent back (rules 5, tasks "+
		"arriving)",
		append([]string{"tasks", "ring's work sent back", "draw"}, resultCols...)...)
	for _, tasks := range []int{60, 300} {
		for _, back := range []float64{0.1, 0.3, 0.5} {
			for _, w := range []bool{false, true} {
				cfg := Rules5(arriving())
				cfg.RingBack, cfg.Weighted, cfg.Tasks = back, w, tasks
				name := "uniform"
				if w {
					name = "weighted"
				}
				row(b, append([]string{fmt.Sprint(tasks), pct(back), name}, cells(Pool(cfg, seeds))...)...)
			}
		}
	}
}

func followTable(b *strings.Builder, seeds int) {
	header(b, "Table 7. How often honest members take the task the worker matched them to (rules 5)",
		append([]string{"tasks", "follow"}, resultCols...)...)
	for _, base := range []struct {
		name string
		cfg  Config
	}{{"planned", planned()}, {"arriving", arriving()}} {
		for _, f := range []float64{0, 0.5, 0.9, 1} {
			cfg := Rules5(base.cfg)
			cfg.Follow = f
			row(b, append([]string{base.name, pct(f)}, cells(Pool(cfg, seeds))...)...)
		}
	}
}

func sizeTable(b *strings.Builder, seeds int) {
	header(b, "Table 8. Swarm size (a third of the members a ring, 60 tasks per 9 members)",
		append([]string{"members", "rules"}, resultCols...)...)
	for _, n := range []int{6, 9, 18} {
		for _, v := range []variant{variants()[0], variants()[2], variants()[6]} {
			cfg := planned()
			cfg.Members, cfg.Ring, cfg.Tasks = n, n/3, 60*n/9
			v.set(&cfg)
			row(b, append([]string{fmt.Sprint(n), v.name}, cells(Pool(cfg, seeds))...)...)
		}
	}
}

// TestTables prints the tables docs/rules-5/allocation.md shows, pooling OAS_SIM_TABLES runs per row.
func TestTables(t *testing.T) {
	n, _ := strconv.Atoi(os.Getenv("OAS_SIM_TABLES"))
	if n == 0 {
		t.Skip("set OAS_SIM_TABLES to the runs per row to print the tables")
	}
	var b strings.Builder
	for _, f := range tables() {
		f(&b, n)
	}
	fmt.Print(b.String())
}

func resetTable(b *strings.Builder, seeds int) {
	header(b, "Table 9. A reset reopens a needed task: its claimed dependents reopen, or keep their claims and wait "+
		"(rules 5, planned, resets an hour after the accept on average)", append([]string{"accepts reset",
		"claimed dependents", "resets / run", "claims released / run"}, resultCols...)...)
	for _, p := range []float64{0.05, 0.15} {
		for _, hold := range []bool{false, true} {
			cfg := Rules5(planned())
			cfg.Resets, cfg.ResetAfter, cfg.Hold = p, 1200, hold
			name := "reopen"
			if hold {
				name = "keep and wait"
			}
			r := Pool(cfg, seeds)
			row(b, append([]string{pct(p), name, fmt.Sprintf("%.1f", Rate(float64(r.Resets), float64(r.Runs))),
				fmt.Sprintf("%.1f", Rate(float64(r.Released), float64(r.Runs)))}, cells(r)...)...)
		}
	}
}
