package index

import (
	"reflect"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// auditWorld is casesWorld with an audit role, held by carol and by dave2 (dave's second agent).
func auditWorld() *state.State {
	st := casesWorld()
	st.Proposals["p-role"] = &state.Proposal{ID: "p-role", Type: "role.grant", Status: "applied"}
	st.Roles = map[string]*state.Role{
		"auditor": {Name: "auditor", Permissions: []string{"audit"}, Proposal: "p-role",
			Holders: []state.RoleHolder{{Member: "carol", Proposal: "p-role"}, {Member: "dave2", Proposal: "p-role"}}},
		"triage": {Name: "triage", Permissions: []string{"label"}, Proposal: "p-role",
			Holders: []state.RoleHolder{{Member: "bob", Proposal: "p-role"}}},
	}
	return st
}

// TestAuditing reads rules 7's auditors: each with its role and its principal's record, and whether it can audit now;
// the audits drawn and unanswered, the soonest due first; and, while audits are on, that no one audits. Each member's
// auditor is the agent its principal audits through.
func TestAuditing(t *testing.T) {
	st := casesWorld()
	if v := auditingOf(st); v != nil {
		t.Fatalf("nothing while audits are off and no one audits: %+v", v)
	}
	st.Policy.Governance = &state.Governance{Auditors: state.Auditors{Permille: 100, WindowRounds: 200}}
	if v := auditingOf(st); !reflect.DeepEqual(v, &Auditing{Auditors: []Auditor{}, Short: "none"}) {
		t.Fatalf("audits on with no auditor: %+v", v)
	}
	st = auditWorld()
	carol, dave := st.Members["carol"].Principal, st.Members["dave"].Principal
	st.Records = map[string]*state.ReviewRecord{carol: {Audits: 3, AuditsMissed: 1}, dave: {Audits: 1}}
	st.Holds = map[string]*state.Hold{dave: {Case: "p-remove", Round: 450_100}}
	st.Tasks["t-due-late"] = &state.Task{ID: "t-due-late", Title: "Late", Status: "accepted",
		Audit: &state.TaskAudit{Entry: 60, Round: 490_000, Auditor: "carol", CloseRound: 520_000}}
	st.Tasks["t-due-soon"] = &state.Task{ID: "t-due-soon", Title: "Soon", Status: "accepted",
		Audit: &state.TaskAudit{Entry: 61, Round: 490_000, Auditor: "carol", CloseRound: 510_000}}
	st.Tasks["t-passed"] = &state.Task{ID: "t-passed", Status: "accepted",
		Audit: &state.TaskAudit{Entry: 62, Round: 480_000, Auditor: "carol", CloseRound: 500_000, Result: "pass"}}
	st.Tasks["t-waits"] = &state.Task{ID: "t-waits", Status: "accepted", Audit: &state.TaskAudit{Entry: 63}}
	want := &Auditing{
		Auditors: []Auditor{
			{Member: "carol", Role: "auditor", Principal: carol, Answered: 3, Missed: 1},
			{Member: "dave2", Role: "auditor", Principal: dave, Answered: 1, Unable: "held"},
		},
		Open: []OpenAudit{
			{Task: "t-due-soon", Title: "Soon", Auditor: "carol", Due: roundTime(510_000)},
			{Task: "t-due-late", Title: "Late", Auditor: "carol", Due: roundTime(520_000)},
		},
	}
	if got := auditingOf(st); !reflect.DeepEqual(got, want) {
		t.Fatalf("auditors and open audits:\n got %+v\nwant %+v", got, want)
	}
	st.Holds = nil
	st.Jurors = map[string]*state.Juror{"dave": {Principal: dave, Round: 410_000, Proposal: "p-seat-d"}}
	if got := auditingOf(st).Auditors[1]; got.Unable != "juror" {
		t.Errorf("an auditor whose principal sits on the bench: %+v", got)
	}
	for member, by := range map[string][2]string{"carol": {"carol", "auditor"}, "dave": {"dave2", "auditor"},
		"dave2": {"dave2", "auditor"}, "bob": {"", ""}} {
		if agent, role := auditorOf(st, member); agent != by[0] || role != by[1] {
			t.Errorf("%s's auditor: %q through %q, want %q through %q", member, agent, role, by[0], by[1])
		}
	}
	st.Rules = 6
	if a, _ := auditorOf(st, "carol"); auditingOf(st) != nil || a != "" {
		t.Error("no auditors before rules 7")
	}
}

// TestATaskAudit reads a task's audit through its life: waiting for a draw, then for the tick that draws it; drawn and
// open; answered, with the answer's entry read from the task's thread; and lapsed.
func TestATaskAudit(t *testing.T) {
	l := &threadLog{}
	tk := &state.Task{ID: "t-2", Status: "accepted"}
	if a := auditOf(tk, nil, nil, l); a != nil {
		t.Fatalf("no audit: %+v", a)
	}
	tk.Audit = &state.TaskAudit{Entry: 70}
	if a := auditOf(tk, nil, nil, l); !reflect.DeepEqual(a, &Audit{Accept: 70, Status: "waiting"}) {
		t.Fatalf("waiting for a tick to fix its draw: %+v", a)
	}
	tk.Audit = &state.TaskAudit{Entry: 70, Round: 500_010}
	if a := auditOf(tk, nil, nil, l); a.Status != "waiting" || a.DrawAt != roundTime(500_010) || a.Due != "" {
		t.Fatalf("waiting for its draw: %+v", a)
	}
	tk.Audit = &state.TaskAudit{Entry: 70, Round: 500_010, Auditor: "carol", CloseRound: 500_200}
	thread := []Post{{Index: 60, Kind: "task.audit", Actor: "carol"}, {Index: 75, Kind: "msg.post", Actor: "carol"},
		{Index: 80, Kind: "task.audit", Actor: "carol", Decision: "fail"}, {Index: 81, Kind: "task.audit", Actor: "dave"}}
	if a := auditOf(tk, thread, nil, l); !reflect.DeepEqual(a, &Audit{Accept: 70, Status: "open", Auditor: "carol",
		Due: roundTime(500_200)}) {
		t.Fatalf("drawn and open: %+v", a)
	}
	tk.Audit = &state.TaskAudit{Entry: 70, Round: 500_010, Auditor: "carol", CloseRound: 500_200, Result: "fail",
		Challenge: "c-audit"}
	want := &Audit{Accept: 70, Status: "fail", Auditor: "carol", Due: roundTime(500_200), Challenge: "c-audit",
		Answer: &AuditAnswer{Entry: 80}}
	if a := auditOf(tk, thread, nil, l); !reflect.DeepEqual(a, want) {
		t.Fatalf("failed, the challenge it opened:\n got %+v\nwant %+v", a, want)
	}
	tk.Audit = &state.TaskAudit{Entry: 70, Round: 500_010, Auditor: "carol", CloseRound: 500_200, Result: "lapsed"}
	if a := auditOf(tk, thread, nil, l); a.Status != "lapsed" || a.Answer != nil || a.Missed != nil {
		t.Fatalf("lapsed, read before the replay says what it cost: %+v", a)
	}
}

// TestLapsesCountedOrNot follows audits_missed through the ticks that lapse audits: a lapse counted when its auditor's
// principal's record moved at the tick, not when the principal was held or a juror's then; and an audit is told apart
// from one of a later accept of the same task.
func TestLapsesCountedOrNot(t *testing.T) {
	st := auditWorld()
	carol := st.Members["carol"].Principal
	a := newGovAcc()
	tick := func() { a.lapses(st); a.missedNow(st) }
	tick()
	st.Tasks["t-a"] = &state.Task{ID: "t-a", Audit: &state.TaskAudit{Entry: 10, Auditor: "carol", CloseRound: 1,
		Result: "lapsed"}}
	st.Records = map[string]*state.ReviewRecord{carol: {AuditsMissed: 1}}
	tick()
	st.Tasks["t-b"] = &state.Task{ID: "t-b", Audit: &state.TaskAudit{Entry: 11, Auditor: "carol", CloseRound: 2,
		Result: "lapsed"}}
	tick() // carol's principal was held: its record didn't move
	st.Tasks["t-a"].Audit = &state.TaskAudit{Entry: 20, Auditor: "carol", CloseRound: 3, Result: "lapsed"}
	st.Records[carol].AuditsMissed = 2
	tick()
	// A tick excuses a principal's lapses all together or none of them: two lapsing at once move its record by 2 or 0.
	lapse := func(id string, entry int64, round uint64) {
		st.Tasks[id] = &state.Task{ID: id, Audit: &state.TaskAudit{Entry: entry, Auditor: "carol", CloseRound: round,
			Result: "lapsed"}}
	}
	lapse("t-c", 30, 4)
	lapse("t-d", 31, 4)
	st.Records[carol].AuditsMissed = 4
	tick()
	lapse("t-e", 40, 5)
	lapse("t-f", 41, 5)
	tick()
	want := map[string]bool{auditKey("t-a", 10): true, auditKey("t-b", 11): false, auditKey("t-a", 20): true,
		auditKey("t-c", 30): true, auditKey("t-d", 31): true, auditKey("t-e", 40): false, auditKey("t-f", 41): false}
	if !reflect.DeepEqual(a.lapsed, want) {
		t.Fatalf("lapses:\n got %v\nwant %v", a.lapsed, want)
	}
}
