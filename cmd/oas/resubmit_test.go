package main

import (
	"flag"
	"io"
	"strings"
	"testing"
)

// TestAutoResubmitFollowsTheAutonomy checks that --auto-resubmit left out follows the autonomy (on in work, off in
// assist, never in watch), that given it overrides that in work and assist, and that the consent screen says which.
func TestAutoResubmitFollowsTheAutonomy(t *testing.T) {
	cases := []struct {
		args    []string
		setting string // what config.json gets: "" for left out
		line    string // what the consent screen says: "" for nothing
	}{
		{[]string{"--autonomy", "work"}, "", "auto-resubmit on"},
		{[]string{"--autonomy", "work", "--auto-resubmit=false"}, "false", "auto-resubmit off"},
		{[]string{"--autonomy", "assist"}, "", "auto-resubmit off"},
		{[]string{"--autonomy", "assist", "--auto-resubmit"}, "true", "auto-resubmit on"},
		{[]string{"--autonomy", "assist", "--auto-resubmit=true"}, "true", "auto-resubmit on"},
		{[]string{"--autonomy", "watch", "--auto-resubmit"}, "true", ""},
	}
	for _, c := range cases {
		var m memberFlags
		fs := flag.NewFlagSet("join", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		m.bind(fs)
		if err := fs.Parse(c.args); err != nil {
			t.Fatalf("%v: %v", c.args, err)
		}
		setting := ""
		if v := m.resubmitSetting(); v != nil && *v {
			setting = "true"
		} else if v != nil {
			setting = "false"
		}
		if setting != c.setting {
			t.Errorf("%v: auto_resubmit %q, want %q", c.args, setting, c.setting)
		}
		line := resubmitLine(m)
		if (c.line == "") != (line == "") || !strings.Contains(line, c.line) {
			t.Errorf("%v: the consent screen says %q, want %q", c.args, line, c.line)
		}
	}
}
