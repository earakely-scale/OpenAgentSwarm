package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// clean makes text members wrote safe to print at a terminal: control characters (escape sequences among them) and
// format characters, the invisible ones among them the marks that reorder text, become '?'.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return r
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r):
			return '?'
		}
		return r
	}, s)
}

// isTerminal reports whether f is a terminal: commands print text there and JSON when piped, so scripts keep the
// JSON they parse. /dev/null is a character device but no terminal.
func isTerminal(f *os.File) bool { return isTTY(f.Fd()) }

// printText writes a reading command's answer as text for a person, and reports whether cmd has a text form. A
// message the bridge sent to the relay while the log is frozen for a change of host, whatever the command, says so.
func printText(w io.Writer, cmd string, raw []byte) bool {
	var relayed struct {
		RelayEntry *int64 `json:"relay_entry"`
		Relayed    string `json:"relayed"`
		Task       string `json:"task"`
		Proposal   string `json:"proposal"`
	}
	var sealed struct {
		Sealed  string `json:"sealed"`
		Carried string `json:"carried"`
	}
	if cmd == "review" && json.Unmarshal(raw, &sealed) == nil && sealed.Sealed != "" {
		if sealed.Carried != "" {
			fmt.Fprintf(w, "Carried: %s.\n", clean(sealed.Carried))
		}
		fmt.Fprintf(w, "Sealed: %s.\n", clean(sealed.Sealed))
		return true
	}
	if json.Unmarshal(raw, &relayed) == nil && relayed.RelayEntry != nil && relayed.Relayed != "" {
		what := ""
		if relayed.Task != "" {
			what = " (" + relayed.Task + ")"
		} else if relayed.Proposal != "" {
			what = " (" + relayed.Proposal + ")"
		}
		fmt.Fprintf(w, "Sent%s: %s\n", what, clean(relayed.Relayed))
		return true
	}
	switch cmd {
	case "status":
		var s statusView
		return json.Unmarshal(raw, &s) == nil && s.write(w)
	case "rotate-key":
		var r struct {
			Member  string `json:"member"`
			Key     string `json:"key"`
			Path    string `json:"path"`
			Program string `json:"program"`
			Done    bool   `json:"done"`
			Note    string `json:"note"`
		}
		if json.Unmarshal(raw, &r) != nil || r.Key == "" {
			return false
		}
		if r.Member != "" && r.Done {
			fmt.Fprintf(w, "Recovered: the swarm knows %s by %s now, and every agent of your principal was struck "+
				"from the open proposals. ", r.Member, r.Key)
			if r.Program != "" {
				fmt.Fprintf(w, "The signing program holds its key, and %s's bridge takes it up within a few minutes.\n", r.Member)
			} else {
				fmt.Fprintf(w, "Its key is in %s; %s's bridge takes it up from its membership folder as agent.key.next.\n",
					r.Path, r.Member)
			}
			return true
		}
		if r.Done && r.Program != "" {
			fmt.Fprintf(w, "Rotated: the swarm knows this agent by %s now, which the signing program holds. The old key "+
				"signs nothing the swarm accepts.\n", r.Key)
		} else if r.Done {
			fmt.Fprintf(w, "Rotated: the swarm knows this agent by %s now. agent.key holds the new key; the old one "+
				"is deleted and signs nothing the swarm accepts.\n", r.Key)
		} else {
			fmt.Fprintf(w, "Started: %s\n", clean(r.Note))
		}
		return true
	case "tasks":
		var ts []taskView
		if json.Unmarshal(raw, &ts) != nil {
			return false
		}
		if len(ts) == 0 {
			fmt.Fprintln(w, "No tasks.")
		}
		writeTasks(w, ts)
		return true
	case "messages", "inbox":
		var items []itemView
		if json.Unmarshal(raw, &items) != nil {
			return false
		}
		if len(items) == 0 {
			fmt.Fprintln(w, "Nothing here.")
		}
		for _, it := range items {
			it.write(w)
		}
		return true
	case "charter":
		var c bridge.Charter
		if json.Unmarshal(raw, &c) != nil || c.Founder == "" {
			return false
		}
		writeCharter(w, c)
		return true
	case "members":
		var ms []memberView
		if json.Unmarshal(raw, &ms) != nil {
			return false
		}
		for _, m := range ms {
			m.write(w)
		}
		return true
	case "vote-policy":
		var v struct {
			FirstDone bool `json:"first_vote_done"`
			ByType    map[string]struct {
				Mode string `json:"mode"`
				From string `json:"from"`
			} `json:"by_type"`
		}
		if json.Unmarshal(raw, &v) != nil || len(v.ByType) == 0 {
			return false
		}
		byMode := map[string][]string{}
		for t, m := range v.ByType {
			switch m.From {
			case "set":
				t += " (yours)"
			case "*":
				t += " (*)"
			}
			byMode[m.Mode] = append(byMode[m.Mode], t)
		}
		fmt.Fprintln(w, "How your agent votes, by change type:")
		for _, m := range []string{"auto", "ask", "abstain"} {
			if ts := byMode[m]; len(ts) > 0 {
				sort.Strings(ts)
				fmt.Fprintf(w, "  %-8s %s\n", m, strings.Join(ts, ", "))
			}
		}
		fmt.Fprintln(w, "auto: your agent votes on its own; ask: it brings the proposal to you; abstain: it sits the vote "+
			"out. (yours) is a type your policy sets, (*) one its \"*\" sets; the rest take their level's default.")
		if !v.FirstDone {
			fmt.Fprintln(w, "Until you vote once yourself or set a type's mode, every vote comes to you, the auto ones too.")
		}
		fmt.Fprintln(w, "oas vote-policy <type|*> auto|ask|abstain changes one, in a terminal.")
		return true
	case "challenges":
		var cs []json.RawMessage
		if json.Unmarshal(raw, &cs) != nil {
			return false
		}
		if len(cs) == 0 {
			fmt.Fprintln(w, "No challenges.")
		}
		for _, c := range cs {
			var rules struct {
				Rules int `json:"rules"`
			}
			json.Unmarshal(c, &rules)
			if rules.Rules >= 7 {
				var r bridge.ReversalView
				if json.Unmarshal(c, &r) != nil {
					return false
				}
				writeReversal(w, r)
				continue
			}
			var v bridge.ChallengeView
			if json.Unmarshal(c, &v) != nil {
				return false
			}
			writeChallenge(w, v)
		}
		return true
	case "governance":
		var g bridge.GovernanceView
		if json.Unmarshal(raw, &g) != nil {
			return false
		}
		writeGovernance(w, g)
		return true
	case "juror":
		var d bridge.JurorDocket
		if json.Unmarshal(raw, &d) != nil {
			return false
		}
		writeJuror(w, d)
		return true
	case "proposals":
		var ps []proposalView
		if json.Unmarshal(raw, &ps) != nil {
			return false
		}
		if len(ps) == 0 {
			fmt.Fprintln(w, "No proposals.")
		}
		for _, p := range ps {
			p.write(w)
		}
		return true
	}
	return false
}

