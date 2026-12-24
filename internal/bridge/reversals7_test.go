package bridge

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestARepairUndoesTheRetractedLines checks what a rules-7 repair must undo: every line the retracted step added that
// the repair's head still holds as the step's commits wrote it, white space aside. A line a later step rewrote is
// that step's; a line only re-indented is still the retracted step's; a repair that replaces or deletes each line
// keeps none.
func TestARepairUndoesTheRetractedLines(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("needs git")
	}
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "core.hooksPath=/dev/null", "-c", "user.name=t", "-c",
			"user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	commit := func(files map[string]string, gone ...string) string {
		t.Helper()
		for name, body := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		for _, name := range gone {
			run("rm", "-q", name)
		}
		run("add", "-A")
		run("commit", "-q", "--allow-empty", "-m", "step")
		return run("rev-parse", "HEAD")
	}
	run("init", "-q")
	first := commit(map[string]string{"README": "lib\n"})
	retracted := commit(map[string]string{"answer.txt": "41\n", "lib.go": "a := 1\nb := 2\nc := 3\n"})
	later := commit(map[string]string{"lib.go": "a := 1\nb := 20\nc := 3\n"})
	b := &Bridge{cfg: Config{Agent: "erin"}}
	ctx := context.Background()
	kept := func(step state.RepoStep, head string) string { return b.keptLines(ctx, dir, step, head) }

	step := state.RepoStep{Base: first, Head: retracted}
	run("checkout", "-q", "-b", "partial", later)
	partial := commit(map[string]string{"answer.txt": "42\n", "lib.go": "a := 1\nb := 20\n  c := 3\n"})
	if got := kept(step, partial); got != "lib.go (2 lines from line 1)" {
		t.Fatalf("a repair that keeps two of the step's lines, one re-indented: %q", got)
	}
	run("checkout", "-q", "-b", "whole", later)
	whole := commit(map[string]string{"answer.txt": "42\n", "lib.go": "a := 10\nb := 20\n"})
	if got := kept(step, whole); got != "" {
		t.Fatalf("a repair that replaces or deletes each of the step's lines: %q", got)
	}
	run("checkout", "-q", "-b", "none", later)
	if got := kept(step, commit(nil)); got != "answer.txt (1 line from line 1), lib.go (2 lines from line 1)" {
		t.Fatalf("a repair that changes nothing: %q", got)
	}
	// The first step of a repository has no base: everything it added counts.
	run("checkout", "-q", "-b", "readme", later)
	if got := kept(state.RepoStep{Head: first}, commit(map[string]string{"answer.txt": "42\n"}, "lib.go")); got !=
		"README (1 line from line 1)" {
		t.Fatalf("a repair of the first step: %q", got)
	}
}

// reversalState is a rules-7 state with retraction at k 2: lib's step 1, alice's, is task t-1's accepted submission,
// which the founder accepted, and bob's challenge c-1 of it, citing his claim at entry 41, is open.
func reversalState() (*state.State, *reversal) {
	head := strings.Repeat("a1", 20)
	st := state.New()
	st.SwarmID, st.Rules, st.Round = "oas1reversal", 7, 5000
	st.Policy.Governance = &state.Governance{Preset: "base", Overrides: []string{"window", "retract"},
		Adjudicator: "electorate", Rule: "margin", Window: state.Window{Min: 30, Max: 6000},
		Retract: state.Retract{K: 2, ConfirmRounds: 1200}}
	for _, id := range []string{"founder", "alice", "bob", "carol", "dave"} {
		st.Members[id] = &state.Member{ID: id, Principal: "anon:" + id}
	}
	st.Tasks["t-1"] = &state.Task{ID: "t-1", Title: "the answer", Status: "accepted", Repo: "lib", Reviewer: "founder",
		Submission: &state.Submitted{By: "alice", Entry: 40, Git: &state.GitChange{Head: head}}}
	st.Repos = map[string]*state.Repo{"lib": {Name: "lib", Head: head,
		Steps: []state.RepoStep{{Head: head, Entry: 40, Task: "t-1"}}}}
	st.Challenges = map[string]*state.Challenge{"c-1": {Task: "t-1", By: "bob", Evidence: []int64{41}, Round: 4990,
		CloseRound: 6190, Status: "open"}}
	one := 1
	r := &reversal{id: "c-1", entry: "sha256:" + strings.Repeat("c1", 32), index: 42, step: 1, head: head, at: 41,
		mine: -1, e: challengeEntry{Repo: "lib", Task: "t-1", Head: head, File: "answer.txt", Lines: []int{1, 1},
			Command: []string{"sh", "-c", "test $(cat answer.txt) = 42"}, Exit: &one}}
	r.key = rerunKey7(r.e, "")
	return st, r
}

