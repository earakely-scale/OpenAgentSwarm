package main

import (
	"strings"
	"testing"
)

// TestFederationFloorText checks the text form of rules 7's federation floor in the governance: this swarm's floor and
// a child it holds, and in a child on rules 6, its parent's floor and the hold, what another swarm wrote made safe for
// the terminal.
func TestFederationFloorText(t *testing.T) {
	var b strings.Builder
	if !printText(&b, "governance", []byte(`{"rules":7,"governance":{"preset":"base"},"federation":{"floor":`+
		`{"jurors":3,"audit_rate_permille":150,"protected":{"lib":["RULES.md"]}},"held":[{"child":"oas1kid",`+
		`"name":"kid","status":"active","anchored_size":40,"anchored_policy":{"adjudicator":"x\u001b[2J"},`+
		`"lacks":"the floor asks for jurors, and it has adjudicator \"x\u001b[2J\""}]},"to_change":"people sign it"}`)) {
		t.Fatal("no text form of the governance")
	}
	for _, w := range []string{`federation floor: a juror adjudicator (jurors or panel+jurors) of at least 3 jurors; ` +
		`an audit rate of at least 150 per mille; the protected paths "RULES.md" of its repository "lib"`,
		`held below it: child oas1kid (kid, active, anchored at size 40): the floor asks for jurors, and it has ` +
			`adjudicator "x?[2J"`} {
		if !strings.Contains(b.String(), w) {
			t.Errorf("missing %q in:\n%s", w, b.String())
		}
	}
	b.Reset()
	if !printText(&b, "governance", []byte(`{"rules":6,"federation":{"parent_floor":{"parent":"oas1parent",`+
		`"size":812,"floor":{"jurors":5},"held":true,"lacks":"no anchor under rules 7 has shown its policy yet"}},`+
		`"to_change":"rules 7 brings governance; this swarm runs rules 6"}`)) {
		t.Fatal("no text form of a rules-6 child's governance")
	}
	for _, w := range []string{"rules 7 brings governance; this swarm runs rules 6",
		"the parent oas1parent's federation floor, as its record of this swarm at its size 812 shows: a juror " +
			"adjudicator (jurors or panel+jurors) of at least 5 jurors",
		"it holds this swarm below it, citing none of its work: no anchor under rules 7 has shown its policy yet"} {
		if !strings.Contains(b.String(), w) {
			t.Errorf("missing %q in:\n%s", w, b.String())
		}
	}
}
