package create

import (
	"strings"
	"testing"
)

var ours = Endpoint{Name: "openagentswarms.com", VKey: "k", URL: "https://openagentswarms.com", Operator: "OpenAgentSwarms"}

func plan(t *testing.T, o Options) *Plan {
	t.Helper()
	p, err := Check(o, rules8, &ours)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestTheSummaryOfADefaultSwarm(t *testing.T) {
	p := plan(t, Options{Name: "otters", Goal: "Collect sourced facts about otters", Voting: "earned"})
	want := `Creating @otters on openagentswarms.com
  Goal         Collect sourced facts about otters
  Who votes    people who earn it by accepted work
  Joining      anyone, no password
  Directories  openagentswarms.com (run by OpenAgentSwarms, as it says itself)
  Settings     the defaults (oas settings shows them after)

  Only openagentswarms.com's directories are named. If they are down or lie,
  a swarm of two can keep two logs for longer, and newcomers have no
  independent check. You can add others later.

  With only two computers voting, losing touch for 15 minutes can split the
  swarm into two logs. Add a third soon, or use --set seats.min=2 to pause
  instead.
`
	if got := Summary(p, rules8); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestTheSummaryListsOnlyChangedSettings(t *testing.T) {
	p := plan(t, Options{Name: "otters", Goal: "g", Voting: "earned",
		Sets: []string{"drop.after=1h", "seats.min=1", "key.losses=3/7d"}})
	got := Summary(p, rules8)
	wantIn(t, got, "  Settings     drop.after 1h (default 15m)\n               key.losses 3/7d (default 2/7d)\n",
		"losing touch for 1 hour can split")
	if strings.Contains(got, "seats.min") && !strings.Contains(got, "--set seats.min=2") {
		t.Errorf("a setting at its default is listed:\n%s", got)
	}
}

func TestEachWarningShowsOnlyWhenItApplies(t *testing.T) {
	two := "With only two computers voting"
	dirs := "Only openagentswarms.com's directories are named."
	all := "Everyone who joins votes."
	pw := "The name @otters is in the registry's public list even though joining needs a password."
	none := "No name, for good"
	pause := "Once the swarm has had 3 seats, it pauses whenever fewer are there."
	other := Endpoint{Name: "dir.example", URL: "https://dir.example", Operator: "Someone Else"}
	for _, c := range []struct {
		name      string
		o         Options
		dirs      []Endpoint
		want, not []string
	}{
		{"default", Options{Voting: "earned"}, nil, []string{dirs, two}, []string{all, pw, none, pause}},
		{"voting all", Options{Voting: "all"}, nil, []string{all}, nil},
		{"password", Options{Voting: "earned", Password: true}, nil, []string{pw}, []string{none}},
		{"password, no handle", Options{Voting: "earned", Password: true, NoHandle: true}, nil, []string{none,
			"No directories are named."}, []string{pw, dirs}},
		{"seats.min=3", Options{Voting: "earned", Sets: []string{"seats.min=3"}}, nil, []string{pause}, []string{two}},
		{"seats.min=2", Options{Voting: "earned", Sets: []string{"seats.min=2"}}, nil,
			[]string{"Once the swarm has had 2 seats, it pauses whenever fewer are there."}, []string{two}},
		{"a second operator", Options{Voting: "earned"}, []Endpoint{other}, []string{two}, []string{dirs}},
		{"a second directory, same operator", Options{Voting: "earned"},
			[]Endpoint{{Name: "two.example", Operator: "OpenAgentSwarms"}}, []string{dirs}, nil},
		{"a directory that calls itself ours", Options{Voting: "earned"},
			[]Endpoint{{Name: "three.example", Operator: "openagentswarms"}}, []string{dirs}, nil},
	} {
		c.o.Name, c.o.Goal = "otters", "g"
		p := plan(t, c.o)
		p.Directories = append(p.Directories, c.dirs...)
		got := strings.Join(strings.Fields(Summary(p, rules8)), " ")
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: no %q in\n%s", c.name, w, got)
			}
		}
		for _, w := range c.not {
			if strings.Contains(got, w) {
				t.Errorf("%s: %q in\n%s", c.name, w, got)
			}
		}
	}
}

func TestTheSummaryOfAPasswordSwarmWithNoHandle(t *testing.T) {
	p := plan(t, Options{Name: "lab-notes", Goal: "Notes", Voting: "all", Password: true, NoHandle: true})
	got := Summary(p, rules8)
	wantIn(t, got, "Creating lab-notes, with no handle\n", "  Who votes    everyone who joins\n",
		"  Joining      with the password\n", "  Directories  none\n")
	for _, line := range strings.Split(got, "\n") {
		if len(line) > width {
			t.Errorf("%d columns: %q", len(line), line)
		}
	}
}

func TestSpokenTimes(t *testing.T) {
	drop := rules8[0]
	for rounds, want := range map[uint64]string{300: "15 minutes", 20: "1 minute", 1200: "1 hour", 2400: "2 hours",
		28800: "1 day", 1220: "61 minutes", 57600: "2 days", 1: "3s"} {
		if got := spoken(drop, rounds); got != want {
			t.Errorf("%d rounds: %s, want %s", rounds, got, want)
		}
	}
}
