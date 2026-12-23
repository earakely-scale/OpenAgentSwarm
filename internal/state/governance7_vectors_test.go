package state

import (
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/person/persontest"
)

// Rules 7's policy object (governance7.go): the vectors here drive governance.set to each preset, each knob's range
// end and one past it, each combination, overrides, the base, policy.audit, and policy.set's refusals under rules 7.
// vectors45_test.go writes their logs to conformance/state7/governance/.

// The presets as rules 7's table writes them.
var (
	govSmallTrusted = Governance{Preset: "small-trusted", Adjudicator: "jurors", Jurors: 3, Rule: "majority",
		Window: Window{Min: 200, Max: 28800}, Hold: 1, Retract: Retract{K: 1, ConfirmRounds: 28800},
		Refile: &Refile{Max: 1, Rounds: 201600}}
	govOpenPublic = Governance{Preset: "open-public", Adjudicator: "jurors", Jurors: 5, Rule: "majority",
		Window: Window{Min: 1200, Max: 57600}, Hold: 2, Recusal: true, Retract: Retract{K: 2, ConfirmRounds: 57600},
		Refile: &Refile{Max: 1, Rounds: 201600}, Auditors: Auditors{Permille: 100, WindowRounds: 86400}}
	govResearch = Governance{Preset: "research", Adjudicator: "panel+jurors", Jurors: 3, Panel: 7, Rule: "two-thirds",
		Window: Window{Min: 200, Max: 28800}, Hold: 2, Recusal: true, Retract: Retract{K: 3, ConfirmRounds: 28800},
		Refile: &Refile{Max: 1, Rounds: 201600}, Auditors: Auditors{Permille: 200, WindowRounds: 28800}}
)

// gov is a governance.set value naming preset, with set's knobs when it has any.
func gov(preset string, set map[string]any) string {
	v := map[string]any{"preset": preset}
	if set != nil {
		v["set"] = set
	}
	return jsonOf(v)
}

// govWorld is a rules-7 swarm whose founder, m00 and m01 are bound, with each genesis edit applied.
func (c *vctx) govWorld(k func(string) persontest.Signer, mutate ...func(*Genesis)) *pw {
	c.t.Helper()
	w := c.peopleWorld("all", 2, mutate...)
	w.bindAll(k, w.by["m00"], w.by["m01"])
	return w
}

// govern passes a governance.set of value, opened by the founder, with every seat's signed yes.
func (w *pw) govern(value string) string {
	w.t.Helper()
	pid := w.openSigned(w.founder, "governance.set", value)
	w.castSigned(pid, "yes", w.voters(pid)...)
	w.tickTo(w.p(pid).MinRound)
	w.want(pid, "applied")
	return pid
}

// govOK and govRefused propose a governance.set of each value, signed by the founder's person: each opens, or each is
// refused with an error that holds want.
func (w *pw) govOK(values ...string) {
	w.t.Helper()
	for _, v := range values {
		if err := w.proposeSigned(w.founder, "governance.set", v); err != nil {
			w.t.Fatalf("governance.set %s: %v", v, err)
		}
	}
}

func (w *pw) govRefused(want string, values ...string) {
	w.t.Helper()
	for _, v := range values {
		if err := w.proposeSigned(w.founder, "governance.set", v); err == nil || !strings.Contains(err.Error(), want) {
			w.t.Fatalf("governance.set %s: %v, want an error with %q", v, err, want)
		}
	}
}

// wantGovernance fails unless policy.governance is want and policy.audit is audit. The governance's since, the entry
// its federation-floor knobs were set at, is the federation floor's vectors' (fedfloor7_vectors_test.go).
func (w *pw) wantGovernance(want *Governance, audit *AuditPolicy) {
	w.t.Helper()
	got := w.st.Policy.Governance
	if got != nil {
		g := *got
		g.Since = 0
		got = &g
	}
	if jsonOf(got) != jsonOf(want) {
		w.t.Fatalf("policy.governance %s, want %s", jsonOf(got), jsonOf(want))
	}
	if got := w.st.Policy.Audit; jsonOf(got) != jsonOf(audit) {
		w.t.Fatalf("policy.audit %s, want %s", jsonOf(got), jsonOf(audit))
	}
}

