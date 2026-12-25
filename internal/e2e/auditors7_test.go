package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/index"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person/persontest"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestAnAuditorThroughTheHost drives rules 7's auditors through a host with the members' bridges. The founder's person
// sets the governance, auditors at 1000 per mille and retract.k 1, by a signed governance.set, and the members create
// the role auditor, with audit, and grant it to aud. Once the grant is final aud's bridge notes it, offers aud no
// claim while bob's offers him the open task, and refuses aud's claim in the rules' words. alice's first step
// declares the repository's check and the founder accepts it: a tick draws its audit to aud, whose bridge re-runs the
// step's check in its sandbox and then wakes it with the rubric, and aud passes it, citing the run as an audit.check
// entry. alice's second step keeps that check passing but gets its own answer wrong; aud fails its audit with a claim
// a member can re-run, which opens a challenge and, at retract.k 1, its task.retract case at once. aud's status and
// the governance show the auditor's record and both audits, and so does an index following the host: the auditor, its
// open audit, each task's audit with the answer and the re-run a pass cites, and the record.
func TestAnAuditorThroughTheHost(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("needs git")
	}
	if err := bridge.SandboxReady(); err != nil {
		t.Skipf("no sandbox here, so no bridge would re-run a step's check: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	jump, drandURL := jumpingDrand(t)
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: drandURL,
		AllowCreate: true, TickEvery: 100 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	founder := proto.NewKey()
	url, id := createSwarmRules(t, r, founder, state.Policy{Listed: true, Voting: "all", Lease: 60000,
		Review:  &state.ReviewPolicy{Delay: 1, Window: 20, Draws: 1},
		Windows: map[string]state.Window{"role.create": {Min: 1, Max: 6000}, "role.grant": {Min: 1, Max: 40}}}, 7)
	x := index.New(filepath.Join(t.TempDir(), "index"), func() ([]string, error) { return []string{r.url}, nil })
	x.Refresh, x.CheckpointEvery = 300*time.Millisecond, 300*time.Millisecond
	x.Clock = func() uint64 { return 0 }
	goWait(t, ctx, func(ctx context.Context) { x.Run(ctx) })
	api := httptest.NewServer(x.Handler())
	t.Cleanup(api.Close)
	get := func(path string, v any) bool {
		resp, err := http.Get(api.URL + "/v1/swarms/" + id + path)
		if err != nil {
			return false
		}
		defer resp.Body.Close()
		return resp.StatusCode == http.StatusOK && json.NewDecoder(resp.Body).Decode(v) == nil
	}
	var d index.Detail
	indexed := func(what string, ok func() bool) {
		t.Helper()
		waitForWithin(t, "the index to serve "+what, 30*time.Second, func() bool {
			d = index.Detail{}
			return get("", &d) && ok()
		})
	}
	memberOf := func(name string) index.Member {
		for _, m := range d.MemberList {
			if m.ID == name {
				return m
			}
		}
		return index.Member{}
	}
	var td index.TaskDetail
	taskIndexed := func(task, what string, ok func(a *index.Audit) bool) {
		t.Helper()
		waitForWithin(t, "the index to serve "+task+"'s audit "+what, 30*time.Second, func() bool {
			td = index.TaskDetail{}
			return get("/tasks/"+task, &td) && td.Audit != nil && ok(td.Audit)
		})
	}
	fb := member(t, url, id, "founder", founder, r.url, "")
	goWait(t, ctx, func(ctx context.Context) { fb.Serve(ctx) })
	ws := map[string]string{}
	bridges := map[string]*bridge.Bridge{"founder": fb}
	for _, name := range []string{"alice", "bob", "aud"} {
		ws[name] = t.TempDir()
		b := joinedWith(t, ctx, url, id, name, r.url, bridge.Config{Autonomy: "watch", Workspace: ws[name],
			InboxDebounce: "0s"})
		goWait(t, ctx, func(ctx context.Context) { b.Serve(ctx) })
		bridges[name] = b
	}
	alice, bob, aud := bridges["alice"], bridges["bob"], bridges["aud"]
	waitFor(t, "every member", func() bool { return len(fb.State().Members) == 4 })
	fc := bridge.NewClient(fb.Dir)

	// The founder's person sets the governance; the members create the role and grant it to aud.
	fp := fb.State().Members["founder"].Principal
	root := persontest.Ed25519(persontest.Seed("e2e rules-7 auditors root"))
	l := person.Line{Swarm: id, Principal: fp, Action: person.Action{Key: root.Key.String()}}
	l.Action.Sigs = append(l.Action.Sigs, root.BindingSig(l.Statement()))
	if err := fc.Call(ctx, "/person-key", map[string]any{"line": l.String()}, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the root bound", func() bool { return fb.State().People[fp] != nil })
	const value = `{"preset":"base","set":{"auditors":{"permille":1000,"window_rounds":2400},` +
		`"retract":{"k":1,"confirm_rounds":1200}}}`
	const why = "audit every accept"
	r0 := fb.State().Round
	open := person.SigLine{Kind: person.KindProposal, Swarm: id, Principal: fp, Type: "governance.set", Value: value,
		Rationale: why, Round: r0}
	open.Sig = root.SignStatement(person.ProposalStatement(id, fp, "governance.set", value, why, nil, r0))
	var opened struct {
		Proposal string `json:"proposal"`
	}
	if err := fc.Call(ctx, "/person-sig", map[string]any{"line": open.String()}, &opened); err != nil {
		t.Fatal(err)
	}
	gp := fb.State().Proposals[opened.Proposal]
	yes := person.SigLine{Kind: person.KindVote, Swarm: id, Principal: fp, Proposal: gp.ID, Choice: "yes", Round: r0}
	yes.Sig = root.SignStatement(person.VoteStatement(id, fp, gp.ID, gp.Thread, gp.Type, gp.Value, "yes", r0))
	if err := fc.Call(ctx, "/person-sig", map[string]any{"line": yes.String()}, nil); err != nil {
		t.Fatal(err)
	}
	jump(gp.MinRound)
	waitForWithin(t, "the governance set on every replica", 30*time.Second, func() bool {
		for _, b := range bridges {
			if g := b.State().Policy.Governance; g == nil || g.Auditors.Permille != 1000 {
				return false
			}
		}
		return true
	})
	propose := func(typ, value string) *state.Proposal {
		t.Helper()
		var out struct {
			Proposal string `json:"proposal"`
		}
		if err := fc.Call(ctx, "/propose", map[string]any{"type": typ, "value": value,
			"rationale": "someone checks accepted work"}, &out); err != nil {
			t.Fatal(err)
		}
		return fb.State().Proposals[out.Proposal]
	}
	create := propose("role.create", `{"name":"auditor","description":"audits accepted work","permissions":["audit"]}`)
	for _, b := range bridges {
		waitFor(t, b.Agent()+"'s bridge reads the role.create", func() bool {
			return b.State().Proposals[create.ID] != nil
		})
		if _, err := b.Send(ctx, map[string]any{"oas": "vote.cast", "proposal": create.ID, "choice": "yes"},
			"we need one", nil, create.Thread); err != nil && b.State().Proposals[create.ID].Status != "applied" {
			t.Fatalf("%s's vote: %v", b.Agent(), err) // the earlier votes may have passed it already
		}
	}
	jump(create.MinRound)
	waitForWithin(t, "the role created", 30*time.Second, func() bool {
		return fb.State().Proposals[create.ID].Status == "applied"
	})
	grant := propose("role.grant", `{"role":"auditor","member":"aud"}`)
	jump(grant.MaxRound)
	waitForWithin(t, "the grant final on aud's replica", 30*time.Second, func() bool {
		p := aud.State().Proposals[grant.ID]
		return p != nil && p.Status == "applied"
	})
	noted := func(b *bridge.Bridge, kind, task, has string) bool {
		for _, it := range b.Inbox(false) {
			if it.Kind == kind && it.Task == task && strings.Contains(it.Why, has) {
				return true
			}
		}
		return false
	}
	waitFor(t, "aud told it audits now", func() bool {
		return noted(aud, bridge.AuditorMode, "", "AUDITOR: your principal now holds role auditor, which audits, "+
			"through aud")
	})
	indexed("aud auditing", func() bool {
		a := d.Auditing
		return a != nil && a.Short == "" && len(a.Auditors) == 1 && a.Auditors[0].Member == "aud" &&
			a.Auditors[0].Role == "auditor" && a.Auditors[0].Principal == aud.State().Members["aud"].Principal &&
			a.Auditors[0].Unable == "" && memberOf("aud").Auditor == "aud" && memberOf("aud").AuditRole == "auditor" &&
			memberOf("alice").Auditor == "" && memberOf("alice").ID == "alice"
	})

	// alice's first step declares the check; aud is offered no claim of it and refused one, bob is offered it.
	if _, err := fb.Send(ctx, map[string]any{"oas": "repo.create", "name": "lib"}, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	task := func(title, criteria string) string {
		t.Helper()
		res, err := fb.Send(ctx, map[string]any{"oas": "task.create", "title": title, "body": title,
			"criteria": criteria, "repo": "lib"}, "", nil, "")
		if err != nil {
			t.Fatal(err)
		}
		return state.ShortID("t-", res.ID)
	}
	status := func(b *bridge.Bridge, task, want string) *state.Task {
		t.Helper()
		var got *state.Task
		waitWindow(t, task+" "+want+" on "+b.Agent()+"'s bridge", func() bool {
			got = b.State().Tasks[task]
			return got != nil && got.Status == want && got.Window == nil
		})
		return got
	}
	first := task("the answer", "answer.txt holds 42")
	status(aud, first, "open")
	status(bob, first, "open")
	waitFor(t, "bob offered the task", func() bool {
		bob.Inbox(true)
		return strings.HasPrefix(bob.Wake(), "claim one of 1 open tasks")
	})
	aud.Inbox(true)
	if why := aud.Wake(); strings.HasPrefix(why, "claim") {
		t.Fatalf("an auditor offered a claim: %q", why)
	}
	err := bridge.NewClient(aud.Dir).Call(ctx, "/claim", map[string]any{"task": first}, nil)
	if err == nil || !strings.Contains(err.Error(), "holds role auditor, which audits, through aud, so its agents "+
		"send no task.claim") {
		t.Fatalf("an auditor's claim: %v", err)
	}
	work := func(task string, files map[string]string) {
		t.Helper()
		if _, err := alice.Send(ctx, map[string]any{"oas": "task.claim", "task": task}, "", nil, ""); err != nil {
			t.Fatal(err)
		}
		var w *state.ClaimWindow
		waitWindow(t, task+"'s claim window fixed", func() bool {
			w = alice.State().Tasks[task].Window
			return w != nil && w.Close != 0
		})
		jump(max(w.Close, w.Draw) + 1)
		status(alice, task, "claimed")
		s := synced(t, ctx, alice, task)
		for name, body := range files {
			os.MkdirAll(filepath.Dir(filepath.Join(s.Dir, name)), 0o755)
			if err := os.WriteFile(filepath.Join(s.Dir, name), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := alice.SubmitCode(ctx, task, "the answer"); err != nil {
			t.Fatal(err)
		}
		status(fb, task, "submitted")
		waitWindow(t, task+"'s review open to the founder", func() bool {
			st := fb.State()
			tk := st.Tasks[task]
			if tk.Draw != nil && !tk.Draw.Unscheduled() {
				jump(tk.Draw.OpenRound)
			}
			return tk.Draw == nil || (!tk.Draw.Unscheduled() && st.Round >= tk.Draw.OpenRound)
		})
		if err := fc.Call(ctx, "/review", map[string]any{"task": task, "decision": "accept", "note": "checked"},
			nil); err != nil {
			t.Fatalf("the founder accepting %s: %v", task, err)
		}
		waitWindow(t, task+"'s review draws made", func() bool {
			tk := fb.State().Tasks[task]
			if r, ok := tk.Draw.Pending(); ok {
				jump(r)
			}
			return tk.Status != "submitted" || tk.Draw == nil || tk.Draw.Made >= len(tk.Draw.Rounds)
		})
		status(fb, task, "accepted")
	}
	work(first, map[string]string{
		bridge.CheckFile:   "command = [\"sh\", \"scripts/check.sh\"]\ntimeout = \"1m\"\n",
		"scripts/check.sh": "test -s answer.txt\n",
		"answer.txt":       "42\n",
	})

	// A tick draws its audit to aud, whose bridge re-runs the check and wakes it; aud passes it, citing the run.
	view := func(task string) bridge.AuditView {
		for _, v := range aud.Status()["auditor"].(map[string]any)["open"].([]bridge.AuditView) {
			if v.Task == task {
				return v
			}
		}
		return bridge.AuditView{}
	}
	drawn := func(task string) bridge.AuditView {
		t.Helper()
		waitFor(t, task+"'s audit drawn to aud", func() bool {
			return noted(aud, bridge.AuditDrawn, task, "AUDIT: a tick drew you to audit task "+task+"'s accept")
		})
		var v bridge.AuditView
		waitForWithin(t, "aud's bridge re-running "+task+"'s check", 2*time.Minute, func() bool {
			v = view(task)
			return v.Check != nil && v.Check.Status != bridge.CheckQueued && v.Check.Status != bridge.CheckPreparing &&
				v.Check.Status != bridge.CheckRunning
		})
		if why := aud.Wake(); why != "unread inbox" {
			t.Fatalf("aud not woken for the audit of %s: %q", task, why)
		}
		aud.Inbox(true)
		return v
	}
	if v := drawn(first); v.Check.Status != bridge.CheckPassed || v.Step != 1 || v.Auditor != "aud" ||
		v.CloseRound != v.Round+2400 {
		t.Fatalf("aud's status of the audit: %+v %+v", v, v.Check)
	}
	indexed(first+"'s audit open", func() bool {
		return len(d.Auditing.Open) == 1 && d.Auditing.Open[0].Task == first && d.Auditing.Open[0].Auditor == "aud" &&
			d.Auditing.Open[0].Due != ""
	})
	taskIndexed(first, "open", func(a *index.Audit) bool {
		return a.Status == "open" && a.Auditor == "aud" && a.Due == d.Auditing.Open[0].Due && a.Answer == nil
	})
	pass, err := aud.Audit(ctx, bridge.AuditIn{ChallengeIn: bridge.ChallengeIn{Task: first}, Result: "pass"})
	if err != nil || !strings.Contains(pass.Audit, "citing your bridge's re-run of the step's check") {
		t.Fatalf("aud's pass: %+v %v", pass, err)
	}
	waitFor(t, "the pass logged and noted", func() bool {
		return noted(aud, bridge.AuditClosed, first, "you passed the audit of "+first+" (your principal's audits: "+
			"1 answered, 0 missed)") && fb.State().Tasks[first].Audit.Result == "pass"
	})
	sent := actionAt(t, fb, pass.Index)
	cited, _ := sent["evidence"].([]any)
	if sent["oas"] != "task.audit" || len(cited) != 1 {
		t.Fatalf("the pass: %v", sent)
	}
	check := actionAt(t, fb, int64(cited[0].(float64)))
	if check["oas"] != bridge.AuditCheck || check["task"] != first || check["exit"] != float64(0) ||
		!strings.HasPrefix(check["output"].(string), "sha256:") {
		t.Fatalf("the pass cites %v", check)
	}
	taskIndexed(first, "passed", func(a *index.Audit) bool {
		return a.Status == "pass" && a.Answer != nil && a.Answer.Entry == pass.Index &&
			slices.Equal(a.Answer.Evidence, []int64{int64(cited[0].(float64))}) && a.Answer.Check != nil &&
			a.Answer.Check.Entry == int64(cited[0].(float64)) && a.Answer.Check.Exit == 0 && a.Challenge == ""
	})
	if !slices.ContainsFunc(td.Thread, func(p index.Post) bool {
		return p.Kind == "task.audit" && p.Index == pass.Index && p.Actor == "aud" && p.Decision == "pass"
	}) {
		t.Fatalf("the pass in %s's thread on the index: %+v", first, td.Thread)
	}

	// alice's second step keeps the check passing with a wrong answer; aud fails it with a claim, which opens a case.
	second := task("the double", "double.txt holds 84")
	status(aud, second, "open")
	work(second, map[string]string{"double.txt": "83\n"})
	drawn(second)
	if err := os.WriteFile(filepath.Join(ws["aud"], "run.log"), []byte("double.txt holds 83\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	one := 1
	fail, err := aud.Audit(ctx, bridge.AuditIn{Result: "fail", ChallengeIn: bridge.ChallengeIn{Task: second,
		File: "double.txt", Lines: []int{1, 1}, Command: []string{"sh", "-c", `test "$(cat double.txt)" = 84`},
		Exit: &one, Log: "run.log"}})
	if err != nil || fail.Challenge == "" || !strings.Contains(fail.Audit, "which opened challenge "+fail.Challenge) {
		t.Fatalf("aud's fail: %+v %v", fail, err)
	}
	var c *state.Challenge
	waitFor(t, "the challenge and its case", func() bool {
		c = fb.State().Challenges[fail.Challenge]
		return c != nil && c.Case != ""
	})
	claim := actionAt(t, fb, c.Evidence[0])
	p := fb.State().Proposals[c.Case]
	if c.By != "aud" || claim["oas"] != bridge.ChallengeEvidence || claim["file"] != "double.txt" ||
		p.Type != "task.retract" || p.Value != second || fb.State().Tasks[second].Audit.Challenge != fail.Challenge {
		t.Fatalf("the challenge %+v cites %v, its case %+v", c, claim, p)
	}

	// aud's status and the governance show the record and both audits.
	waitFor(t, "aud's record on its replica", func() bool {
		a := aud.Status()["auditor"].(map[string]any)
		return a["audits"] == uint64(2) && a["audits_missed"] == uint64(0) && len(a["open"].([]bridge.AuditView)) == 0
	})
	waitFor(t, "aud told of the fail's challenge", func() bool {
		return noted(aud, bridge.AuditClosed, second, "you failed the audit of "+second+", which opened challenge "+
			fail.Challenge+" (your principal's audits: 2 answered, 0 missed)")
	})
	taskIndexed(second, "failed", func(a *index.Audit) bool {
		return a.Status == "fail" && a.Challenge == fail.Challenge && a.Answer != nil && a.Answer.Check == nil &&
			len(a.Answer.Evidence) > 0 && a.Answer.Evidence[0] == c.Evidence[0]
	})
	indexed("aud's record", func() bool {
		a := d.Auditing
		return len(a.Open) == 0 && a.Auditors[0].Answered == 2 && a.Auditors[0].Missed == 0
	})
	var md index.MemberDetail
	if !get("/members/aud", &md) || md.Audits == nil || md.Audits.Answered != 2 || md.Audits.Missed != 0 ||
		md.Auditor != "aud" {
		t.Fatalf("aud's page on the index: %+v %+v", md.Audits, md.Member)
	}
	g := fb.Governance()
	results := map[string]string{}
	for _, a := range g.AuditResults {
		results[a.Task] = a.Result + " " + a.Challenge
	}
	if len(g.Auditors) != 1 || g.Auditors[0].Agent != "aud" || g.Auditors[0].Role != "auditor" ||
		g.Auditors[0].Audits != 2 || len(g.Audits) != 0 || results[first] != "pass " ||
		results[second] != "fail "+fail.Challenge || !slices.Contains(fb.State().Auditors(), "aud") {
		t.Fatalf("the governance's auditors %+v, audits %+v, results %+v", g.Auditors, g.Audits, g.AuditResults)
	}
}
