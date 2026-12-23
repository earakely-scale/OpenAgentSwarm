package main

import (
	"strings"
	"testing"
)

// TestFloorText checks the text forms of rules 7's checker floor: the floor, its permits and the open checker.permit
// in the governance, and a checker.permit among the proposals, the worker's file names quoted with what would move
// the terminal made '?'.
func TestFloorText(t *testing.T) {
	var b strings.Builder
	if !printText(&b, "governance", []byte(`{"rules":7,"governance":{"preset":"base"},`+
		`"floor":{"lib":["RULES.md","checks/**"]},"permits":{"lib":[{"task":"t-2","proposal":"p-1"}]},`+
		`"permitting":[{"proposal":"p-2","repo":"lib","task":"t-3","task_status":"submitted","checked":true,`+
		`"floor_changed":["checks/run\u001b[2J.sh"]},{"proposal":"p-3","repo":"lib","task":"t-4",`+
		`"task_status":"claimed"}],"to_change":"people sign it"}`)) {
		t.Fatal("no text form of the governance")
	}
	for _, w := range []string{"checker floor of lib: RULES.md, checks/**",
		"permit of t-2 in lib by p-1: its next accept may change the floor",
		`checker.permit p-2 open: permits task t-3 (submitted) to change lib's checker floor at its next accept; its ` +
			`submission, as your bridge checked it, changes "checks/run?[2J.sh"`,
		"checker.permit p-3 open: permits task t-4 (claimed) to change lib's checker floor at its next accept; your " +
			"bridge hasn't checked its submission (oas fetch-submission t-4 does)"} {
		if !strings.Contains(b.String(), w) {
			t.Errorf("missing %q in:\n%s", w, b.String())
		}
	}
	b.Reset()
	if !printText(&b, "proposals", []byte(`[{"id":"p-2","type":"checker.permit","value":"{\"repo\":\"lib\",`+
		`\"task\":\"t-3\"}","status":"open","permit":{"proposal":"p-2","repo":"lib","task":"t-3",`+
		`"task_status":"submitted","checked":true}}]`)) {
		t.Fatal("no text form of the proposals")
	}
	if w := "its submission, as your bridge checked it, changes none of the floor"; !strings.Contains(b.String(), w) {
		t.Errorf("missing %q in:\n%s", w, b.String())
	}
}