// reversalMember is agent's bridge on st, reading r.
func reversalMember(st *state.State, r *reversal, agent string) *Bridge {
	return &Bridge{st: st, cfg: Config{Agent: agent}, reversals: map[string]*reversal{r.id: r},
		reversalOrder: []string{r.id}}
}

// TestAConfirmWakesOnlyOnAReproducedRun checks who a rules-7 challenge wakes to confirm it: a member who may confirm
// it, once its bridge's re-run ended with the challenge's exit, and once. A run that exits otherwise wakes no one,
// and neither the challenger, the worker nor its accepting reviewer is woken, nor has its bridge re-run it.
func TestAConfirmWakesOnlyOnAReproducedRun(t *testing.T) {
	st, r := reversalState()
	carol := reversalMember(st, r, "carol")
	if !carol.reversalRerunDueLocked(r) {
		t.Fatal("carol's bridge doesn't re-run the challenge")
	}
	for _, id := range []string{"alice", "bob", "founder"} {
		if b := reversalMember(st, r, id); b.reversalRerunDueLocked(r) || st.CanConfirm(id, "c-1") == nil {
			t.Fatalf("%s's bridge re-runs a challenge it can't confirm", id)
		}
	}
	if cid, why := carol.confirmDueLocked(); cid != "" {
		t.Fatalf("a wake before the run: %s %s", cid, why)
	}
	zero, one := 0, 1
	carol.challengeRuns = map[string]*CheckRun{r.key: {Status: CheckPassed, Exit: &zero}}
	if cid, why := carol.confirmDueLocked(); cid != "" {
		t.Fatalf("a wake on a run that didn't reproduce: %s %s", cid, why)
	}
	carol.challengeRuns[r.key] = &CheckRun{Status: CheckFailed, Exit: &one}
	cid, why := carol.confirmDueLocked()
	if cid != "c-1" || !strings.Contains(why, "it exited 1, as the challenge says") ||
		!strings.Contains(why, "2 principals must stand behind it by round 6190") {
		t.Fatalf("the wake on a reproduced run: %s %q", cid, why)
	}
	carol.offeredChallenges = map[string]bool{"c-1": true}
	if cid, _ := carol.confirmDueLocked(); cid != "" {
		t.Fatal("a challenge offered twice")
	}
	alice := reversalMember(st, r, "alice")
	alice.challengeRuns = carol.challengeRuns
	if cid, _ := alice.confirmDueLocked(); cid != "" {
		t.Fatal("the worker woken to confirm a challenge of its own work")
	}
}