// with is g with its overrides and each edit.
func (g Governance) with(overrides []string, edit func(*Governance)) *Governance {
	g.Overrides = overrides
	if edit != nil {
		edit(&g)
	}
	return &g
}

func governanceVectors() []vector {
	k := func(name string) persontest.Signer { return personKey("g7 " + name) }
	return []vector{
		{"governance/each preset resolves to rules 7's table, and the base leaves no policy.governance", func(c *vctx) {
			w := c.govWorld(k)
			before := jsonOf(w.st.Policy)
			w.wantGovernance(nil, nil)
			w.govern(gov("small-trusted", nil))
			w.wantGovernance(&govSmallTrusted, nil)
			w.govern(gov("open-public", nil))
			w.wantGovernance(&govOpenPublic, nil)
			w.govern(gov("research", nil))
			w.wantGovernance(&govResearch, nil)
			w.govern(gov("base", nil))
			w.wantGovernance(nil, nil)
			if after := jsonOf(w.st.Policy); after != before {
				c.t.Fatalf("the policy back on the base: %s, before %s", after, before)
			}
		}},
		{"governance/knobs set otherwise are its overrides, in the table's order, and a knob set to its preset's " +
			"value isn't one", func(c *vctx) {
			w := c.govWorld(k)
			w.govern(gov("open-public", map[string]any{"recusal": false, "jurors": 7, "hold": 2,
				"window": Window{Min: 1200, Max: 57600}}))
			w.wantGovernance(govOpenPublic.with([]string{"jurors", "recusal"}, func(g *Governance) {
				g.Jurors, g.Recusal = 7, false
			}), nil)
			w.govern(gov("research", map[string]any{"adjudicator": "jurors", "panel": 0, "rule": "majority",
				"retract": Retract{}, "refile": map[string]any{}, "audit": map[string]any{"rate_permille": 300},
				"auditors": Auditors{}, "recusal": true}))
			w.wantGovernance(govResearch.with([]string{"adjudicator", "panel", "rule", "retract", "refile", "audit",
				"auditors"}, func(g *Governance) {
				g.Adjudicator, g.Panel, g.Rule, g.Retract, g.Refile, g.Auditors = "jurors", 0, "majority", Retract{},
					nil, Auditors{}
			}), &AuditPolicy{Rate: 300})
		}},
		{"governance/the base takes the swarm's own window and audit policy, and is stored once a knob is set " +
			"otherwise or paths are protected", func(c *vctx) {
			win := Window{Min: c.r(3 * HourRounds), Max: c.r(30 * HourRounds)}
			w := c.govWorld(k, func(g *Genesis) {
				ws := maps.Clone(g.Policy.Windows)
				if ws == nil {
					ws = map[string]Window{}
				}
				ws["member.remove"] = win
				g.Policy.Windows, g.Policy.Audit = ws, &AuditPolicy{Rate: 300}
			})
			audit := &AuditPolicy{Rate: 300}
			base := Governance{Preset: "base", Adjudicator: "electorate", Rule: "two-thirds", Window: win}
			w.govern(gov("base", map[string]any{"recusal": true}))
			w.wantGovernance(base.with([]string{"recusal"}, func(g *Governance) { g.Recusal = true }), audit)
			w.govern(gov("base", map[string]any{"protected": map[string][]string{"main": {"scripts/**"}}}))
			w.wantGovernance(base.with(nil, func(g *Governance) {
				g.Protected = map[string][]string{"main": {"scripts/**"}}
			}), audit)
			w.govern(gov("base", map[string]any{"window": win, "audit": audit, "protected": map[string]any{}}))
			w.wantGovernance(nil, audit)
			w.govern(gov("base", map[string]any{"window": Window{Min: 1, Max: 576000}}))
			w.wantGovernance(base.with([]string{"window"}, func(g *Governance) { g.Window = Window{Min: 1, Max: 576000} }),
				audit)
			if got := w.st.window("member.remove"); got != win {
				c.t.Fatalf("member.remove's window %+v, want %+v: the knob is stored, not used yet", got, win)
			}
		}},
		{"governance/a preset sets rules 5's default audit policy, set.audit sets it ({} the defaults), and the base " +
			"keeps it", func(c *vctx) {
			w := c.govWorld(k, func(g *Genesis) { g.Policy.Audit = &AuditPolicy{Rate: 300} })
			w.govern(gov("base", nil))
			w.wantGovernance(nil, &AuditPolicy{Rate: 300})
			w.govern(gov("open-public", nil))
			w.wantGovernance(&govOpenPublic, nil)
			high := &AuditPolicy{Rate: 1000, LowRate: 700}
			w.govern(gov("open-public", map[string]any{"audit": high}))
			w.wantGovernance(govOpenPublic.with([]string{"audit"}, nil), high)
			w.govern(gov("base", nil))
			w.wantGovernance(nil, high)
			w.govern(gov("research", nil))
			w.wantGovernance(&govResearch, nil)
			w.govern(gov("small-trusted", map[string]any{"audit": high}))
			w.wantGovernance(govSmallTrusted.with([]string{"audit"}, nil), high)
			w.govern(gov("small-trusted", nil))
			w.wantGovernance(&govSmallTrusted, nil)
			w.govern(gov("base", map[string]any{"audit": high}))
			w.wantGovernance(&Governance{Preset: "base", Overrides: []string{"audit"}, Adjudicator: "electorate",
				Rule: "two-thirds", Window: w.st.window("member.remove")}, high)
			w.govern(gov("small-trusted", map[string]any{"audit": map[string]any{}}))
			w.wantGovernance(&govSmallTrusted, nil)
			w.govern(gov("small-trusted", map[string]any{"audit": AuditPolicy{Rate: DefaultAuditRate}}))
			w.wantGovernance(&govSmallTrusted, &AuditPolicy{Rate: DefaultAuditRate})
			w.govRefused("audit:", gov("research", map[string]any{"audit": AuditPolicy{Rate: 1001}}),
				gov("research", map[string]any{"audit": AuditPolicy{Down: 49}}))
		}},
		{"governance/a rejected or lapsed governance.set changes nothing", func(c *vctx) {
			w := c.govWorld(k)
			f, m0, m1 := w.founder, w.by["m00"], w.by["m01"]
			before := jsonOf(w.st.Policy)
			rej := w.openSigned(f, "governance.set", gov("research", nil))
			w.castSigned(rej, "yes", f)
			w.castSigned(rej, "no", m0, m1)
			w.tickTo(w.p(rej).MinRound)
			w.want(rej, "rejected")
			lapsed := w.openSigned(f, "governance.set", gov("open-public", nil))
			w.castSigned(lapsed, "yes", f)
			w.tickTo(w.p(lapsed).MaxRound)
			w.want(lapsed, "rejected")
			if after := jsonOf(w.st.Policy); after != before {
				c.t.Fatalf("the policy %s, before %s", after, before)
			}
		}},
		{"governance/each knob's range: its ends are taken and one past them refused", func(c *vctx) {
			w := c.govWorld(k)
			op := func(set map[string]any) string { return gov("open-public", set) }
			rs := func(set map[string]any) string { return gov("research", set) }
			w.govOK(op(map[string]any{"jurors": 3}), op(map[string]any{"jurors": 15}))
			w.govRefused("jurors is 0, or 3 to 15", op(map[string]any{"jurors": 2}), op(map[string]any{"jurors": 16}),
				op(map[string]any{"jurors": -1}))
			w.govOK(rs(map[string]any{"panel": 5}), rs(map[string]any{"panel": 15}))
			w.govRefused("panel is 0, or 5 to 15", rs(map[string]any{"panel": 4}), rs(map[string]any{"panel": 16}))
			w.govOK(op(map[string]any{"window": Window{Min: 1, Max: 1}}),
				op(map[string]any{"window": Window{Min: 1, Max: 576000}}),
				op(map[string]any{"window": Window{Min: 576000, Max: 576000}}))
			w.govRefused("window: 1 ≤ min ≤ max ≤ 576000", op(map[string]any{"window": Window{Min: 0, Max: 5}}),
				op(map[string]any{"window": Window{Min: 6, Max: 5}}),
				op(map[string]any{"window": Window{Min: 1, Max: 576001}}),
				op(map[string]any{"window": map[string]any{"max": 5}}))
			w.govOK(op(map[string]any{"hold": 0}), op(map[string]any{"hold": 5}))
			w.govRefused("hold is 0 to jurors, 5", op(map[string]any{"hold": 6}), op(map[string]any{"hold": -1}))
			w.govOK(op(map[string]any{"retract": Retract{K: 7, ConfirmRounds: 1200}}),
				op(map[string]any{"retract": Retract{K: 1, ConfirmRounds: 201600}}),
				op(map[string]any{"retract": Retract{}}))
			w.govRefused("retract: k 0", op(map[string]any{"retract": Retract{K: 8, ConfirmRounds: 1200}}),
				op(map[string]any{"retract": Retract{K: 1, ConfirmRounds: 1199}}),
				op(map[string]any{"retract": Retract{K: 1, ConfirmRounds: 201601}}),
				op(map[string]any{"retract": Retract{K: 0, ConfirmRounds: 1200}}),
				op(map[string]any{"retract": Retract{K: 1}}),
				op(map[string]any{"retract": Retract{K: -1, ConfirmRounds: 1200}}))
			w.govOK(op(map[string]any{"refile": Refile{Max: 0, Rounds: 28800}}),
				op(map[string]any{"refile": Refile{Max: 3, Rounds: 2016000}}),
				op(map[string]any{"refile": map[string]any{}}))
			w.govRefused("refile: max 0 to 3", op(map[string]any{"refile": Refile{Max: 4, Rounds: 28800}}),
				op(map[string]any{"refile": Refile{Max: 1, Rounds: 28799}}),
				op(map[string]any{"refile": Refile{Max: 1, Rounds: 2016001}}),
				op(map[string]any{"refile": Refile{Max: 1}}),
				op(map[string]any{"refile": Refile{Max: -1, Rounds: 28800}}))
			w.govOK(op(map[string]any{"auditors": Auditors{Permille: 1000, WindowRounds: 1200}}),
				op(map[string]any{"auditors": Auditors{Permille: 1, WindowRounds: 201600}}),
				op(map[string]any{"auditors": Auditors{}}))
			w.govRefused("auditors: permille 0", op(map[string]any{"auditors": Auditors{Permille: 1001, WindowRounds: 1200}}),
				op(map[string]any{"auditors": Auditors{Permille: 1, WindowRounds: 1199}}),
				op(map[string]any{"auditors": Auditors{Permille: 1, WindowRounds: 201601}}),
				op(map[string]any{"auditors": Auditors{WindowRounds: 1200}}),
				op(map[string]any{"auditors": Auditors{Permille: 5}}))
			w.govOK(op(map[string]any{"audit": AuditPolicy{Rate: 1000, LowRate: 1000}}),
				op(map[string]any{"rule": "two-thirds"}), op(map[string]any{"recusal": false}))
			w.govRefused("audit:", op(map[string]any{"audit": AuditPolicy{LowRate: 1001}}))
			w.govRefused(`rule "unanimous"`, op(map[string]any{"rule": "unanimous"}))
			w.govRefused(`adjudicator "court"`, op(map[string]any{"adjudicator": "court"}),
				gov("base", map[string]any{"adjudicator": "court"}))
			w.govRefused(`a governance.set value is {"preset", "set"}`, op(map[string]any{"recusal": "yes"}),
				op(map[string]any{"jurors": 3.5}), op(map[string]any{"window": Window{Min: 1, Max: 2}, "Window": nil}))
		}},
		{"governance/each combination broken is refused, and recusal goes with any adjudicator", func(c *vctx) {
			w := c.govWorld(k)
			panelAlone := map[string]any{"adjudicator": "panel", "jurors": 0, "hold": 0}
			with := func(m map[string]any, k string, v any) map[string]any {
				m = maps.Clone(m)
				m[k] = v
				return m
			}
			w.govRefused("hold is 0 unless jurors sit", gov("base", map[string]any{"hold": 1}),
				gov("research", map[string]any{"adjudicator": "panel", "jurors": 0}))
			w.govRefused("jurors needs jurors of at least 3", gov("small-trusted", map[string]any{"jurors": 0,
				"hold": 0}))
			w.govRefused("panel+jurors needs jurors of at least 3", gov("research", map[string]any{"jurors": 0,
				"hold": 0}))
			w.govRefused("electorate needs jurors 0", gov("base", map[string]any{"jurors": 3}))
			w.govRefused("panel needs jurors 0", gov("research", map[string]any{"adjudicator": "panel", "hold": 0}))
			w.govRefused("panel needs panel of at least 5", gov("research", with(panelAlone, "panel", 0)))
			w.govRefused("panel+jurors needs panel of at least 5", gov("research", map[string]any{"panel": 0}))
			w.govRefused("jurors needs panel 0", gov("open-public", map[string]any{"panel": 5}))
			w.govRefused("electorate needs panel 0", gov("base", map[string]any{"panel": 5}))
			w.govRefused("a panel deciding alone needs a refile with max at most 1",
				gov("research", with(panelAlone, "refile", Refile{Max: 2, Rounds: WeekRounds})),
				gov("research", with(panelAlone, "refile", map[string]any{})))
			w.govOK(gov("research", panelAlone), gov("research", with(panelAlone, "refile", Refile{Rounds: DayRounds})),
				gov("research", with(panelAlone, "recusal", false)), gov("base", map[string]any{"recusal": true}),
				gov("small-trusted", map[string]any{"recusal": true}),
				gov("research", map[string]any{"adjudicator": "jurors", "panel": 0}))
		}},
		{"governance/protected paths: by repository, 1 to 64 patterns of at most 200 bytes, as .oas/check.toml " +
			"takes them", func(c *vctx) {
			w := c.govWorld(k)
			paths := func(repo string, ps ...string) string {
				return gov("base", map[string]any{"protected": map[string][]string{repo: ps}})
			}
			var many []string
			for i := 0; i < 65; i++ {
				many = append(many, fmt.Sprintf("p%02d/**", i))
			}
			w.govOK(paths("main", many[:64]...), paths("main", strings.Repeat("a", 200)),
				paths("main", strings.Repeat("é", 100)), paths("no-such-repo", "scripts/*.sh", "lean-toolchain"),
				paths("main", "a?/[a-z]*/[^x]/**", `\*`, `[\]]a`, `[a\-b]`, "[^a-b]", ".oas/**"))
			w.govRefused("names 1 to 64 paths", paths("main", many...), paths("main"),
				gov("base", map[string]any{"protected": map[string]any{"main": nil}}))
			w.govRefused("a path is at most 200 bytes", paths("main", strings.Repeat("a", 201)),
				paths("main", strings.Repeat("é", 100)+"a"))
			w.govRefused("isn't a repository's name", paths("Main", "x"), paths("m", "x"), paths("-main", "x"),
				paths("main/sub", "x"))
			w.govRefused("give a path from the repository's root", paths("main", "/scripts"), paths("main", "scripts/"),
				paths("main", ""))
			w.govRefused("can't be empty, . or ..", paths("main", "a//b"), paths("main", "a/../b"), paths("main", "./a"))
			w.govRefused("syntax error in pattern", paths("main", "a["), paths("main", `a\`), paths("main", "[a-]"),
				paths("main", "b/[]"), paths("main", "[^]x"), paths("main", "[]a]"), paths("main", "[a-]]"),
				paths("main", "[a-b-c]"), paths("main", "[-a]"), paths("main", "*["), paths("main", "[a"),
				paths("main", "[^a"))
			// a lone surrogate reads as U+FFFD, as Go's encoding/json reads it
			w.govern(`{"preset":"base","set":{"protected":{"main":["[\ud800]x","y\udc00"]}}}`)
			w.wantGovernance(&Governance{Preset: "base", Adjudicator: "electorate", Rule: "two-thirds",
				Window: w.st.window("member.remove"), Protected: map[string][]string{"main": {"[\uFFFD]x", "y\uFFFD"}}},
				nil)
		}},
		{"governance/the value is read by exact names", func(c *vctx) {
			w := c.govWorld(k)
			w.govRefused("no preset", gov("open public", nil), gov("Open-Public", nil), gov("", nil), `{}`,
				`{"preset":null}`)
			w.govRefused(`a governance.set value is {"preset", "set"}`, `{"Preset":"base"}`, `{"preset":"base","extra":1}`,
				`{"preset":"base","set":{"jury":3}}`, `{"preset":"base","set":{"Jurors":0}}`, `"open-public"`,
				`{"preset":"base","set":[]}`, `{"preset":"base"} {}`, `{"preset":"base","preset":"base"}`,
				`{"preset":"base","set":{"retract":{"k":1,"rounds":1200}}}`)
			w.govOK(`{"preset":"base","set":null}`, `{"preset":"base","set":{"jurors":null}}`,
				` {"preset":"base"} `)
		}},
		{"governance/under rules 7 a policy.set refuses the audit policy and the case types' windows, which rules 6 " +
			"takes", func(c *vctx) {
			win := jsonOf(Window{Min: c.r(2 * HourRounds), Max: c.r(DayRounds)})
			w := c.govWorld(k)
			f := w.founder
			for _, tc := range []struct{ value, want string }{
				{`{"audit":{"rate_permille":300}}`, "only a governance.set sets the audit policy"},
				{`{"audit":{}}`, "only a governance.set sets the audit policy"},
				{`{"windows":{"member.remove":` + win + `}}`, "sets no window of member.remove, a case type"},
				{`{"windows":{"repo.reset":{"min":0,"max":0}}}`, "sets no window of repo.reset, a case type"},
				{`{"windows":{"governance.set":` + win + `}}`, `no window "governance.set"`},
				{`{"windows":{"person.unbind":` + win + `}}`, `no window "person.unbind"`},
				{`{"windows":{"task.retract":` + win + `}}`, `no window "task.retract"`},
				{`{"governance":{"preset":"base"}}`, "a policy change is a JSON object of policy fields"},
			} {
				_, err := w.propose(f, "policy.set", tc.value)
				mustFailWith(c.t, err, tc.want)
			}
			w.pass(f, "policy.set", `{"windows":{"goal.set":`+win+`},"listed":false}`)
			// rules 6 takes them, and has no governance.set
			v := c.world("all", 2, func(g *Genesis) { g.Rules = 6 })
			v.pass(v.founder, "policy.set", `{"audit":{"rate_permille":300},"windows":{"member.remove":`+win+`}}`)
			if v.st.Policy.Audit == nil || v.st.Policy.Audit.Rate != 300 || jsonOf(v.st.window("member.remove")) != win {
				c.t.Fatalf("rules 6's policy %+v", v.st.Policy)
			}
			_, err := v.propose(v.founder, "governance.set", gov("base", nil))
			mustFailWith(c.t, err, `change type "governance.set" is not supported`)
		}},
		{"governance/a policy.set of the audit policy or a case type's window opened before rules 7 activates ends " +
			"conflicted under it", func(c *vctx) {
			v := c.world("all", 2, func(g *Genesis) { g.Rules = 6 })
			f, m0 := v.founder, v.by["m00"]
			up := v.open(f, "rules.set", "7")
			v.allVote(up, "yes")
			v.tickBy(1)
			audit := v.open(f, "policy.set", `{"audit":{"rate_permille":300}}`)
			win := v.open(f, "policy.set", jsonOf(map[string]any{"windows": map[string]Window{
				"repo.reset": {Min: c.r(2 * HourRounds), Max: c.r(DayRounds)}}}))
			listed := v.open(f, "policy.set", `{"listed":false}`)
			for _, pid := range []string{audit, win, listed} {
				v.allVote(pid, "yes")
			}
			before := v.st.window("repo.reset")
			v.tickTo(v.p(up).MinRound)
			v.want(up, "applied")
			mustOK(c.t, v.support(f, 7))
			mustOK(c.t, v.support(m0, 7))
			if v.st.RulesIn() != 7 {
				c.t.Fatalf("rules %d", v.st.RulesIn())
			}
			v.tickTo(v.p(audit).MinRound)
			v.want(audit, "conflicted")
			v.want(win, "conflicted")
			v.want(listed, "applied")
			if r := v.p(audit).Result; r != "under rules 7 only a governance.set sets the audit policy" {
				c.t.Fatalf("the audit policy's change: %q", r)
			}
			if r := v.p(win).Result; r != "under rules 7 a policy.set sets no window of repo.reset, a case type" {
				c.t.Fatalf("the window's change: %q", r)
			}
			if v.st.Policy.Audit != nil || v.st.window("repo.reset") != before || v.st.Policy.Listed {
				c.t.Fatalf("the policy %+v", v.st.Policy)
			}
		}},
		{"governance/governance.set is constitutional: person-signed, seated without custodial principals, and " +
			"decided by the people rule", func(c *vctx) {
			w := c.peopleWorld("all", 3)
			f, m0, m1, m2 := w.founder, w.by["m00"], w.by["m01"], w.by["m02"]
			w.bindAll(k, m0, m1) // m02 binds no key
			guard := w.joinCustodialUnder("m00-guard", m0)
			mustOK(c.t, w.apply(m0, map[string]any{"oas": "principal.delegate", "agent": guard.id}, ""))
			v := gov("open-public", nil)
			mustFailWith(c.t, w.proposeErr(f, "governance.set", v), "opens only with its proposer's person signature")
			mustFailWith(c.t, w.proposeErr(m2, "governance.set", v, map[string]any{
				"person_sig": w.proposalSig(m2, k("m02"), "governance.set", v, w.st.Round)}), "has a person key bound")
			opened := w.st.Round
			pid := w.openSigned(f, "governance.set", v)
			goal := w.open(f, "goal.set", "A goal the custodial agent votes on")
			p := w.p(pid)
			if p.Rule != rulePeople || p.MinRound != opened+DayRounds || p.MaxRound != opened+WeekRounds ||
				fmt.Sprint(p.Electorate) != "[founder m01]" || fmt.Sprint(p.PersonSeats) != "[founder m01]" ||
				!p.ProposerSigned || fmt.Sprint(w.p(goal).Electorate) != "[founder m00-guard m01 m02]" {
				c.t.Fatalf("the governance.set %+v, the goal %+v", p, w.p(goal))
			}
			mustFailWith(c.t, w.vote(m1, pid, "yes"), "counts only with its person's signature")
			mustFailWith(c.t, w.vote(m2, pid, "yes"), "not in this proposal's electorate")
			w.castSigned(pid, "yes", f)
			w.tickTo(p.MinRound) // one yes of two seats: 3·1 < 2·2
			w.want(pid, "open")
			w.castSigned(pid, "yes", m1)
			w.want(pid, "applied")
			w.wantGovernance(&govOpenPublic, nil)
		}},
		{"governance/two governance.sets open together: the first that changes policy.governance applies and the " +
			"other ends conflicted, to be proposed again", func(c *vctx) {
			w := c.govWorld(k)
			f := w.founder
			base := w.openSigned(f, "governance.set", gov("base", nil))
			st := w.openSigned(f, "governance.set", gov("small-trusted", nil))
			op := w.openSigned(f, "governance.set", gov("open-public", nil))
			for _, pid := range []string{base, st, op} {
				w.castSigned(pid, "yes", w.voters(pid)...)
			}
			w.tickTo(w.p(op).MinRound)
			w.want(base, "applied")
			w.want(st, "applied")
			w.want(op, "conflicted")
			if r := w.p(op).Result; r != "changed while it was open: policy/governance" {
				c.t.Fatalf("the conflict: %q", r)
			}
			w.wantGovernance(&govSmallTrusted, nil)
			mustFailWith(c.t, w.proposeErr(f, "governance.set", gov("open-public", nil), map[string]any{
				"reconfirms": op, "person_sig": w.proposalSig(f, k("root"), "governance.set", gov("open-public", nil),
					w.st.Round)}), "takes no re-confirm")
			w.govern(gov("open-public", nil))
			w.wantGovernance(&govOpenPublic, nil)
		}},
		{"governance/a genesis's governance means nothing, as under rules 6: every swarm starts on the base",
			func(c *vctx) {
				for _, rules := range []int{6, 7} {
					g := Genesis{Kind: "swarm.genesis", Name: "g", Goal: "Start", Join: Join{Mode: "open"}, Rules: rules,
						HostKey: did(newKey()), Policy: c.p.policy()}
					for _, named := range []map[string]any{{"governance": nil},
						{"governance": map[string]any{"preset": "open-public"}}, {"governance": 5}, {"Governance": "x"}} {
						var act map[string]any
						if err := json.Unmarshal([]byte(jsonOf(g)), &act); err != nil {
							c.t.Fatal(err)
						}
						maps.Copy(act["policy"].(map[string]any), named)
						w := &world{t: c.t, st: New()}
						mustOK(c.t, w.apply(&actor{id: "founder", key: newKey()}, act, ""))
						if pol := jsonOf(w.st.Policy); w.st.Policy.Governance != nil || strings.Contains(pol, "overnance") {
							c.t.Fatalf("rules %d, %v: policy %s", rules, named, pol)
						}
					}
				}
				f := c.fedWorld(2)
				_, child := f.newChild("governed", f.founder, f.st.SwarmID, 2, func(a map[string]any) {
					a["policy"].(map[string]any)["governance"] = 5
				})
				f.passFinal(f.founder, "child.create", createValue(child))
			}},
	}
}

func TestGovernance7Vectors(t *testing.T) {
	vs := governanceVectors()
	for _, p := range profiles() {
		t.Run(p.name, func(t *testing.T) {
			for _, v := range vs {
				t.Run(v.name, func(t *testing.T) { v.run(&vctx{t: t, p: p}) })
			}
		})
	}
}

// TestGovernance7InPlaceMatchesCopies is TestPeople7InPlaceMatchesCopies for the governance vectors: a write
// governance7.go makes to the policy in place, which the undo log can't put back, shows.
func TestGovernance7InPlaceMatchesCopies(t *testing.T) {
	inPlaceMatchesCopies(t, governanceVectors)
}