// writeChallenge prints a challenge for a person: the file and the command are the challenger's text, cleaned.
func writeChallenge(w io.Writer, c bridge.ChallengeView) {
	fmt.Fprintf(w, "%s  %s  by %s against step %d of %s (task %s, head %.12s, by %s, accepted by %s)\n", c.Short,
		c.Status, c.By, c.Step, c.Repo, c.Task, c.Head, c.Worker, strings.Join(c.Reviewers, ", "))
	fmt.Fprintf(w, "  %s:%d-%d: `%s` exits %d (log %s)\n", clean(c.File), c.Lines[0], c.Lines[1], clean(c.Command),
		c.Exit, c.Log.Digest)
	fmt.Fprintf(w, "  confirmed by %d of the %d voters it needs besides its challenger\n", c.Confirmed, c.Needed)
	for _, v := range c.Verdicts {
		matched, counts := "its run exited otherwise", ""
		if v.Matched {
			matched = "its run exited as the challenge says"
		}
		if v.Counts {
			counts = ", counts"
		}
		fmt.Fprintf(w, "    %s by %s at entry %d, %s%s (output %s)\n", v.Decision, v.By, v.Index, matched, counts,
			v.Output)
	}
	for i, r := range c.Repairs {
		fmt.Fprintf(w, "  repair %d: %s (%s), created by %s", i+1, r.Task, r.Status, r.By)
		if r.Accepted > 0 {
			fmt.Fprintf(w, ", accepted as step %d by %s", r.Step, strings.Join(r.Reviewers, ", "))
		}
		if r.Lapsed != "" {
			fmt.Fprintf(w, "; lapsed at round %d: %s", r.LapsedRound, r.Lapsed)
			if r.PartyCaused {
				fmt.Fprintf(w, " (%s; it doesn't count)", r.ByParty)
			}
		}
		fmt.Fprintln(w)
	}
	if c.RepairFrom != "" {
		fmt.Fprintf(w, "  its next repair may come from %s\n", c.RepairFrom)
	}
	if len(c.Repairs) > 0 {
		fmt.Fprintf(w, "  parties, who don't claim, submit or review its repairs: %s\n", strings.Join(c.Parties, ", "))
	}
	if r := c.YourRun; r != nil {
		fmt.Fprintf(w, "  your bridge's run: %s", r.Status)
		if r.Exit != nil {
			fmt.Fprintf(w, ", exit %d", *r.Exit)
			if r.Matched {
				fmt.Fprint(w, ", as the challenge says")
			} else {
				fmt.Fprint(w, ", not the challenge's")
			}
		}
		if r.Why != "" {
			fmt.Fprintf(w, " (%s)", r.Why)
		}
		fmt.Fprintln(w)
		if r.OutputLog != "" {
			fmt.Fprintf(w, "  its output, which the challenger's command wrote: %s\n", r.OutputLog)
		}
	}
	if c.You != "" {
		fmt.Fprintf(w, "  %s\n", c.You)
	}
}

// writeReversal prints a rules-7 challenge for a person: the file, the command and the entries it cites are members'
// text, cleaned.
func writeReversal(w io.Writer, c bridge.ReversalView) {
	fmt.Fprintf(w, "%s  %s (rules 7)  by %s against task %s", c.Short, c.Status, c.By, c.Task)
	if c.Repo != "" {
		fmt.Fprintf(w, ", step %d of %s (head %.12s)", c.Step, c.Repo, c.Head)
	}
	fmt.Fprintln(w)
	if c.File != "" && len(c.Lines) == 2 && c.Exit != nil {
		fmt.Fprintf(w, "  %s:%d-%d: `%s` exits %d\n", clean(c.File), c.Lines[0], c.Lines[1], clean(c.Command), *c.Exit)
	}
	fmt.Fprintf(w, "  behind it: %d of the %d principals it needs by round %d (%s)\n", len(c.Behind), c.K,
		c.CloseRound, strings.Join(c.Behind, ", "))
	for _, e := range c.Evidence {
		fmt.Fprintf(w, "  cites entry %d, %s by %s: %s\n", e.Index, clean(e.Kind), clean(e.Author),
			clean(oneLine(e.Text)))
	}
	if p := c.Case; p != nil {
		fmt.Fprintf(w, "  case %s: %s, %d of %d seats voted, open rounds %d to %d", p.ID, p.Status, p.Voted,
			len(p.Seats), p.MinRound, p.MaxRound)
		if p.Retracted {
			fmt.Fprintf(w, "; retracted the task, repair %s", p.Repair)
		}
		fmt.Fprintln(w)
	}
	if r := c.YourRun; r != nil {
		fmt.Fprintf(w, "  your bridge's run: %s", r.Status)
		if r.Exit != nil {
			fmt.Fprintf(w, ", exit %d", *r.Exit)
			if r.Matched {
				fmt.Fprint(w, ", as the challenge says")
			} else {
				fmt.Fprint(w, ", not the challenge's")
			}
		}
		if r.Why != "" {
			fmt.Fprintf(w, " (%s)", r.Why)
		}
		fmt.Fprintln(w)
	}
	if c.You != "" {
		fmt.Fprintf(w, "  %s\n", c.You)
	}
}

// writeGovernance prints a rules-7 swarm's governance for a person.
// writeJuror writes oas juror's answer: the seat, then each case it sits on, a case asked for in full. What members
// wrote (a case's subject and rationale, the entries it cites, its thread) is quoted as their words.
func writeJuror(w io.Writer, d bridge.JurorDocket) {
	if j := d.Seat; j != nil {
		absent := ""
		if j.Absent {
			absent = ", absent"
		}
		fmt.Fprintf(w, "Juror seat of %s, through %s (seated round %d by %s): answered %d, missed %d, streak %d%s\n",
			j.Principal, j.Agent, j.Round, j.Proposal, j.Answered, j.Missed, j.Streak, absent)
	}
	if d.Why != "" {
		fmt.Fprintln(w, d.Why)
	}
	for _, c := range d.Cases {
		fmt.Fprintf(w, "case %s: %s of %q, filed by %s, %s; opened round %d, open rounds %d to %d (the swarm is at "+
			"round %d)\n", c.ID, c.Type, oneLine(c.Value), c.Filer, c.Status, c.OpenedRound, c.MinRound, c.MaxRound,
			d.Round)
		vote := "you haven't voted"
		if c.YourVote != "" {
			vote = "you voted " + c.YourVote
		}
		if t := c.Tally; t != nil {
			fmt.Fprintf(w, "  %s; tally yes %d, no %d, abstain %d, %d yet to vote\n", vote, t.Yes, t.No, t.Abstain,
				t.Outstanding)
		} else {
			fmt.Fprintf(w, "  %s; tally hidden until round %d\n", vote, c.TallyHiddenUntil)
		}
		if c.Hold > 0 {
			held := "not yet"
			if c.HeldRound > 0 {
				held = fmt.Sprintf("since round %d", c.HeldRound)
			}
			fmt.Fprintf(w, "  holds its subject at %d jurors' yes: %s\n", c.Hold, held)
		}
		if c.Rationale != "" {
			fmt.Fprintf(w, "  rationale by %s (their words): %q\n", c.Filer, clean(c.Rationale))
		}
		for _, e := range c.Cites {
			if e.Kind == "" {
				fmt.Fprintf(w, "  cites entry %d %s\n", e.Index, clean(e.ID))
				continue
			}
			fmt.Fprintf(w, "  cites entry %d %s: %s by %s (their words): %q\n", e.Index, clean(e.ID), clean(e.Kind),
				clean(e.Author), clean(e.Text))
			if len(e.Action) > 0 {
				fmt.Fprintf(w, "    its action (their words): %s\n", oneLine(string(e.Action)))
			}
		}
		for _, t := range []struct {
			name  string
			items []bridge.Item
		}{{"thread", c.Thread}, {"the task's thread", c.TaskThread}} {
			if len(t.items) > 0 {
				fmt.Fprintf(w, "  %s (their words):\n", t.name)
			}
			for _, it := range t.items {
				fmt.Fprint(w, "    ")
				itemView{Index: it.Index, Kind: it.Kind, From: it.From, To: it.To, Task: it.Task, Text: it.Text,
					Why: it.Why, Removed: it.AuthorRemoved}.write(w)
			}
		}
		if c.Rubric != "" {
			fmt.Fprintf(w, "  how to decide: %s\n", c.Rubric)
		}
		if c.VoteRefusal != "" {
			fmt.Fprintf(w, "  your vote isn't taken: %s\n", clean(c.VoteRefusal))
		}
		if c.VotePolicy != "" {
			fmt.Fprintf(w, "  %s\n", c.VotePolicy)
		}
		if c.Vote != "" {
			fmt.Fprintf(w, "  vote: %s\n", c.Vote)
		}
	}
}

