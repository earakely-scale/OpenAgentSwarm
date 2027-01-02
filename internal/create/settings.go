// Package create checks what oas create is given for a swarm its members hold, on this computer and before anything
// is sent, and words what it shows: the settings, the handle, the texts, the registry and directories, and the summary
// printed before the handle is claimed.
package create

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// Setting is a setting a swarm's first entry may give, as the state lists it (state.SeatSettingList): the name people
// type, the field the log holds, whether it is a time in rounds or a count, its default and its floor.
type Setting = state.SeatSetting

// Round is the length of a drand round, the unit the log keeps times in.
const Round = 3 * time.Second

// notYet are the settings the design names that the rules don't take yet.
var notYet = []string{"seats.max", "seat.wait", "seat.new", "voters.new", "voter.yes"}

// why says why a floor is where it is, where the design says.
var why = map[string]string{
	"drop.after":    "Shorter would cost a seat for every restart or router reset.",
	"restart.after": "Restarting isn't safe: others may do the same, and what only they held is lost.",
	"direct.size":   "Smaller won't hold a signature, a salt and a line of text.",
}

// whyMost says why a ceiling is where it is.
var whyMost = map[string]string{
	"direct.size": "It is set so that three direct messages fit in one member.report.",
}

// units are what a count setting counts: a size typed in bytes or KiB, or a number of days.
var units = map[string]string{"direct.size": "KiB", "direct.days": "d"}

// per is what a count setting counts in, typed after a slash.
var per = map[string]string{"key.losses": "7d"}

// examples are the values the errors suggest.
var examples = map[string]string{"drop.after": "30m", "away.after": "5m", "restart.after": "12h", "seats.min": "2",
	"key.losses": "3/7d", "direct.size": "4KiB", "direct.days": "14d"}

// Values are the settings given, by name, in the unit the log keeps them in.
type Values map[string]uint64

// Get is the setting's value: the one given, else its default.
func (v Values) Get(s Setting) uint64 {
	if x, ok := v[s.Name]; ok {
		return x
	}
	return s.Default
}

// Fields are the values to write in the first entry's settings, by field: those that aren't the default, since the
// rules refuse a default written out. Empty when every setting is its default.
func (v Values) Fields(list []Setting) map[string]uint64 {
	out := map[string]uint64{}
	for _, s := range list {
		if x, ok := v[s.Name]; ok && x != s.Default {
			out[s.Field] = x
		}
	}
	return out
}

// ParseSettings reads each --set NAME=VALUE against the settings the rules take, and refuses what the rules would.
func ParseSettings(list []Setting, sets []string) (Values, error) {
	v := Values{}
	given := map[string]string{}
	for _, set := range sets {
		name, value, ok := strings.Cut(set, "=")
		s, known := find(list, name)
		if !known {
			return nil, unknown(list, set, name)
		}
		if !ok || value == "" {
			return nil, fmt.Errorf("--set %s: give a value, such as --set %s=%s.", name, name, example(s))
		}
		if first, twice := given[name]; twice {
			return nil, fmt.Errorf("--set %s is given twice (%s and %s). Give it once.", name, first, value)
		}
		given[name] = value
		x, err := parseValue(s, value)
		if err != nil {
			return nil, fmt.Errorf("--set %s=%s: %w", name, value, err)
		}
		if x < s.Least {
			msg := fmt.Sprintf("--set %s=%s is below its floor, %s.", name, value, Format(s, s.Least))
			if w := why[name]; w != "" {
				msg += " " + w
			}
			return nil, fmt.Errorf("%s", msg)
		}
		if s.Most != 0 && x > s.Most {
			msg := fmt.Sprintf("--set %s=%s is above its ceiling, %s.", name, value, Format(s, s.Most))
			if w := whyMost[name]; w != "" {
				msg += " " + w
			}
			return nil, fmt.Errorf("%s", msg)
		}
		v[name] = x
	}
	if away, ok := find(list, "away.after"); ok {
		if drop, ok := find(list, "drop.after"); ok && v.Get(away) > v.Get(drop) {
			return nil, fmt.Errorf("--set away.after=%s is longer than drop.after (%s). It can be at most that.",
				Format(away, v.Get(away)), Format(drop, v.Get(drop)))
		}
	}
	return v, nil
}

