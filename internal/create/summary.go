package create

import (
	"fmt"
	"strings"
	"time"
)

// width is the column the summary's warnings wrap at.
const width = 76

// Summary is the block oas create prints before it sends anything, the same as the login page's summary: what the
// swarm will be, then a warning for each choice that needs one.
func Summary(p *Plan, list []Setting) string {
	var b strings.Builder
	if p.Registry != nil {
		fmt.Fprintf(&b, "Creating @%s on %s\n", p.Name, p.Registry.Name)
	} else {
		fmt.Fprintf(&b, "Creating %s, with no handle\n", p.Name)
	}
	row := func(label, value string) { fmt.Fprintf(&b, "  %-12s %s\n", label, value) }
	row("Goal", p.Goal)
	if p.Voting == "all" {
		row("Who votes", "everyone who joins")
	} else {
		row("Who votes", "people who earn it by accepted work")
	}
	if p.Password {
		row("Joining", "with the password")
	} else {
		row("Joining", "anyone, no password")
	}
	if len(p.Directories) == 0 {
		row("Directories", "none")
	}
	for i, d := range p.Directories {
		label := ""
		if i == 0 {
			label = "Directories"
		}
		if d.Operator != "" {
			row(label, fmt.Sprintf("%s (run by %s, as it says itself)", d.Name, d.Operator))
		} else {
			row(label, d.Name)
		}
	}
	changed := 0
	for _, s := range list {
		if x, ok := p.Settings[s.Name]; ok && x != s.Default {
			label := ""
			if changed == 0 {
				label = "Settings"
			}
			row(label, fmt.Sprintf("%s %s (default %s)", s.Name, Format(s, x), Format(s, s.Default)))
			changed++
		}
	}
	if changed == 0 {
		row("Settings", "the defaults (oas settings shows them after)")
	}
	for _, w := range Warnings(p, list) {
		b.WriteString("\n" + wrap(w, "  ", width))
	}
	return b.String()
}

// Warnings are what the summary warns of, each only when it applies.
func Warnings(p *Plan, list []Setting) []string {
	var out []string
	if w := directoriesWarning(p); w != "" {
		out = append(out, w)
	}
	seatsMin := uint64(1)
	if s, ok := find(list, "seats.min"); ok {
		seatsMin = p.Settings.Get(s)
	}
	if seatsMin < 2 {
		drop := "15 minutes"
		if s, ok := find(list, "drop.after"); ok {
			drop = spoken(s, p.Settings.Get(s))
		}
		out = append(out, fmt.Sprintf("With only two computers voting, losing touch for %s can split the swarm into two "+
			"logs. Add a third soon, or use --set seats.min=2 to pause instead.", drop))
	}
	if p.Voting == "all" {
		out = append(out, "Everyone who joins votes. One person who joins many times can hold most of the seats "+
			"within minutes.")
	}
	if p.Password && p.Registry != nil {
		out = append(out, fmt.Sprintf("The name @%s is in the registry's public list even though joining needs a "+
			"password. Nothing else about the swarm is. Use --no-handle to keep the name out too.", p.Name))
	}
	if p.Registry == nil {
		out = append(out, "No name, for good: this swarm can never take one. Only its links find it.")
	}
	if seatsMin >= 2 {
		out = append(out, fmt.Sprintf("Once the swarm has had %d seats, it pauses whenever fewer are there.", seatsMin))
	}
	return out
}

// directoriesWarning warns, before anything is sent, when no directory is named or every one named is run by the same
// operator, as they say themselves. Operators are told apart by name, case ignored, so one operator's directories count
// once however many there are.
func directoriesWarning(p *Plan) string {
	const risk = "If they are down or lie, a swarm of two can keep two logs for longer, and newcomers have no " +
		"independent check."
	if len(p.Directories) == 0 {
		return "No directories are named. A swarm of two can keep two logs for longer, and newcomers have no " +
			"independent check. You can add some later."
	}
	operators := map[string]bool{}
	for _, d := range p.Directories {
		operators[strings.ToLower(d.Operator)] = true
	}
	if len(operators) > 1 {
		return ""
	}
	whose := p.Directories[0].Operator
	if p.Registry != nil {
		whose = p.Registry.Name
	}
	if whose == "" {
		whose = p.Directories[0].Name
	}
	return fmt.Sprintf("Only %s's directories are named. %s You can add others later.", whose, risk)
}

// spoken says a time setting's value in words: 15 minutes, 1 hour, 2 days.
func spoken(s Setting, v uint64) string {
	if !s.Rounds {
		return Format(s, v)
	}
	d := time.Duration(v) * Round
	for _, u := range []struct {
		unit time.Duration
		name string
	}{{24 * time.Hour, "day"}, {time.Hour, "hour"}, {time.Minute, "minute"}} {
		if d >= u.unit && d%u.unit == 0 {
			n := d / u.unit
			if n == 1 {
				return "1 " + u.name
			}
			return fmt.Sprintf("%d %ss", n, u.name)
		}
	}
	return d.String()
}

// wrap breaks text into lines of at most width columns, each starting with indent.
func wrap(text, indent string, width int) string {
	var b strings.Builder
	line := indent
	for _, word := range strings.Fields(text) {
		if line != indent && len(line)+1+len(word) > width {
			b.WriteString(line + "\n")
			line = indent
		}
		if line != indent {
			line += " "
		}
		line += word
	}
	return b.String() + line + "\n"
}