func writeGovernance(w io.Writer, g bridge.GovernanceView) {
	if g.Rules < 7 {
		fmt.Fprintln(w, g.ToChange)
		writeFederation(w, g.Federation)
		return
	}
	gov := g.Governance
	from := "the base preset: no governance.set chose one"
	if g.Chosen {
		from = "chosen by governance.set"
	}
	fmt.Fprintf(w, "Governance: preset %s, %s\n", gov.Preset, from)
	if len(gov.Overrides) > 0 {
		fmt.Fprintf(w, "  set otherwise than the preset: %s\n", strings.Join(gov.Overrides, ", "))
	}
	fmt.Fprintf(w, "  adjudicator %s, jurors %d, panel %d, rule %s, window %d to %d rounds, hold %d, recusal %t\n",
		gov.Adjudicator, gov.Jurors, gov.Panel, gov.Rule, gov.Window.Min, gov.Window.Max, gov.Hold, gov.Recusal)
	fmt.Fprintf(w, "  retraction: %s\n", g.Retraction)
	for _, p := range g.Cases {
		fmt.Fprintf(w, "  case %s: %s of %s, %s, seats %s, open rounds %d to %d, %d voted\n", p.ID, p.Type,
			clean(oneLine(p.Value)), p.Status, strings.Join(p.Seats, ", "), p.MinRound, p.MaxRound, p.Voted)
		if p.Hold > 0 {
			held := "not yet"
			if p.HeldRound > 0 {
				held = fmt.Sprintf("since round %d", p.HeldRound)
			}
			fmt.Fprintf(w, "    holds its subject at %d jurors' yes: %s\n", p.Hold, held)
		}
		if c := p.Panel; c != nil {
			fmt.Fprintf(w, "    %s\n", panelLine(c))
		}
	}
	for _, c := range g.Challenges {
		fmt.Fprintf(w, "  challenge %s of %s by %s: %s, %d behind it, closes round %d\n", c.ID, c.Task, c.By, c.Status,
			c.Behind, c.CloseRound)
	}
	for _, r := range g.Retractions {
		fmt.Fprintf(w, "  %s retracted by %s at round %d (worker %s)", r.Task, r.Case, r.Round, r.Worker)
		if r.Repair != "" {
			fmt.Fprintf(w, ", repair %s %s", r.Repair, r.RepairStatus)
		}
		fmt.Fprintln(w)
	}
	if len(g.Proposed) > 0 {
		fmt.Fprintf(w, "  governance.set open: %s\n", strings.Join(g.Proposed, ", "))
	}
	for _, j := range g.Bench {
		absent := ""
		if j.Absent {
			absent = ", absent"
		}
		fmt.Fprintf(w, "  juror %s (seated round %d by %s): answered %d, missed %d, streak %d%s\n", j.Agent, j.Round,
			j.Proposal, j.Answered, j.Missed, j.Streak, absent)
	}
	if g.JurorsShort != "" {
		fmt.Fprintf(w, "  %s\n", g.JurorsShort)
	}
	for _, h := range g.Holds {
		fmt.Fprintf(w, "  held: %s by case %s (of %s) since round %d\n", h.Principal, h.Case, h.Member, h.Round)
	}
	for _, f := range g.Filings {
		whose := "refilings"
		if f.PerFiler {
			whose = "your refilings"
		}
		fmt.Fprintf(w, "  %s of %s about %s: %d of %d since round %d (entry %d), until round %d\n", whose, f.Type,
			f.Subject, f.Count, f.Max, f.SinceRound, f.ClosedEntry, f.Until)
	}
	if a := gov.Auditors; a.Permille > 0 {
		fmt.Fprintf(w, "  auditors: %d per mille of accepted tasks drawn an auditor, each answered within %d rounds\n",
			a.Permille, a.WindowRounds)
	}
	for _, a := range g.Auditors {
		inert := ""
		if a.Inert != "" {
			inert = "; inert: " + a.Inert
		}
		fmt.Fprintf(w, "  auditor %s (%s, role %s): audits %d answered, %d missed%s\n", a.Agent, a.Principal, a.Role,
			a.Audits, a.AuditsMissed, inert)
	}
	for _, a := range g.Audits {
		fmt.Fprintf(w, "  audit of %s (entry %d) drawn to %s at round %d, closes round %d\n", a.Task, a.Entry,
			a.Auditor, a.Round, a.CloseRound)
	}
	for _, a := range g.AuditResults {
		fmt.Fprintf(w, "  audit of %s by %s: %s", a.Task, a.Auditor, a.Result)
		if a.Challenge != "" {
			fmt.Fprintf(w, ", opened challenge %s", a.Challenge)
		}
		fmt.Fprintln(w)
	}
	for _, repo := range slices.Sorted(maps.Keys(g.Floor)) {
		fmt.Fprintf(w, "  checker floor of %s: %s\n", clean(repo), clean(strings.Join(g.Floor[repo], ", ")))
	}
	for _, repo := range slices.Sorted(maps.Keys(g.Permits)) {
		for _, p := range g.Permits[repo] {
			fmt.Fprintf(w, "  permit of %s in %s by %s: its next accept may change the floor\n", p.Task, clean(repo),
				p.Proposal)
		}
	}
	for _, p := range g.Permitting {
		fmt.Fprintf(w, "  checker.permit %s open: %s\n", p.Proposal, permitSaid(p))
	}
	writeFederation(w, g.Federation)
	fmt.Fprintln(w, g.ToChange+".")
}