// TestACaseSeatVotesWithTheRubric checks a task.retract case's wake: a seat is woken to vote with the rubric only once
// its bridge's re-run of the challenge isn't due or running, and the case's view shows the seats and the parties.
func TestACaseSeatVotesWithTheRubric(t *testing.T) {
	st, r := reversalState()
	c := st.Challenges["c-1"]
	c.Status, c.Case = "heard", "p-c1"
	c.Confirmations = []state.Confirmation{{By: "carol", Evidence: []int64{43}, Round: 4995}}
	p := &state.Proposal{ID: "p-c1", Type: "task.retract", Value: "t-1", Proposer: "bob", Status: "open",
		Adjudicator: "electorate", Rule: "margin", MinRound: 5030, MaxRound: 11000, Electorate: []string{"dave"},
		Parties: []string{"anon:alice", "anon:bob", "anon:carol", "anon:founder"}, Votes: map[string]string{}}
	st.Proposals[p.ID] = p
	dave := reversalMember(st, r, "dave")
	if !dave.reversalRerunDueLocked(r) || !dave.caseWaitsRunLocked(p) {
		t.Fatal("a seat's vote doesn't wait for its bridge's re-run")
	}
	one := 1
	dave.challengeRuns = map[string]*CheckRun{r.key: {Status: CheckFailed, Exit: &one}}
	if dave.caseWaitsRunLocked(p) {
		t.Fatal("a seat's vote waits for a re-run that ended")
	}
	if why := dave.voteWakeLocked(p); !strings.Contains(why, "vote on p-c1, the task.retract case on t-1") ||
		!strings.Contains(why, retractRubric) {
		t.Fatalf("the seat's wake: %q", why)
	}
	v := dave.caseViewLocked(p)
	if !v.YourSeat || v.YouVoted || v.Retracted || len(v.Parties) != 4 {
		t.Fatalf("the case as dave sees it: %+v", v)
	}
	p.Votes["dave"] = "yes"
	if dave.reversalRerunDueLocked(r) {
		t.Fatal("a seat that voted re-runs the challenge")
	}
}

// TestARetractionCaseOpeningWakesItsJuror checks the note a task.retract case's opening files its seats: a juror
// seated on it is woken, its note naming swarm_juror, which shows the case as data, and a seat on the electorate is
// told to read it with swarm_proposal.
func TestARetractionCaseOpeningWakesItsJuror(t *testing.T) {
	st, r := reversalState()
	g := st.Policy.Governance
	g.Adjudicator, g.Jurors, g.Rule = "jurors", 3, "majority"
	st.Jurors = map[string]*state.Juror{}
	for _, id := range []string{"dave", "erin", "fay"} {
		st.Members[id] = &state.Member{ID: id, Principal: "anon:" + id}
		st.Jurors[id] = &state.Juror{Principal: "anon:" + id, Round: 4000, Proposal: "p-seat"}
	}
	c := st.Challenges["c-1"]
	c.Status, c.Case = "heard", "p-c1"
	p := &state.Proposal{ID: "p-c1", Type: "task.retract", Value: "t-1", Proposer: "bob", Status: "open",
		Adjudicator: "jurors", Rule: "majority", MinRound: 5030, MaxRound: 11000,
		Electorate: []string{"dave", "erin", "fay"}, Parties: []string{"anon:alice", "anon:bob", "anon:founder"},
		Votes: map[string]string{}}
	st.Proposals[p.ID] = p
	seat := func() *Bridge {
		b := reversalMember(st, r, "dave")
		b.cfg.Autonomy, b.cfg.InboxDebounce, b.cfg.FirstVoteDone = "work", "0s", true
		return b
	}
	dave := seat()
	if why := dave.Wake(); why != "" {
		t.Fatalf("a juror woken before its case opened: %q", why)
	}
	dave.caseOpenedLocked(50, r, c)
	if why := dave.Wake(); why != inboxWake {
		t.Fatalf("the case opening didn't wake its juror: %q", why)
	}
	if unread := dave.wakeNotesLocked(); len(unread) != 1 ||
		!strings.Contains(unread[0].why, "task.retract case p-c1 on t-1") ||
		!strings.Contains(unread[0].why, "Read it with swarm_juror (oas juror p-c1).") ||
		!strings.Contains(unread[0].why, retractRubric) {
		t.Fatalf("the juror's note: %+v", unread)
	}

	st.Jurors = map[string]*state.Juror{}
	p.Adjudicator, p.Rule, p.Electorate = "electorate", "margin", []string{"dave"}
	dave = seat()
	dave.caseOpenedLocked(50, r, c)
	if len(dave.inbox) != 1 || !strings.Contains(dave.inbox[0].why, "Read it with swarm_proposal.") ||
		strings.Contains(dave.inbox[0].why, "swarm_juror") || !strings.Contains(dave.inbox[0].why, retractRubric) {
		t.Fatalf("the electorate seat's note: %+v", dave.inbox)
	}
}

