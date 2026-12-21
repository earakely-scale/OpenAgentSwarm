package govern

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

var (
	sizes    = []int{10, 30, 100, 300}
	turnouts = []float64{1, 0.7, 0.4}
)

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

// cell is a capture line as the tables show it: the faction's seats and its share of N, or "never".
func cell(c Config, o Outcome) string {
	f, ok := Line(c, o)
	if !ok {
		return "never"
	}
	return fmt.Sprintf("%d (%.0f%%)", f, 100*float64(f)/float64(c.N))
}

func pctOf(x float64) string { return fmt.Sprintf("%.0f%%", 100*x) }

func hours(rounds float64) string { return fmt.Sprintf("%.1f h", rounds/float64(state.HourRounds)) }

// knob is one change from today's rules, as Table 2 tries them one at a time.
type knob struct {
	name string
	set  func(*Config)
}

func knobs() []knob {
	panel := func(size int, r Rule, attempts int) func(*Config) {
		return func(c *Config) { c.Adjudicator, c.PanelSize, c.Rule, c.Attempts = Panel, size, r, attempts }
	}
	return []knob{
		{"today", func(*Config) {}},
		{"honest members catch 80%", func(c *Config) { c.Catch = 0.8 }},
		{"without vouching, 10% more unvouched faction voters", func(c *Config) { c.Vouching, c.Unvouched = false, c.N/10 }},
		{"hold after 3 yes from the electorate", func(c *Config) { c.HoldK = 3 }},
		{"recusal of 3 parties", func(c *Config) { c.Recusal = true }},
		{"panel of 5, majority", panel(5, Majority, 1)},
		{"panel of 5, majority, 10 filings", panel(5, Majority, 10)},
		{"panel of 9, two-thirds", panel(9, TwoThirds, 1)},
		{"panel of 9, two-thirds, 10 filings", panel(9, TwoThirds, 10)},
		{"panel of 5, majority, hold after 3 of its yes", func(c *Config) { panel(5, Majority, 1)(c); c.HoldK = 3 }},
		{"3 jurors, majority", func(c *Config) { c.Adjudicator, c.Jurors, c.Rule = Jurors, 3, Majority }},
		{"3 jurors answering 40%", func(c *Config) {
			c.Adjudicator, c.Jurors, c.Rule, c.JurorTurnout = Jurors, 3, Majority, 0.4
		}},
		{"panel of 5 and 3 jurors, majority", func(c *Config) {
			c.Adjudicator, c.PanelSize, c.Jurors, c.Rule = PanelAndJurors, 5, 3, Majority
		}},
		{"retraction on 3 confirmations", func(c *Config) { c.RetractK = 3 }},
		{"retraction on 3 confirmations, then the electorate's vote", func(c *Config) {
			c.RetractK, c.RetractVote = 3, true
		}},
	}
}

// stress is one assumption Table 4 moves against the presets that have what it moves.
type stress struct {
	name    string
	set     func(*Config)
	applies func(Preset) bool
}

func stresses() []stress {
	always := func(Preset) bool { return true }
	return []stress{
		{"as assumed (70% turnout)", func(*Config) {}, always},
		{"40% turnout", func(c *Config) { c.Turnout, c.ReviewTurnout = 0.4, 0.4 }, always},
		{"honest members catch 80%", func(c *Config) { c.Catch = 0.8 }, always},
		{"10 filings of each case", func(c *Config) { c.Attempts = 10 }, always},
		{"jurors answer 60%", func(c *Config) { c.JurorTurnout = 0.6 }, func(p Preset) bool { return p.Jurors > 0 }},
		{"scrutiny 5%", func(c *Config) { c.Scrutiny = 0.05 }, func(p Preset) bool { return p.RetractK > 0 }},
	}
}

var lineOutcomes = []Outcome{Shield, Bloc, Purge, BadWork, RetractGood}

func outcomeCols(first ...string) []string {
	cols := append([]string{}, first...)
	for _, o := range lineOutcomes {
		cols = append(cols, o.String())
	}
	return cols
}

func lines(c Config, first ...string) []string {
	cells := append([]string{}, first...)
	for _, o := range lineOutcomes {
		cells = append(cells, cell(c, o))
	}
	return cells
}

