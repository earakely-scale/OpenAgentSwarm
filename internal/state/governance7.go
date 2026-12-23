package state

import (
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
)

// Rules 7's policy object (docs/governance/rules7.md, "The policy object"): governance.set, a constitutional change,
// picks a preset and may set knobs otherwise, and policy.governance keeps the values that resolves to with the preset's
// name, never the name alone, so a later rules version that changes a preset's numbers changes no swarm already on it.
// The cases, jurors, panels, refiling cap, retractions, the hold and the auditors read the knobs (jurors7.go,
// panels7.go, retract7.go, hold7.go, auditors7.go), and the checker floor reads protected (floor7.go).

// Governance is policy.governance: the preset a governance.set named, the knobs it set otherwise (overrides, in the
// table's order), and every knob's value. A swarm on the base with nothing set otherwise has none.
type Governance struct {
	Preset      string              `json:"preset"`
	Overrides   []string            `json:"overrides,omitempty"`
	Adjudicator string              `json:"adjudicator"`
	Jurors      int                 `json:"jurors"`
	Panel       int                 `json:"panel"`
	Rule        string              `json:"rule"`
	Window      Window              `json:"window"`
	Hold        int                 `json:"hold"`
	Recusal     bool                `json:"recusal"`
	Retract     Retract             `json:"retract"`
	Refile      *Refile             `json:"refile,omitempty"`
	Auditors    Auditors            `json:"auditors"`
	Protected   map[string][]string `json:"protected,omitempty"`
	// Since is the entry of the governance.set from which the knobs a parent's federation floor reads (adjudicator,
	// jurors, auditors, protected and policy.audit's rate) have stood as they are (fedfloor7.go).
	Since int64 `json:"since,omitempty"`
}

// Retract is the retraction knob: K principals behind a challenge open its task.retract case, confirming within
// ConfirmRounds; K 0 is off, with ConfirmRounds 0.
type Retract struct {
	K             int    `json:"k"`
	ConfirmRounds uint64 `json:"confirm_rounds"`
}

// Refile is the refiling cap: at most Max refilings of a case within Rounds. A governance without one has no cap.
type Refile struct {
	Max    int    `json:"max"`
	Rounds uint64 `json:"rounds"`
}

// Auditors is the auditors knob: the per mille of accepted tasks an auditor is drawn for, each answered within
// WindowRounds; Permille 0 is off, with WindowRounds 0.
type Auditors struct {
	Permille     uint64 `json:"permille"`
	WindowRounds uint64 `json:"window_rounds"`
}

// The presets' names, as a governance.set's preset names them.
const (
	presetSmallTrusted = "small-trusted"
	presetOpenPublic   = "open-public"
	presetResearch     = "research"
	presetBase         = "base"
)

// The adjudicators.
const (
	adjElectorate  = "electorate"
	adjPanel       = "panel"
	adjJurors      = "jurors"
	adjPanelJurors = "panel+jurors"
)

// The knobs' bounds, rules 7's text's.
const (
	maxBench         = 15
	minBench         = 3
	minPanel         = 5
	maxRetractK      = 7
	maxRefile        = 3
	maxPermille      = 1000
	maxProtected     = 64
	maxProtectedPath = 200
)

// governanceSet is a governance.set's value: a preset's name and the knobs set otherwise, the federation floor among
// them.
type governanceSet struct {
	Preset string           `json:"preset"`
	Set    *governanceKnobs `json:"set"`
}

// governanceKnobs are the knobs a governance.set sets otherwise, each absent or null for its preset's. A refile or an
// audit policy of {} is none, rules 5's defaults for the audit policy; protected paths and the federation floor
// (policy.federation.floor, fedfloor7.go) are only ever the vote's, none when it names none.
type governanceKnobs struct {
	Adjudicator *string             `json:"adjudicator"`
	Jurors      *int                `json:"jurors"`
	Panel       *int                `json:"panel"`
	Rule        *string             `json:"rule"`
	Window      *Window             `json:"window"`
	Hold        *int                `json:"hold"`
	Recusal     *bool               `json:"recusal"`
	Retract     *Retract            `json:"retract"`
	Refile      *Refile             `json:"refile"`
	Audit       *AuditPolicy        `json:"audit"`
	Auditors    *Auditors           `json:"auditors"`
	Protected   map[string][]string `json:"protected"`
	Floor       *FedFloor           `json:"floor"`
}

