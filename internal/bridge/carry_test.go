package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// syncBuffer is a log a test reads while the bridge writes it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

// carrySwarm is the founder's bridge reviewing repo, its log held in logged, its socket API answering post.
type carrySwarm struct {
	t      *testing.T
	repo   *codeRepo
	b      *Bridge
	a0     []byte
	n      uint64
	logged *syncBuffer
	post   func(path string, body any) (int, string)
}

func newCarrySwarm(t *testing.T, files map[string]string) *carrySwarm {
	repo := newCodeRepo(t, files)
	s := &carrySwarm{t: t, repo: repo, b: repo.reviewer(), a0: proto.NewKey(), logged: &syncBuffer{}}
	s.b.log = log.New(s.logged, "", 0)
	for i := 0; i < 10; i++ { // the entries before the first submission
		s.logEntry(map[string]any{"oas": "msg.post"})
	}
	srv := httptest.NewServer(s.b.api())
	t.Cleanup(srv.Close)
	s.post = func(path string, body any) (int, string) {
		raw, _ := json.Marshal(body)
		resp, err := http.Post(srv.URL+path, "application/json", bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(out)
	}
	return s
}

// logEntry appends a0's action to the bridge's log, as its replica would hold it, and returns its entry.
func (s *carrySwarm) logEntry(action map[string]any) int64 {
	s.t.Helper()
	m, err := proto.NewMessage("", action, "")
	if err != nil {
		s.t.Fatal(err)
	}
	s.n++
	if err := proto.Sign(&m, proto.Meta{Swarm: "sw", Author: "a0", N: s.n}, s.a0); err != nil {
		s.t.Fatal(err)
	}
	raw, _ := json.Marshal(m)
	s.b.mu.Lock()
	defer s.b.mu.Unlock()
	i := s.b.entries.len()
	s.b.entries.add(host.Entry{Index: i, Message: raw}, 0)
	return i
}

// submit has a0 submit edits on the accepted head as task t-1, logged, and returns the task as the replica has it.
func (s *carrySwarm) submit(edits map[string]*string) *state.Task {
	s.t.Helper()
	g := s.repo.change(edits, "change b")
	e := s.logEntry(map[string]any{"oas": "task.submit", "task": "t-1", "claim": 7, "git": g})
	s.b.mu.Lock()
	defer s.b.mu.Unlock()
	t := &state.Task{ID: "t-1", Repo: "lib", Status: "submitted", Starter: true, Creator: "founder", Claimant: "a0",
		Claim: 7, Submission: &state.Submitted{By: "a0", Entry: e, Git: g}}
	s.b.st.Tasks[t.ID] = t
	return deepCopy(t)
}

// fetch fetches t-1's submission for review through the socket API, as swarm_fetch_submission does.
func (s *carrySwarm) fetch() {
	s.t.Helper()
	if code, out := s.post("/fetch-submission", map[string]any{"task": "t-1"}); code != http.StatusOK {
		s.t.Fatalf("fetch-submission: %d %s", code, out)
	}
}

// accept has another task's change of files accepted, moving the head.
func (s *carrySwarm) accept(files map[string]string) {
	step := s.repo.step(files, "another task")
	s.b.mu.Lock()
	defer s.b.mu.Unlock()
	r := s.b.st.Repos["lib"]
	r.Steps, r.Head = append(r.Steps, step), step.Head
}

func (s *carrySwarm) fetched() int64 {
	e, ok := s.b.fetchedEntry("t-1")
	if !ok {
		s.t.Fatal("no fetch of t-1 recorded")
	}
	return e
}

// inMirror reports whether commit is in the bridge's mirror of the repository.
func (s *carrySwarm) inMirror(commit string) bool {
	cmd := exec.Command("git", "cat-file", "-e", commit+"^{commit}")
	cmd.Dir = s.b.mirrorDir("lib")
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	return cmd.Run() == nil
}

// TestASendBackCarriesToAnUnchangedResubmission: a reviewer fetches a submission, another accept moves the head, and
// the author's bridge resubmits the change unchanged. The reviewer's send back carries to the resubmission, which is
// now the one recorded as fetched, and the bridge logs and answers which submission the verdict is of.
func TestASendBackCarriesToAnUnchangedResubmission(t *testing.T) {
	s := newCarrySwarm(t, map[string]string{"README": "lib\n", "old.py": "x\n"})
	first := s.submit(map[string]*string{"b.py": ptr("B = 2\n"), "old.py": nil})
	s.fetch()
	s.accept(map[string]string{"a.py": "A = 1\n"})
	again := s.submit(map[string]*string{"b.py": ptr("B = 2\n"), "old.py": nil})
	if again.Submission.Entry == first.Submission.Entry || again.Submission.Git.Base == first.Submission.Git.Base {
		t.Fatal("the resubmission isn't a new submission on the new head")
	}

	target, carried, err := s.b.reviewTarget(context.Background(), again, "send_back", false)
	if err != nil || target == nil || target.Submission.Entry != again.Submission.Entry {
		t.Fatalf("the send back: %+v, %v", target, err)
	}
	want := fmt.Sprintf("your review of t-1 is of its resubmission at entry %d, which changes the same files to the "+
		"same bytes as the submission at entry %d you fetched", again.Submission.Entry, first.Submission.Entry)
	if !strings.HasPrefix(carried, want) {
		t.Fatalf("the answer says %q, want %q", carried, want)
	}
	if e := s.fetched(); e != again.Submission.Entry {
		t.Fatalf("the fetch recorded is of entry %d, want %d", e, again.Submission.Entry)
	}
	line := fmt.Sprintf("review of t-1 carried to its resubmission at entry %d: same files, byte for byte\n",
		again.Submission.Entry)
	if got := s.logged.String(); got != line {
		t.Fatalf("bridge.log: %q, want %q", got, line)
	}
}

// TestAnAcceptCarriesOnlyOnceCheckedOnTheNewHead: an accept carries to an unchanged resubmission once the bridge has
// checked the resubmission as it checks any: the repository's check runs on it, on its new head. Where the new head
// makes that check fail, the accept is refused for it, saying the resubmission now counts as fetched, and the send
// back that follows needs no carry.
func TestAnAcceptCarriesOnlyOnceCheckedOnTheNewHead(t *testing.T) {
	noSandbox(t)
	s := newCarrySwarm(t, checkedRepo)
	ctx := context.Background()
	edits := map[string]*string{"src/extra.sh": ptr("extra() { :; }\n")}
	s.submit(edits)
	s.fetch()
	s.accept(map[string]string{"docs.md": "notes\n"})
	again := s.submit(edits)
	target, carried, err := s.b.reviewTarget(ctx, again, "accept", false)
	if err != nil || target.Submission.Entry != again.Submission.Entry || carried == "" {
		t.Fatalf("the accept: %+v, %q, %v", target, carried, err)
	}
	if tr := s.b.TrustOf(again); tr == nil || tr.Check.Status != CheckPassed {
		t.Fatalf("the check of the resubmission: %+v", tr)
	}
	dir := filepath.Join(s.b.cfg.Workspace, ".swarm", "tasks", "t-1")
	if head, err := s.b.git(ctx, dir, "rev-parse", "HEAD"); err != nil || head != again.Submission.Git.Head {
		t.Fatalf("the review's checkout is at %s, want the resubmission's %s", head, again.Submission.Git.Head)
	}

	s.accept(map[string]string{"src/answer.sh": "answer() { echo 41; }\n"})
	third := s.submit(edits)
	_, _, err = s.b.reviewTarget(ctx, third, "accept", false)
	counted := fmt.Sprintf("Your bridge counts t-1's resubmission at entry %d as the submission you fetched",
		third.Submission.Entry)
	if err == nil || !strings.Contains(err.Error(), "failed on it") || !strings.Contains(err.Error(), counted) {
		t.Fatalf("an accept of a resubmission the new head breaks: %v", err)
	}
	if tr := s.b.TrustOf(third); tr == nil || tr.Check.Status != CheckFailed {
		t.Fatalf("the check of the third submission: %+v", tr)
	}
	if target, carried, err := s.b.reviewTarget(ctx, third, "send_back", false); err != nil ||
		target.Submission.Entry != third.Submission.Entry || carried != "" {
		t.Fatalf("the send back after: %+v, %q, %v", target, carried, err)
	}
}

// TestAChangedResubmissionIsntCarried: a resubmission that leaves one file otherwise, by one byte, is refused as a
// review of a submission the reviewer didn't fetch, naming that file and no other.
func TestAChangedResubmissionIsntCarried(t *testing.T) {
	s := newCarrySwarm(t, map[string]string{"README": "lib\n"})
	first := s.submit(map[string]*string{"b.py": ptr("B = 2\n"), "c.py": ptr("C = 3\n")})
	s.fetch()
	s.accept(map[string]string{"a.py": "A = 1\n"})
	again := s.submit(map[string]*string{"b.py": ptr("B = 3\n"), "c.py": ptr("C = 3\n")})
	code, out := s.post("/review", map[string]any{"task": "t-1", "decision": "send_back", "note": "no"})
	want := fmt.Sprintf("a0 submitted t-1 again (entry %d) after you fetched its submission at entry %d: fetch it "+
		"again (swarm_fetch_submission), check and test the new one, and review that. Its change leaves these files "+
		`otherwise than the one you fetched did, so re-read them (named as the change names them): [\"b.py\"]`,
		again.Submission.Entry, first.Submission.Entry)
	if code != http.StatusBadRequest || !strings.Contains(out, want) || strings.Contains(out, "c.py") {
		t.Fatalf("the review: %d %s\nwant %s", code, out, want)
	}
	if e := s.fetched(); e != first.Submission.Entry {
		t.Fatalf("a refused review moved the fetch recorded to entry %d", e)
	}
	if s.logged.String() != "" {
		t.Fatalf("bridge.log: %q", s.logged.String())
	}
}

// TestACarryNeedsTheFetchedCommits: when the fetched submission's commits are gone from the mirror, the bridge can't
// compare it with the resubmission, and refuses the review as before.
func TestACarryNeedsTheFetchedCommits(t *testing.T) {
	s := newCarrySwarm(t, map[string]string{"README": "lib\n"})
	edits := map[string]*string{"b.py": ptr("B = 2\n")}
	first := s.submit(edits)
	s.fetch()
	m := s.b.mirrorDir("lib")
	for _, args := range [][]string{{"update-ref", "-d", "refs/swarm/review/t-1"}, {"gc", "-q", "--prune=now"}} {
		if _, err := s.b.git(context.Background(), m, args...); err != nil {
			t.Fatal(err)
		}
	}
	if s.inMirror(first.Submission.Git.Head) {
		t.Fatal("the fetched submission's commit is still in the mirror")
	}
	s.accept(map[string]string{"a.py": "A = 1\n"})
	again := s.submit(edits)
	code, out := s.post("/review", map[string]any{"task": "t-1", "decision": "send_back", "note": "no"})
	want := fmt.Sprintf(`a0 submitted t-1 again (entry %d) after you fetched its submission at entry %d: fetch it `+
		`again (swarm_fetch_submission), check and test the new one, and review that"}`, again.Submission.Entry,
		first.Submission.Entry)
	if code != http.StatusBadRequest || !strings.HasSuffix(strings.TrimSpace(out), want) {
		t.Fatalf("the review: %d %s", code, out)
	}
	if e := s.fetched(); e != first.Submission.Entry {
		t.Fatalf("a refused review moved the fetch recorded to entry %d", e)
	}
}

// TestNoCarryToAResubmissionTheRulesDontLetYouReview: under rules 4 a resubmission's reviewer is drawn afresh, so a
// reviewer who wasn't drawn for it is refused as the rules would refuse it, told why its verdict didn't carry, and
// the bridge doesn't try the carry: it never fetches the resubmission.
func TestNoCarryToAResubmissionTheRulesDontLetYouReview(t *testing.T) {
	s := newCarrySwarm(t, map[string]string{"README": "lib\n"})
	if s.b.st.RulesIn() < 4 {
		t.Fatalf("the swarm is at rules %d", s.b.st.RulesIn())
	}
	edits := map[string]*string{"b.py": ptr("B = 2\n")}
	first := s.submit(edits)
	s.fetch()
	s.accept(map[string]string{"a.py": "A = 1\n"})
	again := s.submit(edits)
	s.b.mu.Lock()
	s.b.st.Round = 150
	s.b.st.Tasks["t-1"].Draw = &state.Draw{Candidates: []string{"a1", "founder"}, Rounds: []uint64{100, 700, 1300},
		Made: 1, Drawn: []string{"a1"}, OpenRound: 1900}
	s.b.mu.Unlock()
	code, out := s.post("/review", map[string]any{"task": "t-1", "decision": "send_back", "note": "no"})
	stale := fmt.Sprintf("a0 submitted t-1 again (entry %d) after you fetched its submission at entry %d",
		again.Submission.Entry, first.Submission.Entry)
	if code != http.StatusBadRequest || !strings.Contains(out, stale) ||
		!strings.Contains(out, "Your verdict doesn't carry to the new one, since the rules refuse your review of it: "+
			"t-1's submission is for a1 to review") || !strings.Contains(out, "you weren't drawn") {
		t.Fatalf("the review: %d %s", code, out)
	}
	if s.inMirror(again.Submission.Git.Head) || s.fetched() != first.Submission.Entry || s.logged.String() != "" {
		t.Fatal("the bridge tried to carry a review the rules refuse")
	}
}

// TestACarryFollowsAResubmissionDuringTheCheck: when the head moves again while the bridge checks an accept, and the
// author's bridge resubmits the change unchanged once more, the accept carries to that submission too, once checked.
func TestACarryFollowsAResubmissionDuringTheCheck(t *testing.T) {
	noSandbox(t)
	release := filepath.Join(t.TempDir(), "release")
	s := newCarrySwarm(t, map[string]string{
		CheckFile:  "command = [\"sh\", \"check.sh\"]\ntimeout = \"1m\"\nprotected = [\"check.sh\"]\n",
		"check.sh": fmt.Sprintf("while [ ! -f '%s' ]; do sleep 0.05; done\n", release),
	})
	edits := map[string]*string{"b.py": ptr("B = 2\n")}
	first := s.submit(edits)
	s.fetch()
	type answer struct {
		target  *state.Task
		carried string
		err     error
	}
	done := make(chan answer, 1)
	go func() {
		target, carried, err := s.b.reviewTarget(context.Background(), first, "accept", false)
		done <- answer{target, carried, err}
	}()
	for i := 0; ; i++ {
		if tr := s.b.TrustOf(first); tr != nil && tr.Check.Status == CheckRunning {
			break
		}
		if i == 400 {
			t.Fatal("the check of the fetched submission never started")
		}
		time.Sleep(25 * time.Millisecond)
	}
	s.accept(map[string]string{"a.py": "A = 1\n"})
	again := s.submit(edits)
	if err := os.WriteFile(release, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	a := <-done
	if a.err != nil || a.target.Submission.Entry != again.Submission.Entry || !strings.Contains(a.carried,
		fmt.Sprintf("resubmission at entry %d", again.Submission.Entry)) {
		t.Fatalf("the accept: %+v, %q, %v", a.target, a.carried, a.err)
	}
	if tr := s.b.TrustOf(again); tr == nil || tr.Check.Status != CheckPassed {
		t.Fatalf("the check of the resubmission: %+v", tr)
	}
	if e := s.fetched(); e != again.Submission.Entry {
		t.Fatalf("the fetch recorded is of entry %d", e)
	}
}

// TestDifferingFilesComparesWhatEachChangeLeaves: a path differs when only one change touches it, or when the two
// leave it with another status, mode or blob.
func TestDifferingFilesComparesWhatEachChangeLeaves(t *testing.T) {
	a := map[string]changedFile{"same": {"M", "100644", "aa"}, "blob": {"M", "100644", "bb"},
		"mode": {"M", "100644", "cc"}, "gone": {"D", "000000", "00"}, "only-a": {"A", "100644", "dd"}}
	b := map[string]changedFile{"same": {"M", "100644", "aa"}, "blob": {"M", "100644", "b2"},
		"mode": {"M", "100755", "cc"}, "gone": {"M", "100644", "ee"}, "only-b": {"A", "100644", "dd"}}
	if got := strings.Join(differingFiles(a, b), ","); got != "blob,gone,mode,only-a,only-b" {
		t.Fatalf("differing: %s", got)
	}
	if got := quotedPaths([]string{"x\n<y>", "b"}); got != `["x\n\u003cy\u003e","b"]` {
		t.Fatalf("quoted: %s", got)
	}
	many := make([]string, 12)
	for i := range many {
		many[i] = fmt.Sprintf("f%02d", i)
	}
	if got := quotedPaths(many); !strings.HasSuffix(got, `"f09"] and 2 more`) {
		t.Fatalf("quoted: %s", got)
	}
}
