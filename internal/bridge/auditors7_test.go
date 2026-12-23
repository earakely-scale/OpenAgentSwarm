package bridge

import (
	"crypto/ed25519"
	"io"
	"log"
	"net/http"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// auditState is a rules-7 swarm auditing every accept within 1000 rounds, whose role auditor aud holds finally:
// alice's work on t-1, accepted by bob at entry 41 as step 1 of lib, has its audit drawn to aud at round 4990, due
// before round 7000, and t-2 is open to claim.
func auditState() *state.State {
	head := strings.Repeat("a1", 20)
	st := state.New()
	st.SwarmID, st.Rules, st.Round = "oas1audit", 7, 5000
	st.Policy.Governance = &state.Governance{Preset: "base", Overrides: []string{"window", "retract", "auditors"},
		Adjudicator: "electorate", Rule: "margin", Window: state.Window{Min: 30, Max: 7000},
		Retract: state.Retract{K: 2, ConfirmRounds: 1200}, Auditors: state.Auditors{Permille: 1000, WindowRounds: 1000}}
	for _, id := range []string{"founder", "alice", "bob", "aud", "ann"} {
		st.Members[id] = &state.Member{ID: id, Principal: "anon:" + id}
	}
	st.Proposals["p-grant"] = &state.Proposal{ID: "p-grant", Type: "role.grant", Status: "applied"}
	st.Roles = map[string]*state.Role{"auditor": {Name: "auditor", Permissions: []string{"audit"},
		Holders: []state.RoleHolder{{Member: "aud", Since: 4000, Proposal: "p-grant"}}}}
	st.Tasks["t-1"] = &state.Task{ID: "t-1", Title: "the answer", Status: "accepted", Repo: "lib", Reviewer: "bob",
		Submission: &state.Submitted{By: "alice", Entry: 40, Git: &state.GitChange{Head: head}},
		Audit:      &state.TaskAudit{Entry: 41, Round: 4990, Auditor: "aud", CloseRound: 7000}}
	st.Tasks["t-2"] = &state.Task{ID: "t-2", Title: "the next", Status: "open", Starter: true}
	st.Repos = map[string]*state.Repo{"lib": {Name: "lib", Head: head,
		Steps: []state.RepoStep{{Head: head, Entry: 40, Task: "t-1"}}}}
	return st
}

// TestAnAuditorIsOfferedNoClaim checks auditor mode: the bridge refuses an auditor's claim and submission in the
// rules' words and offers it no task, a member who audits nothing still claims, and the role becoming final and
// ending each file a note once, the first waking the agent.
func TestAnAuditorIsOfferedNoClaim(t *testing.T) {
	st := auditState()
	aud, ann := benchMember(t, st, "aud"), benchMember(t, st, "ann")
	want := st.SendRefusal("aud", "task.claim")
	if want == nil || !strings.Contains(want.Error(), "anon:aud holds role auditor, which audits, through aud, so its "+
		"agents send no task.claim") {
		t.Fatalf("the rules' refusal: %v", want)
	}
	if err := aud.claimRefusal("t-2"); err == nil || err.Error() != "your bridge won't send that: "+want.Error() {
		t.Fatalf("an auditor's claim: %v", err)
	}
	if err := aud.refuseSendLocked("task.submit", nil); err == nil || !strings.Contains(err.Error(), "send no "+
		"task.submit: an auditor's principal neither claims nor submits") {
		t.Fatalf("an auditor's submission: %v", err)
	}
	if err := aud.refuseSendLocked("task.review", nil); err != nil {
		t.Fatalf("an auditor's review: %v", err)
	}
	if err := ann.claimRefusal("t-2"); err != nil {
		t.Fatalf("a member who audits nothing: %v", err)
	}
	aud.readIdx = 1 << 40
	if why := aud.Wake(); strings.HasPrefix(why, "claim") {
		t.Fatalf("an auditor offered a task: %q", why)
	}

	aud = benchMember(t, st, "aud")
	aud.seedAuditsLocked()
	aud.noteAuditsLocked(20, state.Effect{Kind: "proposal.close"}, "")
	if len(aud.inbox) != 1 || aud.inbox[0].kind != AuditorMode || aud.inbox[0].quiet ||
		!strings.Contains(aud.inbox[0].why, "AUDITOR: your principal now holds role auditor, which audits, through "+
			"aud") || !strings.Contains(aud.inbox[0].why, "your claims and bids were released") {
		t.Fatalf("the role's note: %+v", aud.inbox)
	}
	aud.noteAuditsLocked(21, state.Effect{Kind: "vote.cast"}, "auditor")
	if len(aud.inbox) != 1 {
		t.Fatalf("the role noted twice: %+v", aud.inbox)
	}
	st.Proposals["p-grant"].Status = "rejected"
	aud.noteAuditsLocked(22, state.Effect{Kind: "proposal.close"}, "auditor")
	if n := aud.inbox[len(aud.inbox)-1]; len(aud.inbox) != 2 || !n.quiet ||
		!strings.Contains(n.why, "no longer holds a role that audits: its agents claim and submit again") {
		t.Fatalf("the role's end: %+v", aud.inbox)
	}
}

// TestAnAuditWakesItsAuditorOnceItsCheckRan checks an audit's wakes: the draw's note, with the rubric, wakes its
// auditor once its bridge's re-run of the step's check ended; the hour before its close wakes it once more, not while
// that note is unread; and how it ended is noted quietly: answered, lapsed at a cost, or lapsed at none while the
// principal is held.
func TestAnAuditWakesItsAuditorOnceItsCheckRan(t *testing.T) {
	st := auditState()
	audit := *st.Tasks["t-1"].Audit
	st.Tasks["t-1"].Audit = &state.TaskAudit{Entry: 41, Round: 4990}
	aud := benchMember(t, st, "aud")
	aud.seedAuditsLocked()
	st.Tasks["t-1"].Audit = &audit
	aud.noteAuditsLocked(20, state.Effect{Kind: "clock.tick"}, "auditor")
	if len(aud.inbox) != 1 || aud.inbox[0].kind != AuditDrawn || aud.inbox[0].task != "t-1" || aud.inbox[0].quiet ||
		!strings.Contains(aud.inbox[0].why, "AUDIT: a tick drew you to audit task t-1's accept (entry 41): answer "+
			"with swarm_audit before round 7000") || !strings.Contains(aud.inbox[0].why, "It made step 1 of lib") ||
		!strings.Contains(aud.inbox[0].why, auditRubric) {
		t.Fatalf("the draw's note: %+v", aud.inbox)
	}
	if due := aud.rerunsDueLocked(); len(due) != 1 || due[0] != "audit:t-1" {
		t.Fatalf("the re-runs due: %v", due)
	}
	key := aud.rerunKeyLocked("audit:t-1")
	if k, e, base, until := aud.auditRerunLocked("t-1"); k != key || key == "" || e.Repo != "lib" || e.File != "" ||
		len(e.Command) != 0 || base != "" || until != 7001 {
		t.Fatalf("the audit's re-run: %s %+v %q %d", k, e, base, until)
	}
	if ok, why, _ := aud.actionable(); ok {
		t.Fatalf("woken before the check's re-run: %q", why)
	}
	zero := 0
	aud.challengeRuns = map[string]*CheckRun{key: {Status: CheckPassed, Exit: &zero}}
	if ok, why, _ := aud.actionable(); !ok || why != inboxWake {
		t.Fatalf("the check ran, and no wake: %v %q", ok, why)
	}
	if c, _ := aud.Status()["auditor"].(map[string]any); c == nil || c["role"] != "auditor" ||
		!strings.Contains(c["mode"].(string), "auditor mode") || c["audits_missed"] != uint64(0) {
		t.Fatalf("the auditor's status: %v", c)
	} else if open := c["open"].([]AuditView); len(open) != 1 || open[0].CloseRound != 7000 || open[0].Step != 1 ||
		open[0].Check == nil || open[0].Check.Status != CheckPassed || !open[0].Check.Matched {
		t.Fatalf("the open audit: %+v", open)
	}

	st.Round = 7000 - closingRounds()
	if ok, why, _ := aud.actionable(); !ok || why != inboxWake {
		t.Fatalf("the closing wake came before the unread draw: %v %q", ok, why)
	}
	aud.readIdx = 20
	ok, why, offer := aud.actionable()
	if !ok || offer != "closing:audit t-1@7000" || !strings.Contains(why, "your audit of t-1's accept closes at "+
		"round 7000, within the hour") {
		t.Fatalf("the closing wake: %v %q %q", ok, why, offer)
	}
	aud.offeredClosing = map[string]bool{"audit t-1@7000": true}
	if ok, why, _ := aud.actionable(); ok {
		t.Fatalf("woken twice for one close: %q", why)
	}

	st.Tasks["t-1"].Audit = &state.TaskAudit{Entry: 41, Round: 4990, Auditor: "aud", CloseRound: 7000,
		Result: "pass"}
	st.Records = map[string]*state.ReviewRecord{"anon:aud": {Audits: 1}}
	aud.noteAuditsLocked(21, state.Effect{Kind: "task.audit", Task: "t-1", Author: "aud"}, "auditor")
	if n := aud.inbox[len(aud.inbox)-1]; n.kind != AuditClosed || !n.quiet || n.why != "you passed the audit of t-1 "+
		"(your principal's audits: 1 answered, 0 missed)" {
		t.Fatalf("the answer's note: %+v", n)
	}

	for _, held := range []bool{false, true} {
		st.Tasks["t-1"].Audit = &audit
		aud.seedAuditsLocked()
		st.Tasks["t-1"].Audit = &state.TaskAudit{Entry: 41, Round: 4990, Auditor: "aud", CloseRound: 7000,
			Result: "lapsed"}
		want := "counts it missed"
		if held {
			st.Holds = map[string]*state.Hold{"anon:aud": {Case: "p-case", Round: 5500}}
			want = "costs nothing, as your principal is held by case p-case"
		}
		aud.noteAuditsLocked(30, state.Effect{Kind: "clock.tick"}, "auditor")
		if n := aud.inbox[len(aud.inbox)-1]; n.kind != AuditClosed || !n.quiet || !strings.Contains(n.why,
			"your audit of t-1 lapsed unanswered at round 7000") || !strings.Contains(n.why, want) {
			t.Fatalf("the lapse's note, held %v: %+v", held, n)
		}
	}
}

// TestAHeldAuditorIsWokenForNoAudit checks an audit drawn to an auditor whose principal is held: its draw is noted
// quietly, saying why, its bridge doesn't re-run the step's check and wakes it for nothing, and its status says the
// role is inert.
func TestAHeldAuditorIsWokenForNoAudit(t *testing.T) {
	st := auditState()
	st.Holds = map[string]*state.Hold{"anon:aud": {Case: "p-case", Round: 5000}}
	aud := benchMember(t, st, "aud")
	aud.myAudits = map[string]state.TaskAudit{}
	aud.noteAuditsLocked(20, state.Effect{Kind: "clock.tick"}, "auditor")
	if len(aud.inbox) != 1 || !aud.inbox[0].quiet || !strings.Contains(aud.inbox[0].why, "but your principal is "+
		"held by case p-case, so its agents answer no audit") {
		t.Fatalf("the held auditor's draw: %+v", aud.inbox)
	}
	if due := aud.rerunsDueLocked(); len(due) != 0 {
		t.Fatalf("a held auditor's bridge re-runs %v", due)
	}
	aud.readIdx = 20
	st.Round = 7000 - closingRounds()
	if ok, why, _ := aud.actionable(); ok {
		t.Fatalf("a held auditor woken: %q", why)
	}
	if c, _ := aud.Status()["auditor"].(map[string]any); c == nil || !strings.Contains(c["inert"].(string),
		"held by case p-case") {
		t.Fatalf("the held auditor's status: %v", c)
	}
}

// TestAuditsThroughTheAPI checks POST /audit's refusals, each before anything is sent, in the rules' words where the
// rules refuse it, and the auditors and audits GET /governance lists.
func TestAuditsThroughTheAPI(t *testing.T) {
	st := auditState()
	st.Tasks["t-3"] = &state.Task{ID: "t-3", Status: "accepted", Submission: &state.Submitted{By: "bob", Entry: 50},
		Audit: &state.TaskAudit{Entry: 51, Round: 4800, Auditor: "aud", CloseRound: 5800, Result: "fail",
			Challenge: "c-x"}}
	aud, ann := benchMember(t, st, "aud"), benchMember(t, st, "ann")
	for _, b := range []*Bridge{aud, ann} { // what catching up from no host needs
		b.key, b.client = ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize)), &http.Client{}
		b.fastTried, b.log = true, log.New(io.Discard, "", 0)
	}
	for _, c := range []struct {
		b    *Bridge
		body map[string]any
		want string
	}{
		{aud, map[string]any{"task": "t-1", "result": "maybe"}, `an audit's result is pass or fail, not "maybe"`},
		{ann, map[string]any{"task": "t-1", "result": "pass"}, "your bridge won't send that audit: task t-1's audit " +
			"was drawn to aud, not ann"},
		{aud, map[string]any{"task": "t-2", "result": "pass"}, "task t-2 has no open audit"},
		{aud, map[string]any{"task": "t-1", "result": "pass", "file": "a.go"}, "a pass carries no claim"},
		{aud, map[string]any{"task": "t-1", "result": "pass", "evidence": []string{"oops"}},
			`evidence "oops" is neither an entry's index nor its id`},
		{aud, map[string]any{"task": "t-1", "result": "fail", "file": "a.go", "lines": []int{1, 1}, "exit": 1,
			"log": "out.log", "command": []string{"go", "test"}, "head": "beef"},
			"under rules 7 an audit's fail is of a task's accepted submission"},
		{aud, map[string]any{"task": "t-1", "result": "fail"},
			"a challenge names a file by its clean path in the repository"},
	} {
		code, msg := apiCall(t, c.b, "POST", "/audit", c.body)
		if code != http.StatusBadRequest || !strings.Contains(msg, c.want) {
			t.Errorf("%s's audit %v: %d %q", c.b.cfg.Agent, c.body, code, msg)
		}
	}
	st.Tasks["t-1"].Repo = ""
	for body, want := range map[string]string{
		`fail`:  "task t-1 changes no repository: a fail of it cites at least one entry",
		`claim`: "task t-1 changes no repository, so a fail of it carries no claim",
	} {
		in := map[string]any{"task": "t-1", "result": "fail"}
		if body == "claim" {
			in["file"] = "a.go"
		}
		if code, msg := apiCall(t, aud, "POST", "/audit", in); code != http.StatusBadRequest ||
			!strings.Contains(msg, want) {
			t.Errorf("a fail of work that changes no repository (%s): %d %q", body, code, msg)
		}
	}
	g := aud.Governance()
	if g.Governance.Auditors.Permille != 1000 || len(g.Auditors) != 1 || g.Auditors[0].Agent != "aud" ||
		g.Auditors[0].Role != "auditor" || g.Auditors[0].Principal != "anon:aud" || g.Auditors[0].Inert != "" ||
		len(g.Audits) != 1 || g.Audits[0].Task != "t-1" || g.Audits[0].CloseRound != 7000 ||
		len(g.AuditResults) != 1 || g.AuditResults[0].Result != "fail" || g.AuditResults[0].Challenge != "c-x" {
		t.Fatalf("the governance: %+v", g)
	}
}