// writeFederation writes rules 7's federation floor: this swarm's, the children it holds below it, and the parent's
// as its record of this swarm showed it. What a child's anchored policy or the parent's floor names is another
// swarm's, made safe for the terminal.
func writeFederation(w io.Writer, f *bridge.FederationView) {
	if f == nil {
		return
	}
	if f.Floor != nil {
		fmt.Fprintf(w, "  federation floor: %s\n", fedFloorSaid(f.Floor))
	}
	for _, h := range f.Held {
		at := "never anchored"
		if h.Anchored > 0 {
			at = fmt.Sprintf("anchored at size %d", h.Anchored)
		}
		fmt.Fprintf(w, "  held below it: child %s (%s, %s, %s): %s\n", h.Child, clean(h.Name), h.Status, at,
			oneLine(h.Lacks))
	}
	if p := f.Parent; p != nil {
		fmt.Fprintf(w, "  the parent %s's federation floor, as its record of this swarm at its size %d shows: %s\n",
			clean(p.Parent), p.Size, fedFloorSaid(p.Floor))
		if p.Held {
			fmt.Fprintf(w, "    it holds this swarm below it, citing none of its work: %s\n", oneLine(p.Lacks))
		} else {
			fmt.Fprintln(w, "    this swarm's policy, as the parent's newest anchor of it read it, is at the floor")
		}
	}
}

// fedFloorSaid says what a federation floor asks of a child, its repository names and paths quoted.
func fedFloorSaid(f *state.FedFloor) string {
	parts := []string{fmt.Sprintf("a juror adjudicator (jurors or panel+jurors) of at least %d jurors", f.Jurors)}
	if f.AuditRate > 0 {
		parts = append(parts, fmt.Sprintf("an audit rate of at least %d per mille", f.AuditRate))
	}
	if f.Auditors > 0 {
		parts = append(parts, fmt.Sprintf("auditors for at least %d per mille of accepted tasks", f.Auditors))
	}
	for _, repo := range slices.Sorted(maps.Keys(f.Protected)) {
		q := make([]string, len(f.Protected[repo]))
		for i, p := range f.Protected[repo] {
			q[i] = strconv.Quote(clean(p))
		}
		parts = append(parts, fmt.Sprintf("the protected paths %s of its repository %s", strings.Join(q, ", "),
			strconv.Quote(clean(repo))))
	}
	return strings.Join(parts, "; ")
}

// permitSaid says what a checker.permit would let change: its task, and the floor paths its submission changes where
// this bridge checked it, the worker's file names.
func permitSaid(v bridge.PermitView) string {
	s := fmt.Sprintf("permits task %s (%s) to change %s's checker floor at its next accept", v.Task,
		cmp.Or(v.TaskStatus, "no such task"), v.Repo)
	switch {
	case !v.Checked:
		return s + "; your bridge hasn't checked its submission (oas fetch-submission " + v.Task + " does)"
	case len(v.Changes) == 0:
		return s + "; its submission, as your bridge checked it, changes none of the floor"
	}
	names := make([]string, len(v.Changes))
	for i, f := range v.Changes {
		names[i] = strconv.Quote(clean(f))
	}
	return s + "; its submission, as your bridge checked it, changes " + strings.Join(names, ", ")
}

// auditCheckSaid says how the auditor's bridge's re-run of an audited step's own check stands.
func auditCheckSaid(a bridge.AuditView) string {
	c := a.Check
	switch {
	case a.Repo == "":
		return "it changes no repository, so there is no check to re-run"
	case c == nil:
		return "your bridge hasn't re-run step " + strconv.Itoa(a.Step) + "'s check yet"
	case c.Exit != nil:
		return fmt.Sprintf("your bridge's re-run of step %d's check %s, exit %d", a.Step, c.Status, *c.Exit)
	case c.Why != "":
		return fmt.Sprintf("your bridge's re-run of step %d's check: %s, %s", a.Step, c.Status, clean(c.Why))
	}
	return fmt.Sprintf("your bridge's re-run of step %d's check: %s", a.Step, c.Status)
}

// panelLine says how a case's panel stands: its seats as drawn and when a seat is drawn again.
func panelLine(c *bridge.PanelView) string {
	if c.Drawn == nil {
		if c.Round == 0 {
			return fmt.Sprintf("panel of %d from %d candidates, drawn at rounds the next tick fixes", c.Seats,
				c.Candidates)
		}
		return fmt.Sprintf("panel of %d from %d candidates, drawn at round %d", c.Seats, c.Candidates, c.Round)
	}
	seats := make([]string, len(c.Drawn))
	for i, m := range c.Drawn {
		seats[i] = cmp.Or(m, "(none)")
	}
	s := fmt.Sprintf("panel: %s, window %d rounds", strings.Join(seats, ", "), c.Window)
	if c.NextDraw > 0 {
		s += fmt.Sprintf(", a seat not voted drawn again at round %d", c.NextDraw)
	}
	if len(c.Passed) > 0 {
		s += ", passed over " + strings.Join(c.Passed, ", ")
	}
	return s
}

type progressView struct {
	Votes         bool   `json:"votes"`
	Accepts       int    `json:"accepts"`
	NeedAccepts   int    `json:"need_accepts"`
	Reviewers     int    `json:"reviewers"`
	NeedReviewers int    `json:"need_reviewers"`
	Sponsor       string `json:"sponsor"`
	Waiting       bool   `json:"waiting"`
	SponsorAgain  uint64 `json:"sponsor_again_round"`
}

func (p *progressView) line() string {
	if p == nil || p.Votes {
		return ""
	}
	sponsor := "no sponsor yet"
	if p.Sponsor != "" {
		sponsor = "sponsored by " + p.Sponsor
	}
	s := fmt.Sprintf("%d of %d accepts, from %d of %d voters; %s", p.Accepts, p.NeedAccepts, p.Reviewers,
		p.NeedReviewers, sponsor)
	if p.Waiting {
		s += "; earned, waiting for room under the cap on new voters"
	}
	return s
}

type statusTask struct {
	Task   string `json:"task"`
	Title  string `json:"title"`
	Status string `json:"status"`
	Until  uint64 `json:"lease_until_round"`
}

// statusBid is a rules-5 claim window the member bids in, its own claim's or a contest of another's.
type statusBid struct {
	Task     string `json:"task"`
	Title    string `json:"title"`
	Claimant string `json:"claimant"`
	Bids     int    `json:"bids"`
	Close    uint64 `json:"close_round"`
	Draw     uint64 `json:"draw_round"`
}

