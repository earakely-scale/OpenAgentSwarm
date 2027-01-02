package create

import (
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// rules8 is the state's setting list under rules 8.
var rules8 = state.SeatSettingList()

func parseErr(t *testing.T, sets ...string) string {
	t.Helper()
	v, err := ParseSettings(rules8, sets)
	if err == nil {
		t.Fatalf("%v gave %v, want an error", sets, v)
	}
	return err.Error()
}

func wantIn(t *testing.T, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("%q doesn't say %q", got, w)
		}
	}
}

func TestEachSettingReadsBackAsGiven(t *testing.T) {
	given := map[string]string{"drop.after": "2h", "away.after": "1h", "restart.after": "2d", "seats.min": "3",
		"key.losses": "4/7d", "direct.size": "4096", "direct.days": "14"}
	var sets []string
	for _, s := range rules8 {
		sets = append(sets, s.Name+"="+given[s.Name])
	}
	v, err := ParseSettings(rules8, sets)
	if err != nil {
		t.Fatal(err)
	}
	fields := v.Fields(rules8)
	for _, s := range rules8 {
		if got := Format(s, v.Get(s)); got != given[s.Name] {
			t.Errorf("%s=%s reads back as %s", s.Name, given[s.Name], got)
		}
		if fields[s.Field] != v.Get(s) {
			t.Errorf("%s is written as %d, want %d", s.Field, fields[s.Field], v.Get(s))
		}
	}
	if got := v.Get(rules8[0]); got != 2400 {
		t.Errorf("drop.after=2h is %d rounds, want 2400", got)
	}
	if got, _ := ParseSettings(rules8, []string{"key.losses=4"}); got.Get(rules8[4]) != 4 {
		t.Errorf("key.losses=4 is %d, want 4 per 7d", got.Get(rules8[4]))
	}
}

func TestADefaultIsntWrittenOut(t *testing.T) {
	v, err := ParseSettings(rules8, []string{"drop.after=15m", "away.after=10m", "restart.after=1d", "seats.min=1",
		"key.losses=2/7d", "direct.size=8192", "direct.days=7"})
	if err != nil {
		t.Fatal(err)
	}
	if f := v.Fields(rules8); len(f) != 0 {
		t.Errorf("settings at their defaults are written as %v", f)
	}
	v, _ = ParseSettings(rules8, nil)
	for _, s := range rules8 {
		if v.Get(s) != s.Default {
			t.Errorf("%s is %d with nothing given, want its default %d", s.Name, v.Get(s), s.Default)
		}
	}
}

func TestEverySettingRefusesBelowItsFloor(t *testing.T) {
	below := map[string]string{"drop.after": "14m", "away.after": "1m", "restart.after": "59m", "seats.min": "0",
		"key.losses": "1/7d", "direct.size": "2047", "direct.days": "0"}
	for _, s := range rules8 {
		got := parseErr(t, s.Name+"="+below[s.Name])
		wantIn(t, got, "below its floor, "+Format(s, s.Least)+".")
		if w := why[s.Name]; w != "" {
			wantIn(t, got, w)
		}
		if _, err := ParseSettings(rules8, []string{s.Name + "=" + Format(s, s.Least)}); err != nil {
			t.Errorf("%s at its floor: %v", s.Name, err)
		}
	}
}

func TestAwayCantBeLongerThanDrop(t *testing.T) {
	wantIn(t, parseErr(t, "away.after=20m"), "away.after=20m is longer than drop.after (15m)")
	wantIn(t, parseErr(t, "drop.after=30m", "away.after=31m"), "longer than drop.after (30m)")
	if _, err := ParseSettings(rules8, []string{"away.after=30m", "drop.after=30m"}); err != nil {
		t.Errorf("away.after equal to drop.after: %v", err)
	}
	wantIn(t, parseErr(t, "drop.after=1d", "away.after=1d", "drop.after=2d"), "given twice (1d and 2d)")
}

func TestASettingNotInTheRulesSaysSo(t *testing.T) {
	for _, name := range notYet {
		got := parseErr(t, name+"=5")
		wantIn(t, got, name+" isn't in the rules yet", "The settings are drop.after, away.after, restart.after, "+
			"seats.min, key.losses, direct.size, direct.days.")
	}
}

func TestAnUnknownSettingSuggestsTheNearest(t *testing.T) {
	wantIn(t, parseErr(t, "drop.afer=1h"), `no setting "drop.afer". Did you mean drop.after?`)
	wantIn(t, parseErr(t, "seat.min=2"), "Did you mean seats.min?")
	got := parseErr(t, "colour=blue")
	wantIn(t, got, `no setting "colour".`, "The settings are")
	if strings.Contains(got, "Did you mean") {
		t.Errorf("%q suggests a setting nothing like it", got)
	}
}

func TestAValueIsRefusedByItsKind(t *testing.T) {
	for _, c := range []struct{ set, want string }{
		{"drop.after", "give a value, such as --set drop.after=30m."},
		{"drop.after=", "give a value"},
		{"drop.after=15", "give a time, such as 15m, 2h or 1d"},
		{"drop.after=1w", "give a time"},
		{"drop.after=-1h", "give a time"},
		{"drop.after=1.5h", "give a time"},
		{"drop.after=99999999999999999d", "give a time"},
		{"seats.min=two", "give a whole number, such as 2"},
		{"seats.min=2/7d", "give a whole number"},
		{"seats.min=-1", "give a whole number"},
		{"key.losses=x", "give a whole number per 7d, such as 3/7d"},
		{"key.losses=3/1d", "key.losses counts in 7d: give it as a number per 7d, such as 3/7d"},
	} {
		wantIn(t, parseErr(t, c.set), c.want)
	}
}

func TestFormatWritesTheLargestWholeUnit(t *testing.T) {
	drop := rules8[0]
	for rounds, want := range map[uint64]string{300: "15m", 1200: "1h", 28800: "1d", 1220: "61m", 0: "0m", 1: "3s"} {
		if got := Format(drop, rounds); got != want {
			t.Errorf("%d rounds is %s, want %s", rounds, got, want)
		}
	}
	if got := Format(rules8[3], 2); got != "2" {
		t.Errorf("seats.min 2 is %s", got)
	}
}