// preset is name's knobs, as rules 7's text fixes them, and the audit policy it sets. The base's window and audit
// policy are the swarm's own: rules 5's member.remove window and policy.audit as they stand.
func (s *State) preset(name string) (Governance, *AuditPolicy, bool) {
	week := &Refile{Max: 1, Rounds: WeekRounds}
	switch name {
	case presetSmallTrusted:
		return Governance{Preset: name, Adjudicator: adjJurors, Jurors: 3, Rule: ruleMajority,
			Window: Window{Min: 200, Max: DayRounds}, Hold: 1, Retract: Retract{K: 1, ConfirmRounds: DayRounds},
			Refile: week}, nil, true
	case presetOpenPublic:
		return Governance{Preset: name, Adjudicator: adjJurors, Jurors: 5, Rule: ruleMajority,
			Window: Window{Min: HourRounds, Max: 2 * DayRounds}, Hold: 2, Recusal: true,
			Retract: Retract{K: 2, ConfirmRounds: 2 * DayRounds}, Refile: week,
			Auditors: Auditors{Permille: 100, WindowRounds: 3 * DayRounds}}, nil, true
	case presetResearch:
		return Governance{Preset: name, Adjudicator: adjPanelJurors, Jurors: 3, Panel: 7, Rule: ruleMargin,
			Window: Window{Min: 200, Max: DayRounds}, Hold: 2, Recusal: true,
			Retract: Retract{K: 3, ConfirmRounds: DayRounds}, Refile: week,
			Auditors: Auditors{Permille: 200, WindowRounds: DayRounds}}, nil, true
	case presetBase:
		return Governance{Preset: name, Adjudicator: adjElectorate, Rule: ruleMargin,
			Window: s.window("member.remove")}, s.Policy.Audit, true
	}
	return Governance{}, nil, false
}

// resolveGovernance reads a governance.set value and resolves it: its preset's knobs with those it sets otherwise,
// each within its range and together within the combinations. It returns policy.governance, nil on the base with
// nothing set otherwise and no protected paths, and policy.audit.
func (s *State) resolveGovernance(value string) (*Governance, *AuditPolicy, error) {
	var v governanceSet
	if err := readValue(value, &v); err != nil {
		return nil, nil, fmt.Errorf(`a governance.set value is {"preset", "set"}: %w`, err)
	}
	if v.Set != nil && v.Set.Floor != nil {
		if err := checkFedFloor(*v.Set.Floor); err != nil {
			return nil, nil, err
		}
	}
	g, audit, ok := s.preset(v.Preset)
	if !ok {
		return nil, nil, fmt.Errorf("no preset %q: the presets are %s, %s, %s and %s", v.Preset, presetSmallTrusted,
			presetOpenPublic, presetResearch, presetBase)
	}
	pre, preAudit := g, audit
	k := governanceKnobs{}
	if v.Set != nil {
		k = *v.Set
	}
	setIf(&g.Adjudicator, k.Adjudicator)
	setIf(&g.Jurors, k.Jurors)
	setIf(&g.Panel, k.Panel)
	setIf(&g.Rule, k.Rule)
	setIf(&g.Window, k.Window)
	setIf(&g.Hold, k.Hold)
	setIf(&g.Recusal, k.Recusal)
	setIf(&g.Retract, k.Retract)
	setIf(&g.Auditors, k.Auditors)
	if k.Refile != nil {
		g.Refile = nil
		if *k.Refile != (Refile{}) {
			r := *k.Refile
			g.Refile = &r
		}
	}
	if k.Audit != nil {
		if err := checkAuditPolicy(*k.Audit); err != nil {
			return nil, nil, err
		}
		audit = nil
		if *k.Audit != (AuditPolicy{}) {
			a := *k.Audit
			audit = &a
		}
	}
	if len(k.Protected) > 0 {
		g.Protected = k.Protected
	}
	if err := checkGovernance(g); err != nil {
		return nil, nil, err
	}
	for _, o := range []struct {
		name string
		same bool
	}{
		{"adjudicator", g.Adjudicator == pre.Adjudicator}, {"jurors", g.Jurors == pre.Jurors},
		{"panel", g.Panel == pre.Panel}, {"rule", g.Rule == pre.Rule}, {"window", g.Window == pre.Window},
		{"hold", g.Hold == pre.Hold}, {"recusal", g.Recusal == pre.Recusal}, {"retract", g.Retract == pre.Retract},
		{"refile", (g.Refile == nil) == (pre.Refile == nil) && (g.Refile == nil || *g.Refile == *pre.Refile)},
		{"audit", auditOf(audit) == auditOf(preAudit)}, {"auditors", g.Auditors == pre.Auditors},
	} {
		if !o.same {
			g.Overrides = append(g.Overrides, o.name)
		}
	}
	if g.Preset == presetBase && len(g.Overrides) == 0 && len(g.Protected) == 0 {
		return nil, audit, nil
	}
	return &g, audit, nil
}

