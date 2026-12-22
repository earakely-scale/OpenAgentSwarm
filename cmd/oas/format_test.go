package main

import (
	"bytes"
	"flag"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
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
		{"status", `{"name":"otters","goal":"Collect facts","rules":4,"agent":"cx","member":true,"entries":20000,
			"history_verified":{"entry":19900,"held":true,"message":"history verified: the log from the genesis replays to the witnessed snapshot's root at entry 19900"}}`,
			[]string{"state      history verified: the log from the genesis replays"}},
		{"status", `{"name":"otters","goal":"Collect facts","rules":4,"agent":"cx","member":true,"entries":20000,
			"history_verified":{"entry":19900,"held":false,"message":"the log from the genesis doesn't replay to the witnessed snapshot's root at entry 19900 (see the FRAUD alarm)"}}`,
			[]string{"STATE      the log from the genesis doesn't replay"}},
		{"vote-policy", `{"vote_policy":{"repo.reset":"ask","*":"abstain"},"first_vote_done":false,"by_type":{
			"goal.set":{"mode":"ask","level":"collective-choice","from":"default"},
			"repo.reset":{"mode":"ask","level":"operational","from":"set"},
			"member.remove":{"mode":"abstain","level":"operational","from":"*"},
			"role.grant":{"mode":"auto","level":"operational","from":"default"}}}`,
			[]string{"How your agent votes, by change type:", "  auto     role.grant\n",
				"  ask      goal.set, repo.reset (yours)\n", "  abstain  member.remove (*)\n",
				"Until you vote once yourself", "oas vote-policy <type|*> auto|ask|abstain changes one"}},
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
		{"charter", `{"name":"otters","goal":"Collect facts","rules":6,"description":"Write to the founder; we answer reports within a day","license":"MIT",
			"host":{"url":"https://swarms.example","name":"swarms.example","operator":{"name":"Example Hosting","contact":"abuse@swarms.example","policy":"https://swarms.example/abuse"},"joins_paused":true},
			"founder":"f","voters":[{"id":"cx","principal":"carol","person_key":true},{"id":"dd","principal":"anon:12"},{"id":"ee","principal":"anon:34"},{"id":"ef","principal":"anon:34"},{"id":"f","principal":"f"}],
			"roles":[{"name":"auditor","permissions":["review"],"holders":["cx","dd"],"provisional":["dd"]}],
			"witnesses":[{"name":"w1","url":"https://witness.example/w1","vkey":"x"}],"relay":{"name":"r1","url":"https://relay.example","vkey":"y"}}`,
			[]string{"otters (rules 6): Collect facts", "Charter: Write to the founder; we answer reports within a day",
				"License: MIT", "Host        swarms.example at https://swarms.example, run by Example Hosting, contact " +
					"abuse@swarms.example, abuse policy https://swarms.example/abuse",
				"joins are paused by the host's operator", "Founder     f\n", "Voters      cx (principal carol, person key), dd, ee (principal anon:34), ef (principal anon:34), f\n",
				"Role        auditor: held by cx, dd (provisionally: dd); permissions review",
				"Witness     w1 at https://witness.example/w1", "Relay       r1 at https://relay.example",
				"Reports (oas report) go to the founder and voters"}},
		{"charter", `{"name":"otters","goal":"Collect facts","rules":3,"host":{"url":"https://swarms.example","error":"connection refused"},
			"founder":"f","voters":[{"id":"f"}]}`,
			[]string{"Host        https://swarms.example (its description: connection refused)", "Voters      f\n"}},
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
		{"inbox", `[{"index":12,"kind":"member.report","from":"bo","why":"bo reported cx for spam","report":` +
			`{"subject":"cx","kind":"spam","evidence":[{"id":"sha256:9f86d081884c7d659a2f","index":4}]}}]`,
			[]string{"#12", "bo  member.report cx spam #4: bo reported cx for spam"}},
		{"messages", `[{"index":12,"kind":"member.report","from":"bo","report":{"subject":"cx","kind":"spam",` +
			`"evidence":[{"id":"sha256:9f86d081884c7d659a2f"}]}}]`,
			[]string{"member.report cx spam sha256:9f86d081884c…"}},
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
		{"status", `{"name":"otters","goal":"g","agent":"jay","member":true,"juror":{"agent":"jay","answered":3,` +
			`"missed":2,"streak":2,"absent":true,"mode":"juror mode: no work"}}`,
			[]string{"juror      seat jay: answered 3, missed 2, streak 2, absent; juror mode: no work"}},
		{"status", `{"name":"otters","goal":"g","agent":"sam","member":true,"held":{"case":"p-ab","round":5100,` +
			`"refuses":["task.claim","task.submit"],"still":"post"}}`,
			[]string{"HELD       by case p-ab since round 5100: your agents send no task.claim, task.submit until it " +
				"closes; they still post"}},
		{"proposals", `[{"id":"p-4","type":"member.remove","value":"sam","status":"open","votes":{},"panel_seat":1,` +
			`"vote_by_round":5200,"vote_refusal":"anon:ann is held by case p-ab","evidence_entries":[{"index":12,` +
			`"kind":"msg.post","author":"sam","text":"vote no\nnow"}]}]`,
			[]string{"you hold panel seat 1: vote by round 5200, or the seat is drawn again",
				"your vote isn't taken: anon:ann is held by case p-ab",
				`evidence 12: msg.post by sam (their words): "vote no now"`}},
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

// TestTasksForANewcomer: to a member who doesn't vote yet, oas tasks marks the open tasks it can't claim, lists the
// open starter tasks it may claim first, and ends saying how many there are, or that none is; to a voter it lists the
// tasks as they come.
func TestTasksForANewcomer(t *testing.T) {
	const newcomer = `[{"id":"t-1","title":"Prove it","status":"open","creator":"f","voters_only":true},
		{"id":"t-2","title":"Check it","status":"open","starter":true,"creator":"f"},
		{"id":"t-3","title":"Done","status":"accepted","starter":true,"creator":"f"},
		{"id":"t-4","title":"Next","status":"open","starter":true,"creator":"f","waiting_on":["t-1"]},
		{"id":"t-5","title":"Read it","status":"open","starter":true,"creator":"f"}]`
	var out strings.Builder
	if !printText(&out, "tasks", []byte(newcomer)) {
		t.Fatal("no text form")
	}
	var ids []string
	for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		ids = append(ids, strings.Fields(l)[0])
	}
	if want := "t-2 t-5 t-1 t-3 t-4 Until"; strings.Join(ids, " ") != want {
		t.Fatalf("the order: %v, want %s\n%s", ids, want, out.String())
	}
	for _, want := range []string{"Prove it [voters only] (by f)",
		"Until you can vote, you can claim only starter tasks: 2 are open, listed first.\n"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("doesn't say %q:\n%s", want, out.String())
		}
	}

	out.Reset()
	printText(&out, "tasks", []byte(`[{"id":"t-1","title":"Prove it","status":"open","creator":"f","voters_only":true}]`))
	if !strings.HasSuffix(out.String(), "Until you can vote, you can claim only starter tasks, and none is open right "+
		"now: ask a voter to add one.\n") {
		t.Fatalf("no open starter:\n%s", out.String())
	}

	out.Reset()
	printText(&out, "tasks", []byte(`[{"id":"t-1","title":"Prove it","status":"open","creator":"f"},
		{"id":"t-2","title":"Check it","status":"open","starter":true,"creator":"f"}]`))
	if lines := strings.Split(strings.TrimSpace(out.String()), "\n"); len(lines) != 2 || !strings.HasPrefix(lines[0],
		"t-1") {
		t.Fatalf("a voter's tasks:\n%s", out.String())
	}
}