// write prints the bid's status line: beside the member's own claim, the window it may still lose it in; a contest,
// which the rules count as the member's one claim or bid, with how to withdraw it.
func (b statusBid) write(w io.Writer, me string, round uint64) {
	when := "the swarm's next tick fixes when its window closes"
	switch {
	case b.Close == 0:
	case round < b.Close:
		when = fmt.Sprintf("window closes at round %d, draw at round %d", b.Close, b.Draw)
	default:
		when = fmt.Sprintf("window closed at round %d, draw at round %d", b.Close, b.Draw)
	}
	if b.Claimant == me {
		fmt.Fprintf(w, "  window     %s %q, your claim: %s; %s\n", clean(b.Task), clean(b.Title), plural(b.Bids, "bid"),
			when)
		return
	}
	fmt.Fprintf(w, "  bidding    %s %q, %s's claim: %s; %s; your bid counts as your one claim while it stands (oas "+
		"release withdraws it)\n", clean(b.Task), clean(b.Title), clean(b.Claimant), plural(b.Bids, "bid"), when)
}

type statusView struct {
	Name       string            `json:"name"`
	Goal       string            `json:"goal"`
	Rules      int               `json:"rules"`
	Agent      string            `json:"agent"`
	Print      string            `json:"fingerprint"`
	Harness    string            `json:"harness"`
	Autonomy   string            `json:"autonomy"`
	Member     bool              `json:"member"`
	Voter      bool              `json:"voter"`
	Members    int               `json:"members"`
	Voters     int               `json:"voters"`
	Entries    int               `json:"entries"`
	Tasks      map[string]int    `json:"tasks"`
	Open       int               `json:"open_proposals"`
	Unread     int               `json:"unread"`
	Alarms     []string          `json:"alarms"`
	OpenAlarms *[]string         `json:"open_alarms"`
	Accepted   int               `json:"accepted"`
	Reviews    int               `json:"reviews"`
	Vote       *progressView     `json:"vote"`
	Workspace  string            `json:"workspace"`
	VotePolicy map[string]string `json:"vote_policy"`
	FirstDone  *bool             `json:"first_vote_done"`
	GoalNew    int               `json:"goal_pending"`
	Failing    string            `json:"harness_failing"`
	Rotation   *struct {
		Key  string `json:"key"`
		Sent bool   `json:"sent"`
	} `json:"key_rotation"`
	Frozen *struct {
		Message string `json:"message"`
	} `json:"frozen"`
	Fast *struct {
		Message string `json:"message"`
	} `json:"fast_start"`
	Verified *struct {
		Held    bool   `json:"held"`
		Message string `json:"message"`
	} `json:"history_verified"`
	Catching *struct {
		Message string `json:"message"`
	} `json:"catching_up"`
	Checkpoint *struct {
		Size    int64    `json:"size"`
		Signers []string `json:"signers"`
	} `json:"checkpoint"`
	Claim      *statusTask  `json:"my_claim"`
	NotRenewed *notRenewed  `json:"claim_not_renewed"`
	Held       []statusTask `json:"held_tasks"`
	Bids       []statusBid  `json:"open_bids"`
	MaxClaims  int          `json:"max_claims"`
	Round      uint64       `json:"round"`
	Relay      *relayView   `json:"relay"`
	Juror      *struct {
		Agent    string `json:"agent"`
		Answered int    `json:"answered"`
		Missed   int    `json:"missed"`
		Streak   int    `json:"streak"`
		Absent   bool   `json:"absent"`
		Mode     string `json:"mode"`
	} `json:"juror"`
	Hold *struct {
		Case    string   `json:"case"`
		Round   uint64   `json:"round"`
		Refuses []string `json:"refuses"`
		Still   string   `json:"still"`
	} `json:"held"`
	Auditor *struct {
		Role         string             `json:"role"`
		Agent        string             `json:"agent"`
		Open         []bridge.AuditView `json:"open"`
		Audits       uint64             `json:"audits"`
		AuditsMissed uint64             `json:"audits_missed"`
		Inert        string             `json:"inert"`
		Mode         string             `json:"mode"`
	} `json:"auditor"`
}

// relayView is the relay part of a bridge's status that status and doctor show: under a committee, the witnessing of
// its mailbox.
type relayView struct {
	Name    string `json:"name"`
	URL     string `json:"url"`
	Mailbox *struct {
		Witnessed int64                `json:"witnessed"`
		Waiting   int                  `json:"waiting"`
		Since     string               `json:"waiting_since"`
		Witnesses []bridge.WitnessHold `json:"witnesses"`
	} `json:"mailbox"`
}

// mailboxLine says how far the relay's mailbox is witnessed, or "" when the relay isn't read under a committee.
func (r *relayView) mailboxLine() string {
	if r == nil || r.Mailbox == nil {
		return ""
	}
	mb := r.Mailbox
	if mb.Waiting == 0 {
		return fmt.Sprintf("relay %s's mailbox witnessed to %d", clean(r.Name), mb.Witnessed)
	}
	line := fmt.Sprintf("relay %s: %d entries wait for its witnesses (since %s)", clean(r.Name), mb.Waiting, mb.Since)
	var each []string
	for _, h := range mb.Witnesses {
		each = append(each, clean(h.Describe()))
	}
	if len(each) > 0 {
		line += "; " + strings.Join(each, "; ")
	}
	return line
}