// TestARetractedPrincipalTakesNeitherTheTaskNorItsRepair checks the bridge's refusals after a retraction: the
// retracted worker's principal sends no claim or submission of the task or its repair, and its worker loop offers
// neither, while another principal may take both.
func TestARetractedPrincipalTakesNeitherTheTaskNorItsRepair(t *testing.T) {
	st, r := reversalState()
	tk := st.Tasks["t-1"]
	tk.Status, tk.Submission, tk.Reviewer = "open", nil, ""
	tk.Retractions = []state.Retraction{{Case: "p-c1", Round: 5030, Worker: "alice", Submission: 40}}
	st.Tasks["t-c1"] = &state.Task{ID: "t-c1", Title: "Repair: undo t-1", Status: "open", Repo: "lib", Repairs: "t-1"}
	for _, task := range []string{"t-1", "t-c1"} {
		if err := reversalMember(st, r, "alice").repairWorkRefusalLocked(task, "alice"); err == nil ||
			!strings.Contains(err.Error(), "a retraction took back your principal's work") {
			t.Fatalf("alice's claim of %s: %v", task, err)
		}
		if mayTake(st, st.Tasks[task], "alice") {
			t.Fatalf("alice's worker would take %s", task)
		}
		if err := reversalMember(st, r, "dave").repairWorkRefusalLocked(task, "dave"); err != nil {
			t.Fatalf("dave's claim of %s: %v", task, err)
		}
	}
	if step, ok := st.RetractedStep("t-c1"); !ok || step.Entry != 40 {
		t.Fatalf("the repair's retracted step: %+v %v", step, ok)
	}
}

// TestRules7GovernanceAndEvidenceThroughTheAPI reads the governance through the bridge's API, and has it refuse a
// proposal's evidence where the rules take none and require it where they do, before anything is sent.
func TestRules7GovernanceAndEvidenceThroughTheAPI(t *testing.T) {
	st, r := reversalState()
	b := reversalMember(st, r, "carol")
	rec := httptest.NewRecorder()
	b.api().ServeHTTP(rec, httptest.NewRequest("GET", "/governance", nil))
	var g GovernanceView
	if err := json.Unmarshal(rec.Body.Bytes(), &g); err != nil || !g.Chosen || g.Governance.Retract.K != 2 ||
		len(g.Challenges) != 1 || g.Challenges[0].ID != "c-1" || g.Challenges[0].Behind != 1 ||
		!strings.Contains(g.ToChange, "oas propose governance.set") ||
		!strings.Contains(g.Retraction, "2 principals behind a challenge within 1200 rounds") {
		t.Fatalf("the governance: %s %v", rec.Body.Bytes(), err)
	}
	for _, c := range []struct {
		rules    int
		typ      string
		evidence []string
		want     string
	}{
		{6, "member.remove", []string{"1"}, "a member.remove names evidence under rules 7, and this swarm runs rules 6"},
		{7, "member.remove", nil, "under rules 7 a member.remove names 1 to 10 entries of the log it is about"},
		{7, "member.remove", strings.Fields("1 2 3 4 5 6 7 8 9 10 11"), "names 1 to 10 entries"},
		{7, "member.remove", []string{"oops"}, `evidence "oops" is neither an entry's index nor its id`},
		{7, "goal.set", []string{"1"}, "only a member.remove or a repo.reset names evidence"},
	} {
		st.Rules = c.rules
		code, msg := apiCall(t, b, "POST", "/propose", map[string]any{"type": c.typ, "value": "mallory",
			"rationale": "it approved its own work", "evidence": c.evidence})
		if code != http.StatusBadRequest || !strings.Contains(msg, c.want) {
			t.Errorf("rules %d, %s with evidence %v: %d %q", c.rules, c.typ, c.evidence, code, msg)
		}
	}
	st.Rules = 6
	rec = httptest.NewRecorder()
	b.api().ServeHTTP(rec, httptest.NewRequest("GET", "/governance", nil))
	if !strings.Contains(rec.Body.String(), "rules 7 brings governance; this swarm runs rules 6") {
		t.Fatalf("the governance before rules 7: %s", rec.Body.Bytes())
	}
}