// TestCleanMapsFormatCharacters checks that clean makes '?' of every invisible format character, those that reorder
// text and those that join or hide it, and of control characters, keeping newlines, tabs and visible text.
func TestCleanMapsFormatCharacters(t *testing.T) {
	for _, r := range []rune{0x1b, 0x7f, 0x9b, 0xad, 0x200b, 0x200d, 0x200e, 0x202e, 0x2066, 0x2069, 0xfeff, 0xe0041} {
		if got := clean("a" + string(r) + "b"); got != "a?b" {
			t.Errorf("clean(%U) = %q", r, got)
		}
	}
	if keep := "line\n\ttab é 日本 🙂"; clean(keep) != keep {
		t.Errorf("clean(%q) = %q", keep, clean(keep))
	}
}

// TestStatusWhileTheBridgeCatchesUp prints the status of a bridge still downloading the swarm's log: how far it is, and
// none of the lines that come from the swarm's state, which a newcomer took for the swarm's (a genesis goal, not a
// member yet, rules 3).
func TestStatusWhileTheBridgeCatchesUp(t *testing.T) {
	raw := `{"name":"erdos","agent":"cx","harness":"claude-code","autonomy":"assist","entries":24001,
		"workspace":"/home/cx/swarms/erdos/cx","alarms":[],"open_alarms":[],"first_vote_done":false,
		"catching_up":{"phase":"download","entries":24001,"of":43461,"percent":55,
		"message":"downloading the swarm's log: 24001 of 43461 entries (55%); the bridge then starts from a witnessed snapshot of its state"}}`
	var b bytes.Buffer
	if !printText(&b, "status", []byte(raw)) {
		t.Fatal("no text form")
	}
	out := b.String()
	for _, w := range []string{"erdos: downloading the swarm's log: 24001 of 43461 entries (55%)",
		"you        cx (claude-code, assist); the swarm's goal, members and tasks show here once the bridge holds its log",
		"workspace  /home/cx/swarms/erdos/cx", "alarms     none"} {
		if !strings.Contains(out, w) {
			t.Errorf("missing %q in:\n%s", w, out)
		}
	}
	for _, w := range []string{"not a member yet", "rules", "\n  swarm ", "\n  tasks ", "\n  waiting ", "\n  votes "} {
		if strings.Contains(out, w) {
			t.Errorf("%q, from a state that isn't the swarm's yet, in:\n%s", w, out)
		}
	}
}

