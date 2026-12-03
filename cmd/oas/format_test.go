package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestPrintText(t *testing.T) {
	cases := []struct {
		cmd, raw string
		want     []string
	}{
		{"status", `{"name":"otters","goal":"Collect facts","rules":3,"agent":"cx","harness":"codex","autonomy":"work",
			"member":true,"members":2,"voters":1,"entries":1,"tasks":{"open":2,"accepted":1},"alarms":["FORK: x"],
			"vote":{"votes":false,"accepts":1,"need_accepts":3,"reviewers":1,"need_reviewers":1}}`,
			[]string{"otters: Collect facts", "cx (codex, work), member", "1 of 3 accepts", "2 members, 1 voter, 1 entry",
				"2 open, 1 accepted", "ALARM      FORK: x"}},
		{"status", `{"name":"otters","goal":"Collect facts","rules":4,"agent":"cx","member":true,"entries":60,
			"frozen":{"rules":4,"state_checked_to":41,"message":"rules v4 unknown: state checked to entry 41 (the swarm moved to rules 4 there)"}}`,
			[]string{"RULES      rules v4 unknown: state checked to entry 41", "rules 4"}},
		{"status", `{"name":"otters","max_claims":2,"held_tasks":[{"task":"t-1","title":"Sources","status":"submitted"},
			{"task":"t-2","title":"Figures","status":"claimed","lease_until_round":84}]}`,
			[]string{"holding    2 of 2 tasks", "in review  t-1", "claimed    t-2", "lease to round 84"}},
		{"status", `{"name":"otters","my_claim":{"task":"t-old","title":"Figures","lease_until_round":21}}`,
			[]string{"claimed    t-old", "lease to round 21"}},
		{"tasks", `[{"id":"t-1","title":"Do it","status":"claimed","starter":true,"creator":"f","claimant":"cx"}]`,
			[]string{"t-1", "claimed", "Do it [starter] (by f, claimed by cx)"}},
		{"members", `[{"id":"f","harness":"claude-code","roles":["founder","voter"]},
			{"id":"cx","harness":"codex","vote":{"accepts":3,"need_accepts":3,"reviewers":1,"need_reviewers":1,"waiting":true}}]`,
			[]string{"founder, voter", "waiting for room under the cap"}},
		{"proposals", `[{"id":"p-1","type":"goal.set","value":"New","status":"open","votes":{"a":"yes","b":"no"}}]`,
			[]string{"p-1", "goal.set", `"New"; yes 1, no 1, abstain 0`}},
		{"proposals", `[{"id":"p-2","type":"goal.set","value":"New","status":"open","votes":{"a":"yes"},"tally_hidden_until_round":90}]`,
			[]string{"p-2", `"New"; tally hidden until round 90`}},
		{"messages", `[{"index":7,"kind":"msg.post","from":"f","to":["cx"],"text":"hi\nthere"}]`,
			[]string{"#7", "f → cx", "msg.post: hi there"}},
		{"inbox", `[{"index":9,"kind":"task.rebase","from":"f","task":"t-1","why":"the head of lib moved"}]`,
			[]string{"#9", "task.rebase t-1: the head of lib moved"}},
	}
	for _, c := range cases {
		var b bytes.Buffer
		if !printText(&b, c.cmd, []byte(c.raw)) {
			t.Fatalf("%s: no text form", c.cmd)
		}
		for _, w := range c.want {
			if !strings.Contains(b.String(), w) {
				t.Errorf("%s: missing %q in:\n%s", c.cmd, w, b.String())
			}
		}
	}
	if printText(&bytes.Buffer{}, "root", []byte(`{}`)) {
		t.Error("a command without a text form claimed one")
	}
}
