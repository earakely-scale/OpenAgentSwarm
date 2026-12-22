package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// codeSwarm is a swarm with one repository, lib, whose founder reviews through its daemon's API, as swarm_review does.
type codeSwarm struct {
	t             *testing.T
	ctx           context.Context
	url, id, host string
	fb            *bridge.Bridge
}

func newCodeSwarm(t *testing.T) *codeSwarm {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("needs git")
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	r := startHost(t, t.TempDir(), proto.NewKey(), fakeDrand(t), "", "")
	founder := proto.NewKey()
	url, id := createSwarm(t, r, founder)
	fb := member(t, url, id, "founder", founder, r.url, "")
	goWait(t, ctx, func(ctx context.Context) { fb.Serve(ctx) })
	if _, err := fb.Send(ctx, map[string]any{"oas": "repo.create", "name": "lib"}, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	return &codeSwarm{t: t, ctx: ctx, url: url, id: id, host: r.url, fb: fb}
}

// join adds a member in autonomy, with auto_resubmit as setting (nil: left out), and runs its daemon. With no
// harness, a member in work autonomy has no headless worker.
func (s *codeSwarm) join(agent, autonomy string, setting *bool) *bridge.Bridge {
	cfg := bridge.Config{Autonomy: autonomy, Workspace: s.t.TempDir(), AutoResubmit: setting}
	b := joinedWith(s.t, s.ctx, s.url, s.id, agent, s.host, cfg)
	goWait(s.t, s.ctx, func(ctx context.Context) { b.Serve(ctx) })
	return b
}

func (s *codeSwarm) task(title string) string {
	s.t.Helper()
	res, err := s.fb.Send(s.ctx, map[string]any{"oas": "task.create", "title": title, "criteria": "works",
		"starter": true, "repo": "lib"}, "", nil, "")
	if err != nil {
		s.t.Fatal(err)
	}
	return state.ShortID("t-", res.ID)
}

// change has b claim task and submit a change that writes file.
func (s *codeSwarm) change(b *bridge.Bridge, task, file, body, summary string) *state.Task {
	s.t.Helper()
	if _, err := b.Send(s.ctx, map[string]any{"oas": "task.claim", "task": task}, "", nil, ""); err != nil {
		s.t.Fatal(err)
	}
	waitTask(s.t, b, task, "claimed")
	os.WriteFile(filepath.Join(synced(s.t, s.ctx, b, task).Dir, file), []byte(body), 0o644)
	if _, err := b.SubmitCode(s.ctx, task, summary); err != nil {
		s.t.Fatal(err)
	}
	return waitTask(s.t, s.fb, task, "submitted")
}

func (s *codeSwarm) call(path string, body, out any) error {
	return bridge.NewClient(s.fb.Dir).Call(s.ctx, path, body, out)
}

// accept has the founder accept task and returns the head it moved to.
func (s *codeSwarm) accept(task string) string {
	s.t.Helper()
	if err := s.call("/review", map[string]any{"task": task, "decision": "accept"}, nil); err != nil {
		s.t.Fatalf("accepting %s: %v", task, err)
	}
	return waitTask(s.t, s.fb, task, "accepted").Submission.Git.Head
}

// resubmitted waits for task to be submitted again on head.
func (s *codeSwarm) resubmitted(task, head string) *state.Task {
	s.t.Helper()
	for i := 0; i < 300; i++ {
		if t, ok := s.fb.Task(task); ok && t.Status == "submitted" && t.Submission.Git.Base == head {
			return t
		}
		time.Sleep(50 * time.Millisecond)
	}
	t, _ := s.fb.Task(task)
	s.t.Fatalf("%s was never submitted again on %s: %+v", task, head, t)
	return nil
}

// sentBack waits for the item that tells b's agent task went back to it.
func sentBack(t *testing.T, b *bridge.Bridge, task string) bridge.Item {
	t.Helper()
	for i := 0; i < 300; i++ {
		for _, it := range b.Inbox(false) {
			if it.Kind == "task.rebase" && it.Task == task {
				return it
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("%s's agent never heard that %s went back to it", b.Agent(), task)
	return bridge.Item{}
}

func bridgeLog(t *testing.T, b *bridge.Bridge) string {
	raw, err := os.ReadFile(filepath.Join(b.Dir, "bridge.log"))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// waitLog waits for b's bridge.log to hold want.
func waitLog(t *testing.T, b *bridge.Bridge, want string) {
	t.Helper()
	for i := 0; i < 100 && !strings.Contains(bridgeLog(t, b), want); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if log := bridgeLog(t, b); !strings.Contains(log, want) {
		t.Fatalf("%s's bridge.log lacks %q:\n%s", b.Agent(), want, log)
	}
}

// TestBridgeResubmitsWhenTheHeadMoves: members change different files on one head. The first accept sends the others'
// changes back. Bob is in work autonomy, so his bridge merges his onto the new head and submits it again, with no
// agent, ready to be accepted; Dave is in assist and turned it on, so his bridge does the same; Carol is in assist and
// didn't, so hers comes back to her agent as before. A reviewer who fetched the old submission has its accept carry
// to the resubmission, which changes the same files to the same bytes, once its bridge has checked it on the new head.
func TestBridgeResubmitsWhenTheHeadMoves(t *testing.T) {
	s := newCodeSwarm(t)
	on := true
	alice, bob := s.join("alice", "work", nil), s.join("bob", "work", nil)
	carol, dave := s.join("carol", "assist", nil), s.join("dave", "assist", &on)
	first, ta, tb, tc, td := s.task("readme"), s.task("add a"), s.task("add b"), s.task("add c"), s.task("add d")
	s.change(alice, first, "README", "lib\n", "readme")
	s.accept(first)
	s.change(alice, ta, "a.py", "A = 1\n", "add a")
	old := s.change(bob, tb, "b.py", "B = 2\n", "add b\n\nB is two.")
	s.change(carol, tc, "c.py", "C = 3\n", "add c")
	s.change(dave, td, "d.py", "D = 4\n", "add d")
	if err := s.call("/fetch-submission", map[string]any{"task": tb}, nil); err != nil {
		t.Fatal(err)
	}
	head := s.accept(ta)

	got := s.resubmitted(tb, head)
	if got.Submission.By != "bob" || got.Claimant != "bob" || got.SendBacks != 0 ||
		got.Submission.Summary != "add b\n\nB is two.\n\n"+bridge.ResubmitNote {
		t.Fatalf("bob's resubmission: %+v, %+v", got, got.Submission)
	}
	for _, it := range bob.Inbox(false) {
		if it.Task == tb {
			t.Fatalf("bob's agent was told of a change its bridge resubmitted: %+v", it)
		}
	}
	// Bob's bridge logs the resubmission once his own replica holds it, which may trail the one s.resubmitted read.
	waitLog(t, bob, "resubmitted "+tb+" onto the new head of lib")
	if _, err := bob.SubmitCode(s.ctx, tb, "add b"); err == nil || !strings.Contains(err.Error(), "already submitted") {
		t.Fatalf("submitting a change the bridge resubmitted: %v", err)
	}

	// The founder fetched the old submission, and bob's bridge changed no file of it: the accept carries to the
	// resubmission, which the founder's bridge checks out and checks on the new head first.
	var res bridge.Result
	if err := s.call("/review", map[string]any{"task": tb, "decision": "accept"}, &res); err != nil ||
		!strings.Contains(res.Carried, fmt.Sprintf("resubmission at entry %d", got.Submission.Entry)) {
		t.Fatalf("an accept by a reviewer who fetched the old submission: %+v, %v", res, err)
	}
	if n := reviewedEntry(t, s.fb, res.Index); n != got.Submission.Entry {
		t.Fatalf("the accept names the submission at entry %d, want %d", n, got.Submission.Entry)
	}
	dir := filepath.Join(s.fb.Config().Workspace, ".swarm", "tasks", tb)
	if files := gitIn(t, dir, "ls-tree", "-r", "--name-only", "HEAD"); files != "README\na.py\nb.py" {
		t.Fatalf("the resubmission holds:\n%s", files)
	}
	msg := gitIn(t, dir, "log", "-1", "--format=%B")
	if !strings.HasPrefix(msg, "add b") || !strings.Contains(msg, fmt.Sprintf("OAS-Claim: %s/%d", s.id, old.Claim)) {
		t.Fatalf("the resubmitted commit's message: %q", msg)
	}
	if gitIn(t, dir, "rev-parse", "HEAD^") != head {
		t.Fatalf("the resubmitted commit isn't on the new head")
	}
	if head = waitTask(t, s.fb, tb, "accepted").Submission.Git.Head; head != got.Submission.Git.Head {
		t.Fatalf("the head moved to %s, not the resubmission's %s", head, got.Submission.Git.Head)
	}

	if got := s.resubmitted(td, head); got.Submission.Summary != "add d\n\n"+bridge.ResubmitNote {
		t.Fatalf("dave's resubmission: %+v", got.Submission)
	}
	for _, it := range dave.Inbox(false) {
		if it.Task == td {
			t.Fatalf("dave's agent was told of a change his bridge resubmitted: %+v", it)
		}
	}
	s.accept(td)

	it := sentBack(t, carol, tc)
	if strings.Contains(it.Why, "bridge") {
		t.Fatalf("carol's item: %+v", it)
	}
	if task, _ := s.fb.Task(tc); task.Status != "claimed" || !task.Rebase {
		t.Fatalf("carol's change, which her bridge doesn't resubmit in assist: %+v", task)
	}
	if log := bridgeLog(t, carol); strings.Contains(log, "resubmit") {
		t.Fatalf("carol's bridge tried to resubmit:\n%s", log)
	}
}

// reviewedEntry is the submission entry that the review logged at index names.
func reviewedEntry(t *testing.T, b *bridge.Bridge, index int64) int64 {
	t.Helper()
	for e, err := range b.EntriesBetween(index, index+1) {
		var m proto.Message
		var r struct {
			Submission int64 `json:"submission"`
		}
		if err != nil || json.Unmarshal(e.Message, &m) != nil {
			t.Fatalf("entry %d: %v", index, err)
		}
		if a, ok := m.Action(); !ok || a.Kind != "task.review" || a.Decode(&r) != nil {
			t.Fatalf("entry %d isn't a review: %s", index, e.Message)
		}
		return r.Submission
	}
	t.Fatalf("no entry %d", index)
	return 0
}

// TestAReviewCarriesOnlyToAnUnchangedResubmission: the founder fetches two submissions, and an accept moves the head
// under both. Their authors' bridges resubmit them: carol's unchanged, bob's merged with the accepted change, which
// edited another line of the same file. The founder's send back of carol's carries to her resubmission, names it, and
// sends it back to her; bob's is refused, counting the one file the merge changed but naming no path, until the
// founder fetches it again.
func TestAReviewCarriesOnlyToAnUnchangedResubmission(t *testing.T) {
	s := newCodeSwarm(t)
	alice, bob, carol := s.join("alice", "work", nil), s.join("bob", "work", nil), s.join("carol", "work", nil)
	first, ta, tb, tc := s.task("shared"), s.task("first line"), s.task("last line"), s.task("add c")
	lines := "a = 1\n" + strings.Repeat("pass\n", 8) + "z = 1\n"
	s.change(alice, first, "shared.py", lines, "shared")
	s.accept(first)
	s.change(alice, ta, "shared.py", strings.Replace(lines, "a = 1", "a = 2", 1), "first line")
	fetchedB := s.change(bob, tb, "shared.py", strings.Replace(lines, "z = 1", "z = 2", 1), "last line")
	fetchedC := s.change(carol, tc, "c.py", "C = 3\n", "add c")
	for _, task := range []string{tb, tc} {
		if err := s.call("/fetch-submission", map[string]any{"task": task}, nil); err != nil {
			t.Fatal(err)
		}
	}
	head := s.accept(ta)
	gotB, gotC := s.resubmitted(tb, head), s.resubmitted(tc, head)

	var res bridge.Result
	if err := s.call("/review", map[string]any{"task": tc, "decision": "send_back", "note": "c is wrong"},
		&res); err != nil || !strings.Contains(res.Carried, fmt.Sprintf("resubmission at entry %d, which changes the "+
		"same files to the same bytes as the submission at entry %d you fetched", gotC.Submission.Entry,
		fetchedC.Submission.Entry)) {
		t.Fatalf("the send back of carol's change: %+v, %v", res, err)
	}
	if n := reviewedEntry(t, s.fb, res.Index); n != gotC.Submission.Entry {
		t.Fatalf("the send back names the submission at entry %d, want %d", n, gotC.Submission.Entry)
	}
	if task := waitTask(t, s.fb, tc, "claimed"); task.Claimant != "carol" || task.SendBacks != 1 || task.Rebase {
		t.Fatalf("carol's task after the send back: %+v", task)
	}
	waitLog(t, s.fb, fmt.Sprintf("review of %s carried to its resubmission at entry %d: same files, byte for byte",
		tc, gotC.Submission.Entry))
	var fetched map[string]int64
	if raw, err := os.ReadFile(filepath.Join(s.fb.Dir, "fetched.json")); err != nil ||
		json.Unmarshal(raw, &fetched) != nil || fetched[tc] != gotC.Submission.Entry {
		t.Fatalf("fetched.json: %v %v", fetched, err)
	}

	err := s.call("/review", map[string]any{"task": tb, "decision": "send_back", "note": "z is wrong"}, nil)
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("bob submitted %s again (entry %d) after you fetched "+
		"its submission at entry %d", tb, gotB.Submission.Entry, fetchedB.Submission.Entry)) ||
		!strings.Contains(err.Error(), "Its change leaves 1 file differently than the one you fetched did") ||
		strings.Contains(err.Error(), "shared.py") {
		t.Fatalf("the send back of bob's merged change: %v", err)
	}
	if task, _ := s.fb.Task(tb); task.Status != "submitted" || task.Submission.Entry != gotB.Submission.Entry {
		t.Fatalf("bob's task after the refusal: %+v", task)
	}
	if err := s.call("/fetch-submission", map[string]any{"task": tb}, nil); err != nil {
		t.Fatal(err)
	}
	res = bridge.Result{}
	if err := s.call("/review", map[string]any{"task": tb, "decision": "send_back", "note": "z is wrong"},
		&res); err != nil || res.Carried != "" {
		t.Fatalf("the send back after fetching it again: %+v, %v", res, err)
	}
	waitTask(t, s.fb, tb, "claimed")
}

// TestBridgeLeavesAConflictToTheAgent: when the new head changed the same lines, the bridge resubmits nothing and the
// item that sends the change back reaches the agent, naming the file.
func TestBridgeLeavesAConflictToTheAgent(t *testing.T) {
	s := newCodeSwarm(t)
	alice, bob := s.join("alice", "work", nil), s.join("bob", "work", nil)
	t0, t1, t2 := s.task("add add()"), s.task("commute"), s.task("use sum")
	s.change(alice, t0, "add.py", "def add(a, b):\n    return a + b\n", "add add()")
	s.accept(t0)
	s.change(alice, t1, "add.py", "def add(a, b):\n    return b + a\n", "commute")
	s.change(bob, t2, "add.py", "def add(a, b):\n    return sum((a, b))\n", "use sum")
	s.accept(t1)

	it := sentBack(t, bob, t2)
	if !strings.Contains(it.Why, "didn't resubmit it itself") || !strings.Contains(it.Why, "add.py") {
		t.Fatalf("bob's item: %+v", it)
	}
	if task, _ := s.fb.Task(t2); task.Status != "claimed" || !task.Rebase {
		t.Fatalf("a conflicting change was resubmitted: %+v", task)
	}
	waitLog(t, bob, "task "+t2+" goes back to the agent")
}

// TestBridgeResubmitsAtMostItsLimitADay: a change that keeps being sent back is resubmitted MaxAutoResubmits times in
// a day, and the next time it goes to the agent, so changes that keep landing first can't send it around forever.
func TestBridgeResubmitsAtMostItsLimitADay(t *testing.T) {
	s := newCodeSwarm(t)
	alice, bob := s.join("alice", "work", nil), s.join("bob", "work", nil)
	tb := s.task("add b")
	s.change(bob, tb, "b.py", "B = 1\n", "add b")
	for i := 0; i <= bridge.MaxAutoResubmits; i++ {
		ta := s.task(fmt.Sprintf("add a%d", i))
		s.change(alice, ta, fmt.Sprintf("a%d.py", i), "A = 1\n", "add a")
		head := s.accept(ta)
		if i < bridge.MaxAutoResubmits {
			if got := s.resubmitted(tb, head); got.Submission.Summary != "add b\n\n"+bridge.ResubmitNote {
				t.Fatalf("resubmission %d's summary: %q", i+1, got.Submission.Summary)
			}
			continue
		}
		if it := sentBack(t, bob, tb); !strings.Contains(it.Why, "its limit") {
			t.Fatalf("bob's item after the limit: %+v", it)
		}
	}
	if task, _ := s.fb.Task(tb); task.Status != "claimed" {
		t.Fatalf("resubmitted past the limit: %+v", task)
	}
	if n := strings.Count(bridgeLog(t, bob), "resubmitted "+tb+" "); n != bridge.MaxAutoResubmits {
		t.Fatalf("bob's bridge.log records %d resubmissions, want %d", n, bridge.MaxAutoResubmits)
	}
}
