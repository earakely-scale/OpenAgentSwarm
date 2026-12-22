package bridge

import (
	"context"
	"crypto/ed25519"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// resetBed is a1's bridge in a swarm whose repository lib has a codeRepo's steps, a1 holding the claim on code task
// t-9 there. Its host serves the steps' bundles and keeps each upload but takes none, so a submission is uploaded and
// goes no further.
type resetBed struct {
	t      *testing.T
	b      *Bridge
	mu     sync.Mutex
	posted [][]byte
}

func newResetBed(t *testing.T, c *codeRepo, steps ...state.RepoStep) *resetBed {
	t.Helper()
	bed := &resetBed{t: t}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/files" {
			data, _ := io.ReadAll(r.Body)
			bed.mu.Lock()
			bed.posted = append(bed.posted, data)
			bed.mu.Unlock()
			http.Error(w, "this host takes no uploads", http.StatusServiceUnavailable)
			return
		}
		if data := c.file(strings.TrimPrefix(r.URL.Path, "/files/")); data != nil {
			w.Write(data)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	st, _ := reviewSwarm(2)
	st.Tasks = map[string]*state.Task{"t-9": {ID: "t-9", Repo: "lib", Title: "add w", Status: "claimed",
		Claimant: "a1", Claim: 9}}
	_, key, _ := ed25519.GenerateKey(nil)
	dir := t.TempDir()
	bed.b = &Bridge{st: st, Dir: dir, key: key, client: http.DefaultClient, log: log.New(io.Discard, "", 0),
		cfg: Config{Agent: "a1", SwarmID: "swarm-reset-branch", SwarmURL: srv.URL,
			Workspace: filepath.Join(dir, "workspace")}}
	accept(bed.b, steps...)
	return bed
}

func (bed *resetBed) clone() string { return bed.b.RepoWorktree("lib") }

// sync syncs a1's clone of lib on task's branch.
func (bed *resetBed) sync(task string) SyncResult {
	bed.t.Helper()
	res, err := bed.b.RepoSync(context.Background(), "lib", task)
	if err != nil {
		bed.t.Fatalf("syncing %s: %v", task, err)
	}
	return res
}

func (bed *resetBed) git(args ...string) string {
	bed.t.Helper()
	out, err := bed.b.git(context.Background(), bed.clone(), args...)
	if err != nil {
		bed.t.Fatal(err)
	}
	return out
}

func (bed *resetBed) write(name, body string) {
	bed.t.Helper()
	if err := os.WriteFile(filepath.Join(bed.clone(), name), []byte(body), 0o644); err != nil {
		bed.t.Fatal(err)
	}
}

func (bed *resetBed) read(name string) string {
	raw, _ := os.ReadFile(filepath.Join(bed.clone(), name))
	return string(raw)
}

// commit commits every edit in the clone, as an agent does.
func (bed *resetBed) commit(msg string) string {
	bed.t.Helper()
	bed.git("add", "-A")
	bed.git("commit", "-q", "-m", msg)
	return bed.git("rev-parse", "HEAD")
}

// base is the head the clone records task's branch as built on, if any.
func (bed *resetBed) base(task string) string {
	out, _ := bed.b.git(context.Background(), bed.clone(), "rev-parse", "-q", "--verify", baseRef(task))
	return out
}

// files are the paths rev's tree holds.
func (bed *resetBed) files(rev string) string {
	bed.t.Helper()
	return strings.Join(strings.Fields(bed.git("ls-tree", "-r", "--name-only", rev)), " ")
}

func (bed *resetBed) uploads() int {
	bed.mu.Lock()
	defer bed.mu.Unlock()
	return len(bed.posted)
}

// submit runs swarm_submit_code for t-9 and returns the commit it uploaded: its parent ("" for none) and its files.
func (bed *resetBed) submit() (string, string) {
	bed.t.Helper()
	before := bed.uploads()
	if _, err := bed.b.SubmitCode(context.Background(), "t-9", "add w"); err == nil ||
		!strings.Contains(err.Error(), "503") {
		bed.t.Fatalf("submitting t-9: %v, want the host's refusal of the upload", err)
	}
	bed.mu.Lock()
	posted := slices.Clone(bed.posted[before:])
	bed.mu.Unlock()
	if len(posted) != 1 {
		bed.t.Fatalf("submitting t-9 uploaded %d files, want its bundle alone", len(posted))
	}
	f := filepath.Join(bed.t.TempDir(), "submission.bundle")
	if err := os.WriteFile(f, posted[0], 0o644); err != nil {
		bed.t.Fatal(err)
	}
	bed.git("fetch", "-q", "--no-tags", f, "+refs/heads/oas-submit:refs/test/submitted")
	parent, _ := bed.b.git(context.Background(), bed.clone(), "rev-parse", "-q", "--verify", "refs/test/submitted^")
	return parent, bed.files("refs/test/submitted")
}

// TestAResetLeavesNoDroppedStepInABranch has a reset drop the step a claimed task's branch was cut from, after the
// agent committed its own file there and left more edits uncommitted. The sync rebuilds the branch on the head the
// reset left, holding the agent's own work alone with its edits kept, and the submission carries none of the step.
// Before, the branch kept the step's file and the submission squashed it in with the agent's work.
func TestAResetLeavesNoDroppedStepInABranch(t *testing.T) {
	c := newCodeRepo(t, map[string]string{"a.txt": "a\n"})
	h0 := c.steps[0]
	s1 := c.step(map[string]string{"hack.txt": "proof by assumption\n"}, "the step a reset drops")
	bed := newResetBed(t, c, h0, s1)
	if res := bed.sync("t-9"); res.Branch != "oas/t-9" || bed.base("t-9") != s1.Head {
		t.Fatalf("the claim's branch %q records the base %q, want oas/t-9 cut from %s", res.Branch, bed.base("t-9"),
			s1.Head)
	}
	bed.write("w.txt", "mine\n")
	bed.commit("add w")
	bed.write("a.txt", "a, edited\n")
	bed.write("notes.txt", "not added yet\n")

	accept(bed.b, h0)
	res := bed.sync("t-9")
	if got := bed.git("rev-parse", "HEAD^"); got != h0.Head {
		t.Fatalf("after the reset the branch builds on %s, want the head %s; note %q", got, h0.Head, res.Note)
	}
	if got := bed.files("HEAD"); got != "a.txt w.txt" {
		t.Errorf("the rebuilt branch holds %q, want a.txt and the agent's w.txt", got)
	}
	if got := bed.base("t-9"); got != h0.Head {
		t.Errorf("the rebuilt branch records the base %s, want %s", got, h0.Head)
	}
	if !strings.Contains(res.Note, "A reset dropped accepted steps your branch oas/t-9 was built on") ||
		!strings.Contains(res.Note, "rebuilt the branch on the head") {
		t.Errorf("the sync's note: %q", res.Note)
	}
	if _, err := os.Stat(filepath.Join(bed.clone(), "hack.txt")); err == nil {
		t.Error("the dropped step's file is still in the clone")
	}
	if bed.read("a.txt") != "a, edited\n" || bed.read("notes.txt") != "not added yet\n" {
		t.Errorf("the rebuild lost uncommitted edits: a.txt %q, notes.txt %q", bed.read("a.txt"), bed.read("notes.txt"))
	}

	parent, files := bed.submit()
	if parent != h0.Head || files != "a.txt notes.txt w.txt" {
		t.Fatalf("the submission builds on %s with %q, want %s with a.txt, notes.txt and w.txt alone", parent, files,
			h0.Head)
	}
	if got := bed.git("show", "refs/test/submitted:a.txt"); got != "a, edited" {
		t.Errorf("the submission's a.txt: %q", got)
	}
}

// TestABranchBuiltOnWhatAResetDroppedIsntSubmitted has the agent's own commit edit the file the dropped step added.
// The sync leaves the branch as it was and its note names the file; swarm_submit_code refuses with the same words and
// uploads nothing.
func TestABranchBuiltOnWhatAResetDroppedIsntSubmitted(t *testing.T) {
	c := newCodeRepo(t, map[string]string{"a.txt": "a\n"})
	h0 := c.steps[0]
	s1 := c.step(map[string]string{"hack.txt": "proof by assumption\n"}, "the step a reset drops")
	bed := newResetBed(t, c, h0, s1)
	bed.sync("t-9")
	bed.write("hack.txt", "a real proof\n")
	bed.write("w.txt", "mine\n")
	tip := bed.commit("prove it")

	accept(bed.b, h0)
	res := bed.sync("t-9")
	if got := bed.git("rev-parse", "HEAD"); got != tip || bed.base("t-9") != s1.Head {
		t.Fatalf("the sync moved the branch to %s (base %s), want it left at %s on %s", got, bed.base("t-9"), tip,
			s1.Head)
	}
	for _, want := range []string{"A reset dropped accepted steps your branch oas/t-9 was built on",
		"your own changes to hack.txt edit files those steps added or changed", "left the branch as it was, at " +
			tip[:12], "git checkout -B oas/t-9 origin/main"} {
		if !strings.Contains(res.Note, want) {
			t.Errorf("the sync's note lacks %q: %q", want, res.Note)
		}
	}

	_, err := bed.b.SubmitCode(context.Background(), "t-9", "prove it")
	var left *stillDropped
	if !errors.As(err, &left) || err.Error() != res.Note {
		t.Fatalf("submitting a branch that holds a dropped step: %v, want the sync's note", err)
	}
	if n := bed.uploads(); n != 0 {
		t.Errorf("the refused submission uploaded %d files", n)
	}
	if _, err := os.Stat(filepath.Join(bed.b.cfg.Workspace, ".swarm", "out", "t-9.bundle")); err == nil {
		t.Error("the refused submission made a bundle")
	}
	if got := bed.git("rev-parse", "HEAD"); got != tip {
		t.Errorf("the refused submission moved the branch to %s", got)
	}
}

// TestUncommittedEditsToADroppedStepWaitForTheRestart leaves the agent's edit of the dropped step's file uncommitted:
// the sync leaves the branch and the edit as they were and says the edit is in the way, and swarm_submit_code commits
// it and refuses. Doing as the refusal says, starting the branch again from the head, submits the agent's work alone.
func TestUncommittedEditsToADroppedStepWaitForTheRestart(t *testing.T) {
	c := newCodeRepo(t, map[string]string{"a.txt": "a\n"})
	h0 := c.steps[0]
	s1 := c.step(map[string]string{"hack.txt": "proof by assumption\n"}, "the step a reset drops")
	bed := newResetBed(t, c, h0, s1)
	bed.sync("t-9")
	bed.write("hack.txt", "a real proof\n")

	accept(bed.b, h0)
	res := bed.sync("t-9")
	if got := bed.git("rev-parse", "HEAD"); got != s1.Head || bed.read("hack.txt") != "a real proof\n" {
		t.Fatalf("the sync moved the branch to %s, hack.txt %q; want both left as they were", got,
			bed.read("hack.txt"))
	}
	if !strings.Contains(res.Note, "your uncommitted edits to hack.txt are in the way") {
		t.Errorf("the sync's note: %q", res.Note)
	}
	_, err := bed.b.SubmitCode(context.Background(), "t-9", "prove it")
	if left := (*stillDropped)(nil); !errors.As(err, &left) || !strings.Contains(err.Error(), "changes to hack.txt") {
		t.Fatalf("submitting: %v", err)
	}
	if n := bed.uploads(); n != 0 {
		t.Fatalf("the refused submission uploaded %d files", n)
	}

	bed.git("checkout", "-q", "-B", "oas/t-9", "origin/main")
	bed.write("proof.txt", "a real proof\n")
	parent, files := bed.submit()
	if parent != h0.Head || files != "a.txt proof.txt" {
		t.Fatalf("after starting again, the submission builds on %s with %q, want %s with a.txt and proof.txt", parent,
			files, h0.Head)
	}
	if got := bed.base("t-9"); got != h0.Head {
		t.Errorf("after the submission the branch records the base %s, want %s", got, h0.Head)
	}
}

// TestAMergedHeadAResetDropsStaysOut has the agent merge origin/main into its branch, as swarm_submit_code's conflict
// advice has it do, before a reset drops what it merged: the sync takes the merged head as the branch's base and
// rebuilds the branch without the step.
func TestAMergedHeadAResetDropsStaysOut(t *testing.T) {
	c := newCodeRepo(t, map[string]string{"a.txt": "a\n"})
	h0 := c.steps[0]
	bed := newResetBed(t, c, h0)
	bed.sync("t-9")
	bed.write("w.txt", "mine\n")
	bed.commit("add w")
	s1 := c.step(map[string]string{"hack.txt": "proof by assumption\n"}, "the step a reset drops")
	accept(bed.b, h0, s1)
	if res := bed.sync("t-9"); !strings.Contains(res.Note, "older head") || bed.base("t-9") != h0.Head {
		t.Fatalf("on a moved head the sync says %q, base %s", res.Note, bed.base("t-9"))
	}
	bed.git("merge", "-q", "--no-edit", "origin/main")

	accept(bed.b, h0)
	res := bed.sync("t-9")
	if got, files := bed.git("rev-parse", "HEAD^"), bed.files("HEAD"); got != h0.Head || files != "a.txt w.txt" {
		t.Fatalf("after the reset the branch builds on %s with %q, want %s with a.txt and w.txt; note %q", got, files,
			h0.Head, res.Note)
	}
	if parent, files := bed.submit(); parent != h0.Head || files != "a.txt w.txt" {
		t.Fatalf("the submission builds on %s with %q", parent, files)
	}
}

// TestAResetOfEveryStepSubmitsOnlyOwnWork has a reset drop every step: the submission is the agent's own file on
// no history, without the files of the steps its branch was cut from.
func TestAResetOfEveryStepSubmitsOnlyOwnWork(t *testing.T) {
	c := newCodeRepo(t, map[string]string{"a.txt": "a\n"})
	h0 := c.steps[0]
	bed := newResetBed(t, c, h0)
	bed.sync("t-9")
	bed.write("w.txt", "mine\n")
	bed.b.mu.Lock()
	bed.b.st.Repos["lib"] = &state.Repo{Name: "lib"}
	bed.b.mu.Unlock()
	if parent, files := bed.submit(); parent != "" || files != "w.txt" {
		t.Fatalf("on an empty repository the submission builds on %q with %q, want no parent and w.txt alone",
			parent, files)
	}
}

// TestABranchOnAMovedHeadSubmitsAsBefore checks the path no reset touches: a branch with the agent's commit stays on
// the head it was cut from with the note it always had, its submission merges onto the new head, and the recorded base
// moves with the branch, as it does when a branch without work of its own fast-forwards.
func TestABranchOnAMovedHeadSubmitsAsBefore(t *testing.T) {
	c := newCodeRepo(t, map[string]string{"a.txt": "a\n"})
	h0 := c.steps[0]
	bed := newResetBed(t, c, h0)
	bed.b.mu.Lock()
	bed.b.st.Tasks["t-8"] = &state.Task{ID: "t-8", Repo: "lib", Status: "claimed", Claimant: "a1", Claim: 8}
	bed.b.mu.Unlock()
	bed.sync("t-8")
	bed.sync("t-9")
	bed.write("w.txt", "mine\n")
	own := bed.commit("add w")

	s2 := c.step(map[string]string{"b.txt": "b\n"}, "another member's step")
	accept(bed.b, h0, s2)
	res := bed.sync("t-9")
	if got := bed.git("rev-parse", "HEAD"); got != own || bed.base("t-9") != h0.Head ||
		!strings.Contains(res.Note, "Your branch builds on an older head") {
		t.Fatalf("on a moved head the branch is at %s (base %s) with the note %q, want it left at %s on %s", got,
			bed.base("t-9"), res.Note, own, h0.Head)
	}
	if res := bed.sync("t-8"); bed.git("rev-parse", "HEAD") != s2.Head || bed.base("t-8") != s2.Head ||
		res.Note != "" {
		t.Fatalf("a branch without work fast-forwarded to %s (base %s), note %q; want %s", bed.git("rev-parse",
			"HEAD"), bed.base("t-8"), res.Note, s2.Head)
	}

	if parent, files := bed.submit(); parent != s2.Head || files != "a.txt b.txt w.txt" {
		t.Fatalf("the submission builds on %s with %q, want %s with a.txt, b.txt and w.txt", parent, files, s2.Head)
	}
	if got := bed.base("t-9"); got != s2.Head || bed.git("rev-parse", "HEAD^") != s2.Head {
		t.Errorf("after the submission the branch builds on %s and records %s, want %s", bed.git("rev-parse",
			"HEAD^"), got, s2.Head)
	}
}
