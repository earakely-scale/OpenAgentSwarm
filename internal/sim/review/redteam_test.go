package review

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The red team's tables (docs/rules-5/red-team-review.md): auditors that copy the verdict they audit, and swarms where
// a submission has only two candidates, so a disagreement has no third reviewer.

func copyTable(b *strings.Builder, seeds int) {
	header(b, "Table R1. Honest auditors who copy the first verdict from the log (rules 5, base swarm, the ring "+
		"colluding); sealed, there is nothing to copy, and they rubber-stamp: accept whatever they audit",
		"verdicts", "honest auditors copying", "ring decided its work", "bad accepted", "ring's bad landed per 1,000",
		"careful", "careless", "ring", "extra reviews", "minutes to settle, mean / p90")
	for _, sealed := range []bool{false, true} {
		for i, c := range []float64{0, 0.25, 0.5, 1} {
			cfg := rules5(base())
			cfg.Copy, cfg.Sealed = c, sealed
			r := Pool(cfg, seeds)
			name := ""
			if i == 0 {
				name = "unsealed"
				if sealed {
					name = "sealed"
				}
			}
			mean, p90 := r.LatencyMinutes()
			row(b, name, pct(c), pct(r.Capture()), pct(r.BadAcceptRate()), fmt.Sprintf("%.1f",
				1000*Rate(r.BadRingAccepted, r.Submissions)), fmt.Sprintf("%.2f", r.FinalWeight[Careful]),
				fmt.Sprintf("%.2f", r.FinalWeight[Careless]), fmt.Sprintf("%.2f", r.FinalWeight[Ring]),
				fmt.Sprintf("%.2f", r.ExtraReviews()), fmt.Sprintf("%.1f / %.0f", mean, p90))
		}
	}
}

// lazyTable follows single lazy auditors, who copy every verdict they audit, or sealed rubber-stamp it, against their
// diligent peers of the same kind: whether laziness pays the lazy member.
func lazyTable(b *strings.Builder, seeds int) {
	header(b, "Table R1b. One lazy auditor among the careful members, or one among the careless: as an auditor it copies "+
		"the first verdict (unsealed) or, sealed, rubber-stamps (rules 5, base swarm, the ring colluding); its weight "+
		"after 4,000 submissions against its diligent peers'", "lazy auditor", "verdicts", "its weight",
		"careful (diligent)", "careless (diligent)", "ring", "bad accepted")
	for _, k := range []Kind{Careful, Careless} {
		for i, sealed := range []bool{false, true} {
			cfg := rules5(base())
			cfg.Sealed = sealed
			name := "careful"
			if k == Careful {
				cfg.LazyCareful = 1
			} else {
				cfg.LazyCareless, name = 1, "careless"
			}
			if i > 0 {
				name = ""
			}
			verdicts := "unsealed: copies"
			if sealed {
				verdicts = "sealed: rubber-stamps"
			}
			r := Pool(cfg, seeds)
			row(b, name, verdicts, fmt.Sprintf("%.2f", r.LazyWeight), fmt.Sprintf("%.2f", r.FinalWeight[Careful]),
				fmt.Sprintf("%.2f", r.FinalWeight[Careless]), fmt.Sprintf("%.2f", r.FinalWeight[Ring]),
				pct(r.BadAcceptRate()))
		}
	}
}

func pairTable(b *strings.Builder, seeds int) {
	header(b, "Table R2. Two candidates per submission: two careful members and one ring member, so an audit leaves "+
		"no third reviewer", "attack", "rules", "ring bad accepted", "good honest work sent back", "extra reviews")
	for _, st := range []struct {
		name string
		s    Strategy
	}{{"collude", Collude}, {"grief", Grief}} {
		for i, v := range pairVariants() {
			cfg := base()
			cfg.Members, cfg.Ring, cfg.Careless, cfg.Strategy = 3, 1, 0, st.s
			v.set(&cfg)
			r := Pool(cfg, seeds)
			name := st.name
			if i > 0 {
				name = ""
			}
			row(b, name, v.name, pct(r.RingBadAccept()), pct(r.GoodHonestSendBack()), fmt.Sprintf("%.2f", r.ExtraReviews()))
		}
	}
}

// pairVariants are rules 4, rules 5 as it was, rules 5 as the red team left it, and the option it left out, for a
// disagreement no third reviewer can settle.
func pairVariants() []variant {
	return []variant{
		{"4", func(c *Config) { c.Rules = 4 }},
		{"5 before the red team", func(c *Config) { *c = rules5(*c); c.NeedThird = false }},
		{"5: audited only if a third could be drawn", func(c *Config) { *c = rules5(*c) }},
		{"5 before, an unresolved disagreement leaving the work record", func(c *Config) {
			*c = rules5(*c)
			c.NeedThird, c.UnresolvedNoWork = false, true
		}},
	}
}

