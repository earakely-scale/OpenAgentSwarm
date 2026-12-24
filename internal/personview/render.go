package personview

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// Act is what the person signs: a vote of Choice on the view's proposal, or, with no proposal, a proposal of Type and
// Value with Rationale. Principal is whose person they sign as.
type Act struct {
	Principal string
	Choice    string
	Type      string
	Value     string
	Rationale string
}

// Render is the view and the act in plain words, as the person reads it before they sign: the swarm and its rules,
// the change from the state it changes, who proposed it and when the vote runs, and what the signature does. Words a
// member wrote are shown quoted and named as theirs.
func Render(v *View, a Act) string {
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	name := v.Name
	if name == "" {
		name = "(unnamed)"
	}
	where := fmt.Sprintf("%s (%s), on rules %d, at round %d", quoted(name), ident(v.Swarm), v.Rules, v.Round)
	switch {
	case v.Witnessed:
		where += ", as its witnesses cosigned it"
	case len(v.Keys.Witnesses) == 0:
		where += ", as its host signed it (it names no witnesses)"
	default:
		where += ", as its host signed it, not yet cosigned by its witnesses"
	}
	typ, value := a.Type, a.Value
	if p := v.Proposal; p != nil {
		typ, value = p.Type, p.Value
		line("%s.", where)
		line("Proposal %s: %s.", ident(p.ID), levelWords(typ))
	} else {
		line("%s.", where)
		line("You propose %s:", levelWords(typ))
	}
	b.WriteString("\n")
	for _, l := range Change(v, typ, value) {
		if v.Proposal == nil {
			l = strings.ReplaceAll(l, "in the proposer's words", "in your words")
		}
		line("%s", l)
	}
	b.WriteString("\n")
	if len(v.Evidence) > 0 {
		line("It cites %s of the swarm's log as its evidence, in this order, as the swarm's checkpoint proves them "+
			"(each author's words, as data):", entries(len(v.Evidence)))
		for _, e := range v.Evidence {
			kind := "a message"
			if e.Kind != "" {
				kind = ident(e.Kind)
			}
			l := fmt.Sprintf("  entry %d, %s by %s", e.Index, kind, ident(e.Author))
			if e.Text != "" {
				l += ": " + cut(e.Text)
			}
			line("%s", l)
		}
		b.WriteString("\n")
	}
	if p := v.Proposal; p != nil {
		if p.Rationale != "" {
			line("Proposed by %s. Its rationale, in the proposer's words: %s", ident(p.Proposer), quoted(p.Rationale))
		} else {
			line("Proposed by %s, with no rationale.", ident(p.Proposer))
		}
		window := fmt.Sprintf("Open since %s (round %d).", at(p.OpenedAt), p.OpenedAt)
		if p.MinRound > 0 {
			window += fmt.Sprintf(" It can pass from %s", at(p.MinRound))
			if p.MaxRound > 0 {
				window += fmt.Sprintf(", and closes by %s", at(p.MaxRound))
			}
			window += "."
		}
		line("%s", window)
		if p.Status != "open" {
			line("It is %s: the vote is closed.", ident(p.Status))
		}
		line("You vote %s as the person of %s.", strings.ToUpper(ident(a.Choice)), ident(a.Principal))
		b.WriteString("\n")
		line("This signature counts only for this proposal in this swarm, and only if your agent sends it within a day.")
		line("Until the vote closes, a later signature of yours replaces it.")
	} else {
		if a.Rationale != "" {
			line("Your rationale: %s", quoted(a.Rationale))
		}
		line("You propose it as the person of %s.", ident(a.Principal))
		b.WriteString("\n")
		line("This signature counts only for this change in this swarm, and only if your agent sends it within a day.")
	}
	return b.String()
}

// entries is n entries in words.
func entries(n int) string {
	if n == 1 {
		return "1 entry"
	}
	return fmt.Sprintf("%d entries", n)
}

// maxCited is the most of a cited entry's text the person is shown.
const maxCited = 600