// TestAResetCitesItsEvidence checks a rules-7 repo.reset's evidence through the bridge's own proposal path: up to 10
// entries the replica holds, in the order named, or none, and refused as the rules refuse it (one not logged, one
// twice, 11) and before rules 7; the proposal shows each entry it cites, as a removal's does.
func TestAResetCitesItsEvidence(t *testing.T) {
	st, r := reversalState()
	b := reversalMember(st, r, "carol")
	for i, text := range []string{"step 1 doesn't build", "nor on mine", "the same error"} {
		m, err := proto.NewMessage("", map[string]any{"oas": "msg.post"}, text)
		if err != nil {
			t.Fatal(err)
		}
		if err := proto.Sign(&m, proto.Meta{Author: "bob"}, proto.NewKey()); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(m)
		b.entries.add(host.Entry{Index: int64(i), Message: raw}, 0)
	}
	st.Entries = 3
	b.mu.Lock()
	ev, err := b.proposalEvidenceLocked("repo.reset", []string{"2", "0"})
	none, noneErr := b.proposalEvidenceLocked("repo.reset", nil)
	b.mu.Unlock()
	if err != nil || len(ev) != 2 || ev[0] != 2 || ev[1] != 0 {
		t.Fatalf("a reset citing entries 2 and 0: %v %v", ev, err)
	}
	if none != nil || noneErr != nil {
		t.Fatalf("a reset citing none: %v %v", none, noneErr)
	}
	for _, c := range []struct {
		rules    int
		evidence []string
		want     string
	}{
		{7, []string{"3"}, "the log has entries 0 to 2"},
		{7, []string{"1", "1"}, "evidence names entry 1 twice"},
		{7, strings.Fields("0 1 2 3 4 5 6 7 8 9 10"), "a repo.reset names 0 to 10 entries"},
		{6, []string{"1"}, "a repo.reset names evidence under rules 7, and this swarm runs rules 6"},
	} {
		st.Rules = c.rules
		b.mu.Lock()
		_, err := b.proposalEvidenceLocked("repo.reset", c.evidence)
		b.mu.Unlock()
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("rules %d, a reset citing %v: %v, want %q", c.rules, c.evidence, err, c.want)
		}
	}
	st.Rules = 7
	st.Proposals["p-9"] = &state.Proposal{ID: "p-9", Type: "repo.reset", Value: "lib@0", Status: "open",
		OpenedAt: 4990, Evidence: []int64{2, 0}}
	for _, p := range b.Proposals() {
		if p.ID != "p-9" {
			continue
		}
		if len(p.EvidenceEntries) != 2 || p.EvidenceEntries[0].Index != 2 || p.EvidenceEntries[0].Author != "bob" ||
			!strings.Contains(p.EvidenceEntries[1].Text, "step 1 doesn't build") {
			t.Fatalf("the reset's evidence as the proposal shows it: %+v", p.EvidenceEntries)
		}
		return
	}
	t.Fatal("the reset isn't among the proposals")
}

// TestAReturnedStepNamesItsReplay checks the item a fair reset's returned step files for its worker: the bridge
// resubmits it as after any head move, and the item says by when the accept's credit goes back.
func TestAReturnedStepNamesItsReplay(t *testing.T) {
	task := &state.Task{ID: "t-1", Repo: "lib", Claimant: "alice"}
	if why := requeuedWhy(task, "alice"); !strings.Contains(why, "doesn't count against you") {
		t.Fatalf("a head move: %s", why)
	}
	task.Replay = &state.Replay{Worker: "alice", UntilRound: 9000}
	if why := requeuedWhy(task, "alice"); !strings.Contains(why, "a fair reset of lib") ||
		!strings.Contains(why, "until round 9000") {
		t.Fatalf("a returned step: %s", why)
	}
}