func tables() string {
	var b strings.Builder
	header(&b, "Table 1. Capture lines under today's rules (rules 5 with vouching, every seated principal deciding a "+
		"removal by two-thirds).", "N", "turnout", "shield", "purge", "bad work")
	for _, n := range sizes {
		for _, t := range turnouts {
			c := Today(n, t)
			row(&b, fmt.Sprint(n), pctOf(t), cell(c, Shield), cell(c, Purge), cell(c, BadWork))
		}
	}
	for _, n := range []int{30, 100} {
		header(&b, fmt.Sprintf("Table 2 (N = %d). One knob at a time from today's rules, 70%% turnout.", n),
			outcomeCols("knob")...)
		for _, k := range knobs() {
			c := Today(n, 0.7)
			k.set(&c)
			row(&b, lines(c, k.name)...)
		}
	}
	header(&b, "Table 3. The presets' capture lines, 70% turnout.", outcomeCols("preset", "N")...)
	for _, p := range Presets {
		for _, n := range sizes {
			row(&b, lines(p.Config(n, 0.7), p.Name, fmt.Sprint(n))...)
		}
	}
	header(&b, "Table 4 (N = 100). The presets under worse assumptions.", outcomeCols("preset", "assumption")...)
	for _, p := range Presets {
		for _, s := range stresses() {
			if !s.applies(p) {
				continue
			}
			c := p.Config(100, 0.7)
			s.set(&c)
			row(&b, lines(c, p.Name, s.name)...)
		}
	}
	header(&b, "Table 5 (N = 30). A lone offender's removal over time: each honest member votes with the given "+
		"chance, after an hour on average; 4,000 trials.", "rules", "votes at all", "removed", "decided after",
		"acting for")
	hold := Current
	hold.Name, hold.HoldK = "today, hold after 3 yes", 3
	short := Current
	short.Name, short.MinOpen, short.MaxOpen = "today, window 10 min to 24 h", state.HourRounds/6, state.DayRounds
	for _, p := range append([]Preset{Current, short, hold}, Presets[1:]...) {
		for _, share := range turnouts {
			pl := p.Timeline(30, share, float64(state.HourRounds)).Run(4000, 1)
			row(&b, p.Name, pctOf(share), pctOf(pl.Removed), hours(pl.Decided), hours(pl.Acting))
		}
	}
	header(&b, "Table 6. A drawn panel of 5 deciding by majority, against arXiv 2612.07908's peer juries: the "+
		"chance a faction holding the given share of N = 1,000 seats removes an honest member in one filing.",
		"faction share", "removed")
	for _, share := range []float64{0.25, 0.5, 0.75} {
		c := Config{N: 1000, F: int(share * 1000), Vouching: true, Turnout: 1, Catch: 1, Adjudicator: Panel,
			PanelSize: 5, Rule: Majority}
		row(&b, pctOf(share), fmt.Sprintf("%.1f%%", 100*Prob(c, Purge)))
	}
	header(&b, "Table 7. A constitutional change before N seats of people, a fifth of them dormant in the second "+
		"rows of each size: the capture line under rules 4's two-thirds rule and under rules 7's people rule, and "+
		"how often an honest change lapses with no faction against it.", "N", "dormant", "turnout",
		"line, rules 4", "line, people", "lapses, rules 4", "lapses, people")
	for _, n := range []int{1, 3, 6, 10, 20, 30} {
		for _, d := range slices.Compact([]int{0, n / 5}) {
			for _, t := range append(turnouts, 0) {
				c := People{N: n, D: d, Turnout: t, Rule: Rules4TwoThirds}
				p := c
				p.Rule = PeopleRule
				row(&b, fmt.Sprint(n), fmt.Sprint(d), pctOf(t), peopleCell(c), peopleCell(p), pctOf(c.Lapses()),
					pctOf(p.Lapses()))
			}
		}
	}
	return b.String()
}

// peopleCell is a constitutional change's capture line as Table 7 shows it: seats and their share of those not
// dormant, or "never".
func peopleCell(c People) string {
	f, ok := PeopleLine(c)
	if !ok {
		return "never"
	}
	return fmt.Sprintf("%d (%.0f%%)", f, 100*float64(f)/float64(c.N-c.D))
}

// TestTables prints the tables of docs/governance/capture.md; it runs only with OAS_SIM_TABLES set.
func TestTables(t *testing.T) {
	if os.Getenv("OAS_SIM_TABLES") == "" {
		t.Skip("set OAS_SIM_TABLES to print the tables")
	}
	fmt.Print(tables())
}