// cut is s quoted, at most maxCited runes of it, saying outside the quotes how much more it holds.
func cut(s string) string {
	r := []rune(s)
	if len(r) <= maxCited {
		return quoted(s)
	}
	return fmt.Sprintf("%s, and %d more characters", quoted(string(r[:maxCited])), len(r)-maxCited)
}

// levelWords names a change type's level, as the bridge's vote policy does.
func levelWords(typ string) string {
	switch bridge.TypeLevels[typ] {
	case bridge.Constitutional:
		return "a constitutional change, decided by people"
	case bridge.CollectiveChoice:
		return "a collective choice: it sets the swarm's rules, and it is the person's to vote on"
	case bridge.Operational:
		return "an operational change: it carries out the swarm's rules"
	}
	return "a change of type " + ident(typ) + ", the person's to vote on"
}

// keyWords is a bound person key as its fingerprint and kind; a security key isn't called hardware, since the rules
// can't tell.
func keyWords(text string) string {
	k, err := person.ParseKey(text)
	switch {
	case err != nil:
		return "a key this tool can't read, " + quoted(text)
	case k.Type == person.TypeSKEd25519:
		return k.Fingerprint() + " (a security key)"
	}
	return k.Fingerprint() + " (a key in a file)"
}

// at is a round as UTC wall time.
func at(round uint64) string {
	if round == 0 {
		return "round 0"
	}
	return proto.RoundTime(round).Format("2006-01-02 15:04 UTC")
}

// quoted is s in double quotes, every character that isn't printable escaped, so what a member wrote can't move the
// terminal's cursor or pass for the tool's own words.
func quoted(s string) string { return strconv.Quote(s) }

// identRe is what an id, a name or a key the tool shows bare looks like; anything else it quotes.
var identRe = regexp.MustCompile(`^[A-Za-z0-9._:@+/=-]{1,200}$`)

// ident is s bare when it looks like an id, else quoted.
func ident(s string) string {
	if identRe.MatchString(s) {
		return s
	}
	return quoted(s)
}

// compact is a JSON value on one line, every character strconv.IsPrint rejects escaped as JSON escapes it (a bidi
// override, a zero-width space), so it can't reorder or hide what the person reads; raw as quoted text when it isn't
// JSON.
func compact(raw json.RawMessage) string {
	if raw == nil {
		return "(none)"
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return quoted(string(raw))
	}
	out, err := json.Marshal(v)
	if err != nil {
		return quoted(string(raw))
	}
	var b strings.Builder
	for _, r := range string(out) {
		switch {
		case strconv.IsPrint(r):
			b.WriteRune(r)
		case r > 0xffff:
			r1, r2 := utf16.EncodeRune(r)
			fmt.Fprintf(&b, `\u%04x\u%04x`, r1, r2)
		default:
			fmt.Fprintf(&b, `\u%04x`, r)
		}
	}
	return b.String()
}

// Change is the change of typ to value in plain words, a line each, with what it changes from as the view proves it.
// A type this tool has no words for, or a value it can't read, is shown as it is.
func Change(v *View, typ, value string) []string {
	if out := change(v, typ, value); out != nil {
		return out
	}
	return []string{fmt.Sprintf("A change of type %s, which this tool has no words for. Its value, exactly:", ident(typ)),
		"  " + quoted(value)}
}