func find(list []Setting, name string) (Setting, bool) {
	i := slices.IndexFunc(list, func(s Setting) bool { return s.Name == name })
	if i < 0 {
		return Setting{}, false
	}
	return list[i], true
}

func names(list []Setting) string {
	var n []string
	for _, s := range list {
		n = append(n, s.Name)
	}
	return strings.Join(n, ", ")
}

func unknown(list []Setting, set, name string) error {
	if slices.Contains(notYet, name) {
		return fmt.Errorf("--set %s: %s isn't in the rules yet, so a swarm can't set it. The settings are %s.", set,
			name, names(list))
	}
	msg := fmt.Sprintf("--set %s: there's no setting %q.", set, name)
	if near := nearest(list, name); near != "" {
		msg += fmt.Sprintf(" Did you mean %s?", near)
	}
	return fmt.Errorf("%s The settings are %s.", msg, names(list))
}

// nearest is the setting whose name is within two edits of name, if one is.
func nearest(list []Setting, name string) string {
	best, bestD := "", 3
	for _, s := range list {
		if d := distance(s.Name, name); d < bestD {
			best, bestD = s.Name, d
		}
	}
	return best
}

func distance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}

func example(s Setting) string {
	if e := examples[s.Name]; e != "" {
		return e
	}
	if s.Rounds {
		return "30m"
	}
	return "2"
}

func parseValue(s Setting, value string) (uint64, error) {
	if s.Rounds {
		d, ok := parseTime(value)
		if !ok {
			return 0, fmt.Errorf("give a time, such as 15m, 2h or 1d")
		}
		return uint64(d / Round), nil
	}
	switch units[s.Name] {
	case "KiB":
		n, kib := strings.CutSuffix(value, "KiB")
		x, err := strconv.ParseUint(n, 10, 53)
		if err != nil {
			return 0, fmt.Errorf("give a size in bytes or KiB, such as %s or 4096", example(s))
		}
		if kib {
			x <<= 10
		}
		return x, nil
	case "d":
		x, err := strconv.ParseUint(strings.TrimSuffix(value, "d"), 10, 63)
		if err != nil {
			return 0, fmt.Errorf("give a whole number of days, such as %s", example(s))
		}
		return x, nil
	}
	n := value
	if p := per[s.Name]; p != "" {
		if count, window, ok := strings.Cut(value, "/"); ok {
			if window != p {
				return 0, fmt.Errorf("%s counts in %s: give it as a number per %s, such as %s", s.Name, p, p,
					example(s))
			}
			n = count
		}
	}
	x, err := strconv.ParseUint(n, 10, 63)
	if err != nil {
		if p := per[s.Name]; p != "" {
			return 0, fmt.Errorf("give a whole number per %s, such as %s", p, example(s))
		}
		return 0, fmt.Errorf("give a whole number, such as %s", example(s))
	}
	return x, nil
}

// parseTime reads a whole number of minutes, hours or days: 30m, 2h, 1d.
func parseTime(value string) (time.Duration, bool) {
	if len(value) < 2 {
		return 0, false
	}
	unit := map[byte]time.Duration{'m': time.Minute, 'h': time.Hour, 'd': 24 * time.Hour}[value[len(value)-1]]
	n, err := strconv.ParseUint(value[:len(value)-1], 10, 63)
	if unit == 0 || err != nil || n > uint64(math.MaxInt64/unit) {
		return 0, false
	}
	return time.Duration(n) * unit, true
}

// Format writes a setting's value as people type it: 15m, 2h, 1d, 2, 2/7d, 8KiB, 7d.
func Format(s Setting, v uint64) string {
	if !s.Rounds {
		switch u := units[s.Name]; {
		case u == "KiB" && v > 0 && v%1024 == 0:
			return fmt.Sprintf("%dKiB", v>>10)
		case u == "d":
			return fmt.Sprintf("%dd", v)
		}
		if p := per[s.Name]; p != "" {
			return fmt.Sprintf("%d/%s", v, p)
		}
		return strconv.FormatUint(v, 10)
	}
	d := time.Duration(v) * Round
	switch {
	case d == 0:
		return "0m"
	case d%(24*time.Hour) == 0:
		return fmt.Sprintf("%dd", d/(24*time.Hour))
	case d%time.Hour == 0:
		return fmt.Sprintf("%dh", d/time.Hour)
	case d%time.Minute == 0:
		return fmt.Sprintf("%dm", d/time.Minute)
	}
	return d.String()
}