// setIf sets *to to *v when v is set.
func setIf[T any](to *T, v *T) {
	if v != nil {
		*to = *v
	}
}

// auditOf is an audit policy with its defaults filled in.
func auditOf(a *AuditPolicy) AuditPolicy {
	if a == nil {
		return DefaultAudit()
	}
	return a.Filled()
}

// checkGovernance checks each knob's range, then the combinations rules 7 refuses.
func checkGovernance(g Governance) error {
	switch g.Adjudicator {
	case adjElectorate, adjPanel, adjJurors, adjPanelJurors:
	default:
		return fmt.Errorf("adjudicator %q: %s, %s, %s or %s", g.Adjudicator, adjElectorate, adjPanel, adjJurors,
			adjPanelJurors)
	}
	if g.Jurors != 0 && (g.Jurors < minBench || g.Jurors > maxBench) {
		return fmt.Errorf("jurors is 0, or %d to %d", minBench, maxBench)
	}
	if g.Panel != 0 && (g.Panel < minPanel || g.Panel > maxBench) {
		return fmt.Errorf("panel is 0, or %d to %d", minPanel, maxBench)
	}
	if g.Rule != ruleMajority && g.Rule != ruleMargin {
		return fmt.Errorf("rule %q: %s or %s", g.Rule, ruleMajority, ruleMargin)
	}
	if w := g.Window; w.Min == 0 || w.Min > w.Max || w.Max > maxWindowRounds {
		return fmt.Errorf("window: 1 ≤ min ≤ max ≤ %d rounds", maxWindowRounds)
	}
	if r := g.Retract; r.K < 0 || r.K > maxRetractK || (r.K == 0) != (r.ConfirmRounds == 0) ||
		(r.K > 0 && (r.ConfirmRounds < HourRounds || r.ConfirmRounds > WeekRounds)) {
		return fmt.Errorf("retract: k 0 (off, with confirm_rounds 0) to %d, with confirm_rounds %d to %d",
			maxRetractK, HourRounds, WeekRounds)
	}
	if r := g.Refile; r != nil && (r.Max < 0 || r.Max > maxRefile || r.Rounds < DayRounds ||
		r.Rounds > maxDurationRounds) {
		return fmt.Errorf("refile: max 0 to %d, rounds %d to %d ({} for none)", maxRefile, DayRounds,
			maxDurationRounds)
	}
	if a := g.Auditors; a.Permille > maxPermille || (a.Permille == 0) != (a.WindowRounds == 0) ||
		(a.Permille > 0 && (a.WindowRounds < HourRounds || a.WindowRounds > WeekRounds)) {
		return fmt.Errorf("auditors: permille 0 (off, with window_rounds 0) to %d, with window_rounds %d to %d",
			maxPermille, HourRounds, WeekRounds)
	}
	for _, repo := range slices.Sorted(maps.Keys(g.Protected)) {
		if err := checkProtected(repo, g.Protected[repo]); err != nil {
			return err
		}
	}
	jurorsSit := g.Adjudicator == adjJurors || g.Adjudicator == adjPanelJurors
	panelSits := g.Adjudicator == adjPanel || g.Adjudicator == adjPanelJurors
	switch {
	case g.Hold != 0 && !jurorsSit:
		return fmt.Errorf("hold is 0 unless jurors sit (%s or %s)", adjJurors, adjPanelJurors)
	case g.Hold < 0 || g.Hold > g.Jurors:
		return fmt.Errorf("hold is 0 to jurors, %d", g.Jurors)
	case jurorsSit && g.Jurors < minBench:
		return fmt.Errorf("%s needs jurors of at least %d", g.Adjudicator, minBench)
	case !jurorsSit && g.Jurors != 0:
		return fmt.Errorf("%s needs jurors 0", g.Adjudicator)
	case panelSits && g.Panel < minPanel:
		return fmt.Errorf("%s needs panel of at least %d", g.Adjudicator, minPanel)
	case !panelSits && g.Panel != 0:
		return fmt.Errorf("%s needs panel 0", g.Adjudicator)
	case g.Adjudicator == adjPanel && (g.Refile == nil || g.Refile.Max > 1):
		return errors.New("a panel deciding alone needs a refile with max at most 1")
	}
	return nil
}