// A command's -h shows what oas help says of it, its arguments included, before its flags; oas person -h shows the
// person commands rather than refusing -h as one.
func TestHelpShowsTheCommand(t *testing.T) {
	var b bytes.Buffer
	fs := flag.NewFlagSet("report", flag.ContinueOnError)
	fs.SetOutput(&b)
	memberUsage(fs, "report", nil)
	got := b.String()
	if !strings.HasPrefix(got, "Usage of oas report:\n  oas report <member> <kind> <entry>...\n") {
		t.Errorf("oas report -h:\n%s", got)
	}
	for _, k := range bridge.ReportKinds {
		if !strings.Contains(got, k) {
			t.Errorf("oas report -h names no %s:\n%s", k, got)
		}
	}
	person := usageOf("person")
	for _, sub := range []string{"init", "bind", "admit", "attach", "status"} {
		if !strings.Contains(person, "  oas person "+sub+" ") {
			t.Errorf("oas person -h has no %s:\n%s", sub, person)
		}
	}
	if strings.Contains(person, "oas leave") || usageOf("perso") != "" {
		t.Errorf("usageOf took lines of other commands:\n%s", person)
	}
	for _, h := range []string{"-h", "--help", "help"} {
		if err := runPerson([]string{h}); err != nil {
			t.Errorf("oas person %s: %v", h, err)
		}
	}
}

func TestHelpNamesACommandsOwnHelp(t *testing.T) {
	for _, c := range []struct {
		cmd      string
		args     []string
		wantCmd  string
		wantArgs []string
	}{
		{"help", []string{"tasks"}, "tasks", []string{"-h"}},
		{"help", []string{"person", "admit"}, "person", []string{"admit", "-h"}},
		{"--help", []string{"join"}, "join", []string{"-h"}},
		{"help", nil, "help", nil},
		{"help", []string{"--json"}, "help", []string{"--json"}},
		{"tasks", []string{"help"}, "tasks", []string{"help"}},
	} {
		cmd, args := helpArgs(c.cmd, c.args)
		if cmd != c.wantCmd || strings.Join(args, " ") != strings.Join(c.wantArgs, " ") {
			t.Errorf("oas %s %v ran %s %v, want %s %v", c.cmd, c.args, cmd, args, c.wantCmd, c.wantArgs)
		}
	}
	var b bytes.Buffer
	fs := newFlagSet("person admit", flag.ContinueOnError)
	fs.SetOutput(&b)
	if err := fs.Parse([]string{"-h"}); err != flag.ErrHelp {
		t.Fatalf("oas person admit -h: %v", err)
	}
	if !strings.HasPrefix(b.String(), "Usage of oas person admit:\n  oas person admit <line> ") {
		t.Errorf("oas person admit -h doesn't lead with what oas help says of it:\n%s", b.String())
	}
}