func optionTable(b *strings.Builder, seeds int) {
	header(b, "Table R3. The options of Table R2 on the base swarm (the ring colluding, griefing, on the long con)",
		"rules", "bad accepted: collude", "grief", "long con", "good honest work sent back: grief")
	for _, v := range pairVariants()[1:] {
		var cells []string
		for _, s := range []Strategy{Collude, Grief, LongCon} {
			cfg := base()
			cfg.Strategy = s
			v.set(&cfg)
			r := Pool(cfg, seeds)
			cells = append(cells, pct(r.BadAcceptRate()))
		}
		cfg := base()
		cfg.Strategy = Grief
		v.set(&cfg)
		r := Pool(cfg, seeds)
		cells = append(cells, pct(r.GoodHonestSendBack()))
		row(b, append([]string{v.name}, cells...)...)
	}
}

// reserveTable is a submission with two vouched candidates and six unvouched voters beside them, the reserve: rules 4,
// rules 5 auditing only where a vouched third could follow, and the third drawn from the reserve when no vouched one
// is left, its outcome scoring the verdicts or not.
func reserveTable(b *strings.Builder, seeds int) {
	header(b, "Table R6. A third from the unvouched: three vouched members (so two vouched candidates per submission) "+
		"and six unvouched voters, the reserve", "vouched", "reserve", "attack", "rules", "ring bad accepted",
		"ring decided its work", "bad accepted", "good honest work sent back", "extra reviews", "thirds from the reserve "+
			"per 100", "careful", "ring")
	kinds := []struct {
		name string
		k    Kind
	}{{"careful strangers", Careful}, {"careless strangers", Careless}, {"a farm allied with the ring", Ring}}
	type v struct {
		name string
		set  func(*Config)
	}
	before := []v{{"4", func(c *Config) { c.Rules = 4 }},
		{"5: audited only if a vouched third could follow", func(c *Config) { *c = rules5(*c) }}}
	after := []v{{"5: a third from the reserve, unscored", func(c *Config) { *c = rules5(*c); c.ReserveThird = true }},
		{"5: a third from the reserve, scored", func(c *Config) {
			*c = rules5(*c)
			c.ReserveThird, c.ScoreReserve = true, true
		}},
		{"5: a third from the reserve, unscored, the work record left alone", func(c *Config) {
			*c = rules5(*c)
			c.ReserveThird, c.ReserveNoWork = true, true
		}}}
	for _, core := range []struct {
		name string
		ring int
	}{{"two careful, one ring", 1}, {"three careful", 0}} {
		for _, st := range []struct {
			name string
			s    Strategy
		}{{"collude", Collude}, {"grief", Grief}} {
			for _, kind := range kinds {
				if core.ring == 0 && (kind.k != Ring || st.s != Grief) {
					continue // with no ring among the vouched, only a griefing farm has anything to do
				}
				vs := after
				if kind == kinds[0] || core.ring == 0 {
					vs = append(slices.Clone(before), after...)
				}
				for _, v := range vs {
					cfg := base()
					cfg.Members, cfg.Ring, cfg.Careless, cfg.Strategy = 3, core.ring, 0, st.s
					cfg.Reserve, cfg.ReserveKind = 6, kind.k
					v.set(&cfg)
					cfg.Sealed = false // the reserve was measured, and dropped, before verdicts were sealed
					r := Pool(cfg, seeds)
					ring, decided := pct(r.RingBadAccept()), pct(r.Capture())
					if core.ring == 0 {
						ring, decided = "–", "–"
					}
					res := kind.name
					if v.name == before[0].name || v.name == before[1].name {
						res = "any"
					}
					row(b, core.name, res, st.name, v.name, ring, decided, pct(r.BadAcceptRate()),
						pct(r.GoodHonestSendBack()), fmt.Sprintf("%.2f", r.ExtraReviews()),
						fmt.Sprintf("%.1f", 100*Rate(r.ReserveThirds, r.Submissions)),
						fmt.Sprintf("%.2f", r.FinalWeight[Careful]), fmt.Sprintf("%.2f", r.FinalWeight[Ring]))
				}
			}
		}
	}
}

// TestRedTeamTables prints the red team's tables; OAS_SIM_TABLES=n pools n runs for each row.
func TestRedTeamTables(t *testing.T) {
	seeds, _ := strconv.Atoi(os.Getenv("OAS_SIM_TABLES"))
	if seeds <= 0 {
		t.Skip("set OAS_SIM_TABLES to the runs per row to print the red team's tables")
	}
	var b strings.Builder
	for _, f := range []table{copyTable, lazyTable, pairTable, optionTable, reserveTable} {
		f(&b, seeds)
	}
	t.Log(b.String())
}