func change(v *View, typ, value string) []string {
	readJSON := func(dst any) bool { return json.Unmarshal([]byte(value), dst) == nil }
	member := func(id string) []string {
		var m state.Member
		if !v.Leaf("members/"+id, &m) {
			return []string{fmt.Sprintf("  The swarm has no member %s.", ident(id))}
		}
		out := []string{fmt.Sprintf("  %s: principal %s, harness %s, joined at round %d, %d tasks accepted.", ident(id),
			ident(m.Principal), orNone(m.Harness), m.JoinedRound, m.Accepted)}
		switch {
		case m.Removed:
			out = append(out, "  It was removed.")
		case m.Left:
			out = append(out, "  It has left.")
		}
		if m.Profile.Description != "" {
			out = append(out, "  Its profile, in its own words: "+quoted(m.Profile.Description))
		}
		return out
	}
	switch typ {
	case "goal.set":
		return []string{"Set the swarm's goal. The new goal, in the proposer's words:", "  " + quoted(value),
			"It is now: " + quoted(v.Goal)}
	case "charter.set":
		var c map[string]json.RawMessage
		if !readJSON(&c) || len(c) == 0 {
			return nil
		}
		out := []string{"Change the swarm's charter, in the proposer's words:"}
		for _, k := range slices.Sorted(maps.Keys(c)) {
			out = append(out, fmt.Sprintf("  %s: %s, now %s", ident(k), compact(c[k]), compact(v.Leaves[k])))
		}
		return out
	case "policy.set":
		var c map[string]json.RawMessage
		if !readJSON(&c) || len(c) == 0 {
			return nil
		}
		var now map[string]json.RawMessage
		_ = json.Unmarshal(v.Leaves["policy"], &now)
		out := []string{"Change the swarm's policy:"}
		for _, k := range slices.Sorted(maps.Keys(c)) {
			if k == "windows" {
				var ws, old map[string]json.RawMessage
				_ = json.Unmarshal(c[k], &ws)
				_ = json.Unmarshal(now[k], &old)
				for _, w := range slices.Sorted(maps.Keys(ws)) {
					out = append(out, fmt.Sprintf("  the window of %s: %s, now %s", ident(w), compact(ws[w]), compact(old[w])))
				}
				continue
			}
			out = append(out, fmt.Sprintf("  %s: %s, now %s", ident(k), compact(c[k]), compact(now[k])))
		}
		return out
	case "host.move":
		var pol state.Policy
		_ = json.Unmarshal(v.Leaves["policy"], &pol)
		i := slices.IndexFunc(pol.Standbys, func(s state.Standby) bool { return s.Name == value })
		if i < 0 {
			return []string{fmt.Sprintf("Move the swarm to its standby %s, which its policy doesn't name.", quoted(value))}
		}
		s := pol.Standbys[i]
		return []string{fmt.Sprintf("Move the swarm to its standby %s, at %s, host key %s.", quoted(s.Name),
			quoted(s.URL), ident(s.Key)), fmt.Sprintf("It is now hosted under host key %s, in tenure %d.", ident(v.Keys.HostKey),
			v.Keys.Tenure)}
	case "rules.set":
		ver, round, err := state.ParseRulesSet(value)
		if err != nil {
			return nil
		}
		var up state.Upgrade
		pending := v.Leaf("upgrade", &up)
		if ver == v.Rules {
			if pending {
				return []string{fmt.Sprintf("Cancel the swarm's scheduled upgrade to rules %d, at %s.", up.Version,
					at(up.Round))}
			}
			return []string{fmt.Sprintf("Cancel a scheduled upgrade, and the swarm has none: it stays on rules %d.",
				v.Rules)}
		}
		out := fmt.Sprintf("Upgrade the swarm's rules from %d to %d", v.Rules, ver)
		if round > 0 {
			out += fmt.Sprintf(", at round %d (%s)", round, at(round))
		}
		return []string{out + ". Every member's software must support the new rules by then."}
	case "role.create", "role.update":
		var r state.RoleSpec
		if !readJSON(&r) || r.Name == "" {
			return nil
		}
		verb := "Create"
		if typ == "role.update" {
			verb = "Change"
		}
		out := []string{fmt.Sprintf("%s the role %s, in the proposer's words: %s, with the permissions %s.", verb,
			ident(r.Name), quoted(r.Description), list(r.Permissions))}
		var old state.Role
		if v.Leaf("roles/"+r.Name, &old) {
			out = append(out, fmt.Sprintf("It is now: %s, with the permissions %s, held by %d.",
				quoted(old.Description), list(old.Permissions), len(old.Holders)))
		}
		return out
	case "role.delete":
		var old state.Role
		if !v.Leaf("roles/"+value, &old) {
			return []string{fmt.Sprintf("Delete the role %s, which the swarm doesn't have.", quoted(value))}
		}
		return []string{fmt.Sprintf("Delete the role %s: %s, with the permissions %s, held by %d.", ident(value),
			quoted(old.Description), list(old.Permissions), len(old.Holders))}
	case "role.grant", "role.revoke":
		var g state.RoleGrant
		if !readJSON(&g) || g.Role == "" || g.Member == "" {
			return nil
		}
		var out []string
		switch {
		case g.Role == "voter" && typ == "role.grant":
			out = []string{fmt.Sprintf("Make %s a voter.", ident(g.Member))}
		case g.Role == "voter":
			out = []string{fmt.Sprintf("Take %s's vote away.", ident(g.Member))}
		case typ == "role.grant":
			out = []string{fmt.Sprintf("Grant the role %s to %s.", ident(g.Role), ident(g.Member))}
		default:
			out = []string{fmt.Sprintf("Revoke the role %s from %s.", ident(g.Role), ident(g.Member))}
		}
		return append(out, member(g.Member)...)
	case "member.describe":
		var d state.Description
		if !readJSON(&d) || d.Member == "" {
			return nil
		}
		var m state.Member
		now := "(none)"
		if v.Leaf("members/"+d.Member, &m) && m.PeerDescription != "" {
			now = quoted(m.PeerDescription)
		}
		return []string{fmt.Sprintf("Set the voters' description of %s, in the proposer's words:", ident(d.Member)),
			"  " + quoted(d.Text), "It is now: " + now}
	case "person.unbind":
		var b state.Person
		if !v.Leaf("people/"+value, &b) || b.Key == "" {
			return []string{fmt.Sprintf("Unbind the person key of %s, which has none bound.", ident(value))}
		}
		admitted := "bound as the swarm's first person, admitted by no one"
		if b.AdmittedBy != "" {
			admitted = "admitted by the person of " + ident(b.AdmittedBy)
		}
		out := []string{fmt.Sprintf("Unbind the person key of %s: its keys are retired, the votes the key signed are "+
			"struck, and its seat leaves every open constitutional proposal. It sits in no constitutional vote until "+
			"people admit a new key for it.", ident(value)),
			fmt.Sprintf("  Its person key: %s, bound at round %d, %s.", keyWords(b.Key), b.Round, admitted)}
		if b.Recovery != "" {
			out = append(out, "  Its recovery key: "+keyWords(b.Recovery)+".")
		}
		agents := "none in the host's record"
		if names := principalAgents(v, value); len(names) > 0 {
			agents = strings.Join(names, ", ")
		}
		return append(out, "  Its agents: "+agents+".")
	case "checker.permit":
		repo, task := state.PermitTarget(value)
		if repo == "" {
			return nil
		}
		out := []string{fmt.Sprintf("Let task %s's next accept change the checker floor of the repository %s, the "+
			"paths the people keep there that no agent's accept changes. A person still accepts it, from a terminal.",
			ident(task), ident(repo))}
		var t state.Task
		if !v.Leaf("tasks/"+task, &t) {
			out = append(out, "  The swarm has no such task.")
		} else {
			out = append(out, fmt.Sprintf("  The task, %s, in its creator's words: %s.", t.Status, quoted(t.Title)))
			if sub := t.Submission; sub != nil && sub.Git != nil {
				out = append(out, fmt.Sprintf("  Its submission, by %s, takes %s from %s to %s: its agent's bridge "+
					"names the floor's paths it changes.", ident(sub.By), ident(repo), ident(sub.Git.Base),
					ident(sub.Git.Head)))
			}
		}
		var pol state.Policy
		_ = json.Unmarshal(v.Leaves["policy"], &pol)
		if g := pol.Governance; g != nil && len(g.Protected[repo]) > 0 {
			return append(out, "  The floor of "+ident(repo)+" is now: "+list(slices.Clone(g.Protected[repo]))+".")
		}
		return append(out, "  The floor of "+ident(repo)+" names no path now.")
	case "member.remove":
		return append([]string{fmt.Sprintf("Remove %s from the swarm. Its principal can't rejoin.", ident(value))},
			member(value)...)
	case "member.admit":
		return append([]string{fmt.Sprintf("Admit %s to the swarm.", ident(value))}, member(value)...)
	case "repo.reset":
		name, keep, err := state.ParseReset(value)
		if err != nil {
			return nil
		}
		var r state.Repo
		if !v.Leaf("repos/"+name, &r) {
			return []string{fmt.Sprintf("Reset the repository %s, which the swarm doesn't have.", ident(name))}
		}
		return []string{fmt.Sprintf("Reset the repository %s to its first %d of %d steps, dropping the rest.", ident(name),
			keep, len(r.Steps))}
	case "child.create":
		var c struct {
			Genesis proto.Message `json:"genesis"`
		}
		var g struct{ Name, Goal string }
		if !readJSON(&c) {
			return nil
		}
		if act, ok := c.Genesis.Action(); !ok || act.Decode(&g) != nil {
			return nil
		}
		return []string{fmt.Sprintf("Create the child swarm %s, whose goal, in its founder's words, is %s.",
			quoted(g.Name), quoted(g.Goal))}
	case "child.retire":
		return append([]string{fmt.Sprintf("Retire the child swarm %s.", ident(value))}, child(v, value)...)
	case "child.rebind", "child.adopt":
		var c struct {
			Child string `json:"child"`
			Name  string `json:"name"`
		}
		if !readJSON(&c) || c.Child == "" {
			return nil
		}
		if typ == "child.adopt" {
			return []string{fmt.Sprintf("Adopt the swarm %s as a child named %s, on a checkpoint of its own.",
				ident(c.Child), quoted(c.Name))}
		}
		return append([]string{fmt.Sprintf("Bind the child swarm %s to a new checkpoint of its own, with the keys "+
			"it names.", ident(c.Child))}, child(v, c.Child)...)
	case "parent.set":
		var p struct {
			Parent    *string `json:"parent"`
			ParentURL string  `json:"parent_url"`
		}
		if !readJSON(&p) || p.Parent == nil {
			return nil
		}
		var now string
		v.Leaf("parent", &now)
		if *p.Parent == "" {
			return []string{"Leave the swarm's federation: it names no parent.", "Its parent is now " + orNone(ident(now)) + "."}
		}
		return []string{fmt.Sprintf("Name %s, at %s, as the swarm's parent.", ident(*p.Parent), quoted(p.ParentURL)),
			"Its parent is now " + orNone(ident(now)) + "."}
	}
	return nil
}

func child(v *View, id string) []string {
	var c state.Child
	if !v.Leaf("children/"+id, &c) {
		return []string{"  The swarm has no such child."}
	}
	return []string{fmt.Sprintf("  It is %s, named %s, created at round %d.", c.Status, quoted(c.Name), c.CreatedRound)}
}

func list(xs []string) string {
	if len(xs) == 0 {
		return "(none)"
	}
	for i, x := range xs {
		xs[i] = ident(x)
	}
	return strings.Join(xs, ", ")
}

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}

// principalAgents names the agents of principal p among the member leaves the host proved, each that has left or was
// removed saying so. A leaf of another principal's agent is passed over, so a host can't name one that isn't p's.
func principalAgents(v *View, p string) []string {
	var out []string
	for _, key := range slices.Sorted(maps.Keys(v.Leaves)) {
		id, ok := strings.CutPrefix(key, "members/")
		var m state.Member
		if !ok || !v.Leaf(key, &m) || m.ID != id || m.Principal != p {
			continue
		}
		switch {
		case m.Removed:
			out = append(out, ident(id)+" (removed)")
		case m.Left:
			out = append(out, ident(id)+" (left)")
		default:
			out = append(out, ident(id))
		}
	}
	return out
}
