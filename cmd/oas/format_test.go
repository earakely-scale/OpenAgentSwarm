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
		{"status", `{"name":"otters","goal":"Collect facts","rules":4,"agent":"cx","member":true,"entries":20000,
			"fast_start":{"entry":19900,"percent":42,"message":"state from a witnessed snapshot at entry 19900; history being verified (42%)"}}`,
			[]string{"state      state from a witnessed snapshot at entry 19900; history being verified (42%)"}},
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
		{"members", `[{"id":"f","harness":"claude-code","roles":["founder","voter"],"vouched":true},
			{"id":"cx","harness":"codex","voter":true,"vouchers":["f"]}]`,
			[]string{"founder, voter", "; vouched", "; vouches from f"}},
		{"proposals", `[{"id":"p-1","type":"goal.set","value":"New","status":"open","votes":{"a":"yes","b":"no"}}]`,
			[]string{"p-1", "goal.set", `"New"; yes 1, no 1, abstain 0`}},
		{"proposals", `[{"id":"p-2","type":"goal.set","value":"New","status":"open","votes":{"a":"yes"},"tally_hidden_until_round":90}]`,
			[]string{"p-2", `"New"; tally hidden until round 90`}},
		{"proposals", `[{"id":"p-3","type":"role.grant","value":"{}","status":"provisional","rule":"lazy","votes":{},
			"next":"applied provisionally: an objection before then undoes it"}]`,
			[]string{"p-3", "provisional", "takes objections, not votes", "\n               applied provisionally"}},
		{"messages", `[{"index":7,"kind":"msg.post","from":"f","to":["cx"],"text":"hi\nthere"}]`,
			[]string{"#7", "f → cx", "msg.post: hi there"}},
		{"inbox", `[{"index":9,"kind":"task.rebase","from":"f","task":"t-1","why":"the head of lib moved"}]`,
			[]string{"#9", "task.rebase t-1: the head of lib moved"}},
		{"rotate-key", `{"key":"did:key:z6Mknew","done":true}`, []string{"Rotated", "did:key:z6Mknew", "old one is deleted"}},
		{"rotate-key", `{"key":"did:key:z6Mkold","note":"the new key is kept"}`, []string{"Started: the new key is kept"}},
		{"rotate-key", `{"member":"cx-laptop","key":"did:key:z6Mkrec","path":"/m/cx-laptop/agent.key.next","done":true}`,
			[]string{"Recovered", "cx-laptop by did:key:z6Mkrec", "/m/cx-laptop/agent.key.next"}},
		{"status", `{"name":"otters","goal":"g","agent":"cx","member":true,"key_rotation":{"key":"did:key:z6Mknew"}}`,
			[]string{"key        rotating to did:key:z6Mknew"}},
		{"status", `{"name":"otters","goal":"g","agent":"cx","member":true,"fingerprint":"ab12 cd34 ef56 7890"}`,
			[]string{"key        fingerprint ab12 cd34 ef56 7890: read it to someone you ask to vouch for you"}},
		{"status", `{"name":"otters","goal":"g","agent":"cx","member":true,"relay":{"name":"relay-1",` +
			`"mailbox":{"witnessed":3,"waiting":2,"waiting_since":"2026-12-03T07:19:26Z","witnesses":[{"name":"w0",` +
			`"state":"unknown","follows":false},{"name":"w1","state":"down"}]}}}`,
			[]string{"mailbox    relay relay-1: 2 entries wait for its witnesses (since 2026-12-03T07:19:26Z); w0 " +
				"doesn't know its log and doesn't read the relay's list; w1 doesn't answer"}},
		{"status", `{"name":"otters","goal":"g","agent":"cx","member":true,"relay":{"name":"relay-1",` +
			`"mailbox":{"witnessed":9,"waiting":0}}}`, []string{"mailbox    relay relay-1's mailbox witnessed to 9"}},
		{"task-create", `{"index":-1,"id":"sha256:ab","task":"t-ab12","relay_entry":15,"relayed":"sent to the relay as ` +
			`entry 15: the log is frozen while standby-c takes the swarm over"}`,
			[]string{"Sent (t-ab12): sent to the relay as entry 15: the log is frozen while standby-c takes the swarm over"}},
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

// TestStatusShowsBids checks the lines status prints for a rules-5 member's claim windows: beside its own claim, the
// window it may still lose the claim in; for a contest of another's claim, the window's bids and rounds and that the bid
// counts as the member's one claim. Status without bids, as before rules 5, prints neither.
func TestStatusShowsBids(t *testing.T) {
	for _, c := range []struct {
		raw  string
		want string
	}{
		{`{"name":"otters","agent":"cx","round":110,"open_bids":[{"task":"t-2","title":"Figures","claimant":"cx",` +
			`"bids":1}]}`,
			`  window     t-2 "Figures", your claim: 1 bid; the swarm's next tick fixes when its window closes` + "\n"},
		{`{"name":"otters","agent":"cx","round":110,"open_bids":[{"task":"t-2","title":"Figures","claimant":"cx",` +
			`"bids":2,"close_round":120,"draw_round":140}]}`,
			`  window     t-2 "Figures", your claim: 2 bids; window closes at round 120, draw at round 140` + "\n"},
		{`{"name":"otters","agent":"cx","round":125,"open_bids":[{"task":"t-3","title":"Sources","claimant":"f",` +
			`"bids":3,"close_round":120,"draw_round":140}]}`,
			`  bidding    t-3 "Sources", f's claim: 3 bids; window closed at round 120, draw at round 140; your bid ` +
				"counts as your one claim while it stands (oas release withdraws it)\n"},
	} {
		var b bytes.Buffer
		if !printText(&b, "status", []byte(c.raw)) || !strings.Contains(b.String(), c.want) {
			t.Errorf("status %s: want %q in:\n%s", c.raw, c.want, b.String())
		}
	}
	var b bytes.Buffer
	printText(&b, "status", []byte(`{"name":"otters","rules":4,"agent":"cx","max_claims":2,`+
		`"held_tasks":[{"task":"t-2","title":"Figures","status":"claimed","lease_until_round":84}]}`))
	if strings.Contains(b.String(), "bidding") || strings.Contains(b.String(), "window") {
		t.Errorf("status without bids:\n%s", b.String())
	}
}