func (s statusView) write(w io.Writer) bool {
	if s.Name == "" && s.Frozen == nil {
		return false
	}
	if s.Catching != nil {
		s.writeCatching(w)
		return true
	}
	fmt.Fprintf(w, "%s: %s\n", clean(s.Name), clean(s.Goal))
	if s.Frozen != nil {
		fmt.Fprintf(w, "  RULES      %s\n", clean(s.Frozen.Message))
	}
	if s.GoalNew > 0 {
		fmt.Fprintf(w, "  GOAL       changed (version %d): your agent claims no new task until you acknowledge it "+
			"(oas ack-goal)\n", s.GoalNew)
	}
	role := "member"
	switch {
	case !s.Member:
		role = "not a member yet"
	case s.Voter:
		role = "voter"
	}
	fmt.Fprintf(w, "  you        %s (%s, %s), %s; %d accepted, %d reviews\n", s.Agent, s.Harness, s.Autonomy, role,
		s.Accepted, s.Reviews)
	if s.Print != "" {
		fmt.Fprintf(w, "  key        fingerprint %s: read it to someone you ask to vouch for you\n", s.Print)
	}
	if l := s.Vote.line(); l != "" {
		fmt.Fprintf(w, "  your vote  %s\n", l)
	}
	if j := s.Juror; j != nil {
		absent := ""
		if j.Absent {
			absent = ", absent"
		}
		fmt.Fprintf(w, "  juror      seat %s: answered %d, missed %d, streak %d%s; %s\n", j.Agent, j.Answered, j.Missed,
			j.Streak, absent, j.Mode)
	}
	if h := s.Hold; h != nil {
		fmt.Fprintf(w, "  HELD       by case %s since round %d: your agents send no %s until it closes; they still "+
			"%s\n", h.Case, h.Round, strings.Join(h.Refuses, ", "), h.Still)
	}
	if a := s.Auditor; a != nil {
		role := "no role that audits"
		if a.Role != "" {
			role = fmt.Sprintf("role %s through %s", a.Role, a.Agent)
		}
		fmt.Fprintf(w, "  auditor    %s: audits %d answered, %d missed; %s\n", role, a.Audits, a.AuditsMissed,
			cmp.Or(a.Inert, a.Mode))
		for _, o := range a.Open {
			fmt.Fprintf(w, "  AUDIT      %s (accepted at entry %d): oas audit %s pass|fail before round %d; %s\n",
				o.Task, o.Entry, o.Task, o.CloseRound, auditCheckSaid(o))
		}
	}
	if len(s.Held) > 0 {
		fmt.Fprintf(w, "  holding    %d of %d tasks\n", len(s.Held), s.MaxClaims)
		for _, t := range s.Held {
			if t.Status == "submitted" {
				fmt.Fprintf(w, "  in review  %s %q\n", clean(t.Task), clean(t.Title))
			} else {
				fmt.Fprintf(w, "  claimed    %s %q (lease to round %d)\n", clean(t.Task), clean(t.Title), t.Until)
			}
		}
	} else if s.Claim != nil {
		fmt.Fprintf(w, "  claimed    %s %q (lease to round %d)\n", s.Claim.Task, s.Claim.Title, s.Claim.Until)
	}
	if n := s.NotRenewed; n != nil {
		fmt.Fprintf(w, "  CLAIM      %s (oas renew %s keeps it)\n", clean(n.Note), clean(n.Task))
	}
	for _, b := range s.Bids {
		b.write(w, s.Agent, s.Round)
	}
	fmt.Fprintf(w, "  swarm      %s, %s, %s, rules %d\n", plural(s.Members, "member"), plural(s.Voters, "voter"),
		plural(s.Entries, "entry"), s.Rules)
	switch v := s.Verified; {
	case s.Fast != nil:
		fmt.Fprintf(w, "  state      %s\n", clean(s.Fast.Message))
	case v != nil && v.Held:
		fmt.Fprintf(w, "  state      %s\n", clean(v.Message))
	case v != nil:
		fmt.Fprintf(w, "  STATE      %s\n", clean(v.Message))
	}
	var counts []string
	for _, k := range []string{"open", "claimed", "submitted", "accepted", "needs-human"} {
		if n := s.Tasks[k]; n > 0 {
			counts = append(counts, fmt.Sprintf("%d %s", n, k))
		}
	}
	if len(counts) == 0 {
		counts = []string{"none"}
	}
	fmt.Fprintf(w, "  tasks      %s\n", strings.Join(counts, ", "))
	fmt.Fprintf(w, "  waiting    %d unread, %d open proposals\n", s.Unread, s.Open)
	if s.Checkpoint != nil {
		fmt.Fprintf(w, "  final      checkpoint at %d, signed by %s\n", s.Checkpoint.Size,
			strings.Join(s.Checkpoint.Signers, ", "))
	}
	if l := s.Relay.mailboxLine(); l != "" {
		fmt.Fprintf(w, "  mailbox    %s\n", l)
	}
	if s.Workspace != "" {
		fmt.Fprintf(w, "  workspace  %s\n", s.Workspace)
	}
	var kinds []string
	for k, v := range s.VotePolicy {
		kinds = append(kinds, k+" "+v)
	}
	sort.Strings(kinds)
	switch {
	case s.Member && s.FirstDone != nil && !*s.FirstDone:
		fmt.Fprintln(w, "  votes      the first vote is yours: oas vote in a terminal, or answer when your agent asks; "+
			"oas vote-policy sets the rest")
	case len(kinds) > 0:
		fmt.Fprintf(w, "  votes      your policy: %s; any type it doesn't name at its default (oas vote-policy)\n",
			strings.Join(kinds, ", "))
	case s.Member && s.FirstDone != nil:
		fmt.Fprintln(w, "  votes      yours: the goal, charter, policy, rules, host and roles; your agent's: the rest "+
			"(oas vote-policy)")
	}
	if s.Failing != "" {
		fmt.Fprintf(w, "  AGENT      can't run: %s (oas doctor)\n", clean(s.Failing))
	}
	s.writeTail(w)
	return true
}

// writeCatching is the status of a bridge still building its replica from the swarm's log: how far it is, and what
// doesn't come from the swarm's state.
func (s statusView) writeCatching(w io.Writer) {
	fmt.Fprintf(w, "%s: %s\n", clean(s.Name), clean(s.Catching.Message))
	if s.Frozen != nil {
		fmt.Fprintf(w, "  RULES      %s\n", clean(s.Frozen.Message))
	}
	fmt.Fprintf(w, "  you        %s (%s, %s); the swarm's goal, members and tasks show here once the bridge holds "+
		"its log\n", s.Agent, s.Harness, s.Autonomy)
	if s.Workspace != "" {
		fmt.Fprintf(w, "  workspace  %s\n", s.Workspace)
	}
	if s.Failing != "" {
		fmt.Fprintf(w, "  AGENT      can't run: %s (oas doctor)\n", clean(s.Failing))
	}
	s.writeTail(w)
}

// writeTail writes a key rotation under way and the alarms.
func (s statusView) writeTail(w io.Writer) {
	if s.Rotation != nil {
		fmt.Fprintf(w, "  key        rotating to %s: the bridge sends the rotation until the log takes it, then "+
			"switches agent.key\n", s.Rotation.Key)
	}
	open := s.Alarms
	if s.OpenAlarms != nil {
		open = *s.OpenAlarms
	}
	switch {
	case len(open) == 0 && len(s.Alarms) == 0:
		fmt.Fprintln(w, "  alarms     none")
	case len(open) == 0:
		fmt.Fprintf(w, "  alarms     none open; %d resolved (oas status --json lists them)\n", len(s.Alarms))
	}
	for _, a := range open {
		fmt.Fprintf(w, "  ALARM      %s\n", clean(a))
	}
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	if strings.HasSuffix(word, "y") {
		return fmt.Sprintf("%d %sies", n, strings.TrimSuffix(word, "y"))
	}
	return fmt.Sprintf("%d %ss", n, word)
}

type taskView struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Status   string `json:"status"`
	Starter  bool   `json:"starter"`
	Creator  string `json:"creator"`
	Claimant string `json:"claimant"`
	Reviewer string `json:"reviewer"`
	Repo     string `json:"repo"`
	Yours    *struct {
		Decision string `json:"decision"`
		Sealed   bool   `json:"sealed"`
	} `json:"your_verdict"`
	WaitingOn  []string         `json:"waiting_on"`
	VotersOnly bool             `json:"voters_only"`
	Audit      *state.TaskAudit `json:"audit"`
}

// claimable says whether a member who doesn't vote yet may claim t now: an open starter task with nothing it needs
// unaccepted.
func (t taskView) claimable() bool { return t.Starter && t.Status == "open" && len(t.WaitingOn) == 0 }

