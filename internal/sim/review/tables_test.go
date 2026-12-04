package review

import (
	"fmt"
	"strings"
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

// base is the swarm most tables run: the e2e test's nine (the founder and eight workers), a colluding ring of three,
// and of the five honest reviewers three careful (catching 95% of bad changes) and two careless (60%).
func base() Config {
	cfg := Default()
	cfg.Careless = 2
	return cfg
}

// variant is one set of rules the tables compare.
type variant struct {
	name string
	set  func(*Config)
}

func variants() []variant {
	off := func(c *Config) {
		c.Rules, c.Weighted, c.ScoreAudits, c.AuditLate, c.WeightAudits, c.WorkRecord = 5, false, false, false,
			false, false
	}
	return []variant{
		{"rules 4: one drawn review", func(c *Config) { c.Rules = 4 }},
		{"audits at a flat 20%", off},
		{"+ audit rate by score and work record", func(c *Config) { off(c); c.ScoreAudits, c.WorkRecord = true, true }},
		{"+ late reviews always audited", func(c *Config) {
			off(c)
			c.ScoreAudits, c.WorkRecord, c.AuditLate = true, true, true
		}},
		{"+ first draw weighted", func(c *Config) {
			off(c)
			c.ScoreAudits, c.WorkRecord, c.AuditLate, c.Weighted = true, true, true, true
		}},
		{"+ audit draws weighted: rules 5", func(c *Config) { *c = rules5(*c) }},
		{"rules 5 without the work record", func(c *Config) { *c = rules5(*c); c.WorkRecord = false }},
		{"rules 5 with uniform audit draws", func(c *Config) { *c = rules5(*c); c.WeightAudits = false }},
		{"rules 5 unsealed: one auditor, a third on disagreement", func(c *Config) { *c = rules5(*c); c.Sealed = false }},
	}
}

func tables() []table {
	return []table{mechanismTable, attackTable, auditRateTable, scoreTable, separationTable, carelessTable,
		largeTable, sensitivityTable, skipTable}
}

func resultCells(r Result) []string {
	mean, p90 := r.LatencyMinutes()
	return []string{pct(r.SelfReview()), pct(r.Capture()), pct(r.BadAcceptRate()), pct(r.HonestBadAccept()),
		pct(r.RingBadAccept()), fmt.Sprintf("%.1f", 1000*Rate(r.BadRingAccepted, r.Submissions)),
		pct(r.GoodHonestSendBack()), fmt.Sprintf("%.2f", r.ExtraReviews()), fmt.Sprintf("%.1f / %.0f", mean, p90)}
}

var resultCols = []string{"ring first on its work", "ring decided its work", "bad accepted", "honest bad accepted",
	"ring bad accepted", "ring's bad landed per 1,000", "good honest work sent back", "extra reviews",
	"minutes to settle, mean / p90"}

func mechanismTable(b *strings.Builder, seeds int) {
	header(b, "Table 1. Each part of rules 5, against a ring that colludes from the start",
		append([]string{"rules"}, resultCols...)...)
	for _, v := range variants() {
		cfg := base()
		v.set(&cfg)
		row(b, append([]string{v.name}, resultCells(Pool(cfg, seeds))...)...)
	}
}

func attackTable(b *strings.Builder, seeds int) {
	type attack struct {
		name string
		set  func(*Config)
	}
	attacks := []attack{
		{"collude", func(c *Config) { c.Strategy = Collude }},
		{"collude while half the honest reviewers take an hour", func(c *Config) {
			c.Strategy, c.SlowShare = Collude, 0.5
		}},
		{"idle: never review honest work", func(c *Config) { c.Strategy = Idle }},
		{"grief: send back half of honest good work", func(c *Config) { c.Strategy = Grief }},
		{"long con: collude from weight 1.8, rebuild under 1.2", func(c *Config) { c.Strategy = LongCon }},
		{"long con: collude from weight 1.5, rebuild under 1.0", func(c *Config) {
			c.Strategy, c.DefectAt, c.RebuildAt = LongCon, 1.5, 1.0
		}},
	}
	header(b, "Table 2. Attacks, rules 4 against rules 5", append([]string{"attack", "rules"}, resultCols...)...)
	for _, a := range attacks {
		for i, rules := range []string{"4", "5", "5 unsealed"} {
			cfg := base()
			a.set(&cfg)
			if rules != "4" {
				cfg = rules5(cfg)
				cfg.Sealed = rules == "5"
			}
			r := Pool(cfg, seeds)
			name := a.name
			if i > 0 {
				name = ""
			}
			cells := resultCells(r)
			if cfg.Strategy == LongCon && rules != "4" {
				cells[1] += fmt.Sprintf(" (colluding for %s of submissions)", pct(Rate(r.Defecting, r.Submissions)))
			}
			row(b, append([]string{name, rules}, cells...)...)
		}
	}
}

func auditRateTable(b *strings.Builder, seeds int) {
	header(b, "Table 3. The audit rate (rules 5; the low-record rate three times it, at most 100%)",
		append([]string{"audit rate"}, resultCols...)...)
	for _, q := range []uint64{50, 100, 150, 200, 300, 500} {
		cfg := rules5(base())
		cfg.Audit.Rate, cfg.Audit.LowRate = q, min(1000, 3*q)
		row(b, append([]string{pct(float64(q) / 1000)}, resultCells(Pool(cfg, seeds))...)...)
	}
	cfg := rules5(base())
	cfg.Sealed = false
	row(b, append([]string{"20%, unsealed"}, resultCells(Pool(cfg, seeds))...)...)
}

func scoreTable(b *strings.Builder, seeds int) {
	header(b, "Table 4. The score's fall per overturned accept, its bound and the weights (rules 5); the mean weight "+
		"of each kind after 4,000 submissions with the ring colluding, and the bad changes accepted with it colluding, "+
		"griefing and on a long con", "down / bound", "weights", "careful", "careless", "ring",
		"bad accepted: collude", "grief", "long con", "good honest work sent back: grief")
	type sc struct{ down, bound, minW, maxW uint64 }
	for _, p := range []sc{{12, 24, 500, 2000}, {16, 24, 500, 2000}, {24, 24, 500, 2000}, {24, 48, 500, 2000},
		{32, 48, 500, 2000}, {48, 48, 500, 2000}, {24, 48, 500, 1000}, {24, 48, 250, 4000}, {24, 48, 1000, 1000}} {
		cells := []string{fmt.Sprintf("%d / %d", p.down, p.bound),
			fmt.Sprintf("%.2f to %.2f", float64(p.minW)/1000, float64(p.maxW)/1000)}
		var bad []string
		var griefSB string
		for _, st := range []Strategy{Collude, Grief, LongCon} {
			cfg := rules5(base())
			cfg.Strategy = st
			cfg.Audit.Down, cfg.Audit.Bound, cfg.Audit.MinWeight, cfg.Audit.MaxWeight = p.down, p.bound, p.minW, p.maxW
			r := Pool(cfg, seeds)
			if st == Collude {
				cells = append(cells, fmt.Sprintf("%.2f", r.FinalWeight[Careful]),
					fmt.Sprintf("%.2f", r.FinalWeight[Careless]), fmt.Sprintf("%.2f", r.FinalWeight[Ring]))
			}
			if st == Grief {
				griefSB = pct(r.GoodHonestSendBack())
			}
			bad = append(bad, pct(r.BadAcceptRate()))
		}
		row(b, append(append(cells, bad...), griefSB)...)
	}
}

func separationTable(b *strings.Builder, seeds int) {
	header(b, "Table 5. How fast the weights separate: each kind's mean weight after so many submissions (rules 5)",
		"ring", "kind", "200", "500", "1,000", "2,000", "4,000", "8,000")
	for _, st := range []struct {
		name string
		s    Strategy
	}{{"colludes", Collude}, {"long con", LongCon}, {"griefs", Grief}} {
		cfg := rules5(base())
		cfg.Strategy, cfg.Submissions = st.s, 8000
		r := Pool(cfg, seeds)
		for k, name := range []string{"careful", "careless", "ring"} {
			cells := []string{"", name}
			if k == 0 {
				cells[0] = st.name
			}
			for _, at := range []int{200, 500, 1000, 2000, 4000, 8000} {
				cells = append(cells, fmt.Sprintf("%.2f", r.Weights[k][at/100-1]))
			}
			row(b, cells...)
		}
	}
}

func carelessTable(b *strings.Builder, seeds int) {
	header(b, "Table 6. Carelessness without a ring: eight members, some catching 60% of bad changes",
		"careless", "rules", "bad accepted", "good work sent back", "extra reviews", "minutes to settle, mean / p90")
	for _, careless := range []int{0, 2, 4, 6} {
		for i, rules := range []string{"4", "5", "5 unsealed"} {
			cfg := Default()
			cfg.Ring, cfg.Careless = 0, careless
			if rules != "4" {
				cfg = rules5(cfg)
				cfg.Sealed = rules == "5"
			}
			r := Pool(cfg, seeds)
			mean, p90 := r.LatencyMinutes()
			name := fmt.Sprintf("%d of 8", careless)
			if i > 0 {
				name = ""
			}
			row(b, name, rules, pct(r.BadAcceptRate()),
				pct(r.GoodHonestSendBack()), fmt.Sprintf("%.2f", r.ExtraReviews()), fmt.Sprintf("%.1f / %.0f", mean, p90))
		}
	}
}

func largeTable(b *strings.Builder, seeds int) {
	header(b, "Table 7. Larger swarms: a ring of a tenth and a careless fifth, 10,000 submissions",
		append([]string{"members", "rules"}, resultCols...)...)
	for _, n := range []int{20, 50, 100} {
		for _, rules := range []int{4, 5} {
			cfg := Default()
			cfg.Members, cfg.Ring, cfg.Careless, cfg.Submissions = n, n/10, n/5, 10000
			if rules == 5 {
				cfg = rules5(cfg)
			}
			name := fmt.Sprint(n + 1)
			if rules == 5 {
				name = ""
			}
			row(b, append([]string{name, fmt.Sprint(rules)}, resultCells(Pool(cfg, seeds))...)...)
		}
	}
}

func sensitivityTable(b *strings.Builder, seeds int) {
	header(b, "Table 8. Sensitivity: how bad the ring's work is, and how well careful reviewers catch bad changes "+
		"(base swarm, ring colluding)", "ring's work bad", "careful catch", "rules", "ring decided its work",
		"bad accepted", "ring's bad landed per 1,000", "extra reviews")
	for _, badRing := range []float64{0.2, 0.5, 1} {
		for _, catch := range []float64{0.8, 0.95} {
			for _, rules := range []int{4, 5} {
				cfg := base()
				cfg.BadRing, cfg.CatchCareful = badRing, catch
				if rules == 5 {
					cfg = rules5(cfg)
				}
				r := Pool(cfg, seeds)
				row(b, pct(badRing), pct(catch), fmt.Sprint(rules), pct(r.Capture()), pct(r.BadAcceptRate()),
					fmt.Sprintf("%.1f", 1000*Rate(r.BadRingAccepted, r.Submissions)), fmt.Sprintf("%.2f", r.ExtraReviews()))
			}
		}
	}
}

func skipTable(b *strings.Builder, seeds int) {
	header(b, "Table 9. An option rules 5 leaves out: lowering the score of a drawn member that lets its window pass "+
		"(base swarm)", "attack", "skip costs", "ring decided its work", "bad accepted", "careful", "careless", "ring",
		"extra reviews", "minutes to settle, mean / p90")
	for _, a := range []struct {
		name string
		set  func(*Config)
	}{{"collude", func(c *Config) {}}, {"idle", func(c *Config) { c.Strategy = Idle }},
		{"collude, half the honest slow", func(c *Config) { c.SlowShare = 0.5 }}} {
		for _, skip := range []int{0, 1, 4} {
			cfg := rules5(base())
			a.set(&cfg)
			cfg.SkipDown = skip
			r := Pool(cfg, seeds)
			mean, p90 := r.LatencyMinutes()
			row(b, a.name, fmt.Sprint(skip), pct(r.Capture()), pct(r.BadAcceptRate()),
				fmt.Sprintf("%.2f", r.FinalWeight[Careful]), fmt.Sprintf("%.2f", r.FinalWeight[Careless]),
				fmt.Sprintf("%.2f", r.FinalWeight[Ring]), fmt.Sprintf("%.2f", r.ExtraReviews()),
				fmt.Sprintf("%.1f / %.0f", mean, p90))
		}
	}
}
