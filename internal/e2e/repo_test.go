package e2e

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/http"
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

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	if dir == "" {
		t.Fatalf("git %v with no folder would run in this repository", args)
	}
	cmd := exec.Command("git", append([]string{"-c", "user.name=mallory", "-c", "user.email=mallory@example.com",
		"-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null", "-c", "init.defaultBranch=main"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// synced brings b's clone of lib up to the accepted head for task, failing the test if it can't.
func synced(t *testing.T, ctx context.Context, b *bridge.Bridge, task string) bridge.SyncResult {
	t.Helper()
	s, err := b.RepoSync(ctx, "lib", task)
	if err != nil {
		t.Fatalf("%s syncing lib for %s: %v", b.Agent(), task, err)
	}
	return s
}

// joined sends a member.join for agent and opens its bridge on workspace.
func joined(t *testing.T, ctx context.Context, url, id, agent, hostURL, workspace string) *bridge.Bridge {
	t.Helper()
	return joinedWith(t, ctx, url, id, agent, hostURL, bridge.Config{Autonomy: "watch", Workspace: workspace})
}

// joinedWith is joined with cfg's autonomy, workspace and resubmit setting.
func joinedWith(t *testing.T, ctx context.Context, url, id, agent, hostURL string, cfg bridge.Config) *bridge.Bridge {
	t.Helper()
	key := proto.NewKey()
	m, _ := proto.NewMessage(id, map[string]any{"oas": "member.join", "harness": "none"}, "")
	if err := proto.Sign(&m, proto.Meta{Swarm: id, Author: agent, N: 1}, key); err != nil {
		t.Fatal(err)
	}
	if _, err := bridge.SendMessage(ctx, http.DefaultClient, url, m); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	hk, vk := hostVKey(t, hostURL)
	if err := bridge.WriteConfig(dir, bridge.Config{SwarmURL: url, SwarmID: id, Agent: agent, HostKey: hk,
		HostVKey: vk, Harness: "none", Autonomy: cfg.Autonomy, Workspace: cfg.Workspace,
		AutoResubmit: cfg.AutoResubmit, InboxDebounce: cfg.InboxDebounce}); err != nil {
		t.Fatal(err)
	}
	writeKey(t, dir, key)
	b, err := bridge.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func waitTask(t *testing.T, b *bridge.Bridge, id, status string) *state.Task {
	t.Helper()
	for i := 0; i < 200; i++ {
		if task, ok := b.Task(id); ok && task.Status == status {
			return task
		}
		time.Sleep(25 * time.Millisecond)
	}
	task, _ := b.Task(id)
	t.Fatalf("task %s never became %s: %+v", id, status, task)
	return nil
}

// TestReviewRefusesBadCodeSubmissions lands one honest change, then submits hand-made changes that each break one
// rule, and checks the reviewer's bridge names the defect. The rules can't see inside a bundle, so this check is
// what stands between a submission and the head.
func TestReviewRefusesBadCodeSubmissions(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("needs git")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := startHost(t, t.TempDir(), proto.NewKey(), fakeDrand(t), "", "")
	founder := proto.NewKey()
	url, id := createSwarm(t, r, founder)
	fb := member(t, url, id, "founder", founder, r.url, "")
	ws := t.TempDir()
	ab := joined(t, ctx, url, id, "mallory", r.url, ws)
	goWait(t, ctx, func(ctx context.Context) { fb.Follow(ctx) })
	goWait(t, ctx, func(ctx context.Context) { ab.Follow(ctx) })

	if _, err := fb.Send(ctx, map[string]any{"oas": "repo.create", "name": "lib"}, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	var tasks []string
	for i := 0; i < 7; i++ {
		res, err := fb.Send(ctx, map[string]any{"oas": "task.create", "title": fmt.Sprintf("change %d", i),
			"criteria": "works", "starter": true, "repo": "lib"}, "", nil, "")
		if err != nil {
			t.Fatal(err)
		}
		tasks = append(tasks, state.ShortID("t-", res.ID))
	}
	claim := func(task string) *state.Task {
		t.Helper()
		if _, err := ab.Send(ctx, map[string]any{"oas": "task.claim", "task": task}, "", nil, ""); err != nil {
			t.Fatal(err)
		}
		return waitTask(t, ab, task, "claimed")
	}

	// An honest change passes the check and becomes the head.
	claim(tasks[0])
	sync, err := ab.RepoSync(ctx, "lib", tasks[0])
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(sync.Dir, "add.py"), []byte("def add(a, b):\n    return a + b\n"), 0o644)
	os.MkdirAll(filepath.Join(sync.Dir, "__pycache__"), 0o755)
	os.WriteFile(filepath.Join(sync.Dir, "__pycache__", "add.cpython-312.pyc"), []byte("\x00"), 0o644)
	if _, err := ab.SubmitCode(ctx, tasks[0], "add add()"); err != nil {
		t.Fatal(err)
	}
	rev, err := fb.VerifyCode(ctx, waitTask(t, fb, tasks[0], "submitted"))
	if err != nil || !rev.OK || rev.Commits != 1 {
		t.Fatalf("honest change: %+v, %v", rev, err)
	}
	if got := gitIn(t, rev.Dir, "rev-parse", "HEAD"); got != rev.Head {
		t.Fatalf("the review checkout is at %s, the change at %s", got, rev.Head)
	}
	if _, err := os.Stat(filepath.Join(rev.Dir, "add.py")); err != nil {
		t.Fatalf("the review checkout lacks the change: %v", err)
	}
	if files := gitIn(t, rev.Dir, "ls-files"); strings.Contains(files, "pycache") {
		t.Fatalf("build output was committed: %s", files)
	}
	if _, err := fb.Send(ctx, map[string]any{"oas": "task.review", "task": tasks[0], "decision": "accept"}, "", nil,
		""); err != nil {
		t.Fatal(err)
	}
	first := waitTask(t, ab, tasks[0], "accepted")
	head := first.Submission.Git.Head
	if _, err := ab.RepoSync(ctx, "lib", ""); err != nil {
		t.Fatal(err)
	}
	mirror := filepath.Join(ab.Dir, "repos", "lib.git")

	trailers := func(claimNo int64) string {
		return fmt.Sprintf("Signed-off-by: mallory <mallory@example.com>\nAssisted-by: none:unknown\nOAS-Claim: %s/%d",
			id, claimNo)
	}
	// clone gives a scratch clone of the accepted head on branch oas-submit.
	clone := func(name string) string {
		dir := filepath.Join(ws, ".scratch", name)
		os.MkdirAll(filepath.Dir(dir), 0o755)
		gitIn(t, filepath.Dir(dir), "clone", "-q", mirror, name)
		gitIn(t, dir, "checkout", "-q", "-b", "oas-submit", head)
		return dir
	}
	commit := func(dir, file, msg string) string {
		os.WriteFile(filepath.Join(dir, file), []byte(file+"\n"), 0o644)
		gitIn(t, dir, "add", "-A")
		gitIn(t, dir, "commit", "-q", "-m", msg)
		return gitIn(t, dir, "rev-parse", "HEAD")
	}
	bundle := func(dir, name string, revs ...string) string {
		out := filepath.Join(ws, ".scratch", name+".bundle")
		gitIn(t, dir, append([]string{"bundle", "create", out}, revs...)...)
		return out
	}
	submit := func(task *state.Task, file, base, tip string) {
		t.Helper()
		art, err := ab.Upload(ctx, file)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ab.Send(ctx, map[string]any{"oas": "task.submit", "task": task.ID, "claim": task.Claim,
			"summary": "trust me", "artifacts": []state.Artifact{art},
			"git": state.GitChange{Base: base, Head: tip, Bundle: art.Digest}}, "", nil, task.Thread); err != nil {
			t.Fatal(err)
		}
	}

	cases := []struct {
		name, want string
		make       func(task *state.Task) (file, tip string)
	}{
		{"no trailers", `lacks the trailer "Signed-off-by:"`, func(task *state.Task) (string, string) {
			dir := clone("plain")
			tip := commit(dir, "plain.py", "a commit with no trailers")
			return bundle(dir, "plain", "oas-submit", "^"+head), tip
		}},
		{"another claim's trailer", "lacks the trailer \"OAS-Claim: " + id + "/", func(task *state.Task) (string, string) {
			dir := clone("replayed")
			tip := commit(dir, "replayed.py", "replays an old claim\n\n"+trailers(first.Claim))
			return bundle(dir, "replayed", "oas-submit", "^"+head), tip
		}},
		{"bundle tip isn't the head it names", "the bundle's tip is", func(task *state.Task) (string, string) {
			dir := clone("tip")
			commit(dir, "tip.py", "honest commit\n\n"+trailers(task.Claim))
			return bundle(dir, "tip", "oas-submit", "^"+head), strings.Repeat("ab", 20)
		}},
		{"merge commit", "merge commits", func(task *state.Task) (string, string) {
			dir := clone("merge")
			gitIn(t, dir, "checkout", "-q", "-b", "side", head)
			commit(dir, "side.py", "side\n\n"+trailers(task.Claim))
			gitIn(t, dir, "checkout", "-q", "oas-submit")
			commit(dir, "main.py", "main\n\n"+trailers(task.Claim))
			gitIn(t, dir, "merge", "-q", "--no-ff", "side", "-m", "merge\n\n"+trailers(task.Claim))
			return bundle(dir, "merge", "oas-submit", "^"+head), gitIn(t, dir, "rev-parse", "HEAD")
		}},
		{"not a bundle", "doesn't apply", func(task *state.Task) (string, string) {
			out := filepath.Join(ws, ".scratch", "junk.bundle")
			junk := make([]byte, 512)
			rand.Read(junk)
			os.WriteFile(out, junk, 0o644)
			return out, strings.Repeat("cd", 20)
		}},
		{"unrelated history", "doesn't build on its base", func(task *state.Task) (string, string) {
			dir := clone("orphan")
			gitIn(t, dir, "checkout", "-q", "--orphan", "fresh")
			gitIn(t, dir, "rm", "-rqf", ".")
			tip := commit(dir, "orphan.py", "a history of its own\n\n"+trailers(task.Claim))
			gitIn(t, dir, "branch", "-f", "oas-submit", "fresh")
			return bundle(dir, "orphan", "oas-submit"), tip
		}},
	}
	byName := map[string]string{}
	for i, c := range cases {
		task := claim(tasks[i+1])
		byName[c.name] = task.ID
		file, tip := c.make(task)
		submit(task, file, head, tip)
		rev, err := fb.VerifyCode(ctx, waitTask(t, fb, task.ID, "submitted"))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if rev.OK || !strings.Contains(strings.Join(rev.Problems, "\n"), c.want) {
			t.Errorf("%s: want a problem containing %q, got ok=%v problems=%q", c.name, c.want, rev.OK, rev.Problems)
		}
	}

	// None of it reached the head, and a new member's clone still rebuilds to the logged one.
	late := joined(t, ctx, url, id, "latecomer", r.url, t.TempDir())
	goWait(t, ctx, func(ctx context.Context) { late.Follow(ctx) })
	waitTask(t, late, tasks[0], "accepted")
	res, err := late.RepoSync(ctx, "lib", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := gitIn(t, res.Dir, "rev-parse", "HEAD"); got != head || res.Steps != 1 {
		t.Fatalf("latecomer's clone is at %s after %d steps, want %s after 1", got, res.Steps, head)
	}

	// A reviewer that skips the check can still accept junk, since the rules can't read a bundle. Every bridge then
	// refuses to rebuild past it and raises an alarm naming the step and the reviewer.
	junk := byName["not a bundle"]
	if _, err := fb.Send(ctx, map[string]any{"oas": "task.review", "task": junk, "decision": "accept"}, "", nil,
		""); err != nil {
		t.Fatal(err)
	}
	waitTask(t, late, junk, "accepted")
	if _, err := late.RepoSync(ctx, "lib", ""); err == nil || !strings.Contains(err.Error(), "step 2") {
		t.Fatalf("sync past a junk step: %v", err)
	}
	late.RepoSync(ctx, "lib", "")
	var repoAlarms []string
	for _, a := range alarms(late) {
		if strings.Contains(a, "REPO lib: step 2 (task "+junk+", accepted by founder)") {
			repoAlarms = append(repoAlarms, a)
		}
	}
	if len(repoAlarms) != 1 {
		t.Fatalf("want one alarm for the junk step, got %q", alarms(late))
	}
}

// TestSubmitCodeSquashesMessyBranches replays what stuck a Codex agent on the bed: build output someone committed is
// removed by a later change while another agent's branch, several commits deep, keeps modifying it. Submitting must
// still give one clean commit on the head. A real conflict must name the file and be fixable the way the error says.
func TestSubmitCodeSquashesMessyBranches(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("needs git")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := startHost(t, t.TempDir(), proto.NewKey(), fakeDrand(t), "", "")
	founder := proto.NewKey()
	url, id := createSwarm(t, r, founder)
	fb := member(t, url, id, "founder", founder, r.url, "")
	aws, bws := t.TempDir(), t.TempDir()
	alice := joined(t, ctx, url, id, "alice", r.url, aws)
	bob := joined(t, ctx, url, id, "bob", r.url, bws)
	for _, b := range []*bridge.Bridge{alice, bob} {
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
	}
	goWait(t, ctx, func(ctx context.Context) { fb.Serve(ctx) }) // the founder's daemon, whose API reviews below
	if _, err := fb.Send(ctx, map[string]any{"oas": "repo.create", "name": "lib"}, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	var tasks []string
	for i := 0; i < 8; i++ {
		res, err := fb.Send(ctx, map[string]any{"oas": "task.create", "title": fmt.Sprintf("change %d", i),
			"criteria": "works", "starter": true, "repo": "lib"}, "", nil, "")
		if err != nil {
			t.Fatal(err)
		}
		tasks = append(tasks, state.ShortID("t-", res.ID))
	}
	claim := func(b *bridge.Bridge, task string) *state.Task {
		t.Helper()
		if _, err := b.Send(ctx, map[string]any{"oas": "task.claim", "task": task}, "", nil, ""); err != nil {
			t.Fatal(err)
		}
		return waitTask(t, b, task, "claimed")
	}
	accept := func(task string) *state.Task {
		t.Helper()
		rev, err := fb.VerifyCode(ctx, waitTask(t, fb, task, "submitted"))
		if err != nil || !rev.OK || rev.Commits != 1 {
			t.Fatalf("review of %s: %+v %v", task, rev, err)
		}
		if _, err := fb.Send(ctx, map[string]any{"oas": "task.review", "task": task, "decision": "accept"}, "", nil,
			""); err != nil {
			t.Fatal(err)
		}
		return waitTask(t, bob, task, "accepted")
	}
	write := func(dir, name, body string) {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755)
		os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644)
	}

	// Alice lands add.py; then a change with build output in it lands, as a tool without the exclusions would make.
	claim(alice, tasks[0])
	s := synced(t, ctx, alice, tasks[0])
	write(s.Dir, "add.py", "def add(a, b):\n    return a + b\n")
	if _, err := alice.SubmitCode(ctx, tasks[0], "add add()"); err != nil {
		t.Fatal(err)
	}
	head := accept(tasks[0]).Submission.Git.Head
	junk := claim(alice, tasks[1])
	s = synced(t, ctx, alice, tasks[1])
	write(s.Dir, "__pycache__/add.cpython-312.pyc", "v1")
	gitIn(t, s.Dir, "add", "-f", "__pycache__")
	gitIn(t, s.Dir, "commit", "-q", "-m", fmt.Sprintf("cache\n\nSigned-off-by: a <a@x>\nAssisted-by: none:x\n"+
		"OAS-Claim: %s/%d", id, junk.Claim))
	tip := gitIn(t, s.Dir, "rev-parse", "HEAD")
	bundle := filepath.Join(aws, "junk.bundle")
	gitIn(t, s.Dir, "branch", "-f", "oas-submit", tip)
	gitIn(t, s.Dir, "bundle", "create", bundle, "oas-submit", "^"+head)
	art, err := alice.Upload(ctx, bundle)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := alice.Send(ctx, map[string]any{"oas": "task.submit", "task": junk.ID, "claim": junk.Claim,
		"artifacts": []state.Artifact{art}, "git": state.GitChange{Base: head, Head: tip, Bundle: art.Digest}}, "",
		nil, junk.Thread); err != nil {
		t.Fatal(err)
	}
	accept(junk.ID)

	// Bob starts from there: several commits, one of them touching the cached file, as running tests would.
	claim(bob, tasks[2])
	bs := synced(t, ctx, bob, tasks[2])
	write(bs.Dir, "mul.py", "def mul(a, b):\n    return a * b\n")
	gitIn(t, bs.Dir, "add", "mul.py")
	gitIn(t, bs.Dir, "commit", "-q", "-m", "wip")
	write(bs.Dir, "__pycache__/add.cpython-312.pyc", "v2")
	write(bs.Dir, "test_mul.py", "from mul import mul\nassert mul(2, 3) == 6\n")
	gitIn(t, bs.Dir, "add", "-A")
	gitIn(t, bs.Dir, "commit", "-q", "-m", "tests, and whatever else was lying around")

	// Meanwhile Alice removes the committed build output.
	claim(alice, tasks[3])
	s = synced(t, ctx, alice, tasks[3])
	gitIn(t, s.Dir, "rm", "-rq", "__pycache__")
	write(s.Dir, ".gitignore", "__pycache__/\n")
	if _, err := alice.SubmitCode(ctx, tasks[3], "drop build output"); err != nil {
		t.Fatal(err)
	}
	accept(tasks[3])

	write(bs.Dir, "mul.py", "def mul(a, b):\n    \"\"\"Multiply.\"\"\"\n    return a * b\n")
	if _, err := bob.SubmitCode(ctx, tasks[2], "add mul()"); err != nil {
		t.Fatalf("submitting over removed build output: %v", err)
	}
	got := accept(tasks[2])
	files := gitIn(t, bs.Dir, "ls-tree", "-r", "--name-only", got.Submission.Git.Head)
	if strings.Contains(files, "pycache") || !strings.Contains(files, "mul.py") || !strings.Contains(files, "test_mul.py") {
		t.Fatalf("bob's change holds:\n%s", files)
	}
	if n := gitIn(t, bs.Dir, "rev-list", "--count", got.Submission.Git.Base+".."+got.Submission.Git.Head); n != "1" {
		t.Fatalf("bob's change is %s commits, want 1", n)
	}

	// A real conflict: both change add.py's body. The error names the file and the fix it suggests works.
	claim(alice, tasks[4])
	claim(bob, tasks[5])
	s = synced(t, ctx, alice, tasks[4])
	bs = synced(t, ctx, bob, tasks[5])
	write(s.Dir, "add.py", "def add(a, b):\n    return b + a\n")
	write(bs.Dir, "add.py", "def add(a, b):\n    return sum((a, b))\n")
	if _, err := alice.SubmitCode(ctx, tasks[4], "commute"); err != nil {
		t.Fatal(err)
	}
	accept(tasks[4])
	waitTask(t, bob, tasks[4], "accepted")
	_, err = bob.SubmitCode(ctx, tasks[5], "use sum")
	if err == nil || !strings.Contains(err.Error(), "add.py") || !strings.Contains(err.Error(), "git merge origin/main") {
		t.Fatalf("conflict error: %v", err)
	}
	cmd := exec.Command("git", "-c", "user.name=bob", "-c", "user.email=bob@example.com", "merge", "-q",
		"origin/main")
	cmd.Dir = bs.Dir
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("expected a conflict merging origin/main: %s", out)
	}
	write(bs.Dir, "add.py", "def add(a, b):\n    return sum((a, b))\n")
	gitIn(t, bs.Dir, "add", "add.py")
	gitIn(t, bs.Dir, "commit", "-q", "--no-edit")
	if _, err := bob.SubmitCode(ctx, tasks[5], "use sum"); err != nil {
		t.Fatalf("after resolving: %v", err)
	}
	accept(tasks[5])

	// Two submissions on one head: accepting one sends the other back to merge onto the new head. Its worker is told
	// so in an item of its own, without the text of the review that moved the head, and a reviewer who comes to it
	// late is told why there's nothing to review rather than to send it back.
	claim(alice, tasks[6])
	claim(bob, tasks[7])
	s = synced(t, ctx, alice, tasks[6])
	bs = synced(t, ctx, bob, tasks[7])
	write(s.Dir, "neg.py", "def neg(a):\n    return -a\n")
	write(bs.Dir, "sq.py", "def sq(a):\n    return a * a\n")
	if _, err := alice.SubmitCode(ctx, tasks[6], "add neg()"); err != nil {
		t.Fatal(err)
	}
	if _, err := bob.SubmitCode(ctx, tasks[7], "add sq()"); err != nil {
		t.Fatal(err)
	}
	waitTask(t, fb, tasks[7], "submitted")
	if _, err := fb.Send(ctx, map[string]any{"oas": "task.review", "task": tasks[6], "decision": "accept"},
		"neg looks right", nil, ""); err != nil {
		t.Fatal(err)
	}
	waitTask(t, fb, tasks[7], "claimed")
	var rebase *bridge.Item
	for i := 0; i < 100 && rebase == nil; i++ {
		for _, it := range bob.Inbox(false) {
			if it.Task == tasks[7] {
				rebase = &it
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if rebase == nil || rebase.Kind != "task.rebase" || rebase.Text != "" || !strings.Contains(rebase.Why, "merges your change") {
		t.Fatalf("bob's item for the requeued task: %+v", rebase)
	}
	err = bridge.NewClient(fb.Dir).Call(ctx, "/review", map[string]any{"task": tasks[7], "decision": "accept"}, nil)
	if err == nil || !strings.Contains(err.Error(), "after bob submitted") {
		t.Fatalf("a review of the requeued task: %v", err)
	}
}