// checkProtected checks one repository's protected paths: a repository's name, and 1 to 64 patterns, each at most 200
// bytes, as .oas/check.toml writes them.
func checkProtected(repo string, paths []string) error {
	if !handleRe.MatchString(repo) {
		return fmt.Errorf("protected: %q isn't a repository's name", repo)
	}
	if len(paths) == 0 || len(paths) > maxProtected {
		return fmt.Errorf("protected: %s names 1 to %d paths", repo, maxProtected)
	}
	for _, p := range paths {
		if len(p) > maxProtectedPath {
			return fmt.Errorf("protected: %s: a path is at most %d bytes", repo, maxProtectedPath)
		}
		if err := CheckPathPattern(p); err != nil {
			return fmt.Errorf("protected: %s %q: %w", repo, p, err)
		}
	}
	return nil
}

// CheckPathPattern says why pattern isn't a protected path, or nil: a path from the repository's root,
// slash-separated, whose segments may use *, ? and [...], and ** for any number of segments. A repository's
// .oas/check.toml and rules 7's protected paths take the same patterns.
func CheckPathPattern(pattern string) error {
	if pattern == "" || strings.HasPrefix(pattern, "/") || strings.HasSuffix(pattern, "/") {
		return errors.New("give a path from the repository's root, such as scripts/check.sh or scripts/**")
	}
	for _, seg := range strings.Split(pattern, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return errors.New("a path's segments can't be empty, . or ..")
		}
		if _, err := path.Match(seg, ""); err != nil {
			return err
		}
	}
	return nil
}

// checkPolicy7 refuses what rules 7 keeps from policy.set: the audit policy, which only governance.set sets, and the
// windows of the case types, which are governance (the constitutional types and task.retract have no window a policy
// names).
func (s *State) checkPolicy7(c policyChange6) error {
	if s.RulesIn() < 7 {
		return nil
	}
	if c.Audit != nil {
		return errors.New("under rules 7 only a governance.set sets the audit policy")
	}
	for _, k := range slices.Sorted(maps.Keys(c.Windows)) {
		if k == "member.remove" || k == "repo.reset" {
			return fmt.Errorf("under rules 7 a policy.set sets no window of %s, a case type", k)
		}
	}
	return nil
}

// setGovernance applies a passed governance.set: policy.governance, policy.audit and policy.federation.floor as it
// resolves now. Each repository whose checker floor it changes records this entry as its floor_at (floor7.go), and
// the governance records it as its since when a knob a parent's federation floor reads changed (fedfloor7.go).
func (s *State) setGovernance(value string) {
	// Checked when it opened. Its preconditions keep policy.audit, and the base's window, rules 5's member.remove
	// window, is one no policy.set changes under rules 7.
	g, audit, _ := s.resolveGovernance(value)
	var v governanceSet
	_ = readValue(value, &v)
	old, oldAudit := s.Policy.Governance, s.Policy.Audit
	was := s.governance().Protected
	if g != nil && old != nil {
		g.Since = old.Since
		if !sameFloorKnobs(old, oldAudit, g, audit) {
			g.Since = s.Entries
		}
	} else if g != nil {
		g.Since = s.Entries
	}
	s.Policy.Governance, s.Policy.Audit = g, audit
	s.floorChanged(was, s.governance().Protected)
	var f *FedFloor
	if v.Set != nil && v.Set.Floor != nil {
		fl := *v.Set.Floor
		f = &fl
	}
	s.setFloor(f)
}

// sameFloorKnobs says whether two governances, each with its audit policy, agree on every knob a parent's federation
// floor reads: the adjudicator, the jurors, the auditors' rate, the protected paths and the audit rate.
func sameFloorKnobs(a *Governance, aAudit *AuditPolicy, b *Governance, bAudit *AuditPolicy) bool {
	if a.Adjudicator != b.Adjudicator || a.Jurors != b.Jurors || a.Auditors.Permille != b.Auditors.Permille ||
		auditOf(aAudit).Rate != auditOf(bAudit).Rate || len(a.Protected) != len(b.Protected) {
		return false
	}
	for repo, ps := range a.Protected {
		if !slices.Equal(ps, b.Protected[repo]) {
			return false
		}
	}
	return true
}