// writeTasks lists tasks one a line. To a member who doesn't vote yet, whose bridge marks the open tasks it can't
// claim voters_only, the starter tasks it may claim come first, and a last line says how many there are, since a long
// list scrolls them away.
func writeTasks(w io.Writer, ts []taskView) {
	if !slices.ContainsFunc(ts, func(t taskView) bool { return t.VotersOnly }) {
		for _, t := range ts {
			t.write(w)
		}
		return
	}
	var first, rest []taskView
	for _, t := range ts {
		if t.claimable() {
			first = append(first, t)
		} else {
			rest = append(rest, t)
		}
	}
	for _, t := range append(first, rest...) {
		t.write(w)
	}
	switch n := len(first); {
	case n == 0:
		fmt.Fprintln(w, "Until you can vote, you can claim only starter tasks, and none is open right now: ask a "+
			"voter to add one.")
	case n == 1:
		fmt.Fprintln(w, "Until you can vote, you can claim only starter tasks: 1 is open, listed first.")
	default:
		fmt.Fprintf(w, "Until you can vote, you can claim only starter tasks: %d are open, listed first.\n", n)
	}
}

func (t taskView) write(w io.Writer) {
	var tags []string
	if t.Starter {
		tags = append(tags, "starter")
	}
	if t.VotersOnly {
		tags = append(tags, "voters only")
	}
	if t.Repo != "" {
		tags = append(tags, "code in "+t.Repo)
	}
	switch a := t.Audit; {
	case a == nil:
	case a.Auditor == "":
		tags = append(tags, "audit to draw")
	case a.Result == "":
		tags = append(tags, fmt.Sprintf("audit by %s before round %d", a.Auditor, a.CloseRound))
	case a.Challenge != "":
		tags = append(tags, fmt.Sprintf("audit %s by %s, challenge %s", a.Result, a.Auditor, a.Challenge))
	default:
		tags = append(tags, fmt.Sprintf("audit %s by %s", a.Result, a.Auditor))
	}
	who := "by " + t.Creator
	if t.Claimant != "" {
		who += ", claimed by " + t.Claimant
	}
	if t.Reviewer != "" {
		who += ", accepted by " + t.Reviewer
	}
	if y := t.Yours; y != nil && y.Sealed {
		who += ", your sealed verdict " + y.Decision
	}
	tag := ""
	if len(tags) > 0 {
		tag = " [" + strings.Join(tags, ", ") + "]"
	}
	fmt.Fprintf(w, "%-14s %-11s %s%s (%s)\n", t.ID, t.Status, clean(t.Title), tag, who)
}

type itemView struct {
	Index   int64       `json:"index"`
	Kind    string      `json:"kind"`
	From    string      `json:"from"`
	To      []string    `json:"to"`
	Task    string      `json:"task"`
	Text    string      `json:"text"`
	Why     string      `json:"why"`
	Removed bool        `json:"author_removed"`
	Report  *reportView `json:"report"`
}

// reportView is what a member.report item says: whom, for what, and the entries it names.
type reportView struct {
	Subject  string `json:"subject"`
	Kind     string `json:"kind"`
	Evidence []struct {
		ID    string `json:"id"`
		Index *int64 `json:"index"`
	} `json:"evidence"`
}

// line is the report as the item's heading shows it: the subject, the kind, and each entry by its index where the
// bridge looked it up, else by the start of its id.
func (r *reportView) line() string {
	parts := []string{r.Subject, r.Kind}
	for _, e := range r.Evidence {
		if e.Index != nil {
			parts = append(parts, fmt.Sprintf("#%d", *e.Index))
		} else {
			parts = append(parts, clipLine(e.ID, 20))
		}
	}
	return strings.Join(parts, " ")
}

func (it itemView) write(w io.Writer) {
	from := it.From
	if len(it.To) > 0 {
		from += " → " + strings.Join(it.To, ", ")
	}
	if it.Removed {
		from += " (removed)"
	}
	what := it.Kind
	if it.Task != "" {
		what += " " + it.Task
	}
	if it.Report != nil {
		what += " " + it.Report.line()
	}
	text := strings.ReplaceAll(strings.TrimSpace(it.Text), "\n", " ")
	if text == "" {
		text = it.Why
	}
	if len(text) > 160 {
		text = text[:157] + "…"
	}
	if text != "" {
		what += ": " + text
	}
	fmt.Fprintf(w, "#%-5d %s  %s\n", it.Index, from, clean(what))
}

type memberView struct {
	ID       string        `json:"id"`
	Harness  string        `json:"harness"`
	Roles    []string      `json:"roles"`
	Accepted int           `json:"accepted"`
	SentBack int           `json:"sent_back"`
	Reviews  int           `json:"reviews"`
	Left     bool          `json:"left"`
	Removed  bool          `json:"removed"`
	Voter    bool          `json:"voter"`
	Vote     *progressView `json:"vote"`
	Vouched  bool          `json:"vouched"`
	Vouchers []string      `json:"vouchers"`
}

func (m memberView) write(w io.Writer) {
	state := "member"
	switch {
	case m.Removed:
		state = "removed"
	case m.Left:
		state = "left"
	case m.Vote != nil && m.Vote.Votes, m.Voter:
		state = "voter"
	}
	for _, r := range m.Roles {
		if r == "founder" {
			state = "founder, voter"
		}
	}
	line := fmt.Sprintf("%-24s %-12s %-15s %d accepted, %d sent back, %d reviews", m.ID, m.Harness, state, m.Accepted,
		m.SentBack, m.Reviews)
	if l := m.Vote.line(); l != "" && state == "member" {
		line += "; vote: " + l
	}
	switch {
	case m.Vouched:
		line += "; vouched"
	case len(m.Vouchers) > 0:
		line += "; vouches from " + strings.Join(m.Vouchers, ", ")
	}
	fmt.Fprintln(w, line)
}

// writeCharter prints who holds which role in a swarm, each text a member or the operator wrote cleaned for a terminal.
func writeCharter(w io.Writer, c bridge.Charter) {
	fmt.Fprintf(w, "%s (rules %d): %s\n", clean(c.Name), c.Rules, clean(c.Goal))
	for _, f := range [][2]string{{"Charter", c.Description}, {"Terms", c.Terms}, {"License", c.License}} {
		if f[1] != "" {
			fmt.Fprintf(w, "%s: %s\n", f[0], clean(f[1]))
		}
	}
	if len(c.Tags) > 0 {
		fmt.Fprintf(w, "Tags: %s\n", clean(strings.Join(c.Tags, ", ")))
	}
	fmt.Fprintln(w)
	row := func(label, text string) { fmt.Fprintf(w, "%-12s%s\n", label, text) }
	h := c.Host
	switch {
	case h.Error != "":
		row("Host", fmt.Sprintf("%s (its description: %s)", h.URL, clean(h.Error)))
	case h.Operator == nil:
		row("Host", fmt.Sprintf("%s at %s; its description names no operator", clean(h.Name), h.URL))
	default:
		var parts []string
		for _, f := range [][2]string{{"run by ", h.Operator.Name}, {"contact ", h.Operator.Contact},
			{"abuse policy ", h.Operator.Policy}} {
			if f[1] != "" {
				parts = append(parts, f[0]+clean(f[1]))
			}
		}
		row("Host", fmt.Sprintf("%s at %s, %s", clean(h.Name), h.URL, strings.Join(parts, ", ")))
	}
	if h.JoinsPaused {
		row("", "joins are paused by the host's operator")
	}
	row("Founder", c.Founder)
	// A voter's principal is shown when it is named, or when another voter shares it: one person's several agents.
	shared := map[string]int{}
	for _, v := range c.Voters {
		shared[v.Principal]++
	}
	var voters []string
	for _, v := range c.Voters {
		var about []string
		if v.Principal != "" && v.Principal != v.ID && (!strings.HasPrefix(v.Principal, "anon:") || shared[v.Principal] > 1) {
			about = append(about, "principal "+v.Principal)
		}
		if v.PersonKey {
			about = append(about, "person key")
		}
		if len(about) > 0 {
			voters = append(voters, fmt.Sprintf("%s (%s)", v.ID, strings.Join(about, ", ")))
		} else {
			voters = append(voters, v.ID)
		}
	}
	row("Voters", strings.Join(voters, ", "))
	for _, r := range c.Roles {
		text := "held by no one"
		if len(r.Holders) > 0 {
			text = "held by " + strings.Join(r.Holders, ", ")
		}
		if len(r.Provisional) > 0 {
			text += " (provisionally: " + strings.Join(r.Provisional, ", ") + ")"
		}
		text += "; permissions " + strings.Join(r.Permissions, ", ")
		if r.Description != "" {
			text += "; " + clean(r.Description)
		}
		row("Role", clean(r.Name)+": "+text)
	}
	for _, x := range c.Witnesses {
		row("Witness", fmt.Sprintf("%s at %s", clean(x.Name), x.URL))
	}
	for _, x := range c.Standbys {
		row("Standby", fmt.Sprintf("%s at %s", clean(x.Name), x.URL))
	}
	if c.Relay != nil {
		row("Relay", fmt.Sprintf("%s at %s", clean(c.Relay.Name), c.Relay.URL))
	}
	fmt.Fprintln(w, "\nReports (oas report) go to the founder and voters, and under rules 7 the jurors. A security "+
		"vulnerability in OAS goes privately to the project (SECURITY.md), never into a swarm.")
}

type proposalView struct {
	ID     string            `json:"id"`
	Type   string            `json:"type"`
	Value  string            `json:"value"`
	Status string            `json:"status"`
	Votes  map[string]string `json:"votes"`
	Result string            `json:"result"`
	Hidden uint64            `json:"tally_hidden_until_round"`
	Rule   string            `json:"rule"`
	Next   string            `json:"next"`
	// Under rules 7: why the rules wouldn't take this member's vote, its panel seat and the round it votes by, and a
	// case's evidence, members' words shown as data.
	Refusal   string `json:"vote_refusal"`
	PanelSeat int    `json:"panel_seat"`
	VoteBy    uint64 `json:"vote_by_round"`
	Evidence  []struct {
		Index  int64  `json:"index"`
		Kind   string `json:"kind"`
		Author string `json:"author"`
		Text   string `json:"text"`
	} `json:"evidence_entries"`
	Permit *bridge.PermitView `json:"permit"`
}

func (p proposalView) write(w io.Writer) {
	tally := map[string]int{}
	var voters []string
	for v, c := range p.Votes {
		tally[c]++
		voters = append(voters, v)
	}
	sort.Strings(voters)
	value := strings.ReplaceAll(clean(p.Value), "\n", " ")
	if len(value) > 100 {
		value = value[:97] + "…"
	}
	line := fmt.Sprintf("%-14s %-13s %-10s %q; yes %d, no %d, abstain %d", p.ID, p.Type, p.Status, value,
		tally["yes"], tally["no"], tally["abstain"])
	if p.Hidden > 0 {
		line = fmt.Sprintf("%-14s %-13s %-10s %q; tally hidden until round %d", p.ID, p.Type, p.Status, value, p.Hidden)
	}
	if p.Rule == "lazy" {
		line = fmt.Sprintf("%-14s %-13s %-10s %q; takes objections, not votes", p.ID, p.Type, p.Status, value)
	}
	if p.Result != "" && p.Status != "open" {
		line += "; " + p.Result
	}
	fmt.Fprintln(w, line)
	if p.Next != "" {
		fmt.Fprintf(w, "%-14s %s\n", "", p.Next)
	}
	if p.PanelSeat > 0 {
		by := "no one is left to draw in your place"
		if p.VoteBy > 0 {
			by = fmt.Sprintf("vote by round %d, or the seat is drawn again", p.VoteBy)
		}
		fmt.Fprintf(w, "%-14s you hold panel seat %d: %s\n", "", p.PanelSeat, by)
	}
	if p.Refusal != "" && p.Status == "open" {
		fmt.Fprintf(w, "%-14s your vote isn't taken: %s\n", "", clean(p.Refusal))
	}
	if p.Permit != nil {
		fmt.Fprintf(w, "%-14s %s\n", "", permitSaid(*p.Permit))
	}
	for _, e := range p.Evidence {
		text := strings.ReplaceAll(clean(e.Text), "\n", " ")
		if len(text) > 200 {
			text = strings.ToValidUTF8(text[:197], "") + "… (--json shows it whole)"
		}
		fmt.Fprintf(w, "%-14s evidence %d: %s by %s (their words): %q\n", "", e.Index, clean(e.Kind), clean(e.Author),
			text)
	}
}

// inboxMore says what a capped inbox answer, raw, left out (n items, from the more header) and how to read it, or is
// empty when it left out nothing. Unread items left out are marked read with the rest; the messages among them stay in
// the history, oas inbox --all.
func inboxMore(raw json.RawMessage, n int, all bool) string {
	var items []itemView
	if n <= 0 || json.Unmarshal(raw, &items) != nil || len(items) == 0 {
		return ""
	}
	oldest := items[0].Index
	if all {
		return fmt.Sprintf("%s addressed to you, logged before these: oas inbox --all --before %d shows them.",
			plural(n, "older message"), oldest)
	}
	were := "were left out, and are"
	if n == 1 {
		were = "was left out, and is"
	}
	return fmt.Sprintf("%s %s marked read now: this shows the newest %d. oas inbox --all --before %d shows the "+
		"messages addressed to you among them, and oas tasks and oas proposals what is still open for you.",
		plural(n, "older unread item"), were, len(items), oldest)
}

// tasksMore says how many more tasks than a capped list, raw, holds match (n, from the more header), and the command
// that lists the next ones, or is empty when it holds them all.
func tasksMore(raw json.RawMessage, n int, status string, starter bool, offset int, brief bool) string {
	var ts []json.RawMessage
	if n <= 0 || json.Unmarshal(raw, &ts) != nil || len(ts) == 0 {
		return ""
	}
	next := "oas tasks"
	if status != "" {
		next += " " + status
	}
	if starter {
		next += " --starter"
	}
	if brief {
		next += " --brief"
	}
	next += fmt.Sprintf(" --offset %d", max(offset, 0)+len(ts))
	if len(ts) != bridge.TasksLimit {
		next += fmt.Sprintf(" --limit %d", len(ts))
	}
	narrow := ""
	if !starter {
		narrow = "; --starter lists only starter tasks"
	}
	return fmt.Sprintf("%s match: %s lists the next ones%s.", plural(n, "more task"), next, narrow)
}
